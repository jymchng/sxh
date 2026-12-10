package tools

import (
	"context"
	"encoding/json"
)

// The mods seam (docs/mods/sxh-plan.md §5, area 2): the hooks modules'
// tool events wrap a call at three places. internal/mods/engine sets the
// functions; each is nil, or passes through at once, when no mod hooks
// the event.

// ModsRunner is what a call does beneath a hook point: run it with the
// input as the hooks passed it on.
type ModsRunner func(ctx context.Context, input json.RawMessage) (Result, error)

// ModsCall wraps one model tool call (tool.call): run is the call as sxh
// makes it without mods (PreToolUse hooks, the permission check, the
// tool).
var ModsCall func(ctx context.Context, c Call, run ModsRunner) (Result, error)

// ModsCheck raises tool.check for a gated call before the permission
// gate decides. It answers "" to let the gate decide as it would,
// "allow" to run the call unasked, "deny" with the reason the model
// reads, or "ask" with the reason the prompt shows.
var ModsCheck func(ctx context.Context, c Call, req CheckRequest) (decision, reason, plugin string)

// ModsRun wraps the tool's own run once the call is allowed (tool.run).
var ModsRun func(ctx context.Context, c Call, run ModsRunner) (Result, error)

// WrapModsCall runs one model call under ModsCall.
func WrapModsCall(ctx context.Context, c Call, run ModsRunner) (Result, error) {
	if f := ModsCall; f != nil {
		return f(ctx, c, run)
	}
	return run(ctx, c.Input)
}

// modsCheck applies tool.check's verdict before the gate: skip says the
// gate is not asked; a refusal is the call's result.
func modsCheck(ctx context.Context, c Call, req CheckRequest) (context.Context, bool, *Result) {
	f := ModsCheck
	if f == nil {
		return ctx, false, nil
	}
	d, reason, plugin := f(ctx, c, req)
	switch d {
	case "allow":
		return ctx, true, nil
	case "deny":
		return ctx, true, &Result{Output: reason, IsError: true, NotRun: true}
	case "ask":
		return WithHookDecision(ctx, &HookDecision{Decision: "ask", Reason: reason, Hook: "tool.check", Source: "plugin:" + plugin}), false, nil
	}
	return ctx, false, nil
}

// modsRun runs the tool under ModsRun.
func modsRun(ctx context.Context, c Call, tool Tool) (Result, error) {
	run := func(ctx context.Context, input json.RawMessage) (Result, error) { return tool.Execute(ctx, input) }
	if f := ModsRun; f != nil {
		return f(ctx, c, run)
	}
	return run(ctx, c.Input)
}

// ModsDeferral says where a tool waits: behind ToolSearch (true) or in
// the prompt's list; decided is false where no mod placed it (a
// registered tool's isDeferred, a tool.describe answer).
var ModsDeferral func(sessionID, tool string) (deferred, decided bool)

// DeferralOf is ModsDeferral, or undecided without mods.
func DeferralOf(sessionID, tool string) (deferred, decided bool) {
	if f := ModsDeferral; f != nil {
		return f(sessionID, tool)
	}
	return false, false
}

// DataModsEndTurn in a result's Data: a tool.run hook answered isEnd, so
// the turn ends once the response's calls have their results.
const DataModsEndTurn = "mods_end_turn"
