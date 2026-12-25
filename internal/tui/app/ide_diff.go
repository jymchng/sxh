package app

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/ide"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// A proposed edit as a diff in the connected editor (requirement EXT-21;
// Claude Code 2.1.337, bundle near byte 163352727; docs/protocol/ide.md):
//
//   - when the permission prompt of an Edit or Write arrives, the
//     session has an editor and the global diffTool is not "terminal"
//     (Claude Code's default is "auto"), the client asks the daemon to
//     show the change in the editor (ide.diff.open); the daemon holds the
//     editor's connection;
//   - while the editor shows it the prompt is titled "Opened changes in
//     <editor> ⧉" and has no diff; its answers work as usual, and the
//     person can also save or reject the change in the editor, which
//     answers the prompt (ide.diff_opened, ide.diff_closed);
//   - when the editor does not show it or goes away (outcome "failed"),
//     the prompt shows its own diff again.

// GateIDEDiff: the daemon shows a pending edit in the editor.
const GateIDEDiff daemonlink.Gate = "ide_diff"

// ideDiffCallTimeout bounds ide.diff.open, which answers at once.
const ideDiffCallTimeout = 10 * time.Second

func ideDiffs(s *state.Session) map[string]string {
	m, _ := s.Ext(dialogs.ExtIDEDiff).(map[string]string)
	if m == nil {
		m = map[string]string{}
		s.SetExt(dialogs.ExtIDEDiff, m)
	}
	return m
}

func init() {
	daemonlink.RegisterGate(GateIDEDiff, nil, "ide_diff")
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		switch ev.Type {
		case "permission.requested":
			var p struct {
				ID   string `json:"approval_id"`
				Tool string `json:"tool"`
			}
			if ev.Decode(&p) != nil || p.ID == "" {
				return nil
			}
			return m.ideOpenDiff(p.ID, p.Tool)
		case "ide.diff_opened":
			var p struct {
				ID   string `json:"approval_id"`
				Name string `json:"ide_name"`
			}
			if ev.Decode(&p) == nil && p.ID != "" {
				if p.Name == "" {
					p.Name = "IDE"
				}
				ideDiffs(m.s)[p.ID] = p.Name
			}
		case "ide.diff_closed", "permission.approved", "permission.denied", "permission.expired":
			var p struct {
				ID string `json:"approval_id"`
			}
			if ev.Decode(&p) == nil && p.ID != "" {
				delete(ideDiffs(m.s), p.ID)
			}
		}
		return nil
	})
}

// ideHasServer reports whether the session has an editor as its MCP
// server "ide".
func (m *Model) ideHasServer() bool {
	return ide.ServerURL(m.s.Info().Config["mcp_config"]) != ""
}

// ideEditor is the connected editor, when its lock file is known.
func (m *Model) ideEditor() *ide.Editor {
	if st := ideStateOf(m); st.current != nil {
		return st.current
	}
	url := ide.ServerURL(m.s.Info().Config["mcp_config"])
	if url == "" {
		return nil
	}
	for _, e := range ide.Detect(ideDirs(), m.ideCwd()) {
		if e.URL == url {
			return &e
		}
	}
	return nil
}

// ideOpenDiff asks the daemon to show the pending Edit or Write of an
// approval in the editor.
func (m *Model) ideOpenDiff(approvalID, tool string) tea.Cmd {
	if tool != "Edit" && tool != "Write" || !m.gate(string(GateIDEDiff)) || !m.o.Role.CanApprove() ||
		!m.ideHasServer() || m.prefs.String(prefs.DiffTool) == "terminal" {
		return nil
	}
	params := map[string]any{"approval_id": approvalID, "ide_name": m.ideName()}
	if e := m.ideEditor(); e != nil && e.RunningInWindows {
		params["running_in_windows"] = true
	}
	link, parent, sid := m.o.Link, m.ctx, m.s.ID()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, ideDiffCallTimeout)
		defer cancel()
		var res struct {
			Opened  bool   `json:"opened"`
			IDEName string `json:"ide_name"`
		}
		err := link.Call(ctx, "ide.diff.open", params, &res)
		return callMsg{then: func(m *Model) tea.Cmd {
			if err != nil || !res.Opened || m.s.ID() != sid {
				return nil
			}
			for _, a := range m.s.PendingApprovals() {
				if a.ID == approvalID {
					if res.IDEName == "" {
						res.IDEName = "IDE"
					}
					ideDiffs(m.s)[approvalID] = res.IDEName
				}
			}
			return nil
		}}
	}
}
