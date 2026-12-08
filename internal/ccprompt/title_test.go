package ccprompt

import "testing"

// PROMPT-19: the session title request is Claude Code 2.1.337's
// (capture 006-title).
func TestSessionTitleMatchesClaudeCode(t *testing.T) {
	diff(t, "title system prompt", fixture(t, "session-title-system.txt"), SessionTitleSystem)
	diff(t, "title user message", fixture(t, "session-title-user.txt"), SessionTitleUser("Read calc.py and tell me the bug in one sentence.", ""))
	if got := SessionTitleUser("x", "French"); got != "<session>\nx\n</session>\n\nWrite the title in French. Keep technical terms and code identifiers in their original form." {
		t.Errorf("with a language: %q", got)
	}
}

func TestParseSessionTitle(t *testing.T) {
	for in, want := range map[string]string{
		`{"title":"calc.py bug"}`:                     "calc.py bug",
		"```json\n{\"title\": \" Login page \"}\n```": "Login page",
		`{"title":""}`:                                "",
		`calc.py bug`:                                 "",
		`{"name":"x"}`:                                "",
		"{\"title\":\"a\\u0007b\"}":                   "a b",
	} {
		if got := ParseSessionTitle(in); got != want {
			t.Errorf("%q = %q, want %q", in, got, want)
		}
	}
}
