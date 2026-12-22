package tui

import (
	"math"
	"slices"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
)

// graphView is what the graph shows. Colors cannot be mixed in text, so it shows little at a time.
type graphView int

const (
	sunView graphView = iota
	batteryView
	gridView
	everything
	viewCount
)

var graphViews = [viewCount]struct {
	title    string
	nodes    []node
	hasLevel bool   // whether the battery level is drawn
	hint     string // what power below zero means
}{
	sunView:     {title: "Solar + home", nodes: []node{solar, home}},
	batteryView: {title: "Battery", nodes: []node{battery}, hasLevel: true, hint: "below 0: charging"},
	gridView:    {title: "Grid", nodes: []node{grid}, hint: "below 0: exporting"},
	everything: {title: "All", nodes: []node{solar, battery, grid, home}, hasLevel: true,
		hint: "below 0: charging, exporting"},
}

// clickView switches the graph to what was clicked: one of its tabs, or a box in the diagram.
func (m model) clickView(msg tea.MouseMsg) (next model, isClicked bool) {
	_, isShown := m.shownPlot()
	isPress := msg.Button == tea.MouseButtonLeft && msg.Action == tea.MouseActionPress
	if !isPress || !isShown || m.battery.panel != nil {
		return m, false
	}
	l := m.layout()
	if msg.Y == l.graphTop() {
		left, isFitting := tabsLeft(l.width, m.graphTitle())
		for view, v := range graphViews {
			right := left + utf8.RuneCountInString(v.title) + 2
			if isFitting && msg.X >= left && msg.X < right {
				m.graphView = graphView(view)
				return m, true
			}
			left = right
		}
	}
	for n, view := range map[node]graphView{solar: sunView, home: sunView, battery: batteryView, grid: gridView} {
		corner := l.corner(n)
		isInside := msg.X >= corner.x && msg.X < corner.x+l.boxWidth && msg.Y >= corner.y && msg.Y < corner.y+l.boxHeight
		if isInside {
			m.graphView = view
			return m, true
		}
	}
	return m, false
}

// drawTabs lists the views in the frame of the graph, when the title leaves room for them.
func (m model) drawTabs(c canvas, l layout, title string) {
	x, isFitting := tabsLeft(l.width, title)
	if !isFitting {
		return
	}
	for view, v := range graphViews {
		text, color := " "+v.title+" ", dimColor
		if graphView(view) == m.graphView {
			text, color = "["+v.title+"]", textColor
		}
		c.text(x, l.graphTop(), text, color)
		x += utf8.RuneCountInString(text)
	}
}

// tabsLeft is the first column of the tabs.
func tabsLeft(width int, title string) (left int, isFitting bool) {
	left = width - 3
	for _, v := range graphViews {
		left -= utf8.RuneCountInString(v.title) + 2
	}
	return left, left >= utf8.RuneCountInString(title)+6
}

// of is the history without the power that the view leaves out.
func (v graphView) of(h history) history {
	h = slices.Clone(h)
	for i := range h {
		for n := range h[i].watts {
			if !slices.Contains(graphViews[v].nodes, node(n)) {
				h[i].watts[n] = math.NaN()
			}
		}
	}
	return h
}
