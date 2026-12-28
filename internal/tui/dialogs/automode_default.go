package dialogs

import tea "charm.land/bubbletea/v2"

// AutoDefaultNudgeID is the dialog id of the auto-mode default question.
const AutoDefaultNudgeID = "auto-default-nudge"

// The question Claude Code 2.1.341 asks when the user's settings start a
// session in another mode than auto (live capture
// docs/cc-parity/captures/cc-2.1.341/trust/automode-default.txt), with
// sxh's name.
const (
	autoDefaultTitle = "Make auto mode your default permission mode?"
	autoDefaultBody  = "Auto mode lets sxh handle permission prompts automatically. sxh checks each tool call for risky actions and prompt injection before executing, runs the ones it assesses as lower-risk, and blocks the rest."
	autoDefaultYes   = "Yes, set auto mode as my default permission mode"
)

// AutoDefaultNudgeMsg answers the question: Yes sets auto mode as the
// default; false is "No, keep …" or Esc.
type AutoDefaultNudgeMsg struct{ Yes bool }

// autoDefaultKeep names the mode the No option keeps (live: "No, keep
// manual mode", "No, keep accept edits", "No, keep plan mode").
func autoDefaultKeep(mode string) string {
	switch mode {
	case "acceptEdits":
		return "accept edits"
	case "plan":
		return "plan mode"
	}
	return "manual mode"
}

// NewAutoDefaultNudge asks whether auto mode becomes the default; mode
// is the one the user's settings chose.
func NewAutoDefaultNudge(mode string) *SetupChoice {
	d := &SetupChoice{id: AutoDefaultNudgeID, title: autoDefaultTitle, body: autoDefaultBody, esc: "esc to decline"}
	d.sel = NewSelect([]Option{
		{Label: autoDefaultYes, Value: "yes"},
		{Label: "No, keep " + autoDefaultKeep(mode), Value: "no"},
	})
	d.sel.HideIndexes = true
	d.typeThrough = true
	d.answer = func(v string, _ bool) tea.Msg { return AutoDefaultNudgeMsg{Yes: v == "yes"} }
	return d
}
