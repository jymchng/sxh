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

// askUserQuestionSchema is Claude Code's AskUserQuestion input (2.1.336):
// 1-4 questions, 2-4 options each (label, description, preview),
// multiSelect. ask_user_question also
// accepts the older multi_select spelling.
const askUserQuestionSchema = `{"type":"object","properties":{` +
	`"questions":{"type":"array","minItems":1,"maxItems":4,"description":"Questions to ask the user (1-4 questions)","items":{"type":"object","properties":{` +
	`"question":{"type":"string","description":"The complete question to ask the user. Should be clear, specific, and end with a question mark. Example: \"Which library should we use for date formatting?\" If multiSelect is true, phrase it accordingly, e.g. \"Which features do you want to enable?\""},` +
	`"header":{"type":"string","description":"Very short label displayed as a chip/tag (max 12 chars). Examples: \"Auth method\", \"Library\", \"Approach\"."},` +
	`"options":{"type":"array","minItems":2,"maxItems":4,"description":"The available choices for this question. Must have 2-4 options. Each option should be a distinct, mutually exclusive choice (unless multiSelect is enabled). There should be no 'Other' option, that will be provided automatically.","items":{"type":"object","properties":{` +
	`"label":{"type":"string","description":"The display text for this option that the user will see and select. Should be concise (1-5 words) and clearly describe the choice."},` +
	`"description":{"type":"string","description":"Explanation of what this option means or what will happen if chosen. Useful for providing context about trade-offs or implications."},` +
	`"preview":{"type":"string","description":"Optional preview content rendered when this option is focused. Use for mockups, code snippets, or visual comparisons that help users compare options. See the tool description for the expected content format."}},` +
	`"required":["label"],"additionalProperties":false}},` +
	`"multiSelect":{"type":"boolean","default":false,"description":"Set to true to allow the user to select multiple options instead of just one. Use when choices are not mutually exclusive."}},` +
	`"required":["question","header","options"],"additionalProperties":false}}},` +
	`"required":["questions"],"additionalProperties":false}`

// askUserQuestionDescription is Claude Code's AskUserQuestion prompt with
// sxh tool names.
const askUserQuestionDescription = `Use this tool when you need to ask the user questions during execution. This allows you to:
1. Gather user preferences or requirements
2. Clarify ambiguous instructions
3. Get decisions on implementation choices as you work
4. Offer choices to the user about what direction to take.

Usage notes:
- Users will always be able to select "Other" to provide custom text input
- Use multiSelect: true to allow multiple answers to be selected for a question
- If you recommend a specific option, make that the first option in the list and add "(Recommended)" at the end of the label

Plan mode note: In plan mode, use this tool to clarify requirements or choose between approaches BEFORE finalizing your plan. Do NOT use this tool to ask "Is my plan ready?" or "Should I proceed?" - use exit_plan_mode for plan approval.
`

// askExtendedNote is Claude Code's text for a host that renders extended
// questions.
const askExtendedNote = `
Extended questions (this host renders them):
- Put the most important question first.
- Omit "kind" for an ordinary choice question. Use "kind": "text" for an open-ended question (a text box, no options) and "kind": "number" with "min"/"max" (optionally "step", "defaultValue", "unit") for a quantity. Prefer choices whenever the likely answers can be listed.
- Set multiSelect: true on choice questions unless the options are mutually exclusive (people answering are often still exploring).
- Optional "title" is one short line above the questions; optional per-question "description" is one helper line. Option descriptions are optional here too: add one only when the label alone would be ambiguous.
- Do not add "Other" or "Skip" options: the user can always type their own answer or leave a question unanswered. The user can also ask you for more questions; when the result says so, call this tool again with follow-up questions before doing the task.
`

// askPreviewFeatureHTML is Claude Code's preview text for a host that
// renders previews as HTML (previewFormat "html").
const askPreviewFeatureHTML = `
Preview feature:
Use the optional ` + "`preview`" + ` field on options when presenting concrete artifacts that users need to visually compare:
- HTML mockups of UI layouts or components
- Formatted code snippets showing different implementations
- Visual comparisons or diagrams

Preview content must be a self-contained HTML fragment (no <html>/<body> wrapper, no <script> or <style> tags — use inline style attributes instead). Do not use previews for simple preference questions where labels and descriptions suffice. Note: previews are only supported for single-select questions (not multiSelect).
`

// askExtendedSchema is Claude Code's input for a host that renders
// extended questions: a title, and per question a kind (choice, text,
// number), a description and the text and number fields; options are
// for choice questions only.
const askExtendedSchema = `{"type":"object","properties":{` +
	`"title":{"type":"string","description":"Optional single-line heading shown above the questions, e.g. \"Before I build your deck\"."},` +
	`"questions":{"type":"array","minItems":1,"maxItems":4,"description":"Questions to ask the user (1-4, most important first). The 1-4 questions and 2-4 options bounds are hard schema constraints; do not exceed them even if the user requests more \u2014 split into multiple calls instead.","items":{"type":"object","properties":{` +
	`"question":{"type":"string","description":"The complete question to ask the user. Should be clear, specific, and end with a question mark. Example: \"Which library should we use for date formatting?\" If multiSelect is true, phrase it accordingly, e.g. \"Which features do you want to enable?\""},` +
	`"header":{"type":"string","description":"Very short label displayed as a chip/tag (max 12 chars). Examples: \"Auth method\", \"Library\", \"Approach\"."},` +
	`"kind":{"type":"string","enum":["choice","text","number"],"description":"How the user answers. \"choice\" (the default when omitted): picks from options. \"text\": a free-text box, no options \u2014 for open-ended input. \"number\": a slider/stepper between min and max \u2014 for quantities."},` +
	`"description":{"type":"string","description":"Optional single helper line shown under the question."},` +
	`"options":{"type":"array","maxItems":4,"description":"Choices for a \"choice\" question: 2-4 distinct options; with multiSelect false they must be mutually exclusive. Omit for \"text\" and \"number\" questions. There should be no 'Other' or 'Skip' option; the form lets the user type their own answer or leave a question unanswered.","items":{"type":"object","properties":{` +
	`"label":{"type":"string","description":"The display text for this option that the user will see and select. Should be concise (1-5 words) and clearly describe the choice."},` +
	`"description":{"type":"string","description":"Optional: add only when the label alone would be ambiguous. One short line on what choosing it leads to."},` +
	`"preview":{"type":"string","description":"Optional preview content rendered when this option is focused. Use for mockups, code snippets, or visual comparisons that help users compare options. See the tool description for the expected content format."}},` +
	`"required":["label"],"additionalProperties":false}},` +
	`"multiSelect":{"type":"boolean","default":false,"description":"Set to true to allow the user to select multiple options instead of just one. Use when choices are not mutually exclusive."},` +
	`"placeholder":{"type":"string","description":"\"text\" questions only: placeholder for the empty text box."},` +
	`"min":{"type":"number","description":"\"number\" questions only (required there): lowest value."},` +
	`"max":{"type":"number","description":"\"number\" questions only (required there): highest value."},` +
	`"step":{"type":"number","exclusiveMinimum":0,"description":"\"number\" questions only: increment between values."},` +
	`"defaultValue":{"type":"number","description":"\"number\" questions only: the value the control starts at (within min..max)."},` +
	`"unit":{"type":"string","description":"\"number\" questions only: short unit shown next to the value, e.g. \"px\", \"slides\", \"%\"."}},` +
	`"required":["question","header"],"additionalProperties":false}}},` +
	`"required":["questions"],"additionalProperties":false}`

// AskOptions selects the host variant of ask_user_question: Extended
// questions (config tools.ask_user_question.extended) and the preview
// format ("markdown" or "html").
type AskOptions struct {
	Extended      bool
	PreviewFormat string
}

// askDescriptionFor is the description of the variant o.
func askDescriptionFor(o AskOptions) string {
	d := askUserQuestionDescription
	if o.Extended {
		d += askExtendedNote
	}
	if o.PreviewFormat == "html" {
		return d + askPreviewFeatureHTML
	}
	return d + askPreviewFeature
}

// askPreviewFeature is Claude Code's preview text for a host that renders
// previews as Markdown (previewFormat "markdown").
const askPreviewFeature = `
Preview feature:
Use the optional ` + "`preview`" + ` field on options when presenting concrete artifacts that users need to visually compare:
- ASCII mockups of UI layouts or components
- Code snippets showing different implementations
- Diagram variations
- Configuration examples

Preview content is rendered as markdown in a monospace box. Multi-line text with newlines is supported. When any option has a preview, the UI switches to a side-by-side layout with a vertical option list on the left and preview on the right. Do not use previews for simple preference questions where labels and descriptions suffice. Note: previews are only supported for single-select questions (not multiSelect).
`

// NormalizeAskInput rewrites Claude Code's multiSelect into the
// multi_select of the question payload.
func NormalizeAskInput(input json.RawMessage) json.RawMessage {
	var in map[string]json.RawMessage
	if json.Unmarshal(input, &in) != nil {
		return input
	}
	var qs []map[string]json.RawMessage
	if json.Unmarshal(in["questions"], &qs) != nil {
		return input
	}
	changed := false
	for _, q := range qs {
		if v, ok := q["multiSelect"]; ok {
			if _, both := q["multi_select"]; !both {
				q["multi_select"] = v
			}
			delete(q, "multiSelect")
			changed = true
		}
	}
	if !changed {
		return input
	}
	raw, err := json.Marshal(qs)
	if err != nil {
		return input
	}
	in["questions"] = raw
	out, err := json.Marshal(in)
	if err != nil {
		return input
	}
	return out
}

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
	return NewAskUserQuestionWith(h, AskOptions{})
}

// NewAskUserQuestionWith returns the ask_user_question variant o.
func NewAskUserQuestionWith(h InteractionHandler, o AskOptions) tools.Tool {
	schema := askUserQuestionSchema
	if o.Extended {
		schema = askExtendedSchema
	}
	return &interactionTool{handle: h, def: tools.Definition{
		Name:        ToolAskUserQuestion,
		Description: askDescriptionFor(o),
		InputSchema: json.RawMessage(schema),
		Effects:     []tools.Effect{tools.EffectAgent},
		ResourceKey: noResource,
	}}
}
