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

// CACHE-13..17 end to end: a daemon whose openai provider is a LiteLLM
// style gateway serving a Claude model. The conversation's requests
// carry Claude Code's breakpoints on the chat content parts and the
// session's prompt_cache_key (forced on); the gateway's cache figures
// reach session.usage, priced with the Anthropic cache factors.
func TestL3GatewayPromptCache(t *testing.T) {
	var mu sync.Mutex
	var bodies [][]byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, b)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"done\"},\"finish_reason\":\"stop\"}]}\n\n"+
			"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":5010,\"completion_tokens\":7,\"cache_creation_input_tokens\":3000,\"cache_read_input_tokens\":2000,"+
			"\"prompt_tokens_details\":{\"cached_tokens\":2000,\"cache_write_tokens\":3000,\"cache_creation_token_details\":{\"ephemeral_5m_input_tokens\":3000,\"ephemeral_1h_input_tokens\":0}}}}\n\n"+
			"data: [DONE]\n\n")
	}))
	defer srv.Close()
	t.Setenv("SXH_TEST_GW_KEY", "dummy")
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Providers.Registry["gw"] = config.ProviderConfig{
			Type: "openai", BaseURL: srv.URL, APIKeyEnv: "SXH_TEST_GW_KEY", Model: "anthropic/claude-opus-5-5",
			PromptCacheKey: config.AutoBoolTrue,
			Models:         []config.ModelConfig{{ID: "anthropic/claude-opus-5-5", Pricing: &config.ModelPricing{InputPerMTok: 8, OutputPerMTok: 40}}},
		}
		c.Providers.Default = "gw"
	}})
	e.run(t, "first question")
	e.run(t, "second question")
	mu.Lock()
	defer mu.Unlock()
	var turns [][]byte
	for _, b := range bodies {
		// The conversation's requests (helpers such as the title namer
		// send neither breakpoints nor a key).
		if strings.Contains(string(b), "second question") || strings.Contains(string(b), `"first question"`) {
			turns = append(turns, b)
		} else if strings.Contains(string(b), "cache_control") || strings.Contains(string(b), "prompt_cache_key") {
			t.Errorf("helper request carries cache fields: %.300s", b)
		}
	}
	if len(turns) < 2 {
		t.Fatalf("conversation requests = %d of %d", len(turns), len(bodies))
	}
	for i, b := range turns {
		var req struct {
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
			PromptCacheKey string `json:"prompt_cache_key"`
		}
		if err := json.Unmarshal(b, &req); err != nil {
			t.Fatal(err)
		}
		if req.PromptCacheKey != e.sid {
			t.Fatalf("request %d: prompt_cache_key %q, want the session id", i, req.PromptCacheKey)
		}
		if req.Messages[0].Role != "system" || !strings.HasPrefix(string(req.Messages[0].Content), `[{"type":"text","text":"You are sxh`) {
			t.Fatalf("request %d: system %.200s", i, req.Messages[0].Content)
		}
		// Two system breakpoints and one on each of the last two messages
		// (the first request has one message: the user context and the
		// prompt travel together, as in Claude Code).
		msgs := len(req.Messages) - 1
		if msgs > 2 {
			msgs = 2
		}
		if n, want := strings.Count(string(b), `"cache_control":{"type":"ephemeral"}`), 2+msgs; n != want {
			t.Fatalf("request %d: %d breakpoints, want %d: %s", i, n, want, b)
		}
	}
	u, err := e.c.SessionUsage(ctx(t), e.sid, false)
	if err != nil {
		t.Fatal(err)
	}
	tot := u.Totals
	if tot.Requests < 2 || tot.CacheRead != 2000*tot.Requests || tot.CacheWrite != 3000*tot.Requests || tot.Input != 10*tot.Requests {
		t.Fatalf("usage totals %+v", tot)
	}
	// 10×8 + 7×40 + 2000×0.8 + 3000×10 micro-USD per request.
	if tot.CostMicroUSD == nil || *tot.CostMicroUSD != 31960*tot.Requests {
		t.Fatalf("cost %v for %d requests", tot.CostMicroUSD, tot.Requests)
	}
}
