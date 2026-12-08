package app

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// TestBundledSkillCommands: the daemon's bundled skills (/doctor, /loop)
// are the "/" menu's entries now, with their aliases; /checkup runs
// /doctor's skill under its name, and its notice "/status checks your
// setup if the model can't be reached" travels with the command turn
// (shown under the command line), as Claude Code 2.1.337's.
func TestBundledSkillCommands(t *testing.T) {
	link := newScriptLink("commands", gateCommandInvocation)
	link.on("commands.list", func(map[string]any) (any, error) {
		return map[string]any{"commands": []map[string]any{
			{"name": "doctor", "description": "Diagnose and verify your sxh installation and settings", "argument_hint": "[prompt-audit [<path>]]",
				"kind": "skill", "scope": "bundled", "source": "bundled", "aliases": []string{"checkup"}},
			{"name": "loop", "description": "Repeat a prompt or command on an interval (e.g. /loop 5m /foo)", "argument_hint": "[interval] [prompt]",
				"kind": "skill", "scope": "bundled", "source": "bundled", "aliases": []string{"proactive"}},
		}}, nil
	})
	link.on("commands.render", func(p map[string]any) (any, error) {
		if p["name"] == "doctor" {
			return map[string]any{"name": "doctor", "prompt": "# sxh Doctor\n", "notice": "/status checks your setup if the model can't be reached"}, nil
		}
		return map[string]any{"name": "loop", "prompt": "# /loop\n"}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})
	var doctor, loop bool
	for _, it := range feature[customCmds](f.m, "custom").items {
		switch it.Name {
		case "doctor":
			doctor = len(it.Aliases) == 1 && it.Aliases[0] == "checkup" && it.Description == "Diagnose and verify your sxh installation and settings"
		case "loop":
			loop = len(it.Aliases) == 1 && it.Aliases[0] == "proactive" && it.ArgHint == "[interval] [prompt]"
		}
	}
	if !doctor || !loop {
		t.Fatalf("menu: doctor %v loop %v", doctor, loop)
	}

	f.typeText("/checkup")
	f.key("enter")
	calls := f.link.CallsTo("turn.submit")
	if len(calls) != 1 || calls[0].Args[1] != "/doctor" {
		t.Fatalf("turn.submit = %+v", calls)
	}
	if o, _ := calls[0].Args[2].(daemonlink.SubmitOptions); o.Command == nil || o.Command.Prompt != "# sxh Doctor\n" ||
		o.Command.Notice != "/status checks your setup if the model can't be reached" {
		t.Fatalf("command = %+v", o.Command)
	}

	f.m.pending = nil
	f.typeText("/proactive 5m check CI")
	f.key("enter")
	calls = f.link.CallsTo("turn.submit")
	if o, _ := calls[len(calls)-1].Args[2].(daemonlink.SubmitOptions); o.Command == nil || o.Command.Prompt != "# /loop\n" || o.Command.Name != "loop" || o.Command.Args != "5m check CI" {
		t.Fatalf("command = %+v", o.Command)
	}
	if n := len(f.link.CallsTo("schedule.create")); n != 0 {
		t.Fatalf("the TUI scheduled a loop itself (%d)", n)
	}
}
