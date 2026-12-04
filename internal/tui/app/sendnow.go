package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// Send now with turn.send_now (COMP-30, composer-keys.md §9.7). Claude
// Code's Ctrl+X Ctrl+S does not steer: it raises the queued prompts and
// moves the running tool calls that can move (shells, foreground
// subagents) to the background without stopping them, so the turn reaches
// its tool-round boundary at once and takes the prompts there; when
// nothing can move it interrupts the turn and the queue runs next. The
// daemon does all of it; the TUI queues the draft first, then asks.
// Claude Code shows no notice for any of it (2.1.336, observed: the moved
// shell's row and the delivered prompt are the only trace), so the
// turn.send_now progress events draw nothing.

// sendNowResult is the turn.send_now result.
type sendNowResult struct {
	Outcome string   `json:"outcome"`
	TurnID  string   `json:"turn_id"`
	Queued  []string `json:"queued_turn_ids"`
}

// sentNowMsg reports the queued draft and the turn.send_now call.
type sentNowMsg struct {
	texts []string // prompts queued for the send (restored on failure)
	res   sendNowResult
	err   error
}

// sendQueuedNow queues the draft (and any local queue), then calls
// turn.send_now. interrupt=true is the empty-Enter path (Claude Code's
// `dGt`): interrupt the turn and run the queue next.
func (m *Model) sendQueuedNow(interrupt bool) tea.Cmd {
	var texts []string
	if v := strings.TrimSpace(m.comp.Expanded()); v != "" && !m.comp.ShellMode() && m.queueSelIndex() < 0 {
		if strings.HasPrefix(v, "/") {
			// A slash command is never sent into a running turn: it
			// queues as usual (composer-keys.md §9.4).
			return m.compResult(m.comp.Do("composer:submit"))
		}
		_ = m.comp.History().Append(historyEntry(m, v))
		m.comp.SetValue("")
		texts = append(texts, v)
	}
	texts = append(m.localPrompts(), texts...) // the local queue is older
	m.dropLocalPrompts()                       // commands and `!` input stay queued (midturn.go)
	queueUI(m).sel = nil
	if len(texts) == 0 && len(m.s.QueuedUserTurns()) == 0 {
		return nil // nothing to send (Claude Code: the key does nothing)
	}
	opts := make([]daemonlink.SubmitOptions, len(texts))
	for i, t := range texts {
		opts[i] = daemonlink.SubmitOptions{IdempotencyKey: newIdemKey(), Queue: true}
		for _, h := range submitOptionsHooks {
			h(m, t, &opts[i])
		}
	}
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return func() tea.Msg {
		for i, t := range texts {
			if _, err := link.Submit(ctx, sid, t, opts[i]); err != nil {
				return sentNowMsg{texts: texts[i:], err: err}
			}
		}
		var out sendNowResult
		p := map[string]any{"session_id": sid}
		if interrupt {
			p["interrupt"] = true
		}
		err := link.Call(ctx, "turn.send_now", p, &out)
		return sentNowMsg{res: out, err: err}
	}
}

func (m *Model) sentNow(r sentNowMsg) tea.Cmd {
	if r.err == nil {
		return nil
	}
	if len(r.texts) > 0 && m.comp.Empty() {
		m.comp.SetValue(strings.Join(r.texts, "\n")) // nothing typed is lost
	}
	return m.failed("send now", r.err)
}

func init() {
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(sentNowMsg); ok {
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.sentNow(msg.(sentNowMsg)) }
		}
		return nil
	})
}
