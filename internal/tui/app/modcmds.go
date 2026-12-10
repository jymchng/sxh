package app

import (
	"encoding/json"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
)

// A session's hooks modules may hook command.run, which fires for every
// slash command the person types, built-ins included (docs/mods,
// area 2). A built-in runs here, in the terminal, so when the session's
// mods hook command.run (commands.list command_run_hooked) it asks the
// daemon first (commands.render {builtin}): the hooks may let it run,
// with the arguments as they passed them on, or answer in its place,
// in which case the daemon has recorded the answer's row already.

type modsCommandRunMsg struct {
	name, args string
	run        bool
	err        error
}

func init() {
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(modsCommandRunMsg); ok {
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.modsCommandRan(msg.(modsCommandRunMsg)) }
		}
		return nil
	})
}

// decodeRunHooked reads commands.list command_run_hooked.
func decodeRunHooked(raw json.RawMessage) bool {
	var obj struct {
		Hooked bool `json:"command_run_hooked"`
	}
	_ = json.Unmarshal(raw, &obj)
	return obj.Hooked
}

// modsCommandRun asks the daemon whether the session's mods let a
// built-in run; asked is false when no mod hooks command.run.
func (m *Model) modsCommandRun(name, args string) (tea.Cmd, bool) {
	if !feature[customCmds](m, "custom").commandRunHooked || m.o.Link == nil {
		return nil, false
	}
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return func() tea.Msg {
		var res struct {
			Builtin   bool   `json:"builtin"`
			Arguments string `json:"arguments"`
		}
		err := link.Call(ctx, "commands.render", map[string]any{"session_id": sid, "name": name, "arguments": args, "builtin": true}, &res)
		if err == nil && res.Builtin {
			args = res.Arguments
		}
		return modsCommandRunMsg{name: name, args: args, run: err == nil && res.Builtin, err: err}
	}, true
}

func (m *Model) modsCommandRan(r modsCommandRunMsg) tea.Cmd {
	if r.err != nil {
		m.toasts.Show("/"+r.name+": "+r.err.Error(), m.now, 5*time.Second)
		return nil
	}
	if !r.run {
		return nil // a hook answered: its row is in the conversation
	}
	c, ok := commands.Lookup(r.name)
	if !ok || c.Run == nil {
		return nil
	}
	m.setInvoked(r.name)
	return c.Run(host{m}, r.args)
}
