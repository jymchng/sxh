package main

import (
	"encoding/json"
	"io"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// defaultToAgentsView opens the agents view only for a plain `sxh` at a
// terminal (Claude Code 2.1.337: no arguments, stdin and stdout are
// terminals, `getGlobalConfig().defaultToAgentsView === true`).
func TestDefaultToAgentsView(t *testing.T) {
	on := prefs.FromGlobal(map[string]json.RawMessage{"defaultToAgentsView": json.RawMessage("true")})
	off := prefs.FromGlobal(map[string]json.RawMessage{})
	parse := func(args ...string) *options {
		t.Helper()
		o, err := parseFlags(args, io.Discard)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return o
	}
	if !defaultToAgentsView(parse(), on, true) {
		t.Error("plain sxh at a terminal does not open the agents view")
	}
	if defaultToAgentsView(parse(), off, true) {
		t.Error("the agents view opens without the setting")
	}
	if defaultToAgentsView(parse(), on, false) {
		t.Error("the agents view opens without a terminal")
	}
	for _, args := range [][]string{{"fix the tests"}, {"-c"}, {"--model", "x"}, {"-p", "hi"}} {
		if defaultToAgentsView(parse(args...), on, true) {
			t.Errorf("%v opens the agents view", args)
		}
	}
}
