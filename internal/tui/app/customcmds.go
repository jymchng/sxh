package app

import (
	"encoding/json"
	"fmt"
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
	// efforts holds the effort of rendered skill prompts not yet
	// submitted (prompt → effort): the turn carries it (turn.submit
	// effort).
	efforts map[string]string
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
	shellExp   bool   // the template has !`cmd`
	ranShell   bool   // the render was asked to run them (run_shell)
	shellRan   int    // commands the daemon ran
	effort     string // the skill's effort
	fork       bool   // context: fork skill: run it with skills.run
	// stacked names the skills applied with this one ("/a /b text",
	// EXT-06); warnings are the daemon's notices about the stack.
	stacked  []string
	warnings []string
	err      error
}

// skillRunMsg is the result of skills.run (a forked skill).
type skillRunMsg struct {
	name, args string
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
	RegisterSubmitOptionsHook(func(m *Model, text string, o *daemonlink.SubmitOptions) {
		st := feature[customCmds](m, "custom")
		e, ok := st.efforts[text]
		if !ok {
			return
		}
		delete(st.efforts, text)
		if o.Effort == "" && m.gate(string(daemonlink.GateTurnEffort)) {
			o.Effort = e
		}
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case customCmdsMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd { m.customCmdsLoaded(msg.(customCmdsMsg)); return nil }
		case renderedMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.rendered(msg.(renderedMsg)) }
		case skillRunMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd { m.skillRan(msg.(skillRunMsg)); return nil }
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

// Features of sxh-daemon behind the skill frontmatter (EXT-04).
const (
	gateSkillShell = "skill_shell" // commands.render run_shell
	gateSkillFork  = "skill_fork"  // skills.run
	// gateSkillStacking: commands.render {stack: true} (EXT-06).
	gateSkillStacking = "skill_stacking"
)

// renderCustom expands a custom command (commands.render) and sends it.
// With skill_shell the daemon runs the template's !`cmd` expansions as
// shell tool calls of the session: a command that needs an approval
// shows the usual permission dialog while the render waits.
func (m *Model) renderCustom(name, args string) tea.Cmd {
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	runShell := m.gate(gateSkillShell)
	stack := m.gate(gateSkillStacking)
	return func() tea.Msg {
		var res struct {
			Prompt         string            `json:"prompt"`
			ShellExpansion bool              `json:"shell_expansion"`
			ShellRan       []json.RawMessage `json:"shell_ran"`
			Effort         string            `json:"effort"`
			Fork           bool              `json:"fork"`
			Stacked        []struct {
				Name string `json:"name"`
			} `json:"stacked"`
			Warnings []string `json:"warnings"`
		}
		params := map[string]any{"session_id": sid, "name": name, "arguments": args}
		if runShell {
			params["run_shell"] = true
		}
		if stack {
			params["stack"] = true
		}
		err := link.Call(ctx, "commands.render", params, &res)
		var stacked []string
		for _, s := range res.Stacked {
			stacked = append(stacked, s.Name)
		}
		return renderedMsg{name: name, args: args, prompt: res.Prompt, shellExp: res.ShellExpansion,
			ranShell: runShell, shellRan: len(res.ShellRan), effort: res.Effort, fork: res.Fork,
			stacked: stacked, warnings: res.Warnings, err: err}
	}
}

// runSkill starts a "context: fork" skill in a subagent (skills.run).
func (m *Model) runSkill(name, args string) tea.Cmd {
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return func() tea.Msg {
		var raw json.RawMessage
		err := link.Call(ctx, "skills.run", map[string]any{"session_id": sid, "name": name, "arguments": args}, &raw)
		return skillRunMsg{name: name, args: args, err: err}
	}
}

func (m *Model) skillRan(r skillRunMsg) {
	if r.err != nil {
		m.customFailed(r.name, r.args, r.err)
		return
	}
	m.toasts.Show("/"+r.name+" is running in a subagent; its result will arrive here", m.now, 5*time.Second)
}

// customFailed reports a failed command and puts its line back.
func (m *Model) customFailed(name, args string, err error) {
	m.toasts.Show("/"+name+" failed: "+err.Error(), m.now, 6*time.Second)
	if m.comp.Empty() {
		v := "/" + name
		if args != "" {
			v += " " + args
		}
		m.comp.SetValue(v)
	}
}

func (m *Model) rendered(r renderedMsg) tea.Cmd {
	if r.err != nil {
		m.customFailed(r.name, r.args, r.err)
		return nil
	}
	if r.fork && m.gate(gateSkillFork) {
		return m.runSkill(r.name, r.args)
	}
	if strings.TrimSpace(r.prompt) == "" {
		m.toasts.Show("/"+r.name+" rendered an empty prompt", m.now, 4*time.Second)
		return nil
	}
	for _, w := range r.warnings {
		// Claude Code's stacking notices ("Stacked skill /x failed to
		// load: …", "Reached the limit of 5 commands in one message ·
		// the rest was passed as arguments").
		m.toasts.Show(w, m.now, 6*time.Second)
	}
	switch {
	case r.shellExp && !r.ranShell:
		m.toasts.Show("/"+r.name+": !`command` lines are sent as text (this sxh-daemon does not run them)", m.now, 6*time.Second)
	case r.shellRan == 1:
		m.toasts.Show("/"+r.name+" ran 1 shell command", m.now, 4*time.Second)
	case r.shellRan > 1:
		m.toasts.Show(fmt.Sprintf("/%s ran %d shell commands", r.name, r.shellRan), m.now, 4*time.Second)
	}
	if r.effort != "" {
		st := feature[customCmds](m, "custom")
		if st.efforts == nil {
			st.efforts = map[string]string{}
		}
		st.efforts[r.prompt] = r.effort
	}
	return m.sendCommandPrompt(r.prompt)
}
