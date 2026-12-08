package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/dialogs/usageview"
)

// /usage (hidden aliases /cost, /stats; SESS-13, CMD-14): session.usage
// with sub-agent sessions rolled in, and daemon-wide totals
// (runtime.usage) on a second tab when sxh-daemon serves them.

func init() {
	commands.Register(&commands.Command{
		Name: "usage", Aliases: []string{"cost", "stats"},
		Description: "Show session cost, plan usage, and activity stats",
		Gate:        string(daemonlink.GateUsage),
		Run: func(h commands.Host, _ string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.openUsage()
		},
	})
}

func (m *Model) openUsage() tea.Cmd {
	p := map[string]any{"session_id": m.sid(), "include_children": true}
	return call(m, "session.usage", p, func(m *Model, u usageview.Usage, err error) tea.Cmd {
		if err != nil {
			return m.failed("usage", err)
		}
		if !m.o.Caps.Gate(daemonlink.GateRuntimeUsage) {
			return m.Push(usagePane(&u, nil))
		}
		return call(m, "runtime.usage", map[string]any{}, func(m *Model, r usageview.RuntimeUsage, err error) tea.Cmd {
			if err != nil {
				return m.Push(usagePane(&u, nil))
			}
			return m.Push(usagePane(&u, &r))
		})
	})
}

func usagePane(u *usageview.Usage, r *usageview.RuntimeUsage) *kit.TextPane {
	p := &kit.TextPane{PaneID: "usage", Heading: "Usage"}
	if r != nil {
		p.Tabs = &dialogs.Tabs{Title: "Usage", Labels: []string{"Session", "All sessions"}}
	}
	p.Build = func(env dialogs.Env, w, tab int) []string {
		if tab == 1 && r != nil {
			return usageview.RuntimeLines(env, *r, w)
		}
		return usageview.UsageLines(env, *u, w)
	}
	return p
}
