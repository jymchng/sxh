package openai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

func TestOpenAIEffortMapOverride(t *testing.T) {
	fixture := "data: {\"choices\":[{\"delta\":{\"content\":\"x\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
	for effort, want := range map[string]any{"xhigh": "high", "max": "high", "low": nil, "medium": "medium"} {
		var body map[string]any
		srv := serveSSE(t, fixture, &body)
		a := New(Options{BaseURL: srv.URL, Model: "m", Client: srv.Client(),
			EffortMap: map[string]string{"xhigh": "high", "max": "high", "low": ""}})
		st, err := a.CreateResponse(context.Background(), userReq(effort))
		if err != nil {
			t.Fatal(err)
		}
		for {
			if _, err := st.Next(context.Background()); err != nil {
				break
			}
		}
		st.Close()
		got, present := body["reasoning_effort"]
		if want == nil && present {
			t.Fatalf("effort %s: must be omitted, got %v", effort, got)
		}
		if want != nil && got != want {
			t.Fatalf("effort %s: reasoning_effort = %v, want %v", effort, got, want)
		}
	}
}

func TestOpenAIToolUseStartEvents(t *testing.T) {
	// Two parallel calls; the id and name of the second arrive in
	// separate chunks. One start event per call, before completion.
	fixture := `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"read_file","arguments":""}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"path\":"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":1,"id":"call_b","type":"function","function":{"arguments":""}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":1,"function":{"name":"list_directory","arguments":"{}"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"a\"}"}}]},"finish_reason":"tool_calls"}]}

data: [DONE]

`
	srv := serveSSE(t, fixture, nil)
	a := New(Options{BaseURL: srv.URL, Model: "m", Client: srv.Client()})
	st, err := a.CreateResponse(context.Background(), userReq(""))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var order []string
	var msg *providers.Message
	for {
		ev, err := st.Next(context.Background())
		if errors.Is(err, providers.ErrStreamClosed) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		switch ev.Kind {
		case providers.EventToolUseStart:
			order = append(order, "start:"+ev.CallID+":"+ev.ToolName)
		case providers.EventMessageComplete:
			order = append(order, "complete")
			msg = ev.Message
		}
	}
	want := []string{"start:call_a:read_file", "start:call_b:list_directory", "complete"}
	if len(order) != len(want) {
		t.Fatalf("events = %v", order)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("events = %v, want %v", order, want)
		}
	}
	if uses := msg.ToolUses(); len(uses) != 2 || string(uses[0].Input) != `{"path":"a"}` {
		t.Fatalf("tool uses = %+v", msg.ToolUses())
	}
}

func TestOpenAIOverloadedClassification(t *testing.T) {
	for status, overloaded := range map[int]bool{503: true, 529: true, 500: false, 429: false} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"error":"x"}`)
		}))
		a := New(Options{BaseURL: srv.URL, Model: "m", Client: srv.Client()})
		_, err := a.CreateResponse(context.Background(), userReq(""))
		srv.Close()
		if providers.IsOverloaded(err) != overloaded {
			t.Fatalf("status %d: overloaded=%v err=%v", status, providers.IsOverloaded(err), err)
		}
	}
}
