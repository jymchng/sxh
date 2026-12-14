package history_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

// thinkingAnswer is an Anthropic stream that thinks (a signed block)
// and then answers text.
func thinkingAnswer(sig, text string) string {
	ev := func(typ, data string) string { return "event: " + typ + "\ndata: " + data + "\n\n" }
	return ev("message_start", `{"type":"message_start","message":{"id":"msg_1","usage":{"input_tokens":10,"output_tokens":1}}}`) +
		ev("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`) +
		ev("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"pondering"}}`) +
		ev("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"`+sig+`"}}`) +
		ev("content_block_stop", `{"type":"content_block_stop","index":0}`) +
		ev("content_block_start", `{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`) +
		ev("content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"`+text+`"}}`) +
		ev("content_block_stop", `{"type":"content_block_stop","index":1}`) +
		ev("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":20}}`) +
		ev("message_stop", `{"type":"message_stop"}`)
}

// Knowledge 01:113 (D346-21 across restarts): the signed thinking blocks
// of an answer are stored with the session's history, so after a daemon
// restart the next request still sends them back with that answer, as
// Claude Code replays them from its transcript (and the prompt cache
// holds).
func TestL3ThinkingReplayedAfterRestart(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if strings.Contains(string(b), "first question") && !strings.Contains(string(b), "second question") {
			io.WriteString(w, thinkingAnswer("SIG-FIRST", "first answer"))
			return
		}
		io.WriteString(w, thinkingAnswer("SIG-OTHER", "later answer"))
	}))
	defer srv.Close()
	t.Setenv("SXH_TEST_ANT_KEY", "dummy")
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Providers.Registry["claude"] = config.ProviderConfig{
			Type: "anthropic", BaseURL: srv.URL, APIKeyEnv: "SXH_TEST_ANT_KEY", Model: "claude-opus-5-5",
		}
		c.Providers.Default = "claude"
	}})
	e.run(t, "first question")

	// The answer's item holds its signed thinking.
	stored := false
	for _, it := range e.items(t, false) {
		if it.Type == "assistant_message" && strings.Contains(string(it.Content), "first answer") {
			stored = strings.Contains(string(it.Content), `"thinking_replay"`) && strings.Contains(string(it.Content), "SIG-FIRST")
		}
	}
	if !stored {
		t.Fatalf("the answer's thinking is not stored: %v", e.items(t, false))
	}

	e.d.Restart(t)
	e.connect(t)
	e.attach(t)
	e.run(t, "second question")

	mu.Lock()
	defer mu.Unlock()
	var turn string
	for _, b := range bodies {
		if strings.Contains(b, "second question") && strings.Contains(b, "first answer") {
			turn = b
		}
	}
	if turn == "" {
		t.Fatalf("no conversation request after the restart among %d", len(bodies))
	}
	var req struct {
		Thinking map[string]any `json:"thinking"`
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(turn), &req); err != nil {
		t.Fatal(err)
	}
	if req.Thinking["type"] != "adaptive" {
		t.Fatalf("thinking = %v", req.Thinking)
	}
	for _, m := range req.Messages {
		if m.Role != "assistant" {
			continue
		}
		var content []map[string]any
		if err := json.Unmarshal(m.Content, &content); err != nil || len(content) < 2 {
			t.Fatalf("assistant message without its thinking after the restart: %s", m.Content)
		}
		th, text := content[0], content[1]
		if th["type"] != "thinking" || th["signature"] != "SIG-FIRST" || th["thinking"] != "pondering" || text["text"] != "first answer" {
			t.Fatalf("replayed assistant message = %s", m.Content)
		}
		return
	}
	t.Fatalf("no assistant message in %s", turn)
}
