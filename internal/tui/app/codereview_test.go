package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

const reuseNotice = "Reusing low effort, the level you typed last time. Type a level like `/code-review high` to change it."

// codeReviewLink is a daemon with the bundled /code-review (alias
// /review) and /simplify (feature bundled_skills).
func codeReviewLink(t *testing.T, fork bool) *scriptLink {
	link := newScriptLink("commands", "skill_shell", "skill_fork", gateCommandInvocation, "local_commands", "bundled_skills", "turn_effort")
	link.on("commands.list", func(map[string]any) (any, error) {
		return map[string]any{"commands": []map[string]any{
			{"name": "code-review", "kind": "skill", "scope": "bundled", "source": "bundled", "aliases": []string{"review"},
				"description":      "Review the current diff, or a PR number/branch/path target, for correctness bugs",
				"menu_description": "Review the current diff or a PR for bugs", "argument_hint": "[low|medium|high|xhigh|max]"},
			{"name": "simplify", "kind": "skill", "scope": "bundled", "source": "bundled",
				"description": "Review the changed code for reuse", "menu_description": "Clean up the changed code without changing behavior"},
		}}, nil
	})
	link.on("commands.render", func(p map[string]any) (any, error) {
		if p["name"] != "code-review" {
			t.Errorf("commands.render name = %v", p["name"])
		}
		notice := ""
		if p["arguments"] == "" {
			notice = reuseNotice
		}
		if fork {
			return map[string]any{"name": "code-review", "fork": true, "effort": "low", "notice": notice}, nil
		}
		return map[string]any{"name": "code-review", "prompt": "REVIEW-PROMPT", "effort": "low", "notice": notice}, nil
	})
	return link
}

// TestCodeReviewMenuAndAlias: the "/" menu shows Claude Code's line for
// /code-review with its alias and no source label; /review runs it.
// The forked review is recorded as Claude Code's launch line, under the
// subagent's name, with the notice under the command line (TOOL-103,
// TOOL-105).
func TestCodeReviewMenuAndAlias(t *testing.T) {
	link := codeReviewLink(t, true)
	link.on("skills.run", func(p map[string]any) (any, error) {
		if p["name"] != "code-review" {
			t.Errorf("skills.run name = %v", p["name"])
		}
		return map[string]any{"name": "code-review-2", "child_session_id": "ses_child", "child_turn_id": "t1"}, nil
	})
	var rec map[string]any
	link.on("session.record_local_command", func(p map[string]any) (any, error) {
		rec = p
		return map[string]any{"item_id": "itm-rec"}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.typeText("/rev")
	// The name column is Claude Code's fixed width: the alias label is cut.
	f.has("/code-review (r", "Review the current diff or a PR for bugs")
	f.lacks("(bundled)")
	f.m.comp.SetValue("")

	f.typeText("/review")
	f.key("enter")
	if rec == nil || rec["command"] != "code-review" || rec["stdout"] != "Running in the background as @code-review-2" || rec["notice"] != reuseNotice {
		t.Fatalf("record = %v", rec)
	}
	f.has("❯ /code-review", "∷ Reusing low effort, the level you typed last time.", "Running in the background as @code-review-2")
}

// TestCodeReviewForegroundResult: when the review ran in the foreground
// (background tasks disabled) its result is the command's output.
func TestCodeReviewForegroundResult(t *testing.T) {
	link := codeReviewLink(t, true)
	link.on("skills.run", func(map[string]any) (any, error) {
		return map[string]any{"name": "code-review", "child_session_id": "ses_child", "result": "No issues found."}, nil
	})
	var rec map[string]any
	link.on("session.record_local_command", func(p map[string]any) (any, error) {
		rec = p
		return map[string]any{"item_id": "itm-rec"}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.typeText("/code-review low")
	f.key("enter")
	if rec == nil || rec["stdout"] != "No issues found." || rec["notice"] != nil {
		t.Fatalf("record = %v", rec)
	}
}

// TestCodeReviewInlineNotice: a review in the conversation
// (SXH_REPORT_FINDINGS) is a command turn that carries the notice; the
// transcript draws it under the command line (TOOL-101).
func TestCodeReviewInlineNotice(t *testing.T) {
	link := codeReviewLink(t, false)
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.typeText("/code-review")
	f.key("enter")
	calls := f.link.CallsTo("turn.submit")
	if len(calls) != 1 {
		t.Fatalf("turn.submit = %+v", calls)
	}
	o, _ := calls[0].Args[2].(daemonlink.SubmitOptions)
	if o.Command == nil || o.Command.Name != "code-review" || o.Command.Notice != reuseNotice || o.Effort != "low" {
		t.Fatalf("submit = %+v, command %+v", o, o.Command)
	}
	start := f.clock.Now()
	st := f.ev("turn.started", map[string]any{"turn_id": "turn-1"})
	st.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Input: "/code-review", Status: state.TurnRunning, StartedAt: &start, CreatedAt: start}
	user := f.ev("message.created", map[string]any{"item_id": "u1", "turn_id": "turn-1", "type": state.ItemUser})
	user.Item = item("u1", "turn-1", state.ItemUser, 1, map[string]any{"text": "/code-review", "slash_command": map[string]any{"name": "code-review"}, "notice": reuseNotice})
	f.emit(st, user)
	completeTurn(f, "turn-1")
	scr := f.screen()
	i, j := strings.Index(scr, "❯ /code-review"), strings.Index(scr, "∷ Reusing low effort")
	if i < 0 || j < i {
		t.Fatalf("screen:\n%s", scr)
	}
}

// TOOL-111: /security-review (Claude Code's built-in prompt command) is
// in the "/" menu with its description (golden) and runs in the
// conversation: commands.render runs its git commands, the prompt is the
// command turn's.
func TestSecurityReviewMenuAndRun(t *testing.T) {
	link := newScriptLink("commands", "skill_shell", "skill_fork", gateCommandInvocation, "local_commands", "bundled_skills", "turn_effort", gateCommandAllowedTools)
	link.on("commands.list", func(map[string]any) (any, error) {
		return map[string]any{"commands": []map[string]any{
			{"name": "security-review", "kind": "skill", "scope": "bundled", "source": "bundled",
				"description": "Complete a security review of the pending changes on the current branch"},
		}}, nil
	})
	var render map[string]any
	link.on("commands.render", func(p map[string]any) (any, error) {
		render = p
		return map[string]any{"name": "security-review", "prompt": "SECURITY-PROMPT", "allowed_tools": []string{"Bash(git diff *)", "Read"}}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.typeText("/secu")
	f.has("/security-review", "Complete a security review of the pending changes on")
	f.lacks("(bundled)")
	golden(t, "security-review-menu_"+fmt.Sprint(f.m.w)+"x"+fmt.Sprint(f.m.h)+".plain", f.screen())
	f.key("enter")
	if render == nil || render["name"] != "security-review" || render["run_shell"] != true {
		t.Fatalf("commands.render = %v", render)
	}
	calls := f.link.CallsTo("turn.submit")
	if len(calls) != 1 {
		t.Fatalf("turn.submit = %+v", calls)
	}
	o, _ := calls[0].Args[2].(daemonlink.SubmitOptions)
	// Its allowed tools hold while the turn runs (command_allowed_tools).
	if o.Command == nil || o.Command.Name != "security-review" || o.Command.Prompt != "SECURITY-PROMPT" ||
		strings.Join(o.Command.AllowedTools, ",") != "Bash(git diff *),Read" {
		t.Fatalf("submit = %+v, command %+v", o, o.Command)
	}
}
