package app

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/keymap"
)

// Permission modes (docs/protocol/permissions.md). The daemon owns the
// mode: the TUI asks with session.configure {permission_mode} and changes
// what it shows only on session.config_changed (no optimistic update).
const (
	ModeDefault     = "default"
	ModeAcceptEdits = "acceptEdits"
	ModePlan        = "plan"
	ModeBypass      = "bypassPermissions"
	ModeDontAsk     = "dontAsk"
)

// nextMode is the Shift+Tab cycle (PERM-08, KEY-02): default → accept
// edits → plan → bypass → default. Bypass is always in the cycle (owner
// decision 2026-12-03, D5; Claude Code offers it only after a launch
// flag); sxh-daemon still decides, and a refusal moves on to default.
// dontAsk (set by config, not by the cycle) leaves to default.
func nextMode(cur string) string {
	switch cur {
	case "", ModeDefault, "manual":
		return ModeAcceptEdits
	case ModeAcceptEdits:
		return ModePlan
	case ModePlan:
		return ModeBypass
	}
	return ModeDefault
}

const extModeTarget = "ui.mode_target"

// codeInvalidParams is JSON-RPC's invalid params (an unknown mode).
const codeInvalidParams = -32602

// modeTarget is the mode a pending session.configure asked for: further
// presses cycle from it, so fast presses do not repeat a step.
func (m *Model) modeTarget() string {
	if t, ok := m.s.Ext(extModeTarget).(string); ok && t != "" {
		return t
	}
	return m.s.PermissionMode()
}

// modeResultMsg is session.configure's outcome for a mode change.
type modeResultMsg struct {
	target string
	err    error
	cycle  bool // asked for by Shift+Tab
}

// setMode asks the daemon for a permission mode.
func (m *Model) setMode(target string) tea.Cmd { return m.requestMode(target, false) }

// requestMode asks the daemon for a permission mode; cycle marks a
// Shift+Tab step, which moves past a refused bypass instead of stopping.
func (m *Model) requestMode(target string, cycle bool) tea.Cmd {
	if !m.gate(string(daemonlink.GateSessionConfigure)) || !m.gate(string(daemonlink.GatePermissionModes)) {
		return m.unavailable("permission modes", string(daemonlink.GatePermissionModes))
	}
	if !m.o.Role.CanSubmit() {
		m.toasts.Show("Changing the permission mode needs the controller role (attached as "+string(m.o.Role)+")", m.now, 4*time.Second)
		return nil
	}
	m.s.SetExt(extModeTarget, target)
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return func() tea.Msg {
		_, err := link.Configure(ctx, sid, map[string]any{"permission_mode": target})
		return modeResultMsg{target: target, err: err, cycle: cycle}
	}
}

// modeError words a refused mode change.
func modeError(target string, err error) string {
	switch {
	case daemonlink.IsCode(err, daemonlink.CodeDenied) && target == ModeBypass:
		return "sxh-daemon does not allow bypass permissions for this client"
	case daemonlink.IsCode(err, codeInvalidParams):
		return "sxh-daemon does not support the " + target + " mode: " + err.Error()
	}
	return "mode change failed: " + err.Error()
}

func init() {
	RegisterActionHandler(keymap.AppCycleMode, func(m *Model, _ string) tea.Cmd {
		return m.requestMode(nextMode(m.modeTarget()), true)
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(modeResultMsg); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd {
			r := msg.(modeResultMsg)
			if r.err == nil {
				return nil
			}
			if t, _ := m.s.Ext(extModeTarget).(string); t == r.target {
				m.s.SetExt(extModeTarget, "")
			}
			m.toasts.Show(modeError(r.target, r.err), m.now, 6*time.Second)
			if r.target == ModePlan {
				m.planSubmitFailed()
			}
			// A refused bypass in the cycle goes on to default, so
			// Shift+Tab never gets stuck on plan.
			if r.cycle && r.target == ModeBypass {
				return m.requestMode(ModeDefault, true)
			}
			return nil
		}
	})
	// The pending target is reached once the daemon reports it.
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		if t, _ := m.s.Ext(extModeTarget).(string); t != "" && m.s.PermissionMode() == t {
			m.s.SetExt(extModeTarget, "")
		}
		return nil
	})
}
