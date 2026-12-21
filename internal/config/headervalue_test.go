package config

import (
	"errors"
	"testing"

	"github.com/sxh-io/sxh/internal/netx"
)

// Claude Code's messages for a custom headers variable and a header from
// a variable whose value the HTTP runtime refuses (2.1.337 rws).
func TestRequestHeaderValueErrors(t *testing.T) {
	env := map[string]string{
		"ANTHROPIC_CUSTOM_HEADERS": "X-Team: a\nX-Bad: caf\u2026\nX-Team: b",
		"GW_TEAM":                  "t\x00",
	}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	text := func(p ProviderConfig) string {
		t.Helper()
		_, err := p.RequestHeadersFrom(lookup)
		var hv *netx.HeaderValueError
		if !errors.As(err, &hv) {
			t.Fatalf("err = %v", err)
		}
		return hv.Text()
	}
	p := ProviderConfig{Type: "anthropic", CustomHeadersEnv: "ANTHROPIC_CUSTOM_HEADERS"}
	if got, want := text(p), "Invalid ANTHROPIC_CUSTOM_HEADERS · Fix the environment variable · Invalid value for distinct header 2 of 2 parsed from ANTHROPIC_CUSTOM_HEADERS: it contains an ellipsis character (U+2026) at character 4 (4 characters)."; got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	env["ANTHROPIC_CUSTOM_HEADERS"] = "Authorization: Bearer x\u201c"
	if got, want := text(p), "Invalid ANTHROPIC_CUSTOM_HEADERS · Fix the environment variable · Invalid Authorization header value from ANTHROPIC_CUSTOM_HEADERS: it contains a typographic quote (U+201C) at character 9 (9 characters)."; got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	env["ANTHROPIC_CUSTOM_HEADERS"] = "X-\u00e9: 1"
	if got, want := text(p), "Invalid ANTHROPIC_CUSTOM_HEADERS · Fix the environment variable · Invalid name for distinct header 1 of 1 parsed from ANTHROPIC_CUSTOM_HEADERS: the HTTP runtime does not accept it (3 characters)."; got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	q := ProviderConfig{Type: "openai", HeaderEnv: map[string]string{"X-Team": "GW_TEAM"}}
	if got, want := text(q), "Invalid request header from the environment · Fix the environment variable · Invalid X-Team header value from GW_TEAM: it contains a NUL byte at character 2 (2 characters)."; got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	env["GW_TEAM"] = " fine \n"
	h, err := q.RequestHeadersFrom(lookup)
	if err != nil || h.Get("X-Team") != "fine" {
		t.Fatalf("%v %v", h, err)
	}
}
