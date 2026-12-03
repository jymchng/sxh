package app

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// Shared plumbing of the TUI-4 commands (sessions, models, context, usage,
// history operations, workspace and extension views): asynchronous daemon
// calls whose results are applied on the Update loop, and access to the
// model from a command's Host.

// callMsg carries a finished daemon call back to the Update loop, where
// then runs (it may touch the model).
type callMsg struct {
	then func(m *Model) tea.Cmd
}

func init() {
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(callMsg); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd { return msg.(callMsg).then(m) }
	})
}

// call runs a daemon method off the Update loop, decodes the result into a
// fresh T and hands it to done on the Update loop.
func call[T any](m *Model, method string, params any, done func(m *Model, v T, err error) tea.Cmd) tea.Cmd {
	link, ctx := m.o.Link, m.ctx
	return func() tea.Msg {
		var v T
		err := link.Call(ctx, method, params, &v)
		return callMsg{then: func(m *Model) tea.Cmd { return done(m, v, err) }}
	}
}

// later runs fn on the Update loop (for results computed off-loop).
func later(fn func(m *Model) tea.Cmd) tea.Msg { return callMsg{then: fn} }

// modelOf returns the model behind a command Host (nil for test hosts).
func modelOf(h commands.Host) *Model {
	if hh, ok := h.(host); ok {
		return hh.m
	}
	return nil
}

// toast shows a footer message from the Update loop.
func (m *Model) toast(text string, d time.Duration) { m.toasts.Show(text, m.now, d) }

// failed reports a daemon error verbatim ("<what> failed: <daemon text>").
func (m *Model) failed(what string, err error) tea.Cmd {
	m.toasts.Show(what+" failed: "+err.Error(), m.now, 6*time.Second)
	return nil
}

// sid is the attached session id.
func (m *Model) sid() string { return m.s.ID() }

// EventHook reacts to a live (non-replayed) daemon event after the mirror
// applied it, e.g. to fetch what the event does not carry.
type EventHook func(m *Model, ev state.Event) tea.Cmd

var eventHookList []EventHook

// RegisterEventHook adds an event hook (call from init).
func RegisterEventHook(h EventHook) { eventHookList = append(eventHookList, h) }

func (m *Model) eventHooks(ev state.Event) []tea.Cmd {
	var out []tea.Cmd
	for _, h := range eventHookList {
		if c := h(m, ev); c != nil {
			out = append(out, c)
		}
	}
	return out
}
