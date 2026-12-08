package app

import (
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
