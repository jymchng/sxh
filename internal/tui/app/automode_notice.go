package app

import (
	"encoding/json"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// The auto mode notice (Claude Code 2.1.339): the first time this
// install starts a session in auto mode, the header carries Claude
// Code's four-row notice behind a ▎ bar, once (hasSeenAutoDefaultNotice):
//
//	▎ Auto mode is now sxh's default permission mode.
//	▎ Auto mode lets sxh handle permission prompts automatically. sxh checks each tool call for risky actions and
//	▎ prompt injection before executing, runs the ones it assesses as lower-risk, and blocks the rest.
//	▎ https://code.claude.com/docs/en/permission-modes
//
// skipAutoPermissionPrompt (managed, flag, user or the daemon's own
// settings, never a project: the user accepted the auto mode opt-in)
// leaves it out. The text is transcript.AutoModeNotice.
//
// Claude Code 2.1.353 (D353-113; live, captures cc-2.1.353/auto-notice)
// shows nothing on a switch to auto mode during a session: its long
// notice on the first switch is gone, with its hasSeenAutoModeEntryWarning
// key. So the notice is decided once, when the session is first seen: a
// session that was not in auto mode then gets none later.

type autoNoticeUI struct {
	done bool // decided for this run
	show bool // the header carries the notice
}

func autoNoticeState(m *Model) *autoNoticeUI { return feature[autoNoticeUI](m, "auto_notice") }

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
	st := autoNoticeState(m)
	if !autoNoticeOn || st.done || m.sid() == "" {
		return nil
	}
	st.done = true
	if m.s.PermissionMode() != "auto" || m.autoOptedIn() || m.prefs.Bool(prefs.SeenAutoDefaultNotice, false) {
		return nil
	}
	if m.o.ModeFromFlag {
		// Auto mode was asked for, it is not the default at work:
		// Claude Code 2.1.358 (live, OWN-122) shows no notice with
		// --permission-mode auto and shows it with no flag. The notice
		// is not recorded as seen (what Claude Code records then was
		// not seen).
		return nil
	}
	st.show = true
	m.syncHeader()
	return m.setPref(prefs.SeenAutoDefaultNotice, true)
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
