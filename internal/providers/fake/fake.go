package fake

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/providers"
)

// Step is one scripted provider response in the FIFO queue. TextStep,
// ToolCallStep, MultiToolCallStep, ErrorStep, StreamInterruptStep and
// ScriptStep implement it.
type Step interface{ step() }

// TextStep streams Chunks as deltas and completes with a plain text
// message (stop reason end_turn).
type TextStep struct {
	Chunks []string
	Usage  providers.Usage // zero value: no usage reported
	// StopReason replaces end_turn (e.g. providers.StopMaxTokens for a
	// response cut at the output limit).
	StopReason string
}

func (TextStep) step() {}

// ToolCallStep streams Thinking as a reasoning delta, then completes with
// a message carrying the tool call and trailing text (stop reason
// tool_use).
type ToolCallStep struct {
	CallID    string
	Tool      string
	Args      json.RawMessage
	Thinking  string
	FinalText string
	Usage     providers.Usage // zero value: no usage reported
}

func (ToolCallStep) step() {}

// MultiToolCallStep completes with several (parallel) tool calls. The
// optional Reasoning and Text stream as deltas first; Text also becomes
// the message's text block.
type MultiToolCallStep struct {
	Calls     []ToolCall
	Reasoning string
	Text      string
	Usage     providers.Usage // zero value: no usage reported
	// StopReason replaces end_turn / tool_use (e.g.
	// providers.StopMaxTokens: the last call was cut).
	StopReason string
}

func (MultiToolCallStep) step() {}

// ErrorStep fails the stream with the given error.
type ErrorStep struct{ Err error }

func (ErrorStep) step() {}

// StreamInterruptStep emits some deltas then fails mid-stream.
type StreamInterruptStep struct {
	Deltas []string
	Err    error
}

func (StreamInterruptStep) step() {}

// Fake is the scripted provider. It records every request it receives so
// tests can assert on context assembly. Safe for concurrent use.
type Fake struct {
	name      string
	model     string
	gates     *gateSet
	cancelled atomic.Int64

	mu          sync.Mutex
	steps       []Step
	cursor      int
	requests    []providers.Request
	byRule      map[string][]providers.Request
	script      *compiledScript
	scriptErr   error
	scriptPath  string
	scriptMod   time.Time
	scriptSize  int64
	onExhausted string
	attempts    map[string]int
	counter     func(model, text string, tools []providers.ToolDef) (int, error)
}

// SetCounter makes the fake count tokens (providers.RequestTokenCounter)
// with fn; without one a count fails with providers.ErrNoTokenCount.
func (f *Fake) SetCounter(fn func(model, text string, tools []providers.ToolDef) (int, error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.counter = fn
}

// CountRequestTokens implements providers.RequestTokenCounter with the
// counter SetCounter gave.
func (f *Fake) CountRequestTokens(_ context.Context, model, text string, tools []providers.ToolDef) (int, error) {
	f.mu.Lock()
	fn := f.counter
	f.mu.Unlock()
	if fn == nil {
		return 0, providers.ErrNoTokenCount
	}
	return fn(model, text, tools)
}

// New creates a fake provider named "fake" serving the given FIFO steps.
func New(model string, steps ...Step) *Fake {
	return NewNamed("fake", model, steps...)
}

// NewNamed creates a fake provider registered under name (the registry
// keys providers by Name()).
func NewNamed(name, model string, steps ...Step) *Fake {
	if name == "" {
		name = "fake"
	}
	if model == "" {
		model = "sxh-fake-1"
	}
	return &Fake{
		name:     name,
		model:    model,
		steps:    steps,
		gates:    newGateSet(),
		byRule:   map[string][]providers.Request{},
		attempts: map[string]int{},
	}
}

// Name implements Provider.
func (f *Fake) Name() string { return f.name }

// RetryPolicy implements providers.RetryPolicyProvider: scripted
// failures are retried twice after 300 ms, not on Claude Code's real
// schedule (10 retries, up to 32 s apart), so tests stay fast.
func (f *Fake) RetryPolicy() providers.RetryPolicy {
	return providers.FixedRetryPolicy(2, 300*time.Millisecond)
}

// Models implements Provider: the script's advertised models when set,
// else the configured model.
func (f *Fake) Models() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.script != nil && len(f.script.models) > 0 {
		return append([]string(nil), f.script.models...)
	}
	return []string{f.model}
}

// Requests returns a copy of the received requests (test assertion hook).
func (f *Fake) Requests() []providers.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]providers.Request, len(f.requests))
	copy(out, f.requests)
	return out
}

// RequestsFor returns the requests served by the named rule ("fallback"
// for the fallback rule, "rule[i]" for unnamed rules).
func (f *Fake) RequestsFor(ruleName string) []providers.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]providers.Request(nil), f.byRule[ruleName]...)
}

// Cancelled reports how many streams observed context cancellation.
func (f *Fake) Cancelled() int { return int(f.cancelled.Load()) }

// SetSteps replaces the FIFO queue (used by integration tests and the
// sxh fake-provider console). Safe for concurrent use with CreateResponse.
func (f *Fake) SetSteps(steps ...Step) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.steps = steps
	f.cursor = 0
}

// Remaining reports how many FIFO queue steps are left.
func (f *Fake) Remaining() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.steps) - f.cursor
}

// SetOnExhausted selects the behaviour when neither the queue nor a rule
// serves a request: "error" (default) or "echo". A script's on_exhausted
// takes precedence.
func (f *Fake) SetOnExhausted(mode string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.onExhausted = mode
}

// SetScript installs a declarative script (nil clears it). When the
// script has top-level Steps they replace the FIFO queue. An invalid
// script makes every non-queue request fail with the validation error.
func (f *Fake) SetScript(s *Script) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.setScriptLocked(s)
}

func (f *Fake) setScriptLocked(s *Script) {
	if s == nil {
		f.script, f.scriptErr = nil, nil
		return
	}
	cs, err := compileScript(s)
	if err != nil {
		f.script, f.scriptErr = nil, err
		return
	}
	f.script, f.scriptErr = cs, nil
	if len(s.Steps) > 0 {
		f.steps = make([]Step, 0, len(s.Steps))
		for _, st := range s.Steps {
			f.steps = append(f.steps, st)
		}
		f.cursor = 0
	}
}

// SetScriptPath loads a JSON script file now and re-reads it whenever its
// modification time or size changes (checked on every CreateResponse).
// A file that fails to parse on reload keeps the previous script in
// place (write scripts atomically, e.g. via rename) and is retried.
func (f *Fake) SetScriptPath(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("fake: script %s: %w", path, err)
	}
	s, err := LoadScript(path)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scriptPath, f.scriptMod, f.scriptSize = path, info.ModTime(), info.Size()
	f.setScriptLocked(s)
	return nil
}

func (f *Fake) reloadLocked() {
	if f.scriptPath == "" {
		return
	}
	info, err := os.Stat(f.scriptPath)
	if err != nil || (info.ModTime().Equal(f.scriptMod) && info.Size() == f.scriptSize) {
		return
	}
	s, err := LoadScript(f.scriptPath)
	if err != nil {
		return // keep the previous script; retried on the next call
	}
	f.scriptMod, f.scriptSize = info.ModTime(), info.Size()
	f.setScriptLocked(s)
}

// CreateResponse implements Provider: deterministic, offline.
func (f *Fake) CreateResponse(_ context.Context, req providers.Request) (providers.Stream, error) {
	acts, err := f.plan(req)
	if err != nil {
		return nil, err
	}
	return &stream{f: f, acts: acts, done: make(chan struct{})}, nil
}

// plan selects the step for req and renders it into stream actions.
func (f *Fake) plan(req providers.Request) ([]action, error) {
	f.mu.Lock()
	f.reloadLocked()
	f.requests = append(f.requests, req)
	n := len(f.requests)
	sel := analyze(req, f.model)

	if f.cursor < len(f.steps) {
		step := f.steps[f.cursor]
		f.cursor++
		f.mu.Unlock()
		return f.legacyActions(step, sel, req)
	}
	if f.scriptErr != nil {
		err := f.scriptErr
		f.mu.Unlock()
		return nil, fmt.Errorf("fake: invalid script: %w", err)
	}
	onEx := f.onExhausted
	if cs := f.script; cs != nil {
		if cs.onExhausted != "" {
			onEx = cs.onExhausted
		}
		rule := cs.match(req, sel)
		if rule != nil {
			f.byRule[rule.name] = append(f.byRule[rule.name], req)
			st, err := rule.stepFor(sel)
			if err != nil {
				f.mu.Unlock()
				return nil, err
			}
			key := fmt.Sprintf("%s\x00%d\x00%s\x00%d", rule.name, sel.index, sel.input, len(req.Messages))
			f.attempts[key]++
			attempt := f.attempts[key]
			f.mu.Unlock()
			return f.scriptActions(st, sel, attempt, req), nil
		}
	}
	f.mu.Unlock()
	if onEx == "echo" {
		return echoActions(sel), nil
	}
	return nil, fmt.Errorf("fake: script exhausted (no step for request %d)", n)
}

func (cs *compiledScript) match(req providers.Request, sel selection) *compiledRule {
	for _, r := range cs.rules {
		if r.matches(req, sel) {
			return r
		}
	}
	if cs.fallback != nil && cs.fallback.matches(req, sel) {
		return cs.fallback
	}
	return nil
}

func usagePtr(u providers.Usage) *providers.Usage {
	if u.IsZero() {
		return nil
	}
	return &u
}

// legacyActions renders a FIFO queue step.
func (f *Fake) legacyActions(step Step, sel selection, req providers.Request) ([]action, error) {
	emit := func(ev providers.StreamEvent) action { return action{kind: actEmit, ev: ev} }
	complete := func(msg *providers.Message, u providers.Usage) action {
		return emit(providers.StreamEvent{Kind: providers.EventMessageComplete, Message: msg, Usage: usagePtr(u)})
	}
	switch st := step.(type) {
	case TextStep:
		var acts []action
		for _, c := range st.Chunks {
			acts = append(acts, emit(providers.StreamEvent{Kind: providers.EventDelta, Delta: c}))
		}
		stop := providers.StopEndTurn
		if st.StopReason != "" {
			stop = st.StopReason
		}
		var blocks []providers.ContentBlock
		if text := strings.Join(st.Chunks, ""); text != "" || st.StopReason == "" {
			blocks = []providers.ContentBlock{providers.TextBlock{Text: text}}
		}
		return append(acts, complete(&providers.Message{
			Role: providers.RoleAssistant, Blocks: blocks, StopReason: stop,
		}, st.Usage)), nil
	case ToolCallStep:
		var acts []action
		if st.Thinking != "" {
			acts = append(acts, emit(providers.StreamEvent{Kind: providers.EventReasoningDelta, Delta: st.Thinking}))
		}
		blocks := []providers.ContentBlock{providers.ToolUseBlock{CallID: st.CallID, Name: st.Tool, Input: st.Args}}
		if st.FinalText != "" {
			blocks = append(blocks, providers.TextBlock{Text: st.FinalText})
		}
		return append(acts, complete(&providers.Message{
			Role: providers.RoleAssistant, Blocks: blocks, StopReason: providers.StopToolUse,
		}, st.Usage)), nil
	case MultiToolCallStep:
		var acts []action
		if st.Reasoning != "" {
			acts = append(acts, emit(providers.StreamEvent{Kind: providers.EventReasoningDelta, Delta: st.Reasoning}))
		}
		msg := &providers.Message{Role: providers.RoleAssistant, StopReason: providers.StopEndTurn}
		if st.Text != "" {
			acts = append(acts, emit(providers.StreamEvent{Kind: providers.EventDelta, Delta: st.Text}))
			msg.Blocks = append(msg.Blocks, providers.TextBlock{Text: st.Text})
		}
		if len(st.Calls) > 0 {
			msg.Blocks = append(msg.Blocks, toolUses(st.Calls, sel.index)...)
			msg.StopReason = providers.StopToolUse
		}
		if st.StopReason != "" {
			msg.StopReason = st.StopReason
		}
		return append(acts, complete(msg, st.Usage)), nil
	case ErrorStep:
		err := st.Err
		if err == nil {
			err = errors.New("fake: error step")
		}
		return []action{{kind: actFail, err: err}}, nil
	case StreamInterruptStep:
		var acts []action
		for _, c := range st.Deltas {
			acts = append(acts, emit(providers.StreamEvent{Kind: providers.EventDelta, Delta: c}))
		}
		err := st.Err
		if err == nil {
			err = errors.New("fake: stream interrupted")
		}
		return append(acts, action{kind: actFail, err: err}), nil
	case ScriptStep:
		if err := validateStep(st); err != nil {
			return nil, fmt.Errorf("fake: queued script step: %w", err)
		}
		return f.scriptActions(st, sel, 1, req), nil
	default:
		return nil, fmt.Errorf("fake: unknown step %T", step)
	}
}

// ---- lazy stream ----

type actKind int

const (
	actEmit actKind = iota
	actDelay
	actHold
	actFail
)

type action struct {
	kind actKind
	ev   providers.StreamEvent
	d    time.Duration
	gate string
	err  error
}

var errStreamClosedDuringHold = providers.ErrStreamClosed

// stream executes its actions lazily in Next. It is single-consumer;
// Close may be called concurrently and unblocks a pending delay or hold.
type stream struct {
	f         *Fake
	acts      []action
	pos       int
	err       error
	done      chan struct{}
	closeOnce sync.Once
	closed    atomic.Bool
	sawCancel bool
}

func (s *stream) noteCancel() {
	if !s.sawCancel {
		s.sawCancel = true
		s.f.cancelled.Add(1)
	}
}

func (s *stream) Next(ctx context.Context) (providers.StreamEvent, error) {
	for {
		if s.closed.Load() {
			return providers.StreamEvent{}, providers.ErrStreamClosed
		}
		if s.err != nil {
			return providers.StreamEvent{}, s.err
		}
		if s.pos >= len(s.acts) {
			return providers.StreamEvent{}, providers.ErrStreamClosed
		}
		if err := ctx.Err(); err != nil {
			s.noteCancel()
			return providers.StreamEvent{}, err
		}
		a := s.acts[s.pos]
		switch a.kind {
		case actEmit:
			s.pos++
			return a.ev, nil
		case actFail:
			s.pos++
			s.err = a.err
			return providers.StreamEvent{Kind: providers.EventError, Err: a.err}, a.err
		case actDelay:
			t := time.NewTimer(a.d)
			select {
			case <-t.C:
			case <-ctx.Done():
				t.Stop()
				s.noteCancel()
				return providers.StreamEvent{}, ctx.Err()
			case <-s.done:
				t.Stop()
				return providers.StreamEvent{}, providers.ErrStreamClosed
			}
			s.pos++
		case actHold:
			if err := s.f.gates.hold(ctx, s.done, a.gate); err != nil {
				if ctx.Err() != nil {
					s.noteCancel()
				}
				return providers.StreamEvent{}, err
			}
			s.pos++
		}
	}
}

func (s *stream) Close() error {
	s.closeOnce.Do(func() {
		s.closed.Store(true)
		close(s.done)
	})
	return nil
}
