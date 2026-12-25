package dialogs

import (
	"github.com/sxh-io/sxh/internal/ide"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The permission prompt of an edit the connected editor shows as a diff
// (Claude Code 2.1.337's showingDiffInIDE, bundle near byte 165441584):
// the title is "Opened changes in <editor> ⧉", the diff is left out (it
// is in the editor), and in the terminal of an editor of VS Code's
// family the dim line "Save file to continue…" stands in its place. The
// question and the answers are the usual ones.

// ExtIDEDiff is the session extension holding the approvals the editor
// shows: map[approval id]editor name (app/ide_diff.go).
const ExtIDEDiff = "ide.diff"

// IDESaveHint reports whether the prompt shows "Save file to
// continue…": sxh runs in the terminal of an editor of VS Code's family
// (Claude Code's M6e). Replaceable in tests.
var IDESaveHint = func() bool {
	in, jetbrains := ide.InTerminal()
	return in && !jetbrains
}

// ideDiffOf is the editor showing the approval's change ("" = none).
func ideDiffOf(env Env, a *state.Approval) string {
	if env.Session == nil || a == nil {
		return ""
	}
	m, _ := env.Session.Ext(ExtIDEDiff).(map[string]string)
	return m[a.ID]
}

func ideDiffTitle(name string) string {
	return "Opened changes in " + term.Sanitize(name, term.Inline) + " ⧉"
}

// ideDiffBody stands where the diff would be.
func ideDiffBody(th *theme.Theme) []string {
	if !IDESaveHint() {
		return nil
	}
	return []string{" " + th.Render(theme.Subtle, "Save file to continue…")}
}
