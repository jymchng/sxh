package app

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	cfgdlg "github.com/sxh-io/sxh/internal/tui/dialogs/config"
)

// The question about files outside the project that its CLAUDE.md or
// rules import (Claude Code 2.1.354; dialogs.ExternalImports). The daemon
// lists the files and keeps the answer (workspace.imports.get/set).

// featureExternalImports: the daemon asks before it loads such files.
const featureExternalImports = "external_imports"

// ExternalImports is workspace.imports.get's result.
type ExternalImports struct {
	Files    []string `json:"files"`
	Approved bool     `json:"approved"`
	Asked    bool     `json:"asked"`
}

// ExternalImportsNeeded reads the imports of path and reports whether the
// user has to be asked about them.
func ExternalImportsNeeded(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, path string) (ExternalImports, bool, error) {
	var info ExternalImports
	if !caps.Gate(daemonlink.Gate(featureExternalImports)) {
		return info, false, nil
	}
	if err := link.Call(ctx, "workspace.imports.get", map[string]any{"path": path}, &info); err != nil {
		return info, false, err
	}
	return info, len(info.Files) > 0 && !info.Approved && !info.Asked, nil
}

// SetExternalImports records the answer for path.
func SetExternalImports(ctx context.Context, link daemonlink.Link, path string, approved bool) error {
	return link.Call(ctx, "workspace.imports.set", map[string]any{"path": path, "approved": approved}, nil)
}

// RunExternalImports shows the question before a session exists.
// answered is false when the user left the program instead.
func RunExternalImports(ctx context.Context, o TrustOptions, files []string, popts ...tea.ProgramOption) (approved, answered bool, err error) {
	ans, err := runWarning(ctx, o, dialogs.NewExternalImports(files), popts...)
	return ans == BypassAccepted, ans != BypassCancelled, err
}

// externalImportsState is what /config knows about the session's folder.
type externalImportsState struct{ info ExternalImports }

func externalImportsOf(m *Model) *externalImportsState {
	return feature[externalImportsState](m, "externalimports")
}

// externalImportsRow is Claude Code's "External CLAUDE.md includes" row,
// shown for a project that has such imports; Enter opens the question.
func externalImportsRow() configRow {
	return configRow{id: "showExternalIncludesDialog", label: "External CLAUDE.md includes", kind: cfgdlg.Open, panelOnly: true,
		hidden: func(m *Model) bool { return len(externalImportsOf(m).info.Files) == 0 },
		value:  func(m *Model) string { return cfgdlg.OnOff(externalImportsOf(m).info.Approved) }}
}

// readExternalImports refreshes the row of an open /config.
func (m *Model) readExternalImports() tea.Cmd {
	dir := m.workspacePath()
	if dir == "" || !m.gate(featureExternalImports) {
		return nil
	}
	return call(m, "workspace.imports.get", map[string]any{"path": dir}, func(m *Model, info ExternalImports, err error) tea.Cmd {
		if err == nil {
			externalImportsOf(m).info = info
			m.refreshSettings()
		}
		return nil
	})
}

// openExternalImports opens the question from /config.
func (m *Model) openExternalImports() tea.Cmd {
	return m.Push(dialogs.NewExternalImports(externalImportsOf(m).info.Files))
}

func init() {
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(dialogs.ExternalImportsMsg); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd {
			ans := msg.(dialogs.ExternalImportsMsg)
			closed := dialogs.Close(dialogs.ExternalImportsID, "")
			return tea.Batch(closed, call(m, "workspace.imports.set", map[string]any{"path": m.workspacePath(), "approved": ans.Approved},
				func(m *Model, info ExternalImports, err error) tea.Cmd {
					if err != nil {
						m.toast("workspace.imports.set failed: "+err.Error(), 8*time.Second)
						return nil
					}
					externalImportsOf(m).info = info
					if r, ok := findRow("showExternalIncludesDialog"); ok {
						m.noteConfigChange(r.id, m.configChangeLine(r, "", ""))
					}
					m.refreshSettings()
					return nil
				}))
		}
	})
}
