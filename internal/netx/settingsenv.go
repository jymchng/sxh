package netx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"syscall"

	"github.com/sxh-io/sxh/internal/envx"
)

// SettingsEnvKeys are the environment variables that a settings file's
// "env" object may set for the daemon itself, so that a proxy, CA
// bundle, client certificate or API timeout written there (as Claude
// Code users do in ~/.claude/settings.json or a project's
// .claude/settings.json) applies to sxh's own outbound requests and not
// only to the commands its tools run. Every Claude Code name in the list
// is accepted under its SXH_ name too (envx.Aliases).
var SettingsEnvKeys = withAliases([]string{
	// Proxy
	"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "NO_PROXY", "no_proxy",
	"CLAUDE_CODE_HTTPS_PROXY", "CLAUDE_CODE_HTTP_PROXY",
	// TLS
	"NODE_EXTRA_CA_CERTS", "SSL_CERT_FILE", "SSL_CERT_DIR", "CLAUDE_CODE_CERT_STORE",
	"CLAUDE_CODE_CLIENT_CERT", "CLAUDE_CODE_CLIENT_KEY", "CLAUDE_CODE_CLIENT_KEY_PASSPHRASE",
	"CLAUDE_CODE_DISABLE_MTLS_RELOAD_ON_STALE_CONNECTION",
	"NODE_TLS_REJECT_UNAUTHORIZED",
	"SXH_EXTRA_CA_CERTS", "SXH_TLS_REJECT_UNAUTHORIZED",
	// Model API
	"ANTHROPIC_BASE_URL", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_CUSTOM_HEADERS", "ANTHROPIC_BETAS",
	"CLAUDE_CODE_EXTRA_BODY", "CLAUDE_CODE_EXTRA_METADATA", "CLAUDE_CODE_ATTRIBUTION_HEADER",
	"API_TIMEOUT_MS", "API_FORCE_IDLE_TIMEOUT", "CLAUDE_STREAM_IDLE_TIMEOUT_MS", "CLAUDE_CODE_MAX_RETRIES",
	"CLAUDE_CODE_OVERLOADED_RETRY_BASE_DELAY_MS", "CLAUDE_CODE_OVERLOADED_RETRY_MAX_DELAY_MS",
	"CLAUDE_CODE_DISABLE_RESPONSE_COMPRESSION", "CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK",
	"SXH_API_TIMEOUT", "SXH_STREAM_IDLE_TIMEOUT",
	"CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS", "CLAUDE_SLOW_FIRST_BYTE_MS", "CLAUDE_ENABLE_STREAM_WATCHDOG", "CLAUDE_ENABLE_BYTE_WATCHDOG",
	"CLAUDE_CODE_ENABLE_PROXY_AUTH_HELPER", "CLAUDE_CODE_PROXY_AUTH_HELPER_TTL_MS",
	// MCP
	"MCP_TIMEOUT", "MCP_TOOL_TIMEOUT", "MCP_OAUTH_CALLBACK_PORT",
	"SXH_MCP_STARTUP_TIMEOUT", "SXH_MCP_CALL_TIMEOUT", "SXH_MCP_OAUTH_CALLBACK_PORT",
	"ENABLE_TOOL_SEARCH", "CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS",
	// Traffic switches (sxh sends no telemetry; accepted for completeness)
	"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "DISABLE_TELEMETRY", "DISABLE_ERROR_REPORTING",
	"DISABLE_AUTOUPDATER", "DISABLE_BUG_COMMAND", "DO_NOT_TRACK",
})

// withAliases adds the other name of every aliased variable of keys.
func withAliases(keys []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, k := range keys {
		for _, n := range append([]string{k}, envx.Names(k)...) {
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	return out
}

// IsSettingsEnvKey reports whether name is one of SettingsEnvKeys.
func IsSettingsEnvKey(name string) bool {
	for _, k := range SettingsEnvKeys {
		if k == name {
			return true
		}
	}
	return false
}

// SettingsEnvSource is one settings file whose "env" object is read.
type SettingsEnvSource struct {
	Path  string
	Label string // "claude-user", "user", "claude-managed", "managed"
}

// AppliedEnv is one variable set from a settings file.
type AppliedEnv struct {
	Name   string
	Source string // the label of the file that set it
}

// SettingsEnv is the merged "env" of settings files: values and the
// label of the file each comes from.
type SettingsEnv struct {
	Values map[string]string
	From   map[string]string
}

// ReadSettingsEnv merges the "env" objects of files, lowest precedence
// first (a later file overrides an earlier one). keep selects the
// variables taken (nil = all). Missing files are skipped; a file that
// does not parse is reported in warnings and skipped.
func ReadSettingsEnv(files []SettingsEnvSource, keep func(string) bool) (SettingsEnv, []string) {
	out := SettingsEnv{Values: map[string]string{}, From: map[string]string{}}
	var warnings []string
	for _, f := range files {
		if f.Path == "" {
			continue
		}
		data, err := os.ReadFile(f.Path)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			continue
		}
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("settings env: %s: %v", f.Path, err))
			continue
		}
		env, err := parseEnvObject(data)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("settings env: %s: %v", f.Path, err))
			continue
		}
		for _, k := range sortedNames(env) {
			if keep != nil && !keep(k) {
				continue
			}
			var s string
			switch t := env[k].(type) {
			case string:
				s = t
			case float64, bool:
				s = fmt.Sprint(t)
			default:
				warnings = append(warnings, fmt.Sprintf("settings env: %s: %s is not a string", f.Path, k))
				continue
			}
			out.Values[k], out.From[k] = s, f.Label
		}
	}
	return out, warnings
}

func parseEnvObject(data []byte) (map[string]any, error) {
	var doc struct {
		Env map[string]any `json:"env"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	return doc.Env, nil
}

func sortedNames[V any](m map[string]V) []string {
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// ApplySettingsEnv sets the SettingsEnvKeys found in the "env" objects of
// the given files through setenv. Files come lowest precedence first: a
// later file overrides an earlier one, and every file overrides the
// launch environment, as Claude Code copies its settings' env into
// process.env at start-up. Missing files are skipped; a file that does
// not parse is reported in warnings and skipped. Other keys of "env" are
// not applied to the daemon (sxh passes them to the commands its shell
// tool runs instead). Project files are not applied here: one daemon
// serves many workspaces, so their variables apply per session
// (SessionEnv).
func ApplySettingsEnv(files []SettingsEnvSource, setenv func(k, v string) error) (applied []AppliedEnv, warnings []string) {
	env, warnings := ReadSettingsEnv(files, IsSettingsEnvKey)
	for _, k := range sortedNames(env.Values) {
		if err := setenv(k, env.Values[k]); err != nil {
			warnings = append(warnings, fmt.Sprintf("settings env: %s: %v", k, err))
			continue
		}
		applied = append(applied, AppliedEnv{Name: k, Source: env.From[k]})
	}
	return applied, warnings
}
