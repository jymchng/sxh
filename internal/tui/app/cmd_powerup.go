package app

import (
	"encoding/json"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/dialogs/powerup"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// /powerup (Claude Code 2.1.337, a local-jsx command): ten short lessons
// on what sxh can do; a lesson marked done is kept in the global state
// (~/.sxh.json, powerupsUnlocked). Closing the list records "Power-ups
// closed" as a system line.

// powerupsUnlocked is Claude Code's global key.
var powerupsUnlocked = prefs.G("powerupsUnlocked")

func init() {
	commands.Register(&commands.Command{
		Name: "powerup", Description: "Learn sxh features in short lessons",
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			var done []string
			if raw, ok := m.prefs.Raw(powerupsUnlocked); ok {
				_ = json.Unmarshal(raw, &done)
			}
			return m.Push(powerup.New(done))
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case powerup.Unlock:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				ids := msg.(powerup.Unlock).IDs
				return m.setPrefsThen(func(m *Model, err error) tea.Cmd {
					if err != nil {
						m.toast("Couldn't save power-ups: "+prefError(err), 5*time.Second)
					}
					return nil
				}, prefs.Change{Pref: powerupsUnlocked, Value: ids})
			}
		case powerup.Closed:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				return m.record("powerup", "", "Power-ups closed", recSystem, nil)
			}
		case powerup.Tick:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				if d, ok := m.dlg.Get(powerup.ID).(*powerup.Dialog); ok && d.Animating(m.now) {
					return powerup.TickCmd()
				}
				return nil
			}
		}
		return nil
	})
}
