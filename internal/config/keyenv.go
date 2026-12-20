package config

import (
	"net"
	"net/url"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/envx"
)

// Roles of a key variable (KeyEnvVar.Role).
const (
	KeyRoleAPIKey        = "api_key"        // a provider's apiKeyEnv
	KeyRoleHeader        = "header"         // a provider's headerEnv value
	KeyRoleCustomHeaders = "custom_headers" // a provider's customHeadersEnv
	KeyRoleWebSearch     = "web_search"     // web.search's key
	KeyRoleDetect        = "detect"         // a variable that selects a provider when none is configured
)

// KeyEnvVar is an environment variable that holds a credential of the
// configuration: what `sxh daemon restart` may carry from the caller's
// shell to the new daemon, and what `sxh daemon env`, `sxh auth status`
// and `sxh doctor` report (names only).
type KeyEnvVar struct {
	Name string
	// Role is one of the KeyRole constants (the first that applies).
	Role string
	// Providers are the providers that read it (none for web_search).
	Providers []string
}

// KeyEnvNames lists the credential variables of the configuration,
// sorted by name: each provider's apiKeyEnv, the variables of its
// headerEnv and its customHeadersEnv; web.search's key variable when a
// search API is configured; ANTHROPIC_API_KEY and OPENAI_API_KEY when
// the providers were detected from the environment (or none is
// configured), and ANTHROPIC_API_KEY / ANTHROPIC_CUSTOM_HEADERS for an
// anthropic provider that names no key or headers variable (it reads
// Claude Code's). Each name comes with its SXH_ or Claude Code alias
// (envx), which the daemon reads as the same variable.
func (c *Config) KeyEnvNames() []KeyEnvVar {
	byName := map[string]*KeyEnvVar{}
	add := func(name, role, provider string) {
		if name == "" {
			return
		}
		for _, n := range envx.Names(name) {
			v := byName[n]
			if v == nil {
				v = &KeyEnvVar{Name: n, Role: role}
				byName[n] = v
			}
			if provider != "" && !contains(v.Providers, provider) {
				v.Providers = append(v.Providers, provider)
			}
		}
	}
	names := make([]string, 0, len(c.Providers.Registry))
	for name := range c.Providers.Registry {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		p := c.Providers.Registry[name]
		if p.Type != "openai" && p.Type != "anthropic" {
			continue
		}
		add(p.APIKeyEnv, KeyRoleAPIKey, name)
		for _, h := range sortedKeys(p.HeaderEnv) {
			add(p.HeaderEnv[h], KeyRoleHeader, name)
		}
		add(p.CustomHeadersEnv, KeyRoleCustomHeaders, name)
		if p.Type == "anthropic" {
			if p.APIKeyEnv == "" && !p.hasAuthHeader() {
				add(EnvAnthropicKey, KeyRoleAPIKey, name)
			}
			if p.CustomHeadersEnv == "" {
				add("ANTHROPIC_CUSTOM_HEADERS", KeyRoleCustomHeaders, name)
			}
		}
	}
	if h := c.Web.Search.HTTP; h != nil {
		// ${NAME} in a search API's URL, headers or body.
		for _, k := range sortedKeys(h.Headers) {
			for _, n := range EnvRefs(h.Headers[k]) {
				add(n, KeyRoleWebSearch, "")
			}
		}
		for _, n := range append(EnvRefs(h.URL), EnvRefs(string(h.Body))...) {
			add(n, KeyRoleWebSearch, "")
		}
	}
	if s := c.Web.Search; s.APIKeyEnv != "" {
		add(s.APIKeyEnv, KeyRoleWebSearch, "")
	} else {
		switch s.Backend {
		case "brave":
			add("BRAVE_API_KEY", KeyRoleWebSearch, "")
		case "tavily":
			add("TAVILY_API_KEY", KeyRoleWebSearch, "")
		case "searxng":
			add("SXH_SEARXNG_API_KEY", KeyRoleWebSearch, "")
		}
	}
	if c.Providers.Detected {
		add(EnvAnthropicKey, KeyRoleDetect, "")
		add(EnvOpenAIKey, KeyRoleDetect, "")
	}
	out := make([]KeyEnvVar, 0, len(byName))
	for _, v := range byName {
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// KeyEnvAllowed is the set of KeyEnvNames' names.
func (c *Config) KeyEnvAllowed() map[string]bool {
	m := map[string]bool{}
	for _, v := range c.KeyEnvNames() {
		m[v.Name] = true
	}
	return m
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// KeyOrigin is the origin a provider's key is sent to: scheme, host and
// port of its base URL (BaseURLEnv in lookup, nil = the process
// environment), else the type's API (https://api.anthropic.com,
// https://api.openai.com). A key `sxh auth set` stores is bound to it.
// ok is false when the base URL cannot be parsed: a stored key is then
// not sent.
func (p ProviderConfig) KeyOrigin(lookup func(string) (string, bool)) (origin string, ok bool) {
	base := strings.TrimSpace(p.BaseURLFrom(lookup))
	if base == "" {
		switch p.Type {
		case "anthropic":
			return "https://api.anthropic.com", true
		case "openai":
			return "https://api.openai.com", true
		}
		return "", false
	}
	return OriginOf(base)
}

// OriginOf is the origin of a URL: lower-case scheme and host, and the
// port when it is not the scheme's default (ok false when the URL has
// no http(s) scheme or host).
func OriginOf(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if port != "" {
		return scheme + "://" + net.JoinHostPort(host, port), true
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return scheme + "://" + host, true
}

// SameOrigin reports whether two origins (or URLs) are the same
// (an old binding of a host alone matches that host over https).
func SameOrigin(stored, target string) bool {
	if !strings.Contains(stored, "://") {
		stored = "https://" + stored
	}
	a, ok1 := OriginOf(stored)
	b, ok2 := OriginOf(target)
	return ok1 && ok2 && a == b
}
