package claudemodel

import "testing"

// CMD-84: Claude Code 2.1.341's windows of the Claude models.
func TestClaudeContextWindows(t *testing.T) {
	for _, c := range []struct {
		model string
		want  ClaudeWindows
		ok    bool
	}{
		{"claude-opus-5-5", ClaudeWindows{Window: 1000000, Auto: 400000}, true},
		{"claude-sonnet-5-5-20261101", ClaudeWindows{Window: 1000000, Auto: 400000}, true},
		{"claude-opus-4-7", ClaudeWindows{Window: 1000000, Auto: 400000}, true},
		{"claude-sonnet-4-6", ClaudeWindows{Window: 200000, ModelDefault: true}, true},
		{"claude-sonnet-4-6[1m]", ClaudeWindows{Window: 1000000}, true},
		{"claude-haiku-4-5", ClaudeWindows{Window: 200000}, true},
		{"claude-unknown-9", ClaudeWindows{}, false},
		{"gpt-6-luna", ClaudeWindows{}, false},
	} {
		got, ok := ClaudeContextWindows(c.model)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: %+v %v, want %+v %v", c.model, got, ok, c.want, c.ok)
		}
	}
}

func TestRejectsDisabledThinking(t *testing.T) {
	for m, want := range map[string]bool{"claude-opus-5-5": true, "claude-fable-5": true, "claude-sonnet-4-6": false, "gpt-6-luna": false} {
		if RejectsDisabledThinking(m) != want {
			t.Errorf("%s: want %v", m, want)
		}
	}
}

// Fast output in Claude Code 2.1.354 (OWN-106): Opus 5.6 and the Sonnet
// and Haiku models have none; Fable 5.2 and Mythos 5.2 only once /fast
// asked for it.
func TestFastOutput(t *testing.T) {
	for m, want := range map[string][2]bool{
		"claude-opus-5-6": {false, false}, "claude-sonnet-5-6": {false, false}, "claude-haiku-5-5": {false, false}, "claude-fable-5-1": {false, false},
		"claude-opus-5-5": {true, false}, "claude-opus-5-5[1m]": {true, false}, "claude-opus-5": {true, false}, "claude-opus-4-8": {true, false},
		"claude-fable-5-2": {true, true}, "claude-mythos-5-2": {true, true},
	} {
		if got := [2]bool{FastOutput(m), FastOptIn(m)}; got != want {
			t.Errorf("%s: fast output, opt-in = %v, want %v", m, got, want)
		}
	}
	if FastOutput(StandardSpeedOpus) || !FastOutput(FastModel) {
		t.Error("the fast model and the standard-speed one are swapped")
	}
}
