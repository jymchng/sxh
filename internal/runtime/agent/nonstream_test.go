package agent

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// brokenStream starts a message and fails (an error event of the
// response stream after message_start, as Anthropic sends an overload).
type brokenStream struct {
	err     error
	started bool
}

func (s *brokenStream) Next(context.Context) (providers.StreamEvent, error) {
	if !s.started {
		s.started = true
		return providers.StreamEvent{Kind: providers.EventMessageStart, Message: &providers.Message{Role: providers.RoleAssistant, ID: "msg_1"}}, nil
	}
	return providers.StreamEvent{Kind: providers.EventError, Err: s.err}, s.err
}
func (s *brokenStream) Close() error { return nil }

// streamBreaker answers streaming calls with a stream that fails with
// streamErr (while streamFails lasts, -1: always) and calls without
// streaming with the errors of nsErrs, then with ok's answer. It
// records each call as "s" or "ns".
type streamBreaker struct {
	mu          sync.Mutex
	calls       []string
	streamErr   func() *providers.Error
	streamFails int
	nsErrs      []error
	ok          *fake.Fake
}

func (b *streamBreaker) Name() string     { return "real" }
func (b *streamBreaker) Models() []string { return []string{"m"} }
func (b *streamBreaker) CreateResponse(ctx context.Context, req providers.Request) (providers.Stream, error) {
	b.mu.Lock()
	if req.NonStreaming {
		b.calls = append(b.calls, "ns")
		if len(b.nsErrs) > 0 {
			err := b.nsErrs[0]
			b.nsErrs = b.nsErrs[1:]
			b.mu.Unlock()
			return nil, err
		}
		b.mu.Unlock()
		return b.ok.CreateResponse(ctx, req)
	}
	b.calls = append(b.calls, "s")
	if b.streamFails != 0 {
		b.streamFails--
		b.mu.Unlock()
		return &brokenStream{err: b.streamErr()}, nil
	}
	b.mu.Unlock()
	return b.ok.CreateResponse(ctx, req)
}

func (b *streamBreaker) seen() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Join(b.calls, " ")
}

// Claude Code 2.1.353's non-streaming fallback (probes ms and ms2 of
// 2026-12-21): a stream that fails after it was accepted is sent again
// at once without streaming; an overloaded stream after its third
// overload in a row (on any model, before the Repeated 529 give-up);
// the request without streaming is retried once when its failure may
// pass, and its failure is the call's. With the fallback off
// (CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK: the adapter does not
// mark the failure) the stream is retried as a stream.
func TestStreamFailureFallsBackToNonStreaming(t *testing.T) {
	apiErr := func(mark bool) func() *providers.Error {
		return func() *providers.Error {
			return &providers.Error{Provider: "real", Kind: providers.ErrServer, Retryable: true, Stream: true, Anthropic: true,
				NonStreamingFallback: mark, Msg: "stream error: api_error"}
		}
	}
	overloaded := func() *providers.Error {
		return &providers.Error{Provider: "real", Kind: providers.ErrOverloaded, StatusCode: 529, Retryable: true, Stream: true,
			Anthropic: true, NonStreamingFallback: true, Msg: "stream error: overloaded_error",
			Body: `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`}
	}
	invalid := func() *providers.Error {
		return &providers.Error{Provider: "real", Kind: providers.ErrBadRequest, Stream: true, Anthropic: true,
			NonStreamingFallback: true, Msg: "stream error: invalid_request_error"}
	}
	server := &providers.Error{Provider: "real", Kind: providers.ErrServer, StatusCode: 500, Retryable: true, Msg: "500"}
	bad := &providers.Error{Provider: "real", Kind: providers.ErrBadRequest, StatusCode: 400, Msg: "400 ns bad"}
	for _, tc := range []struct {
		name, model string
		streamErr   func() *providers.Error
		streamFails int
		nsErrs      []error
		want        string
		fails       bool
	}{
		{"api-error", "claude-opus-5-5", apiErr(true), 1, nil, "s ns", false},
		{"invalid-request", "claude-opus-5-5", invalid, 1, nil, "s ns", false},
		{"overloaded-once", "claude-opus-5-5", overloaded, 1, nil, "s s", false},
		{"overloaded-opus", "claude-opus-5-5", overloaded, -1, nil, "s s s ns", false},
		{"overloaded-sonnet", "claude-sonnet-5-5", overloaded, -1, nil, "s s s ns", false},
		{"non-streaming-retried", "claude-opus-5-5", apiErr(true), -1, []error{server}, "s ns ns", false},
		{"non-streaming-fails", "claude-opus-5-5", apiErr(true), -1, []error{server, server}, "s ns ns", true},
		{"non-streaming-refused", "claude-opus-5-5", apiErr(true), -1, []error{bad}, "s ns", true},
		{"fallback-off", "claude-opus-5-5", apiErr(false), 1, nil, "s s", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newP0Env(t)
			p := &streamBreaker{streamErr: tc.streamErr, streamFails: tc.streamFails, nsErrs: tc.nsErrs,
				ok: fake.New("ok", fake.TextStep{Chunks: []string{"done"}})}
			cfg := DefaultConfig()
			cfg.Retry = fastPolicy(5)
			loop := env.loop(p, cfg)
			env.store.addUser(t, "trn_a", "go")
			req := env.turn("trn_a")
			req.Model = tc.model
			final, err := loop.Run(context.Background(), req)
			if got := p.seen(); got != tc.want {
				t.Errorf("calls = %q, want %q", got, tc.want)
			}
			if tc.fails != (err != nil) || !tc.fails && final != "done" {
				t.Errorf("run = %q, %v", final, err)
			}
		})
	}
}

// A step down is no fallback for overloads: a family alias's session on
// claude-opus-5-5 gives up after three 529s, as one with a model id
// does (Claude Code 2.1.353, probe ms2/http529: three requests, then
// "Repeated 529 Overloaded errors"), and never asks the previous model.
func TestStepDownGivesUpOnRepeated529(t *testing.T) {
	over := func() error {
		return &providers.Error{Provider: "real", Kind: providers.ErrOverloaded, StatusCode: 529, Retryable: true, Msg: "529 Overloaded",
			Body: `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`}
	}
	env := newP0Env(t)
	primary := &failing{errs: []error{over(), over(), over(), over(), over()}, ok: fake.New("ok", fake.TextStep{Chunks: []string{"done"}})}
	older := &failing{ok: fake.New("older", fake.TextStep{Chunks: []string{"older"}})}
	p := &providers.WithFallback{Primary: primary, Fallback: older, State: &providers.FallbackState{}, StepDown: true,
		Rewrite: func(r *providers.Request) { r.Model = "claude-opus-5" }}
	cfg := DefaultConfig()
	cfg.Retry = fastPolicy(5)
	loop := env.loop(p, cfg)
	env.store.addUser(t, "trn_a", "go")
	req := env.turn("trn_a")
	req.Model = "claude-opus-5-5"
	_, err := loop.Run(context.Background(), req)
	var rep *providers.Repeated529Error
	if !errors.As(err, &rep) || primary.calls.Load() != 3 || older.calls.Load() != 0 {
		t.Fatalf("run = %v after %d calls (%d to the previous model)", err, primary.calls.Load(), older.calls.Load())
	}
}

// With a fallback model (--fallback-model), the call moves to it, as a
// stream, when the third overloaded stream switches it, and when the
// request without streaming fails with an overloaded or server error
// (Claude Code 2.1.353, probes ms3/fb-ovl: three streams then the
// fallback's stream; ms3/fb-api: a stream, one request without
// streaming, then the fallback's stream).
func TestNonStreamingFallbackWithFallbackModel(t *testing.T) {
	overloaded := func() *providers.Error {
		return &providers.Error{Provider: "real", Kind: providers.ErrOverloaded, StatusCode: 529, Retryable: true, Stream: true,
			Anthropic: true, NonStreamingFallback: true, Msg: "stream error: overloaded_error"}
	}
	apiErr := func() *providers.Error {
		return &providers.Error{Provider: "real", Kind: providers.ErrServer, Retryable: true, Stream: true, Anthropic: true,
			NonStreamingFallback: true, Msg: "stream error: api_error"}
	}
	server := &providers.Error{Provider: "real", Kind: providers.ErrServer, StatusCode: 500, Retryable: true, Msg: "500"}
	for _, tc := range []struct {
		name                  string
		streamErr             func() *providers.Error
		nsErrs                []error
		wantPrimary, wantBack string
	}{
		{"overloaded", overloaded, nil, "s s s", "s"},
		{"server-error-without-streaming", apiErr, []error{server, server}, "s ns", "s"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newP0Env(t)
			primary := &streamBreaker{streamErr: tc.streamErr, streamFails: -1, nsErrs: tc.nsErrs, ok: fake.New("ok", fake.TextStep{Chunks: []string{"primary"}})}
			back := &streamBreaker{ok: fake.New("ok", fake.TextStep{Chunks: []string{"fallback"}})}
			switched := 0
			p := &providers.WithFallback{Primary: primary, Fallback: back, State: &providers.FallbackState{},
				Rewrite: func(r *providers.Request) { r.Model = "claude-sonnet-5-5" }, OnSwitch: func(error) { switched++ }}
			cfg := DefaultConfig()
			cfg.Retry = fastPolicy(5)
			loop := env.loop(p, cfg)
			env.store.addUser(t, "trn_a", "go")
			req := env.turn("trn_a")
			req.Model = "claude-opus-5-5"
			final, err := loop.Run(context.Background(), req)
			if err != nil || final != "fallback" || switched != 1 {
				t.Fatalf("run = %q, %v (switched %d)", final, err, switched)
			}
			if primary.seen() != tc.wantPrimary || back.seen() != tc.wantBack {
				t.Errorf("primary %q, fallback %q; want %q, %q", primary.seen(), back.seen(), tc.wantPrimary, tc.wantBack)
			}
		})
	}
}

// A hook that moves the call to another model (the usage module's step
// down remembered for the session) sends that model's own default
// max_tokens: claude-opus-5's 64000, not claude-opus-5-5's 128000
// (Claude Code 2.1.353, harness runs step5/first-400 and first-403).
func TestMovedCallTakesTheModelsMaxTokens(t *testing.T) {
	env := newP0Env(t)
	f := fake.New("fake-1", fake.TextStep{Chunks: []string{"done"}})
	loop := env.loop(f, Config{Hooks: &Hooks{
		BeforeModelCall: []func(context.Context, *CallState) error{func(_ context.Context, cs *CallState) error {
			cs.Request.Model = "claude-opus-5"
			return nil
		}},
	}})
	env.store.addUser(t, "trn_a", "go")
	req := env.turn("trn_a")
	req.Model = "claude-opus-5-5"
	if _, err := loop.Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	reqs := f.Requests()
	if len(reqs) != 1 || reqs[0].Model != "claude-opus-5" || reqs[0].MaxTokens != 64000 {
		t.Fatalf("requests = %d, model %q, max_tokens %d", len(reqs), reqs[0].Model, reqs[0].MaxTokens)
	}
}
