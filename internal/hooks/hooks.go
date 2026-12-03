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
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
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
)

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
}

// DefaultTimeout bounds a hook without an explicit timeout (command,
// http and mcp_tool hooks; agent hooks too, as in Claude Code).
const DefaultTimeout = 60 * time.Second

// DefaultPromptTimeout bounds a prompt hook (Claude Code: 30 s).
const DefaultPromptTimeout = 30 * time.Second

// IfEvents are the events whose hooks honour "if" (Claude Code
// evaluates it on tool events only; elsewhere it is ignored).
var IfEvents = map[string]bool{PreToolUse: true, PostToolUse: true, PermissionRequest: true}

// maxOutput bounds captured stdout and stderr (each).
const maxOutput = 64 << 10

// maxMessage bounds the message fed to the model, the user or an event.
const maxMessage = 8 << 10

// Hook is one configured hook with its origin.
type Hook struct {
	Event   string
	Matcher string
	Command string
	Timeout time.Duration
	// Scope is "user", "project", "local", "managed" or "plugin"; Source names the file or
	// plugin that declared the hook.
	Scope  string
	Source string
	// StatusMessage is the activity-line text while the hook runs ("" =
	// the default, see StatusText).
	StatusMessage string

	// Type is the handler type (config.HookType*; "" = command). For
	// the types other than command, Command holds the label shown in
	// records and block reasons (the URL, the prompt, "server/tool").
	Type string
	// Args (exec form, no shell) and Shell ("bash", "powershell") of a
	// command hook.
	Args  []string
	Shell string
	// If is a permission-rule string the tool call must match (tool
	// events only; see Runner.If).
	If string
	// OnFailure "block" makes a failed hook block (Blocking).
	OnFailure string
	// Async runs a command hook in the background (Runner.AsyncDone);
	// AsyncRewake wakes the model when it exits with code 2.
	Async, AsyncRewake           bool
	RewakeMessage, RewakeSummary string
	// HTTP hooks.
	URL            string
	Headers        map[string]string
	AllowedEnvVars []string
	// Prompt and agent hooks.
	Prompt          string
	Model           string
	ContinueOnBlock bool
	// MCP tool hooks.
	Server string
	Tool   string
	Input  map[string]any
}

// HandlerType is the hook's handler type ("command" when unset).
func (h Hook) HandlerType() string {
	if h.Type == "" {
		return config.HookTypeCommand
	}
	return h.Type
}

// StatusText is the activity-line text of a hook: its statusMessage, or
// "running <Event> hooks" (the client appends "… n/m").
func (h Hook) StatusText() string {
	if s := strings.TrimSpace(h.StatusMessage); s != "" {
		return s
	}
	return "running " + h.Event + " hooks"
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

// FromSpec converts one configured hook.
func FromSpec(ev string, h config.HookSpec, scope, source string) Hook {
	out := Hook{
		Event: ev, Matcher: h.Matcher, Command: h.Command,
		Timeout: h.Timeout.D(), Scope: scope, Source: source,
		StatusMessage: h.StatusMessage,
		Type:          h.Type, Args: h.Args, Shell: h.Shell, If: h.If, OnFailure: h.OnFailure,
		URL: h.URL, Headers: h.Headers, AllowedEnvVars: h.AllowedEnvVars,
		Prompt: h.Prompt, Model: h.Model, ContinueOnBlock: h.ContinueOnBlock,
		Server: h.Server, Tool: h.Tool, Input: h.Input,
	}
	if out.HandlerType() == config.HookTypeCommand {
		out.Async, out.AsyncRewake = h.Async || h.AsyncRewake, h.AsyncRewake
		out.RewakeMessage, out.RewakeSummary = h.RewakeMessage, h.RewakeSummary
	}
	switch out.HandlerType() {
	case config.HookTypeHTTP:
		out.Command = h.URL
	case config.HookTypePrompt, config.HookTypeAgent:
		out.Command = h.Prompt
	case config.HookTypeMCPTool:
		out.Command = h.Server + "/" + h.Tool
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
func LoadProjectSettings(workspace string) ([]Hook, error) {
	return LoadSettingsFile(ProjectSettingsPath(workspace), "project")
}

// LoadSettingsFile reads the "hooks" key of one settings file (any scope
// of docs/config.md: user, project, local, managed) and labels the hooks
// with that scope. A missing file yields no hooks.
func LoadSettingsFile(p, scope string) ([]Hook, error) {
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	byEvent, err := ParseHooksJSON(b, "hooks")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	return FromConfig(byEvent, scope, p), nil
}

// ParseHooksJSON decodes a JSON document whose key (or, when key is "",
// the document itself) maps event names to hook lists, and validates it.
func ParseHooksJSON(b []byte, key string) (map[string][]config.HookSpec, error) {
	raw := json.RawMessage(b)
	if key != "" {
		var doc map[string]json.RawMessage
		if err := json.Unmarshal(b, &doc); err != nil {
			return nil, fmt.Errorf("invalid JSON: %w", err)
		}
		raw = doc[key]
		if len(raw) == 0 {
			return nil, nil
		}
	}
	var lists map[string]config.HookList
	if err := json.Unmarshal(raw, &lists); err != nil {
		return nil, fmt.Errorf("hooks: %w", err)
	}
	out := map[string][]config.HookSpec{}
	for ev, l := range lists {
		out[ev] = l
	}
	if err := config.ValidateHooks(out); err != nil {
		return nil, fmt.Errorf("hooks: %w", err)
	}
	return out, nil
}

// Match reports whether a matcher selects subject (a tool name, or the
// trigger of events without tools). "" and "*" match everything;
// alternatives are separated by "|"; each alternative is a glob.
func Match(matcher, subject string) bool {
	matcher = strings.TrimSpace(matcher)
	if matcher == "" || matcher == "*" {
		return true
	}
	for _, alt := range strings.Split(matcher, "|") {
		alt = strings.TrimSpace(alt)
		if alt == "" {
			continue
		}
		if alt == subject {
			return true
		}
		if ok, err := path.Match(alt, subject); err == nil && ok {
			return true
		}
	}
	return false
}

// Select returns the hooks of list that apply to event and subject, in
// order.
func Select(list []Hook, event, subject string) []Hook {
	var out []Hook
	for _, h := range list {
		if h.Event == event && Match(h.Matcher, subject) {
			out = append(out, h)
		}
	}
	return out
}

// Payload is the JSON document written to a hook's stdin. Field names
// follow Claude Code so existing hook scripts keep working; fields that
// do not apply to an event are omitted.
type Payload struct {
	SessionID     string `json:"session_id"`
	TurnID        string `json:"turn_id,omitempty"`
	Cwd           string `json:"cwd"`
	HookEventName string `json:"hook_event_name"`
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

	// SessionStart on resume (EXT-24, Claude Code's fields): the model
	// of the session, seconds since the last response, that response's
	// context window (input + cache read + cache write + output),
	// whether the prompt cache has likely expired, and the estimated
	// cost of re-caching the context (only for a priced model).
	Model                    string   `json:"model,omitempty"`
	SecondsSinceLastResponse *int64   `json:"seconds_since_last_response,omitempty"`
	ContextTokens            *int64   `json:"context_tokens,omitempty"`
	PromptCacheLikelyExpired *bool    `json:"prompt_cache_likely_expired,omitempty"`
	EstimatedCacheWriteUSD   *float64 `json:"estimated_cache_write_usd,omitempty"`
	// Stop: the turn's usage, when the provider reported it (EXT-24).
	Usage *TurnUsage `json:"usage,omitempty"`
}

// TurnUsage is the usage of a turn in a Stop hook input, with the
// field names of Anthropic's usage object. CostUSD is present only
// when every call of the turn was priced.
type TurnUsage struct {
	InputTokens              int64    `json:"input_tokens"`
	OutputTokens             int64    `json:"output_tokens"`
	CacheReadInputTokens     int64    `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64    `json:"cache_creation_input_tokens"`
	Requests                 int64    `json:"requests"`
	CostUSD                  *float64 `json:"cost_usd,omitempty"`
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
	// SystemMessage is the hook's systemMessage (shown to the user; an
	// async hook's reaches the model at the next turn).
	SystemMessage string
	Stdout        string
	Stderr        string
	// Failed is set when the hook failed (could not start, timed out,
	// exited with a code other than 0 or 2, answered invalid JSON, a
	// failed request or call): what onFailure "block" turns into a block.
	Failed bool
	// StopTurn is set when the block should also end the turn (a prompt
	// hook's ok: false without continueOnBlock, Claude Code's
	// preventContinuation).
	StopTurn bool
	// Impossible is a prompt hook's {"impossible": true} on Stop.
	Impossible bool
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

// Runner executes hooks.
type Runner struct {
	// Shell is the interpreter (default "sh"); it is invoked as
	// Shell -c <command>.
	Shell string
	// Env is appended to the daemon's environment for every hook.
	Env []string

	// HTTPClient sends http hooks (nil: a client that follows no
	// redirect).
	HTTPClient *http.Client
	// LookupEnv resolves the header variables of http hooks (nil:
	// os.LookupEnv).
	LookupEnv func(string) (string, bool)
	// Model makes the one model call of a prompt hook (nil: prompt
	// hooks fail with "prompt hooks are not available").
	Model ModelFunc
	// Agent runs the verifier of an agent hook and returns its final
	// text (nil: agent hooks fail).
	Agent AgentFunc
	// MCPTool calls the tool of an mcp_tool hook (nil: they fail).
	MCPTool MCPToolFunc
	// If reports whether a hook's "if" rule matches the tool call being
	// dispatched (nil: hooks with an "if" run).
	If func(rule string) bool
	// AsyncDone receives the outcome of an async hook once it ends (nil:
	// async hooks run in the foreground).
	AsyncDone func(o Outcome)
}

// Run executes one hook in dir with payload as its input and waits for
// it, its timeout or ctx. It never returns an error: failures are
// described by the Outcome (a hook that cannot run does not block,
// unless its onFailure is "block").
func (r *Runner) Run(ctx context.Context, h Hook, dir string, payload Payload) Outcome {
	var out Outcome
	switch h.HandlerType() {
	case config.HookTypeHTTP:
		out = r.runHTTP(ctx, h, payload)
	case config.HookTypePrompt:
		out = r.runPrompt(ctx, h, payload)
	case config.HookTypeAgent:
		out = r.runAgent(ctx, h, payload)
	case config.HookTypeMCPTool:
		out = r.runMCPTool(ctx, h, payload)
	default:
		out = r.runCommand(ctx, h, dir, payload)
	}
	applyOnFailure(&out)
	return out
}

// runCommand runs a command hook.
func (r *Runner) runCommand(ctx context.Context, h Hook, dir string, payload Payload) Outcome {
	out := Outcome{Hook: h, ExitCode: -1}
	timeout := h.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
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

	var cmd *exec.Cmd
	switch {
	case len(h.Args) > 0:
		// Exec form: the command is an executable, no shell parses it.
		cmd = exec.Command(h.Command, h.Args...)
	case h.Shell == "bash":
		cmd = exec.Command("bash", "-c", h.Command)
	case h.Shell == "powershell":
		cmd = exec.Command("pwsh", "-NoProfile", "-Command", h.Command)
	default:
		cmd = exec.Command(shell, "-c", h.Command)
	}
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"SXH_PROJECT_DIR="+dir,
		"CLAUDE_PROJECT_DIR="+dir,
		"SXH_HOOK_EVENT="+h.Event,
		"SXH_SESSION_ID="+payload.SessionID,
	)
	if r != nil {
		cmd.Env = append(cmd.Env, r.Env...)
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
		out.Failed = true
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
			out.Failed = true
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
			out.Failed = true
			return out
		}
	} else {
		out.ExitCode = 0
	}

	switch out.ExitCode {
	case 0:
		out.interpret(h, out.Stdout, true)
	case 2:
		out.Blocked = true
		out.Message = clip(out.Stderr)
		if out.Message == "" {
			out.Message = "blocked by hook (exit code 2)"
		}
	default:
		out.Failed = true
		out.Message = clip(out.Stderr)
		if out.Message == "" {
			out.Message = fmt.Sprintf("hook exited with code %d", out.ExitCode)
		}
	}
	return out
}

// interpret reads a successful hook's answer: a JSON object with a
// decision, a reason, additional context (Claude Code's hook output),
// or, when plainIsContext allows it, plain text that is context for the
// model on UserPromptSubmit, SessionStart and SubagentStart. Text that
// starts like a JSON object but does not parse marks the hook failed.
func (out *Outcome) interpret(h Hook, stdout string, plainIsContext bool) {
	var doc stdoutDoc
	trimmed := strings.TrimSpace(stdout)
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
		if doc.Continue != nil && !*doc.Continue {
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
		out.SystemMessage = clip(doc.SystemMessage)
		if out.Message == "" {
			out.Message = out.SystemMessage
		}
	} else if strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
		out.Failed = true
		out.Message = "hook output looks like a JSON object but is not valid JSON"
	} else if plainIsContext && (h.Event == UserPromptSubmit || h.Event == SessionStart || h.Event == SubagentStart) {
		// Plain stdout of these events is context for the model.
		out.AdditionalContext = clip(stdout)
	}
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
	var selected []Hook
	for _, h := range Select(list, event, subject) {
		if h.If != "" && IfEvents[event] && r != nil && r.If != nil && !r.If(h.If) {
			continue
		}
		if h.Async && r != nil && r.AsyncDone != nil {
			// Claude Code's async hooks: they run in the background and
			// cannot block; their answer arrives later.
			h, p := h, payload
			go func() { r.AsyncDone(r.Run(context.WithoutCancel(ctx), h, dir, p)) }()
			continue
		}
		selected = append(selected, h)
	}
	for i, h := range selected {
		if ctx.Err() != nil {
			break
		}
		if obs.Start != nil {
			obs.Start(i+1, len(selected), h)
		}
		o := r.Run(ctx, h, dir, payload)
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
