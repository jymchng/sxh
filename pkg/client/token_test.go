package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestResolveToken(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, tokenFileName), []byte("file-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SXH_DATA_DIR", dir)
	if got := DefaultTokenFile(); got != filepath.Join(dir, tokenFileName) {
		t.Fatalf("DefaultTokenFile = %q", got)
	}

	cases := []struct {
		name, url string
		opts      Options
		want      string
	}{
		{"explicit token wins", "http://127.0.0.1:7600", Options{Token: "given"}, "given"},
		{"loopback ip", "http://127.0.0.1:7600", Options{}, "file-token"},
		{"localhost", "ws://localhost:7600/ws", Options{}, "file-token"},
		{"ipv6 loopback", "http://[::1]:7600", Options{}, "file-token"},
		// The local daemon's token never leaves the machine by default.
		{"remote host", "https://sxh.example.com", Options{}, ""},
		{"remote ip", "ws://192.0.2.7:7600/ws", Options{}, ""},
		{"lookalike host", "http://localhost.evil.example", Options{}, ""},
		{"explicit file, remote host", "https://sxh.example.com", Options{TokenFile: filepath.Join(dir, tokenFileName)}, "file-token"},
	}
	for _, tc := range cases {
		opts := tc.opts
		if err := resolveToken(&opts, tc.url); err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
		if opts.Token != tc.want {
			t.Errorf("%s: token = %q, want %q", tc.name, opts.Token, tc.want)
		}
	}

	// A missing explicit file is an error; a missing default file is not.
	opts := Options{TokenFile: filepath.Join(dir, "nope")}
	if err := resolveToken(&opts, "http://127.0.0.1:7600"); err == nil {
		t.Fatal("missing explicit token file accepted")
	}
	t.Setenv("SXH_DATA_DIR", t.TempDir())
	opts = Options{}
	if err := resolveToken(&opts, "http://127.0.0.1:7600"); err != nil || opts.Token != "" {
		t.Fatalf("missing default file: token=%q err=%v", opts.Token, err)
	}
	empty := filepath.Join(dir, "empty")
	_ = os.WriteFile(empty, []byte("\n"), 0o600)
	if _, err := ReadTokenFile(empty); err == nil {
		t.Fatal("empty token file accepted")
	}
}

func TestDialHTTPSendsFileTokenAndReportsRefusal(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, tokenFileName), []byte("file-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SXH_DATA_DIR", dir)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer file-token" {
			writeJSONT(w, http.StatusUnauthorized, map[string]any{"error": "invalid token", "status": 401})
			return
		}
		writeJSONT(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{"status": "ok"}})
	}))
	defer ts.Close()
	c, err := DialHTTP(context.Background(), ts.URL, Options{})
	if err != nil {
		t.Fatalf("DialHTTP: %v", err)
	}
	c.Close()

	_, err = DialHTTP(context.Background(), ts.URL, Options{Token: "other"})
	var se *HTTPStatusError
	if !errors.As(err, &se) || se.StatusCode != http.StatusUnauthorized || se.Reason != "invalid token" {
		t.Fatalf("refusal: %v", err)
	}
	if (&HTTPStatusError{StatusCode: 403}).Error() == "" {
		t.Fatal("empty error text")
	}
}
