package app

import (
	"strings"
	"testing"
)

// TestSkillStacking (EXT-06): with skill_stacking the TUI asks sxh-daemon
// to apply the skills at the start of the message together
// (commands.render {stack: true}), sends the one combined prompt as a
// turn and shows the daemon's stacking notices.
func TestSkillStacking(t *testing.T) {
	link := newScriptLink("commands", "skill_stacking")
	link.on("commands.list", func(map[string]any) (any, error) {
		return map[string]any{"commands": []map[string]any{
			{"name": "write-tests", "kind": "skill"},
			{"name": "fix-issue", "kind": "skill"},
		}}, nil
	})
	link.on("commands.render", func(p map[string]any) (any, error) {
		if p["stack"] != true || p["name"] != "write-tests" || p["arguments"] != "/fix-issue 123" {
			t.Errorf("render params %v", p)
		}
		return map[string]any{
			"name": "write-tests", "prompt": "WRITE TESTS 123\n\nFIX ISSUE 123", "arguments": "123",
			"stacked":  []map[string]any{{"name": "fix-issue", "kind": "skill", "prompt": "FIX ISSUE 123"}},
			"warnings": []string{"Reached the limit of 5 commands in one message · the rest was passed as arguments"},
		}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.typeText("/write-tests /fix-issue 123")
	f.key("enter")
	calls := f.link.CallsTo("turn.submit")
	if len(calls) != 1 || calls[0].Args[1] != "WRITE TESTS 123\n\nFIX ISSUE 123" {
		t.Fatalf("turn.submit = %+v", calls)
	}
	if !strings.Contains(f.toast(), "Reached the limit of 5 commands in one message") {
		t.Fatalf("toast %q", f.toast())
	}
}
