package netx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
)

// SettingsEnvKeys are the environment variables that a settings file's
// "env" object may set for the daemon process itself, so that a proxy,
// CA bundle, client certificate or API timeout written there (as Claude
// Code users do in ~/.claude/settings.json) applies to sxh's own
// outbound requests and not only to the commands its tools run.
var SettingsEnvKeys = []string{
	// Proxy
	"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "NO_PROXY", "no_proxy",
	"CLAUDE_CODE_HTTPS_PROXY", "CLAUDE_CODE_HTTP_PROXY",
	// TLS
	"NODE_EXTRA_CA_CERTS", "SSL_CERT_FILE", "SSL_CERT_DIR", "CLAUDE_CODE_CERT_STORE",
	"CLAUDE_CODE_CLIENT_CERT", "CLAUDE_CODE_CLIENT_KEY", "CLAUDE_CODE_CLIENT_KEY_PASSPHRASE",
	"NODE_TLS_REJECT_UNAUTHORIZED",
	"SXH_EXTRA_CA_CERTS", "SXH_CERT_STORE", "SXH_CLIENT_CERT", "SXH_CLIENT_KEY", "SXH_CLIENT_KEY_PASSPHRASE",
	"SXH_TLS_REJECT_UNAUTHORIZED",
	// Model API
	"ANTHROPIC_BASE_URL", "ANTHROPIC_API_KEY", "ANTHROPIC_CUSTOM_HEADERS",
	"API_TIMEOUT_MS", "API_FORCE_IDLE_TIMEOUT", "CLAUDE_STREAM_IDLE_TIMEOUT_MS", "CLAUDE_CODE_MAX_RETRIES",
	"CLAUDE_CODE_DISABLE_RESPONSE_COMPRESSION",
	"SXH_API_TIMEOUT", "SXH_STREAM_IDLE_TIMEOUT", "SXH_MAX_RETRIES", "SXH_DISABLE_RESPONSE_COMPRESSION",
	// MCP
	"MCP_TIMEOUT", "MCP_TOOL_TIMEOUT", "MCP_OAUTH_CALLBACK_PORT",
	"SXH_MCP_STARTUP_TIMEOUT", "SXH_MCP_CALL_TIMEOUT", "SXH_MCP_OAUTH_CALLBACK_PORT",
	// Traffic switches (sxh sends no telemetry; accepted for completeness)
	"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "DISABLE_TELEMETRY", "DISABLE_ERROR_REPORTING",
	"DISABLE_AUTOUPDATER", "DISABLE_BUG_COMMAND", "DO_NOT_TRACK",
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

// ApplySettingsEnv sets the SettingsEnvKeys found in the "env" objects of
// the given files through setenv. Files come lowest precedence first: a
// later file overrides an earlier one, and every file overrides the
// launch environment, as Claude Code copies its settings' env into
// process.env at start-up. Missing files are skipped; a file that does
// not parse is reported in warnings and skipped. Other keys of "env" are
// not applied to the daemon (sxh passes them to the commands its shell
// tool runs instead).
func ApplySettingsEnv(files []SettingsEnvSource, setenv func(k, v string) error) (applied []AppliedEnv, warnings []string) {
	vals := map[string]string{}
	from := map[string]string{}
	for _, f := range files {
		if f.Path == "" {
			continue
		}
		data, err := os.ReadFile(f.Path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("settings env: %s: %v", f.Path, err))
			continue
		}
		var doc struct {
			Env map[string]any `json:"env"`
		}
		if err := json.Unmarshal(data, &doc); err != nil {
			warnings = append(warnings, fmt.Sprintf("settings env: %s: %v", f.Path, err))
			continue
		}
		for k, v := range doc.Env {
			if !IsSettingsEnvKey(k) {
				continue
			}
			var s string
			switch t := v.(type) {
			case string:
				s = t
			case float64, bool:
				s = fmt.Sprint(t)
			default:
				warnings = append(warnings, fmt.Sprintf("settings env: %s: %s is not a string", f.Path, k))
				continue
			}
			vals[k], from[k] = s, f.Label
		}
	}
	names := make([]string, 0, len(vals))
	for k := range vals {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		if err := setenv(k, vals[k]); err != nil {
			warnings = append(warnings, fmt.Sprintf("settings env: %s: %v", k, err))
			continue
		}
		applied = append(applied, AppliedEnv{Name: k, Source: from[k]})
	}
	return applied, warnings
}
