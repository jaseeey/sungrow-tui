package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"sungrow-manager/internal/config"
	sg "sungrow-manager/internal/sungrow"
)

func flowMetrics(pv, load, export, battery float64) sg.Metrics {
	return sg.Metrics{
		PVPowerW: pv, HomeLoadW: load, ExportPowerW: export, BatteryPowerW: battery,
		Valid: map[string]bool{"pv_power_w": true, "home_load_w": true, "export_power_w": true, "battery_power_w": true},
	}
}

// flowLines reduces the diagram to "source power destination" lines without the arrows.
func flowLines(m sg.Metrics) string {
	var lines []string
	for _, line := range strings.Split(renderFlowDiagram(m), "\n") {
		line = strings.NewReplacer("═", "", "─", "", "▶", "").Replace(line)
		lines = append(lines, strings.Join(strings.Fields(line), " "))
	}
	return strings.Join(lines, "\n")
}

func TestFlowDiagram(t *testing.T) {
	for _, tc := range []struct {
		name string
		m    sg.Metrics
		want []string
	}{
		{"charging and exporting", flowMetrics(8000, 2000, 1000, -5000),
			[]string{"PV 2.0 kW Home", "PV 5.0 kW Battery", "PV 1.0 kW Grid"}},
		{"charging without export", flowMetrics(8000, 2000, 0, -6000),
			[]string{"PV 2.0 kW Home", "PV 6.0 kW Battery"}},
		{"night on battery", flowMetrics(0, 1500, 0, 1500),
			[]string{"PV 0 W Home", "Battery 1.5 kW Home"}},
		{"night on grid", flowMetrics(0, 1500, -1500, 0),
			[]string{"PV 0 W Home", "Grid 1.5 kW Home"}},
		{"battery topping up from grid", flowMetrics(1000, 2000, -4000, -3000),
			[]string{"PV 1.0 kW Home", "Grid 1.0 kW Home", "Grid 3.0 kW Battery"}},
		{"battery exporting", flowMetrics(0, 1000, 4000, 5000),
			[]string{"PV 0 W Home", "Battery 1.0 kW Home", "Battery 4.0 kW Grid"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, want := flowLines(tc.m), strings.Join(tc.want, "\n"); got != want {
				t.Errorf("got:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

func TestFlowDiagramEstimatesMissingBatteryPower(t *testing.T) {
	m := flowMetrics(8000, 2000, 1000, 0)
	delete(m.Valid, "battery_power_w")
	if got := flowLines(m); !strings.Contains(got, "PV 5.0 kW Battery") {
		t.Errorf("got:\n%s", got)
	}
}

func TestFlowDiagramNeedsReadings(t *testing.T) {
	if got := renderFlowDiagram(sg.Metrics{}); strings.Contains(got, "0 W") {
		t.Errorf("missing readings shown as zero:\n%s", got)
	}
}

func TestFormatPowerInline(t *testing.T) {
	for watts, want := range map[float64]string{-5000: "-5.0 kW", -20: "-20 W", 999: "999 W", 1500: "1.5 kW"} {
		if got := formatPowerInline(watts); got != want {
			t.Errorf("formatPowerInline(%v) = %q, want %q", watts, got, want)
		}
	}
}

func TestFailedReadIsNotShownAsZero(t *testing.T) {
	next, _ := NewModel(nil, config.Default()).Update(metricsMsg{err: errors.New("inverter offline")})
	view := next.View()
	if !strings.Contains(view, "inverter offline") || strings.Contains(view, "0 W") || strings.Contains(view, "0.0") {
		t.Errorf("view:\n%s", view)
	}
}

func TestFailedReadKeepsLastMetrics(t *testing.T) {
	var m tea.Model = NewModel(nil, config.Default())
	m, _ = m.Update(metricsMsg{m: flowMetrics(8000, 2000, 1000, -5000)})
	updated := m.(model).lastUpdate
	m, _ = m.Update(metricsMsg{err: errors.New("inverter offline")})
	if got := m.(model); got.metrics.PVPowerW != 8000 || got.lastUpdate != updated {
		t.Errorf("failed read changed the last good metrics: %+v", got.metrics)
	}
}

func TestPollsDoNotOverlap(t *testing.T) {
	var m tea.Model = NewModel(nil, config.Default())
	refresh := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")}
	if _, cmd := m.Update(refresh); cmd != nil {
		t.Error("refresh started a second read while the first was running")
	}
	m, cmd := m.Update(tickMsg(time.Now()))
	if cmd == nil {
		t.Error("a tick during a read must still schedule the next tick")
	}
	m, _ = m.Update(metricsMsg{})
	m, cmd = m.Update(refresh)
	if cmd == nil {
		t.Error("refresh should read once the previous read has finished")
	}
	if _, cmd := m.Update(refresh); cmd != nil {
		t.Error("second refresh overlapped the first")
	}
}
