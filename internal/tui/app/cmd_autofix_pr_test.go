package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
)

func autofixFixture(t *testing.T, result map[string]any) *fixture {
	t.Helper()
	return newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("agent.autofix_pr", result)
	}), append([]string{string(GateAutofixPR)}, recFeatures...)...)
}

// CMD-75: the first run shows Claude Code's notice; "Not now" records
// "Autofix PR cancelled"; Continue starts autofix with the arguments as
// the prompt and records the daemon's message; the notice is not shown
// again.
func TestAutofixPRFlow(t *testing.T) {
	f := autofixFixture(t, map[string]any{"kind": "ok", "pr": "o/r#7", "child_session_id": "ses_c",
		"message": "Started autofix agent on feature (PR #7)\n  → https://github.com/o/r/pull/7"})
	f.command("/autofix-pr")
	if f.topID() != dialogs.AutofixConsentID {
		t.Fatalf("top = %q", f.topID())
	}
	f.mustContain("Autofix PR", "Before you start", "Auto-fix monitors the PR and can post comments on your behalf", "GitHub identity.", "Continue", "start monitoring this PR", "Not now")
	f.key("down")
	f.key("enter")
	var rec recParams
	lastParams(t, f.link, "session.record_local_command", &rec)
	if rec.out() != "Autofix PR cancelled" || len(f.link.CallsTo("agent.autofix_pr")) != 0 {
		t.Fatalf("recorded %q", rec.out())
	}
	f.command("/autofix-pr only fix lint")
	f.key("enter") // Continue
	var p struct {
		Prompt string `json:"prompt"`
	}
	lastParams(t, f.link, "agent.autofix_pr", &p)
	if p.Prompt != "only fix lint" {
		t.Fatalf("prompt %q", p.Prompt)
	}
	lastParams(t, f.link, "session.record_local_command", &rec)
	if !strings.HasPrefix(rec.out(), "Started autofix agent on feature (PR #7)") {
		t.Fatalf("recorded %q", rec.out())
	}
	f.command("/autofix-pr")
	if f.topID() == dialogs.AutofixConsentID {
		t.Fatal("the notice showed twice")
	}
	if n := len(f.link.CallsTo("agent.autofix_pr")); n != 2 {
		t.Fatalf("%d starts", n)
	}
}

// CMD-75: a refusal shows in the pane until closed, then is recorded.
func TestAutofixPRError(t *testing.T) {
	msg := "Couldn't start autofix: PR #7 is merged. Autofix requires an open PR."
	f := autofixFixture(t, map[string]any{"kind": "error", "code": "pr_not_open", "message": msg})
	f.command("/autofix-pr")
	f.key("enter") // Continue
	if f.topID() != dialogs.AutofixProgressID {
		t.Fatalf("top = %q", f.topID())
	}
	f.mustContain("Monitor and autofix any issues with the current PR", "PR #7 is merged. Autofix requires an open PR.", "Enter to close")
	f.key("enter")
	var rec recParams
	lastParams(t, f.link, "session.record_local_command", &rec)
	if rec.out() != msg || f.topID() == dialogs.AutofixProgressID {
		t.Fatalf("recorded %q, top %q", rec.out(), f.topID())
	}
}
