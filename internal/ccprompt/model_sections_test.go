package ccprompt

import (
	"strings"
	"testing"
)

// Claude Code 2.1.339's per-model endings (parity harness, 2026-12-09).
func TestModelSections(t *testing.T) {
	end := func(model string) string {
		_, session := MainPrompt(Main{Model: model})
		return session
	}
	if s := end("claude-opus-5-5"); !strings.HasSuffix(s, ActDontRederive+"\n\n"+GamesNote) {
		t.Fatalf("opus 5.5 ends with %q", s[len(s)-200:])
	}
	if s := end("claude-haiku-5-5"); !strings.HasSuffix(s, "A question at the end of finished work costs the user one reply, the same as a question asked before any work.") || !strings.Contains(s, ActDontRederive+"\n\nThe reasoning effort setting changes how much you think before you act.") {
		t.Fatalf("haiku 5.5 ends with %q", s[len(s)-200:])
	}
	for _, m := range []string{"claude-sonnet-5-5", "claude-opus-4-8", ""} {
		if s := end(m); !strings.HasSuffix(s, ActDontRederive) {
			t.Fatalf("%s ends with %q", m, s[len(s)-200:])
		}
	}
}
