// Package fake provides the deterministic fake provider used by tests and
// offline development. Behaviour is fully scripted: steps are consumed in
// order, one per CreateResponse call, producing text deltas, tool calls,
// usage numbers and injected errors. No randomness, no network, no keys.
package fake

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/sxh-io/sxh/internal/providers"
)

// Step is one scripted provider response.
type Step interface{ step() }

// TextStep streams Chunks as deltas and completes with a plain text
// message.
type TextStep struct {
	Chunks []string
	Usage  providers.Usage
}

func (TextStep) step() {}

// ToolCallStep streams a thinking delta, then completes with a message
// carrying the tool call and trailing text.
type ToolCallStep struct {
	CallID    string
	Tool      string
	Args      json.RawMessage
	Thinking  string
	FinalText string
	Usage     providers.Usage
}

func (ToolCallStep) step() {}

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
// tests can assert on context assembly.
type Fake struct {
	mu       sync.Mutex
	model    string
	steps    []Step
	cursor   int
	requests []providers.Request
}

// New creates a fake provider serving the given script.
func New(model string, steps ...Step) *Fake {
	if model == "" {
		model = "sxh-fake-1"
	}
	return &Fake{model: model, steps: steps}
}

// Name implements Provider.
func (f *Fake) Name() string { return "fake" }

// Models implements Provider.
func (f *Fake) Models() []string { return []string{f.model} }

// Requests returns a copy of the received requests (test assertion hook).
func (f *Fake) Requests() []providers.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]providers.Request, len(f.requests))
	copy(out, f.requests)
	return out
}

// SetSteps replaces the script (used by integration tests and the sxh
// fake-provider console). Safe for concurrent use with CreateResponse.
func (f *Fake) SetSteps(steps ...Step) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.steps = steps
	f.cursor = 0
}

// Remaining reports how many script steps are left.
func (f *Fake) Remaining() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.steps) - f.cursor
}

// CreateResponse implements Provider: deterministic, offline, ordered.
func (f *Fake) CreateResponse(_ context.Context, req providers.Request) (providers.Stream, error) {
	f.mu.Lock()
	f.requests = append(f.requests, req)
	if f.cursor >= len(f.steps) {
		f.mu.Unlock()
		return nil, fmt.Errorf("fake: script exhausted (no step for request %d)", len(f.requests))
	}
	step := f.steps[f.cursor]
	f.cursor++
	f.mu.Unlock()

	switch st := step.(type) {
	case TextStep:
		return newStepStream(func(sink func(providers.StreamEvent) error) error {
			for _, c := range st.Chunks {
				if err := sink(providers.StreamEvent{Kind: providers.EventDelta, Delta: c}); err != nil {
					return err
				}
			}
			u := st.Usage
			sink(providers.StreamEvent{Kind: providers.EventMessageComplete, Message: &providers.Message{
				Role:   providers.RoleAssistant,
				Blocks: []providers.ContentBlock{providers.TextBlock{Text: joinChunks(st.Chunks)}},
			}, Usage: &u})
			return nil
		}), nil
	case ToolCallStep:
		return newStepStream(func(sink func(providers.StreamEvent) error) error {
			if st.Thinking != "" {
				if err := sink(providers.StreamEvent{Kind: providers.EventDelta, Delta: st.Thinking}); err != nil {
					return err
				}
			}
			blocks := []providers.ContentBlock{
				providers.ToolUseBlock{CallID: st.CallID, Name: st.Tool, Input: st.Args},
			}
			if st.FinalText != "" {
				blocks = append(blocks, providers.TextBlock{Text: st.FinalText})
			}
			u := st.Usage
			sink(providers.StreamEvent{Kind: providers.EventMessageComplete, Message: &providers.Message{
				Role:   providers.RoleAssistant,
				Blocks: blocks,
			}, Usage: &u})
			return nil
		}), nil
	case ErrorStep:
		return newStepStream(func(sink func(providers.StreamEvent) error) error {
			return sink(providers.StreamEvent{Kind: providers.EventError, Err: st.Err})
		}), nil
	case StreamInterruptStep:
		return newStepStream(func(sink func(providers.StreamEvent) error) error {
			for _, c := range st.Deltas {
				if err := sink(providers.StreamEvent{Kind: providers.EventDelta, Delta: c}); err != nil {
					return err
				}
			}
			return sink(providers.StreamEvent{Kind: providers.EventError, Err: st.Err})
		}), nil
	default:
		return nil, fmt.Errorf("fake: unknown step %T", step)
	}
}

func joinChunks(chunks []string) string {
	out := ""
	for i, c := range chunks {
		if i > 0 {
			out += ""
		}
		out += c
	}
	return out
}

// stepStream runs its producer lazily through Next, honouring ctx.
type stepStream struct {
	mu      sync.Mutex
	produce func(sink func(providers.StreamEvent) error) error
	queue   []providers.StreamEvent
	done    bool
	err     error
	closed  bool
}

func newStepStream(produce func(sink func(providers.StreamEvent) error) error) *stepStream {
	return &stepStream{produce: produce}
}

func (s *stepStream) Next(ctx context.Context) (providers.StreamEvent, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return providers.StreamEvent{}, providers.ErrStreamClosed
	}
	if !s.done && len(s.queue) == 0 {
		err := s.produce(func(ev providers.StreamEvent) error {
			s.queue = append(s.queue, ev)
			return nil
		})
		s.done = true
		if err != nil {
			s.err = err
		}
	}
	if len(s.queue) > 0 {
		ev := s.queue[0]
		s.queue = s.queue[1:]
		if ev.Kind == providers.EventError && ev.Err != nil {
			err := ev.Err
			s.err = err
			s.mu.Unlock()
			return ev, err
		}
		s.mu.Unlock()
		return ev, nil
	}
	if s.err != nil {
		err := s.err
		s.mu.Unlock()
		return providers.StreamEvent{}, err
	}
	s.mu.Unlock()
	return providers.StreamEvent{}, providers.ErrStreamClosed
}

func (s *stepStream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	return nil
}
