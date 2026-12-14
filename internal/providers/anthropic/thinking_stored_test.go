package anthropic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// Knowledge 01:113: a response's signed thinking comes back on its
// message (providers.Message.Thinking), which the session history
// stores; an adapter that never saw the response (a daemon restart)
// replays the blocks the message carries, to the model that wrote them
// only, and not after the endpoint refused them.
func TestAnthropicReplaysThinkingTheMessageCarries(t *testing.T) {
	srv, bodies := twoCallServer(t)
	a := New(Options{BaseURL: srv.URL, Model: "claude-new", Client: srv.Client()})
	req := effortReq("high", providers.ThinkingAdaptive)
	_, _, msg := consume(t, a, req)
	if msg.Thinking == nil || msg.Thinking.Model != "claude-new" || len(msg.Thinking.Blocks) != 1 ||
		!strings.Contains(string(msg.Thinking.Blocks[0]), `"signature":"SIG=="`) {
		t.Fatalf("message thinking = %+v", msg.Thinking)
	}
	// Through JSON, as the history stores it.
	raw, err := json.Marshal(msg.Thinking)
	if err != nil {
		t.Fatal(err)
	}
	var stored providers.ThinkingReplay
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	withThinking := func(th *providers.ThinkingReplay) []providers.Message {
		msgs := followUp(msg)
		msgs[1].Thinking = th
		return msgs
	}
	assistant := func(i int) []any {
		return (*bodies)[i]["messages"].([]any)[1].(map[string]any)["content"].([]any)
	}

	fresh := New(Options{BaseURL: srv.URL, Model: "claude-new", Client: srv.Client()})
	req.Messages = withThinking(&stored)
	consume(t, fresh, req)
	if c := assistant(1); len(c) != 2 || c[0].(map[string]any)["signature"] != "SIG==" || c[1].(map[string]any)["type"] != "tool_use" {
		t.Fatalf("a fresh adapter did not replay the stored thinking: %v", c)
	}
	// Another model's blocks stay out.
	other := stored
	other.Model = "claude-other"
	req.Messages = withThinking(&other)
	consume(t, New(Options{BaseURL: srv.URL, Model: "claude-new", Client: srv.Client()}), req)
	if c := assistant(2); len(c) != 1 {
		t.Fatalf("another model's thinking was replayed: %v", c)
	}
}

// Stored thinking the endpoint refuses is stripped and the request
// retried once; that adapter does not send it again, though the
// history still carries it.
func TestAnthropicStoredThinkingRefusedIsNotResent(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		bodies = append(bodies, b)
		if len(bodies) == 1 {
			w.WriteHeader(400)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"messages.1.content.0: Invalid `+"`signature`"+` in `+"`thinking`"+` block"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, stopFixture("end_turn"))
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, Model: "claude-new", Client: srv.Client()})
	req := effortReq("high", providers.ThinkingAdaptive)
	first := &providers.Message{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{
		providers.ToolUseBlock{CallID: "toolu_1", Name: "Read", Input: json.RawMessage(`{}`)}}}
	req.Messages = followUp(first)
	req.Messages[1].Thinking = &providers.ThinkingReplay{Model: "claude-new",
		Blocks: []json.RawMessage{json.RawMessage(`{"type":"thinking","thinking":"x","signature":"OLD"}`)}}
	consume(t, a, req)
	consume(t, a, req)
	content := func(i int) []any {
		return bodies[i]["messages"].([]any)[1].(map[string]any)["content"].([]any)
	}
	if len(bodies) != 3 || len(content(0)) != 2 || len(content(1)) != 1 || len(content(2)) != 1 {
		t.Fatalf("%d requests; refused %v, retry %v, next %v", len(bodies), content(0), content(1), content(2))
	}
}

// probeServer answers with the statuses given in turn (then 200) and
// records the request bodies.
func probeServer(t *testing.T, statuses ...int) (*httptest.Server, *[]map[string]any) {
	t.Helper()
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		bodies = append(bodies, b)
		if n := len(bodies); n <= len(statuses) && statuses[n-1] != 200 {
			w.WriteHeader(statuses[n-1])
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"Invalid request."}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, stopFixture("end_turn"))
	}))
	t.Cleanup(srv.Close)
	return srv, &bodies
}

func storedThinkingReq() providers.Request {
	req := effortReq("high", providers.ThinkingAdaptive)
	first := &providers.Message{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{
		providers.ToolUseBlock{CallID: "toolu_1", Name: "Read", Input: json.RawMessage(`{}`)}}}
	req.Messages = followUp(first)
	req.Messages[1].Thinking = &providers.ThinkingReplay{Model: "claude-new",
		Blocks: []json.RawMessage{json.RawMessage(`{"type":"thinking","thinking":"x","signature":"S"}`)}}
	return req
}

func sentThinking(body map[string]any) bool {
	for _, b := range body["messages"].([]any)[1].(map[string]any)["content"].([]any) {
		if b.(map[string]any)["type"] == "thinking" {
			return true
		}
	}
	return false
}

// Claude Code's replayed-thinking probe (2.1.337 `zqt`): an endpoint
// other than Anthropic's API that refuses a request sending earlier
// thinking back with an unexplained 400 gets the same request once more,
// then once without the thinking; once answered, the strip is recorded.
func TestAnthropicReplayedThinkingProbe(t *testing.T) {
	srv, bodies := probeServer(t, 400, 400)
	a := New(Options{BaseURL: srv.URL, Model: "claude-new", Client: srv.Client()})
	req := storedThinkingReq()
	consume(t, a, req)
	if len(*bodies) != 3 || !sentThinking((*bodies)[0]) || !sentThinking((*bodies)[1]) || sentThinking((*bodies)[2]) {
		t.Fatalf("%d requests, want the refused one, its repeat and one without the thinking", len(*bodies))
	}
	consume(t, a, req)
	if sentThinking((*bodies)[3]) {
		t.Fatal("the stripped thinking was sent again")
	}
}

// An endpoint that answered a request with thinking sent back is not
// probed again: its unexplained 400 goes to the other recoveries with
// the thinking kept.
func TestAnthropicReplayedThinkingProbeAcceptedModel(t *testing.T) {
	srv, bodies := probeServer(t, 200, 400)
	a := New(Options{BaseURL: srv.URL, Model: "claude-new", Client: srv.Client()})
	req := storedThinkingReq()
	consume(t, a, req)
	consume(t, a, req)
	if len(*bodies) != 3 || !sentThinking((*bodies)[1]) || !sentThinking((*bodies)[2]) {
		t.Fatalf("%d requests; the accepted model's thinking must stay", len(*bodies))
	}
	if !a.probesThinking(false, false, "\x00claude-other", nil) || a.probesThinking(false, false, "\x00claude-new", nil) ||
		!a.probesThinking(false, false, "other-session\x00claude-new", nil) || a.probesThinking(true, false, "\x00claude-other", nil) {
		t.Fatal("probe eligibility: another model or conversation yes, the accepted model no, Anthropic's API never")
	}
}

// The request without the thinking refused too: the thinking goes back
// in, nothing is recorded, and the error shown is the first refusal
// with Claude Code's hint.
func TestAnthropicReplayedThinkingProbeRefusedToo(t *testing.T) {
	srv, bodies := probeServer(t, 400, 400, 400, 400, 400, 400, 400, 400, 400, 400)
	a := New(Options{BaseURL: srv.URL, Model: "claude-new", Client: srv.Client()})
	req := storedThinkingReq()
	req.Interactive = true
	_, err := a.CreateResponse(context.Background(), req)
	if err == nil {
		t.Fatal("want the refusal as the error")
	}
	if len(*bodies) < 4 || sentThinking((*bodies)[2]) || !sentThinking((*bodies)[3]) {
		t.Fatalf("%d requests; the third goes without the thinking, the fourth has it back", len(*bodies))
	}
	m, ok := providers.DescribeAPIError(err)
	if !ok || !strings.HasSuffix(m.Text, "\n\nIf other sessions work and this one keeps failing, start a new session (/clear).") {
		t.Fatalf("error text = %q", m.Text)
	}
	if a.think.refused(thinkKey(req.Messages[1].Blocks)) {
		t.Fatal("a strip was recorded though the stripped request was refused too")
	}
}
