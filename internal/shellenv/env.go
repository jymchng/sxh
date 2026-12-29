package shellenv

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// Limits of a client environment.
const (
	MaxClientEnvKeys  = 64
	MaxClientEnvValue = 16 << 10
	MaxClientEnvTotal = 64 << 10
)

// allowedEnv is the launch-environment allow-list: variables that select
// toolchains and locale in the terminal the client was started from.
var allowedEnv = map[string]bool{
	"PATH": true,
	// Python
	"VIRTUAL_ENV": true, "VIRTUAL_ENV_PROMPT": true,
	"CONDA_PREFIX": true, "CONDA_DEFAULT_ENV": true, "CONDA_EXE": true, "CONDA_PYTHON_EXE": true,
	"CONDA_SHLVL": true, "CONDA_PROMPT_MODIFIER": true,
	"PYENV_ROOT": true, "PYENV_VERSION": true, "PYENV_VIRTUAL_ENV": true, "PYENV_SHELL": true,
	"PIPENV_ACTIVE": true, "POETRY_ACTIVE": true, "UV_PROJECT_ENVIRONMENT": true,
	// Node
	"NVM_DIR": true, "NVM_BIN": true, "NVM_INC": true, "NVM_CD_FLAGS": true,
	"VOLTA_HOME": true, "FNM_DIR": true, "FNM_MULTISHELL_PATH": true, "PNPM_HOME": true,
	// Ruby, Go, Java, Rust and other toolchains
	"RBENV_VERSION": true, "RBENV_ROOT": true, "GEM_HOME": true, "GEM_PATH": true,
	"GOPATH": true, "GOROOT": true, "GOBIN": true, "GOTOOLCHAIN": true,
	"JAVA_HOME": true, "ANDROID_HOME": true, "ANDROID_SDK_ROOT": true,
	"CARGO_HOME": true, "RUSTUP_HOME": true, "RUSTUP_TOOLCHAIN": true,
	"ASDF_DIR": true, "ASDF_DATA_DIR": true, "MISE_SHELL": true, "SDKMAN_DIR": true,
	// Locale and terminal
	"LANG": true, "LANGUAGE": true, "TZ": true, "TERM": true, "COLORTERM": true, "NO_COLOR": true,
	// Session services of the user's login
	"SSH_AUTH_SOCK": true, "DISPLAY": true, "WAYLAND_DISPLAY": true, "XDG_RUNTIME_DIR": true,
	// Cloud and cluster selection (names, not credentials)
	"AWS_PROFILE": true, "AWS_REGION": true, "AWS_DEFAULT_REGION": true, "KUBECONFIG": true,
	// MCP limits and tool search of the run (Claude Code reads them from
	// the environment of each `claude`): the session's servers and tools
	// follow the shell `sxh` was started from (extensions module,
	// mcp_session_env.go). They come from that shell only: a settings
	// file's "env" is not a launch environment.
	"MCP_TIMEOUT": true, "MCP_TOOL_TIMEOUT": true, "ENABLE_TOOL_SEARCH": true,
}

var allowedEnvPrefixes = []string{"LC_"}

// refusedEnv names variables that change what a command executes or what
// a shell runs before it. They are refused outright (never ignored
// silently), and no configuration can allow them.
var refusedEnv = map[string]bool{
	"BASH_ENV": true, "ENV": true, "PROMPT_COMMAND": true, "SHELLOPTS": true, "BASHOPTS": true,
	"IFS": true, "PS4": true, "CDPATH": true, "GLOBIGNORE": true, "ZDOTDIR": true, "FPATH": true,
	"SHELL": true, "HOME": true, "USER": true, "LOGNAME": true,
	"PYTHONSTARTUP": true, "PYTHONINSPECT": true, "NODE_OPTIONS": true, "PERL5OPT": true,
	"PERL5LIB": true, "RUBYOPT": true, "RUBYLIB": true, "JAVA_TOOL_OPTIONS": true, "_JAVA_OPTIONS": true,
	"GIT_SSH": true, "GIT_SSH_COMMAND": true, "GIT_EXEC_PATH": true, "GIT_ASKPASS": true,
	"GIT_CONFIG_GLOBAL": true, "GIT_CONFIG_SYSTEM": true, "SSH_ASKPASS": true,
	"EDITOR": true, "VISUAL": true, "PAGER": true, "GIT_PAGER": true, "GIT_EDITOR": true,
	"GOFLAGS": true, "RUSTC_WRAPPER": true, "CC": true, "CXX": true, "MAKEFLAGS": true,
	// Moves the managed policy: only the daemon's own environment may
	// set it (config.EnvManagedSettingsPath).
	"CLAUDE_CODE_MANAGED_SETTINGS_PATH": true,
}

var refusedEnvPrefixes = []string{"LD_", "DYLD_", "BASH_FUNC_", "SXH_", "GIT_CONFIG_"}

// Refused reports whether a client may never set the variable.
func Refused(name string) bool {
	if refusedEnv[name] {
		return true
	}
	for _, p := range refusedEnvPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// Allowed reports whether name is on the launch-environment allow-list
// (extra extends it; a refused name is never allowed).
func Allowed(name string, extra []string) bool {
	if Refused(name) || !ValidName(name) {
		return false
	}
	if allowedEnv[name] {
		return true
	}
	for _, p := range allowedEnvPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	for _, e := range extra {
		if e == name {
			return true
		}
	}
	return false
}

// AllowedNames lists the allow-list for documentation and shell.status
// (prefix entries end in "*").
func AllowedNames(extra []string) []string {
	out := make([]string, 0, len(allowedEnv)+len(extra)+1)
	for k := range allowedEnv {
		out = append(out, k)
	}
	for _, p := range allowedEnvPrefixes {
		out = append(out, p+"*")
	}
	for _, e := range extra {
		if !allowedEnv[e] && !Refused(e) && ValidName(e) {
			out = append(out, e)
		}
	}
	sort.Strings(out)
	return out
}

// ClientEnv is a vetted client environment.
type ClientEnv struct {
	// Env holds the accepted variables.
	Env map[string]string
	// Ignored lists the names that are not on the allow-list (sorted).
	Ignored []string
}

// FilterClientEnv vets the environment a client passes for a session.
// Names off the allow-list are dropped and reported in Ignored. A refused
// name (LD_PRELOAD, BASH_ENV, ...), a malformed name or value, or an
// oversized environment is an error: nothing is accepted.
func FilterClientEnv(in map[string]string, extra []string) (ClientEnv, error) {
	out := ClientEnv{Env: map[string]string{}}
	if len(in) > 4*MaxClientEnvKeys {
		return out, fmt.Errorf("env has %d variables; send only the launch environment (at most %d)", len(in), 4*MaxClientEnvKeys)
	}
	total := 0
	for k, v := range in {
		switch {
		case !ValidName(k):
			return ClientEnv{}, fmt.Errorf("env: %q is not a valid variable name", k)
		case Refused(k):
			return ClientEnv{}, fmt.Errorf("env: %s may not be set by a client", k)
		case strings.ContainsRune(v, 0):
			return ClientEnv{}, fmt.Errorf("env: the value of %s contains a NUL byte", k)
		case len(v) > MaxClientEnvValue:
			return ClientEnv{}, fmt.Errorf("env: the value of %s exceeds %d bytes", k, MaxClientEnvValue)
		}
		if !Allowed(k, extra) {
			out.Ignored = append(out.Ignored, k)
			continue
		}
		if k == "PATH" {
			v = cleanPath(v)
			if v == "" {
				continue
			}
		}
		total += len(k) + len(v)
		out.Env[k] = v
	}
	if len(out.Env) > MaxClientEnvKeys {
		return ClientEnv{}, fmt.Errorf("env: %d accepted variables exceed the limit of %d", len(out.Env), MaxClientEnvKeys)
	}
	if total > MaxClientEnvTotal {
		return ClientEnv{}, fmt.Errorf("env: the accepted variables exceed %d bytes", MaxClientEnvTotal)
	}
	sort.Strings(out.Ignored)
	return out, nil
}

// cleanPath drops the empty and relative entries of a PATH value: they
// resolve against the working directory, which the workspace controls.
func cleanPath(v string) string {
	var keep []string
	for _, e := range filepath.SplitList(v) {
		if filepath.IsAbs(e) {
			keep = append(keep, filepath.Clean(e))
		}
	}
	return strings.Join(keep, string(filepath.ListSeparator))
}

// LaunchEnv picks the allow-listed variables out of a process
// environment (os.Environ()): what a launcher sends at session creation.
func LaunchEnv(environ []string) map[string]string {
	out := map[string]string{}
	for _, kv := range environ {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || v == "" || !Allowed(k, nil) || len(v) > MaxClientEnvValue {
			continue
		}
		out[k] = v
	}
	return out
}

// LaunchEnvFor picks a launcher's environment for a daemon whose
// allow-list is allow (shell.status env_allow: names, and prefixes ending
// in "*"); a nil allow uses the built-in list. Refused names never pass,
// and the result stays within the limits the daemon enforces (PATH
// first, then by name), so the request cannot fail on size.
func LaunchEnvFor(environ []string, allow []string) map[string]string {
	if allow == nil {
		return LaunchEnv(environ)
	}
	names, prefixes := map[string]bool{}, []string(nil)
	for _, a := range allow {
		if p, ok := strings.CutSuffix(a, "*"); ok {
			prefixes = append(prefixes, p)
		} else {
			names[a] = true
		}
	}
	allowed := func(k string) bool {
		if names[k] {
			return true
		}
		for _, p := range prefixes {
			if p != "" && strings.HasPrefix(k, p) {
				return true
			}
		}
		return false
	}
	all := map[string]string{}
	for _, kv := range environ {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || v == "" || !ValidName(k) || Refused(k) || !allowed(k) ||
			len(v) > MaxClientEnvValue || strings.ContainsRune(v, 0) {
			continue
		}
		if k == "PATH" {
			if v = cleanPath(v); v == "" {
				continue
			}
		}
		all[k] = v
	}
	keys := make([]string, 0, len(all))
	for k := range all {
		if k != "PATH" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	if _, ok := all["PATH"]; ok {
		keys = append([]string{"PATH"}, keys...)
	}
	out, total := map[string]string{}, 0
	for _, k := range keys {
		n := len(k) + len(all[k])
		if len(out) >= MaxClientEnvKeys || total+n > MaxClientEnvTotal {
			continue
		}
		out[k], total = all[k], total+n
	}
	return out
}

// Entries renders env as sorted KEY=VALUE entries.
func Entries(env map[string]string) []string {
	out := make([]string, 0, len(env))
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

// EncodeEnv renders env as a JSON object ("" when empty).
func EncodeEnv(env map[string]string) string {
	if len(env) == 0 {
		return ""
	}
	raw, _ := json.Marshal(env)
	return string(raw)
}

// DecodeEnv parses EncodeEnv output (nil on "" or malformed input).
func DecodeEnv(s string) map[string]string {
	if s == "" {
		return nil
	}
	var m map[string]string
	if json.Unmarshal([]byte(s), &m) != nil {
		return nil
	}
	return m
}
