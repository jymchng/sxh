package extmodule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/frontyaml"
	"github.com/sxh-io/sxh/internal/providers"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/bundledskills"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/handback"
	"github.com/sxh-io/sxh/internal/instructions"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/plugins"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workflow"
)

// Skill frontmatter beyond the listing (EXT-04):
//
//   - paths: a skill with path globs is offered to the model only once
//     a file matching one of them was read, written or edited in the
//     session (the user can always run it as /name);
//   - effort: the reasoning effort for the rest of the turn that loaded
//     the skill;
//   - context: fork: the skill runs in a subagent and only its result
//     returns;
//   - !`cmd` and ```! blocks: each command runs as an Bash
//     call of the session, through the permission gate, the sandbox and
//     the audit events. A command the rules do not allow waits for an
//     approval; a denied or failing command fails the skill.

// shellToolName is the tool that runs shell expansions.
const shellToolName = "Bash"

// pathTools are the tools whose file input ("file_path", or "path" and
// "notebook_path") puts a file in play.
var pathTools = map[string]bool{"Read": true, "Write": true, "Edit": true, "NotebookEdit": true}

// offeredSkills is the skill list a session's model is offered: skills
// without paths, and skills with paths that a file of the session
// activated. The user's and the project's commands are listed with the
// skills, as Claude Code 2.1.341 lists them: after the skill folders'
// skills, before the bundled ones; plugin commands come last.
func (m *Module) offeredSkills(_ context.Context, sessionID string, snap *snapshot) []extensions.Skill {
	m.mu.Lock()
	active := m.skillActive[sessionID]
	out := make([]extensions.Skill, 0, len(snap.skills))
	for _, s := range snap.skills {
		if snap.reduced == "bare" && !s.Bundled() && pluginOf(s.Source) == "" {
			// Bare mode: the user's and the project's skills are not
			// offered to the model (they still run as /name).
			continue
		}
		if len(s.Paths) == 0 || active[s.Name] {
			out = append(out, s)
		}
	}
	m.mu.Unlock()
	var own, plugin []extensions.Skill
	for _, c := range commandSkills(snap) {
		if pluginOf(c.Source) == "" {
			own = append(own, c)
		} else {
			plugin = append(plugin, c)
		}
	}
	return listingOrder(out, own, plugin)
}

// listingOrder puts the skills the model is offered in Claude Code
// 2.1.358's order (live: capture cc-2.1.358/extensions-runtime, cases
// sk1 to sk3): the user's skills, the project's, the user's and the
// project's commands in one run, the plugins' commands, the plugins'
// skills, then the rest (the skills that ship with the program) as they
// were. Each run is in alphabetical order without regard to case. The
// managed skills go first: their place was not seen.
func listingOrder(skills, commands, pluginCommands []extensions.Skill) []extensions.Skill {
	var managed, user, project, pluginSkills, rest []extensions.Skill
	for _, s := range skills {
		switch {
		case shipped(s) || s.Scope == extensions.ScopeMCP:
			rest = append(rest, s)
		case pluginOf(s.Source) != "":
			pluginSkills = append(pluginSkills, s)
		case s.Scope == extensions.ScopeManaged:
			managed = append(managed, s)
		case s.Scope == extensions.ScopeUser:
			user = append(user, s)
		default:
			project = append(project, s)
		}
	}
	commands = slices.Clone(commands)
	for _, run := range [][]extensions.Skill{managed, user, project, commands} {
		slices.SortStableFunc(run, func(a, b extensions.Skill) int {
			if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
				return c
			}
			return strings.Compare(a.Name, b.Name)
		})
	}
	out := make([]extensions.Skill, 0, len(skills)+len(commands)+len(pluginCommands))
	for _, run := range [][]extensions.Skill{managed, user, project, commands, pluginCommands, pluginSkills, rest} {
		out = append(out, run...)
	}
	return out
}

// commandSkills lists the commands the model may load with the skill
// tool, as skills: plugin commands run through the skill path (EXT-13),
// and Claude Code lists the user's and the project's commands with the
// skills. A command with disable-model-invocation, or with the name of a
// skill, is left out, and so are the user's and the project's in bare
// mode.
func commandSkills(snap *snapshot) []extensions.Skill {
	var out []extensions.Skill
	for _, c := range snap.commands {
		if c.DisableModelInvocation {
			continue
		}
		if pluginOf(c.Source) == "" && snap.reduced == "bare" {
			continue
		}
		if _, dup := snap.skill(c.Name); dup {
			continue
		}
		out = append(out, extensions.Skill{
			Name: c.Name, Description: c.Description, WhenToUse: c.WhenToUse, ArgumentHint: c.ArgumentHint,
			AllowedTools: c.AllowedTools, Withheld: c.Withheld, WithheldReason: c.WithheldReason, Arguments: c.Arguments, Model: c.Model, Scope: c.Scope, Source: c.Source,
			Path: c.Path, Dir: filepath.Dir(c.Path), Body: c.Body, UserInvocable: true, Untrusted: c.Untrusted,
			ListNameOnly: c.ListNameOnly, Override: c.Override,
		})
	}
	return out
}

// overrideHides reports whether name is a skill, or a command of the
// user's or the project's folder, that skillOverrides keeps from the
// model ("off" and "user-invocable-only").
func overrideHides(snap *snapshot, name string) bool {
	hides := func(v string) bool {
		return v == extensions.OverrideOff || v == extensions.OverrideUserInvocableOnly
	}
	if sk, ok := snap.skill(name); ok {
		return hides(sk.Override)
	}
	for _, c := range append(append([]extensions.Command(nil), snap.commands...), snap.offCommands...) {
		if c.Name == name {
			return hides(c.Override)
		}
	}
	return false
}

// loadable returns the skill, or plugin command, the model may load.
func (m *Module) loadable(sessionID string, snap *snapshot, name string) (sk extensions.Skill, command, ok bool) {
	if sk, ok := snap.skill(name); ok {
		return sk, false, !sk.DisableModelInvocation && m.skillOffered(sessionID, sk)
	}
	for _, c := range commandSkills(snap) {
		if c.Name == name {
			return c, true, true
		}
	}
	return extensions.Skill{}, false, false
}

// pluginAgents lists the agent definitions of the plugins enabled for a
// workspace as "<plugin>:<name>" (EXT-13), as the session holds them
// (agentDefsCache: read once per session tree, again after
// /reload-plugins; sessionID "" reads them now). A plugin agent cannot
// choose its permission mode: plugins never widen permissions (EXT-14).
func (m *Module) pluginAgents(ctx context.Context, sessionID, workspaceRoot string) []agents.Definition {
	if workspaceRoot == "" {
		return nil
	}
	return m.agentDefs.get(m.agentDefsOwner(ctx, sessionID), "w\x00"+workspaceRoot, func() []agents.Definition {
		return m.readPluginAgents(ctx, workspaceRoot)
	})
}

// readPluginAgents reads the agent files of the plugins enabled for a
// workspace.
func (m *Module) readPluginAgents(ctx context.Context, workspaceRoot string) []agents.Definition {
	snap := m.viewFor(ctx, "", workspaceRoot, nil, false)
	if snap.off {
		return nil
	}
	var out []agents.Definition
	for _, e := range snap.plugins {
		if e.status == "enabled" {
			out = append(out, pluginAgentDefs(e.p, plugins.ContentOptions(e.p, m.pluginConfigs(ctx, workspaceRoot)))...)
		}
	}
	return out
}

// pluginWorkflows lists the named workflows of the plugins enabled for
// a workspace ("<plugin>:<name>", Claude Code 2.1.353's `workflows`
// manifest key), in the order the plugins load.
func (m *Module) pluginWorkflows(ctx context.Context, sessionID, workspaceRoot string) []workflow.Named {
	if workspaceRoot == "" {
		return nil
	}
	// The plugin snapshot alone: viewFor's later steps list the
	// session's workflows (withWorkflows), which call back here.
	if m.extensionsOff(nil) {
		return nil
	}
	workspace := m.app.ConfigRoot(ctx, sessionID, workspaceRoot)
	sel := m.selection(ctx, sessionID, nil)
	sel.configRoot = workspace != workspaceRoot
	snap := m.snapshotFor(ctx, workspace, sel, false)
	if snap == nil || snap.off {
		return nil
	}
	var out []workflow.Named
	for _, e := range snap.plugins {
		if e.status == "enabled" {
			out = append(out, e.p.Workflows...)
		}
	}
	return out
}

// pluginAgentDefs reads the agent definitions of a plugin, named
// "<plugin>:<agent>"; options are the ${user_config.KEY} values of their
// prompts (plugins.ContentOptions).
func pluginAgentDefs(p *plugins.Plugin, options map[string]string) []agents.Definition {
	var out []agents.Definition
	for _, c := range p.Agents {
		data, err := os.ReadFile(c.Path)
		if err != nil {
			continue
		}
		if frontyaml.TooLarge(string(data)) {
			continue // Claude Code 2.1.340: over the frontmatter limit
		}
		// Claude Code loads a plugin's agent file leniently (a broken or
		// missing frontmatter, no name, no description); plugin.validate
		// and the plugin's problems still report the faults.
		def, err := agents.ParsePluginDefinition(data, filepath.Base(c.Path), p.Name)
		if err != nil {
			continue
		}
		def.Name = p.Name + ":" + def.Name
		// A subfolder of agents/ is part of the ID ("p:review:security"):
		// the component carries it (plugins.Load).
		if strings.HasPrefix(c.Name, p.Name+":") && strings.HasSuffix(c.Name, ":"+strings.TrimPrefix(def.Name, p.Name+":")) {
			def.Name = c.Name
		}
		def.Source, def.Path = "plugin", c.Path
		// Claude Code ignores these keys in a plugin's agents.
		for _, k := range []struct {
			key string
			set bool
		}{{"permissionMode", def.PermissionMode != ""}, {"hooks", len(def.Hooks) > 0}, {"mcpServers", len(def.MCPServers) > 0}} {
			if k.set {
				def.Warnings = append(def.Warnings, "Plugin agent file "+c.Path+" sets "+k.key+", which is ignored for plugin agents. Use .claude/agents/ for this level of control.")
			}
		}
		if def.InitialPrompt != "" {
			def.Warnings = append(def.Warnings, "Plugin agent file "+c.Path+" sets initialPrompt, which is ignored for plugin agents. Define the agent in .claude/agents/ to use initialPrompt.")
		}
		def.PermissionMode, def.Hooks, def.MCPServers, def.InitialPrompt = "", nil, nil, ""
		def.SystemPrompt = plugins.SubstContent(def.SystemPrompt, options)
		out = append(out, def)
	}
	return out
}

// skillOffered reports whether the model may load a skill now.
func (m *Module) skillOffered(sessionID string, sk extensions.Skill) bool {
	if len(sk.Paths) == 0 {
		return true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.skillActive[sessionID][sk.Name]
}

// fileInPlay activates the skills whose paths match a file the session
// touched. path is absolute or relative to the workspace.
// It reports whether a skill or a nested folder joined the session.
func (m *Module) fileInPlay(ctx context.Context, sessionID string, snap *snapshot, workspace, path string) bool {
	if path == "" || workspace == "" {
		return false
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(workspace, path)
	}
	rel, err := filepath.Rel(workspace, filepath.Clean(path))
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return false
	}
	joined := m.nestedInPlay(ctx, sessionID, workspace, path)
	rel = filepath.ToSlash(rel)
	for _, s := range snap.skills {
		if len(s.Paths) == 0 || !s.MatchesPath(rel, instructions.MatchGlob) {
			continue
		}
		m.mu.Lock()
		if m.skillActive == nil {
			m.skillActive = map[string]map[string]bool{}
		}
		if m.skillActive[sessionID] == nil {
			m.skillActive[sessionID] = map[string]bool{}
		}
		if !m.skillActive[sessionID][s.Name] {
			m.skillActive[sessionID][s.Name] = true
			joined = true
		}
		m.mu.Unlock()
	}
	return joined
}

// skillPaths is the AfterToolCall hook behind paths activation.
func (m *Module) skillPaths(ctx context.Context, call *agent.ToolCallInfo, _ *tools.Result) {
	if !pathTools[call.Name] {
		return
	}
	snap := m.sessionView(ctx, call.SessionID)
	if snap == nil || snap.off {
		return
	}
	var in struct {
		FilePath     string `json:"file_path"`
		Path         string `json:"path"`
		NotebookPath string `json:"notebook_path"`
	}
	if json.Unmarshal(call.Input, &in) != nil {
		return
	}
	for _, p := range []string{in.FilePath, in.Path, in.NotebookPath} {
		if p != "" {
			if m.fileInPlay(ctx, call.SessionID, snap, call.WorkspacePath, p) {
				// Skills joined the session: its "/" menu lists them.
				go m.checkSkillSession(context.WithoutCancel(ctx), call.SessionID, ReasonSkillsActivated)
			}
			return
		}
	}
}

// skillEffortHook applies the effort of a skill loaded in this turn to
// the following model calls. It runs before the usage module's hook
// (modules initialise in name order), which maps the level onto what
// the model supports; a per-turn effort of the client still wins there.
func (m *Module) skillEffortHook(_ context.Context, cs *agent.CallState) error {
	m.mu.Lock()
	effort := m.skillEffort[cs.TurnID]
	m.mu.Unlock()
	if effort != "" {
		cs.Request.Effort = effort
	}
	return nil
}

// effortOf returns the skill's effort when this daemon accepts it.
func (m *Module) effortOf(sk extensions.Skill) string {
	if sk.Effort != "" && slices.Contains(m.app.EffortLevels(), sk.Effort) {
		return sk.Effort
	}
	return ""
}

func (m *Module) setTurnEffort(turnID, effort string) {
	if turnID == "" || effort == "" {
		return
	}
	m.mu.Lock()
	if m.skillEffort == nil {
		m.skillEffort = map[string]string{}
	}
	m.skillEffort[turnID] = effort
	m.mu.Unlock()
}

func (m *Module) clearTurnEffort(turnID string) {
	m.mu.Lock()
	delete(m.skillEffort, turnID)
	m.mu.Unlock()
}

// renderVars are the "${NAME}" values of a skill or command rendered
// for a session, as Claude Code 2.1.339 substitutes them (captured):
// CLAUDE_SESSION_ID, CLAUDE_EFFORT (the session's effective effort),
// CLAUDE_PROJECT_DIR, CLAUDE_SKILL_DIR for a skill with a directory,
// and CLAUDE_PLUGIN_ROOT / CLAUDE_PLUGIN_DATA for a plugin's component.
// The others stay as written.
func (m *Module) renderVars(ctx context.Context, sessionID string, snap *snapshot, skillDir, source string) map[string]string {
	vars := map[string]string{}
	if sessionID != "" {
		vars["CLAUDE_SESSION_ID"] = sessionID
		if e := m.app.HookEffort(ctx, sessionID); e != "" {
			vars["CLAUDE_EFFORT"] = e
		}
	}
	if snap != nil && snap.workspace != "" {
		vars["CLAUDE_PROJECT_DIR"] = snap.workspace
	}
	if skillDir != "" {
		vars["CLAUDE_SKILL_DIR"] = skillDir
	}
	if name := pluginOf(source); name != "" && snap != nil {
		for _, e := range snap.plugins {
			if e.p.Name == name && e.status == "enabled" {
				vars["CLAUDE_PLUGIN_ROOT"] = e.p.Dir
				vars["CLAUDE_PLUGIN_DATA"] = m.pluginDataDir(e.p)
				// Claude Code 2.1.351: ${user_config.KEY} (plugin_options.go).
				for k, v := range plugins.ContentOptions(e.p, m.pluginConfigs(ctx, snap.workspace)) {
					vars[k] = v
				}
			}
		}
	}
	// sxh's own names for the same values (internal/envx).
	for claude, v := range vars {
		if a, ok := envx.Find(claude); ok {
			vars[a.SXH] = v
		} else if c, ok := envx.Counterparts[claude]; ok {
			vars[c.SXH] = v
		}
	}
	return vars
}

// pluginDataDir is a plugin's persistent data directory
// (${CLAUDE_PLUGIN_DATA}): <user dir>/plugins/data/<id>, the id with
// every character outside [A-Za-z0-9_-] as "-", as Claude Code names it.
func (m *Module) pluginDataDir(p *plugins.Plugin) string {
	if m.userDir == "" {
		return ""
	}
	data := filepath.Join(plugins.UserPluginsDir(m.userDir), "data")
	if p.Marketplace == "" {
		// A plugin of no marketplace (--plugin-dir) is "<name>@inline" to
		// Claude Code 2.1.358 (live: plugins/data/<name>-inline). A folder
		// an earlier sxh made under the bare name stays in use.
		if _, err := os.Stat(filepath.Join(data, plugins.DataDirName(p.Name))); err != nil {
			return filepath.Join(data, plugins.DataDirName(p.Name+"@inline"))
		}
	}
	return filepath.Join(data, plugins.DataDirName(p.ID()))
}

// withVars returns the skill with its rendering variables set.
func (m *Module) withVars(ctx context.Context, sessionID string, snap *snapshot, sk extensions.Skill) extensions.Skill {
	sk.Vars = m.renderVars(ctx, sessionID, snap, sk.Dir, sk.Source)
	return sk
}

// shellTimeoutMS is Claude Code's time limit of a shell expansion.
const shellTimeoutMS = 120000

// shellRunner returns the function that runs the shell expansions of a
// command or skill for a session, and the list it records them in.
// Each command is a Bash call requested by "skill:<name>" (or
// "command:<name>"), as Claude Code 2.1.339 runs it (captured): nobody
// is asked. The call is checked with the skill's allowed-tools added;
// a verdict other than allow fails the expansion with
// extensions.ShellFailure{Check: true}, a failing command with its
// output after "[stderr]". The command has two minutes.
func (m *Module) shellRunner(ctx context.Context, sessionID, turnID, callID, by string, ran *[]dto.ShellExpansion, allowed ...string) extensions.ShellFunc {
	n := 0
	ctx = permissions.WithoutPrompt(ctx)
	if len(allowed) > 0 {
		// Under allowManagedPermissionRulesOnly the grants hold for a
		// command or skill of a trusted source alone (managed_grants.go).
		var trusted []string
		if m.managedRulesOnly(ctx, sessionID) {
			_, name, _ := strings.Cut(by, ":")
			trusted = m.commandTrust(ctx, sessionID, []string{name})
		}
		ctx = permissions.WithTrustedCommandGrants(ctx, allowed, trusted)
	}
	return func(command string) (string, error) {
		n++
		id := ""
		if callID != "" {
			id = fmt.Sprintf("%s/sh%d", callID, n)
		}
		if blocked, reason := m.preSkillShellCommand(ctx, sessionID, turnID, callID, by, command); blocked {
			// Claude Code puts this in the skill's text (the model sees
			// it) and does not run the command.
			if ran != nil {
				*ran = append(*ran, dto.ShellExpansion{Command: command, IsError: true})
			}
			return "[not run: blocked by hook: " + reason + "]", nil
		}
		input, _ := json.Marshal(map[string]any{"command": command, "description": "shell expansion of " + by, "timeout": shellTimeoutMS})
		res, err := m.app.RunSessionTool(ctx, sessionID, turnID, id, by, shellToolName, input)
		if err != nil {
			return "", err
		}
		if res.NotRun {
			// The permission check did not allow it.
			reason := strings.TrimPrefix(res.Output, "denied by permission policy: ")
			if reason == "" {
				reason = "Permission denied"
			}
			return "", &extensions.ShellFailure{Check: true, Message: reason}
		}
		if ran != nil {
			*ran = append(*ran, dto.ShellExpansion{Command: command, IsError: res.IsError})
		}
		if res.IsError {
			return "", &extensions.ShellFailure{Message: shellFailureOutput(res.Output)}
		}
		return res.Output, nil
	}
}

// shellFailureOutput is what follows "Shell command failed for pattern
// ...: " in Claude Code: "[stderr]" and the command's output, or
// nothing for a command without output.
func shellFailureOutput(out string) string {
	if first, rest, ok := strings.Cut(out, "\n"); strings.HasPrefix(first, "Exit code ") {
		out = ""
		if ok {
			out = rest
		}
	}
	out = strings.TrimSpace(out)
	if out == "" || out == "Command failed with no output" {
		return ""
	}
	return "[stderr]\n" + out
}

// skillInItsFork is Claude Code's answer to a forked skill's subagent
// that calls the Skill tool for that skill (2.1.354, live, yskill).
const skillInItsFork = "<tool_use_error>Skill %s is already executing in this forked context — you are the subagent running it. Execute the instructions in the skill body directly instead of re-invoking the Skill tool.</tool_use_error>"

// userOnlySkill is Claude Code 2.1.354's answer to a Skill call on a
// skill with disable-model-invocation (live, xskill/debug).
const userOnlySkill = "<tool_use_error>Skill %s cannot be used with Skill tool due to disable-model-invocation. Ask the user to run /%s themselves — it cannot be invoked via the Skill tool. Do not replicate this skill's workflow by other means — it is reserved for explicit user invocation.</tool_use_error>"

// overrideOffSkill is Claude Code 2.1.358's answer to a Skill call on a
// skill that skillOverrides hides from the model ("off" and
// "user-invocable-only"), with the name as called (live, capture
// cc-2.1.358/extensions-runtime, case sk4).
const overrideOffSkill = "<tool_use_error>Skill %s is disabled for model invocation in skillOverrides settings</tool_use_error>"

// userOnly reports a skill or command only the user may run.
func userOnly(snap *snapshot, name string) bool {
	if sk, ok := snap.skill(name); ok {
		return sk.DisableModelInvocation && sk.UserInvocable
	}
	for _, c := range snap.commands {
		if c.Name == name {
			return c.DisableModelInvocation
		}
	}
	return false
}

// find is the skill, or plugin command, the model may load under name:
// the loader's snapshot first, then the session's of now. The call's
// permission check (MCPSkillAbout) and its load find the same one.
func (l *skillLoader) find(ctx context.Context, name string) (sk extensions.Skill, isCommand, ok bool) {
	sk, isCommand, ok = l.m.loadable(l.sessionID, l.snap, name)
	if !ok && l.sessionID != "" {
		// A skill that joined the session since this loader was made (a
		// nested folder's, after a file under it was touched).
		if cur := l.m.sessionView(ctx, l.sessionID); cur != nil && cur != l.snap {
			if sk, isCommand, ok = l.m.loadable(l.sessionID, cur, name); ok {
				l.snap = cur
			}
		}
		// Still a miss: the skill may have been saved a moment ago (Write
		// or Edit into a skills folder), inside the snapshot's lifetime.
		// Re-read the folders now, so it is never "unknown" (Claude Code
		// 2.1.345).
		if !ok {
			if cur, err := l.m.view(ctx, l.sessionID, true); err == nil && cur != nil {
				if sk, isCommand, ok = l.m.loadable(l.sessionID, cur, name); ok {
					l.snap = cur
				}
			}
		}
	}
	return sk, isCommand, ok
}

// Load implements builtin.SkillLoader: the skill tool of a session.
func (l *skillLoader) Load(ctx context.Context, name, arguments string) (builtin.LoadedSkill, bool) {
	if l.snap == nil {
		return builtin.LoadedSkill{}, false
	}
	sk, isCommand, ok := l.find(ctx, name)
	if !ok {
		if overrideHides(l.snap, name) {
			return builtin.LoadedSkill{Name: name, Error: fmt.Sprintf(overrideOffSkill, name)}, true
		}
		if userOnly(l.snap, name) {
			return builtin.LoadedSkill{Name: name, Error: fmt.Sprintf(userOnlySkill, name, name)}, true
		}
		if full := l.fullName(name); full != "" {
			// Claude Code 2.1.358 (live): a plugin's skill or command
			// called without the plugin's name.
			return builtin.LoadedSkill{Name: name, Error: tools.ToolUseError("Unknown skill: " + name + ". Did you mean " + full + "? Invoke it by that full name.")}, true
		}
		if near := l.nearName(name); near != "" {
			return builtin.LoadedSkill{Name: name, Error: tools.ToolUseError("Unknown skill: " + name + ". Did you mean " + near + "?")}, true
		}
		return builtin.LoadedSkill{}, false
	}
	if _, inCall := tools.CallFrom(ctx); inCall && l.sessionID != "" {
		if sess, err := l.m.app.SessionGet(ctx, l.sessionID); err == nil && sess.Metadata[application.MetaForkedSkill] == sk.Name {
			return builtin.LoadedSkill{Name: sk.Name, Error: fmt.Sprintf(skillInItsFork, sk.Name)}, true
		}
	}
	if isBundled(sk) {
		return l.loadBundled(ctx, sk, arguments), true
	}
	if sk.MCPServer != "" {
		// A skill an MCP server serves: its SKILL.md is read from the
		// server now; its shell expansions never run.
		resolved, err := l.m.resolveMCPSkill(ctx, l.snap, sk)
		if err != nil {
			return builtin.LoadedSkill{Name: sk.Name, Path: sk.Path, Source: skillSourceLabel(sk), Error: err.Error()}, true
		}
		sk = resolved
	}
	if l.sessionID != "" {
		l.m.armPluginMonitors(ctx, l.sessionID, l.snap, sk.Name) // BG-20: on-skill-invoke
	}
	out := builtin.LoadedSkill{Name: sk.Name, Dir: sk.Dir, Path: sk.Path, Source: skillSourceLabel(sk), AllowedTools: len(sk.AllowedTools)}
	out.Command = strings.HasSuffix(sk.Path, ".md") && filepath.Base(sk.Path) != "SKILL.md"
	cc, inCall := tools.CallFrom(ctx)
	run := extensions.ShellFunc(nil)
	if inCall && l.sessionID != "" {
		run = l.m.shellRunner(ctx, l.sessionID, cc.TurnID, cc.CallID, "skill:"+sk.Name, nil, sk.AllowedTools...)
	}
	run = l.snap.shellFor(run)
	if sk.MCPServer != "" {
		run = extensions.NoShell
	}
	sk = l.m.withVars(ctx, l.sessionID, l.snap, sk)
	var prompt string
	var err error
	if isCommand {
		// A command has no skill directory: its prompt is the template.
		prompt, err = extensions.RenderWith(sk.Body, arguments, extensions.RenderOptions{Run: run, Names: sk.Arguments, Vars: l.m.renderVars(ctx, l.sessionID, l.snap, "", sk.Source), Untrusted: sk.Untrusted})
	} else if generated(sk) {
		// A bundled skill's prompt is generated for this invocation.
		prompt, _ = l.m.renderBundled(ctx, l.sessionID, l.snap, sk, arguments)
		if !inCall {
			prompt = "Skill: " + sk.Name + "\n" + prompt
		}
		facts := l.m.bundledFacts(ctx, l.sessionID, l.snap)
		if b, ok := bundledskills.Lookup(sk.Name); ok && b.FilesFor(facts) {
			if d, err := bundledskills.ExtractFor(b, facts); err == nil {
				out.Dir = d
			}
		}
	} else if inCall {
		// Claude Code's skill content after "Launching skill:".
		prompt, err = extensions.SkillInvocationPrompt(sk, arguments, run)
	} else {
		prompt, err = extensions.SkillPromptWith(sk, arguments, run)
	}
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		out.Error = err.Error()
		var sf *extensions.ShellFailure
		if !errors.As(err, &sf) {
			out.Error = fmt.Sprintf("skill %s was not loaded: %v", sk.Name, err)
		}
		return out, true
	}
	out.Prompt = extensions.SkillPromptForSession(ctx, l.sessionID, sk, arguments, prompt) // mods: skill.prompt
	effort := l.m.effortOf(sk)
	if sk.Fork && inCall {
		if refusal := l.forkRefusal(ctx, sk); refusal != "" {
			out.Error = refusal
			return out, true
		}
		req := builtin.TaskRequest{
			Description: skillLine(sk.Name, arguments), Prompt: prompt, SubagentType: sk.Agent, Model: sk.Model, Effort: effort, Skill: sk.Name,
		}
		if l.m.forksInBackground(ctx, l.sessionID) {
			req.Background, req.Name = true, l.m.app.FreeSubagentName(ctx, l.sessionID, sk.Name)
		}
		res, err := l.m.app.RunSubagent(ctx, req)
		note := ""
		if err == nil && agentNotLoaded(res, sk.Agent) {
			// Claude Code 2.1.346: a skill whose agent is not loaded runs
			// on general-purpose, and the result says so.
			note = "NOTE: the agent '" + sk.Agent + "' that this skill names is not loaded. The skill uses '" + agents.GeneralPurpose + "' instead, with that agent's tools and instructions.\n"
			req.SubagentType = agents.GeneralPurpose
			res, err = l.m.app.RunSubagent(ctx, req)
		}
		if err != nil {
			res = tools.Result{Output: fmt.Sprintf("skill %s: %v", sk.Name, err), IsError: true}
		}
		if bg, _ := res.Data["background"].(bool); bg && !res.IsError {
			res.Output = forkedSkillLaunched(sk.Name, note, req.Name)
		} else {
			res = forkedSkillResult(sk.Name, note, res)
		}
		if res.Data == nil {
			res.Data = map[string]any{}
		}
		res.Data["name"], res.Data["dir"], res.Data["path"], res.Data["context"] = sk.Name, sk.Dir, sk.Path, "fork"
		out.Result = &res
		return out, true
	}
	l.m.setTurnEffort(cc.TurnID, effort)
	if inCall {
		// The skill's model and tool rules hold for the rest of the turn
		// (Claude Code's contextModifier of the Skill tool).
		l.m.noteWithheld(l.sessionID, sk.Name, sk.Scope, sk.Source, sk.Withheld, sk.WithheldReason)
		l.m.addTurnSkill(l.snap, cc.TurnID, sk)
	}
	if inCall && l.sessionID != "" {
		out.Followup = l.m.skillFollowup(ctx, l.sessionID, strings.TrimPrefix(strings.TrimSpace(name), "/"), sk.Name, out.Dir, arguments, prompt)
	}
	return out, true
}

// skillFollowup is what follows "Launching skill: <name>" as Claude
// Code words it (bundle Bn): the skill's content, or, when the same
// content is already in the conversation, a line that says so; when an
// earlier copy of the skill differs, the content after a re-invocation
// note.
func (m *Module) skillFollowup(ctx context.Context, sessionID, name, canonical, dir, arguments, prompt string) string {
	p, err := m.app.PreviewRequest(ctx, sessionID)
	if err != nil || p == nil {
		return prompt
	}
	header := "Base directory for this skill: " + dir + "\n\n"
	// A command has no folder line: an earlier run of it shows as its
	// tags or as the Skill tool's "Launching skill:" result (Claude Code
	// 2.1.358, live: a command called again with other arguments gets
	// the re-invocation note too).
	tags := "<command-name>/" + canonical + "</command-name>"
	same, earlier := false, false
	for _, msg := range p.Messages {
		for _, b := range msg.Blocks {
			switch tb := b.(type) {
			case providers.TextBlock:
				same = same || strings.Contains(tb.Text, prompt)
				earlier = earlier || strings.Contains(tb.Text, header) || strings.Contains(tb.Text, tags)
			case providers.ToolResultBlock:
				earlier = earlier || tb.Content == "Launching skill: "+canonical || tb.Content == "Launching skill: "+name
			}
		}
	}
	args := ""
	if strings.TrimSpace(arguments) != "" {
		args = " Arguments: " + arguments
	}
	switch {
	case same:
		return "Skill /" + name + " is already loaded above; instructions unchanged." + args
	case earlier:
		return "(Re-invocation of /" + name + " \u2014 the skill instructions were previously loaded; the arguments or dynamic output below are new.)\n\n" + prompt
	}
	return prompt
}

// fullName is the one plugin skill or command the model may load whose
// name after the plugin's is name ("" when there is none, or several).
func (l *skillLoader) fullName(name string) string {
	if name == "" || strings.Contains(name, ":") {
		return ""
	}
	full := ""
	for _, s := range l.m.offeredSkills(context.Background(), l.sessionID, l.snap) {
		if s.DisableModelInvocation || !strings.HasSuffix(s.Name, ":"+name) {
			continue
		}
		if full != "" {
			return ""
		}
		full = s.Name
	}
	return full
}

// nearName is the skill Claude Code 2.1.358 offers for an unknown name
// (live, case sk13: `Unknown skill: two. Did you mean utwo?`): the one
// at the least edit distance, when that is at most 2, capitals counted
// ("o" finds "one", "simpl" not "simplify", "ONE" not "one"); the first
// in listing order of two as near ("ca" finds "car" before "cat"). A
// skill only the user may run is offered too.
func (l *skillLoader) nearName(name string) string {
	if name == "" {
		return ""
	}
	best, bestD := "", 3
	for _, s := range l.m.offeredSkills(context.Background(), l.sessionID, l.snap) {
		if d := editDistance(name, s.Name); d < bestD {
			best, bestD = s.Name, d
		}
	}
	return best
}

// editDistance is the Levenshtein distance of two names.
func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}

func (l *skillLoader) Names() []string {
	if l.snap == nil {
		return nil
	}
	var out []string
	for _, s := range l.m.offeredSkills(context.Background(), l.sessionID, l.snap) {
		if !s.DisableModelInvocation {
			out = append(out, s.Name)
		}
	}
	return out
}

// skillForegroundKey marks a skills.run {foreground: true} call: the
// skill's subagent runs in the foreground and its result is returned.
type skillForegroundKey struct{}

func skillForeground(ctx context.Context) bool {
	on, _ := ctx.Value(skillForegroundKey{}).(bool)
	return on
}

// skillRawKey marks a skills.run {raw: true} call: a review's result is
// not made into a numbered list.
type skillRawKey struct{}

func skillRaw(ctx context.Context) bool {
	on, _ := ctx.Value(skillRawKey{}).(bool)
	return on
}

// SkillsRun implements skills.run: the user ran a "context: fork" skill
// as /name. The skill starts in a background subagent of the session;
// its result is delivered to the session like any background subagent's
// (a task notification the model then reports on).
func (m *Module) SkillsRun(ctx context.Context, sessionID, name, arguments string) (dto.SkillRun, error) {
	name = strings.TrimPrefix(strings.TrimSpace(name), "/")
	snap, err := m.view(ctx, sessionID, false)
	if err != nil {
		return dto.SkillRun{}, err
	}
	if snap.off {
		return dto.SkillRun{}, notFound("skill %q (extensions are off for this session)", name)
	}
	if b, isB := runBuiltSkill(snap, name); isB {
		return m.runBundledFork(ctx, sessionID, b, arguments)
	}
	sk, ok := snap.skill(name)
	if !ok || !sk.UserInvocable {
		return dto.SkillRun{}, notFound("skill %q", name)
	}
	if !sk.Fork {
		return dto.SkillRun{}, invalid("skill %q does not have context: fork; render it with commands.render and submit the prompt", name)
	}
	out := dto.SkillRun{Agent: sk.Agent}
	sk = m.withVars(ctx, sessionID, snap, sk)
	prompt, err := extensions.SkillInvocationPrompt(sk, arguments, snap.shellFor(m.shellRunner(ctx, sessionID, "", "", "skill:"+sk.Name, &out.ShellRan, sk.AllowedTools...)))
	if err != nil {
		if ctx.Err() != nil {
			return dto.SkillRun{}, ctx.Err()
		}
		return dto.SkillRun{}, conflict("%v", err)
	}
	// As in Claude Code the subagent is named after the skill (the user
	// can address it as @<skill>) and described by the line the user
	// typed, "/name args".
	line := skillLine(sk.Name, arguments)
	req := builtin.TaskRequest{
		Description: line, TypedLine: line, Name: m.app.FreeSubagentName(ctx, sessionID, sk.Name), Prompt: prompt, SubagentType: sk.Agent, Model: sk.Model, Effort: m.effortOf(sk), Background: !skillForeground(ctx), Skill: sk.Name,
	}
	res, err := m.app.RunSubagent(tools.WithCall(ctx, tools.CallContext{SessionID: sessionID, Tool: builtin.SkillToolName}), req)
	if err != nil {
		return dto.SkillRun{}, err
	}
	if res.IsError {
		return dto.SkillRun{}, conflict("%s", res.Output)
	}
	out.Name = req.Name
	out.ChildSessionID, _ = res.Data["child_session_id"].(string)
	out.ChildTurnID, _ = res.Data["child_turn_id"].(string)
	if bg, _ := res.Data["background"].(bool); !bg {
		out.Result = foregroundText(res.Output)
	}
	if err := m.app.Events().Durable(context.WithoutCancel(ctx), sessionID, EventSkillLoaded, map[string]any{
		"name": sk.Name, "path": sk.Path, "context": "fork", "child_session_id": out.ChildSessionID,
	}); err != nil {
		m.app.Logger().Warn("extensions: skill.loaded not recorded", "err", err)
	}
	return out, nil
}

// skillSourceLabel is Claude Code's "<source>:<name>" of a skill.
func skillSourceLabel(sk extensions.Skill) string {
	if pluginOf(sk.Source) != "" {
		return "plugin:" + sk.Name
	}
	switch sk.Scope {
	case extensions.ScopeManaged:
		return "policySettings:" + sk.Name
	case extensions.ScopeUser:
		return "userSettings:" + sk.Name
	case extensions.ScopeProject:
		return "projectSettings:" + sk.Name
	case extensions.ScopeBundled:
		return "bundled:" + sk.Name
	case extensions.ScopeMCP:
		return "mcp:" + sk.Name
	}
	return "plugin:" + sk.Name
}

// invokedSkillsNotice gives, after a compaction, the skills the model
// loaded before it, as Claude Code's invoked_skills does (once per
// compaction; the state is its id).
func (m *Module) invokedSkillsNotice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	if info.SessionID == "" || m.app == nil {
		return "", announced, nil
	}
	id, at := m.app.LatestCompaction(ctx, info.SessionID)
	if id == "" || id == announced {
		return "", announced, nil
	}
	evs, err := m.app.EventsReplay(ctx, info.SessionID, 0, 0, []string{EventSkillLoaded})
	if err != nil {
		return "", announced, nil
	}
	seen := map[string]bool{}
	var blocks, short []string
	total := 0
	for i := len(evs) - 1; i >= 0; i-- {
		ev := evs[i]
		if ev.OccurredAt.After(at) {
			continue
		}
		var p struct{ Name, Source, Content string }
		if json.Unmarshal(ev.Payload, &p) != nil || p.Content == "" || seen[p.Name] {
			continue
		}
		seen[p.Name] = true
		// Claude Code's budgets (Pzs, KVe): the most recent skills
		// first, each cut to 5000 tokens, 25000 in all.
		content := truncateSkill(p.Content)
		if total+skillTokens(content) > skillsTotalTokens {
			short = append([]string{p.Name}, short...)
			continue
		}
		if content != p.Content {
			short = append([]string{p.Name}, short...)
		}
		total += skillTokens(content)
		blocks = append([]string{"### Skill: " + p.Name + "\nPath: " + p.Source + "\n\n" + content}, blocks...)
	}
	if len(blocks) == 0 {
		return "", id, nil
	}
	text := ccprompt.InvokedSkills(blocks)
	if len(short) > 0 {
		text += "\n\n" + skillsCutShort(short)
	}
	return text, id, nil
}

// skillsCutShort is Claude Code 2.1.347's note after the invoked skills
// when some were cut short or left out (D347-52; live 2.1.351).
func skillsCutShort(names []string) string {
	return "The text of these skills was cut short or left out to save room: " + strings.Join(names, ", ") + ". The missing rules still apply, and you cannot see them until you reload. Before any tool call for work that one of them covers, a quick check included, call the Skill tool with its name, once. That call only brings the text back and runs nothing, so it is not the repeat run that you are told to avoid. Finished work needs no reload and no new check."
}

// Claude Code 2.1.337's budgets of the skills given after a compaction
// (bundle Pzs, KVe, Kzs, NAt).
const (
	skillTokensEach   = 5000
	skillsTotalTokens = 25000
	// skillTruncated is 2.1.347's marker (live 2.1.351). The cut is
	// still where 2.1.337's 100-character marker put it: 19900
	// characters of the skill are kept.
	skillTruncated = "\n\n[... skill content truncated for compaction. Its Path is a label, not a file. Where the text above names the skill's base directory, the full text is normally in SKILL.md there]"
	skillCutAt     = skillTokensEach*4 - 100
)

// skillTokens is Claude Code's rough token count (4 characters a token).
func skillTokens(s string) int { return (len(s) + 3) / 4 }

// truncateSkill cuts a skill to skillTokensEach tokens, marked (Kzs).
func truncateSkill(s string) string {
	if skillTokens(s) <= skillTokensEach {
		return s
	}
	n := skillCutAt
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + skillTruncated
}

// skillSources is the scope of each of the session's skills by name
// (session.context's Skills section).
func (m *Module) skillSources(ctx context.Context, sessionID string) map[string]string {
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off {
		return nil
	}
	out := make(map[string]string, len(snap.skills))
	for _, s := range snap.skills {
		out[s.Name] = string(s.Scope)
	}
	return out
}

// skillWrittenNames gives, for the session's skills whose frontmatter
// names them otherwise than their folder, that name.
func (m *Module) skillWrittenNames(ctx context.Context, sessionID string) map[string]string {
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off {
		return nil
	}
	out := map[string]string{}
	for _, s := range snap.skills {
		// (a bundled skill's aliases are other commands, not its name)
		if len(s.Aliases) > 0 && !s.Bundled() && strings.HasSuffix(s.Path, "SKILL.md") {
			out[s.Name] = s.Aliases[0]
		}
	}
	return out
}

// forkRefusal is why a plugin's "context: fork" skill does not run on
// any agent ("" when it runs). Claude Code (2.1.337 `R4o`, `dXs`, `lXs`;
// 2.1.346 strings; live 2.1.346, captures/cc-2.1.346/skill-fork): a
// plugin's skill that names an agent of its own plugin ("<plugin>:…")
// does not fall back to another agent when that agent is not loaded
// ("forked skill refused: its own agent type is not listed"). Any other
// agent that is not loaded, an invalid user definition included, is
// replaced by general-purpose with a note (Load).
//
// Claude Code's two other refusals, "its agent definition is invalid"
// and "its agent did not load from its plugin", are for a plugin agent
// whose definition is read when it is first used. sxh reads every
// definition when it lists them, so the plugin's agent file that did
// not parse gets the first text and no state gets the second.
func (l *skillLoader) forkRefusal(ctx context.Context, sk extensions.Skill) string {
	agent, p := sk.Agent, pluginOf(sk.Source)
	if p == "" || l.sessionID == "" || !strings.HasPrefix(strings.ToLower(agent), strings.ToLower(p)+":") {
		return ""
	}
	set, err := l.m.app.Agents().DefinitionsFor(ctx, l.sessionID)
	if err != nil {
		return ""
	}
	if _, ok := set.Get(agent); ok {
		return ""
	}
	if l.snap != nil {
		// The plugin ships a file for the agent, and it did not parse.
		for _, e := range l.snap.plugins {
			if e.p == nil || e.p.Name != p {
				continue
			}
			for _, c := range e.p.Agents {
				if strings.EqualFold(c.Name, agent) {
					return ForkAgentInvalid(sk.Name, agent)
				}
			}
		}
	}
	return ForkAgentMissing(sk.Name, agent, l.snap != nil && l.snap.reduced == "bare")
}

// ForkAgentInvalid is Claude Code 2.1.346's refusal of a forked skill
// whose agent's definition is invalid.
func ForkAgentInvalid(skill, agent string) string {
	return "Skill " + skill + " did not run: the definition of its agent '" + agent + "' is invalid. Fix it and start a new session."
}

// ForkAgentMissing is Claude Code's refusal of a plugin's forked skill
// whose own plugin's agent is not loaded; bare is the session's bare
// mode, where plugin agents do not load.
func ForkAgentMissing(skill, agent string, bare bool) string {
	hint := "Run /reload-plugins. If the agent is still missing, update or reinstall the plugin. If that doesn't help, ask the plugin's author to check that the agent loads and that the skill's 'agent:' line names it, including case and subfolder."
	if bare {
		hint = "Plugin agents don't load in bare mode. Relaunch with --agents defining your own agent of that exact name and the tools it may use. To use the plugin's own, restart without --bare. That also turns on the hooks and MCP servers bare mode keeps off."
	}
	return "Skill " + skill + " did not run: it needs its plugin's agent '" + agent + "', which is not loaded, and it won't fall back to another agent. " + hint
}

// agentNotLoaded reports whether a subagent run was refused because the
// named agent type is not loaded (the Agent tool's "Agent type '…' not
// found").
func agentNotLoaded(res tools.Result, agent string) bool {
	return res.IsError && agent != "" && agent != agents.GeneralPurpose &&
		strings.HasPrefix(res.Output, "Agent type '"+agent+"' not found")
}

// forkedSkillResult is the Skill tool's result for a "context: fork"
// skill as Claude Code 2.1.346 words it: `Skill "<name>" completed
// (forked execution).`, a blank line, `Result:` and the subagent's
// report. note goes first in the report (the agent that was not
// loaded); a subagent stopped at its maxTurns opens its own report with
// "NOTE: this agent stopped at its N-turn limit before finishing. …".
// An error result is passed as it is.
func forkedSkillResult(name, note string, res tools.Result) tools.Result {
	if res.IsError {
		return res
	}
	text, used := agentReportText(res.Output), ""
	if p, ok := handback.Parse(res.Output); ok && len(p.Tools) > 0 {
		used = handback.ToolsNote(p.Tools) + "\n" // 2.1.354, live, yskill
	}
	res.Output = used + "Skill \"" + name + "\" completed (forked execution).\n\nResult:\n" + note + text
	return res
}

// skillLine is the line that names a run of a skill, "/name args".
func skillLine(name, arguments string) string {
	return strings.TrimSpace("/" + name + " " + strings.TrimSpace(arguments))
}

// forksInBackground reports whether a "context: fork" skill the model
// calls runs in the background: in the conversation of a terminal
// session (Claude Code 2.1.354, live, forwarded-words); under -p and in
// a subagent its caller waits for it.
func (m *Module) forksInBackground(ctx context.Context, sessionID string) bool {
	sess, err := m.app.SessionGet(ctx, sessionID)
	return err == nil && sess.Kind != session.KindSubagent && sess.Config[application.ConfigEntrypoint] != application.EntrypointHeadless
}

// forkedSkillLaunched is the Skill tool's result for such a skill; note
// as in forkedSkillResult.
func forkedSkillLaunched(name, note, agent string) string {
	return "Skill \"" + name + "\" launched (forked execution, running in the background).\n\n" + note + "Running in the background as @" + agent
}

// skillPriority ranks skills for a listing over its budget by their use
// on this machine (skillUsage in the global state file), as Claude Code
// 2.1.337 does: extensions.SkillUsageScore.
func (m *Module) skillPriority() func(extensions.Skill) float64 {
	var usage map[string]SkillUsage
	now := time.Now()
	return func(sk extensions.Skill) float64 {
		if usage == nil {
			usage = m.skillUsage() // read once, and only when over budget
		}
		u, ok := usage[sk.Name]
		if !ok {
			return 0
		}
		return extensions.SkillUsageScore(u.UsageCount, time.UnixMilli(u.LastUsedAt), now)
	}
}
