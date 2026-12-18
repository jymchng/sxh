package app

import (
	"strings"
	"testing"
)

// An immediate command run while a turn runs leaves no record: its
// outcome is a transient notice on the notifications row, gone after 8 s
// (Claude Code 2.1.339, live 2026-12-10: "/effort" then Esc during a turn
// showed "Cancelled" right of the row above the prompt box for about 8 s,
// and nothing in the transcript). Idle, the outcome is a record.
func TestMidTurnCommandResultIsTransient(t *testing.T) {
	link := newScriptLink("turn_queue", "queue_mid_turn", "local_commands", "model_switch")
	records := 0
	link.on("session.record_local_command", func(map[string]any) (any, error) {
		records++
		return map[string]any{"item_id": "itm-rec"}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.turnStarted("t1", "work")
	cmd := f.m.recordLocalCommand("effort", "", "Cancelled", false, nil)
	if cmd != nil {
		f.m.Update(cmd())
	}
	if records != 0 {
		t.Fatalf("a mid-turn result was recorded")
	}
	if got := f.m.toasts.Current(f.m.now); got != "Cancelled" {
		t.Fatalf("notice = %q", got)
	}
	if got := f.m.toasts.Current(f.m.now.Add(midTurnResultFor + 1)); got != "" {
		t.Fatalf("notice still there after %s: %q", midTurnResultFor, got)
	}
	if strings.Contains(f.screen(), "⎿ \u00a0Cancelled") {
		t.Fatalf("the result is in the transcript:\n%s", f.screen())
	}
	endTurn(f, "t1")
	if cmd := f.m.recordLocalCommand("effort", "", "Cancelled", false, nil); cmd != nil {
		cmd()
	}
	if records != 1 {
		t.Fatalf("idle: records = %d", records)
	}
}
