package main

import (
	"reflect"
	"testing"
)

// Fact 16:108: --args-from-env as the first argument takes the
// arguments from CLAUDE_CODE_ARGS_FROM_ENV, a JSON list of strings
// (Claude Code 2.1.346, live).
func TestArgsFromEnv(t *testing.T) {
	t.Setenv("SXH_ARGS_FROM_ENV", "")
	t.Setenv("CLAUDE_CODE_ARGS_FROM_ENV", `["-p","from env"]`)
	got, err := argsFromEnv([]string{"--args-from-env", "--model", "m"})
	if err != nil || !reflect.DeepEqual(got, []string{"-p", "from env", "--model", "m"}) {
		t.Fatalf("got %q %v", got, err)
	}
	// Without the flag the variable does nothing; the flag later on the
	// line is left for the parser (an unknown option).
	for _, args := range [][]string{{"-p", "direct"}, {"--model", "m", "--args-from-env"}, nil} {
		if got, err := argsFromEnv(args); err != nil || !reflect.DeepEqual(got, args) {
			t.Fatalf("%q: got %q %v", args, got, err)
		}
	}
	if _, err := parseFlags([]string{"--model", "m", "--args-from-env"}, nil); err == nil || err.Error() != "error: unknown option '--args-from-env'" {
		t.Fatalf("later on the line: %v", err)
	}
	// Not a JSON list of strings: nothing starts.
	for _, v := range []string{"", "nope", `{"a":1}`, `[1,2]`, "null"} {
		t.Setenv("CLAUDE_CODE_ARGS_FROM_ENV", v)
		if _, err := argsFromEnv([]string{"--args-from-env"}); err != errArgsFromEnv {
			t.Fatalf("%q: %v", v, err)
		}
	}
	t.Setenv("CLAUDE_CODE_ARGS_FROM_ENV", "")
	t.Setenv("SXH_ARGS_FROM_ENV", `[]`)
	if got, err := argsFromEnv([]string{"--args-from-env"}); err != nil || len(got) != 0 {
		t.Fatalf("empty list through the sxh name: %q %v", got, err)
	}
}
