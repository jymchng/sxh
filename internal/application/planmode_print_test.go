package application

import (
	"context"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// D347-36: plan mode in a non-interactive session not offered
// ExitPlanMode ("sxh -p" without a prompt tool) tells the model to give
// the plan in its reply, as Claude Code 2.1.347 does, instead of naming
// a tool the session does not have. An interactive session, and a -p
// session whose prompt tool answers plan approvals, keep the
// ExitPlanMode text.
func TestPlanModeNoticeWithoutExitPlanMode(t *testing.T) {
	s := newPermissionSettingsServices(t)
	ctx := context.Background()
	for _, c := range []struct {
		name   string
		config map[string]string
		exit   bool
	}{
		{"interactive", map[string]string{}, true},
		{"print", map[string]string{ConfigNonInteractive: "true"}, false},
		{"print with prompt tool", map[string]string{ConfigNonInteractive: "true", configPermissionPromptTool: "mcp__p__approve"}, true},
		{"print with prompt tool and channels", map[string]string{ConfigNonInteractive: "true", configPermissionPromptTool: "mcp__p__approve", configMCPChannels: "server:x"}, false},
	} {
		cfg := map[string]string{ConfigPermissionMode: "plan"}
		for k, v := range c.config {
			cfg[k] = v
		}
		sess, err := s.SessionCreateWith(ctx, CreateOptions{Name: "p", WorkspacePath: t.TempDir(), AllowUntrusted: true, Config: cfg})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := s.exitPlanOffered(ctx, sess.ID); got != c.exit {
			t.Errorf("%s: exitPlanOffered = %v", c.name, got)
		}
		text, _, err := s.planModeNotice(ctx, agent.TurnInfo{SessionID: sess.ID, TurnID: "t1", Iteration: 1}, "")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(text, "Plan mode is active.") {
			t.Fatalf("%s: no plan text: %q", c.name, text)
		}
		if got := strings.Contains(text, "call ExitPlanMode"); got != c.exit {
			t.Errorf("%s: ExitPlanMode footer = %v:\n%s", c.name, got, text)
		}
		if got := strings.Contains(text, "### End Your Turn\nIf the user asked"); got == c.exit {
			t.Errorf("%s: End Your Turn = %v", c.name, got)
		}
	}
}

// Leaving plan mode gives the exit text on the next turn also when no
// turn ran in plan mode (Claude Code 2.1.351: an SDK host's
// set_permission_mode plan, then default; parity scenario sdk/control),
// once per change.
func TestPlanModeExitWithoutPlanTurn(t *testing.T) {
	s := newPermissionSettingsServices(t)
	ctx := context.Background()
	sess, err := s.SessionCreateWith(ctx, CreateOptions{Name: "p", WorkspacePath: t.TempDir(), AllowUntrusted: true})
	if err != nil {
		t.Fatal(err)
	}
	turn := func(id, announced string) (string, string) {
		text, state, err := s.planModeNotice(ctx, agent.TurnInfo{SessionID: sess.ID, TurnID: id, Iteration: 1}, announced)
		if err != nil {
			t.Fatal(err)
		}
		return text, state
	}
	if text, _ := turn("t0", ""); text != "" {
		t.Fatalf("no plan mode yet: %q", text)
	}
	for _, m := range []string{"plan", "default"} {
		if _, err := s.SessionConfigure(ctx, sess.ID, map[string]string{ConfigPermissionMode: m}, "test"); err != nil {
			t.Fatal(err)
		}
	}
	text, state := turn("t1", "")
	if !strings.HasPrefix(text, "## Exited Plan Mode") || state != "exited 1" {
		t.Fatalf("exit text = %q, state %q", text, state)
	}
	if text, _ := turn("t2", state); text != "" {
		t.Errorf("the exit text is given once: %q", text)
	}
	// A plan turn, then the exit: one exit text.
	if _, err := s.SessionConfigure(ctx, sess.ID, map[string]string{ConfigPermissionMode: "plan"}, "test"); err != nil {
		t.Fatal(err)
	}
	_, state = turn("t3", state)
	if _, err := s.SessionConfigure(ctx, sess.ID, map[string]string{ConfigPermissionMode: "default"}, "test"); err != nil {
		t.Fatal(err)
	}
	text, state = turn("t4", state)
	if !strings.HasPrefix(text, "## Exited Plan Mode") || state != "exited 2" {
		t.Fatalf("exit after a plan turn = %q, state %q", text, state)
	}
	if text, _ := turn("t5", state); text != "" {
		t.Errorf("the exit text is given once: %q", text)
	}
}
