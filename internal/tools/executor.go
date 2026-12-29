package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/observability"
)

// Gate authorises one tool execution before it runs; it is satisfied by
// the permission engine (allow/deny immediately) or the approval service
// (blocks until a decision or timeout). The tools package deliberately
// knows nothing about how the decision is reached.
type Gate interface {
	// Check returns (approved, reason). err signals infrastructure failure.
	Check(ctx context.Context, req CheckRequest) (bool, string, error)
}

// AmendGate is optionally implemented by a Gate: CheckAmended asks the
// policy about the input an approver put in place of the call's input
// (updatedInput). Only a deny refuses it: the approver already answered
// the prompt, so an "ask" passes.
type AmendGate interface {
	CheckAmended(ctx context.Context, req CheckRequest) (bool, string, error)
}

// DataApprovalNote is the result data key of the note a person typed
// with their "Yes" to the call's prompt (Claude Code's "Yes, <note>"):
// the model gets it after the call's result.
const DataApprovalNote = "approval_note"

// ReadOnlyAllowReason is a gate's reason for a read-only command it let
// run without a rule (outside auto mode).
const ReadOnlyAllowReason = "read-only command"

// DataRefused is the result data key of a call that was refused before
// it ran: RefusedByPermission by the permission check (a deny rule, a
// mode, a setting that denies instead of asking, the person's "No"; not
// the auto mode classifier, whose refusals carry auto_mode instead),
// RefusedByHook by a PreToolUse hook. The tool_result item carries it
// as `refused` (feature tool_result_refused): clients draw such a call
// as one that did not run, not as one that failed.
const (
	DataRefused         = "refused"
	RefusedByPermission = "permission"
	RefusedByHook       = "hook"
)

// AutoReadOnlyReason is that reason in auto mode, where the command ran
// without the classifier.
const AutoReadOnlyReason = "auto mode: read-only command"

// SandboxAllowReason is a gate's reason for a sandboxed command that
// sandbox.auto_allow let run without a rule.
const SandboxAllowReason = "runs inside the sandbox (sandbox.auto_allow)"

// DataAllowedBy is the result data key that says why the policy let a
// call run: "read_only" for a read-only command (Claude Code's
// permission_decision reason_type subcommandResults), "sandbox" for a
// sandboxed command under sandbox.auto_allow (reason_type other), "rule"
// for a call an allow rule names (reason_type rule; feature
// tool_allowed_by_rule), "rule_parts" for a shell command whose commands
// each have a rule of their own (reason_type subcommandResults), "hook"
// for a call a PreToolUse hook allowed (source and reason_type hook).
const DataAllowedBy = "allowed_by"

// DataInputIssues is the result data key of a call whose input the
// schema refused: the validator's own message, its list of issues as
// indented JSON behind "InputValidationError: " (feature
// tool_input_issues; Claude Code's stream-json writes it as the call's
// tool_use_result where the model reads sentences).
const DataInputIssues = "input_issues"

// DataToolUseResult is the result data key of a result's fields as an
// object, where the output is their text for the model: what Claude
// Code's stream-json writes as the call's tool_use_result (a notebook's
// cells, ToolSearch's matches, SendMessage's outcome; feature
// tool_use_result). Print mode writes it as it is.
const DataToolUseResult = "tool_use_result"

// refusedInputData is the result data of a call the schema refused.
func refusedInputData(name string, start time.Time, issues string) map[string]any {
	data := map[string]any{"tool": name, "duration_ms": time.Since(start).Milliseconds()}
	if issues != "" {
		data[DataInputIssues] = issues
	}
	return data
}

// DataInputChanged is the result data key of a call that ran with an
// input a PreToolUse hook changed (feature tool_input_changed; Claude
// Code's tool_result_meta input_changed).
const DataInputChanged = "input_changed"

// DataAllowedRule is the result data key of the allow rule that let a
// call run, as written ("Bash(echo *)"; with allowed_by "rule" or
// "rule_parts", feature tool_allowed_rule). Print mode reads it to
// tell a rule on the whole tool from one on a command: Claude Code
// checks a line of several commands against such a rule command by
// command (reason_type subcommandResults).
const DataAllowedRule = "allowed_rule"

// RulesOfPartsSuffix ends a gate's allow reason for a shell command of
// several commands that no rule names whole: each is allowed by a rule
// of its own (result data allowed_by "rule_parts"; Claude Code's
// reason_type subcommandResults: 2.1.358, live, parity run oddbg3).
const RulesOfPartsSuffix = " and the rules of the other commands"

// AllowedByRule reports whether a gate's allow reason names an allow
// rule somebody wrote (the settings, the command line, a grant):
// "matched <scope> settings rule <text>" or "allowed by … settings rule
// <text>". A rule of the daemon's configuration is sxh's own default,
// not such a rule, and neither is a hook's allow.
func AllowedByRule(reason string) bool {
	return (strings.HasPrefix(reason, "matched ") || strings.HasPrefix(reason, "allowed by ")) && strings.Contains(reason, "settings rule ")
}

// CheckRequest identifies the execution a gate decision covers.
type CheckRequest struct {
	SessionID   string
	TurnID      string
	Tool        string
	Operation   string
	Resource    string
	RequestedBy string
	// Approval context (B9): the model's call id, the raw tool input, a
	// one-line human summary (for Bash the command) and the
	// tool's declared effects.
	CallID  string
	Input   json.RawMessage
	Summary string
	Effects []Effect
	// WorkingDirs and Path come from the tool's PathScoper (see Scope):
	// the session's working directories and the file path the call
	// touches (nil for tools without one).
	WorkingDirs []string
	Path        *PathInfo
	// MessageID identifies the model response the call came in ("" when
	// unknown); auto mode counts a classifier without a verdict once per
	// response.
	MessageID string
	// About is what the prompt says about the tool (nil for most tools).
	About *About
	// ForRemote marks a permission prompt of a remote agent relayed to
	// this daemon (Claude Code's forRemoteExecution): the parent's mode
	// decides (acceptEdits and bypassPermissions ask as default does),
	// the working-directory blocks do not apply, no grant is offered
	// beyond "once", and no PermissionRequest hook answers it.
	ForRemote bool
}

// UserWaiter is optionally implemented by tools that block until a human
// answers (AskUserQuestion, ExitPlanMode). The executor does not
// apply its timeout to them: they end with the answer, their own expiry
// or the turn's cancellation.
type UserWaiter interface {
	WaitsForUser() bool
}

// CallEffecter is optionally implemented by tools whose calls differ in
// their effects (a read-only action and a write of the same tool): the
// permission gate sees the call's effects instead of the definition's.
type CallEffecter interface {
	CallEffects(input json.RawMessage) []Effect
}

// CallTimeouter is optionally implemented by tools whose calls carry
// their own timeout (Bash's timeout parameter). A positive
// value replaces the executor's timeout for that call.
type CallTimeouter interface {
	CallTimeout(input json.RawMessage) time.Duration
}

// ConcurrentCaller is optionally implemented by tools whose calls are
// concurrency-safe or not by their input (Bash: a read-only command).
// Claude Code asks each call (isConcurrencySafe(input)); a definition's
// ConcurrencySafe covers the tools that are safe whatever the input.
type ConcurrentCaller interface {
	ConcurrencySafeCall(input json.RawMessage) bool
}

// ConcurrencySafeCall reports whether this call of the named tool may
// run beside other such calls of the same response (ConcurrentCaller).
func (e *Executor) ConcurrencySafeCall(name string, input json.RawMessage) bool {
	if e == nil || e.reg == nil {
		return false
	}
	name, input = e.reg.Resolve(name, input)
	tool, err := e.reg.Get(name)
	if err != nil {
		return false
	}
	c, ok := tool.(ConcurrentCaller)
	return ok && c.ConcurrencySafeCall(input)
}

// Audit records tool lifecycle facts; wired to the durable event system.
type Audit func(eventType string, sessionID, turnID, tool string, meta map[string]any)

// EmitFunc publishes an ephemeral event for a session (live tool output).
type EmitFunc func(sessionID, eventType string, payload map[string]any)

// Call is one tool invocation.
type Call struct {
	SessionID   string
	TurnID      string
	CallID      string
	RequestedBy string
	Name        string
	Input       json.RawMessage
	// MessageID identifies the model response the call came in ("" when
	// unknown): calls of one response share it.
	MessageID string
	// Model is the model the call's turn runs on ("" when unknown), for
	// a tool whose result depends on what the model takes (Read of a PDF).
	Model string
}

// Executor runs tools under timeout, gating and audit discipline.
type Executor struct {
	reg    *Registry
	gate   Gate
	logger *slog.Logger
	metric *observability.Registry
	// Audit, when set, receives tool lifecycle facts (started/completed/
	// failed) and is wired to the durable event system by the application
	// layer.
	Audit Audit
	// Emit, when set, receives the live events tools publish through
	// CallContext.Emit (e.g. tool.output). Nil drops them.
	Emit    EmitFunc
	Timeout time.Duration
}

// NewExecutor builds an executor. gate may be nil (tests); timeout <= 0
// selects 120s.
func NewExecutor(reg *Registry, gate Gate, timeout time.Duration, logger *slog.Logger, m *observability.Registry) *Executor {
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Executor{reg: reg, gate: gate, Timeout: timeout, logger: logger, metric: m}
}

// SetGate installs the permission gate.
func (e *Executor) SetGate(g Gate) { e.gate = g }

// Registry exposes the executor's tool registry.
func (e *Executor) Registry() *Registry { return e.reg }

// Execute runs a tool without a model call id (kept for callers that
// predate CallContext). See ExecuteCall.
func (e *Executor) Execute(ctx context.Context, sessionID, turnID, requestedBy, name string, input json.RawMessage) (Result, error) {
	return e.ExecuteCall(ctx, Call{SessionID: sessionID, TurnID: turnID, RequestedBy: requestedBy, Name: name, Input: input})
}

// Allowed asks the gate about a call without running it: the tool's
// resource, path scope and effects are those of a real call. With a gate
// that never prompts (permissions.Service.Peek) it tells whether the
// call would go through unasked.
func (e *Executor) Allowed(ctx context.Context, c Call) bool {
	name, input := e.reg.Resolve(c.Name, c.Input)
	tool, err := e.reg.Get(name)
	if err != nil {
		return false
	}
	if e.gate == nil {
		return true
	}
	def := tool.Definition()
	var scope Scope
	if ps, ok := tool.(PathScoper); ok {
		scope = ps.PathScope(WithCall(ctx, CallContext{SessionID: c.SessionID, TurnID: c.TurnID, Tool: name}), input)
	}
	effects := def.Effects
	if ce, ok := tool.(CallEffecter); ok {
		effects = ce.CallEffects(input)
	}
	ok, _, err := e.gate.Check(ctx, CheckRequest{
		SessionID: c.SessionID, TurnID: c.TurnID, Tool: name, Operation: "execute",
		Resource: ResourceOf(def, input), RequestedBy: c.RequestedBy, Input: input,
		Summary: Summarize(tool, input), About: AboutFor(WithCall(ctx, CallContext{SessionID: c.SessionID, TurnID: c.TurnID, Tool: name}), tool, input), Effects: effects, WorkingDirs: scope.WorkingDirs, Path: scope.Path,
	})
	return ok && err == nil
}

// NoSuchTool starts the result of a call to a tool that does not exist
// (Claude Code 2.1.339: "Error: No such tool available: <name>").
const NoSuchTool = "Error: No such tool available: "

// ExecuteCall authorises (when gated) and runs a tool, normalising every
// failure into a Result with IsError set. The returned error is reserved
// for infrastructure failures that must abort the turn (e.g. unknown tool
// is NOT such a failure; it becomes an error result). The tool receives a
// CallContext (see CallFrom) carrying the call identity and a live Emit.
func (e *Executor) ExecuteCall(ctx context.Context, c Call) (Result, error) {
	// A Claude Code name of an sxh tool (Registry.RegisterAlias) runs the
	// sxh tool with its input mapped.
	asked := c.Name
	name, input := e.reg.Resolve(c.Name, c.Input)
	c.Name, c.Input = name, input
	tool, err := e.reg.Get(name)
	if err != nil {
		// Claude Code's text for a tool the session does not have.
		return Result{Output: NoSuchTool + name, IsError: true, NotRun: true}, nil
	}
	def := tool.Definition()
	resource := ResourceOf(def, c.Input)

	start := time.Now()
	if e.metric != nil {
		e.metric.IncCounter("sxh_tool_executions_total", "tool", name)
	}
	audit := func(eventType string, meta map[string]any) {
		if e.Audit != nil {
			if c.CallID != "" {
				meta["call_id"] = c.CallID
			}
			e.Audit(eventType, c.SessionID, c.TurnID, name, meta)
		}
	}

	// The path a file tool call touches (inside or outside the working
	// directories) is resolved before the gate decides.
	var scope Scope
	if ps, ok := tool.(PathScoper); ok {
		scope = ps.PathScope(WithCall(ctx, CallContext{SessionID: c.SessionID, TurnID: c.TurnID, CallID: c.CallID, Tool: name}), c.Input)
	}

	// The input must fit the tool's schema (Claude Code's
	// InputValidationError, before anything else). MCP tools pass their
	// input as it is.
	if _, own := tool.(OwnInputCheck); !strings.HasPrefix(name, "mcp__") && !own {
		if refusal, issues := CheckInputIssues(asked, def.InputSchema, c.Input); refusal != "" {
			audit("tool.execution.failed", map[string]any{"reason": refusal, "is_error": true})
			return Result{Output: ToolUseError(refusal), IsError: true, Data: refusedInputData(name, start, issues)}, nil
		}
		c.Input = CoerceInput(def.Name, def.InputSchema, c.Input)
	}

	// A Validator refuses a call before the gate asks anything.
	if v, ok := tool.(Validator); ok {
		vctx := WithCall(ctx, CallContext{SessionID: c.SessionID, TurnID: c.TurnID, CallID: c.CallID, Tool: name})
		if refusal := v.Validate(vctx, c.Input); refusal != "" {
			text, bare := CutBare(refusal)
			if !bare {
				text = ToolUseError(refusal)
			}
			audit("tool.execution.failed", map[string]any{"reason": text, "is_error": true})
			return Result{Output: text, IsError: true, NotRun: true, Data: map[string]any{"tool": name, "duration_ms": time.Since(start).Milliseconds()}}, nil
		}
	}

	// A Previewer's value reaches clients before the permission prompt
	// (tool.preview) and stays with a denied call's result. It is
	// computed for a file outside the working directories too, as Claude
	// Code shows the diff in that prompt: the preview goes to the
	// approver, and to the model only what a denied call's result says.
	var preview map[string]any
	if p, ok := tool.(Previewer); ok {
		if preview = p.Preview(ctx, c.Input); preview != nil && e.Emit != nil && c.SessionID != "" {
			e.Emit(c.SessionID, PreviewEvent, map[string]any{
				"turn_id": c.TurnID, "call_id": c.CallID, "tool": name, "preview": preview,
			})
		}
	}

	autoAllowed := false // the auto mode classifier allowed the call
	readOnlyAllowed, sandboxAllowed, ruleAllowed, partsAllowed := false, false, false, false
	allowedRule := ""     // the allow rule that let the call run, as written
	byPerson := false     // a person answered the call's prompt
	userModified := false // the person changed what the call does
	approvalNote := ""    // the note they gave with their "Yes"
	effects := def.Effects
	if ce, ok := tool.(CallEffecter); ok {
		effects = ce.CallEffects(c.Input)
	}
	req := CheckRequest{
		SessionID: c.SessionID, TurnID: c.TurnID, Tool: name,
		Operation: "execute", Resource: resource, RequestedBy: c.RequestedBy,
		CallID: c.CallID, MessageID: c.MessageID, Input: c.Input, Summary: Summarize(tool, c.Input), About: AboutFor(WithCall(ctx, CallContext{SessionID: c.SessionID, TurnID: c.TurnID, CallID: c.CallID, Tool: name}), tool, c.Input), Effects: effects,
		WorkingDirs: scope.WorkingDirs, Path: scope.Path,
	}
	ctx, modsAllowed, modsRefused := modsCheck(ctx, c, req) // mods: tool.check
	if modsRefused != nil {
		audit("tool.execution.failed", map[string]any{"reason": "denied: " + modsRefused.Output, "is_error": true})
		return *modsRefused, nil
	}
	if e.gate != nil && !modsAllowed {
		cctx, held := withInputHolder(ctx)
		approved, reason, err := e.gate.Check(cctx, req)
		if err != nil {
			audit("tool.execution.failed", map[string]any{"reason": err.Error(), "is_error": true})
			return Result{Output: "permission check failed: " + err.Error(), IsError: true, NotRun: true}, nil
		}
		if !approved {
			reason, bare := CutBare(reason)
			audit("tool.execution.failed", map[string]any{"reason": "denied: " + reason, "is_error": true})
			out, data := "denied by permission policy: "+reason, maps.Clone(preview)
			if bare {
				out = reason // Claude Code's print-mode refusal, as it is
			} else if strings.HasPrefix(reason, AutoDenialPrefix) {
				out = reason // the auto mode classifier's message, as it is
				if data == nil {
					data = map[string]any{}
				}
				data[DataAutoMode] = map[string]any{autoModeDecision: AutoModeBlocked, autoModeReason: AutoDenialReason(reason)}
			} else if strings.HasPrefix(reason, NoPromptPrefix) || strings.HasPrefix(reason, "Permission ") ||
				strings.HasPrefix(reason, "The user doesn't want to proceed") {
				out = reason // Claude Code's text, as it is
			} else if strings.HasPrefix(reason, AutoUnavailablePrefix) || strings.Contains(reason, AutoTemporaryMarker) {
				out = reason // no verdict: Claude Code's text, as it is
				if data == nil {
					data = map[string]any{}
				}
				data[DataAutoMode] = map[string]any{autoModeDecision: AutoModeUnavailable}
			}
			if _, auto := data[DataAutoMode]; !auto {
				// The auto mode classifier's refusals say so themselves
				// (auto_mode) and keep their own rows.
				if data == nil {
					data = map[string]any{}
				}
				data[DataRefused] = RefusedByPermission
			}
			return Result{Output: out, IsError: true, NotRun: true, Data: data}, nil
		}
		autoAllowed = reason == AutoAllowReason
		readOnlyAllowed = reason == ReadOnlyAllowReason || reason == AutoReadOnlyReason
		sandboxAllowed = reason == SandboxAllowReason
		ruleAllowed = AllowedByRule(reason)
		partsAllowed = strings.HasSuffix(reason, RulesOfPartsSuffix)
		if _, text, ok := strings.Cut(strings.TrimSuffix(reason, RulesOfPartsSuffix), "settings rule "); ok && ruleAllowed {
			allowedRule = text
		}
		byPerson = strings.HasPrefix(reason, "decided by ")
		if who, note, ok := strings.Cut(strings.TrimPrefix(reason, "decided by "), ": "); byPerson && ok && !strings.HasPrefix(who, "tool:") {
			approvalNote = strings.TrimSpace(note)
		}
		if upd := held.get(); upd != nil {
			var proposed json.RawMessage
			// The approver replaced the input (updatedInput), written in
			// the spelling of the tool the model called.
			if n, in := e.reg.Resolve(asked, upd); n == name {
				proposed = c.Input
				c.Input = in
			}
			// The amended input is not what the gate decided on: its
			// schema, resource, path and effects are worked out again and
			// the policy is asked once more (PERM-05). A deny (a deny
			// rule, a protected path, a blocked directory, the daemon's
			// own state) refuses the call; nobody is asked twice.
			if _, own := tool.(OwnInputCheck); !strings.HasPrefix(name, "mcp__") && !own {
				c.Input = CoerceInput(def.Name, def.InputSchema, c.Input)
				if refusal, issues := checkAmended(asked, def.InputSchema, c.Input); refusal != "" {
					audit("tool.execution.failed", map[string]any{"reason": refusal, "is_error": true})
					return Result{Output: ToolUseError(refusal), IsError: true, NotRun: true, Data: refusedInputData(name, start, issues)}, nil
				}
			}
			resource = ResourceOf(def, c.Input)
			if ps, ok := tool.(PathScoper); ok {
				scope = ps.PathScope(WithCall(ctx, CallContext{SessionID: c.SessionID, TurnID: c.TurnID, CallID: c.CallID, Tool: name}), c.Input)
			}
			if ce, ok := tool.(CallEffecter); ok {
				effects = ce.CallEffects(c.Input)
			}
			if ag, ok := e.gate.(AmendGate); ok {
				ok, reason, err := ag.CheckAmended(ctx, CheckRequest{
					SessionID: c.SessionID, TurnID: c.TurnID, Tool: name,
					Operation: "execute", Resource: resource, RequestedBy: c.RequestedBy,
					CallID: c.CallID, MessageID: c.MessageID, Input: c.Input, Summary: Summarize(tool, c.Input), About: AboutFor(WithCall(ctx, CallContext{SessionID: c.SessionID, TurnID: c.TurnID, CallID: c.CallID, Tool: name}), tool, c.Input), Effects: effects,
					WorkingDirs: scope.WorkingDirs, Path: scope.Path,
				})
				if err != nil {
					audit("tool.execution.failed", map[string]any{"reason": err.Error(), "is_error": true})
					return Result{Output: "permission check failed: " + err.Error(), IsError: true, NotRun: true}, nil
				}
				if !ok {
					reason, bare := CutBare(reason)
					audit("tool.execution.failed", map[string]any{"reason": "denied: " + reason, "is_error": true})
					out := "denied by permission policy: " + reason
					if bare || strings.HasPrefix(reason, "Permission ") {
						out = reason // Claude Code's text, as it is
					}
					return Result{Output: out, IsError: true, NotRun: true}, nil
				}
			}
			if cmp, ok := tool.(InputComparer); ok && proposed != nil && byPerson && !strings.HasPrefix(reason, "decided by tool:") && !strings.HasPrefix(reason, "decided by hook:") {
				// A person changed what the call does (Claude Code's
				// userModified; a hook's or a prompt tool's input is not
				// the user's).
				cctx := WithCall(ctx, CallContext{SessionID: c.SessionID, TurnID: c.TurnID, CallID: c.CallID, Tool: name})
				userModified = !cmp.InputsEquivalent(cctx, proposed, c.Input)
			}
			if v, ok := tool.(Validator); ok {
				vctx := WithCall(ctx, CallContext{SessionID: c.SessionID, TurnID: c.TurnID, CallID: c.CallID, Tool: name})
				if refusal := v.Validate(vctx, c.Input); refusal != "" {
					audit("tool.execution.failed", map[string]any{"reason": refusal, "is_error": true})
					return Result{Output: ToolUseError(refusal), IsError: true, NotRun: true, Data: map[string]any{"tool": name, "duration_ms": time.Since(start).Milliseconds()}}, nil
				}
			}
		}
	}

	timeout := e.Timeout
	if ct, ok := tool.(CallTimeouter); ok {
		if d := ct.CallTimeout(c.Input); d > 0 {
			timeout = d
		}
	}
	tctx, cancel := context.WithTimeout(ctx, timeout)
	if w, ok := tool.(UserWaiter); ok && w.WaitsForUser() {
		cancel()
		tctx, cancel = context.WithCancel(ctx)
	}
	defer cancel()
	tctx = WithCall(tctx, CallContext{
		SessionID: c.SessionID, TurnID: c.TurnID, CallID: c.CallID, Tool: name, Model: c.Model,
		Gated: e.gate != nil, AutoAllowed: autoAllowed, ByPerson: byPerson, UserModified: userModified,
		Emit: func(eventType string, payload map[string]any) {
			if e.Emit == nil || c.SessionID == "" {
				return
			}
			out := make(map[string]any, len(payload)+3)
			for k, v := range payload {
				out[k] = v
			}
			out["turn_id"] = c.TurnID
			out["call_id"] = c.CallID
			out["tool"] = name
			e.Emit(c.SessionID, eventType, out)
		},
	})

	audit("tool.execution.started", map[string]any{"resource": resource})
	began := time.Now()
	res, err := modsRun(tctx, c, tool) // mods: tool.run
	res.Duration, res.Ran = time.Since(start), time.Since(began)
	if err != nil {
		if tctx.Err() != nil && ctx.Err() == nil {
			res = Result{Output: fmt.Sprintf("tool %s timed out after %s", name, timeout), IsError: true, Duration: res.Duration, Ran: res.Ran}
		} else if ctx.Err() != nil {
			return res, ctx.Err()
		} else {
			res = Result{Output: fmt.Sprintf("tool %s failed: %v", name, err), IsError: true, Duration: res.Duration, Ran: res.Ran}
		}
	}
	if res.IsError && strings.HasPrefix(res.Output, "InputValidationError: ") {
		// A tool that checks its own input (TodoWrite, the task tools)
		// refuses it from Execute: the same tags.
		res.Output = ToolUseError(res.Output)
	}
	if res.Data == nil {
		res.Data = map[string]any{}
	}
	res.Data["tool"] = name
	res.Data["duration_ms"] = res.Duration.Milliseconds()
	if approvalNote != "" {
		res.Data[DataApprovalNote] = approvalNote
	}
	if autoAllowed {
		res.Data[DataAutoMode] = map[string]any{autoModeDecision: AutoModeAllowed}
	}
	if readOnlyAllowed {
		res.Data[DataAllowedBy] = "read_only"
	}
	if sandboxAllowed {
		res.Data[DataAllowedBy] = "sandbox"
	}
	if ruleAllowed {
		res.Data[DataAllowedBy] = "rule"
		if partsAllowed {
			res.Data[DataAllowedBy] = "rule_parts"
		}
		if allowedRule != "" {
			res.Data[DataAllowedRule] = allowedRule
		}
	}
	if d := HookDecisionFrom(ctx); d != nil && d.Decision == "allow" && strings.HasPrefix(d.Hook, "PreToolUse") && e.gate != nil && !modsAllowed && !byPerson && !autoAllowed {
		// A PreToolUse hook allowed the call and nobody else decided it:
		// the hook's allow comes before the allow rules (Claude Code
		// 2.1.358, live, parity runs oddhooks/pre-updated and
		// pre-legacy-approve: source hook where a rule allows the tool).
		res.Data[DataAllowedBy] = "hook"
	}
	if HookChanged(ctx) {
		// A PreToolUse hook changed the input the call ran with.
		res.Data[DataInputChanged] = true
	}
	// is_error and exit_code (tools that report one, such as the shell)
	// ride on the durable completion events.
	if res.IsError {
		audit("tool.execution.failed", withExitCode(map[string]any{"reason": res.Output, "is_error": true}, res.Data))
	} else {
		audit("tool.execution.completed", withExitCode(map[string]any{
			"resource": resource, "duration_ms": res.Duration.Milliseconds(), "is_error": false,
		}, res.Data))
	}
	if e.metric != nil {
		e.metric.Observe("sxh_tool_duration_seconds", res.Duration.Seconds(), "tool", name)
	}
	return res, nil
}

// withExitCode copies a reported process exit code (Result.Data
// "exit_code") into an event payload.
func withExitCode(meta, data map[string]any) map[string]any {
	switch v := data["exit_code"].(type) {
	case int, int64, float64:
		meta["exit_code"] = v
	}
	return meta
}

// ToolUseError wraps the text of a call refused before it ran (its input
// does not fit the schema, the tool's own validation refused it) in
// <tool_use_error> tags, as Claude Code 2.1.341 sends such a result
// (live: "<tool_use_error>String to replace not found in file.…",
// "<tool_use_error>InputValidationError: …"). A text already wrapped is
// returned as it is.
func ToolUseError(text string) string {
	if strings.HasPrefix(text, "<tool_use_error>") {
		return text
	}
	return "<tool_use_error>" + text + "</tool_use_error>"
}
