package ccprompt

import (
	"strings"
	"testing"
)

// The older prompt (Claude Code 2.1.339's, for the Claude models that
// take no mid-conversation system message): its sections in order, the
// fork bullet of each kind of session, the auto memory section followed
// by a blank line of its own.
func TestLegacyPrompt(t *testing.T) {
	m := Main{Legacy: true, Fork: true, Skills: true, Memory: LegacyAutoMemory("/m"), Model: "claude-sonnet-4-6"}
	static, session := MainPrompt(m)
	if !strings.HasPrefix(static, OpeningDefault+" Use the instructions below") ||
		!strings.Contains(static, Security+"\n"+LegacyURLWarning+"\n\n# System\n") ||
		!strings.HasSuffix(static, "work from conversation context, not intermediate files.") ||
		!strings.Contains(static, "/help: Get help with using sxh") || strings.Contains(static, "Claude Code") {
		t.Fatalf("static part:\n%s", static)
	}
	want := []string{Pronouns, Privacy, "# Session-specific guidance\n - " + LegacyGuidanceForkHeadless + "\n - " + GuidanceSkills,
		"# auto memory\n\nYou have a persistent, file-based memory system at `/m/`.", "# Environment", "# Context management", "When you have enough information to act"}
	at := 0
	for _, w := range want {
		i := strings.Index(session[at:], w)
		if i < 0 {
			t.Fatalf("missing or out of order %q in:\n%s", w, session)
		}
		at += i
	}
	if !strings.Contains(session, "useful in future conversations.\n\n\n\n# Environment") {
		t.Fatal("auto memory section must end with a blank line of its own")
	}
	m.Interactive = true
	_, session = MainPrompt(m)
	if !strings.Contains(session, "# Session-specific guidance\n - "+GuidanceShellEscape+"\n - "+LegacyGuidanceForkInteractive+"\n - "+GuidanceSkills) {
		t.Fatalf("interactive guidance:\n%s", session)
	}
	m.Fork, m.Skills, m.Interactive = false, false, false
	if _, session = MainPrompt(m); strings.Contains(session, "# Session-specific guidance") {
		t.Fatal("guidance without bullets")
	}
}
