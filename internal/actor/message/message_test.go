package message

import (
	"errors"
	"testing"
	"time"
)

type testMsg struct{ Body string }

func (testMsg) Type() string { return "test" }

func TestRequestRespondOnce(t *testing.T) {
	req := NewRequest(testMsg{Body: "hi"})
	if req.ID == "" {
		t.Fatal("request must have an id")
	}
	if req.Payload.Type() != "test" {
		t.Fatalf("payload type = %q", req.Payload.Type())
	}
	select {
	case <-req.Wait():
		t.Fatal("no response expected yet")
	default:
	}
	if !req.Respond(OK(42)) {
		t.Fatal("first respond must succeed")
	}
	if req.Respond(OK(43)) {
		t.Fatal("second respond must be rejected (late/duplicate)")
	}
	resp := <-req.Wait()
	if resp.Value != 42 {
		t.Fatalf("value = %v, want 42", resp.Value)
	}
}

func TestRequestNilSafety(t *testing.T) {
	var req *Request
	if req.Respond(OK(1)) {
		t.Fatal("nil request respond must be false")
	}
}

func TestEnvelopeWrap(t *testing.T) {
	env := Wrap(testMsg{}, "corr-1", "cause-1")
	if env.CorrelationID != "corr-1" || env.CausationID != "cause-1" {
		t.Fatalf("envelope metadata wrong: %+v", env)
	}
	if env.ID == env.CorrelationID {
		t.Fatal("envelope id must be distinct from correlation id")
	}
	if time.Since(env.Timestamp) > time.Minute {
		t.Fatal("timestamp must be fresh")
	}
}

func TestResponseHelpers(t *testing.T) {
	sentinel := errors.New("boom")
	if Error(sentinel).Err != sentinel {
		t.Fatal("Error helper must carry err")
	}
	if OK("v").Value != "v" {
		t.Fatal("OK helper must carry value")
	}
}

func TestNewIDUnique(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 1000; i++ {
		id := NewID()
		if seen[id] {
			t.Fatalf("duplicate id %s", id)
		}
		seen[id] = true
	}
}
