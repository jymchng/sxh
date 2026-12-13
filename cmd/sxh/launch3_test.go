package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/pkg/client"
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
