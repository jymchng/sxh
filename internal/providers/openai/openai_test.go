package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers"
)

const openaiSSE = `data: {"choices":[{"delta":{"role":"assistant","content":"Hel"}}]}

data: {"choices":[{"delta":{"content":"lo"}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_9","function":{"name":"read_file","arguments":"{\"pa"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"th\":\"a.txt\"}"}}]}}]}

data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}

data: {"choices":[],"usage":{"prompt_tokens":11,"completion_tokens":7}}

data: [DONE]

`

func TestOpenAIStreaming(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		var req chatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("bad body: %v", err)
		}
		if !req.Stream || !req.StreamOptions.IncludeUsage {
			t.Errorf("stream flags wrong")
		}
		if len(req.Messages) == 0 || req.Messages[0].Role != "system" {
			t.Errorf("system message missing: %+v", req.Messages)
		}
		if len(req.Tools) != 1 || req.Tools[0].Function.Name != "read_file" {
			t.Errorf("tools missing: %+v", req.Tools)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, openaiSSE)
	}))
	defer srv.Close()

	a := New(Options{BaseURL: srv.URL, APIKey: "sk-test", Model: "gpt-test", Client: srv.Client()})
	stream, err := a.CreateResponse(context.Background(), providers.Request{
		System: "be careful",
		Messages: []providers.Message{
			{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "hi"}}},
		},
		Tools: []providers.ToolDef{{Name: "read_file", InputSchema: []byte(`{"type":"object"}`)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if gotAuth != "Bearer sk-test" {
		t.Fatalf("auth header = %q", gotAuth)
	}

	var deltas []string
	var msg *providers.Message
	var usage *providers.Usage
	ctx := context.Background()
	for {
		ev, err := stream.Next(ctx)
		if err != nil {
			if err == providers.ErrStreamClosed {
				break
			}
			t.Fatalf("next: %v", err)
		}
		switch ev.Kind {
		case providers.EventDelta:
			deltas = append(deltas, ev.Delta)
		case providers.EventMessageComplete:
			msg, usage = ev.Message, ev.Usage
		}
	}
	if strings.Join(deltas, "") != "Hello" {
		t.Fatalf("deltas = %v", deltas)
	}
	if msg == nil {
		t.Fatal("no completion")
	}
	uses := msg.ToolUses()
	if len(uses) != 1 || uses[0].Name != "read_file" || uses[0].CallID != "call_9" {
		t.Fatalf("tool use wrong: %+v", uses)
	}
	if string(uses[0].Input) != `{"path":"a.txt"}` {
		t.Fatalf("accumulated args wrong: %s", uses[0].Input)
	}
	if usage == nil || usage.InputTokens != 11 || usage.OutputTokens != 7 {
		t.Fatalf("usage wrong: %+v", usage)
	}
}

func TestOpenAIErrorClassification(t *testing.T) {
	for _, tc := range []struct {
		code      int
		want      providers.ErrorKind
		retryable bool
	}{
		{401, providers.ErrAuth, false},
		{429, providers.ErrRateLimit, true},
		{500, providers.ErrServer, true},
		{400, providers.ErrBadRequest, false},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.code)
			io.WriteString(w, `{"error":"nope"}`)
		}))
		a := New(Options{BaseURL: srv.URL, Client: srv.Client()})
		_, err := a.CreateResponse(context.Background(), providers.Request{})
		srv.Close()
		if err == nil {
			t.Fatalf("code %d must fail", tc.code)
		}
		pe, ok := providers.AsError(err)
		if !ok {
			t.Fatalf("code %d: not a provider error: %v", tc.code, err)
		}
		if pe.Kind != tc.want || pe.Retryable != tc.retryable {
			t.Fatalf("code %d: got %s retryable=%v", tc.code, pe.Kind, pe.Retryable)
		}
	}
}

func TestOpenAICancelledAndTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, Client: srv.Client()})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := a.CreateResponse(ctx, providers.Request{})
	pe, ok := providers.AsError(err)
	if !ok || pe.Kind != providers.ErrCancelled {
		t.Fatalf("cancelled must classify, got %v", err)
	}
	dctx, dcancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer dcancel()
	a2 := New(Options{BaseURL: srv.URL, Client: srv.Client()})
	_, err = a2.CreateResponse(dctx, providers.Request{})
	if pe, ok := providers.AsError(err); !ok || pe.Kind != providers.ErrCancelled {
		// deadline may surface as timeout or cancelled depending on race; accept both
		if pe == nil || (pe.Kind != providers.ErrTimeout) {
			t.Fatalf("deadline classification: %v", err)
		}
	}
}

func TestOpenAIStreamErrorEvent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "event: error\ndata: {\"message\":\"overloaded\"}\n\n")
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, Client: srv.Client()})
	stream, err := a.CreateResponse(context.Background(), providers.Request{})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	_, err = stream.Next(context.Background())
	if err == nil {
		t.Fatal("stream error event must surface")
	}
	if pe, ok := providers.AsError(err); !ok || !pe.Retryable {
		t.Fatalf("stream error classification: %v", err)
	}
}

func TestOpenAINameAndModels(t *testing.T) {
	a := New(Options{Model: "m1"})
	if a.Name() != "openai" || len(a.Models()) != 1 || a.Models()[0] != "m1" {
		t.Fatal("identity")
	}
}
