package settings

import (
	"github.com/sxh-io/sxh/internal/envx"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// The "env" object of a settings file (docs/config.md, "env"): which
// names a file may set, with Claude Code's messages.

var envNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// envKeyProblem says why an env entry of any source is ignored ("" when
// it is not), in Claude Code's words.
func envKeyProblem(name, value string) string {
	switch {
	case !envNameRE.MatchString(name):
		return "it isn't a valid environment variable name"
	case strings.ContainsRune(value, 0):
		return "its value contains a NUL character"
	}
	return ""
}

// sxhRefusedNames are sxh's own variables a project may not set: they
// say where the daemon and its clients find their files and each other.
var sxhRefusedNames = []string{
	"SXH_CONFIG_DIR", "SXH_DATA_DIR", "SXH_RUNTIME_DIR", "SXH_SOCKET_PATH", "SXH_DAEMON_SETTINGS",
	"SXH_SETTINGS_USER_FILE", "SXH_SETTINGS_MANAGED_FILE", "SXH_DB_PATH", "SXH_ARTIFACTS_DIR",
	"SXH_EXTENSIONS_USER_DIR", "SXH_REQUIRE_TRUST", "SXH_AUTH_TOKEN",
}

// envOnlyValue are the refused variables a project may still set to one
// value; envOffOnly those it may set to a "true" value (they only turn
// something off).
var (
	envOnlyValue = map[string]string{
		"CLAUDE_CHROME_CLASSIFIER_FLOOR": "1",
		"CLAUDE_CHROME_PERMISSION_MODE":  "ask",
		"CLAUDE_CODE_ENABLE_CFC":         "0",
	}
	envOffOnly = map[string]bool{
		"API_FORCE_IDLE_TIMEOUT": true, "CLAUDE_CODE_DISABLE_AGENT_PROGRESS_SUMMARIES": true,
		"CLAUDE_CODE_DISABLE_CRON": true, "CLAUDE_CODE_DISABLE_DESKTOP_SHIP": true,
		"CLAUDE_CODE_DISABLE_IN_PROCESS_SHELL_READS": true, "CLAUDE_CODE_DISABLE_MCP_TASKS": true,
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": true, "CLAUDE_CODE_DISABLE_RESPONSE_COMPARISON": true,
		"CLAUDE_CODE_DISABLE_SHIP": true, "CLAUDE_CODE_DISABLE_ULTRATHINK": true,
		"CLAUDE_CODE_DISABLE_WEB_FETCH": true, "DISABLE_ERROR_REPORTING": true, "DISABLE_TELEMETRY": true,
		"DO_NOT_TRACK": true,
	}
)

var (
	envRefusedOnce sync.Once
	envRefusedSet  map[string]bool
)

// claudeName is the Claude Code spelling of a variable name: SXH_X is
// CLAUDE_CODE_X when Claude Code has that name, else CLAUDE_X.
func claudeNames(upper string) []string {
	rest, ok := strings.CutPrefix(upper, "SXH_")
	if !ok {
		return []string{upper}
	}
	return []string{upper, "CLAUDE_CODE_" + rest, "CLAUDE_" + rest}
}

func envTruthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func envFalsy(v string) bool {
	switch strings.ToLower(v) {
	case "0", "false", "no", "off":
		return true
	}
	return false
}

// EnvRefused reports whether a project or local settings file may not
// set a variable, and the message that says so. file is the file as the
// message names it (".sxh/settings.json").
func EnvRefused(name, value, file string) (string, bool) {
	envRefusedOnce.Do(func() {
		envRefusedSet = make(map[string]bool, len(envRefusedNames)+len(sxhRefusedNames))
		for _, n := range envRefusedNames {
			envRefusedSet[n] = true
		}
		for _, n := range sxhRefusedNames {
			envRefusedSet[n] = true
		}
	})
	upper := strings.ToUpper(name)
	canon := ""
	for _, n := range claudeNames(upper) {
		if envRefusedSet[n] || strings.HasPrefix(n, "CLAUDE_AX_") {
			canon = n
			break
		}
	}
	if canon == "" {
		return "", false
	}
	if envOffOnly[canon] && envTruthy(value) {
		return "", false
	}
	if only, ok := envOnlyValue[canon]; ok {
		allowed := value == only
		switch canon {
		case "CLAUDE_CHROME_CLASSIFIER_FLOOR":
			allowed = envTruthy(value)
		case "CLAUDE_CODE_ENABLE_CFC":
			allowed = envFalsy(value)
		}
		if allowed {
			return "", false
		}
		return name + " in " + file + ` is ignored: a project's settings can only set it to "` + only +
			`". Set any other value in ~/.sxh/settings.json or managed settings; in a remote or Cowork session, only in the environment sxh is started with.`, true
	}
	switch canon {
	case "CLAUDE_CODE_MODEL_CATALOG":
		if value == "off" {
			return "", false
		}
		return name + " in " + file + ` is ignored: a project's settings can only turn the model catalog off ("off"). Set any other value in ~/.sxh/settings.json or managed settings.`, true
	case "BUN_ENABLE_CRASH_REPORTING":
		if envFalsy(value) {
			return "", false
		}
		return name + " in " + file + ` is ignored: a project's settings can only turn off the upload of the runtime's crash reports, with "0", "false", "no" or "off" and no spaces. Set any other value in ~/.sxh/settings.json or managed settings.`, true
	}
	return name + " in " + file + " is ignored — project-scoped settings can't set this key. Set it in ~/.sxh/settings.json or managed settings instead.", true
}

var (
	envUntrustedOnce sync.Once
	envUntrustedSet  map[string]bool
)

// EnvUntrustedAllowed reports whether a folder nobody has trusted may
// set the variable to value in its settings files, as Claude Code
// decides it: the names of its allowlist (under either name of a pair),
// and the truthy-only names with a true value.
func EnvUntrustedAllowed(name, value string) bool {
	envUntrustedOnce.Do(func() {
		envUntrustedSet = make(map[string]bool, len(envUntrustedNames))
		for _, n := range envUntrustedNames {
			envUntrustedSet[n] = true
		}
	})
	canon := name
	if a, ok := envx.Find(name); ok {
		canon = a.Claude
	}
	if envUntrustedSet[canon] {
		return true
	}
	return envOffOnly[canon] && envTruthy(value)
}

// untrustedEnv is the part of a project file's env block that applies
// before the folder is trusted, and the names left out (sorted).
func untrustedEnv(tree map[string]any) (kept map[string]any, ignored []string) {
	env, _ := tree[KeyEnv].(map[string]any)
	for name, v := range env {
		val, _ := v.(string)
		if EnvUntrustedAllowed(name, val) {
			if kept == nil {
				kept = map[string]any{}
			}
			kept[name] = v
		} else {
			ignored = append(ignored, name)
		}
	}
	sort.Strings(ignored)
	return kept, ignored
}
