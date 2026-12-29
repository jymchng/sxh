package hub

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Transcript rows of TUI-5 (design §2.3, cc captures 05, 09–11, 22, 23,
// messaging 29–30): the task tool (a subagent), backgrounded shells, the
// automatic inputs the daemon starts turns with (monitor events and ends,
// process exits, schedule runs, goal turns, background agent
// completions), delivered agent messages, and the summary-row facts that
// are not items (goal evaluations, a stopped background task, shells
// still running).

func init() {
	transcript.RegisterItemOverride(state.ItemToolCall, renderTaskCall)
	transcript.RegisterItemOverride(state.ItemUser, renderNotice)
	transcript.RegisterItemRenderer(state.ItemInbound, renderInbound)
	transcript.RegisterItemRenderer(itemMessageNotice, renderMessageNotice)
	transcript.RegisterItemOverride(ItemContext, renderHeldNotices)
	transcript.RegisterSummaryExtra(summaryExtra)
	if r, ok := transcript.LookupTool("Bash"); ok {
		inner := r.Body
		r.Body = func(call, result *state.Item, c transcript.RenderCtx) []string {
			if rows := backgroundShellRows(call, result, c); rows != nil {
				return rows
			}
			if inner != nil {
				return inner(call, result, c)
			}
			return nil
		}
		transcript.RegisterTool("Bash", r)
	}
	transcript.RegisterTool("SendMessage", transcript.ToolRenderer{
		Title: "SendMessage",
		Arg:   func(a json.RawMessage) string { return argStr(a, "to") },
		Body:  sentMessageRows,
		Whole: sentToSessionRows,
	})
	// Claude Code 2.1.358 draws nothing for a ListAgents call, in the
	// detailed view either (live: a turn of ToolSearch, ListAgents and
	// SendMessage shows the send's row alone).
	transcript.RegisterTool("ListAgents", transcript.ToolRenderer{Title: "ListAgents", Hidden: true})
	transcript.RegisterTool("Monitor", transcript.ToolRenderer{
		Title: "Monitor",
		Arg:   func(a json.RawMessage) string { return argStr(a, "description") },
	})
	// The model's stop tools read `Stop Task` (BG-18, cc FI §2.15), with
	// what was stopped below and nothing beside it.
	transcript.RegisterTool("TaskStop", transcript.ToolRenderer{
		Title: "Stop Task",
		Arg:   func(json.RawMessage) string { return "" },
		Body:  taskStoppedRows,
	})
	// monitor_stop was removed in sxh 0.1.34 (TaskStop stops monitors);
	// kept so that older sessions render.
	transcript.RegisterTool("monitor_stop", transcript.ToolRenderer{
		Title: "Stop Task",
		Arg:   func(a json.RawMessage) string { return argStr(a, "monitor_id") },
	})
}

// taskStoppedRows is `<command or description> · stopped`: two lines and
// 160 cells of it at most, all of it in the detailed view (Claude Code
// 2.1.354, its aS and UB). nil for a result without the command (a
// refusal, a session of before 0.1.119).
func taskStoppedRows(_, result *state.Item, c transcript.RenderCtx) []string {
	var res struct {
		Output struct {
			Output string `json:"output"`
		} `json:"output"`
	}
	var task struct {
		Command string `json:"command"`
	}
	if result == nil || json.Unmarshal(result.Content, &res) != nil ||
		json.Unmarshal([]byte(res.Output.Output), &task) != nil || task.Command == "" {
		return nil
	}
	shown := task.Command
	if !c.O.Detailed {
		if lines := strings.Split(shown, "\n"); len(lines) > 2 {
			shown = strings.Join(lines[:2], "\n")
		}
		if term.Width(shown) > 160 {
			shown = term.TruncateWith(shown, 160, "")
		}
		shown = strings.TrimSpace(shown)
	}
	end := " " + c.O.Glyphs.Sep + " stopped"
	if shown != task.Command {
		end = c.O.Glyphs.Ellipsis + end
	}
	var rows []string
	for _, l := range strings.Split(term.Sanitize(shown, term.ToolOutput)+end, "\n") {
		rows = append(rows, term.Wrap(l, c.W-transcript.ResultIndent)...)
	}
	return transcript.ResultRows(c, rows)
}

func argStr(a json.RawMessage, key string) string {
	var m map[string]any
	_ = json.Unmarshal(a, &m)
	s, _ := m[key].(string)
	return s
}

func argBool(a json.RawMessage, key string) bool {
	var m map[string]any
	_ = json.Unmarshal(a, &m)
	b, _ := m[key].(bool)
	return b
}

// resultData decodes the structured data of a tool result (top level or
// nested under output).
func resultData(it *state.Item) map[string]any {
	if it == nil {
		return nil
	}
	var c struct {
		Data   map[string]any  `json:"data"`
		Output json.RawMessage `json:"output"`
	}
	_ = json.Unmarshal(it.Content, &c)
	if c.Data != nil {
		return c.Data
	}
	var nested struct {
		Data map[string]any `json:"data"`
	}
	_ = json.Unmarshal(c.Output, &nested)
	return nested.Data
}

func connector(c transcript.RenderCtx) string {
	g := c.O.Glyphs.Gutter
	// "⎿ " and a no-break space, as Claude Code 2.1.351's result rows
	// ("⎿ \u00a0Backgrounded agent …"; transcript.ConnectorGap).
	return "  " + c.O.Theme.Render(theme.Subtle, g) + strings.Repeat(" ", max(transcript.ResultIndent-3-term.Width(g), 0)) + transcript.Gap(c.O.Glyphs)
}

// elbowRows renders text under the row above as `  ⎿  <text>`, wrapped
// with continuation rows at the result indent, in the subtle colour.
func elbowRows(c transcript.RenderCtx, text string) []string {
	ls := term.Wrap(text, max(c.W-transcript.ResultIndent, 10))
	out := make([]string, len(ls))
	for i, l := range ls {
		lead := indent()
		if i == 0 {
			lead = connector(c)
		}
		out[i] = lead + c.O.Theme.Render(theme.Subtle, l)
	}
	return out
}

func indent() string { return strings.Repeat(" ", transcript.ResultIndent) }

func bullet(c transcript.RenderCtx, tok theme.Token) string {
	return c.O.Theme.Render(tok, c.O.Glyphs.Bullet) + " "
}

func clean(s string) string { return term.Sanitize(s, term.Inline) }

// ---- task tool (subagents) ----

// renderTaskCall renders a task tool call: `● <type>(<description>)`
// with live activity, the backgrounded line, or the finished line.
func renderTaskCall(it *state.Item, c transcript.RenderCtx) ([]string, bool) {
	callID, name, args := it.ToolCall()
	if name != "Agent" {
		return nil, false
	}
	th, g := c.O.Theme, c.O.Glyphs
	a := c.S.Agents()
	child := a.ForCall(callID)
	desc := argStr(args, "description")
	typ := argStr(args, "subagent_type")
	if child != nil {
		desc = nonEmpty(desc, child.Description)
		typ = nonEmpty(typ, child.Type)
	}
	typ = nonEmpty(typ, "general-purpose")
	var result *state.Item
	if callID != "" {
		result = c.S.ToolResult(callID)
	}
	_, output, isErr := "", "", false
	if result != nil {
		_, output, isErr = result.ToolResult()
	}
	data := resultData(result)
	bg := argBool(args, "run_in_background") || (child != nil && child.Background)
	if v, ok := data["background"].(bool); ok {
		bg = v
	}
	t := c.S.Turn(it.TurnID)
	turnEnded := t != nil && (state.IsTerminalTurn(t.Status) || t.Status == state.TurnInterrupted)
	tok := theme.Subtle
	running := result == nil && !turnEnded
	switch {
	case result != nil && isErr:
		tok = theme.Error
	case result != nil:
		tok = theme.Success
	case turnEnded:
		tok = theme.Error
	}
	b := g.Bullet
	if running {
		start := it.CreatedAt
		if ts := c.S.Tool(callID); ts != nil && !ts.StartedAt.IsZero() {
			start = ts.StartedAt
		}
		if !anim.BlinkOn(c.O.Now.Sub(start), c.O.Motion) {
			b = strings.Repeat(" ", term.Width(g.Bullet))
		}
	}
	color := ""
	if child != nil {
		color = child.Color
	}
	if color == "" && typ != "general-purpose" {
		color = a.ColorOf(typ)
	}
	head := th.Render(tok, b) + " " + paintType(th, agentLabel(typ), color) + "(" + clean(desc) + ")"
	// Claude Code names the model only when the call chose one.
	if child != nil && child.Model != "" && argStr(args, "model") != "" && c.W >= 60 {
		head += " " + th.Render(theme.Subtle, clean(child.Model))
	}
	if child != nil && child.WorktreeBranch != "" && c.W >= 60 {
		// sxh addition (AGENT-15): the isolated agent's branch.
		head += " " + th.Render(theme.Subtle, g.Sep+" "+clean(child.WorktreeBranch))
	}
	out := []string{term.TruncateWith(head, c.W, g.Ellipsis)}
	sub := func(s string) string { return th.Render(theme.Subtle, s) }
	switch {
	case result != nil && isErr:
		return append(out, transcript.OutputPreview(output, true, c)...), true
	case result != nil && (data["teammate"] == true || child != nil && child.Teammate):
		// Claude Code 2.1.339 draws a spawned teammate's call alone: the
		// teammate reports through its own rows.
		return out, true
	case result != nil && bg:
		// Claude Code 2.1.339 keeps both hints after the agent ends.
		hint := "(↓ to manage · ctrl+o to expand)"
		if c.O.Detailed {
			// The detailed view (Claude Code 2.1.358 and 2.1.351, live:
			// captures cc-2.1.358/terminal-5/ctrl-o-agent-*.txt,
			// cc-2.1.351/r2-probe-dmn/branch-message-agent.txt): the
			// row without its key hints, in the text colour, then
			// `⎿  Prompt:` bold in the success colour with its own
			// connector and the prompt two cells further in. sxh kept
			// the hints and drew `Prompt:` and the prompt at the
			// result indent, dim.
			out = append(out, connector(c)+"Backgrounded agent")
			return append(out, backgroundPromptRows(child, args, c)...), true
		}
		out = append(out, connector(c)+sub("Backgrounded agent "+hint))
		return out, true
	case result != nil:
		out = append(out, connector(c)+sub(doneLine(child, c)))
		if c.O.Detailed {
			out = append(out, promptRows(child, args, c)...)
			out = append(out, transcript.OutputPreview(output, false, c)...)
		}
		return out, true
	case turnEnded:
		if t.Status == state.TurnCancelled || t.Status == state.TurnInterrupted {
			return append(out, connector(c)+th.Render(theme.Error, "Interrupted")), true
		}
		return append(out, connector(c)+sub("(No result)")), true
	}
	// Running.
	if child == nil {
		return append(out, connector(c)+sub("Starting"+g.Ellipsis)), true
	}
	act := clean(nonEmpty(child.LastToolInfo, child.Activity))
	if len(child.Attention) > 0 {
		at := child.Attention[0]
		what := "approval"
		if at.Kind == "interaction" {
			what = "an answer"
		}
		act = th.Render(theme.Warning, "Waiting for "+what+": "+clean(nonEmpty(at.Summary, at.Tool))+" (↓ to manage)")
	} else if act == "" {
		act = "Working" + g.Ellipsis
	}
	out = append(out, connector(c)+act)
	out = append(out, indent()+sub(statsLine(child, c.O.Now)))
	return out, true
}

// statsLine is `<elapsed> · ↓ <tokens> tokens` (tokens only when real).
func statsLine(a *state.Subagent, now time.Time) string {
	end := now
	if !a.Live() && !a.EndedAt.IsZero() {
		end = a.EndedAt
	}
	var parts []string
	if !a.StartedAt.IsZero() { // unknown start: no elapsed rather than a made-up one
		parts = append(parts, anim.FormatElapsed(end.Sub(a.StartedAt).Truncate(time.Second)))
	}
	if n := agentTokens(a); n > 0 {
		parts = append(parts, "↓ "+anim.FormatTokens(n)+" tokens")
	}
	if a.Queued > 0 {
		parts = append(parts, itoa(a.Queued)+" queued")
	}
	if a.Unread {
		// MSG-16's unread marker, in words (no envelope glyph in every set).
		parts = append(parts, "new message")
	}
	if a.WorktreeBranch != "" {
		// sxh addition (AGENT-15): the branch of an isolated agent, in
		// the panel and under its running row.
		parts = append(parts, clean(a.WorktreeBranch))
	}
	return strings.Join(parts, " · ")
}

func agentTokens(a *state.Subagent) int64 {
	return a.TotalTokens()
}

// doneLine is `Done (N tool uses · X tokens · 12s)`.
func doneLine(a *state.Subagent, c transcript.RenderCtx) string {
	if a == nil {
		return "Done"
	}
	var parts []string
	if a.Usage != nil && a.Usage.ToolCalls > 0 {
		parts = append(parts, plural(a.Usage.ToolCalls, "tool use"))
	} else if a.Usage != nil && a.Usage.ModelCalls > 0 {
		parts = append(parts, plural(a.Usage.ModelCalls, "model call"))
	}
	if n := agentTokens(a); n > 0 {
		parts = append(parts, anim.FormatTokens(n)+" tokens")
	}
	if a.DurationMs > 0 {
		parts = append(parts, anim.FormatElapsed(time.Duration(a.DurationMs)*time.Millisecond))
	} else if !a.EndedAt.IsZero() {
		parts = append(parts, anim.FormatElapsed(a.EndedAt.Sub(a.StartedAt).Truncate(time.Second)))
	}
	if a.Status == state.AgentFailed {
		return "Failed (" + strings.Join(parts, " · ") + ")"
	}
	if len(parts) == 0 {
		return "Done"
	}
	return "Done (" + strings.Join(parts, " · ") + ")"
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return itoa(n) + " " + word + "s"
}

func promptRows(a *state.Subagent, args json.RawMessage, c transcript.RenderCtx) []string {
	p := argStr(args, "prompt")
	if p == "" && a != nil {
		p = a.Prompt
	}
	if p == "" {
		return nil
	}
	var out []string
	for i, l := range term.Wrap(term.Sanitize(p, term.Prose), max(c.W-transcript.ResultIndent, 10)) {
		pre := indent()
		if i == 0 {
			pre = indent()
			out = append(out, pre+c.O.Theme.Render(theme.Subtle, "Prompt:"))
		}
		out = append(out, pre+c.O.Theme.Render(theme.Subtle, l))
	}
	return out
}

// backgroundPromptRows are the prompt rows of a backgrounded agent's call
// in the detailed view: `  ⎿  Prompt:` and the prompt under it, two cells
// past the result indent.
func backgroundPromptRows(a *state.Subagent, args json.RawMessage, c transcript.RenderCtx) []string {
	p := argStr(args, "prompt")
	if p == "" && a != nil {
		p = a.Prompt
	}
	if p == "" {
		return nil
	}
	sp := c.O.Theme.Spec(theme.Success)
	sp.Bold = true
	out := []string{connector(c) + sp.Render("Prompt:")}
	pre := indent() + "  "
	for _, l := range term.Wrap(term.Sanitize(p, term.Prose), max(c.W-term.Width(pre), 10)) {
		out = append(out, pre+l)
	}
	return out
}

// ---- background shells ----

// backgroundShellRows replaces the result rows of an Bash call
// that runs as a managed process (run_in_background or Ctrl+B).
func backgroundShellRows(call, result *state.Item, c transcript.RenderCtx) []string {
	callID, _, _ := call.ToolCall()
	b := c.S.Background()
	p := b.ProcessForCall(callID)
	data := resultData(result)
	bgFlag, _ := data["backgrounded"].(bool)
	if p == nil && !bgFlag {
		return nil
	}
	th := c.O.Theme
	if p == nil || p.Running() {
		line := "Running in the background (↓ to manage)"
		if p != nil && p.Promoted {
			line = "Moved to the background (↓ to manage)"
		}
		return []string{connector(c) + th.Render(theme.Subtle, line)}
	}
	return []string{connector(c) + th.Render(theme.Subtle, processEnd(p))}
}

// processEnd describes an ended process.
func processEnd(p *state.Process) string {
	switch {
	case p.Status == state.ProcLost:
		return "Interrupted (sxh-daemon restarted)"
	case p.Status == state.ProcKilled && p.Detail == state.ProcDetailShutdown:
		return "Stopped (sxh-daemon shut down)"
	case p.Status == state.ProcKilled && strings.HasPrefix(p.Detail, state.ProcDetailReaped):
		return "Stopped (idle for " + strings.Fields(strings.TrimPrefix(p.Detail, state.ProcDetailReaped) + " ?")[0] + ")"
	case p.Status == state.ProcKilled:
		return "Stopped"
	case p.ExitCode != nil && *p.ExitCode != 0:
		return "Failed (exit code " + itoa(*p.ExitCode) + ")"
	}
	return "Completed (exit code 0)"
}

// ---- automatic inputs (notice turns) ----

var (
	monitorHead = regexp.MustCompile(`^\[monitor (\S+) "((?:[^"\\]|\\.)*)"\]\s*(.*)$`)
	processHead = regexp.MustCompile(`^\[background process (\S+) "((?:[^"\\]|\\.)*)"\]\s*(.*)$`)
	taskNotif   = regexp.MustCompile(`<task_notification\b([^>]*)>`)
	attrRe      = regexp.MustCompile(`(\w+)="((?:[^"\\]|\\.)*)"`)
	moreLinesRe = regexp.MustCompile(`\[\+(\d+) lines? not shown`)
)

// renderNotice renders the user_message of a turn the daemon started by
// itself. Turns from the user (or of unknown origin) render normally.
func renderNotice(it *state.Item, c transcript.RenderCtx) ([]string, bool) {
	if rows, ok := goalSetMidTurnRows(it, c); ok {
		return rows, true
	}
	t := noticeTurn(it, c.S)
	if t == nil || t.Metadata == nil {
		return nil, false
	}
	// BE-E1 tags automatic turns with metadata.trigger (kind belongs to
	// turn runners such as compaction).
	src, kind := t.Metadata["source"], t.Metadata["trigger"]
	text := it.Text()
	switch {
	case src == "monitor" && kind == "monitor_event":
		return monitorEventRows(t, text, c), true
	case src == "monitor" && kind == "monitor_ended":
		return monitorEndedRows(t, text, c), true
	case src == "system" && kind == "process_exit":
		return processExitRows(t, text, c), true
	case src == "system" && kind == "goal_start":
		// Claude Code: the /goal command as the user's prompt, then
		// `⎿  Goal set: <condition>` wrapped in full.
		cond := clean(goalStartCondition(t, text))
		return append(transcript.UserPrompt("/goal "+cond, c.W, c.O, transcript.UserPromptStyle{Glyph: true}),
			elbowRows(c, "Goal set: "+cond)...), true
	case src == "system" && t.Metadata["stop_hook_blocks"] != "":
		// A blocking Stop hook's feedback: a hidden meta row in Claude
		// Code; the hook's own rows say what it answered.
		return nil, true
	case src == "system" && kind == "goal_continue":
		// Hidden, as Claude Code's continuation (a meta row), when the
		// row `◯ Goal not yet met… continuing` before it says it; else
		// that row itself (BG-31, goalrows.go).
		return goalContinueRows(t, text, c), true
	case src == "system" && kind == "goal_checkin":
		// Claude Code 2.1.336: the idle check-in is a task notification
		// shown as `● Goal check-in: background work still running`; the
		// check-in a turn end adds is a hidden meta row.
		if summary, _, ok := taskNotificationSummary(text); ok {
			return []string{term.TruncateWith(bullet(c, theme.Text)+clean(summary), c.W, c.O.Glyphs.Ellipsis)}, true
		}
		return nil, true
	case src == "schedule":
		return scheduleRows(t, text, c), true
	case kind == "teammate_message" || !t.FromUser() && isTeamMail(text):
		// Team mail (teammail.go): also a teammate's opening task, the
		// input of its first turn (source subagent, trigger task_prompt).
		if rows, ok := teammateMailRows(text, c); ok {
			return rows, true
		}
	case src == "subagent" || taskNotif.MatchString(text) && src != "" && src != "user":
		if rows := taskNotificationRows(text, c); rows != nil {
			return rows, true
		}
	case src == "message":
		// The delivered message renders as its inbound_message item.
		if hasInbound(c.S, t.ID) {
			return nil, true
		}
	}
	if kind == "task_prompt" {
		// An agent's opening prompt reads as a prompt under `› From main`
		// (`› From another agent` for an agent's agent), as Claude Code
		// 2.1.353 shows it (live, captures cc-2.1.353/agent-panel-tree
		// cc-04, cc-06; AGENT-37): renderUser draws it.
		return nil, false
	}
	if !t.FromUser() {
		// Any other input the daemon delivered by itself is never a user
		// prompt: one dim line.
		head, _ := noticeBody(text)
		head = clean(head) + workflowNoticeTime(text, head, c)
		return []string{bullet(c, theme.Subtle) + c.O.Theme.Render(theme.Subtle, term.TruncateWith(head, c.W-2, c.O.Glyphs.Ellipsis))}, true
	}
	return nil, false
}

// workflowNoticeTime is how long a finished workflow ran, after its
// notice: `● Dynamic workflow "<description>" completed · 45s` (Claude
// Code 2.1.358, live). "" for another notice or an unknown run.
func workflowNoticeTime(text, summary string, c transcript.RenderCtx) string {
	if !strings.HasPrefix(summary, `Dynamic workflow "`) || !strings.HasSuffix(summary, `" completed`) {
		return ""
	}
	id := tnTaskID.FindStringSubmatch(text)
	if id == nil {
		return ""
	}
	w := c.S.Workflow(id[1])
	if w == nil || w.Running() {
		return ""
	}
	d := w.Elapsed(time.Now()).Truncate(time.Second)
	if d <= 0 {
		return ""
	}
	return " " + c.O.Glyphs.Sep + " " + anim.FormatElapsed(d)
}

func hasInbound(s *state.Session, turnID string) bool {
	for _, it := range s.Items() {
		if it.TurnID == turnID && it.Type == state.ItemInbound {
			return true
		}
	}
	return false
}

// noticeTurn is the turn whose metadata says where a user_message came
// from. A message queued during a turn and taken at a tool round
// ("delivered": "mid_turn") or steered into it ("steered": true) belongs
// to the running turn but not to its origin: it renders by its own
// queued turn when the mirror has it, else as the user's prompt. Without
// this every message typed during a /goal turn rendered as "Goal set:
// <message>", and queued notices as plain prompts.
func noticeTurn(it *state.Item, s *state.Session) *state.Turn {
	var c struct {
		Delivered    string `json:"delivered"`
		Steered      bool   `json:"steered"`
		QueuedTurnID string `json:"queued_turn_id"`
	}
	_ = json.Unmarshal(it.Content, &c)
	if c.Delivered == "" && !c.Steered {
		return s.Turn(it.TurnID)
	}
	if c.QueuedTurnID != "" && c.QueuedTurnID != it.TurnID {
		return s.Turn(c.QueuedTurnID)
	}
	return nil
}

// goalStartCondition is the condition of a goal's first turn: the
// turn's goal_condition, else what its prompt says.
func goalStartCondition(t *state.Turn, text string) string {
	if c := t.Metadata["goal_condition"]; c != "" {
		return c
	}
	return state.GoalStartCondition(text)
}

// goalSetMidTurnRows renders a goal's first prompt that a running turn
// took at a tool round (/goal typed while a turn ran): Claude Code shows
// the prompt it queued, `❯ Goal set: <condition>`, where the turn took it
// (2.1.336, observed). The item says so itself ("source": "system",
// "trigger": "goal_start"), so it renders the same when the mirror no
// longer holds the queued turn.
func goalSetMidTurnRows(it *state.Item, c transcript.RenderCtx) ([]string, bool) {
	var ct struct {
		Delivered string `json:"delivered"`
		Source    string `json:"source"`
		Trigger   string `json:"trigger"`
	}
	if json.Unmarshal(it.Content, &ct) != nil || ct.Delivered != "mid_turn" || ct.Source != "system" || ct.Trigger != "goal_start" {
		return nil, false
	}
	cond := clean(state.GoalStartCondition(it.Text()))
	return transcript.UserPrompt("Goal set: "+cond, c.W, c.O, transcript.UserPromptStyle{Glyph: true}), true
}

// goalPausedLine is Claude Code's notice for a paused goal (cause from
// goal.paused, reason the failure text for turn_error).
func goalPausedLine(cause, reason string) string {
	if cause == "turn_error" {
		r := strings.ToLower(reason)
		if strings.Contains(r, "rate limit") || strings.Contains(r, "429") {
			return "Goal paused · the request was rate limited · send a message to retry"
		}
		return "Goal paused · the last turn could not finish · send a message to continue"
	}
	return "Goal paused · send a message to continue, or run /goal clear"
}

// A Claude Code <task-notification> (a monitor's event or end) gives
// its summary as the head and the lines of its <event> as the body.
func noticeBody(text string) (head string, lines []string) {
	text = strings.TrimSpace(text)
	if summary, _, ok := taskNotificationSummary(text); ok {
		var body []string
		un := strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&")
		for _, m := range tnEvent.FindAllStringSubmatch(text, -1) {
			body = append(body, strings.Split(un.Replace(m[1]), "\n")...)
		}
		return summary, body
	}
	if i := strings.LastIndex(text, "\n(This is an automatic"); i >= 0 {
		text = strings.TrimSpace(text[:i])
	}
	parts := strings.Split(text, "\n")
	return parts[0], parts[1:]
}

func monitorDesc(b *state.Background, id, fallback string) string {
	if m := b.Monitor(id); m != nil && m.Description != "" {
		return m.Description
	}
	return fallback
}

// monitorEventRows: `● Monitor event: <first line> · <description>` and a
// `+N lines` row for the rest (all lines with ctrl+o).
func monitorEventRows(t *state.Turn, text string, c transcript.RenderCtx) []string {
	th, g := c.O.Theme, c.O.Glyphs
	head, body := noticeBody(text)
	id, desc := t.Metadata["monitor_id"], ""
	if m := monitorHead.FindStringSubmatch(head); m != nil {
		id = nonEmpty(id, m[1])
		desc = m[2]
	} else if m := monitorSummaryRe.FindStringSubmatch(head); m != nil {
		desc = nonEmpty(m[1], m[2])
	}
	desc = monitorDesc(c.S.Background(), id, desc)
	var lines []string
	hidden := 0
	for _, l := range body {
		if m := moreLinesRe.FindStringSubmatch(l); m != nil {
			n, _ := strconv.Atoi(m[1])
			hidden += n
			continue
		}
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	first := ""
	if len(lines) > 0 {
		first = lines[0]
	}
	row := bullet(c, theme.Subtle) + "Monitor event: " + clean(first)
	if desc != "" {
		row += th.Render(theme.Subtle, " "+g.Sep+" "+clean(desc))
	}
	out := []string{term.TruncateWith(row, c.W, g.Ellipsis)}
	rest := len(lines) - 1 + hidden
	if c.O.Detailed && len(lines) > 1 {
		for _, l := range lines[1:] {
			out = append(out, indent()+term.TruncateWith(term.Sanitize(l, term.ToolOutput), c.W-transcript.ResultIndent, g.Ellipsis))
		}
		if hidden > 0 {
			out = append(out, connector(c)+th.Render(theme.Subtle, "+"+itoa(hidden)+" lines in the process log"))
		}
	} else if rest > 0 {
		out = append(out, connector(c)+th.Render(theme.Subtle, "+"+itoa(rest)+" lines (ctrl+o to expand)"))
	}
	return out
}

// monitorEndedRows: `● Monitor "<desc>" stream ended`, `script failed
// (exit N)` or the expiry notice.
func monitorEndedRows(t *state.Turn, text string, c transcript.RenderCtx) []string {
	th, g := c.O.Theme, c.O.Glyphs
	head, body := noticeBody(text)
	id, desc := t.Metadata["monitor_id"], ""
	if m := monitorHead.FindStringSubmatch(head); m != nil {
		id = nonEmpty(id, m[1])
		desc = m[2]
	} else if m := monitorSummaryRe.FindStringSubmatch(head); m != nil {
		desc = nonEmpty(m[1], m[2])
	}
	mon := c.S.Background().Monitor(id)
	desc = monitorDesc(c.S.Background(), id, desc)
	reason := ""
	if mon != nil {
		reason = mon.EndReason
	}
	low := strings.ToLower(text)
	switch {
	case reason == "":
		switch {
		case strings.Contains(low, "expired"):
			reason = state.MonReasonExpired
		case strings.Contains(low, "script failed") || strings.Contains(low, "exit code"):
			reason = state.MonReasonScriptFailed
		default:
			reason = state.MonReasonStreamEnded
		}
	}
	var row string
	tok := theme.Subtle
	switch reason {
	case state.MonReasonExpired:
		msg := "Monitor \"" + clean(desc) + "\" expired"
		for _, l := range append([]string{head}, body...) {
			if i := strings.Index(l, "Monitor expired after"); i >= 0 {
				msg = strings.TrimSuffix(strings.TrimSpace(l[i:]), "]")
				break
			}
		}
		row = bullet(c, tok) + "Monitor event: [" + clean(msg) + "]"
	case state.MonReasonScriptFailed:
		tok = theme.Error
		code := ""
		if mon != nil && mon.ExitCode != nil {
			code = " (exit " + itoa(*mon.ExitCode) + ")"
		} else if m := regexp.MustCompile(`exit(?: code)? (\d+)`).FindStringSubmatch(text); m != nil {
			code = " (exit " + m[1] + ")"
		}
		row = bullet(c, tok) + "Monitor \"" + clean(desc) + "\" script failed" + code
	default:
		row = bullet(c, tok) + "Monitor \"" + clean(desc) + "\" stream ended"
	}
	out := []string{term.TruncateWith(row, c.W, g.Ellipsis)}
	if c.O.Detailed {
		for _, l := range body {
			if strings.TrimSpace(l) != "" {
				out = append(out, indent()+th.Render(theme.Subtle, term.TruncateWith(term.Sanitize(l, term.ToolOutput), c.W-transcript.ResultIndent, g.Ellipsis)))
			}
		}
	}
	return out
}

// processExitRows: `● Background command "<desc>" completed (exit code N)`.
//
// A Claude Code <task-notification> (the daemon's exit notice) gives the
// row its summary as it is; the older plain notice is read as before.
func processExitRows(t *state.Turn, text string, c transcript.RenderCtx) []string {
	th, g := c.O.Theme, c.O.Glyphs
	if summary, status, ok := taskNotificationSummary(text); ok {
		tok := theme.Success
		if status != "completed" {
			tok = theme.Error
		}
		return []string{term.TruncateWith(bullet(c, tok)+clean(summary), c.W, g.Ellipsis)}
	}
	head, body := noticeBody(text)
	id, name := t.Metadata["process_id"], ""
	if m := processHead.FindStringSubmatch(head); m != nil {
		id = nonEmpty(id, m[1])
		name = m[2]
	}
	p := c.S.Background().Process(id)
	if p != nil {
		name = nonEmpty(name, p.Label())
	}
	code := -1
	if p != nil && p.ExitCode != nil {
		code = *p.ExitCode
	} else if m := regexp.MustCompile(`exited with code (-?\d+)`).FindStringSubmatch(head); m != nil {
		code, _ = strconv.Atoi(m[1])
	}
	verb, tok := "completed", theme.Success
	if code != 0 {
		verb, tok = "failed", theme.Error
	}
	row := bullet(c, tok) + "Background command \"" + clean(name) + "\" " + verb
	if code >= 0 {
		row += " (exit code " + itoa(code) + ")"
	}
	out := []string{term.TruncateWith(row, c.W, g.Ellipsis)}
	if c.O.Detailed {
		for _, l := range body {
			out = append(out, indent()+th.Render(theme.Subtle, term.TruncateWith(term.Sanitize(l, term.ToolOutput), c.W-transcript.ResultIndent, g.Ellipsis)))
		}
	}
	return out
}

var (
	tnSummary = regexp.MustCompile(`(?s)<summary>(.*?)</summary>`)
	tnStatus  = regexp.MustCompile(`<status>([^<]*)</status>`)
	tnEvent   = regexp.MustCompile(`(?s)<event>(.*?)</event>`)
	tnTaskID  = regexp.MustCompile(`<task-id>([^<]*)</task-id>`)
	// The summary of a background agent's notice.
	tnDuration     = regexp.MustCompile(`<duration_ms>(\d+)</duration_ms>`)
	agentSummaryRe = regexp.MustCompile(`^Agent "(.*)" (?:finished|failed|was stopped|stopped at|is waiting)`)
	// The summary of a monitor's <task-notification>: an event, or the
	// end of its command (Claude Code's Uhn).
	monitorSummaryRe = regexp.MustCompile(`^Monitor (?:event: "(.*)"$|"(.*)" (?:stream ended|script failed|ended without producing output|stopped))`)
)

// taskNotificationSummary reads the summary and status of a background
// task's <task-notification> (XML-escaped by the daemon).
func taskNotificationSummary(text string) (summary, status string, ok bool) {
	if !strings.Contains(text, "<task-notification>") {
		return "", "", false
	}
	m := tnSummary.FindStringSubmatch(text)
	if m == nil {
		return "", "", false
	}
	if st := tnStatus.FindStringSubmatch(text); st != nil {
		status = st[1]
	}
	un := strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&")
	return strings.SplitN(un.Replace(m[1]), "\n", 2)[0], status, true
}

// scheduleRows draws the input of a scheduled run as Claude Code 2.1.339
// draws its scheduled_task_fire row, without the prompt (the model reads
// it; the user scheduled it): `∷ Running scheduled task (Dec 7 10:34am)`,
// a notice row (2.1.358, live; 2.1.339 drew it with the summary's `✻`).
// A wake-up the agent set (ScheduleWakeup) is
// its row `∷ Claude resuming /loop wakeup (Dec 7 10:34am)`.
func scheduleRows(t *state.Turn, _ string, c transcript.RenderCtx) []string {
	at := t.CreatedAt
	if t.StartedAt != nil {
		at = *t.StartedAt
	}
	if t.Metadata["trigger"] == "ScheduleWakeup" {
		return transcript.NoticeRow("Agent resuming /loop wakeup ("+wakeupTime(at)+")", c)
	}
	return transcript.NoticeRow("Running scheduled task ("+wakeupTime(at)+")", c)
}

// wakeupTime is Claude Code's cqe(): "Dec 7 10:34am", local time.
func wakeupTime(t time.Time) string { return t.Local().Format("Jan 2 3:04pm") }

// taskNotificationRows: `● Agent "<description>" finished · <elapsed>`
// for a background agent's completion notice.
func taskNotificationRows(text string, c transcript.RenderCtx) []string {
	if parts := strings.SplitAfter(text, "</task-notification>"); len(parts) > 2 {
		// The notices of agents stopped together, in one turn.
		var out []string
		for _, p := range parts {
			out = append(out, taskNotificationRows(p, c)...)
		}
		return out
	}
	if row := stoppedTaskRow(text, c); row != "" {
		return []string{row}
	}
	attrs := map[string]string{}
	if m := taskNotif.FindStringSubmatch(text); m != nil {
		for _, a := range attrRe.FindAllStringSubmatch(m[1], -1) {
			attrs[a[1]] = a[2]
		}
	} else if summary, status, ok := taskNotificationSummary(text); ok {
		// Claude Code's <task-notification> of a background agent: the
		// task-id is the child session, the summary `Agent "<desc>" …`.
		id := tnTaskID.FindStringSubmatch(text)
		am := agentSummaryRe.FindStringSubmatch(summary)
		if id == nil || am == nil {
			return nil
		}
		attrs["child_session"], attrs["description"] = id[1], am[1]
		switch {
		case strings.Contains(summary, "\" is waiting on its own background work"):
			attrs["status"] = "waiting"
			if d := tnDuration.FindStringSubmatch(text); d != nil {
				attrs["duration_ms"] = d[1]
			}
		case status == "failed":
			attrs["status"] = state.AgentFailed
		case status == "killed":
			attrs["status"] = state.AgentCancelled
		default:
			attrs["status"] = state.AgentCompleted
		}
	} else {
		return nil
	}
	g := c.O.Glyphs
	child := c.S.Agents().Get(attrs["child_session"])
	desc := attrs["description"]
	if child != nil {
		desc = nonEmpty(desc, child.Label())
	}
	status := attrs["status"]
	verb, tok := "finished", theme.Subtle
	switch status {
	case state.AgentFailed:
		verb, tok = "failed", theme.Error
	case state.AgentCancelled:
		verb = "was stopped"
	case "waiting":
		// Claude Code: `● Agent "<d>" is waiting on its own background
		// work · <elapsed>`; the model answers it.
		row := bullet(c, theme.Text) + "Agent \"" + clean(desc) + "\" is waiting on its own background work"
		if ms, err := strconv.ParseInt(attrs["duration_ms"], 10, 64); err == nil && ms > 0 {
			row += " " + g.Sep + " " + anim.FormatElapsed((time.Duration(ms) * time.Millisecond).Truncate(time.Second))
		}
		return []string{term.TruncateWith(row, c.W, g.Ellipsis)}
	}
	row := bullet(c, tok) + "Agent \"" + clean(desc) + "\" " + verb
	if child != nil && child.DurationMs > 0 {
		row += " " + g.Sep + " " + anim.FormatElapsed(time.Duration(child.DurationMs)*time.Millisecond)
	}
	// Claude Code 2.1.339 stops there: no token count and no report
	// (the model reads the report; ctrl+o on the call shows it).
	return []string{term.TruncateWith(row, c.W, g.Ellipsis)}
}

// stoppedTaskRow is the row of a killed background agent, Claude Code's
// summary of it as it stands: `● Agent "<d>" was stopped by user`, or,
// stopped with all the others, `● Task "<d>" was stopped by the user`.
func stoppedTaskRow(text string, c transcript.RenderCtx) string {
	summary, status, ok := taskNotificationSummary(text)
	if !ok || status != "killed" || !strings.HasPrefix(summary, `Agent "`) && !strings.HasPrefix(summary, `Task "`) {
		return ""
	}
	return term.TruncateWith(bullet(c, theme.Text)+clean(summary), c.W, c.O.Glyphs.Ellipsis)
}

// ---- messages ----

// renderInbound renders a delivered agent message (messaging 29, 30).
// Collapsed it is one row, `› Message from @<name> · <preview> (ctrl+o
// to expand)` (MSG-14: the first line is always shown). Expanded
// (ctrl+o) it is Claude Code's form (2.1.337 `VR`, seen in a 2.1.336
// transcript): a dim `› Message from <name>` with no `@`, no relation
// and no hint, then the whole text wrapped two columns in. The name
// falls back to `agent`.
func renderInbound(it *state.Item, c transcript.RenderCtx) []string {
	th, g := c.O.Theme, c.O.Glyphs
	m := it.Inbound()
	from := nonEmpty(m.FromLabel, m.FromSession)
	text := strings.TrimSpace(term.Sanitize(m.Text, term.Prose))
	lines := strings.Split(text, "\n")
	if line, ok := idleNoticeLine(strings.TrimSpace(m.Text)); ok {
		return harnessNoticeRows(line, c)
	}
	if m.Relation == relationOther {
		return peerMessageRows(clean(from), lines, c)
	}
	if c.O.Detailed {
		out := []string{th.Render(theme.Subtle, term.TruncateWith(g.Message+" Message from "+nonEmpty(clean(from), "agent"), c.W, g.Ellipsis))}
		for _, l := range lines {
			if strings.TrimSpace(l) == "" {
				out = append(out, "")
				continue
			}
			for _, w := range term.Wrap(l, max(c.W-2, 10)) {
				out = append(out, "  "+w)
			}
		}
		return out
	}
	if m.Relation == "child" && m.FromLabel == webFetchAgentType {
		// Claude Code 2.1.353 (D353-103): the web-fetch agent's report
		// is the Fetch call's result, not a message row.
		return nil
	}
	rel := ""
	switch m.Relation {
	case "parent":
		rel = " (parent)"
	case "child":
		rel = " (subagent)"
	}
	head := th.Render(theme.Accent, g.Message) + " " + th.RenderMerged("Message from @"+clean(from)+rel, theme.TextStrong)
	if len(lines) == 1 && term.Width(head)+term.Width(lines[0])+3 <= c.W {
		return []string{head + " " + th.Render(theme.Subtle, g.Sep) + " " + lines[0]}
	}
	tail := " (ctrl+o to expand)"
	avail := c.W - term.Width(head) - 3 - term.Width(tail)
	prev := term.TruncateWith(strings.Join(lines, " "), max(avail, 8), g.Ellipsis)
	return []string{term.TruncateWith(head+" "+th.Render(theme.Subtle, g.Sep)+" "+prev+th.Render(theme.Subtle, tail), c.W, g.Ellipsis)}
}

// itemMessageNotice is the item of a messaging notice shown to the user
// (messaging.NoticeItemType).
const itemMessageNotice = "message_notice"

// renderMessageNotice draws a messaging notice. The idle notices are
// Claude Code's `∷` rows (2.1.358, live: `∷ A process claiming the
// address … asked to be told when this session is next idle — …` in the
// session asked about).
func renderMessageNotice(it *state.Item, c transcript.RenderCtx) []string {
	var n struct {
		Kind string `json:"kind"`
		Text string `json:"text"`
	}
	if json.Unmarshal(it.Content, &n) != nil || strings.TrimSpace(n.Text) == "" {
		return nil
	}
	text := term.Sanitize(strings.TrimSpace(n.Text), term.Inline)
	switch n.Kind {
	case "idle_notice_asked", "idle_notice_sent": // messaging.NoticeIdleAsked, NoticeIdleSent
		return harnessNoticeRows(text, c)
	}
	var out []string
	for _, w := range term.Wrap(text, max(c.W-2, 10)) {
		out = append(out, "  "+c.O.Theme.Render(theme.Subtle, w))
	}
	return out
}

// idleNoticeRE reads the daemon's idle notice (messaging.IdleNoticeText,
// Claude Code's wording); the TUI does not link the daemon's packages,
// so the pattern is kept here (TestRowsIdleNotices holds both ends).
var idleNoticeRE = regexp.MustCompile(`^\[Cross-session idle notice\] "(.+)", which you asked to be notified about, is idle now \x{2014} it finished a turn at (\d\d:\d\d)\.(?: Its harness reports: \x{ab}(.*)\x{bb}\.)? This is an automated notice`)

// idleNoticeLine is the user's row for an idle notice: `<name> is idle —
// finished a turn at 16:10 · «done.»` (Claude Code 2.1.358, live).
func idleNoticeLine(text string) (string, bool) {
	m := idleNoticeRE.FindStringSubmatch(text)
	if m == nil {
		return "", false
	}
	line := m[1] + " is idle \u2014 finished a turn at " + m[2]
	if m[3] != "" {
		line += " \u00b7 \u00ab" + m[3] + "\u00bb"
	}
	return line, true
}

// harnessNoticeRows is `∷ <text>`, dim italics, wrapped two columns in.
func harnessNoticeRows(text string, c transcript.RenderCtx) []string {
	sp := c.O.Theme.Spec(theme.Subtle)
	sp.Italic = true
	var out []string
	for i, w := range term.Wrap(term.Sanitize(text, term.Inline), max(c.W-2, 10)) {
		lead := "  "
		if i == 0 {
			lead = "\u2237 "
		}
		out = append(out, lead+sp.Render(w))
	}
	return out
}

// relationOther is the relation of a message from another session of
// the user (messaging.RelationOther).
const relationOther = "other"

// peerMessageRows is a message from another session of the user, as
// Claude Code 2.1.358 draws it (live, two sessions sharing one config
// directory). Collapsed: one dim row, `› Message from @<name>: <first
// line> (ctrl+o to expand)`, the first line in italics, the hint always.
// Detailed: `@ <name>❯` in the background colour, then the whole text
// two columns in.
func peerMessageRows(from string, lines []string, c transcript.RenderCtx) []string {
	th, g := c.O.Theme, c.O.Glyphs
	if c.O.Detailed {
		out := []string{th.Render(theme.Background, term.TruncateWith("@ "+nonEmpty(from, "agent")+g.Prompt, c.W, g.Ellipsis))}
		for _, l := range lines {
			if strings.TrimSpace(l) == "" {
				out = append(out, "")
				continue
			}
			for _, w := range term.Wrap(l, max(c.W-2, 10)) {
				out = append(out, "  "+w)
			}
		}
		return out
	}
	head, tail := g.Message+" Message from @"+from, " (ctrl+o to expand)"
	first := ": " + lines[0]
	if avail := c.W - term.Width(head) - term.Width(tail); term.Width(first) > avail {
		first = term.TruncateWith(first, max(avail, 8), g.Ellipsis)
	}
	it := th.Spec(theme.Subtle)
	it.Italic = true
	return []string{term.TruncateWith(th.Render(theme.Subtle, head)+it.Render(first)+th.Render(theme.Subtle, tail), c.W, g.Ellipsis)}
}

// ---- summary extras ----

// summaryExtra adds, under a finished turn: goal evaluation lines, tasks
// stopped by the user during the turn, and `N shells still running`.
func summaryExtra(t *state.Turn, c transcript.RenderCtx) []string {
	th, g := c.O.Theme, c.O.Glyphs
	b := c.S.Background()
	var out []string
	for _, ev := range b.MarksFor(t.ID) {
		switch ev.Kind {
		case state.MarkGoalAchieved, state.MarkGoalNotMet:
			// Drawn above the summary row (goalStatusRows, goalrows.go).
		case state.MarkGoalPaused:
			if ev.Notice == "" { // else goalStatusRows draws the notice
				out = append(out, th.Render(theme.Subtle, term.TruncateWith(goalPausedLine(ev.Detail, ev.Text), c.W, g.Ellipsis)))
			}
		case state.MarkGoalRetry:
			// Drawn above the summary row (goalStatusRows, goalrows.go).
		case state.MarkGoalCleared:
			if ev.Notice != "" {
				break // goalStatusRows
			}
			if ev.Detail == "" { // a user clear (BG-27), as Claude Code's /goal clear
				out = append(out, transcript.UserPrompt("/goal clear", c.W, c.O, transcript.UserPromptStyle{Glyph: true})...)
				out = append(out, elbowRows(c, "Goal cleared: "+clean(ev.Text))...)
				break
			}
			out = append(out, th.Render(theme.Subtle, term.TruncateWith("Goal cleared ("+ev.Detail+"): "+clean(ev.Text), c.W, g.Ellipsis)))
		case state.MarkTaskStopped:
			by := ""
			if ev.Detail == "user" {
				by = " by the user"
			}
			out = append(out, bullet(c, theme.Subtle)+"Task \""+clean(ev.Text)+"\" was stopped"+by)
		}
	}
	// `· N shells still running` (`· 1 monitor still running`, BG-17)
	// under the latest finished turn, for the work started by then that
	// still runs now.
	if t.Status == state.TurnCompleted && t.CompletedAt != nil && isLastTurn(c.S, t) && !transcript.UserRecordAfter(c.S, t) {
		shells, mons := 0, 0
		for _, p := range b.Processes() {
			if p.Running() && !p.StartedAt.After(*t.CompletedAt) && b.MonitorOfProcess(p.ID) == nil {
				shells++
			}
		}
		for _, m := range b.Monitors() {
			if m.Active() && !m.CreatedAt.After(*t.CompletedAt) {
				mons++
			}
		}
		var parts []string
		if shells > 0 {
			parts = append(parts, plural(shells, "shell"))
		}
		if mons > 0 {
			parts = append(parts, plural(mons, "monitor"))
		}
		if len(parts) > 0 {
			out = append(out, th.Render(theme.Subtle, "  "+g.Sep+" "+strings.Join(parts, ", ")+" still running"))
		}
	}
	return out
}

func isLastTurn(s *state.Session, t *state.Turn) bool {
	last := s.LastTurn()
	return last != nil && last.ID == t.ID
}

// ---- held notices ----

// ItemContext is the daemon's extra-context item ({text, source}).
const ItemContext = "context"

// heldPrefix starts the notices sxh-daemon held for the next user turn
// (BE-E1 processes.md "Notices"): a user stopped a background task, the
// daemon shut down or restarted, or automatic turns were dequeued.
const heldPrefix = "[sxh notices held since your last turn]"

// A held <task-notification>'s frame (agent.TaskNotificationInHumanTurnText).
const (
	heldFrameOpen  = "<system-reminder>\n[SYSTEM NOTIFICATION - NOT USER INPUT]"
	heldFrameClose = "\n</system-reminder>"
)

// renderHeldNotices renders the turn_start_hook context item as one
// dim line (all notices with ctrl+o). Other context items render as the
// transcript renders them.
func renderHeldNotices(it *state.Item, c transcript.RenderCtx) ([]string, bool) {
	var v struct {
		Text   string `json:"text"`
		Source string `json:"source"`
	}
	if json.Unmarshal(it.Content, &v) != nil {
		return nil, false
	}
	switch v.Source {
	case "interrupt", "tool_followup", "resume":
		// Model-only context: the interruption of a refused call (the
		// call row already says so), a skill's content after its
		// "Launching skill" result and the meta prompt of a turn resumed
		// after a crash.
		return nil, true
	case "turn_start_hook":
	default:
		return nil, false
	}
	// Held task notifications (a task the user stopped) come first, each
	// in Claude Code's in-human-turn frame. Claude Code shows nothing for
	// them here (the stop already has its row) but a row for each agent
	// stopped with Ctrl+C, whose notice has a note.
	text, framed := strings.TrimSpace(v.Text), false
	var stopped []string
	for strings.HasPrefix(text, heldFrameOpen) {
		end := strings.Index(text, heldFrameClose)
		if end < 0 {
			break
		}
		if one := text[:end]; strings.Contains(one, "\n<note>") {
			if row := stoppedTaskRow(one, c); row != "" {
				stopped = append(stopped, row)
			}
		}
		text, framed = strings.TrimSpace(text[end+len(heldFrameClose):]), true
	}
	if framed && text == "" {
		return stopped, true
	}
	v.Text = text
	if !strings.HasPrefix(v.Text, heldPrefix) {
		return nil, false
	}
	th, g := c.O.Theme, c.O.Glyphs
	body := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(v.Text), heldPrefix))
	var notices []string
	for _, n := range strings.Split(body, "\n\n") {
		if n = strings.TrimSpace(n); n != "" {
			notices = append(notices, n)
		}
	}
	head := "sxh told the agent about " + plural(len(notices), "event") + " since the last turn"
	if len(notices) == 0 {
		head = "sxh told the agent what happened since the last turn"
	}
	if !c.O.Detailed {
		return append(stopped, term.TruncateWith(connector(c)+th.Render(theme.Subtle, head+" (ctrl+o to expand)"), c.W, g.Ellipsis)), true
	}
	out := append(stopped, connector(c)+th.Render(theme.Subtle, head))
	for _, n := range notices {
		for _, l := range strings.Split(term.Sanitize(n, term.Prose), "\n") {
			for _, w := range term.Wrap(l, max(c.W-transcript.ResultIndent, 10)) {
				out = append(out, indent()+th.Render(theme.Subtle, w))
			}
		}
	}
	return out, true
}

// sentToSessionRows is a SendMessage call to another session of the
// user: one row and no call row, as Claude Code 2.1.358 draws it (live,
// two sessions sharing one config directory): `⎿  “<summary>” → sent to
// <name> — another Claude session on this machine`, the first line of
// the message without a summary; `⎿  You will be told here when <name>
// is next idle. (another Claude session on this machine)` for a
// notify_when_idle call without a message; and `⎿  Not sent — no agent
// named '<name>' is reachable.` for a name nobody has. nil: another
// recipient (a subagent, a teammate), the usual rows.
func sentToSessionRows(call, result *state.Item, c transcript.RenderCtx) []string {
	if call == nil || result == nil {
		return nil
	}
	_, output, isErr := result.ToolResult()
	var out struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
		MsgID   string `json:"msg_id"`
	}
	if isErr || json.Unmarshal([]byte(output), &out) != nil {
		return nil
	}
	_, _, args := call.ToolCall()
	to := clean(strings.TrimPrefix(strings.TrimSpace(argStr(args, "to")), "@"))
	const where = "another sxh session on this machine"
	var line string
	switch {
	case !out.Success && strings.HasPrefix(out.Message, "No agent named '"):
		line = "Not sent \u2014 no agent named '" + to + "' is reachable."
	case out.Success && strings.HasPrefix(out.Message, "Subscribed \u2014 "):
		line = "You will be told here when " + to + " is next idle. (" + where + ")"
	case out.Success && out.MsgID != "":
		label := strings.TrimSpace(argStr(args, "summary"))
		if label == "" {
			label, _, _ = strings.Cut(strings.TrimSpace(nonEmpty(argStr(args, "message"), argStr(args, "text"))), "\n")
		}
		line = "\u201c" + clean(label) + "\u201d \u2192 sent to " + to + " \u2014 " + where
	default:
		return nil
	}
	return transcript.ResultRows(c, term.Wrap(line, max(c.W-transcript.ResultIndent, 10)))
}

// sentMessageRows is the line under a SendMessage call (MSG-15):
// `Queued for @<name> at its next tool round`, `Delivered: @<name> started
// a turn`, `Resumed @<name>`. A refusal is an error result and renders as
// one ("message refused: <reason>").
func sentMessageRows(call, result *state.Item, c transcript.RenderCtx) []string {
	data := resultData(result)
	outcome, _ := data["outcome"].(string)
	name, _ := data["to_name"].(string)
	if name == "" {
		name, _ = data["to_session_id"].(string)
	}
	if outcome == "" || name == "" {
		return nil
	}
	who := "@" + clean(name)
	var line string
	switch outcome {
	case "queued":
		line = "Queued for " + who + " at its next tool round"
		if n, _ := data["queued_messages"].(float64); n > 1 {
			line += " (" + itoa(int(n)) + " waiting)"
		}
	case "started_turn":
		line = "Delivered: " + who + " started a turn"
	case "resumed":
		line = "Resumed " + who
	case "unreachable":
		line = "Not sent: " + who + " is not reachable"
	default:
		return nil
	}
	return []string{term.TruncateWith(connector(c)+c.O.Theme.Render(theme.Subtle, line), c.W, c.O.Glyphs.Ellipsis)}
}
