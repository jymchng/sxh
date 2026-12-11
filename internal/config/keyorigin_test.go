package config

import "testing"

// Security re-review 2026-12-11 (finding D): a stored key is bound to
// an origin (scheme, host, port), so a move from https to http or to
// another port is refused; an unparseable base URL gives no origin.
func TestKeyOrigin(t *testing.T) {
	for raw, want := range map[string]string{
		"https://API.Example.com/v1":   "https://api.example.com",
		"https://api.example.com:443/": "https://api.example.com",
		"http://127.0.0.1:4000/v1":     "http://127.0.0.1:4000",
		"http://[::1]:80/":             "http://[::1]",
		"https://[::1]:8443":           "https://[::1]:8443",
	} {
		if got, ok := OriginOf(raw); !ok || got != want {
			t.Errorf("OriginOf(%q) = %q %v, want %q", raw, got, ok, want)
		}
	}
	for _, bad := range []string{"", "api.example.com", "ftp://x", "https://", "://x", "http://%zz"} {
		if got, ok := OriginOf(bad); ok {
			t.Errorf("OriginOf(%q) = %q, want none", bad, got)
		}
	}
	if !SameOrigin("https://api.example.com", "https://api.example.com/v1/models") ||
		SameOrigin("https://api.example.com", "http://api.example.com/v1") ||
		SameOrigin("https://api.example.com", "https://api.example.com:8443") ||
		!SameOrigin("api.example.com", "https://api.example.com/x") {
		t.Error("SameOrigin")
	}
	if o, ok := (ProviderConfig{Type: "anthropic"}).KeyOrigin(nil); !ok || o != "https://api.anthropic.com" {
		t.Errorf("anthropic default: %q", o)
	}
	if _, ok := (ProviderConfig{Type: "openai", BaseURL: "not a url"}).KeyOrigin(nil); ok {
		t.Error("unparseable base URL has an origin")
	}
}
