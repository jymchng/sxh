package dialogs

import (
	"regexp"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Ctrl+C and Ctrl+D on an open dialog (Claude Code 2.1.358, live): the
// first press puts "ctrl+c again to close" in place of the key row, and
// a second press within the double-press window does what Esc does
// there. The words follow the key row: "esc to cancel" gives "ctrl+c
// again to cancel", "esc to go back" gives "again to go back" (and goes
// one level back). Where Esc would first clear a search field ("esc to
// clear"), the row reads "again to close" and the dialog closes whole.
// The app keeps the time of the first press (app/dialog_again.go); this
// file reads and rewrites the rows, for every dialog alike.

// AgainWorder is a dialog whose row does not follow its key row: the
// model picker reads "esc to cancel" and "ctrl+c again to close";
// Settings' search field reads "esc to go back" and the second press
// closes Settings (whole).
type AgainWorder interface {
	AgainWord() (word string, whole bool)
}

var escToRE = regexp.MustCompile(`(?i)\besc to\b ?([a-z]+(?: [a-z]+)*)?`)

// Again describes the key row of a dialog's view.
type Again struct {
	// Row is the index of the row naming Esc (-1: the view has none).
	Row int
	// Wrapped: the words after "esc to" are on the next row.
	Wrapped bool
	// Word is what the second press does: "close", "cancel", "go back".
	Word string
	// Whole: Esc would only clear a field here; the second press closes
	// the dialog whole.
	Whole bool
}

// AgainOf reads the key row of d's view.
func AgainOf(d Dialog, lines []string) Again {
	a := Again{Row: -1, Word: "close"}
	for i := len(lines) - 1; i >= 0; i-- {
		plain := strings.TrimRight(ansi.Strip(lines[i]), " ")
		m := escToRE.FindStringSubmatch(plain)
		if m == nil {
			continue
		}
		a.Row = i
		word := m[1]
		if word == "" && strings.HasSuffix(strings.ToLower(plain), "esc to") && i+1 < len(lines) {
			next := strings.TrimSpace(ansi.Strip(lines[i+1]))
			if w := regexp.MustCompile(`^[a-z]+(?: [a-z]+)*`).FindString(next); w != "" {
				word, a.Wrapped = w, true
			}
		}
		switch word {
		case "":
		case "clear":
			a.Whole = true
		default:
			a.Word = word
		}
		break
	}
	if w, ok := d.(AgainWorder); ok {
		if s, whole := w.AgainWord(); s != "" {
			a.Word, a.Whole = s, whole
		}
	}
	return a
}

// AgainRows returns d's view with the key row replaced by "<key> again
// to <word>" (key is "ctrl+c" or "ctrl+d"). A view with no key row is
// returned as it is.
func AgainRows(env Env, d Dialog, lines []string, key string) []string {
	a := AgainOf(d, lines)
	if a.Row < 0 {
		return lines
	}
	plain := ansi.Strip(lines[a.Row])
	margin := len(plain) - len(strings.TrimLeft(plain, " "))
	out := append([]string(nil), lines...)
	out[a.Row] = strings.Repeat(" ", margin) + env.Theme.Render(theme.Subtle, key+" again to "+a.Word)
	if a.Wrapped {
		out[a.Row+1] = ""
	}
	return out
}
