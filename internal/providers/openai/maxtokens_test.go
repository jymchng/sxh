package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

const okFixture = "data: {\"choices\":[{\"delta\":{\"content\":\"x\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"

func drain(t *testing.T, a *Adapter, req providers.Request) (*providers.Message, error) {
	t.Helper()
	st, err := a.CreateResponse(context.Background(), req)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	var msg *providers.Message
	for {
		ev, err := st.Next(context.Background())
		if err != nil {
			return msg, nil
		}
		if ev.Kind == providers.EventMessageComplete {
			msg = ev.Message
		}
	}
}

// OUT-05: the output limit's field.
func TestOpenAIMaxTokensField(t *testing.T) {
	cases := []struct {
		field, base, model, want string
	}{
		{"", "http://localhost:4000/v1", "gpt-6-luna", "max_tokens"},
		{"", "", "gpt-6-luna", "max_completion_tokens"}, // api.openai.com
		{"", "http://localhost:4000/v1", "claude-sonnet-5-5", "max_tokens"},
		{"", "https://api.openai.com/v1", "gpt-5.1", "max_completion_tokens"},
		{"", "https://api.openai.com/v1", "o3-mini", "max_completion_tokens"},
		{"", "https://x.openai.azure.com/openai/v1", "gpt-6", "max_completion_tokens"},
		{"", "https://api.openai.com/v1", "gpt-4o", "max_tokens"},
		{"", "https://openrouter.ai/api/v1", "openai/gpt-5", "max_tokens"},
		{"max_completion_tokens", "http://localhost:4000/v1", "gpt-6-luna", "max_completion_tokens"},
		{"max_tokens", "https://api.openai.com/v1", "gpt-5", "max_tokens"},
	}
	for _, c := range cases {
		a := New(Options{BaseURL: c.base, MaxTokensField: c.field})
		if got := a.maxTokensField(a.baseURL, c.model); got != c.want {
			t.Errorf("field(%q, %q, %q) = %s, want %s", c.field, c.base, c.model, got, c.want)
		}
	}
	// On the wire: only the chosen field, with the request's limit.
	var body map[string]any
	srv := serveSSE(t, okFixture, &body)
	a := New(Options{BaseURL: srv.URL, Model: "m", Client: srv.Client(), MaxTokensField: "max_completion_tokens"})
	req := userReq("")
	req.MaxTokens = 32000
	if _, err := drain(t, a, req); err != nil {
		t.Fatal(err)
	}
	if body["max_completion_tokens"] != float64(32000) || body["max_tokens"] != nil {
		t.Fatalf("body = %v", body)
	}
}

// OUT-05: a 400 refusing the field sends the request again once with
// the other, which the adapter keeps for the model.
func TestOpenAIMaxTokensFieldFallback(t *testing.T) {
	var mu sync.Mutex
	var seen []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		seen = append(seen, b)
		mu.Unlock()
		if _, ok := b["max_tokens"]; ok {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"Unsupported parameter: 'max_tokens' is not supported with this model. Use 'max_completion_tokens' instead.","type":"invalid_request_error","param":"max_tokens","code":"unsupported_parameter"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, okFixture)
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, Model: "gpt-x", Client: srv.Client()})
	req := userReq("")
	req.MaxTokens = 4000
	for i := 0; i < 2; i++ {
		msg, err := drain(t, a, req)
		if err != nil || msg == nil || msg.Text() != "x" {
			t.Fatalf("call %d: %v %v", i, msg, err)
		}
	}
	if len(seen) != 3 || seen[0]["max_tokens"] != float64(4000) || seen[1]["max_completion_tokens"] != float64(4000) || seen[2]["max_completion_tokens"] != float64(4000) {
		t.Fatalf("requests = %v", seen)
	}
}

// OUT-05: a 400 on the limit's value is no field refusal: it reaches the
// loop, which lowers max_tokens.
func TestOpenAIMaxTokensTooLarge(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"message":"max_tokens is too large: 32000. This model supports at most 16384 completion tokens, whereas you provided 32000.","type":"invalid_request_error"}}`)
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, Model: "gpt-x", Client: srv.Client()})
	req := userReq("")
	req.MaxTokens = 32000
	_, err := drain(t, a, req)
	if n, ok := providers.RefusedMaxTokens(err); !ok || n != 16384 {
		t.Fatalf("RefusedMaxTokens(%v) = %d, %v", err, n, ok)
	}
}

// OUT-04: finish_reason "length" is a max_tokens stop.
func TestOpenAILengthIsMaxTokens(t *testing.T) {
	srv := serveSSE(t, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"},\"finish_reason\":\"length\"}]}\n\ndata: [DONE]\n\n", nil)
	a := New(Options{BaseURL: srv.URL, Model: "m", Client: srv.Client()})
	msg, err := drain(t, a, userReq(""))
	if err != nil || msg == nil || msg.StopReason != providers.StopMaxTokens {
		t.Fatalf("msg = %+v, err %v", msg, err)
	}
}
