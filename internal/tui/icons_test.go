package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestIconsAreTheSameSize(t *testing.T) {
	for _, icon := range append(nodeIcons[:], inverterIcon) {
		if len(icon) != 5 {
			t.Errorf("%d rows: %v, want 5", len(icon), icon)
		}
		for _, row := range icon {
			if len([]rune(row)) != iconWidth {
				t.Errorf("%q is %d wide, want %d", row, len([]rune(row)), iconWidth)
			}
		}
	}
}

func TestBatteryIconFillsWithItsLevel(t *testing.T) {
	for percent, want := range map[float64]string{0: "   ", 4: "  ▁", 50: " ▄█", 76: "▂██", 100: "███"} {
		metrics := flowMetrics(0, 0, 0, 0)
		metrics.BatterySOCPercent = percent
		c := newCanvas(4, 3)
		showing(metrics).drawBatteryFill(c, point{})
		if got := string([]rune{c[0][0].r, c[1][0].r, c[2][0].r}); got != want {
			t.Errorf("%v%%: %q from the top, want %q", percent, got, want)
		}
	}
}

func TestIconsLeaveTheTextWhole(t *testing.T) {
	for width := 110; width <= 160; width++ {
		next, _ := using(flowMetrics(0, 12300, 0, 12300), at(18, 0)).Update(tea.WindowSizeMsg{Width: width, Height: 92})
		if view := next.View(); !strings.Contains(view, "lasts until 19:40") || !strings.Contains(view, "76%") {
			t.Fatalf("width %d, want the outlook and the level:\n%s", width, view)
		}
		for n := range nodeCount {
			m := next.(model)
			l := m.layout()
			corner := l.corner(n)
			for _, row := range strings.Split(m.View(), "\n")[corner.y+1 : corner.y+l.boxHeight-1] {
				if r := []rune(row); r[corner.x] != '│' || r[corner.x+l.boxWidth-1] != '│' {
					t.Fatalf("width %d: box %d is broken: %q", width, n, row)
				}
			}
		}
	}
}
