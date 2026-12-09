package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// /tui [classic|fullscreen] (Claude Code 2.1.337, uAc). sxh only has the
// fullscreen renderer (STANCE: fullscreen only), so:
//
//   - no argument: `Current renderer: fullscreen. Usage: /tui <classic|fullscreen>`
//   - an unknown one: `Unknown renderer "<x>". Usage: /tui <classic|fullscreen>`
//     (lowercased, classic read as "default", as Claude Code prints it)
//   - fullscreen: saves the user setting tui:"fullscreen", then
//     `Already using the fullscreen renderer.`; a failed write gives
//     `Couldn't save this setting: <msg>`
//   - classic: nothing is saved; `sxh only has the fullscreen renderer.`
//     (owner question: Claude Code saves tui:"default" and restarts into
//     its classic renderer, which sxh does not have)
//
// Every outcome is a system record.

const tuiUsage = "Usage: /tui <classic|fullscreen>"

func init() {
	commands.Register(&commands.Command{
		Name: "tui", ArgHint: "[classic|fullscreen]",
		Description: "Set the terminal UI renderer (classic | fullscreen)",
		Complete: commands.First(func(commands.Host) []commands.Completion {
			return commands.Values("classic", "fullscreen")
		}),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.runTUI(args)
		},
	})
}

func (m *Model) runTUI(args string) tea.Cmd {
	arg := strings.ToLower(strings.TrimSpace(args))
	if arg == "classic" {
		arg = "default"
	}
	say := func(text string) tea.Cmd {
		return m.record("tui", args, text, recSystem, toastFallback(text, 5*time.Second))
	}
	switch arg {
	case "":
		return say("Current renderer: fullscreen. " + tuiUsage)
	case "default":
		return say("sxh only has the fullscreen renderer.")
	case "fullscreen":
		return m.setPrefsThen(func(m *Model, err error) tea.Cmd {
			if err != nil {
				return say("Couldn't save this setting: " + prefError(err))
			}
			return say("Already using the fullscreen renderer.")
		}, prefs.Change{Pref: prefs.CCTui, Value: "fullscreen"})
	}
	return say(`Unknown renderer "` + arg + `". ` + tuiUsage)
}
