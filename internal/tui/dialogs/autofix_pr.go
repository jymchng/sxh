package dialogs

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /autofix-pr's dialogs (Claude Code 2.1.339's autofix-pr command): the
// first-use notice and the progress pane.

// Dialog ids.
const (
	AutofixConsentID  = "autofix-pr-consent"
	AutofixProgressID = "autofix-pr-progress"
)

// Claude Code's texts.
const (
	AutofixTitle       = "Autofix PR"
	AutofixDescription = "Monitor and autofix any issues with the current PR"
	autofixNotice      = "Auto-fix monitors the PR and can post comments on your behalf using your GitHub identity."
	// AutofixChecking is the progress row while the PR is looked up and
	// the agent starts (Claude Code's "checking" step).
	AutofixChecking = "Detecting open PR for current branch…"
)

// AutofixConsentMsg answers the first-use notice.
type AutofixConsentMsg struct{ Continue bool }

// AutofixCancelMsg: Esc on the progress pane (Closed: the error shown
// was closed instead).
type AutofixCancelMsg struct{ Closed bool }

// AutofixConsent is the notice shown before the first autofix.
type AutofixConsent struct {
	sel  *Select
	sent bool
}

// NewAutofixConsent builds the notice.
func NewAutofixConsent() *AutofixConsent {
	return &AutofixConsent{sel: NewSelect([]Option{
		{Label: "Continue", Value: "continue", Description: "start monitoring this PR"},
		{Label: "Not now", Value: "cancel"},
	})}
}

func (d *AutofixConsent) ID() string                 { return AutofixConsentID }
func (d *AutofixConsent) Placement() Placement       { return Pane }
func (d *AutofixConsent) Modal() bool                { return true }
func (d *AutofixConsent) Contexts() []keymap.Context { return []keymap.Context{keymap.Select} }
func (d *AutofixConsent) HandleKey(Env, tea.KeyPressMsg) (bool, tea.Cmd) {
	return true, nil
}
func (d *AutofixConsent) Sync(Env, state.Change) tea.Cmd { return nil }
func (d *AutofixConsent) Height(env Env, w int) int      { return len(d.View(env, w, 1<<20)) }

// HandleAction implements Dialog.
func (d *AutofixConsent) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if d.sent {
		return true, nil
	}
	switch d.sel.Action(a, key) {
	case SelectCancel:
		d.sent = true
		return true, tea.Batch(Close(d.ID(), ""), intent(AutofixConsentMsg{}))
	case SelectChosen:
		o, _ := d.sel.Current()
		d.sent = true
		return true, tea.Batch(Close(d.ID(), ""), intent(AutofixConsentMsg{Continue: o.Value == "continue"}))
	}
	return true, nil
}

// View implements Dialog.
func (d *AutofixConsent) View(env Env, w, h int) []string {
	body := append(setupText(autofixNotice, w), "")
	for _, l := range d.sel.View(env.Theme, env.Glyphs, max1(w-1)) {
		body = append(body, " "+l)
	}
	return setupFrame(env, setupLook{upper: true}, AutofixTitle, "Before you start", body, []string{"Enter to confirm", "Esc to cancel"}, w, h)
}

// AutofixProgress is the pane while autofix starts: a spinner and the
// step, then the PR; or the error that stopped it.
type AutofixProgress struct {
	Step, PR, Err string
	sent          bool
}

// NewAutofixProgress builds the pane at its first step.
func NewAutofixProgress() *AutofixProgress { return &AutofixProgress{Step: AutofixChecking} }

func (d *AutofixProgress) ID() string                 { return AutofixProgressID }
func (d *AutofixProgress) Placement() Placement       { return Pane }
func (d *AutofixProgress) Modal() bool                { return true }
func (d *AutofixProgress) Contexts() []keymap.Context { return []keymap.Context{keymap.Select} }
func (d *AutofixProgress) HandleKey(Env, tea.KeyPressMsg) (bool, tea.Cmd) {
	return true, nil
}
func (d *AutofixProgress) Sync(Env, state.Change) tea.Cmd { return nil }
func (d *AutofixProgress) Height(env Env, w int) int      { return len(d.View(env, w, 1<<20)) }

// HandleAction implements Dialog: Esc cancels; with an error shown,
// Enter or Esc closes it.
func (d *AutofixProgress) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if d.sent {
		return true, nil
	}
	switch {
	case a == keymap.SelectCancel:
	case a == keymap.SelectAccept && d.Err != "":
	default:
		return true, nil
	}
	d.sent = true
	return true, tea.Batch(Close(d.ID(), ""), intent(AutofixCancelMsg{Closed: d.Err != ""}))
}

// View implements Dialog.
func (d *AutofixProgress) View(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	var body []string
	hint := []string{"Esc to cancel"}
	if d.Err != "" {
		for _, l := range setupText(d.Err, w) {
			body = append(body, th.Render(theme.Error, l))
		}
		hint = []string{"Enter to close", "Esc to close"}
	} else {
		frame := g.Spinner[int(env.Now.UnixMilli()/120)%len(g.Spinner)]
		body = append(body, "  "+th.Render(theme.Suggestion, frame)+" "+term.Sanitize(d.Step, term.Inline))
		if d.PR != "" {
			body = append(body, "  "+th.Render(theme.Subtle, "PR: "+term.Sanitize(d.PR, term.Inline)))
		}
	}
	return setupFrame(env, setupLook{upper: true}, AutofixTitle, AutofixDescription, body, hint, w, h)
}
