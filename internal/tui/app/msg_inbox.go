package app

// Messages waiting for the viewed session (MSG-16) and the refused-agent
// banner of a child a human stopped (MSG-04), PART-X. The live area shows
// the viewed session's undelivered agent messages above the queued
// prompts, dim like queued input, read from session.messages {state:
// pending}; the same call says whether agents' messages are refused
// (agent_messages_refused), which shows the banner
// `messages from agents are refused until you send something`.
// The list is re-read on attach and whenever a message event or a turn
// change arrives (one call in flight; a change meanwhile re-reads once).

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// RefusedBanner is the child-view banner of MSG-04.
const RefusedBanner = "messages from agents are refused until you send something"

// inboxShown bounds the waiting messages drawn in the live area.
const inboxShown = 3

type inboxMsg struct {
	FromLabel string `json:"from_label"`
	FromID    string `json:"from_session_id"`
	Kind      string `json:"kind"`
	Text      string `json:"text"`
	Summary   string `json:"summary"`
}

type inboxState struct {
	sid      string
	msgs     []inboxMsg
	queued   int
	refused  bool
	loading  bool
	dirty    bool
	loadedOK bool
}

func inbox(m *Model) *inboxState { return feature[inboxState](m, "partx.inbox") }

func init() {
	RegisterAttachHook(func(m *Model) tea.Cmd {
		st := inbox(m)
		if st.sid != m.s.ID() {
			*st = inboxState{sid: m.s.ID()}
		}
		return m.readInbox()
	})
	RegisterChangeHook(func(m *Model, ch state.Change) tea.Cmd {
		if ch.Workers || ch.Reset || (ch.Turns && inbox(m).refused) {
			return m.readInbox()
		}
		return nil
	})
	RegisterLiveRows(func(m *Model, w int) []string { return m.inboxRows(w) })
}

// readInbox re-reads the viewed session's waiting messages.
func (m *Model) readInbox() tea.Cmd {
	if !m.gate(string(daemonlink.GateSessionMessages)) || m.o.Link == nil || m.s.ID() == "" {
		return nil
	}
	st := inbox(m)
	if st.sid != m.s.ID() {
		*st = inboxState{sid: m.s.ID(), loading: st.loading, dirty: st.dirty}
	}
	if st.loading {
		st.dirty = true
		return nil
	}
	st.loading = true
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return async(func() func(*Model) tea.Cmd {
		var r struct {
			Messages []inboxMsg `json:"messages"`
			Queued   int        `json:"queued_messages"`
			Refused  bool       `json:"agent_messages_refused"`
		}
		err := link.Call(ctx, "session.messages", map[string]any{"session_id": sid, "state": "pending", "limit": 50}, &r)
		return func(m *Model) tea.Cmd {
			st := inbox(m)
			st.loading = false
			if m.s.ID() != sid {
				*st = inboxState{sid: m.s.ID()}
				return m.readInbox()
			}
			st.sid = sid
			if err == nil {
				// Newest first from the daemon; show them in arrival order.
				msgs := make([]inboxMsg, 0, len(r.Messages))
				for i := len(r.Messages) - 1; i >= 0; i-- {
					msgs = append(msgs, r.Messages[i])
				}
				st.msgs, st.queued, st.refused, st.loadedOK = msgs, r.Queued, r.Refused, true
			}
			if st.dirty {
				st.dirty = false
				return m.readInbox()
			}
			return nil
		}
	})
}

// inboxRows renders the banner and the waiting messages:
//
//	⚠ messages from agents are refused until you send something
//	✉ @api-worker · tests pass on linux
//	  ⎿  1 message waiting · read at the next tool round
func (m *Model) inboxRows(w int) []string {
	st := inbox(m)
	if st.sid != m.s.ID() || !st.loadedOK {
		return nil
	}
	var out []string
	if st.refused {
		out = append(out, m.th.Render(theme.Warning, term.TruncateWith("  "+m.g.Warning+" "+RefusedBanner, w, m.g.Ellipsis)))
	}
	if len(st.msgs) == 0 {
		return out
	}
	shown := st.msgs
	if len(shown) > inboxShown {
		shown = shown[len(shown)-inboxShown:]
	}
	for _, msg := range shown {
		from := msg.FromLabel
		if from == "" {
			from = msg.FromID
		}
		line := msg.Summary
		if line == "" {
			line = strings.TrimSpace(msg.Text)
			if i := strings.IndexByte(line, '\n'); i >= 0 {
				line = line[:i]
			}
		}
		head := "  " + m.g.Message + " @" + from
		if msg.Kind == "task" {
			head += " (task)"
		}
		row := term.Sanitize(head+" "+m.g.Sep+" "+line, term.Inline)
		out = append(out, m.th.Render(theme.Subtle, term.TruncateWith(row, w, m.g.Ellipsis)))
	}
	n := st.queued
	if n < len(st.msgs) {
		n = len(st.msgs)
	}
	label := fmt.Sprintf("%d message waiting", n)
	if n != 1 {
		label = fmt.Sprintf("%d messages waiting", n)
	}
	if extra := n - len(shown); extra > 0 {
		label += fmt.Sprintf(" (%d more not shown)", extra)
	}
	label += " " + m.g.Sep + " read at the next tool round"
	if m.s.ActiveTurn() == nil {
		label = strings.TrimSuffix(label, " "+m.g.Sep+" read at the next tool round") + " " + m.g.Sep + " read when this session next runs"
	}
	out = append(out, m.th.Render(theme.Subtle, term.TruncateWith("    "+m.g.Gutter+"  "+label, w, m.g.Ellipsis)))
	return out
}
