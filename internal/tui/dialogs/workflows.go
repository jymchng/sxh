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
// agents; an agent's card. x stops a running workflow (workflow.stop),
// s saves its script as a named workflow (workflow.save). It reads the
// mirror (state.Session.Workflows) and asks the app with intents.

// WorkflowsID is the dialog id.
const WorkflowsID = "workflows"

// WorkflowStopIntent asks the app to stop a run.
type WorkflowStopIntent struct{ TaskID string }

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
	// save form
	name      string
	scope     string // "project" | "user"
	exists    string
	saving    bool
	saveErr   string
	prevMode  wfMode
	stopAsked map[string]time.Time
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
	switch a.State {
	case "done":
		return "done"
	case "error":
		switch {
		case a.Skipped:
			return "skipped"
		case a.Blocked:
			return "blocked"
		case w.Status == "killed":
			return "interrupted"
		}
		return "failed"
	case "queued":
		return "queued"
	}
	if !w.Running() {
		return "interrupted"
	}
	return "running"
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
	d.phase, d.agent, d.level = 0, 0, "phases"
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
		return Close(WorkflowsID, "Dynamic workflows dialog dismissed")
	default:
		return Close(WorkflowsID, "Dynamic workflows dialog dismissed")
	}
	return nil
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
	case keymap.SelectPrev:
		d.move(env, -1)
	case keymap.SelectNext:
		d.move(env, 1)
	case keymap.SelectAccept:
		switch d.mode {
		case wfList:
			if w != nil {
				d.toDetail(w, true)
			}
		case wfDetail:
			if w == nil {
				break
			}
			ph := phasesOf(w)
			if len(ph) == 0 {
				break
			}
			if d.level == "phases" {
				if len(ph[min(d.phase, len(ph)-1)].agents) > 0 {
					d.level, d.agent = "agents", 0
				}
			} else {
				d.mode = wfAgent
			}
		}
	case TaskStop:
		return true, d.stop(env, w)
	case keymap.SelectCancel, keymap.AppEscape, TaskClose:
		return true, d.back(env)
	}
	return true, nil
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
			return
		}
		n := len(ph[d.phase].agents)
		d.agent = min(max(d.agent+delta, 0), max(n-1, 0))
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

// HandleKey implements Dialog: s saves, j/k move, typing edits the
// save form's name, tab switches its scope.
func (d *Workflows) HandleKey(env Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	k := msg.String()
	if d.mode == wfSave {
		d.editName(k, msg.Text)
		return true, nil
	}
	switch k {
	case "s":
		if w := d.cur(env); w != nil && d.mode != wfAgent {
			d.startSave(w)
		}
	case "j":
		d.move(env, 1)
	case "k":
		d.move(env, -1)
	case "left":
		return true, d.back(env)
	case "right":
		return d.HandleAction(env, keymap.SelectAccept, "enter")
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
		body = append(body, "", "  "+"No dynamic workflows yet", "  "+th.Render(theme.Subtle, "Ask Claude to run a workflow and it shows here"))
		f := Frame{RuleTok: theme.RuleDashed, Margin: 2, Hint: "Esc to close"}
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
	hints := []string{"↑/↓ to navigate", "Enter to view"}
	if cur := d.cur(env); cur != nil && cur.Running() {
		hints = append(hints, "x to stop")
	}
	hints = append(hints, "s to save", "Esc to close")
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
		tm = anim.FormatElapsed(dur)
	}
	return a.Model, strings.Join(s, " · "), tm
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
	head := statusIcon(env, r.Status) + " " + th.Render(theme.TextStrong, term.Sanitize(wfLabel(r), term.Inline))
	sub := status + " · " + wfMeta(env, r)
	body := []string{"  " + head, "  " + th.Render(theme.Subtle, sub)}
	if r.Description != "" && r.Description != r.Name {
		body = append(body, "  "+th.Render(theme.Subtle, term.TruncateWith(term.Sanitize(r.Description, term.Inline), w-4, g.Ellipsis)))
	}
	body = append(body, "")
	if len(ph) == 0 {
		body = append(body, "  No agents yet.")
	}
	if d.mode == wfAgent && len(ph) > 0 {
		body = append(body, d.agentCard(env, r, ph[d.phase], w)...)
	} else {
		for i, p := range ph {
			marker := "  "
			if i == d.phase && d.level == "phases" {
				marker = th.Render(theme.Suggestion, g.Prompt) + " "
			}
			idx := strconv.Itoa(i + 1)
			switch p.status {
			case "done":
				idx = th.Render(theme.Success, g.Check)
			case "failed":
				idx = th.Render(theme.Error, g.Cross)
			}
			count := ""
			if p.total > 0 {
				count = " " + th.Render(theme.Subtle, strconv.Itoa(p.done)+"/"+strconv.Itoa(p.total))
			}
			body = append(body, "  "+marker+idx+" "+term.Sanitize(p.title, term.Inline)+count)
		}
		if len(ph) > 0 {
			p := ph[d.phase]
			body = append(body, "")
			if len(p.agents) == 0 {
				if p.status == "not-started" {
					body = append(body, "    "+th.Render(theme.Subtle, "Not started yet"))
				} else {
					body = append(body, "    "+th.Render(theme.Subtle, "No agents"))
				}
			}
			d.agent = min(max(d.agent, 0), max(len(p.agents)-1, 0))
			for i, a := range p.agents {
				marker := "  "
				if d.level == "agents" && i == d.agent {
					marker = th.Render(theme.Suggestion, g.Prompt) + " "
				}
				model, stats, tm := agentStats(env, a, r)
				right := model
				if stats != "" {
					if right != "" {
						right += " · "
					}
					right += stats
				}
				if tm != "" {
					right += "  " + tm
				}
				avail := max(w-10-term.Width(right)-3, 8)
				label := term.PadRight(term.TruncateWith(term.Sanitize(a.Label, term.Inline), avail, g.Ellipsis), avail)
				body = append(body, "  "+marker+statusIcon(env, map[string]string{"done": "done", "failed": "failed", "interrupted": "failed", "skipped": "failed", "blocked": "failed"}[agentState(a, r)])+" "+label+"   "+th.Render(theme.Subtle, right))
			}
		}
	}
	var hints []string
	switch {
	case d.mode == wfAgent:
		hints = append(hints, "↑/↓ switch agent")
	case len(ph) > 0:
		hints = append(hints, "↑/↓ navigate")
	}
	if r.Running() {
		hints = append(hints, "x stop workflow")
	}
	if d.mode != wfAgent {
		hints = append(hints, "s save")
		if len(ph) > 0 {
			hints = append(hints, "enter view")
		}
	}
	if d.mode != wfDetail || d.level != "phases" || d.fromList {
		hints = append(hints, "esc go back")
	} else {
		hints = append(hints, "esc close")
	}
	f := Frame{RuleTok: theme.RuleDashed, Margin: 2, Hint: term.TruncateWith(strings.Join(hints, " · "), w-2, g.Ellipsis)}
	return f.Render(env, body, w, h)
}

func (d *Workflows) agentCard(env Env, r *state.Workflow, p wfPhase, w int) []string {
	th, g := env.Theme, env.Glyphs
	if len(p.agents) == 0 {
		return nil
	}
	a := p.agents[min(d.agent, len(p.agents)-1)]
	st := agentState(a, r)
	model, stats, tm := agentStats(env, a, r)
	out := []string{"  " + th.Render(theme.TextStrong, term.Sanitize(a.Label, term.Inline)) + " " + th.Render(theme.Subtle, strconv.Itoa(d.agent+1)+"/"+strconv.Itoa(len(p.agents)))}
	meta := strings.Trim(strings.Join([]string{model, stats, tm}, " · "), " ·")
	if meta != "" {
		out = append(out, "  "+th.Render(theme.Subtle, meta))
	}
	wrap := func(label, text string) {
		if strings.TrimSpace(text) == "" {
			return
		}
		out = append(out, "", "  "+th.Render(theme.Subtle, label))
		for _, l := range term.Wrap(term.Sanitize(text, term.Prose), max(w-6, 10)) {
			out = append(out, "    "+l)
		}
	}
	wrap("Prompt", a.PromptPreview)
	if a.LastToolName != "" {
		last := a.LastToolName
		if a.LastToolSummary != "" {
			last += "(" + a.LastToolSummary + ")"
		}
		calls := ""
		if a.ToolCalls > 0 {
			calls = " · " + plural(a.ToolCalls, "tool call")
		}
		out = append(out, "", "  "+th.Render(theme.Subtle, "last ")+term.TruncateWith(term.Sanitize(last, term.Inline), w-12, g.Ellipsis)+th.Render(theme.Subtle, calls))
	} else if st == "running" {
		out = append(out, "", "  "+th.Render(theme.Subtle, "No tool calls yet."))
	}
	switch st {
	case "queued":
		out = append(out, "", th.Render(theme.Subtle, "  Waiting for an agent slot."))
	case "interrupted":
		out = append(out, "", th.Render(theme.Subtle, "  The workflow stopped before this agent finished."))
	case "skipped":
		out = append(out, "", th.Render(theme.Subtle, "  Skipped."))
	}
	if a.Cached {
		out = append(out, "  "+th.Render(theme.Subtle, "from an earlier run"))
	}
	wrap("Result", a.ResultPreview)
	if a.Error != "" {
		out = append(out, "", "  "+th.Render(theme.Error, term.TruncateWith(term.Sanitize(a.Error, term.Inline), w-4, g.Ellipsis)))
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
	f := Frame{RuleTok: theme.RuleDashed, Margin: 2, Hint: term.TruncateWith("Enter to "+action+" · Tab to switch scope · Esc to cancel", w-2, g.Ellipsis)}
	return f.Render(env, body, w, h)
}
