package builtin

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/tools"
)

// ToolEnterPlanMode names the tool through which the model asks to enter
// plan mode (Claude Code's EnterPlanMode).
const ToolEnterPlanMode = "EnterPlanMode"

// NewExitPlanMode returns the ExitPlanMode tool backed by h: in plan
// mode it presents the plan for approval and waits for the decision.
func NewExitPlanMode(h InteractionHandler) tools.Tool {
	return &interactionTool{handle: h, def: tools.Definition{
		Name:        ToolExitPlanMode,
		Description: ClaudeCodeDescription("ExitPlanMode"),
		InputSchema: ClaudeCodeSchema("ExitPlanMode"),
		Effects:     []tools.Effect{tools.EffectAgent},
		ResourceKey: noResource,
	}}
}

// EnterPlanModeResult is the tool result of a successful
// EnterPlanMode (Claude Code 2.1.337's text).
const EnterPlanModeResult = `Entered plan mode. You should now focus on exploring the codebase and designing an implementation approach.
In plan mode, you should:
1. Thoroughly explore the codebase to understand existing patterns
2. Identify similar features and architectural approaches
3. Consider multiple approaches and their trade-offs
4. Use AskUserQuestion if you need to clarify the approach
5. Design a concrete implementation strategy
6. When ready, use ExitPlanMode to present your plan for approval
Remember: DO NOT write or edit any files yet. This is a read-only exploration and planning phase.`

// EnterPlanModeHandler switches the calling session to plan mode once
// the permission gate has asked the user.
type EnterPlanModeHandler func(ctx context.Context) (tools.Result, error)

// EnterPlanModeValidator refuses a call before the gate asks ("" lets it
// through): a subagent cannot enter plan mode.
type EnterPlanModeValidator func(ctx context.Context) string

type enterPlanMode struct {
	handle   EnterPlanModeHandler
	validate EnterPlanModeValidator
}

// NewEnterPlanMode returns the EnterPlanMode tool.
func NewEnterPlanMode(h EnterPlanModeHandler, v EnterPlanModeValidator) tools.Tool {
	return &enterPlanMode{handle: h, validate: v}
}

func (t *enterPlanMode) Definition() tools.Definition {
	return tools.Definition{
		Name:        ToolEnterPlanMode,
		Description: ClaudeCodeDescription("EnterPlanMode"),
		InputSchema: ClaudeCodeSchema("EnterPlanMode"),
		Effects:     []tools.Effect{tools.EffectAgent},
		ResourceKey: noResource,
	}
}

// WaitsForUser opts out of the executor timeout: the gate asks the user.
func (t *enterPlanMode) WaitsForUser() bool { return true }

// Summary is the approval prompt.
func (t *enterPlanMode) Summary(json.RawMessage) string { return "Enter plan mode?" }

// Validate implements tools.Validator.
func (t *enterPlanMode) Validate(ctx context.Context, _ json.RawMessage) string {
	if t.validate == nil {
		return ""
	}
	return t.validate(ctx)
}

func (t *enterPlanMode) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct{}
	if len(input) > 0 && string(input) != "null" {
		if err := arg(input, &a); err != nil {
			return tools.Result{Output: "EnterPlanMode takes no parameters", IsError: true}, nil
		}
	}
	if t.handle == nil {
		return tools.Result{Output: "EnterPlanMode is not available in this daemon", IsError: true}, nil
	}
	return t.handle(ctx)
}
