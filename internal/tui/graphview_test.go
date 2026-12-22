package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/jaseeey/sungrow-tui/internal/control"
)

func TestEachViewShowsOnlyItsOwnPower(t *testing.T) {
	h := steady(noon, 10*time.Minute, [nodeCount]float64{solar: 11000, home: 2000, battery: -22000, grid: 13000})
	for view, tc := range map[graphView]struct {
		legend, highest, lowest string
		colors                  []lipgloss.Color
	}{
		sunView:     {"● Solar   ● Home", "11 kW", "0", []lipgloss.Color{solarColor, homeColor}},
		batteryView: {"● Battery   ● Battery level   below 0: charging", "1 kW", "-22 kW", []lipgloss.Color{batteryColor, textColor}},
		gridView:    {"● Grid   below 0: exporting", "13 kW", "0", []lipgloss.Color{gridColor}},
		everything: {"● Solar   ● Battery   ● Grid   ● Home   ● Battery level", "24 kW", "-22 kW",
			[]lipgloss.Color{solarColor, batteryColor, gridColor, homeColor, textColor}},
	} {
		c := newCanvas(100, 30)
		drawGraph(c, 0, 30, h, 10*time.Minute, view, model{}.nodes())
		rows := strings.Split(c.String(), "\n")
		if got := strings.TrimSpace(rows[0]); !strings.HasPrefix(got, tc.legend) {
			t.Errorf("view %d: legend = %q, want %q", view, got, tc.legend)
		}
		highest, lowest := strings.TrimSpace(rows[2][:graphLabelWidth]), strings.TrimSpace(rows[28][:graphLabelWidth])
		if highest != tc.highest || lowest != tc.lowest {
			t.Errorf("view %d: from %q to %q, want %q to %q", view, lowest, highest, tc.lowest, tc.highest)
		}
		got := map[lipgloss.Color]bool{}
		for _, row := range c[2:29] {
			if at := row[50]; at.r > brailleBlank && at.r <= '⣿' {
				got[at.color] = true
			}
		}
		for _, color := range tc.colors {
			if !got[color] {
				t.Errorf("view %d: color %q is missing", view, color)
			}
		}
		if len(got) != len(tc.colors) {
			t.Errorf("view %d: %d colors, want %d", view, len(got), len(tc.colors))
		}
	}
}

func TestBatteryLevelUsesTheWholeBatteryView(t *testing.T) {
	h := steady(noon, 10*time.Minute, [nodeCount]float64{battery: -20000})
	for percent, want := range map[float64]int{100: 2, 0: 28} {
		for i := range h {
			h[i].percent = percent
		}
		c := newCanvas(100, 30)
		drawGraph(c, 0, 30, h, 10*time.Minute, batteryView, model{}.nodes())
		if at := c[want][50]; at.color != textColor || at.r <= brailleBlank {
			t.Errorf("%v%% is not on row %d, which has %q in %q", percent, want, at.r, at.color)
		}
	}
}

func TestClicksSwitchTheView(t *testing.T) {
	m := rampingDashboard(140)
	l := m.layout()
	row := strings.Split(m.View(), "\n")[l.graphTop()]
	click := func(m model, x, y int) model {
		next, _ := m.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
		return next.(model)
	}
	for view, v := range graphViews {
		before, _, isShown := strings.Cut(row, v.title)
		if got := click(m, len([]rune(before)), l.graphTop()); !isShown || got.graphView != graphView(view) || !got.marked.IsZero() {
			t.Errorf("the tab %q leads to view %d, marking %v, in %q", v.title, got.graphView, got.marked, row)
		}
	}
	for n, want := range map[node]graphView{solar: sunView, home: sunView, battery: batteryView, grid: gridView} {
		from := m
		from.graphView = everything
		if got := click(from, l.corner(n).x+1, l.corner(n).y+1).graphView; got != want {
			t.Errorf("the box of node %d leads to view %d, want %d", n, got, want)
		}
	}
	m.battery.panel = &panel{action: control.Charge}
	if got := click(m, l.corner(battery).x+1, l.corner(battery).y+1).graphView; got != sunView {
		t.Error("a click behind the battery panel switches the view")
	}
}

func TestKeySwitchesTheView(t *testing.T) {
	m := rampingDashboard(140)
	for view := range viewCount {
		if want := "[" + graphViews[view].title + "]"; !strings.Contains(m.View(), want) {
			t.Errorf("after %d presses: %q is not marked as chosen", view, want)
		}
		m = press(m, "v")
	}
	if m.graphView != sunView {
		t.Errorf("view %d after the last, want the first again", m.graphView)
	}
}

func TestTabsMakeWayForTheMarker(t *testing.T) {
	for width := flowMinWidth; width < 140; width++ {
		m := clicked(rampingDashboard(width), 40)
		if row := strings.Split(m.View(), "\n")[m.layout().graphTop()]; !strings.Contains(row, m.graphTitle()+" ") {
			t.Fatalf("width %d: the title is cut off in %q", width, row)
		}
	}
}
