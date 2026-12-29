package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/teammode"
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
	ModeAuto        = "auto"
)

// nextMode is the Shift+Tab cycle (PERM-08, KEY-02), Claude Code
// 2.1.337's (docs/cc-parity/permission-modes.md §3):
//
//	default → accept edits → plan → [bypass] → [auto] → default
//
// In Claude Code bypass is in the cycle only when the session was started
// for it (--dangerously-skip-permissions,
// --allow-dangerously-skip-permissions, --permission-mode
// bypassPermissions); sxh always offers it (Options.BypassInCycle, owner
// decision 2026-12-08). Auto is there only when sxh-daemon has the mode. From bypass the cycle goes on to auto; auto and dontAsk (set
// by a flag or the configuration, never by the cycle) leave to default.
// sxh-daemon still decides: a mode it refuses is skipped.
func nextMode(cur string, bypass, auto bool) string {
	afterBypass := ModeDefault
	if auto {
		afterBypass = ModeAuto
	}
	switch cur {
	case "", ModeDefault, "manual":
		return ModeAcceptEdits
	case ModeAcceptEdits:
		return ModePlan
	case ModePlan:
		if bypass {
			return ModeBypass
		}
		return afterBypass
	case ModeBypass:
		return afterBypass
	}
	return ModeDefault
}

// cycleNext is the next Shift+Tab step from cur for this session. In a
// teammate's view the steps that would not hold are skipped (Claude Code
// 2.1.337's via): the teammate follows its lead's acceptEdits, auto or
// bypassPermissions mode unless the chosen mode is plan or within the
// lead's. The rule is internal/teammode's, which sxh-daemon applies; the
// lead's mode is the session's teammate_lead_mode (feature
// teammate_mode_follow; an older daemon sends none and the cycle is the
// plain one).
func (m *Model) cycleNext(cur string) string {
	bypass, auto := m.bypassInCycle(), m.gate(string(daemonlink.GateAutoMode)) && !m.autoRefused()
	plain := func(c string) string { return nextMode(c, bypass, auto) }
	if lead := m.s.Config(teammode.KeyLead); lead != "" && m.s.Config("teammate") != "" {
		return teammode.Next(cur, lead, plain)
	}
	return plain(cur)
}

const extAutoRefused = "ui.auto_refused"

// bypassInCycle reports whether Shift+Tab offers bypassPermissions: the
// launch asked for it (Options.BypassInCycle) or the session is, or was
// during this run, in that mode.
func (m *Model) bypassInCycle() bool {
	return m.o.BypassInCycle || m.s.PermissionMode() == ModeBypass
}

// autoRefused reports that sxh-daemon refused auto mode for this session
// (it is turned off): the cycle then leaves it out, as Claude Code's does
// with permissions.disableAutoMode.
func (m *Model) autoRefused() bool {
	v, _ := m.s.Ext(extAutoRefused).(bool)
	return v
}

// autoNotForModel is the daemon's (and Claude Code's) word for a model
// without auto mode (application.AutoNotForModel).
const autoNotForModel = "auto mode unavailable for this model"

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
	case daemonlink.IsCode(err, daemonlink.CodeDenied) && target == ModeAuto:
		return "auto mode is turned off: " + err.Error()
	case daemonlink.IsCode(err, codeInvalidParams):
		return "sxh-daemon does not support the " + target + " mode: " + err.Error()
	}
	return "mode change failed: " + err.Error()
}

func init() {
	RegisterActionHandler(keymap.AppCycleMode, func(m *Model, _ string) tea.Cmd {
		return m.requestMode(m.cycleNext(m.modeTarget()), true)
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
			if r.target == ModeAuto && daemonlink.IsCode(r.err, daemonlink.CodeDenied) && strings.Contains(r.err.Error(), autoNotForModel) {
				// The session's model has no auto mode: Claude Code
				// 2.1.358 says so each time the cycle passes it (live,
				// --model claude-haiku-4-5), and offers it again after
				// a change of model.
				m.toasts.Show(autoNotForModel, m.now, 4*time.Second)
				if r.cycle {
					return m.requestMode(ModeDefault, true)
				}
				return nil
			}
			if r.target == ModeAuto && daemonlink.IsCode(r.err, daemonlink.CodeDenied) {
				m.s.SetExt(extAutoRefused, true)
				if r.cycle {
					// Auto mode is turned off: the cycle skips it
					// without a word, as Claude Code's does.
					return m.requestMode(ModeDefault, true)
				}
			}
			m.toasts.Show(modeError(r.target, r.err), m.now, 6*time.Second)
			if r.target == ModePlan {
				m.planSubmitFailed()
			}
			// A refused bypass in the cycle goes on, so Shift+Tab never
			// gets stuck on plan.
			if r.cycle && r.target == ModeBypass {
				return m.requestMode(nextMode(ModeBypass, false, m.gate(string(daemonlink.GateAutoMode)) && !m.autoRefused()), true)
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
