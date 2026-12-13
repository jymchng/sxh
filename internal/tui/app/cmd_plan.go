package app

import (
	"os"
	"os/exec"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /plan [open|<description>] (PLAN-01, CMD-10), as Claude Code 2.1.337's
// (module 64088432, docs/cc-parity/commands-audit.md):
//
//   - it turns plan mode on when it is off;
//   - with a description it records "Turned on plan mode" (or "Already in
//     plan mode.") and queries the model with it (shouldQuery): sxh sends
//     a command turn "/plan <description>" whose prompt is that output;
//   - without one it shows the plan: a "Current plan" record with the
//     plan's path, its text and `"/plan open" to edit this plan in
//     <editor>`, or "Turned on plan mode" / "Already in plan mode. No plan
//     written yet." when there is none;
//   - "/plan open" opens the plan in the editor: "Opened plan in editor:
//     <path>", or the error.
//
// The rest runs once the daemon reports plan mode, so the turn runs under
// it.
func init() {
	commands.Register(&commands.Command{
		Name:        "plan",
		ArgHint:     "[open|<description>]",
		Description: "Turn on plan mode or view the plan",
		Gate:        string(daemonlink.GatePermissionModes),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := h.(host).m
			text := strings.TrimSpace(args)
			if m.s.PermissionMode() == ModePlan {
				return m.planFinish(text, false)
			}
			if m.planReviewOn() && text != "open" && text != "share" {
				return m.planReview(text)
			}
			cmd := m.setMode(ModePlan)
			if cmd != nil {
				m.s.SetExt(extPlanSubmit, &planPending{args: text})
			}
			return cmd
		},
	})
	// Finish /plan once plan mode is on.
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		p, _ := m.s.Ext(extPlanSubmit).(*planPending)
		if p == nil || m.s.PermissionMode() != ModePlan {
			return nil
		}
		m.s.SetExt(extPlanSubmit, nil)
		return m.planFinish(p.args, true)
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case planViewMsg, planOpenedMsg, planReviewMsg:
		default:
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd {
			switch r := msg.(type) {
			case planReviewMsg:
				return m.planReviewGot(r)
			case planViewMsg:
				return m.planView(r)
			case planOpenedMsg:
				return m.planOpened(r)
			}
			return nil
		}
	})
}

const extPlanSubmit = "ui.plan_submit"

// planPending is a /plan waiting for plan mode.
type planPending struct{ args string }

// Claude Code 2.1.337's /plan outputs.
const (
	planTurnedOn     = "Turned on plan mode"
	planAlready      = "Already in plan mode."
	planAlreadyEmpty = "Already in plan mode. No plan written yet."
)

// planSubmitFailed puts the /plan text back in the composer when plan
// mode could not be entered, so nothing typed is lost.
func (m *Model) planSubmitFailed() {
	p, _ := m.s.Ext(extPlanSubmit).(*planPending)
	if p == nil {
		return
	}
	m.s.SetExt(extPlanSubmit, nil)
	if p.args != "" && p.args != "open" && p.args != "share" && m.comp.Empty() {
		m.comp.SetValue(p.args)
	}
}

// planFinish runs /plan's outcome; entered says the command turned plan
// mode on.
func (m *Model) planFinish(args string, entered bool) tea.Cmd {
	if args != "" && args != "open" && args != "share" {
		text := planAlready
		if entered {
			text = planTurnedOn
		}
		if !m.gate(gateCommandInvocation) {
			// An older daemon: the description goes as a prompt.
			return tea.Batch(m.record("plan", args, text, recUser, nil), m.sendCommandPrompt(args))
		}
		return m.sendCommandTurn("plan", args, "<local-command-stdout>"+text+"</local-command-stdout>", "", "")
	}
	empty := planAlreadyEmpty
	if entered {
		empty = planTurnedOn
	}
	if !m.gate(string(daemonlink.GatePlanFiles)) {
		return m.record("plan", args, empty, recUser, noticeFallback(empty))
	}
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return func() tea.Msg {
		var d planDoc
		err := link.Call(ctx, "plan.get", map[string]any{"session_id": sid}, &d)
		return planViewMsg{args: args, empty: empty, doc: d, err: err}
	}
}

// planViewMsg carries plan.get for /plan.
type planViewMsg struct {
	args, empty string
	doc         planDoc
	err         error
}

func (m *Model) planView(r planViewMsg) tea.Cmd {
	if r.err == nil && r.doc.Exists && strings.TrimSpace(r.doc.Content) != "" {
		if r.args == "open" {
			return m.planOpen(r.doc)
		}
		text := planPanel(r.doc, editorDisplayName(m.editorArgv()))
		return m.record("plan", r.args, text, recUser, noticeFallback(text))
	}
	return m.record("plan", r.args, r.empty, recUser, noticeFallback(r.empty))
}

// planPanel is Claude Code's "Current plan" panel as text: the title,
// the plan's path, the plan and the hint.
func planPanel(d planDoc, editor string) string {
	var b strings.Builder
	b.WriteString("Current plan\n")
	if d.Path != "" {
		b.WriteString(d.Path + "\n")
	}
	b.WriteString("\n" + strings.TrimRight(d.Content, "\n") + "\n")
	if editor != "" {
		b.WriteString("\n\"/plan open\" to edit this plan in " + editor)
	}
	return b.String()
}

// planOpenedMsg is the editor's result for /plan open.
type planOpenedMsg struct {
	path      string
	orig, got string
	err       error
	saveErr   error
	saved     bool
}

// planOpen edits a copy of the plan in the user's editor and saves it
// with plan.update when it changed (the plan file is the daemon's).
func (m *Model) planOpen(d planDoc) tea.Cmd {
	f, err := os.CreateTemp("", "sxh-plan-*.md")
	if err != nil {
		return m.record("plan", "open", err.Error(), recUser, noticeFallback(err.Error()))
	}
	name := f.Name()
	_, werr := f.WriteString(d.Content)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(name)
		return m.record("plan", "open", werr.Error(), recUser, noticeFallback(werr.Error()))
	}
	argv := append(m.editorArgv(), name)
	c := exec.Command(argv[0], argv[1:]...) //nolint:gosec // the user's own editor
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return tea.ExecProcess(c, func(err error) tea.Msg {
		b, rerr := os.ReadFile(name)
		_ = os.Remove(name)
		if err == nil {
			err = rerr
		}
		r := planOpenedMsg{path: d.Path, orig: d.Content, got: string(b), err: err}
		if err == nil && r.got != r.orig {
			r.saveErr = link.Call(ctx, "plan.update", map[string]any{"session_id": sid, "content": r.got}, nil)
			r.saved = r.saveErr == nil
		}
		return r
	})
}

func (m *Model) planOpened(r planOpenedMsg) tea.Cmd {
	text := "Opened plan in editor: " + r.path
	switch {
	case r.err != nil:
		text = r.err.Error()
	case r.saveErr != nil:
		text = r.saveErr.Error()
	}
	return m.record("plan", "open", text, recUser, noticeFallback(text))
}

// A plan for review (OWN-044; Claude Code 2.1.346's plan sidebar, strings
// S346-09: "/plan has Claude write a plan that you can comment on before
// it starts. Turn this off to use plan mode instead"). While the
// preference sxhTui.planSidebar is on (the default), /plan [description]
// outside plan mode does not enter plan mode: the model is asked to write
// the plan to the session's plan file, and when its turn ends the Start
// prompt shows the plan. Enter starts it ("The user has started the
// plan, so carry on."); Esc closes the prompt, and whatever the user
// types next is a comment on the plan. A terminal has no sidebar: the
// plan file and the Start prompt stand in for it.
//
// Claude Code's texts are known from its 2.1.346 string table only (the
// code is bytecode), so the request below joins the fragments found
// there; its line comments from the sidebar ("On the plan: …") have no
// counterpart here.
const (
	PlanReviewNotice = "Plans open in a sidebar here, without plan mode."
	PlanReviewStart  = "The user has started the plan, so carry on."
	planStartID      = "plan-start"
	// planStartRows caps the plan rows the Start prompt shows.
	planStartRows = 25
)

// PlanReviewPrompt is the request for a plan written to path.
func PlanReviewPrompt(path string) string {
	return "The user wants a new plan before any work. First read what you need, then use the Write tool to put the plan in " + path +
		": a title and about 25 short lines of Markdown, or more if other instructions need it, with no tables. " +
		"It opens in a sidebar for their comments, so don't repeat it. Reply in one sentence, and change nothing else until they tell you to start."
}

// planReviewState is a /plan whose plan is being written for review.
type planReviewState struct {
	path, before string
	waiting      bool // the turn that writes the plan has not ended
}

func init() {
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		st := feature[planReviewState](m, "plan.review")
		if !st.waiting {
			return nil
		}
		switch ev.Type {
		case "turn.completed":
			st.waiting = false
			link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
			return func() tea.Msg {
				var d planDoc
				err := link.Call(ctx, "plan.get", map[string]any{"session_id": sid}, &d)
				return planReviewMsg{written: true, doc: d, err: err}
			}
		case "turn.cancelled", "turn.failed":
			st.waiting = false
		}
		return nil
	})
}

// planReviewOn reports whether /plan writes a plan for review.
func (m *Model) planReviewOn() bool {
	return m.prefs.Bool(prefs.PlanSidebar, true) && m.gate(string(daemonlink.GatePlanFiles)) && m.gate(gateCommandInvocation)
}

// planReviewMsg carries plan.get for a plan for review: before the
// request (the file's path) and, written, after the turn.
type planReviewMsg struct {
	args    string
	written bool
	doc     planDoc
	err     error
}

// planReview asks where the session's plan file is, then for the plan.
func (m *Model) planReview(args string) tea.Cmd {
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return func() tea.Msg {
		var d planDoc
		err := link.Call(ctx, "plan.get", map[string]any{"session_id": sid}, &d)
		return planReviewMsg{args: args, doc: d, err: err}
	}
}

func (m *Model) planReviewGot(r planReviewMsg) tea.Cmd {
	st := feature[planReviewState](m, "plan.review")
	if r.written {
		if r.err != nil || !r.doc.Exists || strings.TrimSpace(r.doc.Content) == "" || r.doc.Content == st.before {
			return nil // no new plan: nothing to start
		}
		return m.planStartPrompt(r.doc)
	}
	if r.err != nil || r.doc.Path == "" {
		// No plan file to write to: plan mode, as with the preference off.
		cmd := m.setMode(ModePlan)
		if cmd != nil {
			m.s.SetExt(extPlanSubmit, &planPending{args: r.args})
		}
		return cmd
	}
	st.path, st.before, st.waiting = r.doc.Path, "", true
	if r.doc.Exists {
		st.before = r.doc.Content
	}
	prompt := PlanReviewPrompt(r.doc.Path)
	if r.args != "" {
		prompt = r.args + "\n\n" + prompt
	}
	// The plan file may be written without a permission prompt, as in
	// plan mode.
	rule := "Edit(/" + r.doc.Path + ")"
	return m.sendCommandTurnWith("plan", r.args, prompt, "", PlanReviewNotice, []string{rule})
}

// planStartPrompt shows the written plan with the Start button.
func (m *Model) planStartPrompt(d planDoc) tea.Cmd {
	m.dlg.Remove(planStartID)
	sel := dialogs.NewSelect([]dialogs.Option{{Label: "[ Start ]", Value: "start"}})
	sel.HideIndexes, sel.NoDigits = true, true
	closeIt := func() tea.Cmd { return dialogs.Close(planStartID, "") }
	return m.Push(&kit.Menu{
		PaneID: planStartID, Heading: "Start the plan",
		Wrapped: func(env dialogs.Env, w int) []string {
			th := env.Theme
			rows := []string{th.Render(theme.Subtle, term.Truncate(term.Sanitize(d.Path, term.Inline), max(w-2, 1))), ""}
			var body []string
			for _, l := range strings.Split(strings.TrimRight(d.Content, "\n"), "\n") {
				body = append(body, term.Wrap(term.Sanitize(l, term.Prose), max(w-2, 1))...)
			}
			if n := len(body) - planStartRows; n > 0 {
				body = append(body[:planStartRows], th.Render(theme.Subtle, "… "+itoaApp(n)+" more lines"))
			}
			return append(append(rows, body...), "")
		},
		Sel: sel, Hint: "enter to start · esc to close",
		Choose: func(dialogs.Option) tea.Cmd {
			return tea.Batch(closeIt(), m.sendCommandPrompt(PlanReviewStart))
		},
		Cancel: closeIt,
	})
}
