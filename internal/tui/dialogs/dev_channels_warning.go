package dialogs

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// DevChannelsWarning is the dialog a launch with
// --dangerously-load-development-channels shows, every time. Claude Code
// 2.1.351 (signed in; docs/cc-parity/captures/cc-2.1.351/signedin 28):
//
//	WARNING: Loading development channels
//
//	--dangerously-load-development-channels is for local channel development only. Do not use this option to run
//	channels you have downloaded off the internet.
//
//	Please use --channels to run a list of approved channels.
//
//	Channels: server:chan
//
//	❯ 1. I am using this for local development
//	  2. Exit
//
//	enter to confirm · esc to cancel
//
// The first option has the focus. The answer is a BypassDecisionMsg
// ("Exit" declines, Esc cancels).
type DevChannelsWarning struct {
	channels []string
	sel      *Select
	sent     bool
}

// The dialog's sentences (Claude Code 2.1.351).
const (
	devChannelsTitle = "WARNING: Loading development channels"
	devChannelsBody  = "--dangerously-load-development-channels is for local channel development only. Do not use this option to run channels you have downloaded off the internet."
	devChannelsUse   = "Please use --channels to run a list of approved channels."
)

// NewDevChannelsWarning builds the dialog for the flag's entries.
func NewDevChannelsWarning(channels []string) *DevChannelsWarning {
	d := &DevChannelsWarning{channels: channels}
	d.sel = NewSelect([]Option{
		{Label: "I am using this for local development", Value: "yes"},
		{Label: "Exit", Value: "no"},
	})
	return d
}

func (d *DevChannelsWarning) ID() string           { return "dev-channels-warning" }
func (d *DevChannelsWarning) Placement() Placement { return Pane }
func (d *DevChannelsWarning) Modal() bool          { return true }
func (d *DevChannelsWarning) Contexts() []keymap.Context {
	return []keymap.Context{keymap.Confirm, keymap.Select}
}

// HandleAction implements Dialog.
func (d *DevChannelsWarning) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if d.sent {
		return true, nil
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

func (d *DevChannelsWarning) HandleKey(Env, tea.KeyPressMsg) (bool, tea.Cmd) { return false, nil }
func (d *DevChannelsWarning) Sync(Env, state.Change) tea.Cmd                 { return nil }
func (d *DevChannelsWarning) Height(env Env, w int) int                      { return len(d.View(env, w, 1<<20)) }

// View implements Dialog.
func (d *DevChannelsWarning) View(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	bold := th.Spec(theme.Text)
	bold.Bold = true
	body := []string{"  " + bold.Render(devChannelsTitle), ""}
	// Claude Code wraps the text before the right edge: at 120 columns
	// "…to run" ends its row and "channels" (which would end at column
	// 119) starts the next.
	tw := max1(w - 4)
	body = append(body, Indent(devChannelsBody, tw, 2)...)
	body = append(body, "")
	body = append(body, Indent(devChannelsUse, tw, 2)...)
	body = append(body, "")
	for _, l := range Indent("Channels: "+term.Sanitize(strings.Join(d.channels, ", "), term.Inline), tw, 2) {
		body = append(body, th.Render(theme.Subtle, l))
	}
	body = append(body, "")
	for _, l := range d.sel.View(th, g, max1(w-1)) {
		body = append(body, " "+l)
	}
	f := Frame{RuleTok: theme.Error, Margin: 2, Hint: "enter to confirm " + g.Sep + " esc to cancel"}
	return f.Render(env, body, w, h)
}
