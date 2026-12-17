package tui

import (
	"slices"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func TestSourcesOfEachLine(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		pv, load, export, battery float64
		line                      node
		want                      [nodeCount]float64 // watts from each source
	}{
		{"solar covers everything: home", 8000, 2000, 1000, -5000, home, [nodeCount]float64{solar: 2000}},
		{"solar covers everything: battery", 8000, 2000, 1000, -5000, battery, [nodeCount]float64{solar: 5000}},
		{"solar covers everything: grid", 8000, 2000, 1000, -5000, grid, [nodeCount]float64{solar: 1000}},
		{"battery supplies home and grid: home", 0, 1000, 4000, 5000, home, [nodeCount]float64{battery: 1000}},
		{"battery supplies home and grid: grid", 0, 1000, 4000, 5000, grid, [nodeCount]float64{battery: 4000}},
		{"solar and battery export: home", 3000, 1000, 4000, 2000, home, [nodeCount]float64{solar: 1000}},
		{"solar and battery export: grid", 3000, 1000, 4000, 2000, grid, [nodeCount]float64{solar: 2000, battery: 2000}},
		{"all three supply home", 1000, 4000, -2000, 1000, home, [nodeCount]float64{solar: 1000, battery: 1000, grid: 2000}},
		{"solar and grid charge the battery", 3000, 1000, -2000, -4000, battery, [nodeCount]float64{solar: 2000, grid: 2000}},
		{"loss is not blamed on an idle grid", 3000, 3100, -20, 0, home, [nodeCount]float64{solar: 3000}},
	} {
		got := sourcesOf(tc.line, showing(flowMetrics(tc.pv, tc.load, tc.export, tc.battery)).nodes())
		if got != tc.want {
			t.Errorf("%s = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestArrowPatternFollowsTheShares(t *testing.T) {
	for _, tc := range []struct {
		watts [nodeCount]float64
		want  [nodeCount]int
	}{
		{[nodeCount]float64{solar: 800}, [nodeCount]int{solar: 10}},
		{[nodeCount]float64{solar: 3000, battery: 3000}, [nodeCount]int{solar: 5, battery: 5}},
		{[nodeCount]float64{solar: 7000, battery: 2000, grid: 1000}, [nodeCount]int{solar: 7, battery: 2, grid: 1}},
		{[nodeCount]float64{solar: 9900, grid: 100}, [nodeCount]int{solar: 10}},
	} {
		var got [nodeCount]int
		for _, source := range arrowPattern(tc.watts, home) {
			got[source]++
		}
		if got != tc.want {
			t.Errorf("pattern for %v has %v, want %v", tc.watts, got, tc.want)
		}
	}
	even := arrowPattern([nodeCount]float64{solar: 3000, battery: 3000}, home)
	for i := 1; i < len(even); i++ {
		if even[i] == even[i-1] {
			t.Fatalf("equal shares should alternate, got %v", even)
		}
	}
	if unknown := arrowPattern([nodeCount]float64{}, home); unknown[0] != home {
		t.Errorf("without a known source the line should keep its own color, got %v", unknown)
	}
}

// lineColors returns the color of every arrow on a line, outermost first.
func lineColors(m model, n node) []lipgloss.Color {
	l := m.layout()
	c := newCanvas(l.width, l.height)
	m.drawLine(c, l, n, m.nodes())
	var colors []lipgloss.Color
	for _, i := range arrows(m, n) {
		p := l.linePath(n)[i]
		colors = append(colors, c[p.y][p.x].color)
	}
	return colors
}

func TestBatteryPowerIsGreenAllTheWayToTheGrid(t *testing.T) {
	next, _ := showing(flowMetrics(0, 1000, 4000, 5000)).Update(tea.WindowSizeMsg{Width: 252, Height: 92})
	m := next.(model)
	for _, n := range []node{battery, grid, home} {
		for _, color := range lineColors(m, n) {
			if color != batteryColor {
				t.Errorf("line %d has an arrow in %q", n, color)
			}
		}
	}
}

func TestArrowsKeepTheirColorAsTheyMove(t *testing.T) {
	next, _ := showing(flowMetrics(3000, 1000, 4000, 2000)).Update(tea.WindowSizeMsg{Width: 252, Height: 92})
	m := next.(model)
	for step := range phaseCycle {
		m.phase[grid] = float64(step)
		before, start := lineColors(m, grid), arrows(m, grid)[0]
		m.phase[grid] = float64((step + 1) % phaseCycle)
		after := lineColors(m, grid)
		if start == len(m.layout().linePath(grid))-1 || start == 0 {
			before = before[1:] // the first arrow has reached the grid
		}
		count := min(len(before), len(after)) - 1
		if !slices.Equal(before[:count], after[:count]) {
			t.Fatalf("step %d: colors %v became %v", step, before, after)
		}
		if !slices.Contains(after, solarColor) || !slices.Contains(after, batteryColor) {
			t.Fatalf("step %d: want solar and battery arrows, got %v", step, after)
		}
	}
}
