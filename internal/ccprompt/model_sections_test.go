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

// claude-opus-5, claude-fable-5-2 and claude-opus-4-8 as Claude Code
// 2.1.339 prompts them (parity harness, 2026-12-10).
func TestModelSections5(t *testing.T) {
	_, s := MainPrompt(Main{Model: "claude-opus-5"})
	if !strings.HasSuffix(s, ActDontRederive+"\n\n"+opus5Closing) || !strings.HasPrefix(opus5Closing, "# Delivering work\n") {
		t.Fatalf("opus 5 ends with %q", s[len(s)-200:])
	}
	_, s = MainPrompt(Main{Model: "claude-fable-5-2"})
	if !strings.HasSuffix(s, ActDontRederive+"\n\n"+GamesNote+"\n\n"+fableClosing) || !strings.Contains(s, Privacy+"\n\n"+FableIntro+"\n\n") {
		t.Fatalf("fable 5.2 prompt: %q", s)
	}
	if strings.Contains(Static(Main{Model: "claude-opus-4-8", SystemTurns: true}), SystemTurnsNote) ||
		!strings.Contains(Static(Main{Model: "claude-opus-5", SystemTurns: true}), SystemTurnsNote) {
		t.Fatal("claude-opus-4-8 is told about reminder tags, the others about system turns")
	}
}

// claude-fable-5, claude-fable-5-1, claude-mythos-5-1 and
// claude-mythos-5-2 as Claude Code 2.1.351 prompts them (live,
// 2026-12-20: docs/cc-parity/captures/cc-2.1.351/close351/models/).
func TestModelSections351(t *testing.T) {
	static := func(m string) string { return Static(Main{Model: m, SystemTurns: true}) }
	session := func(m string) string { _, s := MainPrompt(Main{Model: m, SystemTurns: true}); return s }
	for _, m := range []string{"claude-fable-5-1", "claude-mythos-5-1"} {
		s := session(m)
		if !strings.HasPrefix(s, startBrief+"\n\n"+Pronouns+"\n\n") ||
			!strings.HasSuffix(s, ActDontRederive+"\n\n"+deliveringWork+"\n\n"+writingForUser+"\n\n"+autonomousClosing) {
			t.Fatalf("%s: %q", m, s)
		}
		if strings.Contains(static(m), startBrief) {
			t.Fatalf("%s: the static part is every model's", m)
		}
	}
	if s := session("claude-fable-5-1"); !strings.Contains(s, Privacy+"\n\n"+fable51Intro+"\n\n") {
		t.Fatal("claude-fable-5-1 is introduced after the privacy paragraph")
	}
	if s := session("claude-mythos-5-1"); strings.Contains(s, "This iteration of Claude") {
		t.Fatal("claude-mythos-5-1 has no introduction")
	}
	s := session("claude-fable-5")
	if !strings.HasPrefix(s, fable5Communicating+"\n\n"+Pronouns) || !strings.Contains(s, Privacy+"\n\n"+fable5Intro+"\n\n") ||
		!strings.HasSuffix(s, ActDontRederive+"\n\n"+autonomousClosing) {
		t.Fatalf("claude-fable-5: %q", s)
	}
	s = session("claude-mythos-5-2")
	if !strings.Contains(s, Privacy+"\n\n"+fable52Training+"\n\n") || strings.Contains(s, "This iteration of Claude") ||
		!strings.HasSuffix(s, ActDontRederive+"\n\n"+GamesNote+"\n\n"+fableClosing) {
		t.Fatalf("claude-mythos-5-2: %q", s)
	}
	if !strings.HasSuffix(FableIntro, "\n\n"+fable52Training) || !strings.HasPrefix(opus5Closing, deliveringWork+"\n\n# Corrections\n") {
		t.Fatal("the shared paragraphs differ from the ones they are part of")
	}
	if strings.HasPrefix(session("claude-opus-5-5"), startBrief) || ModelLead("claude-fable-5-2") != "" {
		t.Fatal("other models have no paragraph before the pronouns one")
	}
}

// claude-sonnet-5's older prompt has no TaskCreate bullet (Claude Code
// 2.1.351, live 2026-12-20).
func TestLegacySonnet5(t *testing.T) {
	if strings.Count(legacyBody, legacyTaskCreateBullet) != 1 {
		t.Fatal("the older prompt does not hold the bullet once")
	}
	old := Static(Main{Model: "claude-sonnet-4-6", Legacy: true})
	s5 := Static(Main{Model: "claude-sonnet-5", Legacy: true})
	if !strings.Contains(old, legacyTaskCreateBullet) || strings.Contains(s5, "TaskCreate") || len(s5) != len(old)-len(legacyTaskCreateBullet) ||
		!strings.Contains(s5, "reserve Bash for shell-only operations.\n - You can call multiple tools in a single response.") {
		t.Fatalf("claude-sonnet-5 prompt:\n%s", s5)
	}
}
