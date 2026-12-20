package tui

import (
	"errors"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/jaseeey/sungrow-tui/internal/forecast"
)

const (
	forecastEvery     = 15 * time.Minute // which is how often the current weather changes
	forecastRetry     = 5 * time.Minute
	daemonEvery       = time.Minute      // as asking a daemon costs nothing
	daemonRetry       = 10 * time.Second // it has no forecast yet when it has only just started
	forecastKeep      = 6 * time.Hour    // how long an old forecast is shown when there is no new one
	currentKeep       = time.Hour
	forecastTextWidth = 32
	forecastWidth     = forecastTextWidth + 6
)

// forecaster is the part of forecast.Service that the dashboard uses.
type forecaster interface {
	Refresh(reading *forecast.Reading) (forecast.Outlook, error)
}

// solarForecast is off when there is no service.
type solarForecast struct {
	service    forecaster
	due        time.Time // like updatedAt without the monotonic clock, which stops while the computer sleeps
	hasLearned bool      // whether the service has been given a reading yet
	outlook    forecast.Outlook
	updatedAt  time.Time
	err        error
}

type forecastMsg struct {
	outlook forecast.Outlook
	err     error
}

// refreshForecast fetches the forecast when it is due, and has the service learn from the current reading.
func (m model) refreshForecast() (model, tea.Cmd) {
	f := &m.forecast
	now, hasReading := time.Now().Round(0), m.lastErr == nil && m.metrics.Valid["pv_today_kwh"]
	isFirst := hasReading && !f.hasLearned // no need to wait when the inverter was offline at first
	if f.service == nil || now.Before(f.due) && !isFirst {
		return m, nil
	}
	f.due = now.Add(forecastRetry)
	var reading *forecast.Reading
	if hasReading {
		f.hasLearned = true
		reading = &forecast.Reading{At: m.lastUpdate, SolarKWh: m.metrics.PVTodayKWh}
		if use := m.metrics.HomeTodayKWh; m.metrics.Valid["home_today_kwh"] {
			reading.HomeKWh = &use
		}
	}
	service := f.service
	return m, func() tea.Msg {
		outlook, err := service.Refresh(reading)
		return forecastMsg{outlook, err}
	}
}

func (m model) forecasted(msg forecastMsg) model {
	f, now := &m.forecast, time.Now().Round(0)
	if errors.Is(msg.err, forecast.ErrOff) {
		m.forecast = solarForecast{}
		return m
	}
	f.err = msg.err
	if len(msg.outlook.Days) > 0 {
		f.outlook, f.updatedAt = msg.outlook, now
	}
	every, retry := forecastEvery, forecastRetry
	if m.recorded.source != nil {
		every, retry = daemonEvery, daemonRetry
	}
	f.due = now.Add(every)
	if msg.err != nil {
		f.due = now.Add(retry)
	}
	return m
}

// drawForecast draws the forecast in the top right corner of the diagram, when there is room between the other boxes.
func (m model) drawForecast(c canvas, l layout) {
	if m.forecast.service == nil {
		return
	}
	width := l.width - (l.corner(solar).x + l.boxWidth) - 2
	height := l.corner(grid).y - l.top - 1
	if width < forecastWidth || height < 5 {
		return
	}
	hasIcon := width >= forecastWidth+iconWidth+2 && height >= 9
	width, rows := forecastWidth, [4]int{0, 1, 2, 3}
	switch {
	case hasIcon:
		width, height, rows = width+iconWidth+2, 9, [4]int{2, 3, 4, 6}
	case height >= 7:
		height, rows = 7, [4]int{1, 2, 3, 5}
	default:
		height = 5
	}
	now := time.Now()
	message, isWarning := m.forecastMessage(now)
	frame, color := dimColor, dimColor
	if isWarning {
		frame, color = solarColor, solarColor
	}
	corner := point{l.width - width, l.top}
	c.box(corner, width, height, "Forecast", textColor, frame)
	left := corner.x + 3
	judged := m.dayToJudge(now)
	if hasIcon {
		if day, isKnown := m.forecastOn(judged); isKnown {
			drawWeather(c, point{corner.x + 2, corner.y + 2}, day.Weather)
		}
		left += iconWidth + 2
	}
	row := func(y int, label, weather, value string, color lipgloss.Color) {
		c.text(left, corner.y+y, label, dimColor)
		c.text(left+10, corner.y+y, weather, color)
		c.text(left+forecastTextWidth-len([]rune(value)), corner.y+y, value, color)
	}
	if rows[0] > 0 { // which the smallest box has no room for
		weather, temperature := m.currentWeather()
		row(rows[0], "Now", weather, temperature, textColor)
	}
	for i, label := range []string{"Today", "Tomorrow"} {
		at, rowColor := now.AddDate(0, 0, i), textColor
		if isWarning && isSameDay(judged, at) {
			rowColor = solarColor
		}
		weather, energy := m.forecastText(at)
		row(rows[i+1], label, weather, energy, rowColor)
	}
	c.text(left, corner.y+rows[3], message, color)
}

// forecastMessage says whether the next day of solar covers what the home uses in a day. When it does not, the battery
// ends that day lower than it started.
func (m model) forecastMessage(now time.Time) (message string, isWarning bool) {
	f := m.forecast
	day, isKnown := m.forecastOn(m.dayToJudge(now))
	switch {
	case errors.Is(f.err, forecast.ErrLocation):
		return "Check the forecast location", false
	case !isKnown && f.err != nil:
		return "Forecast unavailable", false
	case !isKnown:
		return "Getting the forecast…", false
	case !f.outlook.HasSolar:
		return "Learning what your panels make", false
	case f.outlook.UseOn(day) == 0 && !m.hasDaemon:
		return "Open after 8 pm to learn usage", false
	case f.outlook.UseOn(day) == 0:
		return "Learning what your home uses", false
	case day.SolarKWh >= f.outlook.UseOn(day):
		return "Enough solar for a typical day", false
	case m.metrics.Valid["battery_soc_percent"]:
		return "Solar may not refill the battery", true
	}
	return "Solar may not cover your use", true
}

// dayToJudge is a moment in the next day of solar that the battery has to last until.
func (m model) dayToJudge(now time.Time) time.Time {
	if zone := m.forecast.outlook.Zone; zone != nil {
		now = now.In(zone)
	}
	returns, _ := m.solarReturns(now)
	return returns
}

func (m model) forecastLines() []labeled {
	f := m.forecast
	if f.service == nil {
		return nil
	}
	lines := []labeled{{"Forecast for", "—"}}
	if f.outlook.Place != "" {
		lines[0].value = f.outlook.Place + " (Open-Meteo)"
	}
	weather, temperature := m.currentWeather()
	lines = append(lines, labeled{"Weather now", strings.TrimSpace(weather + "  " + temperature)})
	for i, label := range []string{"Today", "Tomorrow"} {
		weather, energy := m.forecastText(time.Now().AddDate(0, 0, i))
		lines = append(lines, labeled{label, strings.TrimSpace(weather + "  " + energy)})
	}
	now := time.Now()
	if day, _ := f.outlook.On(now); day.HasSun() {
		sunrise, sunset := day.Sunrise.In(now.Location()), day.Sunset.In(now.Location())
		lines = append(lines, labeled{"Sun today", sunrise.Format("15:04") + " to " + sunset.Format("15:04")})
	}
	if at, isFromSun := m.solarReturns(now); isFromSun {
		lines = append(lines, labeled{"Solar takes over", "about " + at.Format("Mon 15:04")})
	}
	if f.outlook.TypicalUseKWh > 0 {
		lines = append(lines, labeled{"Typical use", fmt.Sprintf("%.0f kWh a day", f.outlook.TypicalUseKWh)})
	}
	if f.err != nil {
		lines = append(lines, labeled{"Forecast error", firstLine(f.err)})
	}
	if !m.hasDaemon {
		lines = append(lines, labeled{"Better estimates", "run a daemon, see 'sungrowctl setup'"})
	}
	return lines
}

func (m model) currentWeather() (weather, temperature string) {
	now := m.weatherNow()
	if now == nil {
		return "—", ""
	}
	return now.String(), fmt.Sprintf("%.0f °C", now.TemperatureC)
}

// weatherNow is nil when it is not known, or too old.
func (m model) weatherNow() *forecast.Current {
	if time.Since(m.forecast.updatedAt) > currentKeep {
		return nil
	}
	return m.forecast.outlook.Now
}

func (m model) forecastText(at time.Time) (weather, energy string) {
	day, isKnown := m.forecastOn(at)
	if !isKnown {
		return "—", ""
	}
	if !m.forecast.outlook.HasSolar {
		return day.Weather.String(), ""
	}
	return day.Weather.String(), fmt.Sprintf("%.0f kWh", day.SolarKWh)
}

func (m model) forecastOn(at time.Time) (forecast.Day, bool) {
	if time.Since(m.forecast.updatedAt) > forecastKeep {
		return forecast.Day{}, false
	}
	return m.forecast.outlook.On(at)
}

var weatherIcons = map[forecast.Kind][]string{
	forecast.Clear: nodeIcons[solar],
	forecast.Cloudy: {
		"         ",
		"   ╭──╮  ",
		" ╭─╯  ╰╮ ",
		" ╰─────╯ ",
		"         ",
	},
	forecast.Wet: {
		"   ╭──╮  ",
		" ╭─╯  ╰╮ ",
		" ╰─────╯ ",
		"  ╱ ╱ ╱  ",
		" ╱ ╱ ╱   ",
	},
	forecast.Stormy: {
		"   ╭──╮  ",
		" ╭─╯  ╰╮ ",
		" ╰─────╯ ",
		"   ╱─╱   ",
		"    ╱    ",
	},
}

func drawWeather(c canvas, at point, w forecast.Weather) {
	falling := map[forecast.Kind]lipgloss.Color{forecast.Wet: gridColor, forecast.Stormy: solarColor}
	for y, row := range weatherIcons[w.Kind()] {
		color := textColor
		if w.Kind() == forecast.Clear {
			color = solarColor
		} else if y >= 3 && falling[w.Kind()] != "" {
			color = falling[w.Kind()]
		}
		c.text(at.x, at.y+y, row, color)
	}
}
