package client

import (
	"context"
	"strings"
)

// Extensions: custom commands, skills, hooks, MCP servers and plugins
// (docs/protocol/extensions.md). Feature strings: custom_commands,
// skills, hooks, mcp, mcp_prompts, mcp_resources, plugins,
// extensions_reload.

// ExtensionProblem is a file that could not be loaded, or was shadowed.
type ExtensionProblem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// ExtensionState says what a session loads: Off when extensions are
// switched off for the session (config extensions=off) or the daemon;
// Trusted when the workspace is trusted (project extensions load).
type ExtensionState struct {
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

// CommandInfo is one invocable slash command. Name is the only name: the
// menu shows it, completion inserts it and CommandsRender takes it.
type CommandInfo struct {
	Name string `json:"name"`
	// Kind is "command", "skill" or "mcp_prompt".
	Kind         string `json:"kind"`
	Description  string `json:"description,omitempty"`
	ArgumentHint string `json:"argument_hint,omitempty"`
	// Scope is "user", "project", "mcp" or "bundled"; Source ".sxh",
	// ".claude", "user", "plugin:<name>", "mcp:<server>" or "bundled".
	Scope        string           `json:"scope"`
	Source       string           `json:"source"`
	Path         string           `json:"path,omitempty"`
	Plugin       string           `json:"plugin,omitempty"`
	Server       string           `json:"server,omitempty"`
	Arguments    []PromptArgument `json:"arguments,omitempty"`
	AllowedTools []string         `json:"allowed_tools,omitempty"`
	Model        string           `json:"model,omitempty"`
	// Aliases are other names the command answers to (a bundled skill:
	// /review is /code-review); MenuDescription is the menu's line.
	Aliases         []string `json:"aliases,omitempty"`
	MenuDescription string   `json:"menu_description,omitempty"`
	// Unlisted: runs as /name but belongs in no list or menu (bare mode).
	Unlisted bool `json:"unlisted,omitempty"`
}

// CommandList is the result of commands.list.
type CommandList struct {
	ExtensionState
	Commands []CommandInfo      `json:"commands"`
	Problems []ExtensionProblem `json:"problems"`
	// ModelOnly names the skills only the model may invoke.
	ModelOnly []CommandInfo `json:"model_only,omitempty"`
	// Disabled names the skills that skillOverrides turns off ("off"),
	// with their other names: typed as /name they get Claude Code's
	// 'Skill "<name>" is disabled via skillOverrides. …' answer and no
	// turn (feature disabled_skills).
	Disabled []CommandInfo `json:"disabled,omitempty"`
}

// RenderedCommand is the result of commands.render: the prompt to
// submit, plus the frontmatter's model and allowed tools.
type RenderedCommand struct {
	Name         string   `json:"name"`
	Kind         string   `json:"kind"`
	Prompt       string   `json:"prompt"`
	AllowedTools []string `json:"allowed_tools,omitempty"`
	Model        string   `json:"model,omitempty"`
	// Effort is the skill's effort; submit the turn with it.
	Effort string `json:"effort,omitempty"`
	// Fork is true for a "context: fork" skill rendered with RunShell:
	// Prompt is empty, run it with SkillsRun. Agent is its subagent type.
	Fork  bool   `json:"fork,omitempty"`
	Agent string `json:"agent,omitempty"`
	// ShellExpansion is true when the template contains !`cmd` or a
	// "```!" block. They are left as written unless the command was
	// rendered with RunShell; ShellRan then lists the commands that ran.
	ShellExpansion bool             `json:"shell_expansion,omitempty"`
	ShellRan       []ShellExpansion `json:"shell_ran,omitempty"`
	// Notice is what to show the user under the command line; pass it
	// on with SubmitCommand.Notice, or with the record of a forked run.
	Notice string `json:"notice,omitempty"`
	// With RenderOptions.Stack, when the arguments started with more
	// commands: those commands, the trailing arguments all of them got,
	// and what to tell the user.
	Stacked       []RenderedCommand `json:"stacked,omitempty"`
	Arguments     string            `json:"arguments,omitempty"`
	StackWarnings []string          `json:"stack_warnings,omitempty"`
	// AllowedToolsIgnored is set when the command declares allowed-tools
	// that the session does not apply (managed setting
	// allowManagedPermissionRulesOnly; daemon feature
	// allowed_tools_ignored). AllowedTools is then empty.
	AllowedToolsIgnored *AllowedToolsIgnored `json:"allowed_tools_ignored,omitempty"`
}

// AllowedToolsIgnored names the allowed-tools a session does not apply:
// From is the command ("/name (project)"), Reason "managed_rules_only".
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

// RenderOptions are the options of CommandsRenderWith.
type RenderOptions struct {
	// RunShell runs the template's shell expansions as Bash
	// calls of the session, under its permission rules: the call waits
	// for an approval when one is needed and fails when a command is
	// denied or fails.
	RunShell bool
	// Invocation renders the prompt of a command turn (feature
	// command_invocation): submit it with TurnSubmitWith and
	// SubmitOptions.Command, which keeps "/name args" in the
	// conversation instead of the prompt.
	Invocation bool
	// Stack expands the commands stacked at the start of the arguments
	// ("/a /b text", feature command_stack): RenderedCommand.Stacked,
	// Arguments and StackWarnings.
	Stack bool
}

// SkillRun is the result of SkillsRun.
type SkillRun struct {
	Name           string           `json:"name"`
	Agent          string           `json:"agent,omitempty"`
	ChildSessionID string           `json:"child_session_id"`
	ChildTurnID    string           `json:"child_turn_id"`
	ShellRan       []ShellExpansion `json:"shell_ran,omitempty"`
	// Result is the skill's output when it ran in the foreground
	// (background tasks disabled).
	Result string `json:"result,omitempty"`
}

// SkillInfo is one skill.
type SkillInfo struct {
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	WhenToUse       string   `json:"when_to_use,omitempty"`
	Compatibility   string   `json:"compatibility,omitempty"`
	ArgumentHint    string   `json:"argument_hint,omitempty"`
	AllowedTools    []string `json:"allowed_tools,omitempty"`
	Model           string   `json:"model,omitempty"`
	Effort          string   `json:"effort,omitempty"`
	Context         string   `json:"context,omitempty"`
	Agent           string   `json:"agent,omitempty"`
	Paths           []string `json:"paths,omitempty"`
	Active          bool     `json:"active"`
	Scope           string   `json:"scope"`
	Source          string   `json:"source"`
	Plugin          string   `json:"plugin,omitempty"`
	Path            string   `json:"path"`
	Dir             string   `json:"dir"`
	ModelInvocable  bool     `json:"model_invocable"`
	UserInvocable   bool     `json:"user_invocable"`
	EstimatedTokens int      `json:"estimated_tokens"`
	// UsageCount and LastUsedAt (Unix milliseconds) are the skill's runs
	// on this machine (feature skill_usage).
	UsageCount int    `json:"usage_count"`
	LastUsedAt int64  `json:"last_used_at,omitempty"`
	Override   string `json:"override,omitempty"`
	// MenuDescription and Aliases: a bundled skill's (feature
	// bundled_skills).
	MenuDescription string   `json:"menu_description,omitempty"`
	Aliases         []string `json:"aliases,omitempty"`
}

// SkillList is the result of skills.list.
type SkillList struct {
	ExtensionState
	Skills   []SkillInfo        `json:"skills"`
	Problems []ExtensionProblem `json:"problems"`
	// Commands are the commands of the user's and the project's command
	// folders (feature command_overrides): listed with the skills in
	// /skills and /plugin, switched by skillOverrides.
	Commands []SkillInfo `json:"commands,omitempty"`
}

// HookInfo is one hook that applies to a session.
type HookInfo struct {
	Event     string `json:"event"`
	Matcher   string `json:"matcher"`
	Command   string `json:"command"`
	TimeoutMS int64  `json:"timeout_ms"`
	Scope     string `json:"scope"` // local | project | user | managed | enterprise | dynamic | plugin
	Source    string `json:"source"`
	// Type and StatusMessage: feature hooks_state.
	Type          string `json:"type,omitempty"`
	StatusMessage string `json:"status_message,omitempty"`
}

// HookList is the result of hooks.list.
type HookList struct {
	ExtensionState
	Hooks    []HookInfo         `json:"hooks"`
	Events   []string           `json:"events"`
	Problems []ExtensionProblem `json:"problems"`
	// Disabled ("settings", "managed"), ManagedOnly and Configured:
	// feature hooks_state.
	Disabled    string `json:"disabled,omitempty"`
	ManagedOnly bool   `json:"managed_only,omitempty"`
	Configured  int    `json:"configured"`
}

// ExtensionCounts counts what a workspace loads.
type ExtensionCounts struct {
	Commands     int `json:"commands"`
	Skills       int `json:"skills"`
	Hooks        int `json:"hooks"`
	MCPServers   int `json:"mcp_servers"`
	Plugins      int `json:"plugins"`
	Agents       int `json:"agents"`
	OutputStyles int `json:"output_styles"`
	Themes       int `json:"themes"`
	Problems     int `json:"problems"`
}

// ExtensionReload is the result of extensions.reload.
type ExtensionReload struct {
	ExtensionState
	Counts   ExtensionCounts    `json:"counts"`
	Problems []ExtensionProblem `json:"problems"`
}

// ExtensionPreviewEntry is one project-scope extension of a workspace.
type ExtensionPreviewEntry struct {
	Kind   string `json:"kind"` // command | skill | hook | mcp_server | plugin
	Name   string `json:"name"`
	Path   string `json:"path,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// ExtensionPreview is the result of extensions.preview.
type ExtensionPreview struct {
	Workspace string                  `json:"workspace"`
	Trusted   bool                    `json:"trusted"`
	Entries   []ExtensionPreviewEntry `json:"entries"`
	RunsCode  bool                    `json:"runs_code"`
	Problems  []ExtensionProblem      `json:"problems"`
}

// MCPTool is one tool of an MCP server; ToolName is the sxh tool name
// (mcp__<server>__<tool>).
type MCPTool struct {
	Name         string `json:"name"`
	ToolName     string `json:"tool_name"`
	Title        string `json:"title,omitempty"`
	Description  string `json:"description,omitempty"`
	ReadOnlyHint bool   `json:"read_only_hint,omitempty"`
}

// MCPPrompt is one prompt of an MCP server; Command is its slash command
// name (mcp__<server>__<prompt>).
type MCPPrompt struct {
	Name        string           `json:"name"`
	Command     string           `json:"command"`
	Title       string           `json:"title,omitempty"`
	Description string           `json:"description,omitempty"`
	Arguments   []PromptArgument `json:"arguments,omitempty"`
}

// MCPResource is one resource of an MCP server; Mention is the
// "@<server>:<uri>" text a client inserts.
type MCPResource struct {
	Server      string `json:"server"`
	URI         string `json:"uri"`
	Name        string `json:"name,omitempty"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mime_type,omitempty"`
	Mention     string `json:"mention"`
}

// MCPServer is one MCP server of a session's workspace.
type MCPServer struct {
	Name      string `json:"name"`
	Scope     string `json:"scope"` // local | project | user | managed | enterprise | dynamic | plugin
	Source    string `json:"source"`
	Plugin    string `json:"plugin,omitempty"`
	Transport string `json:"transport"` // stdio | http | sse | ws
	Summary   string `json:"summary"`
	// Status: idle, connecting, connected, failed, needs_auth,
	// pending_approval, denied or disabled.
	Status  string `json:"status"`
	Enabled bool   `json:"enabled"`
	// Approval: approved, pending, denied or not_required.
	Approval      string        `json:"approval"`
	Error         string        `json:"error,omitempty"`
	ServerName    string        `json:"server_name,omitempty"`
	ServerVersion string        `json:"server_version,omitempty"`
	Instructions  string        `json:"instructions,omitempty"`
	Tools         []MCPTool     `json:"tools"`
	Prompts       []MCPPrompt   `json:"prompts"`
	Resources     []MCPResource `json:"resources"`
	Restarts      int           `json:"restarts"`
	NextRetryAt   string        `json:"next_retry_at,omitempty"`
	// RetryingAfter: the daemon is trying the failed server again on
	// its own (status "connecting"); the error it retries after.
	RetryingAfter string `json:"retrying_after,omitempty"`
	// ToolsError: the connected server's tools/list was invalid (no
	// tools; Claude Code's "couldn't load tools").
	ToolsError string `json:"tools_error,omitempty"`
	// ToolsLeftOut: tools not given to the model (schema error).
	ToolsLeftOut []MCPLeftOutTool `json:"tools_left_out,omitempty"`
	// Auth (remote servers): none, needs_auth, signing_in (AuthURL is
	// the page to open) or authenticated; AuthError is the last failed
	// sign-in.
	Auth      string `json:"auth,omitempty"`
	AuthURL   string `json:"auth_url,omitempty"`
	AuthError string `json:"auth_error,omitempty"`
}

// MCPAuthStart is the result of mcp.authenticate.
type MCPAuthStart struct {
	Server       string    `json:"server"`
	AuthorizeURL string    `json:"authorize_url"`
	RedirectURI  string    `json:"redirect_uri"`
	State        MCPServer `json:"state"`
}

// MCPServerList is the result of mcp.list.
type MCPServerList struct {
	ExtensionState
	Servers  []MCPServer        `json:"servers"`
	Problems []ExtensionProblem `json:"problems"`
}

// MCPResourceList is the result of mcp.resources.
type MCPResourceList struct {
	ExtensionState
	Resources []MCPResource `json:"resources"`
}

// MCPResourceContent is one content item of a resource (Blob is base64).
type MCPResourceContent struct {
	URI      string `json:"uri"`
	MimeType string `json:"mime_type,omitempty"`
	Text     string `json:"text,omitempty"`
	Blob     string `json:"blob,omitempty"`
}

// MCPResourceRead is the result of mcp.read_resource.
type MCPResourceRead struct {
	Server   string               `json:"server"`
	URI      string               `json:"uri"`
	Contents []MCPResourceContent `json:"contents"`
}

// MCPApproval is the result of mcp.approve.
type MCPApproval struct {
	Server   string    `json:"server"`
	Approved bool      `json:"approved"`
	All      bool      `json:"all"`
	State    MCPServer `json:"state"`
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

// Plugin is one plugin with every component it provides.
type Plugin struct {
	Name string `json:"name"`
	// ID is "<name>@<marketplace>" for a plugin installed from a
	// marketplace or loaded from a skills directory (skills-dir);
	// InstallPath is the cached copy of a marketplace plugin.
	ID          string `json:"id,omitempty"`
	Marketplace string `json:"marketplace,omitempty"`
	InstallPath string `json:"install_path,omitempty"`
	Version     string `json:"version,omitempty"`
	Description string `json:"description,omitempty"`
	Scope       string `json:"scope"` // user | project
	Dir         string `json:"dir"`
	// Status: enabled, disabled, or changed (enabled for content that has
	// changed since; not loaded until enabled again).
	// "blocked": enabled, but refused by the managed plugin policy.
	Status string `json:"status"`
	// Policy is "allowed" or "blocked" when a managed plugin policy is
	// in force; PolicyReason explains a block.
	Policy          string            `json:"policy,omitempty"`
	PolicyReason    string            `json:"policy_reason,omitempty"`
	Digest          string            `json:"digest"`
	EnabledDigest   string            `json:"enabled_digest,omitempty"`
	Components      []PluginComponent `json:"components"`
	Counts          map[string]int    `json:"counts"`
	Executables     []string          `json:"executables"`
	Hosts           []PluginHost      `json:"hosts"`
	UndeclaredHosts []string          `json:"undeclared_hosts"`
	Problems        []string          `json:"problems"`
	// Options: the plugin declares userConfig options; OptionServers its
	// MCPB servers with user_config fields (feature plugin_options).
	Options       bool     `json:"options,omitempty"`
	OptionServers []string `json:"option_servers,omitempty"`
}

// PluginPolicy is the managed plugin policy reported by plugin.list.
type PluginPolicy struct {
	Source    string   `json:"source"`
	AllowList bool     `json:"allow_list"`
	Allowed   []string `json:"allowed"`
	Blocked   []string `json:"blocked"`
	Error     string   `json:"error,omitempty"`
}

// PluginList is the result of plugin.list.
type PluginList struct {
	Workspace string             `json:"workspace,omitempty"`
	Trusted   bool               `json:"trusted"`
	Plugins   []Plugin           `json:"plugins"`
	Problems  []ExtensionProblem `json:"problems"`
	Policy    *PluginPolicy      `json:"policy,omitempty"`
}

// PluginReport is the result of plugin.validate.
type PluginReport struct {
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
	// Text is the report as Claude Code's `plugin validate` prints it.
	Text string `json:"text,omitempty"`
}

// PluginEnableOptions selects the plugin to enable. Scope is "user" or
// "project" (project needs SessionID of a trusted workspace). Digest, when
// set, must equal the plugin's current digest (the content reviewed).
type PluginEnableOptions struct {
	SessionID string `json:"session_id,omitempty"`
	Name      string `json:"name"`
	Scope     string `json:"scope"`
	Digest    string `json:"digest,omitempty"`
}

type sessionParam struct {
	SessionID string `json:"session_id"`
}

// CommandsList lists the slash commands of a session (custom commands,
// user-invocable skills, MCP prompts).
func (c *Client) CommandsList(ctx context.Context, sessionID string) (*CommandList, error) {
	var out CommandList
	if err := c.Do(ctx, "commands.list", sessionParam{sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CommandsRender renders a command into the prompt to submit (controller).
// arguments is the raw text after the command name.
func (c *Client) CommandsRender(ctx context.Context, sessionID, name, arguments string) (*RenderedCommand, error) {
	return c.CommandsRenderWith(ctx, sessionID, name, arguments, RenderOptions{})
}

// CommandsRenderWith is CommandsRender with options.
func (c *Client) CommandsRenderWith(ctx context.Context, sessionID, name, arguments string, o RenderOptions) (*RenderedCommand, error) {
	var out RenderedCommand
	params := map[string]any{"session_id": sessionID, "name": name, "arguments": arguments}
	if o.RunShell {
		params["run_shell"] = true
	}
	if o.Invocation {
		params["invocation"] = true
	}
	if o.Stack {
		params["stack"] = true
	}
	if err := c.Do(ctx, "commands.render", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SkillsRun runs a "context: fork" skill in a background subagent of
// the session (controller). The result arrives in the session as the
// subagent's completion notice.
func (c *Client) SkillsRun(ctx context.Context, sessionID, name, arguments string) (*SkillRun, error) {
	var out SkillRun
	err := c.Do(ctx, "skills.run", map[string]any{"session_id": sessionID, "name": name, "arguments": arguments}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// SkillsList lists the skills of a session.
func (c *Client) SkillsList(ctx context.Context, sessionID string) (*SkillList, error) {
	var out SkillList
	if err := c.Do(ctx, "skills.list", sessionParam{sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// HooksList lists the hooks that apply to a session.
func (c *Client) HooksList(ctx context.Context, sessionID string) (*HookList, error) {
	var out HookList
	if err := c.Do(ctx, "hooks.list", sessionParam{sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ExtensionsReload rescans the extension files of a session's workspace
// (controller).
func (c *Client) ExtensionsReload(ctx context.Context, sessionID string) (*ExtensionReload, error) {
	var out ExtensionReload
	if err := c.Do(ctx, "extensions.reload", sessionParam{sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ExtensionsPreview lists the project-scope extensions of a workspace
// without trusting it (for a trust dialog). Give a session id or an
// absolute workspace path.
func (c *Client) ExtensionsPreview(ctx context.Context, sessionID, workspacePath string) (*ExtensionPreview, error) {
	var out ExtensionPreview
	params := map[string]any{}
	if sessionID != "" {
		params["session_id"] = sessionID
	}
	if workspacePath != "" {
		params["workspace_path"] = workspacePath
	}
	if err := c.Do(ctx, "extensions.preview", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// MCPList lists the MCP servers of a session.
func (c *Client) MCPList(ctx context.Context, sessionID string) (*MCPServerList, error) {
	var out MCPServerList
	if err := c.Do(ctx, "mcp.list", sessionParam{sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// MCPRestart reconnects a server now (controller). A failed reconnect is
// reported in the returned state.
func (c *Client) MCPRestart(ctx context.Context, sessionID, name string) (*MCPServer, error) {
	var out MCPServer
	if err := c.Do(ctx, "mcp.restart", map[string]any{"session_id": sessionID, "name": name}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// MCPAuthenticate starts an OAuth sign-in for a remote server
// (approver). The user opens AuthorizeURL; the sign-in finishes in the
// background and is announced with mcp.status_changed.
func (c *Client) MCPAuthenticate(ctx context.Context, sessionID, name string) (*MCPAuthStart, error) {
	var out MCPAuthStart
	if err := c.Do(ctx, "mcp.authenticate", map[string]any{"session_id": sessionID, "name": name}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// MCPCompleteAuth finishes a sign-in with the URL the browser was
// redirected to (approver).
func (c *Client) MCPCompleteAuth(ctx context.Context, sessionID, name, callbackURL string) (*MCPServer, error) {
	var out MCPServer
	err := c.Do(ctx, "mcp.complete_auth", map[string]any{"session_id": sessionID, "name": name, "callback_url": callbackURL}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// MCPClearAuth forgets a server's stored OAuth grant (approver).
func (c *Client) MCPClearAuth(ctx context.Context, sessionID, name string) (*MCPServer, error) {
	var out MCPServer
	if err := c.Do(ctx, "mcp.clear_auth", map[string]any{"session_id": sessionID, "name": name}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// MCPApprove records the decision about a project MCP server (approver):
// approved=false is "continue without it"; all=true also approves every
// future server of the project.
func (c *Client) MCPApprove(ctx context.Context, sessionID, name string, approved, all bool) (*MCPApproval, error) {
	var out MCPApproval
	err := c.Do(ctx, "mcp.approve", map[string]any{"session_id": sessionID, "name": name, "approved": approved, "all": all}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// MCPSetEnabled switches a server on or off for the session's workspace
// (approver).
func (c *Client) MCPSetEnabled(ctx context.Context, sessionID, name string, enabled bool) (*MCPServer, error) {
	var out MCPServer
	err := c.Do(ctx, "mcp.set_enabled", map[string]any{"session_id": sessionID, "name": name, "enabled": enabled}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// MCPResources lists the resources of the session's connected servers
// (server "" = all).
func (c *Client) MCPResources(ctx context.Context, sessionID, server string) (*MCPResourceList, error) {
	var out MCPResourceList
	if err := c.Do(ctx, "mcp.resources", map[string]any{"session_id": sessionID, "server": server}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// MCPReadResource reads one resource (controller).
func (c *Client) MCPReadResource(ctx context.Context, sessionID, server, uri string) (*MCPResourceRead, error) {
	var out MCPResourceRead
	err := c.Do(ctx, "mcp.read_resource", map[string]any{"session_id": sessionID, "server": server, "uri": uri}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ParseMCPMention splits an "@<server>:<uri>" mention. Server names never
// contain ':', so the first ':' separates them.
func ParseMCPMention(s string) (server, uri string, ok bool) {
	s, found := strings.CutPrefix(s, "@")
	if !found {
		return "", "", false
	}
	server, uri, ok = strings.Cut(s, ":")
	if !ok || server == "" || uri == "" {
		return "", "", false
	}
	return server, uri, true
}

// PluginList lists the user plugins and, with a session id, the project
// plugins of its (trusted) workspace.
func (c *Client) PluginList(ctx context.Context, sessionID string) (*PluginList, error) {
	var out PluginList
	params := map[string]any{}
	if sessionID != "" {
		params["session_id"] = sessionID
	}
	if err := c.Do(ctx, "plugin.list", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PluginEnable enables a plugin for its scope (admin connection).
func (c *Client) PluginEnable(ctx context.Context, opts PluginEnableOptions) (*Plugin, error) {
	var out Plugin
	if err := c.Do(ctx, "plugin.enable", opts, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PluginDisable disables a plugin for its scope (admin connection).
func (c *Client) PluginDisable(ctx context.Context, sessionID, name, scope string) (*Plugin, error) {
	var out Plugin
	params := map[string]any{"name": name, "scope": scope}
	if sessionID != "" {
		params["session_id"] = sessionID
	}
	if err := c.Do(ctx, "plugin.disable", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PluginOptionField is one option of a plugin (plugin.options.get).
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
	Value       string   `json:"value"`
	Saved       bool     `json:"saved,omitempty"`
}

// PluginOptions are a plugin's options, or an MCPB server's (feature
// plugin_options).
type PluginOptions struct {
	Plugin  string              `json:"plugin"`
	Name    string              `json:"name"`
	Server  string              `json:"server,omitempty"`
	Fields  []PluginOptionField `json:"fields"`
	Missing []string            `json:"missing"`
	Warning string              `json:"warning,omitempty"`
}

// PluginOptionsGet reads a plugin's options (server "": its own; else an
// MCPB server's) with their saved values (admin connection).
func (c *Client) PluginOptionsGet(ctx context.Context, sessionID, plugin, server string) (*PluginOptions, error) {
	var out PluginOptions
	params := map[string]any{"plugin": plugin, "server": server}
	if sessionID != "" {
		params["session_id"] = sessionID
	}
	if err := c.Do(ctx, "plugin.options.get", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PluginOptionsSet saves a plugin's options: values by key (nil keeps a
// saved value, "" clears it).
func (c *Client) PluginOptionsSet(ctx context.Context, sessionID, plugin, server string, values map[string]*string) (*PluginOptions, error) {
	var out PluginOptions
	params := map[string]any{"plugin": plugin, "server": server, "values": values}
	if sessionID != "" {
		params["session_id"] = sessionID
	}
	if err := c.Do(ctx, "plugin.options.set", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PluginValidate inspects a plugin directory on the daemon host without
// enabling it (admin connection).
func (c *Client) PluginValidate(ctx context.Context, path string) (*PluginReport, error) {
	var out PluginReport
	if err := c.Do(ctx, "plugin.validate", map[string]any{"path": path}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// MCPLeftOutTool is a tool left out of the model's list, with the
// reason ("schema/properties/x must be object,boolean").
type MCPLeftOutTool struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}
