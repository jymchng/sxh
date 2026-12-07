package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// HUB-05, HUB-15 (agents view parity with Claude Code 2.1.336,
// docs/cc-parity/agents-hub-parity.md): a task dispatched from the hub
// shows Claude Code's row glyphs. While it starts or works the row spins
// with Claude Code's spinner (· ✢ * ✶ ✻ ✽, never the old braille) or
// holds a steady ✻ when quiet; once its turn ends the row holds a steady
// ✻ (Claude Code 2.1.337: a finished session whose process is live; ∙ is
// for ended jobs) and reads the turn's result.
func TestHubRowGlyphsLikeClaudeCode(t *testing.T) {
	f := newFixture(t)
	term := f.start(classic)
	term.Type("/hub")
	term.WaitFor("/hub")
	term.Send(harness.KeyEnter)
	term.WaitFor(hubPlaceholder)
	term.WaitFor("❯ ✻ current session") // the session the hub came from, before its first prompt

	term.Type("glyph-task")
	term.WaitFor("glyph-task")
	term.Send(harness.KeyEnter)
	deadline := time.Now().Add(harness.DefaultTimeout())
	for {
		s := term.Screen()
		if strings.ContainsAny(s.String(), "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏▲◐◇○") {
			t.Fatalf("a glyph Claude Code does not use:\n%s", s.Framed())
		}
		if s.Contains("1 completed") { // the task (the session the hub came from awaits its first prompt)
			if !s.Contains("✻ glyph-task") {
				t.Fatalf("the finished row is not a steady ✻:\n%s", s.Framed())
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the dispatched row did not finish:\n%s", s.Framed())
		}
		time.Sleep(20 * time.Millisecond)
	}
	term.Checkpoint("hub-glyphs-finished")
}

// HUB-03, HUB-04, HUB-12 (owner decisions 2026-12-04): the hub uses
// Claude Code's words (groups Needs input / Working / Completed, counts
// `N completed`), and Ctrl+X twice deletes the session for good, as
// Claude Code deletes the job: sxh-daemon no longer has it.
func TestHubCtrlXDeletesLikeClaudeCode(t *testing.T) {
	f := newFixture(t)
	term := f.start(classic)
	first := f.sessionID()
	term.Type("/hub")
	term.WaitFor("/hub")
	term.Send(harness.KeyEnter)
	term.WaitFor(hubPlaceholder)
	term.WaitFor("❯ ✻ current session")
	term.Type("delete-me")
	term.WaitFor("delete-me")
	term.Send(harness.KeyEnter)
	term.WaitFor("❯ ✻ delete-me") // selected
	s := term.WaitFor("  Completed")
	if !s.Contains("1 awaiting input · 1 completed") || s.Contains("Needs you") || s.Contains(" idle ·") {
		t.Fatalf("not Claude Code's words:\n%s", s.Framed())
	}
	var created string
	for _, ss := range f.sessions() {
		if id, _ := ss["id"].(string); id != first && id != "" {
			created = id
		}
	}
	if created == "" {
		t.Fatal("the dispatched session is not in sxh-daemon")
	}
	term.Send(harness.Ctrl('x'))
	term.WaitFor("ctrl+x again to remove")
	term.Send(harness.Ctrl('x'))
	term.WaitGone("delete-me")
	term.Checkpoint("hub-ctrl-x-deleted")
	eventually(t, "the session deleted in sxh-daemon", func() bool {
		for _, ss := range f.sessions() {
			if ss["id"] == created {
				return false
			}
		}
		return true
	})
	if s := term.Screen(); !s.Contains("1 awaiting input") || s.Contains("completed") {
		t.Fatalf("counts after the delete:\n%s", s.Framed())
	}
}
