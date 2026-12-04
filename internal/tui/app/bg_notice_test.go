package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// BG-29 (owner report 2026-12-04): Esc on a turn the daemon started for
// a background command's exit must not put the notice text into the
// composer (from where Enter sent it back as a queued "user" prompt,
// `❯ Background command … ⎿ Queued`). Only the user's own prompt comes
// back (COMP-32).
func TestInterruptedNoticeTurnRestoresNothing(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	now := f.clock.Now()
	notice := "Background command \"tests\" completed (exit code 0).\n[background process prc_1 \"tests\"] exited with code 0 after 1s.\n(This is an automatic notice from the process manager, not a message from the user.)"
	st := f.ev("turn.started", map[string]any{"turn_id": "turn-n", "source": "system"})
	st.Turn = &state.Turn{ID: "turn-n", SessionID: "ses-1", Input: notice, Status: state.TurnRunning, StartedAt: &now, CreatedAt: now,
		Metadata: map[string]string{"source": "system", "trigger": "process_exit", "process_id": "prc_1"}}
	user := f.ev("message.created", map[string]any{"item_id": "it-n", "turn_id": "turn-n", "type": state.ItemUser})
	user.Item = item("it-n", "turn-n", state.ItemUser, 1, map[string]any{"text": notice})
	f.emit(st, user)
	f.key("esc")
	if len(f.link.CallsTo("turn.cancel")) != 1 {
		t.Fatal("Esc did not cancel the turn")
	}
	f.emit(f.ev("turn.cancelled", map[string]any{"turn_id": "turn-n"}))
	if got := f.m.comp.Value(); got != "" {
		t.Fatalf("the notice came back into the composer: %q", got)
	}
	if strings.Contains(f.screen(), "automatic notice") {
		t.Fatalf("raw notice text on screen:\n%s", f.screen())
	}
}

// A task notification a running user turn took at a tool round is not a
// prompt of the user: not in the prompt history.
func TestFoldedNoticeIsNotInPromptHistory(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	now := f.clock.Now()
	st := f.ev("turn.started", map[string]any{"turn_id": "turn-u", "source": "user"})
	st.Turn = &state.Turn{ID: "turn-u", SessionID: "ses-1", Input: "build it", Status: state.TurnRunning, StartedAt: &now, CreatedAt: now,
		Metadata: map[string]string{"source": "user"}}
	u := f.ev("message.created", map[string]any{"item_id": "it-u", "turn_id": "turn-u", "type": state.ItemUser})
	u.Item = item("it-u", "turn-u", state.ItemUser, 1, map[string]any{"text": "build it"})
	n := f.ev("message.created", map[string]any{"item_id": "it-f", "turn_id": "turn-u", "type": state.ItemUser})
	n.Item = item("it-f", "turn-u", state.ItemUser, 2, map[string]any{"text": "Background command \"x\" completed (exit code 0).",
		"delivered": "mid_turn", "queued_turn_id": "turn-q", "source": "system"})
	f.emit(st, u, n)
	var texts []string
	for _, h := range f.m.sessionPrompts() {
		texts = append(texts, h.Text)
	}
	if len(texts) != 1 || texts[0] != "build it" {
		t.Fatalf("prompt history = %q", texts)
	}
}
