package providers

import (
	"fmt"
	"testing"
)

// OUT-01, OUT-02: the output limit of a model and the variable.
func TestModelOutputLimit(t *testing.T) {
	ForgetMaxTokens()
	cases := []struct {
		model      string
		served     int
		def, upper int
		assumed    bool
	}{
		{"claude-sonnet-5-5", 0, 128000, 128000, false},
		{"claude-sonnet-5", 0, 64000, 128000, false},
		{"claude-sonnet-5-20260101", 0, 64000, 128000, false},
		{"claude-sonnet-4-5-20250929", 0, 32000, 64000, false},
		{"anthropic/claude-opus-4-6", 0, 64000, 128000, false},
		{"us.anthropic.claude-haiku-4-5-20251001-v1:0", 0, 32000, 64000, false},
		{"claude-opus-4-1@20250805", 0, 32000, 32000, false},
		{"claude-opus-5-5[1m]", 0, 128000, 128000, false},
		{"claude-3-opus-20240229", 0, 4096, 4096, false},
		{"claude-3-sonnet-20240229", 0, 8192, 8192, false},
		{"claude-3-5-haiku-20241022", 0, 8192, 8192, false},
		{"gpt-6-luna", 0, 32000, 128000, true},
		// A served limit becomes the upper limit; an assumed default
		// rises to it (Claude Code: min(128000, served)).
		{"gpt-6-luna", 16384, 16384, 16384, false},
		{"gpt-6-luna", 200000, 128000, 200000, false},
		{"claude-sonnet-4-5", 64000, 32000, 64000, false},
		{"claude-sonnet-5-5", 8192, 8192, 8192, false},
		// Under 4096 it is ignored.
		{"gpt-6-luna", 2048, 32000, 128000, true},
	}
	for _, c := range cases {
		got := ModelOutputLimit(c.model, c.served)
		if got.Default != c.def || got.Upper != c.upper || got.Assumed != c.assumed {
			t.Errorf("ModelOutputLimit(%q, %d) = %+v, want %d/%d assumed=%v", c.model, c.served, got, c.def, c.upper, c.assumed)
		}
	}
	lim := ModelOutputLimit("claude-sonnet-4-5", 0)
	for env, want := range map[string]int{"": 32000, "50000": 50000, "100000": 64000, "0": 32000, "-5": 32000, "abc": 32000, "12000x": 12000} {
		if got := lim.MaxTokens(env); got != want {
			t.Errorf("MaxTokens(%q) = %d, want %d", env, got, want)
		}
	}
}

// OUT-03: a provider's stated limit after a refusal caps later calls.
func TestRefusedMaxTokens(t *testing.T) {
	defer ForgetMaxTokens()
	for msg, want := range map[string]int{
		"max_tokens: 64000 > 32000, which is the maximum allowed number of output tokens for claude-opus-4-1":              32000,
		"max_tokens is too large: 32000. This model supports at most 16384 completion tokens, whereas you provided 32000.": 16384,
		"Invalid 'max_completion_tokens': integer above maximum value. Expected a value <= 8192":                           8192,
	} {
		n, ok := RefusedMaxTokens(&Error{Kind: ErrBadRequest, Msg: msg})
		if !ok || n != want {
			t.Errorf("RefusedMaxTokens(%q) = %d, %v; want %d", msg, n, ok, want)
		}
	}
	if _, ok := RefusedMaxTokens(&Error{Kind: ErrBadRequest, Msg: "messages: field required"}); ok {
		t.Error("an unrelated 400 is no max_tokens refusal")
	}
	if _, ok := RefusedMaxTokens(fmt.Errorf("x")); ok {
		t.Error("a non-provider error is no refusal")
	}
	RememberMaxTokens("gpt-6-luna", 16384)
	if got := ModelOutputLimit("gpt-6-luna", 0); got.Default != 16384 || got.Upper != 16384 {
		t.Errorf("lowered limit = %+v", got)
	}
}
