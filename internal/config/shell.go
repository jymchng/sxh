package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/shellenv"
)

// Shell execution settings (docs/protocol/shell.md). They are embedded in
// Tools, so their JSON keys are tools.shell, tools.shell_max_timeout and
// so on, next to tools.shell_timeout (the default timeout of one
// command). Zero values select the documented defaults.
type ShellTools struct {
	// Shell is the program commands run in. Empty selects the user's
	// shell: $SHELL when it is bash or zsh, else bash, else /bin/sh.
	Shell string `json:"shell,omitempty"`
	// ShellMaxTimeout is the longest timeout a single Bash call
	// may ask for (default 10m).
	ShellMaxTimeout Duration `json:"shell_max_timeout,omitempty"`
	// ShellSnapshot switches the shell snapshot (the user's functions,
	// aliases, shell options and rc-file environment, sourced before
	// every command). Default on.
	ShellSnapshot *bool `json:"shell_snapshot,omitempty"`
	// ShellSnapshotTimeout bounds one start of the user's shell for the
	// snapshot (default 10s); ShellSnapshotTTL is the age after which it
	// is captured again (default 24h).
	ShellSnapshotTimeout Duration `json:"shell_snapshot_timeout,omitempty"`
	ShellSnapshotTTL     Duration `json:"shell_snapshot_ttl,omitempty"`
	// ShellOutputLimit is the number of bytes of command output the
	// model sees at most (default 30000). Longer output goes to a file
	// and the model gets its head, its tail and the path.
	ShellOutputLimit int `json:"shell_output_limit,omitempty"`
	// ShellEnvAllow extends the launch-environment allow-list (the
	// variables a client may pass at session creation).
	ShellEnvAllow []string `json:"shell_env_allow,omitempty"`
	// DeferBuiltins defers the definitions of the rarely used built-in
	// tools behind ToolSearch, as Claude Code does with its shouldDefer
	// tools (default on; SXH_DEFER_BUILTINS).
	DeferBuiltins *bool `json:"defer_builtins,omitempty"`
	// OptIn names the tools Claude Code 2.1.337 offers only when its
	// --tools or --allowedTools list names them: "Glob" or "Grep" turns
	// on both search tools; "TodoWrite", "TaskCreate", "TaskGet",
	// "TaskList" or "TaskUpdate" the task list tools (TodoWrite with
	// CLAUDE_CODE_ENABLE_TASKS=false), as Claude Code's todoToolsOptIn.
	// Default none, as Claude Code's default set (SXH_TOOLS_OPT_IN,
	// comma-separated). A session also opts in as in Claude Code: its
	// --tools list or an --allowedTools rule naming Glob or Grep
	// (application.searchToolsOn).
	OptIn []string `json:"opt_in,omitempty"`
}

// SearchToolsOn reports whether Glob and Grep are offered (tools.opt_in
// names either, as Claude Code's searchToolsOptIn).
func (t ShellTools) SearchToolsOn() bool { return t.optedIn("Glob") || t.optedIn("Grep") }

// TodoToolOn reports whether tools.opt_in names one of the todo tools
// (Claude Code's todoToolsOptIn: TodoWrite, TaskCreate, TaskGet,
// TaskList or TaskUpdate).
func (t ShellTools) TodoToolOn() bool {
	for _, n := range []string{"TodoWrite", "TaskCreate", "TaskGet", "TaskList", "TaskUpdate"} {
		if t.optedIn(n) {
			return true
		}
	}
	return false
}

func (t ShellTools) optedIn(name string) bool {
	for _, n := range t.OptIn {
		if strings.EqualFold(strings.TrimSpace(n), name) {
			return true
		}
	}
	return false
}

// DeferBuiltinsOn reports whether built-in tools are deferred.
func (t ShellTools) DeferBuiltinsOn() bool { return t.DeferBuiltins == nil || *t.DeferBuiltins }

// Defaults of the shell settings.
const (
	DefaultShellTimeout         = 2 * time.Minute
	DefaultShellMaxTimeout      = 10 * time.Minute
	DefaultShellSnapshotTimeout = 10 * time.Second
	DefaultShellSnapshotTTL     = 24 * time.Hour
	DefaultShellOutputLimit     = 30000
)

// MaxTimeout is the effective tools.shell_max_timeout: never below the
// default timeout.
func (t Tools) MaxTimeout() time.Duration {
	d := t.ShellMaxTimeout.D()
	if d <= 0 {
		d = DefaultShellMaxTimeout
	}
	if d < t.ShellTimeout.D() {
		d = t.ShellTimeout.D()
	}
	return d
}

// SnapshotTimeout is the effective tools.shell_snapshot_timeout.
func (t Tools) SnapshotTimeout() time.Duration {
	if d := t.ShellSnapshotTimeout.D(); d > 0 {
		return d
	}
	return DefaultShellSnapshotTimeout
}

// SnapshotTTL is the effective tools.shell_snapshot_ttl.
func (t Tools) SnapshotTTL() time.Duration {
	if d := t.ShellSnapshotTTL.D(); d > 0 {
		return d
	}
	return DefaultShellSnapshotTTL
}

// OutputLimit is the effective tools.shell_output_limit.
func (t Tools) OutputLimit() int {
	if t.ShellOutputLimit > 0 {
		return t.ShellOutputLimit
	}
	return DefaultShellOutputLimit
}

func init() { RegisterValidator("tools.shell", validateShellTools) }

func validateShellTools(c *Config) error {
	t := c.Tools
	if s := strings.TrimSpace(t.Shell); s != "" && filepath.IsAbs(s) {
		if st, err := os.Stat(s); err != nil || st.IsDir() || st.Mode()&0o111 == 0 {
			return fmt.Errorf("config: tools.shell %s is not an executable file", s)
		}
	}
	for name, d := range map[string]Duration{
		"tools.shell_max_timeout":      t.ShellMaxTimeout,
		"tools.shell_snapshot_timeout": t.ShellSnapshotTimeout,
		"tools.shell_snapshot_ttl":     t.ShellSnapshotTTL,
	} {
		if d.D() < 0 {
			return fmt.Errorf("config: %s must not be negative", name)
		}
	}
	if m := t.ShellMaxTimeout.D(); m > 0 && m < t.ShellTimeout.D() {
		return fmt.Errorf("config: tools.shell_max_timeout (%s) is below tools.shell_timeout (%s)", m, t.ShellTimeout.D())
	}
	if t.ShellOutputLimit < 0 {
		return fmt.Errorf("config: tools.shell_output_limit must not be negative")
	}
	for _, name := range t.ShellEnvAllow {
		if !shellenv.ValidName(name) {
			return fmt.Errorf("config: tools.shell_env_allow: %q is not a variable name", name)
		}
		if shellenv.Refused(name) {
			return fmt.Errorf("config: tools.shell_env_allow: %s can never be set by a client", name)
		}
	}
	return nil
}

// applyShellEnv reads the shell settings' environment overrides.
func applyShellEnv(c *Config) {
	// SXH_SHELL, or Claude Code's CLAUDE_CODE_SHELL: the latter takes
	// only bash or zsh (a path or a program name), as there.
	if cc := os.Getenv("CLAUDE_CODE_SHELL"); os.Getenv("SXH_SHELL") != "" || cc == "" || bashOrZsh(cc) {
		envStr("SXH_SHELL", &c.Tools.Shell)
	}
	envDur("SXH_SHELL_MAX_TIMEOUT", &c.Tools.ShellMaxTimeout)
	envDur("SXH_SHELL_SNAPSHOT_TIMEOUT", &c.Tools.ShellSnapshotTimeout)
	if _, ok := os.LookupEnv("SXH_SHELL_SNAPSHOT"); ok {
		on := true
		envBool("SXH_SHELL_SNAPSHOT", &on)
		c.Tools.ShellSnapshot = &on
	}
	if v, ok := os.LookupEnv("SXH_TOOLS_OPT_IN"); ok {
		c.Tools.OptIn = nil
		for _, n := range strings.Split(v, ",") {
			if n = strings.TrimSpace(n); n != "" {
				c.Tools.OptIn = append(c.Tools.OptIn, n)
			}
		}
	}
	if _, ok := os.LookupEnv("SXH_DEFER_BUILTINS"); ok {
		on := true
		envBool("SXH_DEFER_BUILTINS", &on)
		c.Tools.DeferBuiltins = &on
	}
}

// bashOrZsh reports whether Claude Code takes a CLAUDE_CODE_SHELL value
// as bash or zsh: it contains "bash" or "zsh" (Claude Code 2.1.341).
func bashOrZsh(shell string) bool {
	s := strings.TrimSpace(shell)
	return strings.Contains(s, "bash") || strings.Contains(s, "zsh")
}
