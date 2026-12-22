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
//
// Slash commands and `!` input (Claude Code 2.1.341, live 2026-12-11;
// docs/cc-parity/knowledge/14-tui.md "Send now with slash commands"):
//   - a `!` draft is queued as Enter queues it, and nothing is sent now;
//   - a slash command draft is submitted as Enter submits it (an
//     immediate command runs, any other is queued), then the queue is
//     sent now;
//   - a queued custom command or skill is delivered into the running
//     turn, as a prompt is (`❯ /name args`, then its prompt);
//   - any other queued command pushes the turn to its end (feature
//     send_now_held): a running shell or subagent moves to the
//     background, the turn ends at that tool round without asking the
//     model again (or is interrupted while the model answers), and the
//     command runs at once; prompts delivered with it keep the turn
//     going, and the command then waits for its end;
//   - with only `!` input queued, the turn is interrupted and the
//     input runs next.
func (m *Model) sendQueuedNow(interrupt bool) tea.Cmd {
	var texts []string
	var first tea.Cmd
	if v := strings.TrimSpace(m.comp.Expanded()); v != "" {
		switch {
		case m.comp.ShellMode():
			// Claude Code queues `!` input and sends nothing now.
			return m.compResult(m.comp.Do("composer:submit"))
		case strings.HasPrefix(v, "/"):
			first = m.compResult(m.comp.Do("composer:submit"))
			if m.s.ActiveTurn() == nil {
				return first
			}
		default:
			_ = m.comp.History().Append(historyEntry(m, v))
			m.comp.SetValue("")
			texts = append(texts, v)
		}
	}
	if m.gate(string(daemonlink.GateSendNowHeld)) && m.shellBlocksSendNow(len(texts) > 0) {
		// `!` input queued before something send now would raise:
		// Claude Code raises nothing behind it and interrupts the turn;
		// the queue then runs in order, the `!` input first (the draft
		// waits behind it here).
		for _, t := range texts {
			m.queuePrompt(t)
		}
		return tea.Batch(first, m.submitNow(nil, nil, "", true, true))
	}
	local := m.localPrompts() // older than the draft
	m.dropLocalPrompts()      // commands and `!` input stay queued (midturn.go)
	held, now := m.queuedCommandsNow()
	shells := false
	for _, q := range m.queue {
		shells = shells || q.kind == inputShell
	}
	raise := len(local)+len(texts) > 0 || len(m.s.QueuedUserTurns()) > 0 || len(now) > 0
	if !raise && !held && !shells {
		return first // nothing to send (Claude Code: the key does nothing)
	}
	if !m.gate(string(daemonlink.GateSendNowHeld)) {
		held, shells = false, false // an older daemon: commands wait for the turn's end
		if !raise {
			return first
		}
	}
	if !raise && !held {
		interrupt, held = true, true // only `!` input: Claude Code interrupts the turn (nothing raised)
	}
	var renders []tea.Cmd
	for _, q := range now {
		renders = append(renders, m.sendCommandNow(q))
	}
	if len(now) > 0 {
		// The commands' own send now says what stays held, so that the
		// turn does not end before they are delivered.
		midTurnUI(m).nowHeld, held = held, false
		if len(local)+len(texts) == 0 && len(m.s.QueuedUserTurns()) == 0 && !interrupt {
			return tea.Batch(append([]tea.Cmd{first}, renders...)...)
		}
	}
	return tea.Batch(append([]tea.Cmd{first, m.submitNow(local, texts, "", held, interrupt)}, renders...)...)
}

// shellBlocksSendNow reports `!` input queued before an entry send now
// would raise: a slash command after it in the local queue, a prompt of
// the daemon's queue or of the local queue queued after it, or a draft
// (draft: one is being sent). Claude Code's raise stops behind it
// ("behind_earlier") and the key falls back to interrupting the turn.
func (m *Model) shellBlocksSendNow(draft bool) bool {
	seen := false
	var prior map[string]bool
	for _, q := range m.queue {
		switch {
		case q.kind == inputShell:
			if !seen {
				seen, prior = true, q.prior
			}
		case seen:
			return true // a command or a prompt behind it
		}
	}
	if !seen {
		return false
	}
	if draft {
		return true
	}
	for _, t := range m.s.QueuedUserTurns() {
		if !prior[t.ID] {
			return true
		}
	}
	return false
}

// queuedCommandsNow takes the custom commands and skills out of the
// local queue (send now delivers them into the running turn) and
// reports whether other slash commands stay queued (held).
func (m *Model) queuedCommandsNow() (held bool, now []localInput) {
	if !m.gate(string(daemonlink.GateSendNowHeld)) {
		return false, nil
	}
	keep := m.queue[:0:0]
	for _, q := range m.queue {
		if q.kind == inputCommand {
			typed, _, _ := strings.Cut(strings.TrimPrefix(q.text, "/"), " ")
			if m.isCustom(strings.ToLower(typed)) {
				now = append(now, q)
				continue
			}
			held = true
		}
		keep = append(keep, q)
	}
	m.queue = keep
	return held, now
}

// sendCommandNow renders a queued custom command or skill; its prompt
// is then submitted for mid-turn delivery and sent now
// (sendCommandPrompt).
func (m *Model) sendCommandNow(q localInput) tea.Cmd {
	typed, args, _ := strings.Cut(strings.TrimPrefix(q.text, "/"), " ")
	name, args := strings.ToLower(typed), strings.TrimSpace(args)
	st := midTurnUI(m)
	if st.now == nil {
		st.now = map[string]bool{}
	}
	st.now[commandLine(name, args)] = true
	return m.renderCustom(name, args)
}

// submitNow submits the prompts of the client's own queue (local) and
// then texts to the daemon's queue (command: the prompt of
// a command sent now, delivered mid-turn), then calls turn.send_now.
func (m *Model) submitNow(local []localInput, texts []string, command string, held, interrupt bool) tea.Cmd {
	for i := len(local) - 1; i >= 0; i-- {
		texts = append([]string{local[i].text}, texts...)
	}
	opts := make([]daemonlink.SubmitOptions, len(texts))
	for i, t := range texts {
		opts[i] = daemonlink.SubmitOptions{IdempotencyKey: newIdemKey(), Queue: true}
		done := func() {}
		if i < len(local) {
			done = m.ideSending(local[i].ide)
		}
		for _, h := range submitOptionsHooks {
			h(m, t, &opts[i])
		}
		done()
		if t == command {
			opts[i].Delivery = "mid_turn" // a command sent now (feature send_now_held)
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
		if held {
			p["held"] = true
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
