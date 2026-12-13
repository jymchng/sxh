package envx

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// CLAUDE_CODE_SUBPROCESS_ENV_SCRUB (SXH_SUBPROCESS_ENV_SCRUB) set to a
// true value strips the model and cloud provider credentials from the
// environment of the processes sxh starts (shell commands, hooks, MCP
// servers), as Claude Code does. It does not scrub arbitrary secrets
// such as GITHUB_TOKEN or NPM_TOKEN.

// EnvScrub is the Claude Code name of the switch.
const EnvScrub = "CLAUDE_CODE_SUBPROCESS_ENV_SCRUB"

var scrubMu sync.RWMutex

// AddScrubbed adds credential variables to the scrub list: the daemon
// names the api_key_env of its providers.
func AddScrubbed(names ...string) {
	scrubMu.Lock()
	defer scrubMu.Unlock()
	for _, n := range names {
		if n != "" {
			scrubbed[n] = true
		}
	}
}

// ScrubOn reports whether the switch is set to a true value in the
// process environment.
func ScrubOn() bool {
	switch strings.ToLower(strings.TrimSpace(Get(EnvScrub))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// Scrub returns env (KEY=VALUE entries) without the credential
// variables when the switch is on, else env unchanged.
func Scrub(env []string) []string {
	if !ScrubOn() {
		return env
	}
	scrubMu.RLock()
	defer scrubMu.RUnlock()
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if scrubbed[name] || scrubbed[strings.TrimPrefix(name, "SXH_")] {
			continue
		}
		drop := false
		for _, n := range Names(name) {
			if scrubbed[n] {
				drop = true
			}
		}
		if !drop {
			out = append(out, kv)
		}
	}
	return out
}

// Environ is os.Environ() through Scrub: the base environment of a
// process sxh starts.
func Environ() []string { return Scrub(os.Environ()) }

// ApplyTmpDir makes CLAUDE_CODE_TMPDIR (SXH_TMPDIR) the temporary directory of this process and of the processes it
// starts (TMPDIR), as Claude Code places its temporary files there. The
// binaries call it first thing.
func ApplyTmpDir() {
	if v := strings.TrimSpace(Get("CLAUDE_CODE_TMPDIR")); v != "" {
		_ = os.Setenv("TMPDIR", v)
	}
}

// SandboxTmpBase is the folder under which the private temporary
// folders of sandboxed commands are made: CLAUDE_TMPDIR
// (SXH_SANDBOX_TMPDIR) when CLAUDE_CODE_TMPDIR is not set, as Claude
// Code 2.1.337 gives a sandboxed command
// TMPDIR = CLAUDE_CODE_TMPDIR || CLAUDE_TMPDIR || "/tmp/claude" (`oIt`).
// "" is the process's temporary folder, which ApplyTmpDir has already
// pointed at CLAUDE_CODE_TMPDIR.
func SandboxTmpBase() string {
	if strings.TrimSpace(Get("CLAUDE_CODE_TMPDIR")) != "" {
		return ""
	}
	v := strings.TrimSpace(Get("CLAUDE_TMPDIR"))
	if v == "" || !filepath.IsAbs(v) {
		return ""
	}
	if err := os.MkdirAll(v, 0o700); err != nil {
		return ""
	}
	return v
}
