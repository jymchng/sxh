package extmodule

import (
	"context"
	"errors"
	"fmt"
	"github.com/sxh-io/sxh/internal/bundledskills"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/extensions/store"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/plugins"
	"github.com/sxh-io/sxh/internal/plugins/market"
	"github.com/sxh-io/sxh/internal/plugins/plugincli"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// Area error codes (docs/protocol.md "Errors").
const (
	// CodeUntrustedWorkspace: the operation needs the project scope of
	// an untrusted workspace. Data: {path}.
	CodeUntrustedWorkspace = -32006
)

func invalid(format string, a ...any) error {
	return application.NewCodedError(-32602, "invalid params", fmt.Sprintf(format, a...))
}

func notFound(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{application.ErrNotFound}, a...)...)
}

func conflict(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{application.ErrConflict}, a...)...)
}

func untrusted(path string) error {
	return application.NewCodedError(CodeUntrustedWorkspace, "untrusted_workspace", map[string]any{"path": path})
}

// by names the requester for audit fields.
func by(ctx context.Context) string {
	if c, ok := application.CallerFrom(ctx); ok && c.ClientID != "" {
		return c.ClientID
	}
	return "unknown"
}

// mayDrive reports whether the caller holds at least a controller
// attachment on the session (list methods then start idle MCP servers
// in the background so prompts and resources fill in).
func (m *Module) mayDrive(ctx context.Context, sessionID string) bool {
	c, ok := application.CallerFrom(ctx)
	if !ok || c.ClientID == "" {
		return false
	}
	att, err := m.app.AttachmentFor(ctx, sessionID, c.ClientID)
	return err == nil && att.Role.Level() >= attachment.Controller.Level()
}

func stateOf(s *snapshot) dto.ExtState {
	return dto.ExtState{Workspace: s.workspace, Trusted: s.trusted, Off: s.off}
}

func problemsOf(list []extensions.Problem) []dto.ExtProblem {
	out := make([]dto.ExtProblem, 0, len(list))
	for _, p := range list {
		out = append(out, dto.ExtProblem{Path: p.Path, Message: p.Message})
	}
	return out
}

// pluginOf returns the plugin name of a "plugin:<name>" source ("" for
// other sources).
func pluginOf(source string) string {
	if name, ok := strings.CutPrefix(source, "plugin:"); ok {
		return name
	}
	return ""
}

// ---- commands and skills ----

// invocable is one entry of the command namespace.
type invocable struct {
	info    dto.CommandInfo
	command *extensions.Command
	skill   *extensions.Skill
	server  string
	prompt  mcp.Prompt
}

// invocables builds the one command namespace of a snapshot, in Claude
// Code 2.1.337's order: user-invocable skills first (a bundled one only
// when no skill or command has its name: withBundled), then custom
// commands (Claude Code's legacy commands, read after the skills), then
// MCP prompts of connected servers. A later entry with a name already taken is
// reported as shadowed, so every name means exactly one thing.
func (m *Module) invocables(snap *snapshot) ([]invocable, []extensions.Problem) {
	var out []invocable
	var problems []extensions.Problem
	seen := map[string]string{}
	add := func(e invocable, path string) {
		if prev, dup := seen[e.info.Name]; dup {
			problems = append(problems, extensions.Problem{Path: path, Message: fmt.Sprintf("%s %q is shadowed by %s", e.info.Kind, e.info.Name, prev)})
			return
		}
		seen[e.info.Name] = path
		out = append(out, e)
	}
	for i := range snap.skills {
		s := &snap.skills[i]
		if !s.UserInvocable {
			continue
		}
		if isBundled(*s) {
			add(bundledInvocable(s), "bundled:"+s.Name)
			continue
		}
		// MenuDescription is the "/" menu's shorter text (a bundled
		// skill's). A skill sxh ships under another scope (the
		// workflow-authoring skill, scope user for the model's listing)
		// is listed in the "/" menu as a bundled one, as Claude Code
		// 2.1.341 lists it: with the bundled skills, no "(user)" label.
		scope := string(s.Scope)
		if s.Source == extensions.SourceBundled {
			scope = string(extensions.ScopeBundled)
		}
		add(invocable{skill: s, info: dto.CommandInfo{
			Name: s.Name, Kind: string(extensions.KindSkill), Description: s.Description,
			ArgumentHint: s.ArgumentHint, Scope: scope, Source: s.Source, Path: s.Path,
			Plugin: pluginOf(s.Source), AllowedTools: s.AllowedTools, Model: s.Model, Aliases: s.Aliases,
			MenuDescription: s.MenuDescription, Undescribed: s.NoDescription,
		}}, s.Path)
	}
	for i := range snap.commands {
		c := &snap.commands[i]
		add(invocable{command: c, info: dto.CommandInfo{
			Name: c.Name, Kind: string(extensions.KindCommand), Description: c.Description,
			ArgumentHint: c.ArgumentHint, Scope: string(c.Scope), Source: c.Source, Path: c.Path,
			Plugin: pluginOf(c.Source), AllowedTools: c.AllowedTools, Model: c.Model,
		}}, c.Path)
	}
	for _, e := range snap.servers {
		if e.gate != "" {
			continue
		}
		st, ok := m.pool.State(snap.key, e.cfg.Name)
		if !ok || st.Status != mcp.StatusConnected {
			continue
		}
		if st.Name == "anthropic-skills" {
			// Claude Code hides the prompts of a server of this name:
			// they are that server's skills, not commands.
			continue
		}
		for _, p := range st.Prompts {
			name := MCPName(st.Name, p.Name)
			desc := p.Description
			if desc == "" {
				desc = p.Title
			}
			var hint []string
			args := make([]dto.PromptArgument, 0, len(p.Arguments))
			for _, a := range p.Arguments {
				args = append(args, dto.PromptArgument{Name: a.Name, Description: a.Description, Required: a.Required})
				if a.Required {
					hint = append(hint, "<"+a.Name+">")
				} else {
					hint = append(hint, "["+a.Name+"]")
				}
			}
			add(invocable{server: st.Name, prompt: p, info: dto.CommandInfo{
				Name: name, Kind: string(extensions.KindMCPPrompt), Description: desc,
				ArgumentHint: strings.Join(hint, " "), Scope: "mcp", Source: "mcp:" + st.Name,
				Server: st.Name, Arguments: args,
			}}, e.cfg.Source)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].info.Name < out[j].info.Name })
	return out, problems
}

// SessionCommands lists a session's commands for the mods'
// $.command.list, as commands.list does.
func (m *Module) SessionCommands(ctx context.Context, sessionID string) ([]extensions.CommandDescription, error) {
	res, err := m.CommandsList(ctx, sessionID, false)
	if err != nil {
		return nil, err
	}
	out := make([]extensions.CommandDescription, 0, len(res.Commands))
	for _, c := range res.Commands {
		out = append(out, extensions.CommandDescription{Name: c.Name, Description: c.Description, ArgumentHint: c.ArgumentHint, Hidden: c.Unlisted, Plugin: c.Plugin})
	}
	return out, nil
}

// invocableNow reports whether the user may run a command now: a skill
// with paths only once a file of the session matching them brought it
// in. Claude Code 2.1.337 keeps such a skill out of its commands until
// then ("N conditional skills stored (activated when matching files are
// touched)"); 2.1.346, live: not in the "/" menu nor /skills, and typed
// it answers "Unknown command: /<name>" (captures cc-2.1.346/skill-watch).
func (m *Module) invocableNow(sessionID string, e invocable) bool {
	return e.skill == nil || isBundled(*e.skill) || m.skillOffered(sessionID, *e.skill)
}

// CommandsList implements commands.list. noWait: a print run's list has
// the prompts of the servers connected by now.
func (m *Module) CommandsList(ctx context.Context, sessionID string, noWait bool) (dto.CommandsListResult, error) {
	snap, err := m.view(ctx, sessionID, false)
	if err != nil {
		return dto.CommandsListResult{}, err
	}
	res := dto.CommandsListResult{ExtState: stateOf(snap), Commands: []dto.CommandInfo{}}
	if m.managedRulesOnly(ctx, sessionID) {
		ignored := m.WithheldGrants(sessionID)
		if ignored == nil {
			ignored = []string{}
		}
		res.PermissionRules = &dto.PermissionRulesStatus{ManagedOnly: true, AllowedToolsIgnored: ignored}
	}
	if snap.off {
		res.Problems = []dto.ExtProblem{}
		return res, nil
	}
	if m.mayDrive(ctx, sessionID) {
		if headless, _, _ := m.headlessOf(ctx, sessionID); headless && !noWait {
			// A print run looks its "/name" up once, at its start: the
			// prompts of the servers are commands only once the servers
			// are connected, so the list waits for them as the turn
			// will (Claude Code 2.1.358, live, capture
			// cc-2.1.358/extensions-runtime, case mc4: `-p
			// '/mcp__srv__greet Bob'` runs the prompt in a new process).
			wctx, cancel := context.WithTimeout(ctx, min(m.pool.StartupTimeoutOf(snap.key)+time.Second, printListWait))
			m.connectForTurn(wctx, snap, true)
			cancel()
		} else {
			m.kick(snap)
		}
	}
	list, probs := m.invocables(snap)
	for _, e := range list {
		if !m.invocableNow(sessionID, e) {
			continue // a paths skill no file of the session brought in
		}
		if snap.reduced == application.ReducedBare && e.info.Plugin == "" && (e.info.Scope == "user" || e.info.Scope == "project") {
			e.info.Unlisted = true
		}
		res.Commands = append(res.Commands, e.info)
	}
	res.Commands = modsCommands(ctx, sessionID, res.Commands) // mods: registered commands, command.describe
	if f := extensions.ModsCommandRunHooked; f != nil {
		res.CommandRunHooked = f(ctx, sessionID)
	}
	res.Problems = problemsOf(append(append([]extensions.Problem(nil), snap.problems...), probs...))
	taken := map[string]bool{}
	for _, c := range res.Commands {
		taken[c.Name] = true
	}
	for _, s := range snap.skills {
		if !s.UserInvocable && s.Override != extensions.OverrideOff && !taken[s.Name] && m.skillOffered(sessionID, s) {
			res.ModelOnly = append(res.ModelOnly, dto.CommandInfo{Name: s.Name, Kind: string(extensions.KindSkill),
				Description: s.Description, Scope: string(s.Scope), Source: s.Source, Plugin: pluginOf(s.Source)})
			taken[s.Name] = true
		}
	}
	sort.Slice(res.ModelOnly, func(i, j int) bool { return res.ModelOnly[i].Name < res.ModelOnly[j].Name })
	// The skills skillOverrides turns off: a typed /name is answered,
	// not sent to the model (Claude Code 2.1.358, live, case sk4).
	for _, s := range snap.skills {
		if s.Override == extensions.OverrideOff && !taken[s.Name] {
			d := dto.CommandInfo{Name: s.Name, Kind: string(extensions.KindSkill), Scope: string(s.Scope), Source: s.Source}
			for _, a := range s.Aliases {
				if !taken[a] {
					d.Aliases = append(d.Aliases, a)
				}
			}
			res.Disabled = append(res.Disabled, d)
			taken[s.Name] = true
		}
	}
	for _, c := range snap.offCommands {
		if !taken[c.Name] {
			res.Disabled = append(res.Disabled, dto.CommandInfo{Name: c.Name, Kind: string(c.Kind), Scope: string(c.Scope), Source: c.Source})
			taken[c.Name] = true
		}
	}
	return res, nil
}

// RenderOptions are the options of commands.render.
type RenderOptions struct {
	// RunShell runs the template's shell expansions as Bash
	// calls of the session instead of leaving them as text.
	RunShell bool
	// Invocation renders the prompt of a command turn (turn.submit
	// {command}, feature command_invocation): a skill's prompt starts
	// with its base directory line, as in Claude Code, without the
	// "Skill: <name>" line (the turn's command tags name it).
	Invocation bool
	// Stack expands the commands stacked at the start of the arguments
	// ("/a /b text": stack.go).
	Stack bool
	// Builtin asks only whether the session's mods let a built-in
	// command the client runs itself go ahead (command.run): the result
	// is {builtin, arguments} to run it, or {mod, output} when a hook
	// answered in its place.
	Builtin bool
	// Inner: command.run already fired for this render.
	Inner bool
	// Piped: the arguments came in on piped input (print mode): a
	// shell expansion that reads them runs only when they are one plain
	// word (Claude Code 2.1.348, D348-62); CommandRender.PipedNotRun
	// counts the others.
	Piped bool
}

// CommandsRender implements commands.render.
func (m *Module) CommandsRender(ctx context.Context, sessionID, name, arguments string, o RenderOptions) (dto.CommandRender, error) {
	if f := extensions.ModsCommandRun; f != nil && !o.Inner { // mods: command.run
		name = strings.TrimPrefix(strings.TrimSpace(name), "/")
		var out dto.CommandRender
		var coreErr error
		o.Inner = true
		text, answered, err := f(ctx, sessionID, name, arguments, func(ctx context.Context, args string) error {
			if o.Builtin {
				out = dto.CommandRender{Name: name, Builtin: true, Arguments: args}
				return nil
			}
			out, coreErr = m.CommandsRender(ctx, sessionID, name, args, o)
			return coreErr
		})
		switch {
		case coreErr != nil:
			return dto.CommandRender{}, coreErr
		case err != nil:
			return dto.CommandRender{}, conflict("%v", err)
		case answered:
			return dto.CommandRender{Name: name, Kind: string(extensions.KindCommand), Mod: true, Output: text}, nil
		}
		return out, nil
	}
	if o.Builtin {
		return dto.CommandRender{Name: name, Builtin: true, Arguments: arguments}, nil
	}
	if o.Stack {
		return m.renderStack(ctx, sessionID, name, arguments, o)
	}
	return m.renderOne(ctx, sessionID, name, arguments, o)
}

// renderOne renders one command.
func (m *Module) renderOne(ctx context.Context, sessionID, name, arguments string, o RenderOptions) (dto.CommandRender, error) {
	runShell := o.RunShell
	name = strings.TrimPrefix(strings.TrimSpace(name), "/")
	if name == "" {
		return dto.CommandRender{}, invalid("name is required")
	}
	snap, err := m.view(ctx, sessionID, false)
	if err != nil {
		return dto.CommandRender{}, err
	}
	if snap.off {
		return dto.CommandRender{}, notFound("command %q (extensions are off for this session)", name)
	}
	list, _ := m.invocables(snap)
	list = slices.DeleteFunc(list, func(e invocable) bool { return !m.invocableNow(sessionID, e) })
	var e *invocable
	for i := range list {
		if list[i].info.Name == name {
			e = &list[i]
			break
		}
	}
	for i := range list {
		if e == nil && slices.Contains(list[i].info.Aliases, name) {
			e = &list[i]
		}
	}
	// The clients send a typed name in lower case (tui/commands.Parse):
	// a skill whose folder has capitals is found by it. Claude Code
	// 2.1.358 runs /UPPER and calls /upper unknown (live); sxh runs both.
	for i := range list {
		if e == nil && strings.EqualFold(list[i].info.Name, name) {
			e = &list[i]
		}
	}
	for i := range list {
		if e == nil && slices.ContainsFunc(list[i].info.Aliases, func(a string) bool { return strings.EqualFold(a, name) }) {
			e = &list[i]
		}
	}
	if e == nil && strings.HasPrefix(name, MCPToolPrefix) {
		// The server may not be connected yet: connect the session's
		// servers once and look again.
		m.connectAll(ctx, snap)
		list, _ = m.invocables(snap)
		for i := range list {
			if list[i].info.Name == name {
				e = &list[i]
				break
			}
		}
	}
	if e == nil {
		// A bundled skill's alias (/review is /code-review).
		if b, ok := runBuiltSkill(snap, name); ok {
			for i := range list {
				if list[i].skill != nil && isBundled(*list[i].skill) && list[i].info.Name == b.Name {
					e = &list[i]
				}
			}
		}
	}
	if e == nil {
		return dto.CommandRender{}, notFound("command %q", name)
	}
	if e.skill != nil && isBundled(*e.skill) {
		out := dto.CommandRender{Kind: e.info.Kind}
		if err := m.renderRunBuilt(ctx, sessionID, snap, *e.skill, arguments, o, &out); err != nil {
			return dto.CommandRender{}, err
		}
		return out, nil
	}
	m.noteCommandUsed(ctx, sessionID, snap, e, runShell)
	out := dto.CommandRender{Name: e.info.Name, Kind: e.info.Kind, AllowedTools: e.info.AllowedTools, Model: e.info.Model}
	switch {
	case e.command != nil && e.command.Prompt != nil:
		out.Prompt = e.command.Prompt(arguments)
	case e.command != nil:
		out.ShellExpansion = extensions.HasShellExpansion(e.command.Body)
		var run extensions.ShellFunc
		if runShell && out.ShellExpansion {
			run = m.shellRunner(ctx, sessionID, "", "", "command:"+e.info.Name, &out.ShellRan, e.command.AllowedTools...)
		}
		if snap.noShell && out.ShellExpansion {
			// disableSkillShellExecution: nothing runs and nothing is
			// left to run; each expansion is Claude Code's placeholder.
			run, out.ShellExpansion = extensions.NoShell, false
		}
		if e.command.Untrusted != "" {
			out.ShellExpansion = false // each expansion is UntrustedShellText
		}
		if out.Prompt, err = extensions.RenderWith(e.command.Body, arguments, extensions.RenderOptions{Run: run, Names: e.command.Arguments, Vars: m.renderVars(ctx, sessionID, snap, "", e.command.Source), Untrusted: e.command.Untrusted,
			Piped: o.Piped && runShell && !snap.noShell, PipedSkipped: &out.PipedNotRun}); err != nil {
			return dto.CommandRender{}, renderError(ctx, err)
		}
	case e.skill != nil && generated(*e.skill):
		rctx := ctx
		if b, ok := bundledskills.Lookup(e.skill.Name); ok && b.Shell {
			// /commit and /pr: their git context lines.
			out.ShellExpansion = !runShell && !snap.noShell
			if runShell {
				rctx = withBundledShell(ctx, m.shellRunner(ctx, sessionID, "", "", "command:"+e.info.Name, &out.ShellRan, e.skill.AllowedTools...))
			}
		}
		prompt, _ := m.renderBundled(rctx, sessionID, snap, *e.skill, arguments)
		if !o.Invocation {
			prompt = "Skill: " + e.skill.Name + "\n" + prompt
		}
		out.Prompt = prompt
		out.Notice = m.bundledNotice(ctx, sessionID, snap, e.skill.Name)
	case e.skill != nil:
		if e.skill.MCPServer != "" {
			if entry, ok := m.mcpSkillEntry(snap, e.skill.MCPServer, e.skill.MCPURI); ok {
				// Claude Code `Zgc`: a deny rule on the Skill tool or on
				// the skill's server also stops a line the user types.
				if why := m.mcpSkillTypedDenial(ctx, sessionID, e.skill.Name, e.skill.MCPServer, mcp.SkillVersion(e.skill.MCPServer, entry)); why != "" {
					return dto.CommandRender{}, conflict("%s", why)
				}
			}
			sk, err := m.resolveMCPSkill(ctx, snap, *e.skill)
			if err != nil {
				return dto.CommandRender{}, conflict("%v", err)
			}
			if out.Prompt, err = extensions.SkillInvocationPrompt(sk, arguments, extensions.NoShell); !o.Invocation && err == nil {
				out.Prompt, err = extensions.SkillPromptWith(sk, arguments, extensions.NoShell)
			}
			if err != nil {
				return dto.CommandRender{}, renderError(ctx, err)
			}
			break
		}
		out.ShellExpansion = extensions.HasShellExpansion(e.skill.Body)
		m.armPluginMonitors(ctx, sessionID, snap, e.skill.Name) // BG-20: on-skill-invoke
		out.Effort, out.Agent = m.effortOf(*e.skill), e.skill.Agent
		if e.skill.Fork && runShell {
			// A forked skill is run by skills.run, which renders it.
			out.Fork = true
			break
		}
		var run extensions.ShellFunc
		if runShell && out.ShellExpansion {
			run = m.shellRunner(ctx, sessionID, "", "", "skill:"+e.skill.Name, &out.ShellRan, e.skill.AllowedTools...)
		}
		if snap.noShell && out.ShellExpansion {
			run, out.ShellExpansion = extensions.NoShell, false
		}
		if e.skill.Untrusted != "" {
			out.ShellExpansion = false // each expansion is UntrustedShellText
		}
		render := extensions.SkillPromptOpts
		if o.Invocation {
			render = extensions.SkillInvocationPromptOpts
		}
		ro := extensions.RenderOptions{Run: run, Piped: o.Piped && runShell && !snap.noShell, PipedSkipped: &out.PipedNotRun}
		if out.Prompt, err = render(m.withVars(ctx, sessionID, snap, *e.skill), arguments, ro); err != nil {
			return dto.CommandRender{}, renderError(ctx, err)
		}
		out.Prompt = extensions.SkillPromptForSession(ctx, sessionID, *e.skill, arguments, out.Prompt) // mods: skill.prompt
	default:
		args, err := promptArguments(e.prompt, arguments)
		var missing *missingPromptArgument
		if errors.As(err, &missing) {
			// Claude Code 2.1.358 (live, capture
			// cc-2.1.358/extensions-runtime, cases mc1 and mc4):
			// "Error: Missing required argument: who. Usage:
			// /mcp__srv__greet who mood".
			usage := "/" + e.info.Name
			for _, a := range e.prompt.Arguments {
				usage += " " + a.Name
			}
			return dto.CommandRender{}, invalid("Error: Missing required argument: %s. Usage: %s", missing.name, usage)
		}
		if err != nil {
			return dto.CommandRender{}, err
		}
		res, err := m.pool.GetPrompt(ctx, snap.key, e.server, e.prompt.Name, args)
		if err != nil {
			if ctx.Err() != nil {
				return dto.CommandRender{}, ctx.Err()
			}
			return dto.CommandRender{}, conflict("MCP server %s: %v", e.server, err)
		}
		out.Prompt = promptText(res)
	}
	out.AllowedToolsIgnored = ignoredTools(e)
	return out, nil
}

// ignoredTools is CommandRender.allowed_tools_ignored of a command or
// skill (managed_grants.go).
func ignoredTools(e *invocable) *dto.AllowedToolsIgnored {
	var (
		withheld []string
		scope    extensions.Scope
		source   string
		reason   string
	)
	switch {
	case e.skill != nil:
		withheld, scope, source, reason = e.skill.Withheld, e.skill.Scope, e.skill.Source, e.skill.WithheldReason
	case e.command != nil:
		withheld, scope, source, reason = e.command.Withheld, e.command.Scope, e.command.Source, e.command.WithheldReason
	}
	if len(withheld) == 0 {
		return nil
	}
	if reason == "" {
		reason = reasonManagedRulesOnly
	}
	return &dto.AllowedToolsIgnored{Tools: withheld, From: "/" + e.info.Name + " (" + grantSourceLabel(scope, source) + ")", Reason: reason}
}

// noteCommandUsed counts the run of a command a plugin delivers: one
// of its commands or skills (a forked skill is counted by skills.run's
// skill.loaded), or a prompt of its MCP server.
func (m *Module) noteCommandUsed(ctx context.Context, sessionID string, snap *snapshot, e *invocable, runShell bool) {
	// A prompt command the user typed counts in skillUsage, as Claude
	// Code's processPromptSlashCommand does (a forked skill is counted by
	// skill.loaded; the per-minute limit keeps it to one).
	if e.command != nil || e.skill != nil {
		m.noteSkillUsed(e.info.Name)
	}
	switch {
	case e.command != nil:
		m.notePluginsUsed(snap, pluginOf(e.command.Source))
	case e.skill != nil && e.skill.MCPServer != "":
		m.noteServerUsed(ctx, sessionID, snap.key, e.skill.MCPServer)
	case e.skill != nil && !(e.skill.Fork && runShell):
		m.notePluginsUsed(snap, pluginOf(e.skill.Source))
	case e.server != "":
		m.noteServerUsed(ctx, sessionID, snap.key, e.server)
	}
}

// printListWait bounds what commands.list waits for a print run's
// servers: under the time a client gives the call.
const printListWait = 10 * time.Second

// renderError maps a failed shell expansion onto an RPC error.
func renderError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return conflict("%v", err)
}

// promptArguments maps positional arguments onto the prompt's declared
// arguments in order; surplus words join the last argument.
func promptArguments(p mcp.Prompt, arguments string) (map[string]string, error) {
	words := extensions.SplitArguments(arguments)
	out := map[string]string{}
	for i, a := range p.Arguments {
		switch {
		case i < len(words) && i == len(p.Arguments)-1:
			out[a.Name] = strings.Join(words[i:], " ")
		case i < len(words):
			out[a.Name] = words[i]
		case a.Required:
			return nil, &missingPromptArgument{name: a.Name, prompt: p}
		}
	}
	if len(p.Arguments) == 0 && len(words) > 0 {
		return nil, invalid("prompt %s takes no arguments", p.Name)
	}
	return out, nil
}

// missingPromptArgument is a prompt run without an argument it needs.
type missingPromptArgument struct {
	name   string
	prompt mcp.Prompt
}

func (e *missingPromptArgument) Error() string {
	return fmt.Sprintf("missing required argument %q of %s", e.name, e.prompt.Name)
}

// promptText flattens a rendered MCP prompt into one user prompt.
func promptText(res mcp.PromptResult) string {
	var parts []string
	for _, msg := range res.Messages {
		t := mcp.ContentText([]mcp.Content{msg.Content})
		if t == "" {
			continue
		}
		if msg.Role != "" && msg.Role != "user" {
			t = "[" + msg.Role + "] " + t
		}
		parts = append(parts, t)
	}
	return strings.Join(parts, "\n\n")
}

// SkillsList implements skills.list.
func (m *Module) SkillsList(ctx context.Context, sessionID string) (dto.SkillsListResult, error) {
	snap, err := m.view(ctx, sessionID, false)
	if err != nil {
		return dto.SkillsListResult{}, err
	}
	res := dto.SkillsListResult{ExtState: stateOf(snap), Skills: []dto.SkillInfo{}, Problems: problemsOf(snap.problems)}
	m.mu.Lock()
	res.NestedWithheld = m.nestedWithheld[sessionID]
	m.mu.Unlock()
	usage := m.skillUsage()
	defer func() {
		for i, s := range res.Skills {
			u := usage[s.Name]
			res.Skills[i].UsageCount, res.Skills[i].LastUsedAt = u.UsageCount, u.LastUsedAt
		}
		for i, s := range res.Commands {
			u := usage[s.Name]
			res.Commands[i].UsageCount, res.Commands[i].LastUsedAt = u.UsageCount, u.LastUsedAt
		}
	}()
	for _, s := range snap.skills {
		context := ""
		if s.Fork {
			context = "fork"
		}
		res.Skills = append(res.Skills, dto.SkillInfo{
			Name: s.Name, DisplayName: s.DisplayName, Description: s.Description, WhenToUse: s.WhenToUse, Compatibility: s.Compatibility,
			ArgumentHint: s.ArgumentHint, AllowedTools: s.AllowedTools, Model: s.Model,
			Effort: s.Effort, Context: context, Agent: s.Agent, Paths: s.Paths, Active: m.skillOffered(sessionID, s),
			Scope: string(s.Scope), Source: s.Source, Plugin: pluginOf(s.Source),
			Path: s.Path, Dir: s.Dir, ModelInvocable: !s.DisableModelInvocation,
			UserInvocable: s.UserInvocable, EstimatedTokens: s.EstimatedTokens(), Override: s.Override,
			MenuDescription: s.MenuDescription, Aliases: s.Aliases,
		})
		if generated(s) {
			res.Skills[len(res.Skills)-1].EstimatedTokens = bundledTokens(s.Name)
		}
	}
	// The commands of the user's and the project's folders: Claude Code
	// 2.1.358 lists them with the skills in /skills and /plugin (live,
	// capture cc-2.1.358/extensions-tui).
	for _, c := range append(append([]extensions.Command(nil), snap.commands...), snap.offCommands...) {
		if !folderCommand(c) || snap.reduced == application.ReducedBare {
			continue
		}
		if _, dup := snap.skill(c.Name); dup {
			continue
		}
		s := extensions.Skill{Name: c.Name, Description: c.Description, Body: c.Body}
		res.Commands = append(res.Commands, dto.SkillInfo{
			Name: c.Name, Description: c.Description, ArgumentHint: c.ArgumentHint, AllowedTools: c.AllowedTools, Model: c.Model,
			Active: true, Scope: string(c.Scope), Source: c.Source, Path: c.Path, Dir: filepath.Dir(c.Path),
			ModelInvocable: !c.DisableModelInvocation, UserInvocable: c.Override != extensions.OverrideOff,
			EstimatedTokens: s.EstimatedTokens(), Override: c.Override,
		})
	}
	sort.SliceStable(res.Commands, func(i, j int) bool { return res.Commands[i].Name < res.Commands[j].Name })
	return res, nil
}

// folderCommand: a command file of the user's or the project's command
// folder (not a plugin's, a bundled one or a workflow).
func folderCommand(c extensions.Command) bool {
	return pluginOf(c.Source) == "" && c.Kind == extensions.KindCommand && c.Prompt == nil &&
		(c.Scope == extensions.ScopeUser || c.Scope == extensions.ScopeProject)
}

// HooksList implements hooks.list.
func (m *Module) HooksList(ctx context.Context, sessionID string) (dto.HooksListResult, error) {
	snap, err := m.view(ctx, sessionID, false)
	if err != nil {
		return dto.HooksListResult{}, err
	}
	res := dto.HooksListResult{
		ExtState: stateOf(snap), Hooks: []dto.HookInfo{},
		Events: append([]string(nil), config.HookEvents...), Problems: problemsOf(snap.problems),
		Disabled: snap.hooksOff, ManagedOnly: snap.hooksManagedOnly, Configured: len(snap.hooks),
	}
	if snap.hooksConfigured > res.Configured {
		res.Configured = snap.hooksConfigured
	}
	res.Configured += len(snap.heldHooks)
	for _, h := range append(append([]hooks.Hook(nil), snap.hooks...), snap.heldHooks...) {
		t := hooks.TimeoutOf(h)
		res.Hooks = append(res.Hooks, dto.HookInfo{
			Event: h.Event, Matcher: h.Matcher, Command: h.Label(), TimeoutMS: t.Milliseconds(),
			Scope: h.Scope, Source: h.Source, Type: h.TypeOf(), StatusMessage: h.StatusMessage,
		})
	}
	return res, nil
}

func countsOf(s *snapshot) dto.ExtCounts {
	c := s.counts()
	return dto.ExtCounts{
		Commands: c["commands"], Skills: c["skills"], Hooks: c["hooks"], MCPServers: c["mcp_servers"],
		Plugins: c["plugins"], Agents: c["agents"], OutputStyles: c["output_styles"], Themes: c["themes"],
		Problems:     c["problems"],
		PluginSkills: c["plugin_skills"], PluginHooks: c["plugin_hooks"], PluginMCPServers: c["plugin_mcp_servers"],
		PluginLSPServers: c["plugin_lsp_servers"], PluginErrors: c["plugin_errors"],
	}
}

// notifyWorkspace tells the sessions of a workspace ("" = every known
// workspace) that what they load changed.
func (m *Module) notifyWorkspace(ctx context.Context, workspace, reason string) {
	m.mu.Lock()
	var wss []string
	if workspace != "" {
		wss = []string{workspace}
	} else {
		for ws := range m.sessions {
			wss = append(wss, ws)
		}
	}
	m.mu.Unlock()
	for _, ws := range wss {
		snap := m.snapshotFor(ctx, ws, mcpSel{}, false)
		for _, sid := range m.sessionsOf(ws) {
			m.app.Events().Ephemeral(ctx, sid, EventExtensionsReloaded, map[string]any{
				"reason": reason, "workspace": ws, "counts": countsOf(snap),
			})
		}
	}
}

// Reload implements extensions.reload: the workspace is rescanned now.
func (m *Module) Reload(ctx context.Context, sessionID string) (dto.ExtReloadResult, error) {
	return m.ReloadWith(ctx, sessionID, false, false)
}

// ReloadWith is Reload with the prompt-cache gate of /reload-plugins
// (reload_hold.go). A reload that would change the plugin MCP servers
// of a conversation that sends its tools in full is held when hold is
// set and force is not: the result says so (held, cache_impact,
// warning) and the servers in effect stay. Otherwise it is applied.
func (m *Module) ReloadWith(ctx context.Context, sessionID string, hold, force bool) (dto.ExtReloadResult, error) {
	sess, err := m.app.SessionGet(ctx, sessionID)
	if err != nil {
		return dto.ExtReloadResult{}, err
	}
	// A full plugin load applies the managed pluginRedirects first: the
	// new ids are fetched and the user's entries move (plugin_redirects.go).
	m.applyRedirects(ctx, sess.WorkspacePath, m.trusted(ctx, sess.WorkspacePath))
	snap := m.viewFor(ctx, sess.ID, sess.WorkspacePath, sess.Config, true)
	if snap.held != nil && (force || !hold) {
		m.releasePluginMCP(mcp.BaseKey(snap.key))
		snap = m.viewFor(ctx, sess.ID, sess.WorkspacePath, sess.Config, true)
	}
	res := dto.ExtReloadResult{ExtState: stateOf(snap), Counts: countsOf(snap), Problems: problemsOf(snap.problems)}
	if snap.held != nil {
		// Held by the prompt-cache gate: nothing changes, the plugin
		// agents included (OWN-061; reload_hold.go).
		res.Held, res.CacheImpact = true, cacheImpactOf(snap.held)
		res.Warning = ReloadCacheWarning(snap.held.added, snap.held.removed)
		return res, nil
	}
	// /reload-plugins reads the plugin agents again (held per session
	// tree since its start, plugin_agents_cache.go).
	m.reloadPluginAgents(ctx, sess.ID)
	m.restartFailedPluginServers(ctx, snap) // plugin_mcp_restart.go
	if !snap.off {
		m.notifyWorkspace(ctx, sess.WorkspacePath, "reload")
		m.armPluginMonitors(ctx, sess.ID, snap, "") // BG-20: re-arm on reload
	}
	return res, nil
}

// Preview implements extensions.preview: the project-scope extensions
// of a workspace, read without trusting it. Nothing is executed.
func (m *Module) Preview(ctx context.Context, workspace string) (dto.ExtPreviewResult, error) {
	res := dto.ExtPreviewResult{Workspace: workspace, Trusted: m.trusted(ctx, workspace), Entries: []dto.ExtPreviewEntry{}}
	var probs []extensions.Problem
	cmds, p := extensions.DiscoverCommands(extensions.ProjectCommandRoots(workspace))
	probs = append(probs, p...)
	for _, c := range cmds {
		res.Entries = append(res.Entries, dto.ExtPreviewEntry{Kind: "command", Name: c.Name, Path: c.Path, Detail: c.Description})
	}
	skills, p := extensions.DiscoverSkills(extensions.ProjectSkillRoots(workspace))
	probs = append(probs, p...)
	for _, s := range skills {
		res.Entries = append(res.Entries, dto.ExtPreviewEntry{Kind: "skill", Name: s.Name, Path: s.Path, Detail: s.Description})
	}
	hl, warns, err := hooks.LoadProjectSettings(workspace)
	if err != nil {
		probs = append(probs, extensions.Problem{Path: hooks.ProjectSettingsPath(workspace), Message: err.Error()})
	}
	for _, w := range warns {
		probs = append(probs, extensions.Problem{Path: hooks.ProjectSettingsPath(workspace), Message: w})
	}
	for _, h := range hl {
		res.RunsCode = true
		res.Entries = append(res.Entries, dto.ExtPreviewEntry{Kind: "hook", Name: h.Event + matcherSuffix(h.Matcher), Path: h.Source, Detail: h.Label()})
	}
	servers, errs := mcp.LoadProjectFile(workspace)
	for _, e := range errs {
		probs = append(probs, extensions.Problem{Path: mcp.ProjectFilePath(workspace), Message: e.Error()})
	}
	for _, s := range servers {
		if !s.IsHTTP() {
			res.RunsCode = true
		}
		res.Entries = append(res.Entries, dto.ExtPreviewEntry{Kind: "mcp_server", Name: s.Name, Path: s.Source, Detail: s.Summary()})
	}
	pl, pprobs := plugins.Discover(filepath.Join(workspace, ".sxh", "plugins"), plugins.ScopeProject)
	for _, pp := range pprobs {
		probs = append(probs, extensions.Problem{Path: pp.Path, Message: pp.Message})
	}
	for _, p := range pl {
		res.Entries = append(res.Entries, dto.ExtPreviewEntry{Kind: "plugin", Name: p.Name, Path: p.Dir, Detail: p.Description})
	}
	res.Problems = problemsOf(probs)
	return res, nil
}

func matcherSuffix(m string) string {
	if m == "" || m == "*" {
		return ""
	}
	return " (" + m + ")"
}

// ---- MCP ----

func (m *Module) serverInfo(ws string, e serverEntry) dto.MCPServerInfo {
	info := dto.MCPServerInfo{
		Name: e.cfg.Name, Scope: e.cfg.Scope, Source: e.cfg.Source, Plugin: e.cfg.Plugin,
		Transport: e.cfg.Transport(), Summary: e.cfg.Summary(), Status: e.gate,
		Enabled: e.enabled, Approval: e.approval, Order: serverOrder(e.cfg),
		Tools: []dto.MCPToolInfo{}, Prompts: []dto.MCPPromptInfo{}, Resources: []dto.MCPResourceInfo{},
	}
	if e.gate != "" {
		return info
	}
	st, ok := m.pool.State(ws, e.cfg.Name)
	m.authInfo(&info, ws, e, st, ok)
	if !ok {
		info.Status = string(mcp.StatusIdle)
		return info
	}
	info.Status = string(st.Status)
	info.Error = st.Error
	failure := st.Error
	if st.Status == mcp.StatusConnecting && st.RetryOf != "" {
		info.RetryingAfter, failure = st.RetryOf, st.RetryOf
	}
	if (st.Status == mcp.StatusFailed || info.RetryingAfter != "") && e.cfg.Transport() == "stdio" {
		// Claude Code's /mcp says "CONNECTION_CLOSED: Connection
		// closed" for a server whose process ended (2.1.358, live); its
		// other codes were not seen there and keep sxh's text.
		if code, text := stdioFailure(e.cfg.Command, failure); code == "CONNECTION_CLOSED" {
			info.Issue = code + ": " + text
		}
	}
	info.ToolsError = st.ToolsError
	for _, l := range st.LeftOut {
		info.ToolsLeftOut = append(info.ToolsLeftOut, dto.MCPLeftOutTool{Name: l.Name, Reason: l.Reason})
	}
	info.ServerName, info.ServerVersion, info.Instructions = st.Server.Name, st.Server.Version, st.Server.Instructions
	info.Restarts = st.Restarts
	info.LogPath = st.LogPath
	if !st.NextRetry.IsZero() {
		info.NextRetryAt = st.NextRetry.UTC().Format(time.RFC3339)
	}
	for _, t := range st.Tools {
		ti := dto.MCPToolInfo{Name: t.Name, ToolName: MCPName(st.Name, t.Name), Title: t.Title, Description: t.Description, InputSchema: t.InputSchema}
		if t.Annotations != nil {
			ti.ReadOnlyHint = t.Annotations.ReadOnlyHint
			ti.DestructiveHint, ti.OpenWorldHint = t.Annotations.DestructiveHint, t.Annotations.OpenWorldHint
			ti.AnnotationTitle = t.Annotations.Title
			if ti.Title == "" {
				ti.Title = t.Annotations.Title
			}
		}
		info.Tools = append(info.Tools, ti)
	}
	for _, p := range st.Prompts {
		pi := dto.MCPPromptInfo{Name: p.Name, Command: MCPName(st.Name, p.Name), Title: p.Title, Description: p.Description}
		for _, a := range p.Arguments {
			pi.Arguments = append(pi.Arguments, dto.PromptArgument{Name: a.Name, Description: a.Description, Required: a.Required})
		}
		info.Prompts = append(info.Prompts, pi)
	}
	for _, r := range st.Resources {
		info.Resources = append(info.Resources, resourceInfo(st.Name, r))
	}
	return info
}

func resourceInfo(server string, r mcp.Resource) dto.MCPResourceInfo {
	return dto.MCPResourceInfo{
		Server: server, URI: r.URI, Name: r.Name, Title: r.Title, Description: r.Description,
		MimeType: r.MimeType, Mention: "@" + server + ":" + r.URI,
	}
}

// serverOrder is a server's place in the order Claude Code 2.1.358
// lists the servers in (`init`'s mcp_servers, live, capture
// cc-2.1.358/extensions-runtime, case in1): the user's, the project's,
// the local ones, then those of --mcp-config, each as its file is
// written. The other scopes were not seen: they follow.
func serverOrder(c mcp.ServerConfig) int {
	rank := 4
	switch c.Scope {
	case mcp.ScopeUser:
		rank = 0
	case mcp.ScopeProject:
		rank = 1
	case mcp.ScopeLocal:
		rank = 2
	case mcp.ScopeDynamic:
		rank = 3
	}
	return rank*100000 + min(c.Seq, 99999)
}

// MCPList implements mcp.list.
func (m *Module) MCPList(ctx context.Context, sessionID string) (dto.MCPListResult, error) {
	snap, err := m.view(ctx, sessionID, false)
	if err != nil {
		return dto.MCPListResult{}, err
	}
	res := dto.MCPListResult{ExtState: stateOf(snap), Servers: []dto.MCPServerInfo{}, Problems: problemsOf(snap.problems)}
	if !snap.off && m.mayDrive(ctx, sessionID) {
		m.kick(snap)
	}
	for _, e := range snap.servers {
		res.Servers = append(res.Servers, m.serverInfo(snap.key, e))
	}
	if f := extensions.ModsMCPServers; f != nil && !snap.off { // mods: the servers of their tools
		for _, sv := range f(ctx, sessionID) {
			info := dto.MCPServerInfo{Name: sv.Plugin, Scope: "plugin", Source: "plugin:" + sv.Plugin, Plugin: sv.Plugin,
				Transport: "sdk", Status: "connected", Enabled: true, Approval: "not_required",
				Tools: []dto.MCPToolInfo{}, Prompts: []dto.MCPPromptInfo{}, Resources: []dto.MCPResourceInfo{}}
			for _, t := range sv.Tools {
				info.Tools = append(info.Tools, dto.MCPToolInfo{Name: t.Name, ToolName: t.ToolName, Title: t.Title, Description: t.Description})
			}
			res.Servers = append(res.Servers, info)
		}
	}
	return res, nil
}

// serverOf finds a server of a session's snapshot.
func (m *Module) serverOf(ctx context.Context, sessionID, name string, force bool) (*snapshot, serverEntry, error) {
	if name == "" {
		return nil, serverEntry{}, invalid("name is required")
	}
	snap, err := m.view(ctx, sessionID, force)
	if err != nil {
		return nil, serverEntry{}, err
	}
	if snap.off {
		return snap, serverEntry{}, notFound("MCP server %q (extensions are off for this session)", name)
	}
	e, ok := snap.server(name)
	if !ok {
		if !snap.trusted && m.isProjectServer(snap.workspace, name) {
			return snap, serverEntry{}, untrusted(snap.workspace)
		}
		return snap, serverEntry{}, notFound("MCP server %q", name)
	}
	return snap, e, nil
}

// isProjectServer reports whether the workspace's .mcp.json declares
// name (used to explain a missing server of an untrusted workspace).
func (m *Module) isProjectServer(workspace, name string) bool {
	list, _ := mcp.LoadProjectFile(workspace)
	for _, c := range list {
		if c.Name == name {
			return true
		}
	}
	return false
}

// MCPRestart implements mcp.restart. A failed reconnect is not an RPC
// error: the returned state says why.
func (m *Module) MCPRestart(ctx context.Context, sessionID, name string) (dto.MCPServerInfo, error) {
	snap, e, err := m.serverOf(ctx, sessionID, name, false)
	if err != nil {
		return dto.MCPServerInfo{}, err
	}
	if e.gate != "" {
		return dto.MCPServerInfo{}, conflict("MCP server %s is %s", name, e.gate)
	}
	rctx, cancel := context.WithTimeout(ctx, m.pool.StartupTimeout()+5*time.Second)
	defer cancel()
	_, _ = m.pool.Restart(rctx, snap.key, name)
	return m.serverInfo(snap.key, e), nil
}

// MCPApprove implements mcp.approve: the decision on a .mcp.json server
// is written where Claude Code writes it (storeApproval).
func (m *Module) MCPApprove(ctx context.Context, sessionID, name string, approved, all bool) (dto.MCPApproveResult, error) {
	if all && !approved {
		return dto.MCPApproveResult{}, invalid("all requires approved: true")
	}
	snap, e, err := m.serverOf(ctx, sessionID, name, true)
	if err != nil {
		return dto.MCPApproveResult{}, err
	}
	if e.cfg.Scope != mcp.ScopeProject {
		return dto.MCPApproveResult{}, invalid("MCP server %s is not a project server; it needs no approval", name)
	}
	where, err := m.storeApproval(ctx, sessionID, snap.workspace, name, approved, all)
	if err != nil {
		return dto.MCPApproveResult{}, err
	}
	if err := m.app.Events().Durable(ctx, sessionID, EventMCPApprovalDecided, map[string]any{
		"server": name, "workspace": snap.workspace, "approved": approved, "all": all,
		"fingerprint": e.cfg.Fingerprint(), "file": where, "by": by(ctx),
	}); err != nil {
		m.app.Logger().Warn("extensions: mcp.server_approval_decided not recorded", "err", err)
	}
	snap = m.decisionChanged(ctx, sessionID, snap.workspace, "mcp_approval")
	e, _ = snap.server(name)
	return dto.MCPApproveResult{Server: name, Approved: approved, All: all, State: m.serverInfo(snap.key, e)}, nil
}

// decisionChanged rebuilds a workspace after a stored decision changed
// and tells its sessions. It returns the snapshot of sessionID.
func (m *Module) decisionChanged(ctx context.Context, sessionID, workspace, reason string) *snapshot {
	m.invalidate(workspace)
	snap, err := m.view(ctx, sessionID, false)
	if err != nil {
		snap = m.snapshotFor(ctx, workspace, mcpSel{}, false)
	}
	m.notifyWorkspace(ctx, workspace, reason)
	m.kick(snap)
	return snap
}

// MCPSetEnabled implements mcp.set_enabled: the switch is the project's
// disabledMcpServers list in the global state file, as in Claude Code.
func (m *Module) MCPSetEnabled(ctx context.Context, sessionID, name string, enabled bool) (dto.MCPServerInfo, error) {
	snap, e, err := m.serverOf(ctx, sessionID, name, true)
	if err != nil {
		return dto.MCPServerInfo{}, err
	}
	if enabled && e.cfg.Disabled {
		return dto.MCPServerInfo{}, conflict("MCP server %s is disabled in its definition (%s)", name, e.cfg.Source)
	}
	st := m.mcpStore(snap.workspace)
	if !st.Home.Valid() {
		return dto.MCPServerInfo{}, conflict("no global state file: the switch cannot be stored")
	}
	if err := st.SetServerOff(name, !enabled); err != nil {
		return dto.MCPServerInfo{}, err
	}
	if err := m.app.Events().Durable(ctx, sessionID, EventMCPServerStateChanged, map[string]any{
		"server": name, "workspace": snap.workspace, "enabled": enabled, "by": by(ctx),
	}); err != nil {
		m.app.Logger().Warn("extensions: mcp.server_state_changed not recorded", "err", err)
	}
	snap = m.decisionChanged(ctx, sessionID, snap.workspace, "mcp_server_state")
	e, _ = snap.server(name)
	return m.serverInfo(snap.key, e), nil
}

// MCPResources implements mcp.resources (server "" = every server).
func (m *Module) MCPResources(ctx context.Context, sessionID, server string) (dto.MCPResourcesResult, error) {
	snap, err := m.view(ctx, sessionID, false)
	if err != nil {
		return dto.MCPResourcesResult{}, err
	}
	res := dto.MCPResourcesResult{ExtState: stateOf(snap), Resources: []dto.MCPResourceInfo{}}
	if snap.off {
		return res, nil
	}
	if m.mayDrive(ctx, sessionID) {
		m.kick(snap)
	}
	for _, e := range snap.servers {
		if e.gate != "" || (server != "" && e.cfg.Name != server) {
			continue
		}
		st, ok := m.pool.State(snap.key, e.cfg.Name)
		if !ok || st.Status != mcp.StatusConnected {
			continue
		}
		for _, r := range st.Resources {
			res.Resources = append(res.Resources, resourceInfo(st.Name, r))
		}
	}
	return res, nil
}

// MCPReadResource implements mcp.read_resource.
func (m *Module) MCPReadResource(ctx context.Context, sessionID, server, uri string) (dto.MCPReadResourceResult, error) {
	if uri == "" {
		return dto.MCPReadResourceResult{}, invalid("uri is required")
	}
	snap, e, err := m.serverOf(ctx, sessionID, server, false)
	if err != nil {
		return dto.MCPReadResourceResult{}, err
	}
	if e.gate != "" {
		return dto.MCPReadResourceResult{}, conflict("MCP server %s is %s", server, e.gate)
	}
	if e.cfg.Plugin != "" {
		m.notePluginsUsed(snap, e.cfg.Plugin)
	}
	contents, err := m.pool.ReadResource(ctx, snap.key, server, uri)
	if err != nil {
		if ctx.Err() != nil {
			return dto.MCPReadResourceResult{}, ctx.Err()
		}
		var rpcErr *mcp.RPCError
		if errors.As(err, &rpcErr) {
			return dto.MCPReadResourceResult{}, notFound("resource %s of %s: %s", uri, server, rpcErr.Message)
		}
		return dto.MCPReadResourceResult{}, conflict("MCP server %s: %v", server, err)
	}
	out := dto.MCPReadResourceResult{Server: server, URI: uri, Contents: []dto.MCPResourceContent{}}
	for _, c := range contents {
		out.Contents = append(out.Contents, dto.MCPResourceContent{URI: c.URI, MimeType: c.MimeType, Text: c.Text, Blob: c.Blob})
	}
	return out, nil
}

// ---- plugins ----

// pluginScope resolves a scope name and, for the project scope, the
// trusted workspace of a session.
func (m *Module) pluginScope(ctx context.Context, sessionID, scope string) (parent, scopeKey, workspace string, err error) {
	switch scope {
	case plugins.ScopeUser:
		if m.userDir == "" {
			return "", "", "", conflict("the daemon has no user extension directory")
		}
		return plugins.UserPluginsDir(m.userDir), store.UserScope, "", nil
	case plugins.ScopeProject:
		if sessionID == "" {
			return "", "", "", invalid("session_id is required for the project scope")
		}
		sess, err := m.app.SessionGet(ctx, sessionID)
		if err != nil {
			return "", "", "", err
		}
		if !m.trusted(ctx, sess.WorkspacePath) {
			return "", "", "", untrusted(sess.WorkspacePath)
		}
		return filepath.Join(sess.WorkspacePath, ".sxh", "plugins"), sess.WorkspacePath, sess.WorkspacePath, nil
	}
	return "", "", "", invalid(`scope must be "user" or "project"`)
}

func reportInfo(r plugins.Report) (comps []dto.PluginComponent, hosts []dto.PluginHost) {
	comps = make([]dto.PluginComponent, 0, len(r.Components))
	for _, c := range r.Components {
		comps = append(comps, dto.PluginComponent{Kind: c.Kind, Name: c.Name, Path: c.Path, Detail: c.Detail})
	}
	hosts = make([]dto.PluginHost, 0, len(r.Hosts))
	for _, h := range r.Hosts {
		hosts = append(hosts, dto.PluginHost{Host: h.Host, Declared: h.Declared, Where: h.Where})
	}
	return comps, hosts
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// CodePluginBlockedByPolicy: the managed plugin policy refuses the
// plugin. Data: {plugin, policy, reason}.
const CodePluginBlockedByPolicy = -32030

func policyInfo(p plugins.Policy) *dto.PluginPolicy {
	if !p.Active() {
		return nil
	}
	return &dto.PluginPolicy{
		Source: p.Source, AllowList: p.Strict, Allowed: nonNil(p.AllowedNames()),
		Blocked: nonNil(append([]string(nil), p.Blocked...)), Error: p.Err,
	}
}

func (m *Module) pluginInfo(p *plugins.Plugin, st store.PluginState, known bool) dto.PluginInfo {
	r := plugins.Validate(p.Dir)
	comps, hosts := reportInfo(r)
	info := dto.PluginInfo{
		Name: p.Name, Version: p.Version, Description: p.Description, Scope: p.Scope, Dir: p.Dir,
		Status: "disabled", Digest: p.Digest, Components: comps, Counts: r.Counts,
		Executables: nonNil(r.Executables), Hosts: hosts, UndeclaredHosts: nonNil(r.UndeclaredHosts),
		Problems:     nonNil(append(append([]string(nil), p.Problems...), r.Errors...)),
		Dependencies: dependencyList(p),
		Options:      !plugins.PluginOptionSchema(p).Empty(),
	}
	for _, b := range plugins.BundleServers(p) {
		info.OptionServers = append(info.OptionServers, b.Server)
	}
	if known && st.Enabled {
		info.EnabledDigest = st.Digest
		if st.Digest == p.Digest {
			info.Status = "enabled"
		} else {
			info.Status = "changed"
		}
	}
	if policy := plugins.LoadPolicy(m.PolicyFile); policy.Active() {
		info.Policy = "allowed"
		if ok, reason := policy.Check(p.Name, p.Digest); !ok {
			info.Policy, info.PolicyReason = "blocked", reason
			if info.Status == "enabled" {
				info.Status = "blocked"
			}
		}
	}
	return info
}

// PluginList implements plugin.list (sessionID "" lists the user scope
// only).
func (m *Module) PluginList(ctx context.Context, sessionID string) (dto.PluginListResult, error) {
	res := dto.PluginListResult{Plugins: []dto.PluginInfo{}, Policy: policyInfo(plugins.LoadPolicy(m.PolicyFile))}
	var probs []extensions.Problem
	type scope struct{ parent, name, key string }
	var scopes []scope
	var sessionDirs []string
	managedHooks := false
	if sessionID != "" {
		sess, err := m.app.SessionGet(ctx, sessionID)
		if err != nil {
			return res, err
		}
		// A session that runs only managed plugins' hooks sees the
		// redirects that wait there (plugin_redirects.go).
		managedHooks = m.selection(ctx, sessionID, sess.Config).managedHooks
		// The session's own plugins (--plugin-dir), enabled for it only.
		sessionDirs = append(splitDirs(sess.Config[ConfigPluginDirs]), splitDirs(sess.Config[ConfigPluginDirsNoMCP])...)
		res.Workspace = sess.WorkspacePath
		res.Trusted = m.trusted(ctx, sess.WorkspacePath)
		if res.Trusted {
			scopes = append(scopes, scope{filepath.Join(sess.WorkspacePath, ".sxh", "plugins"), plugins.ScopeProject, sess.WorkspacePath})
		}
	}
	if m.userDir != "" {
		scopes = append(scopes, scope{plugins.UserPluginsDir(m.userDir), plugins.ScopeUser, store.UserScope})
	}
	db := m.app.DB().SQL()
	for _, sc := range scopes {
		list, pp := plugins.Discover(sc.parent, sc.name)
		for _, p := range pp {
			probs = append(probs, extensions.Problem{Path: p.Path, Message: p.Message})
		}
		states, err := store.PluginStates(ctx, db, sc.key)
		if err != nil {
			return res, err
		}
		for _, p := range list {
			st, ok := states[p.Name]
			res.Plugins = append(res.Plugins, m.pluginInfo(p, st, ok))
		}
	}
	for _, d := range sessionDirs {
		list, pp := loadPluginDir(d)
		for _, p := range pp {
			probs = append(probs, extensions.Problem{Path: p.Path, Message: p.Message})
		}
		for _, p := range list {
			for i := range res.Plugins {
				if res.Plugins[i].Name == p.Name && res.Plugins[i].Status == "enabled" {
					res.Plugins[i].Status = "disabled"
				}
			}
			res.Plugins = append(res.Plugins, m.pluginInfo(p, store.PluginState{Enabled: true, Digest: p.Digest}, true))
		}
	}
	mk := m.marketFor(res.Workspace, res.Trusted)
	if mk != nil {
		mk.ManagedHooksOnly = managedHooks
	}
	for _, mp := range m.marketPluginsOf(mk) {
		res.Plugins = append(res.Plugins, m.marketInfo(mp))
	}
	sd, sdProbs := m.skillsDirInfos(res.Workspace, res.Trusted)
	res.Plugins = append(res.Plugins, sd...)
	probs = append(probs, sdProbs...)
	listDependencyErrors(res.Plugins)
	res.Problems = problemsOf(probs)
	m.withPluginUsage(&res)
	if sessionID != "" {
		// The configured marketplaces, for the Discover and Marketplaces
		// tabs (nothing is fetched: the catalogs on disk).
		if mk, err := m.PluginMarketplaceList(ctx, sessionID); err == nil {
			res.Marketplaces = mk.Marketplaces
		}
	}
	// pluginTrustMessage of the managed settings (Claude Code's `Dko`).
	res.TrustMessage = strings.TrimSpace(market.NewFileSettings("").ManagedString(market.KeyPluginTrustMessage))
	return res, nil
}

// storeStateOff is the state of a plugin the plugin_states table does
// not know.
var storeStateOff store.PluginState

// PluginSetEnabled implements plugin.enable and plugin.disable. digest,
// when given, must equal the plugin's current digest (the content the
// caller reviewed).
func (m *Module) PluginSetEnabled(ctx context.Context, sessionID, name, scope, digest string, enabled bool) (dto.PluginInfo, error) {
	if strings.Contains(name, "@") {
		// A marketplace plugin: the enabledPlugins setting decides.
		return m.marketSetEnabled(ctx, sessionID, name, scope, enabled)
	}
	if !plugins.ValidName(name) {
		return dto.PluginInfo{}, invalid("invalid plugin name %q", name)
	}
	parent, key, workspace, err := m.pluginScope(ctx, sessionID, scope)
	if err != nil {
		return dto.PluginInfo{}, err
	}
	dir := filepath.Join(parent, name)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return dto.PluginInfo{}, notFound("plugin %q in the %s scope", name, scope)
	}
	p, err := plugins.Load(dir, scope)
	if err != nil {
		if enabled {
			return dto.PluginInfo{}, conflict("plugin %q cannot be loaded: %v", name, err)
		}
		p = &plugins.Plugin{Name: name, Dir: dir, Scope: scope}
	}
	if enabled && p.Name != name {
		return dto.PluginInfo{}, conflict("plugin manifest name %q does not match the directory name %q", p.Name, name)
	}
	if enabled && digest != "" && digest != p.Digest {
		return dto.PluginInfo{}, application.NewCodedError(-32002, "conflict", map[string]any{
			"reason": "plugin content changed since it was reviewed", "digest": p.Digest,
		})
	}
	if enabled {
		// The managed allow-list (EXT-14) is checked on the content being
		// enabled; disabling is always allowed.
		policy := plugins.LoadPolicy(m.PolicyFile)
		if ok, reason := policy.Check(p.Name, p.Digest); !ok {
			return dto.PluginInfo{}, application.NewCodedError(CodePluginBlockedByPolicy, "plugin_blocked_by_policy", map[string]any{
				"plugin": name, "policy": policy.Source, "reason": reason,
			})
		}
	}
	st := store.PluginState{ScopeKey: key, Name: name, Enabled: enabled, Digest: p.Digest, UpdatedBy: by(ctx), UpdatedAt: time.Now()}
	write := func(r sqlite.Runner) error { return store.SetPluginState(ctx, r, st) }
	if sessionID != "" {
		_, err = m.app.Events().Commit(ctx, sessionID, func(tx *sqlite.Tx) error { return write(tx) },
			application.NewEvent(EventPluginStateChanged, map[string]any{
				"plugin": name, "scope": scope, "enabled": enabled, "digest": p.Digest, "by": st.UpdatedBy,
			}))
	} else {
		err = write(m.app.DB().SQL())
	}
	if err != nil {
		return dto.PluginInfo{}, err
	}
	m.invalidate(workspace)
	reason := "plugin_disabled"
	if enabled {
		reason = "plugin_enabled"
	}
	m.notifyWorkspace(ctx, workspace, reason)
	return m.pluginInfo(p, st, true), nil
}

// PluginUninstall implements plugin.uninstall: the plugin's directory
// (<scope>/plugins/<name>) is removed with its stored state, as Claude
// Code's /plugin uninstall removes an installed plugin.
func (m *Module) PluginUninstall(ctx context.Context, sessionID, name, scope string) (dto.PluginUninstallResult, error) {
	if strings.Contains(name, "@") {
		return m.marketUninstall(ctx, sessionID, name, scope)
	}
	if !plugins.ValidName(name) {
		return dto.PluginUninstallResult{}, invalid("invalid plugin name %q", name)
	}
	parent, key, workspace, err := m.pluginScope(ctx, sessionID, scope)
	if err != nil {
		return dto.PluginUninstallResult{}, err
	}
	dir := filepath.Join(parent, name)
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return dto.PluginUninstallResult{}, notFound("plugin %q in the %s scope", name, scope)
	}
	if filepath.Dir(dir) != filepath.Clean(parent) {
		return dto.PluginUninstallResult{}, invalid("invalid plugin name %q", name)
	}
	if err := os.RemoveAll(dir); err != nil {
		return dto.PluginUninstallResult{}, err
	}
	write := func(r sqlite.Runner) error { return store.DeletePluginState(ctx, r, key, name) }
	if sessionID != "" {
		_, err = m.app.Events().Commit(ctx, sessionID, func(tx *sqlite.Tx) error { return write(tx) },
			application.NewEvent(EventPluginStateChanged, map[string]any{
				"plugin": name, "scope": scope, "enabled": false, "uninstalled": true, "by": by(ctx),
			}))
	} else {
		err = write(m.app.DB().SQL())
	}
	if err != nil {
		return dto.PluginUninstallResult{}, err
	}
	m.invalidate(workspace)
	m.notifyWorkspace(ctx, workspace, "plugin_uninstalled")
	return dto.PluginUninstallResult{Name: name, Scope: scope, Dir: dir}, nil
}

// PluginValidate implements plugin.validate.
func (m *Module) PluginValidate(path string) (dto.PluginValidateResult, error) {
	if path == "" || !filepath.IsAbs(path) {
		return dto.PluginValidateResult{}, invalid("path must be an absolute directory path")
	}
	r := plugins.Validate(filepath.Clean(path))
	comps, hosts := reportInfo(r)
	return dto.PluginValidateResult{
		Path: r.Path, Valid: r.Valid, Name: r.Name, Version: r.Version, Description: r.Description,
		Digest: r.Digest, Components: comps, Counts: r.Counts, Executables: nonNil(r.Executables),
		Hosts: hosts, UndeclaredHosts: nonNil(r.UndeclaredHosts), Errors: nonNil(r.Errors), Warnings: nonNil(r.Warnings),
		Text: plugincli.SessionValidationText(r),
	}, nil
}

// modsCommands adds the commands the session's hooks modules registered
// and runs command.describe over the list (internal/extensions
// mods_seam.go).
func modsCommands(ctx context.Context, sessionID string, list []dto.CommandInfo) []dto.CommandInfo {
	if f := extensions.ModsCommands; f != nil {
		have := map[string]bool{}
		for _, c := range list {
			have[c.Name] = true
		}
		for _, c := range f(ctx, sessionID) {
			if have[c.Name] {
				continue
			}
			list = append(list, dto.CommandInfo{Name: c.Name, Kind: string(extensions.KindCommand), Description: c.Description,
				ArgumentHint: c.ArgumentHint, Scope: "user", Source: "plugin:" + c.Plugin, Plugin: c.Plugin, Aliases: c.Aliases, Unlisted: c.Hidden})
		}
	}
	f := extensions.ModsDescribe
	if f == nil || len(list) == 0 {
		return list
	}
	in := make([]extensions.CommandDescription, len(list))
	for i, c := range list {
		in[i] = extensions.CommandDescription{Name: c.Name, Description: c.Description, ArgumentHint: c.ArgumentHint, Hidden: c.Unlisted, Plugin: c.Plugin}
	}
	out := f(ctx, sessionID, in)
	for i := range list {
		if i < len(out) {
			list[i].Description, list[i].ArgumentHint, list[i].Unlisted = out[i].Description, out[i].ArgumentHint, out[i].Hidden
		}
	}
	return list
}
