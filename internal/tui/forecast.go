package tui

import (
	"errors"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"sungrow-manager/internal/forecast"
)

const (
	forecastEvery     = time.Hour
	forecastRetry     = 5 * time.Minute
	forecastKeep      = 6 * time.Hour // how long an old forecast is shown when there is no new one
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
	isFirst := hasReading && !f.hasLearned // no need to wait an hour when the inverter was offline at first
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
	f.err = msg.err
	if len(msg.outlook.Days) > 0 {
		f.outlook, f.updatedAt = msg.outlook, now
	}
	f.due = now.Add(forecastEvery)
	if msg.err != nil {
		f.due = now.Add(forecastRetry)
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
	width, rows := forecastWidth, [3]int{1, 2, 3}
	switch {
	case hasIcon:
		width, height, rows = width+iconWidth+2, 9, [3]int{2, 4, 6}
	case height >= 7:
		height, rows = 7, [3]int{2, 3, 4}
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
	for i, label := range []string{"Today", "Tomorrow"} {
		at, rowColor := now.AddDate(0, 0, i), textColor
		if isWarning && at.Equal(judged) {
			rowColor = solarColor
		}
		y := corner.y + rows[i]
		weather, energy := m.forecastText(at)
		c.text(left, y, label, dimColor)
		c.text(left+10, y, weather, rowColor)
		c.text(left+forecastTextWidth-len([]rune(energy)), y, energy, rowColor)
	}
	c.text(left, corner.y+rows[2], message, color)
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
	case f.outlook.TypicalUseKWh == 0:
		return "Learning what your home uses", false
	case day.SolarKWh >= f.outlook.TypicalUseKWh:
		return "Enough solar for a typical day", false
	case m.metrics.Valid["battery_soc_percent"]:
		return "Solar may not refill the battery", true
	}
	return "Solar may not cover your use", true
}

// dayToJudge is a moment in the next day of solar that the battery has to last until, which is today before the morning.
func (m model) dayToJudge(now time.Time) time.Time {
	if zone := m.forecast.outlook.Zone; zone != nil {
		now = now.In(zone)
	}
	if nextTimeOfDay(now, m.morning).Day() == now.Day() {
		return now
	}
	return now.AddDate(0, 0, 1)
}

func (m model) forecastOn(at time.Time) (forecast.Day, bool) {
	if time.Since(m.forecast.updatedAt) > forecastKeep {
		return forecast.Day{}, false
	}
	return m.forecast.outlook.On(at)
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

func (m model) forecastLines() []labeled {
	f := m.forecast
	if f.service == nil {
		return nil
	}
	lines := []labeled{{"Forecast for", "—"}}
	if f.outlook.Place != "" {
		lines[0].value = f.outlook.Place + " (Open-Meteo)"
	}
	for i, label := range []string{"Today", "Tomorrow"} {
		weather, energy := m.forecastText(time.Now().AddDate(0, 0, i))
		lines = append(lines, labeled{label, strings.TrimSpace(weather + "  " + energy)})
	}
	if f.outlook.TypicalUseKWh > 0 {
		lines = append(lines, labeled{"Typical use", fmt.Sprintf("%.0f kWh a day", f.outlook.TypicalUseKWh)})
	}
	if f.err != nil {
		lines = append(lines, labeled{"Forecast error", firstLine(f.err)})
	}
	return lines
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
