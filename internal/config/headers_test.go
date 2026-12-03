package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadProviders(t *testing.T, providers string) (*Config, error) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("SXH_DATA_DIR", dir)
	p := filepath.Join(dir, "config.json")
	if err := os.WriteFile(p, []byte(`{"providers": `+providers+`}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(p, nil)
}

// Custom provider headers: literal, from one variable each, and in Claude
// Code's ANTHROPIC_CUSTOM_HEADERS format; an authorization header makes
// api_key_env optional.
func TestProviderHeaders(t *testing.T) {
	t.Setenv("TEST_CMD_KEY", "Bearer secret-1")
	t.Setenv("TEST_CUSTOM", "X-Team: core\nX-Trace: on\n\n")
	cfg, err := loadProviders(t, `{"default": "cc", "registry": {
		"fake": {"type": "fake", "model": "f"},
		"cc": {"type": "openai", "model": "m", "base_url": "http://x/v1",
		       "headers": {"X-Client": "sxh", "X-Trace": "off"},
		       "header_env": {"Authorization": "TEST_CMD_KEY", "X-Missing": "TEST_UNSET_VAR"},
		       "custom_headers_env": "TEST_CUSTOM"}}}`)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	h, err := cfg.Providers.Registry["cc"].RequestHeaders()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"Authorization": "Bearer secret-1", "X-Client": "sxh", "X-Team": "core", "X-Trace": "on"}
	for k, v := range want {
		if h.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, h.Get(k), v)
		}
	}
	if _, ok := h["X-Missing"]; ok || len(h) != len(want) {
		t.Errorf("headers = %v", h)
	}
}

func TestProviderHeadersRejected(t *testing.T) {
	t.Setenv("TEST_BAD_CUSTOM", "no colon here")
	t.Setenv("TEST_CRLF", "a\r\nX-Injected: 1")
	for name, reg := range map[string]string{
		"reserved":         `"headers": {"Host": "evil"}, "api_key_env": "K"`,
		"bad name":         `"headers": {"X Bad": "1"}, "api_key_env": "K"`,
		"line break":       `"headers": {"X-A": "1\r\nX-B: 2"}, "api_key_env": "K"`,
		"env line break":   `"header_env": {"Authorization": "TEST_CRLF"}`,
		"empty env name":   `"header_env": {"Authorization": ""}`,
		"bad custom":       `"custom_headers_env": "TEST_BAD_CUSTOM"`,
		"no key, no auth":  `"headers": {"X-Client": "sxh"}`,
		"content-type set": `"header_env": {"content-type": "K"}, "api_key_env": "K"`,
	} {
		_, err := loadProviders(t, `{"default": "cc", "registry": {"fake": {"type": "fake", "model": "f"},
			"cc": {"type": "openai", "model": "m", `+reg+`}}}`)
		if err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), "X-Injected") || strings.Contains(err.Error(), "evil") {
			t.Errorf("%s: the error repeats a value: %v", name, err)
		}
	}
}

// SXH_PROVIDER_CUSTOM_HEADERS gives the default provider headers in Claude
// Code's format, like the other SXH_PROVIDER_* overrides.
func TestProviderCustomHeadersEnvOverride(t *testing.T) {
	t.Setenv(CustomHeadersEnvOverride, "Authorization: Bearer from-env")
	cfg, err := loadProviders(t, `{"default": "cc", "registry": {"fake": {"type": "fake", "model": "f"},
		"cc": {"type": "openai", "model": "m"}}}`)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	pc := cfg.Providers.Registry["cc"]
	h, _ := pc.RequestHeaders()
	if pc.CustomHeadersEnv != CustomHeadersEnvOverride || h.Get("Authorization") != "Bearer from-env" {
		t.Fatalf("override: %+v %v", pc, h)
	}
}

func TestParseCustomHeaders(t *testing.T) {
	h, err := ParseCustomHeaders("A: 1\r\nB:2:3\n  \nC :  spaced  ")
	if err != nil || h.Get("A") != "1" || h.Get("B") != "2:3" || h.Get("C") != "spaced" {
		t.Fatalf("%v %v", h, err)
	}
}
