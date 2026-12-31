package dialogs

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// PlanAnswerIntent answers a plan interaction (interaction.answer with
// {approved, next_mode?, feedback?}; docs/protocol/interactions.md).
type PlanAnswerIntent struct {
	InteractionID string
	Approved      bool
	NextMode      string // acceptEdits | default | auto (approved only)
	Feedback      string
	// ClearContext (showClearContextOnPlanAccept): implement the plan in
	// a new conversation started in NextMode; Plan is the plan text.
	ClearContext bool
	Plan         string
}

// InteractionCancelIntent declines a question or plan (interaction.cancel):
// the tool tells the model the user declined and the turn goes on.
type InteractionCancelIntent struct {
	InteractionID string
	Kind          string
	Reason        string
	// Draft is text typed in the dialog, for an empty prompt.
	Draft string
}

// PlanEditIntent asks the app to open the plan file in $EDITOR (ctrl+g):
// plan.get, edit a temporary copy, plan.update when it changed.
type PlanEditIntent struct{ InteractionID string }

// PlanRefreshIntent asks the app to fetch the plan again (plan.get)
// because the plan file changed (plan.updated).
type PlanRefreshIntent struct{ InteractionID string }

// GatePlanFiles is the plan.get / plan.update gate.
const GatePlanFiles = "plan_files"

// ActionPlanEdit opens the plan in $EDITOR from the plan pane.
const ActionPlanEdit keymap.Action = "plan:edit"

func init() {
	keymap.RegisterAction(keymap.ActionInfo{Name: ActionPlanEdit, Description: "Edit the plan in $EDITOR"})
	keymap.RegisterBinding(keymap.Binding{Context: keymap.Plan, Keys: "ctrl+g", Action: ActionPlanEdit})
}

// PlanOptions configure the plan approval pane.
type PlanOptions struct {
	ClientID  string
	CanAnswer bool   // approver role (plans need approver)
	Role      string // shown when the role cannot answer
	Home      string // home directory, for the ~ form of the plan path
	Editor    string // editor name for "ctrl+g to edit in <editor>"
	// ClearContext (showClearContextOnPlanAccept) adds "Yes, clear
	// context (N% used) and …" first; UsedPercent < 0 leaves out the
	// percentage.
	ClearContext bool
	UsedPercent  int
}

// Plan is the plan approval pane (design §2.4.2, capture tui/47, PLAN-03,
// PLAN-04).
type Plan struct {
	id     string
	iid    string
	o      PlanOptions
	sel    *Select
	text   string // the plan shown (payload, then plan.get after edits)
	path   string
	rev    int64 // plan file revision last shown
	sent   bool
	notice string
	fb     string // feedback typed on option 3
	// empty: no plan was written. Claude Code 2.1.339 then asks "Exit
	// plan mode?" / "Claude wants to exit plan mode" with "Yes, and
	// switch to default (ask each time) for this session" and "No".
	empty bool
}

// The empty-plan prompt.
const (
	exitPlanTitle = "Exit plan mode?"
	exitPlanWhat  = "sxh wants to exit plan mode"
	exitPlanYes   = "Yes, and switch to default (ask each time) for this session"
	exitPlanMode  = "default (ask each time)"
	exitPlanNo    = "No"
)

// PlanID is the dialog id for a plan interaction.
func PlanID(interactionID string) string { return "plan:" + interactionID }

// NewPlan builds the pane for a pending plan interaction.
func NewPlan(env Env, in *state.Interaction, o PlanOptions) *Plan {
	text, path := in.Plan()
	p := &Plan{id: PlanID(in.ID), iid: in.ID, o: o, text: text, path: path}
	if env.Session != nil {
		pf := state.PlanFileOf(env.Session)
		p.rev = pf.Rev
		if p.path == "" {
			p.path = pf.Path
		}
	}
	if strings.TrimSpace(text) == "" {
		p.empty = true
		p.sel = NewSelect([]Option{{Label: exitPlanYes, Value: "default"}, {Label: exitPlanNo, Value: "no"}})
		p.sel.Inert = !o.CanAnswer
		return p
	}
	first := Option{Label: "Yes, auto-accept edits", Value: "acceptEdits"}
	if in.PlanOffersAuto() {
		// Claude Code 2.1.337 with auto mode available: the first
		// option resumes auto mode instead of accepting edits.
		first = Option{Label: "Yes, and use auto mode", Value: "auto"}
	}
	opts := []Option{
		first,
		{Label: "Yes, manually approve edits", Value: "default"},
		{Label: "Tell sxh what to change", Value: "feedback"},
	}
	if o.ClearContext {
		used := ""
		if o.UsedPercent >= 0 {
			used = fmt.Sprintf(" (%d%% used)", o.UsedPercent)
		}
		clear := Option{Label: "Yes, clear context" + used + " and auto-accept edits", Value: clearPrefix + "acceptEdits"}
		if in.PlanOffersAuto() {
			clear = Option{Label: "Yes, clear context" + used + " and use auto mode", Value: clearPrefix + "auto"}
		}
		opts = append([]Option{clear}, opts...)
	}
	p.sel = NewSelect(opts)
	p.sel.Inert = !o.CanAnswer
	return p
}

// clearPrefix marks the clear-context option's value.
const clearPrefix = "clear:"

// answer is the intent for an approving option.
func (p *Plan) answer(value string) PlanAnswerIntent {
	a := PlanAnswerIntent{InteractionID: p.iid, Approved: true, NextMode: value, Feedback: p.feedback()}
	if mode, ok := strings.CutPrefix(value, clearPrefix); ok {
		a.NextMode, a.ClearContext, a.Plan = mode, true, p.text
	}
	return a
}

// feedbackIndex is the cursor of the feedback option (-1 for the
// empty-plan prompt, which has none).
func (p *Plan) feedbackIndex() int {
	if p.empty {
		return -1
	}
	return len(p.sel.Options) - 1
}

// SetContent replaces the plan shown (after plan.get).
func (p *Plan) SetContent(text, path string) {
	if p.empty && strings.TrimSpace(text) == "" {
		return
	}
	p.text = text
	if path != "" {
		p.path = path
	}
}

// InteractionID returns the plan interaction id.
func (p *Plan) InteractionID() string { return p.iid }

// Failed re-enables input after a failed answer.
func (p *Plan) Failed() { p.sent = false }

func (p *Plan) ID() string           { return p.id }
func (p *Plan) Placement() Placement { return Pane }
func (p *Plan) Modal() bool          { return true }
func (p *Plan) Contexts() []keymap.Context {
	return []keymap.Context{keymap.Plan, keymap.Confirm, keymap.Select}
}

func (p *Plan) disabled(env Env) bool {
	return p.sent || p.sel.Inert || env.Session == nil || env.Session.Conn().State != state.ConnConnected
}

func (p *Plan) feedback() string { return strings.TrimSpace(p.fb) }

// typing reports whether a key is text for the feedback field: with the
// field focused, digits and letters type (only arrows move).
func (p *Plan) typing(a keymap.Action, key string) bool {
	if p.sel.Cursor != p.feedbackIndex() {
		return false
	}
	switch a {
	case keymap.SelectChoose:
		return true
	case keymap.SelectPrev, keymap.SelectNext:
		return key != "up" && key != "down"
	}
	return false
}

// HandleAction implements Dialog.
func (p *Plan) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if p.empty {
		return p.emptyAction(env, a, key)
	}
	switch a {
	case ActionPlanEdit:
		if !env.HasGate(GatePlanFiles) {
			p.notice = "Editing the plan needs daemon " + GatePlanFiles + " support"
			return true, nil
		}
		return true, intent(PlanEditIntent{InteractionID: p.iid})
	case keymap.AppCycleMode:
		// shift+tab approves with the first option (accepting edits, or
		// auto mode) and the feedback typed so far.
		if p.disabled(env) {
			return true, nil
		}
		p.sent = true
		// The keep-context row: shift+tab never clears the context.
		first := p.sel.Options[0].Value
		if strings.HasPrefix(first, clearPrefix) {
			first = p.sel.Options[1].Value
		}
		return true, intent(p.answer(first))
	case keymap.ConfirmAmend:
		return true, nil
	case keymap.SelectCancel:
		if p.sel.Cursor == p.feedbackIndex() && p.fb != "" {
			p.fb = ""
			return true, nil
		}
		if p.disabled(env) {
			if p.sel.Inert {
				return true, Close(p.id, "")
			}
			return true, nil
		}
		p.sent = true
		return true, intent(InteractionCancelIntent{InteractionID: p.iid, Kind: state.KindPlan, Reason: "plan rejected"})
	}
	if p.disabled(env) {
		return a == keymap.SelectAccept || a == keymap.SelectChoose || a == keymap.SelectPrev || a == keymap.SelectNext, nil
	}
	if p.typing(a, key) || p.startsFeedback(key) {
		return false, nil // HandleKey types it
	}
	if a == keymap.SelectChoose && key == strconv.Itoa(p.feedbackIndex()+1) {
		p.sel.Cursor = p.feedbackIndex() // its number focuses the feedback field
		return true, nil
	}
	switch p.sel.Action(a, key) {
	case SelectNone:
		return false, nil
	case SelectMoved:
		p.notice = ""
		return true, nil
	case SelectChosen:
		o, _ := p.sel.Current()
		if o.Value == "feedback" {
			fb := p.feedback()
			if fb == "" {
				p.notice = "Type what sxh should change, then press Enter"
				return true, nil
			}
			p.sent = true
			return true, intent(PlanAnswerIntent{InteractionID: p.iid, Feedback: fb})
		}
		p.sent = true
		return true, intent(p.answer(o.Value))
	}
	return false, nil
}

// emptyAction handles the keys of the empty-plan prompt: Yes leaves plan
// mode for the default mode, No (or Esc) rejects.
func (p *Plan) emptyAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	reject := func() tea.Cmd {
		p.sent = true
		return intent(InteractionCancelIntent{InteractionID: p.iid, Kind: state.KindPlan, Reason: "plan rejected"})
	}
	if a == keymap.SelectCancel {
		if p.disabled(env) {
			if p.sel.Inert {
				return true, Close(p.id, "")
			}
			return true, nil
		}
		return true, reject()
	}
	if p.disabled(env) {
		return a == keymap.SelectAccept || a == keymap.SelectChoose || a == keymap.SelectPrev || a == keymap.SelectNext, nil
	}
	switch p.sel.Action(a, key) {
	case SelectMoved:
		return true, nil
	case SelectChosen:
		if o, _ := p.sel.Current(); o.Value == "no" {
			return true, reject()
		}
		p.sent = true
		return true, intent(PlanAnswerIntent{InteractionID: p.iid, Approved: true, NextMode: "default"})
	}
	return a == keymap.AppCycleMode || a == keymap.ConfirmAmend || a == ActionPlanEdit, nil
}

// emptyView draws the empty-plan prompt.
func (p *Plan) emptyView(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	body := []string{" " + th.RenderMerged(exitPlanTitle, theme.Suggestion, theme.TextStrong), ""}
	body = append(body, Indent(exitPlanWhat, w, 1)...)
	body = append(body, "")
	opts := p.sel.View(th, g, w)
	// The mode's name is bold in the first option, as in Claude Code.
	if len(opts) > 0 && strings.Contains(opts[0], exitPlanMode) && p.sel.Cursor == 0 && !p.sel.Inert {
		sug := th.Spec(theme.Suggestion)
		opts[0] = strings.Replace(opts[0], sug.Render(exitPlanYes),
			sug.Render("Yes, and switch to ")+sug.Merge(theme.Spec{Bold: true}).Render(exitPlanMode)+sug.Render(" for this session"), 1)
	}
	body = append(body, opts...)
	hint := "enter to confirm · esc to cancel"
	switch {
	case p.sel.Inert:
		hint = "Waiting for an approver · you are attached as " + nonEmptyStr(p.o.Role, "observer")
	case env.Session != nil && env.Session.Conn().State != state.ConnConnected:
		hint = "Answers are disabled while disconnected from sxh-daemon"
	case p.sent:
		hint = "Sending answer…"
	}
	f := Frame{RuleTok: theme.Suggestion, Margin: 1, Hint: term.Truncate(hint, max1(w-1))}
	return f.Render(env, body, w, h)
}

// startsFeedback reports a key that, typed on another option, moves to
// the feedback field and types there: Claude Code 2.1.341 sends words
// typed while "Yes" is selected as feedback. Digits still pick their
// option; arrows and Enter keep their meaning.
func (p *Plan) startsFeedback(key string) bool {
	if p.empty || p.sel.Cursor == p.feedbackIndex() {
		return false
	}
	r := []rune(key)
	return len(r) == 1 && !unicode.IsDigit(r[0]) && unicode.IsPrint(r[0]) && !unicode.IsSpace(r[0])
}

// HandleKey implements Dialog: typing on option 3 writes the feedback,
// and a word typed on another option starts it.
func (p *Plan) HandleKey(env Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if !p.disabled(env) && p.startsFeedback(msg.String()) && msg.Text != "" {
		p.sel.Cursor = p.feedbackIndex()
	}
	if p.disabled(env) || p.empty || p.sel.Cursor != p.feedbackIndex() {
		return false, nil
	}
	switch msg.String() {
	case "backspace":
		if r := []rune(p.fb); len(r) > 0 {
			p.fb = string(r[:len(r)-1])
		}
		return true, nil
	case "space":
		p.fb += " "
		return true, nil
	}
	if msg.Text != "" {
		p.fb += term.Sanitize(msg.Text, term.Inline)
		p.notice = ""
		return true, nil
	}
	return false, nil
}

// Paste adds pasted text to the feedback field.
func (p *Plan) Paste(text string) bool {
	if p.sel.Inert || p.empty || p.sel.Cursor != p.feedbackIndex() {
		return false
	}
	p.fb += term.Sanitize(text, term.Inline)
	return true
}

// Sync closes the pane once the plan is decided, and asks for the plan
// again when the plan file changed.
func (p *Plan) Sync(env Env, ch state.Change) tea.Cmd {
	if env.Session == nil {
		return nil
	}
	in := state.InteractionByID(env.Session, p.iid)
	if in == nil {
		return Close(p.id, "")
	}
	if !in.Pending() {
		return Close(p.id, interactionToast(in, p.o.ClientID, "Plan"))
	}
	if pf := state.PlanFileOf(env.Session); pf.Rev != p.rev {
		p.rev = pf.Rev
		if pf.Path != "" {
			p.path = pf.Path
		}
		if env.HasGate(GatePlanFiles) {
			return intent(PlanRefreshIntent{InteractionID: p.iid})
		}
	}
	return nil
}

// interactionToast describes a resolution made elsewhere ("" for ours).
func interactionToast(in *state.Interaction, self, what string) string {
	switch in.State {
	case state.InteractionExpired:
		return what + " expired"
	case state.InteractionAnswered:
		if in.AnsweredBy != "" && in.AnsweredBy != self {
			return what + " answered by " + term.Sanitize(in.AnsweredBy, term.Inline)
		}
	case state.InteractionCancelled:
		switch {
		case in.AnsweredBy == "system" || in.AnsweredBy == "":
			// The daemon cancelled it: turn cancelled or daemon restart.
			if note := strings.TrimSpace(in.Note); note != "" {
				return what + " cancelled · " + term.Sanitize(note, term.Inline)
			}
			return what + " cancelled"
		case in.AnsweredBy != self:
			return what + " declined by " + term.Sanitize(in.AnsweredBy, term.Inline)
		}
	}
	return ""
}

// Height implements Dialog.
func (p *Plan) Height(env Env, w int) int { return len(p.View(env, w, 1<<20)) }

// View implements Dialog.
func (p *Plan) View(env Env, w, h int) []string {
	if p.empty {
		return p.emptyView(env, w, h)
	}
	th, g := env.Theme, env.Glyphs
	head := []string{
		" " + th.RenderMerged("Ready to code?", theme.Suggestion, theme.TextStrong),
		"",
		" Here is sxh's plan:",
		Dashed(env, w),
	}
	body := PaneMarkdown(th, p.text, w, 1)
	if strings.TrimSpace(p.text) == "" {
		body = []string{" " + th.Render(theme.Subtle, "(the plan is empty)")}
	}
	tail := []string{Dashed(env, w), ""}
	ask := []string{th.Render(theme.Rule, strings.Repeat(g.Rule, w))}
	ask = append(ask, Indent("sxh has written up a plan and is ready to execute. Would you like to proceed?", w, 1)...)
	ask = append(ask, "")
	// Option 3 is a text field: the typed feedback replaces its label.
	label := "Tell sxh what to change"
	if p.fb != "" {
		label = p.fb
	}
	if p.sel.Cursor == p.feedbackIndex() && !p.sel.Inert {
		label += "▏"
	}
	sel := *p.sel
	sel.Options = append([]Option(nil), p.sel.Options...)
	sel.Options[p.feedbackIndex()].Label = label
	opts := sel.View(th, g, w)
	ask = append(ask, opts...)
	ask = append(ask, "      "+th.Render(theme.Subtle, term.Truncate("shift+tab to approve with this feedback", max1(w-6))))
	noticeRows := 0
	if p.notice != "" {
		nl := Indent(th.Render(theme.Warning, p.notice), w, 1)
		noticeRows = len(nl)
		ask = append(ask, nl...)
	}
	hint := "ctrl+g to edit in " + nonEmptyStr(p.o.Editor, "$EDITOR")
	if path := p.displayPath(); path != "" {
		hint += " · " + path
	}
	switch {
	case p.sel.Inert:
		role := nonEmptyStr(p.o.Role, "observer")
		hint = "Waiting for an approver · you are attached as " + role
	case env.Session != nil && env.Session.Conn().State != state.ConnConnected:
		hint = "Answers are disabled while disconnected from sxh-daemon"
	case p.sent:
		hint = "Sending answer…"
	}
	f := Frame{RuleTok: theme.Suggestion, Margin: 1, Hint: term.Truncate(hint, max1(w-1))}
	fixed := f.Height(0) + len(head) + len(tail) + len(ask)
	if h > 0 && fixed+1 > h {
		// Short screen: the options and the hint come first (tui/43);
		// the plan is one line away with ctrl+g.
		head = []string{" " + th.RenderMerged("Ready to code?", theme.Suggestion, theme.TextStrong) + th.Render(theme.Subtle, " · sxh's plan:")}
		tail = nil
		ask = ask[len(ask)-len(opts)-1-noticeRows:]
		fixed = f.Height(0) + len(head) + len(ask)
		if fixed > h && noticeRows == 0 {
			ask = ask[:len(ask)-1] // drop "shift+tab to approve with this feedback"
			fixed--
		}
	}
	if h > 0 && fixed+len(body) > h {
		room := h - fixed
		if room <= 1 {
			body = body[:min(1, len(body))]
		} else if len(body) > room {
			keep := room - 1
			body = append(body[:keep:keep], " "+th.Render(theme.Subtle, fmt.Sprintf("… +%d lines · ctrl+g to see the whole plan", len(body)-keep)))
		}
	}
	var all []string
	for _, part := range [][]string{head, body, tail, ask} {
		all = append(all, part...)
	}
	return f.Render(env, all, w, h)
}

func (p *Plan) displayPath() string {
	if p.path == "" {
		return ""
	}
	return term.Sanitize(term.HomeRel(p.path, p.o.Home), term.Inline)
}

func nonEmptyStr(s, d string) string {
	if s == "" {
		return d
	}
	return s
}
