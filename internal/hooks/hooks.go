// Package hooks runs user-configured hook commands at fixed points of a
// session (PreToolUse, PostToolUse, UserPromptSubmit, Stop, SessionStart,
// SessionEnd, Notification, SubagentStart, SubagentStop, PreCompact,
// PostCompact, InstructionsLoaded, ConfigChange). A hook is a shell command that receives a
// JSON payload on stdin; its exit code and optional JSON on stdout decide
// whether the action continues.
//
// The package is pure mechanism: which hooks apply (user config, trusted
// project settings, plugins) and what a block means for the caller is
// decided by the application module.
package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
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
	if t, ok := eventTimeouts[h.Event]; ok {
		return t
	}
	return DefaultTimeout
}

// maxOutput bounds captured stdout and stderr (each).
const maxOutput = 64 << 10

// maxMessage bounds the message fed to the model, the user or an event.
const maxMessage = 8 << 10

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
	// directory, PluginData its data directory); Skill the skill
	// whose frontmatter declared it; Agent the subagent type.
	Plugin     string
	PluginRoot string
	PluginData string
	Skill      string
	Agent      string
	// ID identifies a session hook (frontmatter) for its removal.
	ID string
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

func match(matcher, subject string, commas bool) bool {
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
	// TranscriptPath is the session's transcript file
	// (~/.sxh/projects/<slug>/<session>.jsonl, in Claude Code's row
	// shape); the runner fills it in.
	TranscriptPath string `json:"transcript_path,omitempty"`
	TurnID         string `json:"turn_id,omitempty"`
	Cwd            string `json:"cwd"`
	HookEventName  string `json:"hook_event_name"`
	// PreToolUse / PostToolUse.
	ToolName     string          `json:"tool_name,omitempty"`
	ToolInput    json.RawMessage `json:"tool_input,omitempty"`
	ToolResponse any             `json:"tool_response,omitempty"`
	ToolUseID    string          `json:"tool_use_id,omitempty"`
	// UserPromptSubmit.
	Prompt string `json:"prompt,omitempty"`
	// Stop.
	StopHookActive *bool  `json:"stop_hook_active,omitempty"`
	LastMessage    string `json:"last_assistant_message,omitempty"`
	// SessionStart ("startup"|"resume") and ConfigChange
	// ("user_settings"|"project_settings"|"local_settings"|
	// "policy_settings"|"skills").
	Source string `json:"source,omitempty"`
	// PreCompact and PostCompact ("manual"|"auto").
	Trigger string `json:"trigger,omitempty"`
	// PreCompact: the user's compaction instructions (JSON null when
	// there are none, as in Claude Code).
	CustomInstructions *NullableString `json:"custom_instructions,omitempty"`
	// PostCompact: the summary the compaction produced.
	CompactSummary string `json:"compact_summary,omitempty"`
	// Notification.
	Message          string `json:"message,omitempty"`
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

// Outcome is the result of running one hook.
type Outcome struct {
	Hook     Hook
	ExitCode int // -1 when the command could not start or was killed
	// Blocked is true when the hook asked to stop the action: exit code
	// 2, or stdout JSON with decision "block"/"deny".
	Blocked  bool
	TimedOut bool
	Duration time.Duration
	// Decision is the stdout JSON decision ("" when absent): "block",
	// "deny", "allow" or "approve".
	Decision string
	// Message explains a block or a failure: the JSON reason, else
	// stderr (exit 2), else a description of the failure. It is empty
	// for a quiet success.
	Message string
	// AdditionalContext is extra text the hook wants added to the
	// model's context.
	AdditionalContext string
	// PlainOutput: AdditionalContext is the hook's plain stdout (Claude
	// Code's "hook success" text), not a JSON additionalContext.
	PlainOutput bool
	Stdout      string
	Stderr      string

	// Stopped: the hook answered continue: false (StopReason its
	// stopReason); SystemMessage is its systemMessage.
	Stopped       bool
	StopReason    string
	SystemMessage string
	// Event-specific answers (hookSpecificOutput): PermissionDenied's
	// retry, Elicitation's action and content, MessageDisplay's
	// displayContent, CwdChanged's and FileChanged's watchPaths,
	// WorktreeCreate's worktreePath, UserPromptExpansion's
	// suppressOriginalPrompt, PreSkillShellCommand's updatedInput.
	Retry                  bool
	Action                 string
	Content                json.RawMessage
	DisplayContent         *string
	WatchPaths             []string
	WorktreePath           string
	SuppressOriginalPrompt bool
	UpdatedInput           json.RawMessage
}

type stdoutDoc struct {
	Decision          string `json:"decision"`
	Reason            string `json:"reason"`
	AdditionalContext string `json:"additionalContext"`
	Continue          *bool  `json:"continue"`
	StopReason        string `json:"stopReason"`
	SystemMessage     string `json:"systemMessage"`
	Specific          struct {
		PermissionDecision       string `json:"permissionDecision"`
		PermissionDecisionReason string `json:"permissionDecisionReason"`
		AdditionalContext        string `json:"additionalContext"`
		// Decision answers a PermissionRequest.
		Decision *struct {
			Behavior string `json:"behavior"`
			Message  string `json:"message"`
		} `json:"decision"`
		Retry                  bool            `json:"retry"`
		Action                 string          `json:"action"`
		Content                json.RawMessage `json:"content"`
		DisplayContent         *string         `json:"displayContent"`
		WatchPaths             []string        `json:"watchPaths"`
		WorktreePath           string          `json:"worktreePath"`
		SuppressOriginalPrompt bool            `json:"suppressOriginalPrompt"`
		UpdatedInput           json.RawMessage `json:"updatedInput"`
	} `json:"hookSpecificOutput"`
}

type capBuffer struct {
	buf bytes.Buffer
	max int
}

func (c *capBuffer) Write(p []byte) (int, error) {
	if room := c.max - c.buf.Len(); room > 0 {
		if len(p) > room {
			c.buf.Write(p[:room])
		} else {
			c.buf.Write(p)
		}
	}
	return len(p), nil
}

func clip(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > maxMessage {
		s = s[:maxMessage] + "… (truncated)"
	}
	return s
}

// Runner executes hook commands.
type Runner struct {
	// Shell is the interpreter (default "sh"); it is invoked as
	// Shell -c <command>.
	Shell string
	// Env is appended to the daemon's environment for every hook.
	Env []string
	// TranscriptPath returns the transcript file of a session ("" when
	// there is none). It fills transcript_path, and
	// agent_transcript_path of SubagentStart and SubagentStop.
	TranscriptPath func(ctx context.Context, sessionID string) string
	// EnvFile returns the file the n-th hook (from 0) of an event may
	// write export statements to, for the session's later shell
	// commands ("" for an event that has none). The hook finds it in
	// SXH_ENV_FILE and CLAUDE_ENV_FILE.
	EnvFile func(sessionID, event string, n int) string
}

// Run executes one hook in dir with payload on stdin and waits for it,
// its timeout or ctx. It never returns an error: failures are described
// by the Outcome (a hook that cannot run does not block).
func (r *Runner) Run(ctx context.Context, h Hook, dir string, payload Payload) Outcome {
	return r.run(ctx, h, dir, payload, 0)
}

// run is Run for the n-th selected hook of a dispatch.
func (r *Runner) run(ctx context.Context, h Hook, dir string, payload Payload, n int) Outcome {
	out := Outcome{Hook: h, ExitCode: -1}
	if r != nil && r.TranscriptPath != nil && payload.SessionID != "" {
		if payload.TranscriptPath == "" {
			payload.TranscriptPath = r.TranscriptPath(ctx, payload.SessionID)
		}
		if payload.AgentID != "" && payload.AgentTranscriptPath == "" {
			payload.AgentTranscriptPath = r.TranscriptPath(ctx, payload.AgentID)
		}
	}
	timeout := TimeoutOf(h)
	input, err := json.Marshal(payload)
	if err != nil {
		out.Message = "hook payload: " + err.Error()
		return out
	}
	shell := "sh"
	if r != nil && r.Shell != "" {
		shell = r.Shell
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.Command(shell, "-c", h.Command)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"SXH_PROJECT_DIR="+dir,
		"CLAUDE_PROJECT_DIR="+dir,
		"SXH_HOOK_EVENT="+h.Event,
		"SXH_SESSION_ID="+payload.SessionID,
	)
	if r != nil {
		cmd.Env = append(cmd.Env, r.Env...)
		if r.EnvFile != nil && payload.SessionID != "" {
			if f := r.EnvFile(payload.SessionID, h.Event, n); f != "" {
				cmd.Env = append(cmd.Env, "SXH_ENV_FILE="+f, "CLAUDE_ENV_FILE="+f)
			}
		}
	}
	cmd.Stdin = bytes.NewReader(input)
	stdout := &capBuffer{max: maxOutput}
	stderr := &capBuffer{max: maxOutput}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	// Own process group so a timeout kills the whole tree; WaitDelay
	// stops Wait from hanging on pipes inherited by grandchildren. It is
	// also how long Wait lets the output copiers drain after the hook
	// exits, so it must not be short: under load a 500ms window lost the
	// stderr reason of an exit-2 block.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second

	start := time.Now()
	if err := cmd.Start(); err != nil {
		out.Message = "hook could not start: " + err.Error()
		return out
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var waitErr error
	select {
	case waitErr = <-done:
	case <-runCtx.Done():
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		waitErr = <-done
		out.TimedOut = errors.Is(runCtx.Err(), context.DeadlineExceeded)
	}
	out.Duration = time.Since(start)
	out.Stdout, out.Stderr = stdout.buf.String(), stderr.buf.String()

	if runCtx.Err() != nil {
		if out.TimedOut {
			out.Message = fmt.Sprintf("hook timed out after %s", timeout)
		} else {
			out.Message = "hook cancelled"
		}
		return out
	}
	if waitErr != nil {
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) && ee.ExitCode() >= 0 {
			out.ExitCode = ee.ExitCode()
		} else {
			out.Message = "hook failed: " + waitErr.Error()
			return out
		}
	} else {
		out.ExitCode = 0
	}

	switch out.ExitCode {
	case 0:
		var doc stdoutDoc
		trimmed := strings.TrimSpace(out.Stdout)
		if strings.HasPrefix(trimmed, "{") && json.Unmarshal([]byte(trimmed), &doc) == nil {
			out.Decision = strings.ToLower(doc.Decision)
			reason := doc.Reason
			if d := strings.ToLower(doc.Specific.PermissionDecision); d != "" {
				out.Decision = d
				if doc.Specific.PermissionDecisionReason != "" {
					reason = doc.Specific.PermissionDecisionReason
				}
			}
			if dd := doc.Specific.Decision; dd != nil && h.Event == PermissionRequest {
				out.Decision = strings.ToLower(dd.Behavior)
				if dd.Message != "" {
					reason = dd.Message
				}
			}
			sp := doc.Specific
			out.Retry, out.Action, out.Content = sp.Retry, strings.ToLower(sp.Action), sp.Content
			out.DisplayContent, out.WatchPaths, out.WorktreePath = sp.DisplayContent, sp.WatchPaths, sp.WorktreePath
			out.SuppressOriginalPrompt, out.UpdatedInput = sp.SuppressOriginalPrompt, sp.UpdatedInput
			out.SystemMessage = clip(doc.SystemMessage)
			if doc.Continue != nil && !*doc.Continue {
				out.Stopped, out.StopReason = true, clip(doc.StopReason)
				out.Decision = "block"
				if reason == "" {
					reason = doc.StopReason
				}
			}
			out.AdditionalContext = clip(doc.AdditionalContext)
			if out.AdditionalContext == "" {
				out.AdditionalContext = clip(doc.Specific.AdditionalContext)
			}
			if out.Decision == "block" || out.Decision == "deny" {
				out.Blocked = true
				if reason == "" {
					reason = "blocked by hook"
				}
			}
			out.Message = clip(reason)
			if out.Message == "" {
				out.Message = clip(doc.SystemMessage)
			}
		} else if h.Event == UserPromptSubmit || h.Event == SessionStart || h.Event == SubagentStart ||
			h.Event == UserPromptExpansion || h.Event == PostModelSwitch {
			// Plain stdout of these events is context for the model.
			out.AdditionalContext = clip(strings.TrimSpace(out.Stdout))
			out.PlainOutput = out.AdditionalContext != ""
		}
	case 2:
		out.Blocked = true
		out.Message = clip(out.Stderr)
		if out.Message == "" {
			out.Message = "blocked by hook (exit code 2)"
		}
	default:
		out.Message = clip(out.Stderr)
		if out.Message == "" {
			out.Message = fmt.Sprintf("hook exited with code %d", out.ExitCode)
		}
	}
	return out
}

// Result aggregates the hooks run for one event.
type Result struct {
	Outcomes []Outcome
	// Blocked is true when a hook blocked; Reason is its message, with
	// the label of the hook that blocked.
	Blocked bool
	Reason  string
	// Context collects the additionalContext of every hook that ran.
	Context []string
}

// Observer follows a dispatch: Start is called before each hook runs
// (index is 1-based, total the number of selected hooks), Done after it.
// Either may be nil.
type Observer struct {
	Start func(index, total int, h Hook)
	Done  func(o Outcome)
}

// Dispatch runs, in order, the hooks of list that apply to event and
// subject, stopping at the first one that blocks. observe is called
// after each hook (may be nil).
func (r *Runner) Dispatch(ctx context.Context, list []Hook, event, subject, dir string, payload Payload, observe func(Outcome)) Result {
	return r.DispatchObserved(ctx, list, event, subject, dir, payload, Observer{Done: observe})
}

// BlockReason words a blocking hook the way Claude Code shows it:
// "<Event>:<subject> hook error: [<command>]: <message>".
func BlockReason(event, subject string, o Outcome) string {
	label := event
	if subject != "" {
		label += ":" + subject
	}
	return fmt.Sprintf("%s hook error: [%s]: %s", label, o.Hook.Command, o.Message)
}

// DispatchObserved is Dispatch with a start callback (hook progress).
func (r *Runner) DispatchObserved(ctx context.Context, list []Hook, event, subject, dir string, payload Payload, obs Observer) Result {
	var res Result
	payload.HookEventName = event
	if payload.Cwd == "" {
		payload.Cwd = dir
	}
	selected := Select(list, event, subject)
	for i, h := range selected {
		if ctx.Err() != nil {
			break
		}
		if obs.Start != nil {
			obs.Start(i+1, len(selected), h)
		}
		o := r.run(ctx, h, dir, payload, i)
		res.Outcomes = append(res.Outcomes, o)
		if obs.Done != nil {
			obs.Done(o)
		}
		if o.AdditionalContext != "" {
			res.Context = append(res.Context, o.AdditionalContext)
		}
		if o.Blocked {
			res.Blocked = true
			res.Reason = BlockReason(event, subject, o)
			break
		}
	}
	return res
}
