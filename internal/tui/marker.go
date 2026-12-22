package tui

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/jaseeey/sungrow-tui/internal/forecast"
)

// clickMarker marks the moment on the graph under the mouse while its left button is down.
func (m model) clickMarker(msg tea.MouseMsg) model {
	l := m.layout()
	bottom := l.height - l.bottom
	isOnGraph := msg.Y > bottom-l.graphHeight && msg.Y < bottom
	isDown := msg.Button == tea.MouseButtonLeft && msg.Action != tea.MouseActionRelease
	p, isShown := m.shownPlot()
	if isDown && isOnGraph && isShown && m.battery.panel == nil {
		m.marked = p.moment(2 * (msg.X - 2 - graphLabelWidth))
	}
	return m
}

// stepMarker moves the marker by columns of dots, or puts it on the latest reading when it is not on the graph.
func (m model) stepMarker(by int) model {
	p, isShown := m.shownPlot()
	if !isShown {
		return m
	}
	x, isMarked := p.marker(m.marked)
	if !isMarked {
		h, _, _ := m.graphed()
		x, by = p.latestReading(h), 0
	}
	m.marked = p.moment(x + by)
	return m
}

// latestReading is the column of the newest sample that has any value, or the last column.
func (p plot) latestReading(h history) int {
	for i, s := range slices.Backward(h) {
		isRead := func(watts float64) bool { return !math.IsNaN(watts) }
		if slices.ContainsFunc(s.watts[:], isRead) || isRead(s.percent) {
			return p.columns[i]
		}
	}
	return 2*len(p.cells[0]) - 1
}

// shownPlot has the columns of the graph on screen, if there is one.
func (m model) shownPlot() (p plot, isShown bool) {
	l := m.layout()
	h, window, _ := m.graphed()
	if m.isShowingDetails || l.width < flowMinWidth || l.graphHeight == 0 || len(h) == 0 {
		return plot{}, false
	}
	return newPlot(l.width-4-graphLabelWidth-graphPercentWidth, 1, h, window), true
}

// marker is the column of dots that a marked moment is in, if it is on the graph.
func (p plot) marker(marked time.Time) (x int, isMarked bool) {
	if marked.IsZero() {
		return 0, false
	}
	x = p.column(marked)
	return x, x >= 0 && x < 2*len(p.cells[0])
}

// moment is the middle of a column of dots, or of the nearest one on the graph. It is never after the newest sample,
// or the marker could fall off the graph when the window changes size.
func (p plot) moment(x int) time.Time {
	middle := p.from(min(max(x, 0), 2*len(p.cells[0])-1)).Add(p.perColumn / 2)
	if latest := p.start.Add(p.window); middle.After(latest) {
		return latest
	}
	return middle
}

// drawMarked shows the marker, and the values at it in place of the legend.
func drawMarked(c canvas, top, height, x int, h history, window time.Duration, nodes [nodeCount]nodeView) {
	p := newPlot(len(c[0])-graphLabelWidth-graphPercentWidth, height-3, h, window)
	for _, row := range c[top+2 : top+height-1] {
		row[graphLabelWidth+x/2] = cell{[]rune("⡇⢸")[x%2], textColor}
	}
	c.text(0, top, strings.Repeat(" ", len(c[top])), textColor)
	left, gap, figures := graphLabelWidth, 3, p.figures(x, h, nodes, false)
	isShort := left+widthOf(figures, gap) > len(c[top])
	if isShort {
		left, gap, figures = 0, 1, p.figures(x, h, nodes, true)
	}
	for _, f := range figures {
		c.text(left, top, "●", f.color)
		c.text(left+2, top, f.title, dimColor)
		c.text(left+2+len(f.title), top, f.value, textColor)
		left += f.width() + gap
	}
	if isShort {
		drawSignHint(c, left+2, top, everything)
	}
}

// figure is a value in the legend. The title ends with a space, unless it is empty.
type figure struct {
	title, value string
	color        lipgloss.Color
}

func (p plot) figures(x int, h history, nodes [nodeCount]nodeView, isShort bool) []figure {
	var figures []figure
	for n, v := range nodes {
		watts := p.series(h, func(s sample) float64 { return s.watts[n] })[x]
		isTwoWay := node(n) == battery || node(n) == grid
		value := "—"
		switch {
		case math.IsNaN(watts):
		case !isTwoWay || math.Abs(watts) < idleWatts:
			value = formatPower(math.Abs(watts))
		case isShort:
			value = formatPower(watts)
		case watts > 0:
			value = formatPower(watts) + " " + v.in
		default:
			value = formatPower(-watts) + " " + v.out
		}
		figures = append(figures, figure{v.title + " ", value, v.color})
	}
	level := figure{"Battery level ", "—", textColor}
	if percent := p.series(h, func(s sample) float64 { return s.percent })[x]; !math.IsNaN(percent) {
		level.value = fmt.Sprintf("%.0f%%", percent)
	}
	if isShort {
		level.title = ""
	}
	return append(figures, level)
}

func widthOf(figures []figure, gap int) int {
	width := -gap
	for _, f := range figures {
		width += f.width() + gap
	}
	return width
}

func (f figure) width() int {
	return 2 + len(f.title) + utf8.RuneCountInString(f.value)
}

// span describes the time that a column of dots covers.
func (p plot) span(x int) string {
	from, to := p.from(x), p.from(x+1)
	if p.perColumn < time.Minute {
		return from.Format(time.TimeOnly)
	}
	day := ""
	if p.window >= 24*time.Hour {
		day = from.Format("Mon ")
	}
	return day + from.Format("15:04") + "–" + to.Format("15:04")
}

// weather is that of the last sample in a column of dots, or of the next one when it is between two samples.
func (p plot) weather(x int, h history) *forecast.Current {
	var last *forecast.Current
	if p.columns[0] > x {
		return nil
	}
	for i, column := range p.columns {
		if column == x {
			last = cmp.Or(h[i].weather, last)
		}
		if column > x {
			return cmp.Or(last, h[i].weather)
		}
	}
	return last
}

func weatherText(w *forecast.Current) string {
	if w == nil {
		return ""
	}
	return fmt.Sprintf("%.0f °C, %s", w.TemperatureC, w)
}
