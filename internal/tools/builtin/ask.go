package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
)

// Interaction tools: AskUserQuestion and ExitPlanMode. They block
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
	ToolAskUserQuestion = "AskUserQuestion"
	ToolExitPlanMode    = "ExitPlanMode"
)

// askCC splits Claude Code 2.1.337's AskUserQuestion description into
// the text before its preview section and the section itself (the
// Markdown variant).
func askCC() (head, preview string) {
	d := ClaudeCodeDescription(ToolAskUserQuestion)
	i := strings.Index(d, "\nPreview feature:")
	if i < 0 {
		panic("builtin: Claude Code's AskUserQuestion text has no preview section")
	}
	return d[:i], d[i:]
}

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
	`"questions":{"type":"array","minItems":1,"maxItems":8,"description":"Questions to ask the user (most important first). Ask 4 at most, unless the user or your instructions name a higher number. The 1-8 questions and 2-4 options bounds are hard schema constraints; do not exceed them even if the user requests more \u2014 split into multiple calls instead.","items":{"type":"object","properties":{` +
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

// AskOptions selects the host variant of AskUserQuestion: Extended
// questions (config tools.ask_user_question.extended) and the preview
// format ("markdown" or "html"; "" offers no option previews, as Claude
// Code 2.1.339's terminal).
type AskOptions struct {
	Extended      bool
	PreviewFormat string
	// SDK: a print-mode session ("sxh -p"). Claude Code 2.1.351 keeps the
	// options' preview field in the schema of its SDK sessions, without
	// the description's preview section, while its terminal drops it
	// (parity harness permtool.text and .stream-json against the TUI
	// runs).
	SDK bool
}

// askDescriptionFor is the description of the variant o.
func askDescriptionFor(o AskOptions) string {
	d, preview := askCC()
	if o.Extended {
		d += askExtendedNote
	}
	switch o.PreviewFormat {
	case "html":
		return d + askPreviewFeatureHTML
	case "markdown":
		return d + preview
	}
	// Claude Code 2.1.339 offers option previews only when the host asks
	// for them (previewFormat); its terminal does not (parity harness).
	return d
}

// withoutOptionPreview drops the options' preview field from an
// AskUserQuestion schema, keeping the order of the other fields: the
// first "preview" key of the schema is that field (the annotations'
// preview, which Claude Code keeps, comes later).
func withoutOptionPreview(schema json.RawMessage) json.RawMessage {
	s := string(schema)
	i := strings.Index(s, `"preview":{`)
	if i < 0 {
		return schema
	}
	depth, end := 0, -1
	for k := i + len(`"preview":`); k < len(s) && end < 0; k++ {
		switch s[k] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				end = k + 1
			}
		case '"':
			// Skip a string (descriptions may hold braces).
			for k++; k < len(s) && s[k] != '"'; k++ {
				if s[k] == '\\' {
					k++
				}
			}
		}
	}
	if end < 0 {
		return schema
	}
	start := i
	switch {
	case end < len(s) && s[end] == ',':
		end++
	case start > 0 && s[start-1] == ',':
		start--
	}
	out := json.RawMessage(s[:start] + s[end:])
	if !json.Valid(out) {
		return schema
	}
	return out
}

// NormalizeAskInput rewrites Claude Code's multiSelect into the
// multi_select of the question payload and drops answers, annotations
// and metadata (in Claude Code its permission component fills them in;
// a model's values are ignored).
func NormalizeAskInput(input json.RawMessage) json.RawMessage {
	var in map[string]json.RawMessage
	if json.Unmarshal(input, &in) != nil {
		return input
	}
	changed := false
	for _, k := range []string{"answers", "annotations", "metadata"} {
		if _, ok := in[k]; ok {
			delete(in, k)
			changed = true
		}
	}
	var qs []map[string]json.RawMessage
	if json.Unmarshal(in["questions"], &qs) != nil {
		if !changed {
			return input
		}
		out, err := json.Marshal(in)
		if err != nil {
			return input
		}
		return out
	}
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
	// refuse is what is wrong with an input ("": nothing).
	refuse func(json.RawMessage) string
}

// Validate implements tools.Validator.
func (t *interactionTool) Validate(_ context.Context, input json.RawMessage) string {
	if t.refuse == nil {
		return ""
	}
	return t.refuse(input)
}

// noPreviewsHere refuses an option with a preview where none is offered
// (Claude Code 2.1.358, live, gen-oddscreen.py scrask).
func noPreviewsHere(input json.RawMessage) string {
	var in struct {
		Questions []struct {
			Options []map[string]json.RawMessage `json:"options"`
		} `json:"questions"`
	}
	_ = json.Unmarshal(input, &in)
	for _, q := range in.Questions {
		for _, o := range q.Options {
			if _, ok := o["preview"]; ok {
				return "InputValidationError: Only an option's label and description are shown here, not previews. Write what the user needs to compare in your reply or in the descriptions, then ask again with those two fields alone."
			}
		}
	}
	return ""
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

// NewAskUserQuestion returns the AskUserQuestion tool backed by h.
func NewAskUserQuestion(h InteractionHandler) tools.Tool {
	return NewAskUserQuestionWith(h, AskOptions{})
}

// NewAskUserQuestionWith returns the AskUserQuestion variant o.
func NewAskUserQuestionWith(h InteractionHandler, o AskOptions) tools.Tool {
	schema := ClaudeCodeSchema(ToolAskUserQuestion)
	if o.Extended {
		schema = json.RawMessage(askExtendedSchema)
	}
	var refuse func(json.RawMessage) string
	if o.PreviewFormat == "" && !o.SDK {
		schema = withoutOptionPreview(schema)
		refuse = noPreviewsHere
	}
	return &interactionTool{handle: h, refuse: refuse, def: tools.Definition{
		Name:        ToolAskUserQuestion,
		Description: askDescriptionFor(o),
		InputSchema: schema,
		Effects:     []tools.Effect{tools.EffectAgent},
		ResourceKey: noResource,
	}}
}
