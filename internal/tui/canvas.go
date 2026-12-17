package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// The terminal's own palette, so the colors suit light and dark themes. The empty color is the default text color.
const (
	textColor    = lipgloss.Color("")
	errorColor   = lipgloss.Color("1")
	batteryColor = lipgloss.Color("2")
	solarColor   = lipgloss.Color("3")
	homeColor    = lipgloss.Color("5")
	gridColor    = lipgloss.Color("6")
	dimColor     = lipgloss.Color("8")
)

type point struct{ x, y int }

type cell struct {
	r     rune
	color lipgloss.Color
}

// canvas is a fixed-size grid of characters. Anything drawn outside it is clipped.
type canvas [][]cell

func newCanvas(width, height int) canvas {
	c := make(canvas, height)
	for y := range c {
		c[y] = make([]cell, width)
		for x := range c[y] {
			c[y][x].r = ' '
		}
	}
	return c
}

func (c canvas) text(x, y int, s string, color lipgloss.Color) {
	for _, r := range s {
		if y >= 0 && y < len(c) && x >= 0 && x < len(c[y]) {
			c[y][x] = cell{r, color}
		}
		x++
	}
}

// String joins the rows, styling each run of one color together.
func (c canvas) String() string {
	rows := make([]string, len(c))
	for y, row := range c {
		var b strings.Builder
		for start := 0; start < len(row); {
			end := start
			var run strings.Builder
			for end < len(row) && row[end].color == row[start].color {
				run.WriteRune(row[end].r)
				end++
			}
			if color := row[start].color; color == textColor {
				b.WriteString(run.String())
			} else {
				b.WriteString(lipgloss.NewStyle().Foreground(color).Render(run.String()))
			}
			start = end
		}
		rows[y] = b.String()
	}
	return strings.Join(rows, "\n")
}
