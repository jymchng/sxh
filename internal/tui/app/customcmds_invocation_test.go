package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// skillPrompt is what sxh-daemon renders for "/my-skill Blackbeard the
// Great" (commands.render {invocation: true}).
const skillPrompt = "Base directory for this skill: /home/dev/src/calc/.sxh/skills/my-skill\n\n# My Skill\n\nFollow these steps exactly:\n\n1. Reply with one short pirate greeting.\n2. Mention the target: Blackbeard the Great\n3. End the reply with the word SKILLMARK.\n"

// skillLink is a daemon with one skill and one custom command.
func skillLink(t *testing.T, features ...string) *scriptLink {
	link := newScriptLink(append([]string{"commands"}, features...)...)
	link.on("commands.list", func(map[string]any) (any, error) {
		return map[string]any{"commands": []map[string]any{
			{"name": "my-skill", "description": "Greets a target in pirate style", "kind": "skill", "scope": "project", "source": "project"},
			{"name": "x", "description": "Custom command x", "kind": "command", "scope": "project"},
		}}, nil
	})
	link.on("commands.render", func(p map[string]any) (any, error) {
		if want := link.Caps.Gate(gateCommandInvocation); (p["invocation"] == true) != want {
			t.Errorf("commands.render invocation = %v, want %v", p["invocation"], want)
		}
		if p["name"] == "x" {
			return map[string]any{"prompt": "Reply XMARK " + p["arguments"].(string) + "\n"}, nil
		}
		return map[string]any{"prompt": skillPrompt, "effort": "high"}, nil
	})
	return link
}

// commandTurn plays the events of a command turn the daemon started:
// the user_message with the command line, the hidden prompt and an
// answer.
func commandTurn(f *fixture, id, line, name, args, prompt, answer string, seq int64) {
	start := f.clock.Now()
	st := f.ev("turn.started", map[string]any{"turn_id": id})
	st.Turn = &state.Turn{ID: id, SessionID: "ses-1", Input: line, Status: state.TurnRunning, StartedAt: &start, CreatedAt: start,
		Metadata: map[string]string{"command_name": name, "command_args": args}}
	user := f.ev("message.created", map[string]any{"item_id": id + "-u", "turn_id": id, "type": state.ItemUser})
	user.Item = item(id+"-u", id, state.ItemUser, seq, map[string]any{"text": line, "slash_command": map[string]any{"name": name, "args": args}})
	body := f.ev("message.created", map[string]any{"item_id": id + "-c", "turn_id": id, "type": itemContext})
	body.Item = item(id+"-c", id, itemContext, seq+1, map[string]any{"text": prompt, "source": "command"})
	reply := f.ev("message.created", map[string]any{"item_id": id + "-a", "turn_id": id, "type": state.ItemAssistant})
	reply.Item = item(id+"-a", id, state.ItemAssistant, seq+2, map[string]any{"text": answer})
	f.emit(st, user, body, reply)
	completeTurn(f, id)
}

// TestSkillInvocationIsACommandTurn: running a skill as "/my-skill
// args" submits a command turn: the turn's input is the line the user
// typed, the rendered SKILL.md travels as the command's prompt, and the
// transcript shows the command line only, in the detailed view too
// (CMD-57; Claude Code 2.1.337, docs/cc-parity/skill-invocation.md).
func TestSkillInvocationIsACommandTurn(t *testing.T) {
	link := skillLink(t, gateCommandInvocation, "turn_effort")
	f := newFixtureWith(t, fixtureOpts{link: link})

	f.typeText("/my-skill Blackbeard the Great")
	f.key("enter")
	calls := f.link.CallsTo("turn.submit")
	if len(calls) != 1 || calls[0].Args[1] != "/my-skill Blackbeard the Great" {
		t.Fatalf("turn.submit = %+v", calls)
	}
	o, _ := calls[0].Args[2].(daemonlink.SubmitOptions)
	if o.Command == nil || o.Command.Name != "my-skill" || o.Command.Args != "Blackbeard the Great" || o.Command.Prompt != skillPrompt {
		t.Fatalf("submit command = %+v", o.Command)
	}
	if o.Effort != "high" {
		t.Fatalf("the skill's effort was not sent: %+v", o)
	}
	// While the turn is on its way the prompt row is the command line.
	f.has("/my-skill Blackbeard the Great")
	f.lacks("Base directory for this skill")

	commandTurn(f, "turn-1", "/my-skill Blackbeard the Great", "my-skill", "Blackbeard the Great", skillPrompt, "Arrr, greetings to Blackbeard the Great! SKILLMARK", 1)
	f.has("❯ /my-skill Blackbeard the Great")
	f.has("Arrr, greetings to Blackbeard the Great! SKILLMARK")
	for _, hidden := range []string{"Base directory for this skill", "My Skill", "Follow these steps"} {
		f.lacks(hidden)
	}

	// A custom command without arguments: "/x", no prompt in sight.
	f.typeText("/x")
	f.key("enter")
	calls = f.link.CallsTo("turn.submit")
	o, _ = calls[len(calls)-1].Args[2].(daemonlink.SubmitOptions)
	if calls[len(calls)-1].Args[1] != "/x" || o.Command == nil || o.Command.Name != "x" || o.Command.Args != "" || o.Command.Prompt != "Reply XMARK \n" {
		t.Fatalf("turn.submit of /x = %+v, command %+v", calls[len(calls)-1], o.Command)
	}
	if o.Effort != "" {
		t.Fatalf("the skill's effort leaked into /x: %+v", o)
	}

	// A plain prompt after it carries no command.
	f.m.pending = nil // the /x turn is over
	f.typeText("plain prompt")
	f.key("enter")
	calls = f.link.CallsTo("turn.submit")
	if len(calls) != 3 || calls[2].Args[1] != "plain prompt" {
		t.Fatalf("turn.submit calls = %+v", calls)
	}
	if o, _ := calls[len(calls)-1].Args[2].(daemonlink.SubmitOptions); o.Command != nil {
		t.Fatalf("a plain prompt was sent as a command: %+v", o.Command)
	}
}

// TestSkillInvocationHistory: Up brings back the command line the user
// typed, not the skill's prompt.
func TestSkillInvocationHistory(t *testing.T) {
	f := newFixtureWith(t, fixtureOpts{link: skillLink(t, gateCommandInvocation)})
	f.typeText("/my-skill Blackbeard the Great")
	f.key("enter")
	commandTurn(f, "turn-1", "/my-skill Blackbeard the Great", "my-skill", "Blackbeard the Great", skillPrompt, "Arrr", 1)
	f.key("up")
	if got := f.m.comp.Value(); got != "/my-skill Blackbeard the Great" {
		t.Fatalf("history gave %q", got)
	}
}

// TestSkillInvocationOlderDaemon: without command_invocation the
// rendered prompt is sent as the turn's input, as before.
func TestSkillInvocationOlderDaemon(t *testing.T) {
	link := skillLink(t)
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.typeText("/my-skill Blackbeard the Great")
	f.key("enter")
	calls := f.link.CallsTo("turn.submit")
	if len(calls) != 1 || calls[0].Args[1] != skillPrompt {
		t.Fatalf("turn.submit = %+v", calls)
	}
	if o, _ := calls[0].Args[2].(daemonlink.SubmitOptions); o.Command != nil {
		t.Fatalf("command sent to a daemon without the feature: %+v", o.Command)
	}
}

// TestSkillInvocationQueuedWhileBusy: a skill typed while a turn runs
// waits in the queue as its command line and is rendered and sent as a
// command turn when the turn has ended (CMD-58).
func TestSkillInvocationQueuedWhileBusy(t *testing.T) {
	link := skillLink(t, gateCommandInvocation, "turn_queue", "queue_mid_turn")
	f := newFixtureWith(t, fixtureOpts{link: link})
	startTurn(f, "turn-1", "write an essay", 1)

	f.typeText("/my-skill Queued Quentin")
	f.key("enter")
	if n := len(f.link.CallsTo("turn.submit")); n != 0 {
		t.Fatalf("the skill was submitted while the turn ran: %d", n)
	}
	if n := len(link.callsTo("commands.render")); n != 0 {
		t.Fatalf("the skill was rendered before its turn: %d", n)
	}
	f.has("❯ /my-skill Queued Quentin")
	f.lacks("Base directory for this skill")

	completeTurn(f, "turn-1")
	calls := f.link.CallsTo("turn.submit")
	if len(calls) != 1 || calls[0].Args[1] != "/my-skill Queued Quentin" {
		t.Fatalf("turn.submit after the turn = %+v", calls)
	}
	o, _ := calls[0].Args[2].(daemonlink.SubmitOptions)
	if o.Command == nil || o.Command.Name != "my-skill" || o.Command.Args != "Queued Quentin" {
		t.Fatalf("submit command = %+v", o.Command)
	}
}

// TestSkillInvocationResumed: a session attached later (a resume, or
// another client) draws a stored command turn the same way: the command
// line, never the prompt.
func TestSkillInvocationResumed(t *testing.T) {
	f := newFixtureWith(t, fixtureOpts{link: skillLink(t, gateCommandInvocation)})
	commandTurn(f, "turn-1", "/my-skill", "my-skill", "", skillPrompt, "Ahoy there! SKILLMARK", 1)
	commandTurn(f, "turn-2", "/x `banana` split", "x", "`banana` split", "Reply XMARK `banana` split\n", "XMARK banana split", 4)
	f.has("❯ /my-skill")
	f.has("❯ /x `banana` split")
	f.lacks("Base directory for this skill")
	f.lacks("Reply XMARK")
	if strings.Count(f.screen(), "❯ /") != 2 {
		t.Fatalf("screen:\n%s", f.screen())
	}
	// Ctrl+O (the detailed transcript) does not show the prompts either.
	f.key("ctrl+o")
	f.has("❯ /my-skill", "❯ /x `banana` split")
	f.lacks("Base directory for this skill")
	f.lacks("Follow these steps")
	f.lacks("Reply XMARK")
}

func skillGoldenFixture(t *testing.T) *fixture {
	return newFixtureWith(t, fixtureOpts{link: skillLink(t, gateCommandInvocation)})
}

// TestGoldenSkillInvocation: the transcript after "/my-skill Blackbeard
// the Great", "/my-skill" and "/x banana split".
func TestGoldenSkillInvocation(t *testing.T) {
	goldens(t, "skill-invocation", skillGoldenFixture, func(f *fixture) {
		commandTurn(f, "turn-1", "/my-skill Blackbeard the Great", "my-skill", "Blackbeard the Great", skillPrompt, "Arrr, greetings to Blackbeard the Great! SKILLMARK", 1)
		commandTurn(f, "turn-2", "/my-skill", "my-skill", "", skillPrompt, "Ahoy there! SKILLMARK", 4)
		commandTurn(f, "turn-3", "/x banana split", "x", "banana split", "Reply XMARK banana split\n", "XMARK banana split", 7)
	})
}

// TestForkedSkillRecord: a "context: fork" skill keeps its command line
// and Claude Code's launch line in the conversation (CMD-59).
func TestForkedSkillRecord(t *testing.T) {
	link := newScriptLink("commands", "skill_shell", "skill_fork", gateCommandInvocation, "local_commands", gateLocalCommandMeta)
	link.on("commands.list", func(map[string]any) (any, error) {
		return map[string]any{"commands": []map[string]any{{"name": "research", "description": "Research in a subagent", "kind": "skill"}}}, nil
	})
	link.on("commands.render", func(map[string]any) (any, error) { return map[string]any{"fork": true}, nil })
	link.on("skills.run", func(map[string]any) (any, error) {
		return map[string]any{"name": "research", "child_session_id": "ses_child", "child_turn_id": "t1"}, nil
	})
	var rec map[string]any
	link.on("session.record_local_command", func(p map[string]any) (any, error) {
		rec = p
		return map[string]any{"item_id": "itm-rec"}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.typeText("/research tea")
	f.key("enter")
	if rec == nil || rec["command"] != "research" || rec["args"] != "tea" || rec["stdout"] != "Running in the background as @research" {
		t.Fatalf("record = %v", rec)
	}
	// The model reads Claude Code's launch record.
	if want := `[<forked-skill-launch>{"agentId":"ses_child","skillName":"research","description":"/research tea"}</forked-skill-launch>]`; fmt.Sprint(rec["meta"]) != want {
		t.Fatalf("meta = %q", rec["meta"])
	}
	if n := len(f.link.CallsTo("turn.submit")); n != 0 {
		t.Fatalf("the forked skill was submitted as a turn: %d", n)
	}
	f.has("❯ /research tea", "Running in the background as @research")
}

// TestSkillMenuEnterAndTab: the menu row of a skill reads like Claude
// Code's ("/my-skill  description (project)"); Tab completes the name
// and runs nothing; Enter on a partly typed name runs the highlighted
// skill at once, without arguments.
func TestSkillMenuEnterAndTab(t *testing.T) {
	f := newFixtureWith(t, fixtureOpts{link: skillLink(t, gateCommandInvocation)})
	f.typeText("/my-sk")
	f.has("/my-skill", "Greets a target in pirate style (project)")
	f.key("tab")
	if v := f.m.comp.Value(); v != "/my-skill " || len(f.link.CallsTo("turn.submit")) != 0 {
		t.Fatalf("tab: value %q, submits %d", v, len(f.link.CallsTo("turn.submit")))
	}
	f.m.comp.SetValue("")
	f.typeText("/my-sk")
	f.key("enter")
	calls := f.link.CallsTo("turn.submit")
	if len(calls) != 1 || calls[0].Args[1] != "/my-skill" {
		t.Fatalf("enter on the menu row: %+v", calls)
	}
	if o, _ := calls[0].Args[2].(daemonlink.SubmitOptions); o.Command == nil || o.Command.Name != "my-skill" || o.Command.Args != "" {
		t.Fatalf("submit command = %+v", o.Command)
	}
}

// TestInitIsACommandTurn: /init keeps "❯ /init" in the conversation; its
// prompt goes to the model only.
func TestInitIsACommandTurn(t *testing.T) {
	link := newScriptLink("instructions", gateCommandInvocation)
	link.on("instructions.init_prompt", func(map[string]any) (any, error) {
		return map[string]any{"prompt": "INIT-PROMPT: write AGENTS.md", "target": "AGENTS.md"}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})
	if !f.m.gate(string(daemonlink.GateInitPrompt)) {
		t.Skip("the fake daemon does not offer /init")
	}
	f.typeText("/init")
	f.key("enter")
	calls := f.link.CallsTo("turn.submit")
	if len(calls) != 1 || calls[0].Args[1] != "/init" {
		t.Fatalf("turn.submit = %+v", calls)
	}
	if o, _ := calls[0].Args[2].(daemonlink.SubmitOptions); o.Command == nil || o.Command.Name != "init" || o.Command.Prompt != "INIT-PROMPT: write AGENTS.md" {
		t.Fatalf("submit command = %+v", o.Command)
	}
}

// TestStackedSkills (EXT-06, CMD-48): "/x /my-skill text" asks the
// daemon for the stack and submits one command turn: the line as typed,
// the trailing text as the arguments, the stacked command's prompt, the
// last effort, and Claude Code's warning under the line.
func TestStackedSkills(t *testing.T) {
	link := skillLink(t, gateCommandInvocation, gateCommandStack, "turn_effort")
	link.on("commands.render", func(p map[string]any) (any, error) {
		if p["stack"] != true || p["name"] != "x" || p["arguments"] != "/my-skill Blackbeard" {
			t.Errorf("commands.render params = %v", p)
		}
		return map[string]any{"prompt": "Reply XMARK Blackbeard\n", "arguments": "Blackbeard",
			"stacked":        []map[string]any{{"name": "my-skill", "prompt": skillPrompt, "effort": "high"}},
			"stack_warnings": []string{"Stacked skill /gone failed to load: boom"}}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.typeText("/x /my-skill Blackbeard")
	f.key("enter")
	calls := f.link.CallsTo("turn.submit")
	if len(calls) != 1 || calls[0].Args[1] != "/x /my-skill Blackbeard" {
		t.Fatalf("turn.submit = %+v", calls)
	}
	o, _ := calls[0].Args[2].(daemonlink.SubmitOptions)
	c := o.Command
	if c == nil || c.Name != "x" || c.Args != "Blackbeard" || c.Prompt != "Reply XMARK Blackbeard\n" ||
		len(c.Stacked) != 1 || c.Stacked[0].Name != "my-skill" || c.Stacked[0].Prompt != skillPrompt ||
		c.Notice != "Stacked skill /gone failed to load: boom" || o.Effort != "high" {
		t.Fatalf("submit command = %+v effort %q", c, o.Effort)
	}

	// Without a stack in the arguments nothing is asked for.
	link2 := skillLink(t, gateCommandInvocation, gateCommandStack)
	link2.on("commands.render", func(p map[string]any) (any, error) {
		if _, set := p["stack"]; set {
			t.Errorf("stack asked for plain arguments: %v", p)
		}
		return map[string]any{"prompt": "Reply XMARK\n"}, nil
	})
	g := newFixtureWith(t, fixtureOpts{link: link2})
	g.typeText("/x plain /my-skill")
	g.key("enter")
	if calls := g.link.CallsTo("turn.submit"); len(calls) != 1 {
		t.Fatalf("turn.submit = %+v", calls)
	}
}
