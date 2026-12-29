package dto

import "encoding/json"

// Extension DTOs (BE-D2): see docs/protocol/extensions.md. Every list
// result carries the session's extension state (Trusted, Off) so a
// client can explain an empty list.

// ExtProblem is a file that could not be loaded, or was shadowed.
type ExtProblem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// ExtState says what a session loads: Off is true when extensions are
// switched off (session config extensions=off or daemon
// extensions.disabled); Trusted is true when the workspace is trusted,
// so project-scope extensions load.
type ExtState struct {
	Workspace string `json:"workspace"`
	Trusted   bool   `json:"trusted"`
	Off       bool   `json:"off"`
}

// PromptArgument is one declared argument of an MCP prompt.
type PromptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

// CommandInfo is one invocable slash command. Name is the only name:
// the menu shows it, completion inserts it and commands.render takes it.
type CommandInfo struct {
	Name string `json:"name"`
	// Kind is "command", "skill" or "mcp_prompt".
	Kind         string `json:"kind"`
	Description  string `json:"description,omitempty"`
	ArgumentHint string `json:"argument_hint,omitempty"`
	// Scope is "user", "project" or "mcp"; Source names the directory
	// family (".sxh", ".claude", "user", "plugin:<name>") or
	// "mcp:<server>".
	Scope        string           `json:"scope"`
	Source       string           `json:"source"`
	Path         string           `json:"path,omitempty"`
	Plugin       string           `json:"plugin,omitempty"`
	Server       string           `json:"server,omitempty"`
	Arguments    []PromptArgument `json:"arguments,omitempty"`
	AllowedTools []string         `json:"allowed_tools,omitempty"`
	Model        string           `json:"model,omitempty"`
	// Aliases are other names the command answers to, and
	// MenuDescription the shorter line the "/" menu shows (bundled
	// skills: /code-review is also /review).
	Aliases         []string `json:"aliases,omitempty"`
	MenuDescription string   `json:"menu_description,omitempty"`
	// Unlisted: the command runs when typed as /name but belongs in no
	// list or menu (a user or project skill or command in bare mode, as
	// Claude Code's --bare: "Skills still resolve via /skill-name").
	Unlisted bool `json:"unlisted,omitempty"`
	// Undescribed: a skill whose frontmatter gives no description
	// (Description is its body's first line).
	Undescribed bool `json:"undescribed,omitempty"`
}

// CommandsListResult is the result of commands.list.
type CommandsListResult struct {
	ExtState
	Commands []CommandInfo `json:"commands"`
	Problems []ExtProblem  `json:"problems"`
	// ModelOnly names the skills only the model may invoke
	// (user-invocable: false, such as keybindings-help): the "/" menu
	// lists them, and typed as /name they get Claude Code's "This skill
	// can only be invoked by …" answer, not "Unknown command".
	ModelOnly []CommandInfo `json:"model_only,omitempty"`
	// Disabled names the skills that skillOverrides turns off ("off"),
	// with their other names: typed as /name they get Claude Code's
	// 'Skill "<name>" is disabled via skillOverrides. …' answer and no
	// turn (feature disabled_skills).
	Disabled []CommandInfo `json:"disabled,omitempty"`
	// CommandRunHooked: a hooks module of the session hooks command.run,
	// so a built-in command the client runs asks first (commands.render
	// {builtin}; feature mods_command_run).
	CommandRunHooked bool `json:"command_run_hooked,omitempty"`
	// PermissionRules is set when the managed setting
	// allowManagedPermissionRulesOnly holds for the session (feature
	// managed_rules_status): the Status tab's "Permission rules" row.
	PermissionRules *PermissionRulesStatus `json:"permission_rules,omitempty"`
}

// PermissionRulesStatus says that only managed settings add permission
// rules in a session, and which commands and skills lost their
// allowed-tools to it so far.
type PermissionRulesStatus struct {
	ManagedOnly bool `json:"managed_only"`
	// AllowedToolsIgnored lists "/name (source)" of the commands and
	// skills whose allowed-tools the session did not apply, in the
	// order they were first used.
	AllowedToolsIgnored []string `json:"allowed_tools_ignored"`
}

// CommandRender is the result of commands.render.
type CommandRender struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Prompt string `json:"prompt"`
	// AllowedTools and Model come from the frontmatter; the client may
	// apply them to the turn it submits.
	AllowedTools []string `json:"allowed_tools,omitempty"`
	Model        string   `json:"model,omitempty"`
	// Effort is the skill's effort; the client submits the turn with it.
	Effort string `json:"effort,omitempty"`
	// Fork is true for a "context: fork" skill: Prompt is empty and the
	// client runs it with skills.run. Agent is its subagent type.
	Fork  bool   `json:"fork,omitempty"`
	Agent string `json:"agent,omitempty"`
	// ShellExpansion is true when the template contains !`cmd` or a
	// "```!" block. With run_shell the commands ran (ShellRan lists
	// them) and Prompt holds their output; without it they are left as
	// written.
	ShellExpansion bool             `json:"shell_expansion,omitempty"`
	ShellRan       []ShellExpansion `json:"shell_ran,omitempty"`
	// PipedNotRun counts the shell expansions left unrun because they
	// read piped arguments (commands.render piped_arguments); print mode
	// then warns on stderr, as Claude Code 2.1.348 does.
	PipedNotRun int `json:"piped_not_run,omitempty"`
	// Notice is what the user is told when they run the command (a
	// bundled skill's, as Claude Code's onUserTypedArgs: "/status checks your
	// setup if the model can't be reached" for /doctor; /code-review
	// reusing the level typed last), shown under the command line. The
	// client passes it on with the command turn (turn.submit command
	// .notice) or the record of a forked run (session
	// .record_local_command notice).
	Notice string `json:"notice,omitempty"`
	// Mod is true for a command a hooks module registered: it already
	// ran (command.run) and Output is its row ("<plugin>: <text>"),
	// recorded with the conversation; the client submits nothing.
	Mod    bool   `json:"mod,omitempty"`
	Output string `json:"output,omitempty"`
	// Builtin answers a render asked with builtin: the client runs its
	// built-in command, with Arguments as the session's mods passed
	// them on.
	Builtin bool `json:"builtin,omitempty"`
	// With stack (feature command_stack), when the arguments started
	// with more commands ("/a /b text"): Stacked are those commands,
	// rendered; Arguments the trailing arguments every one of them got;
	// StackWarnings what the user is told (a stacked command that failed
	// to load, more than five of them).
	Stacked       []CommandRender `json:"stacked,omitempty"`
	Arguments     string          `json:"arguments,omitempty"`
	StackWarnings []string        `json:"stack_warnings,omitempty"`
	// AllowedToolsIgnored is set when the command or skill declares
	// allowed-tools that the session does not apply, because its managed
	// settings set allowManagedPermissionRulesOnly and the command does
	// not come from the managed folder, sxh itself or a managed or
	// official plugin (feature allowed_tools_ignored). AllowedTools is
	// then empty.
	AllowedToolsIgnored *AllowedToolsIgnored `json:"allowed_tools_ignored,omitempty"`
}

// AllowedToolsIgnored names the allowed-tools a session does not apply:
// Tools as the frontmatter wrote them, From the command as Claude Code
// names it there ("/name (project)", "/name (<plugin>)"), Reason
// "managed_rules_only".
type AllowedToolsIgnored struct {
	Tools  []string `json:"tools"`
	From   string   `json:"from"`
	Reason string   `json:"reason"`
}

// ShellExpansion is one shell command a command or skill ran while it
// was rendered.
type ShellExpansion struct {
	Command string `json:"command"`
	IsError bool   `json:"is_error,omitempty"`
}

// SkillRun is the result of skills.run.
type SkillRun struct {
	Name           string           `json:"name"`
	Agent          string           `json:"agent,omitempty"`
	ChildSessionID string           `json:"child_session_id"`
	ChildTurnID    string           `json:"child_turn_id"`
	ShellRan       []ShellExpansion `json:"shell_ran,omitempty"`
	// Result is set when the skill ran in the foreground (background
	// tasks are disabled): its final text, which the client records as
	// the command's output in place of "Running in the background".
	// Name is the subagent's name ("code-review-2" when one is taken).
	Result string `json:"result,omitempty"`
}

// SkillInfo is one skill.
type SkillInfo struct {
	Name string `json:"name"`
	// DisplayName is the frontmatter's name when it differs from the
	// folder's (Name): /plugin's Installed tab lists the skill by it,
	// /skills by Name (Claude Code 2.1.358, live).
	DisplayName string `json:"display_name,omitempty"`
	Description string `json:"description"`
	WhenToUse   string `json:"when_to_use,omitempty"`
	// Compatibility is the frontmatter's "compatibility" (what the skill
	// needs from its environment; at most 500 characters).
	Compatibility string   `json:"compatibility,omitempty"`
	ArgumentHint  string   `json:"argument_hint,omitempty"`
	AllowedTools  []string `json:"allowed_tools,omitempty"`
	Model         string   `json:"model,omitempty"`
	// Effort, Context ("fork"), Agent and Paths are the frontmatter
	// fields of the same names. Active is false for a skill with paths
	// that no file of the session matched yet (not offered to the model).
	Effort  string   `json:"effort,omitempty"`
	Context string   `json:"context,omitempty"`
	Agent   string   `json:"agent,omitempty"`
	Paths   []string `json:"paths,omitempty"`
	Active  bool     `json:"active"`
	Scope   string   `json:"scope"`
	Source  string   `json:"source"`
	Plugin  string   `json:"plugin,omitempty"`
	Path    string   `json:"path"`
	Dir     string   `json:"dir"`
	// ModelInvocable is false for disable-model-invocation skills;
	// UserInvocable is false for user-invocable: false skills.
	ModelInvocable bool `json:"model_invocable"`
	UserInvocable  bool `json:"user_invocable"`
	// EstimatedTokens approximates the cost of loading the body
	// (history.EstimateText).
	EstimatedTokens int `json:"estimated_tokens"`
	// UsageCount is how often the skill ran on this machine and
	// LastUsedAt when it last did (unix milliseconds; 0: never), from
	// skillUsage in the global state file, as Claude Code keeps it.
	UsageCount int   `json:"usage_count"`
	LastUsedAt int64 `json:"last_used_at,omitempty"`
	// MenuDescription is a bundled skill's "/" menu text (Description
	// is what the model reads); Aliases are its other names.
	MenuDescription string   `json:"menu_description,omitempty"`
	Aliases         []string `json:"aliases,omitempty"`
	// Override is the session's skillOverrides value for the skill
	// ("name-only", "user-invocable-only" or "off"; absent when none
	// applies). ModelInvocable and UserInvocable already reflect it.
	Override string `json:"override,omitempty"`
}

// SkillsListResult is the result of skills.list.
type SkillsListResult struct {
	ExtState
	Skills   []SkillInfo  `json:"skills"`
	Problems []ExtProblem `json:"problems"`
	// Commands are the commands of the user's and the project's command
	// folders, which /skills and /plugin list with the skills and which
	// skillOverrides switches by their names (Claude Code 2.1.358).
	Commands []SkillInfo `json:"commands,omitempty"`
	// NestedWithheld: the skills of the project's subfolders were not
	// loaded because the Bash sandbox has been on in the session (Claude
	// Code's "Skills in this project's subfolders aren't loaded
	// mid-session because the Bash sandbox has been on.").
	NestedWithheld bool `json:"nested_withheld,omitempty"`
}

// HookInfo is one hook that applies to a session.
type HookInfo struct {
	Event     string `json:"event"`
	Matcher   string `json:"matcher"`
	Command   string `json:"command"`
	TimeoutMS int64  `json:"timeout_ms"`
	// Scope is "user", "project", "local", "managed" or "plugin"; Source the file, config
	// key or plugin that declared it.
	Scope  string `json:"scope"`
	Source string `json:"source"`
	// Type is the hook type: command, prompt, agent, http or mcp_tool
	// (feature hook_handler_types); Command is what it runs, as Claude
	// Code shows it: the command with its args, the prompt, the URL or
	// "<server>/<tool>". StatusMessage is the hook's statusMessage
	// (feature hooks_state).
	Type          string `json:"type,omitempty"`
	StatusMessage string `json:"status_message,omitempty"`
}

// HooksListResult is the result of hooks.list.
type HooksListResult struct {
	ExtState
	Hooks []HookInfo `json:"hooks"`
	// Events lists every supported event name.
	Events   []string     `json:"events"`
	Problems []ExtProblem `json:"problems"`
	// Disabled says which settings set disableAllHooks ("settings",
	// "managed"; "" = none), ManagedOnly is allowManagedHooksOnly of the
	// managed settings, Configured counts the hooks the settings declare
	// before those filters (feature hooks_state).
	Disabled    string `json:"disabled,omitempty"`
	ManagedOnly bool   `json:"managed_only,omitempty"`
	Configured  int    `json:"configured"`
}

// ExtCounts counts what a workspace loads (extensions.reload).
type ExtCounts struct {
	Commands     int `json:"commands"`
	Skills       int `json:"skills"`
	Hooks        int `json:"hooks"`
	MCPServers   int `json:"mcp_servers"`
	Plugins      int `json:"plugins"`
	Agents       int `json:"agents"`
	OutputStyles int `json:"output_styles"`
	Themes       int `json:"themes"`
	Problems     int `json:"problems"`
	// The enabled plugins' components (feature reload_plugin_counts):
	// Claude Code's /reload-plugins line. PluginSkills counts commands
	// and skills; PluginErrors the plugin load problems.
	PluginSkills     int `json:"plugin_skills"`
	PluginHooks      int `json:"plugin_hooks"`
	PluginMCPServers int `json:"plugin_mcp_servers"`
	PluginLSPServers int `json:"plugin_lsp_servers"`
	PluginErrors     int `json:"plugin_errors"`
}

// ExtReloadResult is the result of extensions.reload.
type ExtReloadResult struct {
	ExtState
	Counts   ExtCounts    `json:"counts"`
	Problems []ExtProblem `json:"problems"`
	// Held is true when the reload left a change of the plugin MCP
	// servers pending because applying it would make the session's next
	// request miss the prompt cache (feature reload_cache_gate);
	// CacheImpact names the servers and Warning is Claude Code's
	// sentence for /reload-plugins.
	Held        bool            `json:"held,omitempty"`
	CacheImpact *ExtCacheImpact `json:"cache_impact,omitempty"`
	Warning     string          `json:"warning,omitempty"`
}

// ExtCacheImpact is what a held reload would change (Claude Code's
// reload_plugins cache_impact; no LSP in sxh).
type ExtCacheImpact struct {
	MCPServersAdded   []string `json:"mcp_servers_added"`
	MCPServersRemoved []string `json:"mcp_servers_removed"`
}

// ExtPreviewEntry is one project-scope extension found in a workspace.
type ExtPreviewEntry struct {
	Kind string `json:"kind"` // command | skill | hook | mcp_server | plugin
	Name string `json:"name"`
	Path string `json:"path,omitempty"`
	// Detail is the hook command, the MCP server command line or URL,
	// or a description.
	Detail string `json:"detail,omitempty"`
}

// ExtPreviewResult is the result of extensions.preview.
type ExtPreviewResult struct {
	Workspace string            `json:"workspace"`
	Trusted   bool              `json:"trusted"`
	Entries   []ExtPreviewEntry `json:"entries"`
	// RunsCode is true when trusting the workspace would let it run
	// commands (hooks or stdio MCP servers after approval).
	RunsCode bool         `json:"runs_code"`
	Problems []ExtProblem `json:"problems"`
}

// MCPToolInfo is one tool of an MCP server.
type MCPToolInfo struct {
	// Name is the server's tool name; ToolName the sxh tool name
	// ("mcp__<server>__<tool>") used in permission rules and history.
	Name         string `json:"name"`
	ToolName     string `json:"tool_name"`
	Title        string `json:"title,omitempty"`
	Description  string `json:"description,omitempty"`
	ReadOnlyHint bool   `json:"read_only_hint,omitempty"`
	// AnnotationTitle is the title in the tool's annotations alone
	// (Title is the tool's own, or else this one): the name Claude Code
	// shows for the tool in stream-json's tool_use_meta (feature
	// mcp_tool_annotation_title).
	AnnotationTitle string `json:"annotation_title,omitempty"`
	// DestructiveHint and OpenWorldHint are the server's annotations;
	// InputSchema its JSON Schema of the arguments (the /mcp tool view).
	DestructiveHint bool            `json:"destructive_hint,omitempty"`
	OpenWorldHint   bool            `json:"open_world_hint,omitempty"`
	InputSchema     json.RawMessage `json:"input_schema,omitempty"`
}

// MCPPromptInfo is one prompt of an MCP server.
type MCPPromptInfo struct {
	Name string `json:"name"`
	// Command is the slash command name ("mcp__<server>__<prompt>").
	Command     string           `json:"command"`
	Title       string           `json:"title,omitempty"`
	Description string           `json:"description,omitempty"`
	Arguments   []PromptArgument `json:"arguments,omitempty"`
}

// MCPResourceInfo is one resource of an MCP server.
type MCPResourceInfo struct {
	Server      string `json:"server"`
	URI         string `json:"uri"`
	Name        string `json:"name,omitempty"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mime_type,omitempty"`
	// Mention is the "@<server>:<uri>" text a client inserts.
	Mention string `json:"mention"`
}

// MCPServerInfo is one MCP server of a session's workspace.
type MCPServerInfo struct {
	Name string `json:"name"`
	// Order is the server's place in Claude Code's order of the list
	// (the scopes user, project, local, dynamic, each as its file is
	// written; the other scopes after them). The list itself is by name.
	Order int `json:"order"`
	// Issue is Claude Code's wording of Error where it has one
	// ("CONNECTION_CLOSED: Connection closed" for a stdio server whose
	// process ended); the /mcp view shows it in place of Error.
	Issue string `json:"issue,omitempty"`
	// Scope is "user", "project", "local", "managed" or "plugin".
	Scope     string `json:"scope"`
	Source    string `json:"source"`
	Plugin    string `json:"plugin,omitempty"`
	Transport string `json:"transport"`
	Summary   string `json:"summary"`
	// Status: idle, connecting, connected, failed, needs_auth
	// (connection states), pending_approval, denied (project servers) or
	// disabled.
	Status string `json:"status"`
	// Enabled is false when the server is switched off (mcp.set_enabled
	// or disabled: true in its definition).
	Enabled bool `json:"enabled"`
	// Approval is "approved", "pending" or "denied" for project servers,
	// "not_required" otherwise.
	Approval      string            `json:"approval"`
	Error         string            `json:"error,omitempty"`
	ServerName    string            `json:"server_name,omitempty"`
	ServerVersion string            `json:"server_version,omitempty"`
	Instructions  string            `json:"instructions,omitempty"`
	Tools         []MCPToolInfo     `json:"tools"`
	Prompts       []MCPPromptInfo   `json:"prompts"`
	Resources     []MCPResourceInfo `json:"resources"`
	Restarts      int               `json:"restarts"`
	// ToolsError is set when a connected server's tools/list does not
	// match the MCP schema, as Claude Code's SDK checks it ("Invalid
	// result for tools/list: tools.2.inputSchema.required: Invalid
	// input: expected array, received null"): the server gives no tools
	// (Claude Code: "connected · couldn't load tools").
	ToolsError string `json:"tools_error,omitempty"`
	// ToolsLeftOut are the tools not given to the model because their
	// input schema fails Claude Code's JSON Schema check (Claude Code:
	// "4 tools · 1 tool left out"); tools lists the others.
	ToolsLeftOut []MCPLeftOutTool `json:"tools_left_out,omitempty"`
	// NextRetryAt is when a failed server is retried automatically
	// (RFC 3339; absent when no retry is scheduled).
	NextRetryAt string `json:"next_retry_at,omitempty"`
	// RetryingAfter is set while the daemon tries a failed server again
	// on its own (status "connecting"): the error of the failure it
	// retries after. Claude Code keeps such a server "failed" in /mcp
	// and /plugin, and so do sxh's lists (feature mcp_retrying).
	RetryingAfter string `json:"retrying_after,omitempty"`
	// LogPath is the server's JSONL log: connection events and the
	// stderr lines of a stdio server, under ~/.sxh/cache/<workspace
	// slug>/mcp-logs-<server>/ (feature mcp_log; absent before the
	// first connection).
	LogPath string `json:"log_path,omitempty"`
	// Auth is the OAuth state of a remote server: "none" (no grant
	// stored), "needs_auth" (the server refused sxh: status is
	// needs_auth), "signing_in" (mcp.authenticate is waiting for the
	// browser; AuthURL is the page to open) or "authenticated". Absent
	// for stdio servers.
	Auth      string `json:"auth,omitempty"`
	AuthURL   string `json:"auth_url,omitempty"`
	AuthError string `json:"auth_error,omitempty"`
}

// MCPLeftOutTool is a tool left out, with its schema error
// ("schema/properties/x must be object,boolean").
type MCPLeftOutTool struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// MCPAuthResult is the result of mcp.authenticate: the page the user
// opens to sign in and the loopback address the browser returns to.
type MCPAuthResult struct {
	Server       string        `json:"server"`
	AuthorizeURL string        `json:"authorize_url"`
	RedirectURI  string        `json:"redirect_uri"`
	State        MCPServerInfo `json:"state"`
}

// MCPListResult is the result of mcp.list.
type MCPListResult struct {
	ExtState
	Servers  []MCPServerInfo `json:"servers"`
	Problems []ExtProblem    `json:"problems"`
}

// MCPResourcesResult is the result of mcp.resources.
type MCPResourcesResult struct {
	ExtState
	Resources []MCPResourceInfo `json:"resources"`
}

// MCPResourceContent is one content item of a read resource (text or
// base64 blob).
type MCPResourceContent struct {
	URI      string `json:"uri"`
	MimeType string `json:"mime_type,omitempty"`
	Text     string `json:"text,omitempty"`
	Blob     string `json:"blob,omitempty"`
}

// MCPReadResourceResult is the result of mcp.read_resource.
type MCPReadResourceResult struct {
	Server   string               `json:"server"`
	URI      string               `json:"uri"`
	Contents []MCPResourceContent `json:"contents"`
}

// MCPApproveResult is the result of mcp.approve.
type MCPApproveResult struct {
	Server   string        `json:"server"`
	Approved bool          `json:"approved"`
	All      bool          `json:"all"`
	State    MCPServerInfo `json:"state"`
}

// PluginComponent is one thing a plugin provides.
type PluginComponent struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Path   string `json:"path,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// PluginHost is a network host a plugin references.
type PluginHost struct {
	Host     string   `json:"host"`
	Declared bool     `json:"declared"`
	Where    []string `json:"where"`
}

// PluginUninstallResult is the result of plugin.uninstall.
type PluginUninstallResult struct {
	Name  string `json:"name"`
	Scope string `json:"scope"`
	Dir   string `json:"dir"`
	// DataLeft is the plugin's data folder when the uninstall could not
	// delete it, and Warning the sentence to show for it.
	DataLeft string `json:"dataLeft,omitempty"`
	Warning  string `json:"warning,omitempty"`
}

// PluginInfo is one plugin with everything it provides.
type PluginInfo struct {
	Name string `json:"name"`
	// ID is Claude Code's plugin id: "<name>@<marketplace>" for a plugin
	// installed from a marketplace or loaded from a skills directory
	// ("<name>@skills-dir"), else the name. Marketplace is its second
	// part. plugin.enable, plugin.disable and plugin.uninstall take the
	// id as name for such a plugin.
	ID          string `json:"id,omitempty"`
	Marketplace string `json:"marketplace,omitempty"`
	// InstallPath is the cached copy of a marketplace plugin (Dir is the
	// folder it loads from, which is the marketplace's own folder for a
	// local marketplace).
	InstallPath string `json:"install_path,omitempty"`
	Version     string `json:"version,omitempty"`
	Description string `json:"description,omitempty"`
	// Scope is "user" or "project".
	Scope string `json:"scope"`
	Dir   string `json:"dir"`
	// Status is "enabled", "disabled", "changed" (enabled for content
	// that has since changed: not loaded until enabled again) or
	// "blocked" (enabled, but the managed plugin policy refuses it: not
	// loaded).
	Status string `json:"status"`
	// Policy is the managed policy's verdict for this plugin: "allowed"
	// or "blocked" (absent when no policy is in force). PolicyReason
	// explains a block and names the policy file.
	Policy       string `json:"policy,omitempty"`
	PolicyReason string `json:"policy_reason,omitempty"`
	// Digest is the current content digest; EnabledDigest the digest
	// that was enabled (absent when never enabled).
	Digest          string            `json:"digest"`
	EnabledDigest   string            `json:"enabled_digest,omitempty"`
	Components      []PluginComponent `json:"components"`
	Counts          map[string]int    `json:"counts"`
	Executables     []string          `json:"executables"`
	Hosts           []PluginHost      `json:"hosts"`
	UndeclaredHosts []string          `json:"undeclared_hosts"`
	Problems        []string          `json:"problems"`
	// UsageCount, LastUsedAt (unix ms) and LastUsedNumStartups are the
	// plugin's entry of pluginUsage in the global state file, as Claude
	// Code keeps it: seeded when the plugin is enabled (and for an
	// enabled plugin without one), counted when its skills, commands,
	// agents, hooks or MCP tools run (feature plugin_usage).
	UsageCount          int   `json:"usage_count,omitempty"`
	LastUsedAt          int64 `json:"last_used_at,omitempty"`
	LastUsedNumStartups int   `json:"last_used_num_startups,omitempty"`
	// Dependencies are the plugins this one declares it needs
	// (plugin.json "dependencies"); DependencyErrors say which are
	// missing, off or at a version outside the range (status
	// "unsatisfied": the plugin does not load).
	Dependencies     []PluginDependency      `json:"dependencies,omitempty"`
	DependencyErrors []PluginDependencyError `json:"dependency_errors,omitempty"`
	// Options: the plugin declares userConfig options; OptionServers
	// are its MCPB servers that declare user_config fields (feature
	// plugin_options: plugin.options.get/set).
	Options       bool     `json:"options,omitempty"`
	OptionServers []string `json:"option_servers,omitempty"`
}

// PluginOptionField is one option of plugin.options.get, in the
// declared order.
type PluginOptionField struct {
	Key         string   `json:"key"`
	Type        string   `json:"type"`
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Required    bool     `json:"required,omitempty"`
	Sensitive   bool     `json:"sensitive,omitempty"`
	Multiple    bool     `json:"multiple,omitempty"`
	Default     any      `json:"default,omitempty"`
	Min         *float64 `json:"min,omitempty"`
	Max         *float64 `json:"max,omitempty"`
	Options     []string `json:"options,omitempty"`
	// Value is the saved value as text ("" for a sensitive option);
	// Saved: a value is saved.
	Value string `json:"value"`
	Saved bool   `json:"saved,omitempty"`
}

// PluginOptions is the result of plugin.options.get and .set.
type PluginOptions struct {
	// Plugin is the id the options are saved under; Name the plugin's.
	Plugin string `json:"plugin"`
	Name   string `json:"name"`
	// Server is the MCPB server ("" = the plugin's own options).
	Server string              `json:"server,omitempty"`
	Fields []PluginOptionField `json:"fields"`
	// Missing are the required options without a value or a default.
	Missing []string `json:"missing"`
	// Warning: the credential store fell back to its file.
	Warning string `json:"warning,omitempty"`
}

// PluginDependency is one declared dependency of a plugin.
type PluginDependency struct {
	// ID is the plugin id the dependency resolves to.
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version,omitempty"`
	Marketplace string `json:"marketplace,omitempty"`
}

// PluginDependencyError is an unmet dependency: Type is
// "dependency-unsatisfied" (not installed, or off) or
// "dependency-version-unsatisfied".
type PluginDependencyError struct {
	Type       string `json:"type"`
	Dependency string `json:"dependency"`
	Message    string `json:"message"`
}

// PluginMarketplace is one marketplace of plugin.marketplace.list.
type PluginMarketplace struct {
	Name string `json:"name"`
	// Source is "github", "git", "url", "directory" or "file";
	// SourceLabel is Claude Code's text for it ("GitHub (owner/repo)").
	Source          string `json:"source"`
	SourceLabel     string `json:"source_label"`
	InstallLocation string `json:"install_location"`
	LastUpdated     string `json:"last_updated,omitempty"`
	Description     string `json:"description,omitempty"`
	// AutoUpdate: the marketplace is refreshed and its installed
	// plugins updated at start-up (feature plugin_auto_update).
	AutoUpdate bool `json:"auto_update,omitempty"`
	// Error is set when the catalog cannot be read.
	Error   string                 `json:"error,omitempty"`
	Plugins []PluginMarketplaceRow `json:"plugins"`
}

// PluginMarketplaceRow is one plugin a marketplace lists.
type PluginMarketplaceRow struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Version     string `json:"version,omitempty"`
	Category    string `json:"category,omitempty"`
	Author      string `json:"author,omitempty"`
	// Installed: the plugin is installed for this session's project;
	// Scope is the scope of that install.
	Installed bool   `json:"installed"`
	Scope     string `json:"scope,omitempty"`
}

// PluginMarketplaceListResult is the result of plugin.marketplace.list.
type PluginMarketplaceListResult struct {
	Marketplaces []PluginMarketplace `json:"marketplaces"`
	// AutoUpdated is the workspace's last start-up auto-update pass
	// that updated plugins, for a minute after it ended.
	AutoUpdated *PluginAutoUpdated `json:"auto_updated,omitempty"`
}

// PluginAutoUpdated tells what an auto-update pass updated (the
// extensions.reloaded event of reason "plugin_autoupdate" carries the
// same fields). Notice is Claude Code's text ("Plugin updated: <name>");
// Suffix its dim tail: " · reloaded for this session" when the update
// is in effect, " · Run /reload-plugins to apply" when it waits (the
// prompt-cache gate). ID tells one pass from another.
type PluginAutoUpdated struct {
	ID      string   `json:"id"`
	Plugins []string `json:"plugins"`
	Notice  string   `json:"notice"`
	Suffix  string   `json:"suffix"`
	Applied bool     `json:"applied"`
}

// PluginMarketplaceResult is the result of plugin.marketplace.add,
// .remove and .update. Message is Claude Code's line for the outcome.
type PluginMarketplaceResult struct {
	Name    string `json:"name,omitempty"`
	Scope   string `json:"scope,omitempty"`
	Message string `json:"message"`
	// Uninstalled are the plugins a removal uninstalled; Updated the
	// marketplaces an update refreshed.
	Uninstalled []string `json:"uninstalled,omitempty"`
	Updated     []string `json:"updated,omitempty"`
}

// PluginInstallResult is the result of plugin.install and
// plugin.update. Message is Claude Code's line for the outcome.
type PluginInstallResult struct {
	ID      string `json:"id"`
	Scope   string `json:"scope"`
	Version string `json:"version,omitempty"`
	// Already: the plugin was installed (install) or at the latest
	// version (update).
	Already    bool   `json:"already,omitempty"`
	OldVersion string `json:"old_version,omitempty"`
	Dir        string `json:"dir,omitempty"`
	Message    string `json:"message"`
	// Dependencies are the plugin's dependencies installed or turned on
	// with it; Unresolved those left out while non-essential traffic is
	// off (plugin_dependencies).
	Dependencies []string `json:"dependencies,omitempty"`
	Unresolved   []string `json:"unresolved,omitempty"`
}

// PluginListResult is the result of plugin.list.
type PluginListResult struct {
	Workspace string       `json:"workspace,omitempty"`
	Trusted   bool         `json:"trusted"`
	Plugins   []PluginInfo `json:"plugins"`
	Problems  []ExtProblem `json:"problems"`
	// Policy is the managed plugin policy (absent when none is in force).
	Policy *PluginPolicy `json:"policy,omitempty"`
	// Marketplaces are the configured marketplaces with the plugins
	// they list (the /plugin Discover and Marketplaces tabs).
	Marketplaces []PluginMarketplace `json:"marketplaces,omitempty"`
	// NumStartups is the terminal client's start count (numStartups of
	// the global state file), against which LastUsedNumStartups is
	// measured (feature plugin_usage).
	NumStartups int `json:"num_startups,omitempty"`
	// TrustMessage is the managed setting pluginTrustMessage: text to
	// append to the plugin trust warning shown before an installation
	// (feature plugin_trust_message).
	TrustMessage string `json:"trust_message,omitempty"`
}

// PluginPolicy is the managed plugin policy (EXT-14): an administrator's
// allow-list and block-list of plugins.
type PluginPolicy struct {
	// Source is the policy file.
	Source string `json:"source"`
	// AllowList is true when only the Allowed plugins may be enabled.
	AllowList bool `json:"allow_list"`
	// Allowed entries are "name" or "name@digest".
	Allowed []string `json:"allowed"`
	Blocked []string `json:"blocked"`
	// Error is set when the file cannot be used (then nothing is allowed).
	Error string `json:"error,omitempty"`
}

// PluginValidateResult is the result of plugin.validate.
type PluginValidateResult struct {
	Path            string            `json:"path"`
	Valid           bool              `json:"valid"`
	Name            string            `json:"name,omitempty"`
	Version         string            `json:"version,omitempty"`
	Description     string            `json:"description,omitempty"`
	Digest          string            `json:"digest,omitempty"`
	Components      []PluginComponent `json:"components"`
	Counts          map[string]int    `json:"counts"`
	Executables     []string          `json:"executables"`
	Hosts           []PluginHost      `json:"hosts"`
	UndeclaredHosts []string          `json:"undeclared_hosts"`
	Errors          []string          `json:"errors"`
	Warnings        []string          `json:"warnings"`
	// Text is the report as Claude Code 2.1.353's `plugin validate`
	// prints it, for clients to show as it is.
	Text string `json:"text,omitempty"`
}
