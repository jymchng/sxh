package app

import (
	"encoding/json"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// The auto-mode entry notice (Claude Code 2.1.337): the first time this
// install sees a session in auto mode, a notice explains it, once.
// skipAutoPermissionPrompt (managed, flag, user or the daemon's own
// settings, never a project: the user
// accepted the auto mode opt-in) leaves it out.
const autoModeNotice = "Auto mode lets sxh handle permission prompts automatically — sxh checks each tool call for risky actions and prompt injection before executing. Actions sxh identifies as safe are executed, while actions sxh identifies as risky are blocked and sxh may try a different approach. Ideal for long-running tasks. Sessions are slightly more expensive. sxh can make mistakes that allow harmful commands to run, it's recommended to only use in isolated environments. Shift+Tab to change mode."

type autoNoticeState struct{ done bool }

// autoNoticeOn is false in the package tests (their fixtures start in
// auto mode without a global state file).
var autoNoticeOn = true

func init() {
	RegisterAttachHook(func(m *Model) tea.Cmd { return m.autoModeEntryNotice() })
	RegisterChangeHook(func(m *Model, ch state.Change) tea.Cmd {
		if !ch.Session && !ch.Reset {
			return nil
		}
		return m.autoModeEntryNotice()
	})
}

// autoOptedIn reports skipAutoPermissionPrompt in a trusted scope.
func (m *Model) autoOptedIn() bool {
	for _, scope := range []string{"managed", "flag", "user", "system"} {
		if raw, ok := m.prefs.In(prefs.SkipAutoPrompt, scope); ok && string(raw) == "true" {
			return true
		}
	}
	return false
}

func (m *Model) autoModeEntryNotice() tea.Cmd {
	st := feature[autoNoticeState](m, "auto_notice")
	if !autoNoticeOn || st.done || m.s.PermissionMode() != "auto" {
		return nil
	}
	st.done = true
	if m.autoOptedIn() || m.prefs.Bool(prefs.SeenAutoEntryWarning, false) {
		return nil
	}
	var seq int64
	if items := m.s.Items(); len(items) > 0 {
		seq = items[len(items)-1].Seq
	}
	content, _ := json.Marshal(map[string]string{"text": autoModeNotice, "subtype": "notice"})
	it := state.Item{ID: "auto-notice-" + newQueryID(), SessionID: m.sid(), Type: state.ItemSystem,
		Content: content, Seq: seq, CreatedAt: m.now}
	m.tr.Sync(m.s, m.s.PutLocalItem(&it))
	return m.setPref(prefs.SeenAutoEntryWarning, true)
}

// planBypassNotice is Claude Code 2.1.339's notice when a session that
// started in bypass permissions enters plan mode (sxh: a session that
// started in bypassPermissions or has been in it; sxh-daemon then does
// not ask in plan mode either).
const planBypassNotice = "Session was started with bypass permissions, so plan mode won't ask before most edits or commands. Start a new session without bypass permissions for prompts in plan mode."

// configBypassStarted is permissions.ConfigBypassStarted.
const configBypassStarted = "permission_bypass_started"

type planBypassState struct{ shown bool }

func init() {
	RegisterAttachHook(func(m *Model) tea.Cmd { return m.planBypassEntryNotice() })
	RegisterChangeHook(func(m *Model, ch state.Change) tea.Cmd {
		if !ch.Session && !ch.Reset {
			return nil
		}
		return m.planBypassEntryNotice()
	})
}

// planBypassEntryNotice adds the notice each time the session enters
// plan mode after bypass permissions.
func (m *Model) planBypassEntryNotice() tea.Cmd {
	st := feature[planBypassState](m, "plan_bypass_notice")
	if m.s.PermissionMode() != ModePlan {
		st.shown = false
		return nil
	}
	if st.shown || m.s.Config(configBypassStarted) != "true" {
		return nil
	}
	st.shown = true
	var seq int64
	if items := m.s.Items(); len(items) > 0 {
		seq = items[len(items)-1].Seq
	}
	content, _ := json.Marshal(map[string]string{"text": planBypassNotice, "subtype": "notice"})
	it := state.Item{ID: "plan-bypass-notice-" + newQueryID(), SessionID: m.sid(), Type: state.ItemSystem,
		Content: content, Seq: seq, CreatedAt: m.now}
	m.tr.Sync(m.s, m.s.PutLocalItem(&it))
	return nil
}
