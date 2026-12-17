package tui

// layout places the diagram in the window. The lines take whatever the boxes leave.
type layout struct {
	width, height       int
	boxWidth, boxHeight int
	graphHeight         int   // zero when the window is too short for the graph
	hub                 point // the inverter, where the lines meet
}

func layoutFor(width, height int) layout {
	const top, reserved = 2, 7 // rows above the diagram, and all rows it must leave for the header, totals and keys
	l := layout{width: width, height: height, boxHeight: 4}
	if height >= graphMinWindowHeight {
		l.graphHeight = min(max(height/3, graphMinHeight), height-flowMinHeight)
	}
	rows := height - l.graphHeight - reserved
	l.boxWidth = min(max(width*3/10, boxTextWidth+4), 48) | 1 // odd, so the line above and below is centered
	switch {
	case rows >= 31:
		l.boxHeight = 8
	case rows >= 21:
		l.boxHeight = 6
	}
	l.hub = point{width / 2, top + rows/2}
	return l
}

// padding is the space between the edge of a box and its text.
func (l layout) padding() int {
	return min(l.boxHeight/2, (l.boxWidth-boxTextWidth)/2)
}

// totalsTop is the first of the two rows of today's totals. The graph follows them after a blank row.
func (l layout) totalsTop() int {
	return l.height - l.graphHeight - 4
}

// corner is the top left of a node's box.
func (l layout) corner(n node) point {
	sideY := l.hub.y - l.boxHeight/2
	switch n {
	case solar:
		return point{l.hub.x - l.boxWidth/2, 2}
	case home:
		return point{l.hub.x - l.boxWidth/2, 2*l.hub.y - 1 - l.boxHeight}
	case battery:
		return point{0, sideY}
	}
	return point{l.width - l.boxWidth, sideY}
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
	for p := start; p != l.hub; p = (point{p.x + step.x, p.y + step.y}) {
		path = append(path, p)
	}
	return path
}
