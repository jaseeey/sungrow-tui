package tui

import "strings"

var largeGlyphs = map[rune][3]string{
	'0': {"┏━┓", "┃ ┃", "┗━┛"},
	'1': {"╺┓ ", " ┃ ", "╺┻╸"},
	'2': {"╺━┓", "┏━┛", "┗━╸"},
	'3': {"╺━┓", "╺━┫", "╺━┛"},
	'4': {"╻ ╻", "┗━┫", "  ╹"},
	'5': {"┏━╸", "┗━┓", "╺━┛"},
	'6': {"┏━╸", "┣━┓", "┗━┛"},
	'7': {"╺━┓", "  ┃", "  ╹"},
	'8': {"┏━┓", "┣━┫", "┗━┛"},
	'9': {"┏━┓", "┗━┫", "╺━┛"},
	'.': {" ", " ", "."},
	'-': {"  ", "╺╸", "  "},
	'—': {"   ", "╺━╸", "   "},
}

// largeText draws a number three rows tall, followed by its unit in normal text on the last row.
func largeText(text string) [3]string {
	number, unit, _ := strings.Cut(text, " ")
	var rows [3]string
	for y := range rows {
		var previous rune
		for i, r := range number {
			if i > 0 && r != '.' && previous != '.' {
				rows[y] += " "
			}
			rows[y] += largeGlyphs[r][y]
			previous = r
		}
		if y == len(rows)-1 {
			rows[y] += " " + unit
		} else {
			rows[y] += strings.Repeat(" ", len(unit)+1)
		}
	}
	return rows
}
