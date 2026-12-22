package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
)

// nsServer records the stream flag and max_tokens of each request and
// answers with answer(i, streaming).
type nsServer struct {
	mu   sync.Mutex
	seen []struct {
		stream bool
		max    int
		model  string
	}
}

func (s *nsServer) start(t *testing.T, answer func(i int, stream bool, w http.ResponseWriter)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Stream    bool   `json:"stream"`
			MaxTokens int    `json:"max_tokens"`
			Model     string `json:"model"`
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		s.mu.Lock()
		i := len(s.seen)
		s.seen = append(s.seen, struct {
			stream bool
			max    int
			model  string
		}{body.Stream, body.MaxTokens, body.Model})
		s.mu.Unlock()
		answer(i, body.Stream, w)
	}))
	t.Cleanup(srv.Close)
	return srv
}

const nsMessage = `{"id":"msg_ns","type":"message","role":"assistant","model":"claude-opus-5-5",` +
	`"content":[{"type":"thinking","thinking":"Hmm.","signature":"c2ln"},{"type":"text","text":"Answer."},` +
	`{"type":"tool_use","id":"toolu_1","name":"Read","input":{"file_path":"/a.txt"}}],` +
	`"stop_reason":"tool_use","stop_sequence":null,"usage":{"input_tokens":100,"output_tokens":10,"cache_read_input_tokens":5,"cache_creation_input_tokens":0}}`

func writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

const notFound = `{"type":"error","error":{"type":"not_found_error","message":"Not Found"}}`

func nsRequest() providers.Request {
	return providers.Request{
		Model: "claude-opus-5-5", MaxTokens: 128000,
		Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "go"}}}},
		Tools:    []providers.ToolDef{{Name: "Read", InputSchema: []byte(`{"type":"object"}`)}},
	}
}

// nsDrain reads a stream to its end: the completed message, or the error.
func nsDrain(t *testing.T, st providers.Stream) (*providers.Message, *providers.Usage, error) {
	t.Helper()
	defer st.Close()
	var msg *providers.Message
	var usage *providers.Usage
	for {
		ev, err := st.Next(context.Background())
		if errors.Is(err, providers.ErrStreamClosed) {
			return msg, usage, nil
		}
		if err != nil {
			return msg, usage, err
		}
		if ev.Kind == providers.EventMessageComplete {
			msg, usage = ev.Message, ev.Usage
		}
	}
}

// Claude Code 2.1.353's non-streaming fallback: a request with
// NonStreaming goes with "stream": false and max_tokens at most 64000,
// and its one JSON answer reads as the stream would have (thinking,
// text, the tool call's input, the stop reason, the usage).
func TestNonStreamingRequest(t *testing.T) {
	var s nsServer
	srv := s.start(t, func(_ int, _ bool, w http.ResponseWriter) { writeJSON(w, 200, nsMessage) })
	a := New(Options{BaseURL: srv.URL, APIKey: "ak-test", Model: "claude-opus-5-5", Client: srv.Client()})
	req := nsRequest()
	req.NonStreaming = true
	st, err := a.CreateResponse(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	msg, usage, err := nsDrain(t, st)
	if err != nil || msg == nil {
		t.Fatalf("message %v, err %v", msg, err)
	}
	if len(s.seen) != 1 || s.seen[0].stream || s.seen[0].max != 64000 {
		t.Errorf("requests = %+v, want one with stream false and max_tokens 64000", s.seen)
	}
	if msg.Text() != "Answer." || msg.StopReason != providers.StopToolUse || msg.ID != "msg_ns" {
		t.Errorf("message = %q %q %q", msg.Text(), msg.StopReason, msg.ID)
	}
	if uses := msg.ToolUses(); len(uses) != 1 || string(uses[0].Input) != `{"file_path":"/a.txt"}` {
		t.Errorf("tool calls = %+v", uses)
	}
	if msg.Thinking == nil || len(msg.Thinking.Blocks) != 1 {
		t.Errorf("thinking = %+v", msg.Thinking)
	}
	if usage == nil || usage.InputTokens != 100 || usage.OutputTokens != 10 || usage.CacheReadTokens != 5 {
		t.Errorf("usage = %+v", usage)
	}
}

// A stream that fails after it was accepted (an error event) is marked
// for the non-streaming fallback, unless
// CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK is set.
func TestStreamErrorMarksNonStreamingFallback(t *testing.T) {
	for _, disabled := range []bool{false, true} {
		var s nsServer
		srv := s.start(t, func(_ int, _ bool, w http.ResponseWriter) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"usage\":{\"input_tokens\":1}}}\n\n"+
				"event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"api_error\",\"message\":\"Internal\"}}\n\n")
		})
		a := New(Options{BaseURL: srv.URL, APIKey: "ak-test", Model: "claude-opus-5-5", Client: srv.Client()})
		ctx := context.Background()
		if disabled {
			e, _ := netx.NewEnvs(netx.Config{}, func(string) (string, bool) { return "", false }, nil).For([]netx.EnvLayer{{Label: "test", Values: map[string]string{providers.EnvDisableNonStreamingFallback: "1"}}})
			ctx = netx.WithEnv(ctx, e)
		}
		st, err := a.CreateResponse(ctx, nsRequest())
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = nsDrain(t, st)
		pe, ok := providers.AsError(err)
		if !ok || !pe.Stream || pe.NonStreamingFallback == disabled {
			t.Errorf("disabled=%v: err %v, NonStreamingFallback %v", disabled, err, ok && pe.NonStreamingFallback)
		}
	}
}

// A 404 to the stream is sent again once without streaming (Claude
// Code 2.1.353: "Streaming endpoint returned 404, falling back to
// non-streaming mode"); its answer is the call's. When it is refused
// too, the failure is a last resort (a step down switches:
// "returned an error that could not be retried (404 Not Found)").
func TestStream404RetriedWithoutStreaming(t *testing.T) {
	var s nsServer
	srv := s.start(t, func(_ int, stream bool, w http.ResponseWriter) {
		if stream {
			writeJSON(w, 404, notFound)
			return
		}
		writeJSON(w, 200, nsMessage)
	})
	a := New(Options{BaseURL: srv.URL, APIKey: "ak-test", Model: "claude-opus-5-5", Client: srv.Client()})
	st, err := a.CreateResponse(context.Background(), nsRequest())
	if err != nil {
		t.Fatal(err)
	}
	msg, _, err := nsDrain(t, st)
	if err != nil || msg == nil || msg.Text() != "Answer." {
		t.Fatalf("message %v, err %v", msg, err)
	}
	if len(s.seen) != 2 || !s.seen[0].stream || s.seen[0].max != 128000 || s.seen[1].stream || s.seen[1].max != 64000 {
		t.Errorf("requests = %+v, want a stream then a request without streaming of 64000", s.seen)
	}

	var s2 nsServer
	srv2 := s2.start(t, func(_ int, _ bool, w http.ResponseWriter) { writeJSON(w, 404, notFound) })
	a2 := New(Options{BaseURL: srv2.URL, APIKey: "ak-test", Model: "claude-opus-5-5", Client: srv2.Client()})
	_, err = a2.CreateResponse(context.Background(), nsRequest())
	pe, ok := providers.AsError(err)
	if !ok || pe.StatusCode != 404 || !pe.LastResort || len(s2.seen) != 2 {
		t.Errorf("both refused: err %v (last resort %v), %d requests", err, ok && pe.LastResort, len(s2.seen))
	}
	if providers.FallbackReason(err) != providers.FallbackLastResort {
		t.Errorf("reason = %q, want last_resort", providers.FallbackReason(err))
	}
}

// A 404 that names the model goes to the fallback at once when one
// takes over (a step down: claude-opus-5-5:404 then claude-opus-5:200,
// capture cc-2.1.353/model-step-down); without one it is sent again
// without streaming (claude-sonnet-5-5:404 then :404 without streaming).
func TestStream404NamingTheModel(t *testing.T) {
	const modelGone = `{"type":"error","error":{"type":"not_found_error","message":"model: x"}}`
	var s nsServer
	srv := s.start(t, func(_ int, _ bool, w http.ResponseWriter) { writeJSON(w, 404, modelGone) })
	primary := New(Options{BaseURL: srv.URL, APIKey: "ak-test", Model: "claude-opus-5-5", Client: srv.Client()})

	var f nsServer
	fsrv := f.start(t, func(_ int, _ bool, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_f\",\"usage\":{\"input_tokens\":1}}}\n\n"+
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n"+
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Older.\"}}\n\n"+
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":1}}\n\n"+
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	})
	fallback := New(Options{BaseURL: fsrv.URL, APIKey: "ak-test", Model: "claude-opus-5", Client: fsrv.Client()})
	w := &providers.WithFallback{Primary: primary, Fallback: fallback, State: &providers.FallbackState{}, StepDown: true,
		Rewrite: func(r *providers.Request) { r.Model = "claude-opus-5" }}
	st, err := w.CreateResponse(context.Background(), nsRequest())
	if err != nil {
		t.Fatal(err)
	}
	msg, _, err := nsDrain(t, st)
	if err != nil || msg == nil || msg.Text() != "Older." {
		t.Fatalf("message %v, err %v", msg, err)
	}
	if len(s.seen) != 1 || len(f.seen) != 1 || !f.seen[0].stream || f.seen[0].max != 64000 || f.seen[0].model != "claude-opus-5" {
		t.Errorf("primary %+v, fallback %+v: want one stream each, the fallback's with claude-opus-5's 64000", s.seen, f.seen)
	}

	var s3 nsServer
	srv3 := s3.start(t, func(_ int, _ bool, w http.ResponseWriter) { writeJSON(w, 404, modelGone) })
	alone := New(Options{BaseURL: srv3.URL, APIKey: "ak-test", Model: "claude-sonnet-5-5", Client: srv3.Client()})
	if _, err := alone.CreateResponse(context.Background(), nsRequest()); err == nil || len(s3.seen) != 2 || s3.seen[1].stream {
		t.Errorf("no fallback: err %v, requests %+v", err, s3.seen)
	}
}

// A request sent without streaming and refused with a 400 that names
// nothing is sent once more as it is; the second refusal is the error,
// with no further repair (Claude Code 2.1.353, probe ms/both-fail).
func TestNonStreamingUnrecognized400(t *testing.T) {
	var s nsServer
	srv := s.start(t, func(_ int, _ bool, w http.ResponseWriter) {
		writeJSON(w, 400, `{"type":"error","error":{"type":"invalid_request_error","message":"ns bad"}}`)
	})
	a := New(Options{BaseURL: srv.URL, APIKey: "ak-test", Model: "claude-opus-5-5", Client: srv.Client()})
	req := nsRequest()
	req.NonStreaming = true
	_, err := a.CreateResponse(context.Background(), req)
	pe, ok := providers.AsError(err)
	if !ok || pe.StatusCode != 400 || pe.LastResort {
		t.Errorf("err = %v (last resort %v)", err, ok && pe.LastResort)
	}
	if len(s.seen) != 2 || s.seen[0].stream || s.seen[1].stream {
		t.Errorf("requests = %+v, want two without streaming", s.seen)
	}
}

// A refusal of a picture is not sent again as it was: the agent loop
// sends the request without the picture (Claude Code 2.1.354, captures
// image-refusing-model and damaged-images).
func TestMediaRefusalIsNotSentAgain(t *testing.T) {
	for _, m := range []string{"claude-opus-5-5 does not support image input.", "Could not process image", "messages.0.content.1.image.source.base64.data: bad"} {
		var s nsServer
		srv := s.start(t, func(_ int, _ bool, w http.ResponseWriter) {
			writeJSON(w, 400, `{"type":"error","error":{"type":"invalid_request_error","message":"`+m+`"}}`)
		})
		a := New(Options{BaseURL: srv.URL, APIKey: "ak-test", Model: "claude-opus-5-5", Client: srv.Client()})
		_, err := a.CreateResponse(context.Background(), nsRequest())
		if _, ok := providers.ClassifyMediaRefusal(err); !ok || len(s.seen) != 1 {
			t.Errorf("%s: %d requests, err %v", m, len(s.seen), err)
		}
	}
}
