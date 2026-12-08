package ccprompt

import (
	"strings"
	"testing"
)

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

// PROMPT-20: the session-name request at plan approval is Claude Code
// 2.1.337's (capture 105-plan-namer).
func TestSessionNameMatchesClaudeCode(t *testing.T) {
	diff(t, "name system prompt", fixture(t, "session-name-system.txt"), SessionNameSystem)
	user := fixture(t, "session-name-user.txt")
	plan := user[len("<conversation>\n") : len(user)-len("\n</conversation>")]
	diff(t, "name user message", user, SessionNameUser(plan))
	if got := ParseSessionName("```json\n{\"name\":\"fix-calc-add\"}\n```"); got != "fix-calc-add" {
		t.Errorf("name %q", got)
	}
}

// PROMPT-21: the progress label request of a background agent is Claude
// Code 2.1.337's (capture 070-agent-progress-summary).
func TestAgentSummaryPromptMatchesClaudeCode(t *testing.T) {
	diff(t, "agent summary prompt", fixture(t, "agent-summary-prompt.txt"), AgentSummaryPrompt(""))
	if got := AgentSummaryPrompt("Reading calc.py"); !strings.Contains(got, "Do not use tools.\n\nPrevious: \"Reading calc.py\" — say something NEW.\n\nGood:") {
		t.Errorf("with a previous label: %q", got)
	}
	for in, want := range map[string]string{
		"  Reading calc.py ":     "Reading calc.py",
		"Reading\ncalc.py":       "",
		"# Reading":              "",
		"```Reading```":          "",
		strings.Repeat("a", 101): "",
	} {
		if got := AgentSummaryLabel(in); got != want {
			t.Errorf("AgentSummaryLabel(%q) = %q, want %q", in, got, want)
		}
	}
}
