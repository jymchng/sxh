package app

import (
	"strings"
	"testing"
)

// TestModelOnlySkillAnswer: a skill only the model may invoke
// (keybindings-help) is in the "/" menu, and typed as a command it gets
// Claude Code 2.1.339's answer as a local command record (live capture
// 2026-12-10: "❯ /keybindings-help ⎿ This skill can only be invoked by
// Claude, not directly by users. Ask Claude to use the "keybindings-help"
// skill for you."), with "the model" for Claude.
func TestModelOnlySkillAnswer(t *testing.T) {
	link := newScriptLink("commands", "local_commands")
	link.on("commands.list", func(map[string]any) (any, error) {
		return map[string]any{"commands": []map[string]any{}, "model_only": []map[string]any{
			{"name": "keybindings-help", "kind": "skill", "scope": "bundled", "source": "bundled",
				"description": "Use when the user wants to customize keyboard shortcuts"},
		}}, nil
	})
	var recorded map[string]any
	link.on("session.record_local_command", func(p map[string]any) (any, error) {
		recorded = p
		return map[string]any{"item_id": "itm-rec", "deferred": false}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})
	listed := false
	for _, it := range feature[customCmds](f.m, "custom").items {
		listed = listed || (it.Name == "keybindings-help" && strings.HasPrefix(it.Description, "Use when the user wants"))
	}
	if !listed {
		t.Fatal("keybindings-help is not in the menu")
	}
	f.typeText("/keybindings-help")
	f.key("enter")
	want := `This skill can only be invoked by the model, not directly by users. Ask the model to use the "keybindings-help" skill for you.`
	if recorded == nil || recorded["command"] != "keybindings-help" || recorded["stdout"] != want {
		t.Fatalf("record = %v", recorded)
	}
	if calls := f.link.CallsTo("turn.submit"); len(calls) != 0 {
		t.Fatalf("a turn started: %+v", calls)
	}
}
