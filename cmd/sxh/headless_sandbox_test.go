package main

import (
	"context"
	"encoding/json"
	"fmt"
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
		// The seventh round of the requests area (parity run oddguard).
		// The ninth round (parity scenario oddrefuse): nobody is asked.
		{noSurfaceLead + " — nobody can answer a permission prompt here — so it was denied automatically. …", "asyncAgent", "no approval surface in this session; permission request denied automatically"},
		{noSurfaceLead + ": the setting permissions.denyInsteadOfPrompting is on, so calls that would ask are denied instead. …", "asyncAgent", "no approval surface in this session; permission request denied automatically"},
		{"Permission to use Write has been denied. " + childDeniedAdvice, "asyncAgent", "Permission prompts are not available in this context"},
		{"/w/l/x resolves through a symlink to /o/x, which is outside the allowed working directories", "safetyCheck", "/w/l/x resolves through a symlink to /o/x, which is outside the allowed working directories"},
		{"Parse error", "other", "Parse error"},
		{"A nested command in this command can't be checked before it runs", "other", "A nested command in this command can't be checked before it runs"},
		{"find with '-delete' can run commands or change or delete files, so a general rule for find doesn't cover it", "other", "find with '-delete' can run commands or change or delete files, so a general rule for find doesn't cover it"},
		{"rm target contains command-substitution or untracked-variable output — the path is runtime-determined and cannot be validated", "other", "The files rm may change or delete aren't known until it runs"},
		{"Dangerous rm operation detected: the target is the output of a command substitution (`$(...)` or backticks) and cannot be checked before the command runs. This requires explicit approval and cannot be auto-allowed by permission rules.\n\nRun the substitution on its own first, then remove the literal paths it prints.", "safetyCheck", "Dangerous rm operation on statically-unresolvable target: command substitution output"},
		{"sxh can't be sure it read this command the way the shell will, so it can't rule out a dangerous removal. This requires explicit approval. A command that deletes nothing can be sent again in plain syntax that bash and zsh both read, and that is not a workaround. A command that deletes anything, by rm or any other means, needs the user: do not send that part again.", "safetyCheck", "sxh can't be sure it read this command the way the shell will, so it can't rule out a dangerous removal. Read the command, and don't go ahead if you can't tell what it does."},
		{"Dangerous rm operation detected: '/w'\n\nThis command would remove a workspace directory (the working directory, an additional working directory, or one of their parent directories). This requires explicit approval and cannot be auto-allowed by permission rules.", "safetyCheck", "Dangerous rm operation on working directory or its ancestor: /w"},
		{"Dangerous rmdir operation detected: '/usr'\n\nThis command would remove a critical system directory. This requires explicit approval and cannot be auto-allowed by permission rules.", "safetyCheck", "Dangerous rmdir operation on critical path: /usr"},
		{"Dangerous rm operation detected: '/w/*'\n\nThis command's removal target cannot be statically resolved to a directory. This requires explicit approval and cannot be auto-allowed by permission rules.", "safetyCheck", "Dangerous rm operation on statically-unresolvable target: /w/*"},
		{"Dangerous rm operation detected: '..'\n\nsxh can't follow the directory changes in this command, so it can't tell what that target would remove. This requires explicit approval and cannot be auto-allowed by permission rules.", "safetyCheck", "Dangerous rm operation on '..': sxh can't follow the directory changes in this command, so it can't tell what that would remove"},
		{"This command could not be checked for dangerous rm operations: the shell may read it differently than it was parsed. This requires explicit approval.", "safetyCheck", "Dangerous rm operation not ruled out — the shell may read this command differently than it was parsed"},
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

// OWN-122: the "parts" of a Grep or Glob result in tool_result_meta, as
// Claude Code 2.1.358 writes them (live, parity run oddsearch: all 71
// search results of that run were compared).
func TestSearchResultParts(t *testing.T) {
	kinds := func(parts []any) string {
		var b strings.Builder
		for _, p := range parts {
			m := p.(map[string]any)
			fmt.Fprintf(&b, "%s:%v ", m["kind"], m["length"])
		}
		return strings.TrimSpace(b.String())
	}
	for _, c := range []struct{ tool, out, want string }{
		{"Grep", "Found 8 files\nsub/deep/z.txt\na.go", "wording:13 wording:1 files:19"},
		{"Grep", "a.go:3:func Alpha() {}", "hits:22"},
		{"Grep", "a.go:1\nb.md:1\n\nFound 2 total occurrences across 2 files.", "counts:13 wording:2 wording:6 total_matches:1 wording:7 wording:11 wording:8 total_files:1 wording:1 wording:5 wording:1"},
		{"Grep", "No matches found", "empty:16"},
		{"Grep", "No files found", "empty:14"},
		{"Grep", "b.md:2:alpha beta\n\n[Showing results with pagination = limit: 2, offset: 2]", "hits:17 wording:36 wording:8 limit:1 wording:11 wording:1"},
		{"Grep", "a.go:4:// alpha\n\n[Showing results with pagination = limit: 2]", "hits:15 wording:36 wording:8 limit:1 wording:1"},
		{"Grep", "No entries at this offset. [Showing results with pagination = offset: 100]", "past_end:25 wording:36 wording:12 wording:1"},
		{"Glob", "crlf.txt\nsp ace.txt", "files:19"},
		{"Glob", "No files found", "empty:14"},
		{"Grep", "Search failed — ripgrep rejected the pattern", ""},
	} {
		if got := kinds(ccSearchParts(c.tool, c.out)); got != c.want {
			t.Errorf("%s %q:\n got %s\nwant %s", c.tool, c.out, got, c.want)
		}
	}
}

// OWN-122: the tool_use_result of a Grep or Glob call, as Claude Code
// 2.1.358 writes it (live, parity run oddsearch).
func TestSearchToolUseResult(t *testing.T) {
	for _, c := range []struct{ tool, in, out, data, want string }{
		{"Grep", `{"pattern":"alpha"}`, "Found 2 files\nb.md\na.go", `{"mode":"files_with_matches","num_files":2,"total_files":2,"count":2}`,
			`{"filenames":["b.md","a.go"],"mode":"files_with_matches","numFiles":2,"totalFiles":2}`},
		{"Grep", `{"pattern":"alpha","offset":100}`, "No entries at this offset. [Showing results with pagination = offset: 100]", `{"mode":"files_with_matches","num_files":0,"total_files":8,"count":0}`,
			`{"appliedOffset":100,"filenames":[],"mode":"files_with_matches","numFiles":0,"totalFiles":8}`},
		{"Grep", `{"pattern":"x"}`, "No files found", `{"mode":"files_with_matches","num_files":0,"total_files":0,"count":0}`,
			`{"filenames":[],"mode":"files_with_matches","numFiles":0,"totalFiles":0}`},
		{"Grep", `{"pattern":"alpha","output_mode":"content","head_limit":2,"offset":2}`, "b.md:2:alpha beta\nignored.txt:1:alpha ignored\n\n[Showing results with pagination = limit: 2, offset: 2]",
			`{"mode":"content","num_lines":2,"total_lines":8,"count":2}`,
			`{"appliedLimit":2,"appliedOffset":2,"content":"b.md:2:alpha beta\nignored.txt:1:alpha ignored","filenames":[],"mode":"content","numFiles":0,"numLines":2,"totalLines":8}`},
		{"Grep", `{"pattern":"x","output_mode":"content"}`, "No matches found", `{"mode":"content","num_lines":0,"total_lines":0,"count":0}`,
			`{"content":"","filenames":[],"mode":"content","numFiles":0,"numLines":0,"totalLines":0}`},
		{"Grep", `{"pattern":"alpha","output_mode":"count"}`, "a.go:1\nb.md:1\n\nFound 2 total occurrences across 2 files.", `{"mode":"count","num_matches":2,"num_files":2,"count":2}`,
			`{"content":"a.go:1\nb.md:1","filenames":[],"mode":"count","numFiles":2,"numMatches":2}`},
		{"Glob", `{"pattern":"*.txt"}`, "a.txt\nb.txt", `{"count":2,"total":2,"truncated":false,"duration_ms":7}`,
			`{"countIsComplete":true,"durationMs":7,"filenames":["a.txt","b.txt"],"numFiles":2,"totalMatches":2,"truncated":false}`},
		{"Glob", `{"pattern":"*.x"}`, "No files found", `{"count":0,"total":0,"truncated":false,"duration_ms":1}`,
			`{"countIsComplete":true,"durationMs":1,"filenames":[],"numFiles":0,"totalMatches":0,"truncated":false}`},
		{"Grep", `{"pattern":"("}`, "Search failed", `{}`, `null`},
	} {
		got, _ := json.Marshal(ccSearchResult(c.tool, json.RawMessage(c.in), c.out, json.RawMessage(`{"search":`+c.data+`}`)))
		want := strings.ReplaceAll(c.want, "\n", `\n`)
		if string(got) != want {
			t.Errorf("%s %s:\n got %s\nwant %s", c.tool, c.in, got, want)
		}
	}
}

// The advice of a refusal nobody was asked about, as tool_result_meta's
// denial_words gives it (Claude Code 2.1.358, live, parity scenario
// oddrefuse); none for the refusal of dontAsk mode or a plain reason.
func TestNoSurfaceAdvice(t *testing.T) {
	for msg, want := range map[string]string{
		noSurfaceLead + ": the setting permissions.denyInsteadOfPrompting is on, …":                             noSurfaceLead,
		noSurfaceLead + " — nobody can answer a permission prompt here — …":                                     noSurfaceLead,
		"Permission to use Bash has been denied. " + childDeniedAdvice:                                          childDeniedAdvice,
		"Permission to use Bash has been denied because sxh is running in don't ask mode. " + childDeniedAdvice: "",
		"sxh requested permissions to write to /w/new.txt, but you haven't granted it yet.":                     "",
	} {
		if got := noSurfaceAdvice(msg); got != want {
			t.Errorf("%q: advice %q, want %q", msg, got, want)
		}
	}
}
