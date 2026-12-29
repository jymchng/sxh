package dialogs

import (
	"encoding/json"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/schedtext"
	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/layout"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The background tasks pane (/tasks, /bashes; BG-03, BG-04; captures
// tui/30, 31, 35 and cc/06): running shells, monitors and agents, the
// finished ones under "Earlier in this session", and a detail view with
// the process log. The pane reads the session mirror (state.Background,
// state.Agents); it asks the app for logs and stops with the Task*Intent
// messages and gets logs back through SetLogs.

// TasksID is the pane id.
const TasksID = "tasks"

// Task kinds.
const (
	TaskShell   = "shell"
	TaskMonitor = "monitor"
	TaskAgent   = "agent"
	// TaskScheduled and TaskGoal are the session's recurring schedules
	// and its goal (BG-27): listed like Claude Code's Background dialog,
	// stopped after a confirmation.
	TaskScheduled = "scheduled"
	TaskGoal      = "goal"
	// TaskScript is a Code Mode script running in the background
	// (CODEMODE-13).
	TaskScript = "script"
	// TaskSetup is the running scan of /auto-mode-setup (a task of this
	// client: Tasks.Setup reports it).
	TaskSetup = "setup"
	// TaskWorkflow is a running dynamic workflow: Enter opens its panel.
	TaskWorkflow = "workflow"
)

// workflowAgentType is the type of an agent a workflow started: listed
// with its workflow, not among the background agents.
const workflowAgentType = "workflow-subagent"

// TaskOpenWorkflowIntent opens the panel of a workflow listed in the
// Background dialog (Claude Code 2.1.358: its `esc to go back` returns
// to the list).
type TaskOpenWorkflowIntent struct{ TaskID string }

// TaskOpenSetupIntent opens the detail of the /auto-mode-setup scan.
type TaskOpenSetupIntent struct{}

// taskConfirmTitles are the stop confirmations of Claude Code 2.1.335.
var taskConfirmTitles = map[string]string{
	TaskScheduled: "Stop this scheduled task?",
	TaskGoal:      "Stop the goal?",
}

// TaskStopIntent stops a process (process.stop), a monitor
// (monitor.stop) or a subagent (agent.cancel).
type TaskStopIntent struct {
	Kind, ID, Label string
	// Confirmed: the person already confirmed the stop (an agent whose
	// worktree holds work).
	Confirmed bool
	// Session is the child session that runs a subagent's shell ("" =
	// the viewed session); Call is the Bash call of a
	// subagent's foreground command (promoted with tool.background, then
	// stopped).
	Session, Call string
	// FromDetail: the stop was asked in the agent's detail, which
	// closes when the stop goes ahead.
	FromDetail bool
}

// TaskLogsIntent reads a process log page (process.logs): TailLines > 0
// reads the last lines, else MaxBytes from Offset.
type TaskLogsIntent struct {
	ProcessID string
	Offset    int64
	MaxBytes  int
	TailLines int
}

// TaskViewAgentIntent opens a subagent's transcript (read-only view).
// Foreground is set by `f` (AGENT-07): a running background child is also
// brought to the foreground on the daemon (agent.foreground).
type TaskViewAgentIntent struct {
	ChildID    string
	Foreground bool
}

// TaskStopAllIntent stops every running subagent (Ctrl+X Ctrl+K hint).
type TaskStopAllIntent struct{}

// Task keymap actions (context keymap.Tasks, which inherits Select).
const (
	TaskStop       keymap.Action = "tasks:stop"
	TaskBack       keymap.Action = "tasks:back"
	TaskForeground keymap.Action = "tasks:foreground"
	TaskPageUp     keymap.Action = "tasks:pageUp"
	TaskPageDown   keymap.Action = "tasks:pageDown"
	TaskClose      keymap.Action = "tasks:close"
)

func init() {
	for _, b := range []struct {
		a    keymap.Action
		desc string
		keys []string
	}{
		{TaskStop, "Stop the selected task", []string{"x"}},
		{TaskBack, "Back to the task list", []string{"left"}},
		{TaskForeground, "Open the agent's transcript", []string{"f"}},
		{TaskPageUp, "Scroll the output up", []string{"pgup"}},
		{TaskPageDown, "Scroll the output down", []string{"pgdown"}},
		{TaskClose, "Close the task detail", []string{"space"}},
	} {
		keymap.RegisterAction(keymap.ActionInfo{Name: b.a, Description: b.desc})
		for _, k := range b.keys {
			keymap.RegisterBinding(keymap.Binding{Context: keymap.Tasks, Keys: k, Action: b.a})
		}
	}
}

type taskRow struct {
	kind    string
	id      string
	label   string
	status  string // running | exit N | failed | stopped | …
	live    bool
	pending bool   // a hollow marker: a schedule waiting, a goal not working
	header  string // group header row
	earlier bool   // the "Earlier in this session" toggle
	count   int    // the rows under the "Earlier" toggle
	done    bool   // a finished agent under "Completed": `✔`
	// child is the subagent that runs a shell row (Claude Code lists a
	// subagent's shells under Shells, `running · general-purpose
	// subagent`); call is its foreground Bash call.
	child, call string
}

type logBuf struct {
	text     string
	from     int64 // offset of text[0]
	end      int64
	eof      bool
	err      string
	loading  bool
	complete bool // from == 0
}

// Tasks is the background tasks pane.
type Tasks struct {
	sel       int
	expanded  bool
	detail    *taskRow // nil: list
	scroll    int      // detail output: lines up from the bottom
	logs      map[string]*logBuf
	stopAsked map[string]time.Time
	// confirm is the scheduled task or goal whose stop is being
	// confirmed; confirmYes selects "Yes, stop" (default: keep running).
	confirm    *taskRow
	confirmYes bool
	// Setup reports the running scan of /auto-mode-setup (nil: none).
	Setup func() (started time.Time, running bool)
}

// NewTasks builds the pane.
func NewTasks() *Tasks {
	return &Tasks{logs: map[string]*logBuf{}, stopAsked: map[string]time.Time{}}
}

func (d *Tasks) ID() string                 { return TasksID }
func (d *Tasks) Placement() Placement       { return Pane }
func (d *Tasks) Modal() bool                { return true }
func (d *Tasks) Contexts() []keymap.Context { return []keymap.Context{keymap.Tasks, keymap.Select} }
func (d *Tasks) HandleKey(env Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	return true, nil
}
func (d *Tasks) Height(env Env, w int) int { return len(d.View(env, w, 1<<20)) }

// Sync keeps the selection valid as tasks come and go.
func (d *Tasks) Sync(env Env, ch state.Change) tea.Cmd {
	rows := d.rows(env)
	if d.sel >= len(rows) {
		d.sel = max(len(rows)-1, 0)
	}
	return nil
}

// OpenDetail opens the detail of a task (from the footer or a row).
func (d *Tasks) OpenDetail(env Env, kind, id string) tea.Cmd {
	for _, r := range d.rows(env) {
		if r.kind == kind && r.id == id {
			rr := r
			return d.open(env, &rr)
		}
	}
	return nil
}

// OpenOnlyAgent opens the detail at once when the only running task is
// one agent, as Claude Code's /tasks does (live capture 2026-12-09; its
// docs: "If a detail view opens, press the key it labels go back").
func (d *Tasks) OpenOnlyAgent(env Env) tea.Cmd {
	var only *taskRow
	var owners []string
	at := 0
	for i, r := range d.rows(env) {
		if !r.live || r.header != "" || r.earlier {
			continue
		}
		if r.kind == TaskShell && r.child != "" {
			owners = append(owners, r.child) // the agent's own command
			continue
		}
		if only != nil || r.kind != TaskAgent {
			return nil
		}
		rr := r
		only, at = &rr, i
	}
	if only == nil {
		return nil
	}
	for _, o := range owners {
		if o != only.id {
			return nil
		}
	}
	d.sel = at // ← goes back to the list on the agent's row
	return d.open(env, only)
}

// Detail returns the open detail (kind, id), if any.
func (d *Tasks) Detail() (kind, id string) {
	if d.detail == nil {
		return "", ""
	}
	return d.detail.kind, d.detail.id
}

// SetLogs stores a log page read by the app. A page that ends where the
// buffer starts is prepended (paging back); otherwise it replaces it.
func (d *Tasks) SetLogs(processID, chunk string, offset, next, end int64, eof bool, err string) {
	b := d.logs[processID]
	if b == nil {
		b = &logBuf{}
		d.logs[processID] = b
	}
	b.loading = false
	if err != "" {
		b.err = err
		return
	}
	b.err = ""
	if b.text != "" && next == b.from && offset < b.from {
		b.text = chunk + b.text
		b.from = offset
	} else {
		b.text, b.from = chunk, offset
	}
	b.end, b.eof = max(end, next), eof
	b.complete = b.from == 0
}

func (d *Tasks) rows(env Env) []taskRow {
	s := env.Session
	if s == nil {
		return nil
	}
	b, a := s.Background(), s.Agents()
	var shells, mons, agents, flows, completed, scheds, goals, earlier []taskRow
	for _, p := range b.Processes() {
		if b.MonitorOfProcess(p.ID) != nil {
			continue
		}
		// Claude Code 2.1.358 lists a shell by its command (`sleep 70`);
		// its description heads the detail.
		r := taskRow{kind: TaskShell, id: p.ID, label: orBlank(p.Command, p.Label()), live: p.Running()}
		r.status = procStatus(p)
		if r.live {
			shells = append(shells, r)
		} else {
			earlier = append(earlier, r)
		}
	}
	// A subagent's shells: its background shells and the command it
	// runs in the foreground.
	for _, c := range a.All() {
		if !c.Live() {
			continue
		}
		status := "running · " + c.TypeName() + " subagent"
		for _, p := range c.ShellProcs {
			shells = append(shells, taskRow{kind: TaskShell, id: p.ID, label: orBlank(p.Name, p.Command), status: status, live: true, child: c.ChildID})
		}
		if c.ForegroundShell() && c.ShellCall != "" {
			shells = append(shells, taskRow{kind: TaskShell, id: "fg:" + c.ChildID + ":" + c.ShellCall, label: orBlank(c.ShellCommand, "shell"),
				status: status, live: true, child: c.ChildID, call: c.ShellCall})
		}
	}
	for _, m := range b.Monitors() {
		r := taskRow{kind: TaskMonitor, id: m.ID, label: orBlank(m.Description, m.Command), live: m.Active()}
		r.status = monStatus(m)
		if r.live {
			mons = append(mons, r)
		} else {
			earlier = append(earlier, r)
		}
	}
	for _, c := range a.All() {
		if c.Type == workflowAgentType {
			continue // listed with its workflow
		}
		r := taskRow{kind: TaskAgent, id: c.ChildID, label: c.RowLabel(), live: c.Live()}
		r.status = agentStatus(env, c)
		switch {
		case r.live:
			agents = append(agents, r)
		case c.Status == state.AgentCompleted:
			// `✔ Slow helper   done · Opus 5.6` under "Completed".
			r.done = true
			completed = append(completed, r)
		default:
			earlier = append(earlier, r)
		}
	}
	for _, w := range s.Workflows() {
		if !w.Running() {
			continue
		}
		// `● ztuwf   1 agent` under "Dynamic workflows".
		flows = append(flows, taskRow{kind: TaskWorkflow, id: w.TaskID, label: wfLabel(w),
			status: plural(max(w.AgentCount, len(w.Agents())), "agent"), live: true})
	}
	for _, sc := range b.Schedules() {
		if !sc.Live() {
			continue
		}
		scheds = append(scheds, taskRow{kind: TaskScheduled, id: sc.ID, label: orBlank(sc.Prompt, "/loop"),
			status: scheduleWhen(sc, env.Now), live: true, pending: true})
	}
	if gl := b.Goal(); gl != nil {
		when := "waiting"
		switch {
		case gl.Paused:
			when = "paused"
		case s.ActiveTurn() != nil:
			when = "active"
		}
		goals = append(goals, taskRow{kind: TaskGoal, id: "__goal__", label: gl.Condition, status: when, live: true, pending: when != "active"})
	}
	var scripts []taskRow
	for _, x := range s.Scripts() {
		label := x.Description
		if label == "" {
			label = x.Snippet
		}
		r := taskRow{kind: TaskScript, id: itoa(x.Eval), label: "#" + itoa(x.Eval) + " " + label, live: x.Running()}
		r.status = "running"
		if !r.live {
			r.status = x.Outcome
			earlier = append(earlier, r)
			continue
		}
		scripts = append(scripts, r)
	}
	var setup []taskRow
	if d.Setup != nil {
		if _, running := d.Setup(); running {
			setup = append(setup, taskRow{kind: TaskSetup, id: "__setup__", label: SetupScanRow, status: "running", live: true})
		}
	}
	groups := 0
	for _, g := range [][]taskRow{shells, mons, agents, flows, completed, scripts, scheds, goals, setup} {
		if len(g) > 0 {
			groups++
		}
	}
	var out []taskRow
	add := func(title string, rs []taskRow) {
		if len(rs) == 0 {
			return
		}
		// "Completed" is headed when it is alone too (2.1.358, live).
		// So is "Scheduled" (live: two jobs and nothing else).
		if groups > 1 || title == "Completed" || title == "Scheduled" {
			out = append(out, taskRow{header: title})
		}
		out = append(out, rs...)
	}
	add("Shells", shells)
	add("Monitors", mons)
	add("Background agents", agents)
	add("Dynamic workflows", flows)
	add("Completed", completed)
	add("Scripts", scripts)
	add("Scheduled", scheds)
	add("Goal", goals)
	// Claude Code lists the scan after a blank row, without a heading.
	add(" ", setup)
	out = append(out, taskRow{earlier: true, count: len(earlier), label: "Earlier in this session (" + itoa(len(earlier)) + ")"})
	if d.expanded {
		out = append(out, earlier...)
	}
	return out
}

// scheduleWhen is a schedule's timing as Claude Code's Background
// dialog shows it: the cron or interval in words with a lower-case first
// letter ("every 10 minutes", "every day at 9:00 AM"), or "runs once in
// <t>" for a one-shot, "paused" when disabled.
func scheduleWhen(sc *state.Schedule, now time.Time) string {
	var s string
	switch {
	case !sc.Enabled:
		return "paused"
	case sc.MaxRuns == 1 && sc.NextRunAt != nil:
		// A cron job that fires once (Claude Code 2.1.358, live:
		// `◯ zcx one    runs once in 16s` for `* * * * *`).
		return "runs once in " + largestUnit(max(sc.NextRunAt.Sub(now), 0))
	case sc.Cron != "":
		s = schedtext.HumanCron(sc.Cron)
	case sc.IntervalMS > 0:
		s = schedtext.HumanInterval(time.Duration(sc.IntervalMS) * time.Millisecond)
	case sc.NextRunAt != nil:
		return "runs once in " + largestUnit(max(sc.NextRunAt.Sub(now), 0))
	default:
		return "runs once"
	}
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// largestUnit is a duration in its largest unit only ("5m", "2h").
func largestUnit(d time.Duration) string {
	switch {
	case d >= 24*time.Hour:
		return itoa(int(d/(24*time.Hour))) + "d"
	case d >= time.Hour:
		return itoa(int(d/time.Hour)) + "h"
	case d >= time.Minute:
		return itoa(int(d/time.Minute)) + "m"
	}
	return itoa(int(d/time.Second)) + "s"
}

func procStatus(p *state.Process) string {
	switch {
	case p.Running():
		return "running"
	case p.Status == state.ProcLost:
		return "interrupted"
	case p.Status == state.ProcKilled && p.Detail == state.ProcDetailShutdown:
		return "stopped · sxh-daemon shut down"
	case p.Status == state.ProcKilled && strings.HasPrefix(p.Detail, state.ProcDetailReaped):
		return "stopped · idle for " + strings.Fields(strings.TrimPrefix(p.Detail, state.ProcDetailReaped) + " ?")[0]
	case p.Status == state.ProcKilled:
		return "stopped"
	case p.ExitCode != nil && *p.ExitCode != 0:
		return "failed · exit " + itoa(*p.ExitCode)
	}
	return "done"
}

func monStatus(m *state.Monitor) string {
	switch {
	case m.Active():
		return "running"
	case m.EndReason == state.MonReasonStreamEnded:
		return "stream ended"
	case m.EndReason == state.MonReasonScriptFailed:
		if m.ExitCode != nil {
			return "script failed (exit " + itoa(*m.ExitCode) + ")"
		}
		return "script failed"
	case m.EndReason == state.MonReasonStopped:
		return "stopped"
	case m.EndReason == state.MonReasonExpired:
		return "expired"
	case m.EndReason == state.MonReasonLost:
		return "interrupted"
	case m.EndReason == state.MonReasonShutdown:
		return "stopped · sxh-daemon shut down"
	case m.EndReason == state.MonReasonFailed:
		return "failed"
	}
	return orBlank(m.State, "ended")
}

// agentStatus is the text after an agent's row, as Claude Code 2.1.339
// (live captures, docs/cc-parity/research/agents-panel-live.md §8):
// `running · <model>` while it runs; under Earlier `<type> · started 4m
// ago`, with `stopped · ` or `failed · ` first when it did not finish.
// `needs input` replaces `running` while a request of the agent waits
// (sxh's subagent.attention).
func agentStatus(env Env, c *state.Subagent) string {
	now := env.Now
	var parts []string
	if c.Live() {
		st := "running"
		if len(c.Attention) > 0 {
			st = "needs input"
		}
		parts = append(parts, st)
		if c.Model != "" {
			parts = append(parts, modelDisplay(env, c.Model))
		}
		return strings.Join(parts, " · ")
	}
	switch c.Status {
	case state.AgentCompleted:
		if c.Model != "" {
			return "done · " + modelDisplay(env, c.Model)
		}
		return "done"
	case state.AgentCancelled:
		parts = append(parts, "stopped")
	case state.AgentFailed:
		parts = append(parts, "failed")
	}
	parts = append(parts, c.TypeName())
	if !c.StartedAt.IsZero() {
		parts = append(parts, "started "+ago(now.Sub(c.StartedAt))+" ago")
	}
	return strings.Join(parts, " · ")
}

// modelDisplay is a model as Claude Code's dialogs name it: the display
// name of the catalog ("Opus 5.6"), else the id (2.1.358, live: the
// Background dialog, an agent's detail and the workflow panel).
func modelDisplay(env Env, id string) string {
	if env.Session != nil {
		if info, ok := state.FindModel(state.ModelCatalog(env.Session), "", id); ok && info.Display != "" {
			return info.Display
		}
	}
	return term.Sanitize(ccprompt.ModelName(id), term.Inline)
}

// agentsRunning counts the running agents that the dialog lists (a
// workflow's agents belong to its row).
func agentsRunning(s *state.Session) int {
	n := 0
	for _, c := range s.Agents().All() {
		if c.Live() && c.Type != workflowAgentType {
			n++
		}
	}
	return n
}

func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return itoa(int(max(d, 0)/time.Second)) + "s"
	case d < time.Hour:
		return itoa(int(d/time.Minute)) + "m"
	case d < 24*time.Hour:
		return itoa(int(d/time.Hour)) + "h"
	}
	return itoa(int(d/(24*time.Hour))) + "d"
}

// orBlank returns d when s is blank.
func orBlank(s, d string) string {
	if strings.TrimSpace(s) == "" {
		return d
	}
	return s
}

func itoa(n int) string {
	if n < 0 {
		return "-" + itoa(-n)
	}
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}

func (d *Tasks) selectable(rows []taskRow, i int) bool {
	return i >= 0 && i < len(rows) && rows[i].header == ""
}

func (d *Tasks) move(rows []taskRow, dir int) {
	for i := d.sel + dir; i >= 0 && i < len(rows); i += dir {
		if d.selectable(rows, i) {
			d.sel = i
			return
		}
	}
}

func (d *Tasks) current(env Env) (taskRow, bool) {
	rows := d.rows(env)
	if !d.selectable(rows, d.sel) {
		d.sel = 0
		for d.sel < len(rows) && !d.selectable(rows, d.sel) {
			d.sel++
		}
	}
	if d.sel < len(rows) {
		return rows[d.sel], true
	}
	return taskRow{}, false
}

func (d *Tasks) open(env Env, r *taskRow) tea.Cmd {
	if r.kind == TaskSetup {
		return emitMsg(TaskOpenSetupIntent{})
	}
	d.detail, d.scroll = r, 0
	if (r.kind == TaskShell || r.kind == TaskMonitor) && r.call == "" {
		pid := r.id
		if r.kind == TaskMonitor {
			if m := env.Session.Background().Monitor(r.id); m != nil {
				pid = m.ProcessID
			}
		}
		if pid == "" || !env.HasGate("process_logs") {
			return nil
		}
		b := d.logs[pid]
		if b == nil {
			b = &logBuf{}
			d.logs[pid] = b
		}
		b.loading = true
		return emitMsg(TaskLogsIntent{ProcessID: pid, TailLines: 200})
	}
	return nil
}

func emitMsg(m tea.Msg) tea.Cmd { return func() tea.Msg { return m } }

func (d *Tasks) stop(env Env, r taskRow) tea.Cmd {
	if !r.live {
		return nil
	}
	if _, ask := taskConfirmTitles[r.kind]; ask && d.confirm == nil {
		rr := r
		d.confirm, d.confirmYes = &rr, false
		return nil
	}
	if t, ok := d.stopAsked[r.id]; ok && env.Now.Sub(t) < 5*time.Second {
		return nil
	}
	d.stopAsked[r.id] = env.Now
	id := r.id
	if r.call != "" {
		id = ""
	}
	return emitMsg(TaskStopIntent{Kind: r.kind, ID: id, Label: r.label, Session: r.child, Call: r.call})
}

// HandleAction implements Dialog.
func (d *Tasks) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if d.confirm != nil {
		return d.confirmAction(env, a)
	}
	if d.detail != nil {
		return d.detailAction(env, a)
	}
	rows := d.rows(env)
	switch a {
	case keymap.SelectPrev:
		d.move(rows, -1)
	case keymap.SelectNext:
		d.move(rows, 1)
	case keymap.SelectAccept:
		r, ok := d.current(env)
		if !ok {
			return true, nil
		}
		if r.earlier {
			d.expanded = !d.expanded && r.count > 0
			return true, nil
		}
		if r.kind == TaskWorkflow {
			return true, emitMsg(TaskOpenWorkflowIntent{TaskID: r.id})
		}
		if r.kind == TaskScheduled || r.kind == TaskGoal {
			return true, nil // no detail view (Claude Code: x to stop)
		}
		if r.kind == TaskAgent && !r.live {
			// Claude Code 2.1.346 (live, captures
			// cc-2.1.346/agent-detail): a finished agent has no
			// detail view; Enter opens its own transcript.
			return true, emitMsg(TaskViewAgentIntent{ChildID: r.id})
		}
		return true, d.open(env, &r)
	case TaskForeground:
		if r, ok := d.current(env); ok && r.kind == TaskAgent {
			return true, emitMsg(TaskViewAgentIntent{ChildID: r.id, Foreground: r.live})
		}
	case TaskStop:
		if r, ok := d.current(env); ok {
			if r.kind == TaskWorkflow {
				return true, emitMsg(WorkflowStopIntent{TaskID: r.id})
			}
			return true, d.stop(env, r)
		}
	case keymap.SelectCancel, TaskClose, keymap.AppEscape:
		return true, Close(TasksID, "")
	case keymap.AgentsStopAll:
		return true, emitMsg(TaskStopAllIntent{})
	}
	return true, nil
}

// confirmAction drives the stop confirmation of a scheduled task or the
// goal: "No, keep running" (focused) and "Yes, stop".
func (d *Tasks) confirmAction(env Env, a keymap.Action) (bool, tea.Cmd) {
	switch a {
	case keymap.SelectPrev, keymap.SelectNext:
		d.confirmYes = !d.confirmYes
	case keymap.SelectAccept:
		r := *d.confirm
		yes := d.confirmYes
		d.confirm = nil
		if yes {
			d.stopAsked[r.id] = env.Now
			return true, emitMsg(TaskStopIntent{Kind: r.kind, ID: r.id, Label: r.label})
		}
	case keymap.SelectCancel, keymap.AppEscape, TaskBack:
		d.confirm = nil
	}
	return true, nil
}

func (d *Tasks) confirmView(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	r := *d.confirm
	body := []string{
		"  " + th.Render(theme.Suggestion, term.TruncateWith(taskConfirmTitles[r.kind], w-2, g.Ellipsis)),
		"  " + th.Render(theme.Subtle, term.TruncateWith(term.Sanitize(r.label, term.Inline), w-2, g.Ellipsis)),
		"",
	}
	for i, o := range []string{"No, keep running", "Yes, stop"} {
		if (i == 1) == d.confirmYes {
			body = append(body, "  "+th.Render(theme.Suggestion, g.Prompt+" "+o))
		} else {
			body = append(body, "    "+o)
		}
	}
	f := Frame{RuleTok: theme.RuleDashed, Margin: 2, Hint: term.TruncateWith("↑/↓ to choose · enter to confirm · esc to go back", w-2, g.Ellipsis)}
	return f.Render(env, body, w, h)
}

func (d *Tasks) detailAction(env Env, a keymap.Action) (bool, tea.Cmd) {
	r := *d.detail
	switch a {
	case TaskBack:
		d.detail = nil
	case keymap.SelectAccept, TaskClose:
		// Claude Code: Enter/Space close the detail (`f` opens the
		// agent's transcript).
		return true, Close(TasksID, "")
	case keymap.SelectCancel, keymap.AppEscape:
		return true, Close(TasksID, "")
	case TaskStop:
		live := false
		for _, x := range d.rows(env) {
			if x.kind == r.kind && x.id == r.id {
				live = x.live
			}
		}
		r.live = live
		if r.kind == TaskAgent && live {
			// Claude Code 2.1.358 (live): stopping an agent from its
			// detail closes the dialog.
			// The app closes it once the stop goes ahead (not while it
			// asks about a worktree that holds work).
			if t, ok := d.stopAsked[r.id]; ok && env.Now.Sub(t) < 5*time.Second {
				return true, nil
			}
			d.stopAsked[r.id] = env.Now
			return true, emitMsg(TaskStopIntent{Kind: r.kind, ID: r.id, Label: r.label, FromDetail: true})
		}
		return true, d.stop(env, r)
	case TaskForeground:
		if r.kind == TaskAgent {
			return true, emitMsg(TaskViewAgentIntent{ChildID: r.id, Foreground: r.live})
		}
	case keymap.SelectPrev:
		d.scroll++
		return true, d.maybePage(env)
	case keymap.SelectNext:
		d.scroll = max(d.scroll-1, 0)
	case TaskPageUp:
		d.scroll += 8
		return true, d.maybePage(env)
	case TaskPageDown:
		d.scroll = max(d.scroll-8, 0)
	}
	return true, nil
}

// maybePage asks for the page before the buffer when scrolled past it.
func (d *Tasks) maybePage(env Env) tea.Cmd {
	pid := d.detailProcess(env)
	b := d.logs[pid]
	if b == nil || b.loading || b.complete || b.from <= 0 {
		return nil
	}
	lines := len(strings.Split(strings.TrimRight(b.text, "\n"), "\n"))
	if d.scroll < lines-12 {
		return nil
	}
	b.loading = true
	off := max(b.from-64<<10, 0)
	return emitMsg(TaskLogsIntent{ProcessID: pid, Offset: off, MaxBytes: int(b.from - off)})
}

func (d *Tasks) detailProcess(env Env) string {
	if d.detail == nil {
		return ""
	}
	if d.detail.kind == TaskMonitor {
		if m := env.Session.Background().Monitor(d.detail.id); m != nil {
			return m.ProcessID
		}
		return ""
	}
	if d.detail.call != "" {
		return "" // a subagent's foreground command has no process log
	}
	return d.detail.id
}

// View implements Dialog.
func (d *Tasks) View(env Env, w, h int) []string {
	if d.confirm != nil {
		return d.confirmView(env, w, h)
	}
	if d.detail != nil {
		return d.detailView(env, w, h)
	}
	th, g := env.Theme, env.Glyphs
	rows := d.rows(env)
	d.current(env)
	var shells, mons, agents, others, completed, scheds int
	for _, r := range rows {
		if r.done {
			completed++
		}
		if r.live {
			if r.kind == TaskScheduled {
				scheds++
			}
			switch r.kind {
			case TaskShell:
				shells++
			case TaskMonitor:
				mons++
			case TaskAgent:
				agents++
			default:
				others++
			}
		}
	}
	body := []string{"  " + th.Render(theme.TextStrong, "Background")}
	sub := TasksSummary(shells, mons, agents)
	switch {
	case others == 1 && shells+mons+agents == 0 && len(rows) > 0 && rows[0].kind == TaskSetup:
		sub = SetupPillText
	case scheds > 0 && scheds == others && shells+mons+agents == 0:
		// Claude Code 2.1.358 (live): `2 scheduled tasks` when nothing
		// else runs.
		sub = plural(scheds, "scheduled task")
	case others > 0:
		sub = plural(shells+mons+agents+others, "background task")
	case sub == "":
		sub = "No tasks currently running"
	}
	if sub == "No tasks currently running" && completed > 0 {
		// Claude Code 2.1.358: only finished agents, no count row.
		body = append(body, "")
	} else {
		body = append(body, "  "+th.Render(theme.Subtle, sub), "")
	}
	// The label column is as wide as the widest label (Claude Code
	// 2.1.358, live: `● sleep 70      running` above `● Slow helper
	// running · Opus 5.6`); it gives way to the widest status, down to
	// 12 cells.
	statusW, labelW := 0, 0
	for _, r := range rows {
		if r.header != "" || r.earlier {
			continue
		}
		statusW = max(statusW, term.Width(r.status))
		labelW = max(labelW, term.Width(term.Sanitize(r.label, term.Inline)))
	}
	labelW = min(labelW, max(w-9-statusW, 12))
	for i, r := range rows {
		marker := "  "
		if i == d.sel {
			marker = th.Render(theme.Suggestion, g.Prompt) + " "
		}
		switch {
		case r.header != "":
			// A heading in bold, an empty row above every one but the
			// first.
			if i > 0 {
				body = append(body, "")
			}
			body = append(body, "    "+th.Render(theme.TextStrong, r.header))
		case r.earlier:
			lbl := r.label
			if i == d.sel {
				lbl = th.Render(theme.Suggestion, lbl)
			}
			if i > 0 {
				body = append(body, "")
			}
			body = append(body, "  "+marker+"  "+lbl)
		default:
			dot := th.Render(theme.Subtle, "  ")
			switch {
			case r.done:
				dot = th.Render(theme.Success, g.Check) + " "
			case r.pending:
				dot = th.Render(theme.Subtle, g.RadioOff) + " "
			case r.live:
				dot = th.Render(theme.Subtle, g.Bullet) + " "
			}
			label := term.PadRight(term.TruncateWith(term.Sanitize(r.label, term.Inline), labelW, g.Ellipsis), labelW)
			if i == d.sel {
				label = th.Render(theme.Suggestion, label)
			}
			status := term.TruncateWith(term.Sanitize(r.status, term.Inline), max(w-9-labelW, 1), g.Ellipsis)
			body = append(body, "  "+marker+dot+label+"   "+th.Render(theme.Subtle, status))
		}
	}
	hint := "esc to close"
	if r, ok := d.current(env); ok {
		switch {
		case r.earlier && len(rows) == 1:
			hint = "esc to close"
		case r.earlier && r.count == 0:
			hint = "↑/↓ to navigate · esc to close"
		case r.earlier:
			hint = "↑/↓ to navigate · enter to expand · esc to close"
			if d.expanded {
				hint = "↑/↓ to navigate · enter to collapse · esc to close"
			}
		case r.kind == TaskScheduled || r.kind == TaskGoal:
			hint = "↑/↓ to navigate · x to stop · esc to close"
		case r.kind == TaskAgent && r.live:
			// 2.1.358, live with one agent; the keys that stop all join
			// while more than one runs (the detail's rule).
			hint = "↑/↓ to navigate · x to stop · f to foreground · enter to view · "
			if env.Session != nil && agentsRunning(env.Session) > 1 {
				hint += stopAllKeys(env) + " to stop all agents · "
			}
			hint += "esc to close"
		case r.live:
			hint = "↑/↓ to navigate · x to stop · enter to view · esc to close"
		default:
			hint = "↑/↓ to navigate · enter to view · esc to close"
		}
	}
	f := Frame{RuleTok: theme.RuleDashed, Margin: 2, Hint: term.TruncateWith(hint, w-2, g.Ellipsis)}
	return f.Render(env, body, w, h)
}

func stopAllKeys(env Env) string {
	if env.Keys != nil {
		if k := env.Keys.KeysFor(keymap.Global, keymap.AgentsStopAll); len(k) > 0 {
			return k[0]
		}
	}
	return "ctrl+x ctrl+k"
}

// TasksSummary is `1 shell`, `2 monitors`, or `N background tasks`.
func TasksSummary(shells, monitors, agents int) string {
	kinds := 0
	for _, n := range []int{shells, monitors, agents} {
		if n > 0 {
			kinds++
		}
	}
	switch {
	case kinds == 0:
		return ""
	case kinds > 1:
		return itoa(shells+monitors+agents) + " background tasks"
	case shells > 0:
		return plural(shells, "shell")
	case monitors > 0:
		return plural(monitors, "monitor")
	}
	return plural(agents, "agent")
}

func plural(n int, w string) string {
	if n == 1 {
		return "1 " + w
	}
	return itoa(n) + " " + w + "s"
}

func (d *Tasks) detailView(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	r := *d.detail
	s := env.Session
	var body []string
	kv := func(k, v string) {
		body = append(body, "  "+th.Render(theme.Subtle, term.PadRight(k+":", 10))+term.TruncateWith(term.Sanitize(v, term.Inline), w-14, g.Ellipsis))
	}
	hint := "← to go back · x to stop · enter/space to close · esc to close"
	switch r.kind {
	case TaskShell, TaskMonitor:
		var cmd, status string
		var started time.Time
		var ended *time.Time
		if r.kind == TaskShell && r.child != "" {
			// A subagent's shell, as listed (the parent mirrors no
			// process record for it).
			c := s.Agents().Get(r.child)
			if c == nil {
				break
			}
			cmd, status = c.ShellCommand, "running · "+c.TypeName()+" subagent"
			for _, p := range c.ShellProcs {
				if p.ID == r.id {
					cmd, started = p.Command, p.StartedAt
				}
			}
			if !c.Live() {
				status, hint = "done", "← to go back · enter/space to close · esc to close"
			}
		} else if r.kind == TaskShell {
			p := s.Background().Process(r.id)
			if p == nil {
				break
			}
			cmd, status, started, ended = p.Command, procStatus(p), p.StartedAt, p.EndedAt
			r.label = p.Label() // the description, where the list has the command
			if !p.Running() {
				hint = "← to go back · enter/space to close · esc to close"
			}
		} else {
			m := s.Background().Monitor(r.id)
			if m == nil {
				break
			}
			cmd, status, started, ended = m.Command, monStatus(m), m.CreatedAt, m.EndedAt
			if p := s.Background().Process(m.ProcessID); cmd == "" && p != nil {
				cmd = p.Command
			}
			if !m.Active() {
				hint = "← to go back · enter/space to close · esc to close"
			}
		}
		body = append(body, "  "+th.Render(theme.TextStrong, term.TruncateWith(term.Sanitize(r.label, term.Inline), w-2, g.Ellipsis)),
			"  "+th.Render(theme.Subtle, r.kind))
		kv("Status", status)
		if !started.IsZero() {
			end := env.Now
			if ended != nil {
				end = *ended
			}
			kv("Runtime", anim.FormatElapsed(end.Sub(started).Truncate(time.Second)))
		}
		if r.kind == TaskMonitor {
			kv("Script", cmd)
		} else {
			kv("Command", cmd)
		}
		body = append(body, d.outputBox(env, w, max(h-len(body)-6, 3))...)
	case TaskAgent:
		c := s.Agents().Get(r.id)
		if c == nil {
			break
		}
		// Claude Code 2.1.339's agent detail (live capture 2026-12-09):
		//
		//	Long job
		//	general-purpose · 32s · 22.5k tokens · 1 tool · Haiku 5.5
		//
		//	Progress
		//	› Bash(python3 -c "import time; time.sleep(280)")
		//
		//	Prompt
		//	<the delegation prompt, two lines>
		//
		//	← to go back · x to stop · f to foreground · enter/space to close · esc to close
		//
		// `ctrl+x ctrl+k to stop all agents` joins while more than one
		// agent runs (claude-code-subagents.md B12).
		hint = "← to go back · enter/space to close · esc to close"
		if c.Live() {
			hint = "← to go back · x to stop · f to foreground · enter/space to close · "
			if agentsRunning(s) > 1 {
				hint += stopAllKeys(env) + " to stop all agents · "
			}
			hint += "esc to close"
		}
		body = append(body, "  "+th.Render(theme.TextStrong, term.TruncateWith(term.Sanitize(c.Label(), term.Inline), w-2, g.Ellipsis)))
		end := env.Now
		if !c.Live() && !c.EndedAt.IsZero() {
			end = c.EndedAt
		}
		meta := []string{c.TypeName(), anim.FormatElapsed(end.Sub(c.StartedAt).Truncate(time.Second))}
		if n := agentTokens(c); n > 0 {
			meta = append(meta, anim.FormatTokens(n)+" tokens")
		}
		if c.Usage != nil && c.Usage.ToolCalls > 0 {
			meta = append(meta, plural(c.Usage.ToolCalls, "tool"))
		} else if n := c.ToolUseCount; n > 0 {
			meta = append(meta, plural(n, "tool"))
		}
		if c.Model != "" {
			meta = append(meta, modelDisplay(env, c.Model))
		}
		if c.WorktreeBranch != "" {
			// sxh addition (AGENT-15): the branch of an isolated agent.
			meta = append(meta, c.WorktreeBranch)
		}
		body = append(body, "  "+th.Render(theme.Subtle, term.TruncateWith(term.Sanitize(strings.Join(meta, " · "), term.Inline), w-2, g.Ellipsis)))
		if len(c.Attention) > 0 {
			// sxh addition (docs/differences-from-cc.md): a request of
			// the agent waits for the person. Claude Code 2.1.346's
			// detail view has no Status row for a running agent.
			body = append(body, "")
			kv("Status", "waiting for "+map[bool]string{true: "an answer", false: "approval"}[c.Attention[0].Kind == "interaction"])
		}
		if len(c.ToolCalls) > 0 {
			body = append(body, "", "  "+th.Render(theme.TextStrong, "Progress"))
			for i, t := range c.ToolCalls {
				row := term.TruncateWith(term.Sanitize(t, term.Inline), w-4, g.Ellipsis)
				if i == len(c.ToolCalls)-1 {
					body = append(body, "  "+g.Message+" "+row) // the newest call
				} else {
					body = append(body, "    "+th.Render(theme.Subtle, row))
				}
			}
		}
		prompt := c.Prompt
		if call := s.ToolCallItem(c.CallID); prompt == "" && call != nil {
			// The Agent call of this session names it.
			_, _, args := call.ToolCall()
			var a struct {
				Prompt string `json:"prompt"`
			}
			_ = json.Unmarshal(args, &a)
			prompt = a.Prompt
		}
		if prompt != "" {
			body = append(body, "", "  "+th.Render(theme.TextStrong, "Prompt"))
			for i, l := range term.Wrap(term.Sanitize(prompt, term.Prose), w-4) {
				if i == 2 {
					break
				}
				body = append(body, "  "+l)
			}
		}
	}
	if len(body) == 0 {
		body = []string{"  " + th.Render(theme.Subtle, "This task is no longer listed.")}
		hint = "← to go back · esc to close"
	}
	f := Frame{RuleTok: theme.RuleDashed, Margin: 2, Hint: term.TruncateWith(hint, w-2, g.Ellipsis)}
	return f.Render(env, body, w, h)
}

func agentTokens(c *state.Subagent) int64 {
	return c.TotalTokens()
}

// outputBox renders the rounded Output box and the `Showing N lines` row.
func (d *Tasks) outputBox(env Env, w, room int) []string {
	th, g := env.Theme, env.Glyphs
	pid := d.detailProcess(env)
	text := ""
	note := ""
	b := d.logs[pid]
	p := env.Session.Background().Process(pid)
	switch {
	case !env.HasGate("process_logs"):
		note = "output needs daemon process logs (process_logs)"
	case b == nil || (b.loading && b.text == ""):
		note = "loading output" + g.Ellipsis
	case b.err != "":
		note = "output unavailable: " + b.err
	default:
		text = b.text
	}
	// Live output past what the log page holds.
	if p != nil && p.Tail != "" {
		end := int64(0)
		if b != nil {
			end = b.from + int64(len(b.text))
		}
		if b == nil || b.text == "" {
			if note == "" || strings.HasPrefix(note, "loading") {
				text, note = p.Tail, ""
			}
		} else if p.TailFrom >= 0 && p.TailFrom+int64(len(p.Tail)) > end {
			skip := end - p.TailFrom
			if skip >= 0 && skip < int64(len(p.Tail)) {
				text += p.Tail[skip:]
			}
		}
	}
	out := []string{"", "  " + th.Render(theme.TextStrong, "Output")}
	inner := max(w-6, 4)
	top := "  " + g.RoundTL + strings.Repeat(g.BoxH, inner+2) + g.RoundTR
	bot := "  " + g.RoundBL + strings.Repeat(g.BoxH, inner+2) + g.RoundBR
	box := func(l string) string {
		return "  " + g.BoxV + " " + term.PadRight(term.TruncateWith(l, inner, g.Ellipsis), inner) + " " + g.BoxV
	}
	if note != "" {
		return append(out, top, box(th.Render(theme.Subtle, note)), bot)
	}
	lines := strings.Split(strings.TrimRight(term.Sanitize(text, term.ToolOutput), "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}
	if len(lines) == 0 {
		return append(out, top, box(th.Render(theme.Subtle, "(no output yet)")), bot)
	}
	h := min(max(room-4, 1), 10)
	if env.Session != nil && room > 20 {
		h = room - 4
	}
	d.scroll = min(d.scroll, max(len(lines)-h, 0))
	end := len(lines) - d.scroll
	start := max(end-h, 0)
	out = append(out, top)
	for _, l := range lines[start:end] {
		out = append(out, box(l))
	}
	out = append(out, bot)
	showing := "Showing " + plural(end-start, "line")
	if p != nil && p.LogTruncated && start == 0 {
		showing += " · older output dropped (log cap)"
	}
	if start > 0 || (b != nil && !b.complete && b.from > 0) {
		showing += " · ↑/↓ to scroll"
	}
	if d.scroll > 0 {
		showing += " · " + itoa(d.scroll) + " below"
	}
	return append(out, "  "+th.Render(theme.Subtle, showing))
}

// Fit lines helper for callers wanting the pane's lines at a width.
var _ = layout.Fit
