package dialogs

import (
	"strings"

	"github.com/sxh-io/sxh/internal/tui/term"
)

// caretState is where the question's text field last drew its caret:
// the line holding the inverse cell and the cell's column in it.
type caretState struct {
	caretLine string
	caretCol  int
}

// Cursor parks the terminal cursor, hidden, on the "Type something."
// field's caret cell, as Claude Code 2.1.341 does for IMEs and screen
// readers (capture 79-2.1.341-question-field-caret); ok is false when no
// caret is drawn.
func (p *QuestionPane) Cursor(env Env, w, h int) (x, y int, ok bool) {
	p.caretLine = ""
	lines := p.View(env, w, h)
	if p.caretLine == "" {
		return 0, 0, false
	}
	for y, l := range lines {
		if i := strings.Index(l, p.caretLine); i >= 0 {
			return term.Width(l[:i]) + p.caretCol, y, true
		}
	}
	return 0, 0, false
}
