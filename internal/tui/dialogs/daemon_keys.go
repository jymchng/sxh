package dialogs

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

// DaemonKeysID is the dialog id of the offer to restart sxh-daemon with
// this terminal's provider keys (AUTH-06).
const DaemonKeysID = "daemon-keys"

// DaemonKeysMsg answers the offer: Yes restarts sxh-daemon with this
// terminal's provider key variables; false is No or Esc.
type DaemonKeysMsg struct{ Yes bool }

// NewDaemonKeysOffer asks whether to restart sxh-daemon with this
// terminal's provider key variables; names are the variables the daemon
// lacks or holds with another value. The question has the shape of
// Claude Code's setup questions (the auto-mode default question).
func NewDaemonKeysOffer(names []string) *SetupChoice {
	what := "a provider key variable"
	if len(names) > 1 {
		what = "provider key variables"
	}
	body := "This terminal has " + what + " that sxh-daemon does not have or has with another value: " +
		strings.Join(names, ", ") + ". sxh-daemon keeps the environment it was started with. " +
		"Restart it with this terminal's keys? Sessions stay open; a running turn resumes after the restart."
	d := &SetupChoice{id: DaemonKeysID, title: "Use this terminal's API keys?", body: body, esc: "esc to decline"}
	d.sel = NewSelect([]Option{
		{Label: "Yes, restart sxh-daemon with this terminal's keys", Value: "yes"},
		{Label: "No, keep the daemon's keys", Value: "no"},
	})
	d.sel.HideIndexes = true
	d.answer = func(v string, _ bool) tea.Msg { return DaemonKeysMsg{Yes: v == "yes"} }
	return d
}
