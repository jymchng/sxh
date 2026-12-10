package config

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestParseHelperHeaders(t *testing.T) {
	h, err := ParseHelperHeaders([]byte(`{"X-Team": "core", "x-trace": "1"}`))
	if err != nil || h.Get("X-Team") != "core" || h.Get("X-Trace") != "1" {
		t.Fatalf("%v %v", h, err)
	}
	for out, want := range map[string]string{
		`{"Authorization": "x"}`:  "it can't set Authorization, Host, x-api-key, If-* or anthropic-* headers",
		`{"anthropic-beta": "x"}`: "it can't set Authorization, Host, x-api-key, If-* or anthropic-* headers",
		`{"If-Match": "x"}`:       "it can't set Authorization, Host, x-api-key, If-* or anthropic-* headers",
		`{"X-API-Key": "x"}`:      "it can't set Authorization, Host, x-api-key, If-* or anthropic-* headers",
		`{"Bad Name": "x"}`:       "it printed an invalid HTTP header name or value",
		`{"X-A": "line\nbreak"}`:  "it printed an invalid HTTP header name or value",
		`{"X-A": 3}`:              `it returned a non-string value for key "X-A"`,
		`not json`:                "it did not return a JSON object with string key-value pairs",
		`["X-A"]`:                 "it did not return a JSON object with string key-value pairs",
	} {
		if _, err := ParseHelperHeaders([]byte(out)); err == nil || err.Error() != HeadersHelperFailed+want {
			t.Errorf("%s: %v", out, err)
		}
	}
}

func TestHelperHeadersCache(t *testing.T) {
	runs := 0
	fail := false
	oldRun, oldClock := headersRun, helperClock
	now := time.Unix(1000, 0)
	headersRun = func(_ context.Context, cmd string) (http.Header, error) {
		runs++
		if fail {
			return nil, errors.New(HeadersHelperFailed + "exited 1: no")
		}
		h := http.Header{}
		h.Set("X-Run", strings.Repeat("i", runs))
		return h, nil
	}
	helperClock = func() time.Time { return now }
	t.Cleanup(func() { headersRun, helperClock = oldRun, oldClock })
	p := ProviderConfig{CustomHeadersHelper: "helper-cache-test"}
	ctx := context.Background()
	if h, err := p.HelperHeaders(ctx, false); err != nil || h.Get("X-Run") != "i" {
		t.Fatalf("first %v %v", h, err)
	}
	if h, _ := p.HelperHeaders(ctx, false); h.Get("X-Run") != "i" || runs != 1 {
		t.Fatalf("kept %v runs=%d", h, runs)
	}
	// A 401 or 403 runs it again at once.
	if h, _ := p.HelperHeaders(ctx, true); h.Get("X-Run") != "ii" || runs != 2 {
		t.Fatalf("refresh %v runs=%d", h, runs)
	}
	// A failed run (not in the background) sends requests without them.
	fail = true
	if h, err := p.HelperHeaders(ctx, true); err == nil || h != nil {
		t.Fatalf("failed %v %v", h, err)
	}
	if (ProviderConfig{}).CustomHeadersHelper != "" {
		t.Fatal("zero config")
	}
	if h, err := (ProviderConfig{}).HelperHeaders(ctx, false); h != nil || err != nil {
		t.Fatalf("no helper %v %v", h, err)
	}
}

// The top-level customHeadersHelper serves the default provider; alone
// it makes no provider (nothing reaches Anthropic because of it).
func TestCustomHeadersHelperNeverMakesAProvider(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("SXH_ANTHROPIC_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	c := &Config{CustomHeadersHelper: "echo {}"}
	c.Providers.Registry = map[string]ProviderConfig{}
	resolveProviders(c)
	if c.Providers.Default != UnconfiguredName {
		t.Fatalf("default %q %+v", c.Providers.Default, c.Providers.Registry)
	}
}

func TestCustomHeadersHelperServesTheDefaultProvider(t *testing.T) {
	c := &Config{CustomHeadersHelper: "echo {}"}
	c.Providers.Registry = map[string]ProviderConfig{"gw": {Type: "openai", Model: "m", APIKeyEnv: "GW_KEY"}}
	resolveProviders(c)
	if got := c.Providers.Registry["gw"].CustomHeadersHelper; got != "echo {}" {
		t.Fatalf("helper %q", got)
	}
}
