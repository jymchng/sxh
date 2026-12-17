package server_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
)

// D349-30: the model's Monitor command runs in the command sandbox when
// Bash's would, so sandbox.auto_allow lets it start without a question
// (Claude Code 2.1.349: "sandboxed Monitor tool commands ... now follow
// Bash's permission rules"), and the sandbox really confines it.
func TestSandboxedMonitorFollowsBashRules(t *testing.T) {
	needSandbox(t)
	outside := t.TempDir()
	e := startE1(t, func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Bash"}, Effect: "ask"}}
		c.Sandbox.Enabled, c.Sandbox.AutoAllow = true, true
		c.Sandbox.ExcludedCommands = []string{"touch " + outside + "/*"}
	})
	cmd := `echo "sb=$SXH_SANDBOX" > mon.txt; (echo x > ` + outside + `/f) 2>/dev/null || echo refused >> mon.txt; echo line`
	out := e.shellTool("Monitor", map[string]any{"description": "sandbox probe", "timeout_ms": 60000, "command": cmd})
	if !strings.Contains(out, "Monitor started") {
		t.Fatalf("Monitor result: %q", out)
	}
	var got []byte
	waitUntil(t, 15*time.Second, "the monitor's command", func() bool {
		got, _ = os.ReadFile(filepath.Join(e.ws, "mon.txt"))
		return strings.Contains(string(got), "refused")
	})
	if !strings.HasPrefix(string(got), "sb=1\n") {
		t.Fatalf("mon.txt = %q", got)
	}
	if _, err := os.Stat(filepath.Join(outside, "f")); !os.IsNotExist(err) {
		t.Fatalf("a sandboxed monitor wrote outside its roots: %v", err)
	}
	// The guard of the missing .sxh folder goes once the command ended.
	waitUntil(t, 15*time.Second, "the guard's removal", func() bool {
		_, err := os.Stat(filepath.Join(e.ws, ".sxh"))
		return os.IsNotExist(err)
	})
	if r := e.lastShellResult(); r["sandboxed"] != true {
		t.Fatalf("result data: %v", r)
	}
}
