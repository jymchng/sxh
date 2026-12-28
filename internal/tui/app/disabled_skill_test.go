package app

import "testing"

// TestDisabledSkillAnswer: a skill that skillOverrides turns off, typed
// as a command by its folder's name or its frontmatter name, gets Claude
// Code 2.1.358's answer and no turn (live, capture
// cc-2.1.358/extensions-runtime, case sk4: `/dp` and `/deploy-prod`).
func TestDisabledSkillAnswer(t *testing.T) {
	for _, typed := range []string{"dp", "deploy-prod"} {
		link := newScriptLink("commands", "local_commands")
		link.on("commands.list", func(map[string]any) (any, error) {
			return map[string]any{"commands": []map[string]any{}, "disabled": []map[string]any{
				{"name": "dp", "kind": "skill", "scope": "project", "aliases": []string{"deploy-prod"}},
			}}, nil
		})
		var recorded map[string]any
		link.on("session.record_local_command", func(p map[string]any) (any, error) {
			recorded = p
			return map[string]any{"item_id": "itm-rec", "deferred": false}, nil
		})
		f := newFixtureWith(t, fixtureOpts{link: link})
		f.typeText("/" + typed)
		f.key("enter")
		want := `Skill "dp" is disabled via skillOverrides. Remove the override from your settings to run it. If your organization set it, only an admin can remove it.`
		if recorded == nil || recorded["command"] != typed || recorded["stdout"] != want {
			t.Fatalf("/%s: record = %v", typed, recorded)
		}
		if calls := f.link.CallsTo("turn.submit"); len(calls) != 0 {
			t.Fatalf("/%s: a turn started: %+v", typed, calls)
		}
	}
}
