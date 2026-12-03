package app

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Queued prompts (COMP-30/31, design §5.6). Enter while a turn runs queues
// the prompt: in the daemon (turn.submit{queue:true}) when it has a turn
// queue, else locally (submit.go). Up on an empty composer takes all
// queued prompts back for editing (turn.queue.remove for daemon turns);
// Ctrl+X Ctrl+S / Alt+S sends the draft, or the queued prompts, to the
// running turn now (turn.steer, gated on turn_steer): the input shows as
// "Sent" until the turn takes it at its next tool round (turn.steered),
// and becomes a queued turn if the turn ends first. An Esc
// interrupt cancels only the active turn: queued turns stay queued and run
// next.

// queuedPlaceholder is the composer placeholder while prompts are queued.
const queuedPlaceholder = "Press up to edit queued messages"

func init() {
	RegisterKeyHook(takeBackQueued)
	RegisterLiveRows(func(m *Model, w int) []string { return m.steerLiveRows(w) })
	RegisterActionHandler(keymap.ComposerSendNow, func(m *Model, _ string) tea.Cmd { return m.sendNow() })
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		m.syncQueuePlaceholder()
		return nil
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(unqueuedMsg); ok {
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.unqueued(msg.(unqueuedMsg)) }
		}
		if _, ok := msg.(steeredMsg); ok {
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.steered(msg.(steeredMsg)) }
		}
		return nil
	})
}

// queuedCount is the number of prompts waiting (daemon and local).
func (m *Model) queuedCount() int { return len(m.s.QueuedTurns()) + len(m.queue) }

// syncQueuePlaceholder shows the take-back hint while prompts are queued
// (and leaves any other feature's placeholder alone).
func (m *Model) syncQueuePlaceholder() {
	cur := m.comp.Placeholder()
	switch {
	case m.queuedCount() > 0 && m.o.Role.CanSubmit():
		if cur == "" {
			m.comp.SetPlaceholder(queuedPlaceholder)
		}
	case cur == queuedPlaceholder:
		m.comp.SetPlaceholder("")
	}
}

// takeBackQueued is Up (or history:prev) on an empty composer while
// prompts are queued: all of them come back into the composer as one
// multi-line draft and leave the queue (COMP-29; turn.queue.remove for
// the daemon's queued turns).
func takeBackQueued(m *Model, msg tea.KeyPressMsg, a keymap.Action) (tea.Cmd, bool) {
	if msg.Keystroke() != "up" && a != keymap.HistoryPrev {
		return nil, false
	}
	if !m.comp.Empty() || m.comp.MenuOpen() || m.comp.Searching() || m.comp.Disabled() != "" || m.queuedCount() == 0 {
		return nil, false
	}
	if _, _, browsing := m.comp.HistoryPosition(); browsing {
		return nil, false
	}
	var texts []string
	var refs []queuedRef
	for _, t := range m.s.QueuedTurns() {
		texts = append(texts, t.Input)
		refs = append(refs, queuedRef{id: t.ID, text: t.Input})
	}
	for _, q := range m.queue {
		texts = append(texts, q)
		refs = append(refs, queuedRef{text: q})
	}
	m.queue = nil
	draft := strings.Join(texts, "\n")
	m.comp.SetValue(draft)
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	if refs[0].id == "" {
		return nil, true // local queue only (daemon turns come first)
	}
	return func() tea.Msg {
		r := unqueuedMsg{refs: refs, draft: draft}
		for i, q := range refs {
			if q.id == "" {
				continue
			}
			var out state.Turn
			if err := link.Call(ctx, "turn.queue.remove", map[string]any{"session_id": sid, "turn_id": q.id}, &out); err != nil {
				refs[i].started = true
				if r.err == nil {
					r.err = err
				}
			}
		}
		return r
	}, true
}

// queuedRef is one prompt taken back (id "" for the local queue).
type queuedRef struct {
	id, text string
	started  bool // turn.queue.remove failed: the turn already started
}

// unqueuedMsg is the outcome of a take-back.
type unqueuedMsg struct {
	refs  []queuedRef
	draft string
	err   error
}

// unqueued handles turns that could not be taken back (they had already
// started): they stay sent, so they leave the draft again when it is
// unchanged, and a toast says why.
func (m *Model) unqueued(r unqueuedMsg) tea.Cmd {
	if r.err == nil {
		return nil
	}
	n := 0
	var keep []string
	for _, q := range r.refs {
		if q.started {
			n++
		} else {
			keep = append(keep, q.text)
		}
	}
	if m.comp.Value() == r.draft {
		m.comp.SetValue(strings.Join(keep, "\n"))
	}
	m.toasts.Show(fmt.Sprintf("%d queued prompt(s) already started: %v", n, r.err), m.now, 6*time.Second)
	return nil
}

// sendNow steers the running turn with the draft, or else with the queued
// prompts (joined), which leave the queue (Ctrl+X Ctrl+S, Alt+S).
func (m *Model) sendNow() tea.Cmd {
	if !m.gate(string(daemonlink.GateSteer)) {
		return m.unavailable("sending to the running turn", string(daemonlink.GateSteer))
	}
	if !m.o.Role.CanSubmit() {
		return nil
	}
	t := m.s.ActiveTurn()
	if t == nil {
		if !m.comp.Empty() {
			return m.compResult(m.comp.Do("composer:submit")) // idle: an ordinary send
		}
		m.toasts.Show("no running turn to send to", m.now, 3*time.Second)
		return nil
	}
	var text string
	var remove []string
	if v := strings.TrimSpace(m.comp.Expanded()); v != "" && !m.comp.ShellMode() {
		text = v
		_ = m.comp.History().Append(historyEntry(m, v))
		m.comp.SetValue("")
	} else {
		var parts []string
		for _, q := range m.s.QueuedTurns() {
			parts = append(parts, q.Input)
			remove = append(remove, q.ID)
		}
		parts = append(parts, m.queue...)
		m.queue = nil
		text = strings.Join(parts, "\n\n")
	}
	if strings.TrimSpace(text) == "" {
		m.toasts.Show("nothing to send", m.now, 3*time.Second)
		return nil
	}
	return m.steer(t.ID, text, remove)
}

// steer calls turn.steer, then removes the queued turns it absorbed.
func (m *Model) steer(turnID, text string, remove []string) tea.Cmd {
	link, ctx, sid, key := m.o.Link, m.ctx, m.s.ID(), newIdemKey()
	return func() tea.Msg {
		var out steerResult
		err := link.Call(ctx, "turn.steer", map[string]any{
			"session_id": sid, "turn_id": turnID, "input": text, "idempotency_key": key,
		}, &out)
		if err == nil {
			for _, id := range remove {
				var t state.Turn
				_ = link.Call(ctx, "turn.queue.remove", map[string]any{"session_id": sid, "turn_id": id}, &t)
			}
		}
		return steeredMsg{text: text, res: out, err: err, fromDraft: len(remove) == 0}
	}
}

// steerResult is the turn.steer result: "pending" waits for the turn's
// next tool round; "queued" means the turn ended first and the input
// became a queued turn (queued_turn_id).
type steerResult struct {
	InputID      string `json:"input_id"`
	Outcome      string `json:"outcome"`
	QueuedTurnID string `json:"queued_turn_id"`
}

// steeredMsg is the turn.steer result.
type steeredMsg struct {
	text      string
	res       steerResult
	fromDraft bool
	err       error
}

func (m *Model) steered(r steeredMsg) tea.Cmd {
	if r.err != nil {
		if m.comp.Empty() {
			m.comp.SetValue(r.text) // nothing typed is lost
		}
		m.toasts.Show("send now failed: "+r.err.Error(), m.now, 6*time.Second)
		return nil
	}
	if r.res.Outcome == "queued" {
		m.toasts.Show("the turn had ended: queued as the next prompt", m.now, 4*time.Second)
		return nil
	}
	m.toasts.Show("sent to the running turn", m.now, 3*time.Second)
	return nil
}

// steerLiveRows shows input sent to the running turn until the turn takes
// it at its next tool round (turn.steered), where the transcript then
// shows it as a user message.
func (m *Model) steerLiveRows(w int) []string {
	ps := m.s.PendingSteers()
	if len(ps) == 0 {
		return nil
	}
	var out []string
	for _, p := range ps {
		out = append(out, transcript.UserPrompt(p.Input, w, m.trOptions(), transcript.UserPromptStyle{Glyph: true, Dim: true, MaxLines: 2})...)
		out = append(out, m.th.Render(theme.Subtle, term.Truncate("  "+m.g.Gutter+"  Sent · read after the current step", w)))
	}
	return out
}

// queuedHint is the suffix of the "⎿  Queued" row: how to send now, when
// the daemon can steer a running turn.
func (m *Model) queuedHint() string {
	if !m.gate(string(daemonlink.GateSteer)) || m.s.ActiveTurn() == nil {
		return ""
	}
	ks := m.keys.KeysFor(keymap.Composer, keymap.ComposerSendNow)
	if len(ks) == 0 {
		return ""
	}
	return " · " + keymap.FormatKeys(ks[0]) + " to send now"
}
