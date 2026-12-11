package tui

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

const hubPlaceholder = "describe a task for a new session"

// Hub (TUI-5, owner request 2026-12-03): the dispatch input takes
// multi-line text like the conversation's composer. Ctrl+J and Alt+Enter
// insert newlines, the input grows a row per line with the cursor on the
// caret's row, Up moves between the lines, a short paste keeps its lines,
// and Enter dispatches the whole text as the new session's first turn.
func TestHubMultilineDispatch(t *testing.T) {
	f := newFixture(t)
	term := f.start(classic)
	first := f.sessionID()
	term.Type("/hub")
	term.WaitFor("/hub")
	term.Send(harness.KeyEnter)
	term.WaitFor(hubPlaceholder)
	// The header names what new sessions start with (HUB-10, Claude Code 2.1.341).
	term.WaitFor("New sessions:")

	term.Type("hub-alpha")
	term.WaitFor("hub-alpha")
	term.Send(harness.KeyCtrlJ)
	term.Type("hub-beta")
	term.WaitFor("hub-beta")
	term.Send(harness.KeyAltEnter)
	term.Paste("hub-gamma\nhub-delta")
	s := term.WaitFor("hub-delta")
	rows := []int{s.Row("hub-alpha"), s.Row("hub-beta"), s.Row("hub-gamma"), s.Row("hub-delta")}
	for i := 1; i < len(rows); i++ {
		if rows[i-1] < 0 || rows[i] != rows[i-1]+1 {
			t.Fatalf("the four lines are not on consecutive rows %v:\n%s", rows, s.Framed())
		}
	}
	if len(f.sessions()) != 1 {
		t.Fatalf("a newline key dispatched a task:\n%s", s.Framed())
	}
	// The cursor is hidden but parked on the caret (plan A3, Claude Code
	// 2.1.341 capture 82).
	if c := term.Cursor(); c.Visible || c.Y != rows[3] {
		t.Fatalf("cursor %+v, want it hidden on the last input row %d:\n%s", c, rows[3], s.Framed())
	}
	term.Checkpoint("hub-multiline")
	// Up moves the caret to the line above, not the list selection.
	term.Send(harness.KeyUp)
	if _, err := term.Terminal().WaitFor(func(harness.Screen) bool { return term.Cursor().Y == rows[2] }, harness.DefaultTimeout()); err != nil {
		t.Fatalf("up: cursor %+v, want row %d:\n%s", term.Cursor(), rows[2], term.Screen().Framed())
	}

	term.Send(harness.KeyEnter)
	var created string
	eventually(t, "the dispatched session", func() bool {
		for _, ss := range f.sessions() {
			if id, _ := ss["id"].(string); id != first && id != "" {
				created = id
				return true
			}
		}
		return false
	})
	// The default worktree: the session is a background one, which the
	// worktree.bgIsolation guard moves into a worktree before its first
	// edit.
	eventually(t, "the new session to be a background one", func() bool {
		cfg, _ := f.do("session.get", map[string]any{"session_id": created})["config"].(map[string]any)
		return cfg["background"] == "true"
	})
	c := f.d.Dial("e2e-hub")
	eventually(t, "the whole text to reach the new session", func() bool {
		h := history(t, c, created)
		return strings.Contains(h, `hub-alpha\nhub-beta\nhub-gamma\nhub-delta`) // JSON-escaped newlines
	})
	term.WaitFor(hubPlaceholder) // the input is free for the next task
}
