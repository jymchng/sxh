package application

import (
	"regexp"
	"testing"
)

// PROMPT-20: plan file names as Claude Code 2.1.337's getPlanSlug.
func TestPlanSlugWords(t *testing.T) {
	for in, want := range map[string]string{
		"Fix the login page please now":             "fix-the-login-page",
		"  [Pasted text #1 +20 lines] explain this": "explain-this",
		"Réparer l'API":                             "r-parer-l-api",
		"/plan":                                     "plan",
		"":                                          "",
		"supercalifragilisticexpialidocious-and-more-words-here": "supercalifragilisticexpialidocious-and-m",
	} {
		if got := PlanSlugWords(in); got != want {
			t.Errorf("PlanSlugWords(%q) = %q, want %q", in, got, want)
		}
	}
	if s := NewPlanSlug("fix the bug"); !regexp.MustCompile(`^fix-the-bug-[a-z]+-[a-z]+$`).MatchString(s) {
		t.Errorf("seeded slug %q", s)
	}
	if s := NewPlanSlug("!!!"); !regexp.MustCompile(`^[a-z]+-[a-z]+-[a-z]+$`).MatchString(s) {
		t.Errorf("unseeded slug %q", s)
	}
	if len(planAdjectives) != 219 || len(planVerbs) != 109 || len(planNouns) != 409 {
		t.Errorf("word lists %d %d %d", len(planAdjectives), len(planVerbs), len(planNouns))
	}
}
