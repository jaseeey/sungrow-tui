package tui

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jaseeey/sungrow-tui/internal/config"
	"github.com/jaseeey/sungrow-tui/internal/control"
	"github.com/jaseeey/sungrow-tui/internal/sungrow"
)

func TestSpareSolar(t *testing.T) {
	for _, tc := range []struct {
		name          string
		metrics       sungrow.Metrics
		text, compact string
	}{
		{"exporting", flowMetrics(13251, 6252, 6535, 0), "6.5 kW spare", "6.5 kW spare (49%)"},
		{"charging and exporting", flowMetrics(8000, 2000, 1000, -5000), "6.0 kW spare", "6.0 kW spare (75%)"},
		{"battery helping", flowMetrics(2000, 5000, 0, 3000), "none spare", "none spare"},
		{"battery exporting", flowMetrics(2000, 1000, 4000, 3000), "1.0 kW spare", "1.0 kW spare (50%)"},
		{"charging from the grid", flowMetrics(1000, 2000, -5000, -4000), "none spare", "none spare"},
		{"night", flowMetrics(0, 1000, 0, 1000), "idle", "idle"},
		{"dawn", flowMetrics(60, 20, 40, 0), "none spare", "none spare"},
	} {
		m := showing(tc.metrics)
		if a := m.adviceFor(solar, m.nodes()[solar]); a.text != tc.text || a.short != tc.compact {
			t.Errorf("%s: %q and %q, want %q and %q", tc.name, a.text, a.short, tc.text, tc.compact)
		}
	}
	metrics := flowMetrics(5000, 1000, 4000, 0)
	metrics.Valid["battery_power_w"] = false
	if _, _, isKnown := showing(metrics).spareSolar(); isKnown {
		t.Error("spare solar needs the battery's power when there is a battery")
	}
	metrics.Valid["battery_soc_percent"] = false
	if watts, _, _ := showing(metrics).spareSolar(); watts != 4000 {
		t.Errorf("without a battery: %v W spare, want 4000", watts)
	}
}

func TestImportWarning(t *testing.T) {
	now := at(18, 0)
	importing := [nodeCount]float64{grid: 1000, home: 1000}
	quiet := [nodeCount]float64{grid: 100, home: 100}
	charging := [nodeCount]float64{battery: -900, grid: 1000, home: 100}
	for _, tc := range []struct {
		name string
		h    history
		want bool
	}{
		{"half a minute", steady(now, 30*time.Second, importing), true},
		{"a short burst", steady(now, 28*time.Second, importing), false},
		{"below the threshold", steady(now, time.Minute, quiet), false},
		{"only just started", slices.Concat(
			steady(now, time.Minute, quiet),
			steady(now.Add(62*time.Second), 10*time.Second, importing),
		), false},
		{"stopped", append(steady(now, time.Minute, importing),
			sample{at: now.Add(62 * time.Second), watts: quiet, percent: 50}), false},
		{"charging from the grid", steady(now, time.Minute, charging), false},
		{"one failed read", slices.Concat(
			steady(now, 20*time.Second, importing),
			history{missed(now.Add(22 * time.Second))},
			steady(now.Add(24*time.Second), 20*time.Second, importing),
		), true},
		{"before and after a sleep", slices.Concat(
			steady(now, 10*time.Second, importing),
			steady(now.Add(time.Hour), 10*time.Second, importing),
		), false},
		{"after a long outage", slices.Concat(
			history{{at: now, watts: importing, percent: 50}},
			outage(now.Add(6*time.Second), 5*time.Minute),
			history{{at: now.Add(306 * time.Second), watts: importing, percent: 50}},
		), false},
		{"one slow read", slices.Concat(
			steady(now, 20*time.Second, importing),
			steady(now.Add(40*time.Second), 4*time.Second, importing),
		), true},
		{"nothing yet", nil, false},
	} {
		m := showing(flowMetrics(0, 1000, -1000, 0))
		m.history = tc.h
		if got := m.isImportHigh(); got != tc.want {
			t.Errorf("%s: warning = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func outage(from time.Time, length time.Duration) history {
	var h history
	for at := from; at.Before(from.Add(length)); at = at.Add(6 * time.Second) {
		h = append(h, missed(at))
	}
	return h
}

func TestBatteryOutlook(t *testing.T) {
	for _, tc := range []struct {
		name      string
		watts     float64
		now       time.Time
		text      string
		isWarning bool
	}{
		// 30 kWh at 75.6% with a floor of 5% leaves 21.18 kWh.
		{"aircon in the evening", 4236, at(18, 0), "lasts until 23:00", true},
		{"quiet evening", 900, at(18, 0), "lasts past 07:00", false},
		{"after midnight", 4236, at(0, 30), "lasts until 05:30", true},
		{"enough after midnight", 2000, at(0, 30), "lasts past 07:00", false},
		{"cloudy morning", 4236, at(9, 0), "lasts until 14:00", false},
		{"nearly empty", 42360, at(18, 0), "lasts 30 min", true},
		{"rounded", 4200, at(18, 0), "lasts until 23:00", true},
	} {
		m := using(flowMetrics(0, tc.watts, 0, tc.watts), tc.now)
		a, isKnown := m.batteryOutlook()
		if !isKnown || a.text != tc.text || a.isWarning != tc.isWarning {
			t.Errorf("%s: %+v (known %v), want %q, warning %v", tc.name, a, isKnown, tc.text, tc.isWarning)
		}
	}
}

func TestBatteryOutlookIsHiddenWhenItMeansNothing(t *testing.T) {
	evening := func() model { return using(flowMetrics(0, 4000, 0, 4000), at(18, 0)) }
	for name, change := range map[string]func(*model){
		"size unknown":         func(m *model) { m.batteryInfo = sungrow.Battery{} },
		"level unknown":        func(m *model) { m.metrics.Valid["battery_soc_percent"] = false },
		"at its floor":         func(m *model) { m.metrics.BatterySOCPercent = 5 },
		"charging":             func(m *model) { m.metrics.BatteryPowerW = -1000 },
		"told to discharge":    func(m *model) { m.battery.isKnown, m.battery.status.Session = true, &control.Session{} },
		"controlled elsewhere": func(m *model) { m.battery.isKnown, m.battery.status.Setting.Mode = true, 3 },
	} {
		m := evening()
		change(&m)
		if a, isKnown := m.batteryOutlook(); isKnown {
			t.Errorf("%s: %+v, want it unknown", name, a)
		}
	}
	if _, isKnown := evening().batteryOutlook(); !isKnown {
		t.Error("no outlook in the evening")
	}
}

func TestBatteryOutlookAveragesRecentUse(t *testing.T) {
	now := at(18, 0)
	m := using(flowMetrics(0, 1000, 0, 1000), now)
	m.history = append(steady(now.Add(-10*time.Minute), 8*time.Minute-2*time.Second, [nodeCount]float64{battery: 9000}),
		steady(now.Add(-2*time.Minute), 2*time.Minute, [nodeCount]float64{battery: 1000})...)
	m.history[len(m.history)-5].watts[battery] = math.NaN()
	if got := m.recentDischarge(now); got != 1000 {
		t.Errorf("average = %v W, want the last two minutes only", got)
	}
}

func TestWarningsColorTheFrame(t *testing.T) {
	now := time.Now()
	for _, height := range []int{24, 92} {
		next, _ := using(flowMetrics(0, 5000, -5000, 0), now).Update(tea.WindowSizeMsg{Width: 120, Height: height})
		m := next.(model)
		l := m.layout()
		c := newCanvas(l.width, l.height)
		for n, v := range m.nodes() {
			m.drawNode(c, l, node(n), v)
		}
		if at := l.corner(grid); c[at.y][at.x].color != errorColor {
			t.Errorf("height %d: the grid's frame is %q while importing", height, c[at.y][at.x].color)
		}
		if at := l.corner(battery); c[at.y][at.x].color != dimColor {
			t.Errorf("height %d: the battery's frame is %q while idle", height, c[at.y][at.x].color)
		}
	}
}

func TestAdviceFitsTheSmallestBoxes(t *testing.T) {
	for _, metrics := range []sungrow.Metrics{flowMetrics(19900, 0, 19900, 0), flowMetrics(0, 12300, 0, 12300)} {
		m := using(metrics, at(18, 0))
		for _, n := range []node{solar, battery} {
			v := m.nodes()[n]
			short := m.adviceFor(n, v).short
			if n == battery {
				short = m.powerText(v) + " " + short
			}
			if len(short) > boxTextWidth+2 {
				t.Errorf("%q does not fit", short)
			}
		}
	}
}

func TestBatterySizeIsReadOnceAndRetried(t *testing.T) {
	m := showing(flowMetrics(0, 0, 0, 0))
	m.reader = &sungrow.Reader{}
	m, cmd := m.readBatteryInfo()
	if cmd == nil {
		t.Fatal("not read after the first reading")
	}
	if _, cmd = m.readBatteryInfo(); cmd != nil {
		t.Error("read again straight away")
	}
	m.batteryInfoTried = time.Now().Add(-batteryInfoRetry)
	if _, cmd = m.readBatteryInfo(); cmd == nil {
		t.Error("not tried again after a failure")
	}
	next, _ := m.Update(batteryInfoMsg{battery: sungrow.Battery{CapacityKWh: 10}})
	if _, cmd = next.(model).readBatteryInfo(); cmd != nil {
		t.Error("read again after it succeeded")
	}
}

func TestListShowsAdvice(t *testing.T) {
	next, _ := showing(flowMetrics(8000, 2000, 1000, -5000)).Update(tea.WindowSizeMsg{Width: 60, Height: 20})
	if view := next.View(); !strings.Contains(view, "6.0 kW spare (75%)") {
		t.Errorf("no spare solar in the list:\n%s", view)
	}
}

func TestBatteryOutlookForgetsCommands(t *testing.T) {
	m := controlling(&fakeController{})
	m.battery.status.Session = &control.Session{}
	next, _ := m.Update(metricsMsg{m: flowMetrics(0, 500, 4500, 5000)})
	m = next.(model)
	m.battery.status.Session = nil
	if got := m.recentDischarge(time.Now()); got != 0 {
		t.Errorf("average = %v W straight after a command, want 0", got)
	}
	time.Sleep(time.Millisecond)
	next, _ = m.Update(metricsMsg{m: flowMetrics(0, 500, 0, 500)})
	if got := next.(model).recentDischarge(time.Now()); got != 500 {
		t.Errorf("average = %v W, want only what followed the command", got)
	}
}

func TestReadingsLeadToTheBatterySize(t *testing.T) {
	m := newModel(Source{Inverter: &sungrow.Reader{}}, config.Default())
	if _, cmd := m.Update(metricsMsg{m: flowMetrics(0, 0, 0, 0)}); cmd == nil {
		t.Error("the battery's size is never read")
	}
}

func TestDashboardSettingsAreUsed(t *testing.T) {
	cfg := config.Default()
	cfg.Dashboard = config.Dashboard{Morning: "05:45", ImportAlertW: 750}
	if m := newModel(Source{}, cfg); m.morning.Format("15:04") != "05:45" || m.importAlertW != 750 {
		t.Errorf("morning %v, import alert %v, want 05:45 and 750", m.morning, m.importAlertW)
	}
}

func TestBatteryFrameWarnsInTheEvening(t *testing.T) {
	m := using(flowMetrics(0, 5000, 0, 5000), at(18, 0))
	m.lastTook = math.MaxInt64 / 2 // keeps the fixed time live on any date
	l := m.layout()
	c := newCanvas(l.width, l.height)
	m.drawNode(c, l, battery, m.nodes()[battery])
	if corner := l.corner(battery); c[corner.y][corner.x].color != solarColor {
		t.Errorf("frame is %q, want %q", c[corner.y][corner.x].color, solarColor)
	}
}

// using shows a home that has drawn the same power for ten minutes, up to the given time.
func using(metrics sungrow.Metrics, now time.Time) model {
	m := showing(metrics)
	m.batteryInfo = sungrow.Battery{CapacityKWh: 30, FloorPercent: 5}
	m.lastUpdate = now
	m.history = steady(now.Add(-10*time.Minute), 10*time.Minute,
		[nodeCount]float64{metrics.PVPowerW, metrics.BatteryPowerW, metrics.GridPowerW, metrics.HomeLoadW})
	return m
}

func at(hour, minute int) time.Time {
	return time.Date(2026, 12, 17, hour, minute, 0, 0, time.Local)
}
