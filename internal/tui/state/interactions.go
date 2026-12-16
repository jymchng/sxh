package state

import (
	"encoding/json"
	"sort"
	"time"
)

// Interactions: questions (AskUserQuestion) and plan approvals
// (ExitPlanMode) waiting for a human (docs/protocol/interactions.md).
// Events: interaction.requested / answered / cancelled, plan.updated.
// Conversation items of type "question" and "plan" carry the same fields,
// so a snapshot seeds pending interactions through a load hook.

// Interaction kinds and states (daemon strings).
const (
	KindQuestion = "question"
	KindPlan     = "plan"
	// KindElicitation is an MCP server's request for input (EXT-10).
	KindElicitation = "elicitation"

	InteractionPending   = "PENDING"
	InteractionAnswered  = "ANSWERED"
	InteractionCancelled = "CANCELLED"
	InteractionExpired   = "EXPIRED"

	ItemQuestion    = "question"
	ItemPlan        = "plan"
	ItemElicitation = "elicitation"
	ItemTodoList    = "todo_list"
)

// Interaction is one question or plan request.
type Interaction struct {
	ID           string
	SessionID    string
	TurnID       string
	CallID       string
	Kind         string
	State        string
	ItemID       string
	RequiredRole string
	Payload      json.RawMessage
	Answer       json.RawMessage
	AnsweredBy   string
	Note         string
	CreatedAt    time.Time
	ResolvedAt   time.Time
	ExpiresAt    time.Time
	Rev          int64
}

// Pending reports an unanswered interaction.
func (in *Interaction) Pending() bool { return in != nil && in.State == InteractionPending }

// Question is one question of an AskUserQuestion request.
type Question struct {
	Question    string           `json:"question"`
	Header      string           `json:"header"`
	Options     []QuestionOption `json:"options"`
	MultiSelect bool             `json:"multi_select"`
	// Claude Code's extended questions (TOOL-78): Kind "text" or "number"
	// takes a typed answer and no options.
	Kind         string   `json:"kind,omitempty"`
	Description  string   `json:"description,omitempty"`
	Placeholder  string   `json:"placeholder,omitempty"`
	Min          *float64 `json:"min,omitempty"`
	Max          *float64 `json:"max,omitempty"`
	Step         *float64 `json:"step,omitempty"`
	DefaultValue *float64 `json:"defaultValue,omitempty"`
	Unit         string   `json:"unit,omitempty"`
}

// QuestionPreviewFormat is "html" when option previews are HTML.
func (in *Interaction) QuestionPreviewFormat() string {
	var p struct {
		PreviewFormat string `json:"preview_format"`
	}
	_ = json.Unmarshal(in.Payload, &p)
	return p.PreviewFormat
}

// QuestionTitle is the extended questions' heading ("" when none).
func (in *Interaction) QuestionTitle() string {
	var p struct {
		Title string `json:"title"`
	}
	_ = json.Unmarshal(in.Payload, &p)
	return p.Title
}

// AFKTimeoutMs is the afk_timeout_ms of an answered question: set when a
// client's question pane continued by itself after that long without
// input (0: a human answered).
func (in *Interaction) AFKTimeoutMs() int64 {
	if in == nil || in.Kind != KindQuestion || in.State != InteractionAnswered {
		return 0
	}
	var a struct {
		AFKTimeoutMs int64 `json:"afk_timeout_ms"`
	}
	_ = json.Unmarshal(in.Answer, &a)
	return a.AFKTimeoutMs
}

// QuestionOption is one offered answer. Preview is shown beside the
// options of a single-select question while the option is focused.
type QuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description"`
	Preview     string `json:"preview,omitempty"`
}

// Questions decodes a question payload.
func (in *Interaction) Questions() []Question {
	var p struct {
		Questions []Question `json:"questions"`
	}
	_ = json.Unmarshal(in.Payload, &p)
	return p.Questions
}

// Plan decodes a plan payload: the plan text and the plan file path.
func (in *Interaction) Plan() (plan, path string) {
	var p struct {
		Plan     string `json:"plan"`
		PlanPath string `json:"plan_path"`
	}
	_ = json.Unmarshal(in.Payload, &p)
	return p.Plan, p.PlanPath
}

// PlanOffersAuto reports whether the plan may be approved into the auto
// mode (payload auto_mode).
func (in *Interaction) PlanOffersAuto() bool {
	var p struct {
		AutoMode bool `json:"auto_mode"`
	}
	_ = json.Unmarshal(in.Payload, &p)
	return p.AutoMode
}

type interactionSet struct {
	byID  map[string]*Interaction
	order []string
}

const (
	extInteractions = "interactions"
	extPlanFile     = "plan_file"
)

func interactions(s *Session) *interactionSet {
	set, _ := s.Ext(extInteractions).(*interactionSet)
	if set == nil {
		set = &interactionSet{byID: map[string]*Interaction{}}
		s.SetExt(extInteractions, set)
	}
	return set
}

// InteractionByID returns one interaction (nil when unknown).
func InteractionByID(s *Session, id string) *Interaction { return interactions(s).byID[id] }

// PendingInteractions returns unanswered interactions, oldest first.
func PendingInteractions(s *Session) []*Interaction {
	set := interactions(s)
	var out []*Interaction
	for _, id := range set.order {
		if in := set.byID[id]; in.Pending() {
			out = append(out, in)
		}
	}
	return out
}

// PlanFile is what the mirror knows of the session's plan file.
type PlanFile struct {
	Path string
	By   string // client that last wrote it through plan.update
	Rev  int64  // bumped on every plan.updated
}

// PlanFileOf returns the plan file record.
func PlanFileOf(s *Session) PlanFile {
	p, _ := s.Ext(extPlanFile).(PlanFile)
	return p
}

// SetPlanPath records a plan path learned from plan.get (read-only facts
// from the daemon; the revision does not change).
func SetPlanPath(s *Session, path string) {
	p := PlanFileOf(s)
	if path != "" && p.Path != path {
		p.Path = path
		s.SetExt(extPlanFile, p)
	}
}

func init() {
	for _, typ := range []string{"interaction.requested", "interaction.answered", "interaction.cancelled"} {
		Register(typ, reduceInteraction)
	}
	Register("plan.updated", reducePlanUpdated)
	RegisterLoadHook(loadInteractions)
	RegisterPrependHook(prependInteractions)
}

// prependInteractions adds the interactions of a page of older items
// before those known (a known one is newer and stays); the plan path
// of an older plan applies only when none is known.
func prependInteractions(s *Session, p Page) {
	set := interactions(s)
	known := PlanFileOf(s).Path != ""
	items := append([]Item(nil), p.Items...)
	sort.SliceStable(items, func(i, j int) bool { return items[i].Seq < items[j].Seq })
	var front []string
	for i := range items {
		it := &items[i]
		if it.Type != ItemQuestion && it.Type != ItemPlan && it.Type != ItemElicitation {
			continue
		}
		in := interactionFromItem(it)
		if in == nil {
			continue
		}
		if _, ok := set.byID[in.ID]; ok {
			continue
		}
		in.Rev = s.nextRev()
		set.byID[in.ID] = in
		front = append(front, in.ID)
		if in.Kind == KindPlan && !known {
			if _, path := in.Plan(); path != "" {
				SetPlanPath(s, path)
			}
		}
	}
	if len(front) > 0 {
		set.order = append(front, set.order...)
	}
}

type interactionPayload struct {
	InteractionID string          `json:"interaction_id"`
	SessionID     string          `json:"session_id"`
	TurnID        string          `json:"turn_id"`
	CallID        string          `json:"call_id"`
	Kind          string          `json:"kind"`
	ItemID        string          `json:"item_id"`
	State         string          `json:"state"`
	Payload       json.RawMessage `json:"payload"`
	RequiredRole  string          `json:"required_role"`
	Answer        json.RawMessage `json:"answer"`
	AnsweredBy    string          `json:"answered_by"`
	CancelledBy   string          `json:"cancelled_by"`
	Reason        string          `json:"reason"`
	CreatedAt     json.RawMessage `json:"created_at"`
	ResolvedAt    json.RawMessage `json:"resolved_at"`
	ExpiresAt     json.RawMessage `json:"expires_at"`
}

func reduceInteraction(s *Session, e Event) Change {
	var p interactionPayload
	if e.Decode(&p) != nil || p.InteractionID == "" {
		return Change{}
	}
	st := p.State
	if st == "" {
		switch e.Type {
		case "interaction.requested":
			st = InteractionPending
		case "interaction.answered":
			st = InteractionAnswered
		default:
			st = InteractionCancelled
		}
	}
	set := interactions(s)
	in := set.byID[p.InteractionID]
	if in != nil && !in.Pending() {
		return Change{} // the first resolution wins; requested is never reopened
	}
	if in == nil {
		in = &Interaction{ID: p.InteractionID}
		set.byID[in.ID] = in
		set.order = append(set.order, in.ID)
	}
	in.State = st
	setIf(&in.SessionID, p.SessionID)
	if in.SessionID == "" {
		in.SessionID = s.info.ID
	}
	setIf(&in.TurnID, p.TurnID)
	setIf(&in.CallID, p.CallID)
	setIf(&in.Kind, p.Kind)
	setIf(&in.ItemID, p.ItemID)
	setIf(&in.RequiredRole, p.RequiredRole)
	if len(p.Payload) > 0 && string(p.Payload) != "null" {
		in.Payload = p.Payload
	}
	if len(p.Answer) > 0 && string(p.Answer) != "null" {
		in.Answer = p.Answer
	}
	setIf(&in.AnsweredBy, p.AnsweredBy)
	setIf(&in.AnsweredBy, p.CancelledBy)
	setIf(&in.Note, p.Reason)
	if t := parseTimeish(p.CreatedAt); !t.IsZero() {
		in.CreatedAt = t
	} else if in.CreatedAt.IsZero() {
		in.CreatedAt = e.At()
	}
	if t := parseTimeish(p.ExpiresAt); !t.IsZero() {
		in.ExpiresAt = t
	}
	if st != InteractionPending {
		if t := parseTimeish(p.ResolvedAt); !t.IsZero() {
			in.ResolvedAt = t
		} else {
			in.ResolvedAt = e.At()
		}
	}
	if in.Kind == KindPlan {
		if _, path := in.Plan(); path != "" {
			SetPlanPath(s, path)
		}
	}
	in.Rev = s.nextRev()
	ch := Change{Approvals: true}
	if it := s.itemIndex[in.ItemID]; it != nil {
		s.Touch(it)
		ch.Items = []string{it.ID}
	}
	if call := s.ToolCallItem(in.CallID); call != nil {
		// The call's rows show the interaction's state (a plan's
		// `Approved sxh's plan`): they change with it.
		s.Touch(call)
		ch.Items = append(ch.Items, call.ID)
	}
	return ch
}

func reducePlanUpdated(s *Session, e Event) Change {
	var p struct {
		Path string `json:"path"`
		By   string `json:"by"`
	}
	_ = e.Decode(&p)
	pf := PlanFileOf(s)
	setIf(&pf.Path, p.Path)
	pf.By = p.By
	pf.Rev = s.nextRev()
	s.SetExt(extPlanFile, pf)
	return Change{Approvals: true}
}

// loadInteractions seeds interactions from question/plan items: the items
// hold the interaction id, kind, state and payload fields.
func loadInteractions(s *Session, snap Snapshot) {
	set := &interactionSet{byID: map[string]*Interaction{}}
	s.SetExt(extInteractions, set)
	items := append([]Item(nil), snap.Items...)
	sort.SliceStable(items, func(i, j int) bool { return items[i].Seq < items[j].Seq })
	for i := range items {
		it := &items[i]
		if it.Type != ItemQuestion && it.Type != ItemPlan && it.Type != ItemElicitation {
			continue
		}
		if in := interactionFromItem(it); in != nil {
			if _, ok := set.byID[in.ID]; !ok {
				set.order = append(set.order, in.ID)
			}
			in.Rev = s.nextRev()
			set.byID[in.ID] = in
			if in.Kind == KindPlan {
				if _, path := in.Plan(); path != "" {
					SetPlanPath(s, path)
				}
			}
		}
	}
}

// interactionFromItem decodes a question/plan conversation item.
func interactionFromItem(it *Item) *Interaction {
	var c struct {
		InteractionID string          `json:"interaction_id"`
		CallID        string          `json:"call_id"`
		Kind          string          `json:"kind"`
		State         string          `json:"state"`
		Answer        json.RawMessage `json:"answer"`
		AnsweredBy    string          `json:"answered_by"`
		Note          string          `json:"note"`
		RequiredRole  string          `json:"required_role"`
	}
	if json.Unmarshal(it.Content, &c) != nil || c.InteractionID == "" {
		return nil
	}
	kind := c.Kind
	if kind == "" {
		kind = it.Type
	}
	st := c.State
	if st == "" {
		st = InteractionPending
	}
	return &Interaction{
		ID: c.InteractionID, SessionID: it.SessionID, TurnID: it.TurnID, CallID: c.CallID, Kind: kind,
		State: st, ItemID: it.ID, RequiredRole: c.RequiredRole, Payload: it.Content, Answer: c.Answer,
		AnsweredBy: c.AnsweredBy, Note: c.Note, CreatedAt: it.CreatedAt,
	}
}

// InteractionOfItem returns the interaction a question/plan item belongs
// to: the live record when the mirror has one, else the item's own
// fields (transcript rendering).
func InteractionOfItem(s *Session, it *Item) *Interaction {
	in := interactionFromItem(it)
	if in == nil {
		return nil
	}
	if s != nil {
		if live := InteractionByID(s, in.ID); live != nil {
			return live
		}
	}
	return in
}

func setIf(dst *string, v string) {
	if v != "" {
		*dst = v
	}
}

// InteractionDTO is the protocol Interaction object returned by
// interaction.list, interaction.get and interaction.answer.
type InteractionDTO struct {
	ID           string          `json:"id"`
	SessionID    string          `json:"session_id"`
	TurnID       string          `json:"turn_id"`
	CallID       string          `json:"call_id"`
	Kind         string          `json:"kind"`
	State        string          `json:"state"`
	ItemID       string          `json:"item_id"`
	Payload      json.RawMessage `json:"payload"`
	RequiredRole string          `json:"required_role"`
	Answer       json.RawMessage `json:"answer"`
	AnsweredBy   string          `json:"answered_by"`
	Note         string          `json:"note"`
	CreatedAt    json.RawMessage `json:"created_at"`
	ResolvedAt   json.RawMessage `json:"resolved_at"`
	ExpiresAt    json.RawMessage `json:"expires_at"`
}

// SeedInteractions merges protocol objects (interaction.list at attach,
// a child's request fetched for its pane) into the mirror exactly as the
// matching events would: the first resolution still wins.
func SeedInteractions(s *Session, list []InteractionDTO) Change {
	var ch Change
	for _, d := range list {
		if d.ID == "" {
			continue
		}
		raw, err := json.Marshal(interactionPayload{
			InteractionID: d.ID, SessionID: d.SessionID, TurnID: d.TurnID, CallID: d.CallID,
			Kind: d.Kind, ItemID: d.ItemID, State: d.State, Payload: d.Payload,
			RequiredRole: d.RequiredRole, Answer: d.Answer, AnsweredBy: d.AnsweredBy,
			Reason: d.Note, CreatedAt: d.CreatedAt, ResolvedAt: d.ResolvedAt, ExpiresAt: d.ExpiresAt,
		})
		if err != nil {
			continue
		}
		typ := "interaction.requested"
		switch d.State {
		case InteractionAnswered:
			typ = "interaction.answered"
		case InteractionCancelled, InteractionExpired:
			typ = "interaction.cancelled"
		}
		ch = ch.Merge(reduceInteraction(s, Event{Type: typ, Payload: raw}))
	}
	return ch
}
