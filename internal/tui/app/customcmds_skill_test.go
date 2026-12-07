package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// TestSkillCommandsShellEffortFork: with skill_shell the TUI asks sxh-daemon
// to run a skill's !`cmd` expansions (run_shell) and says how many ran;
// a skill's effort rides on the turn it submits; a "context: fork"
// skill is started with skills.run instead of being sent as a prompt
// (EXT-04).
func TestSkillCommandsShellEffortFork(t *testing.T) {
	link := newScriptLink("commands", "skill_shell", "skill_fork", "turn_effort")
	link.on("commands.list", func(map[string]any) (any, error) {
		return map[string]any{"commands": []map[string]any{
			{"name": "repostat", "description": "Repo status", "kind": "skill"},
			{"name": "research", "description": "Research in a subagent", "kind": "skill"},
		}}, nil
	})
	link.on("commands.render", func(p map[string]any) (any, error) {
		if p["run_shell"] != true {
			t.Errorf("render without run_shell: %v", p)
		}
		if p["name"] == "research" {
			return map[string]any{"fork": true, "agent": "Explore"}, nil
		}
		return map[string]any{
			"prompt": "Status: clean", "shell_expansion": true, "effort": "high",
			"shell_ran": []map[string]any{{"command": "git status --short"}},
		}, nil
	})
	link.on("skills.run", func(p map[string]any) (any, error) {
		if p["name"] != "research" || p["arguments"] != "tea" {
			t.Errorf("skills.run params %v", p)
		}
		return map[string]any{"child_session_id": "ses_child", "child_turn_id": "t1"}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})

	f.typeText("/repostat")
	f.key("enter")
	calls := f.link.CallsTo("turn.submit")
	if len(calls) != 1 || calls[0].Args[1] != "Status: clean" {
		t.Fatalf("turn.submit = %+v", calls)
	}
	if o, _ := calls[0].Args[2].(daemonlink.SubmitOptions); o.Effort != "high" {
		t.Fatalf("submit options = %+v", calls[0].Args[2])
	}
	if !strings.Contains(f.toast(), "/repostat ran 1 shell command") {
		t.Fatalf("toast %q", f.toast())
	}

	// The effort belongs to that prompt only.
	f.m.comp.SetValue("")
	f.typeText("plain prompt")
	f.key("enter")

	f.m.pending = nil // those turns are over: a skill typed while one ran would wait (midturn.go)
	f.m.comp.SetValue("")
	f.typeText("/research tea")
	f.key("enter")
	if n := len(link.callsTo("skills.run")); n != 1 {
		t.Fatalf("skills.run calls = %d", n)
	}
	for _, c := range f.link.CallsTo("turn.submit") {
		if o, _ := c.Args[2].(daemonlink.SubmitOptions); c.Args[1] != "Status: clean" && o.Effort != "" {
			t.Fatalf("effort leaked into %+v", c)
		}
		if c.Args[1] == "" {
			t.Fatalf("the forked skill was submitted as a prompt: %+v", c)
		}
	}
	if !strings.Contains(f.toast(), "/research is running in a subagent") {
		t.Fatalf("toast %q", f.toast())
	}

	// A failed start (for example a denied shell command) keeps the line.
	link.on("skills.run", func(map[string]any) (any, error) { return nil, errors.New("denied by permission policy") })
	f.m.comp.SetValue("")
	f.typeText("/research milk")
	f.key("enter")
	if f.m.comp.Value() != "/research milk" || !strings.Contains(f.toast(), "/research failed: denied by permission policy") {
		t.Fatalf("failed start: %q, toast %q", f.m.comp.Value(), f.toast())
	}
}
