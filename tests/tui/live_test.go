package tui

import (
	"regexp"
	"testing"
	"time"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// liveTimeout is the wait for one live model response.
const liveTimeout = 180 * time.Second

// TestLiveSmoke runs the TUI against a real model through the
// OpenAI-compatible gateway. Opt-in: SXH_LIVE_OPENAI=1, with
// SXH_LIVE_BASE_URL (default http://localhost:4000/v1), SXH_LIVE_MODEL
// (default gpt-6-luna) and SXH_LIVE_API_KEY (default dummy).
//
// A live model's wording is not deterministic, so the assertions are on
// structure: the answer arrives as assistant text containing a token the
// prompt asked for, and the turn completes.
func TestLiveSmoke(t *testing.T) {
	harness.Require(t)
	harness.TUIBinary(t)
	f := newFixture(t, harness.DaemonOptions{
		Provider: harness.LiveOpenAI(t),
		Rules:    []harness.Rule{harness.Ask("execute_shell")},
	})
	term := f.start(normal)
	if s := term.Screen(); !s.Contains(harness.LiveModel()) {
		knownGap(t, "model-at-launch", "the live model %q is not shown before the first turn", harness.LiveModel())
	}

	submit(term, "Reply with exactly this one word and nothing else: pineapple")
	// The prompt contains the word once; the answer adds a second one.
	term.WaitFor(func(s harness.Screen) bool {
		return len(regexp.MustCompile(`(?i)pineapple`).FindAllString(s.String(), -1)) >= 2
	}, liveTimeout)
	s := term.WaitFor(harness.All(hintShortcuts, harness.Not(hintInterrupt)), liveTimeout)
	term.Checkpoint("live-answer")
	if !regexp.MustCompile(`(?im)^\s*● .*pineapple`).MatchString(s.String()) {
		t.Fatalf("no assistant bullet with the requested word:\n%s", s.Framed())
	}
	eventually(t, "the live turn to complete", func() bool {
		st := f.turnStatuses(f.sessionID())
		return len(st) == 1 && st[0] == "COMPLETED"
	})

	// A second turn in the same session: the model sees the history.
	submit(term, "Which fruit did I just ask you to name? Answer with one word.")
	term.WaitFor(func(s harness.Screen) bool {
		return len(regexp.MustCompile(`(?i)pineapple`).FindAllString(s.String(), -1)) >= 3
	}, liveTimeout)
	s = term.WaitFor(harness.All(hintShortcuts, harness.Not(hintInterrupt)), liveTimeout)
	term.Checkpoint("live-follow-up")
	// After a turn the footer names the model the daemon used.
	if !s.Contains(harness.LiveModel()) {
		t.Errorf("the footer does not show the live model %q after two turns:\n%s", harness.LiveModel(), s.Framed())
	}
	t.Logf("screen after the live follow-up (%s backend):\n%s", term.Backend(), s.Framed())
}

// TestLiveToolApproval asks a real model to run a shell command and
// approves it in the TUI.
func TestLiveToolApproval(t *testing.T) {
	harness.Require(t)
	harness.TUIBinary(t)
	f := newFixture(t, harness.DaemonOptions{
		Provider: harness.LiveOpenAI(t),
		Rules:    []harness.Rule{harness.Ask("execute_shell")},
	})
	term := f.start(normal)
	submit(term, "Use the execute_shell tool to run exactly: echo live-tool-marker-42 . Then tell me what it printed.")
	term.WaitFor(permissionQuestion, liveTimeout)
	s := term.Checkpoint("live-permission")
	if !s.ContainsFlat("live-tool-marker-42") {
		t.Fatalf("the permission prompt does not show the command:\n%s", s.Framed())
	}
	term.Send(harness.KeyEnter)
	term.WaitGone(permissionQuestion, liveTimeout)
	s = term.WaitFor(harness.All(hintShortcuts, harness.Not(hintInterrupt)), liveTimeout)
	term.Checkpoint("live-tool-done")
	f.waitApprovalState(f.sessionID(), "APPROVED")
	// The command ran: its output is under the tool row, and the model's
	// answer quotes it again.
	if n := s.Count("live-tool-marker-42"); n < 2 {
		t.Errorf("the command's output is not on screen (%d occurrences):\n%s", n, s.Framed())
	}
	t.Logf("screen after the live tool call (%s backend):\n%s", term.Backend(), s.Framed())
}
