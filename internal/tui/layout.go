package tui

// layout places everything in the window. The lines take whatever the boxes leave.
type layout struct {
	width, height       int
	toolbarRows         int // rows between the diagram and the totals, the last of them for the toolbar
	toolbarHeight       int
	bottom              int // rows below the totals or graph, the last of them for the keys
	totalsHeight        int
	boxWidth, boxHeight int
	hub                 point // the middle of the inverter, where the lines meet
	hubReach            point // how far the inverter's box extends from its middle; zero when it is only a crossing
	graphHeight         int   // zero when the window is too short for the graph
}

const (
	toolbarHeight       = 3
	paddedToolbarHeight = 5
	// From this height, the toolbar and today's totals have a blank row above and below their text.
	paddedHeight       = paddedToolbarHeight + 1 + paddedTotalsHeight + 2 + roomyRows + graphMinHeight
	roomyRows          = 25 // what the diagram needs for large numbers and an inverter box
	compactHeight      = 4
	paddedTotalsHeight = 6
	roomyHeight        = 9
	fullHubRows        = 31 // what it needs for an inverter box as large as the others
	fullHubWidth       = 3*(boxTextWidth+4) + 2*minLineLength
	minLineLength      = 8
	tallRows           = 37 // what it needs to space out the contents of the boxes as well
	tallHeight         = 11
)

func layoutFor(width, height int) layout {
	l := layout{width: width, height: height, toolbarHeight: toolbarHeight, toolbarRows: toolbarHeight, bottom: 1,
		totalsHeight: 4, boxHeight: compactHeight}
	l.boxWidth = min(max(width*3/10, boxTextWidth+4), 36) | 1 // odd, so the line above and below is centered
	if height >= graphMinWindowHeight {
		l.bottom++
		if height >= paddedHeight {
			l.toolbarHeight, l.totalsHeight = paddedToolbarHeight, paddedTotalsHeight
		}
		l.toolbarRows = l.toolbarHeight + 1
		l.graphHeight = min(max(height/3, graphMinHeight), height-flowMinHeight-2)
		if room := height - l.toolbarRows - l.totalsHeight - l.bottom - roomyRows; room >= graphMinHeight {
			l.graphHeight = min(l.graphHeight, room)
		}
	}
	rows := height - l.graphHeight - l.toolbarRows - l.totalsHeight - l.bottom
	if rows >= roomyRows {
		l.boxHeight, l.hubReach = roomyHeight, point{7, 1}
	}
	if rows >= tallRows {
		l.boxHeight = tallHeight
	}
	if rows >= fullHubRows && width >= fullHubWidth {
		l.boxWidth = min(l.boxWidth, (width-2*minLineLength)/3|1)
		l.hubReach = point{l.boxWidth / 2, l.boxHeight / 2}
	}
	l.hub = point{width / 2, (rows - 1) / 2}
	return l
}

// besideIcon is where the text of a box goes, next to the picture when there is one.
func (l layout) besideIcon(left int) (textLeft, width int) {
	if l.hasIcons() {
		return left + 2 + iconWidth, l.boxWidth - 3 - iconWidth
	}
	return left, l.boxWidth
}

func (l layout) hasIcons() bool {
	return l.isRoomy() && l.boxWidth >= iconMinBoxWidth
}

func (l layout) isRoomy() bool {
	return l.boxHeight >= roomyHeight
}

// spareRows is how many rows a box has above and below what a roomy one needs.
func (l layout) spareRows() int {
	return (l.boxHeight - roomyHeight) / 2
}

func (l layout) toolbarTop() int {
	return l.totalsTop() - l.toolbarHeight
}

// totalsTop is the first row of today's totals. The graph follows them after a blank row.
func (l layout) totalsTop() int {
	return l.height - l.graphHeight - l.totalsHeight - l.bottom
}

// graphTop is the first row of the graph's box.
func (l layout) graphTop() int {
	return l.totalsTop() + l.totalsHeight + 1
}

// linePath lists the cells from a node's box to the inverter, outermost first.
func (l layout) linePath(n node) []point {
	corner := l.corner(n)
	start, step := point{l.hub.x, corner.y + l.boxHeight}, point{0, 1}
	switch n {
	case home:
		start, step = point{l.hub.x, corner.y - 1}, point{0, -1}
	case battery:
		start, step = point{l.boxWidth, l.hub.y}, point{1, 0}
	case grid:
		start, step = point{corner.x - 1, l.hub.y}, point{-1, 0}
	}
	var path []point
	for p := start; l.isInside(p) && !l.isHub(p); p = (point{p.x + step.x, p.y + step.y}) {
		path = append(path, p)
	}
	return path
}

// corner is the top left of a node's box.
func (l layout) corner(n node) point {
	sideY := l.hub.y - l.boxHeight/2
	switch n {
	case solar:
		return point{l.hub.x - l.boxWidth/2, 0}
	case home:
		return point{l.hub.x - l.boxWidth/2, 2*l.hub.y + 1 - l.boxHeight}
	case battery:
		return point{0, sideY}
	}
	return point{l.width - l.boxWidth, sideY}
}

// isInside stops a line at the edge of a window so small that its box already covers the inverter.
func (l layout) isInside(p point) bool {
	return p.x >= 0 && p.x < l.width && p.y >= 0 && p.y < l.height
}

func (l layout) isHub(p point) bool {
	return max(p.x-l.hub.x, l.hub.x-p.x) <= l.hubReach.x && max(p.y-l.hub.y, l.hub.y-p.y) <= l.hubReach.y
}
