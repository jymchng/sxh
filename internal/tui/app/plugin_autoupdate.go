package app

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The plugin auto-update notice (Claude Code 2.1.337 `Pt`): "Plugin
// updated: <name>" in the success colour, then a dim " · reloaded for
// this session" or " · Run /reload-plugins to apply", for ten seconds.
// The daemon sends it with extensions.reloaded (reason
// "plugin_autoupdate") and may repeat it for a client that was still
// attaching: the pass id tells the repeats.

// pluginAutoUpdateFor is Claude Code's timeoutMs of the notice.
const pluginAutoUpdateFor = 10 * time.Second

type pluginAutoUpdateState struct{ shown map[string]bool }

func init() {
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		if ev.Type != "extensions.reloaded" {
			return nil
		}
		var p struct {
			Reason      string `json:"reason"`
			AutoUpdated *struct {
				ID     string `json:"id"`
				Notice string `json:"notice"`
				Suffix string `json:"suffix"`
			} `json:"auto_updated"`
		}
		if ev.Decode(&p) != nil || p.Reason != "plugin_autoupdate" || p.AutoUpdated == nil || p.AutoUpdated.Notice == "" {
			return nil
		}
		st := feature[pluginAutoUpdateState](m, "pluginAutoUpdate")
		if st.shown == nil {
			st.shown = map[string]bool{}
		}
		if st.shown[p.AutoUpdated.ID] {
			return nil
		}
		st.shown[p.AutoUpdated.ID] = true
		m.toasts.ShowLead(kit.Clean(p.AutoUpdated.Notice), theme.Success, kit.Clean(p.AutoUpdated.Suffix), m.now, pluginAutoUpdateFor)
		return nil
	})
}
