package tui

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/pkg/client"
	"github.com/sxh-io/sxh/tests/tui/harness"
)

// The tests in this file prove the scenario script itself, through the
// SDK and without a terminal: every rule the scenarios rely on produces
// the turn it is meant to, on the real daemon. A scenario failure is
// then a TUI defect, not a broken fixture. They need no sxh binary.

func TestScenarioScriptIsValidJSON(t *testing.T) {
	b, err := os.ReadFile(scenarioScript)
	if err != nil {
		t.Fatal(err)
	}
	var script struct {
		Rules []struct {
			Name  string            `json:"name"`
			Match string            `json:"match"`
			Steps []json.RawMessage `json:"steps"`
		} `json:"rules"`
		OnExhausted string `json:"on_exhausted"`
	}
	if err := json.Unmarshal(b, &script); err != nil {
		t.Fatalf("%s: %v", scenarioScript, err)
	}
	// Rules that answer the daemon's own requests (not a scenario's
	// prompt) match the daemon's fixed text instead of "^e2e ".
	// So do the rules of the agent-team scenario: a teammate and its lead
	// read each other's mail in <teammate-message> frames.
	daemonRules := map[string]bool{"namer": true, "titler": true, "automode_setup": true,
		"team-planner": true, "team-planner-verdict": true, "team-lead-mail": true,
		"team-idle-mate": true, "team-idle-busy": true, "team-idle-mail": true,
		// The system turn after a yes to the sandbox's question.
		"sandbox-net-retry": true, "sandbox-path-retry": true,
		// The end-of-turn state classifier of a background session.
		"job-classifier": true, "job-classifier-working": true}
	seen := map[string]bool{}
	for _, r := range script.Rules {
		if r.Name == "" || seen[r.Name] || (!strings.HasPrefix(r.Match, "^e2e ") && !daemonRules[r.Name]) || len(r.Steps) == 0 {
			t.Errorf("rule %q: want a unique name, a match anchored on \"^e2e \" and at least one step (match %q, %d steps)", r.Name, r.Match, len(r.Steps))
		}
		seen[r.Name] = true
	}
	for _, name := range []string{"hello", "stream", "markdown", "shell", "deny", "plan", "interrupt", "resize", "unicode", "ansi", "long", "background"} {
		if !seen[name] {
			t.Errorf("rule %q used by the scenarios is missing", name)
		}
	}
	if script.OnExhausted != "echo" {
		t.Errorf("on_exhausted = %q, the scenarios rely on the echo fallback", script.OnExhausted)
	}
}

// sdkSession is a session driven through the SDK.
type sdkSession struct {
	t  *testing.T
	d  *harness.Daemon
	c  *client.Client
	id string
}

func scriptDaemon(t *testing.T, rules ...harness.Rule) *harness.Daemon {
	t.Helper()
	if testing.Short() {
		t.Skip("daemon subprocess test skipped in -short mode")
	}
	if os.Getenv(harness.EnvE2E) == "0" {
		t.Skip("disabled (" + harness.EnvE2E + "=0)")
	}
	if !harness.FakeScriptsSupported() {
		t.Skip("this checkout's fake provider has no JSON scripts yet (Phase 0 not merged)")
	}
	return harness.StartDaemon(t, harness.DaemonOptions{Provider: harness.FakeScript(scenarioScript), Rules: rules})
}

func newSDKSession(t *testing.T, d *harness.Daemon) *sdkSession {
	t.Helper()
	s := &sdkSession{t: t, d: d, c: d.Dial("e2e-fixture")}
	ctx, cancel := context.WithTimeout(context.Background(), harness.DefaultTimeout())
	defer cancel()
	sess, err := s.c.SessionCreate(ctx, "fixture", t.TempDir(), "")
	if err != nil {
		t.Fatalf("session.create: %v", err)
	}
	s.id = findString(sess, "id")
	if _, err := s.c.SessionAttach(ctx, s.id, "approver"); err != nil {
		t.Fatalf("session.attach: %v", err)
	}
	return s
}

func (s *sdkSession) submit(input string) string {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), harness.DefaultTimeout())
	defer cancel()
	for {
		out, err := s.c.TurnSubmit(ctx, s.id, input, "")
		if err == nil {
			return findString(out, "id")
		}
		// The previous turn's reply can be in the history a moment before
		// the turn itself ends (seen under load): wait for it to finish.
		if !strings.Contains(err.Error(), "is busy with turn") || ctx.Err() != nil {
			s.t.Fatalf("turn.submit %q: %v", input, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (s *sdkSession) history() string { return history(s.t, s.c, s.id) }

func (s *sdkSession) waitHistory(want string) string {
	s.t.Helper()
	deadline := time.Now().Add(harness.DefaultTimeout())
	for {
		h := s.history()
		if strings.Contains(h, want) {
			return h
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("history never contained %q:\n%s", want, h)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (s *sdkSession) pendingApproval() string {
	s.t.Helper()
	var id string
	eventually(s.t, "a pending approval", func() bool {
		out, err := s.d.Do("permission.list", map[string]any{"session_id": s.id, "state": "PENDING"})
		if err != nil {
			s.t.Fatalf("permission.list: %v", err)
		}
		if as := list(out["approvals"]); len(as) > 0 {
			id, _ = as[0]["id"].(string)
		}
		return id != ""
	})
	return id
}

func TestScenarioScriptTextRules(t *testing.T) {
	d := scriptDaemon(t)
	for prompt, want := range map[string]string{
		"e2e hello":               "Hello from the scripted fake provider.",
		"e2e hello again":         "Hello from the scripted fake provider.",
		"e2e markdown":            "fenced-marker",
		"e2e unicode":             "Unicode-complete-marker.",
		"e2e long":                "Long-complete-marker.",
		"anything without a rule": "(fake) anything without a rule",
	} {
		s := newSDKSession(t, d)
		s.submit(prompt)
		s.waitHistory(want)
	}
}

func TestScenarioScriptGates(t *testing.T) {
	d := scriptDaemon(t)
	s := newSDKSession(t, d)

	s.submit("e2e stream")
	d.WaitHeld("stream")
	if h := s.history(); strings.Contains(h, "Stream-complete-marker") {
		t.Fatalf("gate did not hold the stream:\n%s", h)
	}
	d.Release("stream")
	s.waitHistory(`First-chunk-visible.\nSecond chunk after the gate. Stream-complete-marker.`) // JSON text

	s.submit("e2e resize")
	d.WaitHeld("resize")
	d.Release("resize")
	s.waitHistory("Resize-complete-marker.")

	// A held stream that is cancelled never delivers the rest.
	turn := s.submit("e2e interrupt")
	d.WaitHeld("interrupt")
	ctx, cancel := context.WithTimeout(context.Background(), harness.DefaultTimeout())
	defer cancel()
	if _, err := s.c.TurnCancel(ctx, s.id, turn); err != nil {
		t.Fatalf("turn.cancel: %v", err)
	}
	eventually(t, "the turn to be cancelled", func() bool {
		out, err := d.Do("turn.get", map[string]any{"session_id": s.id, "turn_id": turn})
		if err != nil {
			t.Fatalf("turn.get: %v", err)
		}
		st := strings.ToUpper(findString(out, "status"))
		return st == "CANCELLED" || st == "INTERRUPTED"
	})
	d.Release("interrupt")
	if h := s.history(); strings.Contains(h, "never-shown-marker") {
		t.Fatalf("cancelled stream delivered text after the gate:\n%s", h)
	}
}

func TestScenarioScriptApprovalBranches(t *testing.T) {
	d := scriptDaemon(t, harness.Ask("Bash"))
	ctx, cancel := context.WithTimeout(context.Background(), harness.Scale(60*time.Second))
	defer cancel()

	approved := newSDKSession(t, d)
	approved.submit("e2e shell")
	if _, err := approved.c.Approve(ctx, approved.pendingApproval(), "ok"); err != nil {
		t.Fatalf("permission.approve: %v", err)
	}
	h := approved.waitHistory("Approved-follow-up-marker.")
	if strings.Count(h, "sxh-e2e-shell-ok") < 2 {
		t.Fatalf("the command's output is not in the history:\n%s", h)
	}

	denied := newSDKSession(t, d)
	denied.submit("e2e shell")
	if _, err := denied.c.Deny(ctx, denied.pendingApproval(), "no"); err != nil {
		t.Fatalf("permission.deny: %v", err)
	}
	h = denied.waitHistory("Denied-follow-up-marker.")
	if strings.Contains(h, "Approved-follow-up-marker") {
		t.Fatalf("the approved branch ran after a denial:\n%s", h)
	}
}

// The deny rule's three branches: a denial with the note the scenario
// types, a plain denial (which ends the turn; its scripted follow-up stays
// parked on a gate), and an approval.
func TestScenarioScriptDenyRule(t *testing.T) {
	d := scriptDaemon(t, harness.Ask("Bash"))
	ctx, cancel := context.WithTimeout(context.Background(), harness.Scale(60*time.Second))
	defer cancel()

	noted := newSDKSession(t, d)
	noted.submit("e2e deny")
	if _, err := noted.c.Deny(ctx, noted.pendingApproval(), "deny-note-marker: try something else"); err != nil {
		t.Fatalf("permission.deny: %v", err)
	}
	noted.waitHistory("Note-follow-up-marker.")

	plain := newSDKSession(t, d)
	turn := plain.submit("e2e deny")
	if _, err := plain.c.Deny(ctx, plain.pendingApproval(), ""); err != nil {
		t.Fatalf("permission.deny: %v", err)
	}
	// As Claude Code's, the plain denial itself ends the turn: the model
	// is not asked again.
	eventually(t, "the turn to be cancelled by the denial", func() bool {
		out, err := d.Do("turn.get", map[string]any{"session_id": plain.id, "turn_id": turn})
		if err != nil {
			t.Fatalf("turn.get: %v", err)
		}
		st := strings.ToUpper(findString(out, "status"))
		return st == "CANCELLED" || st == "INTERRUPTED"
	})
	d.Release("deny-follow-up")
	if h := plain.history(); strings.Contains(h, "never-shown-after-cancel") {
		t.Fatalf("a cancelled follow-up was delivered:\n%s", h)
	}

	approved := newSDKSession(t, d)
	approved.submit("e2e deny")
	if _, err := approved.c.Approve(ctx, approved.pendingApproval(), ""); err != nil {
		t.Fatalf("permission.approve: %v", err)
	}
	approved.waitHistory("Deny-rule-approved-marker.")
}

// The daemon hands untrusted bytes to its clients unchanged; that is
// why the TUI must neutralise them (scenario 13).
func TestScenarioScriptANSIReachesClientsRaw(t *testing.T) {
	d := scriptDaemon(t, harness.Allow("Bash"))
	s := newSDKSession(t, d)
	s.submit("e2e ansi")
	h := s.waitHistory("Ansi-complete-marker.")
	for _, want := range []string{`\u001b]0;pwned-by-model`, `\u001b]0;pwned-by-tool`, `\u001b]52;c;cHduZWQ=`, "tool-out-end"} {
		if !strings.Contains(h, want) {
			t.Errorf("history lacks %s; the fixture no longer exercises the sanitiser:\n%s", want, h)
		}
	}
}

// Outside plan mode the plan rule simply writes the file, which shows
// the rule's first branch works; the plan-mode branch needs the daemon's
// plan mode and is covered by TestPlanModeFlow.
func TestScenarioScriptPlanRuleOutsidePlanMode(t *testing.T) {
	d := scriptDaemon(t)
	s := newSDKSession(t, d)
	s.submit("e2e plan")
	s.waitHistory("Plan-skipped-marker.")
}

// turnStatus waits for the turn to end and returns its status.
func (s *sdkSession) turnStatus(turn string) string {
	s.t.Helper()
	var st string
	eventually(s.t, "turn "+turn+" to end", func() bool {
		out, err := s.d.Do("turn.get", map[string]any{"session_id": s.id, "turn_id": turn})
		if err != nil {
			s.t.Fatalf("turn.get: %v", err)
		}
		st = strings.ToUpper(findString(out, "status"))
		return st == "COMPLETED" || st == "FAILED" || st == "CANCELLED" || st == "INTERRUPTED"
	})
	return st
}

// The rules of the cancel-rewind scenarios: `stall` holds before any
// output, and `after-stall` / `after-interrupt` check what the next
// request carries of the conversation. The checks are proven both ways,
// so a scenario that passes says something.
func TestScenarioScriptCancelRewindRules(t *testing.T) {
	d := scriptDaemon(t)
	ctx, cancel := context.WithTimeout(context.Background(), harness.DefaultTimeout())
	defer cancel()

	// Cancelled before output with restore_prompt: the prompt is gone
	// from the next request.
	s := newSDKSession(t, d)
	turn := s.submit("e2e stall cancelled-prompt-marker")
	d.WaitHeld("stall")
	if _, err := s.c.TurnCancelRestoring(ctx, s.id, turn); err != nil {
		t.Fatalf("turn.cancel: %v", err)
	}
	if st := s.turnStatus(turn); st != "CANCELLED" && st != "INTERRUPTED" {
		t.Fatalf("stalled turn ended %s", st)
	}
	d.Release("stall")
	if h := s.history(); strings.Contains(h, "cancelled-prompt-marker") || strings.Contains(h, "never-shown-stall-marker") {
		t.Fatalf("the rewound turn is still in the conversation:\n%s", h)
	}
	if st := s.turnStatus(s.submit("e2e after-stall")); st != "COMPLETED" {
		t.Fatalf("after-stall ended %s:\n%s", st, s.history())
	}
	s.waitHistory("After-stall-clean-marker.")

	// With the prompt still in the conversation, after-stall's check
	// fails the turn.
	s = newSDKSession(t, d)
	s.submit("e2e hello cancelled-prompt-marker")
	s.waitHistory("Hello from the scripted fake provider.")
	if st := s.turnStatus(s.submit("e2e after-stall")); st != "FAILED" {
		t.Fatalf("after-stall with the prompt still in the conversation ended %s, want FAILED", st)
	}

	// after-interrupt wants the earlier prompt in the request.
	s = newSDKSession(t, d)
	if st := s.turnStatus(s.submit("e2e after-interrupt")); st != "FAILED" {
		t.Fatalf("after-interrupt without the earlier prompt ended %s, want FAILED", st)
	}
	// The earlier prompt alone is not enough: since Claude Code 2.1.351's
	// stop records, after-interrupt also wants the reply kept so far and
	// "[Request interrupted by user]" (TestEscAfterOutputKeepsPrompt
	// covers the run that has them).
	s = newSDKSession(t, d)
	s.submit("e2e hello kept-prompt-marker")
	s.waitHistory("Hello from the scripted fake provider.")
	if st := s.turnStatus(s.submit("e2e after-interrupt")); st != "FAILED" {
		t.Fatalf("after-interrupt without the interrupt record ended %s, want FAILED:\n%s", st, s.history())
	}
}
