package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// Composer wiring (TUI-2): history merges the session's prompts, "!"
// shell mode follows the user_shell gate and the role, and editorMode
// "vim" starts the composer in vim mode.

func init() {
	RegisterSetupHook(func(m *Model) tea.Cmd {
		if !m.o.NoHistory {
			m.comp.SetSessionPrompts(m.sessionPrompts)
		}
		m.comp.SetShellCheck(m.shellUnavailable)
		if m.o.EditorMode == "vim" {
			m.comp.SetVim(true, m.o.VimRemaps)
		}
		return nil
	})
}

// sessionPrompts returns the attached session's user prompts (from any
// client) for history browsing and Ctrl+R (COMP-05/06).
func (m *Model) sessionPrompts() []composer.HistoryEntry {
	if m.s.HasOlder() {
		histUI(m).want = true // the older prompts come next (PERF-HIST-06)
	}
	var out []composer.HistoryEntry
	for _, it := range m.s.Items() {
		if it.Type != state.ItemUser {
			continue
		}
		if !m.s.ItemFromUser(it) {
			continue // a notice the daemon delivered, not a prompt
		}
		t := it.Text()
		if t == "" {
			continue
		}
		out = append(out, composer.HistoryEntry{TS: it.CreatedAt, Workspace: m.o.Workspace, SessionID: m.s.ID(), Text: t})
	}
	return out
}

// shellUnavailable is why "!" shell mode cannot run ("" when it can).
func (m *Model) shellUnavailable() string {
	if !m.gate(string(daemonlink.GateShell)) {
		return "! shell mode needs daemon support (" + string(daemonlink.GateShell) + ")"
	}
	if !m.o.Role.CanSubmit() {
		return "! shell mode needs a controller attachment"
	}
	return ""
}

// historyEntry is a local history record for text sent outside the
// composer's own submit (send now, rendered custom commands).
func historyEntry(m *Model, text string) composer.HistoryEntry {
	return composer.HistoryEntry{TS: m.now.UTC(), Workspace: m.o.Workspace, SessionID: m.s.ID(), Text: text}
}
