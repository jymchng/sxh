package linear

import (
	"strings"

	"github.com/sxh-io/sxh/internal/tui/term"
)

// The terminal UI's dialogs in linear mode (OWN-048). Claude Code's
// screen-reader mode draws a dialog as flat text and redraws it after
// each key; linear mode writes each line once, so a dialog prints whole
// when it opens and then only the rows that changed (the moved
// selection, the next step). The typed line becomes key presses
// (LineKeys): a digit chooses an option as in the terminal UI, Enter
// alone presses Enter, Escape and Enter goes back, the arrow keys move.

// dialogHelp is the line under a dialog that just opened.
const dialogHelp = "Type a number and Enter to choose, text and Enter to type it, Enter alone for Enter, Escape then Enter to go back or close. A /command leaves the dialog."

// DialogRows prints a dialog's flat rows. With title set (the dialog
// just opened) every row prints, then how to answer; otherwise only the
// rows not in last.
func (p *Printer) DialogRows(title string, rows, last []string) {
	if title != "" {
		p.line("", title)
	}
	had := map[string]int{}
	for _, r := range last {
		had[r]++
	}
	printed := 0
	for _, r := range rows {
		if had[r] > 0 {
			had[r]--
			continue
		}
		p.line("", "  "+strings.TrimRight(term.Sanitize(r, term.Inline), " "))
		printed++
	}
	if title != "" {
		p.line("", dialogHelp)
	} else if printed == 0 {
		p.line("", "  (no change)")
	}
}

// LineKeys turns a typed line into the key presses it stands for: the
// escape sequences of the arrow keys, Escape and Tab typed at the line,
// a lone digit as that digit (it chooses an option), Enter alone as
// Enter, and any other text as its characters followed by Enter.
func LineKeys(line string) []string {
	line = strings.TrimRight(line, "\r\n")
	if strings.TrimSpace(line) == "" && !strings.ContainsAny(line, "\t") {
		return []string{"enter"}
	}
	var keys []string
	special, text := false, false
	for i := 0; i < len(line); {
		rest := line[i:]
		switch {
		case strings.HasPrefix(rest, "\x1b[") || strings.HasPrefix(rest, "\x1bO"):
			if len(rest) >= 3 {
				switch rest[2] {
				case 'A':
					keys = append(keys, "up")
				case 'B':
					keys = append(keys, "down")
				case 'C':
					keys = append(keys, "right")
				case 'D':
					keys = append(keys, "left")
				}
				i += 3
			} else {
				i = len(line)
			}
			special = true
			continue
		case rest[0] == 0x1b:
			keys = append(keys, "esc")
			special = true
		case rest[0] == '\t':
			keys = append(keys, "tab")
			special = true
		default:
			r := []rune(rest)[0]
			if r == ' ' {
				keys = append(keys, "space")
			} else {
				keys = append(keys, string(r))
			}
			text = true
			i += len(string(r))
			continue
		}
		i++
	}
	trimmed := strings.TrimSpace(line)
	switch {
	case !text:
		// Only keys: Escape, arrows, Tab; the arrows move, then Enter
		// chooses when the line had nothing else.
		if !special {
			keys = append(keys, "enter")
		}
	case len(trimmed) == 1 && trimmed[0] >= '1' && trimmed[0] <= '9' && !special:
		keys = []string{trimmed} // a digit chooses the option at once
	default:
		keys = append(keys, "enter")
	}
	return keys
}
