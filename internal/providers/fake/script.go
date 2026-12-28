package fake

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/providers"
)

// ScriptEnv names the environment variable that points a daemon's fake
// provider at a JSON script file (only honoured for providers of type
// fake; see docs/providers.md).
const ScriptEnv = "SXH_FAKE_SCRIPT"

// Script is a declarative, JSON-loadable fake-provider script.
//
// Selection order for every CreateResponse call:
//  1. the FIFO step queue (SetSteps, or Script.Steps) while non-empty;
//  2. the first rule whose match/match_system/match_model all match;
//  3. Fallback;
//  4. OnExhausted ("error", the default, or "echo").
//
// Rule steps are selected statelessly from the request itself (see
// Rule), so concurrent sessions never consume each other's steps.
type Script struct {
	// Models are the advertised model ids (Models()); default is the
	// provider's configured model.
	Models []string `json:"models,omitempty"`
	// Steps is a top-level FIFO queue with the same semantics as SetSteps.
	// When non-empty it replaces the queue on SetScript/reload.
	Steps []ScriptStep `json:"steps,omitempty"`
	// Rules are matched in order against each request.
	Rules []Rule `json:"rules,omitempty"`
	// Fallback serves requests no rule matched.
	Fallback *Rule `json:"fallback,omitempty"`
	// OnExhausted is "error" (default) or "echo" (reply "(fake) <input>").
	OnExhausted string `json:"on_exhausted,omitempty"`
}

// Rule selects steps for requests whose turn input (the text of the last
// user message carrying text), system prompt and model match. The step
// used is the rule position equal to the number of assistant messages
// after that user message, i.e. the number of model responses already
// produced in this turn.
type Rule struct {
	Name        string       `json:"name,omitempty"`
	Match       string       `json:"match,omitempty"`        // regexp on the turn input
	MatchSystem string       `json:"match_system,omitempty"` // regexp on Request.System
	MatchModel  string       `json:"match_model,omitempty"`  // regexp on Request.Model
	Steps       []ScriptStep `json:"steps"`
	// Then is "error" (default) or "repeat_last" once positions run out.
	Then string `json:"then,omitempty"`
}

// ScriptStep is one scripted model response.
type ScriptStep struct {
	// MatchToolResult guards the step: a run of guarded steps followed by
	// the next unguarded (default) step forms ONE position, and the first
	// guard matching the previous tool results wins. Special values:
	// "denied" (a result contains "denied") and "is_error" (a result is an
	// error); "note:<regexp>" matches a text block that follows the
	// results in their message (a note given with a "Yes"); anything else
	// is a regexp over each result's content.
	MatchToolResult string `json:"match_tool_result,omitempty"`

	Reasoning []string `json:"reasoning,omitempty"` // EventReasoningDelta chunks (first)
	// Text chunks (EventDelta). Templates: {{input}} (turn input),
	// {{model}} (request model), {{n}} (1-based model call in the turn).
	// In the arguments of ToolCalls: {{plan_file}} (the session's plan
	// file, as plan mode's reminder in the request names it).
	Text       []string   `json:"text,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"` // parallel tool calls
	Usage      *UsageSpec `json:"usage,omitempty"`      // nil: no usage reported
	StopReason string     `json:"stop_reason,omitempty"`

	FirstTokenDelayMS int `json:"first_token_delay_ms,omitempty"`
	ChunkDelayMS      int `json:"chunk_delay_ms,omitempty"`

	Hold   string `json:"hold,omitempty"`    // gate name
	HoldAt int    `json:"hold_at,omitempty"` // chunk index (reasoning+text) to park before

	Error  *ErrorSpec `json:"error,omitempty"`
	Expect *Expect    `json:"expect,omitempty"`
}

func (ScriptStep) step() {}

// ToolCall is one scripted tool invocation. An empty ID becomes
// "call_<n>_<i>"; empty Args become {}.
type ToolCall struct {
	ID   string          `json:"id,omitempty"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args,omitempty"`
}

// UsageSpec scripts the usage report of a step.
type UsageSpec struct {
	Input      int64 `json:"input,omitempty"`
	Output     int64 `json:"output,omitempty"`
	CacheRead  int64 `json:"cache_read,omitempty"`
	CacheWrite int64 `json:"cache_write,omitempty"`
}

// ErrorSpec injects a typed provider error.
type ErrorSpec struct {
	// Kind: rate_limit|usage_limit|overloaded|auth|context_length|network|timeout|
	// server|bad_request|other.
	Kind      string `json:"kind"`
	Retryable bool   `json:"retryable,omitempty"`
	Message   string `json:"message,omitempty"`
	// AfterChunks emits this many reasoning/text chunks before failing.
	AfterChunks int `json:"after_chunks,omitempty"`
	// OnAttempt fires the error only on this 1-based attempt of the same
	// request (retries); 0 fires on every attempt.
	OnAttempt int `json:"on_attempt,omitempty"`
}

// Expect asserts on the request; a mismatch fails the stream with a
// non-retryable "fake: expectation failed: ..." error.
type Expect struct {
	SystemContains    string   `json:"system_contains,omitempty"`
	SystemNotContains string   `json:"system_not_contains,omitempty"`
	ToolsInclude      []string `json:"tools_include,omitempty"`
	Model             string   `json:"model,omitempty"`
	MessagesMin       int      `json:"messages_min,omitempty"`
	LastUserContains  string   `json:"last_user_contains,omitempty"`
	// ConversationContains and ConversationNotContains look at the text
	// of every user and assistant message of the request (not the
	// system prompt or tool results): what the model is given of the
	// conversation so far.
	ConversationContains    string `json:"conversation_contains,omitempty"`
	ConversationNotContains string `json:"conversation_not_contains,omitempty"`
	// ConversationContainsAll: every one of these texts is in the
	// conversation.
	ConversationContainsAll []string `json:"conversation_contains_all,omitempty"`
}

var errorKinds = map[string]providers.ErrorKind{
	"rate_limit":     providers.ErrRateLimit,
	"overloaded":     providers.ErrOverloaded,
	"auth":           providers.ErrAuth,
	"context_length": providers.ErrBadRequest,
	"network":        providers.ErrNetwork,
	"timeout":        providers.ErrTimeout,
	"server":         providers.ErrServer,
	"usage_limit":    providers.ErrRateLimit,
	"bad_request":    providers.ErrBadRequest,
	"other":          providers.ErrUnknown,
	"":               providers.ErrUnknown,
}

var errorStatus = map[string]int{
	"rate_limit": 429, "usage_limit": 429, "overloaded": 529, "auth": 401, "context_length": 400,
	"timeout": 408, "server": 500, "bad_request": 400,
}

func (e *ErrorSpec) toError(provider string) error {
	msg := e.Message
	if msg == "" {
		kind := e.Kind
		if kind == "" {
			kind = "other"
		}
		msg = "fake: injected " + kind + " error"
	}
	pe := &providers.Error{
		Provider:   provider,
		Kind:       errorKinds[e.Kind],
		StatusCode: errorStatus[e.Kind],
		Retryable:  e.Retryable,
		Msg:        msg,
	}
	if e.Kind == "usage_limit" { // the plan's 5-hour limit
		pe.UsageLimit = &providers.RateLimit{Name: "five_hour", Status: "rejected", ResetsAt: time.Now().Add(time.Hour)}
	}
	return pe
}

// ParseScript decodes a JSON script strictly (unknown fields are errors)
// and validates it (regexps, kinds, modes).
func ParseScript(b []byte) (*Script, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var s Script
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("fake: parse script: %w", err)
	}
	if _, err := compileScript(&s); err != nil {
		return nil, err
	}
	return &s, nil
}

// LoadScript reads and parses a JSON script file.
func LoadScript(path string) (*Script, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("fake: read script %s: %w", path, err)
	}
	s, err := ParseScript(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

// ---- compiled form ----

type compiledScript struct {
	models      []string
	rules       []*compiledRule
	fallback    *compiledRule
	onExhausted string
}

type compiledRule struct {
	name                           string
	match, matchSystem, matchModel *regexp.Regexp
	positions                      []position
	repeatLast                     bool
}

type position struct {
	alts []guarded
	def  *ScriptStep
}

type guarded struct {
	g    guard
	step ScriptStep
}

type guard struct {
	special string // "denied" | "is_error" | ""
	re      *regexp.Regexp
}

func compileScript(s *Script) (*compiledScript, error) {
	cs := &compiledScript{models: append([]string(nil), s.Models...)}
	switch s.OnExhausted {
	case "", "error", "echo":
		cs.onExhausted = s.OnExhausted
	default:
		return nil, fmt.Errorf("fake: on_exhausted must be echo|error, got %q", s.OnExhausted)
	}
	for i, st := range s.Steps {
		if err := validateStep(st); err != nil {
			return nil, fmt.Errorf("fake: steps[%d]: %w", i, err)
		}
	}
	for i := range s.Rules {
		r, err := compileRule(&s.Rules[i], fmt.Sprintf("rule[%d]", i))
		if err != nil {
			return nil, err
		}
		cs.rules = append(cs.rules, r)
	}
	if s.Fallback != nil {
		r, err := compileRule(s.Fallback, "fallback")
		if err != nil {
			return nil, err
		}
		cs.fallback = r
	}
	return cs, nil
}

func compileRule(r *Rule, defName string) (*compiledRule, error) {
	cr := &compiledRule{name: r.Name}
	if cr.name == "" {
		cr.name = defName
	}
	var err error
	if cr.match, err = optRegexp(r.Match); err != nil {
		return nil, fmt.Errorf("fake: rule %s: match: %w", cr.name, err)
	}
	if cr.matchSystem, err = optRegexp(r.MatchSystem); err != nil {
		return nil, fmt.Errorf("fake: rule %s: match_system: %w", cr.name, err)
	}
	if cr.matchModel, err = optRegexp(r.MatchModel); err != nil {
		return nil, fmt.Errorf("fake: rule %s: match_model: %w", cr.name, err)
	}
	switch r.Then {
	case "", "error":
	case "repeat_last":
		cr.repeatLast = true
	default:
		return nil, fmt.Errorf("fake: rule %s: then must be error|repeat_last, got %q", cr.name, r.Then)
	}
	var pending []guarded
	for i, st := range r.Steps {
		if err := validateStep(st); err != nil {
			return nil, fmt.Errorf("fake: rule %s step %d: %w", cr.name, i, err)
		}
		if st.MatchToolResult != "" {
			g, err := compileGuard(st.MatchToolResult)
			if err != nil {
				return nil, fmt.Errorf("fake: rule %s step %d: match_tool_result: %w", cr.name, i, err)
			}
			pending = append(pending, guarded{g: g, step: st})
			continue
		}
		def := st
		cr.positions = append(cr.positions, position{alts: pending, def: &def})
		pending = nil
	}
	if len(pending) > 0 {
		cr.positions = append(cr.positions, position{alts: pending})
	}
	return cr, nil
}

func optRegexp(p string) (*regexp.Regexp, error) {
	if p == "" {
		return nil, nil
	}
	return regexp.Compile(p)
}

func compileGuard(p string) (guard, error) {
	switch p {
	case "denied", "is_error":
		return guard{special: p}, nil
	}
	if n, ok := strings.CutPrefix(p, "note:"); ok {
		re, err := regexp.Compile(n)
		if err != nil {
			return guard{}, err
		}
		return guard{special: "note", re: re}, nil
	}
	re, err := regexp.Compile(p)
	if err != nil {
		return guard{}, err
	}
	return guard{re: re}, nil
}

func validateStep(st ScriptStep) error {
	if st.FirstTokenDelayMS < 0 || st.ChunkDelayMS < 0 || st.HoldAt < 0 {
		return fmt.Errorf("delays and hold_at must be >= 0")
	}
	if st.Error != nil {
		if _, ok := errorKinds[st.Error.Kind]; !ok {
			return fmt.Errorf("unknown error kind %q", st.Error.Kind)
		}
		if st.Error.AfterChunks < 0 || st.Error.OnAttempt < 0 {
			return fmt.Errorf("error after_chunks and on_attempt must be >= 0")
		}
	}
	for i, tc := range st.ToolCalls {
		if tc.Name == "" {
			return fmt.Errorf("tool_calls[%d]: name is required", i)
		}
		if len(tc.Args) > 0 && !json.Valid(tc.Args) {
			return fmt.Errorf("tool_calls[%d]: args must be valid JSON", i)
		}
	}
	return nil
}

func (r *compiledRule) matches(req providers.Request, sel selection) bool {
	if r.match != nil && !r.match.MatchString(sel.input) {
		return false
	}
	if r.matchSystem != nil && !r.matchSystem.MatchString(req.System) {
		return false
	}
	if r.matchModel != nil && !r.matchModel.MatchString(req.Model) {
		return false
	}
	return true
}

// stepFor picks the step for the request's position.
func (r *compiledRule) stepFor(sel selection) (ScriptStep, error) {
	idx := sel.index
	if idx >= len(r.positions) {
		if !r.repeatLast || len(r.positions) == 0 {
			return ScriptStep{}, fmt.Errorf("fake: rule %s has no step %d", r.name, idx)
		}
		idx = len(r.positions) - 1
	}
	p := r.positions[idx]
	for _, a := range p.alts {
		if a.g.matches(sel.toolMsg) {
			return a.step, nil
		}
	}
	if p.def != nil {
		return *p.def, nil
	}
	return ScriptStep{}, fmt.Errorf("fake: rule %s step %d: no match_tool_result alternative matched", r.name, idx)
}

func (g guard) matches(m *providers.Message) bool {
	if m == nil {
		return false
	}
	for _, b := range m.Blocks {
		if g.special == "note" {
			if tb, ok := b.(providers.TextBlock); ok && g.re.MatchString(tb.Text) {
				return true
			}
			continue
		}
		tr, ok := b.(providers.ToolResultBlock)
		if !ok {
			continue
		}
		switch {
		case g.special == "denied":
			if strings.Contains(strings.ToLower(tr.Content), "denied") {
				return true
			}
		case g.special == "is_error":
			if tr.IsError {
				return true
			}
		case g.re != nil:
			if g.re.MatchString(tr.Content) {
				return true
			}
		}
	}
	return false
}

func (e *Expect) check(req providers.Request, sel selection) string {
	if e.SystemContains != "" && !strings.Contains(req.System, e.SystemContains) {
		return fmt.Sprintf("system prompt does not contain %q", e.SystemContains)
	}
	if e.SystemNotContains != "" && strings.Contains(req.System, e.SystemNotContains) {
		return fmt.Sprintf("system prompt contains %q", e.SystemNotContains)
	}
	for _, name := range e.ToolsInclude {
		found := false
		for _, t := range req.Tools {
			if t.Name == name {
				found = true
				break
			}
		}
		if !found {
			return fmt.Sprintf("tool %q not offered", name)
		}
	}
	if e.Model != "" && req.Model != e.Model {
		return fmt.Sprintf("model is %q, want %q", req.Model, e.Model)
	}
	if e.MessagesMin > 0 && len(req.Messages) < e.MessagesMin {
		return fmt.Sprintf("%d messages, want at least %d", len(req.Messages), e.MessagesMin)
	}
	if e.LastUserContains != "" && !strings.Contains(sel.input, e.LastUserContains) {
		return fmt.Sprintf("turn input %q does not contain %q", sel.input, e.LastUserContains)
	}
	if e.ConversationContains != "" || e.ConversationNotContains != "" || len(e.ConversationContainsAll) > 0 {
		var conv strings.Builder
		for _, m := range req.Messages {
			if m.Role == providers.RoleUser || m.Role == providers.RoleAssistant {
				conv.WriteString(m.Text())
				conv.WriteString("\n")
			}
		}
		if e.ConversationContains != "" && !strings.Contains(conv.String(), e.ConversationContains) {
			return fmt.Sprintf("the conversation does not contain %q", e.ConversationContains)
		}
		if e.ConversationNotContains != "" && strings.Contains(conv.String(), e.ConversationNotContains) {
			return fmt.Sprintf("the conversation contains %q", e.ConversationNotContains)
		}
		for _, want := range e.ConversationContainsAll {
			if !strings.Contains(conv.String(), want) {
				return fmt.Sprintf("the conversation does not contain %q", want)
			}
		}
	}
	return ""
}

// ---- request analysis ----

// selection is the stateless view of a request used to pick steps.
type selection struct {
	input   string             // text of the last user message carrying text
	index   int                // assistant messages after it (model calls so far)
	toolMsg *providers.Message // last tool-result message after it
	model   string
}

func analyze(req providers.Request, defModel string) selection {
	sel := selection{model: req.Model}
	if sel.model == "" {
		sel.model = defModel
	}
	last := -1
	for i := len(req.Messages) - 1; i >= 0; i-- {
		m := req.Messages[i]
		if continuation(m) {
			continue // an output-limit continuation is no prompt
		}
		if m.Role == providers.RoleUser && hasText(m) || m.Role == providers.RoleTool && holdsPrompt(m) {
			last = i
			break
		}
	}
	if last >= 0 {
		sel.input = turnText(req.Messages[last])
	}
	for i := last + 1; i < len(req.Messages); i++ {
		switch req.Messages[i].Role {
		case providers.RoleAssistant:
			sel.index++
		case providers.RoleTool:
			m := req.Messages[i]
			sel.toolMsg = &m
		}
	}
	return sel
}

// turnText is the text the user typed in m: its text blocks without the
// <system-reminder> blocks the harness puts before it (the instruction
// files, the git status), unless m holds nothing else.
func turnText(m providers.Message) string {
	var typed []string
	for _, b := range m.Blocks {
		if t, ok := b.(providers.TextBlock); ok && !strings.HasPrefix(t.Text, "<system-reminder>") && t.Text != interruptedForToolUse && t.Text != interruptedByUser {
			typed = append(typed, t.Text)
		}
	}
	if len(typed) == 0 {
		return m.Text()
	}
	return strings.Join(typed, "\n")
}

// holdsPrompt reports whether a tool-result message carries a prompt
// that joined it: a fork's directive, or the prompt after a refusal that
// ended the turn.
func holdsPrompt(m providers.Message) bool {
	for _, b := range m.Blocks {
		if t, ok := b.(providers.TextBlock); ok && (strings.HasPrefix(t.Text, "<fork-boilerplate>") || t.Text == interruptedForToolUse || t.Text == interruptedByUser) {
			return true
		}
	}
	return false
}

// interruptedForToolUse is tools.InterruptedForToolUse.
const interruptedForToolUse = "[Request interrupted by user for tool use]\n"

// interruptedByUser is tools.InterruptedByUser.
const interruptedByUser = "[Request interrupted by user]\n"

func hasText(m providers.Message) bool {
	for _, b := range m.Blocks {
		if _, ok := b.(providers.TextBlock); ok {
			return true
		}
	}
	return false
}

// ---- step → stream actions ----

func (sel selection) expand(s string) string {
	if !strings.Contains(s, "{{") {
		return s
	}
	return strings.NewReplacer(
		"{{input}}", sel.input,
		"{{model}}", sel.model,
		"{{n}}", strconv.Itoa(sel.index+1),
	).Replace(s)
}

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }

// scriptActions renders a ScriptStep for one request. attempt is the
// 1-based attempt number of this (rule, position, request) combination.
func (f *Fake) scriptActions(st ScriptStep, sel selection, attempt int, req providers.Request) []action {
	if st.Expect != nil {
		if msg := st.Expect.check(req, sel); msg != "" {
			return []action{{kind: actFail, err: fmt.Errorf("fake: expectation failed: %s", msg)}}
		}
	}
	type chunk struct {
		kind providers.EventKind
		text string
	}
	var chunks []chunk
	for _, r := range st.Reasoning {
		chunks = append(chunks, chunk{providers.EventReasoningDelta, sel.expand(r)})
	}
	var text strings.Builder
	for _, t := range st.Text {
		e := sel.expand(t)
		text.WriteString(e)
		chunks = append(chunks, chunk{providers.EventDelta, e})
	}
	errActive := st.Error != nil && (st.Error.OnAttempt == 0 || st.Error.OnAttempt == attempt)
	holdAt := st.HoldAt
	if holdAt > len(chunks) {
		holdAt = len(chunks)
	}
	var acts []action
	for i := 0; i <= len(chunks); i++ {
		switch {
		case i == 0 && st.FirstTokenDelayMS > 0:
			acts = append(acts, action{kind: actDelay, d: ms(st.FirstTokenDelayMS)})
		case i > 0 && i < len(chunks) && st.ChunkDelayMS > 0:
			acts = append(acts, action{kind: actDelay, d: ms(st.ChunkDelayMS)})
		}
		if st.Hold != "" && i == holdAt {
			acts = append(acts, action{kind: actHold, gate: st.Hold})
		}
		if errActive && i == min(st.Error.AfterChunks, len(chunks)) {
			return append(acts, action{kind: actFail, err: st.Error.toError(f.Name())})
		}
		if i < len(chunks) {
			acts = append(acts, action{kind: actEmit, ev: providers.StreamEvent{Kind: chunks[i].kind, Delta: chunks[i].text}})
		}
	}
	msg := &providers.Message{Role: providers.RoleAssistant}
	if text.Len() > 0 {
		msg.Blocks = append(msg.Blocks, providers.TextBlock{Text: text.String()})
	}
	msg.Blocks = append(msg.Blocks, toolUses(withPlanFile(st.ToolCalls, req), sel.index)...)
	msg.StopReason = st.StopReason
	if msg.StopReason == "" {
		msg.StopReason = providers.StopEndTurn
		if len(st.ToolCalls) > 0 {
			msg.StopReason = providers.StopToolUse
		}
	}
	var usage *providers.Usage
	if st.Usage != nil {
		usage = &providers.Usage{
			InputTokens: st.Usage.Input, OutputTokens: st.Usage.Output,
			CacheReadTokens: st.Usage.CacheRead, CacheWriteTokens: st.Usage.CacheWrite,
		}
	}
	return append(acts, action{kind: actEmit, ev: providers.StreamEvent{
		Kind: providers.EventMessageComplete, Message: msg, Usage: usage,
	}})
}

// planFileRE finds the session's plan file in a request: plan mode's
// reminder names it ("You should create your plan at <path> using the
// Write tool").
var planFileRE = regexp.MustCompile(`/[A-Za-z0-9_./~-]*/plans/[A-Za-z0-9_.-]+\.md`)

// withPlanFile replaces {{plan_file}} in the arguments of scripted tool
// calls with the plan file the request names, so that a script can
// write the plan before it calls ExitPlanMode. Calls without the
// template are returned as they are.
func withPlanFile(calls []ToolCall, req providers.Request) []ToolCall {
	const tmpl = "{{plan_file}}"
	uses := false
	for _, c := range calls {
		uses = uses || bytes.Contains(c.Args, []byte(tmpl))
	}
	if !uses {
		return calls
	}
	raw, _ := json.Marshal(req.Messages)
	path := planFileRE.FindString(req.System + " " + string(raw))
	quoted, _ := json.Marshal(path)
	out := append([]ToolCall(nil), calls...)
	for i := range out {
		out[i].Args = bytes.ReplaceAll(out[i].Args, []byte(tmpl), quoted[1:len(quoted)-1])
	}
	return out
}

func toolUses(calls []ToolCall, index int) []providers.ContentBlock {
	out := make([]providers.ContentBlock, 0, len(calls))
	for i, tc := range calls {
		id := tc.ID
		if id == "" {
			id = fmt.Sprintf("call_%d_%d", index+1, i+1)
		}
		args := tc.Args
		if len(args) == 0 {
			args = json.RawMessage("{}")
		}
		out = append(out, providers.ToolUseBlock{CallID: id, Name: tc.Name, Input: args})
	}
	return out
}

func echoActions(sel selection) []action {
	text := strings.TrimSpace("(fake) " + sel.input)
	return []action{
		{kind: actEmit, ev: providers.StreamEvent{Kind: providers.EventDelta, Delta: text}},
		{kind: actEmit, ev: providers.StreamEvent{Kind: providers.EventMessageComplete, Message: &providers.Message{
			Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{providers.TextBlock{Text: text}},
			StopReason: providers.StopEndTurn,
		}}},
	}
}

// continuation reports a message whose last text is an output-limit
// continuation of the agent loop or the compaction (Claude Code's texts
// all open with one of these): the request continues the same turn.
func continuation(m providers.Message) bool {
	if m.Role != providers.RoleUser && m.Role != providers.RoleTool {
		return false
	}
	for i := len(m.Blocks) - 1; i >= 0; i-- {
		if t, ok := m.Blocks[i].(providers.TextBlock); ok {
			if !strings.HasPrefix(strings.TrimPrefix(t.Text, "<system-reminder>\n"), "Output token limit hit") {
				return false
			}
			// A prompt joined with the continuation (the response cut
			// before any text) is still the turn's prompt.
			for _, b := range m.Blocks[:i] {
				if tb, ok := b.(providers.TextBlock); ok && strings.TrimSpace(tb.Text) != "" {
					return false
				}
			}
			return true
		}
	}
	return false
}
