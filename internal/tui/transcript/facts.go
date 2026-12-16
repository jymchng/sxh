package transcript

import (
	"encoding/json"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// sessionFacts are the facts about the whole session that a block's
// cache key reads (PERF-TUI-13): the latest "!" item (only it shows its
// output whole) and the newest user record (a prompt, or a local command
// recorded as one), which decides whether the last turn's summary row
// names the background work still running (UserRecordAfter). Reading
// them from the items on every View cost a walk of the whole session per
// frame; they are kept up to date from the session's journal instead,
// once per change, looking only at the items it names.
type sessionFacts struct {
	s    *state.Session
	jpos int64
	ok   bool
	// shell is the id of the latest ItemUserShell ("" with none).
	shell string
	// userAt is the newest CreatedAt of a user record (zero with none).
	userAt time.Time
}

// facts returns the session facts, brought up to date with the journal.
func (m *Model) facts() *sessionFacts {
	f := &m.sfacts
	s := m.s
	if s == nil {
		*f = sessionFacts{}
		return f
	}
	pos := s.JournalPos()
	if f.ok && f.s == s && f.jpos == pos {
		return f
	}
	entries, next, ok := s.Journal(f.jpos)
	if !f.ok || f.s != s || !ok {
		f.recompute(s)
		f.jpos = next
		return f
	}
	shellAdded := false
	for _, e := range entries {
		it := e.Item
		if it == nil {
			continue
		}
		switch it.Type {
		case state.ItemUserShell:
			shellAdded = shellAdded || e.Added()
		case state.ItemUser:
			if it.CreatedAt.After(f.userAt) {
				f.userAt = it.CreatedAt
			}
		case "local_command":
			if !e.Added() {
				// A record changed in place may no longer count: the
				// newest one is looked for again.
				f.recompute(s)
				f.jpos = next
				return f
			}
			if localCommandIsUserRecord(it) && it.CreatedAt.After(f.userAt) {
				f.userAt = it.CreatedAt
			}
		}
	}
	if shellAdded {
		// An item can be inserted before others (local notices): the
		// latest one is the last in the list, found from the end.
		f.shell = latestItemOf(s, state.ItemUserShell)
	}
	f.jpos = next
	return f
}

// factsRecomputes counts the reads of every item (PERF-GUARD-01 tests).
var factsRecomputes int

// recompute reads the facts from every item (a Load, a rewind, another
// session, a journal read too late).
func (f *sessionFacts) recompute(s *state.Session) {
	factsRecomputes++
	f.s, f.ok = s, true
	f.shell = latestItemOf(s, state.ItemUserShell)
	f.userAt = time.Time{}
	for _, it := range s.Items() {
		switch it.Type {
		case state.ItemUser:
		case "local_command":
			if !localCommandIsUserRecord(it) {
				continue
			}
		default:
			continue
		}
		if it.CreatedAt.After(f.userAt) {
			f.userAt = it.CreatedAt
		}
	}
}

// localCommandIsUserRecord reports a local command that Claude Code
// records as a user message (no display-only "system" record).
func localCommandIsUserRecord(it *state.Item) bool {
	var c struct {
		Display string `json:"display"`
	}
	return json.Unmarshal(it.Content, &c) == nil && c.Display == ""
}

// userRecordAfter is UserRecordAfter(m.s, t) from the kept facts: a user
// record after t ended exists exactly when the newest one is after it.
func (m *Model) userRecordAfter(t *state.Turn) bool {
	if m.s == nil || t.CompletedAt == nil {
		return false
	}
	return m.facts().userAt.After(*t.CompletedAt)
}
