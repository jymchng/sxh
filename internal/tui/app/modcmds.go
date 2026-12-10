package app

import (
	"encoding/json"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/state"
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
	RegisterEventHook(modsClientCall)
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

// modsClientCall answers the daemon's mods.client_call for area 2's
// kinds: "command.run", a plugin's $.command.run of a built-in, which
// runs here as if typed; "config.set", a plugin's $.config.set of a row
// this client writes, set as if the person changed it in /config.
// Other kinds are the mod surface's.
func modsClientCall(m *Model, ev state.Event) tea.Cmd {
	if ev.Type != "mods.client_call" || m.o.Link == nil {
		return nil
	}
	var c struct {
		SessionID string          `json:"session_id"`
		CallID    string          `json:"call_id"`
		Kind      string          `json:"kind"`
		Args      json.RawMessage `json:"args"`
	}
	if ev.Decode(&c) != nil || c.CallID == "" {
		return nil
	}
	sid := c.SessionID
	if sid == "" {
		sid = ev.SessionID
	}
	if sid != "" && sid != m.sid() {
		return nil
	}
	reply := func(value any, errText string) tea.Cmd {
		link, ctx := m.o.Link, m.ctx
		p := map[string]any{"session_id": sid, "call_id": c.CallID}
		if errText != "" {
			p["error"] = errText
		} else {
			p["value"] = value
		}
		return func() tea.Msg { _ = link.Call(ctx, "mods.reply", p, nil); return nil }
	}
	switch c.Kind {
	case "command.run":
		var a struct {
			Command string `json:"command"`
			Args    string `json:"args"`
		}
		_ = json.Unmarshal(c.Args, &a)
		cmd, ok := commands.Lookup(a.Command)
		if !ok || cmd.Run == nil {
			return reply(nil, "no command is named /"+a.Command+" in this session")
		}
		if why := commands.Availability(cmd, m.gate); why != "" {
			return reply(nil, "/"+cmd.Name+" · "+why)
		}
		m.setInvoked(a.Command)
		return tea.Batch(cmd.Run(host{m}, a.Args), reply(map[string]any{}, ""))
	case "config.set":
		var a struct {
			Key   string          `json:"key"`
			Value json.RawMessage `json:"value"`
		}
		_ = json.Unmarshal(c.Args, &a)
		r, ok := findRow(a.Key)
		if !ok {
			return reply(nil, "no /config row has the key "+a.Key)
		}
		set := m.setting(r)
		if set.Locked != "" {
			return reply(map[string]any{"deny": set.Locked}, "")
		}
		kind := wireKind(set.Kind)
		v, ok := valueText(kind, a.Value)
		if kind == "" || !ok {
			return reply(map[string]any{"deny": "the row does not take that value"}, "")
		}
		cmd := m.setRow(r, v)
		m.refreshSettings()
		return tea.Batch(cmd, reply(map[string]any{"value": json.RawMessage(a.Value)}, ""))
	}
	return nil
}
