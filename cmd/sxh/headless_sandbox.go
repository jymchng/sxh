package main

import (
	"context"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// sandboxStatus is the part of sandbox.status print mode reads.
type sandboxStatus struct {
	Enabled           bool     `json:"enabled"`
	Active            bool     `json:"active"`
	FailIfUnavailable bool     `json:"fail_if_unavailable"`
	Missing           []string `json:"missing"`
	Errors            []string `json:"errors"`
}

// sandboxUnavailableReason says why an enabled sandbox does not start,
// in the words of Claude Code 2.1.351 (live, a machine without socat:
// "sandbox is enabled but dependencies are missing: socat not installed
// · install missing tools (e.g. apt install bubblewrap socat) or see
// https://code.claude.com/docs/en/sandboxing"). sxh's sandbox needs
// bubblewrap only.
func sandboxUnavailableReason(st sandboxStatus) string {
	const docs = "https://code.claude.com/docs/en/sandboxing"
	if len(st.Missing) > 0 {
		var miss []string
		for _, m := range st.Missing {
			if m == "bwrap" {
				m = "bubblewrap (bwrap)"
			}
			miss = append(miss, m+" not installed")
		}
		return "sandbox is enabled but dependencies are missing: " + strings.Join(miss, ", ") +
			" · install missing tools (e.g. apt install bubblewrap) or see " + docs
	}
	if len(st.Errors) > 0 {
		return "sandbox is enabled but cannot start: " + strings.Join(st.Errors, "; ") + " · see " + docs
	}
	return "sandbox is enabled but not available on this machine · see " + docs
}

// sandboxStartNotice is what print mode writes on stderr before a run
// whose settings enable a sandbox that cannot start (Claude Code
// 2.1.351, live): a warning that commands run unsandboxed, or, with
// sandbox.failIfUnavailable, the error the run ends with (exit 1, no
// request is sent).
func sandboxStartNotice(ctx context.Context, link daemonlink.Link, sessionID string) (msg string, fatal bool) {
	var st sandboxStatus
	if link.Call(ctx, "sandbox.status", map[string]any{"session_id": sessionID}, &st) != nil || !st.Enabled || st.Active {
		return "", false
	}
	reason := sandboxUnavailableReason(st)
	if st.FailIfUnavailable {
		return "\nError: sandbox required but unavailable: " + reason +
			"\n  Refusing to start without a working sandbox (see sandbox.failIfUnavailable).\n\n", true
	}
	return "\n⚠ Sandbox disabled: " + reason +
		"\n  Commands will run WITHOUT sandboxing. Network and filesystem restrictions will NOT be enforced.\n\n", false
}
