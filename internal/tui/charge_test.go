package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/jaseeey/sungrow-tui/internal/control"
	"github.com/jaseeey/sungrow-tui/internal/forecast"
	"github.com/jaseeey/sungrow-tui/internal/sungrow"
)

// The panels of charging make 9 kW at noon, rising evenly from 06:00 and falling to 18:00. With 1.5 kW for the home,
// the 13.5 kWh from 50% to 95% take from 10:00 to 12:20, and the slower rest takes over 20 minutes.
func TestChargeOutlook(t *testing.T) {
	for _, tc := range []struct {
		name           string
		now            time.Time
		homeW, percent float64
		text, short    string
	}{
		{"morning", at(10, 0), 1500, 50, "full by 12:40", "full 12:40"},
		{"nearly full", at(12, 0), 1500, 97, "full by 12:20", "full 12:20"},
		{"heavy use", at(10, 0), 5000, 20, "reaches 51% today", "51% today"},
		{"too late", at(16, 0), 1500, 50, "reaches 52% today", "52% today"},
	} {
		m := charging(tc.now, tc.homeW, tc.percent)
		a := m.adviceFor(battery, m.nodes()[battery])
		if a.text != tc.text || a.short != tc.short || a.isWarning {
			t.Errorf("%s: %+v, want %q and %q without a warning", tc.name, a, tc.text, tc.short)
		}
	}
}

func TestChargeOutlookGoesByWhatThePanelsReallyMake(t *testing.T) {
	m := charging(at(10, 0), 1500, 50)
	for i := range m.history {
		m.history[i].watts[solar] /= 2
	}
	if a, _ := m.chargeOutlook(); !strings.HasPrefix(a.text, "reaches ") {
		t.Errorf("under clouds: %q, want it not to be full", a.text)
	}
}

func TestChargeOutlookDoesNotJudgeTheDayByItsFirstLight(t *testing.T) {
	m := charging(at(6, 30), 100, 50)
	want, _ := m.chargeOutlook()
	for i := range m.history {
		m.history[i].watts[solar] /= 2
	}
	if got, _ := m.chargeOutlook(); got != want || got.text == "" {
		t.Errorf("%q, want %q while the panels have hardly started", got.text, want.text)
	}
}

func TestChargeOutlookExpectsTheUsualUse(t *testing.T) {
	for _, tc := range []struct {
		name       string
		now        time.Time
		percent    float64
		isExpected bool
	}{
		{"morning", at(10, 0), 50, true},
		{"switched off in the afternoon", at(13, 0), 70, false},
	} {
		m := charging(tc.now, 1500, tc.percent)
		without, _ := m.chargeOutlook()
		day := &m.forecast.outlook.Days[0]
		for hour, p := range day.Curve {
			usual := 1000.0
			if hour >= 11 && hour < 18 {
				usual = 6000 // an air conditioner on most days
			}
			day.Use = append(day.Use, forecast.Point{At: p.At.Add(30 * time.Minute), Value: usual})
		}
		if with, _ := m.chargeOutlook(); (with != without) != tc.isExpected || with.text == "" {
			t.Errorf("%s: %q, and %q without the usual use, want a difference: %v", tc.name, with.text, without.text, tc.isExpected)
		}
	}
}

func TestChargeOutlookStopsAtTheFloor(t *testing.T) {
	m := charging(at(9, 0), 1000, 6)
	m.batteryInfo.CapacityKWh = 20
	day := &m.forecast.outlook.Days[0]
	for hour, p := range day.Curve {
		usual := 1000.0
		if hour == 9 || hour == 10 {
			usual = 20000 // far more than the battery has left
		}
		day.Use = append(day.Use, forecast.Point{At: p.At.Add(30 * time.Minute), Value: usual})
	}
	if a, _ := m.chargeOutlook(); !strings.HasPrefix(a.text, "full by ") {
		t.Errorf("%q, want it full, as the grid takes over when the battery is empty", a.text)
	}
}

// At 20 kW, 30 kWh go from 35% to 84% in 44 minutes. The slower rest takes about 39.
func TestChargeOutlookCountsTheGrid(t *testing.T) {
	for _, tc := range []struct {
		name string
		now  time.Time
		want string
	}{
		{"with solar", at(11, 0), "full by 12:20"},
		{"overnight without a forecast", at(23, 0), "full by 00:20"},
	} {
		m := using(flowMetrics(10000, 2000, -12000, -20000), tc.now)
		m.metrics.BatterySOCPercent = 35
		if a := m.adviceFor(battery, m.nodes()[battery]); a.text != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, a.text, tc.want)
		}
	}
	m := charging(at(10, 0), 1500, 50)
	want, _ := m.chargeOutlook()
	m.metrics.GridPowerW = 50
	if got, _ := m.chargeOutlook(); got != want {
		t.Errorf("%q with a trickle from the grid, want %q", got.text, want.text)
	}
}

func TestChargeOutlookNeedsToKnowEnough(t *testing.T) {
	for name, change := range map[string]func(m *model){
		"no forecast":       func(m *model) { m.forecast.outlook = forecast.Outlook{} },
		"old forecast":      func(m *model) { m.forecast.updatedAt = time.Now().Add(-forecastKeep - time.Minute) },
		"unknown panels":    func(m *model) { m.forecast.outlook.HasSolar = false },
		"no battery":        func(m *model) { m.metrics.Valid["battery_soc_percent"] = false },
		"unknown size":      func(m *model) { m.batteryInfo = sungrow.Battery{} },
		"just opened":       func(m *model) { m.history = m.history[len(m.history)-5:] },
		"battery commanded": func(m *model) { m.battery.isKnown, m.battery.status.Session = true, &control.Session{} },
		"idle":              func(m *model) { m.metrics.BatteryPowerW = 0 },
		"full":              func(m *model) { m.metrics.BatterySOCPercent = 100 },
		"after sunset":      func(m *model) { m.lastUpdate = at(19, 0) },
	} {
		m := charging(at(10, 0), 1500, 50)
		change(&m)
		if a, isKnown := m.chargeOutlook(); isKnown {
			t.Errorf("%s: %+v, want nothing", name, a)
		}
	}
}

// charging shows a home that has used the same power for ten minutes, with the rest of what the panels make going into
// the battery.
func charging(now time.Time, homeW, percent float64) model {
	const noonW = 9000
	solarW := daylight(now, noonW).PowerAt(now)
	m := sunlit(now, solarW, noonW, noonW)
	m.forecast.updatedAt = time.Now()
	m.forecast.outlook.TypicalUseKWh = 0
	m.metrics = flowMetrics(solarW, homeW, 0, homeW-solarW)
	m.metrics.BatterySOCPercent = percent
	m.history = nil
	for at := now.Add(-10 * time.Minute); !at.After(now); at = at.Add(2 * time.Second) {
		made := daylight(now, noonW).PowerAt(at)
		m.history = append(m.history, sample{at: at, watts: [nodeCount]float64{made, homeW - made, 0, homeW}, percent: percent})
	}
	return m
}
