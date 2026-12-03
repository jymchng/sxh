package app

import (
	"encoding/json"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// Custom commands and skills in the "/" menu (CMD custom commands,
// gated on commands). commands.list gives the project, user and plugin
// commands, skills and MCP prompts; they join the slash menu after the
// built-ins (a built-in name wins). Submitting one calls commands.render
// with the arguments and sends the rendered prompt as a turn.

type customCmds struct {
	sid     string // session the list was fetched for
	loading bool
	items   []composer.MenuItem
	kinds   map[string]string // lowercased name → kind
}

type customCmdsMsg struct {
	sid   string
	items []customCmd
	err   error
}

type customCmd struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	ArgumentHint string `json:"argument_hint"`
	Source       string `json:"source"`
	Kind         string `json:"kind"`
	Scope        string `json:"scope"`
}

type renderedMsg struct {
	name, args string
	prompt     string
	shellExp   bool // the template has !`cmd`, which the daemon leaves as text
	err        error
}

func init() {
	RegisterSetupHook(func(m *Model) tea.Cmd {
		m.comp.AddMenuSource(func() []composer.MenuItem { return feature[customCmds](m, "custom").items })
		return m.fetchCustomCmds()
	})
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		if st := feature[customCmds](m, "custom"); st.sid != m.s.ID() && !st.loading {
			return m.fetchCustomCmds() // session swapped (/clear)
		}
		return nil
	})
	RegisterSubmitHook(func(m *Model, sub composer.Submission) (tea.Cmd, bool) {
		if sub.Command == "" || sub.Shell {
			return nil, false
		}
		if _, ok := commands.Lookup(sub.Command); ok {
			return nil, false
		}
		st := feature[customCmds](m, "custom")
		if _, ok := st.kinds[sub.Command]; !ok {
			return nil, false
		}
		return m.renderCustom(sub.Command, sub.Args), true
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case customCmdsMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd { m.customCmdsLoaded(msg.(customCmdsMsg)); return nil }
		case renderedMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.rendered(msg.(renderedMsg)) }
		}
		return nil
	})
}

func (m *Model) fetchCustomCmds() tea.Cmd {
	st := feature[customCmds](m, "custom")
	st.sid = m.s.ID()
	st.items, st.kinds = nil, nil
	if !m.gate(string(daemonlink.GateCommands)) || st.sid == "" {
		return nil
	}
	st.loading = true
	link, ctx, sid := m.o.Link, m.ctx, st.sid
	return func() tea.Msg {
		var raw json.RawMessage
		err := link.Call(ctx, "commands.list", map[string]any{"session_id": sid}, &raw)
		return customCmdsMsg{sid: sid, items: decodeCustomCmds(raw), err: err}
	}
}

// decodeCustomCmds accepts a bare array or {commands: [...]}.
func decodeCustomCmds(raw json.RawMessage) []customCmd {
	var list []customCmd
	if json.Unmarshal(raw, &list) == nil {
		return list
	}
	var obj struct {
		Commands []customCmd `json:"commands"`
	}
	_ = json.Unmarshal(raw, &obj)
	return obj.Commands
}

func (m *Model) customCmdsLoaded(r customCmdsMsg) {
	st := feature[customCmds](m, "custom")
	if r.sid != st.sid {
		return
	}
	st.loading = false
	if r.err != nil {
		m.toasts.Show("custom commands unavailable: "+r.err.Error(), m.now, 5*time.Second)
		return
	}
	st.kinds = map[string]string{}
	for _, c := range r.items {
		name := strings.TrimPrefix(strings.TrimSpace(c.Name), "/")
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if _, dup := st.kinds[key]; dup {
			continue
		}
		st.kinds[key] = c.Kind
		src := c.Source
		switch {
		case c.Kind == "skill":
			src = "skill"
		case c.Kind == "mcp_prompt":
			src = "MCP"
		case src == "":
			src = c.Scope
		}
		st.items = append(st.items, composer.MenuItem{Name: name, ArgHint: c.ArgumentHint, Description: firstLine(c.Description), Source: src})
	}
}

// renderCustom expands a custom command (commands.render) and sends it.
func (m *Model) renderCustom(name, args string) tea.Cmd {
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return func() tea.Msg {
		var res struct {
			Prompt         string `json:"prompt"`
			ShellExpansion bool   `json:"shell_expansion"`
		}
		err := link.Call(ctx, "commands.render", map[string]any{"session_id": sid, "name": name, "arguments": args}, &res)
		return renderedMsg{name: name, args: args, prompt: res.Prompt, shellExp: res.ShellExpansion, err: err}
	}
}

func (m *Model) rendered(r renderedMsg) tea.Cmd {
	if r.err != nil {
		m.toasts.Show("/"+r.name+" failed: "+r.err.Error(), m.now, 6*time.Second)
		if m.comp.Empty() {
			v := "/" + r.name
			if r.args != "" {
				v += " " + r.args
			}
			m.comp.SetValue(v)
		}
		return nil
	}
	if strings.TrimSpace(r.prompt) == "" {
		m.toasts.Show("/"+r.name+" rendered an empty prompt", m.now, 4*time.Second)
		return nil
	}
	if r.shellExp {
		m.toasts.Show("/"+r.name+": !`command` lines are sent as text (sxh-daemon does not run them)", m.now, 6*time.Second)
	}
	return m.sendPrompt(r.prompt, false)
}
