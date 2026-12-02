package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// /plan [text] enters plan mode (PLAN-01, CMD-10). With text, the prompt
// is sent once the daemon reports plan mode, so the turn runs under it.
func init() {
	commands.Register(&commands.Command{
		Name:        "plan",
		ArgHint:     "[description]",
		Description: "Enter plan mode, optionally with a task to plan",
		Gate:        string(daemonlink.GatePermissionModes),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := h.(host).m
			text := strings.TrimSpace(args)
			if m.s.PermissionMode() == ModePlan {
				if text != "" {
					return m.sendPrompt(text, false)
				}
				h.Toast("Already in plan mode")
				return nil
			}
			cmd := m.setMode(ModePlan)
			if cmd != nil && text != "" {
				m.s.SetExt(extPlanSubmit, text)
			}
			return cmd
		},
	})
	// Send the /plan text once plan mode is on.
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		text, _ := m.s.Ext(extPlanSubmit).(string)
		if text == "" || m.s.PermissionMode() != ModePlan {
			return nil
		}
		m.s.SetExt(extPlanSubmit, "")
		return m.sendPrompt(text, false)
	})
}

const extPlanSubmit = "ui.plan_submit"

// planSubmitFailed puts the /plan text back in the composer when plan
// mode could not be entered, so nothing typed is lost.
func (m *Model) planSubmitFailed() {
	text, _ := m.s.Ext(extPlanSubmit).(string)
	if text == "" {
		return
	}
	m.s.SetExt(extPlanSubmit, "")
	if m.comp.Empty() {
		m.comp.SetValue(text)
	}
}
