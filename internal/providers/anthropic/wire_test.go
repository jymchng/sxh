package anthropic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
)

// captureBetas reads the anthropic-beta header of the n-th request of a
// redacted Claude Code capture (docs/cc-parity/captures/prompt-caching).
func captureBetas(t *testing.T, file string, n int) (url, betas string) {
	t.Helper()
	raw, err := os.ReadFile("../../../docs/cc-parity/captures/prompt-caching/" + file)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(raw), "\n")
	seen := 0
	for i, l := range lines {
		if !strings.HasPrefix(l, "anthropic-beta: ") {
			continue
		}
		if seen == n {
			return strings.TrimPrefix(lines[i-1], "POST "), strings.ReplaceAll(strings.TrimPrefix(l, "anthropic-beta: "), ", ", ",")
		}
		seen++
	}
	t.Fatalf("%s: no request %d", file, n)
	return "", ""
}

// without drops names from a comma-separated beta list.
func without(betas string, names ...string) string {
	var out []string
next:
	for _, b := range strings.Split(betas, ",") {
		for _, n := range names {
			if b == n {
				continue next
			}
		}
		out = append(out, b)
	}
	return strings.Join(out, ",")
}

// as339 turns a 2.1.337 capture's beta list into the one 2.1.340 to
// 2.1.346 send with default flags (parity harness, 2026-12-09; probes
// 2026-12-13): no inline-tools or advisor-tool, per-turn-control before
// mid-conversation-tool-changes, and (2.1.346) on the first party
// mid-conversation-system-clear-at between them. 2.1.351 sends
// mid-conversation-system-clear-at to api.anthropic.com only, not to a
// base URL taken as first party (probe 2026-12-17;
// TestAnthropicHostBetaOrder), so the wire tests pass firstParty false.
func as339(betas string, firstParty bool) string {
	var out []string
	for _, b := range strings.Split(without(betas, betaInlineTools, "advisor-tool-2026-03-01"), ",") {
		if b == betaMidConvToolChanges {
			out = append(out, betaPerTurnControl)
			if firstParty {
				out = append(out, betaMidConvSystemClear)
			}
			out = append(out, b)
			continue
		}
		out = append(out, b)
	}
	return strings.Join(out, ",")
}

// wireOf sends req and returns the request URL, the beta header and
// the body.
func wireOf(t *testing.T, model string, req providers.Request) (url, betas string, body map[string]any) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		url, betas = r.URL.RequestURI(), r.Header.Get("anthropic-beta")
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, okSSE)
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, Model: model, Client: srv.Client()})
	if err := drain(t, a, req); err != nil {
		t.Fatal(err)
	}
	return url, betas, body
}

// mainCall is a main conversation call with deferred tools, thinking
// and the default effort.
func mainCall() providers.Request {
	return providers.Request{
		Messages:       []providers.Message{user("Say hi in three words.")},
		Tools:          []providers.ToolDef{{Name: "Bash"}, {Name: "ToolSearch"}, {Name: "Read"}},
		Thinking:       providers.ThinkingAdaptive,
		ThinkingAlways: true,
	}
}

// WIRE-01: the request URL, the beta header and thinking.display of
// each call kind are those of Claude Code 2.1.337's captured requests
// (unchanged in 2.1.339). afk-mode and fallback-credit, which go with
// Anthropic's server classifier and claude.ai credits, are never sent.
func TestWireShapeMatchesClaudeCode(t *testing.T) {
	// A model whose calls carry per-turn-control and whose default
	// effort is high (claude-opus-4-8's have no per-turn-control in
	// Claude Code 2.1.351: providers.PerTurnControl).
	const model = "claude-fable-5-1"
	thinking := func(body map[string]any) string {
		raw, _ := json.Marshal(body["thinking"])
		return string(raw)
	}

	t.Run("headless main call", func(t *testing.T) {
		wantURL, want := captureBetas(t, "main-turn.txt", 0)
		want = as339(want, false)
		url, betas, body := wireOf(t, model, mainCall())
		if url != wantURL || url != "/v1/messages?beta=true" {
			t.Fatalf("url %q, want %q", url, wantURL)
		}
		if betas != want {
			t.Fatalf("betas\n%s\nwant\n%s", betas, want)
		}
		if got := thinking(body); got != `{"display":"omitted","type":"adaptive"}` {
			t.Fatalf("thinking %s", got)
		}
		if oc, _ := body["output_config"].(map[string]any); oc["effort"] != "high" {
			t.Fatalf("output_config %v", body["output_config"])
		}
	})

	t.Run("one-hour cache", func(t *testing.T) {
		_, want := captureBetas(t, "one-hour.txt", 0)
		want = as339(want, false)
		req := mainCall()
		req.Cache = providers.PromptCache{On: true, TTL: providers.CacheTTL1h}
		if _, betas, _ := wireOf(t, model, req); betas != want {
			t.Fatalf("betas\n%s\nwant\n%s", betas, want)
		}
	})

	t.Run("interactive main call", func(t *testing.T) {
		// interactive.txt: the first request with dangerous-tool-use.
		var want string
		for i := 0; i < 8; i++ {
			if _, b := captureBetas(t, "interactive.txt", i); strings.Contains(b, betaDangerousToolUse) {
				want = as339(without(b, "afk-mode-2026-01-31", "fallback-credit-2026-06-01"), false)
				break
			}
		}
		// The capture is of a session in auto mode (afk-mode).
		req := mainCall()
		req.Interactive, req.AutoMode = true, true
		_, betas, body := wireOf(t, model, req)
		if betas != want {
			t.Fatalf("betas\n%s\nwant\n%s", betas, want)
		}
		if got := thinking(body); got != `{"display":"updates","type":"adaptive"}` {
			t.Fatalf("thinking %s", got)
		}
		// Outside auto mode, and in a subagent's call, there is no
		// dangerous-tool-use (parity harness agentbg.tui, 2026-12-10).
		req.AutoMode = false
		if _, betas, _ := wireOf(t, model, req); betas != without(want, betaDangerousToolUse) {
			t.Fatalf("betas outside auto mode %s", betas)
		}
		req.AutoMode = true
		req.Subagent = true
		if _, betas, _ := wireOf(t, model, req); betas != without(want, betaDangerousToolUse) {
			t.Fatalf("subagent betas %s", betas)
		}
		// Under -p too (Claude Code 2.1.351, parity harness
		// bash/auto.stream-json, 2026-12-17).
		req.Subagent, req.Interactive = false, false
		if _, betas, _ := wireOf(t, model, req); !strings.Contains(betas, betaEffort+","+betaDangerousToolUse) {
			t.Fatalf("headless auto mode betas %s", betas)
		}
	})

	t.Run("interactive helper", func(t *testing.T) {
		// captures/prompts/006-title.json (a run without inline-tools and
		// advisor-tool): no thinking, no advanced-tool-use,
		// redact-thinking, structured outputs.
		raw, err := os.ReadFile("../../../docs/cc-parity/captures/prompts/006-title.json")
		if err != nil {
			t.Fatal(err)
		}
		var cap struct {
			Betas string `json:"anthropic-beta"`
		}
		if err := json.Unmarshal(raw, &cap); err != nil {
			t.Fatal(err)
		}
		req := providers.Request{
			Messages: []providers.Message{user("title this")}, Effort: providers.EffortHigh,
			Thinking: providers.ThinkingDisabled, Interactive: true,
			OutputSchema: json.RawMessage(`{"type":"object"}`),
		}
		_, betas, body := wireOf(t, model, req)
		if got := without(betas, betaPerTurnControl); got != cap.Betas {
			t.Fatalf("betas\n%s\nwant\n%s", got, cap.Betas)
		}
		if _, has := body["thinking"]; has {
			t.Fatalf("helper sent thinking: %v", body["thinking"])
		}
		// A headless helper has no redact-thinking (Claude Code lists it
		// in interactive sessions only).
		req.Interactive = false
		if _, betas, _ := wireOf(t, model, req); strings.Contains(betas, betaRedactThinking) {
			t.Fatalf("headless helper betas %s", betas)
		}
	})

	t.Run("helper side query 2.1.351", func(t *testing.T) {
		// Parity harness plain.tui (Claude Code 2.1.351, 2026-12-17): the
		// title request has no claude-code beta, its prompt as an array
		// of blocks and an empty tools list.
		req := providers.Request{
			Messages: []providers.Message{user("title this")}, Effort: providers.EffortMedium,
			Thinking: providers.ThinkingDisabled, Interactive: true, Helper: true,
			OutputSchema: json.RawMessage(`{"type":"object"}`),
			System:       "You are sxh, a CLI for Claude.\nYou are naming a coding session.",
			SystemBlocks: []providers.SystemBlock{{Text: "You are sxh, a CLI for Claude.", Kind: providers.SystemIdentity}, {Text: "\n", Kind: providers.SystemGap}, {Text: "You are naming a coding session."}},
		}
		_, betas, body := wireOf(t, model, req)
		if want := "interleaved-thinking-2025-05-14,redact-thinking-2026-02-12,context-management-2025-06-27,per-turn-control-2026-07-01,mid-conversation-tool-changes-2026-07-01,thinking-token-count-2026-05-13,effort-2025-11-24,structured-outputs-2025-12-15"; betas != want {
			t.Fatalf("betas\n%s\nwant\n%s", betas, want)
		}
		// The identity line and the prompt, two blocks without breakpoints.
		if sys, _ := json.Marshal(body["system"]); string(sys) != `[{"text":"You are sxh, a CLI for Claude.","type":"text"},{"text":"You are naming a coding session.","type":"text"}]` {
			t.Fatalf("system = %s", sys)
		}
		if tools, ok := body["tools"].([]any); !ok || len(tools) != 0 {
			t.Fatalf("tools = %v", body["tools"])
		}
		msgs, _ := body["messages"].([]any)
		if m, _ := msgs[0].(map[string]any); m == nil {
			t.Fatal("no message")
		} else if _, isArray := m["content"].([]any); !isArray {
			t.Fatalf("prompt content = %v", m["content"])
		}
	})

	t.Run("no experimental betas", func(t *testing.T) {
		t.Setenv("CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS", "1")
		_, want := captureBetas(t, "no-experimental-betas.txt", 0)
		req := mainCall()
		req.Interactive = true
		req.Cache = providers.PromptCache{On: true, TTL: providers.CacheTTL1h, NoBetas: true}
		_, betas, body := wireOf(t, model, req)
		if betas != want {
			t.Fatalf("betas\n%s\nwant\n%s", betas, want)
		}
		if got := thinking(body); got != `{"type":"adaptive"}` {
			t.Fatalf("thinking %s", got)
		}
	})

	t.Run("first party", func(t *testing.T) {
		t.Setenv("_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL", "1")
		_, want := captureBetas(t, "first-party.txt", 0)
		want = as339(want, false)
		if _, betas, _ := wireOf(t, model, mainCall()); betas != want {
			t.Fatalf("betas\n%s\nwant\n%s", betas, want)
		}
	})
}

// WIRE-02: a beta the endpoint refuses is dropped and the request sent
// again; thinking.display "updates" goes with its beta, and a refused
// display is left out.
func TestRefusedBetaIsDropped(t *testing.T) {
	var mu sync.Mutex
	var betas, displays []string
	refuseDisplay := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Thinking struct {
				Display string `json:"display"`
			} `json:"thinking"`
		}
		_ = json.Unmarshal(raw, &body)
		beta := r.Header.Get("anthropic-beta")
		mu.Lock()
		betas, displays = append(betas, beta), append(displays, body.Thinking.Display)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(beta, betaThinkingDisplayUpdates):
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"Unexpected value(s) `+"`"+betaThinkingDisplayUpdates+"`"+` for the `+"`anthropic-beta`"+` header."}}`)
		case refuseDisplay && body.Thinking.Display != "":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"thinking.display: Extra inputs are not permitted"}}`)
		default:
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, okSSE)
		}
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, Model: "claude-opus-4-8", Client: srv.Client()})
	req := mainCall()
	req.Interactive = true
	for i := 0; i < 2; i++ {
		if err := drain(t, a, req); err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
	}
	if len(betas) != 3 || !strings.Contains(betas[0], betaThinkingDisplayUpdates) ||
		strings.Contains(betas[1], betaThinkingDisplayUpdates) || strings.Contains(betas[2], betaThinkingDisplayUpdates) {
		t.Fatalf("betas: %q", betas)
	}
	if displays[0] != "updates" || displays[1] != "" || displays[2] != "" {
		t.Fatalf("displays: %q", displays)
	}
	// A refused display: one retry without it, then never again.
	refuseDisplay = true
	b := New(Options{BaseURL: srv.URL, Model: "claude-opus-4-8", Client: srv.Client()})
	betas, displays = nil, nil
	head := mainCall()
	for i := 0; i < 2; i++ {
		if err := drain(t, b, head); err != nil {
			t.Fatalf("headless request %d: %v", i, err)
		}
	}
	if len(displays) != 3 || displays[0] != "omitted" || displays[1] != "" || displays[2] != "" {
		t.Fatalf("refused display: %q", displays)
	}
}

// EFFORT-01: with thinking off, claude-opus-5 gets no effort above
// "high" (Claude Code's thinking_disabled_effort_cap); other models
// keep theirs.
func TestEffortClampedWithoutThinking(t *testing.T) {
	for _, c := range []struct{ model, effort, want string }{
		{"claude-opus-5", "max", "high"},
		{"claude-opus-5-20261101", "xhigh", "high"},
		{"claude-opus-5", "medium", "medium"},
		{"claude-opus-4-8", "max", "max"},
	} {
		req := userReq(c.effort)
		req.Thinking = providers.ThinkingDisabled
		_, _, body := wireOf(t, c.model, req)
		if oc, _ := body["output_config"].(map[string]any); oc["effort"] != c.want {
			t.Fatalf("%s %s: output_config %v", c.model, c.effort, body["output_config"])
		}
	}
}

// OWN-030, OWN-031, fact 16:36 and probes of 2026-12-13: what an auto
// mode main call, an LLM gateway and Claude Code's credential and beta
// variables add to the wire.
func TestAutoModeSafeguardsMetadataAndEnv(t *testing.T) {
	type wire struct {
		betas, auth, key string
		raw              string
		body             map[string]any
	}
	var got []wire
	refuse := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		x := wire{betas: r.Header.Get("anthropic-beta"), auth: r.Header.Get("Authorization"), key: r.Header.Get("x-api-key"), raw: string(raw)}
		_ = json.Unmarshal(raw, &x.body)
		got = append(got, x)
		if refuse != "" && strings.Contains(string(raw), `"safeguards"`) {
			w.WriteHeader(400)
			_, _ = io.WriteString(w, refuse)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, okSSE)
	}))
	defer srv.Close()
	env := map[string]string{}
	ctx := func() context.Context {
		e, _ := netx.NewEnvs(netx.Config{}, func(string) (string, bool) { return "", false }, nil).For([]netx.EnvLayer{{Label: "test", Values: env}})
		return netx.WithEnv(context.Background(), e)
	}
	send := func(a *Adapter, req providers.Request) wire {
		t.Helper()
		st, err := a.CreateResponse(ctx(), req)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		for {
			if _, err := st.Next(context.Background()); err != nil {
				break
			}
		}
		return got[len(got)-1]
	}
	auto := mainCall()
	auto.Interactive, auto.AutoMode = true, true
	auto.Safeguards = json.RawMessage(`{"v":1,"permission_mode":"auto"}`)
	auto.Metadata = &providers.Metadata{DeviceID: strings.Repeat("0f", 32), SessionID: "s-1", Entrypoint: "cli"}

	a := New(Options{BaseURL: srv.URL, Model: "claude-fable-5-1", APIKey: "sk-own", Client: srv.Client(), FromEnv: func(netx.Lookup) (providers.EnvConfig, error) {
		return providers.EnvConfig{APIKey: "sk-own"}, nil
	}})
	w := send(a, auto)
	if !strings.HasSuffix(w.betas, ","+betaDangerousToolUse+","+betaThinkingDisplayUpdates+","+betaAFKMode) {
		t.Errorf("auto mode betas = %s", w.betas)
	}
	if !strings.Contains(w.raw, `"context_management":{"edits":[{"type":"clear_thinking_20251015","keep":"all"}]},"safeguards":[{"type":"dangerous_tool_use","classifier_context":{"v":1,"permission_mode":"auto"}}],"output_config":`) {
		t.Errorf("safeguards not before output_config: %s", w.raw)
	}
	wantMeta := `"metadata":{"user_id":"{\"device_id\":\"` + strings.Repeat("0f", 32) + `\",\"account_uuid\":\"\",\"session_id\":\"s-1\",\"cc_entrypoint\":\"cli\"}"},"max_tokens":`
	if !strings.Contains(w.raw, wantMeta) {
		t.Errorf("metadata through a gateway: %s", w.raw)
	}
	// Not in auto mode, in a subagent, or without tools: neither.
	for name, mut := range map[string]func(*providers.Request){
		"default mode": func(r *providers.Request) { r.AutoMode = false },
		"subagent":     func(r *providers.Request) { r.Subagent = true },
		"no tools":     func(r *providers.Request) { r.Tools = nil },
		"no context":   func(r *providers.Request) { r.Safeguards = nil },
	} {
		r := auto
		mut(&r)
		if w := send(a, r); strings.Contains(w.betas, betaAFKMode) || w.body["safeguards"] != nil {
			t.Errorf("%s: afk-mode or safeguards sent: %s", name, w.betas)
		}
	}
	// Experimental betas off: neither.
	env["CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS"] = "1"
	if w := send(a, auto); strings.Contains(w.betas, betaAFKMode) || w.body["safeguards"] != nil {
		t.Errorf("experimental betas off: %s", w.betas)
	}
	delete(env, "CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS")

	// CLAUDE_CODE_ATTRIBUTION_HEADER=0 leaves cc_entrypoint out;
	// ANTHROPIC_BETAS go after context-management; the auth token is
	// not sent with a key of the provider's own.
	env["CLAUDE_CODE_ATTRIBUTION_HEADER"], env["ANTHROPIC_BETAS"], env["ANTHROPIC_AUTH_TOKEN"] = "0", "my-beta-1, other-2", "tok-1"
	w = send(a, auto)
	if strings.Contains(w.raw, "cc_entrypoint") || !strings.Contains(w.raw, `\"session_id\":\"s-1\"}"}`) {
		t.Errorf("attribution off: %s", w.raw)
	}
	if !strings.Contains(w.betas, betaContextManagement+",my-beta-1,other-2,"+betaPerTurnControl+","+betaMidConvToolChanges) {
		t.Errorf("ANTHROPIC_BETAS: %s", w.betas)
	}
	if w.auth != "" || w.key != "sk-own" {
		t.Errorf("a provider with its own key got the token: auth %q key %q", w.auth, w.key)
	}
	// The environment's key, or none: Bearer goes out (beside x-api-key).
	env["ANTHROPIC_API_KEY"] = "sk-env"
	b := New(Options{BaseURL: srv.URL, Model: "claude-opus-4-8", Client: srv.Client(), FromEnv: func(l netx.Lookup) (providers.EnvConfig, error) {
		k, _ := l("ANTHROPIC_API_KEY")
		return providers.EnvConfig{APIKey: k}, nil
	}})
	if w = send(b, auto); w.auth != "Bearer tok-1" || w.key != "sk-env" {
		t.Errorf("token with the environment's key: auth %q key %q", w.auth, w.key)
	}
	delete(env, "ANTHROPIC_API_KEY")
	if w = send(b, auto); w.auth != "Bearer tok-1" || w.key != "" {
		t.Errorf("token alone: auth %q key %q", w.auth, w.key)
	}

	// An endpoint that refuses the field gets the request again without
	// it, and no later request carries it.
	refuse = `{"type":"error","error":{"type":"invalid_request_error","message":"safeguards: Extra inputs are not permitted"}}`
	n := len(got)
	w = send(a, auto)
	if len(got) != n+2 || w.body["safeguards"] != nil || strings.Contains(w.betas, betaAFKMode) {
		t.Errorf("refused safeguards: %d requests, betas %s", len(got)-n, w.betas)
	}
	if w = send(a, auto); w.body["safeguards"] != nil {
		t.Error("safeguards sent again after a refusal")
	}
}

// rewriteHost sends every request to the test server.
type rewriteHost struct{ to string }

func (r rewriteHost) RoundTrip(req *http.Request) (*http.Response, error) {
	u, _ := url.Parse(r.to)
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host = u.Scheme, u.Host
	return http.DefaultTransport.RoundTrip(req)
}

// To Anthropic's own API host sxh sends no metadata of its own (owner
// decision 2026-12-10, kept by OWN-031).
func TestNoOwnMetadataToAnthropicHost(t *testing.T) {
	var raw string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		raw = string(b)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, okSSE)
	}))
	defer srv.Close()
	a := New(Options{BaseURL: "https://api.anthropic.com", Model: "claude-opus-4-8", Client: &http.Client{Transport: rewriteHost{srv.URL}}})
	req := mainCall()
	req.Metadata = &providers.Metadata{DeviceID: strings.Repeat("0f", 32), SessionID: "s-1", Entrypoint: "cli"}
	if err := drain(t, a, req); err != nil {
		t.Fatal(err)
	}
	if raw == "" || strings.Contains(raw, `"metadata"`) || strings.Contains(raw, "device_id") {
		t.Fatalf("metadata sent to api.anthropic.com: %s", raw)
	}
}

// D348-07: a gateway that refuses a beta header with a 403 naming it:
// one retry without that beta, as for a 400 (probe of Claude Code
// 2.1.351, 2026-12-17), and the beta stays off afterwards.
func TestRefusedBetaWith403IsDropped(t *testing.T) {
	var mu sync.Mutex
	var betas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		beta := r.Header.Get("anthropic-beta")
		mu.Lock()
		betas = append(betas, beta)
		mu.Unlock()
		if strings.Contains(beta, betaThinkingTokenCount) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"Unexpected value(s) `+"`"+betaThinkingTokenCount+"`"+` for the `+"`anthropic-beta`"+` header. Please consult our documentation at docs.anthropic.com or try again without the header."}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, okSSE)
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, Model: "claude-opus-5-5", Client: srv.Client()})
	for i := 0; i < 2; i++ {
		if err := drain(t, a, mainCall()); err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
	}
	if len(betas) != 3 || !strings.Contains(betas[0], betaThinkingTokenCount) ||
		strings.Contains(betas[1], betaThinkingTokenCount) || strings.Contains(betas[2], betaThinkingTokenCount) {
		t.Fatalf("betas: %q", betas)
	}
}

// The session id headers (OWN-078): a gateway gets X-Claude-Code-Session-Id
// (as Claude Code 2.1.353 sends it) and X-SXH-Session-Id; Anthropic's
// own API host gets X-SXH-Session-Id and X-Session-Id, not Claude Code's
// header (owner decision 2026-12-10).
func TestSessionIDHeadersByHost(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		got = r.Header.Clone()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, okSSE)
	}))
	defer srv.Close()
	req := mainCall()
	req.Metadata = &providers.Metadata{DeviceID: strings.Repeat("0f", 32), SessionID: "ses_gw", Entrypoint: "cli"}

	gw := New(Options{BaseURL: srv.URL, Model: "claude-opus-5-5", Client: srv.Client()})
	if err := drain(t, gw, req); err != nil {
		t.Fatal(err)
	}
	if got.Get("X-Claude-Code-Session-Id") != "ses_gw" || got.Get("X-SXH-Session-Id") != "ses_gw" || got.Get("X-Session-Id") != "ses_gw" {
		t.Fatalf("gateway headers: %v", got)
	}

	first := New(Options{BaseURL: "https://api.anthropic.com", Model: "claude-opus-5-5", Client: &http.Client{Transport: rewriteHost{srv.URL}}})
	if err := drain(t, first, req); err != nil {
		t.Fatal(err)
	}
	if got.Get("X-Claude-Code-Session-Id") != "" || got.Get("X-SXH-Session-Id") != "ses_gw" || got.Get("X-Session-Id") != "ses_gw" {
		t.Fatalf("api.anthropic.com headers: %v", got)
	}
}

// A note of one request (TextBlock.Apart) is a block of its own after
// the system message's text, and the cache breakpoint stays on the text
// (Claude Code 2.1.351 after tool results on claude-fable-5-1: the
// total tokens reminder with the breakpoint, then "First privately list
// what you need next; …").
func TestApartNoteOfSystemMessage(t *testing.T) {
	req := providers.Request{
		Messages: []providers.Message{
			user("go"),
			{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{providers.ToolUseBlock{CallID: "c1", Name: "Bash", Input: json.RawMessage(`{"command":"true"}`)}}},
			{Role: providers.RoleTool, Blocks: []providers.ContentBlock{providers.ToolResultBlock{CallID: "c1", Content: "ok"}}},
			{Role: providers.RoleSystem, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "tokens"}, providers.TextBlock{Text: "more"}, providers.TextBlock{Text: "note", Apart: true}}},
		},
		Tools: []providers.ToolDef{{Name: "Bash"}},
		Cache: providers.PromptCache{On: true, TTL: providers.CacheTTL5m},
	}
	_, _, body := wireOf(t, "claude-fable-5-1", req)
	msgs, _ := body["messages"].([]any)
	last, _ := msgs[len(msgs)-1].(map[string]any)
	raw, _ := json.Marshal(last["content"])
	if last["role"] != "system" || string(raw) != `[{"cache_control":{"type":"ephemeral"},"text":"tokens\n\nmore","type":"text"},{"text":"note","type":"text"}]` {
		t.Fatalf("system message: %s %s", last["role"], raw)
	}
}
