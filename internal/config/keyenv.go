package config

import (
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

// KeyHost is the host a provider's key is sent to: the host of its base
// URL (BaseURLEnv in lookup, nil = the process environment), else the
// type's API (api.anthropic.com, api.openai.com). A key `sxh auth set`
// stored is bound to it.
func (p ProviderConfig) KeyHost(lookup func(string) (string, bool)) string {
	base := strings.TrimSpace(p.BaseURLFrom(lookup))
	if base == "" {
		switch p.Type {
		case "anthropic":
			return "api.anthropic.com"
		case "openai":
			return "api.openai.com"
		}
		return ""
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Hostname())
}
