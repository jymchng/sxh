package extmodule_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestMonitorHooksAsShell (BG-15, BG-21): a Monitor command runs the
// shell's PreToolUse hooks (tool_name execute_shell), and every
// automatic input the monitor delivers fires UserPromptSubmit once,
// with its trigger as "source".
func TestMonitorHooksAsShell(t *testing.T) {
	t.Parallel()
	logDir := t.TempDir()
	pre := filepath.Join(logDir, "pre.log")
	ups := filepath.Join(logDir, "ups.log")
	e := newEnv(t, envOpts{
		modules: func() []application.Module { return []application.Module{&application.ProcsModule{}} },
		configure: func(c *config.Config) {
			c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"execute_shell", "monitor"}, Effect: "allow"}}
			c.Monitors.BatchWindow = config.Duration(200_000_000)
			c.Hooks.PreToolUse = hookList(config.HookSpec{Matcher: "execute_shell",
				Command: `grep -o '"tool_name":"[a-z_]*"' >> ` + pre})
			c.Hooks.UserPromptSubmit = hookList(config.HookSpec{
				Command: `(grep -o '"source":"[a-z_]*"' || echo typed) >> ` + ups})
		},
	})
	sid := e.session(e.c, "controller")
	args, _ := json.Marshal(map[string]any{"description": "hits", "command": "echo hit1; sleep 0.5"})
	e.d.Fake().SetScript(&fake.Script{OnExhausted: "echo", Rules: []fake.Rule{{
		Name: "mon", Match: "^watch it",
		Steps: []fake.ScriptStep{{ToolCalls: []fake.ToolCall{{ID: "call_m", Name: "monitor", Args: args}}}, {Text: []string{"watching"}}},
	}}})
	if tr := e.run(e.c, sid, "watch it"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	waitFor(t, "the monitor to end", func() bool {
		list, err := e.c.MonitorList(context.Background(), client.MonitorListOptions{SessionID: sid})
		return err == nil && len(list) == 1 && list[0].State == "ended"
	})
	waitFor(t, "UserPromptSubmit for the monitor inputs", func() bool {
		b, _ := os.ReadFile(ups)
		return strings.Contains(string(b), "monitor_ended")
	})
	b, _ := os.ReadFile(pre)
	if strings.TrimSpace(string(b)) != `"tool_name":"execute_shell"` {
		t.Fatalf("PreToolUse runs for the monitor command: %q", b)
	}
	b, _ = os.ReadFile(ups)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if lines[0] != "typed" || !strings.Contains(string(b), `"source":"monitor_event"`) || lines[len(lines)-1] != `"source":"monitor_ended"` {
		t.Fatalf("UserPromptSubmit runs: %q", lines)
	}
	if n := strings.Count(string(b), "monitor_"); n != len(lines)-1 {
		t.Fatalf("one run per input: %q", lines)
	}
}
