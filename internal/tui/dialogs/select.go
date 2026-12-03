package dialogs

import (
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Option is one numbered choice in a Select.
type Option struct {
	Label    string
	Detail   string // optional dim text after the label (" · detail")
	Value    string
	Disabled bool
}

// Select is a numbered option list (design §2.4: `❯ 1. Yes`). It is a
// building block, not a Dialog: dialogs embed it and forward actions.
type Select struct {
	Options []Option
	Cursor  int
	// Inert renders every option dimmed and ignores input (observers).
	Inert bool
	// Editing, when >= 0, replaces that option's label with an inline text
	// field holding Field (Tab to amend).
	Editing int
	Field   string
	// FieldLabel is the label shown while editing, before the typed text.
	FieldLabel string
	// Page is how many options PgUp/PgDn move (0 = 5).
	Page int
}

// NewSelect returns a Select focused on the first enabled option.
func NewSelect(opts []Option) *Select {
	s := &Select{Options: opts, Editing: -1}
	s.Cursor = s.next(-1, 1)
	return s
}

func (s *Select) next(from, dir int) int {
	n := len(s.Options)
	if n == 0 {
		return 0
	}
	for i := 1; i <= n; i++ {
		j := ((from+dir*i)%n + n) % n
		if !s.Options[j].Disabled {
			return j
		}
	}
	return max(from, 0)
}

// Current returns the focused option.
func (s *Select) Current() (Option, bool) {
	if s.Cursor < 0 || s.Cursor >= len(s.Options) {
		return Option{}, false
	}
	return s.Options[s.Cursor], true
}

// SelectResult is what an action did to a Select.
type SelectResult int

const (
	SelectNone   SelectResult = iota // not handled
	SelectMoved                      // focus moved / text edited
	SelectChosen                     // Enter or a digit chose Current()
	SelectCancel                     // Esc
)

// Action applies a keymap action (select:* contexts).
func (s *Select) Action(a keymap.Action, key string) SelectResult {
	if s.Inert {
		if a == keymap.SelectCancel {
			return SelectCancel
		}
		return SelectNone
	}
	switch a {
	case keymap.SelectPrev:
		if s.Editing >= 0 {
			return SelectNone
		}
		s.Cursor = s.next(s.Cursor, -1)
		return SelectMoved
	case keymap.SelectNext:
		if s.Editing >= 0 {
			return SelectNone
		}
		s.Cursor = s.next(s.Cursor, 1)
		return SelectMoved
	case keymap.SelectFirst, keymap.SelectLast, keymap.ScrollHalfPageUp, keymap.ScrollHalfPageDown:
		return s.jump(a)
	case keymap.SelectAccept:
		if o, ok := s.Current(); ok && !o.Disabled {
			return SelectChosen
		}
		return SelectNone
	case keymap.SelectCancel:
		return SelectCancel
	case keymap.SelectChoose:
		if s.Editing >= 0 {
			return SelectNone // digits are text while amending
		}
		var n int
		if _, err := fmt.Sscanf(key, "%d", &n); err != nil || n < 1 || n > len(s.Options) {
			return SelectNone
		}
		if s.Options[n-1].Disabled {
			return SelectNone
		}
		s.Cursor = n - 1
		return SelectChosen
	}
	return SelectNone
}

// jump handles Home/End and PgUp/PgDn (the global half-page scroll
// actions, KEY-13). It moves to the nearest enabled option in the
// direction of travel; a list whose options all fit in one page leaves
// the key unhandled, so PgUp/PgDn keep scrolling the transcript.
func (s *Select) jump(a keymap.Action) SelectResult {
	page := s.Page
	if page <= 0 {
		page = 5
	}
	n := len(s.Options)
	if s.Editing >= 0 || n <= page {
		return SelectNone
	}
	target, dir := 0, 1
	switch a {
	case keymap.SelectLast:
		target, dir = n-1, -1
	case keymap.ScrollHalfPageUp:
		target, dir = max(s.Cursor-page, 0), 1
	case keymap.ScrollHalfPageDown:
		target, dir = min(s.Cursor+page, n-1), -1
	}
	for i := target; i >= 0 && i < n; i += dir {
		if !s.Options[i].Disabled {
			s.Cursor = i
			return SelectMoved
		}
	}
	return SelectNone
}

// Type edits the inline field (text input while Editing >= 0).
func (s *Select) Type(text string, backspace bool) bool {
	if s.Editing < 0 {
		return false
	}
	if backspace {
		r := []rune(s.Field)
		if len(r) > 0 {
			s.Field = string(r[:len(r)-1])
		}
		return true
	}
	s.Field += term.Sanitize(text, term.Inline)
	return true
}

// View renders the options with a 1-column margin; long labels wrap with a
// hanging indent under the label.
func (s *Select) View(th *theme.Theme, g *term.GlyphSet, w int) []string {
	var out []string
	for i, o := range s.Options {
		num := fmt.Sprintf("%d. ", i+1)
		focused := i == s.Cursor && !s.Inert
		marker := "  "
		if focused {
			marker = th.Render(theme.Suggestion, g.Prompt) + " "
		}
		label := term.Sanitize(o.Label, term.Inline)
		if i == s.Editing {
			label = s.FieldLabel + s.Field
			if focused {
				label += "▏"
			}
		}
		indent := strings.Repeat(" ", 1+2+term.Width(num))
		avail := w - term.Width(indent)
		if avail < 4 {
			avail = 4
		}
		lines := term.Wrap(label, avail)
		if len(lines) == 0 {
			lines = []string{""}
		}
		for li, l := range lines {
			var styled string
			switch {
			case s.Inert || o.Disabled:
				styled = th.Render(theme.Subtle, l)
			case focused:
				styled = th.Render(theme.Suggestion, l)
			default:
				styled = l
			}
			if li == 0 {
				row := " " + marker + th.Render(theme.Subtle, num) + styled
				if o.Detail != "" && len(lines) == 1 {
					d := " · " + o.Detail
					if term.Width(row)+term.Width(d) <= w {
						row += th.Render(theme.Subtle, d)
					}
				}
				out = append(out, row)
			} else {
				out = append(out, indent+styled)
			}
		}
	}
	return out
}
