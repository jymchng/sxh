package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// PushNotification in the terminal (PUSH-04..06): the TUI tells the
// daemon what Claude Code's presence check reads (terminal focus and
// keypresses, session.presence), raises the desktop notification a
// PushNotification call sent ("Terminal notification sent."), and
// shows the call's result line as Claude Code does.

// presenceInteractEvery throttles keypress reports.
const presenceInteractEvery = 10 * time.Second

type pushState struct {
	sid        string    // session the last report was for
	focusSent  int       // 0 unknown, 1 focused, 2 blurred
	lastInter  time.Time // last keypress report
	notified   map[string]bool
	seededSids map[string]bool
	// The PushNotification scan is incremental (PERF-TUI-01): pending
	// holds the message of each PushNotification call of scanSid whose
	// result has not rung yet; the change hook looks only at the items
	// a change names. scanLen and scanLast mark the item list the state
	// is up to date with: a list changed without a change hook (a
	// session loaded or swapped outside the event stream) is scanned
	// whole once.
	pending  map[string]string
	scanSid  string
	scanLen  int
	scanLast *state.Item
}

func init() {
	RegisterUpdateHook(func(m *Model, msg tea.Msg) tea.Cmd {
		return tea.Batch(m.reportPresence(msg), m.pushDesktopNotify())
	})
	RegisterChangeHook(func(m *Model, ch state.Change) tea.Cmd { return m.pushNotifyChange(ch) })
	transcript.RegisterTool("PushNotification", transcript.ToolRenderer{
		Title: "PushNotification",
		Arg:   func(args json.RawMessage) string { return pushMessageArg(args) },
		Body:  pushResultBody,
	})
}

// reportPresence sends session.presence on attach, on focus changes and
// (throttled) on keypresses.
func (m *Model) reportPresence(msg tea.Msg) tea.Cmd {
	if m.o.Link == nil || !m.gate(string(daemonlink.GatePush)) || m.s.ID() == "" {
		return nil
	}
	st := feature[pushState](m, "push")
	params := map[string]any{"session_id": m.s.ID()}
	send := false
	if st.sid != m.s.ID() {
		st.sid, st.focusSent, st.lastInter = m.s.ID(), 0, time.Time{}
		send = true
		if m.ti.blurred {
			params["focused"], st.focusSent = false, 2
		}
	}
	switch msg.(type) {
	case tea.FocusMsg:
		if st.focusSent != 1 {
			params["focused"], st.focusSent, send = true, 1, true
		}
	case tea.BlurMsg:
		if st.focusSent != 2 {
			params["focused"], st.focusSent, send = false, 2, true
		}
	case tea.KeyPressMsg, tea.PasteMsg:
		if m.now.Sub(st.lastInter) >= presenceInteractEvery {
			params["interacted"], st.lastInter, send = true, m.now, true
		}
	}
	if !send {
		return nil
	}
	link, ctx := m.o.Link, m.ctx
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_ = link.Call(c, "session.presence", params, nil)
		return nil
	}
}

// pushDesktopNotify raises the terminal notification of a
// PushNotification call whose result says it was sent here. Results
// already in the session when it was first seen (history) do not ring.
//
// It runs after every Update, so it costs O(1) unless the item list
// changed in a way no change hook reported (pushNotifyChange follows
// the event stream item by item): then it scans the session once.
func (m *Model) pushDesktopNotify() tea.Cmd {
	sid := m.s.ID()
	if sid == "" {
		return nil
	}
	st := feature[pushState](m, "push")
	if st.upToDate(sid, m.s.Items()) {
		return nil
	}
	return m.pushScanAll(st)
}

// pushNotifyChange looks at the items an applied event batch added or
// changed.
func (m *Model) pushNotifyChange(ch state.Change) tea.Cmd {
	sid := m.s.ID()
	if sid == "" {
		return nil
	}
	st := feature[pushState](m, "push")
	if ch.Reset || st.scanSid != sid || st.notified == nil {
		return m.pushScanAll(st)
	}
	var cmds []tea.Cmd
	for _, id := range ch.Items {
		if it := m.s.Item(id); it != nil {
			cmds = append(cmds, m.pushVisit(st, sid, it, false))
		}
	}
	st.mark(sid, m.s.Items())
	return tea.Batch(cmds...)
}

func (st *pushState) upToDate(sid string, items []*state.Item) bool {
	if st.scanSid != sid || len(items) != st.scanLen {
		return false
	}
	return len(items) == 0 || items[len(items)-1] == st.scanLast
}

func (st *pushState) mark(sid string, items []*state.Item) {
	st.scanSid, st.scanLen, st.scanLast = sid, len(items), nil
	if len(items) > 0 {
		st.scanLast = items[len(items)-1]
	}
}

// pushScanAll scans the whole session: on the first sight of a session
// (seeding: what is there does not ring) and after a reload.
func (m *Model) pushScanAll(st *pushState) tea.Cmd {
	sid := m.s.ID()
	if st.notified == nil {
		st.notified, st.seededSids = map[string]bool{}, map[string]bool{}
	}
	seeding := !st.seededSids[sid]
	st.seededSids[sid] = true
	st.pending = map[string]string{}
	items := m.s.Items()
	var cmds []tea.Cmd
	for _, it := range items {
		cmds = append(cmds, m.pushVisit(st, sid, it, seeding))
	}
	st.mark(sid, items)
	return tea.Batch(cmds...)
}

// pushVisit records a PushNotification call, or rings for the result of
// a recorded one (once per call).
func (m *Model) pushVisit(st *pushState, sid string, it *state.Item, seeding bool) tea.Cmd {
	switch it.Type {
	case state.ItemToolCall:
		id, name, args := it.ToolCall()
		if name != "PushNotification" || st.notified[sid+"|"+id] {
			return nil
		}
		st.pending[id] = pushMessageArg(args)
		if seeding {
			// Its result, if any, comes later in the list.
			return nil
		}
		if res := m.s.ToolResult(id); res != nil && res != it {
			return m.pushVisit(st, sid, res, false)
		}
	case state.ItemToolResult:
		id, out, isErr := it.ToolResult()
		msg, ok := st.pending[id]
		if !ok || isErr || st.notified[sid+"|"+id] {
			return nil
		}
		st.notified[sid+"|"+id] = true
		delete(st.pending, id)
		if seeding || !strings.HasPrefix(out, "Terminal notification sent.") {
			return nil
		}
		return m.pushNotifySeq(msg)
	}
	return nil
}

func (m *Model) pushNotifySeq(body string) tea.Cmd {
	ch := m.o.TurnNotify
	if ch == "" || ch == term.NotifyNone {
		return nil
	}
	name := m.s.Info().Name
	if name == "" {
		name = m.s.ID()
	}
	seq := term.NotifySeq(term.ResolveNotify(ch, m.getenv), "sxh · "+name, body, m.o.Term.InTmux)
	if seq == "" {
		return nil
	}
	return tea.Raw(seq)
}

func pushMessageArg(args []byte) string {
	var a struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(args, &a)
	return a.Message
}

// pushResultBody is Claude Code's result line of a PushNotification
// call (its renderToolResultMessage).
func pushResultBody(call, result *state.Item, c transcript.RenderCtx) []string {
	if result == nil {
		return nil
	}
	_, out, isErr := result.ToolResult()
	if isErr {
		return nil
	}
	var line string
	switch {
	case strings.HasPrefix(out, "Push not sent"):
		line = `Not sent because "Push when Claude decides" is disabled in /config.`
	case strings.HasPrefix(out, "Not sent"):
		line = "Not sent because you're active in this terminal."
	case strings.Contains(out, "Mobile push not sent (no ntfy"):
		if strings.HasPrefix(out, "Terminal notification sent.") {
			line = "Terminal notification sent."
		} else {
			line = "Not sent — no push channel is configured (pushNotifications setting)."
		}
	case strings.Contains(out, "Mobile push not sent ("):
		line = strings.TrimPrefix(out, "Terminal notification sent. ")
	case strings.HasPrefix(out, "Terminal notification sent."):
		line = "Terminal and mobile notification sent."
	default:
		line = "Mobile notification sent."
	}
	th, g := c.O.Theme, c.O.Glyphs
	return []string{"  " + th.Render(theme.Subtle, g.Gutter) + " " + transcript.Gap(g) + line}
}

// pushSeedOlder records the items of a page of older history put in
// front (history_pages.go): history, so nothing rings for them.
func (m *Model) pushSeedOlder(older []*state.Item) {
	sid := m.s.ID()
	st := feature[pushState](m, "push")
	if sid == "" || st.scanSid != sid || st.notified == nil {
		return // not scanned yet: the first scan seeds everything
	}
	for _, it := range older {
		m.pushVisit(st, sid, it, true)
		if it.Type != state.ItemToolCall {
			continue
		}
		// A result already loaded (the tail) was seen before its call:
		// it is history too.
		if id, _, _ := it.ToolCall(); id != "" && m.s.ToolResult(id) != nil {
			if _, ok := st.pending[id]; ok {
				st.notified[sid+"|"+id] = true
				delete(st.pending, id)
			}
		}
	}
	st.mark(sid, m.s.Items())
}
