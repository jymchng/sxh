package anthropic

import (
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
