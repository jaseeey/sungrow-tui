package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jaseeey/sungrow-tui/internal/forecast"
	"github.com/jaseeey/sungrow-tui/internal/sungrow"
)

func TestPanelsAreComparedWithTheSunlight(t *testing.T) {
	metrics := flowMetrics(8000, 2000, 5800, 0)
	metrics.PVTodayKWh, metrics.Valid["pv_today_kwh"] = 48.75, true
	m := withPanels(metrics, 10000)
	if got := m.panelsText(); got != "80% of 10 kW" {
		t.Errorf("text = %q, want 80%% of 10 kW", got)
	}
	if got := m.panelLines()[1].value; got != "80% now, 75% today, for the sunlight" {
		t.Errorf("details = %q, want 80%% now and 48.75 of 65 kWh today", got)
	}
	metrics.PVPowerW = 400
	m = withPanels(metrics, 500)
	if text, details := m.panelsText(), m.panelLines()[1].value; text != "4% of 10 kW" || strings.Contains(details, "now") {
		t.Errorf("text = %q, details = %q at dusk, want 4%% of 10 kW and no efficiency now", text, details)
	}
	m.forecast.outlook.PanelsKW = 0
	if m.panelsText() != "" || m.panelLines() != nil {
		t.Errorf("text = %q, lines = %v, want neither without the size", m.panelsText(), m.panelLines())
	}
}

func TestSolarIsHeldBack(t *testing.T) {
	for name, c := range map[string]struct {
		export, battery, limit, inverter float64
		want                             bool
	}{
		"below the limit":                    {4000, 0, 5000, 6000, false},
		"at the limit":                       {4950, 0, 5000, 6950, true},
		"at the limit while charging":        {4950, -3000, 5000, 6950, true},
		"discharging to the limit":           {4950, 3000, 5000, 6950, false},
		"no exports, full battery":           {-20, 0, 0, 2000, true},
		"no exports, charging":               {10, -3000, 0, 2000, false},
		"no exports, nearly full":            {0, -300, 0, 2000, true},
		"all that the inverter can":          {12800, 0, 15000, 14800, true},
		"all that it can, the rest is saved": {12800, -3000, 15000, 14800, false},
	} {
		metrics := flowMetrics(8000, 2000, c.export, c.battery)
		metrics.ExportLimitW, metrics.Valid["export_limit_w"] = c.limit, true
		metrics.InverterPowerW, metrics.Valid["inverter_power_w"] = c.inverter, true
		metrics.InverterRatedW, metrics.Valid["inverter_rated_w"] = 15000, true
		metrics.BatterySOCPercent = 50
		if c.battery == -300 {
			metrics.BatterySOCPercent = 98
		}
		m := withPanels(metrics, 10000)
		text, details := m.panelsText(), m.panelLines()[0].value
		if strings.Contains(text, "held back") != c.want || strings.Contains(details, "held back") != c.want {
			t.Errorf("%s: %q and %q, want held back %v", name, text, details, c.want)
		}
	}
}

func TestBoxesShowTheExtraFigures(t *testing.T) {
	metrics := flowMetrics(8000, 2000, 5800, 0)
	metrics.InverterPowerW, metrics.Valid["inverter_power_w"] = 7500, true
	metrics.InverterLossW, metrics.Valid["inverter_loss_w"] = 450, true
	metrics.InverterRatedW, metrics.Valid["inverter_rated_w"] = 15000, true
	metrics.InverterTemperatureC, metrics.Valid["inverter_temperature_c"] = 57.7, true
	metrics.BatteryTemperatureC, metrics.Valid["battery_temperature_c"] = 28.6, true
	metrics.BatteryHealthPercent, metrics.Valid["battery_health_percent"] = 99, true
	metrics.GridFrequencyHz, metrics.Valid["grid_frequency_hz"] = 49.95, true
	m := withPanels(metrics, 10000)
	for height, inverter := range map[int][]string{55: {"7.5 kW · 50%"}, 92: {"50% of 15 kW", "58 °C · loss 450 W"}} {
		next, _ := m.Update(tea.WindowSizeMsg{Width: 150, Height: height})
		l, rows := next.(model).layout(), strings.Split(next.View(), "\n")
		for _, want := range append(inverter, "29 °C · health 99%", "80% of 10 kW") {
			if view := next.View(); !strings.Contains(view, want) {
				t.Errorf("height %d: missing %q:\n%s", height, want, view)
			}
		}
		for _, n := range []node{solar, battery} {
			corner := l.corner(n)
			row := []rune(rows[corner.y+l.boxHeight-2])[corner.x+1 : corner.x+l.boxWidth-1]
			if strings.TrimSpace(string(row)) != "" {
				t.Errorf("height %d: %q is against the bottom border of box %d", height, string(row), n)
			}
		}
	}
	details := press(m, "d").View()
	for _, want := range []string{"7.5 kW  50% of 15 kW", "57.7 °C", "28.6 °C", "99%", "49.95 Hz", "80% now"} {
		if !strings.Contains(details, want) {
			t.Errorf("missing %q in the details:\n%s", want, details)
		}
	}
}

func TestDetailsShowErrorsInSmallWindows(t *testing.T) {
	metrics := flowMetrics(8000, 2000, 5800, 0)
	metrics.Notes = []string{"one failed", "two failed", "three failed", "four failed"}
	m := press(withPanels(metrics, 10000), "d")
	m.forecast.outlook.TypicalUseKWh, m.forecast.err = 20, errors.New("offline")
	m.forecast.outlook.Days[0].Sunset = time.Now() // which adds when the sun is up
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	for _, note := range metrics.Notes {
		if view := next.View(); !strings.Contains(view, note) {
			t.Errorf("missing %q:\n%s", note, view)
		}
	}
}

// withPanels is a dashboard at noon with 10 kW of panels that should give a power at noon, and half of it in the rest
// of the day.
func withPanels(metrics sungrow.Metrics, ratedW float64) model {
	m := showing(metrics)
	now := m.lastUpdate.UTC()
	zone := time.FixedZone("", (12-now.Hour())*3600-now.Minute()*60-now.Second())
	local := now.In(zone)
	midnight := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, zone)
	day := forecast.Day{Date: local.Format(time.DateOnly)}
	for hour := range 24 {
		at := midnight.Add(time.Duration(hour)*time.Hour + 30*time.Minute)
		day.Rated = append(day.Rated, forecast.Point{At: at, Value: ratedW / 2})
		if hour == 11 || hour == 12 {
			day.Rated[hour].Value = ratedW
		}
	}
	m.forecast = solarForecast{service: &fakeForecaster{}, updatedAt: time.Now()}
	m.forecast.outlook = forecast.Outlook{Zone: zone, PanelsKW: 10, Days: []forecast.Day{day}}
	return m
}
