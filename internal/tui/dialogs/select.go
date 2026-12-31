package dialogs

import (
	"fmt"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Option is one numbered choice in a Select.
type Option struct {
	Label  string
	Detail string // optional dim text after the label (" · detail")
	// Description, when set, is a dim line under the label (Claude
	// Code's two-line list items).
	Description string
	Value       string
	Disabled    bool
	// Bold is a part of Label drawn bold (Claude Code's "Yes, and switch
	// to <bold mode name> for this session").
	Bold string
	// Bolds are further parts of Label drawn bold: the command, folder or
	// host a "don't ask again" answer names, and "(shift+tab)".
	Bolds []string
}

// Select is a numbered option list (design §2.4: `❯ 1. Yes`). It is a
// building block, not a Dialog: dialogs embed it and forward actions.
type Select struct {
	Options []Option
	Cursor  int
	// Inert renders every option dimmed and ignores input (observers).
	Inert bool
	// Editing, when >= 0, replaces that option's label with an inline text
	// field holding Field (tab to amend).
	Editing int
	Field   string
	// FieldBack is how many characters of Field stand after the caret.
	FieldBack int
	// FieldLabel is the label shown while editing, before the typed text.
	FieldLabel string
	// FieldPlaceholder is shown dimmed after FieldLabel while the field
	// is empty ("Yes, " + "and tell sxh what to do next").
	FieldPlaceholder string
	// HideIndexes leaves out the "1. " numbers (Claude Code's hideIndexes).
	HideIndexes bool
	// NoDigits: a digit chooses nothing (Claude Code's unnumbered trust
	// prompts).
	NoDigits bool
	// DetailColumn shows each Detail in a column after the labels, padded
	// to the widest label and two spaces apart (Claude Code's option
	// descriptions), instead of after " · ".
	DetailColumn bool
	// DetailGap is the space between the labels and the detail column
	// (0 = 2; Claude Code's /release-notes picker uses 3).
	DetailGap int
	// Room, when set, shows at most that many options, the window
	// following the cursor, with "↑ N more" / "↓ N more" rows for the
	// rest (Claude Code's long pickers). Offset is the window's start.
	Room, Offset int
	// ArrowMarks draws the window's edges as Claude Code 2.1.341's
	// permission prompt on a short screen: no "N more" rows, "↑" or "↓"
	// in place of the marker on the first or last option shown when
	// options lie beyond it (the selected option keeps "❯").
	ArrowMarks bool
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
	case keymap.SelectFirst, keymap.SelectPageUp:
		// Claude Code's select:first and select:pageUp (a list that
		// shows every option pages to its ends).
		if s.Editing >= 0 {
			return SelectNone
		}
		s.Cursor = s.next(-1, 1)
		return SelectMoved
	case keymap.SelectLast, keymap.SelectPageDown:
		if s.Editing >= 0 {
			return SelectNone
		}
		s.Cursor = s.next(len(s.Options), -1)
		return SelectMoved
	case keymap.SelectAccept:
		if o, ok := s.Current(); ok && !o.Disabled {
			return SelectChosen
		}
		return SelectNone
	case keymap.SelectCancel:
		return SelectCancel
	case keymap.SelectChoose:
		if s.Editing >= 0 || s.NoDigits {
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

// Type edits the inline field at its caret (text input while Editing >= 0).
func (s *Select) Type(text string, backspace bool) bool {
	if s.Editing < 0 {
		return false
	}
	r, at := s.field()
	if backspace {
		if at > 0 {
			s.Field = string(r[:at-1]) + string(r[at:])
		}
		return true
	}
	s.Field = string(r[:at]) + term.Sanitize(text, term.Inline) + string(r[at:])
	return true
}

// field is the inline field and the place of its caret.
func (s *Select) field() ([]rune, int) {
	r := []rune(s.Field)
	s.FieldBack = min(max(s.FieldBack, 0), len(r))
	return r, len(r) - s.FieldBack
}

// FieldKey handles an editing key of the inline field: the arrows,
// Ctrl+A and Ctrl+E to its ends, Ctrl+U and Ctrl+K to delete up to them,
// Ctrl+W for a word (Claude Code 2.1.358, live: a prompt's comment).
func (s *Select) FieldKey(key string) bool {
	if s.Editing < 0 {
		return false
	}
	r, at := s.field()
	switch key {
	case "backspace", "ctrl+h":
		return s.Type("", true)
	case "space":
		return s.Type(" ", false)
	case "left", "ctrl+b":
		s.FieldBack = min(s.FieldBack+1, len(r))
	case "right", "ctrl+f":
		s.FieldBack = max(s.FieldBack-1, 0)
	case "home", "ctrl+a":
		s.FieldBack = len(r)
	case "end", "ctrl+e":
		s.FieldBack = 0
	case "delete", "ctrl+d":
		if at < len(r) {
			s.Field, s.FieldBack = string(r[:at])+string(r[at+1:]), s.FieldBack-1
		}
	case "ctrl+u":
		s.Field = string(r[at:])
	case "ctrl+k":
		s.Field, s.FieldBack = string(r[:at]), 0
	case "ctrl+w":
		i := at
		for i > 0 && r[i-1] == ' ' {
			i--
		}
		for i > 0 && r[i-1] != ' ' {
			i--
		}
		s.Field = string(r[:i]) + string(r[at:])
	default:
		return false
	}
	return true
}

// caretRows wraps text with the caret, an inverse cell, at character at;
// style draws the rest.
func caretRows(text []rune, at, w int, style func(string) string) []string {
	rs := append(append([]rune{}, text...), ' ')
	inv := theme.Spec{Reverse: true}
	var out []string
	rows := term.WrapRows(rs, w)
	for i, r := range rows {
		a, b := r[0], r[1]
		if i == len(rows)-1 {
			b = len(rs)
		}
		if i+1 < len(rows) && at >= b && at < rows[i+1][0] {
			b = at + 1 // on the space of the wrap
		}
		if at < a || at >= b {
			out = append(out, style(string(rs[a:b])))
			continue
		}
		row := inv.Render(string(rs[at : at+1]))
		if at > a {
			row = style(string(rs[a:at])) + row
		}
		if rest := strings.TrimRight(string(rs[at+1:b]), " "); rest != "" {
			row += style(rest)
		}
		out = append(out, row)
	}
	return out
}

// View renders the options with a 1-column margin; long labels wrap with a
// hanging indent under the label.
func (s *Select) View(th *theme.Theme, g *term.GlyphSet, w int) []string {
	var out []string
	labelCol := 0
	if s.DetailColumn {
		for _, o := range s.Options {
			labelCol = max(labelCol, term.Width(term.Sanitize(o.Label, term.Inline)))
		}
		// Claude Code 2.1.341 (live, /export at 30 columns): the label
		// column takes at most half the row past the margins, longer
		// labels cut ("Copy to clip…").
		labelCol = min(labelCol, max((w-2)/2, 1))
	}
	lo, hi := 0, len(s.Options)
	if s.Room > 0 && len(s.Options) > s.Room {
		if s.Cursor < s.Offset {
			s.Offset = s.Cursor
		}
		if s.Cursor >= s.Offset+s.Room {
			s.Offset = s.Cursor - s.Room + 1
		}
		s.Offset = min(max(s.Offset, 0), len(s.Options)-s.Room)
		lo, hi = s.Offset, s.Offset+s.Room
	}
	more := func(glyph string, n int) string {
		return "   " + th.Render(theme.Subtle, fmt.Sprintf("%s %d more", glyph, n))
	}
	if lo > 0 && !s.ArrowMarks {
		out = append(out, more(g.Up, lo))
	}
	for i, o := range s.Options {
		if i < lo || i >= hi {
			continue
		}
		num := fmt.Sprintf("%d. ", i+1)
		if s.HideIndexes {
			num = ""
		}
		focused := i == s.Cursor && !s.Inert
		marker := "  "
		switch {
		case focused:
			marker = th.Render(theme.Suggestion, g.Prompt) + " "
		case s.ArrowMarks && i == lo && lo > 0:
			marker = th.Render(theme.Subtle, g.Up) + " "
		case s.ArrowMarks && i == hi-1 && hi < len(s.Options):
			marker = th.Render(theme.Subtle, g.Down) + " "
		}
		label := term.Sanitize(o.Label, term.Inline)
		if s.DetailColumn && i != s.Editing && term.Width(label) > labelCol {
			label = term.Truncate(label, labelCol)
		}
		placeholder := false
		if i == s.Editing {
			label = s.FieldLabel + s.Field
			switch {
			case s.Field == "" && s.FieldPlaceholder != "":
				label, placeholder = s.FieldLabel+s.FieldPlaceholder, true
			}
		}
		indent := strings.Repeat(" ", 1+2+term.Width(num))
		avail := w - term.Width(indent)
		if avail < 4 {
			avail = 4
		}
		if i == s.Editing && focused && !placeholder && strings.IndexByte(label, '\x1b') < 0 {
			_, at := s.field()
			pad := " " + marker + th.Render(theme.Subtle, num)
			for _, l := range caretRows([]rune(label), len([]rune(s.FieldLabel))+at, avail, func(t string) string { return th.Render(theme.Suggestion, t) }) {
				out = append(out, pad+l)
				pad = indent
			}
			continue
		}
		lines := term.Wrap(label, avail)
		if len(lines) == 0 {
			lines = []string{""}
		}
		// Claude Code 2.1.341 (live, captures cc-2.1.341/small): a label
		// too long for the row wraps hard, a path cut to fill its lines,
		// within one cell less than the row, and the " · detail" after
		// it wraps with it (dim).
		labelEnd := -1
		if i != s.Editing && !s.DetailColumn && o.Detail != "" &&
			term.Width(label+" · "+o.Detail) > avail && strings.IndexByte(label, '\x1b') < 0 {
			lines, labelEnd = term.WrapHard(label+" · "+term.Sanitize(o.Detail, term.Inline), avail-1), len(label)
		} else if i != s.Editing && len(lines) > 1 && strings.IndexByte(label, '\x1b') < 0 {
			lines = term.WrapHard(label, avail-1)
		}
		detailFrom := func(li int) int { return -1 }
		if labelEnd >= 0 {
			full := label + " · " + term.Sanitize(o.Detail, term.Inline)
			starts := make([]int, len(lines))
			pos := 0
			for k, l := range lines {
				if at := strings.Index(full[pos:], l); at >= 0 {
					starts[k] = pos + at
					pos += at + len(l)
				}
			}
			detailFrom = func(li int) int { return min(max(labelEnd-starts[li], 0), len(lines[li])) }
		}
		for li, l := range lines {
			var styled string
			tok, plain := theme.Text, true
			switch {
			case s.Inert || o.Disabled:
				tok, plain = theme.Subtle, false
			case focused:
				tok, plain = theme.Suggestion, false
			}
			bolds := append([]string{o.Bold}, o.Bolds...)
			styled = boldPart(th, !plain, tok, l, bolds...)
			if k := detailFrom(li); k >= 0 && k < len(l) {
				styled = boldPart(th, !plain, tok, l[:k], bolds...) + th.Render(theme.Subtle, l[k:])
			}
			if placeholder {
				// The typed part keeps the option's colour; the
				// placeholder is dim.
				head := ""
				if li == 0 {
					head = s.FieldLabel
				}
				rest := strings.TrimPrefix(l, head)
				if focused {
					head = th.Render(theme.Suggestion, head)
				}
				styled = head + th.Render(theme.Subtle, rest)
			}
			if li == 0 {
				row := " " + marker + th.Render(theme.Subtle, num) + styled
				if o.Detail != "" && len(lines) == 1 && s.DetailColumn {
					gap := 2
					if s.DetailGap > 0 {
						gap = s.DetailGap
					}
					pad := strings.Repeat(" ", labelCol-term.Width(l)+gap)
					col := term.Width(row) + len(pad)
					// Claude Code 2.1.341 (live, /export at 52, 40 and
					// 30 columns): a detail too long for its column
					// wraps hard in it, two cells short of the edge.
					if dw := w - col - 2; dw >= 1 && term.Width(o.Detail) > dw {
						dl := term.WrapHard(term.Sanitize(o.Detail, term.Inline), dw)
						row += pad + th.Render(theme.Subtle, dl[0])
						out = append(out, row)
						for _, x := range dl[1:] {
							out = append(out, strings.Repeat(" ", col)+th.Render(theme.Subtle, x))
						}
						continue
					}
					if d := pad + o.Detail; term.Width(row)+term.Width(d) <= w {
						row += th.Render(theme.Subtle, d)
					}
				} else if o.Detail != "" && len(lines) == 1 && labelEnd < 0 {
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
		if desc := term.Sanitize(o.Description, term.Inline); desc != "" {
			out = append(out, indent+th.Render(theme.Subtle, term.Truncate(desc, avail)))
		}
	}
	if hi < len(s.Options) && !s.ArrowMarks {
		out = append(out, more(g.Down, len(s.Options)-hi))
	}
	return out
}

// boldPart renders l in tok (plain when styled is false) with the first
// occurrence of each of bolds drawn bold.
func boldPart(th *theme.Theme, styled bool, tok theme.Token, l string, bolds ...string) string {
	render := func(t string, b bool) string {
		if t == "" {
			return ""
		}
		sp := theme.Spec{}
		if styled {
			sp = th.Spec(tok)
		}
		if b {
			sp = sp.Merge(theme.Spec{Bold: true})
		}
		return sp.Render(t)
	}
	// The bold ranges of l, in order, without overlap.
	var ranges [][2]int
	for _, b := range bolds {
		if b == "" {
			continue
		}
		from := 0
		for {
			i := strings.Index(l[from:], b)
			if i < 0 {
				break
			}
			lo, hi := from+i, from+i+len(b)
			free := true
			for _, r := range ranges {
				if lo < r[1] && r[0] < hi {
					free = false
				}
			}
			if free {
				ranges = append(ranges, [2]int{lo, hi})
				break
			}
			from = hi
		}
	}
	sort.Slice(ranges, func(i, j int) bool { return ranges[i][0] < ranges[j][0] })
	var b strings.Builder
	pos := 0
	for _, r := range ranges {
		b.WriteString(render(l[pos:r[0]], false))
		b.WriteString(render(l[r[0]:r[1]], true))
		pos = r[1]
	}
	b.WriteString(render(l[pos:], false))
	return b.String()
}
