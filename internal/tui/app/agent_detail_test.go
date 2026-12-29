package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// isolatedAgent: one running background agent isolated in a worktree,
// with two tool calls.
func isolatedAgent(f *fixture) {
	startTurn(f, "turn-1", "Fix the parser in a worktree", 1)
	toolCall(f, "turn-1", "it-2", "c1", "Agent", map[string]any{"description": "Long job", "run_in_background": true, "isolation": "worktree",
		"prompt": "Run the Bash command `python3 -c \"import time; time.sleep(280)\"` in the foreground with timeout 300000, then reply done. Do not run it in the background. Then say which files changed. And a third line that the detail leaves out because Claude Code cuts the prompt after two lines of text."}, 2)
	f.emit(f.ev("subagent.started", map[string]any{"child_session_id": "ses-c1", "call_id": "c1", "turn_id": "turn-1", "description": "Long job",
		"subagent_type": "general-purpose", "background": true, "model": "gpt-6-luna", "depth": 1, "run": 1,
		"prompt":          "Run the Bash command `python3 -c \"import time; time.sleep(280)\"` in the foreground with timeout 300000, then reply done. Do not run it in the background. Then say which files changed. And a third line that the detail leaves out because Claude Code cuts the prompt after two lines of text.",
		"worktree_branch": "worktree-agent-1a2b3c4d", "worktree_path": "/src/calc/.sxh-worktrees/agent-1a2b3c4d"}))
	toolResult(f, "turn-1", "it-3", "c1", "started", map[string]any{"child_session_id": "ses-c1", "status": "running", "background": true}, 3)
	f.emit(f.eph("subagent.progress", map[string]any{"child_session_id": "ses-c1", "activity": "running Read", "tool": "Read", "phase": "tool_call",
		"call_id": "k1", "tool_use": "Read(parser.go)", "tokens": 22500}))
	f.emit(f.eph("subagent.progress", map[string]any{"child_session_id": "ses-c1", "activity": "running Bash", "tool": "Bash", "phase": "tool_call",
		"call_id": "k2", "tool_use": "Bash(python3 -c \"import time; time.sleep(280)\")", "command": "python3 -c \"import time; time.sleep(280)\"", "tokens": 22500}))
	// The same call again (its output): no second Progress row.
	f.emit(f.eph("subagent.progress", map[string]any{"child_session_id": "ses-c1", "activity": "running Bash", "tool": "Bash", "phase": "tool_output", "tokens": 22500}))
}

// AGENT-09, Claude Code 2.1.339 (live capture 2026-12-09): /tasks with
// one running agent opens its detail: title, stats, Progress with the
// newest call marked `›`, Prompt in two lines, and the footer; the
// branch of an isolated agent is sxh's addition (AGENT-15).
func TestAgentDetailAsClaudeCode(t *testing.T) {
	f := tui5Fixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	isolatedAgent(f)
	f.advance(32e9)
	f.typeText("/tasks")
	f.key("enter")
	scr := f.screen()
	for _, want := range []string{
		"  Long job\n",
		"  general-purpose · 32s · 22.5k tokens · 2 tools · gpt-6-luna · worktree-agent-1a2b3c4d\n",
		"  Progress\n    Read(parser.go)\n  › Bash(python3 -c \"import time; time.sleep(280)\")\n",
		"  Prompt\n  Run the Bash command",
		"  ← to go back · x to stop · f to foreground · enter/space to close · esc to close",
	} {
		if !strings.Contains(scr, want) {
			t.Fatalf("missing %q in\n%s", want, scr)
		}
	}
	for _, gone := range []string{"Status:", "Activity:", "enter to view transcript", "cuts the prompt", "stop all agents"} {
		if strings.Contains(scr, gone) {
			t.Fatalf("unexpected %q in\n%s", gone, scr)
		}
	}
	// ← goes back to the list: `running · <model>`.
	f.key("left")
	f.has("Background agents", "running · gpt-6-luna")
	f.lacks("started 32s ago")
	// Enter opens the detail; Enter closes the dialog (Claude Code:
	// enter/space to close).
	f.key("enter")
	f.has("f to foreground")
	f.key("enter")
	if strings.Contains(f.screen(), "f to foreground") || f.m.s.ID() != "ses-1" {
		t.Fatalf("Enter did not close the detail:\n%s", f.screen())
	}
	// The branch is under the running row and in the panel too.
	f.has("worktree-agent-1a2b3c4d")
}

// AGENT-07: x on an agent whose worktree holds work asks first.
func TestStopAgentWithDirtyWorktreeAsks(t *testing.T) {
	f := tui5Fixture(t, append(append([]string{}, tui5Features...), "agent_worktree")...)
	dirty := true
	f.route(router{
		"agent.worktree": func(p map[string]any) (any, error) {
			if !dirty {
				return map[string]any{"session_id": p["session_id"], "isolated": true, "exists": true, "files": 0, "commits": 0}, nil
			}
			return map[string]any{"session_id": p["session_id"], "isolated": true, "exists": true, "files": 2, "commits": 1}, nil
		},
		"agent.cancel": okv(map[string]any{"cancelled": true}),
		"session.tree": okv(map[string]any{"root": map[string]any{"session_id": "ses-1"}}),
	})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	isolatedAgent(f)
	f.typeText("/tasks")
	f.key("enter")
	f.key("x")
	f.has("Stop this agent?", "Its worktree holds 2 uncommitted files and 1 commit on worktree-agent-1a2b3c4d; the worktree is kept.", "❯ No, keep running", "Yes, stop")
	f.key("enter") // No
	if n := len(f.link.CallsTo("agent.cancel")); n != 0 {
		t.Fatalf("stopped without a yes (%d)", n)
	}
	f.advance(6e9)
	f.key("x")
	f.key("down")
	f.key("enter")
	if n := len(f.link.CallsTo("agent.cancel")); n != 1 {
		t.Fatalf("agent.cancel calls: %d\n%s", n, f.screen())
	}
	// The stop closed the dialog (Claude Code 2.1.358).
	f.lacks("esc to close")
	// A clean worktree: no question.
	dirty = false
	f.advance(6e9)
	f.typeText("/tasks")
	f.key("enter")
	f.key("x")
	if n := len(f.link.CallsTo("agent.cancel")); n != 2 {
		t.Fatalf("clean worktree: agent.cancel calls %d\n%s", n, f.screen())
	}
}
