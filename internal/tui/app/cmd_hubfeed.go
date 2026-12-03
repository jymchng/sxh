package app

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// The hub's live refresh (HUB-17). With events.subscribe_all the hub and
// the footer's `← N need you` / `← N done` re-read session.overview
// shortly after any session's lifecycle event instead of waiting for the
// next poll; the polls stay as a safety net (10 s while the hub is open).
// The feed is a change signal only, so a lost feed costs nothing but the
// fast refresh: it is reopened after a pause, then the overview is read.

const (
	feedDebounce = 250 * time.Millisecond
	feedRetry    = 5 * time.Second
	livePoll     = 10 * time.Second
)

type feedState struct {
	active, opening bool
	retryAt         time.Time
	cancel          context.CancelFunc
}

func hubFeed(m *Model) *feedState { return feature[feedState](m, "tui5.feed") }

type feedOpenMsg struct {
	ch     <-chan string
	cancel context.CancelFunc
	err    error
}

type feedEventMsg struct {
	ch <-chan string
	ok bool
}

func init() {
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case feedOpenMsg, feedEventMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.feedMsg(msg) }
		}
		return nil
	})
	RegisterDeadlineHook(func(m *Model) time.Time {
		if st := hubFeed(m); m.feedWanted() && !st.active && !st.opening {
			return st.retryAt
		}
		return time.Time{}
	})
	RegisterFrameHook(func(m *Model) tea.Cmd {
		st := hubFeed(m)
		if !m.feedWanted() || st.active || st.opening || m.now.Before(st.retryAt) {
			return nil
		}
		return m.openFeed()
	})
}

// feedWanted: sxhd offers the feed and the link can open it.
func (m *Model) feedWanted() bool {
	if !m.gate(string(daemonlink.GateGlobalEvents)) {
		return false
	}
	_, ok := m.o.Link.(daemonlink.GlobalFeed)
	return ok
}

func (m *Model) openFeed() tea.Cmd {
	st := hubFeed(m)
	st.opening = true
	feed := m.o.Link.(daemonlink.GlobalFeed)
	parent := m.ctx
	return func() tea.Msg {
		ctx, cancel := context.WithCancel(parent)
		ch, err := feed.SubscribeAll(ctx)
		if err != nil {
			cancel()
			return feedOpenMsg{err: err}
		}
		return feedOpenMsg{ch: ch, cancel: cancel}
	}
}

// feedWait waits for the next feed burst (tests replace it: the fixture
// runs commands synchronously).
var feedWait = waitFeed

// waitFeed delivers the next burst of feed events as one message
// (ok false: the feed ended).
func waitFeed(ch <-chan string) tea.Cmd {
	return func() tea.Msg {
		if _, ok := <-ch; !ok {
			return feedEventMsg{ch: ch}
		}
		for {
			select {
			case _, ok := <-ch:
				if !ok {
					return feedEventMsg{ch: ch, ok: true} // the next wait sees the end
				}
			default:
				return feedEventMsg{ch: ch, ok: true}
			}
		}
	}
}

func (m *Model) feedMsg(msg tea.Msg) tea.Cmd {
	st := hubFeed(m)
	switch r := msg.(type) {
	case feedOpenMsg:
		st.opening = false
		if r.err != nil {
			st.active, st.retryAt = false, m.now.Add(feedRetry)
			m.setLive(false)
			return nil
		}
		st.active, st.cancel = true, r.cancel
		m.setLive(true)
		m.refreshSoon(0) // events before the subscription: read the state once
		return feedWait(r.ch)
	case feedEventMsg:
		m.refreshSoon(feedDebounce)
		if r.ok {
			return feedWait(r.ch)
		}
		if st.cancel != nil {
			st.cancel()
		}
		st.active, st.cancel, st.retryAt = false, nil, m.now.Add(feedRetry)
		m.setLive(false)
	}
	return nil
}

// refreshSoon brings the next overview read forward to within d.
func (m *Model) refreshSoon(d time.Duration) {
	hs := hubUI(m)
	if hs.inflight {
		hs.again = true // the read in flight may predate the event
	}
	at := m.now.Add(d)
	if hs.pollAt.IsZero() || hs.pollAt.After(at) {
		hs.pollAt = at
	}
	if hs.bgPollAt.IsZero() || hs.bgPollAt.After(at) {
		hs.bgPollAt = at
	}
}

func (m *Model) setLive(on bool) {
	if h := m.hub(); h != nil {
		h.SetLive(on)
	}
}

// feedLive reports an open feed (the hub then polls every livePoll).
func (m *Model) feedLive() bool { return hubFeed(m).active }
