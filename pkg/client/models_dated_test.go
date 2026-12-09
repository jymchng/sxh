package client

import "testing"

// The Anthropic API lists Haiku 4.5 as claude-haiku-4-5-20251001; the
// undated name designates it (owner's report, 2026-12-09).
func TestFindMatchesDatedID(t *testing.T) {
	l := ModelList{Models: []Model{{Provider: "anthropic", Model: "claude-haiku-4-5-20251001"}}}
	if _, ok := l.Find("anthropic", "claude-haiku-4-5"); !ok {
		t.Fatal("claude-haiku-4-5 not found")
	}
	for _, n := range []string{"claude-haiku-4", "claude-haiku", "claude-haiku-4-5-2025"} {
		if _, ok := l.Find("anthropic", n); ok {
			t.Errorf("%s matched", n)
		}
	}
}
