package providers

import "testing"

// Claude Code 2.1.339's default efforts (parity harness).
func TestDefaultEffortFor(t *testing.T) {
	for id, want := range map[string]string{
		"claude-opus-5-5": EffortMedium, "claude-sonnet-5-5": EffortMedium, "claude-haiku-5-5": EffortMedium,
		"claude-fable-5-2": EffortMedium, "claude-mythos-5-2": EffortMedium, "claude-fable-5-1": DefaultEffort, "claude-opus-5": DefaultEffort, "claude-opus-4-8": DefaultEffort,
		"claude-sonnet-4-6": DefaultEffort,
	} {
		if got := DefaultEffortFor(id); got != want {
			t.Errorf("%s: %s, want %s", id, got, want)
		}
	}
}
