// Package interactions implements durable requests from the model to the
// humans attached to a session: questions (the ask_user_question tool),
// plan approvals (the exit_plan_mode tool) and MCP elicitations (an MCP
// server asking for input during a tool call, elicitation.go).
//
// An interaction is persisted before it is announced, blocks the tool
// that raised it until an authorised client answers through
// interaction.answer, and is resolved exactly once. Nothing in the daemon
// answers on a human's behalf: a message from another agent, a timeout or
// a restart never produces an answer. After a daemon restart no execution
// is left to wait, so a pending interaction becomes CANCELLED.
package interactions

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/event"
)

// Kind is the kind of an interaction.
type Kind string

const (
	KindQuestion Kind = "question"
	KindPlan     Kind = "plan"
)

// Tool names of the interaction tools.
const (
	ToolAskUserQuestion = "ask_user_question"
	ToolExitPlanMode    = "exit_plan_mode"
)

// Durable event types (defined in internal/domain/event).
const (
	EventRequested   = event.InteractionRequested
	EventAnswered    = event.InteractionAnswered
	EventCancelled   = event.InteractionCancelled
	EventPlanUpdated = event.PlanUpdated
)

// Errors.
var (
	// ErrInvalid marks a malformed request or answer.
	ErrInvalid = errors.New("interactions: invalid")
	// ErrAlreadyResolved is returned when an interaction is answered or
	// cancelled a second time.
	ErrAlreadyResolved = errors.New("interactions: already resolved")
	// ErrUnknown is returned for unknown interaction ids.
	ErrUnknown = errors.New("interactions: unknown interaction")
)

// Limits on a question request.
const (
	MaxQuestions    = 4
	MinOptions      = 2
	MaxOptions      = 4 // Claude Code's AskUserQuestion: 2-4 options
	maxQuestionText = 2000
	maxHeaderText   = 40
	maxLabelText    = 200
	maxOtherText    = 16 << 10
	maxFeedbackText = 64 << 10
	// MaxPreviewText bounds an option's preview; MaxNotesText the notes
	// the user adds to a question (Claude Code: 8192 characters).
	MaxPreviewText = 16 << 10
	MaxNotesText   = 8192
)

// Option is one selectable answer. Preview is Claude Code's optional
// preview content (a mockup, a code snippet), shown as Markdown in a
// monospace box beside the options of a single-select question.
type Option struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Preview     string `json:"preview,omitempty"`
}

// Question is one question with its options.
type Question struct {
	Question    string   `json:"question"`
	Header      string   `json:"header,omitempty"`
	Options     []Option `json:"options"`
	MultiSelect bool     `json:"multi_select,omitempty"`
}

// QuestionPayload is the payload of a question interaction (and the input
// of ask_user_question).
type QuestionPayload struct {
	Questions []Question `json:"questions"`
}

// Validate checks a question request.
func (p QuestionPayload) Validate() error {
	if len(p.Questions) == 0 || len(p.Questions) > MaxQuestions {
		return fmt.Errorf("%w: between 1 and %d questions are required", ErrInvalid, MaxQuestions)
	}
	seen := map[string]bool{}
	for i, q := range p.Questions {
		text := strings.TrimSpace(q.Question)
		if text == "" || len(q.Question) > maxQuestionText {
			return fmt.Errorf("%w: question %d has no text or is too long", ErrInvalid, i+1)
		}
		if seen[q.Question] {
			return fmt.Errorf("%w: question %d repeats an earlier question", ErrInvalid, i+1)
		}
		seen[q.Question] = true
		if len(q.Header) > maxHeaderText {
			return fmt.Errorf("%w: question %d header is longer than %d bytes", ErrInvalid, i+1, maxHeaderText)
		}
		if len(q.Options) < MinOptions || len(q.Options) > MaxOptions {
			return fmt.Errorf("%w: question %d needs between %d and %d options", ErrInvalid, i+1, MinOptions, MaxOptions)
		}
		labels := map[string]bool{}
		for j, o := range q.Options {
			if strings.TrimSpace(o.Label) == "" || len(o.Label) > maxLabelText {
				return fmt.Errorf("%w: question %d option %d has no label or is too long", ErrInvalid, i+1, j+1)
			}
			if labels[o.Label] {
				return fmt.Errorf("%w: question %d repeats the option %q", ErrInvalid, i+1, o.Label)
			}
			if len(o.Preview) > MaxPreviewText {
				return fmt.Errorf("%w: question %d option %d preview is longer than %d bytes", ErrInvalid, i+1, j+1, MaxPreviewText)
			}
			labels[o.Label] = true
		}
	}
	return nil
}

// AnswerValue is the answer to one question: one label, several labels
// (multi-select) or free text.
type AnswerValue struct {
	Labels []string
	Other  string
	// multi records that the wire form was an array.
	multi bool
}

// UnmarshalJSON accepts "label", ["label", ...] or {"other": "text"}.
func (a *AnswerValue) UnmarshalJSON(b []byte) error {
	*a = AnswerValue{}
	if strings.TrimSpace(string(b)) == "null" {
		return fmt.Errorf("an answer must not be null")
	}
	var s string
	if json.Unmarshal(b, &s) == nil {
		a.Labels = []string{s}
		return nil
	}
	var list []string
	if json.Unmarshal(b, &list) == nil {
		a.Labels, a.multi = list, true
		return nil
	}
	var o struct {
		Other *string `json:"other"`
	}
	if err := json.Unmarshal(b, &o); err == nil && o.Other != nil {
		a.Other = *o.Other
		return nil
	}
	return fmt.Errorf(`an answer must be a label, a list of labels or {"other": "text"}`)
}

// MarshalJSON writes the wire form UnmarshalJSON reads.
func (a AnswerValue) MarshalJSON() ([]byte, error) {
	switch {
	case a.Other != "":
		return json.Marshal(map[string]string{"other": a.Other})
	case a.multi || len(a.Labels) != 1:
		labels := a.Labels
		if labels == nil {
			labels = []string{}
		}
		return json.Marshal(labels)
	}
	return json.Marshal(a.Labels[0])
}

// Annotation is Claude Code's per-question annotation: the preview of
// the option the user chose (when the question had previews) and the
// notes the user added.
type Annotation struct {
	Preview string `json:"preview,omitempty"`
	Notes   string `json:"notes,omitempty"`
}

// QuestionAnswer is the answer to a question interaction. Annotations
// are keyed by question text.
type QuestionAnswer struct {
	Answers     map[string]AnswerValue `json:"answers"`
	Annotations map[string]Annotation  `json:"annotations,omitempty"`
}

// ParseQuestionAnswer validates raw against the questions asked: every
// question is answered, labels exist, only a multi-select question takes
// several labels, free text is not empty. It returns the normalised
// answer.
func ParseQuestionAnswer(p QuestionPayload, raw json.RawMessage) (QuestionAnswer, json.RawMessage, error) {
	var a QuestionAnswer
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil {
		return a, nil, fmt.Errorf("%w: answer: %v", ErrInvalid, err)
	}
	if len(a.Answers) == 0 {
		return a, nil, fmt.Errorf("%w: answer.answers is required", ErrInvalid)
	}
	byText := map[string]Question{}
	for _, q := range p.Questions {
		byText[q.Question] = q
	}
	for text := range a.Answers {
		if _, ok := byText[text]; !ok {
			return a, nil, fmt.Errorf("%w: %q is not one of the questions asked", ErrInvalid, text)
		}
	}
	for _, q := range p.Questions {
		v, ok := a.Answers[q.Question]
		if !ok {
			return a, nil, fmt.Errorf("%w: question %q is not answered", ErrInvalid, q.Question)
		}
		if v.Other != "" {
			if strings.TrimSpace(v.Other) == "" || len(v.Other) > maxOtherText {
				return a, nil, fmt.Errorf("%w: free-text answer to %q is empty or too long", ErrInvalid, q.Question)
			}
			continue
		}
		if len(v.Labels) == 0 {
			return a, nil, fmt.Errorf("%w: question %q is not answered", ErrInvalid, q.Question)
		}
		if len(v.Labels) > 1 && !q.MultiSelect {
			return a, nil, fmt.Errorf("%w: question %q takes one answer", ErrInvalid, q.Question)
		}
		picked := map[string]bool{}
		for _, l := range v.Labels {
			found := false
			for _, o := range q.Options {
				if o.Label == l {
					found = true
				}
			}
			if !found {
				return a, nil, fmt.Errorf("%w: %q is not an option of %q", ErrInvalid, l, q.Question)
			}
			if picked[l] {
				return a, nil, fmt.Errorf("%w: option %q chosen twice for %q", ErrInvalid, l, q.Question)
			}
			picked[l] = true
		}
	}
	for text, an := range a.Annotations {
		q, ok := byText[text]
		if !ok {
			return a, nil, fmt.Errorf("%w: annotation %q is not one of the questions asked", ErrInvalid, text)
		}
		if len(an.Notes) > MaxNotesText {
			return a, nil, fmt.Errorf("%w: notes on %q are longer than %d bytes", ErrInvalid, text, MaxNotesText)
		}
		if an.Preview != "" {
			found := false
			for _, o := range q.Options {
				if o.Preview != "" && o.Preview == an.Preview {
					found = true
				}
			}
			if !found {
				return a, nil, fmt.Errorf("%w: annotation preview of %q is not one of its options' previews", ErrInvalid, text)
			}
		}
		if an == (Annotation{}) {
			delete(a.Annotations, text)
		}
	}
	if len(a.Annotations) == 0 {
		a.Annotations = nil
	}
	norm, err := json.Marshal(a)
	if err != nil {
		return a, nil, err
	}
	return a, norm, nil
}

// PlanPayload is the payload of a plan interaction.
type PlanPayload struct {
	// Plan is the plan as the model presented it.
	Plan string `json:"plan"`
	// PlanPath is the daemon-owned plan file ("" when plan files are
	// unavailable). plan.get returns its current content.
	PlanPath string `json:"plan_path,omitempty"`
}

// Modes a plan approval may switch to.
const (
	NextModeAcceptEdits = "acceptEdits"
	NextModeDefault     = "default"
)

// PlanAnswer is the answer to a plan interaction.
type PlanAnswer struct {
	Approved bool `json:"approved"`
	// NextMode is the permission mode the session leaves plan mode for
	// when the plan is approved: acceptEdits or default (the default).
	NextMode string `json:"next_mode,omitempty"`
	// Feedback tells the model what to change (rejection) or what to keep
	// in mind (approval).
	Feedback string `json:"feedback,omitempty"`
}

// ParsePlanAnswer validates and normalises a plan answer.
func ParsePlanAnswer(raw json.RawMessage) (PlanAnswer, json.RawMessage, error) {
	var a PlanAnswer
	var probe struct {
		Approved *bool   `json:"approved"`
		NextMode string  `json:"next_mode"`
		Feedback *string `json:"feedback"`
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&probe); err != nil {
		return a, nil, fmt.Errorf("%w: answer: %v", ErrInvalid, err)
	}
	if probe.Approved == nil {
		return a, nil, fmt.Errorf("%w: answer.approved is required", ErrInvalid)
	}
	a.Approved, a.NextMode = *probe.Approved, probe.NextMode
	if probe.Feedback != nil {
		a.Feedback = *probe.Feedback
	}
	if len(a.Feedback) > maxFeedbackText {
		return a, nil, fmt.Errorf("%w: feedback is too long", ErrInvalid)
	}
	if a.Approved {
		switch a.NextMode {
		case "":
			a.NextMode = NextModeDefault
		case NextModeAcceptEdits, NextModeDefault:
		default:
			return a, nil, fmt.Errorf("%w: next_mode must be acceptEdits or default", ErrInvalid)
		}
	} else if a.NextMode != "" {
		return a, nil, fmt.Errorf("%w: next_mode is only valid with approved: true", ErrInvalid)
	}
	norm, err := json.Marshal(a)
	if err != nil {
		return a, nil, err
	}
	return a, norm, nil
}

// RequiredRole is the attachment role needed to answer an interaction of
// this kind: a controller answers questions, an approver decides plans.
func RequiredRole(k Kind) string {
	if k == KindPlan {
		return "approver"
	}
	return "controller"
}

// QuestionResult renders the answers as the tool result the model reads,
// in Claude Code's words: `Your questions have been answered: "Q"="A",
// …. You can now continue with these answers in mind.` when every answer
// is one of the options and no notes were added, and `The user answered:
// "Q"="A", …. Read the answers carefully — …` otherwise. A question's
// annotation follows its answer: ` selected preview:\n<preview>` and
// ` notes: <notes>`.
func QuestionResult(p QuestionPayload, a QuestionAnswer) string {
	parts := make([]string, 0, len(p.Questions))
	allOptions := true
	for _, q := range p.Questions {
		v := a.Answers[q.Question]
		ans := strings.Join(v.Labels, ", ")
		if v.Other != "" {
			ans, allOptions = v.Other, false
		}
		an := a.Annotations[q.Question]
		if ans == "" && an.Notes == "" {
			continue
		}
		part := `"` + q.Question + `"=(no option selected)`
		if ans != "" {
			part = `"` + q.Question + `"="` + ans + `"`
		}
		if an.Preview != "" {
			part += " selected preview:\n" + an.Preview
		}
		if an.Notes != "" {
			part += " notes: " + an.Notes
			allOptions = false
		}
		parts = append(parts, part)
	}
	if len(parts) == 0 {
		return "The user did not answer the questions."
	}
	list := strings.Join(parts, ", ")
	if allOptions {
		return "Your questions have been answered: " + list + ". You can now continue with these answers in mind."
	}
	return "The user answered: " + list + ". Read the answers carefully \u2014 they may request clarification, changes, or that you not proceed \u2014 and follow what they actually say."
}

// PlanResult renders a plan decision as the tool result the model reads.
// plan is the content of the plan file at approval time (the user may have
// edited it).
func PlanResult(a PlanAnswer, plan string, edited bool) string {
	var b strings.Builder
	if !a.Approved {
		b.WriteString("The user did not approve the plan. Plan mode is still on: do not make changes.")
		if strings.TrimSpace(a.Feedback) != "" {
			b.WriteString("\nThe user's feedback:\n" + a.Feedback)
			b.WriteString("\nRevise the plan and present it again with exit_plan_mode.")
		} else {
			b.WriteString("\nAsk what to change, or revise the plan and present it again with exit_plan_mode.")
		}
		return b.String()
	}
	fmt.Fprintf(&b, "The user approved the plan. Plan mode is off; the permission mode is now %s. You can start implementing.", a.NextMode)
	if strings.TrimSpace(a.Feedback) != "" {
		b.WriteString("\nThe user added:\n" + a.Feedback)
	}
	if edited {
		b.WriteString("\nThe user edited the plan before approving. Follow this version:\n\n")
	} else {
		b.WriteString("\nApproved plan:\n\n")
	}
	b.WriteString(plan)
	return b.String()
}
