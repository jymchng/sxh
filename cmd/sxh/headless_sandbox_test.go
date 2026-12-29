package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// TestSandboxStartNotice: print mode says that an enabled sandbox cannot
// start, in Claude Code 2.1.351's words (live, a machine without socat:
// docs/cc-parity/captures/cc-2.1.351/sandbox/print/runs.txt, nosocat-in
// and nosocat-fail), and refuses to run with sandbox.failIfUnavailable.
func TestSandboxStartNotice(t *testing.T) {
	notice := func(st map[string]any) (string, bool) {
		link := &daemonlink.FakeLink{CallFn: func(method string, _, result any) error {
			if method != "sandbox.status" {
				t.Fatalf("called %s", method)
			}
			b, _ := json.Marshal(st)
			return json.Unmarshal(b, result)
		}}
		return sandboxStartNotice(context.Background(), link, "ses_1")
	}
	for name, st := range map[string]map[string]any{
		"off":     {"enabled": false},
		"working": {"enabled": true, "active": true},
	} {
		if msg, fatal := notice(st); msg != "" || fatal {
			t.Fatalf("%s: %q %v", name, msg, fatal)
		}
	}
	msg, fatal := notice(map[string]any{"enabled": true, "missing": []string{"bwrap"}})
	want := "\n⚠ Sandbox disabled: sandbox is enabled but dependencies are missing: bubblewrap (bwrap) not installed · install missing tools (e.g. apt install bubblewrap) or see https://code.claude.com/docs/en/sandboxing\n" +
		"  Commands will run WITHOUT sandboxing. Network and filesystem restrictions will NOT be enforced.\n\n"
	if fatal || msg != want {
		t.Fatalf("missing bwrap: %v %q", fatal, msg)
	}
	msg, fatal = notice(map[string]any{"enabled": true, "fail_if_unavailable": true, "missing": []string{"bwrap"}})
	want = "\nError: sandbox required but unavailable: sandbox is enabled but dependencies are missing: bubblewrap (bwrap) not installed · install missing tools (e.g. apt install bubblewrap) or see https://code.claude.com/docs/en/sandboxing\n" +
		"  Refusing to start without a working sandbox (see sandbox.failIfUnavailable).\n\n"
	if !fatal || msg != want {
		t.Fatalf("required: %v %q", fatal, msg)
	}
	if msg, _ := notice(map[string]any{"enabled": true, "errors": []string{"user namespaces are off"}}); !strings.Contains(msg, "sandbox is enabled but cannot start: user namespaces are off") {
		t.Fatalf("errors: %q", msg)
	}
}

// TestSandboxPrintShapes: what print mode writes about a sandboxed Bash
// call, as Claude Code 2.1.351 (live, the same capture).
func TestSandboxPrintShapes(t *testing.T) {
	// permission_decision.reason_type of a call that ran.
	for _, tc := range []struct{ mode, data, want string }{
		{"default", `{"allowed_by":"sandbox"}`, "other"},
		{"dontAsk", `{"allowed_by":"sandbox"}`, "other"},
		{"default", `{"allowed_by":"read_only"}`, "subcommandResults"},
		{"default", `{"allowed_by":"rule"}`, "rule"},
		{"acceptEdits", `{}`, "mode"},
		{"default", `{}`, "rule"},
	} {
		if got := ccAcceptDecision(tc.mode, json.RawMessage(tc.data))["reason_type"]; got != tc.want {
			t.Errorf("%s %s: reason_type %v, want %s", tc.mode, tc.data, got, tc.want)
		}
	}
	// decision_reason_type of a refused call.
	for msg, want := range map[string]string{
		"Run outside of the sandbox":                                             "sandboxOverride",
		"A variable in this command can't be checked before it runs":             "other",
		"A variable in braces in this command can't be checked before it runs":   "other",
		"sxh requested permissions to use Bash, but you haven't granted it yet.": "",
		// dontAsk mode's refusal (Claude Code 2.1.351, sandbox/dis-dontask).
		"Permission to use Bash has been denied because sxh is running in don't ask mode. IMPORTANT: You *may* attempt …": "mode",
	} {
		if got := ccDeniedReasonType(msg); got != want {
			t.Errorf("%q: decision_reason_type %q, want %q", msg, got, want)
		}
	}
	// OWN-122, 2.1.358 (full parity run of 2026-12-29): the type and the
	// reason of the other refusals.
	for _, c := range []struct{ msg, typ, why string }{
		{"This command requires approval", "other", "This command requires approval"},
		{"Quoted text in this command can't be checked before it runs", "other", "Quoted text in this command can't be checked before it runs"},
		{"A group of commands in parentheses or braces can't be checked before it runs", "other", "A group of commands in parentheses or braces can't be checked before it runs"},
		{"A variable in this command can't be checked before it runs", "other", "A variable in this command can't be checked before it runs"},
		{"Refusing to write /w/l: it is a symbolic link. Write to the link's target path instead: /w/t", "other", "Write target is a symbolic link"},
		{"This Bash command contains multiple operations. The following part requires approval: exit 3", "subcommandResults", ""},
		{"This command uses `&` to keep running in the background, where it can't be checked. Approve only if you trust it.", "safetyCheck", "This command uses `&` to keep running in the background, where it can't be checked. Approve only if you trust it."},
		{"sxh requested permissions to edit /w/.git/config which is a sensitive file.", "safetyCheck", "sxh requested permissions to edit /w/.git/config which is a sensitive file."},
		{"sxh requested permissions to write to /w/new.txt, but you haven't granted it yet.", "", ""},
		{"Run outside of the sandbox", "sandboxOverride", ""},
	} {
		typ := ccDeniedReasonType(c.msg)
		if why := ccDeniedReason(c.msg, typ); typ != c.typ || why != c.why {
			t.Errorf("%q: type %q reason %q, want %q %q", c.msg, typ, why, c.typ, c.why)
		}
	}
	// The proxy's refusals are the command's stderr.
	block := "<sandbox_violations>\ndeny network-outbound example.org:80 (user denied)\n</sandbox_violations>"
	res := ccToolUseResult("Bash", json.RawMessage(`{"command":"curl http://example.org/"}`), "Connection blocked by network allowlist\n"+block).(map[string]any)
	if res["stdout"] != "Connection blocked by network allowlist" || res["stderr"] != block {
		t.Fatalf("tool_use_result %v", res)
	}
	res = ccToolUseResult("Bash", json.RawMessage(`{"command":"echo hi"}`), "hi").(map[string]any)
	if res["stdout"] != "hi" || res["stderr"] != "" {
		t.Fatalf("plain result %v", res)
	}
	// Words in the output are not a block.
	res = ccToolUseResult("Bash", json.RawMessage(`{"command":"cat notes"}`), "see <sandbox_violations>\nx").(map[string]any)
	if res["stderr"] != "" {
		t.Fatalf("output mistaken for a block: %v", res)
	}
}

// Claude Code 2.1.351 (live, knowledge/03-tools.md): a Read an allow
// rule names is accepted by the rule, a read the mode lets run by the
// mode.
func TestReadDecisionReason(t *testing.T) {
	for _, tc := range []struct{ mode, data, want string }{
		{"default", `{}`, "mode"},
		{"default", `{"allowed_by":"rule"}`, "rule"},
		{"acceptEdits", `{"allowed_by":"rule"}`, "rule"},
		{"bypassPermissions", `{"allowed_by":"rule"}`, "mode"},
		{"default", `{"allowed_by":"read_only"}`, "mode"},
	} {
		if got := ccReadReason(tc.mode, json.RawMessage(tc.data)); got != tc.want {
			t.Errorf("%s %s: %s, want %s", tc.mode, tc.data, got, tc.want)
		}
	}
}
