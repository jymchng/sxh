package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/pkg/client"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// LAUNCH-19: a first word one letter away from a subcommand is refused
// as Claude Code 2.1.339 refuses it (`claude updat`, captured); a word
// further away, a phrase and anything under -p stay prompts.
func TestMistypedSubcommand(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	_, err := parseFlags([]string{"mcpp"}, io.Discard)
	want := "✘ unknown command \"mcpp\"\n  └ Did you mean sxh mcp?\n\nRun sxh --help to list commands, or sxh -p \"mcpp\" to send as a prompt."
	if err == nil || err.Error() != want {
		t.Fatalf("mcpp: %v", err)
	}
	if _, err := parseFlags([]string{"Agent", "now"}, io.Discard); err == nil || !strings.Contains(err.Error(), "Did you mean sxh agents?") {
		t.Fatalf("Agent now: %v", err)
	}
	// D345-35: login and logout name auth login and auth logout, at a
	// terminal (elsewhere removedWord answers them).
	if _, err := parseFlags([]string{"login"}, io.Discard); err != nil {
		t.Errorf("login, not at a terminal: %v", err)
	}
	oldTTY := stdoutIsTerminal
	stdoutIsTerminal = func() bool { return true }
	defer func() { stdoutIsTerminal = oldTTY }()
	for _, w := range []string{"login", "logout"} {
		want := "✘ unknown command \"" + w + "\"\n  └ Did you mean sxh auth " + w + "?\n\nRun sxh --help to list commands, or sxh -p \"" + w + "\" to send as a prompt."
		for _, args := range [][]string{{w}, {w, "now"}} {
			if _, err := parseFlags(args, io.Discard); err == nil || err.Error() != want {
				t.Errorf("%q: %v", args, err)
			}
		}
		if _, err := parseFlags([]string{"-p", w}, io.Discard); err != nil {
			t.Errorf("-p %s: %v", w, err)
		}
	}
	t.Setenv("TERM", "linux")
	if _, err := parseFlags([]string{"login"}, io.Discard); err == nil || !strings.HasPrefix(err.Error(), "× unknown command") {
		t.Errorf("TERM=linux: %v", err)
	}
	for _, args := range [][]string{{"status"}, {"hello"}, {"mcpp servers please"}, {"-p", "mcpp"}, {"fix the mc"}} {
		if _, err := parseFlags(args, io.Discard); err != nil {
			t.Errorf("%q: %v", args, err)
		}
	}
}

// LAUNCH-19: a --settings file over 2 MiB is refused with Claude Code's
// text (captured).
func TestSettingsFileSizeLimit(t *testing.T) {
	file := filepath.Join(t.TempDir(), "big.json")
	if err := os.WriteFile(file, []byte(`{"env":{"X":"`+strings.Repeat("a", maxSettingsFile)+`"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveSettings(file); err == nil || err.Error() != "Error: Settings file exceeds the 2MiB limit: "+file {
		t.Fatalf("err %v", err)
	}
}

// HEAD-13: print mode names a model the provider's list does not hold
// on stderr (Claude Code 2.1.339 prints its own line there).
func TestUnknownModelLine(t *testing.T) {
	ml := client.ModelList{
		Models:  []client.Model{{Provider: "gateway", Model: "gpt-6-luna", Aliases: []string{"luna"}}},
		Session: &client.SessionModel{Provider: "gateway", Model: "gpt-9-nova"},
	}
	if got := unknownModelLine(ml); got != `sxh doesn't recognize the model "gpt-9-nova", so its context window is unknown. /model in an interactive session lists the models.` {
		t.Fatalf("line %q", got)
	}
	// The daemon says which window it assumes: Claude Code's line.
	ml.Session.AssumedContextWindow = 1000000
	if got := unknownModelLine(ml); got != `sxh doesn't recognize the model "gpt-9-nova", so it assumes a context window of 1m tokens. Update sxh, or see `+modelWindowDocs+` to set the window.` {
		t.Fatalf("assumed window: %q", got)
	}
	ml.Session.AssumedContextWindow = 200000
	if got := unknownModelLine(ml); !strings.Contains(got, "a context window of 200k tokens.") {
		t.Fatalf("assumed window: %q", got)
	}
	for _, m := range []string{"gpt-6-luna", "luna", ""} {
		ml.Session.Model = m
		if got := unknownModelLine(ml); got != "" {
			t.Errorf("%q: %q", m, got)
		}
	}
	ml.Session = &client.SessionModel{Provider: "other", Model: "x"}
	if got := unknownModelLine(ml); got != "" {
		t.Errorf("a provider without a list: %q", got)
	}
	// Owner's report (2026-12-09): an Anthropic provider without a
	// configured or discovered list holds only its default model, so it
	// cannot call claude-haiku-4-5 unknown.
	ml = client.ModelList{
		Models:    []client.Model{{Provider: "anthropic", Model: "claude-opus-5-5"}},
		Providers: []client.ModelProvider{{Name: "anthropic", Authoritative: false}},
		Session:   &client.SessionModel{Provider: "anthropic", Model: "claude-haiku-4-5"},
	}
	if got := unknownModelLine(ml); got != "" {
		t.Errorf("incomplete list: %q", got)
	}
	// OWN-122: such a provider is asked Claude Code's own list of
	// Claude model ids (2.1.358, live: --model claude-opus-5-7, gpt-4,
	// my-opus-proxy and claude-2.1 are answered, with the window
	// assumed; claude-3-haiku-20240307 and the aliases are not).
	// (Behind a base URL of its own, as in the live runs: at Anthropic's
	// own API a near miss is answered "Did you mean".)
	ml.Providers[0].Type, ml.Providers[0].BaseURL = "anthropic", "http://gateway.test"
	ml.Session.AssumedContextWindow = 1000000
	for _, m := range []string{"claude-opus-5-7", "gpt-4", "my-opus-proxy", "claude-2.1", "x-opus[1m]"} {
		ml.Session.Model = m
		if got := unknownModelLine(ml); got != `sxh doesn't recognize the model "`+m+`", so it assumes a context window of 1m tokens. Update sxh, or see `+modelWindowDocs+` to set the window.` {
			t.Errorf("%s on an Anthropic provider without a list: %q", m, got)
		}
	}
	for _, m := range []string{"claude-haiku-4-5", "claude-3-haiku-20240307", "claude-opus-5-6-20261001", "CLAUDE-3-5-SONNET-20241022", "claude-opus-4"} {
		ml.Session.Model = m
		if got := unknownModelLine(ml); got != "" {
			t.Errorf("%s: %q", m, got)
		}
	}
	// A provider of another kind serves models of its own: whatever
	// the name, no line without a list that could tell.
	ml.Providers[0].Type = "openai"
	for _, m := range []string{"gpt-4", "gpt-6-luna", "llama-70b", "claude-opus-5-7"} {
		ml.Session.Model = m
		if got := unknownModelLine(ml); got != "" {
			t.Errorf("%s on an OpenAI-compatible provider without a list: %q", m, got)
		}
		if got := modelNotice(ml, time.Now()); got != "" {
			t.Errorf("%s: notice %q", m, got)
		}
	}
	ml.Providers[0].Type, ml.Providers[0].BaseURL = "anthropic", ""
	ml.Session.Model, ml.Session.AssumedContextWindow = "claude-haiku-4-5", 0
	ml.Providers[0].Authoritative = true
	if got := unknownModelLine(ml); got == "" {
		t.Error("complete list: no line")
	}
	ml.Models = append(ml.Models, client.Model{Provider: "anthropic", Model: "claude-haiku-4-5-20251001"})
	if got := unknownModelLine(ml); got != "" {
		t.Errorf("dated id listed: %q", got)
	}
	// Claude Code 2.1.337 h(): at Anthropic's API a near miss is
	// answered with the model it may mean.
	ml.Models = []client.Model{{Provider: "anthropic", Model: "claude-opus-5-5", Aliases: []string{"opus"}}}
	ml.Providers[0].Type = "anthropic"
	for name, want := range map[string]string{
		"claude-opus-5-6": `sxh doesn't recognize the model "claude-opus-5-6". Did you mean "claude-opus-5-5"?`,
		"opus-5-5":        `sxh doesn't recognize the model "opus-5-5". Did you mean "claude-opus-5-5"?`,
		"opsu":            `sxh doesn't recognize the model "opsu". Did you mean "opus"?`,
	} {
		ml.Session.Model = name
		if got := unknownModelLine(ml); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
	for _, name := range []string{"opus5", "xpus", "gpt-9-nova"} {
		ml.Session.Model = name
		if got := unknownModelLine(ml); strings.Contains(got, "Did you mean") {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := unrecognizedModelSignal("gpt-9-nova"); got != `[sxh:unrecognized_model] {"model":"gpt-9-nova","query_source":"sdk"}` {
		t.Errorf("signal %q", got)
	}
	// A gateway gets no suggestion.
	ml.Providers[0].BaseURL = "http://localhost:4000"
	ml.Session.Model = "claude-opus-5-6"
	if got := unknownModelLine(ml); strings.Contains(got, "Did you mean") {
		t.Errorf("gateway: %q", got)
	}
}

// LAUNCH-19: the flags Claude Code reads from argv outside its option
// table are accepted or answered as there (2.1.339, captured).
func TestArgvScannedFlags(t *testing.T) {
	for _, args := range [][]string{
		{"-p", "hi", "--teammate-mode", "auto"}, {"-p", "hi", "--task-budget", "5"}, {"-p", "hi", "--messaging-socket-path", "/x/y"},
	} {
		if _, err := parseFlags(args, io.Discard); err != nil {
			t.Errorf("%q: %v", args, err)
		}
	}
	for want, args := range map[string][]string{
		"error: option '--teammate-mode <mode>' argument 'x' is invalid. Allowed choices are auto, tmux, iterm2, in-process.":                  {"--teammate-mode", "x"},
		"error: option '--task-budget <tokens>' argument 'x' is invalid. --task-budget must be a positive integer":                             {"--task-budget", "x"},
		"Error: --tree-ready-file requires a --project-config-root outside the working directory":                                              {"--tree-ready-file", "/x"},
		"'sxh agents' requires an interactive terminal (output is piped or redirected) — use 'sxh agents --json' for a machine-readable list.": {"-p", "hi", "--agents-view-if-allowed"},
		"error: unknown option '--hard-fail'": {"--hard-fail"},
	} {
		if _, err := parseFlags(args, io.Discard); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%q: %v\nwant %s", args, err, want)
		}
	}
	if _, err := parseFlags([]string{"--handle-uri", "x"}, io.Discard); err == nil || !strings.HasPrefix(err.Error(), "Deep link error: ") {
		t.Errorf("--handle-uri: %v", err)
	}
	if o, err := parseFlags([]string{"--agents-view-if-allowed"}, io.Discard); err != nil || !o.hubIfAllowed {
		t.Errorf("--agents-view-if-allowed: %+v %v", o, err)
	}
}

// LAUNCH-19: --resume takes a transcript file and --fallback-model at
// most three models, as Claude Code.
func TestResumeTranscriptAndFallbackCap(t *testing.T) {
	if got := resumeIDOfTranscript("/home/u/.sxh/projects/-src/ses_abc.jsonl"); got != "ses_abc" {
		t.Fatalf("id %q", got)
	}
	if got := resumeIDOfTranscript("my session"); got != "my session" {
		t.Fatalf("title %q", got)
	}
	o, err := parseFlags([]string{"-p", "hi", "--fallback-model", "a, b,c,d"}, io.Discard)
	if err != nil || strings.Join(o.fallbackModels, ",") != "a,b,c" {
		t.Fatalf("fallback %+v %v", o, err)
	}
}

// OWN-122: the retirement and remap lines of a text -p run (Claude
// Code 2.1.358, live; captures/cc-2.1.358/model-notices), on a provider
// that speaks the Anthropic API only.
func TestModelNotice(t *testing.T) {
	now := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	ml := client.ModelList{
		Providers: []client.ModelProvider{{Name: "anthropic", Type: "anthropic"}, {Name: "gw", Type: "openai"}},
		Session:   &client.SessionModel{Provider: "anthropic", Model: "claude-3-5-haiku-20241022"},
	}
	if got := modelNotice(ml, now); got != "⚠ Claude 3.5 Haiku was retired on February 19, 2026. Consider switching to a newer model." {
		t.Errorf("retired: %q", got)
	}
	ml.Session.Model = "claude-opus-4-5"
	if got := modelNotice(ml, now); got != "⚠ Claude Opus 4.5 will be retired on January 22, 2027. Consider switching to a newer model." {
		t.Errorf("soon: %q", got)
	}
	ml.Session.Model, ml.Session.Configured = "claude-opus-5-6", "claude-opus-4-1"
	if got := modelNotice(ml, now); got != "⚠ claude-opus-4-1 is automatically remapped to Opus 5.6 (the latest Opus). Set CLAUDE_CODE_DISABLE_LEGACY_MODEL_REMAP=1 to keep the requested model." {
		t.Errorf("remapped: %q", got)
	}
	ml.Session.Model, ml.Session.Configured = "claude-opus-4-1", ""
	if got := modelNotice(ml, now); got != "" {
		t.Errorf("kept: %q", got)
	}
	for _, m := range []string{"claude-opus-5-6", "claude-3-haiku-20240307", "gpt-4"} {
		ml.Session.Model = m
		if got := modelNotice(ml, now); got != "" {
			t.Errorf("%s: %q", m, got)
		}
	}
	ml.Session.Provider, ml.Session.Model = "gw", "claude-3-5-haiku-20241022"
	if got := modelNotice(ml, now); got != "" {
		t.Errorf("another kind of provider: %q", got)
	}
}

// OWN-122: the output names a tool call as the model made it.
func TestToolUseAsCalled(t *testing.T) {
	b := toolUseAsCalled("t1", "TaskStop", json.RawMessage(`{"task_id":"x"}`), "KillShell", json.RawMessage(`{"shell_id":"x"}`))
	if b["name"] != "KillShell" || string(b["input"].(json.RawMessage)) != `{"shell_id":"x"}` {
		t.Errorf("as called: %v", b)
	}
	b = toolUseAsCalled("t1", "TaskStop", json.RawMessage(`{"task_id":"x"}`), "", nil)
	if b["name"] != "TaskStop" || string(b["input"].(json.RawMessage)) != `{"task_id":"x"}` {
		t.Errorf("by its name: %v", b)
	}
}

// OWN-122: the settings entries sxh-daemon skipped are told as Claude
// Code 2.1.358 tells them under -p with text output (live: user,
// project and local files, --settings). With json and stream-json
// output, where Claude Code is silent, sxh still names the skipped deny
// and ask rules: guards the user asked for and does not have.
func TestSkippedSettingsEntries(t *testing.T) {
	entries := []skippedEntry{
		{File: "/h/.sxh/settings.json", Path: "permissions.allow", Message: `Invalid permission rule "glob" was skipped: Tool names must start with uppercase. Use "Glob"`, Severity: "warning"},
		{File: "/h/.sxh/settings.json", Path: "permissions.deny", Message: `Invalid permission rule "Bash(" was skipped: Malformed Tool(content) rule.`, Severity: "warning"},
		{File: "/w/.sxh/settings.json", Path: "cleanupPeriodDays", Message: "Expected number, but received string", Severity: "fatal"},
		{File: flagSettingsFile, Path: "permissions.ask", Message: `Invalid permission rule "read" was skipped: Tool names must start with uppercase. Use "Read"`, Severity: "warning"},
		{File: flagSettingsFile, Path: "permissions.deny", Message: `Invalid permission rule "x" was skipped: Tool names must start with uppercase.`, Severity: "warning"},
	}
	var w bytes.Buffer
	writeSkippedEntries(&w, entries, false, `{"permissions":{"ask":["read"]}}`)
	want := "These settings entries were skipped; the rest of each source is in effect:\n" +
		"  /h/.sxh/settings.json (permissions.allow): Invalid permission rule \"glob\" was skipped: Tool names must start with uppercase. Use \"Glob\"\n" +
		"  /h/.sxh/settings.json (permissions.deny): Invalid permission rule \"Bash(\" was skipped: Malformed Tool(content) rule.\n" +
		"  --settings (inline JSON) (permissions.deny): Invalid permission rule \"x\" was skipped: Tool names must start with uppercase.\n" +
		"  --settings (inline JSON) (permissions.ask): Invalid permission rule \"read\" was skipped: Tool names must start with uppercase. Use \"Read\"\n" +
		"Fix each problem listed, then start sxh again. For settings sent with applyFlagSettings, shown as SDK inline settings, send them again instead.\n"
	if w.String() != want {
		t.Errorf("text output:\n%s\nwant:\n%s", w.String(), want)
	}
	// json and stream-json output: the deny and ask rules alone.
	w.Reset()
	writeSkippedEntries(&w, entries, true, "/tmp/s.json")
	got := w.String()
	if strings.Contains(got, "glob") || !strings.Contains(got, `"Bash("`) || !strings.Contains(got, "  /tmp/s.json (permissions.ask): ") || strings.Count(got, "\n") != 5 {
		t.Errorf("json output:\n%s", got)
	}
	// Nothing skipped, or only an allow rule with json output: no line.
	w.Reset()
	writeSkippedEntries(&w, entries[:1], true, "")
	writeSkippedEntries(&w, entries[2:3], false, "")
	if w.Len() != 0 {
		t.Errorf("no block expected: %q", w.String())
	}
}

// OWN-122: the skipped entries of a managed source come first, under
// Claude Code's heading for them and with no closing line, in every
// output format: the skipped rules, then a list that could not be read,
// then what was withheld for it (2.1.358, live with --managed-settings).
func TestSkippedManagedSettingsEntries(t *testing.T) {
	entries := []skippedEntry{
		{File: "/h/.sxh/settings.json", Path: "permissions.allow", Message: `Invalid permission rule "glob" was skipped: x`, Severity: "warning", Scope: "user"},
		{File: parentSettingsFile, Path: "permissions.ask", Message: `"ask" was present but invalid (0: x) and was ignored; it cannot take effect until it is fixed.`, Severity: "warning", Scope: "managed"},
		{File: parentSettingsFile, Path: "permissions.allow", Message: `"allow" was withheld because "ask" in the same block could not be read; it takes effect again once that is fixed.`, Severity: "warning", Scope: "managed"},
		{File: parentSettingsFile, Path: "permissions.ask", Message: `Invalid permission rule "Edit(" was skipped: x`, Severity: "warning", Scope: "managed"},
		{File: parentSettingsFile, Path: "permissions.allow", Message: `Invalid permission rule "read" was skipped: x`, Severity: "warning", Scope: "managed"},
	}
	managed := "Managed settings contain invalid entries (remaining valid policies are still enforced):\n" +
		"  parent managed settings (permissions.allow): Invalid permission rule \"read\" was skipped: x\n" +
		"  parent managed settings (permissions.ask): Invalid permission rule \"Edit(\" was skipped: x\n" +
		"  parent managed settings (permissions.ask): \"ask\" was present but invalid (0: x) and was ignored; it cannot take effect until it is fixed.\n" +
		"  parent managed settings (permissions.allow): \"allow\" was withheld because \"ask\" in the same block could not be read; it takes effect again once that is fixed.\n"
	var w bytes.Buffer
	writeSkippedEntries(&w, entries, false, "")
	if want := managed + "These settings entries were skipped; the rest of each source is in effect:\n" +
		"  /h/.sxh/settings.json (permissions.allow): Invalid permission rule \"glob\" was skipped: x\n" +
		"Fix each problem listed, then start sxh again. For settings sent with applyFlagSettings, shown as SDK inline settings, send them again instead.\n"; w.String() != want {
		t.Errorf("text output:\n%s\nwant:\n%s", w.String(), want)
	}
	w.Reset()
	writeSkippedEntries(&w, entries, true, "")
	if w.String() != managed {
		t.Errorf("json output:\n%s\nwant:\n%s", w.String(), managed)
	}
}

// OWN-122: a model nobody named (the default, pinned to an id the
// provider does not know) has the signal line alone in text output; a
// model the user named has the sentence before it (Claude Code 2.1.358,
// live, probe mp of round 5: ANTHROPIC_DEFAULT_OPUS_MODEL=x-opus).
func TestUnknownPinnedModelHasTheSignalAlone(t *testing.T) {
	for _, c := range []struct {
		configured string
		sentence   bool
	}{{"", false}, {"gpt-9-nova", true}} {
		f := daemonlink.NewFake()
		f.Respond("model.list", map[string]any{
			"session":   map[string]any{"provider": "anthropic", "model": "gpt-9-nova", "configured": c.configured},
			"providers": []map[string]any{{"name": "anthropic", "type": "anthropic"}},
		})
		var errw bytes.Buffer
		r := headlessRun{link: f, sid: "ses-1", errw: &errw, format: formatText, modelSignal: new(string),
			caps: daemonlink.Capabilities{Features: map[string]bool{"model_requesting": true}}}
		r.warnUnknownModel(context.Background())
		// OWN-122 (a-model-pinned-no-request): the signal line comes
		// with the run's first model request, once; a run that makes no
		// request (the prompt /model) has none.
		if got := errw.String(); strings.Contains(got, "unrecognized_model") {
			t.Errorf("configured %q: the signal line before any model request: %q", c.configured, got)
		}
		r.modelRequested(state.Event{Envelope: events.Envelope{Type: "agent.started"}})
		if got := errw.String(); strings.Contains(got, "unrecognized_model") {
			t.Errorf("configured %q: the signal line at the agent's start, with a daemon that announces its requests: %q", c.configured, got)
		}
		r.modelRequested(state.Event{Envelope: events.Envelope{Type: "model.requesting"}})
		r.modelRequested(state.Event{Envelope: events.Envelope{Type: "model.requesting"}})
		got := errw.String()
		if strings.Count(got, "unrecognized_model") != 1 {
			t.Errorf("configured %q: the signal line is printed once: %q", c.configured, got)
		}
		if !strings.Contains(got, `[sxh:unrecognized_model] {"model":"gpt-9-nova","query_source":"sdk"}`) || strings.Contains(got, "doesn't recognize the model") != c.sentence {
			t.Errorf("configured %q: %q", c.configured, got)
		}
	}
}
