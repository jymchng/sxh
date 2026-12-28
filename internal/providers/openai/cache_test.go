package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// CACHE-13: cache_control breakpoints over OpenAI-compatible gateways.
// CACHE-14: prompt_cache_key and prompt_cache_retention.
// CACHE-15: the cache usage fields of the gateways.

const doneSSE = "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"

// captured is one request the test server received.
type captured struct {
	body   []byte
	header http.Header
}

// capture sends req through an adapter built from opts and returns the
// request body and headers the endpoint received.
func capture(t *testing.T, opts Options, req providers.Request) captured {
	t.Helper()
	var got captured
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.body, _ = io.ReadAll(r.Body)
		got.header = r.Header.Clone()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, doneSSE)
	}))
	defer srv.Close()
	if opts.BaseURL == "" {
		opts.BaseURL = srv.URL
	}
	// A base URL that names a real host goes to the test server.
	target, _ := url.Parse(srv.URL)
	opts.Client = &http.Client{Transport: redirect{target}}
	if opts.Model == "" {
		opts.Model = "gpt-test"
	}
	st, err := New(opts).CreateResponse(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := st.Next(context.Background()); err != nil {
			break
		}
	}
	st.Close()
	return got
}

// redirect sends every request to the test server.
type redirect struct{ to *url.URL }

func (r redirect) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host = r.to.Scheme, r.to.Host
	return http.DefaultTransport.RoundTrip(req)
}

// messagesJSON is the compact JSON of the request's messages.
func messagesJSON(t *testing.T, body []byte) string {
	t.Helper()
	var m struct {
		Messages json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := json.Compact(&b, m.Messages); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func text(s string) providers.TextBlock { return providers.TextBlock{Text: s} }

// toolLoop is a conversation in the middle of a tool loop: a prompt with
// a notice, a call, its result.
func toolLoop(model string, cache providers.PromptCache) providers.Request {
	return providers.Request{
		Model:  model,
		System: "You are sxh.\nRules.",
		SystemBlocks: []providers.SystemBlock{
			{Text: "You are sxh.", Cache: true, Kind: providers.SystemIdentity},
			{Text: "\nRules.", Cache: true},
		},
		Messages: []providers.Message{
			{Role: providers.RoleUser, Blocks: []providers.ContentBlock{text("list")}},
			{Role: providers.RoleSystem, Blocks: []providers.ContentBlock{text("env")}},
			{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{text("Listing."), providers.ToolUseBlock{CallID: "c1", Name: "Bash", Input: json.RawMessage(`{"command":"ls"}`)}}},
			{Role: providers.RoleTool, Blocks: []providers.ContentBlock{providers.ToolResultBlock{CallID: "c1", Content: "a.txt"}}},
		},
		Tools: []providers.ToolDef{{Name: "Bash", InputSchema: json.RawMessage(`{"type":"object"}`)}},
		Cache: cache,
	}
}

var on5m = providers.PromptCache{On: true, TTL: providers.CacheTTL5m}

const reminderEnv = `\u003csystem-reminder\u003e\nenv\n\u003c/system-reminder\u003e`

func TestCacheControlClaudeThroughGateway(t *testing.T) {
	t.Setenv(providers.EnvCachePinPrevious, "")
	for _, model := range []string{"claude-sonnet-4-6", "anthropic/claude-sonnet-4-6", "bedrock/us.anthropic.claude-opus-5-5-v1:0", "vertex_ai/claude-opus-5-5@20261101", "openrouter/anthropic/claude-haiku-4-5"} {
		got := capture(t, Options{}, toolLoop(model, on5m))
		want := `[{"role":"system","content":[{"type":"text","text":"You are sxh.","cache_control":{"type":"ephemeral"}},{"type":"text","text":"\nRules.","cache_control":{"type":"ephemeral"}}]},` +
			`{"role":"user","content":[{"type":"text","text":"list"},{"type":"text","text":"` + reminderEnv + `"}]},` +
			`{"role":"assistant","content":"Listing.","tool_calls":[{"id":"c1","type":"function","function":{"name":"Bash","arguments":"{\"command\":\"ls\"}"}}]},` +
			`{"role":"tool","content":[{"type":"text","text":"a.txt","cache_control":{"type":"ephemeral"}}],"tool_call_id":"c1"}]`
		if m := messagesJSON(t, got.body); m != want {
			t.Fatalf("%s:\n got %s\nwant %s", model, m, want)
		}
		if bytes.Contains(got.body, []byte(`"tools":[{"type":"function","function":{"name":"Bash","description":"","parameters":{"type":"object"}},"cache_control"`)) {
			t.Fatal("a tool definition carries a breakpoint")
		}
		if got.header.Get("anthropic-beta") != "" {
			t.Fatalf("five minutes: beta %q", got.header.Get("anthropic-beta"))
		}
	}
}

// Plain OpenAI and other ids get no cache_control under "auto": the
// request is the plain chat request, byte for byte.
func TestCacheControlAutoLeavesOtherModels(t *testing.T) {
	for _, model := range []string{"gpt-6-luna", "gpt-4.1", "o3", "gemini-2.5-pro", "deepseek-chat", "qwen3-coder"} {
		cached := capture(t, Options{}, toolLoop(model, on5m))
		plain := capture(t, Options{}, toolLoop(model, providers.PromptCache{}))
		if bytes.Contains(cached.body, []byte("cache_control")) {
			t.Fatalf("%s: cache_control sent: %s", model, cached.body)
		}
		if !bytes.Equal(cached.body, plain.body) {
			t.Fatalf("%s: caching changed the request:\n%s\n%s", model, cached.body, plain.body)
		}
		if want := `[{"role":"system","content":"You are sxh.\nRules."},{"role":"user","content":"list\n` + reminderEnv + `"},`; !strings.HasPrefix(messagesJSON(t, cached.body), want) {
			t.Fatalf("%s: plain form changed: %s", model, messagesJSON(t, cached.body))
		}
	}
}

func TestCacheControlSettings(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		name   string
		policy providers.CacheControlPolicy
		model  string
		want   bool
	}{
		{"forced on for a GPT model", providers.CacheControlPolicy{Force: &yes}, "gpt-6-luna", true},
		{"forced off for a Claude model", providers.CacheControlPolicy{Force: &no}, "anthropic/claude-opus-5-5", false},
		{"model on under provider off", providers.CacheControlPolicy{Force: &no, Models: map[string]bool{"gemini-2.5-pro": true}}, "gemini-2.5-pro", true},
		{"model off under auto", providers.CacheControlPolicy{Models: map[string]bool{"claude-opus-5-5": false}}, "claude-opus-5-5", false},
	}
	for _, c := range cases {
		got := capture(t, Options{CacheControl: c.policy}, toolLoop(c.model, on5m))
		if has := bytes.Contains(got.body, []byte("cache_control")); has != c.want {
			t.Fatalf("%s: cache_control sent = %v: %s", c.name, has, got.body)
		}
		if a := New(Options{CacheControl: c.policy, Model: c.model}); a.CacheBreakpointsFor("") != c.want ||
			providers.SendsCacheBreakpoints(a, c.model) != c.want {
			t.Fatalf("%s: CacheBreakpointsFor disagrees", c.name)
		}
	}
}

// Caching off (DISABLE_PROMPT_CACHING) and the one-prompt helpers
// (Request.Cache zero) send no breakpoint, even for a Claude model.
func TestCacheControlOffAndHelpers(t *testing.T) {
	yes := true
	got := capture(t, Options{CacheControl: providers.CacheControlPolicy{Force: &yes}}, providers.Request{
		Model: "claude-haiku-4-5", System: "Name the session.",
		Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{text("hello")}}},
	})
	if bytes.Contains(got.body, []byte("cache_control")) || bytes.Contains(got.body, []byte("prompt_cache_key")) {
		t.Fatalf("helper request carries cache fields: %s", got.body)
	}
	if m := messagesJSON(t, got.body); m != `[{"role":"system","content":"Name the session."},{"role":"user","content":"hello"}]` {
		t.Fatalf("helper messages %s", m)
	}
}

func TestCacheControlOneHourAndBetas(t *testing.T) {
	t.Setenv(providers.EnvCachePinPrevious, "")
	got := capture(t, Options{}, toolLoop("claude-opus-5-5", providers.PromptCache{On: true, TTL: providers.CacheTTL1h}))
	if n := bytes.Count(got.body, []byte(`"cache_control":{"type":"ephemeral","ttl":"1h"}`)); n != 3 {
		t.Fatalf("one-hour breakpoints = %d: %s", n, got.body)
	}
	if b := got.header.Get("anthropic-beta"); b != providers.BetaExtendedCacheTTL {
		t.Fatalf("beta = %q", b)
	}
	// Messages at five minutes under one-hour system breakpoints.
	got = capture(t, Options{}, toolLoop("claude-opus-5-5", providers.PromptCache{On: true, TTL: providers.CacheTTL1h, MessagesTTL: providers.CacheTTL5m}))
	if n := bytes.Count(got.body, []byte(`"ttl":"1h"`)); n != 2 {
		t.Fatalf("system one-hour breakpoints = %d: %s", n, got.body)
	}
	// CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS: ttl still written, no
	// header, one message breakpoint.
	got = capture(t, Options{Header: http.Header{"Anthropic-Beta": {"custom-1"}}}, toolLoop("claude-opus-5-5", providers.PromptCache{On: true, TTL: providers.CacheTTL1h, NoBetas: true}))
	if n := bytes.Count(got.body, []byte(`"cache_control"`)); n != 3 {
		t.Fatalf("no betas: breakpoints = %d: %s", n, got.body)
	}
	if b := got.header.Get("anthropic-beta"); b != "custom-1" {
		t.Fatalf("no betas: beta = %q", b)
	}
	got = capture(t, Options{Header: http.Header{"Anthropic-Beta": {"custom-1"}}}, toolLoop("claude-opus-5-5", providers.PromptCache{On: true, TTL: providers.CacheTTL1h}))
	if b := got.header.Get("anthropic-beta"); b != "custom-1,"+providers.BetaExtendedCacheTTL {
		t.Fatalf("configured beta kept: %q", b)
	}
}

// One message breakpoint, as the Anthropic adapter and Claude Code since
// 2.1.339 (parity harness, 2026-12-09; 2.1.358 live, captures/
// cc-2.1.358/flags/cache-pin.txt); the message before the last is marked
// too only under SXH_CACHE_PIN_PREVIOUS (Claude Code's server flag
// tengu_basalt_spur), and never without the betas.
func TestCacheControlPinSwitch(t *testing.T) {
	const pinned = `"arguments":"{\"command\":\"ls\"}"},"cache_control":{"type":"ephemeral"}}]}`
	marks := func(cache providers.PromptCache) (int, bool) {
		m := messagesJSON(t, capture(t, Options{}, toolLoop("claude-opus-5-5", cache)).body)
		return strings.Count(m, "cache_control"), strings.Contains(m, pinned)
	}
	t.Setenv(providers.EnvCachePinPrevious, "")
	if n, pin := marks(on5m); n != 3 || pin {
		t.Errorf("default: %d breakpoints, previous message marked %v; want 3 (two system, the last message), false", n, pin)
	}
	t.Setenv(providers.EnvCachePinPrevious, "1")
	if n, pin := marks(on5m); n != 4 || !pin {
		t.Errorf("switch on: %d breakpoints, previous message marked %v; want 4, true", n, pin)
	}
	if n, pin := marks(providers.PromptCache{On: true, NoBetas: true}); n != 3 || pin {
		t.Errorf("switch on, no betas: %d breakpoints, previous message marked %v; want 3, false", n, pin)
	}
	// Skip write: its one message breakpoint and no other.
	if n, _ := marks(providers.PromptCache{On: true, SkipWrite: true}); n != 3 {
		t.Errorf("switch on, skip write: %d breakpoints, want 3", n)
	}
}

// A fork nobody continues from (compaction, /btw) has one breakpoint, on
// the message before the last.
func TestCacheControlSkipWrite(t *testing.T) {
	req := toolLoop("claude-opus-5-5", providers.PromptCache{On: true, SkipWrite: true})
	req.Messages = append(req.Messages, providers.Message{Role: providers.RoleUser, Blocks: []providers.ContentBlock{text("Summarize.")}})
	got := capture(t, Options{}, req)
	m := messagesJSON(t, got.body)
	if !strings.HasSuffix(m, `{"role":"tool","content":[{"type":"text","text":"a.txt","cache_control":{"type":"ephemeral"}}],"tool_call_id":"c1"},{"role":"user","content":"Summarize."}]`) ||
		strings.Count(m, "cache_control") != 3 {
		t.Fatalf("skip write: %s", m)
	}
}

// A caller that places its own breakpoints (the auto mode classifier)
// gets exactly those, on its text parts.
func TestCacheControlCallerBreakpoints(t *testing.T) {
	got := capture(t, Options{}, providers.Request{
		Model: "claude-opus-5-5", System: "Classify.", Cache: on5m,
		SystemBlocks: []providers.SystemBlock{{Text: "Classify.", Cache: true}},
		Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{
			text("<transcript>\n"), providers.TextBlock{Text: "entry\n", CacheBreakpoint: true}, text("</transcript>\n"),
			providers.TextBlock{Text: "action", CacheBreakpoint: true},
		}}},
	})
	want := `[{"role":"system","content":[{"type":"text","text":"Classify.","cache_control":{"type":"ephemeral"}}]},` +
		`{"role":"user","content":[{"type":"text","text":"\u003ctranscript\u003e\n"},{"type":"text","text":"entry\n","cache_control":{"type":"ephemeral"}},{"type":"text","text":"\u003c/transcript\u003e\n"},{"type":"text","text":"action","cache_control":{"type":"ephemeral"}}]}]`
	if m := messagesJSON(t, got.body); m != want {
		t.Fatalf("got  %s\nwant %s", m, want)
	}
}

// A message keeps its form when the breakpoint moves on: what was the
// last message in one request is the same bytes, without its mark, in
// the next (the cached prefix does not change).
func TestCacheControlStablePrefix(t *testing.T) {
	t.Setenv(providers.EnvCachePinPrevious, "")
	first := toolLoop("claude-opus-5-5", on5m)
	next := first
	next.Messages = append(append([]providers.Message(nil), first.Messages...),
		providers.Message{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{text("Done.")}},
		providers.Message{Role: providers.RoleUser, Blocks: []providers.ContentBlock{text("thanks")}})
	strip := func(s string) string {
		s = strings.ReplaceAll(s, `,"cache_control":{"type":"ephemeral"}`, "")
		// A marked string becomes one text part: compare the text.
		return s
	}
	a := messagesJSON(t, capture(t, Options{}, first).body)
	b := messagesJSON(t, capture(t, Options{}, next).body)
	// The user message of two blocks is parts in both.
	if !strings.Contains(b, `{"role":"user","content":[{"type":"text","text":"list"},{"type":"text","text":"`+reminderEnv+`"}]}`) {
		t.Fatalf("multi-block user message: %s", b)
	}
	pa, pb := strip(a), strip(b)
	pa = strings.Replace(pa, `"content":[{"type":"text","text":"a.txt"}]`, `"content":"a.txt"`, 1)
	if !strings.HasPrefix(pb, strings.TrimSuffix(pa, "]")) {
		t.Fatalf("prefix changed:\n%s\n%s", pa, pb)
	}
	// The second request marks the new last message (and no longer the
	// one before it: TestCacheControlPinSwitch).
	if !strings.HasSuffix(b, `{"role":"assistant","content":"Done."},{"role":"user","content":[{"type":"text","text":"thanks","cache_control":{"type":"ephemeral"}}]}]`) {
		t.Fatalf("turn N+1: %s", b)
	}
}

// Images of a tool result travel in a user message after the results:
// the breakpoint goes on its last part.
func TestCacheControlMediaResult(t *testing.T) {
	t.Setenv(providers.EnvCachePinPrevious, "")
	req := toolLoop("claude-opus-5-5", on5m)
	req.Messages[3] = providers.Message{Role: providers.RoleTool, Blocks: []providers.ContentBlock{providers.ToolResultBlock{
		CallID: "c1", Content: "shot", Parts: []providers.ResultPart{{Type: "image", MediaType: "image/png", Data: "AAAA"}},
	}}}
	m := messagesJSON(t, capture(t, Options{}, req).body)
	if !strings.HasSuffix(m, `{"image_url":{"url":"data:image/png;base64,AAAA"},"type":"image_url","cache_control":{"type":"ephemeral"}}]}]`) &&
		!strings.HasSuffix(m, `{"cache_control":{"type":"ephemeral"},"image_url":{"url":"data:image/png;base64,AAAA"},"type":"image_url"}]}]`) {
		t.Fatalf("media: %s", m)
	}
	if strings.Count(m, "cache_control") != 3 {
		t.Fatalf("media breakpoints: %s", m)
	}
}

func TestPromptCacheKey(t *testing.T) {
	yes, no := true, false
	key := providers.PromptCache{On: true, Key: "ses_0123456789abcdef01234567"}
	cases := []struct {
		name, base string
		force      *bool
		retention  string
		want       string
	}{
		{"auto on OpenAI", "https://api.openai.com/v1", nil, "", `"prompt_cache_key":"ses_0123456789abcdef01234567"`},
		{"auto on Azure with retention", "https://acme.openai.azure.com/openai/v1", nil, "24h", `"prompt_cache_key":"ses_0123456789abcdef01234567","prompt_cache_retention":"24h"`},
		{"auto on OpenRouter", "https://openrouter.ai/api/v1", nil, "", `"prompt_cache_key":"ses_0123456789abcdef01234567"`},
		{"auto on a gateway", "http://localhost:4000/v1", nil, "in_memory", ""},
		{"forced on a gateway", "http://localhost:4000/v1", &yes, "in_memory", `"prompt_cache_key":"ses_0123456789abcdef01234567","prompt_cache_retention":"in_memory"`},
		{"forced off on OpenAI", "https://api.openai.com/v1", &no, "24h", ""},
	}
	for _, c := range cases {
		got := capture(t, Options{BaseURL: c.base, PromptCacheKey: c.force, PromptCacheRetention: c.retention}, providers.Request{
			Model: "gpt-6-luna", Cache: key,
			Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{text("hi")}}},
		})
		has := bytes.Contains(got.body, []byte("prompt_cache"))
		if c.want == "" && has || c.want != "" && !bytes.Contains(got.body, []byte(c.want)) {
			t.Fatalf("%s: %s", c.name, got.body)
		}
	}
	// No key (helpers, caching off): nothing, even when forced.
	got := capture(t, Options{PromptCacheKey: &yes, PromptCacheRetention: "24h"}, userReq(""))
	if bytes.Contains(got.body, []byte("prompt_cache")) {
		t.Fatalf("keyless request: %s", got.body)
	}
}

func TestGatewayCacheUsage(t *testing.T) {
	cases := []struct {
		name  string
		usage string
		want  providers.Usage
	}{
		{"OpenAI", `{"prompt_tokens":2000,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":1536}}`,
			providers.Usage{InputTokens: 464, OutputTokens: 5, CacheReadTokens: 1536}},
		{"OpenAI explicit writes", `{"prompt_tokens":3000,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":1000,"cache_write_tokens":1500}}`,
			providers.Usage{InputTokens: 500, OutputTokens: 5, CacheReadTokens: 1000, CacheWriteTokens: 1500}},
		{"OpenRouter", `{"prompt_tokens":194,"completion_tokens":2,"prompt_tokens_details":{"cached_tokens":0,"cache_write_tokens":100,"audio_tokens":0},"cost":0.95}`,
			providers.Usage{InputTokens: 94, OutputTokens: 2, CacheWriteTokens: 100}},
		{"LiteLLM Anthropic", `{"prompt_tokens":5010,"completion_tokens":7,"cache_creation_input_tokens":3000,"cache_read_input_tokens":2000,` +
			`"prompt_tokens_details":{"cached_tokens":2000,"cache_write_tokens":3000,"cache_creation_tokens":3000,"cache_creation_token_details":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":3000}}}`,
			providers.Usage{InputTokens: 10, OutputTokens: 7, CacheReadTokens: 2000, CacheWriteTokens: 3000, CacheWrite1hTokens: 3000}},
		{"Anthropic names only", `{"prompt_tokens":1100,"completion_tokens":1,"cache_creation_input_tokens":600,"cache_read_input_tokens":400,"cache_creation":{"ephemeral_1h_input_tokens":0}}`,
			providers.Usage{InputTokens: 100, OutputTokens: 1, CacheReadTokens: 400, CacheWriteTokens: 600}},
		{"older LiteLLM", `{"prompt_tokens":900,"completion_tokens":1,"prompt_tokens_details":{"cached_tokens":300,"cache_creation_tokens":500}}`,
			providers.Usage{InputTokens: 100, OutputTokens: 1, CacheReadTokens: 300, CacheWriteTokens: 500}},
		{"DeepSeek", `{"prompt_tokens":800,"completion_tokens":3,"prompt_cache_hit_tokens":640,"prompt_cache_miss_tokens":160}`,
			providers.Usage{InputTokens: 160, OutputTokens: 3, CacheReadTokens: 640}},
		{"figures past the total", `{"prompt_tokens":100,"completion_tokens":1,"prompt_tokens_details":{"cached_tokens":80,"cache_write_tokens":90}}`,
			providers.Usage{InputTokens: 0, OutputTokens: 1, CacheReadTokens: 80, CacheWriteTokens: 20}},
	}
	for _, c := range cases {
		var u chunkUsage
		if err := json.Unmarshal([]byte(c.usage), &u); err != nil {
			t.Fatal(err)
		}
		if got := *u.neutral(); got != c.want {
			t.Fatalf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// Without caching, a prompt its caller cut for its own breakpoints is
// sent as the one text it was cut from.
func TestCallerBlocksWithoutCaching(t *testing.T) {
	got := capture(t, Options{}, providers.Request{
		Model: "claude-opus-5-5",
		Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{
			text("<transcript>\n"), providers.TextBlock{Text: "entry\n", CacheBreakpoint: true}, text("</transcript>\n"),
		}}},
	})
	if m := messagesJSON(t, got.body); m != `[{"role":"user","content":"\u003ctranscript\u003e\nentry\n\u003c/transcript\u003e\n"}]` {
		t.Fatalf("got %s", m)
	}
}
