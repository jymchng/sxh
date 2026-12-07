package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/anthropic"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/providers/openai"
	"github.com/sxh-io/sxh/internal/shellenv"
	"github.com/sxh-io/sxh/internal/tools"
)

// strictMessagesAPI stands in for the Anthropic Messages API on the
// point that broke a real session: it answers 400 "content cannot be
// empty if `is_error` is true" to a request holding an empty error
// tool_result, as the API does. Otherwise it plays its responses in
// order.
type strictMessagesAPI struct {
	mu        sync.Mutex
	responses []string
	requests  []map[string]any
	rejected  int
}

func (a *strictMessagesAPI) serve(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		a.requests = append(a.requests, req)
		msgs, _ := req["messages"].([]any)
		for i, m := range msgs {
			blocks, _ := m.(map[string]any)["content"].([]any)
			for j, b := range blocks {
				blk, _ := b.(map[string]any)
				if blk["type"] != "tool_result" || blk["is_error"] != true {
					continue
				}
				if c, ok := blk["content"]; !ok || c == nil || c == "" {
					a.rejected++
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprintf(w, `{"type":"error","error":{"type":"invalid_request_error","message":"messages.%d.content.%d.tool_result: content cannot be empty if `+"`is_error`"+` is true"}}`, i, j)
					return
				}
			}
		}
		if len(a.responses) == 0 {
			t.Errorf("unexpected request %d", len(a.requests))
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		next := a.responses[0]
		a.responses = a.responses[1:]
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, next)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// toolResults returns the tool_result blocks of recorded request n.
func (a *strictMessagesAPI) toolResults(n int) []map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []map[string]any
	msgs, _ := a.requests[n]["messages"].([]any)
	for _, m := range msgs {
		blocks, _ := m.(map[string]any)["content"].([]any)
		for _, b := range blocks {
			if blk, _ := b.(map[string]any); blk["type"] == "tool_result" {
				out = append(out, blk)
			}
		}
	}
	return out
}

func sseText(text string) string {
	return `event: message_start
data: {"type":"message_start","message":{"usage":{"input_tokens":1,"output_tokens":1}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":` + mustQuote(text) + `}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}

event: message_stop
data: {"type":"message_stop"}

`
}

func sseToolUse(id, name, input string) string {
	return `event: message_start
data: {"type":"message_start","message":{"usage":{"input_tokens":1,"output_tokens":1}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":` + mustQuote(id) + `,"name":` + mustQuote(name) + `}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":` + mustQuote(input) + `}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":1}}

event: message_stop
data: {"type":"message_stop"}

`
}

func mustQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func storedResults(t *testing.T, s *richStore) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, it := range s.snapshot() {
		if it.Type != conversation.ToolResult {
			continue
		}
		var c map[string]any
		if err := json.Unmarshal(it.Content, &c); err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

// TOOL-86 (the owner's capture): a shell command that kills its own
// shell ends with exit code 143 and no output. Its result reads "Exit
// code 143", as Claude Code 2.1.337's does, the API accepts the next
// request, and the session goes on in the next turn.
func TestShellKilledWithoutOutputKeepsTheSessionWorking(t *testing.T) {
	if shellenv.Detect("", os.Getenv("SHELL")).Kind == shellenv.Posix {
		t.Skip("neither bash nor zsh is installed")
	}
	env := newP0Env(t)
	api := &strictMessagesAPI{responses: []string{
		sseToolUse("toolu_1", "execute_shell", `{"command":"kill -TERM $$"}`),
		sseText("the command was killed"),
		sseText("still here"),
	}}
	srv := api.serve(t)
	prov := anthropic.New(anthropic.Options{BaseURL: srv.URL, Model: "claude-test", Client: srv.Client()})
	loop := env.loop(prov, DefaultConfig())

	env.store.addUser(t, "trn_1", "kill it")
	final, err := loop.Run(context.Background(), env.turn("trn_1"))
	if err != nil || final != "the command was killed" {
		t.Fatalf("turn 1 = %q, %v (rejected requests: %d)", final, err, api.rejected)
	}
	res := api.toolResults(1)
	if len(res) != 1 || res[0]["content"] != "Exit code 143" || res[0]["is_error"] != true {
		t.Fatalf("tool_result sent = %v", res)
	}
	stored := storedResults(t, env.store)
	if len(stored) != 1 || stored[0]["output"] != "Exit code 143" || stored[0]["is_error"] != true || stored[0]["exit_code"] != float64(143) {
		t.Fatalf("stored result = %v", stored)
	}

	// The next turn replays the stored history.
	env.store.addUser(t, "trn_2", "and now?")
	if final, err = loop.Run(context.Background(), env.turn("trn_2")); err != nil || final != "still here" {
		t.Fatalf("turn 2 = %q, %v", final, err)
	}
	if res = api.toolResults(2); len(res) != 1 || res[0]["content"] != "Exit code 143" {
		t.Fatalf("replayed tool_result = %v", res)
	}
	if api.rejected != 0 {
		t.Fatalf("%d requests were rejected", api.rejected)
	}
}

// brokenHistory is a history stored by a daemon that still recorded
// empty error results: a command that failed without output, in the
// exact shape of the item in the owner's stuck session (c1: exit code
// 143, not timed out, a 90 s timeout); a command stopped at its timeout
// whose text is gone (c5); another tool's empty error, in the current
// and the older item shape (c2, c3); and a quiet success (c4).
func brokenHistory(t *testing.T, s *richStore) {
	t.Helper()
	add := func(turn string, typ conversation.ItemType, content string) {
		it, err := conversation.New("ses_p0", turn, typ, json.RawMessage(content))
		if err != nil {
			t.Fatal(err)
		}
		s.mu.Lock()
		s.items = append(s.items, *it)
		s.mu.Unlock()
	}
	s.addUser(t, "trn_old", "stop the daemon")
	add("trn_old", conversation.ToolCall, `{"call_id":"c1","name":"execute_shell","arguments":{"command":"pkill -f \"agt daemon\"; cat x"},"response_id":"r1"}`)
	add("trn_old", conversation.ToolCall, `{"call_id":"c2","name":"mcp__srv__do","arguments":{},"response_id":"r1"}`)
	add("trn_old", conversation.ToolCall, `{"call_id":"c3","name":"mcp__srv__do","arguments":{},"response_id":"r1"}`)
	add("trn_old", conversation.ToolCall, `{"call_id":"c4","name":"execute_shell","arguments":{"command":"true"},"response_id":"r1"}`)
	add("trn_old", conversation.ToolCall, `{"call_id":"c5","name":"execute_shell","arguments":{"command":"sleep 100","timeout":90000},"response_id":"r1"}`)
	add("trn_old", conversation.ToolResult, `{"call_id":"c1","cwd":"/root/python_projects/agt","exit_code":143,"is_error":true,"output":"","timed_out":false,"timeout_ms":90000}`)
	add("trn_old", conversation.ToolResult, `{"call_id":"c2","output":"","is_error":true}`)
	add("trn_old", conversation.ToolResult, `{"call_id":"c3","output":{"output":" \n","is_error":true},"is_error":true}`)
	add("trn_old", conversation.ToolResult, `{"call_id":"c4","output":"","is_error":false,"exit_code":0}`)
	add("trn_old", conversation.ToolResult, `{"call_id":"c5","cwd":"/w","exit_code":137,"is_error":true,"output":"","timed_out":true,"timeout_ms":90000}`)
}

// TOOL-85: a session whose stored history holds empty error results
// (the state the bug left behind) works again on the next request.
func TestStoredEmptyErrorResultsReplayAnthropic(t *testing.T) {
	env := newP0Env(t)
	brokenHistory(t, env.store)
	api := &strictMessagesAPI{responses: []string{sseText("back")}}
	srv := api.serve(t)
	prov := anthropic.New(anthropic.Options{BaseURL: srv.URL, Model: "claude-test", Client: srv.Client()})
	env.store.addUser(t, "trn_new", "are you there?")
	final, err := env.loop(prov, DefaultConfig()).Run(context.Background(), env.turn("trn_new"))
	if err != nil || final != "back" {
		t.Fatalf("turn = %q, %v (rejected requests: %d)", final, err, api.rejected)
	}
	raw, _ := json.Marshal(api.toolResults(0))
	want := `[{"content":"Exit code 143","is_error":true,"tool_use_id":"c1","type":"tool_result"},` +
		`{"content":"Command failed with no output","is_error":true,"tool_use_id":"c2","type":"tool_result"},` +
		`{"content":"Command failed with no output","is_error":true,"tool_use_id":"c3","type":"tool_result"},` +
		`{"content":"(execute_shell completed with no output)","tool_use_id":"c4","type":"tool_result"},` +
		`{"content":"Exit code 137\nCommand timed out after 1m 30s","is_error":true,"tool_use_id":"c5","type":"tool_result"}]`
	if string(raw) != want {
		t.Fatalf("replayed results:\n%s\nwant\n%s", raw, want)
	}
}

func TestStoredEmptyErrorResultsReplayOpenAI(t *testing.T) {
	env := newP0Env(t)
	brokenHistory(t, env.store)
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"back\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	prov := openai.New(openai.Options{BaseURL: srv.URL, Model: "gpt-test", Client: srv.Client()})
	env.store.addUser(t, "trn_new", "are you there?")
	final, err := env.loop(prov, DefaultConfig()).Run(context.Background(), env.turn("trn_new"))
	if err != nil || final != "back" {
		t.Fatalf("turn = %q, %v", final, err)
	}
	var texts []string
	for _, m := range got["messages"].([]any) {
		if mm := m.(map[string]any); mm["role"] == "tool" {
			texts = append(texts, fmt.Sprint(mm["tool_call_id"], "=", mm["content"]))
		}
	}
	want := "c1=Exit code 143|c2=Command failed with no output|c3=Command failed with no output|c4=(execute_shell completed with no output)|c5=Exit code 137\nCommand timed out after 1m 30s"
	if strings.Join(texts, "|") != want {
		t.Fatalf("replayed tool messages:\n%s\nwant\n%s", strings.Join(texts, "|"), want)
	}
}

// HistoryToMessages gives a stored command result without text its exit
// code; other results keep their stored text (the adapters complete
// them).
func TestHistoryEmptyErrorResultWithExitCode(t *testing.T) {
	s := &richStore{}
	brokenHistory(t, s)
	msgs := HistoryToMessages(s.snapshot())
	var got []string
	for _, m := range msgs {
		for _, b := range m.Blocks {
			if tr, ok := b.(providers.ToolResultBlock); ok {
				got = append(got, fmt.Sprintf("%s=%q/%v", tr.CallID, tr.Content, tr.IsError))
			}
		}
	}
	want := `c1="Exit code 143"/true|c2=""/true|c3=" \n"/true|c4=""/false|c5="Exit code 137\nCommand timed out after 1m 30s"/true`
	if strings.Join(got, "|") != want {
		t.Fatalf("results = %s\nwant      %s", strings.Join(got, "|"), want)
	}
}

// quietFailTool fails without a text, as an MCP tool or a hook can.
type quietFailTool struct{}

func (quietFailTool) Definition() tools.Definition {
	return tools.Definition{Name: "quiet_fail", Description: "fails without output", InputSchema: json.RawMessage(`{"type":"object"}`)}
}

func (quietFailTool) Execute(context.Context, json.RawMessage) (tools.Result, error) {
	return tools.Result{Output: " \n", IsError: true}, nil
}

// TOOL-85: any tool's failed call without a text reads "Command failed
// with no output" (Claude Code 2.1.337), for the model and in the stored
// item alike.
func TestFailedCallWithoutTextGetsOne(t *testing.T) {
	env := newP0Env(t)
	if err := env.reg.Register(quietFailTool{}); err != nil {
		t.Fatal(err)
	}
	f := fake.New("fake-1",
		fake.ToolCallStep{CallID: "q", Tool: "quiet_fail", Args: json.RawMessage(`{}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	env.store.addUser(t, "trn_a", "go")
	if final, err := env.loop(f, DefaultConfig()).Run(context.Background(), env.turn("trn_a")); err != nil || final != "ok" {
		t.Fatalf("run = %q, %v", final, err)
	}
	stored := storedResults(t, env.store)
	if len(stored) != 1 || stored[0]["output"] != providers.EmptyErrorResultText || stored[0]["is_error"] != true {
		t.Fatalf("stored result = %v", stored)
	}
	reqs := f.Requests()
	last := reqs[len(reqs)-1].Messages
	tr, ok := last[len(last)-1].Blocks[0].(providers.ToolResultBlock)
	if !ok || tr.Content != "Command failed with no output" || !tr.IsError {
		t.Fatalf("result sent to the model = %+v", last[len(last)-1].Blocks)
	}
}
