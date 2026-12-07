package config

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/envx"
)

// Custom request headers of a provider. Claude Code reads extra headers
// from ANTHROPIC_CUSTOM_HEADERS ("Name: Value" lines); sxh offers the same
// per provider, with secrets kept out of configuration files:
//
//   - headers: literal values, for what is not secret;
//   - header_env: header name to the environment variable holding its value;
//   - custom_headers_env: the environment variable holding "Name: Value"
//     lines (set it to "ANTHROPIC_CUSTOM_HEADERS" to reuse Claude Code's).
//
// Later sources win: headers, then header_env, then custom_headers_env.
// An Authorization header (or x-api-key for anthropic) replaces the key
// header sxh would build from api_key_env.

// CustomHeadersEnvOverride names the environment variable that gives the
// default provider custom headers in Claude Code's format.
const CustomHeadersEnvOverride = "SXH_PROVIDER_CUSTOM_HEADERS"

// reservedHeaders are framing and routing headers sxh must control.
var reservedHeaders = map[string]bool{
	"Host": true, "Content-Length": true, "Content-Type": true,
	"Transfer-Encoding": true, "Connection": true,
}

func checkHeaderName(n string) error {
	if n == "" {
		return fmt.Errorf("empty header name")
	}
	for _, r := range n {
		if r <= ' ' || r >= 0x7f || strings.ContainsRune("()<>@,;:\\\"/[]?={}", r) {
			return fmt.Errorf("invalid header name %q", n)
		}
	}
	if reservedHeaders[http.CanonicalHeaderKey(n)] {
		return fmt.Errorf("header %s is set by sxh and cannot be configured", http.CanonicalHeaderKey(n))
	}
	return nil
}

func checkHeaderValue(n, v string) error {
	if strings.ContainsAny(v, "\r\n\x00") {
		return fmt.Errorf("header %s: the value contains a line break or NUL", n)
	}
	return nil
}

// ParseCustomHeaders reads Claude Code's ANTHROPIC_CUSTOM_HEADERS format:
// one "Name: Value" per line; blank lines are ignored.
func ParseCustomHeaders(s string) (http.Header, error) {
	h := http.Header{}
	for i, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if !ok {
			return nil, fmt.Errorf("line %d: expected \"Name: Value\"", i+1)
		}
		if err := checkHeaderName(name); err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		h.Set(name, value)
	}
	return h, nil
}

// APIKeyFrom reads the provider's key (api_key_env) from lookup (nil =
// the process environment).
func (p ProviderConfig) APIKeyFrom(lookup func(string) (string, bool)) string {
	if p.APIKeyEnv == "" {
		return ""
	}
	v, _ := envx.Aliased(lookup)(p.APIKeyEnv)
	return v
}

// BaseURLFrom is the provider's base URL under lookup: the variable of
// BaseURLEnv when set there, else the configured base URL.
func (p ProviderConfig) BaseURLFrom(lookup func(string) (string, bool)) string {
	if p.BaseURLEnv != "" {
		if v, _ := envx.Aliased(lookup)(p.BaseURLEnv); strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return p.BaseURL
}

// validateHeaders checks a provider's header settings at load. The values
// of environment variables are checked too when they are set, so a bad
// header fails at start-up rather than on the first request.
func validateHeaders(name string, p ProviderConfig) error {
	for _, n := range sortedKeys(p.Headers) {
		if err := checkHeaderName(n); err != nil {
			return fmt.Errorf("config: provider %q: headers: %w", name, err)
		}
		if err := checkHeaderValue(n, p.Headers[n]); err != nil {
			return fmt.Errorf("config: provider %q: headers: %w", name, err)
		}
	}
	for _, n := range sortedKeys(p.HeaderEnv) {
		if err := checkHeaderName(n); err != nil {
			return fmt.Errorf("config: provider %q: header_env: %w", name, err)
		}
		env := p.HeaderEnv[n]
		if env == "" {
			return fmt.Errorf("config: provider %q: header_env %s names no environment variable", name, n)
		}
		if err := checkHeaderValue(n, envx.Get(env)); err != nil {
			return fmt.Errorf("config: provider %q: header_env %s ($%s): %w", name, n, env, err)
		}
	}
	if env := p.CustomHeadersEnv; env != "" {
		if _, err := ParseCustomHeaders(envx.Get(env)); err != nil {
			return fmt.Errorf("config: provider %q: invalid custom headers in $%s: %w", name, env, err)
		}
	}
	return nil
}

// RequestHeaders resolves the provider's custom headers, reading the
// process environment now. An unset variable adds no header.
func (p ProviderConfig) RequestHeaders() (http.Header, error) {
	return p.RequestHeadersFrom(nil)
}

// RequestHeadersFrom is RequestHeaders over lookup (nil = the process
// environment; SXH_ / Claude Code pairs resolved, envx).
func (p ProviderConfig) RequestHeadersFrom(lookup func(string) (string, bool)) (http.Header, error) {
	lookup = envx.Aliased(lookup)
	get := func(k string) string { v, _ := lookup(k); return v }
	h := http.Header{}
	for n, v := range p.Headers {
		h.Set(n, v)
	}
	for n, env := range p.HeaderEnv {
		if v := get(env); v != "" {
			h.Set(n, v)
		}
	}
	if env := p.CustomHeadersEnv; env != "" {
		extra, err := ParseCustomHeaders(get(env))
		if err != nil {
			return nil, fmt.Errorf("invalid custom headers in $%s: %w", env, err)
		}
		for n, vs := range extra {
			h[n] = vs
		}
	}
	return h, nil
}

// HasAuthHeader reports whether the header settings may supply the
// credentials.
func (p ProviderConfig) HasAuthHeader() bool { return p.hasAuthHeader() }

// hasAuthHeader reports whether the header settings may supply the
// credentials, so api_key_env is not required.
func (p ProviderConfig) hasAuthHeader() bool {
	if p.CustomHeadersEnv != "" {
		return true
	}
	for _, m := range []map[string]string{p.Headers, p.HeaderEnv} {
		for n := range m {
			switch http.CanonicalHeaderKey(n) {
			case "Authorization", "X-Api-Key":
				return true
			}
		}
	}
	return false
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
