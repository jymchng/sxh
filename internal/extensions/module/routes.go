package extmodule

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
	"github.com/sxh-io/sxh/internal/server"
)

// Capability strings advertised in runtime.capabilities.features.
var Features = []string{
	"custom_commands", "skills", "hooks", "mcp", "mcp_prompts", FeatureCommandStack,
	"mcp_resources", "plugins", "extensions_reload",
	// plugin_policy: managed plugin allow-list (plugin.list policy).
	// hook_progress: the hook.progress event. skill_shell: commands.render
	// run_shell. skill_fork: context: fork skills and skills.run.
	// skill_paths, skill_effort: the frontmatter fields.
	// hook_heartbeat: hook.progress {heartbeat, elapsed_ms} every
	// CLAUDE_CODE_HOOK_HEARTBEAT_INTERVAL_MS while hooks run.
	"hook_heartbeat",
	// piped_arguments: commands.render {piped_arguments} and
	// CommandRender.piped_not_run (Claude Code 2.1.348, D348-62).
	"piped_arguments",
	// allowed_tools_ignored: CommandRender.allowed_tools_ignored, the
	// allowed-tools a command declares and the session does not apply
	// under the managed setting allowManagedPermissionRulesOnly.
	"allowed_tools_ignored",
	// managed_rules_status: commands.list answers permission_rules
	// {managed_only, allowed_tools_ignored} under that setting: the
	// "/name (source)" of the commands and skills whose allowed-tools
	// the session ignored (the Status tab's "Permission rules" row).
	"managed_rules_status",
	// plugin_dirs_person: the session key plugin_dirs_person, the
	// plugin directories a person named at a terminal; their plugins
	// keep their allowed-tools under allowManagedPermissionRulesOnly.
	// The daemon takes the key only from an admin on the control socket
	// whose process it saw at a terminal.
	"plugin_dirs_person",
	// restrict_personal_config: the session key restrict_personal_config
	// ("true", set once) and CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG;
	// commands.render answers allowed_tools_ignored with reason
	// "personal_config" for the person's own commands and skills.
	"restrict_personal_config",
	"plugin_policy", "hook_progress", "skill_shell", "skill_fork", "skill_fork_foreground", "skill_fork_raw", "skill_paths", "skill_effort",
	// bundled_skills (the skills that ship with sxh: scope "bundled",
	// CommandInfo.aliases, CommandsRenderResult.notice) is advertised by
	// internal/server (FeatureBundledSkills).
	// hook_events_cc35: Claude Code 2.1.337's 35 hook events and matcher
	// rules; hook.message_display (MessageDisplay hooks).
	"hook_events_cc35",
	// model_switch_confirm: session.configure confirm_model_switch after
	// a PreModelSwitch hook's ask.
	"model_switch_confirm",
	// mcp_oauth: mcp.authenticate/complete_auth/clear_auth and the auth
	// fields of mcp.list. mcp_sse: the legacy SSE transport. mcp_local:
	// local-scope servers (projects[<path>].mcpServers of ~/.sxh.json).
	"mcp_oauth", "mcp_sse", "mcp_local",
	// reload_plugin_counts: extensions.reload counts the enabled plugins'
	// components (plugin_skills, plugin_hooks, plugin_mcp_servers,
	// plugin_lsp_servers, plugin_errors) for /reload-plugins.
	"reload_plugin_counts", "hooks_state", "plugin_uninstall",
	// permission_prompt_tool_at_call: a permission prompt tool that does
	// not exist ends the turn at its first tool call (prompt_tool.go).
	FeaturePromptToolAtCall,
	"hook_background",
	// plugin_options: plugin.options.get/set (a plugin's userConfig and
	// its MCPB servers' user_config, saved as Claude Code 2.1.351 does)
	// and PluginInfo.options / option_servers.
	"plugin_options",
	// reload_cache_gate: extensions.reload takes hold_on_cache_impact
	// and force, and answers held, cache_impact and warning (the
	// prompt-cache gate of /reload-plugins).
	"reload_cache_gate",
	// plugin_agents_held: plugin agent definitions are held per session
	// tree until extensions.reload (OWN-059, plugin_agents_cache.go).
	"plugin_agents_held",
	// skill_watch: the skill and command folders are watched; a change
	// sends extensions.reloaded {reason: "files_changed"} (a paths
	// skill brought in: "skills_activated"), ConfigChange hooks of
	// source "skills" may block it (skills_watch.go, OWN-063).
	"skill_watch",
	// plugin_auto_update: marketplaces with autoUpdate are refreshed and
	// their plugins updated when a workspace's first session starts;
	// plugin.marketplace.update takes auto_update, plugin.marketplace.list
	// answers auto_update per marketplace and auto_updated, and
	// extensions.reloaded of reason "plugin_autoupdate" carries the
	// notice.
	"plugin_auto_update",
	// plugin_user_enabled_install: the plugins the user's own
	// enabledPlugins turn on and the machine lacks are downloaded when a
	// workspace's first session starts; extensions.reloaded of reason
	// "plugin_user_enabled_install" carries their ids in `installed`.
	"plugin_user_enabled_install",
	// plugin_trust_message: plugin.list answers trust_message (the
	// managed setting pluginTrustMessage).
	"plugin_trust_message",
	// plugin_marketplaces: plugin.install, plugin.update and
	// plugin.marketplace.list/add/remove/update; plugin ids
	// ("name@marketplace") in plugin.list, plugin.enable, plugin.disable
	// and plugin.uninstall.
	"plugin_marketplaces",
	// plugin_dependencies: plugin.json "dependencies" — plugin.install
	// installs them (dependencies, unresolved), plugin.enable turns them
	// on, plugin.disable refuses a plugin another enabled plugin needs,
	// and plugin.list has dependencies, dependency_errors and the status
	// "unsatisfied".
	"plugin_dependencies",
	// plugin_typed_install: plugin.install takes typed (the person
	// typed `/plugin install <id>`): in a session under
	// CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG the plugin is marked as the
	// person's own (pluginConfigs option "claude-code:typed-install").
	"plugin_typed_install",
	// skills.list carries usage_count and last_used_at.
	"skill_usage",
	// commands.list carries model_only: the skills only the model may
	// invoke (the client answers their /name with Claude Code's text).
	"model_only_skills",
	"disabled_skills",
	// mcp.list carries order per server and commands.list undescribed
	// per skill: what a print run's init needs for Claude Code's lists.
	"init_order",
	// mcp.list carries issue and skills.list display_name: what /mcp
	// and /plugin show as Claude Code 2.1.358 does.
	"screens_358",
	// skills.list carries commands (the folder commands, which
	// skillOverrides switches too) and mcp.list retrying_after.
	"command_overrides",
	"mcp_retrying",
	// plugin.list carries each plugin's usage_count, last_used_at and
	// last_used_num_startups (Claude Code's pluginUsage) and the client's
	// num_startups, for /plugin's "Not used recently" group.
	"plugin_usage",
	// commands.list no_wait: a print run's list does not wait for its
	// MCP servers.
	"commands_no_wait",
	// mcp.list carries each server's log_path: its JSONL log of
	// connection events and stderr lines (Claude Code's mcp-logs).
	"mcp_log",
	// mcp.list carries tools_error: a connected server whose tools/list
	// does not match the MCP schema gives no tools (Claude Code's
	// "couldn't load tools").
	"mcp_tools_error",
	// URL-mode MCP elicitation (interaction payload mode "url") and the
	// mcp.elicitation_complete event.
	"mcp_elicitation_url",
	// A tool call to a remote server that needs a sign-in asks the
	// person to sign in (an elicitation of mode "url" and purpose
	// "sign_in") and runs again once signed in (Claude Code 2.1.349).
	"mcp_sign_in_prompt",
	// hook_handler_types: http, prompt, agent and mcp_tool hooks, async
	// and asyncRewake hooks, onFailure, if, once (HookInfo.type).
	// hook_rows: the system items about hooks (subtype
	// hook_non_blocking_error, hook_blocking_error,
	// hook_stopped_continuation, hook_system_message, hook_cancelled,
	// async_hook_response, stop_hook_summary). hook_notifications: the
	// Notification types permission_prompt (also for AskUserQuestion and
	// ExitPlanMode dialogs, with their PermissionRequest hooks),
	// idle_prompt, elicitation_dialog, elicitation_response,
	// agent_needs_input and agent_completed.
	"hook_handler_types", "hook_rows", "hook_notifications",
	// agent_view_notifications: hooks.notify, the agents view's
	// agent_needs_input and agent_completed notifications (HUB-17).
	FeatureAgentViewNotifications,
	// disable_slash_commands: session config slash_commands "off"
	// (--disable-slash-commands).
	"disable_slash_commands", "session_plugins", "permission_prompt_tool", "setup_hooks", "session_channels", "channel_permission_relay", "hook_terminal_sequence",
	// hook_failure_kinds: hook.executed says failed and invalid_json
	// (`sxh -p` warns about a managed hook that failed: D348-04).
	"hook_failure_kinds",
	// hook_no_verdict: hook.executed says no_verdict and hook for a
	// PreToolUse hook that did not check its call (Claude Code 2.1.354).
	"hook_no_verdict",
	// non_interactive_interactions: a -p session (mcp_non_interactive)
	// is offered AskUserQuestion, EnterPlanMode and ExitPlanMode only
	// with a permission prompt tool, which then answers them; its folder
	// reads as trusted (non_interactive_trust).
	"non_interactive_interactions", "non_interactive_trust",
	// permission_prompt_tool_stdio: permission_prompt_tool "stdio"
	// (Claude Code's --permission-prompt-tool stdio) leaves the
	// session's permission prompts, questions and plan approvals pending
	// for its clients (the SDK host behind `sxh -p` answers them), and
	// the session is offered AskUserQuestion, EnterPlanMode and
	// ExitPlanMode as with a prompt tool.
	"permission_prompt_tool_stdio",
	// CONF-100..119, Claude Code's MCP configuration. mcp_scopes: the
	// scopes local, user, project, enterprise (managed-mcp.json), managed
	// (managedMcpServers), dynamic and plugin, with user and local
	// servers read from ~/.sxh.json at every load; approvals in the
	// settings keys enabledMcpjsonServers, disabledMcpjsonServers and
	// enableAllProjectMcpServers; the policy keys allowedMcpServers,
	// deniedMcpServers and allowManagedMcpServersOnly.
	// mcp_dynamic_config: the session keys mcp_config, strict_mcp_config
	// and mcp_non_interactive (session.configure). mcp_reset_choices:
	// mcp.reset_project_choices. mcp_ws: the WebSocket transport.
	"mcp_scopes", "mcp_dynamic_config", "mcp_reset_choices", "mcp_ws",
	// stop_hook_continue: a blocking Stop hook continues the session
	// (hook.stop_overridden past the cap). permission_request_hook:
	// PermissionRequest hooks answer permission prompts.
	"stop_hook_continue", "permission_request_hook",
	// hook_rewake: an asyncRewake hook's wake-up as Claude Code builds
	// it: the hook keys rewakeMessage and rewakeSummary, the wake limit
	// (hook.rewake_held) and the broken-installation report.
	"hook_rewake",
	// plugin_monitors: monitors/monitors.json (BG-20).
	"plugin_monitors",
	// EXT-10. mcp_elicitation: MCP servers ask the user for input
	// (interactions of kind elicitation; the client declares the
	// capability). mcp_tool_search: deferred MCP tool definitions behind
	// ToolSearch (mcp.tool_search). mcp_tasks: calls over
	// mcp.auto_background move to the background (mcp.tasks,
	// mcp.task_stop, mcp.task_started/ended). mcp_channels: channel
	// messages of servers listed in mcp.channels.
	"mcp_elicitation", "mcp_tool_search", "mcp_tasks", "mcp_channels",
	// builtin_tool_search: the rarely used built-in tools are deferred
	// behind ToolSearch too (tools.defer_builtins, TOOL-55..59).
	"builtin_tool_search",
	// mcp_events: Claude Code 2.1.346's McpEvents and ReadNotifications
	// (SEP-3415 events; OWN-043). mcp_tool_schema_reduced: MCP tool
	// definitions over the context window are cut down (S346-05).
	FeatureMCPEvents, "mcp_tool_schema_reduced",
	// mcp_skill_versions: a skill an MCP server serves is approved per
	// version (OWN-045). mcp_event_headers: x-mcp-header arguments go
	// as Mcp-Param-* headers. mcp_event_cursor_file: subscription
	// cursors kept in mcp-event-cursors.json across restarts.
	"mcp_skill_versions", "skill_prompts", "mcp_event_headers", "mcp_event_cursor_file",
	// mcp_tool_annotation_title: MCPToolInfo.annotation_title.
	"mcp_tool_annotation_title",
}

// MethodMCPResetChoices removes the stored approvals and rejections of
// the project's .mcp.json servers (approver).
const MethodMCPResetChoices = "mcp.reset_project_choices"

func init() {
	server.RegisterRoutes("extensions", routes)
	server.RegisterFeatures(Features...)
}

// moduleOf returns this daemon's extensions module.
func moduleOf(s *server.Server) (*Module, *jsonrpc.Error) {
	m, ok := s.App().Module(ModuleName).(*Module)
	if !ok || m == nil {
		return nil, jsonrpc.Unavailable("the extensions module is not loaded")
	}
	return m, nil
}

// handler adapts a typed operation to a route handler: params are
// decoded into P and errors are mapped like the core routes do.
func handler[P any](s *server.Server, fn func(ctx context.Context, m *Module, p P) (any, error)) func(context.Context, json.RawMessage) (any, *jsonrpc.Error) {
	return func(ctx context.Context, raw json.RawMessage) (any, *jsonrpc.Error) {
		m, rerr := moduleOf(s)
		if rerr != nil {
			return nil, rerr
		}
		var p P
		if rerr := server.DecodeParams(raw, &p); rerr != nil {
			return nil, rerr
		}
		out, err := fn(ctx, m, p)
		if err != nil {
			return nil, server.MapError(err)
		}
		return out, nil
	}
}

type sessionP struct {
	SessionID string `json:"session_id"`
}

func requireSession(id string) error {
	if id == "" {
		return invalid("session_id is required")
	}
	return nil
}

// routes declares the extension methods. Roles (docs/protocol/extensions.md):
// reads are observer; rendering, reloading, restarting and reading
// resources (which may contact a server) need a controller attachment;
// workspace-wide MCP decisions need an approver attachment; plugin
// enablement and plugin.validate (which reads any directory of the
// daemon host) need an admin connection.
func routes(s *server.Server) []server.RouteSpec {
	ctl, apr, adm := attachment.Controller, attachment.Approver, attachment.Admin
	return []server.RouteSpec{
		agentViewNotifyRoute(s),
		{Method: MethodHooksRunSetup, Role: ctl, Session: server.SessionParam, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID string `json:"session_id"`
			Trigger   string `json:"trigger"`
			// SessionStart also runs the SessionStart hooks (source
			// startup) now, not at the first turn.
			SessionStart bool `json:"session_start"`
		}) (any, error) {
			if err := requireSession(p.SessionID); err != nil {
				return nil, err
			}
			return m.RunSetup(ctx, p.SessionID, p.Trigger, p.SessionStart)
		})},
		{Method: MethodHooksSessionStart, Role: ctl, Session: server.SessionParam, Handler: handler(s, func(ctx context.Context, m *Module, p sessionP) (any, error) {
			if err := requireSession(p.SessionID); err != nil {
				return nil, err
			}
			return m.RunSessionStart(ctx, p.SessionID)
		})},
		{Method: methods.CommandsList, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID string `json:"session_id"`
			NoWait    bool   `json:"no_wait"`
		}) (any, error) {
			if err := requireSession(p.SessionID); err != nil {
				return nil, err
			}
			return m.CommandsList(ctx, p.SessionID, p.NoWait)
		})},
		// Concurrent: a render with run_shell may wait for an approval, which
		// the same connection must be able to decide.
		{Method: methods.CommandsRender, Role: ctl, Session: server.SessionParam, Concurrent: true, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID string `json:"session_id"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
			// RunShell runs the template's shell expansions (as
			// Bash calls of the session, under its permission
			// rules) instead of leaving them as text.
			RunShell bool `json:"run_shell"`
			// Invocation renders the prompt of a command turn
			// (turn.submit {command}, feature command_invocation).
			Invocation bool `json:"invocation"`
			// Stack expands the commands stacked at the start of
			// the arguments (feature command_stack).
			Stack bool `json:"stack"`
			// Builtin: the client runs the built-in command itself
			// once the session's mods let it (command.run; feature
			// mods_command_run).
			Builtin bool `json:"builtin"`
			// PipedArguments: the arguments came in on piped input
			// (print mode); with run_shell an expansion that reads
			// them runs only when they are one plain word (feature
			// piped_arguments).
			PipedArguments bool `json:"piped_arguments"`
		}) (any, error) {
			return m.CommandsRender(ctx, p.SessionID, p.Name, p.Arguments, RenderOptions{RunShell: p.RunShell, Invocation: p.Invocation, Stack: p.Stack, Builtin: p.Builtin, Piped: p.PipedArguments})
		})},
		{Method: methods.SkillsRun, Role: ctl, Session: server.SessionParam, Concurrent: true, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID string `json:"session_id"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
			// Foreground: wait for the skill's subagent and return its
			// result (print mode, which has nobody to notify later).
			Foreground bool `json:"foreground"`
			// Raw: the result as it is, without the formatting of a
			// review's findings (print mode's text and json output).
			Raw bool `json:"raw"`
		}) (any, error) {
			if strings.TrimSpace(p.Name) == "" {
				return nil, invalid("name is required")
			}
			if p.Foreground {
				ctx = context.WithValue(ctx, skillForegroundKey{}, true)
			}
			if p.Raw {
				ctx = context.WithValue(ctx, skillRawKey{}, true)
			}
			return m.SkillsRun(ctx, p.SessionID, p.Name, p.Arguments)
		})},
		{Method: methods.SkillsList, Handler: handler(s, func(ctx context.Context, m *Module, p sessionP) (any, error) {
			if err := requireSession(p.SessionID); err != nil {
				return nil, err
			}
			return m.SkillsList(ctx, p.SessionID)
		})},
		{Method: methods.HooksList, Handler: handler(s, func(ctx context.Context, m *Module, p sessionP) (any, error) {
			if err := requireSession(p.SessionID); err != nil {
				return nil, err
			}
			return m.HooksList(ctx, p.SessionID)
		})},
		{Method: methods.ExtensionsReload, Role: ctl, Session: server.SessionParam, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID string `json:"session_id"`
			// HoldOnCacheImpact and Force: the prompt-cache gate of
			// /reload-plugins (reload_hold.go).
			HoldOnCacheImpact bool `json:"hold_on_cache_impact"`
			Force             bool `json:"force"`
		}) (any, error) {
			res, err := m.ReloadWith(ctx, p.SessionID, p.HoldOnCacheImpact, p.Force)
			if err == nil && !res.Held {
				// /reload-plugins also re-reads the session's mods: a
				// plugin switched off stops, one switched on loads.
				m.app.ModsReload(ctx, p.SessionID)
			}
			return res, err
		})},
		{Method: methods.ExtensionsPreview, Transport: ctl, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID     string `json:"session_id"`
			WorkspacePath string `json:"workspace_path"`
		}) (any, error) {
			ws := p.WorkspacePath
			switch {
			case p.SessionID != "":
				sess, err := m.app.SessionGet(ctx, p.SessionID)
				if err != nil {
					return nil, err
				}
				ws = sess.WorkspacePath
			case ws == "" || !filepath.IsAbs(ws):
				return nil, invalid("session_id or an absolute workspace_path is required")
			}
			return m.Preview(ctx, filepath.Clean(ws))
		})},

		{Method: methods.MCPList, Handler: handler(s, func(ctx context.Context, m *Module, p sessionP) (any, error) {
			if err := requireSession(p.SessionID); err != nil {
				return nil, err
			}
			return m.MCPList(ctx, p.SessionID)
		})},
		{Method: methods.MCPRestart, Role: ctl, Session: server.SessionParam, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID string `json:"session_id"`
			Name      string `json:"name"`
		}) (any, error) {
			return m.MCPRestart(ctx, p.SessionID, p.Name)
		})},
		// ide.diff.open: the pending Edit or Write of an approval as a
		// diff in the session's editor (feature ide_diff).
		{Method: MethodIDEDiffOpen, Role: apr, Session: server.SessionFromApproval, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			ApprovalID       string `json:"approval_id"`
			IDEName          string `json:"ide_name"`
			RunningInWindows bool   `json:"running_in_windows"`
		}) (any, error) {
			if p.ApprovalID == "" {
				return nil, invalid("approval_id is required")
			}
			return m.IDEDiffOpen(ctx, p.ApprovalID, p.IDEName, p.RunningInWindows)
		})},
		{Method: methods.MCPAuthenticate, Role: apr, Session: server.SessionParam, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID string `json:"session_id"`
			Name      string `json:"name"`
		}) (any, error) {
			return m.MCPAuthenticate(ctx, p.SessionID, p.Name)
		})},
		{Method: methods.MCPCompleteAuth, Role: apr, Session: server.SessionParam, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID   string `json:"session_id"`
			Name        string `json:"name"`
			CallbackURL string `json:"callback_url"`
		}) (any, error) {
			return m.MCPCompleteAuth(ctx, p.SessionID, p.Name, p.CallbackURL)
		})},
		{Method: methods.MCPClearAuth, Role: apr, Session: server.SessionParam, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID string `json:"session_id"`
			Name      string `json:"name"`
		}) (any, error) {
			return m.MCPClearAuth(ctx, p.SessionID, p.Name)
		})},
		{Method: methods.MCPApprove, Role: apr, Session: server.SessionParam, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID string `json:"session_id"`
			Name      string `json:"name"`
			Approved  *bool  `json:"approved"`
			All       bool   `json:"all"`
		}) (any, error) {
			if p.Approved == nil {
				return nil, invalid("approved is required")
			}
			return m.MCPApprove(ctx, p.SessionID, p.Name, *p.Approved, p.All)
		})},
		{Method: MethodMCPResetChoices, Role: apr, Session: server.SessionParam, Handler: handler(s, func(ctx context.Context, m *Module, p sessionP) (any, error) {
			if err := requireSession(p.SessionID); err != nil {
				return nil, err
			}
			return m.ResetProjectChoices(ctx, p.SessionID)
		})},
		{Method: methods.MCPSetEnabled, Role: apr, Session: server.SessionParam, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID string `json:"session_id"`
			Name      string `json:"name"`
			Enabled   *bool  `json:"enabled"`
		}) (any, error) {
			if p.Enabled == nil {
				return nil, invalid("enabled is required")
			}
			return m.MCPSetEnabled(ctx, p.SessionID, p.Name, *p.Enabled)
		})},
		{Method: methods.MCPResources, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID string `json:"session_id"`
			Server    string `json:"server"`
		}) (any, error) {
			if err := requireSession(p.SessionID); err != nil {
				return nil, err
			}
			return m.MCPResources(ctx, p.SessionID, p.Server)
		})},
		{Method: methods.MCPTasks, Handler: handler(s, func(ctx context.Context, m *Module, p sessionP) (any, error) {
			if err := requireSession(p.SessionID); err != nil {
				return nil, err
			}
			return m.MCPTasks(ctx, p.SessionID)
		})},
		{Method: methods.MCPTaskStop, Role: ctl, Session: server.SessionParam, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID string `json:"session_id"`
			TaskID    string `json:"task_id"`
		}) (any, error) {
			if strings.TrimSpace(p.TaskID) == "" {
				return nil, invalid("task_id is required")
			}
			return m.MCPTaskStop(ctx, p.SessionID, p.TaskID, "user")
		})},
		{Method: methods.MCPReadResource, Role: ctl, Session: server.SessionParam, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID string `json:"session_id"`
			Server    string `json:"server"`
			URI       string `json:"uri"`
		}) (any, error) {
			return m.MCPReadResource(ctx, p.SessionID, p.Server, p.URI)
		})},

		{Method: methods.PluginList, Handler: handler(s, func(ctx context.Context, m *Module, p sessionP) (any, error) {
			return m.PluginList(ctx, p.SessionID)
		})},
		{Method: methods.PluginEnable, Transport: adm, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID string `json:"session_id"`
			Name      string `json:"name"`
			Scope     string `json:"scope"`
			Digest    string `json:"digest"`
		}) (any, error) {
			info, err := m.PluginSetEnabled(ctx, p.SessionID, p.Name, p.Scope, p.Digest, true)
			if err == nil {
				m.touchPluginUsage(info)
			}
			return info, err
		})},
		{Method: methods.PluginDisable, Transport: adm, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID string `json:"session_id"`
			Name      string `json:"name"`
			Scope     string `json:"scope"`
		}) (any, error) {
			return m.PluginSetEnabled(ctx, p.SessionID, p.Name, p.Scope, "", false)
		})},
		{Method: methods.PluginUninstall, Transport: adm, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID string `json:"session_id"`
			Name      string `json:"name"`
			Scope     string `json:"scope"`
		}) (any, error) {
			return m.PluginUninstall(ctx, p.SessionID, p.Name, p.Scope)
		})},
		{Method: methods.PluginOptionsGet, Transport: adm, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID string `json:"session_id"`
			Plugin    string `json:"plugin"`
			Server    string `json:"server"`
		}) (any, error) {
			return m.PluginOptionsGet(ctx, p.SessionID, p.Plugin, p.Server)
		})},
		{Method: methods.PluginOptionsSet, Transport: adm, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID string             `json:"session_id"`
			Plugin    string             `json:"plugin"`
			Server    string             `json:"server"`
			Values    map[string]*string `json:"values"`
		}) (any, error) {
			return m.PluginOptionsSet(ctx, p.SessionID, p.Plugin, p.Server, p.Values)
		})},
		{Method: methods.PluginInstall, Transport: adm, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID string `json:"session_id"`
			Plugin    string `json:"plugin"`
			Scope     string `json:"scope"`
			Typed     bool   `json:"typed"`
		}) (any, error) {
			return m.PluginInstall(ctx, p.SessionID, p.Plugin, p.Scope, p.Typed)
		})},
		{Method: methods.PluginUpdate, Transport: adm, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID string `json:"session_id"`
			Plugin    string `json:"plugin"`
			Scope     string `json:"scope"`
		}) (any, error) {
			return m.PluginUpdate(ctx, p.SessionID, p.Plugin, p.Scope)
		})},
		{Method: methods.PluginMarketplaceList, Handler: handler(s, func(ctx context.Context, m *Module, p sessionP) (any, error) {
			return m.PluginMarketplaceList(ctx, p.SessionID)
		})},
		{Method: methods.PluginMarketplaceAdd, Transport: adm, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID string   `json:"session_id"`
			Source    string   `json:"source"`
			Scope     string   `json:"scope"`
			Sparse    []string `json:"sparse"`
		}) (any, error) {
			return m.PluginMarketplaceAdd(ctx, p.SessionID, p.Source, p.Scope, p.Sparse)
		})},
		{Method: methods.PluginMarketplaceRemove, Transport: adm, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID string `json:"session_id"`
			Name      string `json:"name"`
		}) (any, error) {
			return m.PluginMarketplaceRemove(ctx, p.SessionID, p.Name)
		})},
		{Method: methods.PluginMarketplaceUpdate, Transport: adm, Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID string `json:"session_id"`
			Name      string `json:"name"`
			// AutoUpdate, when given, only records the marketplace's
			// auto-update switch (feature plugin_auto_update).
			AutoUpdate *bool `json:"auto_update"`
		}) (any, error) {
			if p.AutoUpdate != nil {
				return m.PluginMarketplaceAutoUpdate(ctx, p.SessionID, p.Name, *p.AutoUpdate)
			}
			return m.PluginMarketplaceUpdate(ctx, p.SessionID, p.Name)
		})},
		{Method: methods.PluginValidate, Transport: adm, Handler: handler(s, func(_ context.Context, m *Module, p struct {
			Path string `json:"path"`
		}) (any, error) {
			return m.PluginValidate(p.Path)
		})},
	}
}
