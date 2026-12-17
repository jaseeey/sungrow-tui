package tui

import (
	"math"

	"github.com/charmbracelet/lipgloss"
)

const (
	iconWidth       = 9
	iconMinBoxWidth = 35 // room for an icon beside the longest text
)

var nodeIcons = [nodeCount][]string{
	solar: {
		"  ╲ │ ╱  ",
		"   ▄█▄   ",
		" ─ ███ ─ ",
		"   ▀█▀   ",
		"  ╱ │ ╲  ",
	},
	battery: {
		"  ╭┴──┴╮ ",
		"  │    │ ",
		"  │    │ ",
		"  │    │ ",
		"  ╰────╯ ",
	},
	grid: {
		"  ┌─┬─┐  ",
		" ┌┴─┼─┴┐ ",
		"   ╱│╲   ",
		"  ╱─┼─╲  ",
		" ╱  │  ╲ ",
	},
	home: {
		"    ╱╲   ",
		"  ▐╱  ╲  ",
		"  ╱────╲ ",
		"  │ ▪▪ │ ",
		"  ╰────╯ ",
	},
}

var inverterIcon = []string{
	"╭───────╮",
	"│ ╭─╮ ╷ │",
	"│ ╵ ╰─╯ │",
	"│  • •  │",
	"╰───────╯",
}

// drawIcon draws a node's picture. It comes to life when power is flowing: the sun twinkles and the home's lights are
// on.
func (m model) drawIcon(c canvas, at point, n node, v nodeView, color lipgloss.Color) {
	isFlowing := m.isFlowing(v)
	if !isFlowing && n != battery {
		color = dimColor
	}
	isTwinkling := int(m.phase[solar])/4%2 == 1
	for y, row := range nodeIcons[n] {
		for x, r := range []rune(row) {
			part := color
			switch {
			case r == ' ':
				continue
			case n == home && r == '▪' && isFlowing:
				part = solarColor
			case n == solar && isTwinkling && (r == '╲' || r == '╱'):
				part = dimColor
			}
			c.text(at.x+x, at.y+y, string(r), m.liveColor(part))
		}
	}
	if n == battery {
		m.drawBatteryFill(c, point{at.x + 3, at.y + 1})
	}
}

// drawBatteryFill fills the battery's three rows to its level, in eighths of a row.
func (m model) drawBatteryFill(c canvas, at point) {
	const rows, width = 3, 4
	if !m.metrics.Valid["battery_soc_percent"] {
		return
	}
	eighths := int(math.Round(min(max(m.metrics.BatterySOCPercent, 0), 100) / 100 * rows * 8))
	for y := range rows {
		level := min(max(eighths-8*(rows-1-y), 0), 8)
		for x := range width {
			c.text(at.x+x, at.y+y, string([]rune(" ▁▂▃▄▅▆▇█")[level]), m.liveColor(m.levelColor()))
		}
	}
}
