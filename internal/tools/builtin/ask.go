package builtin

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/sxh-io/sxh/internal/tools"
)

// Interaction tools: ask_user_question and exit_plan_mode. They block
// until a human answers through the daemon (package
// internal/interactions, which supplies the handler that raises the
// durable interaction and waits). The definitions live here so the tool
// set is described in one place; the tools are registered per daemon by
// the interactions module.

// InteractionHandler raises an interaction for one tool call and blocks
// until it ends. The call identity is in ctx (tools.CallFrom).
type InteractionHandler func(ctx context.Context, input json.RawMessage) (tools.Result, error)

// ToolAskUserQuestion and ToolExitPlanMode name the interaction tools.
const (
	ToolAskUserQuestion = "ask_user_question"
	ToolExitPlanMode    = "exit_plan_mode"
)

const askUserQuestionSchema = `{"type":"object","properties":{` +
	`"questions":{"type":"array","minItems":1,"maxItems":4,"description":"One to four questions, asked together.","items":{"type":"object","properties":{` +
	`"question":{"type":"string","description":"The complete question, ending with a question mark."},` +
	`"header":{"type":"string","description":"A very short label for the question (at most 12 characters shown), e.g. \"Database\"."},` +
	`"options":{"type":"array","minItems":2,"maxItems":6,"description":"Two to six distinct choices. The user can always type another answer instead.","items":{"type":"object","properties":{` +
	`"label":{"type":"string","description":"The choice, one to five words."},` +
	`"description":{"type":"string","description":"What choosing it means or implies."}},` +
	`"required":["label"],"additionalProperties":false}},` +
	`"multi_select":{"type":"boolean","description":"Allow choosing several options."}},` +
	`"required":["question","header","options"],"additionalProperties":false}}},` +
	`"required":["questions"],"additionalProperties":false}`

// noResource is a resource key no input has: interaction calls have no
// resource (rules match them by tool name only, and the plan text is not
// copied into audit events).
const noResource = "-"

// interactionTool is a tool whose execution is a human interaction.
type interactionTool struct {
	def    tools.Definition
	handle InteractionHandler
}

func (t *interactionTool) Definition() tools.Definition { return t.def }

// WaitsForUser opts out of the executor timeout (tools.UserWaiter).
func (t *interactionTool) WaitsForUser() bool { return true }

func (t *interactionTool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	if t.handle == nil {
		return tools.Result{Output: fmt.Sprintf("%s is not available in this daemon", t.def.Name), IsError: true}, nil
	}
	return t.handle(ctx, input)
}

// NewAskUserQuestion returns the ask_user_question tool backed by h.
func NewAskUserQuestion(h InteractionHandler) tools.Tool {
	return &interactionTool{handle: h, def: tools.Definition{
		Name: ToolAskUserQuestion,
		Description: "Ask the user one to four multiple-choice questions and wait for the answers. " +
			"Use it to clarify requirements, choose between approaches or confirm a preference " +
			"when the answer changes what you do. The user may also answer in their own words.",
		InputSchema: json.RawMessage(askUserQuestionSchema),
		Effects:     []tools.Effect{tools.EffectAgent},
		ResourceKey: noResource,
	}}
}
