package state

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// tool.preview keeps what the call would do and invalidates the call.
func TestToolPreviewStored(t *testing.T) {
	s := toolSession(t)
	rev := s.Item("i3").Rev
	ch := s.ApplyEphemeral(ephemeral(15, "tool.preview", obj{"call_id": "c3", "tool": "edit", "preview": obj{"edit": obj{"path": "a"}}}))
	ts := s.Tool("c3")
	if ts == nil || !strings.Contains(string(ts.Preview), `"path"`) {
		t.Fatalf("preview = %+v", ts)
	}
	if !slices.Equal(ch.Items, []string{"i3"}) || s.Item("i3").Rev == rev {
		t.Errorf("call not invalidated: %+v", ch)
	}
	// Before the call item exists the preview is kept for it.
	if ch := s.ApplyEphemeral(ephemeral(16, "tool.preview", obj{"call_id": "later", "preview": obj{"edit": obj{}}})); ch.Any() {
		t.Errorf("preview of an unknown call = %+v", ch)
	}
	if s.Tool("later") == nil || len(s.Tool("later").Preview) == 0 {
		t.Error("early preview lost")
	}
	if ch := s.ApplyEphemeral(ephemeral(17, "tool.preview", obj{"call_id": "c1"})); ch.Any() {
		t.Errorf("empty preview = %+v", ch)
	}
}

// A shell call's tool.output events carry its timeout, cwd and
// description, the empty first one included.
func TestToolOutputShellMetadata(t *testing.T) {
	s := toolSession(t)
	ch := s.ApplyEphemeral(ephemeral(15, "tool.output", obj{"call_id": "c1", "stream": "stdout", "chunk": "", "started": true,
		"timeout_ms": 120000, "cwd": "/w", "description": "List files"}))
	ts := s.Tool("c1")
	if ts.TimeoutMs != 120000 || ts.Cwd != "/w" || ts.Description != "List files" || ts.Tail != "" {
		t.Fatalf("metadata = %+v", ts)
	}
	if !slices.Equal(ch.Items, []string{"i1"}) {
		t.Errorf("metadata change = %+v", ch)
	}
	s.ApplyEphemeral(ephemeral(16, "tool.output", obj{"call_id": "c1", "stream": "stdout", "chunk": "a\n", "timeout_ms": 120000, "cwd": "/w"}))
	if ts.Tail != "a\n" || ts.Description != "List files" {
		t.Errorf("after a chunk = %+v", ts)
	}
}

// usage.estimated sets the in-flight estimate; usage.recorded replaces it;
// provider.retrying voids it and records the retry until output arrives.
func TestUsageEstimateAndRetry(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(durable(11, "turn.started", obj{"turn_id": "t1"}))
	if ch := s.ApplyEphemeral(ephemeral(12, "usage.estimated", obj{"turn_id": "t1", "output_tokens": 40, "approximate": true})); !ch.Stream {
		t.Fatalf("estimate change = %+v", ch)
	}
	if st := s.Stream("t1"); st == nil || st.EstTokens != 40 {
		t.Fatalf("stream = %+v", st)
	}
	s.ApplyEphemeral(ephemeral(13, "provider.retrying", obj{"turn_id": "t1", "attempt": 2, "max_attempts": 3, "delay_ms": 300, "kind": "rate_limit", "error": "429"}))
	st := s.Stream("t1")
	if st.EstTokens != 0 || st.Retry == nil || st.Retry.Attempt != 2 || st.Retry.Max != 3 || st.Retry.Delay != 300*time.Millisecond || st.Retry.Kind != "rate_limit" || st.Retry.Error != "429" {
		t.Fatalf("retry = %+v / %+v", st, st.Retry)
	}
	s.ApplyEphemeral(ephemeral(14, "message.delta", obj{"turn_id": "t1", "delta": "hi"}))
	if s.Stream("t1").Retry != nil {
		t.Error("output of the next attempt must clear the retry")
	}
	s.ApplyEphemeral(ephemeral(15, "usage.estimated", obj{"turn_id": "t1", "output_tokens": 55}))
	s.Apply(durable(12, "usage.recorded", obj{"turn_id": "t1", "output_tokens": 60, "input_tokens": 100}))
	if st := s.Stream("t1"); st.EstTokens != 0 {
		t.Errorf("usage.recorded must replace the estimate: %+v", st)
	}
	if tr := s.Turn("t1"); !tr.Usage.Known || tr.Usage.Output != 60 {
		t.Errorf("turn usage = %+v", tr.Usage)
	}
	// Late events of a finished turn are ignored.
	s.Apply(durable(13, "turn.completed", obj{"turn_id": "t1"}))
	if ch := s.ApplyEphemeral(ephemeral(18, "usage.estimated", obj{"turn_id": "t1", "output_tokens": 70})); ch.Any() {
		t.Errorf("late estimate = %+v", ch)
	}
	if ch := s.ApplyEphemeral(ephemeral(19, "provider.retrying", obj{"turn_id": "t1", "attempt": 2})); ch.Any() {
		t.Errorf("late retry = %+v", ch)
	}
}
