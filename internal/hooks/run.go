package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/config"
)

// Outcome is the result of running one hook.
type Outcome struct {
	Hook     Hook
	ExitCode int // -1 when the handler could not run or was killed
	// Blocked is true when the hook asked to stop the action: exit code
	// 2, stdout JSON with decision "block"/"deny", or a failure of an
	// onFailure "block" hook.
	Blocked  bool
	TimedOut bool
	// BadDecision: a PreToolUse permissionDecision that is not one of
	// allow, deny, ask, defer (the call went on unchecked).
	BadDecision bool
	// Failed: the hook could not start, timed out, was cancelled, or (for
	// http) answered with an error status.
	Failed   bool
	Duration time.Duration
	// Decision is the stdout JSON decision ("" when absent): "block",
	// "deny", "allow", "approve", "ask" or "defer".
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
	// JSON: stdout was a hook JSON document; Invalid: it looked like one
	// and was not (a non-blocking error, Message says why).
	JSON    bool
	Invalid bool

	// Stopped: the hook answered continue: false (StopReason its
	// stopReason); SystemMessage is its systemMessage.
	Stopped       bool
	StopReason    string
	SystemMessage string
	// TerminalSequence is the allow-listed terminal escape sequence the
	// hook asked to write (OSC 0/1/2/9/99/777 or BEL; "" when none or
	// refused).
	TerminalSequence string
	// Event-specific answers (hookSpecificOutput): PermissionDenied's
	// retry, Elicitation's action and content, MessageDisplay's
	// displayContent, CwdChanged's and FileChanged's watchPaths,
	// WorktreeCreate's worktreePath, UserPromptExpansion's
	// suppressOriginalPrompt, PreToolUse's, PermissionRequest's and
	// PreSkillShellCommand's updatedInput.
	Retry                  bool
	Action                 string
	Content                json.RawMessage
	DisplayContent         *string
	WatchPaths             []string
	WorktreePath           string
	SuppressOriginalPrompt bool
	UpdatedInput           json.RawMessage
	// PermissionRequest: updatedPermissions (Claude Code's permission
	// updates) and interrupt (end the turn with a denial).
	UpdatedPermissions json.RawMessage
	Interrupt          bool
	// PostToolUse: the result that replaces the tool's (raw JSON: a
	// string, or a tool's own result object).
	UpdatedToolOutput json.RawMessage
	// SessionStart / UserPromptSubmit: the session's new title;
	// SessionStart: reloadSkills and initialUserMessage (print mode).
	SessionTitle       string
	ReloadSkills       bool
	InitialUserMessage string
	// Async: the hook was started in the background (its own outcome is
	// delivered later through Runner.AsyncDone).
	Async bool
	// Background: the outcome of a hook that ran in the background (what
	// AsyncDone receives).
	Background bool
	// AnswerHeld: the hook is one of the person's own in a session
	// under CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG, so its answer was
	// held to what cannot grant; HeldDropped names what was ignored.
	AnswerHeld  bool
	HeldDropped []string
}

// NonBlockingError reports a hook that failed without blocking: an exit
// code other than 0 and 2, or a failure (Claude Code's "<hook> hook
// error" row with "Failed with non-blocking status code: …").
func (o Outcome) NonBlockingError() bool {
	return !o.Blocked && !o.Async && (o.ExitCode > 0 && o.ExitCode != 2 || o.Invalid || o.Failed && !o.cancelled())
}

// NoVerdict reports a PreToolUse hook that let the action go on without
// having checked it: it could not run, did not answer in time, or gave
// an answer that cannot be used. A command that ends with a code of its
// own (1, 7) gave its verdict; 126 and 127 mean it did not start
// (Claude Code 2.1.354, captures/cc-2.1.354/mcp-hook-reconnect).
func (o Outcome) NoVerdict() bool {
	if o.Hook.Event != PreToolUse || o.Blocked || o.Async {
		return false
	}
	return o.TimedOut || o.BadDecision || o.NonBlockingError() &&
		(o.Failed || o.Invalid || o.Hook.TypeOf() != config.HookCommand || o.ExitCode == 126 || o.ExitCode == 127)
}

func (o Outcome) cancelled() bool { return o.Message == "hook cancelled" }

type specificDoc struct {
	HookEventName            string `json:"hookEventName"`
	PermissionDecision       string `json:"permissionDecision"`
	PermissionDecisionReason string `json:"permissionDecisionReason"`
	AdditionalContext        string `json:"additionalContext"`
	// Decision answers a PermissionRequest.
	Decision *struct {
		Behavior           string          `json:"behavior"`
		Message            string          `json:"message"`
		UpdatedInput       json.RawMessage `json:"updatedInput"`
		UpdatedPermissions json.RawMessage `json:"updatedPermissions"`
		Interrupt          bool            `json:"interrupt"`
	} `json:"decision"`
	Retry                  bool            `json:"retry"`
	Action                 string          `json:"action"`
	Content                json.RawMessage `json:"content"`
	DisplayContent         *string         `json:"displayContent"`
	WatchPaths             []string        `json:"watchPaths"`
	WorktreePath           string          `json:"worktreePath"`
	SuppressOriginalPrompt bool            `json:"suppressOriginalPrompt"`
	UpdatedInput           json.RawMessage `json:"updatedInput"`
	UpdatedToolOutput      json.RawMessage `json:"updatedToolOutput"`
	UpdatedMCPToolOutput   json.RawMessage `json:"updatedMCPToolOutput"`
	SessionTitle           string          `json:"sessionTitle"`
	ReloadSkills           bool            `json:"reloadSkills"`
	InitialUserMessage     string          `json:"initialUserMessage"`
}

type stdoutDoc struct {
	Decision          string      `json:"decision"`
	Reason            string      `json:"reason"`
	AdditionalContext string      `json:"additionalContext"`
	Continue          *bool       `json:"continue"`
	StopReason        string      `json:"stopReason"`
	SystemMessage     string      `json:"systemMessage"`
	TerminalSequence  string      `json:"terminalSequence"`
	Specific          specificDoc `json:"hookSpecificOutput"`
}

// maxOutput bounds captured stdout and stderr (each).
const maxOutput = 1 << 20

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

// Runner executes hooks.
type Runner struct {
	// Shell, when set, replaces the shell of command hooks (tests); it is
	// invoked as Shell -c <command>.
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
	// Enrich fills the common input fields of a session's hook
	// (prompt_id, permission_mode, effort, scratchpad_dir, agent_id, …).
	Enrich func(ctx context.Context, event string, p *Payload)
	// If reports whether a hook's "if" rule matches the tool call of a
	// payload (nil: every rule matches).
	If func(rule string, p Payload) bool
	// Overflow stores a hook text over the 10,000-character cap (field:
	// additionalContext, systemMessage, initialUserMessage or stdout) and
	// returns the file it went to.
	Overflow func(sessionID, hookID, field, text string) (string, error)
	// Handlers of the types the daemon provides: prompt and agent hooks
	// ask a model, mcp_tool hooks call an MCP server, http hooks may be
	// refused by policy. A nil handler makes the hook fail.
	Prompt  func(ctx context.Context, h Hook, p Payload, prompt string) (Verdict, error)
	Agent   func(ctx context.Context, h Hook, p Payload, prompt, dir string) (Verdict, error)
	MCPTool func(ctx context.Context, h Hook, p Payload, args json.RawMessage) (text string, isError bool, err error)
	// HTTPAllowed checks an http hook against the managed allow-lists:
	// it returns "" when the URL may be called, else the refusal, and the
	// environment variables the headers may use (nil: the hook's own
	// allowedEnvVars).
	HTTPAllowed func(sessionID string, h Hook) (refusal string, envVars []string)
	// AsyncDone receives the outcome of a hook started in the background
	// (async, asyncRewake).
	AsyncDone func(event string, p Payload, o Outcome)
	// Once is told when a once hook ran (it is then removed).
	Once func(h Hook)
	// Warn takes the runner's warnings for the daemon log (nil: none).
	Warn func(msg string)
	// Attended reports whether a person drives the session (interactive
	// client) for CLAUDE_CODE_SESSION_ATTENDED.
	Attended func(sessionID string) bool
	// Entrypoint gives the session's CLAUDE_CODE_ENTRYPOINT (cli or
	// sdk-cli); nil or "": cli when attended, else sdk-cli.
	Entrypoint func(sessionID string) string
	// MainSession gives the session whose id a hook's input session_id
	// (with its transcript_path) and CLAUDE_CODE_SESSION_ID carry: a
	// subagent's main session (Claude Code runs subagents in the main
	// session's process); nil: the payload's session.
	MainSession func(sessionID string) string
	// AsyncContext gives the context a background hook runs under (its
	// cancellation kills the hook: print mode's teardown); nil: the
	// dispatch's context without its cancellation.
	AsyncContext func(ctx context.Context) context.Context

	asyncMu sync.Mutex
	asyncWG sync.WaitGroup
	// agentSlots bounds the prompt and agent hooks that run at once.
	agentSlots chan struct{}
	slotsOnce  sync.Once
}

// maxModelHooks is how many prompt and agent hooks run at once (Claude
// Code's limit of 12).
const maxModelHooks = 12

func (r *Runner) slots() chan struct{} {
	r.slotsOnce.Do(func() { r.agentSlots = make(chan struct{}, maxModelHooks) })
	return r.agentSlots
}

// Run executes one hook in dir with payload on stdin and waits for it,
// its timeout or ctx. It never returns an error: failures are described
// by the Outcome (a hook that cannot run does not block, unless its
// onFailure is "block").
func (r *Runner) Run(ctx context.Context, h Hook, dir string, payload Payload) Outcome {
	if payload.HookEventName == "" {
		payload.HookEventName = h.Event
	}
	if payload.Cwd == "" {
		payload.Cwd = dir
	}
	r.enrich(ctx, h.Event, &payload)
	return r.run(ctx, h, dir, payload, 0)
}

// Input is the JSON a hook of the event would read for payload.
func (r *Runner) Input(ctx context.Context, event string, payload Payload) []byte {
	if payload.HookEventName == "" {
		payload.HookEventName = event
	}
	r.enrich(ctx, event, &payload)
	b, _ := json.Marshal(payload.wire())
	return b
}

// enrich fills transcript paths and the common fields.
func (r *Runner) enrich(ctx context.Context, event string, payload *Payload) {
	if r == nil {
		return
	}
	if r.TranscriptPath != nil && payload.SessionID != "" {
		if payload.TranscriptPath == "" {
			payload.TranscriptPath = r.TranscriptPath(ctx, payload.SessionID)
		}
		if payload.AgentID != "" && payload.AgentTranscriptPath == "" &&
			(event == SubagentStart || event == SubagentStop) {
			payload.AgentTranscriptPath = r.TranscriptPath(ctx, payload.AgentID)
		}
	}
	if r.Enrich != nil {
		r.Enrich(ctx, event, payload)
	}
	if r.MainSession != nil && payload.SessionID != "" && payload.mainSession == "" {
		if main := r.MainSession(payload.SessionID); main != "" && main != payload.SessionID {
			payload.mainSession = main
			if r.TranscriptPath != nil {
				payload.mainTranscript = r.TranscriptPath(ctx, main)
			}
		}
	}
	if !CarriesMode(event) {
		payload.PermissionMode = ""
	}
	if !CarriesEffort(event) {
		payload.Effort = nil
	}
}

// run is Run for the n-th selected hook of a dispatch.
func (r *Runner) run(ctx context.Context, h Hook, dir string, payload Payload, n int) Outcome {
	if h.Async && h.TypeOf() == config.HookCommand {
		return r.runAsync(ctx, h, dir, payload, n)
	}
	start := time.Now()
	if h.TypeOf() == config.HookCommand && r != nil && r.AsyncDone != nil {
		return r.runWatched(ctx, h, dir, payload, n, start)
	}
	rw := r.execute(ctx, h, dir, payload, n)
	o := r.outcome(h, payload, rw)
	o.Duration = time.Since(start)
	if r != nil && r.Once != nil && h.Once {
		r.Once(h)
	}
	return o
}

// runWatched runs a command hook that may say, with {"async": true} as
// its first line of output, that it goes on in the background. Claude
// Code 2.1.358 (live, parity runs oddhooks/pre-async-slow and
// pre-async-ctx: a PreToolUse hook that prints {"async": true}, sleeps
// a second and prints its answer): the call runs at once, and what the
// hook says later reaches the model with its next request. Until that
// line the hook is waited for as any other; after it, it ends as a hook
// configured with "async": true does (AsyncDone), judged by what it
// printed after the line.
func (r *Runner) runWatched(ctx context.Context, h Hook, dir string, payload Payload, n int, start time.Time) Outcome {
	said := &asyncSaid{ch: make(chan struct{})}
	// The hook keeps the dispatch's values and is cut with it only
	// while it is waited for; in the background it ends with
	// AsyncContext (print mode's teardown).
	bg, cancel := context.WithCancel(context.WithValue(context.WithoutCancel(ctx), asyncSaidKey{}, said))
	done := make(chan raw, 1)
	ended := make(chan struct{})
	r.asyncWG.Add(1)
	go func() {
		defer r.asyncWG.Done()
		defer close(ended)
		done <- r.execute(bg, h, dir, payload, n)
	}()
	if r.AsyncContext != nil {
		teardown := r.AsyncContext(ctx)
		go func() {
			select {
			case <-teardown.Done():
				cancel()
			case <-ended:
			}
		}()
	}
	finish := func(rw raw) Outcome {
		o := r.outcome(h, payload, rw)
		o.Duration = time.Since(start)
		if r.Once != nil && h.Once {
			r.Once(h)
		}
		return o
	}
	select {
	case rw := <-done:
		cancel()
		return finish(rw)
	case <-ctx.Done():
		cancel() // the caller gave up: the hook ends with it
		return finish(<-done)
	case <-said.ch:
	}
	r.asyncWG.Add(1)
	go func() {
		defer r.asyncWG.Done()
		defer cancel()
		rw := <-done
		rw.stdout = afterAsyncAnswer(rw.stdout)
		o := finish(rw)
		o.Background = true
		r.AsyncDone(h.Event, payload, o)
	}()
	return Outcome{Hook: h, ExitCode: 0, Async: true}
}

// wire is the payload as a hook reads it: a subagent's hook carries its
// main session's session_id and transcript_path, as in Claude Code.
func (p Payload) wire() Payload {
	if p.mainSession != "" {
		p.SessionID = p.mainSession
		if p.mainTranscript != "" {
			p.TranscriptPath = p.mainTranscript
		}
	}
	return p
}

// execute runs the handler of a hook under its timeout.
func (r *Runner) execute(ctx context.Context, h Hook, dir string, payload Payload, n int) raw {
	timeout := TimeoutOf(h)
	input, err := json.Marshal(payload.wire())
	if err != nil {
		return raw{exitCode: -1, failure: "hook payload: " + err.Error()}
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var rw raw
	switch h.TypeOf() {
	case config.HookHTTP:
		rw = r.runHTTP(runCtx, h, payload, input)
	case config.HookPrompt, config.HookAgent:
		rw = r.runModel(runCtx, h, payload, input, dir)
	case config.HookMCPTool:
		rw = r.runMCPTool(runCtx, h, payload, input)
	default:
		rw = r.runCommand(runCtx, h, dir, payload, input, n)
	}
	if rw.failure == "" && runCtx.Err() != nil && rw.exitCode < 0 {
		rw.timedOut = ctx.Err() == nil
		rw.cancelled = !rw.timedOut
	}
	switch {
	case rw.timedOut:
		rw.failure = describeTimeout(timeout)
	case rw.cancelled:
		rw.failure = "hook cancelled"
	}
	return rw
}

// failureIgnored lists the events where onFailure "block" does nothing
// (Claude Code: Stop, SubagentStop, TaskCompleted, TeammateIdle; for
// mcp_tool also Setup and SessionStart; async hooks).
func failureIgnored(h Hook) bool {
	switch h.Event {
	case Stop, SubagentStop, TaskCompleted, TeammateIdle:
		return true
	case Setup, SessionStart:
		return h.TypeOf() == config.HookMCPTool
	}
	return h.Async || h.AsyncRewake
}

// failBlocks reports whether a failure of h blocks: onFailure "block"
// on a command (not async), http or mcp_tool hook (prompt and agent
// hooks have no onFailure).
func failBlocks(h Hook) bool {
	if personalFailBlocks(h) {
		return true
	}
	if failureIgnored(h) || h.OnFailure != "block" {
		return false
	}
	switch h.TypeOf() {
	case config.HookCommand, config.HookHTTP, config.HookMCPTool:
		return true
	}
	return false
}

// failureBlockText is Claude Code's message of a failure that blocks
// because of onFailure: "[<hook>]: failed|timed out; blocking because
// onFailure is \"block\"", then the stderr. An mcp_tool hook's says
// that its server gave no usable answer, and names the failure's class
// in place of the server's words (class: raw.mcpFailure).
func failureBlockText(h Hook, label string, timedOut bool, detail, class string) string {
	what := "failed"
	if timedOut {
		what = "timed out"
	}
	if label == "" && !personalFailBlocks(h) {
		label = h.Label()
	}
	if personalFailBlocks(h) {
		// Claude Code: the person's own hook comes before onFailure.
		msg := "[" + personalLabel(h, label) + "]: " + what + "; " + personalFailText
		if d := personalDetail(h, detail); d != "" {
			msg += "\n" + d
		}
		return msg
	}
	if h.TypeOf() == config.HookMCPTool {
		msg := "[" + h.Label() + "]: " + what + "; " + mcpFailBlocking
		if timedOut {
			detail = ""
		}
		if d := mcpFailureDetail(h, class, detail); d != "" {
			msg += "\n" + d
		}
		return msg
	}
	msg := "[" + label + "]: " + what + "; blocking because onFailure is \"block\""
	if d := strings.TrimSpace(detail); d != "" {
		msg += "\n" + d
	}
	return msg
}

// outcome reads what a handler produced.
func (r *Runner) outcome(h Hook, p Payload, rw raw) Outcome {
	out := Outcome{Hook: h, ExitCode: rw.exitCode, Stdout: rw.stdout, Stderr: rw.stderr, TimedOut: rw.timedOut, AnswerHeld: h.Personal}
	if personalFailBlocks(h) && r != nil && r.Warn != nil {
		// Claude Code's log line of a personal hook's failure.
		defer func() {
			if out.Blocked && out.Failed {
				what := "failed"
				if out.TimedOut {
					what = "timed out"
				}
				r.Warn("Hooks: " + h.Event + " " + h.TypeOf() + " hook " + what + "; blocking (personal hook, CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG)")
			}
		}()
	}
	if rw.failure != "" {
		out.ExitCode = -1
		out.Failed = true
		out.Message = rw.failure
		if !rw.cancelled && failBlocks(h) {
			out.Blocked = true
			detail := rw.stderr + "\n" + rw.failure
			if h.TypeOf() == config.HookMCPTool {
				detail = rw.failure
			}
			out.Message = failureBlockText(h, rw.label, rw.timedOut, detail, rw.mcpFailure)
		}
		return out
	}
	switch out.ExitCode {
	case 0:
		trimmed := strings.TrimSpace(out.Stdout)
		if h.Event == PreCompact {
			// PreCompact's stdout is compaction instructions as it is; only
			// a "block" decision is read from JSON.
			var doc stdoutDoc
			if strings.HasPrefix(trimmed, "{") && json.Unmarshal([]byte(trimmed), &doc) == nil && strings.EqualFold(doc.Decision, "block") {
				out.JSON, out.Blocked, out.Decision = true, true, "block"
				out.Message = nonEmpty(clip(doc.Reason), "Blocked by hook")
				return out
			}
			out.AdditionalContext = PreCompactText(h, trimmed)
			out.PlainOutput = out.AdditionalContext != ""
			return out
		}
		if strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
			var doc stdoutDoc
			dec := json.NewDecoder(strings.NewReader(trimmed))
			err := dec.Decode(&doc)
			if err == nil && dec.More() {
				break // several JSON documents: plain text
			}
			if err == nil {
				out.JSON = true
				r.readJSON(&out, h, p, doc)
				return out
			}
			// Claude Code's message for a broken JSON answer (non-blocking;
			// a failure of an onFailure "block" hook).
			out.Message = "Hook output looks like a JSON object but is not valid JSON — " + err.Error() +
				". Emit the payload with a JSON encoder (jq, ConvertTo-Json, json.dumps) rather than string concatenation so backslashes and quotes inside strings are escaped."
			out.Invalid = true
			if failBlocks(h) {
				out.Blocked, out.Failed = true, true
				out.Message = failureBlockText(h, "", false, out.Message, mcpFailInvalid)
			}
			return out
		}
		switch h.Event {
		case UserPromptSubmit, SessionStart, SubagentStart, UserPromptExpansion, PostModelSwitch, Setup:
			// Plain stdout of these events is context for the model.
			out.AdditionalContext = r.capText(p, "stdout", trimmed)
			out.PlainOutput = out.AdditionalContext != ""
		}
	case 2:
		out.Blocked = true
		out.Message = clip(out.Stderr)
		if out.Message == "" {
			out.Message = "No stderr output"
		}
	default:
		out.Message = clip(out.Stderr)
		if out.Message == "" {
			out.Message = "No stderr output"
		}
		if failBlocks(h) {
			out.Blocked, out.Failed = true, true
			out.Message = failureBlockText(h, "", false, out.Stderr, rw.mcpFailure)
		}
	}
	return out
}

// readJSON applies a hook JSON document to an outcome.
func (r *Runner) readJSON(out *Outcome, h Hook, p Payload, doc stdoutDoc) {
	sp := doc.Specific
	if sp.HookEventName != "" && sp.HookEventName != h.Event {
		// Claude Code refuses the whole answer (a non-blocking error).
		out.JSON, out.Invalid = false, true
		out.Message = "Hook returned incorrect event name: expected '" + h.Event + "' but got '" + sp.HookEventName + "'. Full stdout: " + clip(out.Stdout)
		return
	}
	if h.Personal {
		// CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG: the answer of one of
		// the person's own hooks is held to what cannot grant.
		out.AnswerHeld = true
		if out.HeldDropped = holdPersonal(&doc, h, p); len(out.HeldDropped) > 0 && r != nil && r.Warn != nil {
			r.Warn(h.Event + " hook from your own files (CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG): ignored " + strings.Join(out.HeldDropped, ", "))
		}
		sp = doc.Specific
	}
	out.Decision = strings.ToLower(doc.Decision)
	reason := doc.Reason
	if d := strings.ToLower(sp.PermissionDecision); d != "" && (h.Event == PreToolUse || h.Event == PreSkillShellCommand || h.Event == PreModelSwitch) {
		out.Decision = d
		if sp.PermissionDecisionReason != "" {
			reason = sp.PermissionDecisionReason
		}
		if _, known := decisionRank[d]; !known && h.Event == PreToolUse {
			// Not one of allow, deny, ask, defer: the hook gave no
			// usable answer and the call goes on unchecked (Claude Code
			// 2.1.358, live, parity run oddhooks/pre-bogus-decision).
			out.Decision, out.BadDecision = "", true
		}
	}
	if dd := sp.Decision; dd != nil && h.Event == PermissionRequest {
		out.Decision = strings.ToLower(dd.Behavior)
		if dd.Message != "" {
			reason = dd.Message
		}
		out.UpdatedPermissions, out.Interrupt = dd.UpdatedPermissions, dd.Interrupt
		if len(dd.UpdatedInput) > 0 && string(dd.UpdatedInput) != "null" {
			out.UpdatedInput = dd.UpdatedInput
		}
	}
	out.Retry, out.Action, out.Content = sp.Retry, strings.ToLower(sp.Action), sp.Content
	out.DisplayContent, out.WatchPaths, out.WorktreePath = sp.DisplayContent, sp.WatchPaths, sp.WorktreePath
	out.SuppressOriginalPrompt = sp.SuppressOriginalPrompt
	if len(sp.UpdatedInput) > 0 && string(sp.UpdatedInput) != "null" && out.UpdatedInput == nil {
		out.UpdatedInput = sp.UpdatedInput
	}
	if h.Event == PostToolUse {
		switch {
		case len(sp.UpdatedToolOutput) > 0 && string(sp.UpdatedToolOutput) != "null":
			out.UpdatedToolOutput = sp.UpdatedToolOutput
		case len(sp.UpdatedMCPToolOutput) > 0 && string(sp.UpdatedMCPToolOutput) != "null":
			out.UpdatedToolOutput = sp.UpdatedMCPToolOutput
		}
	}
	if h.Event == SessionStart || h.Event == UserPromptSubmit {
		out.SessionTitle = strings.TrimSpace(sp.SessionTitle)
	}
	if h.Event == SessionStart {
		out.ReloadSkills = sp.ReloadSkills
		out.InitialUserMessage = r.capText(p, "initialUserMessage", sp.InitialUserMessage)
	}
	out.TerminalSequence = TerminalSequence(doc.TerminalSequence)
	out.SystemMessage = r.capText(p, "systemMessage", doc.SystemMessage)
	if doc.Continue != nil && !*doc.Continue {
		out.Stopped, out.StopReason = true, clip(doc.StopReason)
		// A PreToolUse hook's continue: false does not refuse the call:
		// Claude Code 2.1.358 runs it and ends the turn after it (live,
		// parity run oddhooks/pre-continue-false: the tool's result,
		// then terminal_reason "hook_stopped").
		if h.Event != PreToolUse {
			out.Decision = "block"
			if reason == "" {
				reason = doc.StopReason
			}
		}
	}
	out.AdditionalContext = r.capText(p, "additionalContext", doc.AdditionalContext)
	if out.AdditionalContext == "" {
		out.AdditionalContext = r.capText(p, "additionalContext", sp.AdditionalContext)
	}
	switch out.Decision {
	case "block", "deny":
		out.Blocked = true
		if reason == "" {
			reason = "Blocked by hook"
		}
	case "approve":
		out.Decision = "allow"
	}
	out.Message = clip(reason)
	if out.Message == "" && !out.Blocked {
		out.Message = clip(doc.SystemMessage)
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
	// Decision is the aggregated permission decision of PreToolUse
	// hooks, by Claude Code's precedence deny > defer > ask > allow ("" when
	// no hook decided); DecisionReason its reason and DecisionHook the
	// hook that gave it.
	Decision       string
	DecisionReason string
	DecisionHook   *Outcome
	// UpdatedInput is the last updatedInput a hook gave.
	UpdatedInput json.RawMessage
}

// Observer follows a dispatch: Start is called before each hook runs
// (index is 1-based, total the number of selected hooks), Done after it.
// Either may be nil.
type Observer struct {
	Start func(index, total int, h Hook)
	Done  func(o Outcome)
}

// Dispatch runs the hooks of list that apply to event and subject.
// observe is called after each hook (may be nil).
func (r *Runner) Dispatch(ctx context.Context, list []Hook, event, subject, dir string, payload Payload, observe func(Outcome)) Result {
	return r.DispatchObserved(ctx, list, event, subject, dir, payload, Observer{Done: observe})
}

// HookName is Claude Code's name of an event's hooks in messages:
// "<Event>:<subject>", or the event alone.
func HookName(event, subject string) string {
	if subject != "" {
		return event + ":" + subject
	}
	return event
}

// BlockingError is a blocking hook's error as Claude Code words it: for
// exit code 2 "[<command>]: <stderr>" (with "This hook comes from the
// <plugin> plugin." for a plugin's hook), for a JSON decision its reason.
func BlockingError(o Outcome) string {
	if o.JSON || o.Failed {
		return o.Message
	}
	msg := "[" + o.Hook.Label() + "]: " + o.Message
	if o.Hook.Plugin != "" {
		msg += "\nThis hook comes from the " + o.Hook.Plugin + " plugin."
	}
	return msg
}

// BlockReason words a blocking hook the way Claude Code shows it to the
// model: "<Event>:<subject> hook error: <blocking error>".
func BlockReason(event, subject string, o Outcome) string {
	return HookName(event, subject) + " hook error: " + BlockingError(o)
}

func nonEmpty(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// dedupKey identifies identical handlers (Claude Code 2.1.337's rB/wM):
// the same handler from several settings files runs once; a plugin's or
// a skill's hooks dedupe only within their own root. Headers are not
// part of an http hook's key.
func dedupKey(h Hook) string {
	var body string
	switch h.TypeOf() {
	case config.HookHTTP:
		body = "http\x00" + h.URL + "\x00" + h.If
	case config.HookMCPTool:
		in := string(h.Input)
		if in == "" || in == "null" {
			in = "{}"
		}
		body = "mcp_tool\x00" + h.Server + "\x00" + h.Tool + "\x00" + in + "\x00" + h.If
	case config.HookPrompt, config.HookAgent:
		body = h.TypeOf() + "\x00" + h.Prompt + "\x00" + h.If
	default:
		shell := h.Shell
		if shell == "" {
			shell = "bash"
		}
		args, _ := json.Marshal(h.Args)
		body = "command\x00" + shell + "\x00" + h.Command + "\x00" + string(args) + "\x00" + h.If
	}
	return h.root() + "\x00" + body
}

// Selected returns the hooks a dispatch would run: those matching the
// event and subject whose "if" rule matches the call, identical handlers
// once.
func (r *Runner) Selected(list []Hook, event, subject string, payload Payload) []Hook {
	var out []Hook
	seen := map[string]bool{}
	for _, h := range Select(list, event, subject) {
		if h.If != "" {
			// Claude Code evaluates "if" on tool events only; elsewhere the
			// hook does not run ("cannot be evaluated for non-tool event").
			if !ifEvents[event] || r != nil && r.If != nil && !r.If(h.If, payload) {
				continue
			}
		}
		if h.TypeOf() == config.HookHTTP && (event == SessionStart || event == Setup) {
			continue // HTTP hooks are not supported for SessionStart and Setup
		}
		k := dedupKey(h)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, h)
	}
	return out
}

// ifEvents are the events whose hooks' "if" rule is evaluated (on the
// others it is ignored).
var ifEvents = map[string]bool{
	PreToolUse: true, PostToolUse: true, PostToolUseFailure: true,
	PermissionRequest: true, PermissionDenied: true, PreSkillShellCommand: true,
}

// decisionRank is Claude Code's precedence of PreToolUse decisions.
var decisionRank = map[string]int{"allow": 1, "ask": 2, "defer": 3, "deny": 4, "block": 4}

// DispatchObserved is Dispatch with a start callback (hook progress).
// The selected hooks run in parallel; their outcomes come back in the
// order of the list, and the result aggregates them all.
func (r *Runner) DispatchObserved(ctx context.Context, list []Hook, event, subject, dir string, payload Payload, obs Observer) Result {
	var res Result
	payload.HookEventName = event
	if payload.Cwd == "" {
		payload.Cwd = dir
	}
	r.enrich(ctx, event, &payload)
	selected := r.Selected(list, event, subject, payload)
	if len(selected) == 0 || ctx.Err() != nil {
		return res
	}
	outs := make([]Outcome, len(selected))
	var obsMu sync.Mutex
	var wg sync.WaitGroup
	if obs.Start != nil {
		// Every hook starts at once; they are announced in list order.
		for i, h := range selected {
			obs.Start(i+1, len(selected), h)
		}
	}
	for i, h := range selected {
		wg.Add(1)
		go func() {
			defer wg.Done()
			model := h.TypeOf() == config.HookPrompt || h.TypeOf() == config.HookAgent
			if model {
				select {
				case r.slots() <- struct{}{}:
					defer func() { <-r.slots() }()
				case <-ctx.Done():
					outs[i] = Outcome{Hook: h, ExitCode: -1, Failed: true, Message: "hook cancelled"}
					return
				}
			}
			o := r.run(ctx, h, dir, payload, i)
			outs[i] = o
			if obs.Done != nil {
				obsMu.Lock()
				obs.Done(o)
				obsMu.Unlock()
			}
		}()
	}
	wg.Wait()
	res.Outcomes = outs
	for i := range outs {
		o := &outs[i]
		if o.AdditionalContext != "" {
			res.Context = append(res.Context, o.AdditionalContext)
		}
		if len(o.UpdatedInput) > 0 {
			res.UpdatedInput = o.UpdatedInput
		}
		if o.Blocked {
			// The last hook that blocked is the one named (Claude Code
			// 2.1.358, live, parity run oddhooks/two-hooks).
			res.Blocked = true
			res.Reason = BlockReason(event, subject, *o)
		}
		d := o.Decision
		if o.Blocked {
			d = "deny"
		}
		if decisionRank[d] > decisionRank[res.Decision] {
			res.Decision, res.DecisionReason, res.DecisionHook = d, o.Message, o
		}
	}
	return res
}

// Wait waits for the hooks started in the background (print mode's
// teardown kills them through their context instead).
func (r *Runner) Wait() { r.asyncWG.Wait() }

// runAsync starts a command hook in the background: it cannot block,
// and its outcome goes to AsyncDone when it ends.
func (r *Runner) runAsync(ctx context.Context, h Hook, dir string, payload Payload, n int) Outcome {
	bg := context.WithoutCancel(ctx)
	if r != nil && r.AsyncContext != nil {
		bg = r.AsyncContext(ctx)
	}
	r.asyncWG.Add(1)
	go func() {
		defer r.asyncWG.Done()
		start := time.Now()
		hh := h
		hh.Async = false
		rw := r.execute(bg, hh, dir, payload, n)
		o := r.outcome(hh, payload, rw)
		o.Duration = time.Since(start)
		if r.Once != nil && h.Once {
			r.Once(h)
		}
		if r.AsyncDone != nil {
			o.Background = true
			r.AsyncDone(h.Event, payload, o)
		}
	}()
	return Outcome{Hook: h, ExitCode: 0, Async: true}
}

// Which common fields an event's input carries (Claude Code 2.1.337):
// permission_mode and effort on the tool and stop events, the mode
// alone on the prompt and task events, effort alone on StopFailure.
var (
	modeEvents = map[string]bool{
		PreToolUse: true, PostToolUse: true, PostToolUseFailure: true, PostToolBatch: true,
		PermissionDenied: true, PermissionRequest: true, Stop: true, SubagentStop: true,
		Interrupt: true, PreSkillShellCommand: true,
		UserPromptSubmit: true, UserPromptExpansion: true, TeammateIdle: true,
		TaskCreated: true, TaskCompleted: true, Elicitation: true, ElicitationResult: true,
	}
	effortEvents = map[string]bool{
		PreToolUse: true, PostToolUse: true, PostToolUseFailure: true, PostToolBatch: true,
		PermissionDenied: true, PermissionRequest: true, Stop: true, SubagentStop: true,
		Interrupt: true, PreSkillShellCommand: true, StopFailure: true,
	}
)

// CarriesMode and CarriesEffort report whether an event's input has
// permission_mode and effort.
func CarriesMode(event string) bool   { return modeEvents[event] }
func CarriesEffort(event string) bool { return effortEvents[event] }
