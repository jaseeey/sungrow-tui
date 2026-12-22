package tui

import (
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/jaseeey/sungrow-tui/internal/config"
)

var noon = time.Date(2026, 12, 17, 12, 0, 0, 0, time.Local)

func TestGraphScale(t *testing.T) {
	rows := graphRows(steady(noon, 5*time.Minute, [nodeCount]float64{solar: 7600, home: 2000, battery: -2500, grid: -3100}))
	for y, want := range map[int]string{1: "8 kW", 10: "-6 kW"} {
		if got := strings.TrimSpace(string([]rune(rows[y])[:graphLabelWidth])); got != want {
			t.Errorf("label on row %d = %q, want %q", y, got, want)
		}
	}
	if last := rows[len(rows)-1]; !strings.Contains(last, "11:55") || !strings.Contains(last, "12:05") {
		t.Errorf("time row = %q, want 11:55 to 12:05", last)
	}
	columns, _ := plotted(rows)
	if columns[45] || !columns[55] || !columns[94] {
		t.Errorf("five of ten minutes should fill the right half, got columns %v", columns)
	}
}

func TestZeroKeepsItsLabelInAShortGraph(t *testing.T) {
	c := newCanvas(100, 7) // 4 rows of plot
	h := steady(noon, 5*time.Minute, [nodeCount]float64{solar: 8000, battery: -500})
	drawGraph(c, 0, 7, h, 10*time.Minute, everything, model{}.nodes())
	row := strings.Split(c.String(), "\n")[4]
	if got := strings.TrimSpace(string([]rune(row)[:graphLabelWidth])); got != "0" {
		t.Errorf("label beside 0%% = %q, want \"0\":\n%s", got, c)
	}
}

func TestGraphPutsTheHomeInFrontOfItsSources(t *testing.T) {
	for _, tc := range []struct {
		name  string
		watts [nodeCount]float64
		want  map[int]lipgloss.Color // by kilowatts, in the middle of the row
	}{
		{"spare solar", [nodeCount]float64{solar: 11700, home: 4000, battery: -2000, grid: -5000},
			map[int]lipgloss.Color{11: solarColor, 4: solarColor, 3: homeColor, 0: homeColor, -1: batteryColor,
				-2: batteryColor, -3: gridColor, -7: gridColor}},
		{"battery helps", [nodeCount]float64{solar: 5000, home: 8000, battery: 3000},
			map[int]lipgloss.Color{7: homeColor, 5: homeColor, 4: homeColor, 0: homeColor}},
		{"battery exports", [nodeCount]float64{solar: 3000, home: 2000, battery: 6000, grid: -7000},
			map[int]lipgloss.Color{0: homeColor, 1: homeColor, 2: solarColor, 3: batteryColor, 8: batteryColor, -1: gridColor}},
		{"small load", [nodeCount]float64{solar: 10000, home: 300, grid: -7700},
			map[int]lipgloss.Color{0: homeColor, 1: solarColor}},
		{"no reading of the home", [nodeCount]float64{solar: 3000, home: math.NaN()},
			map[int]lipgloss.Color{0: solarColor, 2: solarColor}},
	} {
		// A row of cells for every kilowatt from 12 to -8.
		p := plot{cells: newCanvas(20, 20), low: -8, high: 12, zero: 47, perDot: 0.25}
		var power [nodeCount][]float64
		for n := range power {
			power[n] = slices.Repeat([]float64{tc.watts[n] / 1000}, 40)
		}
		p.fill(power, model{}.nodes())
		for kilowatts, want := range tc.want {
			if got := p.cells[11-kilowatts][10]; got.r <= brailleBlank || got.color != want {
				t.Errorf("%s: from %d kW is %q in color %q, want color %q", tc.name, kilowatts, got.r, got.color, want)
			}
		}
	}
}

func TestGraphHasRoomForTheStack(t *testing.T) {
	h := steady(noon, 10*time.Minute, [nodeCount]float64{solar: 3000, battery: 2500, grid: 4000, home: 9000})
	if p := newPlot(40, 10, h, 10*time.Minute); p.high != 10 || p.low != 0 {
		t.Errorf("from %v to %v kW, want 0 to 10 for 9.5 kW in all", p.low, p.high)
	}
	h = steady(noon, 10*time.Minute, [nodeCount]float64{solar: 9000, battery: -2500, grid: -4000, home: 2000})
	if p := newPlot(40, 10, h, 10*time.Minute); p.high != 9 || p.low != -7 {
		t.Errorf("from %v to %v kW, want -7 to 9 for 6.5 kW of charging and exporting", p.low, p.high)
	}
}

func TestGraphAlwaysShowsTheHome(t *testing.T) {
	for _, watts := range [][nodeCount]float64{
		{solar: 8000, home: 800, battery: -4500, grid: -3000}, {solar: 100, home: 900, battery: 900},
	} {
		h := steady(noon, 10*time.Minute, watts)
		for height := 10; height < 40; height++ { // from where 800 W is more than one dot
			c := newCanvas(100, height)
			drawGraph(c, 0, height, h, 10*time.Minute, everything, model{}.nodes())
			isShown := false
			for _, row := range c[2 : height-1] {
				isShown = isShown || row[50].color == homeColor
			}
			if !isShown {
				t.Errorf("%v: home use is not on a graph of %d rows", watts, height)
			}
		}
	}
}

func TestGraphHasGuides(t *testing.T) {
	h := steady(noon, 5*time.Minute, [nodeCount]float64{solar: 11500, battery: -5500})
	for height, want := range map[int][]string{
		7:  {"12 kW", "0", "-6 kW"},
		21: {"12 kW", "10 kW", "5 kW", "0", "-6 kW"}, // -5 kW is too close to the end
		57: {"12 kW", "10 kW", "8 kW", "6 kW", "4 kW", "2 kW", "0", "-2 kW", "-4 kW", "-6 kW"},
	} {
		c := newCanvas(100, height)
		drawGraph(c, 0, height, h, 10*time.Minute, everything, model{}.nodes())
		var labels []string
		for _, row := range strings.Split(c.String(), "\n")[2 : height-1] {
			cells := []rune(row)
			label := strings.TrimSpace(string(cells[:graphLabelWidth]))
			if label == "" {
				continue
			}
			labels = append(labels, label)
			isGuide := label != "0" && len(labels) > 1 && label != want[len(want)-1]
			if got := cells[graphLabelWidth+10] == '┈'; got != isGuide {
				t.Errorf("%d rows: guide beside %q = %v, want %v", height, label, got, isGuide)
			}
		}
		if !slices.Equal(labels, want) {
			t.Errorf("%d rows: labels = %q, want %q", height, labels, want)
		}
	}
}

func TestGraphShowsBatteryLevel(t *testing.T) {
	for percent, want := range map[float64]int{100: 0, 40: 5, 6000: 0} {
		h := steady(noon, time.Minute, [nodeCount]float64{})
		for i := range h {
			h[i].percent = percent
		}
		rows := graphRows(h)
		if _, lines := plotted(rows); !lines[want] {
			t.Errorf("%v%% is on rows %v, want %d", percent, lines, want)
		}
		if !strings.Contains(rows[1], " 100%") || !strings.Contains(rows[10], " 0%") {
			t.Errorf("right axis: %q and %q, want 100%% and 0%%", rows[1], rows[10])
		}
	}
}

func TestGraphJoinsSlowReadingsAndBreaksAtFailures(t *testing.T) {
	watts := [nodeCount]float64{1000, 1000, 1000, 1000}
	h := history{{at: noon, watts: watts, percent: 50}, {at: noon.Add(5 * time.Minute), watts: watts, percent: 50}}
	if columns, _ := plotted(graphRows(h)); !columns[70] {
		t.Error("readings five minutes apart are not joined")
	}
	h = history{h[0], missed(noon.Add(2 * time.Minute)), h[1]}
	if columns, _ := plotted(graphRows(h)); columns[70] || !columns[94] || len(columns) != 2 {
		t.Errorf("want one point either side of the failure, got columns %v", columns)
	}
}

func TestGraphRollsToTheLeft(t *testing.T) {
	var h history
	// One spike in twelve minutes of steady readings.
	for at := noon; !at.After(noon.Add(12 * time.Minute)); at = at.Add(2 * time.Second) {
		watts := [nodeCount]float64{solar: 1000}
		if at.Equal(noon.Add(time.Minute)) {
			watts[solar] = 8000
		}
		h = h.add(sample{at: at, watts: watts}, time.Minute, 10*time.Minute)
		rows := graphRows(h)
		columns, _ := plotted(rows)
		if !columns[94] {
			t.Fatalf("the newest reading at %v is not at the right edge", at)
		}
		hasSpike := strings.Contains(rows[1], "8 kW")
		age := at.Sub(noon.Add(time.Minute))
		// One older reading anchors the left edge.
		if hasSpike != (age >= 0 && age <= 10*time.Minute+2*time.Second) {
			t.Fatalf("spike shown = %v when it is %v old", hasSpike, age)
		}
	}
	if columns, _ := plotted(graphRows(h)); !columns[graphLabelWidth] {
		t.Error("a full graph does not reach the left edge")
	}
}

// The shape must move as a whole. If samples changed columns relative to each other the graph would shimmer.
func TestGraphKeepsItsShapeWhileRolling(t *testing.T) {
	var h history
	for i := range 400 {
		watts := [nodeCount]float64{solar: float64(1000 + i*i*37%7000)}
		h = append(h, sample{at: noon.Add(time.Duration(i) * 2 * time.Second), watts: watts, percent: 50})
	}
	solarAt := func(h history) []float64 {
		return newPlot(88, 10, h, 10*time.Minute).series(h, func(s sample) float64 { return s.watts[solar] })
	}
	before, after := solarAt(h[:350]), solarAt(h[:360])
	const moved = 6 // 20 seconds at 3.4 seconds for each of the 176 columns of dots, from this starting point
	for x := moved + 1; x < len(before)-1; x++ {
		if before[x] != after[x-moved] {
			t.Fatalf("column %d was %v and is now %v", x, before[x], after[x-moved])
		}
	}
}

func TestGraphWindow(t *testing.T) {
	for interval, want := range map[time.Duration]time.Duration{2 * time.Second: 10 * time.Minute, time.Minute: time.Hour} {
		if got := (model{interval: interval}).liveWindow(); got != want {
			t.Errorf("window for a reading every %v = %v, want %v", interval, got, want)
		}
	}
}

func TestHistoryRecordsReadings(t *testing.T) {
	var m tea.Model = newModel(Source{}, config.Default())
	m, _ = m.Update(metricsMsg{err: errors.New("offline")})
	if got := len(m.(model).history); got != 0 {
		t.Errorf("a failure before the first reading left %d samples", got)
	}
	m, _ = m.Update(metricsMsg{m: flowMetrics(8000, 2000, 1000, -5000)})
	partial := flowMetrics(8000, 2000, 1000, 0)
	delete(partial.Valid, "battery_power_w")
	m, _ = m.Update(metricsMsg{m: partial})
	m, _ = m.Update(metricsMsg{err: errors.New("offline")})
	h := m.(model).history
	if len(h) != 3 {
		t.Fatalf("history has %d samples, want 3", len(h))
	}
	if want := [nodeCount]float64{solar: 8000, battery: -5000, grid: -1000, home: 2000}; h[0].watts != want {
		t.Errorf("first sample = %v, want %v", h[0].watts, want)
	}
	if h[0].percent != 75.6 || !math.IsNaN(h[2].percent) {
		t.Errorf("battery levels = %v, %v, want 75.6 and NaN", h[0].percent, h[2].percent)
	}
	if !math.IsNaN(h[1].watts[battery]) || h[1].watts[solar] != 8000 {
		t.Errorf("missing battery power should be NaN: %v", h[1].watts)
	}
	if !math.IsNaN(h[2].watts[solar]) {
		t.Errorf("failed read should be NaN: %v", h[2].watts)
	}
}

func TestHistoryBreaksAfterALongSilence(t *testing.T) {
	watts := [nodeCount]float64{1, 1, 1, 1}
	later := sample{at: noon.Add(10 * time.Second), watts: watts, percent: 50}
	h := history{{at: noon, watts: watts, percent: 50}}.add(later, 12*time.Second, 10*time.Minute)
	if len(h) != 2 {
		t.Errorf("on-time reading gave %d samples, want 2", len(h))
	}
	h = h.add(sample{at: noon.Add(time.Hour), watts: watts, percent: 50}, 12*time.Second, 2*time.Hour)
	if len(h) != 4 || !math.IsNaN(h[2].watts[solar]) {
		t.Errorf("no break after an hour without readings: %v", h)
	}
}

func TestGraphShowsSleepAsAGap(t *testing.T) {
	watts := [nodeCount]float64{1000, 1000, 1000, 1000}
	var h history
	for _, minute := range []time.Duration{0, 2, 8} {
		h = h.add(sample{at: noon.Add(minute * time.Minute), watts: watts, percent: 50}, 3*time.Minute, 10*time.Minute)
	}
	columns, _ := plotted(graphRows(h))
	if !columns[30] || columns[60] || !columns[94] {
		t.Errorf("want minutes 0 to 2 joined and 2 to 8 blank, got columns %v", columns)
	}
}

// plotted returns the columns and rows of the plot that hold part of a line.
func plotted(rows []string) (columns, lines map[int]bool) {
	columns, lines = map[int]bool{}, map[int]bool{}
	for y, row := range rows[1 : len(rows)-1] {
		for x, r := range []rune(row) {
			if r > brailleBlank && r <= '⣿' {
				columns[x], lines[y] = true, true
			}
		}
	}
	return columns, lines
}

func TestHistorySurvivesTheClockMovingBack(t *testing.T) {
	h := steady(noon, time.Minute, [nodeCount]float64{}).add(missed(noon.Add(30*time.Second)), time.Minute, 10*time.Minute)
	if last := h[len(h)-2].at; !last.Before(noon.Add(30 * time.Second)) {
		t.Errorf("a sample from %v was kept before one from 12:00:30", last)
	}
	h = h.add(sample{at: noon.Add(-time.Hour), watts: [nodeCount]float64{}, percent: 50}, time.Minute, 10*time.Minute)
	if len(h) != 1 {
		t.Errorf("want only the new sample, got %d", len(h))
	}
	graphRows(h)
}

// graphRows draws a 100-column graph with a 10-row plot and returns its legend, plot and time rows.
func graphRows(h history) []string {
	c := newCanvas(100, 13)
	drawGraph(c, 0, 13, h, 10*time.Minute, everything, model{}.nodes())
	rows := strings.Split(c.String(), "\n")
	return append(rows[:1], rows[2:]...) // without the margin under the legend
}

func TestHistoryUsesTheWallClock(t *testing.T) {
	h := showing(flowMetrics(8000, 2000, 1000, -5000)).history
	if strings.Contains(h[0].at.String(), "m=") {
		t.Error("the monotonic clock stops during sleep, which would hide the gap")
	}
}

func TestUnreadBatteryLevelIsNotZero(t *testing.T) {
	metrics := flowMetrics(8000, 2000, 1000, -5000)
	delete(metrics.Valid, "battery_soc_percent")
	if got := showing(metrics).history[0].percent; !math.IsNaN(got) {
		t.Errorf("battery level = %v, want NaN", got)
	}
}

func TestGraphKeepsTheZeroLineAndBatteryLevelClear(t *testing.T) {
	h := steady(noon, 10*time.Minute, [nodeCount]float64{solar: 8000, home: 8000})
	c := newCanvas(100, 13)
	drawGraph(c, 0, 13, h, 10*time.Minute, everything, model{}.nodes())
	if got := c[6][50]; got.color != textColor || got.r <= brailleBlank || got.r == '⣿' {
		t.Errorf("battery level is hidden behind solar: %q in %q", got.r, got.color)
	}
	h = steady(noon, 10*time.Minute, [nodeCount]float64{})
	drawGraph(c, 0, 13, h, 10*time.Minute, everything, model{}.nodes())
	if got := c[11][50]; got != (cell{'─', dimColor}) {
		t.Errorf("idle power covers the zero line: %q in %q", got.r, got.color)
	}
}

func TestGraphLegendHasAMargin(t *testing.T) {
	c := newCanvas(100, 13)
	drawGraph(c, 0, 13, steady(noon, 10*time.Minute, [nodeCount]float64{solar: 8000}), 10*time.Minute, everything, model{}.nodes())
	if row := strings.Split(c.String(), "\n")[1]; strings.TrimSpace(row) != "" {
		t.Errorf("row under the legend = %q, want it blank", row)
	}
}

func TestGraphLegend(t *testing.T) {
	want := "● Solar   ● Battery   ● Grid   ● Home   ● Battery level   below 0: charging, exporting"
	m := newModel(Source{}, config.Default())
	m.graphView = everything
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: graphMinWindowHeight})
	if view := next.View(); !strings.Contains(view, want) {
		t.Errorf("before the first reading:\n%s", view)
	}
}

func TestGraphNeedsRoom(t *testing.T) {
	for height, want := range map[int]bool{24: false, graphMinWindowHeight - 1: false, graphMinWindowHeight: true, 60: true} {
		next, _ := showing(flowMetrics(8000, 2000, 1000, -5000)).Update(tea.WindowSizeMsg{Width: 100, Height: height})
		if got := strings.Contains(next.View(), "● Solar"); got != want {
			t.Errorf("graph shown at height %d = %v, want %v", height, got, want)
		}
	}
}

func BenchmarkGraph(b *testing.B) {
	h := steady(noon, 10*time.Minute, [nodeCount]float64{8000, -3000, -2000, 3000})
	for b.Loop() {
		drawGraph(newCanvas(200, 20), 0, 20, h, 10*time.Minute, everything, model{}.nodes())
	}
}

func steady(from time.Time, length time.Duration, watts [nodeCount]float64) history {
	var h history
	for at := from; !at.After(from.Add(length)); at = at.Add(2 * time.Second) {
		h = append(h, sample{at: at, watts: watts, percent: 50})
	}
	return h
}

func TestColorsStayOnTheirSideOfZero(t *testing.T) {
	nodes := showing(flowMetrics(0, 0, 0, 0)).nodes()
	colors := map[lipgloss.Color]node{}
	for n, v := range nodes {
		colors[v.color] = node(n)
	}
	for _, watts := range [][nodeCount]float64{
		{3000, -2500, 0, 500}, {3000, 0, -2500, 500}, {9000, -500, -7000, 1500}, {500, 2500, 0, 3000}, {13000, -300, -12000, 400},
	} {
		for height := 4; height <= 30; height++ {
			h := steady(at(12, 0), 10*time.Minute, watts)
			p := newPlot(40, height, h, 10*time.Minute)
			var power [nodeCount][]float64
			for n := range power {
				power[n] = p.series(h, func(s sample) float64 { return s.watts[n] / 1000 })
			}
			p.fill(power, nodes)
			zero := p.row(0)
			for y, row := range p.cells {
				for _, c := range row {
					n, isArea := colors[c.color]
					if c.r == ' ' || !isArea {
						continue
					}
					isAbove, isBelow := 4*y <= zero, 4*y+3 > zero
					if isAbove && isBelow || watts[n] > 0 && isBelow || watts[n] < 0 && isAbove {
						t.Fatalf("%v, %d rows: row %d has the color of node %d on the wrong side of zero", watts, height, y, n)
					}
				}
			}
		}
	}
}
