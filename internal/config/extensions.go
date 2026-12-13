package config

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Extensions configures the on-disk extension scopes (custom commands,
// skills, plugins).
type Extensions struct {
	// UserDir is the user-scope extension directory holding commands/,
	// skills/ and plugins/. Empty selects ~/.sxh ($SXH_CONFIG_DIR when
	// that is set). Environment: SXH_EXTENSIONS_USER_DIR.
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
	"InstructionsLoaded", "ConfigChange", "PermissionRequest", "Setup",
	// The rest of Claude Code 2.1.337's 35 events.
	"PostToolUseFailure", "PostToolBatch", "UserPromptExpansion", "StopFailure",
	"Interrupt", "PreModelSwitch", "PostModelSwitch", "PermissionDenied",
	"TeammateIdle", "TaskCreated", "TaskCompleted", "Elicitation",
	"ElicitationResult", "WorktreeCreate", "WorktreeRemove", "CwdChanged",
	"FileChanged", "DirectoryAdded", "MessageDisplay", "PreSkillShellCommand",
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
	Setup              HookList `json:"Setup,omitempty"`

	PostToolUseFailure   HookList `json:"PostToolUseFailure,omitempty"`
	PostToolBatch        HookList `json:"PostToolBatch,omitempty"`
	UserPromptExpansion  HookList `json:"UserPromptExpansion,omitempty"`
	StopFailure          HookList `json:"StopFailure,omitempty"`
	Interrupt            HookList `json:"Interrupt,omitempty"`
	PreModelSwitch       HookList `json:"PreModelSwitch,omitempty"`
	PostModelSwitch      HookList `json:"PostModelSwitch,omitempty"`
	PermissionDenied     HookList `json:"PermissionDenied,omitempty"`
	TeammateIdle         HookList `json:"TeammateIdle,omitempty"`
	TaskCreated          HookList `json:"TaskCreated,omitempty"`
	TaskCompleted        HookList `json:"TaskCompleted,omitempty"`
	Elicitation          HookList `json:"Elicitation,omitempty"`
	ElicitationResult    HookList `json:"ElicitationResult,omitempty"`
	WorktreeCreate       HookList `json:"WorktreeCreate,omitempty"`
	WorktreeRemove       HookList `json:"WorktreeRemove,omitempty"`
	CwdChanged           HookList `json:"CwdChanged,omitempty"`
	FileChanged          HookList `json:"FileChanged,omitempty"`
	DirectoryAdded       HookList `json:"DirectoryAdded,omitempty"`
	MessageDisplay       HookList `json:"MessageDisplay,omitempty"`
	PreSkillShellCommand HookList `json:"PreSkillShellCommand,omitempty"`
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
	add("Setup", h.Setup)
	add("PostToolUseFailure", h.PostToolUseFailure)
	add("PostToolBatch", h.PostToolBatch)
	add("UserPromptExpansion", h.UserPromptExpansion)
	add("StopFailure", h.StopFailure)
	add("Interrupt", h.Interrupt)
	add("PreModelSwitch", h.PreModelSwitch)
	add("PostModelSwitch", h.PostModelSwitch)
	add("PermissionDenied", h.PermissionDenied)
	add("TeammateIdle", h.TeammateIdle)
	add("TaskCreated", h.TaskCreated)
	add("TaskCompleted", h.TaskCompleted)
	add("Elicitation", h.Elicitation)
	add("ElicitationResult", h.ElicitationResult)
	add("WorktreeCreate", h.WorktreeCreate)
	add("WorktreeRemove", h.WorktreeRemove)
	add("CwdChanged", h.CwdChanged)
	add("FileChanged", h.FileChanged)
	add("DirectoryAdded", h.DirectoryAdded)
	add("MessageDisplay", h.MessageDisplay)
	add("PreSkillShellCommand", h.PreSkillShellCommand)
	return out
}

// HookSpec is one hook handler (Claude Code 2.1.337's hook schema): a
// command, http, prompt, agent or mcp_tool handler run when the event
// fires and the matcher selects the tool (or trigger).
type HookSpec struct {
	// Matcher selects the event's subject (hooks.MatchEvent): "" or
	// "*" matches everything; a list of names ("Write|Edit") is
	// compared name by name; anything else is a regular expression
	// (Claude Code's rules).
	Matcher string `json:"matcher,omitempty"`
	// Type is "command" (the default), "http", "prompt", "agent" or
	// "mcp_tool".
	Type string `json:"type,omitempty"`
	// Command runs through the shell (bash) in the workspace directory;
	// with Args it is an executable spawned directly (exec form).
	Command string   `json:"command,omitempty"`
	Args    []string `json:"args,omitempty"`
	// Shell is "bash" (the default) or "powershell".
	Shell string `json:"shell,omitempty"`
	// Timeout bounds the handler (default by type and event,
	// hooks.TimeoutOf). JSON: a number of seconds or a duration string.
	Timeout Duration `json:"timeout,omitempty"`
	// StatusMessage replaces the default activity-line text shown while
	// the hook runs ("running <Event> hooks").
	StatusMessage string `json:"statusMessage,omitempty"`
	// If is one permission-rule string ("Bash(git *)") the tool call must
	// match (tool events only).
	If string `json:"if,omitempty"`
	// Once removes the hook after its first run (skill frontmatter).
	Once bool `json:"once,omitempty"`
	// Async runs a command hook in the background; AsyncRewake also wakes
	// the model when it exits 2.
	Async       bool `json:"async,omitempty"`
	AsyncRewake bool `json:"asyncRewake,omitempty"`
	// RewakeMessage replaces the prefix of the text the model gets when
	// an asyncRewake hook exits 2 (default `Stop hook blocking error
	// from command "<hook>":`; the hook's output follows it);
	// RewakeSummary the one-line summary shown to the user (default
	// "Stop hook feedback"). Both are internal keys of Claude Code's
	// schema.
	RewakeMessage string `json:"rewakeMessage,omitempty"`
	RewakeSummary string `json:"rewakeSummary,omitempty"`
	// OnFailure is "continue" (default) or "block".
	OnFailure string `json:"onFailure,omitempty"`
	// http: URL, Headers ($VAR / ${VAR} for the names in AllowedEnvVars).
	URL            string            `json:"url,omitempty"`
	Headers        map[string]string `json:"headers,omitempty"`
	AllowedEnvVars []string          `json:"allowedEnvVars,omitempty"`
	// prompt and agent: Prompt ($ARGUMENTS is the input JSON), Model;
	// ContinueOnBlock (prompt).
	Prompt          string `json:"prompt,omitempty"`
	Model           string `json:"model,omitempty"`
	ContinueOnBlock bool   `json:"continueOnBlock,omitempty"`
	// mcp_tool: Server, Tool, Input (${path} over the input JSON).
	Server string          `json:"server,omitempty"`
	Tool   string          `json:"tool,omitempty"`
	Input  json.RawMessage `json:"input,omitempty"`

	// timeoutZero: the timeout was given as 0 (the schema wants more).
	timeoutZero bool
}

// Hook handler types.
const (
	HookCommand = "command"
	HookHTTP    = "http"
	HookPrompt  = "prompt"
	HookAgent   = "agent"
	HookMCPTool = "mcp_tool"
)

// UnmarshalJSON decodes a hook, reading a numeric timeout as seconds.
// Unknown fields are ignored, as Claude Code's schema strips them.
func (h *HookSpec) UnmarshalJSON(b []byte) error {
	type plain HookSpec
	var raw struct {
		plain
		Timeout json.RawMessage `json:"timeout"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	d, err := parseHookTimeout(raw.Timeout)
	if err != nil {
		return err
	}
	*h = HookSpec(raw.plain)
	h.Timeout = d
	h.timeoutZero = len(raw.Timeout) > 0 && string(raw.Timeout) != "null" && d == 0
	if h.Type == HookMCPTool && h.OnFailure != "" && h.OnFailure != "continue" {
		h.OnFailure = "block" // any other value reads as "block"
	}
	return nil
}

// Check validates one handler as Claude Code 2.1.337's schema does; the
// error is its problem text ("Invalid command hook (command:
// Required)", "Unknown hook type \"x\"").
func (h HookSpec) Check() error {
	var issues []string
	issue := func(path, msg string) { issues = append(issues, path+": "+msg) }
	switch h.Type {
	case "", HookCommand:
		if strings.TrimSpace(h.Command) == "" {
			issue("command", "Required")
		}
		if h.Shell != "" && h.Shell != "bash" && h.Shell != "powershell" {
			issue("shell", "Invalid enum value. Expected 'bash' | 'powershell', received '"+h.Shell+"'")
		}
	case HookHTTP:
		u, err := url.Parse(h.URL)
		switch {
		case h.URL == "":
			issue("url", "Required")
		case err != nil || u.Scheme == "" || u.Host == "":
			issue("url", "Invalid url")
		}
	case HookPrompt, HookAgent:
		if strings.TrimSpace(h.Prompt) == "" {
			issue("prompt", "Required")
		}
	case HookMCPTool:
		if strings.TrimSpace(h.Server) == "" {
			issue("server", "Required")
		}
		if strings.TrimSpace(h.Tool) == "" {
			issue("tool", "Required")
		}
		if len(h.Input) > 0 && string(h.Input) != "null" && !strings.HasPrefix(strings.TrimSpace(string(h.Input)), "{") {
			issue("input", "Expected object, received "+jsonKind(h.Input))
		}
	default:
		return fmt.Errorf("Unknown hook type %q", h.Type)
	}
	if h.OnFailure != "" && h.OnFailure != "continue" && h.OnFailure != "block" && h.Type != HookMCPTool {
		issue("onFailure", "Invalid enum value. Expected 'continue' | 'block', received '"+h.OnFailure+"'")
	}
	if h.Timeout < 0 || h.timeoutZero {
		issue("timeout", "Number must be greater than 0")
	}
	if len(issues) > 0 {
		t := h.Type
		if t == "" {
			t = HookCommand
		}
		return fmt.Errorf("Invalid %s hook (%s)", t, strings.Join(issues, "; "))
	}
	return nil
}

// jsonKind names a JSON value's type as zod does.
func jsonKind(b json.RawMessage) string {
	if strings.HasPrefix(strings.TrimSpace(string(b)), "{") {
		return "object"
	}
	switch t := strings.TrimSpace(string(b)); {
	case strings.HasPrefix(t, "["):
		return "array"
	case strings.HasPrefix(t, "\""):
		return "string"
	case t == "true" || t == "false":
		return "boolean"
	case t == "null":
		return "null"
	}
	return "number"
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

// UnmarshalJSON implements the two accepted shapes (strictly: a bad
// entry is an error; settings files go through ParseHookLists, which
// drops it with a warning as Claude Code does).
func (l *HookList) UnmarshalJSON(b []byte) error {
	list, warnings, err := parseHookList("", b, HookWordingFrontmatter)
	if err != nil {
		return err
	}
	if len(warnings) > 0 {
		return fmt.Errorf("%s", warnings[0])
	}
	*l = list
	return nil
}

// Hook warning wordings of Claude Code 2.1.337: settings files (Br) and
// plugin, skill and agent frontmatter hooks ($ve).
const (
	HookWordingSettings    = "settings"
	HookWordingFrontmatter = "frontmatter"
)

// guardEvents are the events whose bad entry is fatal in a settings
// file: such a hook may be what guards the permissions beside it.
var guardEvents = map[string]bool{"PreToolUse": true, "PermissionRequest": true, "PreSkillShellCommand": true}

// GuardHookSuffix ends the error of a bad PreToolUse, PermissionRequest
// or PreSkillShellCommand entry in a settings file (Claude Code's fI).
const GuardHookSuffix = "a PreToolUse/PermissionRequest hook that cannot be loaded may be what guards the permissions declared beside it, so nothing it sits in is applied until the entry is fixed or removed"

// validHookTypes ends the warning of an entry whose type is wrong.
const validHookTypes = "Valid types: command, prompt, agent, http, mcp_tool"

// zodKind names a JSON value's type as Claude Code's warnings do.
func zodKind(b json.RawMessage) string {
	switch t := strings.TrimSpace(string(b)); {
	case strings.HasPrefix(t, "["):
		return "an array"
	case strings.HasPrefix(t, "{"):
		return "an object"
	case strings.HasPrefix(t, "\""):
		return "a string"
	case t == "true" || t == "false":
		return "a boolean"
	case t == "null" || t == "":
		return "null"
	}
	return "a number"
}

// hookEntry decodes one handler; the problem says what is wrong and
// typed whether "Valid types" applies.
func hookEntry(raw json.RawMessage, flat bool) (HookSpec, string, bool) {
	if !strings.HasPrefix(strings.TrimSpace(string(raw)), "{") {
		return HookSpec{}, "Hook entry must be an object; received " + zodKind(raw), false
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err != nil {
		return HookSpec{}, "Hook entry must be an object; received " + zodKind(raw), false
	}
	t, has := probe["type"]
	switch {
	case !has && !flat:
		return HookSpec{}, `Hook entry has no "type"`, true
	case has && !strings.HasPrefix(strings.TrimSpace(string(t)), "\""):
		return HookSpec{}, `Hook entry "type" must be a string; received ` + zodKind(t), true
	}
	var h HookSpec
	if err := json.Unmarshal(raw, &h); err != nil {
		typ := h.Type
		if typ == "" {
			typ = HookCommand
		}
		return HookSpec{}, "Invalid " + typ + " hook (" + err.Error() + ")", false
	}
	if err := h.Check(); err != nil {
		return HookSpec{}, err.Error(), strings.HasPrefix(err.Error(), "Unknown hook type")
	}
	return h, "", false
}

// parseHookList decodes one event's list. A matcher group or handler
// that does not fit the schema is dropped with a warning, in the
// wording of the source; in a settings file a bad entry of a guard event
// is an error.
func parseHookList(event string, b []byte, wording string) (HookList, []string, error) {
	path := "hooks." + event
	var entries []json.RawMessage
	if err := json.Unmarshal(b, &entries); err != nil {
		if wording == HookWordingSettings {
			return nil, []string{fmt.Sprintf("Hook event %q must be an array of matchers; received %s. This entry was ignored.", event, zodKind(b))}, nil
		}
		return nil, []string{fmt.Sprintf("%s: must be an array of matchers; received %s; entry ignored", path, zodKind(b))}, nil
	}
	out := HookList{}
	var warnings []string
	bad := func(at, problem, suffix string) error {
		if wording == HookWordingSettings {
			if guardEvents[event] {
				return fmt.Errorf("%s; %s", problem, GuardHookSuffix)
			}
			warnings = append(warnings, problem+"; "+suffix)
			return nil
		}
		warnings = append(warnings, path+"."+at+": "+problem+"; "+suffix)
		return nil
	}
	for i, e := range entries {
		var probe struct {
			Matcher *string           `json:"matcher"`
			Hooks   []json.RawMessage `json:"hooks"`
		}
		if !strings.HasPrefix(strings.TrimSpace(string(e)), "{") || json.Unmarshal(e, &probe) != nil {
			var obj map[string]json.RawMessage
			problem := "Hook matcher must be an object; received " + zodKind(e)
			if json.Unmarshal(e, &obj) == nil {
				if h, ok := obj["hooks"]; ok && !strings.HasPrefix(strings.TrimSpace(string(h)), "[") {
					problem = `Hook matcher "hooks" must be an array of hook entries; received ` + zodKind(h)
				} else {
					problem = "Invalid hook matcher (matcher: Expected string, received " + strings.TrimPrefix(strings.TrimPrefix(zodKind(obj["matcher"]), "a "), "an ") + ")"
				}
			}
			if err := bad(strconv.Itoa(i), problem, "matcher ignored."); err != nil {
				return nil, nil, err
			}
			continue
		}
		matcher := ""
		if probe.Matcher != nil {
			matcher = *probe.Matcher
		}
		if probe.Hooks == nil {
			// The flat sxh shape: the entry is the handler.
			h, problem, typed := hookEntry(e, true)
			if problem != "" {
				suffix := "entry ignored."
				if typed {
					suffix = "entry ignored. " + validHookTypes
				}
				if err := bad(strconv.Itoa(i), problem, suffix); err != nil {
					return nil, nil, err
				}
				continue
			}
			out = append(out, h)
			continue
		}
		for j, raw := range probe.Hooks {
			h, problem, typed := hookEntry(raw, false)
			if problem != "" {
				suffix := "entry ignored."
				if typed {
					suffix = "entry ignored. " + validHookTypes
				}
				if err := bad(fmt.Sprintf("%d.hooks.%d", i, j), problem, suffix); err != nil {
					return nil, nil, err
				}
				continue
			}
			h.Matcher = matcher
			out = append(out, h)
		}
	}
	return out, warnings, nil
}

// ParseHookLists decodes a settings file's "hooks" object (event name ->
// list) the way Claude Code 2.1.337 validates settings: an unknown event
// or an entry that does not fit the schema is dropped with a warning and
// the rest is kept. A bad entry of PreToolUse, PermissionRequest or
// PreSkillShellCommand is an error (nothing of the file applies).
func ParseHookLists(raw json.RawMessage) (map[string][]HookSpec, []string, error) {
	return ParseHookListsWith(raw, HookWordingSettings)
}

// ParseHookListsWith is ParseHookLists with the wording of a source
// (HookWordingFrontmatter for plugins, skills and agents: their bad
// entries are dropped, never fatal).
func ParseHookListsWith(raw json.RawMessage, wording string) (map[string][]HookSpec, []string, error) {
	var lists map[string]json.RawMessage
	if !strings.HasPrefix(strings.TrimSpace(string(raw)), "{") || json.Unmarshal(raw, &lists) != nil {
		if wording == HookWordingSettings {
			return nil, []string{fmt.Sprintf(`"hooks" must be an object mapping event names to matcher arrays; received %s. This field was ignored.`, zodKind(raw))}, nil
		}
		return nil, nil, fmt.Errorf("hooks: expected object, received %s", strings.TrimPrefix(strings.TrimPrefix(zodKind(raw), "a "), "an "))
	}
	known := map[string]bool{}
	for _, e := range HookEvents {
		known[e] = true
	}
	events := make([]string, 0, len(lists))
	for ev := range lists {
		events = append(events, ev)
	}
	sort.Strings(events)
	out := map[string][]HookSpec{}
	var warnings []string
	for _, ev := range events {
		if !known[ev] {
			if wording == HookWordingSettings {
				warnings = append(warnings, fmt.Sprintf("Unknown hook event %q was ignored. Valid events: %s", ev, strings.Join(ccHookEventOrder, ", ")))
			} else {
				warnings = append(warnings, "hooks."+ev+": unknown hook event; entry ignored")
			}
			continue
		}
		l, w, err := parseHookList(ev, lists[ev], wording)
		if err != nil {
			return nil, warnings, err
		}
		warnings = append(warnings, w...)
		if len(l) > 0 {
			out[ev] = l
		}
	}
	return out, warnings, nil
}

// ccHookEventOrder is Claude Code 2.1.337's event list, in its order.
var ccHookEventOrder = []string{
	"PreToolUse", "PostToolUse", "PostToolUseFailure", "PostToolBatch", "Notification",
	"UserPromptSubmit", "UserPromptExpansion", "SessionStart", "SessionEnd", "Stop",
	"StopFailure", "Interrupt", "SubagentStart", "SubagentStop", "PreCompact",
	"PostCompact", "PreModelSwitch", "PostModelSwitch", "PermissionRequest",
	"PermissionDenied", "Setup", "TeammateIdle", "TaskCreated", "TaskCompleted",
	"Elicitation", "ElicitationResult", "ConfigChange", "WorktreeCreate",
	"WorktreeRemove", "InstructionsLoaded", "CwdChanged", "FileChanged",
	"DirectoryAdded", "MessageDisplay", "PreSkillShellCommand",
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
			if err := h.Check(); err != nil {
				return fmt.Errorf("%s[%d]: %w", ev, i, err)
			}
		}
	}
	return nil
}

// MCP configures Model Context Protocol servers (user scope). Project
// servers come from <workspace>/.mcp.json, load only for trusted
// workspaces and need a per-server approval (mcp.approve).
type MCP struct {
	Servers map[string]MCPServer `json:"servers,omitempty"`
	// StartupTimeout bounds connect + initialize + listing (default 30s;
	// SXH_MCP_STARTUP_TIMEOUT or Claude Code's MCP_TIMEOUT, in ms).
	StartupTimeout Duration `json:"startup_timeout,omitempty"`
	// CallTimeout bounds one tools/call, prompts/get or resources/read
	// (default 100,000,000 ms, about 27.8 hours, Claude Code's
	// MCP_TOOL_TIMEOUT default; SXH_MCP_CALL_TIMEOUT or MCP_TOOL_TIMEOUT,
	// in ms). A stuck call ends sooner through the pool's idle limit.
	CallTimeout Duration `json:"call_timeout,omitempty"`
	// ConnectWait is MCP_CONNECT_TIMEOUT_MS: how long a turn waits for
	// the servers still connecting before it goes on without their
	// tools (default 5s). Blocking is MCP_CONNECTION_NONBLOCKING set to
	// a false value: a turn waits for every server (up to the start-up
	// timeout), as sxh did before. LocalBatch and RemoteBatch are
	// MCP_SERVER_CONNECTION_BATCH_SIZE (stdio servers, default 3) and
	// MCP_REMOTE_SERVER_CONNECTION_BATCH_SIZE (remote servers, default
	// 20): how many servers connect at once.
	ConnectWait Duration `json:"-"`
	Blocking    bool     `json:"-"`
	LocalBatch  int      `json:"-"`
	RemoteBatch int      `json:"-"`
	// ToolSearch defers the definitions of MCP tools and of the rarely
	// used built-ins behind the ToolSearch tool (Claude Code's
	// ENABLE_TOOL_SEARCH, ToolSearchMode): "true" (the default, as Claude
	// Code 2.1.337: always), "auto" (only when the deferrable definitions
	// take 10% of the model's context window or more), "auto:N" (N
	// percent) or "false" (never).
	ToolSearch string `json:"tool_search,omitempty"`
	// ToolSearchEnv is ENABLE_TOOL_SEARCH from the daemon's environment
	// (or a settings file's "env"); it wins over ToolSearch.
	ToolSearchEnv string `json:"-"`
	// DisableBetas is CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS: tool search
	// is off unless ENABLE_TOOL_SEARCH is "force".
	DisableBetas bool `json:"-"`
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
	// ChannelPermissionRelay turns on the channel permission relay
	// (owner decision OWN-042): permission prompts are also sent to the
	// channel servers that declared "claude/channel/permission", and
	// their answers are taken. Off by default, as Claude Code keeps the
	// relay behind its tengu_harbor_permissions flag (default false).
	ChannelPermissionRelay bool `json:"channel_permission_relay,omitempty"`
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

// ToolSearchMode parses the tool search mode as Claude Code 2.1.337's
// pge does with ENABLE_TOOL_SEARCH (the environment variable, ToolSearchEnv,
// wins over the setting): mode "on" (Claude Code's "tst", also the
// default when neither is set), "off" ("standard") or "auto" ("tst-auto",
// with the threshold in percent of the context window, default 10).
//
//   - unset, "force", "1"/"true"/"yes"/"on", or any other word: on;
//   - "0"/"false"/"no"/"off": off;
//   - "auto": auto 10; "auto:N": N clamped to 0..100, 0 on, 100 off,
//     otherwise auto N (an unparsable N is auto 10, with an error);
//   - CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS (DisableBetas): off, unless
//     the value is "force".
func (m MCP) ToolSearchMode() (mode string, percent float64, err error) {
	v := strings.TrimSpace(m.ToolSearch)
	if env := strings.TrimSpace(m.ToolSearchEnv); env != "" {
		v = env
	}
	if v == "force" {
		return "on", 0, nil
	}
	if m.DisableBetas {
		return "off", 0, nil
	}
	if n, ok := strings.CutPrefix(v, "auto:"); ok {
		p, perr := strconv.ParseFloat(strings.TrimSpace(n), 64)
		if perr != nil || math.IsNaN(p) {
			return "auto", DefaultToolSearchPercent, fmt.Errorf("invalid ENABLE_TOOL_SEARCH value %q: expected auto:N where N is a number", v)
		}
		p = max(0, min(100, p))
		switch p {
		case 0:
			return "on", 0, nil
		case 100:
			return "off", 0, nil
		}
		return "auto", p, nil
	}
	if v == "auto" {
		return "auto", DefaultToolSearchPercent, nil
	}
	switch strings.ToLower(v) {
	case "0", "false", "no", "off":
		return "off", 0, nil
	}
	return "on", 0, nil
}

// DefaultToolSearchPercent is the threshold of the "auto" tool search
// mode, in percent of the model's context window (Claude Code's HFt).
const DefaultToolSearchPercent = 10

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
		if _, _, err := (MCP{ToolSearch: c.MCP.ToolSearch}).ToolSearchMode(); err != nil && strings.TrimSpace(c.MCP.ToolSearch) != "" {
			return fmt.Errorf("toolSearch: %w", err)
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
