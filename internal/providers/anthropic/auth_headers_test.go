package anthropic

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
)

// TestAuthHeaders: the credentials of a request as Claude Code 2.1.353
// sends them (probes of 2026-12-21, capture cc-2.1.353/auth-headers).
// Its change: "x-api-key with ANTHROPIC_AUTH_TOKEN and a custom
// ANTHROPIC_BASE_URL: only ANTHROPIC_API_KEY, apiKeyHelper or a custom
// header sets it", so a stored key no longer goes out beside the token
// (2.1.351 sent it). Before, sxh sent no bearer token when a helper or
// a stored key gave the key, and the helper's key only as x-api-key.
func TestAuthHeaders(t *testing.T) {
	helper := func(ctx context.Context, _ bool) (string, error) {
		providers.NoteKeySource(ctx, providers.KeyFromHelper)
		return "sk-helper", nil
	}
	stored := func(ctx context.Context, _ bool) (string, error) {
		providers.NoteKeySource(ctx, providers.KeyStored)
		return "sk-stored", nil
	}
	for _, c := range []struct {
		name   string
		token  string
		envKey string            // ANTHROPIC_API_KEY, the adapter's static key
		ownKey string            // a key of another variable (apiKeyEnv)
		key    providers.KeyFunc // helper or stored key
		custom http.Header
		auth   string
		apiKey string
	}{
		{name: "token", token: "tok", auth: "Bearer tok"},
		{name: "token and ANTHROPIC_API_KEY", token: "tok", envKey: "sk-env", auth: "Bearer tok", apiKey: "sk-env"},
		{name: "token and a stored key", token: "tok", key: stored, auth: "Bearer tok"},
		{name: "token and a helper", token: "tok", key: helper, auth: "Bearer tok", apiKey: "sk-helper"},
		{name: "token, ANTHROPIC_API_KEY and a helper", token: "tok", envKey: "sk-env", key: helper, auth: "Bearer tok", apiKey: "sk-env"},
		{name: "helper", key: helper, auth: "Bearer sk-helper", apiKey: "sk-helper"},
		{name: "stored key", key: stored, apiKey: "sk-stored"},
		{name: "ANTHROPIC_API_KEY", envKey: "sk-env", apiKey: "sk-env"},
		{name: "token and a custom x-api-key", token: "tok", custom: http.Header{"X-Api-Key": {"custom"}}, auth: "Bearer tok", apiKey: "custom"},
		{name: "token and a custom Authorization", token: "tok", envKey: "sk-env", custom: http.Header{"Authorization": {"Bearer gw"}}, auth: "Bearer gw"},
		// sxh's own: a provider whose key is another variable's never
		// gets Claude Code's token.
		{name: "token and a key of the provider's own variable", token: "tok", ownKey: "sk-own", apiKey: "sk-own"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var seen []http.Header
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				seen = append(seen, r.Header.Clone())
				_, _ = io.Copy(io.Discard, r.Body)
				if strings.HasSuffix(r.URL.Path, "/count_tokens") {
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"input_tokens":7}`)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m\",\"usage\":{\"input_tokens\":1}}}\n\n"+
					"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":1}}\n\n"+
					"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
			}))
			defer srv.Close()
			env := map[string]string{}
			if c.token != "" {
				env["ANTHROPIC_AUTH_TOKEN"] = c.token
			}
			if c.envKey != "" {
				env["ANTHROPIC_API_KEY"] = c.envKey
			}
			static := c.envKey
			if c.ownKey != "" {
				static = c.ownKey
			}
			a := New(Options{BaseURL: srv.URL, APIKey: static, Key: c.key, Header: c.custom, Model: "claude-test", Client: srv.Client()})
			e, _ := netx.NewEnvs(netx.Config{}, func(string) (string, bool) { return "", false }, nil).For([]netx.EnvLayer{{Label: "test", Values: env}})
			ctx := netx.WithEnv(context.Background(), e)
			req := providers.Request{Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "go"}}}}}
			stream, err := a.CreateResponse(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			_ = stream.Close()
			if _, err := a.CountTokens(ctx, "claude-test", "go"); err != nil {
				t.Fatalf("count_tokens: %v", err)
			}
			if len(seen) != 2 {
				t.Fatalf("%d requests, want the message and the count", len(seen))
			}
			for i, h := range seen {
				if got := h.Get("Authorization"); got != c.auth {
					t.Errorf("request %d: Authorization = %q, want %q", i, got, c.auth)
				}
				if got := h.Get("x-api-key"); got != c.apiKey {
					t.Errorf("request %d: x-api-key = %q, want %q", i, got, c.apiKey)
				}
			}
		})
	}
}
