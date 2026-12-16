package app

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Older history in pages (PERF-HIST-05, -06, PERF-TUI-19). An attach
// loads the newest items (daemonlink.AttachTail); the rest comes in
// pages, one request at a time:
//   - when the transcript's view comes within one screen of the first
//     loaded row (scrolling up, a jump to the top, the ctrl+o view), the
//     previous page is put in front without moving what is on screen;
//   - a feature that reads the whole history (search, /export, /copy,
//     the rewind picker, `[` and `v`, ...) asks for all of it with
//     whenHistory, and runs once every page is in.
//
// While a page loads nothing extra is drawn, so a screen is the same as
// with a full attach once the items it shows are loaded.

// historyPage is the size of a page asked for while scrolling; a feature
// that needs everything asks for bigger pages.
const (
	historyPage    = daemonlink.DefaultTailItems
	historyPageAll = 1000
)

// historyPageMsg is a page of older items.
type historyPageMsg struct {
	sid    string
	gen    int64
	before int64
	page   state.Page
	err    error
}

// historyState is the paging of the current session.
type historyState struct {
	inflight bool
	sid      string
	// all: every page is wanted (a whole-history feature waits).
	all     bool
	waiters []func(m *Model) tea.Cmd
	// failed: the last request failed; paging stops until the next
	// whole-history request (the transcript shows what is loaded).
	failed bool
	// pages counts the pages applied (tests).
	pages int
	// want: a reader outside Update (the composer's prompt history)
	// read the loaded items while older ones were not loaded; the rest
	// is read after this Update.
	want bool
}

// histUI is the paging state of the current session (a new session
// starts over; a page of the previous one is dropped when it comes).
func histUI(m *Model) *historyState {
	st := feature[historyState](m, "history")
	if sid := m.s.ID(); st.sid != sid {
		*st = historyState{sid: sid}
	}
	return st
}

// whenHistory runs then once every item of the session is loaded: at
// once when it is, else after the pages (fetched in the background; keys
// and events are handled meanwhile). A failure to page runs then with
// what is loaded.
func (m *Model) whenHistory(then func(m *Model) tea.Cmd) tea.Cmd {
	if !m.s.HasOlder() {
		return then(m)
	}
	st := histUI(m)
	st.all, st.failed = true, false
	st.waiters = append(st.waiters, then)
	return m.fetchOlder()
}

// pageOlderIfNear asks for the previous page when the transcript's view
// is within one screen of the first loaded row. It runs after every
// Update: without older items it costs one comparison.
func (m *Model) pageOlderIfNear() tea.Cmd {
	if !m.s.HasOlder() {
		return nil
	}
	st := histUI(m)
	if st.want {
		st.want = false
		return m.whenHistory(func(*Model) tea.Cmd { return nil })
	}
	if st.inflight || st.failed {
		return nil
	}
	if !m.tr.NearTop() {
		return nil
	}
	return m.fetchOlder()
}

// fetchOlder requests the page before the loaded items (one at a time).
func (m *Model) fetchOlder() tea.Cmd {
	st := histUI(m)
	sid := m.s.ID()
	if st.inflight || !m.s.HasOlder() {
		return nil
	}
	st.inflight = true
	link, ctx, gen, before := m.o.Link, m.ctx, m.s.HistoryGen(), m.s.OlderBefore()
	limit := historyPage
	if st.all {
		limit = historyPageAll
	}
	return func() tea.Msg {
		p, err := daemonlink.OlderItems(ctx, link, sid, before, limit)
		return historyPageMsg{sid: sid, gen: gen, before: before, page: p, err: err}
	}
}

// applyHistoryPage puts a page in front of the loaded items.
func (m *Model) applyHistoryPage(r historyPageMsg) tea.Cmd {
	if r.sid != m.s.ID() {
		return nil // another session's: its own paging starts over
	}
	st := histUI(m)
	st.inflight = false
	if r.err != nil {
		st.failed = true
		return m.runHistoryWaiters()
	}
	n0 := len(m.s.Items())
	ch, ok := m.s.Prepend(r.page, r.gen)
	if !ok {
		// Overtaken by a Load or a rewind: ask again under the new
		// generation (when anything is still missing).
		if st.all {
			return m.fetchOlder()
		}
		return nil
	}
	st.pages++
	items := m.s.Items()
	m.pushSeedOlder(items[:len(items)-n0])
	m.tr.Sync(m.s, ch)
	if m.s.HasOlder() && st.all {
		return m.fetchOlder()
	}
	if !m.s.HasOlder() {
		return m.runHistoryWaiters()
	}
	return nil
}

// runHistoryWaiters runs the features that waited for the history.
func (m *Model) runHistoryWaiters() tea.Cmd {
	st := histUI(m)
	ws := st.waiters
	st.waiters, st.all = nil, false
	var cmds []tea.Cmd
	for _, fn := range ws {
		cmds = append(cmds, fn(m))
	}
	return tea.Batch(cmds...)
}

// loadAllHistory is a whole-history load for a caller outside Update
// (tests, a print path): every page, applied in order.
func loadAllHistory(ctx context.Context, link daemonlink.Link, s *state.Session) error {
	for s.HasOlder() {
		p, err := daemonlink.OlderItems(ctx, link, s.ID(), s.OlderBefore(), historyPageAll)
		if err != nil {
			return err
		}
		if _, ok := s.Prepend(p, s.HistoryGen()); !ok {
			return nil
		}
	}
	return nil
}

func init() {
	// A goal run older than the loaded turns: its summary row counts
	// from its first turn (transcript.GoalRunUnloaded).
	RegisterAttachHook(func(m *Model) tea.Cmd {
		if transcript.GoalRunUnloaded(m.s) {
			return m.whenHistory(func(*Model) tea.Cmd { return nil })
		}
		return nil
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(historyPageMsg); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd { return m.applyHistoryPage(msg.(historyPageMsg)) }
	})
}
