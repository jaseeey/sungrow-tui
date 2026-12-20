package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/jaseeey/sungrow-tui/internal/control"
	"github.com/jaseeey/sungrow-tui/internal/forecast"
	"github.com/jaseeey/sungrow-tui/internal/sungrow"
)

// The panels of heavyUse make 6 kW at 14:00, falling evenly to nothing at 18:00, and the home usually uses 1.5 kW. So
// after 14:30 there is too little solar left to be sure of making up for what the battery has given until then.
func TestEaseOffText(t *testing.T) {
	for _, tc := range []struct {
		name    string
		now     time.Time
		homeW   float64
		percent float64
		todayW  float64
		want    string
	}{
		{"time left", at(14, 0), 7000, 100, 9000, "Ease off by 14:30 for a full battery, by 15:20 to last the night"},
		{"last moment", at(14, 30), 7000, 94.5, 9000, "Ease off now for a full battery, by 15:20 to last the night"},
		{"too late to refill", at(15, 30), 7000, 87, 9000, "Ease off by 15:40 to last the night (likely 88% or more today)"},
		{"after sunset", at(19, 0), 7000, 80, 9000, "Ease off by 19:20 to last the night"},
		{"cannot last", at(15, 0), 7000, 50, 9000, "Ease off now, as the battery may not last the night (likely 53% or more today)"},
		{"full after sunset", at(19, 0), 7000, 100, 9000, "Ease off by 20:20 to last the night"},
		{"empty after sunset", at(19, 0), 7000, 5, 9000, ""},
		{"just under", at(14, 0), 2900, 100, 9000, ""},
		{"just over", at(14, 0), 3100, 100, 9000, "Ease off by 15:40 for a full battery, by 18:40 to last the night"},
		{"morning", at(10, 0), 7000, 100, 9000, ""},
	} {
		if got := heavyUse(tc.now, tc.homeW, tc.percent, tc.todayW).easeOffText(); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestEaseOffTextWithAnotherBattery(t *testing.T) {
	m := heavyUse(at(14, 0), 7000, 100, 9000)
	m.batteryInfo.CapacityKWh = 200
	if got, want := m.easeOffText(), "for a full battery; it lasts the night either way"; !strings.HasSuffix(got, want) {
		t.Errorf("a huge battery: %q, want %q at the end", got, want)
	}
	m.batteryInfo.CapacityKWh = 100 // which 7 kW runs down after midnight
	if got := m.easeOffText(); !strings.HasSuffix(got, "for a full battery") {
		t.Errorf("a large battery: %q, want nothing about the small hours", got)
	}
	m.lastUpdate, m.metrics.BatterySOCPercent = at(17, 0), 90
	m.history = steady(at(16, 50), 10*time.Minute, [nodeCount]float64{1500, 5500, 0, 7000})
	if got := m.easeOffText(); got != "" {
		t.Errorf("a large battery that cannot refill: %q, want nothing about the small hours", got)
	}
	m = heavyUse(at(14, 0), 7000, 100, 9000)
	m.batteryInfo.CapacityKWh = 15
	if got, want := m.easeOffText(), "for a full battery, which may not last the night"; !strings.HasSuffix(got, want) {
		t.Errorf("a small battery: %q, want %q at the end", got, want)
	}
}

func TestEaseOffAllowsForABatteryThatRunsEmptyAtMidday(t *testing.T) {
	m := heavyUse(at(12, 30), 9500, 5, 9000)
	m.batteryInfo.CapacityKWh, m.forecast.outlook.TypicalUseKWh = 10, 12
	if got := m.easeOffText(); !strings.HasPrefix(got, "Ease off by 13:00 for a full battery, by 13:20") {
		t.Errorf("%q, want both limits after midday, as solar fills the battery again", got)
	}
}

func TestEaseOffKnowsPanelsThatAreHeldBack(t *testing.T) {
	m := heavyUse(at(14, 0), 3500, 100, 9000)
	want := "Ease off by 15:30 for a full battery, by 18:00 to last the night"
	m.history = steady(at(13, 50), 10*time.Minute, [nodeCount]float64{3500, 0, 0, 3500}) // nothing may be exported
	if got := m.easeOffText(); got != want {
		t.Errorf("%q, want %q as when the panels are not held back", got, want)
	}
}

func TestEaseOffReadsAChosenMorningOnThisComputersClock(t *testing.T) {
	m := heavyUse(at(19, 0), 7000, 80, 9000)
	m.isMorningFixed = true
	want := m.easeOffText()
	_, offset := at(19, 0).Zone()
	zone := time.FixedZone("", offset-3*60*60)
	m.forecast.outlook.Zone = zone
	for i := range m.forecast.outlook.Days {
		day := &m.forecast.outlook.Days[i]
		day.Sunrise, day.Sunset = day.Sunrise.In(zone), day.Sunset.In(zone)
	}
	if got := m.easeOffText(); got != want || got == "" {
		t.Errorf("%q, want %q whatever the zone of the forecast", got, want)
	}
}

func TestEaseOffGoesByWhatThePanelsReallyMake(t *testing.T) {
	m := heavyUse(at(14, 0), 7000, 100, 9000)
	for i := range m.history {
		m.history[i].watts[solar] = 3000 // half of what was forecast
	}
	if got := m.easeOffText(); !strings.HasPrefix(got, "Ease off now ") {
		t.Errorf("under clouds: %q, want less time than the 14:30 without", got)
	}
	for i := range m.history {
		m.history[i].watts[solar] = 9000
	}
	if got := m.easeOffText(); !strings.HasPrefix(got, "Ease off by 14:30 ") {
		t.Errorf("with more sun than forecast: %q, want no more time than that forecast gives", got)
	}
}

func TestEaseOffIgnoresUsualUseBeforeSunset(t *testing.T) {
	m := heavyUse(at(14, 0), 7000, 100, 9000)
	want, _, _ := strings.Cut(m.easeOffText(), ",")
	for i := range m.forecast.outlook.Days {
		day := &m.forecast.outlook.Days[i]
		for hour, p := range day.Curve {
			usual := 1500.0
			if hour >= 13 && hour < 18 {
				usual = 6000 // an air conditioner on most days
			}
			day.Use = append(day.Use, forecast.Point{At: p.At.Add(30 * time.Minute), Value: usual})
		}
	}
	if got := m.easeOffText(); !strings.HasPrefix(got, want+",") {
		t.Errorf("%q, want %q whatever usually runs in the afternoon", got, want)
	}
}

func TestEaseOffNeedsToKnowEnough(t *testing.T) {
	for name, change := range map[string]func(m *model){
		"no forecast":       func(m *model) { m.forecast.outlook = forecast.Outlook{} },
		"old forecast":      func(m *model) { m.forecast.updatedAt = time.Now().Add(-forecastKeep - time.Minute) },
		"unknown panels":    func(m *model) { m.forecast.outlook.HasSolar = false },
		"unknown use":       func(m *model) { m.forecast.outlook.TypicalUseKWh = 0 },
		"no battery":        func(m *model) { m.metrics.Valid["battery_soc_percent"] = false },
		"unknown size":      func(m *model) { m.batteryInfo = sungrow.Battery{} },
		"just opened":       func(m *model) { m.history = m.history[len(m.history)-5:] },
		"battery commanded": func(m *model) { m.battery.isKnown, m.battery.status.Session = true, &control.Session{} },
	} {
		m := heavyUse(at(14, 0), 7000, 100, 9000)
		change(&m)
		if got := m.easeOffText(); got != "" {
			t.Errorf("%s: %q, want nothing", name, got)
		}
	}
}

func TestToolbarSaysWhenToEaseOff(t *testing.T) {
	m := heavyUse(at(14, 0), 7000, 100, 9000)
	m.lastTook = 1 << 61 // keeps the fixed time live on any date
	for _, width := range []int{flowMinWidth, 140} {
		m.width, m.height = width, 50
		if view := m.View(); !strings.Contains(view, "Ease off by 14:30 for a full battery, by 15:20 ") {
			t.Errorf("%d columns: both times are not shown:\n%s", width, view)
		}
	}
	m.metrics.Notes = []string{"battery read failed"}
	if strings.Contains(m.View(), "Ease off") {
		t.Error("covers a problem")
	}
}

// heavyUse shows a home that has used the same power for ten minutes while the panels did what was forecast.
func heavyUse(now time.Time, homeW, percent, todayW float64) model {
	solarW := daylight(now, todayW).PowerAt(now)
	m := sunlit(now, solarW, todayW, 9000)
	m.forecast.updatedAt = time.Now()
	m.metrics = flowMetrics(solarW, homeW, 0, homeW-solarW)
	m.metrics.BatterySOCPercent = percent
	m.history = steady(now.Add(-10*time.Minute), 10*time.Minute, [nodeCount]float64{solarW, homeW - solarW, 0, homeW})
	return m
}
