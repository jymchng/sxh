package providers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sxh-io/sxh/internal/netx"
)

// A key whose value the HTTP runtime refuses fails before the request
// is sent, with Claude Code's message naming its source, and is not
// retried; a trailing line break is trimmed as Claude Code's runtime
// trims it.
func TestSendWithKeyRefusesInvalidHeaderValues(t *testing.T) {
	var hits atomic.Int32
	var got atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		got.Store(r.Header.Get("X-Api-Key"))
	}))
	defer srv.Close()
	build := func(key string) (*http.Request, error) {
		req, err := http.NewRequest(http.MethodGet, srv.URL, nil)
		if err == nil && key != "" {
			req.Header.Set("X-Api-Key", key)
		}
		return req, err
	}
	ctx := context.Background()
	hopts := HTTPOptions{KeyEnv: "ANTHROPIC_API_KEY"}
	resp, err := SendWithKey(ctx, hopts, nil, "sk-test-key\n", build)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got.Load() != "sk-test-key" {
		t.Fatalf("sent %q", got.Load())
	}
	_, err = SendWithKey(ctx, hopts, nil, "sk-test\nkey", build)
	pe := Classify("gw", 0, err)
	if pe.Retryable || hits.Load() != 1 {
		t.Fatalf("retryable %v, hits %d", pe.Retryable, hits.Load())
	}
	m, ok := DescribeAPIError(pe)
	want := "Invalid API key · Fix external API key · Invalid X-Api-Key header value from ANTHROPIC_API_KEY: it contains a line break at character 8 (11 characters on 2 lines)."
	if !ok || m.Text != want || m.Error != "invalid_request" || m.APIError != "invalid_credential_header" {
		t.Fatalf("%+v", m)
	}
	if strings.Contains(m.Text, "sk-test") {
		t.Fatal("the message quotes the key")
	}
	// A helper's key names the helper.
	helper := func(ctx context.Context, _ bool) (string, error) {
		NoteKeySource(ctx, KeyFromHelper)
		return "bad\x00key", nil
	}
	_, err = SendWithKey(ctx, HTTPOptions{}, helper, "", build)
	if m, _ := DescribeAPIError(Classify("gw", 0, err)); !strings.Contains(m.Text, "Invalid X-Api-Key header value from apiKeyHelper: it contains a NUL byte at character 4 (7 characters).") {
		t.Fatalf("%q", m.Text)
	}
	// ANTHROPIC_AUTH_TOKEN in the session's environment.
	envs := netx.NewEnvs(netx.Config{}, func(k string) (string, bool) {
		if k == "ANTHROPIC_AUTH_TOKEN" {
			return "tok\u2019en", true
		}
		return "", false
	}, nil)
	e, _ := envs.For(nil)
	_, err = SendWithKey(netx.WithEnv(ctx, e), HTTPOptions{}, nil, "", func(string) (*http.Request, error) {
		req, err := http.NewRequest(http.MethodGet, srv.URL, nil)
		req.Header.Set("Authorization", "Bearer tok\u2019en")
		return req, err
	})
	if m, _ := DescribeAPIError(Classify("gw", 0, err)); m.Text != "Invalid auth token · Fix external auth token · Invalid Authorization header value from ANTHROPIC_AUTH_TOKEN: it contains a typographic quote (U+2019) at character 4 (6 characters)." {
		t.Fatalf("%q", m.Text)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits %d", hits.Load())
	}
}
