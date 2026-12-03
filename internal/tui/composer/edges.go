package composer

import (
	tea "charm.land/bubbletea/v2"
)

// Up and Down at the edges of the draft (COMP-05, COMP-36; the decision
// table is docs/cc-parity/research/composer-keys.md).
//
// Up first moves the caret one visual row. On the first row it leaves the
// draft: the app takes queued prompts back (or selects one), else the
// composer walks to the older history entry. Down mirrors it on the last
// row: the newer history entry, the draft, then the footer. In vim NORMAL
// mode `k` on the first logical line and `j` on the last one do the same.

// caretRows returns the caret's visual row and the number of rows (as
// last laid out by View; logical lines before the first View).
func (m *Model) caretRows() (row, n int) {
	avail := m.lastAvail
	if avail <= 0 {
		avail = 1 << 30
	}
	rows := layoutRows(m.buf, avail)
	row, _ = caretRow(m.buf, rows, m.cur, avail)
	return row, len(rows)
}

// OnFirstRow reports the caret on the first visual row of the draft.
func (m *Model) OnFirstRow() bool {
	row, _ := m.caretRows()
	return row <= 0
}

// OnLastRow reports the caret on the last visual row of the draft.
func (m *Model) OnLastRow() bool {
	row, n := m.caretRows()
	return row >= n-1
}

// Browsing reports that a history entry is shown (Up was pressed).
func (m *Model) Browsing() bool { return m.histIdx >= 0 }

// ClearedDraftPending reports a draft cleared with Ctrl+C or Esc Esc that
// the next Up on the empty composer restores, before anything else.
func (m *Model) ClearedDraftPending() bool { return m.clearedPending && len(m.buf) == 0 && !m.shell }

// UpEdge reports that this key (or resolved action) is an Up press that
// leaves the draft: Up or history:prev with the caret on the first visual
// row, or vim NORMAL `k` on the first logical line. It is false while a
// menu or the history search owns the arrows.
func (m *Model) UpEdge(msg tea.KeyPressMsg, action string) bool {
	if !m.arrowsFree() {
		return false
	}
	if m.vimEdge(msg) == "k" {
		return true
	}
	return m.isArrow(msg, action, "up", ActionHistoryPrev) && m.OnFirstRow()
}

// DownEdge mirrors UpEdge: Down or history:next on the last visual row,
// or vim NORMAL `j` on the last logical line.
func (m *Model) DownEdge(msg tea.KeyPressMsg, action string) bool {
	if !m.arrowsFree() {
		return false
	}
	if m.vimEdge(msg) == "j" {
		return true
	}
	return m.isArrow(msg, action, "down", ActionHistoryNext) && m.OnLastRow()
}

func (m *Model) arrowsFree() bool {
	return m.disabled == "" && m.search == nil && !m.MenuOpen()
}

// isArrow matches the arrow key or its action, except where vim owns the
// key (VISUAL mode, or a pending NORMAL command).
func (m *Model) isArrow(msg tea.KeyPressMsg, action, key, act string) bool {
	if msg.Keystroke() != key && action != act {
		return false
	}
	if m.vim != nil && m.vim.mode != vimInsert && (m.vim.mode != vimNormal || len(m.vim.pending) > 0) {
		return false
	}
	return true
}

// vimEdge returns "k" or "j" when the key is that vim NORMAL motion with
// no count or operator pending and the caret is on the first (k) or last
// (j) logical line, where the motion cannot move and acts as Up or Down.
func (m *Model) vimEdge(msg tea.KeyPressMsg) string {
	if m.vim == nil || m.vim.mode != vimNormal || len(m.vim.pending) > 0 {
		return ""
	}
	switch vimKeyName(msg) {
	case "k":
		if lineStart(m.buf, m.cur) == 0 {
			return "k"
		}
	case "j":
		if lineEnd(m.buf, m.cur) >= len(m.buf) {
			return "j"
		}
	}
	return ""
}

// vimEdgeKey runs `k`/`j` at the edge: history, and for `j` outside
// history whatever takes Down past the end (the footer).
func (m *Model) vimEdgeKey(k string) Result {
	if k == "k" {
		m.historyPrev()
	} else {
		if !m.Browsing() {
			down := tea.KeyPressMsg{Code: tea.KeyDown}
			for _, fn := range m.interceptors {
				if r, ok := fn(m, down); ok {
					return r
				}
			}
		}
		m.historyNext()
	}
	m.vimClamp()
	return Result{Handled: true}
}
