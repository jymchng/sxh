package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// Group D commands as Claude Code 2.1.337 (docs/cc-parity/commands-audit.md).

// TestAgentsRemovedText: /agents is hidden in Claude Code 2.1.337 and
// prints where agents live, kept as a local command record.
func TestAgentsRemovedText(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(nil), recFeatures...)
	f.command("/agents")
	want := "The /agents wizard has been removed.\n\nAsk the model to create or update subagents for you (e.g. \"create a code-reviewer subagent that ...\"),\nor edit the files directly:\n  • .sxh/agents/          (this project)\n  • ~/.sxh/agents/        (all projects)"
	wantRecord(t, f, "agents", "", want, "", false)
	if c, ok := commands.Lookup("agents"); !ok || !c.Hidden {
		t.Fatal("/agents is not hidden")
	}
}

// TestStatuslineIsAPromptCommand: /statusline sends Claude Code
// 2.1.337's prompt as a command turn with the command's allowedTools.
func TestStatuslineIsAPromptCommand(t *testing.T) {
	for args, want := range map[string]string{
		"":                    `Create an Agent with subagent_type "statusline-setup" and the prompt "Configure my statusLine from my shell PS1 configuration"`,
		"show the git branch": `Create an Agent with subagent_type "statusline-setup" and the prompt "show the git branch"`,
	} {
		f := newFixtureWith(t, fixtureOpts{link: newScriptLink(gateCommandInvocation, gateCommandAllowedTools)})
		f.command(strings.TrimSpace("/statusline " + args))
		calls := f.link.CallsTo("turn.submit")
		if len(calls) != 1 {
			t.Fatalf("turn.submit = %+v", calls)
		}
		o, _ := calls[0].Args[2].(daemonlink.SubmitOptions)
		if o.Command == nil || o.Command.Name != "statusline" || o.Command.Prompt != want ||
			strings.Join(o.Command.AllowedTools, ",") != "Agent,Read(~/**),Edit(~/.sxh/settings.json)" {
			t.Fatalf("submit command = %+v", o.Command)
		}
	}
	if got := statuslinePrompt("", true); !strings.HasPrefix(got, "Tell the user: /statusline is unavailable in safe mode.") ||
		!strings.Contains(got, "To set up a status line, restart without --safe-mode, then run /statusline again.\n\nDo not run the statusline-setup agent") {
		t.Fatalf("safe mode prompt %q", got)
	}
}

// planFixture is a daemon with plan mode, plan files, command turns and
// records; plan is plan.get's answer.
func planFixture(t *testing.T, plan map[string]any) *fixture {
	t.Helper()
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, append(append([]string{gateCommandInvocation}, tui3Features...), recFeatures...)...)
	f.link.Respond("session.record_local_command", map[string]any{"item_id": "itm-rec", "deferred": false})
	f.link.Respond("plan.get", plan)
	return f
}

// TestPlanCommandAsClaudeCode: /plan's outcomes (Claude Code 2.1.337).
func TestPlanCommandAsClaudeCode(t *testing.T) {
	none := map[string]any{"path": "/d/plans/p.md", "content": "", "exists": false}
	// Off -> on, no plan: "Turned on plan mode".
	f := planFixture(t, none)
	f.command("/plan")
	if recordCount(f) != 0 {
		t.Fatal("recorded before plan mode was on")
	}
	f.configChanged("plan")
	wantRecord(t, f, "plan", "", "Turned on plan mode", "", false)
	// Already on, no plan.
	f.command("/plan")
	wantRecord(t, f, "plan", "", "Already in plan mode. No plan written yet.", "", false)

	// A plan: the Current plan panel.
	g := planFixture(t, map[string]any{"path": "/d/plans/p.md", "content": "# Plan\n\nDo it.\n", "exists": true})
	g.configChanged("plan")
	g.m.o.Term.Env = func(k string) (string, bool) {
		if k == "EDITOR" {
			return "vim", true
		}
		return "", false
	}
	g.command("/plan")
	wantRecord(t, g, "plan", "", "Current plan\n/d/plans/p.md\n\n# Plan\n\nDo it.\n\n\"/plan open\" to edit this plan in Vim", "", false)

	// With a description: a command turn whose prompt is the output.
	h := planFixture(t, none)
	h.command("/plan add mod()")
	h.configChanged("plan")
	subs := h.link.CallsTo("turn.submit")
	if len(subs) != 1 || subs[0].Args[1] != "/plan add mod()" {
		t.Fatalf("submit = %+v", subs)
	}
	o, _ := subs[0].Args[2].(daemonlink.SubmitOptions)
	if o.Command == nil || o.Command.Name != "plan" || o.Command.Args != "add mod()" || o.Command.Prompt != "<local-command-stdout>Turned on plan mode</local-command-stdout>" {
		t.Fatalf("command %+v", o.Command)
	}
	// The output shows under the command line, as Claude Code shows it.
	commandTurn(h, "turn-1", "/plan add mod()", "plan", "add mod()", o.Command.Prompt, "Planning now.", 1)
	h.mustContain("❯ /plan add mod()", "⎿  Turned on plan mode", "Planning now.")
	h.lacks("local-command-stdout")
	k := planFixture(t, none)
	k.configChanged("plan")
	k.command("/plan more")
	if subs = k.link.CallsTo("turn.submit"); len(subs) != 1 {
		t.Fatalf("submit = %+v", subs)
	}
	if o, _ = subs[0].Args[2].(daemonlink.SubmitOptions); o.Command == nil || o.Command.Prompt != "<local-command-stdout>Already in plan mode.</local-command-stdout>" {
		t.Fatalf("command %+v", o.Command)
	}
}

// TestKeybindingsRecords: /keybindings' outcomes are Claude Code
// 2.1.337's records.
func TestKeybindingsRecords(t *testing.T) {
	syncExec(t)
	path := filepath.Join(t.TempDir(), "keybindings.json")
	t.Setenv("VISUAL", "true")
	f := cfgFixture(t, nil, withRecords(nil), recFeatures...)
	feature[keysState](f.m, "keys").path = path
	f.command("/keybindings")
	wantRecord(t, f, "keybindings", "", "Created "+path+" with template. Opened in your editor.", "", false)
	f.command("/keybindings")
	wantRecord(t, f, "keybindings", "", "Opened "+path+" in your editor.", "", false)
	t.Setenv("VISUAL", "false")
	f.command("/keybindings")
	var p recParams
	lastParams(t, f.link, "session.record_local_command", &p)
	if !strings.HasPrefix(p.out(), "Your keybindings are in "+path+". ") {
		t.Fatalf("editor error record %q", p.out())
	}
	feature[keysState](f.m, "keys").path = ""
	f.command("/keybindings")
	wantRecord(t, f, "keybindings", "", "Custom keybindings are turned off in this environment.", "", false)
}
