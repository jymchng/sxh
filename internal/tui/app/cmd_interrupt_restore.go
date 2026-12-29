package app

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// COMP-32: interrupting a user's turn that has produced nothing yet puts its
// prompt back into the composer (Claude Code restores the message for
// editing), and only into an empty composer. The cancel then says so
// (turn.cancel {restore_prompt}): the daemon takes the turn's prompt out
// of the conversation, as Claude Code rewinds it (auto_restore_cancel),
// and session.rewound drops it from the transcript (state/rewound.go).

type interruptRestore struct {
	turnID, input string
}

func init() {
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		switch ev.Type {
		case "turn.cancelled", "turn.interrupted":
		default:
			return nil
		}
		st := feature[interruptRestore](m, "interrupt.restore")
		if st.turnID == "" {
			return nil
		}
		var p struct {
			TurnID string `json:"turn_id"`
		}
		_ = ev.Decode(&p)
		if p.TurnID != "" && p.TurnID != st.turnID {
			return nil
		}
		tid, input := st.turnID, st.input
		*st = interruptRestore{}
		if !turnProducedNothing(m.s, tid) || !m.comp.Empty() || strings.TrimSpace(input) == "" {
			return nil
		}
		m.restoreInterrupted(input)
		return nil
	})
	// A prompt a hook blocked is not in the conversation: it goes back
	// into the composer (Claude Code 2.1.354). The turn of a new
	// session's first prompt can arrive as a replayed event or in the
	// snapshot, so the prompt just sent is looked up at every change.
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		if ev.Type != "turn.cancelled" {
			return nil
		}
		var p struct {
			TurnID string `json:"turn_id"`
		}
		if ev.Decode(&p) == nil {
			m.restoreBlocked(p.TurnID)
		}
		return nil
	})
	RegisterChangeHook(func(m *Model, _ state.Change) tea.Cmd {
		m.restoreBlocked(feature[sentPrompt](m, "prompt.sent").turnID)
		return nil
	})
	// The daemon took a cancelled turn out of the conversation
	// (session.rewound, reason cancelled_before_output): its prompt is
	// no longer in the transcript, so it must be in the composer, also
	// when an item arrived between Esc and the end of the turn.
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		if ev.Type != "session.rewound" {
			return nil
		}
		var p struct {
			TurnID string `json:"to_turn_id"`
			Reason string `json:"reason"`
		}
		if ev.Decode(&p) != nil || p.Reason != "cancelled_before_output" || !m.comp.Empty() {
			return nil
		}
		if t := m.s.Turn(p.TurnID); t != nil && t.FromUser() && strings.TrimSpace(t.Input) != "" {
			m.restoreInterrupted(t.Input)
		}
		return nil
	})
}

// restoreInterrupted puts an interrupted turn's prompt back into the
// composer and takes it out of this run's prompt history, where it
// would be listed beside the draft (Claude Code 2.1.358, live: Ctrl+R
// after Esc does not list it; of two queued prompts that came back
// together, the last one is gone).
func (m *Model) restoreInterrupted(input string) {
	last := input
	if i := strings.LastIndexByte(input, '\n'); i >= 0 {
		last = input[i+1:]
	}
	if !m.comp.ForgetLastPrompt(input) {
		m.comp.ForgetLastPrompt(last)
	}
	// Several prompts come back as a draft of several lines: the editor
	// notice shows as for a typed second line (2.1.358, live).
	was := m.draftMultiline()
	m.comp.SetValue(input)
	m.draftEditorHint(was)
}

// sentPrompt is the prompt last sent from the composer and its turn. The
// text is kept here: a turn known only from its end has no input.
type sentPrompt struct{ turnID, input string }

// notePromptSent remembers that turn until it ends (submitDone).
func (m *Model) notePromptSent(turnID, input string) {
	*feature[sentPrompt](m, "prompt.sent") = sentPrompt{turnID: turnID, input: input}
	m.restoreBlocked(turnID)
}

// restoreBlocked puts the prompt of a turn a hook blocked back into an
// empty composer, once.
func (m *Model) restoreBlocked(turnID string) {
	t := m.s.Turn(turnID)
	if turnID == "" || t == nil || !state.IsTerminalTurn(t.Status) {
		return
	}
	input := t.Input
	if st := feature[sentPrompt](m, "prompt.sent"); st.turnID == turnID {
		if input == "" {
			input = st.input
		}
		*st = sentPrompt{}
	}
	if t.Metadata["prompt_hook"] == "blocked" && t.FromUser() && m.comp.Empty() && strings.TrimSpace(input) != "" {
		m.comp.SetValue(input)
	}
}

// noteInterrupt remembers a user interrupt of a turn that has produced
// nothing so far.
func (m *Model) noteInterrupt(t *state.Turn) {
	st := feature[interruptRestore](m, "interrupt.restore")
	*st = interruptRestore{}
	if t == nil || !t.FromUser() || !turnProducedNothing(m.s, t.ID) {
		// Only the user's own prompt comes back: a notice the daemon
		// started a turn with (a background command's exit, a monitor
		// event, a subagent's completion) is not theirs to edit, and
		// restoring it put the notice text into the composer, from where
		// Enter sent it back as a queued "user" prompt (owner report
		// 2026-12-04). Claude Code: task notifications are not editable
		// (composer-keys.md §8).
		return
	}
	if len(m.queuedRefs()) > 0 {
		// Prompts are waiting: the interrupted prompt stays in the
		// conversation and the queue runs after it (Claude Code 2.1.358,
		// live: "Interrupted · What should Claude do instead?", then the
		// queued prompts; nothing comes back into the composer).
		return
	}
	// Thinking alone is not output (Claude Code: an assistant message
	// without text or tool call does not keep the prompt).
	if sm := m.s.Stream(t.ID); sm != nil && sm.Text != "" {
		return
	}
	st.turnID, st.input = t.ID, turnPrompt(m.s, t)
}

// turnPrompt is the text an interrupted turn gives back: its prompt, or
// every prompt of a turn that started from several queued ones, one per
// line (Claude Code 2.1.358, live: "queued one" and "queued two" came
// back as two lines).
func turnPrompt(s *state.Session, t *state.Turn) string {
	var texts []string
	for _, it := range s.Items() {
		if it.TurnID == t.ID && it.Type == state.ItemUser && s.ItemFromUser(it) {
			if x := strings.TrimSpace(it.Text()); x != "" {
				texts = append(texts, x)
			}
		}
	}
	if len(texts) < 2 {
		return t.Input
	}
	return strings.Join(texts, "\n")
}

// interruptCancel returns the turn.cancel call of the interrupt of
// turnID noted just now: with restore_prompt when its prompt will come
// back (the composer is empty) and the link can say so.
func (m *Model) interruptCancel(turnID string) func(ctx context.Context, sessionID, turnID string) error {
	st := feature[interruptRestore](m, "interrupt.restore")
	restores := st.turnID == turnID && m.comp.Empty() && strings.TrimSpace(st.input) != ""
	if r, ok := m.o.Link.(interface {
		CancelRestoring(ctx context.Context, sessionID, turnID string) error
	}); ok && restores {
		return r.CancelRestoring
	}
	return m.o.Link.Cancel
}

// turnProducedNothing: the turn has no item besides its user message,
// what came with it (context and system rows) and thinking, as the
// daemon decides it (application/cancel_restore.go).
func turnProducedNothing(s *state.Session, turnID string) bool {
	for _, it := range s.Items() {
		if it.TurnID != turnID {
			continue
		}
		switch it.Type {
		case state.ItemUser, state.ItemSystem, state.ItemAPISystem, state.ItemReasoning, "context":
		default:
			return false
		}
	}
	return true
}
