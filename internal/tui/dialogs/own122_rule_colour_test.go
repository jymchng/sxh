package dialogs

import (
	"strings"
	"testing"
)

// TestQuestionRuleHasNoColour: the rule over AskUserQuestion is drawn
// with no colour of its own (Claude Code 2.1.358, captures
// cc-2.1.358/colours `ask`, every theme and depth).
func TestQuestionRuleHasNoColour(t *testing.T) {
	q, e := extendedPane(t)
	rows := q.View(e, 80, 40)
	if len(rows) == 0 || rows[0] != strings.Repeat("─", 80) {
		t.Fatalf("the rule: %q", rows[0])
	}
}
