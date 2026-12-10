package anthropic

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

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

// as339 turns a 2.1.337 capture's beta list into 2.1.339's (parity
// harness, 2026-12-09): no inline-tools or advisor-tool,
// per-turn-control after mid-conversation-tool-changes, and on the first
// party mid-conversation-system-clear-at before it.
func as339(betas string, firstParty bool) string {
	var out []string
	for _, b := range strings.Split(without(betas, betaInlineTools, "advisor-tool-2026-03-01"), ",") {
		if b == betaMidConvToolChanges {
			if firstParty {
				out = append(out, betaMidConvSystemClear)
			}
			out = append(out, b, betaPerTurnControl)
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
	const model = "claude-opus-4-8"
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
		want = as339(want, true)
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
