package extmodule

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/extensions"
)

// Claude Code 2.1.358, measured (cases sk5, sk9 to sk11: 70 project
// skills of 443 characters a line, three user skills, the bundled
// ones): the listing's budget is the window times the fraction at 3
// characters a token for the models from Opus 4.7 on and 4 for the
// others, equal to SLASH_COMMAND_TOOL_CHAR_BUDGET of the same number.
func TestListingBudgetByModel(t *testing.T) {
	for _, c := range []struct {
		model  string
		window int64
		want   int
	}{
		{"claude-opus-5-6", 1000000, 30000},
		{"claude-opus-5-5", 1000000, 30000},
		{"claude-opus-4-7", 1000000, 30000},
		{"claude-sonnet-5-6", 1000000, 30000},
		{"claude-fable-5", 1000000, 30000},
		{"claude-opus-5-6", 200000, 6000}, // CLAUDE_CODE_DISABLE_1M_CONTEXT
		{"claude-haiku-4-5", 200000, 8000},
		{"claude-sonnet-4-5", 200000, 8000},
		{"claude-opus-4-6", 200000, 8000},
		{"claude-sonnet-4-5[1m]", 1000000, 40000},
		{"claude-opus-4-6[1m]", 1000000, 40000},
		{"gpt-6-luna", 200000, 8000},
	} {
		if got := listingOptions(nil, c.window, c.model).Budget; got != c.want {
			t.Errorf("%s at %d tokens: budget %d, want %d", c.model, c.window, got, c.want)
		}
	}
}

// The counts of the measurement: under a budget of 30000 characters 45
// of the 70 lines stay whole, under 15000 (fraction 0.005) 11, under
// 9000 the long user skill and one line, under 6000 none.
func TestListingCountsAsMeasured(t *testing.T) {
	var skills []extensions.Skill
	skills = append(skills,
		extensions.Skill{Name: "ulong", Description: strings.TrimSpace(strings.Repeat("long ", 400)), Scope: extensions.ScopeUser},
		extensions.Skill{Name: "ushort", Description: "Short user skill", Scope: extensions.ScopeUser},
		extensions.Skill{Name: "uwhen", Description: "With when", WhenToUse: strings.TrimSpace(strings.Repeat("when ", 300)), Scope: extensions.ScopeUser},
	)
	for i := 1; i <= 70; i++ {
		n := fmt.Sprintf("%02d", i)
		skills = append(skills, extensions.Skill{Name: "bulk" + n, Scope: extensions.ScopeProject,
			Description: "Bulk skill " + n + " " + strings.TrimSpace(strings.Repeat("word"+n+" ", 60))})
	}
	// The bundled lines of the measurement: 6316 characters with their
	// line ends (the listing of names only is 6971), never shortened.
	for i, n := range []int{1300, 1300, 1300, 1300, 1112} {
		head := fmt.Sprintf("b%d", i)
		skills = append(skills, extensions.Skill{Name: head, Scope: extensions.ScopeBundled, Description: strings.Repeat("x", n-len("- "+head+": "))})
	}
	if names, _ := extensions.SkillListing(skills, extensions.ListingOptions{Budget: 1}); len(names) != 6971 {
		t.Fatalf("the listing of names is %d characters, want 6971", len(names))
	}
	for _, c := range []struct {
		budget, whole int
		ulong, uwhen  bool
	}{{30000, 45, true, true}, {15000, 11, true, true}, {9000, 1, true, false}, {6000, 0, false, false},
		{8000, 2, false, false}, {20000, 22, true, true}, {40000, 68, true, true}} {
		listing, _ := extensions.SkillListing(skills, extensions.ListingOptions{Budget: c.budget})
		whole := 0
		for _, l := range strings.Split(listing, "\n") {
			if strings.HasPrefix(l, "- bulk") && strings.Contains(l, ": ") {
				whole++
			}
		}
		if whole != c.whole || strings.Contains(listing, "- ulong: ") != c.ulong || strings.Contains(listing, "- uwhen: ") != c.uwhen {
			t.Errorf("budget %d: %d whole lines (ulong %v, uwhen %v), want %d (%v, %v)", c.budget, whole,
				strings.Contains(listing, "- ulong: "), strings.Contains(listing, "- uwhen: "), c.whole, c.ulong, c.uwhen)
		}
	}
}
