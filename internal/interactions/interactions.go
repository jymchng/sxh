// Package interactions implements durable requests from the model to the
// humans attached to a session: questions (the AskUserQuestion tool),
// plan approvals (the ExitPlanMode tool) and MCP elicitations (an MCP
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
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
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
	ToolAskUserQuestion = "AskUserQuestion"
	ToolExitPlanMode    = "ExitPlanMode"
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
	MaxQuestions = 4
	// MaxQuestionsExtended bounds the questions of the extended (host)
	// form (Claude Code 2.1.352: "maxItems":8).
	MaxQuestionsExtended = 8
	MinOptions           = 2
	MaxOptions           = 4 // Claude Code's AskUserQuestion: 2-4 options
	// Claude Code 2.1.353's length limits, in characters as JavaScript
	// counts them (UTF-16 units): a question, an option's label and its
	// description 2000, a header 48 (live, 2026-12-20: 48 passes and 49
	// fails; 25 "é" pass). 2.1.351 had none.
	maxQuestionText    = 2000
	maxHeaderText      = 48
	maxLabelText       = 2000
	maxDescriptionText = 2000
	maxOtherText       = 16 << 10
	maxFeedbackText    = 64 << 10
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

// Question is one question with its options. Kind and the fields after
// it are Claude Code's extended questions (TOOL-78): "text" (a text box)
// and "number" (a value between Min and Max) take no options.
type Question struct {
	Question    string   `json:"question"`
	Header      string   `json:"header,omitempty"`
	Options     []Option `json:"options"`
	MultiSelect bool     `json:"multi_select,omitempty"`

	Kind         string   `json:"kind,omitempty"` // "" or "choice", "text", "number"
	Description  string   `json:"description,omitempty"`
	Placeholder  string   `json:"placeholder,omitempty"`
	Min          *float64 `json:"min,omitempty"`
	Max          *float64 `json:"max,omitempty"`
	Step         *float64 `json:"step,omitempty"`
	DefaultValue *float64 `json:"defaultValue,omitempty"`
	Unit         string   `json:"unit,omitempty"`
}

// Question kinds.
const (
	KindChoice = "choice"
	KindText   = "text"
	KindNumber = "number"
)

// AnswerKind is q's kind ("choice" when omitted).
func (q Question) AnswerKind() string {
	if q.Kind == "" {
		return KindChoice
	}
	return q.Kind
}

// NoPreference is Claude Code's answer text of a skipped question; the
// option labels starting with one of reservedLabels are refused.
const NoPreference = "[No preference]"

var reservedLabels = []string{NoPreference, "[User dismissed", "[User did not answer this question", "The user did not answer this question."}

// QuestionPayload is the payload of a question interaction (and the input
// of AskUserQuestion). Title is the extended questions' heading.
type QuestionPayload struct {
	Title     string     `json:"title,omitempty"`
	Questions []Question `json:"questions"`
	// PreviewFormat is "html" when previews are HTML fragments (config
	// tools.ask_user_question.preview_format); "" is Markdown.
	PreviewFormat string `json:"preview_format,omitempty"`
}

var (
	reHTMLDoc  = regexp.MustCompile(`(?i)<\s*(html|body|!doctype)\b`)
	reHTMLCode = regexp.MustCompile(`(?i)<\s*(script|style)\b`)
	reHTMLTag  = regexp.MustCompile(`(?i)<[a-z][^>]*>`)
	reNumber   = regexp.MustCompile(`^-?\d+(\.\d+)?$`)
)

// htmlPreviewError is Claude Code's refusal of an HTML preview ("" = ok).
func htmlPreviewError(p string) string {
	switch {
	case reHTMLDoc.MatchString(p):
		return "preview must be an HTML fragment, not a full document (no <html>, <body>, or <!DOCTYPE>)"
	case reHTMLCode.MatchString(p):
		return "preview must not contain <script> or <style> tags. Use inline styles via the style attribute if needed."
	case !reHTMLTag.MatchString(p):
		return `preview must contain HTML (previewFormat is set to "html"). Wrap content in a tag like <div> or <pre>.`
	}
	return ""
}

// validateKind applies Claude Code's rules of the extended questions.
func (q Question) validateKind(i int) error {
	kind := q.AnswerKind()
	switch kind {
	case KindChoice, KindText, KindNumber:
	default:
		return fmt.Errorf("%w: question %d: kind must be \"choice\", \"text\" or \"number\"", ErrInvalid, i+1)
	}
	for _, f := range []struct {
		name, kind string
		set        bool
	}{
		{"placeholder", KindText, q.Placeholder != ""}, {"min", KindNumber, q.Min != nil}, {"max", KindNumber, q.Max != nil},
		{"step", KindNumber, q.Step != nil}, {"defaultValue", KindNumber, q.DefaultValue != nil}, {"unit", KindNumber, q.Unit != ""},
	} {
		if f.set && kind != f.kind {
			return fmt.Errorf("%w: question %d: %s applies only to %q questions.", ErrInvalid, i+1, f.name, f.kind)
		}
	}
	if kind == KindChoice {
		return nil
	}
	if len(q.Options) > 0 {
		return fmt.Errorf("%w: question %d: A %q question takes no options; remove them or omit kind to ask a choice question.", ErrInvalid, i+1, kind)
	}
	if q.MultiSelect {
		return fmt.Errorf("%w: question %d: multiSelect applies only to choice questions, not %q.", ErrInvalid, i+1, kind)
	}
	if kind != KindNumber {
		return nil
	}
	if q.Min == nil || q.Max == nil || !(*q.Min < *q.Max) {
		return fmt.Errorf("%w: question %d: A number question needs numeric min and max with min < max.", ErrInvalid, i+1)
	}
	if q.Step != nil && *q.Step <= 0 {
		return fmt.Errorf("%w: question %d: step must be positive", ErrInvalid, i+1)
	}
	if d := q.DefaultValue; d != nil && (*d < *q.Min || *d > *q.Max) {
		return fmt.Errorf("%w: question %d: defaultValue must lie within min..max.", ErrInvalid, i+1)
	}
	return nil
}

// QuestionTooLong is the error of an AskUserQuestion call whose
// question, label, description or header is over its limit (Claude Code
// 2.1.353's words): the user is not asked.
const QuestionTooLong = "InputValidationError: A question, label or description (about 2,000 characters at most) or a header (a few words) is too long to show whole, so the user was not shown the question. Shorten it and ask again."

// ErrTooLong marks the QuestionTooLong error.
var ErrTooLong = errors.New(QuestionTooLong)

// jsLen is the length of s as JavaScript counts it (UTF-16 units).
func jsLen(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r > 0xFFFF {
			n++
		}
	}
	return n
}

// tooLong reports whether a text of the request is over Claude Code's
// limits.
func (p QuestionPayload) tooLong() bool {
	for _, q := range p.Questions {
		if jsLen(q.Question) > maxQuestionText || jsLen(q.Header) > maxHeaderText {
			return true
		}
		for _, o := range q.Options {
			if jsLen(o.Label) > maxLabelText || jsLen(o.Description) > maxDescriptionText {
				return true
			}
		}
	}
	return false
}

// Validate checks a question request. It accepts the eight questions of
// the extended form; the terminal form's four are AskUserQuestion's to
// check (module.go).
func (p QuestionPayload) Validate() error {
	if len(p.Questions) == 0 || len(p.Questions) > MaxQuestionsExtended {
		return fmt.Errorf("%w: between 1 and %d questions are required", ErrInvalid, MaxQuestionsExtended)
	}
	if p.tooLong() {
		return fmt.Errorf("%w: %w", ErrInvalid, ErrTooLong)
	}
	seen := map[string]bool{}
	for i, q := range p.Questions {
		text := strings.TrimSpace(q.Question)
		if text == "" {
			return fmt.Errorf("%w: question %d has no text", ErrInvalid, i+1)
		}
		if seen[q.Question] {
			return fmt.Errorf("%w: question %d repeats an earlier question", ErrInvalid, i+1)
		}
		seen[q.Question] = true
		if err := q.validateKind(i); err != nil {
			return err
		}
		if q.AnswerKind() != KindChoice {
			continue
		}
		if q.Kind != "" && len(q.Options) < MinOptions {
			return fmt.Errorf("%w: question %d: A choice question needs 2-4 options; use kind \"text\" for an open-ended question.", ErrInvalid, i+1)
		}
		if len(q.Options) < MinOptions || len(q.Options) > MaxOptions {
			return fmt.Errorf("%w: question %d needs between %d and %d options", ErrInvalid, i+1, MinOptions, MaxOptions)
		}
		labels := map[string]bool{}
		for j, o := range q.Options {
			if strings.TrimSpace(o.Label) == "" {
				return fmt.Errorf("%w: question %d option %d has no label", ErrInvalid, i+1, j+1)
			}
			for _, r := range reservedLabels {
				if strings.HasPrefix(o.Label, r) {
					return fmt.Errorf("%w: The label %q is reserved for a skipped question. Reword that option and ask again.", ErrInvalid, o.Label)
				}
			}
			if o.Preview != "" && p.PreviewFormat == "html" {
				if msg := htmlPreviewError(o.Preview); msg != "" {
					return fmt.Errorf("%w: question %d option %d: %s", ErrInvalid, i+1, j+1, msg)
				}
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
// (multi-select), free text, or labels and free text (multi-select).
type AnswerValue struct {
	Labels []string
	Other  string
	// multi records that the wire form was an array.
	multi bool
}

// Text is the answer as the model and the transcript have it: the labels
// and the typed text, joined by ", " (Claude Code 2.1.358, live).
func (a AnswerValue) Text() string {
	parts := a.Labels
	if a.Other != "" {
		parts = append(parts[:len(parts):len(parts)], a.Other)
	}
	return strings.Join(parts, ", ")
}

// UnmarshalJSON accepts "label", ["label", ...], {"other": "text"} or
// {"labels": ["label", ...], "other": "text"}.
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
		Labels []string `json:"labels"`
		Other  *string  `json:"other"`
	}
	if err := json.Unmarshal(b, &o); err == nil && o.Other != nil {
		a.Labels, a.Other = o.Labels, *o.Other
		return nil
	}
	return fmt.Errorf(`an answer must be a label, a list of labels or {"other": "text"}`)
}

// MarshalJSON writes the wire form UnmarshalJSON reads.
func (a AnswerValue) MarshalJSON() ([]byte, error) {
	switch {
	case a.Other != "" && len(a.Labels) > 0:
		return json.Marshal(map[string]any{"labels": a.Labels, "other": a.Other})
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
	// Unanswered is how an extended question went unanswered: "skipped",
	// "replied_in_chat" or "dismissed" (Claude Code's annotation).
	Unanswered string `json:"unanswered,omitempty"`
}

// QuestionAnswer is the answer to a question interaction. Annotations
// are keyed by question text.
type QuestionAnswer struct {
	Answers     map[string]AnswerValue `json:"answers"`
	Annotations map[string]Annotation  `json:"annotations,omitempty"`
	// AFKTimeoutMs is Claude Code's afkTimeoutMs: set by a client whose
	// question dialog continued by itself after that many milliseconds
	// without input (the user is away from the keyboard). Answers then
	// holds what the user had selected so far, possibly nothing. Absent
	// on every answer a human gave.
	AFKTimeoutMs int64 `json:"afk_timeout_ms,omitempty"`
	// Partial marks an answer that gives what was answered and no more,
	// as the host of Claude Code's SDK protocol does (2.1.358, live,
	// probes qb to qg of round 7: an "allow" with answers to some of
	// the questions, or to none): a question may be left out, or have
	// an empty answer ([]), with no annotation saying why (feature
	// question_partial_answer).
	Partial bool `json:"partial,omitempty"`
	// Images are the images pasted into the dialog's free-text fields
	// (Claude Code's imageAttachments): the tool result carries them
	// after its text. The daemon's route has checked and fitted them
	// (feature question_images).
	Images []QuestionImage `json:"images,omitempty"`
}

// QuestionImage is one image of an answer, base64 data.
type QuestionImage struct {
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
	// Error: why the model gets a text instead (turn.InputImage.Error).
	Error string `json:"error,omitempty"`
}

// PublicAnswer is an answer as clients see it (events, items, results'
// data): pasted images go to the model only, so "images" is replaced
// by "image_count".
func PublicAnswer(raw json.RawMessage) json.RawMessage {
	if !bytes.Contains(raw, []byte(`"images"`)) {
		return raw
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return raw
	}
	var ims []json.RawMessage
	if json.Unmarshal(fields["images"], &ims) != nil {
		return raw
	}
	delete(fields, "images")
	fields["image_count"], _ = json.Marshal(len(ims))
	out, err := json.Marshal(fields)
	if err != nil {
		return raw
	}
	return out
}

// MaxQuestionImages bounds the images of one answer (the API's limit of
// a request).
const MaxQuestionImages = 100

var questionImageTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// MaxAFKTimeoutMs bounds afk_timeout_ms (Claude Code: a positive int).
const MaxAFKTimeoutMs = 1<<31 - 1

// ParseQuestionAnswer validates raw against the questions asked: every
// question is answered or marked unanswered in its annotation, labels exist, only a multi-select question takes
// several labels, free text is not empty. An answer with afk_timeout_ms
// (the dialog continued by itself) may leave any question unanswered. It
// returns the normalised answer.
func ParseQuestionAnswer(p QuestionPayload, raw json.RawMessage) (QuestionAnswer, json.RawMessage, error) {
	var a QuestionAnswer
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil {
		return a, nil, fmt.Errorf("%w: answer: %v", ErrInvalid, err)
	}
	if a.AFKTimeoutMs < 0 || a.AFKTimeoutMs > MaxAFKTimeoutMs {
		return a, nil, fmt.Errorf("%w: answer.afk_timeout_ms must be a positive number of milliseconds", ErrInvalid)
	}
	afk := a.AFKTimeoutMs > 0
	skipped := 0
	for _, an := range a.Annotations {
		if an.Unanswered != "" {
			skipped++
		}
	}
	if len(a.Answers) == 0 && !afk && skipped == 0 && !a.Partial {
		return a, nil, fmt.Errorf("%w: answer.answers is required", ErrInvalid)
	}
	if a.Answers == nil {
		a.Answers = map[string]AnswerValue{}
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
		an := a.Annotations[q.Question]
		switch an.Unanswered {
		case "", "skipped", "replied_in_chat", "dismissed":
		default:
			return a, nil, fmt.Errorf("%w: annotation of %q: unanswered must be skipped, replied_in_chat or dismissed", ErrInvalid, q.Question)
		}
		if !ok && (an.Unanswered != "" || afk || a.Partial) {
			continue // left unanswered (Claude Code 2.1.339 submits what was answered), or nobody was there
		}
		if a.Partial && v.Other == "" && len(v.Labels) == 0 {
			continue // an empty answer of a partial one
		}
		if !ok {
			return a, nil, fmt.Errorf("%w: question %q is not answered", ErrInvalid, q.Question)
		}
		if v.Other == "" && len(v.Labels) == 1 && v.Labels[0] == NoPreference {
			continue // skipped
		}
		if kind := q.AnswerKind(); kind != KindChoice {
			text := v.Other
			if text == "" && len(v.Labels) == 1 {
				text = v.Labels[0]
			}
			if (v.Other == "" && len(v.Labels) != 1) || strings.TrimSpace(text) == "" || len(text) > maxOtherText {
				return a, nil, fmt.Errorf("%w: question %q takes one %s answer", ErrInvalid, q.Question, kind)
			}
			if kind == KindNumber {
				t := strings.TrimSpace(text)
				n, err := strconv.ParseFloat(t, 64)
				if !reNumber.MatchString(t) || err != nil || (q.Min != nil && n < *q.Min) || (q.Max != nil && n > *q.Max) {
					return a, nil, fmt.Errorf("%w: the answer to %q must be a number within %s..%s", ErrInvalid, q.Question, fmtNum(q.Min), fmtNum(q.Max))
				}
			}
			continue
		}
		if v.Other != "" {
			if strings.TrimSpace(v.Other) == "" || len(v.Other) > maxOtherText {
				return a, nil, fmt.Errorf("%w: free-text answer to %q is empty or too long", ErrInvalid, q.Question)
			}
			if len(v.Labels) == 0 {
				continue
			}
			if !q.MultiSelect {
				return a, nil, fmt.Errorf("%w: question %q takes one answer", ErrInvalid, q.Question)
			}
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
		if _, answered := a.Answers[text]; answered && an.Unanswered != "" && q.Kind == "" && !p.extended() {
			return a, nil, fmt.Errorf("%w: annotation of %q: unanswered on a question that has an answer", ErrInvalid, text)
		}
		if an == (Annotation{}) {
			delete(a.Annotations, text)
		}
	}
	if len(a.Annotations) == 0 {
		a.Annotations = nil
	}
	if len(a.Images) > MaxQuestionImages {
		return a, nil, fmt.Errorf("%w: at most %d images in one answer", ErrInvalid, MaxQuestionImages)
	}
	for i, im := range a.Images {
		if !questionImageTypes[im.MediaType] {
			return a, nil, fmt.Errorf("%w: image %d: media_type must be image/png, image/jpeg, image/gif or image/webp", ErrInvalid, i+1)
		}
		if raw, err := base64.StdEncoding.DecodeString(im.Data); err != nil || len(raw) == 0 {
			return a, nil, fmt.Errorf("%w: image %d: data must be base64", ErrInvalid, i+1)
		}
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
	// AutoMode reports that the session may leave plan mode for the auto
	// mode (next_mode "auto"; clients offer "Yes, and use auto mode").
	AutoMode bool `json:"auto_mode,omitempty"`
}

// Modes a plan approval may switch to.
const (
	NextModeAcceptEdits = "acceptEdits"
	NextModeDefault     = "default"
	// NextModeAuto is valid where the plan payload says auto_mode.
	NextModeAuto = "auto"
)

// PlanAnswer is the answer to a plan interaction.
type PlanAnswer struct {
	Approved bool `json:"approved"`
	// NextMode is the permission mode the session leaves plan mode for
	// when the plan is approved: acceptEdits, default (the default), or
	// auto where the auto mode is available.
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
		case NextModeAcceptEdits, NextModeDefault, NextModeAuto:
		default:
			return a, nil, fmt.Errorf("%w: next_mode must be acceptEdits, default or auto", ErrInvalid)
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
// is one of the options (or a number within range), nothing was skipped
// and no notes were added, and `The user answered: "Q"="A", …. Read the
// answers carefully — …` otherwise, ending with ` The user skipped
// question N; a skip is not a yes.` for skipped questions. A question's
// annotation follows its answer: ` selected preview:\n<preview>` and
// ` notes: <notes>`. An answer with afk_timeout_ms reads `No response
// after Ns — the user may be away from keyboard. …`, followed after a
// blank line by `Before going idle the user had selected: "Q"="A", ….` when
// some answers were selected.
func QuestionResult(p QuestionPayload, a QuestionAnswer) string {
	if !p.extended() && a.AFKTimeoutMs == 0 {
		for _, an := range a.Annotations {
			if an.Unanswered == UnansweredRepliedInChat {
				return repliedInChatResult(p, a)
			}
		}
	}
	parts := make([]string, 0, len(p.Questions))
	var skipped []string
	clean := true
	for i, q := range p.Questions {
		v, ok := a.Answers[q.Question]
		an := a.Annotations[q.Question]
		ans := v.Text()
		if !ok && an.Unanswered != "" && an.Notes == "" && q.Kind == "" && !p.extended() {
			// Claude Code 2.1.351 (parity scenario sdk/unanswered and
			// its probes): a plain question the user skipped is named
			// as skipped; one the card was dismissed on is not shown
			// to the model.
			if an.Unanswered == "skipped" {
				skipped = append(skipped, fmt.Sprintf("question %d", i+1))
			}
			continue
		}
		skip := an.Unanswered == "skipped" || ans == NoPreference
		if skip {
			skipped = append(skipped, fmt.Sprintf("question %d", i+1))
		}
		if an.Notes != "" || an.Unanswered != "" {
			clean = false
		}
		switch kind := q.AnswerKind(); {
		case !ok || ans == "" || skip:
		case kind == KindText:
			clean = false
		case kind == KindNumber:
			// a number within range keeps the result clean
		case v.Other != "":
			clean = false
		}
		answered := ok && ans != "" && !skip
		if !answered && an.Notes == "" {
			continue
		}
		part := `"` + q.Question + `"=(no option selected)`
		if answered {
			part = `"` + q.Question + `"="` + ans + `"`
		}
		if an.Preview != "" && !skip {
			part += " selected preview:\n" + an.Preview
		}
		if an.Notes != "" {
			part += " notes: " + an.Notes
		}
		parts = append(parts, part)
	}
	list := strings.Join(parts, ", ")
	if a.AFKTimeoutMs > 0 {
		if len(parts) == 0 {
			return AFKNoResponse(a.AFKTimeoutMs)
		}
		return AFKNoResponse(a.AFKTimeoutMs) + "\n\nBefore going idle the user had selected: " + list + "."
	}
	if len(parts) == 0 {
		return "The user did not answer the questions."
	}
	if clean && len(skipped) == 0 {
		return "Your questions have been answered: " + list + ". You can now continue with these answers in mind."
	}
	tail := ""
	if len(skipped) > 0 {
		tail = " The user skipped " + strings.Join(skipped, ", ") + "; a skip is not a yes."
	}
	return "The user answered: " + list + ". Read the answers carefully \u2014 they may request clarification, changes, or that you not proceed \u2014 and follow what they actually say." + tail
}

// UnansweredRepliedInChat is the annotation of a question the user
// answered by sending a chat message instead.
const UnansweredRepliedInChat = "replied_in_chat"

// repliedInChatResult is Claude Code 2.1.351's tool result when a chat
// message closed the questions (a question annotated replied_in_chat):
// what was chosen on the card so far, as JSON, and the instruction to go
// by the user's next message (probed 2026-12-18).
func repliedInChatResult(p QuestionPayload, a QuestionAnswer) string {
	chosen := map[string]string{}
	for _, q := range p.Questions {
		v, ok := a.Answers[q.Question]
		if !ok {
			continue
		}
		ans := v.Text()
		if ans == "" || ans == NoPreference || a.Annotations[q.Question].Unanswered != "" {
			continue
		}
		chosen[q.Question] = ans
	}
	text := "[From the app, not the user: a chat message closed these questions before their answers were submitted, nothing was refused"
	if len(chosen) > 0 {
		var b strings.Builder
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(chosen)
		text += ". Chosen on the card so far: " + strings.TrimSpace(b.String())
	}
	return text + ". The user's message follows this result. If you do not see it yet, end your turn now; it will start your next turn. Go by that message, and by these choices where it says nothing else. Do not ask the same questions again.]"
}

// AFKNoResponse is Claude Code's tool result for a question dialog that
// continued by itself after ms milliseconds without input.
func AFKNoResponse(ms int64) string {
	return fmt.Sprintf("No response after %ds \u2014 the user may be away from keyboard. Proceed using your best judgment based on the context so far; you can re-ask this question later if it's still relevant.", int64(math.Round(float64(ms)/1000)))
}

// extended reports whether p uses extended questions.
func (p QuestionPayload) extended() bool {
	if p.Title != "" {
		return true
	}
	for _, q := range p.Questions {
		if q.Kind != "" {
			return true
		}
	}
	return false
}

func fmtNum(f *float64) string {
	if f == nil {
		return ""
	}
	return strconv.FormatFloat(*f, 'f', -1, 64)
}

// PlanResult renders a plan decision as the tool result the model reads.
// plan is the content of the plan file at approval time (the user may have
// edited it).
func PlanResult(a PlanAnswer, plan, planPath string, edited bool) string {
	if !a.Approved {
		if strings.TrimSpace(a.Feedback) != "" {
			return PlanRejectedSaid + a.Feedback
		}
		return PlanRejected
	}
	if strings.TrimSpace(plan) == "" {
		return "User has approved exiting plan mode. You can now proceed."
	}
	var b strings.Builder
	b.WriteString("User has approved your plan. You can now start coding. Start with updating your todo list if applicable")
	if planPath != "" {
		b.WriteString("\nYour plan has been saved to: " + planPath + "\nYou can refer back to it if needed during implementation.")
	}
	if strings.TrimSpace(a.Feedback) != "" {
		b.WriteString("\nThe user added:\n" + a.Feedback)
	}
	if edited {
		b.WriteString("\n## Approved Plan (edited by user):\n")
	} else {
		b.WriteString("\n## Approved Plan:\n")
	}
	b.WriteString(plan)
	return b.String()
}

// Claude Code 2.1.337's results of a rejected tool call: PlanRejected
// without feedback, PlanRejectedSaid followed by the user's words.
const (
	PlanRejected     = "The user doesn't want to proceed with this tool use. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file). STOP what you are doing and wait for the user to tell you how to proceed."
	PlanRejectedSaid = "The user doesn't want to proceed with this tool use. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file). To tell you how to proceed, the user said:\n"
)
