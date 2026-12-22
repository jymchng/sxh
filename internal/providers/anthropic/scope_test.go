package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// CACHE-18..21: the global cache scope and MCP tools (Claude Code
// 2.1.337's skipGlobalCacheForSystemPrompt, scopeRefused).

// mcpConversation is a first-party main-conversation request whose tools
// hold the given names.
func mcpConversation(names ...string) providers.Request {
	r := conversation(on5m, user("Run it."), system(environment))
	r.Tools = nil
	for _, n := range names {
		r.Tools = append(r.Tools, providers.ToolDef{Name: n})
	}
	return r
}

// CACHE-18: a first-party request that sends MCP tools inline goes as the
// identity line and the rest, both with plain breakpoints (Claude Code's
// "tool_based" layout); the betas stay. With only built-in tools (the
// MCP tools deferred behind ToolSearch) the global scope stays, and the
// tools end with DeferredToolPlaceholder (defer.go).
func TestFirstPartyScopeWithMCPTools(t *testing.T) {
	t.Setenv("_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL", "1")
	cases := []struct {
		name  string
		tools []string
		want  string
	}{{
		name:  "mcp tools inline",
		tools: []string{"Bash", "Read", "mcp__linkedin__search_people"},
		want: `beta prompt-caching-scope-2026-01-05
beta cache-diagnosis-2026-04-07
system "You are sxh, an autonomous" ephemeral
system "Stay inside the workspace." ephemeral
tools 4, 0 with cache_control
msg 0 user string "Run it."
msg 1 system text "# Environment" ephemeral
`,
	}, {
		name:  "mcp tools deferred",
		tools: []string{"Bash", "Read", "ToolSearch"},
		want: `beta prompt-caching-scope-2026-01-05
beta cache-diagnosis-2026-04-07
system "You are sxh, an autonomous" -
system "Stay inside the workspace." ephemeral scope global
system "Available tools: Bash, Rea" ephemeral
tools 4, 0 with cache_control
msg 0 user string "Run it."
msg 1 system text "# Environment" ephemeral
`,
	}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := capture(t, mcpConversation(c.tools...)); got != c.want {
				t.Fatalf("skeleton:\n%s\nwant:\n%s", got, c.want)
			}
		})
	}
}

// The API's answer to a global-scope block after narrower content (the
// owner's report on v0.1.38).
const scopeRefusal = `{"type":"error","error":{"type":"invalid_request_error","message":"` +
	"`cache_control.scope: \\\"global\\\"` is only valid when every preceding block is also globally scoped. " +
	"A block with `scope: \\\"global\\\"` was found after content with a narrower cache scope. " +
	"Note that tool definitions render before `system` blocks, so `scope: \\\"global\\\"` on `system[0]` is not a true prefix when tools are present. " +
	"Remove `scope: \\\"global\\\"` from the non-prefix block, or ensure all preceding content also uses `scope: \\\"global\\\"`." + `"}}`

// refusingServer answers every request carrying a global scope (or, with
// rejectBeta, the prompt-caching-scope beta) with an HTTP 400, and the
// others with a stream. It records the skeleton of every request.
func refusingServer(t *testing.T, rejectBeta bool) (*httptest.Server, *[]string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		beta := r.Header.Get("anthropic-beta")
		mu.Lock()
		seen = append(seen, skeleton(body, beta))
		mu.Unlock()
		switch {
		case rejectBeta && strings.Contains(beta, betaPromptCachingScope):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"Unexpected value(s) `+"`"+betaPromptCachingScope+"`"+` for the `+"`anthropic-beta`"+` header. Please consult our documentation at docs.anthropic.com or try again without the header."}}`)
		case !rejectBeta && strings.Contains(string(raw), `"scope":"global"`):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, scopeRefusal)
		default:
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, okSSE)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

func drain(t *testing.T, a *Adapter, req providers.Request) error {
	t.Helper()
	stream, err := a.CreateResponse(context.Background(), req)
	if err != nil {
		return err
	}
	defer stream.Close()
	for {
		if _, err := stream.Next(context.Background()); err != nil {
			if errors.Is(err, providers.ErrStreamClosed) {
				return nil
			}
			return err
		}
	}
}

// CACHE-19, CACHE-20: the API refuses the global scope (the HTTP 400 of
// the owner's report). The turn succeeds: the request is sent again once,
// with the same blocks and plain breakpoints, and the scope stays off for
// the provider's later requests (Claude Code's scopeRefused).
func TestScopeRefusedRetry(t *testing.T) {
	t.Setenv("_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL", "1")
	srv, seen := refusingServer(t, false)
	a := New(Options{BaseURL: srv.URL, Model: "claude-test", Client: srv.Client()})
	req := mcpConversation("Bash", "Read")
	if err := drain(t, a, req); err != nil {
		t.Fatalf("turn failed: %v", err)
	}
	if err := drain(t, a, req); err != nil {
		t.Fatalf("second turn failed: %v", err)
	}
	unscoped := `beta prompt-caching-scope-2026-01-05
beta cache-diagnosis-2026-04-07
system "You are sxh, an autonomous" -
system "Stay inside the workspace." ephemeral
system "Available tools: Bash, Rea" ephemeral
tools 3, 0 with cache_control
msg 0 user string "Run it."
msg 1 system text "# Environment" ephemeral
`
	if len(*seen) != 3 {
		t.Fatalf("requests = %d, want 3 (refused, retry, next turn):\n%s", len(*seen), strings.Join(*seen, "\n"))
	}
	if !strings.Contains((*seen)[0], "scope global") {
		t.Fatalf("first request without the global scope:\n%s", (*seen)[0])
	}
	for i, got := range (*seen)[1:] {
		if got != unscoped {
			t.Fatalf("request %d:\n%s\nwant:\n%s", i+2, got, unscoped)
		}
	}
}

// A refusal of the prompt-caching-scope beta itself drops the beta and
// the scope, and the request is sent again once.
func TestScopeBetaRefusedRetry(t *testing.T) {
	t.Setenv("_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL", "1")
	srv, seen := refusingServer(t, true)
	a := New(Options{BaseURL: srv.URL, Model: "claude-test", Client: srv.Client()})
	if err := drain(t, a, mcpConversation("Bash", "Read")); err != nil {
		t.Fatalf("turn failed: %v", err)
	}
	if len(*seen) != 2 {
		t.Fatalf("requests = %d, want 2", len(*seen))
	}
	if got := (*seen)[1]; strings.Contains(got, "scope global") || strings.Contains(got, betaPromptCachingScope) {
		t.Fatalf("retry still scoped:\n%s", got)
	}
}

// Other recognised HTTP 400s are not retried (an unrecognised one gets
// the blind heals, blindHeal), and the refusal retry happens once:
// a second refusal is the turn's error.
func TestScopeRefusalOtherErrors(t *testing.T) {
	t.Setenv("_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL", "1")
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		if n == 1 {
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low to access the Anthropic API."}}`)
			return
		}
		_, _ = io.WriteString(w, scopeRefusal)
	}))
	t.Cleanup(srv.Close)
	a := New(Options{BaseURL: srv.URL, Model: "claude-test", Client: srv.Client()})
	if err := drain(t, a, mcpConversation("Bash")); err == nil || n != 1 {
		t.Fatalf("other 400: err %v after %d requests, want an error after 1", err, n)
	}
	n = 1
	if err := drain(t, a, mcpConversation("Bash")); err == nil || n != 3 {
		t.Fatalf("repeated refusal: err %v after %d requests, want an error after one retry", err, n-1)
	}
}

// CACHE-21: off the first party nothing changes: no scope, no retry.
func TestScopeNotFirstParty(t *testing.T) {
	got := capture(t, mcpConversation("Bash", "mcp__linkedin__search_people"))
	if strings.Contains(got, "scope") || strings.Contains(got, betaPromptCachingScope) {
		t.Fatalf("scope off the first party:\n%s", got)
	}
}

// A persistent 400 that names nothing is sent four times, as Claude
// Code 2.1.351 does (parity harness errors/invalid, 2026-12-17): the same
// request again, then without context_management, thinking-token-count
// and the display, then with experimental betas off.
func TestBlindHeal400(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		seen = append(seen, r.Header.Get("anthropic-beta")+"|"+string(b))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"messages: text content blocks must be non-empty"}}`)
	}))
	t.Cleanup(srv.Close)
	a := New(Options{BaseURL: srv.URL, Model: "claude-opus-5-5", Client: srv.Client()})
	if err := drain(t, a, mcpConversation("Bash")); err == nil {
		t.Fatal("want the 400 as the error")
	}
	if len(seen) != 4 {
		t.Fatalf("requests = %d, want 4", len(seen))
	}
	if seen[1] != seen[0] {
		t.Fatalf("second attempt differs:\n%s\n%s", seen[0][:300], seen[1][:300])
	}
	betas := func(i int) string { return strings.SplitN(seen[i], "|", 2)[0] }
	body := func(i int) string { return strings.SplitN(seen[i], "|", 2)[1] }
	if b := betas(2); strings.Contains(b, betaThinkingTokenCount) || strings.Contains(b, betaContextManagement) || strings.Contains(body(2), "context_management") {
		t.Fatalf("third attempt: %s", seen[2][:400])
	}
	for _, b := range strings.Split(betas(3), ",") {
		if b != betaClaudeCode && b != betaInterleavedThinking && b != betaEffort {
			t.Fatalf("fourth attempt betas = %s: only claude-code, interleaved-thinking and effort stay", betas(3))
		}
	}
	if strings.Contains(body(3), `"role":"system"`) {
		t.Fatalf("fourth attempt keeps a mid-conversation system message: %s", body(3))
	}
}

// The last attempt of a blind heal declares every deferred tool in full,
// without ToolSearch and the placeholder, sorted by name, and ends the
// notices before the prompt with the inlined-tools note, as Claude Code
// 2.1.351 does (parity harness errors/invalid, 2026-12-17).
func TestBlindHealInlinesDeferredTools(t *testing.T) {
	var bodies []anthropicRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b anthropicRequest
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &b)
		bodies = append(bodies, b)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"messages: text content blocks must be non-empty"}}`)
	}))
	t.Cleanup(srv.Close)
	a := New(Options{BaseURL: srv.URL, Model: "claude-opus-5-5", Client: srv.Client()})
	req := mcpConversation("Bash", "Read", "ToolSearch", "Write")
	req.DeferredTools = []providers.ToolDef{{Name: "WebFetch", Description: "Fetches."}, {Name: "CronCreate", Description: "Cron."}}
	req.Messages = append([]providers.Message{{Role: providers.RoleSystem, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "# Environment"}}}}, req.Messages...)
	if err := drain(t, a, req); err == nil {
		t.Fatal("want the 400 as the error")
	}
	names := func(b anthropicRequest) string {
		var out []string
		for _, t := range b.Tools {
			out = append(out, t.Name)
		}
		return strings.Join(out, ",")
	}
	if len(bodies) != 4 {
		t.Fatalf("requests = %d", len(bodies))
	}
	if got := names(bodies[2]); got != "Bash,Read,ToolSearch,DeferredToolPlaceholder,Write" {
		t.Fatalf("third attempt tools = %s", got)
	}
	if got := names(bodies[3]); got != "Bash,CronCreate,Read,WebFetch,Write" {
		t.Fatalf("last attempt tools = %s", got)
	}
	var texts []string
	for _, m := range bodies[3].Messages {
		if m.Role == "system" {
			t.Fatalf("last attempt keeps a system message: %+v", m)
		}
		for _, c := range m.Content {
			texts = append(texts, c.Text)
		}
	}
	joined := strings.Join(texts, "\n|")
	if !strings.Contains(joined, "<system-reminder>\n"+InlinedToolsNote+"\n</system-reminder>") {
		t.Fatalf("last attempt: no note reminder in %q", joined)
	}
	for _, b := range bodies[:3] {
		for _, m := range b.Messages {
			for _, c := range m.Content {
				if strings.Contains(c.Text, InlinedToolsNote) {
					t.Fatal("the note before the last attempt")
				}
			}
		}
	}
}

// In a later turn the inlined-tools note of the last attempt is the
// block before that turn's prompt (Claude Code 2.1.353, parity run
// sdk353/failed: messages[2].content = [note, prompt]); sxh put it with
// the first message's notices.
func TestBlindHealNoteGoesBeforeTheLastPrompt(t *testing.T) {
	var bodies []anthropicRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b anthropicRequest
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &b)
		bodies = append(bodies, b)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"messages: something is wrong"}}`)
	}))
	t.Cleanup(srv.Close)
	a := New(Options{BaseURL: srv.URL, Model: "claude-opus-5-5", Client: srv.Client()})
	req := mcpConversation("Bash", "Read", "ToolSearch", "Write")
	req.DeferredTools = []providers.ToolDef{{Name: "WebFetch", Description: "Fetches."}}
	req.Messages = append(req.Messages,
		providers.Message{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "Done."}}},
		providers.Message{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "Run it again."}}})
	if err := drain(t, a, req); err == nil {
		t.Fatal("want the 400 as the error")
	}
	if len(bodies) != 4 {
		t.Fatalf("requests = %d", len(bodies))
	}
	msgs := bodies[3].Messages
	lastMsg := msgs[len(msgs)-1]
	if len(lastMsg.Content) != 2 || lastMsg.Content[0].Text != "<system-reminder>\n"+InlinedToolsNote+"\n</system-reminder>\n" || lastMsg.Content[1].Text != "Run it again." {
		t.Fatalf("last message = %+v", lastMsg.Content)
	}
	for _, c := range msgs[0].Content {
		if strings.Contains(c.Text, InlinedToolsNote) {
			t.Fatal("the note is with the first message's notices")
		}
	}
}
