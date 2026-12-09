package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/providers/openai"
)

func lastUserText(req providers.Request) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		m := req.Messages[i]
		if m.Role == providers.RoleUser || m.Role == providers.RoleTool {
			for j := len(m.Blocks) - 1; j >= 0; j-- {
				if tb, ok := m.Blocks[j].(providers.TextBlock); ok {
					return tb.Text
				}
			}
			return ""
		}
	}
	return ""
}

func resolveWith(s ModelSettings) Resolver {
	return func(context.Context) (ModelSettings, error) { return s, nil }
}

// OUT-06, OUT-07: a response cut at the output limit is continued; what
// it said stays; the continuation of an assumed limit is sent with the
// assumed upper limit.
func TestOutputLimitRecoveryMain(t *testing.T) {
	providers.ForgetMaxTokens()
	env := newP0Env(t)
	f := fake.New("fake-1",
		fake.TextStep{Chunks: []string{"part one"}, StopReason: providers.StopMaxTokens},
		fake.TextStep{Chunks: []string{"part two"}},
	)
	loop := env.loop(f, DefaultConfig())
	env.store.addUser(t, "trn_o1", "write a lot")
	final, err := loop.Run(context.Background(), env.turn("trn_o1"))
	if err != nil || final != "part two" {
		t.Fatalf("run: %q %v", final, err)
	}
	reqs := f.Requests()
	if len(reqs) != 2 {
		t.Fatalf("%d requests", len(reqs))
	}
	if reqs[0].MaxTokens != providers.AssumedMaxOutput || reqs[1].MaxTokens != providers.AssumedMaxOutputUpper {
		t.Fatalf("max_tokens = %d, %d", reqs[0].MaxTokens, reqs[1].MaxTokens)
	}
	if got := lastUserText(reqs[1]); got != OutputLimitResume {
		t.Fatalf("continuation = %q", got)
	}
	if n := len(reqs[1].Messages); reqs[1].Messages[n-2].Role != providers.RoleAssistant || reqs[1].Messages[n-2].Text() != "part one" {
		t.Fatalf("the cut text is not kept: %+v", reqs[1].Messages)
	}
	if got := itemTypes(env.store.snapshot()); got != "user_message,assistant_message,context,assistant_message" {
		t.Fatalf("items = %s", got)
	}
	// The history rebuilds the same request.
	msgs := HistoryToMessages(env.store.snapshot())
	if len(msgs) != 4 || msgs[2].Role != providers.RoleUser || msgs[2].Text() != OutputLimitResume {
		t.Fatalf("history = %+v", msgs)
	}
}

// OUT-06, OUT-08: a subagent's cut answer: the cut tool call does not
// run, the continuation joins the tool results, the cut text is
// restated, more briefly the second time; the result is the last answer.
func TestOutputLimitRecoverySubagent(t *testing.T) {
	providers.ForgetMaxTokens()
	env := newP0Env(t)
	f := fake.New("fake-1",
		fake.ToolCallStep{CallID: "r1", Tool: "Read", Args: json.RawMessage(`{"file_path":"."}`)},
		fake.MultiToolCallStep{Calls: []fake.ToolCall{{ID: "w1", Name: "Write", Args: json.RawMessage(`{"path":"x.txt","content":"cut`)}}, StopReason: providers.StopMaxTokens},
		fake.TextStep{Chunks: []string{"the long report"}, StopReason: providers.StopMaxTokens},
		fake.TextStep{Chunks: []string{"the long report again"}, StopReason: providers.StopMaxTokens},
		fake.TextStep{Chunks: []string{"short report"}},
	)
	loop := env.loop(f, Config{Resolve: resolveWith(ModelSettings{Model: "claude-sonnet-5-5", MaxTokens: 128000, ChildAgent: true})})
	env.store.addUser(t, "trn_o2", "review")
	final, err := loop.Run(context.Background(), env.turn("trn_o2"))
	if err != nil || final != "short report" {
		t.Fatalf("run: %q %v", final, err)
	}
	reqs := f.Requests()
	if len(reqs) != 5 {
		t.Fatalf("%d requests", len(reqs))
	}
	// The third continuation in a row is the resume text (Claude Code
	// asks a subagent to restate only before its last attempt).
	want := []string{"", "", OutputLimitResume, OutputLimitRestate, OutputLimitResume}
	for i := 2; i < 5; i++ {
		if got := lastUserText(reqs[i]); got != want[i] {
			t.Errorf("request %d continuation = %q, want %q", i+1, got, want[i])
		}
		if reqs[i].MaxTokens != 128000 {
			t.Errorf("request %d max_tokens = %d", i+1, reqs[i].MaxTokens)
		}
	}
	// The continuation after the cut call joined the tool results of
	// the call before it.
	if m := reqs[2].Messages[len(reqs[2].Messages)-1]; m.Role != providers.RoleTool {
		t.Errorf("continuation not joined to the tool results: %+v", m)
	}
	for _, it := range env.store.snapshot() {
		if it.Type == conversation.ToolCall && strings.Contains(string(it.Content), "w1") {
			t.Fatal("the cut tool call was recorded")
		}
	}
	if _, err := os.Stat(filepath.Join(env.ws.Root(), "x.txt")); err == nil {
		t.Fatal("the cut call ran")
	}
}

// OUT-09: the continuations spent, the turn ends with Claude Code's
// error, which is its result.
func TestOutputLimitRecoveryExhausted(t *testing.T) {
	providers.ForgetMaxTokens()
	env := newP0Env(t)
	var steps []fake.Step
	for i := 0; i < 4; i++ {
		steps = append(steps, fake.TextStep{Chunks: []string{"cut"}, StopReason: providers.StopMaxTokens})
	}
	f := fake.New("fake-1", steps...)
	loop := env.loop(f, Config{Resolve: resolveWith(ModelSettings{Model: "claude-sonnet-4-5", MaxTokens: 32000})})
	env.store.addUser(t, "trn_o3", "go")
	final, err := loop.Run(context.Background(), env.turn("trn_o3"))
	want := "API Error: Claude's response exceeded the 32000 output token maximum. To configure this behavior, set the CLAUDE_CODE_MAX_OUTPUT_TOKENS environment variable."
	if err != nil || final != want {
		t.Fatalf("run: %q %v", final, err)
	}
	if n := len(f.Requests()); n != 1+OutputLimitAttempts {
		t.Fatalf("%d requests", n)
	}
	items := env.store.snapshot()
	last := items[len(items)-1]
	if last.Type != conversation.System || !strings.Contains(string(last.Content), "exceeded the 32000 output token maximum") {
		t.Fatalf("last item = %s %s", last.Type, last.Content)
	}
	if len(env.store.durableOf("agent.completed")) != 1 {
		t.Fatal("the turn must complete")
	}
}

// OUT-10: a provider refusing max_tokens with its limit: the call is
// made again once with that limit, which later calls keep.
func TestOutputLimitLoweredOnRefusal(t *testing.T) {
	providers.ForgetMaxTokens()
	defer providers.ForgetMaxTokens()
	env := newP0Env(t)
	f := fake.New("fake-1",
		fake.ErrorStep{Err: &providers.Error{Provider: "fake", Kind: providers.ErrBadRequest, StatusCode: 400,
			Msg: "max_tokens: 32000 > 8192, which is the maximum allowed number of output tokens for fake-1"}},
		fake.TextStep{Chunks: []string{"ok"}},
		fake.TextStep{Chunks: []string{"ok again"}},
	)
	loop := env.loop(f, DefaultConfig())
	env.store.addUser(t, "trn_o4", "go")
	if final, err := loop.Run(context.Background(), env.turn("trn_o4")); err != nil || final != "ok" {
		t.Fatalf("run: %q %v", final, err)
	}
	env.store.addUser(t, "trn_o5", "again")
	if _, err := loop.Run(context.Background(), env.turn("trn_o5")); err != nil {
		t.Fatal(err)
	}
	reqs := f.Requests()
	if len(reqs) != 3 || reqs[0].MaxTokens != 32000 || reqs[1].MaxTokens != 8192 || reqs[2].MaxTokens != 8192 {
		t.Fatalf("max_tokens = %v", []int{reqs[0].MaxTokens, reqs[1].MaxTokens})
	}
}

// OUT-11: the result is the turn's last assistant text when its last
// response has none.
func TestTurnResultIsLastText(t *testing.T) {
	env := newP0Env(t)
	f := fake.New("fake-1",
		fake.ToolCallStep{CallID: "r1", Tool: "Read", Args: json.RawMessage(`{"file_path":"."}`), FinalText: "the report"},
		fake.TextStep{},
	)
	loop := env.loop(f, DefaultConfig())
	env.store.addUser(t, "trn_o6", "go")
	if final, err := loop.Run(context.Background(), env.turn("trn_o6")); err != nil || final != "the report" {
		t.Fatalf("run: %q %v", final, err)
	}
}

// OUT-08: a subagent's answer cut twice is restated, then more briefly.
func TestOutputLimitRestateShorter(t *testing.T) {
	providers.ForgetMaxTokens()
	env := newP0Env(t)
	f := fake.New("fake-1",
		fake.TextStep{Chunks: []string{"long"}, StopReason: providers.StopMaxTokens},
		fake.TextStep{Chunks: []string{"long again"}, StopReason: providers.StopMaxTokens},
		fake.TextStep{Chunks: []string{"short"}},
	)
	loop := env.loop(f, Config{Resolve: resolveWith(ModelSettings{Model: "claude-sonnet-5-5", MaxTokens: 128000, ChildAgent: true})})
	env.store.addUser(t, "trn_o7", "review")
	if final, err := loop.Run(context.Background(), env.turn("trn_o7")); err != nil || final != "short" {
		t.Fatalf("run: %q %v", final, err)
	}
	reqs := f.Requests()
	if lastUserText(reqs[1]) != OutputLimitRestate || lastUserText(reqs[2]) != OutputLimitRestateShorter {
		t.Fatalf("continuations = %q / %q", lastUserText(reqs[1]), lastUserText(reqs[2]))
	}
}

// OUT-13: a response cut while it was still reasoning (no text, no
// tool call) does not end the turn empty: it is continued with Claude
// Code's text for reasoning that was not kept.
func TestOutputLimitWhileReasoning(t *testing.T) {
	providers.ForgetMaxTokens()
	env := newP0Env(t)
	f := fake.New("fake-1",
		fake.MultiToolCallStep{Reasoning: "thinking for a long time", StopReason: providers.StopMaxTokens},
		fake.TextStep{Chunks: []string{"the answer"}},
	)
	loop := env.loop(f, DefaultConfig())
	env.store.addUser(t, "trn_o8", "think")
	if final, err := loop.Run(context.Background(), env.turn("trn_o8")); err != nil || final != "the answer" {
		t.Fatalf("run: %q %v", final, err)
	}
	reqs := f.Requests()
	if len(reqs) != 2 || lastUserText(reqs[1]) != OutputLimitThinking {
		t.Fatalf("continuation = %q", lastUserText(reqs[len(reqs)-1]))
	}
	// It joins the prompt: no two user messages in a row.
	if n := len(reqs[1].Messages); n != 1 {
		t.Fatalf("messages = %+v", reqs[1].Messages)
	}
}

// OUT-04, OUT-06 (openai path): an OpenAI-compatible response cut with
// finish_reason "length" is continued and the subagent's result is the
// whole answer; every request states max_tokens.
func TestOutputLimitRecoveryOpenAI(t *testing.T) {
	providers.ForgetMaxTokens()
	var mu sync.Mutex
	var bodies []map[string]any
	answers := []string{
		`data: {"choices":[{"delta":{"content":"half a rep"},"finish_reason":"length"}]}` + "\n\ndata: [DONE]\n\n",
		`data: {"choices":[{"delta":{"content":"whole report"},"finish_reason":"stop"}]}` + "\n\ndata: [DONE]\n\n",
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		n := len(bodies)
		bodies = append(bodies, b)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, answers[min(n, len(answers)-1)])
	}))
	defer srv.Close()
	prov := openai.New(openai.Options{Name: "gw", BaseURL: srv.URL, Model: "claude-sonnet-5-5", Client: srv.Client()})
	env := newP0Env(t)
	loop := env.loop(prov, Config{Resolve: resolveWith(ModelSettings{Model: "claude-sonnet-5-5", ChildAgent: true})})
	env.store.addUser(t, "trn_oai", "review")
	final, err := loop.Run(context.Background(), env.turn("trn_oai"))
	if err != nil || final != "whole report" {
		t.Fatalf("run: %q %v", final, err)
	}
	if len(bodies) != 2 || bodies[0]["max_tokens"] != float64(128000) {
		t.Fatalf("bodies %v", bodies)
	}
	msgs, _ := bodies[1]["messages"].([]any)
	last, _ := msgs[len(msgs)-1].(map[string]any)
	if !strings.Contains(fmt.Sprint(last["content"]), "Your caller does not receive an answer in pieces") {
		t.Fatalf("continuation %v", last)
	}
}

// HEAD-21: when every cut response was thinking only and the effort is
// not the lowest, the error ends with Claude Code's hint to lower it.
func TestOutputLimitLowerEffortHint(t *testing.T) {
	run := func(effort string) string {
		providers.ForgetMaxTokens()
		env := newP0Env(t)
		var steps []fake.Step
		for i := 0; i < 4; i++ {
			steps = append(steps, fake.MultiToolCallStep{Reasoning: "thinking a lot", StopReason: providers.StopMaxTokens})
		}
		f := fake.New("fake-1", steps...)
		loop := env.loop(f, Config{Resolve: resolveWith(ModelSettings{Model: "claude-sonnet-4-5", MaxTokens: 32000, Effort: effort})})
		env.store.addUser(t, "trn_o9", "go")
		final, err := loop.Run(context.Background(), env.turn("trn_o9"))
		if err != nil {
			t.Fatal(err)
		}
		return final
	}
	if got := run("high"); !strings.HasSuffix(got, "environment variable. Lower the effort level to leave room for a reply.") {
		t.Fatalf("high: %q", got)
	}
	if got := run("low"); strings.Contains(got, "Lower the effort") {
		t.Fatalf("low: %q", got)
	}
}
