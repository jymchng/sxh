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
	seen       int // items scanned at the last update
}

func init() {
	RegisterUpdateHook(func(m *Model, msg tea.Msg) tea.Cmd {
		return tea.Batch(m.reportPresence(msg), m.pushDesktopNotify())
	})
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
func (m *Model) pushDesktopNotify() tea.Cmd {
	sid := m.s.ID()
	if sid == "" {
		return nil
	}
	st := feature[pushState](m, "push")
	if st.notified == nil {
		st.notified, st.seededSids = map[string]bool{}, map[string]bool{}
	}
	seeding := !st.seededSids[sid]
	st.seededSids[sid] = true
	items := m.s.Items()
	if !seeding && len(items) == st.seen && !m.busy() {
		return nil
	}
	st.seen = len(items)
	var calls map[string]string
	var cmds []tea.Cmd
	for _, it := range items {
		switch it.Type {
		case state.ItemToolCall:
			if id, name, args := it.ToolCall(); name == "PushNotification" {
				if calls == nil {
					calls = map[string]string{}
				}
				calls[id] = pushMessageArg(args)
			}
		case state.ItemToolResult:
			id, out, isErr := it.ToolResult()
			msg, ok := calls[id]
			if !ok || isErr || st.notified[sid+"|"+id] {
				continue
			}
			st.notified[sid+"|"+id] = true
			if seeding || !strings.HasPrefix(out, "Terminal notification sent.") {
				continue
			}
			if c := m.pushNotifySeq(msg); c != nil {
				cmds = append(cmds, c)
			}
		}
	}
	return tea.Batch(cmds...)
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
	return []string{"  " + th.Render(theme.Subtle, g.Gutter) + "  " + line}
}
