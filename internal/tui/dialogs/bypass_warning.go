package dialogs

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// BypassWarning is the dialog a launch in bypassPermissions mode shows
// until it was accepted once (PERM-30). Claude Code 2.1.337
// (captures/permission-modes/claude-code/start-m-skip-dialog):
//
//	WARNING: Claude Code running in Bypass Permissions mode
//
//	In Bypass Permissions mode, Claude Code will not ask for your approval before running potentially dangerous
//	commands.
//	This mode should only be used in a sandboxed container/VM that has restricted internet access and can easily be
//	restored if damaged.
//
//	By proceeding, you accept all responsibility for actions taken while running in Bypass Permissions mode.
//
//	https://code.claude.com/docs/en/security
//
//	❯ No, exit
//	  Yes, I accept
//
//	enter to confirm · esc to cancel
//
// "No, exit" has the focus and ends the program with status 1; Esc ends
// it with status 0; accepting is remembered (the user setting
// skipDangerousModePermissionPrompt, Claude Code's settings key).
type BypassWarning struct {
	sel  *Select
	sent bool
}

// BypassDecisionMsg is the dialog's outcome.
type BypassDecisionMsg struct {
	Accepted  bool
	Cancelled bool // Esc: leave without an answer
}

// The dialog's sentences (Claude Code 2.1.337, with sxh's name; the last
// line names sxh's own document where Claude Code links its security
// page).
const (
	bypassTitle  = "WARNING: sxh running in Bypass Permissions mode"
	bypassBody1  = "In Bypass Permissions mode, sxh will not ask for your approval before running potentially dangerous commands."
	bypassBody2  = "This mode should only be used in a sandboxed container/VM that has restricted internet access and can easily be restored if damaged."
	bypassAccept = "By proceeding, you accept all responsibility for actions taken while running in Bypass Permissions mode."
	bypassDocs   = "docs/protocol/permissions.md (Permission modes)"
)

// NewBypassWarning builds the dialog.
func NewBypassWarning() *BypassWarning {
	d := &BypassWarning{}
	d.sel = NewSelect([]Option{
		{Label: "No, exit", Value: "no"},
		{Label: "Yes, I accept", Value: "yes"},
	})
	d.sel.HideIndexes = true
	return d
}

func (d *BypassWarning) ID() string           { return "bypass-warning" }
func (d *BypassWarning) Placement() Placement { return Pane }
func (d *BypassWarning) Modal() bool          { return true }
func (d *BypassWarning) Contexts() []keymap.Context {
	return []keymap.Context{keymap.Confirm, keymap.Select}
}

// HandleAction implements Dialog.
func (d *BypassWarning) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if d.sent {
		return true, nil
	}
	if len(key) == 1 && key[0] >= '0' && key[0] <= '9' {
		return true, nil // no numbers are shown: a digit must not accept
	}
	switch d.sel.Action(a, key) {
	case SelectMoved:
		return true, nil
	case SelectCancel:
		d.sent = true
		return true, intent(BypassDecisionMsg{Cancelled: true})
	case SelectChosen:
		o, _ := d.sel.Current()
		d.sent = true
		return true, intent(BypassDecisionMsg{Accepted: o.Value == "yes"})
	}
	return true, nil
}

func (d *BypassWarning) HandleKey(Env, tea.KeyPressMsg) (bool, tea.Cmd) { return false, nil }
func (d *BypassWarning) Sync(Env, state.Change) tea.Cmd                 { return nil }
func (d *BypassWarning) Height(env Env, w int) int                      { return len(d.View(env, w, 1<<20)) }

// View implements Dialog.
func (d *BypassWarning) View(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	body := []string{"  " + th.Render(theme.Error, bypassTitle), ""}
	body = append(body, Indent(bypassBody1, w, 2)...)
	body = append(body, Indent(bypassBody2, w, 2)...)
	body = append(body, "")
	body = append(body, Indent(bypassAccept, w, 2)...)
	body = append(body, "", "  "+bypassDocs, "")
	for _, l := range d.sel.View(th, g, max1(w-1)) {
		body = append(body, " "+l)
	}
	f := Frame{RuleTok: theme.Error, Margin: 2, Hint: "enter to confirm " + g.Sep + " esc to cancel"}
	return f.Render(env, body, w, h)
}
