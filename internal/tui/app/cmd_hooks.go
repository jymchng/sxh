package app

import (
	"strconv"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	hooksdlg "github.com/sxh-io/sxh/internal/tui/dialogs/hooks"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /hooks (CMD-36, EXT-03): the read-only list of hooks.list (BE-D2).

func init() {
	commands.Register(&commands.Command{
		Name:        "hooks",
		Description: "Show the hooks that run on tool calls, prompts and session events",
		Gate:        string(daemonlink.GateHooks),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return extOpen(m, "hooks.list", hooksdlg.New)
		},
	})
	// hook.progress (ephemeral, EXT-01): the hooks of one event while
	// they run, shown in the activity line as "<status>… n/m".
	state.Register("hook.progress", func(s *state.Session, e state.Event) state.Change {
		var p hookProgress
		if e.Decode(&p) != nil {
			return state.Change{}
		}
		if p.State != "running" || p.Total <= 0 {
			s.SetExt(hookProgressKey, nil)
		} else {
			s.SetExt(hookProgressKey, p)
		}
		return state.Change{Session: true}
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(hooksdlg.Refresh); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd {
			return extReload[hooksdlg.List, *hooksdlg.Dialog](m, hooksdlg.ID, "hooks.list", "", theme.Text)
		}
	})
}

const hookProgressKey = "hook.progress"

// hookProgress is the payload of hook.progress.
type hookProgress struct {
	Event  string `json:"event"`
	State  string `json:"state"`
	Index  int    `json:"index"`
	Total  int    `json:"total"`
	Status string `json:"status"`
	TurnID string `json:"turn_id"`
}

// hookPhase is the activity-line phrase while hooks run for the turn
// ("" when none do): "<status>… n/m", as Claude Code shows it inside the
// spinner parentheses.
func (m *Model) hookPhase(turnID string) string {
	p, ok := m.s.Ext(hookProgressKey).(hookProgress)
	if !ok || (p.TurnID != "" && turnID != "" && p.TurnID != turnID) {
		return ""
	}
	status := kit.Clean(p.Status)
	if status == "" {
		status = "running " + kit.Clean(p.Event) + " hooks"
	}
	return status + m.g.Ellipsis + " " + strconv.Itoa(p.Index) + "/" + strconv.Itoa(p.Total)
}
