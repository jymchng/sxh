package anthropic

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// healServer fails the first `fails` requests with an unexplained 400 and
// answers the others; it records each request's betas and body.
func healServer(t *testing.T, fails int, message string) (*httptest.Server, *[]string) {
	t.Helper()
	var seen []string
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		seen = append(seen, r.Header.Get("anthropic-beta")+"|"+string(b))
		n++
		if n <= fails {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"`+message+`"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"claude-opus-5-5\",\"content\":[],\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n"+
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

// D347-64: a blind heal that is answered keeps the conversation healed
// until /clear (a new conversation key); one that fails remembers nothing
// (Claude Code 2.1.351, captures cc-2.1.351/gateway-400).
func TestBlindHealRememberedUntilClear(t *testing.T) {
	betas := func(s string) string { return strings.SplitN(s, "|", 2)[0] }
	body := func(s string) string { return strings.SplitN(s, "|", 2)[1] }

	// The second heal answers: the next request has no optional features.
	srv, seen := healServer(t, 2, "messages.1: something odd happened")
	a := New(Options{BaseURL: srv.URL, Model: "claude-opus-5-5", Client: srv.Client()})
	req := mcpConversation("Bash")
	req.Cache.Key = "ses_a"
	if err := drain(t, a, req); err != nil {
		t.Fatal(err)
	}
	if err := drain(t, a, req); err != nil {
		t.Fatal(err)
	}
	if len(*seen) != 4 {
		t.Fatalf("requests = %d, want 4", len(*seen))
	}
	next := (*seen)[3]
	if b := betas(next); strings.Contains(b, betaThinkingTokenCount) || strings.Contains(b, betaContextManagement) || strings.Contains(body(next), "context_management") {
		t.Fatalf("next turn keeps optional features: %s", next[:400])
	}
	if !strings.Contains(betas(next), betaPerTurnControl) && strings.Contains(betas((*seen)[0]), betaPerTurnControl) {
		t.Fatalf("next turn lost more than the optional features: %s", betas(next))
	}
	// After /clear (another key) the request is whole again.
	req.Cache.Key = "ses_b"
	if err := drain(t, a, req); err != nil {
		t.Fatal(err)
	}
	if b := betas((*seen)[4]); b != betas((*seen)[0]) {
		t.Fatalf("after /clear: %s, want %s", b, betas((*seen)[0]))
	}

	// The last heal answers: the conversation stays in its shape.
	srv, seen = healServer(t, 3, "messages.1: something odd happened")
	a = New(Options{BaseURL: srv.URL, Model: "claude-opus-5-5", Client: srv.Client()})
	req.Cache.Key = "ses_c"
	_ = drain(t, a, req)
	_ = drain(t, a, req)
	if len(*seen) != 5 || betas((*seen)[4]) != betas((*seen)[3]) {
		t.Fatalf("after the last heal: %d requests, betas %q", len(*seen), betas((*seen)[len(*seen)-1]))
	}

	// Every attempt fails: nothing is remembered.
	srv, seen = healServer(t, 4, "messages.1: something odd happened")
	a = New(Options{BaseURL: srv.URL, Model: "claude-opus-5-5", Client: srv.Client()})
	req.Cache.Key = "ses_d"
	if err := drain(t, a, req); err == nil {
		t.Fatal("want the 400")
	}
	if err := drain(t, a, req); err != nil {
		t.Fatal(err)
	}
	if len(*seen) != 5 || betas((*seen)[4]) != betas((*seen)[0]) {
		t.Fatalf("after a failed heal: %d requests, betas %q", len(*seen), betas((*seen)[len(*seen)-1]))
	}
}

// D347-32: Claude Code 2.1.347's per-turn refusals.
func TestRefusesPerTurn(t *testing.T) {
	for body, want := range map[string]bool{
		`{"error":{"message":"messages.3.output_config: Extra inputs are not permitted"}}`:                                     true,
		`{"error":{"message":"litellm.BadRequestError: output_config.effort requires a model that supports per-turn effort"}}`: true,
		`{"error":{"message":"output_config.format: extra inputs are not permitted"}}`:                                         false,
		`{"error":{"message":"messages: text content blocks must be non-empty"}}`:                                              false,
	} {
		if got := refusesPerTurn(http.StatusBadRequest, []byte(body)); got != want {
			t.Errorf("refusesPerTurn(%s) = %v", body, got)
		}
	}
}
