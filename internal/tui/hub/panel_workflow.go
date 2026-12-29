package hub

import (
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// A dynamic workflow has one row in the panel below the prompt, in
// place of its agents' rows (Claude Code 2.1.358, live, captures
// cc-2.1.358/terminal-5 panel-*):
//
//	  ● main
//	  ◯ general-purpose  Slow helper                              8s
//	  ◯ ztuwf            ▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱  0/1 · 8s
//
// The row stays when the run is over (`◯ ztuwf  ▰▰▰▰▰▰▰▰▰▰▰▰▰▰▰▰▰▰▰▰
// 1/1 · 1m41s · ↓ 101 tokens`, the glyph green) until Enter opened the
// run's panel or x cleared it; a panel of such rows alone has no `main`
// row. The row is a state.Subagent that stands for the run, like the
// fold row: not an agent.

// workflowRowPrefix starts the ChildID of a workflow's row.
const workflowRowPrefix = "\x00workflow:"

// WorkflowAgentType is the type of the agents a workflow starts.
const WorkflowAgentType = "workflow-subagent"

// workflowBarCells is the width of the row's progress bar.
const workflowBarCells = 20

// WorkflowRow is the panel row of a run.
func WorkflowRow(w *state.Workflow) *state.Subagent {
	a := &state.Subagent{ChildID: workflowRowPrefix + w.TaskID, Type: nonEmpty(w.Name, "workflow"), Status: state.AgentRunning, StartedAt: w.StartedAt}
	if !w.Running() {
		a.Status = state.AgentCompleted
	}
	done, total := 0, 0
	for _, r := range w.Agents() {
		total++
		if r.State == "done" {
			done++
		}
	}
	total = max(total, w.AgentCount)
	// Done and Total ride in fields a row of this kind does not use.
	a.Run, a.Queued = done, total
	a.Tokens = w.Tokens
	a.DurationMs = w.Elapsed(time.Now()).Milliseconds()
	return a
}

// IsWorkflowRow reports a workflow's row.
func IsWorkflowRow(a *state.Subagent) bool {
	return a != nil && strings.HasPrefix(a.ChildID, workflowRowPrefix)
}

// WorkflowRowTask is the task id of the run a row stands for.
func WorkflowRowTask(a *state.Subagent) string {
	if !IsWorkflowRow(a) {
		return ""
	}
	return strings.TrimPrefix(a.ChildID, workflowRowPrefix)
}

// OnlyWorkflowRows reports a panel of workflow rows alone, which has no
// `main` row while main is shown.
func OnlyWorkflowRows(rows []*state.Subagent, viewing string) bool {
	if viewing != "" || len(rows) == 0 {
		return false
	}
	for _, a := range rows {
		if !IsWorkflowRow(a) {
			return false
		}
	}
	return true
}

// workflowRowCells are the bar and the count of a workflow's row:
// `▱▱▱…  0/1 · 8s`, with `· ↓ 101 tokens` once tokens were counted.
func workflowRowCells(env dialogs.Env, a *state.Subagent, selected bool) string {
	th, g := env.Theme, env.Glyphs
	done, total := a.Run, a.Queued
	filled := 0
	if total > 0 {
		filled = min(workflowBarCells*done/total, workflowBarCells)
	}
	if !a.Live() {
		filled = workflowBarCells
	}
	bar := strings.Repeat("▰", filled) + th.Render(theme.Subtle, strings.Repeat("▱", workflowBarCells-filled))
	d := time.Duration(a.DurationMs) * time.Millisecond
	if a.Live() && !a.StartedAt.IsZero() {
		d = max(env.Now.Sub(a.StartedAt), 0)
	}
	stat := itoa(done) + "/" + itoa(total) + " " + g.Sep + " " + strings.ReplaceAll(anim.FormatElapsed(d.Truncate(time.Second)), " ", "")
	if a.Tokens > 0 {
		stat += " " + g.Sep + " " + g.Down + " " + anim.FormatTokens(a.Tokens) + " tokens"
	}
	if !selected {
		stat = th.Render(theme.Subtle, stat)
	}
	return bar + "  " + stat
}

// workflowRowLine draws a workflow's row: the glyph (green once the run
// is over) and the name in the name column, then the bar and the count.
func workflowRowLine(env dialogs.Env, a *state.Subagent, selected bool, nameW, w int) string {
	th, g := env.Theme, env.Glyphs
	tok := theme.Subtle
	if selected {
		tok = theme.Suggestion
	}
	glyphTok := tok
	if !a.Live() {
		glyphTok = theme.Success
	}
	lead := "  "
	if selected {
		lead = th.Render(theme.Suggestion, g.Prompt) + " "
	}
	name := term.TruncateWith(term.Sanitize(a.Type, term.Inline), max(nameW, 1), g.Ellipsis)
	line := lead + th.Render(glyphTok, g.RadioOff+" ") + th.Render(tok, name) + strings.Repeat(" ", max(nameW-term.Width(name), 0)) +
		"  " + workflowRowCells(env, a, selected)
	return term.Truncate(line, w)
}
