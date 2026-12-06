package config

import (
	"fmt"
	"strings"
)

// Web configures web_fetch and web_search (docs/configuration.md, "web";
// docs/cc-parity/web-tools.md).
type Web struct {
	Fetch  WebFetch  `json:"fetch"`
	Search WebSearch `json:"search"`
}

// WebFetch configures web_fetch.
type WebFetch struct {
	// Disabled removes the tool (as SXH_DISABLE_WEB_FETCH does).
	Disabled bool `json:"disabled,omitempty"`
	// Provider and Model select the small, fast model that reads the
	// page; empty means the session's provider, and the model named by
	// SXH_ANTHROPIC_DEFAULT_HAIKU_MODEL / ANTHROPIC_DEFAULT_HAIKU_MODEL
	// (then ANTHROPIC_SMALL_FAST_MODEL) for an anthropic provider, else
	// the session's model.
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	// CacheTTL is how long a fetched page is reused (default 15m;
	// SXH_WEBFETCH_CACHE_TTL_MS overrides it).
	CacheTTL Duration `json:"cache_ttl,omitempty"`
	// SkipPreflight turns off the domain safety check run before each
	// fetch (Claude Code's skipWebFetchPreflight; SXH_SKIP_WEBFETCH_PREFLIGHT
	// also turns it off).
	SkipPreflight bool `json:"skip_preflight,omitempty"`
	// PreflightURL is the domain service, the query up to the host
	// (default https://api.anthropic.com/api/web/domain_info?domain=).
	PreflightURL string `json:"preflight_url,omitempty"`
}

// WebSearch configures web_search.
type WebSearch struct {
	// Backend selects how searches run:
	//   ""/"auto"  the session's provider when it is an anthropic one
	//              (the server-side web_search tool, as Claude Code),
	//              else a search API whose key or URL is set in the
	//              environment (BRAVE_API_KEY, TAVILY_API_KEY,
	//              SXH_SEARXNG_URL), else no web_search tool;
	//   "provider" the provider's own search: anthropic (server tool) or
	//              openai-compatible (web_search_options);
	//   "brave", "tavily", "searxng"  that search API;
	//   "off"      no web_search tool.
	Backend string `json:"backend,omitempty"`
	// Provider and Model select the model of a provider search (default:
	// the session's provider and model).
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	// URL is the search API endpoint (the instance URL for searxng).
	URL string `json:"url,omitempty"`
	// APIKeyEnv names the variable holding the search API key (default
	// BRAVE_API_KEY or TAVILY_API_KEY).
	APIKeyEnv string `json:"api_key_env,omitempty"`
	// MaxPerSession caps the searches of a session (default 200;
	// SXH_MAX_WEB_SEARCHES_PER_SESSION overrides it).
	MaxPerSession int `json:"max_per_session,omitempty"`
}

func init() { RegisterValidator("web", validateWeb) }

func validateWeb(c *Config) error {
	switch c.Web.Search.Backend {
	case "", "auto", "provider", "brave", "tavily", "searxng", "off":
	default:
		return fmt.Errorf("web.search.backend must be auto, provider, brave, tavily, searxng or off, got %q", c.Web.Search.Backend)
	}
	if c.Web.Search.MaxPerSession < 0 {
		return fmt.Errorf("web.search.max_per_session must not be negative")
	}
	if c.Web.Fetch.CacheTTL.D() < 0 {
		return fmt.Errorf("web.fetch.cache_ttl must not be negative")
	}
	if u := c.Web.Fetch.PreflightURL; u != "" && !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
		return fmt.Errorf("web.fetch.preflight_url must be an http or https URL, got %q", u)
	}
	for _, p := range []string{c.Web.Fetch.Provider, c.Web.Search.Provider} {
		if p == "" {
			continue
		}
		if _, ok := c.Providers.Registry[p]; !ok {
			return fmt.Errorf("web: unknown provider %q", p)
		}
	}
	return nil
}
