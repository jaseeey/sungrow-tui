package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/jaseeey/sungrow-tui/internal/config"
	"github.com/jaseeey/sungrow-tui/internal/forecast"
)

type fakeForecaster struct{ readings []*forecast.Reading }

func (f *fakeForecaster) Refresh(r *forecast.Reading) (forecast.Outlook, error) {
	f.readings = append(f.readings, r)
	return forecast.Outlook{}, nil
}

func TestForecastJudgesTheNextDayOfSolar(t *testing.T) {
	m := forecasting(forecast.Day{SolarKWh: 80}, forecast.Day{Weather: 65, SolarKWh: 15}, 45)
	today := time.Now()
	clock := func(hour int) time.Time {
		return time.Date(today.Year(), today.Month(), today.Day(), hour, 0, 0, 0, time.Local)
	}
	if text, isWarning := m.forecastMessage(clock(18)); !isWarning || text != "Solar may not refill the battery" {
		t.Errorf("evening: %q, warning %v, want that solar may not refill the battery, as a warning", text, isWarning)
	}
	if text, isWarning := m.forecastMessage(clock(3)); isWarning || text != "Enough solar for a typical day" {
		t.Errorf("before the morning: %q, warning %v, want enough solar, without a warning", text, isWarning)
	}
	m.metrics.Valid["battery_soc_percent"] = false
	if text, _ := m.forecastMessage(clock(18)); text != "Solar may not cover your use" {
		t.Errorf("without a battery: %q, want that solar may not cover the use", text)
	}
	m.forecast.outlook.HasSolar = false
	if text, isWarning := m.forecastMessage(clock(18)); isWarning || !strings.HasPrefix(text, "Learning") {
		t.Errorf("before anything is learned: %q, warning %v, want that it is learning, without a warning", text, isWarning)
	}
	m.forecast.updatedAt = today.Add(-forecastKeep - time.Minute)
	m.forecast.err = errors.New("offline")
	if text, isWarning := m.forecastMessage(clock(18)); isWarning || text != "Forecast unavailable" {
		t.Errorf("with an old forecast: %q, warning %v, want that it is unavailable, without a warning", text, isWarning)
	}
}

func TestForecastFitsBetweenTheBoxes(t *testing.T) {
	shown := 0
	for width := flowMinWidth; width <= 260; width++ {
		for height := flowMinHeight; height <= 92; height++ {
			next, _ := forecasting(forecast.Day{Weather: 2, SolarKWh: 123}, forecast.Day{Weather: 95, SolarKWh: 1}, 45).
				Update(tea.WindowSizeMsg{Width: width, Height: height})
			m := next.(model)
			l := m.layout()
			c, with := newCanvas(l.width, l.height), newCanvas(l.width, l.height)
			for n, v := range m.nodes() {
				m.drawNode(c, l, node(n), v)
				m.drawNode(with, l, node(n), v)
			}
			m.drawForecast(with, l)
			for y := range c {
				for x := range c[y] {
					if c[y][x].r != ' ' && c[y][x] != with[y][x] {
						t.Fatalf("%dx%d: the forecast covers a box:\n%s", width, height, with)
					}
				}
			}
			if view := with.String(); strings.Contains(view, "Forecast") {
				shown++
				for _, want := range []string{"Partly cloudy", "123 kWh", "Thunderstorms", "1 kWh"} {
					if !strings.Contains(view, want) {
						t.Fatalf("%dx%d: %q is cut off:\n%s", width, height, want, view)
					}
				}
			}
		}
	}
	if shown == 0 {
		t.Error("the forecast never shows")
	}
}

func TestForecastIsFetchedWithTheReading(t *testing.T) {
	f := &fakeForecaster{}
	m := showing(flowMetrics(0, 0, 0, 0))
	m.forecast.service = f
	metrics := flowMetrics(1000, 1000, 0, 0)
	metrics.PVTodayKWh, metrics.HomeTodayKWh = 30, 12
	metrics.Valid["pv_today_kwh"], metrics.Valid["home_today_kwh"] = true, true
	next, cmd := m.Update(metricsMsg{m: metrics})
	if cmd == nil {
		t.Fatal("no forecast was fetched")
	}
	cmd()
	if len(f.readings) != 1 || f.readings[0] == nil || f.readings[0].SolarKWh != 30 || *f.readings[0].HomeKWh != 12 {
		t.Errorf("readings = %+v, want one of 30 kWh with 12 kWh used", f.readings)
	}
	m = next.(model)
	if _, cmd := m.refreshForecast(); cmd != nil {
		t.Error("fetched again straight away")
	}
	if wait := time.Until(m.forecasted(forecastMsg{}).forecast.due); wait < forecastEvery-time.Minute {
		t.Errorf("fetches again after %v, want about %v", wait, forecastEvery)
	}
	if wait := time.Until(m.forecasted(forecastMsg{err: errors.New("offline")}).forecast.due); wait > forecastRetry {
		t.Errorf("tries again after %v, want at most %v", wait, forecastRetry)
	}
}

func TestDetailsShowTheForecast(t *testing.T) {
	m := forecasting(forecast.Day{SolarKWh: 80}, forecast.Day{Weather: 65, SolarKWh: 15}, 45)
	m.isShowingDetails = true
	for _, want := range []string{"Springfield, Illinois, US (Open-Meteo)", "Sunny  80 kWh", "Heavy rain  15 kWh", "45 kWh a day"} {
		if !strings.Contains(m.View(), want) {
			t.Errorf("missing %q:\n%s", want, m.View())
		}
	}
	if off := press(showing(flowMetrics(0, 0, 0, 0)), "d"); strings.Contains(off.View(), "Forecast") {
		t.Error("shown without a location")
	}
}

func TestForecastLearnsFromTheFirstReading(t *testing.T) {
	f := &fakeForecaster{}
	m := newModel(Source{}, config.Default())
	m.forecast.service = f
	next, cmd := m.Update(metricsMsg{err: errors.New("inverter offline")})
	if cmd == nil {
		t.Fatal("no forecast while the inverter is offline")
	}
	m = next.(model).forecasted(forecastMsg{})
	metrics := flowMetrics(1000, 1000, 0, 0)
	metrics.Valid["pv_today_kwh"] = true
	next, cmd = m.Update(metricsMsg{m: metrics})
	if cmd == nil {
		t.Fatal("the first reading waits until the forecast is next due")
	}
	cmd()
	if len(f.readings) != 1 || f.readings[0] == nil || f.readings[0].HomeKWh != nil {
		t.Errorf("readings = %+v, want solar without the home's use", f.readings)
	}
	if _, cmd = next.(model).refreshForecast(); cmd != nil {
		t.Error("fetched again for the next reading")
	}
}

func TestForecastUsesTheTimeAtTheLocation(t *testing.T) {
	m := forecasting(forecast.Day{}, forecast.Day{}, 45)
	m.forecast.outlook.Zone = time.FixedZone("", 10*3600)
	afternoon := time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC) // 16:00 there
	if judged := m.dayToJudge(afternoon); judged.Format(time.DateOnly) != "2026-12-18" {
		t.Errorf("judged %v, want tomorrow there", judged)
	}
}

func TestForecastWarningColorsTheFrame(t *testing.T) {
	for solar, want := range map[float64]lipgloss.Color{10: solarColor, 90: dimColor} {
		day := forecast.Day{SolarKWh: solar}
		next, _ := forecasting(day, day, 45).Update(tea.WindowSizeMsg{Width: 150, Height: 72})
		m := next.(model)
		l := m.layout()
		c := newCanvas(l.width, l.height)
		m.drawForecast(c, l)
		if got := c[l.top][l.width-1].color; got != want {
			t.Errorf("%v kWh: frame is %q, want %q", solar, got, want)
		}
	}
}

func TestForecastShowsTheWeatherNow(t *testing.T) {
	m := forecasting(forecast.Day{SolarKWh: 80}, forecast.Day{SolarKWh: 80}, 45)
	for _, size := range [][2]int{{150, 72}, {120, 46}} {
		next, _ := m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for _, want := range []string{"Now", "Cloudy", "-12 °C"} {
			if view := next.View(); !strings.Contains(view, want) {
				t.Errorf("%v: missing %q:\n%s", size, want, view)
			}
		}
	}
	m.forecast.updatedAt = time.Now().Add(-currentKeep - time.Minute)
	if weather, _ := m.currentWeather(); weather != "—" {
		t.Errorf("old weather still shows as %q", weather)
	}
}

func TestDaemonIsSuggestedUntilThereIsOne(t *testing.T) {
	m := forecasting(forecast.Day{}, forecast.Day{}, 0)
	next, _ := press(m, "d").Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	message, _ := m.forecastMessage(time.Now())
	view := next.View()
	if message != "Open after 8 pm to learn usage" || !strings.Contains(view, "run a daemon, see 'sungrowctl setup'") {
		t.Errorf("without a daemon: %q, want the 8 pm hint and the daemon suggested:\n%s", message, view)
	}
	m.hasDaemon = true
	message, _ = m.forecastMessage(time.Now())
	if view := press(m, "d").View(); message != "Learning what your home uses" || strings.Contains(view, "run a daemon") {
		t.Errorf("with a daemon: %q, want that it is learning and no daemon suggested:\n%s", message, view)
	}
	cfg := config.Default()
	cfg.Daemon.Address = "server"
	if newModel(Source{}, config.Default()).hasDaemon || !newModel(Source{}, cfg).hasDaemon {
		t.Error("the setting is not followed")
	}
}

// forecasting shows a dashboard with a forecast for today and tomorrow.
func forecasting(today, tomorrow forecast.Day, use float64) model {
	m := showing(flowMetrics(12840, 4300, 3200, -4800))
	m.forecast.service = &fakeForecaster{}
	now := time.Now()
	today.Date, tomorrow.Date = now.Format(time.DateOnly), now.AddDate(0, 0, 1).Format(time.DateOnly)
	return m.forecasted(forecastMsg{outlook: forecast.Outlook{Place: "Springfield, Illinois, US", Zone: time.Local,
		Days: []forecast.Day{today, tomorrow}, HasSolar: true, TypicalUseKWh: use,
		Now: &forecast.Current{Weather: 3, TemperatureC: -12}}})
}
