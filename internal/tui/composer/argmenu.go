package composer

import (
	"strings"

	"github.com/sxh-io/sxh/internal/tui/term"
)

// Argument completions of a slash command (Claude Code 2.1.337's
// "command-arg" and "directory" suggestions, typeahead JRe). While the
// draft is "/name args" on one line with the caret at its end, the app
// lists what the argument at the caret completes to and the overlay
// above the prompt shows it, at most five rows at a time:
//
//	    low         Quick, straightforward implementation with minimal overhead
//	    medium      Balanced approach with standard implementation and testing
//
// No row is selected until an arrow key moves into the list, so Enter
// runs the command as typed; Tab takes the first row (or the selected
// one). Directory rows (/add-dir, /cd) open with their first row marked,
// and Enter still runs the command as typed unless an arrow key chose a
// row.

// ArgRow is one argument completion.
type ArgRow struct {
	Label string // the value shown ("blue", "theme=", "src/")
	Desc  string
	// Replacement is the whole draft once the row is taken.
	Replacement string
	// Partial marks a value with more to type after it ("theme=", a
	// directory): taking it keeps the list open and Enter does not run
	// the command.
	Partial bool
}

// ArgList is what the argument at the caret completes to.
type ArgList struct {
	Rows []ArgRow
	// SelectFirst opens the list with its first row marked (directory
	// rows).
	SelectFirst bool
	// EnterTakes: Enter takes the row SelectFirst marked, as it takes a
	// row an arrow key chose (Claude Code 2.1.353's flag rows after
	// "/code-review --"). Without it Enter runs the command as typed.
	EnterTakes bool
	// AllRows shows every row, not five at a time (2.1.353 lists the six
	// flags of /code-review together).
	AllRows bool
	// Hint replaces the command's argument hint after "/name " (Claude
	// Code 2.1.353: /code-review's flags are in the list, and the hint
	// names only the level and the target).
	Hint string
	// Query is the typed part of the argument, for the bold letters.
	Query string
	// Own marks a command whose argument has its own kind of completion
	// (a directory, a session title): the mid-input command menu never
	// opens in its arguments, also when no row matches (Claude Code
	// 2.1.341: "/add-dir /us" lists usr/, "/cd x /us" and "/resume x
	// /us" list nothing, "/effort lo /us" lists /usage).
	Own bool
}

// argDraft returns the draft when it is a slash command with arguments
// on one line and the caret at its end.
func (m *Model) argDraft() (string, bool) {
	if m.opts.CommandArgs == nil || len(m.buf) < 3 || m.buf[0] != '/' || m.cur != len(m.buf) {
		return "", false
	}
	sp := false
	for _, r := range m.buf {
		switch r {
		case '\n':
			return "", false
		case ' ':
			sp = true
		}
	}
	if !sp || m.firstTokenEnd() < 2 {
		return "", false
	}
	return string(m.buf), true
}

// argList is the completion list of the draft (cached per draft: the
// view asks for it several times a frame).
func (m *Model) argList() ArgList {
	in, ok := m.argDraft()
	if !ok {
		return ArgList{}
	}
	return m.opts.CommandArgs(in)
}

func argRows(l ArgList) []menuRow {
	out := make([]menuRow, len(l.Rows))
	for i, r := range l.Rows {
		r := r
		out[i] = menuRow{label: r.Label, desc: r.Desc, insert: r.Replacement, arg: &r}
	}
	return out
}

// argNameWidth is the value column of the argument rows: the longest
// value plus the pointer and a three-column gap.
func argNameWidth(rows []menuRow) int {
	w := 0
	for _, r := range rows {
		w = max(w, term.Width(r.label))
	}
	return w + 5
}

// acceptArg replaces the draft with the row's replacement.
func (m *Model) acceptArg(r menuRow) {
	m.pushUndo(false)
	m.buf = []rune(r.insert)
	m.cur = len(m.buf)
	m.changed()
}

// submitArg handles Enter while argument completions show: a row chosen
// with the arrow keys is taken (and the command runs unless the row
// leaves more to type); otherwise the command runs as typed. handled is
// true when Enter was used up.
func (m *Model) submitArg() (handled bool) {
	r, t, ok := m.selectedRow()
	if !ok || t.kind != menuArg || r.arg == nil {
		return false
	}
	if l := m.argList(); !m.menuMoved && !(l.SelectFirst && l.EnterTakes) {
		return false
	}
	m.acceptArg(r)
	return r.arg.Partial
}

// trimArgQuery is the lower-case query for the bold letters.
func trimArgQuery(q string) string { return strings.ToLower(strings.TrimSpace(q)) }
