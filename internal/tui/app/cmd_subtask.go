package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// /subtask <task> (Claude Code 2.1.337, a local command): a background
// fork subagent with the whole conversation takes the task; its result
// comes back as a task notification. sxh-daemon starts it (agent.fork,
// feature agent_fork, docs/protocol/agents.md). Replies are system
// lines:
//
//   - no task: "Usage: /subtask <task>"
//   - nothing to fork yet: "Can't start a subtask yet. Send a message first."
//   - started: "⑂ forked <name> (<last 4 characters of the agent id>)"
//   - refused by the daemon (a subagent limit): its reason.

// GateAgentFork opens agent.fork.
const GateAgentFork daemonlink.Gate = "agent_fork"

func init() {
	daemonlink.RegisterGate(GateAgentFork, []string{"agent.fork"})
	commands.Register(&commands.Command{
		Name: "subtask", ArgHint: "<task>", Description: "Send a subagent off with your full context; its result comes back here",
		Gate: string(GateAgentFork),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.runSubtask(strings.TrimSpace(args))
		},
	})
}

type subtaskResult struct {
	Started        bool   `json:"started"`
	Refused        string `json:"refused"`
	Name           string `json:"name"`
	ChildSessionID string `json:"child_session_id"`
}

func (m *Model) subtaskOut(args, text string) tea.Cmd {
	return m.record("subtask", args, text, recSystem, toastFallback(text, 6*time.Second))
}

func (m *Model) runSubtask(task string) tea.Cmd {
	if task == "" {
		return m.subtaskOut(task, "Usage: /subtask <task>")
	}
	return call(m, "agent.fork", map[string]any{"session_id": m.sid(), "task": task}, func(m *Model, r subtaskResult, err error) tea.Cmd {
		switch {
		case err != nil:
			return m.subtaskOut(task, "Couldn't start the subtask: "+errText(err))
		case r.Refused != "":
			return m.subtaskOut(task, r.Refused)
		case !r.Started:
			return m.subtaskOut(task, "Can't start a subtask yet. Send a message first.")
		}
		id := r.ChildSessionID
		if len(id) > 4 {
			id = id[len(id)-4:]
		}
		return m.subtaskOut(task, "⑂ forked "+r.Name+" ("+id+")")
	})
}
