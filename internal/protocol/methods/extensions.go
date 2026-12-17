package methods

// Extension methods (BE-D2): custom commands, skills, hooks, MCP servers
// and plugins. Parameters, results, roles and events are documented in
// docs/protocol/extensions.md.
const (
	// CommandsList lists the invocable slash commands of a session:
	// custom commands, user-invocable skills and MCP prompts.
	CommandsList = "commands.list"
	// CommandsRender renders one command into the prompt to submit.
	CommandsRender = "commands.render"
	// SkillsList lists the skills of a session.
	SkillsList = "skills.list"
	// SkillsRun runs a "context: fork" skill in a background subagent.
	SkillsRun = "skills.run"
	// HooksList lists the hooks that apply to a session.
	HooksList = "hooks.list"
	// ExtensionsReload rescans the extension files of a session's
	// workspace (/reload-skills, /reload-plugins).
	ExtensionsReload = "extensions.reload"
	// ExtensionsPreview lists what the project scope of a workspace
	// would load if trusted (read-only; nothing runs).
	ExtensionsPreview = "extensions.preview"

	// MCPList lists the MCP servers of a session with status, tools,
	// prompts and resources.
	MCPList = "mcp.list"
	// MCPRestart reconnects one server now.
	MCPRestart = "mcp.restart"
	// MCPApprove records the decision about a project MCP server.
	MCPApprove = "mcp.approve"
	// MCPSetEnabled switches a server on or off for the workspace.
	MCPSetEnabled = "mcp.set_enabled"
	// MCPAuthenticate starts an OAuth sign-in for a remote server.
	MCPAuthenticate = "mcp.authenticate"
	// MCPCompleteAuth finishes a sign-in with the redirect URL pasted by
	// the user (when the browser cannot reach the daemon's loopback).
	MCPCompleteAuth = "mcp.complete_auth"
	// MCPClearAuth forgets a server's stored OAuth grant.
	MCPClearAuth = "mcp.clear_auth"
	// MCPResources lists the resources of the session's servers.
	MCPResources = "mcp.resources"
	// MCPReadResource reads one resource (@server:uri mentions).
	MCPReadResource = "mcp.read_resource"
	// MCPTasks lists a session's MCP tasks (tool calls moved to the
	// background after running too long, EXT-10).
	MCPTasks = "mcp.tasks"
	// MCPTaskStop stops a running MCP task.
	MCPTaskStop = "mcp.task_stop"

	// PluginList lists the plugins of the user scope and of a session's
	// workspace, with every component.
	PluginList = "plugin.list"
	// PluginEnable enables a plugin for its scope, bound to its content
	// digest.
	PluginEnable = "plugin.enable"
	// PluginDisable disables a plugin for its scope.
	PluginDisable = "plugin.disable"
	// PluginUninstall removes a plugin's directory and its stored state
	// (feature plugin_uninstall).
	PluginUninstall = "plugin.uninstall"
	// PluginOptionsGet and PluginOptionsSet read and save a plugin's
	// options: its plugin.json userConfig, or an MCPB server's
	// user_config (feature plugin_options).
	PluginOptionsGet = "plugin.options.get"
	PluginOptionsSet = "plugin.options.set"
	// PluginInstall installs a plugin from a marketplace in a scope and
	// turns it on there (feature plugin_marketplaces, as the methods
	// below).
	PluginInstall = "plugin.install"
	// PluginUpdate brings an installed plugin to the version its
	// marketplace lists.
	PluginUpdate = "plugin.update"
	// PluginMarketplaceList lists the marketplaces with their plugins.
	PluginMarketplaceList = "plugin.marketplace.list"
	// PluginMarketplaceAdd adds a marketplace from a source.
	PluginMarketplaceAdd = "plugin.marketplace.add"
	// PluginMarketplaceRemove removes a marketplace and its plugins.
	PluginMarketplaceRemove = "plugin.marketplace.remove"
	// PluginMarketplaceUpdate refreshes one marketplace or all.
	PluginMarketplaceUpdate = "plugin.marketplace.update"
	// PluginValidate inspects a plugin directory without enabling it.
	PluginValidate = "plugin.validate"
)
