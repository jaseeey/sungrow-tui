package tui

import (
	"strings"
	"unicode/utf8"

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

func (c canvas) centered(x, y, width int, s string, color lipgloss.Color) {
	c.text(x+(width-utf8.RuneCountInString(s))/2, y, s, color)
}

// box draws a frame that stays in the background, so that color is left for the title and what is inside.
func (c canvas) box(corner point, width, height int, title string, color lipgloss.Color) {
	x, y := corner.x, corner.y
	c.text(x, y, "╭─ "+strings.Repeat(" ", utf8.RuneCountInString(title))+" "+strings.Repeat("─", width-5-utf8.RuneCountInString(title))+"╮", dimColor)
	c.text(x+3, y, title, color)
	for row := y + 1; row < y+height-1; row++ {
		c.text(x, row, "│", dimColor)
		c.text(x+width-1, row, "│", dimColor)
	}
	c.text(x, y+height-1, "╰"+strings.Repeat("─", width-2)+"╯", dimColor)
}

// inside is the part of the canvas within a box, less a column of padding on each side. Drawing on it draws on c.
func (c canvas) inside(corner point, width, height int) canvas {
	part := make(canvas, height-2)
	for y := range part {
		part[y] = c[corner.y+1+y][corner.x+2 : corner.x+width-2]
	}
	return part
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
