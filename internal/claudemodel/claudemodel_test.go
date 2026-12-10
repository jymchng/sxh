package claudemodel

import "testing"

func TestCanonical(t *testing.T) {
	for in, want := range map[string]string{
		"claude-opus-5-5":                            "claude-opus-5-5",
		"Claude-Sonnet-5-5[1m]":                      "claude-sonnet-5-5",
		"us.anthropic.claude-sonnet-4-20250514-v1:0": "claude-sonnet-4-0",
		"claude-haiku-4-5-20251001":                  "claude-haiku-4-5",
	} {
		if got := Canonical(in); got != want {
			t.Errorf("Canonical(%q) = %q, want %q", in, got, want)
		}
	}
}
