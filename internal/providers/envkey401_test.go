package providers

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// OWN-101 row 6: a 401 on a key from the environment checks the helper
// and the stored key again (KeyFunc with refresh) and retries once when
// that is another key; otherwise the refusal stands, classified as
// Claude Code's "Invalid API key · Fix external API key".
func TestSendWithKeyEnvKeyRefusedFallsBack(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("Authorization"))
		if r.Header.Get("Authorization") != "Bearer stored" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
			return
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	ctx := context.Background()
	build := func(key string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL, strings.NewReader("{}"))
		if err == nil && key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		return req, err
	}
	var refreshes []bool
	var target string
	stored := func(kctx context.Context, refresh bool) (string, error) {
		refreshes = append(refreshes, refresh)
		target = KeyTarget(kctx)
		NoteKeySource(kctx, KeyStored)
		return "stored", nil
	}
	kctx, src := WithKeySource(ctx)
	resp, err := SendWithKey(kctx, HTTPOptions{}, stored, "env", build)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || strings.Join(seen, ",") != "Bearer env,Bearer stored" || len(refreshes) != 1 || !refreshes[0] || *src != KeyStored {
		t.Fatalf("status %d, requests %v, key calls %v, source %v", resp.StatusCode, seen, refreshes, *src)
	}
	if target != srv.URL {
		t.Fatalf("the key function did not see the target: %q", target)
	}
	// The same key, or none: the 401 is the answer, the source stays the
	// environment.
	for _, fb := range []KeyFunc{
		func(context.Context, bool) (string, error) { return "env", nil },
		func(context.Context, bool) (string, error) { return "", &NoKeyError{Provider: "gw"} },
	} {
		seen = nil
		kctx, src := WithKeySource(ctx)
		resp, err := SendWithKey(kctx, HTTPOptions{}, fb, "env", build)
		if err != nil || resp.StatusCode != 401 || len(seen) != 1 || *src != KeyFromEnv {
			t.Fatalf("no other key: %v %v %v %v", resp, err, seen, *src)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		resp.Body = io.NopCloser(strings.NewReader(string(b)))
		pe := ClassifyResponse("gw", resp, b)
		if m, ok := DescribeAPIError(pe); !ok || m.Text != TextInvalidAPIKey {
			t.Fatalf("message %q, want %q", m.Text, TextInvalidAPIKey)
		}
	}
}
