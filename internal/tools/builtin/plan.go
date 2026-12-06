package builtin

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/tools"
)

// ToolEnterPlanMode names the tool through which the model asks to enter
// plan mode (Claude Code's EnterPlanMode).
const ToolEnterPlanMode = "enter_plan_mode"

const exitPlanModeSchema = `{"type":"object","properties":{` +
	`"plan":{"type":"string","description":"The complete implementation plan in Markdown: the steps, the files to change and how to verify the result."}},` +
	`"required":["plan"],"additionalProperties":false}`

// exitPlanModeDescription is Claude Code's ExitPlanMode prompt for a
// session that passes the plan as an argument, with sxh tool names.
const exitPlanModeDescription = `Use this tool when you are in plan mode and your plan is ready for the user to approve.
- Pass the whole plan as ` + "`plan`" + `, in Markdown. sxh saves it to the session's plan file, so do not write the plan to a file yourself.
- The user sees the plan on an approval card and approves, edits or declines it. Do NOT ask "Is this plan okay?" or "Should I proceed?" in any other way, in plain text or through ask_user_question: that is what this tool does.
- If they approve, plan mode ends and you carry out the plan as approved (the approved version, if they edited it).
- If they decline, you stay in plan mode: find out what they want changed, revise the plan, and call this tool again.
- Only use this tool when the task requires planning the implementation steps of a task that requires writing code. For research tasks where you are gathering information, searching or reading files, or trying to understand the codebase, do not use it.`

// NewExitPlanMode returns the exit_plan_mode tool backed by h: in plan
// mode it presents the plan for approval and waits for the decision.
func NewExitPlanMode(h InteractionHandler) tools.Tool {
	return &interactionTool{handle: h, def: tools.Definition{
		Name:        ToolExitPlanMode,
		Description: exitPlanModeDescription,
		InputSchema: json.RawMessage(exitPlanModeSchema),
		Effects:     []tools.Effect{tools.EffectAgent},
		ResourceKey: noResource,
	}}
}

// enterPlanModeDescription is Claude Code's EnterPlanMode prompt with sxh
// tool names.
const enterPlanModeDescription = `Use this tool proactively when you're about to start a non-trivial implementation task. Getting user sign-off on your approach before writing code prevents wasted effort and ensures alignment. This tool transitions you into plan mode where you can explore the codebase and design an implementation approach for user approval.

## When to Use This Tool

**Prefer using enter_plan_mode** for implementation tasks unless they're simple. Use it when ANY of these conditions apply:

1. **New Feature Implementation**: Adding meaningful new functionality
   - Example: "Add a logout button" - where should it go? What should happen on click?
2. **Multiple Valid Approaches**: The task can be solved in several different ways
   - Example: "Add caching to the API" - could use Redis, in-memory, file-based, etc.
3. **Code Modifications**: Changes that affect existing behavior or structure
   - Example: "Refactor this component" - what's the target architecture?
4. **Architectural Decisions**: The task requires choosing between patterns or technologies
   - Example: "Add real-time updates" - WebSockets vs SSE vs polling
5. **Multi-File Changes**: The task will likely touch more than 2-3 files
6. **Unclear Requirements**: You need to explore before understanding the full scope
   - Example: "Fix the bug in checkout" - need to investigate root cause
7. **User Preferences Matter**: The implementation could reasonably go multiple ways
   - If you would use ask_user_question to clarify the approach, use enter_plan_mode instead
   - Plan mode lets you explore first, then present options with context

## When NOT to Use This Tool

Only skip enter_plan_mode for simple tasks:
- Single-line or few-line fixes (typos, obvious bugs, small tweaks)
- Adding a single function with clear requirements
- Tasks where the user has given very specific, detailed instructions
- Pure research/exploration tasks

## Important Notes

- This tool REQUIRES user approval - they must consent to entering plan mode
- If unsure whether to use it, err on the side of planning - it's better to get alignment upfront than to redo work
- Users appreciate being consulted before significant changes are made to their codebase`

// EnterPlanModeResult is the tool result of a successful
// enter_plan_mode (Claude Code's text, sxh tool names).
const EnterPlanModeResult = `Entered plan mode. You should now focus on exploring the codebase and designing an implementation approach.

In plan mode, you should:
1. Thoroughly explore the codebase to understand existing patterns
2. Identify similar features and architectural approaches
3. Consider multiple approaches and their trade-offs
4. Use ask_user_question if you need to clarify the approach
5. Design a concrete implementation strategy
6. When ready, use exit_plan_mode to present your plan for approval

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

// NewEnterPlanMode returns the enter_plan_mode tool.
func NewEnterPlanMode(h EnterPlanModeHandler, v EnterPlanModeValidator) tools.Tool {
	return &enterPlanMode{handle: h, validate: v}
}

func (t *enterPlanMode) Definition() tools.Definition {
	return tools.Definition{
		Name:        ToolEnterPlanMode,
		Description: enterPlanModeDescription,
		InputSchema: schema(`{}`),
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
			return tools.Result{Output: "enter_plan_mode takes no parameters", IsError: true}, nil
		}
	}
	if t.handle == nil {
		return tools.Result{Output: "enter_plan_mode is not available in this daemon", IsError: true}, nil
	}
	return t.handle(ctx)
}
