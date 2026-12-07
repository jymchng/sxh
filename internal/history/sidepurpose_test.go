package history

import "testing"

func TestCleanSuggestion(t *testing.T) {
	for in, want := range map[string]string{
		"run the tests":                "run the tests",
		"Suggestion: commit this":      "commit this",
		"<response>push it</response>": "push it",
		"yes":                          "yes",
		"continue":                     "continue",
		"hmm":                          "",
		"looks good, thanks":           "",
		"I'll run the tests":           "",
		"Run it. Then commit.":         "",
		"nothing to suggest":           "",
		"(silence)":                    "",
		"/review":                      "/review",
		"one two three four five six seven eight nine ten eleven twelve thirteen": "",
	} {
		if got := cleanSuggestion(in); got != want {
			t.Errorf("cleanSuggestion(%q) = %q, want %q", in, got, want)
		}
	}
}
