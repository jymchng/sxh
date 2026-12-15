package tools

import (
	"context"
	"encoding/json"
	"sync/atomic"
)

// Code Mode (docs/protocol/code-mode.md): a REPL script's inner tool
// calls are made through the agent loop's own tool path, under each
// tool's name, as if the model had made them.

// NestedCall is one inner call of a running tool (a REPL script's).
type NestedCall struct {
	// Definition is the tool to run (the session's pool: a script may
	// call tools the model is not offered directly).
	Definition Definition
	Input      json.RawMessage
}

// NestedOutcome is what an inner call ended with.
type NestedOutcome struct {
	Result Result
	// CallID is the inner call's id (its rows carry it, and
	// parent_call_id names the calling tool call).
	CallID string
	// HookChanged: a PreToolUse hook changed the call's input.
	HookChanged bool
}

// NestedRunner runs one inner call of the tool call in ctx.
type NestedRunner func(ctx context.Context, call NestedCall) NestedOutcome

type nestedKey struct{}

// WithNestedRunner returns ctx carrying run (the agent loop installs it
// for each tool call it makes).
func WithNestedRunner(ctx context.Context, run NestedRunner) context.Context {
	return context.WithValue(ctx, nestedKey{}, run)
}

// NestedRunnerFrom returns the runner of the tool call in ctx (nil
// outside the agent loop).
func NestedRunnerFrom(ctx context.Context) NestedRunner {
	r, _ := ctx.Value(nestedKey{}).(NestedRunner)
	return r
}

type parentKey struct{}

// WithParentCall marks ctx as an inner call of parentCallID.
func WithParentCall(ctx context.Context, parentCallID string) context.Context {
	return context.WithValue(ctx, parentKey{}, parentCallID)
}

// ParentCall returns the tool call an inner call was made by ("" for a
// call of the model's own).
func ParentCall(ctx context.Context) string {
	s, _ := ctx.Value(parentKey{}).(string)
	return s
}

type promptWaitKey struct{}

// WithPromptWait returns ctx whose permission prompts report the time
// they wait: start is called when a prompt starts waiting for a person
// and returns the function called when it is answered (a REPL script's
// wall clock does not count that time).
func WithPromptWait(ctx context.Context, start func() func()) context.Context {
	if start == nil {
		return ctx
	}
	return context.WithValue(ctx, promptWaitKey{}, start)
}

// PromptWaiting is called by the permission gate when a prompt starts
// waiting; it returns the function to call when the prompt ends.
func PromptWaiting(ctx context.Context) func() {
	if f, _ := ctx.Value(promptWaitKey{}).(func() func()); f != nil {
		if end := f(); end != nil {
			return end
		}
	}
	return func() {}
}

// ScriptReview is what auto mode's review of a REPL script covers: the
// code the classifier (or the person) approved. An inner call that
// would need the classifier runs when the values of its input are
// written out in the code, and is refused otherwise.
type ScriptReview struct {
	Code string
	// ByPerson: the person approved the code (an ask rule on REPL),
	// not the classifier: inner calls the review does not cover are
	// asked about, with the countdown of an unattended session.
	ByPerson bool
}

type reviewKey struct{}

// WithScriptReview returns ctx carrying the review of the script whose
// inner calls run under it.
func WithScriptReview(ctx context.Context, r *ScriptReview) context.Context {
	return context.WithValue(ctx, reviewKey{}, r)
}

// ScriptReviewFrom returns the review in ctx (nil when none).
func ScriptReviewFrom(ctx context.Context) *ScriptReview {
	r, _ := ctx.Value(reviewKey{}).(*ScriptReview)
	return r
}

type hookChangedKey struct{}

// WithHookChanged marks an inner call whose input a PreToolUse hook
// changed (auto mode has not read the new values).
func WithHookChanged(ctx context.Context) context.Context {
	return context.WithValue(ctx, hookChangedKey{}, true)
}

// HookChanged reports a call marked by WithHookChanged.
func HookChanged(ctx context.Context) bool {
	b, _ := ctx.Value(hookChangedKey{}).(bool)
	return b
}

// ResponseFlags are facts about the model response a call came in, shared
// by its calls (Code Mode: a hook changed one of them).
type ResponseFlags struct {
	// HookChanged: a PreToolUse hook changed a call of the response.
	HookChanged atomic.Bool
	// Calls is how many tool calls the response has.
	Calls int
}

type responseKey struct{}

// WithResponse returns ctx carrying the flags of the response.
func WithResponse(ctx context.Context, f *ResponseFlags) context.Context {
	return context.WithValue(ctx, responseKey{}, f)
}

// ResponseFrom returns the response flags in ctx (nil outside a turn).
func ResponseFrom(ctx context.Context) *ResponseFlags {
	f, _ := ctx.Value(responseKey{}).(*ResponseFlags)
	return f
}

// DataUserStopped marks (Result.Data, true) a tool result whose call the
// user stopped at a prompt of one of its inner calls: the turn ends
// interrupted, as after a refused call.
const DataUserStopped = "user_stopped"

// DataParentCallID is the key of an inner call's parent in its result
// item and events.
const DataParentCallID = "parent_call_id"

type poolKey struct{}

// WithToolPool returns ctx carrying the tools of the turn before the
// final filters (the tools a Code Mode script can call).
func WithToolPool(ctx context.Context, pool []Definition) context.Context {
	return context.WithValue(ctx, poolKey{}, pool)
}

// ToolPool returns the pool in ctx.
func ToolPool(ctx context.Context) []Definition {
	p, _ := ctx.Value(poolKey{}).([]Definition)
	return p
}

// DataHookStop (Result.Data) is the reason of a hook that returned
// continue: false for the call (Code Mode refuses the rest of the
// script's calls).
const DataHookStop = "hook_stop_reason"
