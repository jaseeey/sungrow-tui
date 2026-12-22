package tui

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/jaseeey/sungrow-tui/internal/forecast"
)

const (
	graphMinHeight = 10 // a blank row, then a box with the legend, a blank row, four rows of plot and the times
	// The extra rows are blank ones above the toolbar and above the keys.
	graphMinWindowHeight = flowMinHeight + graphMinHeight + 2
	graphLabelWidth      = 7 // for power, on the left
	graphPercentWidth    = 5 // for the battery level, on the right
)

const brailleBlank = '\u2800' // the dots are bits added to this

// sample is one reading as drawn on the graph, with NaN for values that could not be read. Home use counts up from
// zero, the battery is negative when charging and the grid is negative when exporting.
type sample struct {
	at      time.Time
	watts   [nodeCount]float64
	percent float64           // battery level
	weather *forecast.Current // nil when it is not known
}

// history holds the samples on the graph, oldest first.
type history []sample

// add appends a sample, marking a break when nothing was recorded for longer than maxGap, such as while the computer
// was asleep, and drops samples that are too old to show, or later than s because the clock was set back.
func (h history) add(s sample, maxGap, window time.Duration) history {
	for len(h) > 0 && !h[len(h)-1].at.Before(s.at) {
		h = h[:len(h)-1]
	}
	if len(h) > 0 && s.at.Sub(h[len(h)-1].at) > maxGap {
		h = append(h, missed(s.at))
	}
	h = append(h, s)
	for len(h) > 1 && s.at.Sub(h[1].at) > window { // keeps one older sample, so the line reaches the left edge
		h = h[1:]
	}
	return h
}

func (m model) record() model {
	if m.lastErr != nil && len(m.history) == 0 {
		return m
	}
	s := missed(time.Now().Round(0)) // Round drops the monotonic clock, which stops while the computer sleeps
	if m.lastErr == nil {
		for n, v := range m.nodes() {
			if m.metrics.Valid[v.field] {
				s.watts[n] = v.flow
			}
		}
		s.watts[home] = -s.watts[home]
		m.trend = m.trend.add(s.at, s.watts[solar], s.watts[home])
		if m.metrics.Valid["battery_soc_percent"] {
			s.percent = m.metrics.BatterySOCPercent
		}
	}
	s.weather = m.weatherNow()
	if m.isBatteryControlled() {
		m.lastControlled = s.at
	}
	m.history = m.history.add(s, m.staleAfter(), m.liveWindow())
	return m
}

func missed(at time.Time) sample {
	s := sample{at: at, percent: math.NaN()}
	for n := range s.watts {
		s.watts[n] = math.NaN()
	}
	return s
}

// liveWindow is the time that the live graph spans, with room for a useful number of readings when they are far apart.
func (m model) liveWindow() time.Duration {
	return max(10*time.Minute, 60*m.interval)
}

// drawHistory draws the graph in a box.
func (m model) drawHistory(c canvas, l layout) {
	corner, height := point{0, l.graphTop()}, l.graphHeight-1
	h, window, _ := m.graphed()
	title := m.graphTitle()
	c.box(corner, l.width, height, title, textColor, dimColor)
	m.drawTabs(c, l, title)
	top := 0
	if height >= 14 {
		top = 1 // a blank row above the legend, when the plot can spare it
	}
	inside := c.inside(corner, l.width, height)
	drawGraph(inside, top, height-2-top, h, window, m.graphView, m.nodes())
	if p, isShown := m.shownPlot(); isShown {
		if marker, isMarked := p.marker(m.marked); isMarked {
			drawMarked(inside, top, height-2-top, marker, h, window, m.nodes())
		}
	}
}

// graphTitle is the time that the graph spans, and the time and weather of the marker when there is one.
func (m model) graphTitle() string {
	h, _, title := m.graphed()
	p, isShown := m.shownPlot()
	if !isShown {
		return title
	}
	if marker, isMarked := p.marker(m.marked); isMarked {
		title += " · " + p.span(marker)
		if weather := weatherText(p.weather(marker, h)); weather != "" {
			title += " · " + weather
		}
	}
	return title
}

// drawGraph draws a legend, the plot and its times in the given rows of the canvas.
func drawGraph(
	c canvas, top, height int, h history, window time.Duration, view graphView, nodes [nodeCount]nodeView,
) {
	drawLegend(c, top, view, nodes)
	if len(h) == 0 {
		return
	}
	h = view.of(h)
	p := newPlot(len(c[0])-graphLabelWidth-graphPercentWidth, height-3, h, window)
	var power [nodeCount][]float64
	for n := range power {
		power[n] = p.series(h, func(s sample) float64 { return s.watts[n] / 1000 })
	}
	p.fill(power, nodes)
	if graphViews[view].hasLevel {
		empty := 0.0 // the power that 0% is drawn level with, as 100% is with the highest
		if view == batteryView {
			empty = p.low
		}
		p.overlay(p.series(h, func(s sample) float64 { return empty + min(max(s.percent, 0), 100)/100*(p.high-empty) }))
		right := graphLabelWidth + len(p.cells[0]) + 1
		c.text(right, top+2+p.row(p.high)/4, "100%", dimColor)
		c.text(right, top+2+p.row(empty)/4, "0%", dimColor)
	}
	p.draw(c, top+2)
	drawTimes(c, top+height-1, p)
}

func drawLegend(c canvas, y int, view graphView, nodes [nodeCount]nodeView) {
	x := graphLabelWidth
	for _, n := range graphViews[view].nodes {
		v := nodes[n]
		c.text(x, y, "●", v.color)
		c.text(x+2, y, v.title, dimColor)
		x += len(v.title) + 5
	}
	if graphViews[view].hasLevel {
		level := "Battery level"
		c.text(x, y, "●", textColor)
		c.text(x+2, y, level, dimColor)
		x += len(level) + 5
	}
	drawSignHint(c, x, y, view)
}

// drawSignHint explains negative power when there is room.
func drawSignHint(c canvas, x, y int, view graphView) {
	if hint := graphViews[view].hint; x+len(hint) <= len(c[y]) {
		c.text(x, y, hint, dimColor)
	}
}

func drawTimes(c canvas, y int, p plot) {
	clock := "15:04"
	if p.window >= 24*time.Hour {
		clock = "Mon 15:04"
	}
	for i := range 3 {
		x := graphLabelWidth + i*(len(p.cells[0])-len(clock))/2
		c.text(x, y, p.start.Add(p.window*time.Duration(i)/2).Format(clock), dimColor)
	}
}

// plot draws with braille characters, which split every cell into two columns and four rows of dots.
type plot struct {
	cells     [][]cell
	low, high float64 // whole kilowatts, always including zero
	zero      int     // the row of dots for zero, at the bottom of a cell, so that none has power on both sides
	perDot    float64 // kilowatts
	start     time.Time
	window    time.Duration
	columns   []int // the column of dots that each sample falls in, negative when it has left the graph
	perColumn time.Duration
	offset    int64 // columns are counted on a fixed grid in time, and this many come before the graph
}

// newPlot scales a plot to the samples, with the newest at the right edge.
func newPlot(width, height int, h history, window time.Duration) plot {
	latest := h[len(h)-1].at
	p := plot{cells: newCanvas(width, height), high: 1, start: latest.Add(-window), window: window}
	p.perColumn = window / time.Duration(2*width)
	p.offset = latest.UnixNano()/int64(p.perColumn) - int64(2*width) + 1 // so that the graph moves without changing shape
	p.columns = make([]int, len(h))
	for i, s := range h {
		p.columns[i] = p.column(s.at)
		var supplied, stored float64
		for _, watts := range s.watts[:home] {
			if !math.IsNaN(watts) {
				supplied, stored = supplied+max(watts, 0), stored+min(watts, 0)
			}
		}
		p.low = min(p.low, math.Floor(stored/1000))
		p.high = max(p.high, math.Ceil(supplied/1000))
		if watts := s.watts[home]; !math.IsNaN(watts) {
			p.high = max(p.high, math.Ceil(watts/1000))
		}
	}
	p.scale()
	return p
}

// scale gives the positive and the negative side whole rows of cells, such that the power takes up the most room.
func (p *plot) scale() {
	p.zero, p.perDot = 4*len(p.cells)-1, p.high/float64(4*len(p.cells)-1)
	if p.low == 0 {
		return
	}
	p.perDot = math.Inf(1)
	for above := 1; above < len(p.cells); above++ {
		perDot := max(p.high/float64(4*above-1), -p.low/float64(4*(len(p.cells)-above)))
		if perDot < p.perDot {
			p.zero, p.perDot = 4*above-1, perDot
		}
	}
}

// column is the column of dots that a time falls in, which may be outside the graph.
func (p plot) column(at time.Time) int {
	return int(at.UnixNano()/int64(p.perColumn) - p.offset)
}

// from is when a column of dots starts.
func (p plot) from(x int) time.Time {
	return time.Unix(0, (int64(x)+p.offset)*int64(p.perColumn))
}

// series has a value for every column of dots: the average of the samples in it, or a point on the way to the next one.
// Columns before the first sample, after the last and around failed readings are NaN.
func (p plot) series(h history, value func(sample) float64) []float64 {
	out := make([]float64, 2*len(p.cells[0]))
	for x := range out {
		out[x] = math.NaN()
	}
	last, previous, isJoined := 0, 0.0, false
	for i := 0; i < len(h); {
		x, sum, count, hasFailed := p.columns[i], 0.0, 0, false
		for ; i < len(h) && p.columns[i] == x; i++ {
			v := value(h[i])
			hasFailed = math.IsNaN(v)
			if hasFailed && count == 0 {
				isJoined = false // a failure before this column's first value breaks the line from the left
			}
			if !hasFailed {
				sum += v
				count++
			}
		}
		if count == 0 {
			continue
		}
		average := sum / float64(count)
		if !isJoined {
			last, previous = x, average
		}
		for at := max(last, 0); at < x; at++ {
			out[at] = previous + (average-previous)*float64(at-last)/float64(x-last)
		}
		if x >= 0 {
			out[x] = average
		}
		last, previous, isJoined = x, average, !hasFailed
	}
	return out
}

// fill stacks what supplies the home above zero, and what charges the battery or is exported below it. What the home
// uses is in front, so only what it leaves over can be seen above it.
func (p plot) fill(power [nodeCount][]float64, nodes [nodeCount]nodeView) {
	width := len(p.cells[0])
	dots := make([][nodeCount]int, len(p.cells)*width) // of each node in every cell
	draw := func(n node, x, from, to int) {
		for y := from; y <= to; y++ {
			p.dot(x, y)
			dots[y/4*width+x/2][n]++
		}
	}
	for x := range power[solar] {
		top := p.zero + 1 // of the home
		if used := power[home][x]; used > 0 && p.row(used) < p.zero {
			top = p.row(used)
			draw(home, x, top, p.zero)
		}
		above, below := stacked{edge: p.zero + 1}, stacked{edge: p.zero}
		for _, n := range []node{solar, battery, grid} {
			kilowatts := power[n][x]
			if kilowatts > 0 {
				above.total += kilowatts
				if edge := p.row(above.total); edge < p.zero {
					draw(n, x, edge, min(above.edge, top)-1)
					above.edge = edge
				}
			} else if kilowatts < 0 {
				below.total += kilowatts
				edge := p.row(below.total)
				draw(n, x, below.edge+1, edge)
				below.edge = edge
			}
		}
	}
	for i, count := range dots { // a cell has only one color
		if i/width == p.zero/4 {
			count[home] *= 9 // or a small load, which has no other cell to be seen in, could be hidden
		}
		if most := slices.Max(count[:]); most > 0 {
			p.cells[i/width][i%width].color = nodes[slices.Index(count[:], most)].color
		}
	}
}

// stacked is how far a stack has come, and its last row of dots.
type stacked struct {
	total float64
	edge  int
}

// overlay draws a line that replaces the areas in its cells, which have only one color. It leaves the zero line clear.
func (p plot) overlay(values []float64) {
	top := p
	top.cells = newCanvas(len(p.cells[0]), len(p.cells))
	top.line(values)
	for y, row := range top.cells {
		for x, at := range row {
			if at.r != ' ' {
				p.cells[y][x] = at
			}
		}
	}
}

func (p plot) line(values []float64) {
	for x, v := range values {
		if math.IsNaN(v) {
			continue
		}
		y, zero := p.row(v), p.row(0)
		from := y
		if x > 0 && !math.IsNaN(values[x-1]) {
			from = p.row(values[x-1])
		}
		for ; from != y; from += cmp.Compare(y, from) {
			p.dot(x, from)
		}
		if y != zero {
			p.dot(x, y)
		}
	}
}

func (p plot) dot(x, y int) {
	bits := [4][2]rune{{0x01, 0x08}, {0x02, 0x10}, {0x04, 0x20}, {0x40, 0x80}}
	at := &p.cells[y/4][x/2]
	if at.r == ' ' {
		at.r = brailleBlank
	}
	at.r |= bits[y%4][x%2]
	at.color = textColor
}

func (p plot) draw(c canvas, top int) {
	zero, labels := p.row(0)/4, p.labels()
	for y, row := range p.cells {
		label := labels[y]
		c.text(graphLabelWidth-1-utf8.RuneCountInString(label), top+y, label, dimColor)
		for x, at := range row {
			switch {
			case at.r == ' ' && y == zero:
				at = cell{'─', dimColor}
			case at.r == ' ' && label != "" && y != p.row(p.high)/4 && y != p.row(p.low)/4:
				at = cell{'┈', dimColor}
			}
			c[top+y][graphLabelWidth+x] = at
		}
	}
}

// labels has the highest and lowest power and zero by row, with round powers in between where there is room.
func (p plot) labels() map[int]string {
	const apart = 3 // rows
	first, last := p.row(p.high)/4, p.row(p.low)/4
	labels := map[int]string{first: fmt.Sprintf("%.0f kW", p.high), p.zero / 4: "0"}
	if last > p.zero/4 {
		labels[last] = fmt.Sprintf("%.0f kW", p.low)
	}
	var step float64
	for _, step = range []float64{1, 2, 5, 10, 20, 50, 100} {
		if step/(p.high-p.low)*float64(last-first) >= apart {
			break
		}
	}
	for v := math.Ceil(p.low/step) * step; v < p.high; v += step {
		if y := p.row(v) / 4; v != 0 && y >= first+apart-1 && y <= last-apart+1 {
			labels[y] = fmt.Sprintf("%.0f kW", v)
		}
	}
	return labels
}

// row is the row of dots for a power in kilowatts.
func (p plot) row(kilowatts float64) int {
	return p.zero - int(math.Round(kilowatts/p.perDot))
}
