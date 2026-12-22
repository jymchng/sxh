package app

import (
	"crypto/rand"
	"encoding/hex"
	"github.com/sxh-io/sxh/internal/ccprompt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// inflight tracks a submitted prompt until its turn shows up in the mirror
// (the optimistic "submitting" decoration, design §7.2).
type inflight struct {
	text   string
	turnID string // known once turn.submit returns
	at     time.Time
}

func newIdemKey() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "tui-" + hex.EncodeToString(b[:])
}

// busy reports whether a new prompt must wait: a turn is active, a submit
// is in flight, or the submitted turn has not finished yet.
func (m *Model) busy() bool {
	if m.s.ActiveTurn() != nil {
		return true
	}
	if m.pending == nil {
		return false
	}
	if m.pending.turnID == "" {
		return true // turn.submit in flight
	}
	t := m.s.Turn(m.pending.turnID)
	if t == nil || state.IsActiveTurn(t.Status) || t.Status == state.TurnQueued {
		return true
	}
	m.pending = nil // finished
	return false
}

// optimistic returns the prompt shown dimmed until its turn appears.
func (m *Model) optimistic() string {
	if m.pending == nil || (m.pending.turnID != "" && m.s.Turn(m.pending.turnID) != nil) {
		return ""
	}
	return m.pending.text
}

// sendPrompt submits now, queues in the daemon (turn_queue), or queues
// locally while a turn runs or the connection is down (D9 fallback).
func (m *Model) sendPrompt(text string, queue bool) tea.Cmd {
	connected := m.s.Conn().State == state.ConnConnected
	daemonQueue := m.gate(string(daemonlink.GateTurnQueue))
	if connected && m.shellHolding() {
		// A "!" command or its answer is running: like Claude Code, the
		// prompt waits for both (drainQueue sends it).
		m.queue = append(m.queue, promptInput(text))
		return nil
	}
	if connected && daemonQueue && (queue || m.busy()) {
		return m.doSubmit(text, true)
	}
	if !connected || queue || m.busy() {
		m.queue = append(m.queue, promptInput(text))
		if !connected {
			m.toasts.Show("queued until sxh-daemon is back", m.now, 3*time.Second)
		}
		return nil
	}
	return m.doSubmit(text, false)
}

func (m *Model) doSubmit(text string, queue bool) tea.Cmd {
	if !queue {
		m.pending = &inflight{text: text, at: m.now}
	}
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	o := daemonlink.SubmitOptions{IdempotencyKey: newIdemKey(), Queue: queue}
	for _, h := range submitOptionsHooks {
		h(m, text, &o)
	}
	wire := m.wireText(text, sid)
	o.Images = m.takeImages(text)
	return m.rpc("turn.submit", text, func() (any, error) {
		return link.Submit(ctx, sid, wire, o)
	})
}

// rememberPastes keeps the parts of a prompt with pastes (or with text
// that looks like a paste tag) until it is sent.
func (m *Model) rememberPastes(text string, parts []ccprompt.PasteSegment) {
	need := strings.Contains(text, "<")
	for _, p := range parts {
		need = need || p.Paste
	}
	if !need {
		return
	}
	if m.pasted == nil {
		m.pasted = map[string][]ccprompt.PasteSegment{}
	}
	m.pasted[text] = parts
}

// wireText is the text turn.submit sends for a prompt: as Claude Code
// 2.1.337 sends it, each paste between <pasted_content> tags whose id
// is derived from the session id, and paste tags typed in the prompt
// neutralised (ccprompt.TagPastes).
func (m *Model) wireText(text, sessionID string) string {
	parts, ok := m.pasted[text]
	if !ok {
		return text
	}
	delete(m.pasted, text)
	if len(parts) == 0 {
		return ccprompt.NeutralizePaste(text)
	}
	return ccprompt.TagPastes(parts, ccprompt.PasteID(sessionID))
}

// SubmitOptionsHook adjusts the turn.submit options of a prompt (e.g. a per-turn
// effort for the ultrathink keyword). Register from init().
type SubmitOptionsHook func(m *Model, text string, o *daemonlink.SubmitOptions)

var submitOptionsHooks []SubmitOptionsHook

// RegisterSubmitOptionsHook adds a SubmitOptionsHook.
func RegisterSubmitOptionsHook(h SubmitOptionsHook) {
	submitOptionsHooks = append(submitOptionsHooks, h)
}

// submitDone records the submitted turn id.
func (m *Model) submitDone(r rpcMsg) {
	if t, ok := r.value.(state.Turn); ok && r.err == nil && t.ID != "" {
		m.notePromptSent(t.ID, r.tag)
	}
	if m.pending == nil || m.pending.text != r.tag {
		return
	}
	if r.err != nil {
		m.pending = nil
		return
	}
	if t, ok := r.value.(state.Turn); ok && t.ID != "" {
		m.pending.turnID = t.ID
	} else {
		m.pending = nil
	}
}

// drainQueue runs the head of the local queue when the session is idle:
// a prompt is sent, a command or `!` input runs (midturn.go) once the
// daemon's own queue has started too.
func (m *Model) drainQueue() tea.Cmd {
	if len(m.queue) == 0 || m.s.Conn().State != state.ConnConnected || m.busy() || m.shellPending() {
		return nil
	}
	head := m.queue[0]
	if head.kind != inputPrompt && len(m.s.QueuedTurns()) > 0 && m.s.Info().Status != "PAUSED" {
		return nil // the daemon starts its queued turn first
	}
	m.queue = m.queue[1:]
	return m.runLocal(head)
}

func init() {
	// The prompt's "❯" is in the terminal's default colour while no turn
	// runs and dim while one does (Claude Code 2.1.341, live).
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		m.comp.SetPromptLit(m.s != nil && !m.busy())
		return nil
	})
}
