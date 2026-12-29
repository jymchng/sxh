package dialogs

import (
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The /workflows dialog (Claude Code 2.1.337's "Dynamic workflows";
// WF-14): the session's workflow runs, newest first; a run's phases and
// agents (side by side when the pane is at least 64 columns wide); an
// agent's card. Keys as Claude Code's: x stops the selected agent
// (workflow.agent.skip) or, at the phases level, the run
// (workflow.stop); r restarts the selected agent (workflow.agent.retry);
// p pauses or resumes the run (workflow.pause, workflow.resume); f
// filters the agents by state; s saves the run's script
// (workflow.save); space closes. It reads the mirror
// (state.Session.Workflows) and asks the app with intents.

// WorkflowsID is the dialog id.
const WorkflowsID = "workflows"

// WorkflowStopIntent asks the app to stop a run.
type WorkflowStopIntent struct{ TaskID string }

// WorkflowPauseIntent asks the app to pause a run (workflow.pause).
type WorkflowPauseIntent struct{ TaskID string }

// WorkflowResumeIntent asks the app to resume a paused run
// (workflow.resume).
type WorkflowResumeIntent struct{ TaskID string }

// WorkflowAgentIntent asks the app to stop (skip) or restart one agent
// (workflow.agent.skip, workflow.agent.retry).
type WorkflowAgentIntent struct {
	TaskID, AgentID string
	Retry           bool
}

// WorkflowSaveIntent asks the app to save a run's script.
type WorkflowSaveIntent struct {
	TaskID, Name, Scope string
	Overwrite           bool
}

// WorkflowSaveResult reports a save to the dialog (Err "" on success;
// Exists names the file a save without overwrite would replace).
type WorkflowSaveResult struct {
	Path, Name, Err, Exists string
}

type wfMode int

const (
	wfList wfMode = iota
	wfDetail
	wfAgent
	wfSave
)

// Workflows is the /workflows dialog.
type Workflows struct {
	mode     wfMode
	fromList bool
	sel      int    // run row
	taskID   string // the run in detail
	phase    int
	agent    int
	level    string // "phases" | "agents" in detail
	filter   string // the agents' filter (f): agentFilters
	scroll   int    // the agent card's scroll (j/k)
	// save form
	name      string
	scope     string // "project" | "user"
	exists    string
	saving    bool
	saveErr   string
	prevMode  wfMode
	stopAsked map[string]time.Time
	// fromTasks: opened on a run from the Background dialog; esc goes
	// back there.
	fromTasks bool
}

// WorkflowBackToTasksMsg reopens the Background dialog a workflow's
// panel was opened from.
type WorkflowBackToTasksMsg struct{}

// NewWorkflowsOn builds the dialog on one run (the panel row of a
// workflow opens it; esc closes it).
func NewWorkflowsOn(taskID string) *Workflows {
	d := NewWorkflows()
	d.mode, d.taskID = wfDetail, taskID
	return d
}

// NewWorkflowsRun builds the dialog on one run, opened from the
// Background dialog.
func NewWorkflowsRun(taskID string) *Workflows {
	d := NewWorkflows()
	d.mode, d.taskID, d.fromTasks = wfDetail, taskID, true
	return d
}

// NewWorkflows builds the dialog.
func NewWorkflows() *Workflows {
	return &Workflows{level: "phases", scope: "project", stopAsked: map[string]time.Time{}}
}

func (d *Workflows) ID() string                 { return WorkflowsID }
func (d *Workflows) Placement() Placement       { return Pane }
func (d *Workflows) Modal() bool                { return true }
func (d *Workflows) Contexts() []keymap.Context { return []keymap.Context{keymap.Tasks, keymap.Select} }
func (d *Workflows) Sync(env Env, ch state.Change) tea.Cmd {
	return nil
}
func (d *Workflows) Height(env Env, w int) int { return len(d.View(env, w, 1<<20)) }

func (d *Workflows) runs(env Env) []*state.Workflow {
	if env.Session == nil {
		return nil
	}
	return env.Session.Workflows()
}

func (d *Workflows) cur(env Env) *state.Workflow {
	if env.Session == nil {
		return nil
	}
	if d.taskID != "" {
		return env.Session.Workflow(d.taskID)
	}
	rows := d.runs(env)
	if len(rows) == 0 {
		return nil
	}
	d.sel = min(max(d.sel, 0), len(rows)-1)
	return rows[d.sel]
}

// wfPhase is a phase of the detail view.
type wfPhase struct {
	title       string
	agents      []state.WorkflowRow
	done, total int
	status      string // not-started | running | done | failed
}

// phasesOf groups a run's agents by phase, in the order the meta
// declares them, then the order they appeared.
func phasesOf(w *state.Workflow) []wfPhase {
	var out []wfPhase
	at := map[string]int{}
	add := func(t string) int {
		if i, ok := at[t]; ok {
			return i
		}
		at[t] = len(out)
		out = append(out, wfPhase{title: t, status: "not-started"})
		return len(out) - 1
	}
	for _, p := range w.Phases {
		add(p.Title)
	}
	for _, r := range w.Progress {
		if r.Type == "workflow_phase" && r.Title != "" {
			add(r.Title)
		}
	}
	for _, a := range w.Agents() {
		t := a.PhaseTitle
		if t == "" {
			t = w.Name
			if t == "" {
				t = "Agents"
			}
		}
		i := add(t)
		out[i].agents = append(out[i].agents, a)
	}
	for i := range out {
		p := &out[i]
		p.total = len(p.agents)
		failed, running := false, false
		for _, a := range p.agents {
			switch agentState(a, w) {
			case "done":
				p.done++
			case "failed":
				failed = true
			case "running", "queued":
				running = true
			}
		}
		switch {
		case p.total == 0:
		case failed:
			p.status = "failed"
		case running:
			p.status = "running"
		case p.done == p.total:
			p.status = "done"
		default:
			p.status = "done"
		}
	}
	return out
}

// agentState is Claude Code's Et: running, queued, done, failed,
// skipped, blocked or interrupted.
func agentState(a state.WorkflowRow, w *state.Workflow) string {
	active := w.Running()
	switch a.State {
	case "done":
		return "done"
	case "error":
		switch {
		case a.Skipped:
			return "skipped"
		case a.Blocked:
			return "blocked"
		case !active && endedWithRun(a):
			return "interrupted"
		}
		return "failed"
	}
	if !active {
		return "interrupted"
	}
	if a.QueuedAt > 0 && a.StartedAt == 0 {
		return "queued"
	}
	return "running"
}

// endedWithRun is Claude Code's Y$r: the agent was still running when
// its run ended.
func endedWithRun(a state.WorkflowRow) bool {
	return a.Error == "stopped" || a.Error == "ended with the run"
}

// agentActive is Claude Code's Wt: the agent is running (or queued).
func agentActive(a state.WorkflowRow) bool { return a.State == "start" || a.State == "progress" }

// agentGlyph is Claude Code's Ue.
func agentGlyph(env Env, st string) string {
	th, g := env.Theme, env.Glyphs
	switch st {
	case "done":
		return th.Render(theme.Success, g.Check)
	case "failed":
		return th.Render(theme.Error, g.Cross)
	case "skipped":
		return th.Render(theme.Subtle, g.Cross)
	case "blocked":
		return th.Render(theme.Suggestion, g.Cross)
	case "queued", "interrupted":
		return th.Render(theme.Subtle, "◌")
	}
	return th.Render(theme.Subtle, g.Bullet)
}

// agentFilters are the f filter's states, in order (Claude Code's Dt);
// filterNames name them (In).
var agentFilters = []string{"all", "running", "queued", "failed", "done", "skipped", "blocked", "interrupted"}

var filterNames = map[string]string{"queued": "Queued", "running": "Running", "done": "Completed", "failed": "Failed",
	"skipped": "Skipped", "blocked": "Blocked", "interrupted": "Stopped"}

// countText is Claude Code's ge: "3 agents", or "showing 2 running".
func countText(n int, filter string) string {
	if filter != "" {
		return "showing " + strconv.Itoa(n) + " " + filter
	}
	return plural(n, "agent")
}

// emptyText is Claude Code's $n.
func emptyText(p wfPhase, filter string) string {
	if p.status == "not-started" {
		return "Not started yet"
	}
	if filter != "" {
		return "No " + filter + " agents"
	}
	return "No agents"
}

func statusIcon(env Env, status string) string {
	th, g := env.Theme, env.Glyphs
	switch status {
	case "completed", "done":
		return th.Render(theme.Success, g.Check)
	case "failed", "killed":
		return th.Render(theme.Error, g.Cross)
	case "paused":
		return th.Render(theme.Subtle, g.Pause)
	}
	return th.Render(theme.Warning, g.Spinner[0])
}

func (d *Workflows) toDetail(w *state.Workflow, fromList bool) {
	d.mode, d.taskID, d.fromList = wfDetail, w.TaskID, fromList
	d.phase, d.agent, d.level, d.filter, d.scroll = 0, 0, "phases", "all", 0
}

func (d *Workflows) stop(env Env, w *state.Workflow) tea.Cmd {
	if w == nil || !w.Running() {
		return nil
	}
	if t, ok := d.stopAsked[w.TaskID]; ok && env.Now.Sub(t) < 5*time.Second {
		return nil
	}
	d.stopAsked[w.TaskID] = env.Now
	return emitMsg(WorkflowStopIntent{TaskID: w.TaskID})
}

func (d *Workflows) startSave(w *state.Workflow) {
	if w == nil {
		return
	}
	d.prevMode, d.mode = d.mode, wfSave
	d.taskID = w.TaskID
	d.name = w.Name
	if d.name == "" {
		d.name = slugName(w.Description)
	}
	d.exists, d.saveErr, d.saving = "", "", false
}

// slugName is Claude Code's WRe.
func slugName(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "workflow"
	}
	return out
}

// SaveDone reports a save's outcome.
func (d *Workflows) SaveDone(r WorkflowSaveResult) tea.Cmd {
	d.saving = false
	switch {
	case r.Exists != "":
		d.exists = r.Exists
	case r.Err != "":
		d.saveErr = r.Err
	default:
		return Close(WorkflowsID, "Saved workflow to "+r.Path+". Run it as /"+r.Name+` or Workflow({name: "`+r.Name+`"}) in future sessions.`)
	}
	return nil
}

func (d *Workflows) back(env Env) tea.Cmd {
	switch d.mode {
	case wfSave:
		d.mode = d.prevMode
		if d.mode == wfList {
			d.taskID = ""
		}
	case wfAgent:
		d.mode = wfDetail
	case wfDetail:
		if d.level == "agents" {
			d.level = "phases"
			return nil
		}
		if d.fromList {
			d.mode, d.taskID = wfList, ""
			return nil
		}
		if d.fromTasks {
			return tea.Batch(Close(WorkflowsID, ""), emitMsg(WorkflowBackToTasksMsg{}))
		}
		return Close(WorkflowsID, "")
	default:
		return Close(WorkflowsID, "")
	}
	return nil
}

// level is Claude Code's J: "phases", "agents" or "agent".
func (d *Workflows) lvl() string {
	if d.mode == wfAgent {
		return "agent"
	}
	if d.level == "agents" {
		return "agents"
	}
	return "phases"
}

// filterLabel is the active filter's name in lower case ("" for all or
// at the phases level).
func (d *Workflows) filterLabel() string {
	if d.filter == "" || d.filter == "all" || d.lvl() == "phases" {
		return ""
	}
	return strings.ToLower(filterNames[d.filter])
}

// shown is the selected phase with the agent filter applied (Claude
// Code's et).
func (d *Workflows) shown(w *state.Workflow, ph []wfPhase) (wfPhase, bool) {
	if len(ph) == 0 {
		return wfPhase{}, false
	}
	d.phase = min(max(d.phase, 0), len(ph)-1)
	p := ph[d.phase]
	if d.filterLabel() == "" {
		return p, true
	}
	var keep []state.WorkflowRow
	for _, a := range p.agents {
		if agentState(a, w) == d.filter {
			keep = append(keep, a)
		}
	}
	p.agents = keep
	return p, true
}

// selected is the agent under the cursor (Claude Code's nt).
func (d *Workflows) selected(w *state.Workflow) (state.WorkflowRow, bool) {
	if w == nil || d.lvl() == "phases" {
		return state.WorkflowRow{}, false
	}
	p, ok := d.shown(w, phasesOf(w))
	if !ok || len(p.agents) == 0 {
		return state.WorkflowRow{}, false
	}
	d.agent = min(max(d.agent, 0), len(p.agents)-1)
	return p.agents[d.agent], true
}

// controls reports which of x (stop agent / stop workflow), r, p apply.
func (d *Workflows) controls(w *state.Workflow) (stopAgent, stopRun, restart, pause, resume bool) {
	if w == nil {
		return
	}
	if a, ok := d.selected(w); ok && agentActive(a) && a.AgentID != "" && w.Running() {
		stopAgent, restart = true, true
	}
	stopRun = w.Running() && d.lvl() == "phases"
	pause = w.Running()
	// Claude Code 2.1.345: p also resumes a failed or a stopped run.
	resume = (w.Status == "paused" || w.Status == "failed" || w.Status == "killed") && w.ScriptPath != "" && w.RunID != ""
	return
}

// cycleFilter is Claude Code's ui: the next filter whose state some
// agent of the phase has.
func (d *Workflows) cycleFilter(w *state.Workflow) {
	ph := phasesOf(w)
	if len(ph) == 0 {
		return
	}
	p := ph[min(max(d.phase, 0), len(ph)-1)]
	have := map[string]bool{}
	for _, a := range p.agents {
		have[agentState(a, w)] = true
	}
	cur := d.filter
	if cur == "" {
		cur = "all"
	}
	i := 0
	for k, f := range agentFilters {
		if f == cur {
			i = k
		}
	}
	for range agentFilters {
		i = (i + 1) % len(agentFilters)
		if f := agentFilters[i]; f == "all" || have[f] {
			break
		}
	}
	d.filter, d.agent, d.scroll = agentFilters[i], 0, 0
}

// HandleAction implements Dialog.
func (d *Workflows) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if d.mode == wfSave {
		switch a {
		case keymap.SelectCancel, keymap.AppEscape:
			return true, d.back(env)
		case keymap.SelectAccept:
			if d.saving || strings.TrimSpace(d.name) == "" {
				return true, nil
			}
			d.saving, d.saveErr = true, ""
			return true, emitMsg(WorkflowSaveIntent{TaskID: d.taskID, Name: strings.TrimSpace(d.name), Scope: d.scope, Overwrite: d.exists != ""})
		}
		text := key
		if key == "space" {
			text = " "
		}
		d.editName(key, text)
		return true, nil
	}
	runs := d.runs(env)
	if d.mode == wfList && len(runs) == 1 && d.taskID == "" {
		d.toDetail(runs[0], false)
	}
	w := d.cur(env)
	switch a {
	case keymap.SelectPrev, keymap.SelectNext:
		delta := 1
		if a == keymap.SelectPrev {
			delta = -1
		}
		if d.mode == wfAgent && (key == "j" || key == "k") {
			// j/k scroll the agent card; ↑/↓ switch agent.
			d.scroll = max(d.scroll+delta, 0)
			return true, nil
		}
		d.move(env, delta)
	case keymap.SelectAccept:
		return true, d.enter(w)
	case TaskStop:
		if d.mode == wfList {
			return true, d.stop(env, w)
		}
		stopAgent, stopRun, _, _, _ := d.controls(w)
		switch {
		case stopAgent:
			ag, _ := d.selected(w)
			return true, emitMsg(WorkflowAgentIntent{TaskID: w.TaskID, AgentID: ag.AgentID})
		case stopRun:
			return true, d.stop(env, w)
		}
	case TaskForeground: // f
		if d.mode == wfDetail && d.level == "agents" && w != nil && len(phasesOf(w)) > 0 {
			d.cycleFilter(w)
		}
	case TaskBack: // left
		return true, d.back(env)
	case TaskClose: // space: Claude Code closes the dialog
		if d.mode != wfList {
			return true, Close(WorkflowsID, "")
		}
	case keymap.SelectCancel, keymap.AppEscape:
		return true, d.back(env)
	}
	return true, nil
}

// enter is Enter (and →): a run's detail, a phase's agents, an agent's
// card (the filter is reset, the agent kept: Claude Code's di).
func (d *Workflows) enter(w *state.Workflow) tea.Cmd {
	if w == nil {
		return nil
	}
	switch d.mode {
	case wfList:
		d.toDetail(w, true)
	case wfDetail:
		ph := phasesOf(w)
		if len(ph) == 0 {
			break
		}
		if d.level == "phases" {
			if len(ph[min(d.phase, len(ph)-1)].agents) > 0 {
				d.level, d.agent, d.filter, d.scroll = "agents", 0, "all", 0
			}
			break
		}
		ag, ok := d.selected(w)
		if !ok {
			break
		}
		if d.filterLabel() != "" {
			d.filter = "all"
			for i, a := range ph[d.phase].agents {
				if a.Index == ag.Index {
					d.agent = i
				}
			}
		}
		d.mode, d.scroll = wfAgent, 0
	}
	return nil
}

func (d *Workflows) move(env Env, delta int) {
	switch d.mode {
	case wfList:
		d.sel += delta
		d.cur(env)
	case wfDetail, wfAgent:
		w := d.cur(env)
		if w == nil {
			return
		}
		ph := phasesOf(w)
		if len(ph) == 0 {
			return
		}
		d.phase = min(max(d.phase, 0), len(ph)-1)
		if d.level == "phases" && d.mode == wfDetail {
			d.phase = min(max(d.phase+delta, 0), len(ph)-1)
			d.agent, d.scroll = 0, 0
			return
		}
		p, _ := d.shown(w, ph)
		d.agent = min(max(d.agent+delta, 0), max(len(p.agents)-1, 0))
		d.scroll = 0
	}
}

// editName edits the save form: typing, backspace, tab switches the
// scope.
func (d *Workflows) editName(key, text string) {
	switch key {
	case "tab", "shift+tab":
		if d.scope == "project" {
			d.scope = "user"
		} else {
			d.scope = "project"
		}
	case "backspace":
		if r := []rune(d.name); len(r) > 0 {
			d.name = string(r[:len(r)-1])
		}
	default:
		if text == "" || len([]rune(text)) != 1 || strings.ContainsAny(text, "\r\n\t") {
			return
		}
		d.name += text
	}
	d.exists, d.saveErr = "", ""
}

// HandleKey implements Dialog: s saves, r restarts the selected agent,
// p pauses or resumes the run; typing edits the save form's name, tab
// switches its scope.
func (d *Workflows) HandleKey(env Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	k := msg.String()
	if d.mode == wfSave {
		d.editName(k, msg.Text)
		return true, nil
	}
	w := d.cur(env)
	switch k {
	case "s":
		if w != nil && w.ScriptPath != "" {
			d.startSave(w)
		}
	case "r":
		if _, _, restart, _, _ := d.controls(w); restart && d.mode != wfList {
			ag, _ := d.selected(w)
			return true, emitMsg(WorkflowAgentIntent{TaskID: w.TaskID, AgentID: ag.AgentID, Retry: true})
		}
	case "p":
		if d.mode == wfList {
			break
		}
		if _, _, _, pause, resume := d.controls(w); pause {
			return true, emitMsg(WorkflowPauseIntent{TaskID: w.TaskID})
		} else if resume {
			return true, tea.Batch(emitMsg(WorkflowResumeIntent{TaskID: w.TaskID}), Close(WorkflowsID, ""))
		}
	case "right":
		return true, d.enter(w)
	}
	return true, nil
}

func wfMeta(env Env, w *state.Workflow) string {
	meta := []string{anim.FormatElapsed(w.Elapsed(env.Now))}
	if w.AgentCount > 0 {
		meta = append(meta, plural(w.AgentCount, "agent"))
	}
	if w.Tokens > 0 {
		meta = append(meta, anim.FormatTokens(w.Tokens)+" tokens")
	}
	return strings.Join(meta, " · ")
}

// wfElapsed is a time as the workflow panel and row write it: `45s`,
// `1m41s`, without the blank of other rows (Claude Code 2.1.358, live).
func wfElapsed(d time.Duration) string {
	return strings.ReplaceAll(anim.FormatElapsed(d.Truncate(time.Second)), " ", "")
}

func wfLabel(w *state.Workflow) string {
	switch {
	case w.Name != "":
		return w.Name
	case w.Description != "":
		return w.Description
	}
	return "Dynamic workflow"
}

// View implements Dialog.
func (d *Workflows) View(env Env, w, h int) []string {
	runs := d.runs(env)
	if d.mode == wfList && len(runs) == 1 && d.taskID == "" {
		d.toDetail(runs[0], false)
	}
	switch d.mode {
	case wfSave:
		return d.viewSave(env, w, h)
	case wfDetail, wfAgent:
		if r := d.cur(env); r != nil {
			return d.viewDetail(env, r, w, h)
		}
		d.mode, d.taskID = wfList, ""
	}
	return d.viewList(env, runs, w, h)
}

func (d *Workflows) viewList(env Env, runs []*state.Workflow, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	body := []string{"  " + th.Render(theme.TextStrong, "Dynamic workflows")}
	if len(runs) == 0 {
		body = append(body, "", "  "+"No dynamic workflows yet", "  "+th.Render(theme.Subtle, "Ask the model to run a workflow and it shows here"))
		f := Frame{RuleTok: theme.RuleDashed, Margin: 2, Hint: "esc to close"}
		return f.Render(env, body, w, h)
	}
	running := 0
	for _, r := range runs {
		if r.Running() {
			running++
		}
	}
	var sub []string
	if running > 0 {
		sub = append(sub, strconv.Itoa(running)+" running")
	}
	if done := len(runs) - running; done > 0 {
		sub = append(sub, strconv.Itoa(done)+" completed")
	}
	body = append(body, "  "+th.Render(theme.Subtle, strings.Join(sub, " · ")), "")
	d.cur(env)
	for i, r := range runs {
		marker := "  "
		if i == d.sel {
			marker = th.Render(theme.Suggestion, g.Prompt) + " "
		}
		right := wfMeta(env, r)
		avail := max(w-8-term.Width(right)-3, 8)
		label := term.PadRight(term.TruncateWith(term.Sanitize(wfLabel(r), term.Inline), avail, g.Ellipsis), avail)
		body = append(body, "  "+marker+statusIcon(env, r.Status)+" "+label+"   "+th.Render(theme.Subtle, right))
	}
	hints := []string{"↑/↓ to navigate", "enter to view"}
	if cur := d.cur(env); cur != nil && cur.Running() {
		hints = append(hints, "x to stop")
	}
	hints = append(hints, "s to save", "esc to close")
	f := Frame{RuleTok: theme.RuleDashed, Margin: 2, Hint: term.TruncateWith(strings.Join(hints, " · "), w-2, g.Ellipsis)}
	return f.Render(env, body, w, h)
}

func agentStats(env Env, a state.WorkflowRow, w *state.Workflow) (model, stats, tm string) {
	st := agentState(a, w)
	var s []string
	if a.Isolation != "" {
		s = append(s, a.Isolation)
	}
	if a.Tokens > 0 {
		s = append(s, anim.FormatTokens(a.Tokens)+" tokens")
	}
	if st == "running" && a.LastProgressAt > 0 {
		if idle := env.Now.Sub(time.UnixMilli(a.LastProgressAt)); idle >= 30*time.Second {
			s = append(s, "idle "+anim.FormatElapsed(idle))
		}
	}
	switch st {
	case "queued":
		s = append(s, "queued")
	case "interrupted":
		s = append(s, "stopped")
	case "skipped", "blocked", "failed":
		s = append(s, st)
	}
	var dur time.Duration
	switch {
	case a.DurationMs > 0:
		dur = time.Duration(a.DurationMs) * time.Millisecond
	case st == "running" && a.StartedAt > 0:
		dur = max(env.Now.Sub(time.UnixMilli(a.StartedAt)), 0)
	}
	if dur > 0 || st == "done" {
		tm = wfElapsed(dur)
	}
	return modelDisplay(env, a.Model), strings.Join(s, " · "), tm
}

func (d *Workflows) viewDetail(env Env, r *state.Workflow, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	ph := phasesOf(r)
	if len(ph) > 0 {
		d.phase = min(max(d.phase, 0), len(ph)-1)
	}
	status := map[string]string{"running": "Running", "completed": "Completed", "failed": "Failed", "killed": "Stopped", "paused": "Paused"}[r.Status]
	if status == "" {
		status = "Running"
	}
	// Claude Code 2.1.358 (live): the name in bold, then the description
	// with the run's count at the right end, two cells from the edge:
	//
	//	ztuwf
	//	a terminal workflow                    1/1 agent · 1m41s · done
	done, total := 0, 0
	for _, p := range ph {
		done, total = done+p.done, total+p.total
	}
	total = max(total, r.AgentCount)
	right := strconv.Itoa(done) + "/" + plural(total, "agent") + " · " + wfElapsed(r.Elapsed(env.Now))
	if !r.Running() {
		// `done` was seen; the other words are sxh's.
		word := map[string]string{"completed": "done", "failed": "failed", "killed": "stopped", "paused": "paused"}[r.Status]
		right += " · " + nonEmptyStr(word, strings.ToLower(status))
	}
	desc := ""
	if r.Description != "" && r.Description != r.Name {
		desc = term.TruncateWith(term.Sanitize(r.Description, term.Inline), max(w-4-term.Width(right)-2, 4), g.Ellipsis)
	}
	body := []string{"  " + th.Render(theme.TextStrong, term.Sanitize(wfLabel(r), term.Inline)),
		"  " + th.Render(theme.Subtle, desc) + strings.Repeat(" ", max(w-4-term.Width(desc)-term.Width(right), 1)) + th.Render(theme.Subtle, right),
		""}
	lvl := d.lvl()
	shown, _ := d.shown(r, ph)
	if len(shown.agents) > 0 {
		d.agent = min(max(d.agent, 0), len(shown.agents)-1)
	}
	filter := d.filterLabel()
	// v is the dialog's width (Claude Code's v); Ge the room inside the
	// two-column box.
	// (2.1.358, live: the box ends two cells before the edge.)
	v := w - 4
	ge := v - 7
	viewport := max(3, h-len(body)-4)
	cardLines := 0
	switch {
	case len(ph) == 0:
		body = append(body, "  No agents yet.")
	case lvl == "agent" && len(shown.agents) > 0:
		a := shown.agents[d.agent]
		pi := 14
		for _, x := range shown.agents {
			pi = max(pi, 4+term.Width(x.Label))
		}
		cr := max(12, min(30, pi, ge-30))
		on := ge - cr
		if v >= 64 && on >= 30 {
			card := d.cardBody(env, r, a, on)
			cardLines = len(card)
			vp := min(viewport, max(len(shown.agents), len(card), 1))
			body = append(body, d.agentColumns(env, r, shown, a, card, cr, on, vp, filter)...)
			viewport = vp
		} else {
			card := d.cardBody(env, r, a, v-4)
			cardLines = len(card)
			d.scroll = min(d.scroll, max(len(card)-viewport, 0))
			body = append(body, "  "+th.Render(theme.Suggestion, term.Sanitize(a.Label, term.Inline))+th.Render(theme.Subtle, " · "+strconv.Itoa(d.agent+1)+"/"+strconv.Itoa(len(shown.agents))))
			end := min(len(card), d.scroll+viewport)
			for _, l := range card[d.scroll:end] {
				body = append(body, "  "+l)
			}
		}
	default:
		yi := 14
		for i, p := range ph {
			yi = max(yi, 2+term.Width(phaseIcon(env, p, i, true))+1+term.Width(p.title)+countWidth(p))
		}
		br := max(12, min(34, yi, ge-24))
		wr := ge - br
		if v >= 64 && wr >= 20 {
			vp := min(viewport, max(len(ph), len(shown.agents), 1))
			body = append(body, d.phaseColumns(env, r, ph, shown, br, wr, vp, filter)...)
			break
		}
		for i, p := range ph {
			marker := "  "
			if i == d.phase && lvl == "phases" {
				marker = th.Render(theme.Suggestion, g.Prompt) + " "
			}
			count := ""
			if p.total > 0 {
				count = " " + th.Render(theme.Subtle, strconv.Itoa(p.done)+"/"+strconv.Itoa(p.total))
			}
			body = append(body, "  "+marker+phaseIcon(env, p, i, false)+" "+term.Sanitize(p.title, term.Inline)+count)
		}
		body = append(body, "", "  "+th.Render(theme.Suggestion, term.Sanitize(shown.title, term.Inline))+th.Render(theme.Subtle, " · "+countText(len(shown.agents), filter)))
		if len(shown.agents) == 0 {
			body = append(body, "    "+th.Render(theme.Subtle, emptyText(shown, filter)))
		}
		lw := labelWidth(shown.agents, v-4-5)
		for i, a := range shown.agents {
			body = append(body, "  "+d.agentRow(env, r, a, i, lvl == "agents", lw, v-4))
		}
	}
	hint := d.hints(r, ph, w, cardLines > viewport)
	f := Frame{RuleTok: theme.RuleDashed, Margin: 2, Hint: hint}
	return f.Render(env, body, w, h)
}

// hints is Claude Code's Ze: the keys that apply, the least needed
// dropped first while the line is wider than the dialog. The form is
// 2.1.346's "<key> to <action>" (capture cc-2.1.346/workflows).
func (d *Workflows) hints(r *state.Workflow, ph []wfPhase, w int, scrolls bool) string {
	lvl := d.lvl()
	stopAgent, stopRun, restart, pause, resume := d.controls(r)
	te := len(ph) > 0
	type hint struct{ chord, text string }
	var hs []hint
	add := func(chord, text string, ok bool) {
		if ok {
			hs = append(hs, hint{chord, text})
		}
	}
	nav := "navigate"
	if lvl == "agent" {
		nav = "switch agent"
	}
	add("↑/↓", "↑/↓ to "+nav, lvl == "agent" || te)
	add("j/k", "j/k to scroll", lvl == "agent" && scrolls)
	switch {
	case stopAgent:
		add("x", "x to stop", true)
	case stopRun:
		if w < 40 {
			add("x", "x to stop", true)
		} else {
			add("x", "x to stop workflow", true)
		}
	}
	add("r", "r to restart", restart)
	switch {
	case pause:
		add("p", "p to pause", true)
	case resume:
		add("p", "p to resume", true)
	}
	if lvl == "agents" && te {
		if f := d.filterLabel(); f != "" {
			add("f", "f to filter ("+f+")", true)
		} else {
			add("f", "f to filter", true)
		}
	}
	add("s", "s to save", r.ScriptPath != "")
	add("enter", "enter to view", lvl != "agent" && te)
	if lvl != "phases" || d.fromList || d.fromTasks {
		add("esc", "esc to go back", true)
	} else {
		add("esc", "esc to close", true)
	}
	join := func() string {
		parts := make([]string, len(hs))
		for i, h := range hs {
			parts[i] = h.text
		}
		return strings.Join(parts, " · ")
	}
	for _, drop := range []string{"↑/↓", "enter", "s", "f", "p", "r", "j/k"} {
		if term.Width(join()) < w-2 {
			break
		}
		keep := hs[:0]
		for _, h := range hs {
			if h.chord != drop {
				keep = append(keep, h)
			}
		}
		hs = keep
	}
	return join()
}

// phaseIcon is a phase's marker: ✔, ✘ or its number.
func phaseIcon(env Env, p wfPhase, i int, plain bool) string {
	th, g := env.Theme, env.Glyphs
	switch p.status {
	case "done":
		if plain {
			return g.Check
		}
		return th.Render(theme.Success, g.Check)
	case "failed":
		if plain {
			return g.Cross
		}
		return th.Render(theme.Error, g.Cross)
	}
	return strconv.Itoa(i + 1)
}

func countWidth(p wfPhase) int {
	if p.total == 0 {
		return 0
	}
	return 1 + len(strconv.Itoa(p.done)+"/"+strconv.Itoa(p.total))
}

// agentRow is one agent of the one-column list (Claude Code's er row).
func (d *Workflows) agentRow(env Env, r *state.Workflow, a state.WorkflowRow, i int, atAgents bool, lw, width int) string {
	th, g := env.Theme, env.Glyphs
	sel := atAgents && i == d.agent
	marker := " "
	if sel {
		marker = th.Render(theme.Suggestion, g.Prompt)
	}
	return marker + " " + agentGlyph(env, agentState(a, r)) + " " + d.agentCellsW(env, r, a, sel, lw, width-4)
}

// labelWidth is Claude Code's Dn: the width of the agents' label column.
func labelWidth(agents []state.WorkflowRow, r int) int {
	i := min(40, max(22, r-30), max(4, min(r, max(12, r-6-1))))
	u := 0
	for _, a := range agents {
		u = max(u, term.Width(a.Label))
	}
	return min(max(12, u), i)
}

// box draws Claude Code's two-column box: a top border with the two
// titles, rows of left and right cells, a bottom border with the scroll
// positions.
func box(env Env, lw, rw int, leftTitle, rightTitle string, rows [][2]string, leftTag, rightTag string) []string {
	th, g := env.Theme, env.Glyphs
	seg := func(n int, label, tag string, labelTok theme.Token) string {
		out := ""
		used := 0
		if label != "" {
			l := " " + term.TruncateWith(label, max(1, n-2), g.Ellipsis) + " "
			used += term.Width(l)
			out += th.Render(labelTok, l)
		}
		t := ""
		if tag != "" {
			t = " " + term.TruncateWith(tag, max(0, n-used-2), g.Ellipsis) + " "
		}
		out += strings.Repeat(g.BoxH, max(0, n-used-term.Width(t)))
		if t != "" {
			out += th.Render(theme.Subtle, t)
		}
		return out
	}
	out := []string{"  " + g.RoundTL + seg(lw+2, leftTitle, "", theme.Text) + g.BoxT + seg(rw+2, rightTitle, "", theme.Text) + g.RoundTR}
	for _, r := range rows {
		out = append(out, "  "+g.BoxV+" "+fit(r[0], lw)+" "+g.BoxV+" "+fit(r[1], rw)+" "+g.BoxV)
	}
	out = append(out, "  "+g.RoundBL+seg(lw+2, "", leftTag, theme.Text)+g.BoxB+seg(rw+2, "", rightTag, theme.Text)+g.RoundBR)
	return out
}

// fit pads or cuts a styled cell to w columns.
func fit(s string, w int) string {
	if term.Width(s) > w {
		s = term.TruncateWith(s, w, "")
	}
	return term.PadRight(s, w)
}

// window is Claude Code's Ot: the rows of a list of n around sel that
// fit in vp.
func window(sel, n, vp int) (from, to int) {
	if n <= vp {
		return 0, n
	}
	from = max(0, min(sel-vp/2, n-vp))
	return from, from + vp
}

// scrollTag is Claude Code's At: "↑ 3–8 of 12 ↓".
func scrollTag(env Env, from, to, n int) string {
	up, down := " ", " "
	if from > 0 {
		up = env.Glyphs.Up
	}
	if to < n {
		down = env.Glyphs.Down
	}
	return up + " " + strconv.Itoa(from+1) + "–" + strconv.Itoa(to) + " of " + strconv.Itoa(n) + " " + down
}

// phaseColumns is Claude Code's nr: phases on the left, the selected
// phase's agents on the right.
func (d *Workflows) phaseColumns(env Env, r *state.Workflow, ph []wfPhase, shown wfPhase, lw, rw, vp int, filter string) []string {
	th, g := env.Theme, env.Glyphs
	lvl := d.lvl()
	pf, pt := window(d.phase, len(ph), vp)
	af, at := window(d.agent, len(shown.agents), vp)
	mt := labelWidth(shown.agents, rw-4)
	rows := make([][2]string, vp)
	for k := 0; k < vp; k++ {
		if i := pf + k; i < pt {
			p := ph[i]
			sel := i == d.phase
			marker := "  "
			if lvl == "phases" && sel {
				marker = g.Prompt + " "
			}
			icon := phaseIcon(env, p, i, true)
			tok := theme.Subtle
			switch {
			case sel:
				tok = theme.Suggestion
			case p.status == "done":
				tok = theme.Success
			case p.status == "failed":
				tok = theme.Error
			}
			count := ""
			if p.total > 0 {
				count = strconv.Itoa(p.done) + "/" + strconv.Itoa(p.total)
			}
			cw := 0
			if count != "" {
				cw = 1 + term.Width(count)
			}
			room := max(1, lw-term.Width(marker)-term.Width(icon)-1-cw)
			title := term.TruncateWith(term.Sanitize(p.title, term.Inline), room, g.Ellipsis)
			gap := strings.Repeat(" ", max(0, room-term.Width(title)))
			switch {
			case sel:
				title = th.Render(theme.Suggestion, title)
			case p.status == "not-started":
				title = th.Render(theme.Subtle, title)
			}
			cell := th.Render(theme.Suggestion, marker) + th.Render(tok, icon) + " " + title + gap
			if count != "" {
				ct := theme.Subtle
				if sel {
					ct = theme.Suggestion
				}
				cell += " " + th.Render(ct, count)
			}
			rows[k][0] = cell
		}
		if i := af + k; i < at {
			a := shown.agents[i]
			sel := lvl == "agents" && i == d.agent
			marker := " "
			if sel {
				marker = th.Render(theme.Suggestion, g.Prompt)
			}
			rows[k][1] = marker + agentGlyph(env, agentState(a, r)) + " " + d.agentCellsW(env, r, a, sel, mt, rw-3)
		} else if len(shown.agents) == 0 && k == 0 {
			rows[k][1] = th.Render(theme.Subtle, emptyText(shown, filter))
		}
	}
	var lt, rt string
	if len(ph) > vp {
		lt = scrollTag(env, pf, pt, len(ph))
	}
	if len(shown.agents) > vp {
		rt = scrollTag(env, af, at, len(shown.agents))
	}
	return box(env, lw, rw, "Phases", term.Sanitize(shown.title, term.Inline)+" · "+countText(len(shown.agents), filter), rows, lt, rt)
}

// agentCellsW is agentCells with a fixed label column.
func (d *Workflows) agentCellsW(env Env, r *state.Workflow, a state.WorkflowRow, sel bool, lw, width int) string {
	th, g := env.Theme, env.Glyphs
	label := term.PadRight(term.TruncateWith(term.Sanitize(a.Label, term.Inline), lw, g.Ellipsis), lw)
	switch {
	case sel:
		label = th.Render(theme.Suggestion, label)
	case agentActive(a):
		label = th.Render(theme.Subtle, label)
	}
	room := width - lw - 1
	if room <= 0 {
		return label
	}
	model, stats, tm := agentStats(env, a, r)
	right := ""
	if tm != "" {
		right = term.PadLeft(tm, min(6, room))
	}
	left := model
	if stats != "" {
		if left != "" {
			left += " · "
		}
		left += stats
	}
	avail := room - term.Width(right)
	if right != "" {
		avail--
	}
	left = term.TruncateWith(left, max(avail, 0), g.Ellipsis)
	pad := max(room-term.Width(left)-term.Width(right), 0)
	tok := theme.Subtle
	if sel {
		tok = theme.Suggestion
	}
	return label + " " + th.Render(tok, left+strings.Repeat(" ", pad)+right)
}

// agentColumns is Claude Code's rr: the phase's agents on the left, the
// selected agent's card on the right.
func (d *Workflows) agentColumns(env Env, r *state.Workflow, shown wfPhase, a state.WorkflowRow, card []string, lw, rw, vp int, filter string) []string {
	th, g := env.Theme, env.Glyphs
	af, at := window(d.agent, len(shown.agents), vp)
	d.scroll = min(d.scroll, max(len(card)-vp, 0))
	cf := d.scroll
	ct := min(len(card), cf+vp)
	rows := make([][2]string, vp)
	for k := 0; k < vp; k++ {
		if i := af + k; i < at {
			x := shown.agents[i]
			sel := i == d.agent
			marker := "  "
			if sel {
				marker = g.Prompt + " "
			}
			label := term.TruncateWith(term.Sanitize(x.Label, term.Inline), max(1, lw-4), g.Ellipsis)
			switch {
			case sel:
				label = th.Render(theme.Suggestion, label)
			case agentActive(x):
				label = th.Render(theme.Subtle, label)
			}
			rows[k][0] = th.Render(theme.Suggestion, marker) + agentGlyph(env, agentState(x, r)) + " " + label
		}
		if i := cf + k; i < ct {
			rows[k][1] = card[i]
		}
	}
	var lt, rt string
	if len(shown.agents) > vp {
		lt = scrollTag(env, af, at, len(shown.agents))
	}
	if len(card) > vp {
		rt = scrollTag(env, cf, ct, len(card))
	}
	return box(env, lw, rw, term.Sanitize(shown.title, term.Inline)+" · "+countText(len(shown.agents), filter), term.Sanitize(a.Label, term.Inline), rows, lt, rt)
}

// cardBody is an agent's card (Claude Code's ei), w columns wide: the
// status line, the stats, then the Prompt, Activity and Outcome
// sections.
func (d *Workflows) cardBody(env Env, r *state.Workflow, a state.WorkflowRow, w int) []string {
	th, g := env.Theme, env.Glyphs
	st := agentState(a, r)
	x := max(8, w-2)
	var meta []string
	if a.Model != "" {
		meta = append(meta, modelDisplay(env, a.Model))
	}
	if a.AgentType != "" {
		meta = append(meta, a.AgentType)
	}
	if a.Isolation != "" {
		meta = append(meta, a.Isolation)
	}
	if a.Cached {
		meta = append(meta, "from an earlier run")
	}
	if a.Attempt > 1 {
		why := "stalled"
		switch a.LastAttemptReason {
		case "user-retry":
			why = "you retried"
		case "throttled":
			why = "throttled"
		}
		meta = append(meta, "attempt "+strconv.Itoa(a.Attempt)+" ("+why+")")
	}
	name := filterNames[st]
	tok, ok := map[string]theme.Token{"done": theme.Success, "failed": theme.Error, "blocked": theme.Suggestion}[st]
	if !ok {
		tok = theme.Subtle
	}
	head := agentGlyph(env, st) + " " + th.Render(tok, name)
	if len(meta) > 0 {
		head += th.Render(theme.Subtle, term.TruncateWith(" · "+strings.Join(meta, " · "), max(0, w-2-term.Width(name)), g.Ellipsis))
	}
	out := []string{head}
	var stats []string
	if a.Tokens > 0 {
		stats = append(stats, anim.FormatTokens(a.Tokens)+" tokens")
	}
	if a.ToolCalls > 0 {
		stats = append(stats, plural(a.ToolCalls, "tool call"))
	}
	if a.DurationMs > 0 {
		stats = append(stats, anim.FormatElapsed(time.Duration(a.DurationMs)*time.Millisecond))
	}
	if st == "queued" && a.QueuedAt > 0 {
		stats = append(stats, "waiting "+anim.FormatElapsed(max(env.Now.Sub(time.UnixMilli(a.QueuedAt)), 0)))
	}
	if st == "running" && a.LastProgressAt > 0 {
		if idle := env.Now.Sub(time.UnixMilli(a.LastProgressAt)); idle >= 30*time.Second {
			stats = append(stats, "idle "+anim.FormatElapsed(idle))
		}
	}
	if len(stats) > 0 {
		out = append(out, th.Render(theme.Subtle, term.TruncateWith(strings.Join(stats, " · "), w, g.Ellipsis)))
	}
	title := func(t string) string { return th.Render(theme.Subtle, t) }
	out = append(out, "", title("Prompt"))
	if strings.TrimSpace(a.PromptPreview) != "" {
		for _, l := range term.Wrap(term.Sanitize(a.PromptPreview, term.Prose), x) {
			out = append(out, "  "+th.Render(theme.Subtle, l))
		}
	} else {
		text := "Transcript not available."
		switch st {
		case "queued":
			text = "Available once the agent starts."
		case "running":
			text = "Not available yet (agent still running)."
		}
		out = append(out, "  "+th.Render(theme.Subtle, text))
	}
	out = append(out, "")
	if st != "queued" {
		out = append(out, title("Activity"))
		switch {
		case a.LastToolName != "":
			last := a.LastToolName
			if a.LastToolSummary != "" {
				last += "(" + a.LastToolSummary + ")"
			}
			out = append(out, th.Render(theme.Subtle, term.TruncateWith("  "+term.Sanitize(last, term.Inline), w, g.Ellipsis)))
		case st == "running":
			out = append(out, "  "+th.Render(theme.Subtle, "No tool calls yet."))
		default:
			out = append(out, "  "+th.Render(theme.Subtle, "No tool calls."))
		}
		out = append(out, "")
	}
	out = append(out, title("Outcome"))
	switch st {
	case "queued":
		out = append(out, "  "+th.Render(theme.Subtle, "Waiting for an agent slot."))
	case "running":
		out = append(out, "  "+th.Render(theme.Subtle, "Still running…"))
	case "interrupted":
		out = append(out, "  "+th.Render(theme.Subtle, "The workflow stopped before this agent finished."))
	case "skipped":
		out = append(out, "  "+th.Render(theme.Subtle, "Skipped."))
	case "blocked", "failed":
		e := a.Error
		if e == "" {
			e = "failed"
		}
		for _, l := range term.Wrap(term.Sanitize(e, term.Prose), x) {
			out = append(out, "  "+th.Render(theme.Error, l))
		}
	case "done":
		if strings.TrimSpace(a.ResultPreview) == "" {
			out = append(out, "  "+th.Render(theme.Subtle, "(empty)"))
			break
		}
		for _, l := range term.Wrap(term.Sanitize(a.ResultPreview, term.Prose), x) {
			out = append(out, "  "+l)
		}
	}
	return out
}

func (d *Workflows) viewSave(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	slug := slugName(strings.TrimSpace(d.name))
	where := ".sxh/workflows/" + slug + ".js"
	scope := "Project"
	if d.scope == "user" {
		scope, where = "User", "~/.sxh/workflows/"+slug+".js"
	}
	body := []string{"  " + th.Render(theme.TextStrong, "Save dynamic workflow"), "",
		"  Workflow name", "  " + th.Render(theme.Suggestion, g.Prompt) + " " + term.Sanitize(d.name, term.Inline) + "▍",
		"  " + th.Render(theme.Subtle, scope+" scope · "+where)}
	if d.saving {
		body = append(body, "", "  "+th.Render(theme.Subtle, "Saving workflow…"))
	}
	if d.exists != "" {
		body = append(body, "", "  "+th.Render(theme.Warning, `Dynamic workflow "`+slug+`" already exists at `+d.exists+". Use a different name or overwrite."))
	}
	if d.saveErr != "" {
		body = append(body, "", "  "+th.Render(theme.Error, d.saveErr))
	}
	action := "save"
	if d.exists != "" {
		action = "overwrite"
	}
	f := Frame{RuleTok: theme.RuleDashed, Margin: 2, Hint: term.TruncateWith("enter to "+action+" · tab to switch scope · esc to cancel", w-2, g.Ellipsis)}
	return f.Render(env, body, w, h)
}
