package anthropic

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// Claude Code 2.1.351 (probes of 2026-12-18): a model named with the
// [1m] tag goes out without it, with context-1m-2025-08-07 right after
// claude-code-20250219, unless its window is 1M already
// (claude-sonnet-5-5[1m] sends claude-sonnet-5-5 alone). A model Claude
// Code does not know (x-opus) gets an effort and adaptive thinking in
// the body, and no per-turn-control.
func TestLongContextTag(t *testing.T) {
	var mu sync.Mutex
	type seen struct{ model, beta, effort string }
	var got []seen
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Model        string `json:"model"`
			OutputConfig *struct {
				Effort string `json:"effort"`
			} `json:"output_config"`
		}
		_ = json.Unmarshal(raw, &body)
		e := ""
		if body.OutputConfig != nil {
			e = body.OutputConfig.Effort
		}
		mu.Lock()
		got = append(got, seen{body.Model, r.Header.Get("anthropic-beta"), e})
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, okSSE)
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, Model: "claude-opus-5-5", Client: srv.Client()})
	for _, c := range []struct {
		model, want string
		long        bool
	}{
		{"claude-opus-4-6[1m]", "claude-opus-4-6", true},
		{"x-opus[1m]", "x-opus", true},
		{"claude-sonnet-5-5[1m]", "claude-sonnet-5-5", false},
		{"claude-opus-4-6", "claude-opus-4-6", false},
	} {
		got = nil
		req := providers.Request{Model: c.model, Effort: providers.EffortHigh,
			Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "hi"}}}}}
		if err := drain(t, a, req); err != nil {
			t.Fatal(err)
		}
		g := got[0]
		if g.model != c.want {
			t.Errorf("%s: model %q, want %q", c.model, g.model, c.want)
		}
		if has := strings.Contains(g.beta, betaContext1M); has != c.long {
			t.Errorf("%s: betas %q", c.model, g.beta)
		}
		if c.long && !strings.HasPrefix(g.beta, betaClaudeCode+","+betaContext1M+",") {
			t.Errorf("%s: context-1m not after claude-code: %q", c.model, g.beta)
		}
	}
	got = nil
	req := providers.Request{Model: "x-opus", Effort: providers.EffortHigh, Thinking: providers.ThinkingAdaptive,
		Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "hi"}}}}}
	if err := drain(t, a, req); err != nil {
		t.Fatal(err)
	}
	if g := got[0]; g.effort != "high" || strings.Contains(g.beta, betaPerTurnControl) {
		t.Errorf("x-opus: %+v", g)
	}
}
