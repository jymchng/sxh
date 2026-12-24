package usage

import "testing"

// Claude Code 2.1.337's fast prices by model (bS) and its money text
// (Ca).
func TestFastRates(t *testing.T) {
	for model, want := range map[string]string{
		"claude-opus-5-5":          "$8/$40",
		"claude-opus-5-5[1m]":      "$8/$40",
		"claude-fable-5-2":         "$16/$80",
		"claude-mythos-5-2":        "$16/$80",
		"claude-opus-5":            "$10/$50",
		"claude-opus-4-8-20260101": "$10/$50",
		"claude-opus-4-7":          "$30/$150",
		"some-other-model":         "$30/$150",
	} {
		in, out := fastRates(model)
		if got := usd(in) + "/" + usd(out); got != want {
			t.Errorf("%s: %s, want %s", model, got, want)
		}
	}
	if usd(0.5) != "$0.50" {
		t.Errorf("usd(0.5) = %s", usd(0.5))
	}
}
