package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Custom commands and skills in the "/" menu (CMD custom commands,
// gated on commands). commands.list gives the project, user and plugin
// commands, skills and MCP prompts; they join the slash menu after the
// built-ins (a built-in name wins). Submitting one calls commands.render
// with the arguments and starts a turn with the rendered prompt.
//
// As in Claude Code 2.1.337 (docs/cc-parity/skill-invocation.md) the
// transcript keeps the line the user typed, "❯ /my-skill args", not the
// prompt: with command_invocation the turn is submitted as a command
// turn (turn.submit {command}), the daemon keeps the line as the user
// message and the model gets the command tags followed by the prompt.
// An older daemon gets the prompt as the user message, as before.

type customCmds struct {
	sid     string // session the list was fetched for
	loading bool
	// seq numbers the commands.list requests: a reply to an older one
	// than the last is dropped. failures counts the failed fetches in a
	// row (the retry backoff; only the first shows a toast).
	seq      int
	failures int
	retryAt  time.Time
	items    []composer.MenuItem
	kinds    map[string]string // lowercased name → kind
	// hubKinds and hubDescs are each command's label and description in
	// the agents view's "/" menu (skill, command or workflow).
	hubKinds, hubDescs map[string]string
	// aliases maps a lowercased alias to its command's name (/review
	// is /code-review).
	aliases map[string]string
	// modelOnly holds the lowercased names of the skills only the model
	// may invoke (commands.list model_only).
	modelOnly map[string]string
	// disabled holds the names, in lower case, of the skills that
	// skillOverrides turns off, each with the skill's own name.
	disabled map[string]string
	// efforts holds the effort of rendered skill prompts not yet
	// submitted (prompt → effort): the turn carries it (turn.submit
	// effort).
	efforts map[string]string
	// invocations holds the rendered commands not yet submitted (the
	// line "/name args" → the command): the turn carries it (turn.submit
	// command).
	invocations map[string]*daemonlink.SubmitCommand
	// commandRunHooked: the session's mods hook command.run, so a
	// built-in command asks the daemon first (modcmds.go).
	commandRunHooked bool
}

type customCmdsMsg struct {
	sid       string
	seq       int
	hooked    bool // commands.list command_run_hooked
	items     []customCmd
	modelOnly []customCmd
	disabled  []customCmd
	err       error
}

type customCmd struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	ArgumentHint string `json:"argument_hint"`
	Source       string `json:"source"`
	Kind         string `json:"kind"`
	Scope        string `json:"scope"`
	Plugin       string `json:"plugin"`
	// Aliases and MenuDescription: a bundled skill's other names
	// (/checkup for /doctor, /review for /code-review) and its "/" menu
	// line.
	Aliases         []string `json:"aliases"`
	MenuDescription string   `json:"menu_description"`
	// Unlisted: runs when typed, shown in no menu (bare mode).
	Unlisted bool `json:"unlisted"`
}

type renderedMsg struct {
	seq        int // a render shown with its progress message (renderProgress)
	name, args string
	prompt     string
	mod        bool     // a hooks module's command: it ran in the daemon
	shellExp   bool     // the template has !`cmd`
	ranShell   bool     // the render was asked to run them (run_shell)
	shellRan   int      // commands the daemon ran
	effort     string   // the skill's effort
	fork       bool     // context: fork skill: run it with skills.run
	invocation bool     // rendered for a command turn (command_invocation)
	notice     string   // shown under the command line (commands.render notice)
	allowed    []string // the command's allowed tools, granted while its turn runs
	// A stack ("/a /b text", gateCommandStack): the commands after the
	// first, the trailing arguments all of them got, and the warnings.
	stacked   []daemonlink.StackedCommand
	stackArgs string
	warnings  []string
	err       error
}

// skillRunMsg is the result of skills.run (a forked skill).
type skillRunMsg struct {
	name, args string
	notice     string
	// agent is the subagent's name (code-review-2 when code-review is
	// taken); result the skill's output when it ran in the foreground.
	agent, result string
	// childID is the subagent's session (Claude Code's agentId).
	childID string
	err     error
}

func init() {
	RegisterSetupHook(func(m *Model) tea.Cmd {
		m.comp.AddMenuSource(func() []composer.MenuItem { return feature[customCmds](m, "custom").items })
		return m.fetchCustomCmds()
	})
	// /add-dir changed the folders the session's commands and skills
	// come from: the "/" menu lists theirs at once, as Claude Code does.
	// extensions.reloaded: the daemon saw skill or command files change
	// on disk (files_changed), a skill join the session
	// (skills_activated), or a reload, a plugin or a decision change:
	// the menu reads the list again, as Claude Code's skill watcher
	// reloads its commands live (OWN-063).
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		if (ev.Type != "workspace.roots_changed" && ev.Type != "extensions.reloaded") || ev.SessionID != m.s.ID() {
			return nil
		}
		return m.fetchCustomCmds()
	})
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		st := feature[customCmds](m, "custom")
		switch {
		case st.sid != m.s.ID() && !st.loading:
			return m.fetchCustomCmds() // session swapped (/clear)
		case st.failures > 0 && !st.loading && !m.now.Before(st.retryAt):
			return m.fetchCustomCmds() // the last fetch failed: again
		}
		return nil
	})
	RegisterSubmitHook(func(m *Model, sub composer.Submission) (tea.Cmd, bool) {
		if sub.Command == "" || sub.Shell {
			return nil, false
		}
		// A typed name that a custom command or skill shares with a
		// built-in command runs the skill (Claude Code lists the skill
		// folders before the built-in commands); the built-in's aliases
		// still reach it. The built-in's own row of the "/" menu, picked,
		// runs the built-in (D346-16, Claude Code 2.1.346).
		if sub.Builtin {
			if _, ok := commands.Lookup(sub.Command); ok {
				return nil, false
			}
		}
		st := feature[customCmds](m, "custom")
		if _, own := st.kinds[strings.ToLower(sub.Command)]; own {
			sub.Command = strings.ToLower(sub.Command)
		} else {
			if _, ok := commands.Lookup(sub.Command); ok {
				return nil, false
			}
			if name, ok := st.aliases[strings.ToLower(sub.Command)]; ok {
				sub.Command = name
			}
			if _, ok := st.kinds[sub.Command]; !ok {
				return nil, false
			}
		}
		// Typed while a turn runs it waits in the queue as its line and
		// is rendered when the turn has ended, as in Claude Code
		// (midturn.go): its shell expansions see the turn's results.
		if m.queueWhileBusy(localInput{text: commandLine(sub.Command, sub.Args), kind: inputCommand}) {
			return nil, true
		}
		return m.renderCustom(sub.Command, sub.Args), true
	})
	RegisterSubmitOptionsHook(func(m *Model, text string, o *daemonlink.SubmitOptions) {
		st := feature[customCmds](m, "custom")
		if c, ok := st.invocations[text]; ok {
			delete(st.invocations, text)
			o.Command = c
		}
		e, ok := st.efforts[text]
		if !ok {
			return
		}
		delete(st.efforts, text)
		if o.Effort == "" && m.gate(string(daemonlink.GateTurnEffort)) {
			o.Effort = e
		}
	})
	transcript.RegisterItemOverride(state.ItemUser, renderCommandLine)
	transcript.RegisterItemOverride(itemContext, hideCommandPrompt)
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case customCmdsMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				m.customCmdsLoaded(msg.(customCmdsMsg))
				return m.pushConfigRows() // mods: config.rows at session start
			}

		case renderedMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.rendered(msg.(renderedMsg)) }
		case skillRunMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.skillRan(msg.(skillRunMsg)) }
		}
		return nil
	})
}

// customCmdsRetry is the wait before the next fetch after n failures in
// a row: 1 s, 2 s, 4 s … up to 30 s.
func customCmdsRetry(n int) time.Duration {
	return min(time.Second<<min(max(n-1, 0), 5), 30*time.Second)
}

// fetchCustomCmds reads commands.list for the "/" menu. The list in the
// menu stays until the answer when the session is the same (a refresh);
// a session swap empties it.
func (m *Model) fetchCustomCmds() tea.Cmd {
	st := feature[customCmds](m, "custom")
	if st.sid != m.s.ID() {
		st.items, st.kinds, st.modelOnly, st.aliases, st.disabled = nil, nil, nil, nil, nil
		st.failures = 0
	}
	st.sid = m.s.ID()
	st.seq++
	if !m.gate(string(daemonlink.GateCommands)) || st.sid == "" {
		st.loading = false
		return nil
	}
	st.loading = true
	link, ctx, sid, seq := m.o.Link, m.ctx, st.sid, st.seq
	return func() tea.Msg {
		var raw json.RawMessage
		err := link.Call(ctx, "commands.list", map[string]any{"session_id": sid}, &raw)
		return customCmdsMsg{sid: sid, seq: seq, items: decodeCustomCmds(raw), modelOnly: decodeModelOnly(raw), disabled: decodeDisabled(raw), hooked: decodeRunHooked(raw), err: err}
	}
}

// takeCustomCmds gives the menu a commands.list answer read by another
// part of the TUI (/skills, /reload-skills): it replaces the list and
// any fetch still on its way.
func (m *Model) takeCustomCmds(sid string, raw json.RawMessage) {
	st := feature[customCmds](m, "custom")
	if sid == "" || sid != m.s.ID() || len(raw) == 0 {
		return
	}
	st.sid = sid
	st.seq++
	m.customCmdsLoaded(customCmdsMsg{sid: sid, seq: st.seq, items: decodeCustomCmds(raw), modelOnly: decodeModelOnly(raw), disabled: decodeDisabled(raw), hooked: decodeRunHooked(raw)})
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

// decodeDisabled reads commands.list disabled.
func decodeDisabled(raw json.RawMessage) []customCmd {
	var obj struct {
		Disabled []customCmd `json:"disabled"`
	}
	_ = json.Unmarshal(raw, &obj)
	return obj.Disabled
}

// decodeModelOnly reads commands.list model_only.
func decodeModelOnly(raw json.RawMessage) []customCmd {
	var obj struct {
		ModelOnly []customCmd `json:"model_only"`
	}
	_ = json.Unmarshal(raw, &obj)
	return obj.ModelOnly
}

// customCmdsLoaded takes a commands.list answer; after a failure the
// menu keeps what it had and the list is asked again later
// (customCmdsRetry).
func (m *Model) customCmdsLoaded(r customCmdsMsg) {
	st := feature[customCmds](m, "custom")
	if r.sid != st.sid || r.seq != st.seq {
		return // an older request, or another session's
	}
	st.loading = false
	if r.err != nil {
		st.failures++
		if st.failures == 1 {
			m.toasts.Show("custom commands unavailable: "+r.err.Error(), m.now, 5*time.Second)
		}
		// Asked again at the first message after the wait (a key, an
		// event, a frame): no timer of its own.
		st.retryAt = m.now.Add(customCmdsRetry(st.failures))
		return
	}
	st.failures = 0
	st.items = nil
	st.kinds, st.aliases, st.modelOnly = map[string]string{}, map[string]string{}, map[string]string{}
	st.hubKinds, st.hubDescs = map[string]string{}, map[string]string{}
	st.commandRunHooked = r.hooked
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
		st.hubKinds[key], st.hubDescs[key] = hubMenuKind(c), firstLine(nonEmpty(c.MenuDescription, c.Description))
		var aliases []string
		for _, a := range c.Aliases {
			if k := strings.ToLower(strings.TrimSpace(a)); k != "" && st.kinds[k] == "" && st.aliases[k] == "" {
				st.aliases[k] = key
				aliases = append(aliases, a)
			}
		}
		if c.Unlisted {
			continue // bare mode: the name runs, the menu does not show it
		}
		st.items = append(st.items, composer.MenuItem{
			Name: name, Aliases: aliases, ArgHint: c.ArgumentHint, Description: customLabel(c),
			Scope: c.Scope, Prompt: true,
		})
	}
	// The skills only the model may invoke are not listed (Claude Code
	// 2.1.341, live 2026-12-11: no /keybindings-help row under
	// "/keybindings"); typed, one answers that only the model may run it.
	for _, c := range r.modelOnly {
		name := strings.TrimPrefix(strings.TrimSpace(c.Name), "/")
		key := strings.ToLower(name)
		if name == "" || st.kinds[key] != "" || st.aliases[key] != "" || st.modelOnly[key] != "" {
			continue
		}
		st.modelOnly[key] = name
	}
	st.disabled = map[string]string{}
	for _, c := range r.disabled {
		for _, n := range append([]string{c.Name}, c.Aliases...) {
			if key := strings.ToLower(n); key != "" && st.kinds[key] == "" && st.aliases[key] == "" && st.disabled[key] == "" {
				st.disabled[key] = c.Name
			}
		}
	}
}

// workflowMenuPrefix starts a named workflow's "/" menu description;
// /help lists the description without it.
const workflowMenuPrefix = "[dynamic workflow] "

// customLabel is the menu description of a custom command or skill as
// Claude Code 2.1.337 writes it: "desc (user)", "desc (project)",
// "desc (project, gitignored)", "desc (managed)", "(plugin) desc" for a
// plugin's, the description alone for MCP prompts and bundled skills.
// hubMenuKind is a command's label in the agents view's "/" menu
// (Claude Code 2.1.341: `skill · …`, `workflow · …`, `command · …`).
func hubMenuKind(c customCmd) string {
	switch {
	case c.Source == "workflow" && c.Kind != "mcp_prompt":
		return "workflow"
	case c.Kind == "skill":
		return "skill"
	}
	return "command"
}

func customLabel(c customCmd) string {
	d := firstLine(c.Description)
	if c.MenuDescription != "" {
		d = c.MenuDescription // a bundled skill's shorter menu line
	}
	if c.Source == "workflow" && c.Kind != "mcp_prompt" {
		// A named workflow's row (Claude Code 2.1.341, live 2026-12-11:
		// "/deep-research  [dynamic workflow] Deep research harness — …").
		d = workflowMenuPrefix + d
	}
	with := func(l string) string {
		if d == "" {
			return "(" + l + ")"
		}
		return d + " (" + l + ")"
	}
	switch {
	case c.Kind == "mcp_prompt" || c.Scope == "mcp" || c.Scope == "bundled":
		return d
	case c.Plugin != "":
		if d == "" {
			return "(" + c.Plugin + ")"
		}
		return "(" + c.Plugin + ") " + d
	case c.Scope == "plugin":
		return with("plugin")
	case c.Scope == "local":
		return with("project, gitignored")
	case c.Scope == "managed" || c.Scope == "policy":
		return with("managed")
	case c.Scope == "user" || c.Scope == "project":
		return with(c.Scope)
	}
	return d
}

// Features of sxh-daemon behind the skill frontmatter (EXT-04).
const (
	gateSkillShell = "skill_shell" // commands.render run_shell
	gateSkillFork  = "skill_fork"  // skills.run
	// gateCommandInvocation: turn.submit {command} and commands.render
	// {invocation}.
	gateCommandInvocation = "command_invocation"
	// gateCommandStack: commands.render {stack} and turn.submit
	// {command: {stacked}} (several skills in one message).
	gateCommandStack = "command_stack"
)

// isCustom reports whether name is a custom command, a skill or an MCP
// prompt of the session (not a built-in command).
func (m *Model) isCustom(name string) bool {
	st := feature[customCmds](m, "custom")
	if _, own := st.kinds[strings.ToLower(name)]; own {
		return true // it replaces a built-in command of its name
	}
	if _, builtin := commands.Lookup(name); builtin {
		return false
	}
	_, ok := st.kinds[name]
	if !ok {
		_, ok = st.aliases[strings.ToLower(name)]
	}
	return ok
}

// renderCustom expands a custom command (commands.render) and sends it.
// With skill_shell the daemon runs the template's !`cmd` expansions as
// shell tool calls of the session: a command that needs an approval
// shows the usual permission dialog while the render waits.
// renderProgress is Claude Code's progressMessage of the prompt commands
// whose prompt takes a while to make: the command line shows with it
// until the prompt is ready (Esc stops waiting).
var renderProgress = map[string]string{
	"security-review": "analyzing code changes for security risks",
}

func (m *Model) renderCustom(name, args string) tea.Cmd {
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	var seq int
	if msg := renderProgress[name]; msg != "" {
		p := builtinPending(m)
		if p.cancel != nil {
			p.cancel()
		}
		c, cancel := context.WithCancel(ctx)
		ctx, seq = c, p.seq+1
		*p = builtinPendingState{name: name, args: args, cancel: cancel, seq: seq}
		builtinProgress[name] = msg
	}
	runShell, invocation := m.gate(gateSkillShell), m.gate(gateCommandInvocation)
	// Several skills in one message: "/a /b text" (Claude Code expands
	// the first command and up to five more).
	stack := invocation && m.gate(gateCommandStack) && strings.HasPrefix(strings.TrimSpace(args), "/")
	return func() tea.Msg {
		var res struct {
			Name           string            `json:"name"`
			Prompt         string            `json:"prompt"`
			ShellExpansion bool              `json:"shell_expansion"`
			ShellRan       []json.RawMessage `json:"shell_ran"`
			Effort         string            `json:"effort"`
			Fork           bool              `json:"fork"`
			Notice         string            `json:"notice"`
			Mod            bool              `json:"mod"`
			AllowedTools   []string          `json:"allowed_tools"`
			Arguments      string            `json:"arguments"`
			StackWarnings  []string          `json:"stack_warnings"`
			Stacked        []struct {
				Name         string   `json:"name"`
				Prompt       string   `json:"prompt"`
				Effort       string   `json:"effort"`
				AllowedTools []string `json:"allowed_tools"`
			} `json:"stacked"`
		}
		params := map[string]any{"session_id": sid, "name": name, "arguments": args}
		if stack {
			params["stack"] = true
		}
		if runShell {
			params["run_shell"] = true
		}
		if invocation {
			params["invocation"] = true
		}
		err := link.Call(ctx, "commands.render", params, &res)
		// The command's own name: a skill typed by its display name, or
		// in another case, is recorded under its name (Claude Code
		// 2.1.358, live: /other-name runs as /named, /UPPER stays /UPPER).
		name := name
		if err == nil && res.Name != "" {
			name = res.Name
		}
		r := renderedMsg{seq: seq, name: name, args: args, prompt: res.Prompt, shellExp: res.ShellExpansion,
			ranShell: runShell, shellRan: len(res.ShellRan), effort: res.Effort, fork: res.Fork,
			invocation: invocation, notice: res.Notice, allowed: res.AllowedTools, mod: res.Mod, err: err}
		for _, sc := range res.Stacked {
			if strings.TrimSpace(sc.Prompt) == "" {
				continue
			}
			r.stacked = append(r.stacked, daemonlink.StackedCommand{Name: sc.Name, Prompt: sc.Prompt})
			r.allowed = append(r.allowed, sc.AllowedTools...)
			if sc.Effort != "" {
				r.effort = sc.Effort // the last command's effort wins, as in Claude Code
			}
		}
		if len(res.Stacked) > 0 || len(res.StackWarnings) > 0 {
			r.stackArgs, r.warnings = res.Arguments, res.StackWarnings
		}
		return r
	}
}

// runSkill starts a "context: fork" skill in a subagent (skills.run).
func (m *Model) runSkill(name, args, notice string) tea.Cmd {
	link, ctx, sid, print := m.o.Link, m.ctx, m.s.ID(), m.o.PrintMode && !m.o.Linear
	return func() tea.Msg {
		var res struct {
			Name    string `json:"name"`
			Result  string `json:"result"`
			ChildID string `json:"child_session_id"`
		}
		params := map[string]any{"session_id": sid, "name": name, "arguments": args}
		if print {
			// Print mode waits for the skill and prints its result.
			params["foreground"] = true
		}
		err := link.Call(ctx, "skills.run", params, &res)
		agent := res.Name
		if agent == "" {
			agent = name
		}
		return skillRunMsg{name: name, args: args, notice: notice, agent: agent, result: res.Result, childID: res.ChildID, err: err}
	}
}

func (m *Model) skillRan(r skillRunMsg) tea.Cmd {
	if r.err != nil {
		m.customFailed(r.name, r.args, r.err)
		return nil
	}
	toast := func(m *Model) tea.Cmd {
		m.toasts.Show("/"+r.name+" is running in a subagent; its result will arrive here", m.now, 5*time.Second)
		return nil
	}
	if !m.gate(gateCommandInvocation) {
		return toast(m) // an older daemon does not name the subagent after the skill
	}
	// Claude Code keeps the command and this line in the conversation:
	//   ❯ /research tea
	//     ⎿  Running in the background as @research
	// or, when background tasks are disabled, the skill's result.
	out := "Running in the background as @" + r.agent
	if r.result != "" {
		out = r.result
		return m.recordWithNotice(r.name, r.args, out, r.notice, toast)
	}
	// The model also reads Claude Code's launch record of the fork:
	// <forked-skill-launch>{"agentId","skillName","description"}</forked-skill-launch>.
	return m.recordFull(r.name, r.args, out, r.notice, recUser, []string{forkedSkillLaunch(r.childID, r.name, r.name, r.args)}, toast)
}

// forkedSkillLaunch is Claude Code's record of a skill started in a
// background subagent; description is the line the user typed.
func forkedSkillLaunch(agentID, skill, name, args string) string {
	line := "/" + name
	if a := strings.TrimSpace(args); a != "" {
		line += " " + a
	}
	b, _ := json.Marshal(struct {
		AgentID     string `json:"agentId"`
		SkillName   string `json:"skillName"`
		Description string `json:"description"`
	}{agentID, skill, line})
	return "<forked-skill-launch>" + string(b) + "</forked-skill-launch>"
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
	if r.seq != 0 {
		p := builtinPending(m)
		if p.seq != r.seq || p.cancel == nil {
			return nil // Esc stopped waiting for it
		}
		p.cancel()
		*p = builtinPendingState{seq: r.seq}
	}
	if r.err != nil {
		m.customFailed(r.name, r.args, r.err)
		return nil
	}
	if r.mod {
		return nil // a mod's command ran in the daemon, its row recorded there
	}
	if r.fork && m.gate(gateSkillFork) {
		return m.runSkill(r.name, r.args, r.notice)
	}
	if strings.TrimSpace(r.prompt) == "" {
		m.toasts.Show("/"+r.name+" rendered an empty prompt", m.now, 4*time.Second)
		return nil
	}
	switch {
	case r.shellExp && !r.ranShell:
		m.toasts.Show("/"+r.name+": !`command` lines are sent as text (this sxh-daemon does not run them)", m.now, 6*time.Second)
	case r.shellRan == 1:
		m.toasts.Show("/"+r.name+" ran 1 shell command", m.now, 4*time.Second)
	case r.shellRan > 1:
		m.toasts.Show(fmt.Sprintf("/%s ran %d shell commands", r.name, r.shellRan), m.now, 4*time.Second)
	}
	if r.invocation {
		// The notice (Claude Code's onUserTypedArgs: /doctor's "/status
		// checks your setup if the model can't be reached", /code-review
		// reusing the level typed last) shows under the command line.
		if len(r.stacked) > 0 || len(r.warnings) > 0 {
			return m.sendStackedTurn(r)
		}
		return m.sendCommandTurnWith(r.name, r.args, r.prompt, r.effort, r.notice, r.allowed)
	}
	// An older daemon: the prompt itself is the turn's input.
	if r.effort != "" {
		st := feature[customCmds](m, "custom")
		if st.efforts == nil {
			st.efforts = map[string]string{}
		}
		st.efforts[r.prompt] = r.effort
	}
	return m.sendCommandPrompt(r.prompt)
}

// sendCommandTurn submits the prompt a command expanded to as a command
// turn (turn.submit {command}): the conversation keeps the line the user
// typed, "/name args", and the model gets the command followed by the
// prompt. A daemon without command_invocation gets the prompt as the
// turn's input.
func (m *Model) sendCommandTurn(name, args, prompt, effort, notice string) tea.Cmd {
	return m.sendCommandTurnWith(name, args, prompt, effort, notice, nil)
}

// gateCommandAllowedTools: turn.submit {command: {allowed_tools}}.
const gateCommandAllowedTools = "command_allowed_tools"

// sendCommandTurnWith is sendCommandTurn with the command's allowedTools
// rules (Claude Code's command permissions), sent when the daemon takes
// them.
func (m *Model) sendCommandTurnWith(name, args, prompt, effort, notice string, allowed []string) tea.Cmd {
	if !m.gate(gateCommandInvocation) {
		return m.sendCommandPrompt(prompt)
	}
	st, line := feature[customCmds](m, "custom"), commandLine(name, args)
	if st.invocations == nil {
		st.invocations = map[string]*daemonlink.SubmitCommand{}
	}
	st.invocations[line] = &daemonlink.SubmitCommand{Name: name, Args: strings.TrimSpace(args), Prompt: prompt, Notice: notice}
	if len(allowed) > 0 && m.gate(gateCommandAllowedTools) {
		st.invocations[line].AllowedTools = allowed
	}
	if effort != "" {
		if st.efforts == nil {
			st.efforts = map[string]string{}
		}
		st.efforts[line] = effort
	}
	return m.sendCommandPrompt(line)
}

// sendStackedTurn submits "/a /b text" as one command turn: the
// conversation keeps the line as typed, the model gets every command's
// tags and prompt, each with the trailing text as its arguments. The
// warnings (a stacked skill that failed to load, more than five) show
// under the line.
func (m *Model) sendStackedTurn(r renderedMsg) tea.Cmd {
	st, line := feature[customCmds](m, "custom"), commandLine(r.name, r.args)
	if st.invocations == nil {
		st.invocations = map[string]*daemonlink.SubmitCommand{}
	}
	notice := strings.Join(append(slices.DeleteFunc([]string{r.notice}, func(s string) bool { return s == "" }), r.warnings...), "\n")
	c := &daemonlink.SubmitCommand{Name: r.name, Args: strings.TrimSpace(r.stackArgs), Prompt: r.prompt, Notice: notice, Stacked: r.stacked}
	if len(r.allowed) > 0 && m.gate(gateCommandAllowedTools) {
		c.AllowedTools = r.allowed
	}
	st.invocations[line] = c
	if r.effort != "" {
		if st.efforts == nil {
			st.efforts = map[string]string{}
		}
		st.efforts[line] = r.effort
	}
	return m.sendCommandPrompt(line)
}

// itemContext is the daemon's extra-context item ({text, source}).
const itemContext = "context"

// renderCommandLine draws the user message of a command turn (content
// {text: "/name args", slash_command: {name, args}}) as Claude Code draws the
// command the user ran: the line as typed on the prompt band, without
// inline-code colouring.
func renderCommandLine(it *state.Item, c transcript.RenderCtx) ([]string, bool) {
	var v struct {
		Command *struct {
			Name string `json:"name"`
			Args string `json:"args"`
		} `json:"slash_command"`
		Notice string `json:"notice"`
	}
	if json.Unmarshal(it.Content, &v) != nil || v.Command == nil || v.Command.Name == "" {
		return nil, false
	}
	text := it.Text()
	if strings.TrimSpace(text) == "" {
		text = commandLine(v.Command.Name, v.Command.Args)
	}
	out := transcript.UserPrompt(text, c.W, c.O, transcript.UserPromptStyle{Glyph: true, Plain: true})
	if v.Notice != "" {
		out = append(out, transcript.NoticeRow(v.Notice, c)...)
	}
	return out, true
}

// hideCommandPrompt keeps the prompt of a command turn (a context item
// of source "command") out of the transcript, in the detailed view too:
// Claude Code never shows the expanded prompt of a command or skill.
func hideCommandPrompt(it *state.Item, c transcript.RenderCtx) ([]string, bool) {
	var v struct {
		Source string `json:"source"`
		Text   string `json:"text"`
	}
	if json.Unmarshal(it.Content, &v) == nil && v.Source == "command_stacked" {
		return nil, true // the command tags of a stacked command
	}
	if json.Unmarshal(it.Content, &v) != nil || v.Source != "command" {
		return nil, false
	}
	// A built-in command that queries the model with its output (Claude
	// Code's onDone(text, {shouldQuery: true}), e.g. /plan <description>)
	// sends that output as its prompt: it is shown under the command line
	// as Claude Code shows it.
	if out, ok := strings.CutPrefix(v.Text, "<local-command-stdout>"); ok {
		if out, ok = strings.CutSuffix(out, "</local-command-stdout>"); ok && !strings.Contains(out, "<") {
			avail := max(c.W-transcript.ResultIndent, 1)
			var rows []string
			for _, ln := range strings.Split(term.Sanitize(out, term.ToolOutput), "\n") {
				rows = append(rows, term.Wrap(ln, avail)...)
			}
			return transcript.ResultRows(c, rows), true
		}
	}
	return nil, true
}
