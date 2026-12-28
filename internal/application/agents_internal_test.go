package application

import (
	"encoding/json"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

func TestNarrowModeNeverWidens(t *testing.T) {
	accepted := []string{"default", "acceptEdits", "plan", "dontAsk", "bypassPermissions"}
	cases := []struct {
		parent, def, want string
		note              bool
	}{
		{"", "", "default", false},
		{"default", "plan", "plan", false},
		{"acceptEdits", "plan", "plan", false},
		{"acceptEdits", "default", "default", false},
		{"default", "dontAsk", "dontAsk", false},
		{"bypassPermissions", "acceptEdits", "acceptEdits", false},
		{"plan", "default", "plan", true},                 // widening refused
		{"plan", "dontAsk", "plan", true},                 // plan stays narrowest
		{"default", "bypassPermissions", "default", true}, // widening refused
		{"dontAsk", "acceptEdits", "dontAsk", true},       // widening refused
		{"default", "unknown", "default", true},           // unsupported mode
		{"bypassPermissions", "bypassPermissions", "bypassPermissions", false},
	}
	for _, c := range cases {
		got, note := narrowMode(c.parent, c.def, accepted)
		if got != c.want || (note != "") != c.note {
			t.Errorf("narrowMode(%q, %q) = %q, %q; want %q, note=%v", c.parent, c.def, got, note, c.want, c.note)
		}
	}
}

// Claude Code 2.1.351 (parity teams.tui): a teammate's message is
// titled from on one line.
func TestTeammateMessageTitleOneLine(t *testing.T) {
	in := "Another Claude session sent a message:\n<teammate-message teammate_id=\"mate\">\n{\"type\":\"idle_notification\"}\n</teammate-message>\n\nThis came from another Claude session."
	want := "Another Claude session sent a message: <teammate-message teammate_id=\"mate\"> {\"type\":\"idle_notification\"} </teammate-message> This came from another Claude session."
	if got := titleOneLine(in); got != want {
		t.Fatalf("got %q", got)
	}
}

// Claude Code 2.1.358 (live, tests/parity/told/auto-agent-files): a
// subagent whose tools hold "*" gets every tool, and `Bash(echo *)`
// grants Bash.
func TestAgentToolNames(t *testing.T) {
	for raw, want := range map[string]string{
		"Read,Bash(echo *),NoSuchTool":   "Read Bash NoSuchTool",
		"Read,Agent,Agent(a, b),Write":   "Read Agent Write",
		"":                               "",
		"Read, Read":                     "Read",
		"Agent(worker, researcher),Bash": "Agent Bash",
	} {
		names, all := agentToolNames(raw)
		if all || strings.Join(names, " ") != want {
			t.Errorf("%q: %v all=%v, want %q", raw, names, all, want)
		}
	}
	if names, all := agentToolNames("*"); !all || names != nil {
		t.Errorf("star: %v %v", names, all)
	}
	if _, all := agentToolNames("Read,*"); !all {
		t.Error("a list holding * grants every tool")
	}
}

// A tool a subagent's definition leaves out (2.1.358, live).
func TestAgentLeavesOut(t *testing.T) {
	dis := map[string]string{ConfigAgentDisallowedTools: "Bash,Write"}
	only := map[string]string{ConfigAgentTools: "Read,Bash(echo *)"}
	star := map[string]string{ConfigAgentTools: "*"}
	for _, c := range []struct {
		cfg  map[string]string
		name string
		want bool
	}{{dis, "Bash", true}, {dis, "Read", false}, {only, "Bash", false}, {only, "Write", true}, {star, "Write", false}, {nil, "Bash", false}} {
		if got := agentLeavesOut(c.cfg, c.name); got != c.want {
			t.Errorf("%v %s: %v", c.cfg, c.name, got)
		}
	}
}

// --tools or --allowedTools naming a task list tool offers them
// (Claude Code 2.1.358, live, tests/parity/told/auto-tasklist).
func TestLaunchNamesTodoTool(t *testing.T) {
	for _, c := range []struct {
		cfg  map[string]string
		want bool
	}{
		{map[string]string{ConfigCLIPermissionRules: `{"allow":["Bash","TaskCreate"]}`}, true},
		{map[string]string{ConfigCLIPermissionRules: `{"allow":["Bash(ls *)"],"deny":["TaskCreate"]}`}, false},
		{map[string]string{ConfigTools: "Bash,TodoWrite"}, true},
		{map[string]string{ConfigTools: "default"}, false},
		{nil, false},
	} {
		if got := launchNamesTodoTool(c.cfg); got != c.want {
			t.Errorf("%v: %v", c.cfg, got)
		}
	}
}

// agent({schema}) with a root that is no object is refused before the
// subagent starts (Claude Code 2.1.358, live).
func TestWorkflowSchemaProblem(t *testing.T) {
	if why := workflowSchemaProblem([]byte(`{"type":"object","properties":{"n":{"type":"number"}}}`)); why != "" {
		t.Errorf("object root: %s", why)
	}
	for _, s := range []string{`{"type":"string"}`, `{"type":"array","items":{}}`, `{}`, `{"type":["object","null"]}`} {
		why := workflowSchemaProblem([]byte(s))
		if !strings.HasPrefix(why, "agent({schema}) received an unusable JSON Schema — the API only accepts an object-rooted tool input schema") ||
			!strings.HasSuffix(why, "The subagent was not started — fix the schema and call agent() again.") {
			t.Errorf("%s: %q", s, why)
		}
	}
}

// The paths of schema errors (Claude Code 2.1.358, live).
func TestSchemaErrorPaths(t *testing.T) {
	schema := map[string]any{"type": "object", "required": []any{"n", "s"}, "properties": map[string]any{
		"n": map[string]any{"type": "number"}, "s": map[string]any{"type": "string"},
		"l": map[string]any{"type": "array", "items": map[string]any{"type": "number"}}}}
	errs := validateSchema(schema, map[string]any{"n": "x", "l": []any{1.0, "two"}}, "root")
	got := strings.Join(errs, ", ")
	for _, want := range []string{"root: must have required property 's'", "/n: must be number", "/l/1: must be number"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is not in %q", want, got)
		}
	}
}

// Whether the directory is a repository is said once per directory
// (Claude Code 2.1.358, live).
func TestAnnouncedRepo(t *testing.T) {
	said := primaryDirLine + "/w\n - Is a git repository: false\n - Platform: linux"
	if announcedRepo(said, "/w", true) {
		t.Error("a repository made during the session is announced")
	}
	if !announcedRepo(said, "/other", true) || !announcedRepo("", "/w", true) {
		t.Error("another directory, or the first announcement, must say what is there")
	}
	if !announcedRepo(primaryDirLine+"/w\n - Is a git repository: true\n", "/w", false) {
		t.Error("a repository that was announced stays one")
	}
}

// A long Agent result is saved and a long notice cut, at Claude Code
// 2.1.358's sizes (live, captures/cc-2.1.358/automation).
func TestLongAgentResultIsSaved(t *testing.T) {
	dir := t.TempDir()
	short := tools.Result{Output: strings.Repeat("x", agentResultMax)}
	if got := savedAgentResult(dir, "toolu_1", short); got.Output != short.Output {
		t.Fatal("a result of 50,000 characters must come whole")
	}
	long := tools.Result{Output: "[Subagent hand-back] b\n" + strings.Repeat("Long line of the report 0123456789.\n", 1400)}
	got := savedAgentResult(dir, "toolu_2", long)
	raw, err := os.ReadFile(filepath.Join(dir, "toolu_2.json"))
	if err != nil {
		t.Fatal(err)
	}
	var blocks []struct{ Type, Text string }
	if err := json.Unmarshal(raw, &blocks); err != nil || len(blocks) != 1 || blocks[0].Type != "text" || blocks[0].Text != long.Output {
		t.Fatalf("the file does not hold the result: %v", err)
	}
	if !strings.HasPrefix(string(raw), "[\n  {\n    \"type\": \"text\",\n    \"text\": \"[Subagent hand-back] b\\n") || !strings.HasSuffix(string(raw), "\"\n  }\n]") {
		t.Fatalf("the file's form: %q … %q", raw[:60], raw[len(raw)-12:])
	}
	head := "<persisted-output>\nOutput too large (" + formatFileSize(int64(len(raw))) + "). Full output saved to: " + filepath.Join(dir, "toolu_2.json") + "\n\nPreview (first 2KB):\n[\n"
	if !strings.HasPrefix(got.Output, head) || !strings.HasSuffix(got.Output, "\n...\n</persisted-output>") {
		t.Fatalf("the result:\n%.300s\n…\n%s", got.Output, got.Output[len(got.Output)-60:])
	}
	if failed := savedAgentResult(dir, "toolu_3", tools.Result{Output: long.Output, IsError: true}); failed.Output != long.Output {
		t.Fatal("an error is not saved")
	}
}

func TestLongNoticeIsCut(t *testing.T) {
	if s := strings.Repeat("a", noticeMax); cutLongNotice(s) != s {
		t.Fatal("a notice of 100,000 characters must come whole")
	}
	s := strings.Repeat("a", 60000) + strings.Repeat("b", 60000)
	want := strings.Repeat("a", 50000) + "\n\n... [20000 characters truncated] ...\n\n" + strings.Repeat("b", 50000)
	if got := cutLongNotice(s); got != want {
		t.Fatalf("cut to %d characters: %.80q", len(got), got[49990:])
	}
}

func TestReportAsWritten(t *testing.T) {
	for in, want := range map[string]string{"done\n": "done\n", " done ": "done", " \n": "", "a\nb\n\n": "a\nb\n"} {
		if got := reportAsWritten(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// A tool list that is not empty and not "*" always limits the subagent:
// one from which no name can be read, one with unbalanced parentheses
// and one of unknown tools give no tool they do not name, never every
// tool.
func TestAgentToolListNeverFailsOpen(t *testing.T) {
	for _, c := range []struct {
		raw     string
		names   string
		limited bool
	}{
		{"(x)", "", true},
		{"(a, b)", "", true},
		{" , ", "", true},
		{")", ")", true},
		{"Read(a,Bash,Write", "Read", true}, // never closed: the rest is inside
		{"Read),Edit", "Read) Edit", true},  // a stray ")" opens nothing
		{"NoSuchTool,AlsoNot", "NoSuchTool AlsoNot", true},
		{"Read", "Read", true},
		{"", "", false},
		{"  ", "", false},
		{"*", "", false},
	} {
		names, limited := agentToolLimit(c.raw)
		if limited != c.limited || strings.Join(names, " ") != c.names {
			t.Errorf("%q: %q limited=%v, want %q limited=%v", c.raw, names, limited, c.names, c.limited)
		}
		cfg := map[string]string{ConfigAgentTools: c.raw}
		for _, tool := range []string{"Bash", "Write", "Agent"} {
			if got := agentLeavesOut(cfg, tool); got != c.limited {
				t.Errorf("%q: agentLeavesOut(%s) = %v, want %v", c.raw, tool, got, c.limited)
			}
		}
		if limited {
			set := agentAllowSet(names)
			if set == nil || set["Bash"] || set["Write"] || set["Agent"] {
				t.Errorf("%q: allow set %v must be a set without Bash, Write and Agent", c.raw, set)
			}
		}
	}
}

// Where a fork runs (Claude Code 2.1.358, live: auto-fork).
func TestForkInForeground(t *testing.T) {
	yes, no := true, false
	for _, c := range []struct {
		headless, asked bool
		call            *bool
		want            bool
	}{
		{true, false, &no, true},   // a print run, run_in_background: false
		{true, false, &yes, false}, // a print run, run_in_background: true
		{true, false, nil, false},  // a print run, nothing said
		{true, true, &no, false},   // CLAUDE_CODE_FORK_SUBAGENT=1
		{false, false, &no, false}, // an interactive session
	} {
		if got := forkInForeground(c.headless, c.asked, c.call); got != c.want {
			t.Errorf("forkInForeground(%v, %v, %v) = %v", c.headless, c.asked, c.call, got)
		}
	}
}

// A subagent cut at the output limit until its continuations were spent
// failed, for its caller (Claude Code 2.1.358, live: auto-agent-ends).
func TestOutputLimitFailure(t *testing.T) {
	cut := &turn.Turn{Status: turn.Completed, Result: "API Error: Claude's response exceeded the 128000 output token maximum. To configure this behavior, set the CLAUDE_CODE_MAX_OUTPUT_TOKENS environment variable."}
	want := "Agent terminated early due to an API error: API Error: Claude's response exceeded the 128000 output token maximum. To configure this behavior, set the CLAUDE_CODE_MAX_OUTPUT_TOKENS environment variable. (error type max_output_tokens)"
	if got := outputLimitFailure(cut); got != want {
		t.Fatalf("got %q", got)
	}
	for _, tr := range []*turn.Turn{
		{Status: turn.Completed, Result: "All done."},
		{Status: turn.Failed, Result: cut.Result},
		{Status: turn.Completed, Result: "The API Error: Claude's response exceeded the 5 output token maximum. is what I saw."},
	} {
		if got := outputLimitFailure(tr); got != "" {
			t.Errorf("%+v: %q", tr, got)
		}
	}
}
