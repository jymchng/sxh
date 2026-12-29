package composer

import (
	"sort"
	"strconv"
	"strings"
)

// Ctrl+R opens Claude Code 2.1.339's history picker (COMP-06; the pane
// is internal/tui/dialogs/historypick). The composer gives it the
// prompts of a scope (PromptHistory) and takes the one chosen back
// (UseHistory); it has no search mode of its own any more.

// PromptHistory returns the prompts of scope s for the picker, newest
// first, each prompt once (its newest use), as Claude Code's history
// readTimestamped does: "everywhere" is the whole history file,
// "project" this workspace's prompts, "session" this session's (from
// any client). Drafts cleared with Ctrl+C are not prompts and are left
// out. failed reports a history file that exists but could not be read.
func (m *Model) PromptHistory(s Scope) (entries []HistoryEntry, failed bool) {
	local := m.history.Entries()
	all := local
	if m.opts.SessionPrompts != nil {
		if extra := m.opts.SessionPrompts(); len(extra) > 0 {
			all = append(append(make([]HistoryEntry, 0, len(local)+len(extra)), local...), extra...)
			sort.SliceStable(all, func(i, j int) bool { return all[i].TS.Before(all[j].TS) })
		}
	}
	seen := map[string]bool{}
	for i := len(all) - 1; i >= 0; i-- {
		e := all[i]
		switch s {
		case ScopeWorkspace:
			if e.Workspace != m.opts.Workspace {
				continue
			}
		case ScopeSession:
			if e.SessionID != m.opts.SessionID {
				continue
			}
		}
		k := historyKey(e)
		if seen[k] {
			continue
		}
		seen[k] = true
		entries = append(entries, e)
	}
	return entries, m.history.Failed()
}

// ForgetLastPrompt takes the newest prompt out of this run's history
// when it is text (History.ForgetLast).
func (m *Model) ForgetLastPrompt(text string) bool { return m.history.ForgetLast(text) }

// historyKey identifies a prompt for deduplication: its text as typed
// and its pasted texts (Claude Code keys on display + pastedContents).
func historyKey(e HistoryEntry) string {
	if e.Display == "" || len(e.Pastes) == 0 {
		return e.Text
	}
	ns := make([]int, 0, len(e.Pastes))
	for n := range e.Pastes {
		ns = append(ns, n)
	}
	sort.Ints(ns)
	var b strings.Builder
	b.WriteString(e.Display)
	for _, n := range ns {
		b.WriteString("\x00" + strconv.Itoa(n) + "\x00" + e.Pastes[n])
	}
	return b.String()
}

// UseHistory puts a prompt chosen in the picker in the composer, as
// typed (collapsed pastes stay `[Pasted text #N …]` placeholders), with
// the caret at the end; it is not submitted. A "!" prompt comes back in
// shell mode. Ctrl+- (undo) restores the draft it replaced.
func (m *Model) UseHistory(e HistoryEntry) {
	text, pastes := e.Text, map[int]string(nil)
	if e.Display != "" && len(e.Pastes) > 0 {
		text, pastes = e.Display, e.Pastes
	}
	shell := false
	if strings.HasPrefix(text, "!") && m.shellReason() == "" {
		text, shell = text[1:], true
	}
	m.pushUndo(false)
	m.endBrowse()
	m.clearedPending = false
	m.buf = []rune(text)
	m.cur = len(m.buf)
	m.shell = shell
	m.pastes = map[int]string{}
	m.lastPaste = 0
	for n, c := range pastes {
		m.pastes[n] = c
		m.pasteN = max(m.pasteN, n)
	}
	m.changed()
}
