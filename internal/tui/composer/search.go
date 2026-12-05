package composer

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Ctrl+R reverse history search (design §5.4, COMP-06). While it is
// active the composer shows the current match with the query highlighted
// and the footer row reads `search prompts: <query>` (SearchLine).
//
//   - typing edits the query; Backspace deletes from it;
//   - Ctrl+R (historySearch:next) or Up moves to the next older match,
//     Down to the next newer one;
//   - the search starts "everywhere" (every prompt in the history file,
//     as Claude Code 2.1.336's Ctrl+R does); Ctrl+S (historySearch:scope)
//     cycles everywhere → session → project (this workspace);
//   - Enter or Tab (historySearch:accept) puts the match in the composer
//     without submitting; any other editing key accepts and then acts;
//   - Esc or Ctrl+C (historySearch:cancel) restores the original draft.

// Search actions (keymap context historySearch).
const (
	ActionSearchNext   = "historySearch:next"
	ActionSearchPrev   = "historySearch:prev"
	ActionSearchScope  = "historySearch:scope"
	ActionSearchAccept = "historySearch:accept"
	ActionSearchCancel = "historySearch:cancel"
)

type searchState struct {
	scope     Scope
	query     []rune
	list      []string // candidates, newest first
	idx       int      // current match in list; -1 = none
	orig      []rune
	origCur   int
	origShell bool
	failed    bool // the query matches nothing (the last match stays shown)
}

// Searching reports an active Ctrl+R search.
func (m *Model) Searching() bool { return m.search != nil }

// startSearch enters search mode (or moves to the next match).
func (m *Model) startSearch() Result {
	if m.search != nil {
		m.searchStep(1)
		return Result{Handled: true}
	}
	m.CloseMenu()
	m.endBrowse()
	m.search = &searchState{
		scope:     m.searchScope,
		orig:      append([]rune(nil), m.buf...),
		origCur:   m.cur,
		origShell: m.shell,
		idx:       -1,
	}
	m.search.list = m.scopeList(m.search.scope)
	m.research()
	return Result{Handled: true}
}

// searchFrom shows the first match at or after start in direction dir and
// reports whether one was found (the shown text is unchanged otherwise).
func (m *Model) searchFrom(start, dir int) bool {
	s := m.search
	q := strings.ToLower(string(s.query))
	for i := start; i >= 0 && i < len(s.list); i += dir {
		if strings.Contains(strings.ToLower(s.list[i]), q) {
			s.idx = i
			s.failed = false
			m.showMatch()
			return true
		}
	}
	return false
}

// research restarts the search from the newest candidate (after the
// query shrank or the scope changed). Without a match the original draft
// is shown.
func (m *Model) research() {
	s := m.search
	s.idx = -1
	if !m.searchFrom(0, 1) {
		s.failed = true
		m.buf, m.cur, m.shell = append([]rune(nil), s.orig...), s.origCur, s.origShell
	}
}

// searchStep moves to the next older (dir 1) or newer (dir -1) match; at
// either end the current match stays.
func (m *Model) searchStep(dir int) {
	s := m.search
	if s.idx < 0 {
		m.research()
		return
	}
	m.searchFrom(s.idx+dir, dir)
}

// showMatch puts the current match in the buffer with the caret at the
// matched text.
func (m *Model) showMatch() {
	s := m.search
	text := s.list[s.idx]
	shell := false
	if strings.HasPrefix(text, "!") && m.shellReason() == "" {
		text, shell = text[1:], true
	}
	m.buf = []rune(text)
	m.shell = shell
	m.cur = len(m.buf)
	if hl := m.searchHighlight(); hl.end > hl.start {
		m.cur = hl.start
	}
}

// searchHighlight is the first occurrence of the query in the buffer.
func (m *Model) searchHighlight() span {
	s := m.search
	if s == nil || len(s.query) == 0 || s.idx < 0 || s.failed {
		return span{}
	}
	lower := []rune(strings.ToLower(string(m.buf)))
	q := []rune(strings.ToLower(string(s.query)))
	if len(lower) != len(m.buf) {
		return span{} // case folding changed the length: skip the highlight
	}
	for i := 0; i+len(q) <= len(lower); i++ {
		if string(lower[i:i+len(q)]) == string(q) {
			return span{start: i, end: i + len(q)}
		}
	}
	return span{}
}

// searchDo runs a historySearch action.
func (m *Model) searchDo(action string) (Result, bool) {
	s := m.search
	if s == nil {
		return Result{}, false
	}
	switch action {
	case ActionSearchNext, ActionSearch:
		m.searchStep(1)
	case ActionSearchPrev:
		m.searchStep(-1)
	case ActionSearchScope:
		s.scope = s.scope.Next()
		m.searchScope = s.scope
		s.list = m.scopeList(s.scope)
		m.research()
	case ActionSearchAccept:
		m.acceptSearch()
	case ActionSearchCancel:
		m.cancelSearch()
	default:
		return Result{}, false
	}
	return Result{Handled: true}, true
}

// acceptSearch keeps the shown match as the draft.
func (m *Model) acceptSearch() {
	if m.search == nil {
		return
	}
	s := m.search
	m.search = nil
	if s.idx < 0 {
		m.buf, m.cur, m.shell = s.orig, s.origCur, s.origShell
		return
	}
	m.undo = append(m.undo, snapshot{buf: s.orig, cur: s.origCur})
	m.redo = nil
	m.cur = len(m.buf)
	m.changed()
}

// cancelSearch restores the draft from before the search.
func (m *Model) cancelSearch() {
	if m.search == nil {
		return
	}
	s := m.search
	m.search = nil
	m.buf, m.cur, m.shell = s.orig, s.origCur, s.origShell
	m.changed()
}

// searchKey handles keys while searching: text edits the query, Up/Down
// walk matches, Backspace shortens the query; any other key accepts the
// match and is then handled normally (handled=false).
func (m *Model) searchKey(msg tea.KeyPressMsg) (Result, bool) {
	s := m.search
	switch msg.Keystroke() {
	case "backspace", "ctrl+h":
		if len(s.query) > 0 {
			s.query = s.query[:len(s.query)-1]
			m.research()
		}
		return Result{Handled: true}, true
	case "up":
		m.searchStep(1)
		return Result{Handled: true}, true
	case "down":
		m.searchStep(-1)
		return Result{Handled: true}, true
	}
	if msg.Text != "" && !msg.Mod.Contains(tea.ModCtrl) && !msg.Mod.Contains(tea.ModAlt) && !msg.Mod.Contains(tea.ModSuper) {
		t := cleanTyped(msg.Text)
		if t == "" {
			return Result{Handled: true}, true
		}
		s.query = append(s.query, []rune(t)...)
		if !m.searchFrom(max(s.idx, 0), 1) {
			s.failed = true
		}
		return Result{Handled: true}, true
	}
	m.acceptSearch()
	return Result{}, false
}

// SearchLine renders the footer row of an active search at most w cells
// wide ("" when not searching): Claude Code's `search prompts: <query>`,
// `no matching prompt: <query>` when nothing matches, with the scope in
// parentheses when Ctrl+S narrowed it (`search prompts (session): …`).
func (m *Model) SearchLine(w int) string {
	s := m.search
	if s == nil {
		return ""
	}
	th := m.theme()
	q := term.Sanitize(string(s.query), term.Inline)
	label := "search prompts"
	if s.failed {
		label = "no matching prompt"
	}
	if s.scope != ScopeAll {
		label += " (" + s.scope.String() + ")"
	}
	line := "  " + th.Render(theme.Subtle, label+": ") + q
	return term.Truncate(line, w)
}
