package dialogs

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/codemode"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// CodeModeOptIn is the dialog of the first Code Mode session
// (CODEMODE-02), with Claude Code 2.1.346's texts (docs/cc-parity/
// code-mode-2.1.346.md section 2.2; the layout was not captured and
// follows sxh's start-up dialogs):
//
//	Turn on Code Mode (experimental)?
//
//	In Code Mode (experimental), Claude works by writing and running JavaScript that calls its tools, …
//	Sessions start in the same permission mode as without Code Mode, …
//	A session that is resumed where Code Mode is off or unavailable moves to the ordinary tools …
//	Tell us how it goes with /feedback
//
//	❯ Yes, turn on Code Mode
//	  No, start with the ordinary tools
//
//	enter to confirm · esc to cancel
type CodeModeOptIn struct {
	sel  *Select
	sent bool
}

// CodeModeOptInMsg is the dialog's outcome.
type CodeModeOptInMsg struct {
	Accepted  bool
	Cancelled bool // Esc: start without an answer (asked again next time)
}

// NewCodeModeOptIn builds the dialog.
func NewCodeModeOptIn() *CodeModeOptIn {
	d := &CodeModeOptIn{}
	d.sel = NewSelect([]Option{
		{Label: codemode.DialogYes, Value: "yes"},
		{Label: codemode.DialogNo, Value: "no"},
	})
	return d
}

func (d *CodeModeOptIn) ID() string           { return "code-mode-opt-in" }
func (d *CodeModeOptIn) Placement() Placement { return Pane }
func (d *CodeModeOptIn) Modal() bool          { return true }
func (d *CodeModeOptIn) Contexts() []keymap.Context {
	return []keymap.Context{keymap.Confirm, keymap.Select}
}

// HandleAction implements Dialog.
func (d *CodeModeOptIn) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if d.sent {
		return true, nil
	}
	switch d.sel.Action(a, key) {
	case SelectMoved:
		return true, nil
	case SelectCancel:
		d.sent = true
		return true, intent(CodeModeOptInMsg{Cancelled: true})
	case SelectChosen:
		o, _ := d.sel.Current()
		d.sent = true
		return true, intent(CodeModeOptInMsg{Accepted: o.Value == "yes"})
	}
	return true, nil
}

func (d *CodeModeOptIn) HandleKey(Env, tea.KeyPressMsg) (bool, tea.Cmd) { return false, nil }
func (d *CodeModeOptIn) Sync(Env, state.Change) tea.Cmd                 { return nil }
func (d *CodeModeOptIn) Height(env Env, w int) int                      { return len(d.View(env, w, 1<<20)) }

// View implements Dialog.
func (d *CodeModeOptIn) View(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	body := []string{"  " + th.Render(theme.Suggestion, codemode.DialogTitle), ""}
	body = append(body, Indent(codemode.DialogIntro, w, 2)...)
	body = append(body, "")
	body = append(body, Indent(codemode.DialogAutoMode, w, 2)...)
	body = append(body, "")
	body = append(body, Indent(codemode.DialogResume, w, 2)...)
	body = append(body, "")
	for _, l := range Indent(codemode.DialogFeedback, w, 2) {
		body = append(body, th.Render(theme.Subtle, l))
	}
	body = append(body, "")
	for _, l := range d.sel.View(th, g, max1(w-1)) {
		body = append(body, " "+l)
	}
	f := Frame{RuleTok: theme.Suggestion, Margin: 2, Hint: "enter to confirm " + g.Sep + " esc to cancel"}
	return f.Render(env, body, w, h)
}
