package dialogs

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ExternalImports asks whether a project's instruction files may import
// files outside the working directory. Claude Code 2.1.354 (live:
// docs/cc-parity/captures/cc-2.1.354/external-imports), at start-up after
// the trust question, once per project, and from /config:
//
//	Allow external CLAUDE.md file imports?
//
//	This project's CLAUDE.md or .claude/rules imports files outside the current working directory. Never allow
//	this for third-party repositories.
//
//	External imports:
//	  /home/u/x.md
//
//	Important: Only use Claude Code with files you trust. Accessing untrusted files may pose security risks
//	https://code.claude.com/docs/en/security
//
//	❯ No, disable external imports
//	  Yes, allow external imports
//
//	enter to confirm · esc to disable
//
// Esc answers No.
type ExternalImports struct {
	files []string
	sel   *Select
	sent  bool
}

// ExternalImportsID is the dialog's id.
const ExternalImportsID = "external-imports"

const (
	externalTitle  = "Allow external CLAUDE.md file imports?"
	externalBody   = "This project's CLAUDE.md or .claude/rules imports files outside the current working directory. Never allow this for third-party repositories."
	externalList   = "External imports:"
	externalNote   = "Important: Only use sxh with files you trust. Accessing untrusted files may pose security risks"
	externalGuide  = "https://code.claude.com/docs/en/security"
	externalNo     = "No, disable external imports"
	externalYes    = "Yes, allow external imports"
	externalEscape = "esc to disable"
)

// ExternalImportsMsg is the answer.
type ExternalImportsMsg struct{ Approved bool }

// NewExternalImports builds the dialog for the imported files.
func NewExternalImports(files []string) *ExternalImports {
	d := &ExternalImports{files: files}
	d.sel = NewSelect([]Option{{Label: externalNo, Value: "no"}, {Label: externalYes, Value: "yes"}})
	d.sel.HideIndexes = true
	return d
}

func (d *ExternalImports) ID() string           { return ExternalImportsID }
func (d *ExternalImports) Placement() Placement { return Pane }
func (d *ExternalImports) Modal() bool          { return true }
func (d *ExternalImports) Contexts() []keymap.Context {
	return []keymap.Context{keymap.Confirm, keymap.Select}
}

// HandleAction implements Dialog.
func (d *ExternalImports) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if d.sent {
		return true, nil
	}
	if len(key) == 1 && key[0] >= '0' && key[0] <= '9' {
		return true, nil // no numbers are shown: a digit must not allow
	}
	switch d.sel.Action(a, key) {
	case SelectMoved:
		return true, nil
	case SelectCancel:
		d.sent = true
		return true, intent(ExternalImportsMsg{})
	case SelectChosen:
		o, _ := d.sel.Current()
		d.sent = true
		return true, intent(ExternalImportsMsg{Approved: o.Value == "yes"})
	}
	return true, nil
}

func (d *ExternalImports) HandleKey(Env, tea.KeyPressMsg) (bool, tea.Cmd) { return false, nil }
func (d *ExternalImports) Sync(Env, state.Change) tea.Cmd                 { return nil }
func (d *ExternalImports) Height(env Env, w int) int                      { return len(d.View(env, w, 1<<20)) }

// View implements Dialog.
func (d *ExternalImports) View(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	body := []string{"  " + th.Render(theme.Warning, externalTitle), ""}
	body = append(body, Indent(externalBody, w, 2)...)
	body = append(body, "", "  "+externalList)
	for _, f := range d.files {
		body = append(body, Indent(term.Sanitize(f, term.Inline), w, 4)...)
	}
	body = append(body, "")
	body = append(body, Indent(externalNote, w, 2)...)
	body = append(body, "  "+Link(env, theme.Subtle, externalGuide, externalGuide), "")
	for _, l := range d.sel.View(th, g, max1(w-1)) {
		body = append(body, " "+l)
	}
	f := Frame{RuleTok: theme.Warning, Margin: 2, Hint: "enter to confirm " + g.Sep + " " + externalEscape}
	return f.Render(env, body, w, h)
}

// ExternalImportsLinear is the question for the linear interface, in the
// form of TrustLinear.
func ExternalImportsLinear(files []string) []string {
	out := []string{"Permission Required: " + externalTitle, externalBody, externalList}
	for _, f := range files {
		out = append(out, "> "+term.Sanitize(f, term.Inline))
	}
	return append(out, externalNote, externalGuide, "y. "+externalYes, "n. "+externalNo)
}
