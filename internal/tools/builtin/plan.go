package builtin

import (
	"encoding/json"

	"github.com/sxh-io/sxh/internal/tools"
)

const exitPlanModeSchema = `{"type":"object","properties":{` +
	`"plan":{"type":"string","description":"The complete implementation plan in Markdown: the steps, the files to change and how to verify the result."}},` +
	`"required":["plan"],"additionalProperties":false}`

// NewExitPlanMode returns the exit_plan_mode tool backed by h: in plan
// mode it presents the plan for approval and waits for the decision.
func NewExitPlanMode(h InteractionHandler) tools.Tool {
	return &interactionTool{handle: h, def: tools.Definition{
		Name: ToolExitPlanMode,
		Description: "Present your plan to the user for approval and leave plan mode. Call it only in plan mode, " +
			"once the plan is complete. The user may approve it (you can then make changes), edit it, " +
			"or reject it with feedback (plan mode stays on).",
		InputSchema: json.RawMessage(exitPlanModeSchema),
		Effects:     []tools.Effect{tools.EffectAgent},
		ResourceKey: noResource,
	}}
}
