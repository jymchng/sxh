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
