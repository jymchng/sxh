package mcp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/mcp/mcptest"
)

// TestOAuthCallbackPageSurvivesShutdown (EXT-08): the browser gets the
// whole callback page even when the sign-in completes and the listener
// shuts down while the page is being written. Before the fix the code
// was handed to Wait before the page was written, and Wait's Close cut
// the connection: the browser saw EOF.
func TestOAuthCallbackPageSurvivesShutdown(t *testing.T) {
	as := mcptest.NewOAuth(mcptest.NewServer().HTTPHandler())
	hs := httptest.NewServer(as)
	defer hs.Close()
	as.Base = hs.URL
	// Widen the window between the decision and the page.
	callbackHook = func() { time.Sleep(20 * time.Millisecond) }
	defer func() { callbackHook = nil }()
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for i := 0; i < 5; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		f, err := StartAuth(ctx, AuthOptions{ServerURL: hs.URL + "/mcp"})
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { _, err := f.Wait(ctx); done <- err }()
		resp, err := noFollow.Get(f.AuthorizeURL)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		resp.Body.Close()
		cb, err := http.Get(resp.Header.Get("Location"))
		if err != nil {
			cancel()
			t.Fatalf("callback: %v", err)
		}
		body, err := io.ReadAll(cb.Body)
		cb.Body.Close()
		if err != nil || cb.StatusCode != 200 || !strings.Contains(string(body), "<title>sxh</title></head><body><h1>Authentication successful</h1><p>You can close this tab and return to sxh.</p><script>setTimeout(function(){try{window.close()}catch(e){}},1500)</script>") {
			cancel()
			t.Fatalf("callback page: %d %q %v", cb.StatusCode, body, err)
		}
		if err := <-done; err != nil {
			cancel()
			t.Fatal(err)
		}
		cancel()
	}
}
