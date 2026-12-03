package config

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Extensions configures the on-disk extension scopes (custom commands,
// skills, plugins).
type Extensions struct {
	// UserDir is the user-scope extension directory holding commands/,
	// skills/ and plugins/. Empty selects $XDG_CONFIG_HOME/sxh (normally
	// ~/.config/sxh). Environment: SXH_EXTENSIONS_USER_DIR.
	UserDir string `json:"user_dir"`
	// Disabled turns every extension off daemon-wide (commands, skills,
	// hooks, MCP, plugins), like a session started with extensions=off.
	Disabled bool `json:"disabled"`
}

// HookEvents lists the supported hook event names in a stable order.
var HookEvents = []string{
	"PreToolUse", "PostToolUse", "UserPromptSubmit", "Stop",
	"SessionStart", "Notification", "PreCompact",
	"SessionEnd", "SubagentStart", "SubagentStop", "PostCompact",
	"InstructionsLoaded", "ConfigChange", "PermissionRequest",
}

// Hooks configures user-scope hooks: shell commands the daemon runs at
// fixed points of a session. Project-scope hooks come from
// <workspace>/.sxh/settings.json and load only for trusted workspaces.
type Hooks struct {
	PreToolUse       HookList `json:"PreToolUse,omitempty"`
	PostToolUse      HookList `json:"PostToolUse,omitempty"`
	UserPromptSubmit HookList `json:"UserPromptSubmit,omitempty"`
	Stop             HookList `json:"Stop,omitempty"`
	SessionStart     HookList `json:"SessionStart,omitempty"`
	Notification     HookList `json:"Notification,omitempty"`
	PreCompact       HookList `json:"PreCompact,omitempty"`

	SessionEnd         HookList `json:"SessionEnd,omitempty"`
	SubagentStart      HookList `json:"SubagentStart,omitempty"`
	SubagentStop       HookList `json:"SubagentStop,omitempty"`
	PostCompact        HookList `json:"PostCompact,omitempty"`
	InstructionsLoaded HookList `json:"InstructionsLoaded,omitempty"`
	ConfigChange       HookList `json:"ConfigChange,omitempty"`
	PermissionRequest  HookList `json:"PermissionRequest,omitempty"`
}

// ByEvent returns the configured hooks keyed by event name (events
// without hooks are absent).
func (h Hooks) ByEvent() map[string][]HookSpec {
	out := map[string][]HookSpec{}
	add := func(name string, l HookList) {
		if len(l) > 0 {
			out[name] = append([]HookSpec(nil), l...)
		}
	}
	add("PreToolUse", h.PreToolUse)
	add("PostToolUse", h.PostToolUse)
	add("UserPromptSubmit", h.UserPromptSubmit)
	add("Stop", h.Stop)
	add("SessionStart", h.SessionStart)
	add("Notification", h.Notification)
	add("PreCompact", h.PreCompact)
	add("SessionEnd", h.SessionEnd)
	add("SubagentStart", h.SubagentStart)
	add("SubagentStop", h.SubagentStop)
	add("PostCompact", h.PostCompact)
	add("InstructionsLoaded", h.InstructionsLoaded)
	add("ConfigChange", h.ConfigChange)
	add("PermissionRequest", h.PermissionRequest)
	return out
}

// HookSpec is one hook: a handler run when the event fires and the
// matcher selects the tool (or trigger). The handler types are Claude
// Code's: "command" (the default: a shell command), "http" (POST the
// input to a URL), "prompt" (a one-call model check), "agent" (a
// verifier subagent) and "mcp_tool" (a tool of a configured MCP server).
type HookSpec struct {
	// Matcher selects tool names: "" or "*" matches everything;
	// alternatives are separated by "|"; each alternative is a glob
	// ("mcp__*", "write_file|edit_file").
	Matcher string `json:"matcher,omitempty"`
	// Type is the handler type ("" = "command").
	Type string `json:"type,omitempty"`
	// Command runs with "sh -c" in the workspace directory (type
	// command). With Args it is an executable spawned directly with
	// those arguments, no shell.
	Command string   `json:"command,omitempty"`
	Args    []string `json:"args,omitempty"`
	// Shell is "bash" (default "sh -c") or "powershell" (pwsh).
	Shell string `json:"shell,omitempty"`
	// Timeout bounds the handler (default 60s; 30s for prompt hooks).
	// JSON: a number of seconds or a duration string ("5s").
	Timeout Duration `json:"timeout,omitempty"`
	// StatusMessage replaces the default activity-line text shown while
	// the hook runs ("running <Event> hooks").
	StatusMessage string `json:"statusMessage,omitempty"`
	// If is one permission-rule string ("Bash(git *)"): the hook runs
	// only for tool calls it matches (tool events only).
	If string `json:"if,omitempty"`
	// OnFailure is "continue" (default) or "block": whether a hook that
	// fails (cannot start, times out, exits with a code other than 0 or
	// 2, answers invalid JSON, a failed request or call) blocks the
	// action its event guards. Any other value reads as "block".
	OnFailure string `json:"onFailure,omitempty"`
	// Once is accepted for compatibility (Claude Code honours it only
	// in skill frontmatter).
	Once bool `json:"once,omitempty"`
	// Async runs a command hook in the background: it cannot block; its
	// additionalContext or systemMessage reaches the model at the next
	// turn. AsyncRewake implies Async and, on exit code 2, starts a turn
	// with the hook's output (RewakeMessage replaces the prefix,
	// RewakeSummary the one-line summary).
	Async         bool   `json:"async,omitempty"`
	AsyncRewake   bool   `json:"asyncRewake,omitempty"`
	RewakeMessage string `json:"rewakeMessage,omitempty"`
	RewakeSummary string `json:"rewakeSummary,omitempty"`
	// URL receives the hook input as a JSON POST (type http). Headers
	// may reference $VAR or ${VAR} for the names in AllowedEnvVars only.
	URL            string            `json:"url,omitempty"`
	Headers        map[string]string `json:"headers,omitempty"`
	AllowedEnvVars []string          `json:"allowedEnvVars,omitempty"`
	// Prompt is the check of a prompt or agent hook; $ARGUMENTS stands
	// for the hook input JSON. Model overrides the session's model.
	Prompt string `json:"prompt,omitempty"`
	Model  string `json:"model,omitempty"`
	// ContinueOnBlock lets the turn go on when a prompt hook answers
	// ok: false on an event whose block would otherwise end the turn.
	ContinueOnBlock bool `json:"continueOnBlock,omitempty"`
	// Server and Tool name the MCP tool of an mcp_tool hook; Input holds
	// its arguments (string values interpolate ${path} from the input).
	Server string         `json:"server,omitempty"`
	Tool   string         `json:"tool,omitempty"`
	Input  map[string]any `json:"input,omitempty"`
}

// Hook handler types.
const (
	HookTypeCommand = "command"
	HookTypeHTTP    = "http"
	HookTypePrompt  = "prompt"
	HookTypeAgent   = "agent"
	HookTypeMCPTool = "mcp_tool"
)

// HookTypes lists the handler types.
var HookTypes = []string{HookTypeCommand, HookTypeHTTP, HookTypePrompt, HookTypeAgent, HookTypeMCPTool}

// EffectiveType is the handler type ("command" when unset).
func (h HookSpec) EffectiveType() string {
	if h.Type == "" {
		return HookTypeCommand
	}
	return h.Type
}

// MaxHookTimeout bounds a hook's timeout.
const MaxHookTimeout = 10 * time.Minute

// UnmarshalJSON decodes a hook, reading a numeric timeout as seconds.
// Claude Code's internal keys (cloud, holdsTools) are accepted and
// ignored.
func (h *HookSpec) UnmarshalJSON(b []byte) error {
	var raw struct {
		Matcher         string            `json:"matcher"`
		Type            string            `json:"type"`
		Command         string            `json:"command"`
		Args            []string          `json:"args"`
		Shell           string            `json:"shell"`
		Timeout         json.RawMessage   `json:"timeout"`
		Status          string            `json:"statusMessage"`
		If              string            `json:"if"`
		OnFailure       string            `json:"onFailure"`
		Once            bool              `json:"once"`
		Async           bool              `json:"async"`
		AsyncRewake     bool              `json:"asyncRewake"`
		RewakeMessage   string            `json:"rewakeMessage"`
		RewakeSummary   string            `json:"rewakeSummary"`
		URL             string            `json:"url"`
		Headers         map[string]string `json:"headers"`
		AllowedEnvVars  []string          `json:"allowedEnvVars"`
		Prompt          string            `json:"prompt"`
		Model           string            `json:"model"`
		ContinueOnBlock bool              `json:"continueOnBlock"`
		Server          string            `json:"server"`
		Tool            string            `json:"tool"`
		Input           map[string]any    `json:"input"`
		Cloud           json.RawMessage   `json:"cloud"`
		HoldsTools      json.RawMessage   `json:"holdsTools"`
	}
	if err := strictUnmarshal(b, &raw); err != nil {
		return err
	}
	known := raw.Type == ""
	for _, t := range HookTypes {
		known = known || raw.Type == t
	}
	if !known {
		return fmt.Errorf("unknown hook type %q (supported: %s)", raw.Type, strings.Join(HookTypes, ", "))
	}
	d, err := parseHookTimeout(raw.Timeout)
	if err != nil {
		return err
	}
	*h = HookSpec{
		Matcher: raw.Matcher, Type: raw.Type, Command: raw.Command, Args: raw.Args, Shell: raw.Shell,
		Timeout: d, StatusMessage: raw.Status, If: raw.If, OnFailure: raw.OnFailure, Once: raw.Once,
		Async: raw.Async || raw.AsyncRewake, AsyncRewake: raw.AsyncRewake,
		RewakeMessage: raw.RewakeMessage, RewakeSummary: raw.RewakeSummary,
		URL: raw.URL, Headers: raw.Headers, AllowedEnvVars: raw.AllowedEnvVars,
		Prompt: raw.Prompt, Model: raw.Model, ContinueOnBlock: raw.ContinueOnBlock,
		Server: raw.Server, Tool: raw.Tool, Input: raw.Input,
	}
	return nil
}

func parseHookTimeout(raw json.RawMessage) (Duration, error) {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 0, nil
	}
	var secs float64
	if err := json.Unmarshal(raw, &secs); err == nil {
		return Duration(time.Duration(secs * float64(time.Second))), nil
	}
	var str string
	if err := json.Unmarshal(raw, &str); err != nil {
		return 0, fmt.Errorf("hook timeout must be seconds or a duration string")
	}
	d, err := time.ParseDuration(str)
	if err != nil {
		return 0, fmt.Errorf("hook timeout %q: %w", str, err)
	}
	return Duration(d), nil
}

// HookList is a list of hooks. Besides the flat sxh shape
// [{matcher, command, timeout}] it accepts the Claude Code shape
// [{matcher, hooks: [{type: "command", command, timeout}]}], which is
// flattened.
type HookList []HookSpec

// UnmarshalJSON implements the two accepted shapes.
func (l *HookList) UnmarshalJSON(b []byte) error {
	var entries []json.RawMessage
	if err := json.Unmarshal(b, &entries); err != nil {
		return fmt.Errorf("hooks must be a list: %w", err)
	}
	out := HookList{}
	for i, e := range entries {
		var probe struct {
			Matcher string            `json:"matcher"`
			Hooks   []json.RawMessage `json:"hooks"`
		}
		if err := json.Unmarshal(e, &probe); err != nil {
			return fmt.Errorf("hook %d: %w", i, err)
		}
		if probe.Hooks == nil {
			var h HookSpec
			if err := json.Unmarshal(e, &h); err != nil {
				return fmt.Errorf("hook %d: %w", i, err)
			}
			out = append(out, h)
			continue
		}
		for j, raw := range probe.Hooks {
			var h HookSpec
			if err := json.Unmarshal(raw, &h); err != nil {
				return fmt.Errorf("hook %d.%d: %w", i, j, err)
			}
			h.Matcher = probe.Matcher
			out = append(out, h)
		}
	}
	*l = out
	return nil
}

func strictUnmarshal(b []byte, dst any) error {
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

// ValidateHooks checks hook lists keyed by event name.
func ValidateHooks(byEvent map[string][]HookSpec) error {
	known := map[string]bool{}
	for _, e := range HookEvents {
		known[e] = true
	}
	for ev, list := range byEvent {
		if !known[ev] {
			return fmt.Errorf("unknown hook event %q (supported: %s)", ev, strings.Join(HookEvents, ", "))
		}
		for i, h := range list {
			if err := validateHookHandler(h); err != nil {
				return fmt.Errorf("%s[%d]: %w", ev, i, err)
			}
			if len(h.StatusMessage) > 200 {
				return fmt.Errorf("%s[%d]: statusMessage is longer than 200 bytes", ev, i)
			}
			if h.Timeout < 0 || h.Timeout.D() > MaxHookTimeout {
				return fmt.Errorf("%s[%d]: timeout must be between 0 and %s", ev, i, MaxHookTimeout)
			}
		}
	}
	return nil
}

// validateHookHandler checks the fields a handler type requires.
func validateHookHandler(h HookSpec) error {
	switch h.EffectiveType() {
	case HookTypeCommand:
		if strings.TrimSpace(h.Command) == "" {
			return fmt.Errorf("command is required")
		}
		switch h.Shell {
		case "", "bash", "powershell":
		default:
			return fmt.Errorf("shell must be \"bash\" or \"powershell\"")
		}
	case HookTypeHTTP:
		u, err := url.Parse(h.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("url must be an http or https URL")
		}
	case HookTypePrompt, HookTypeAgent:
		if strings.TrimSpace(h.Prompt) == "" {
			return fmt.Errorf("prompt is required")
		}
	case HookTypeMCPTool:
		if strings.TrimSpace(h.Server) == "" || strings.TrimSpace(h.Tool) == "" {
			return fmt.Errorf("server and tool are required")
		}
	}
	// async on another type is ignored, as in Claude Code (whose schema
	// has the key on command hooks only).
	return nil
}

// MCP configures Model Context Protocol servers (user scope). Project
// servers come from <workspace>/.mcp.json, load only for trusted
// workspaces and need a per-server approval (mcp.approve).
type MCP struct {
	Servers map[string]MCPServer `json:"servers,omitempty"`
	// StartupTimeout bounds connect + initialize + listing (default 15s).
	StartupTimeout Duration `json:"startup_timeout,omitempty"`
	// CallTimeout bounds one tools/call, prompts/get or resources/read
	// (default 120s).
	CallTimeout Duration `json:"call_timeout,omitempty"`
	// ToolSearch defers MCP tool definitions behind the ToolSearch tool
	// (Claude Code's ENABLE_TOOL_SEARCH): "auto" (the default: only when
	// the MCP tool definitions take 10% of the model's context window or
	// more), "auto:N" (N percent), "true" (always) or "false" (never).
	ToolSearch string `json:"tool_search,omitempty"`
	// AutoBackground moves an MCP tool call that is still running after
	// this delay to the background as an MCP task (default "2m"; "off"
	// or "0" disables it).
	AutoBackground string `json:"auto_background,omitempty"`
	// BackgroundTimeout bounds a call moved to the background (default
	// 30m, never less than CallTimeout).
	BackgroundTimeout Duration `json:"background_timeout,omitempty"`
	// Channels lists the MCP servers whose channel messages
	// (notifications/claude/channel, Claude Code's --channels) are
	// delivered to the sessions of their workspace.
	Channels []string `json:"channels,omitempty"`
}

// DefaultMCPAutoBackground is the delay after which a running MCP tool
// call moves to the background (Claude Code: 120 s).
const DefaultMCPAutoBackground = 2 * time.Minute

// DefaultMCPBackgroundTimeout bounds a backgrounded MCP call.
const DefaultMCPBackgroundTimeout = 30 * time.Minute

// AutoBackgroundDelay returns the auto-background delay (0 = off).
func (m MCP) AutoBackgroundDelay() time.Duration {
	switch strings.TrimSpace(m.AutoBackground) {
	case "":
		return DefaultMCPAutoBackground
	case "off", "false", "0":
		return 0
	}
	d, err := time.ParseDuration(strings.TrimSpace(m.AutoBackground))
	if err != nil || d < 0 {
		return DefaultMCPAutoBackground
	}
	return d
}

// ToolSearchMode parses ToolSearch: mode "off", "on" or "auto" with the
// auto threshold in percent of the context window (default 10).
func (m MCP) ToolSearchMode() (mode string, percent int, err error) {
	v := strings.ToLower(strings.TrimSpace(m.ToolSearch))
	switch v {
	case "", "auto":
		return "auto", 10, nil
	case "true", "on", "1", "force":
		return "on", 0, nil
	case "false", "off", "0":
		return "off", 0, nil
	}
	if n, ok := strings.CutPrefix(v, "auto:"); ok {
		p, perr := strconv.Atoi(n)
		if perr != nil {
			return "auto", 10, fmt.Errorf("invalid tool_search value %q: expected auto:N where N is a number", m.ToolSearch)
		}
		switch {
		case p <= 0:
			return "on", 0, nil
		case p >= 100:
			return "off", 0, nil
		}
		return "auto", p, nil
	}
	return "auto", 10, fmt.Errorf("invalid tool_search value %q: expected auto, auto:N, true or false", m.ToolSearch)
}

// MCPServer is one server: a stdio process (command) or a streamable
// HTTP endpoint (url). Exactly one of Command and URL is set.
type MCPServer struct {
	// Type is optional: "stdio", "http" ("streamable-http" is
	// accepted) or "sse" (the legacy HTTP+SSE transport).
	Type    string            `json:"type,omitempty"`
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	// Cwd is the process directory (default: the session workspace).
	Cwd      string            `json:"cwd,omitempty"`
	URL      string            `json:"url,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
	Disabled bool              `json:"disabled,omitempty"`
	// OAuth configures sign-in to a remote server (optional: servers
	// that support dynamic client registration need nothing).
	OAuth *MCPOAuth `json:"oauth,omitempty"`
}

// MCPOAuth is a remote server's OAuth client settings (Claude Code's
// "oauth" key).
type MCPOAuth struct {
	// ClientID is a pre-registered client (skips dynamic registration).
	ClientID string `json:"clientId,omitempty"`
	// CallbackPort fixes the loopback redirect port the client was
	// registered with (0: any free port).
	CallbackPort int `json:"callbackPort,omitempty"`
	// Scope overrides the scopes requested.
	Scope string `json:"scope,omitempty"`
}

// IsHTTP reports whether the server is remote (streamable HTTP or SSE).
func (s MCPServer) IsHTTP() bool { return s.URL != "" }

// IsSSE reports whether the server uses the legacy HTTP+SSE transport.
func (s MCPServer) IsSSE() bool { return s.URL != "" && s.Type == "sse" }

var mcpNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// ValidMCPServerName reports whether name can be used in tool names
// ("mcp__<server>__<tool>"): letters, digits, "-" and "_", no "__".
func ValidMCPServerName(name string) bool {
	return mcpNameRE.MatchString(name) && !strings.Contains(name, "__")
}

// ValidateMCPServer checks one server definition.
func ValidateMCPServer(name string, s MCPServer) error {
	if !ValidMCPServerName(name) {
		return fmt.Errorf("server name %q is invalid (letters, digits, '-', '_'; no \"__\")", name)
	}
	switch {
	case s.Command != "" && s.URL != "":
		return fmt.Errorf("server %q sets both command and url", name)
	case s.Command == "" && s.URL == "":
		return fmt.Errorf("server %q needs a command (stdio) or a url (http)", name)
	}
	switch s.Type {
	case "":
	case "stdio":
		if s.Command == "" {
			return fmt.Errorf("server %q has type stdio but no command", name)
		}
	case "http", "streamable-http", "streamable_http", "sse":
		if s.URL == "" {
			return fmt.Errorf("server %q has type %s but no url", name, s.Type)
		}
	default:
		return fmt.Errorf("server %q has unknown type %q", name, s.Type)
	}
	if s.URL != "" {
		u, err := url.Parse(s.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("server %q has an invalid url (http or https required)", name)
		}
	}
	if s.OAuth != nil {
		if s.URL == "" {
			return fmt.Errorf("server %q: oauth applies to remote (http, sse) servers only", name)
		}
		if s.OAuth.CallbackPort < 0 || s.OAuth.CallbackPort > 65535 {
			return fmt.Errorf("server %q: oauth.callbackPort must be a port number", name)
		}
	}
	return nil
}
func init() {
	RegisterValidator("extensions", func(c *Config) error {
		if c.Extensions.UserDir != "" && !filepath.IsAbs(c.Extensions.UserDir) {
			return fmt.Errorf("user_dir must be an absolute path")
		}
		return nil
	})
	RegisterValidator("hooks", func(c *Config) error {
		return ValidateHooks(c.Hooks.ByEvent())
	})
	RegisterValidator("mcp", func(c *Config) error {
		for name, s := range c.MCP.Servers {
			if err := ValidateMCPServer(name, s); err != nil {
				return err
			}
		}
		if c.MCP.StartupTimeout < 0 || c.MCP.CallTimeout < 0 || c.MCP.BackgroundTimeout < 0 {
			return fmt.Errorf("timeouts must not be negative")
		}
		if _, _, err := c.MCP.ToolSearchMode(); err != nil {
			return err
		}
		switch v := strings.TrimSpace(c.MCP.AutoBackground); v {
		case "", "off", "false", "0":
		default:
			if d, err := time.ParseDuration(v); err != nil || d < 0 {
				return fmt.Errorf("auto_background must be a duration or \"off\"")
			}
		}
		for _, n := range c.MCP.Channels {
			if !ValidMCPServerName(n) {
				return fmt.Errorf("channels: %q is not a valid server name", n)
			}
		}
		return nil
	})
}
