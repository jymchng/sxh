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
	_, err := parseFlags([]string{"mcpp"}, io.Discard)
	want := "× unknown command \"mcpp\"\n  └ Did you mean sxh mcp?\n\nRun sxh --help to list commands, or sxh -p \"mcpp\" to send as a prompt."
	if err == nil || err.Error() != want {
		t.Fatalf("mcpp: %v", err)
	}
	if _, err := parseFlags([]string{"Agent", "now"}, io.Discard); err == nil || !strings.Contains(err.Error(), "Did you mean sxh agents?") {
		t.Fatalf("Agent now: %v", err)
	}
	for _, args := range [][]string{{"hello"}, {"mcpp servers please"}, {"-p", "mcpp"}, {"fix the mc"}} {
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
}
