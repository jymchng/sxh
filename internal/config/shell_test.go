package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestShellToolsDefaultsAndValidation(t *testing.T) {
	c := Default()
	if c.Tools.ShellTimeout.D() != 2*time.Minute || c.Tools.MaxTimeout() != 10*time.Minute ||
		c.Tools.SnapshotTimeout() != 10*time.Second || c.Tools.SnapshotTTL() != 24*time.Hour ||
		c.Tools.OutputLimit() != 30000 || c.Tools.ShellSnapshot != nil {
		t.Fatalf("defaults: %+v", c.Tools)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	// The maximum never falls below the default timeout.
	c.Tools.ShellTimeout = Duration(15 * time.Minute)
	if c.Tools.MaxTimeout() != 15*time.Minute {
		t.Fatalf("MaxTimeout = %s", c.Tools.MaxTimeout())
	}
	bad := map[string]func(*Config){
		"shell_max_timeout":      func(c *Config) { c.Tools.ShellMaxTimeout = Duration(time.Second) },
		"shell_snapshot_timeout": func(c *Config) { c.Tools.ShellSnapshotTimeout = Duration(-time.Second) },
		"shell_output_limit":     func(c *Config) { c.Tools.ShellOutputLimit = -1 },
		"not an executable":      func(c *Config) { c.Tools.Shell = "/nonexistent/shell" },
		"LD_PRELOAD":             func(c *Config) { c.Tools.ShellEnvAllow = []string{"LD_PRELOAD"} },
		"not a variable name":    func(c *Config) { c.Tools.ShellEnvAllow = []string{"A B"} },
	}
	for want, mutate := range bad {
		c := Default()
		mutate(&c)
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v", want, err)
		}
	}
}

func TestShellToolsFromFileAndEnv(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sxh.json")
	raw := `{"daemon": {"tools": {"shellTimeout": "90s", "shellMaxTimeout": "5m", "shell": "/bin/sh", "shellSnapshot": false,
		"shellSnapshotTimeout": "3s", "shellSnapshotTtl": "1h", "shellOutputLimit": 5000, "shellEnvAllow": ["MY_VAR"]}}}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	tl := c.Tools
	if tl.ShellTimeout.D() != 90*time.Second || tl.MaxTimeout() != 5*time.Minute || tl.Shell != "/bin/sh" ||
		tl.ShellSnapshot == nil || *tl.ShellSnapshot || tl.SnapshotTimeout() != 3*time.Second ||
		tl.SnapshotTTL() != time.Hour || tl.OutputLimit() != 5000 || len(tl.ShellEnvAllow) != 1 || tl.MaxOutputBytes != 1<<20 {
		t.Fatalf("loaded: %+v", tl)
	}
	t.Setenv("SXH_SHELL_MAX_TIMEOUT", "20m")
	t.Setenv("SXH_SHELL_SNAPSHOT", "1")
	if c, err = Load(path, nil); err != nil || c.Tools.MaxTimeout() != 20*time.Minute || !*c.Tools.ShellSnapshot {
		t.Fatalf("env overrides: %+v %v", c.Tools, err)
	}
}

// TOOL-93: Glob, Grep and TodoWrite are off by default, as in Claude Code
// 2.1.337; tools.opt_in (SXH_TOOLS_OPT_IN) names the ones to offer.
func TestToolsOptIn(t *testing.T) {
	var tl ShellTools
	if tl.SearchToolsOn() || tl.TodoToolOn() {
		t.Fatal("opt-in tools on by default")
	}
	tl.OptIn = []string{" grep "}
	if !tl.SearchToolsOn() || tl.TodoToolOn() {
		t.Fatalf("Grep turns on the search tools: %v %v", tl.SearchToolsOn(), tl.TodoToolOn())
	}
	t.Setenv("SXH_TOOLS_OPT_IN", "TodoWrite, Glob")
	c := Default()
	applyEnv(&c)
	if !c.Tools.SearchToolsOn() || !c.Tools.TodoToolOn() {
		t.Fatalf("SXH_TOOLS_OPT_IN: %v", c.Tools.OptIn)
	}
	// Any task list tool turns them on (Claude Code's todoToolsOptIn).
	for _, n := range []string{"TaskCreate", "taskget", "TaskList", "TaskUpdate"} {
		if !(ShellTools{OptIn: []string{n}}).TodoToolOn() {
			t.Errorf("%s does not opt in", n)
		}
	}
}

// Review C item 16: CLAUDE_CODE_SHELL names the shell of the Bash tool,
// bash or zsh only (Claude Code); SXH_SHELL takes any shell.
func TestClaudeCodeShellVariable(t *testing.T) {
	shell := func() string {
		c := Default()
		applyShellEnv(&c)
		return c.Tools.Shell
	}
	base := shell()
	t.Setenv("CLAUDE_CODE_SHELL", "/usr/bin/zsh")
	if got := shell(); got != "/usr/bin/zsh" {
		t.Fatalf("zsh: %q", got)
	}
	t.Setenv("CLAUDE_CODE_SHELL", "/usr/bin/fish")
	if got := shell(); got != base {
		t.Fatalf("fish was taken: %q", got)
	}
	t.Setenv("SXH_SHELL", "/usr/bin/fish")
	if got := shell(); got != "/usr/bin/fish" {
		t.Fatalf("SXH_SHELL: %q", got)
	}
}
