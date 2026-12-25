// Package hooks runs user-configured hooks at fixed points of a session:
// Claude Code 2.1.337's events (Events lists them all: PreToolUse,
// PostToolUse, UserPromptSubmit, Stop, SessionStart, SessionEnd, ...,
// TeammateIdle, TaskCreated, TaskCompleted, MessageDisplay). A hook's
// handler is a shell command (the default), an HTTP request, a model
// prompt, an agent or an MCP tool (Hook.Type). A command receives a JSON
// payload on stdin; its exit code and optional JSON on stdout decide
// whether the action continues.
//
// The package is pure mechanism: which hooks apply (user config, trusted
// project settings, plugins) and what a block means for the caller is
// decided by the application module.
package hooks

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/config"
)

// Event names.
const (
	PreToolUse       = "PreToolUse"
	PostToolUse      = "PostToolUse"
	UserPromptSubmit = "UserPromptSubmit"
	Stop             = "Stop"
	SessionStart     = "SessionStart"
	Notification     = "Notification"
	PreCompact       = "PreCompact"

	SessionEnd         = "SessionEnd"
	SubagentStart      = "SubagentStart"
	SubagentStop       = "SubagentStop"
	PostCompact        = "PostCompact"
	InstructionsLoaded = "InstructionsLoaded"
	ConfigChange       = "ConfigChange"
	// PermissionRequest runs when a permission prompt is raised; a hook
	// may answer it (hookSpecificOutput.decision.behavior allow/deny, or
	// exit 2 to deny).
	PermissionRequest = "PermissionRequest"
	// Setup runs on request (Claude Code's --init, --init-only and
	// --maintenance; matcher: the trigger, "init" or "maintenance").
	Setup = "Setup"

	// The other events of Claude Code 2.1.337 (its 35-event list).
	PostToolUseFailure   = "PostToolUseFailure"
	PostToolBatch        = "PostToolBatch"
	UserPromptExpansion  = "UserPromptExpansion"
	StopFailure          = "StopFailure"
	Interrupt            = "Interrupt"
	PreModelSwitch       = "PreModelSwitch"
	PostModelSwitch      = "PostModelSwitch"
	PermissionDenied     = "PermissionDenied"
	TeammateIdle         = "TeammateIdle"
	TaskCreated          = "TaskCreated"
	TaskCompleted        = "TaskCompleted"
	Elicitation          = "Elicitation"
	ElicitationResult    = "ElicitationResult"
	WorktreeCreate       = "WorktreeCreate"
	WorktreeRemove       = "WorktreeRemove"
	CwdChanged           = "CwdChanged"
	FileChanged          = "FileChanged"
	DirectoryAdded       = "DirectoryAdded"
	MessageDisplay       = "MessageDisplay"
	PreSkillShellCommand = "PreSkillShellCommand"
)

// Events lists every hook event, in Claude Code 2.1.337's order.
var Events = []string{
	PreToolUse, PostToolUse, PostToolUseFailure, PostToolBatch, Notification,
	UserPromptSubmit, UserPromptExpansion, SessionStart, SessionEnd, Stop,
	StopFailure, Interrupt, SubagentStart, SubagentStop, PreCompact,
	PostCompact, PreModelSwitch, PostModelSwitch, PermissionRequest,
	PermissionDenied, Setup, TeammateIdle, TaskCreated, TaskCompleted,
	Elicitation, ElicitationResult, ConfigChange, WorktreeCreate,
	WorktreeRemove, InstructionsLoaded, CwdChanged, FileChanged,
	DirectoryAdded, MessageDisplay, PreSkillShellCommand,
}

// MatcherSubject says what the matcher of an event is compared with
// (Claude Code's matcher semantics); events not listed have no matcher
// subject and run every hook.
var MatcherSubject = map[string]string{
	PreToolUse:         "tool_name",
	PostToolUse:        "tool_name",
	SessionStart:       "source",
	SessionEnd:         "reason",
	Notification:       "notification_type",
	SubagentStart:      "agent_type",
	SubagentStop:       "agent_type",
	PreCompact:         "trigger",
	PostCompact:        "trigger",
	InstructionsLoaded: "load_reason",
	ConfigChange:       "source",
	PermissionRequest:  "tool_name",
	Setup:              "trigger",

	PostToolUseFailure:   "tool_name",
	PermissionDenied:     "tool_name",
	PreSkillShellCommand: "tool_name",
	UserPromptExpansion:  "command_name",
	Interrupt:            "source",
	PreModelSwitch:       "to_model",
	PostModelSwitch:      "to_model",
	StopFailure:          "error",
	Elicitation:          "mcp_server_name",
	ElicitationResult:    "mcp_server_name",
	DirectoryAdded:       "source",
	FileChanged:          "file_path", // its base name
}

// commaLists are the events whose matcher may list names separated by
// commas and spaces as well as "|" (Claude Code's Rcn).
var commaLists = map[string]bool{
	PreToolUse: true, PostToolUse: true, PostToolUseFailure: true, PermissionRequest: true,
	PermissionDenied: true, UserPromptExpansion: true, SessionStart: true, SessionEnd: true,
	Setup: true, PreCompact: true, PostCompact: true, PreModelSwitch: true, PostModelSwitch: true,
	Notification: true, SubagentStart: true, SubagentStop: true, Elicitation: true,
	ElicitationResult: true, ConfigChange: true, InstructionsLoaded: true, DirectoryAdded: true,
	PreSkillShellCommand: true, Interrupt: true,
}

// DefaultTimeout bounds a hook without an explicit timeout: 10 minutes,
// Claude Code 2.1.337's ng (600000 ms).
const DefaultTimeout = 10 * time.Minute

// eventTimeouts are the events whose hooks default to a shorter bound
// (Claude Code 2.1.337: UserPromptSubmit, Interrupt, PreModelSwitch and
// PostModelSwitch 30 s; MessageDisplay 10 s).
var eventTimeouts = map[string]time.Duration{
	UserPromptSubmit: 30 * time.Second, Interrupt: 30 * time.Second,
	PreModelSwitch: 30 * time.Second, PostModelSwitch: 30 * time.Second,
	MessageDisplay: 10 * time.Second,
}

// SessionEnd hooks share Claude Code's exit budget: 1.5 s, or the
// largest hook timeout up to 60 s, or CLAUDE_CODE_SESSIONEND_HOOKS_TIMEOUT_MS
// (SXH_SESSIONEND_HOOKS_TIMEOUT_MS) up to an hour.
const (
	sessionEndFloor = 1500 * time.Millisecond
	sessionEndCap   = time.Minute
	sessionEndMax   = time.Hour
)

// sessionEndEnv is the environment override of the SessionEnd budget.
func sessionEndEnv() time.Duration {
	for _, k := range []string{"SXH_SESSIONEND_HOOKS_TIMEOUT_MS", "CLAUDE_CODE_SESSIONEND_HOOKS_TIMEOUT_MS"} {
		if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv(k))); err == nil && v > 0 {
			return min(time.Duration(v)*time.Millisecond, sessionEndMax)
		}
	}
	return 0
}

// TimeoutOf is the bound of a hook: its own timeout, else its event's
// default; SessionEnd hooks are bounded by the exit budget.
func TimeoutOf(h Hook) time.Duration {
	if h.Event == SessionEnd {
		return max(sessionEndFloor, min(h.Timeout, sessionEndCap), sessionEndEnv())
	}
	if h.Timeout > 0 {
		return h.Timeout
	}
	if t := typeTimeout(h); t > 0 {
		return t
	}
	if t, ok := eventTimeouts[h.Event]; ok {
		return t
	}
	return DefaultTimeout
}

// Hook is one configured hook with its origin.
type Hook struct {
	Event   string
	Matcher string
	// Type is the handler type: "command" (the default), "http",
	// "prompt", "agent" or "mcp_tool" (config.Hook*).
	Type    string
	Command string
	// Args is the exec form of a command hook: Command is the
	// executable, spawned without a shell.
	Args    []string
	Shell   string
	Timeout time.Duration
	// Scope is "user", "project", "local", "managed", "plugin",
	// "profile", "flag" or "session" (skill and agent frontmatter);
	// Source names the file, plugin or skill that declared the hook.
	Scope  string
	Source string
	// StatusMessage is the activity-line text while the hook runs ("" =
	// the default, see StatusText).
	StatusMessage string
	// If is a permission rule the tool call must match.
	If string
	// Once: the hook is removed after its first run (skill frontmatter).
	Once bool
	// Async runs a command hook in the background; AsyncRewake wakes the
	// model when it exits 2.
	Async       bool
	AsyncRewake bool
	// RewakeMessage and RewakeSummary replace the prefix of the model's
	// text and the summary of an asyncRewake hook's wake-up (rewake.go).
	RewakeMessage string
	RewakeSummary string
	// OnFailure is "continue" (default) or "block".
	OnFailure string
	// http.
	URL            string
	Headers        map[string]string
	AllowedEnvVars []string
	// prompt and agent.
	Prompt          string
	Model           string
	ContinueOnBlock bool
	// mcp_tool.
	Server string
	Tool   string
	Input  json.RawMessage
	// Plugin names the plugin that declared the hook (PluginRoot its
	// directory); Skill the skill whose frontmatter declared it
	// (SkillRoot its directory); Agent the subagent type.
	Plugin     string
	PluginRoot string
	// PluginMarketplace is the marketplace the plugin was installed
	// from; RawCommand the plugin hook's command as written, before the
	// plugin root replaced its placeholders ("" when nothing changed).
	PluginMarketplace string
	RawCommand        string
	// Options are the plugin hook's saved option values (nil: the
	// plugin declares none): $CLAUDE_PLUGIN_OPTION_<KEY> in its
	// environment and ${user_config.KEY} in an exec-form command.
	Options   map[string]string
	Skill     string
	SkillRoot string
	Agent     string
	// ID identifies a session hook (frontmatter) for its removal.
	ID string
	// Personal: one of the person's own hooks in a session under
	// CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG (personal.go): it must
	// succeed where it guards something, and its answer cannot grant.
	Personal bool
}

// TypeOf is the handler type of a hook ("command" when unset).
func (h Hook) TypeOf() string {
	if h.Type == "" {
		return config.HookCommand
	}
	return h.Type
}

// Label is what names a hook in messages: its command, URL, prompt or
// server/tool.
func (h Hook) Label() string {
	switch h.TypeOf() {
	case config.HookHTTP:
		return h.URL
	case config.HookPrompt, config.HookAgent:
		return h.Prompt
	case config.HookMCPTool:
		return h.Server + "/" + h.Tool
	}
	if len(h.Args) > 0 {
		return strings.Join(append([]string{h.Command}, h.Args...), " ")
	}
	return h.Command
}

// StatusText is the activity-line text of a hook: its statusMessage, or
// "running <Event> hooks" (the client appends "… n/m").
func (h Hook) StatusText() string {
	if s := strings.TrimSpace(h.StatusMessage); s != "" {
		return s
	}
	return "running " + h.Event + " hooks"
}

// FromSpec converts one configured handler of an event.
func FromSpec(ev string, h config.HookSpec, scope, source string) Hook {
	return Hook{
		Event: ev, Matcher: h.Matcher, Type: h.Type, Command: h.Command, Args: h.Args, Shell: h.Shell,
		Timeout: h.Timeout.D(), Scope: scope, Source: source, StatusMessage: h.StatusMessage,
		If: h.If, Once: h.Once, Async: h.Async || h.AsyncRewake, AsyncRewake: h.AsyncRewake, OnFailure: h.OnFailure,
		RewakeMessage: h.RewakeMessage, RewakeSummary: h.RewakeSummary,
		URL: h.URL, Headers: h.Headers, AllowedEnvVars: h.AllowedEnvVars,
		Prompt: h.Prompt, Model: h.Model, ContinueOnBlock: h.ContinueOnBlock,
		Server: h.Server, Tool: h.Tool, Input: h.Input,
	}
}

// FromConfig converts configured hook lists into Hooks with an origin.
func FromConfig(byEvent map[string][]config.HookSpec, scope, source string) []Hook {
	var out []Hook
	for _, ev := range config.HookEvents {
		for _, h := range byEvent[ev] {
			out = append(out, FromSpec(ev, h, scope, source))
		}
	}
	return out
}

// ProjectSettingsPath is the project hook file of a workspace.
func ProjectSettingsPath(workspace string) string {
	return filepath.Join(workspace, ".sxh", "settings.json")
}

// LoadProjectSettings reads the "hooks" key of
// <workspace>/.sxh/settings.json. A missing file yields no hooks. Other
// keys of the file are ignored (they belong to other areas).
func LoadProjectSettings(workspace string) ([]Hook, []string, error) {
	return LoadSettingsFile(ProjectSettingsPath(workspace), "project")
}

// LoadSettingsFile reads the "hooks" key of one settings file (any scope
// of docs/config.md: user, project, local, managed) and labels the hooks
// with that scope. A missing file yields no hooks. Entries Claude Code
// would drop come back as warnings; the other hooks of the file load.
func LoadSettingsFile(p, scope string) ([]Hook, []string, error) {
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	byEvent, warnings, err := ParseHooksJSON(b, "hooks")
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", p, err)
	}
	return FromConfig(byEvent, scope, p), warnings, nil
}

// ParseHooksJSON decodes a JSON document whose key (or, when key is "",
// the document itself) maps event names to hook lists. As Claude Code
// 2.1.337, an unknown event or a handler that does not fit the schema is
// dropped with a warning and the rest is kept; only a document that is
// not JSON, or hooks that are not an object, is an error.
func ParseHooksJSON(b []byte, key string) (map[string][]config.HookSpec, []string, error) {
	raw := json.RawMessage(b)
	if key != "" {
		var doc map[string]json.RawMessage
		if err := json.Unmarshal(b, &doc); err != nil {
			return nil, nil, fmt.Errorf("invalid JSON: %w", err)
		}
		raw = doc[key]
		if len(raw) == 0 || string(raw) == "null" {
			return nil, nil, nil
		}
	}
	return config.ParseHookLists(raw)
}

// Match reports whether a matcher selects subject (a tool name, or the
// trigger of events without tools), with Claude Code's rules for events
// that take "," lists (see MatchEvent).
func Match(matcher, subject string) bool { return match(matcher, subject, true) }

var (
	nameList      = regexp.MustCompile(`^[a-zA-Z0-9_|]+$`)
	nameListComma = regexp.MustCompile(`^[a-zA-Z0-9_|, -]+$`)
)

// MatchEvent is Claude Code 2.1.337's matcher test (g1n): "" and "*"
// match everything; a list of names ("Edit|Write", and for most events
// "Edit, Write") is compared name by name, each name trimmed; anything
// else is a regular expression searched in the subject (an invalid one
// matches nothing). An event without a matcher subject (PostToolBatch,
// CwdChanged, ...) runs every hook. For PreModelSwitch and
// PostModelSwitch a "[1m]" or "[2m]" suffix of a name is dropped (A_o).
func MatchEvent(event, matcher, subject string) bool {
	if _, ok := MatcherSubject[event]; !ok {
		return true
	}
	if event == PreModelSwitch || event == PostModelSwitch {
		if m := contextSuffix.ReplaceAllString(matcher, "$1"); strings.TrimSpace(m) != "" {
			matcher = m
		}
	}
	return match(matcher, subject, commaLists[event])
}

// contextSuffix is A_o's /\[[12]m\](?=\s*(?:[|,]|$))/gi without the
// look-ahead Go lacks: the suffix is cut, what follows it is kept.
var contextSuffix = regexp.MustCompile(`(?i)\[[12]m\](\s*(?:[|,]|$))`)

// wholeNameOnly are the tools a matcher selects only when it spells
// their whole name (Claude Code 2.1.346's Code Mode tools: "*", "" and a
// pattern that does not name them leave them out).
var wholeNameOnly = map[string]bool{"REPL": true, "Poll": true}

func match(matcher, subject string, commas bool) bool {
	if wholeNameOnly[subject] {
		if matcher == "" || matcher == "*" {
			return false
		}
		if !regexp.MustCompile(`\b` + subject + `\b`).MatchString(matcher) {
			return false
		}
	}
	if matcher == "" || matcher == "*" {
		return true
	}
	if nameList.MatchString(matcher) || commas && nameListComma.MatchString(matcher) {
		for _, n := range strings.FieldsFunc(matcher, func(r rune) bool { return r == '|' || commas && r == ',' }) {
			if strings.TrimSpace(n) == subject {
				return true
			}
		}
		return false
	}
	re, err := regexp.Compile(matcher)
	return err == nil && re.MatchString(subject)
}

// Select returns the hooks of list that apply to event and subject, in
// order.
func Select(list []Hook, event, subject string) []Hook {
	var out []Hook
	for _, h := range list {
		if h.Event == event && MatchEvent(event, h.Matcher, subject) {
			out = append(out, h)
		}
	}
	return out
}

// Payload is the JSON document written to a hook's stdin. Field names
// follow Claude Code so existing hook scripts keep working; fields that
// do not apply to an event are omitted.
type Payload struct {
	SessionID string `json:"session_id"`
	// mainSession and mainTranscript are the main session of a
	// subagent's hook and its transcript: Claude Code runs subagents in
	// the main session's process, so their hooks get its session_id and
	// transcript_path (the subagent is agent_id). The runner fills them;
	// SessionID stays the subagent's for sxh's own routing.
	mainSession, mainTranscript string
	// TranscriptPath is the session's transcript file
	// (~/.sxh/projects/<slug>/<session>.jsonl, in Claude Code's row
	// shape); the runner fills it in.
	TranscriptPath string `json:"transcript_path,omitempty"`
	// TurnID is sxh's turn (an sxh extra); PromptID is Claude Code's
	// prompt_id, the id of the user prompt the turn serves (absent before
	// the first input).
	Cwd      string `json:"cwd"`
	PromptID string `json:"prompt_id,omitempty"`
	TurnID   string `json:"turn_id,omitempty"`
	// ScratchpadDir is the session's scratchpad directory, when it has one.
	ScratchpadDir string `json:"scratchpad_dir,omitempty"`
	// PermissionMode is the session's mode in Claude Code's spelling
	// ("default", "acceptEdits", "plan", "auto", "dontAsk",
	// "bypassPermissions"), on turn-scoped events.
	PermissionMode string `json:"permission_mode,omitempty"`
	// Effort is {"level": …} on tool and Stop events.
	Effort *Effort `json:"effort,omitempty"`
	// Model is the model id and ContextWindow its window, on the events
	// that carry effort (Claude Code 2.1.345: tool, permission and Stop
	// hooks). SessionStart has model alone, at an interactive startup
	// and after a compaction.
	Model         string         `json:"model,omitempty"`
	ContextWindow *ContextWindow `json:"context_window,omitempty"`
	HookEventName string         `json:"hook_event_name"`
	// PreToolUse / PostToolUse.
	ToolName     string          `json:"tool_name,omitempty"`
	ToolInput    json.RawMessage `json:"tool_input,omitempty"`
	ToolResponse any             `json:"tool_response,omitempty"`
	ToolUseID    string          `json:"tool_use_id,omitempty"`
	// PermissionRequest: the rules the prompt would offer to add.
	PermissionSuggestions []PermissionSuggestion `json:"permission_suggestions,omitempty"`
	// UserPromptSubmit.
	Prompt string `json:"prompt,omitempty"`
	// UserPromptSubmit: the images and documents sent with the prompt
	// (Claude Code 2.1.348, D348-01; absent without any).
	Attachments []PromptAttachment `json:"attachments,omitempty"`
	// Stop.
	StopHookActive *bool  `json:"stop_hook_active,omitempty"`
	LastMessage    string `json:"last_assistant_message,omitempty"`
	// Stop: the session's background tasks and scheduled prompts (always
	// present, possibly empty, on Stop).
	BackgroundTasks *[]BackgroundTask `json:"background_tasks,omitempty"`
	SessionCrons    *[]SessionCron    `json:"session_crons,omitempty"`
	// SessionStart on resume: how long ago the last response came, and
	// whether the prompt cache is likely gone (with what rewriting it
	// costs, when the price is known).
	SecondsSinceLastResponse *int64   `json:"seconds_since_last_response,omitempty"`
	PromptCacheLikelyExpired *bool    `json:"prompt_cache_likely_expired,omitempty"`
	EstimatedCacheWriteUSD   *float64 `json:"estimated_cache_write_usd,omitempty"`
	// SessionStart ("startup"|"resume"|"fork"|"clear"|"compact") and
	// ConfigChange ("user_settings"|"project_settings"|
	// "local_settings"|"policy_settings"|"skills").
	Source string `json:"source,omitempty"`
	// SessionStart: the session's title, when it has one.
	SessionTitle string `json:"session_title,omitempty"`
	// PreCompact and PostCompact ("manual"|"auto").
	Trigger string `json:"trigger,omitempty"`
	// PreCompact: the user's compaction instructions (JSON null when
	// there are none, as in Claude Code).
	CustomInstructions *NullableString `json:"custom_instructions,omitempty"`
	// PostCompact: the summary the compaction produced.
	CompactSummary string `json:"compact_summary,omitempty"`
	// Notification.
	Message          string `json:"message,omitempty"`
	Title            string `json:"title,omitempty"`
	NotificationType string `json:"notification_type,omitempty"`
	// SessionEnd ("clear"|"resume"|"logout"|"prompt_input_exit"|"other").
	Reason string `json:"reason,omitempty"`
	// SubagentStart / SubagentStop. session_id is the parent session;
	// agent_id is the subagent's own session.
	AgentID             string `json:"agent_id,omitempty"`
	AgentType           string `json:"agent_type,omitempty"`
	AgentTranscriptPath string `json:"agent_transcript_path,omitempty"`
	// InstructionsLoaded and ConfigChange.
	FilePath string `json:"file_path,omitempty"`
	// InstructionsLoaded: memory_type is "User", "Project", "Local" or
	// "Managed"; load_reason is "session_start", "nested_traversal",
	// "path_glob_match", "include" or "compact".
	MemoryType      string   `json:"memory_type,omitempty"`
	LoadReason      string   `json:"load_reason,omitempty"`
	Globs           []string `json:"globs,omitempty"`
	TriggerFilePath string   `json:"trigger_file_path,omitempty"`
	ParentFilePath  string   `json:"parent_file_path,omitempty"`

	// PostToolUseFailure: the error, whether it was an interrupt, and how
	// long the tool ran. StopFailure: error is the API error kind.
	Error       string `json:"error,omitempty"`
	IsInterrupt *bool  `json:"is_interrupt,omitempty"`
	DurationMS  *int64 `json:"duration_ms,omitempty"`
	// StopFailure.
	ErrorDetails string `json:"error_details,omitempty"`
	// PostToolBatch: every call of the batch with its result.
	ToolCalls []BatchCall `json:"tool_calls,omitempty"`
	// UserPromptExpansion ("slash_command"|"mcp_prompt"); PreSkillShellCommand
	// also names the command (command_name, command_source).
	ExpansionType string `json:"expansion_type,omitempty"`
	CommandName   string `json:"command_name,omitempty"`
	CommandArgs   string `json:"command_args,omitempty"`
	CommandSource string `json:"command_source,omitempty"`
	// PreSkillShellCommand: "user"|"claude"|"other".
	InvokedBy string `json:"invoked_by,omitempty"`
	// Interrupt: "terminal"|"client" when known.
	Via string `json:"via,omitempty"`
	// PreModelSwitch / PostModelSwitch.
	FromModel      string          `json:"from_model,omitempty"`
	ToModel        string          `json:"to_model,omitempty"`
	RequestedModel *NullableString `json:"requested_model,omitempty"`
	ContextTokens  *int64          `json:"context_tokens,omitempty"`
	// TaskCreated / TaskCompleted / TeammateIdle.
	TaskID          string `json:"task_id,omitempty"`
	TaskSubject     string `json:"task_subject,omitempty"`
	TaskDescription string `json:"task_description,omitempty"`
	TeammateName    string `json:"teammate_name,omitempty"`
	TeamName        string `json:"team_name,omitempty"`
	// Elicitation / ElicitationResult.
	MCPServerName   string          `json:"mcp_server_name,omitempty"`
	Mode            string          `json:"mode,omitempty"`
	URL             string          `json:"url,omitempty"`
	ElicitationID   string          `json:"elicitation_id,omitempty"`
	RequestedSchema json.RawMessage `json:"requested_schema,omitempty"`
	Action          string          `json:"action,omitempty"`
	Content         json.RawMessage `json:"content,omitempty"`
	// WorktreeCreate (the suggested slug) / WorktreeRemove.
	Name         string `json:"name,omitempty"`
	WorktreePath string `json:"worktree_path,omitempty"`
	// CwdChanged.
	OldCwd string `json:"old_cwd,omitempty"`
	NewCwd string `json:"new_cwd,omitempty"`
	// FileChanged ("change"|"add"|"unlink").
	Event string `json:"event,omitempty"`
	// DirectoryAdded.
	Directory string `json:"directory,omitempty"`
	// MessageDisplay.
	MessageID string  `json:"message_id,omitempty"`
	Index     *int    `json:"index,omitempty"`
	Final     *bool   `json:"final,omitempty"`
	Delta     *string `json:"delta,omitempty"`
}

// ContextWindow is the context_window field of a hook input.
type ContextWindow struct {
	ContextWindowSize int64 `json:"context_window_size"`
}

// Effort is the effort field of a hook input.
type Effort struct {
	Level string `json:"level"`
}

// PermissionSuggestion is one entry of permission_suggestions (Claude
// Code's permission update: {type:"addRules", rules:[{toolName,
// ruleContent}], behavior, destination}).
type PermissionSuggestion struct {
	Type        string           `json:"type"`
	Rules       []SuggestionRule `json:"rules,omitempty"`
	Behavior    string           `json:"behavior,omitempty"`
	Destination string           `json:"destination"`
	Mode        string           `json:"mode,omitempty"`
	Directories []string         `json:"directories,omitempty"`
}

// SuggestionRule is one rule of a permission suggestion.
type SuggestionRule struct {
	ToolName    string `json:"toolName"`
	RuleContent string `json:"ruleContent,omitempty"`
}

// BackgroundTask is one entry of Stop's background_tasks.
type BackgroundTask map[string]any

// SessionCron is one entry of Stop's session_crons.
type SessionCron map[string]any

// BatchCall is one call of a PostToolBatch payload.
type BatchCall struct {
	ToolName     string          `json:"tool_name"`
	ToolInput    json.RawMessage `json:"tool_input"`
	ToolUseID    string          `json:"tool_use_id"`
	ToolResponse any             `json:"tool_response"`
}

// NullableString marshals as its text, or as JSON null when empty.
type NullableString string

// MarshalJSON implements json.Marshaler.
func (n NullableString) MarshalJSON() ([]byte, error) {
	if n == "" {
		return []byte("null"), nil
	}
	return json.Marshal(string(n))
}

// PromptAttachment is one image or document of a UserPromptSubmit
// prompt, as Claude Code 2.1.348 gives it (live 2.1.351): type "image"
// or "document", the media type and, for an image, the file it was
// saved to (<session>/tool-results/image-<sha256>.<ext>).
type PromptAttachment struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	FilePath  string `json:"file_path,omitempty"`
}
