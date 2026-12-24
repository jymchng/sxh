package config

import (
	"fmt"
	"path"
	"strings"
)

// Providers configures model providers; secrets come from environment
// variables referenced by name (APIKeyEnv), never from config files.
type Providers struct {
	Default  string                    `json:"default"`
	Registry map[string]ProviderConfig `json:"registry"`
	// Detected is true when no settings file configures a provider:
	// the registry was detected from ANTHROPIC_API_KEY, OPENAI_API_KEY,
	// a stored key or apiKeyHelper, or is the unconfigured placeholder.
	Detected bool `json:"-"`
	// Order lists the providers as the settings file names them. A bare
	// model name that several providers list goes to the first of them
	// in this order, at daemon start (the top-level "model") and for a
	// session (providers.Catalog.ResolveRef) alike. Providers not named
	// here (detected ones) follow in name order.
	Order []string `json:"-"`
}

// ProviderConfig describes one provider adapter instance. Owned by the
// models/usage workstream after Phase 0 (add fields here, not in
// config.go).
type ProviderConfig struct {
	// GatewaySignIn: the provider sends to the gateway of the managed
	// inferenceIdpOidc, with the sign-in's token as its only credential
	// (config.GatewaySignIn).
	GatewaySignIn bool     `json:"-"`
	Type          string   `json:"type"` // fake|openai|anthropic
	Model         string   `json:"model"`
	BaseURL       string   `json:"base_url"`
	APIKeyEnv     string   `json:"api_key_env"`
	Timeout       Duration `json:"timeout"`
	// ScriptPath (type fake only) loads a JSON fake-provider script; the
	// file is re-read when it changes. The environment variable
	// SXH_FAKE_SCRIPT supplies a path when this is empty.
	ScriptPath string `json:"script_path,omitempty"`

	// Models lists the provider's models with their capabilities and
	// prices (model.list, session.configure validation, cost). Without
	// it the provider offers its single Model.
	Models []ModelConfig `json:"models,omitempty"`
	// FallbackModel ("model", an alias, or "provider/model") serves a
	// turn once this provider keeps answering overloaded/unavailable
	// after retries. Empty disables the fallback.
	FallbackModel string `json:"fallback_model,omitempty"`
	// DiscoverModels lists further models from the endpoint's
	// GET /v1/models (openai and anthropic types). Results are cached;
	// figures the endpoint reports (max_input_tokens, max_output_tokens)
	// complete configured entries that leave them unset.
	DiscoverModels bool `json:"discover_models,omitempty"`
	// DiscoveryTimeout bounds one discovery request (default 3s).
	DiscoveryTimeout Duration `json:"discovery_timeout,omitempty"`
	// DiscoveryTTL is how long a discovered listing is served before it
	// is fetched again in the background (default 10m). The listing is
	// also kept on disk, so a restarted daemon lists models at once.
	DiscoveryTTL Duration `json:"discovery_ttl,omitempty"`
	// AllowedModels is the provider's allow list: when set, only the
	// models it names (ids, or patterns with * and ?) are offered and
	// accepted, whether they come from Models or from discovery.
	AllowedModels []string `json:"allowed_models,omitempty"`
	// APIKeyHelper is a shell command that prints the provider's API key
	// (Claude Code's apiKeyHelper, per provider). It runs when the key
	// is first needed, again once the key is older than APIKeyHelperTTL
	// (else CLAUDE_CODE_API_KEY_HELPER_TTL_MS in milliseconds, else 5m;
	// the old key serves while the command runs) and at once after a
	// request the endpoint refused as unauthorised. A provider with a
	// helper does not read api_key_env or a stored key
	// (application.providerKey).
	APIKeyHelper    string   `json:"api_key_helper,omitempty"`
	APIKeyHelperTTL Duration `json:"api_key_helper_ttl,omitempty"`
	// CustomHeadersHelper is a shell command that prints a JSON object
	// of headers to add to the provider's requests (Claude Code's
	// customHeadersHelper, per provider; headershelper.go).
	CustomHeadersHelper string `json:"custom_headers_helper,omitempty"`
	// EffortMap rewrites effort levels before they reach the adapter,
	// e.g. {"xhigh": "high"} for an endpoint that rejects xhigh. A level
	// mapped to "" sends no effort.
	EffortMap map[string]string `json:"effort_map,omitempty"`

	// Prompt caching on an openai provider (docs/daemon-settings.md,
	// docs/cc-parity/prompt-caching.md "Beyond Claude Code").
	//
	// CacheControl sends Claude Code's cache_control breakpoints on the
	// content parts of the chat messages, for the Claude models of
	// gateways such as LiteLLM and OpenRouter, which cache only what is
	// marked: "auto" (default) for the model ids that contain "claude"
	// (providers.NeedsCacheControl; Gemini models are left out, they
	// cache implicitly), true for every model, false never. A model's own
	// cacheControl (models[]) overrides it.
	CacheControl AutoBool `json:"cache_control,omitempty"`
	// PromptCacheKey sends OpenAI's prompt_cache_key (the session's
	// conversation id), which routes a conversation's requests to the
	// same prompt cache: "auto" (default) on api.openai.com and the
	// endpoints known to take it, true everywhere, false never.
	PromptCacheKey AutoBool `json:"prompt_cache_key,omitempty"`
	// PromptCacheRetention is OpenAI's prompt_cache_retention, sent with
	// the prompt cache key: "in_memory" or "24h" ("" sends none, the
	// endpoint's default).
	PromptCacheRetention string `json:"prompt_cache_retention,omitempty"`
	// MaxTokensField is the request field of an openai provider's output
	// limit: "max_tokens", "max_completion_tokens" (OpenAI's reasoning
	// models on api.openai.com and Azure take only this one) or "auto"
	// (default: max_completion_tokens for those models and endpoints,
	// max_tokens elsewhere; a request refused for its field is sent
	// again once with the other, which the provider then keeps).
	MaxTokensField string `json:"max_tokens_field,omitempty"`

	// Headers are extra request headers with literal values (not for
	// secrets). HeaderEnv maps a header to the environment variable that
	// holds its value. CustomHeadersEnv names an environment variable of
	// "Name: Value" lines, Claude Code's ANTHROPIC_CUSTOM_HEADERS format.
	// An Authorization (or, for anthropic, x-api-key) header replaces the
	// key header built from api_key_env. See headers.go.
	Headers          map[string]string `json:"headers,omitempty"`
	HeaderEnv        map[string]string `json:"header_env,omitempty"`
	CustomHeadersEnv string            `json:"custom_headers_env,omitempty"`

	// BaseURLEnv names the environment variable the base URL comes from
	// when the configuration gives none (ANTHROPIC_BASE_URL for an
	// anthropic provider). It is re-read per session, so a project's
	// settings "env" can point that project's requests elsewhere. Not
	// part of the file format.
	BaseURLEnv string `json:"-"`
}

func validateProviders(c *Config) error {
	if c.Providers.Default == "" || len(c.Providers.Registry) == 0 {
		return fmt.Errorf("config: providers.default and at least one provider are required")
	}
	if _, ok := c.Providers.Registry[c.Providers.Default]; !ok {
		return fmt.Errorf("config: default provider %q is not defined", c.Providers.Default)
	}
	names := map[string]bool{}
	for name := range c.Providers.Registry {
		names[name] = true
	}
	for name, p := range c.Providers.Registry {
		switch p.Type {
		case "fake", "openai", "anthropic", ProviderTypeUnconfigured:
		default:
			return fmt.Errorf("config: provider %q has unsupported type %q", name, p.Type)
		}
		if p.Model == "" && !p.DiscoverModels {
			return fmt.Errorf("config: provider %q requires a model (model, models or discoverModels)", name)
		}
		// A provider with no apiKeyEnv, apiKeyHelper or authorization
		// header relies on the key `sxh auth set <provider>` stores; a
		// request without one fails with an explanation
		// (providers.NoKeyError), not the configuration.
		if p.APIKeyHelper != "" && p.Type == "fake" {
			return fmt.Errorf("config: provider %q: apiKeyHelper needs an openai or anthropic provider", name)
		}
		for _, pat := range p.AllowedModels {
			if strings.TrimSpace(pat) == "" {
				return fmt.Errorf("config: provider %q: allowedModels has an empty entry", name)
			}
			if _, err := path.Match(pat, ""); err != nil {
				return fmt.Errorf("config: provider %q: allowedModels: invalid pattern %q", name, pat)
			}
		}
		if p.Model != "" && len(p.AllowedModels) > 0 && !p.Lists(p.Model) && !p.ModelAllowed(p.Model) {
			return fmt.Errorf("config: provider %q: its model %q is not in allowedModels", name, p.Model)
		}
		if err := validateHeaders(name, p); err != nil {
			return err
		}
		if p.ScriptPath != "" && p.Type != "fake" {
			return fmt.Errorf("config: provider %q: script_path is only valid for type fake", name)
		}
		if err := ValidateModels(name, p.Model, p.Models, p.FallbackModel, names); err != nil {
			return fmt.Errorf("config: %w", err)
		}
		if p.DiscoverModels && p.Type == "fake" {
			return fmt.Errorf("config: provider %q: discoverModels needs an openai or anthropic provider", name)
		}
		if err := validatePromptCache(name, p); err != nil {
			return err
		}
		for k := range p.EffortMap {
			if k == "" {
				return fmt.Errorf("config: provider %q: effort_map has an empty level", name)
			}
		}
	}
	return nil
}
