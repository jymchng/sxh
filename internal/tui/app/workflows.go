package app

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Dynamic workflows (Claude Code 2.1.337's Workflow tool; WF-13..WF-16):
// the Workflow tool row, the /workflows dialog and its stop and save
// intents, seeding the mirror from workflow.list on attach.

// GateWorkflows is the daemon's workflow surface (feature "workflows").
const GateWorkflows daemonlink.Gate = "workflows"

func init() {
	daemonlink.RegisterGate(GateWorkflows, []string{"workflow.list", "workflow.get", "workflow.stop"}, "workflows")
	RegisterAttachHook(seedWorkflows)
	commands.Register(&commands.Command{
		Name: "workflows", Description: "Browse running and completed workflows",
		Gate: string(GateWorkflows),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := h.(host).m
			return tea.Batch(seedWorkflows(m), m.Push(dialogs.NewWorkflows()))
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case dialogs.WorkflowStopIntent, dialogs.WorkflowSaveIntent, dialogs.WorkflowPauseIntent,
			dialogs.WorkflowResumeIntent, dialogs.WorkflowAgentIntent:
			return handleWorkflowIntent
		case dialogs.TaskOpenWorkflowIntent:
			// A workflow's row of the Background dialog: its panel, and
			// back (Claude Code 2.1.358: `esc to go back`).
			return func(m *Model, msg tea.Msg) tea.Cmd {
				m.dlg.Remove(dialogs.TasksID)
				return tea.Batch(seedWorkflows(m), m.Push(dialogs.NewWorkflowsRun(msg.(dialogs.TaskOpenWorkflowIntent).TaskID)))
			}
		case dialogs.WorkflowBackToTasksMsg:
			return func(m *Model, _ tea.Msg) tea.Cmd { return m.Push(m.newTasks()) }
		}
		return nil
	})
	transcript.RegisterTool("Workflow", transcript.ToolRenderer{
		Title: "Workflow",
		Arg:   workflowArg,
		Body:  workflowRows,
		Denied: func(call, result *state.Item, c transcript.RenderCtx) []string {
			return wfElbow(c, "Dynamic workflow cancelled")
		},
	})
}

// seedWorkflows loads the session's runs (workflow.list).
func seedWorkflows(m *Model) tea.Cmd {
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	if sid == "" || !m.gate(string(GateWorkflows)) {
		return nil
	}
	return freshAsync(m, state.LiveWorkflows, func() func(*Model) tea.Cmd {
		var r struct {
			Workflows []state.Workflow `json:"workflows"`
		}
		if err := callInto(link, ctx, "workflow.list", map[string]any{"session_id": sid}, &r); err != nil {
			return nil
		}
		return func(m *Model) tea.Cmd { m.s.SeedWorkflows(r.Workflows); return nil }
	}, seedWorkflows)
}

func handleWorkflowIntent(m *Model, msg tea.Msg) tea.Cmd {
	switch v := msg.(type) {
	case dialogs.WorkflowStopIntent:
		return call(m, "workflow.stop", map[string]any{"task_id": v.TaskID}, func(m *Model, _ json.RawMessage, err error) tea.Cmd {
			if err != nil {
				m.toasts.Show("workflow.stop failed: "+rpcErrText(err), m.now, 0)
			}
			return seedWorkflows(m)
		})
	case dialogs.WorkflowPauseIntent:
		return call(m, "workflow.pause", map[string]any{"task_id": v.TaskID}, func(m *Model, _ json.RawMessage, err error) tea.Cmd {
			if err != nil {
				m.toasts.Show("workflow.pause failed: "+rpcErrText(err), m.now, 0)
			}
			return seedWorkflows(m)
		})
	case dialogs.WorkflowResumeIntent:
		return call(m, "workflow.resume", map[string]any{"task_id": v.TaskID}, func(m *Model, _ json.RawMessage, err error) tea.Cmd {
			if err != nil {
				m.toasts.Show("workflow.resume failed: "+rpcErrText(err), m.now, 0)
			} else {
				// Claude Code 2.1.346's row after p.
				m.toasts.Show("Workflow resume queued", m.now, 0)
			}
			return nil
		})
	case dialogs.WorkflowAgentIntent:
		method := "workflow.agent.skip"
		if v.Retry {
			method = "workflow.agent.retry"
		}
		return call(m, method, map[string]any{"task_id": v.TaskID, "agent_id": v.AgentID}, func(m *Model, _ json.RawMessage, err error) tea.Cmd {
			if err != nil {
				m.toasts.Show(method+" failed: "+rpcErrText(err), m.now, 0)
			}
			return nil
		})
	case dialogs.WorkflowSaveIntent:
		p := map[string]any{"task_id": v.TaskID, "name": v.Name, "scope": v.Scope, "overwrite": v.Overwrite}
		return call(m, "workflow.save", p, func(m *Model, r struct {
			Name string `json:"name"`
			Path string `json:"path"`
		}, err error) tea.Cmd {
			d, ok := m.dlg.Get(dialogs.WorkflowsID).(*dialogs.Workflows)
			if !ok {
				return nil
			}
			res := dialogs.WorkflowSaveResult{Name: r.Name, Path: r.Path}
			if err != nil {
				var re *daemonlink.RPCError
				if errors.As(err, &re) {
					if data, _ := re.Data.(map[string]any); data["reason"] == "exists" {
						res.Exists, _ = data["path"].(string)
					}
				}
				if res.Exists == "" {
					res.Err = rpcErrText(err)
				}
			}
			return d.SaveDone(res)
		})
	}
	return nil
}

// workflowArg is Claude Code's renderToolUseMessage: the script's
// description, the script file's name, or the named workflow.
func workflowArg(a json.RawMessage) string {
	var in struct {
		Script     string `json:"script"`
		ScriptPath string `json:"scriptPath"`
		Name       string `json:"name"`
	}
	_ = json.Unmarshal(a, &in)
	return WorkflowArgText(in.Script, in.ScriptPath, in.Name)
}

// WorkflowArgText is the text in "Workflow(…)".
func WorkflowArgText(script, scriptPath, name string) string {
	desc := func(s string) string {
		if d := metaDescription(s); d != "" {
			return d
		}
		for _, l := range strings.Split(s, "\n") {
			if strings.TrimSpace(l) != "" {
				return l
			}
		}
		return ""
	}
	switch {
	case scriptPath != "":
		base := scriptPath
		if i := strings.LastIndexAny(base, `/\`); i >= 0 {
			base = base[i+1:]
		}
		if script == "" {
			return base
		}
		return base + " · " + desc(script)
	case name != "":
		if script == "" {
			return "dynamic workflow: " + name
		}
		return "dynamic workflow: " + name + " · " + desc(script)
	}
	return desc(script)
}

// metaDescription reads meta.description from a script without a JS
// parser: the first description: '…' or "…" literal.
func metaDescription(s string) string {
	i := strings.Index(s, "meta")
	if i < 0 {
		return ""
	}
	s = s[i:]
	j := strings.Index(s, "description")
	if j < 0 {
		return ""
	}
	s = strings.TrimLeft(s[j+len("description"):], " \t\"'")
	if !strings.HasPrefix(s, ":") {
		return ""
	}
	s = strings.TrimLeft(s[1:], " \t\r\n")
	if s == "" || (s[0] != '\'' && s[0] != '"' && s[0] != '`') {
		return ""
	}
	q := s[0]
	var b strings.Builder
	for k := 1; k < len(s); k++ {
		switch c := s[k]; {
		case c == '\\' && k+1 < len(s):
			k++
			b.WriteByte(s[k])
		case c == q:
			return b.String()
		default:
			b.WriteByte(c)
		}
	}
	return ""
}

func wfElbow(c transcript.RenderCtx, text string) []string {
	g := c.O.Glyphs.Gutter
	lead := "  " + c.O.Theme.Render(theme.Subtle, g) + strings.Repeat(" ", max(transcript.ResultIndent-2-term.Width(g), 1))
	return []string{term.TruncateWith(lead+text, c.W, c.O.Glyphs.Ellipsis)}
}

// workflowRows is Claude Code's renderToolResultMessage for Workflow.
func workflowRows(call, result *state.Item, c transcript.RenderCtx) []string {
	th, g := c.O.Theme, c.O.Glyphs
	var res struct {
		Output  string         `json:"output"`
		IsError bool           `json:"is_error"`
		Data    map[string]any `json:"data"`
		// The size guideline the run started under, and whether
		// nothing set it (docs/protocol/turns.md, tool_result).
		Size        string `json:"size_guideline"`
		SizeDefault bool   `json:"size_default"`
	}
	if result != nil {
		_ = json.Unmarshal(result.Content, &res)
	}
	taskID, _ := res.Data["task_id"].(string)
	var w *state.Workflow
	if taskID != "" {
		w = c.S.Workflow(taskID)
	}
	if w == nil {
		callID, _, _ := call.ToolCall()
		w = c.S.WorkflowForCall(callID)
	}
	if w == nil {
		if taskID == "" {
			return nil
		}
		return wfElbow(c, th.Render(theme.Suggestion, "/workflows")+th.Render(theme.Subtle, " to view dynamic workflow runs, or resume one that ended early"))
	}
	if !w.Running() {
		icon, tok, word := g.Check, theme.Success, "Completed"
		switch w.Status {
		case "failed":
			icon, tok, word = g.Cross, theme.Error, "Failed"
		case "killed":
			icon, tok, word = g.Cross, theme.Error, "Stopped"
		}
		line := th.Render(tok, icon) + " " + word
		if d := w.Elapsed(time.Now()); d > 0 {
			line += " in " + anim.FormatElapsed(d)
		}
		if w.AgentCount > 0 {
			line += " · " + itoaW(w.AgentCount) + " " + pluralW(w.AgentCount, "agent")
		}
		if w.Tokens > 0 {
			line += " · " + anim.FormatTokens(w.Tokens) + " tokens"
		}
		if (w.Status == "failed" || w.Status == "killed") && w.ScriptPath != "" && w.RunID != "" {
			// Claude Code 2.1.346: a run that ended early can be resumed.
			line += " · finished work saved · " + th.Render(theme.Suggestion, "/workflows") + " to resume"
		}
		return wfElbow(c, line)
	}
	line := th.Render(theme.Subtle, "Running in background · ") + th.Render(theme.Suggestion, "/workflows") + th.Render(theme.Subtle, " to monitor and save")
	if size := res.Size; size != "" && size != "unrestricted" {
		if res.SizeDefault {
			line += th.Render(theme.Subtle, " · "+size+" size (") + th.Render(theme.Suggestion, "/config") + th.Render(theme.Subtle, ")")
		}
	}
	return wfElbow(c, line)
}

func itoaW(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func pluralW(n int, w string) string {
	if n == 1 {
		return w
	}
	return w + "s"
}
