package usage

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
)

// anthropicVersion is sent with Anthropic model discovery requests.
const anthropicVersion = "2023-06-01"

// BuildCatalog builds the model catalog from the provider
// configuration: configured model entries (capabilities from config,
// else the id heuristic), optional endpoint discovery, the single
// default model, and fallback targets. hc is used for discovery (nil =
// http.DefaultClient).
func BuildCatalog(cfg *config.Config, hc *http.Client) *providers.Catalog {
	specs := make([]providers.ProviderSpec, 0, len(cfg.Providers.Registry))
	for name, pc := range cfg.Providers.Registry {
		spec := providers.ProviderSpec{
			Name: name, Type: pc.Type, DefaultModel: pc.Model, FallbackModel: pc.FallbackModel,
		}
		for _, mc := range pc.Models {
			spec.Models = append(spec.Models, modelInfo(name, pc.Type, mc))
		}
		if pc.DiscoverModels {
			spec.Discoverer = discoverer(pc, hc)
		}
		specs = append(specs, spec)
	}
	return providers.NewCatalog(cfg.Providers.Default, specs...)
}

// modelInfo resolves one configured entry: stated capabilities win over
// the heuristic.
func modelInfo(provider, typ string, mc config.ModelConfig) providers.ModelInfo {
	effort, thinking, mode := providers.GuessCapabilities(typ, mc.ID)
	if mc.SupportsEffort != nil {
		effort = *mc.SupportsEffort
	}
	if mc.SupportsThinking != nil {
		thinking = *mc.SupportsThinking
	}
	if mc.ThinkingMode != "" {
		mode = mc.ThinkingMode
	}
	if !effort {
		mode = providers.ThinkingNone
	}
	return providers.ModelInfo{
		Provider: provider, ID: mc.ID, Display: mc.Display,
		ContextWindow: mc.ContextWindow, MaxOutput: mc.MaxOutput,
		SupportsEffort: effort, SupportsThinking: thinking, ThinkingMode: mode,
		Pricing: pricing(mc.Pricing), Aliases: append([]string(nil), mc.Aliases...),
		Source: providers.SourceConfig,
	}
}

// pricing converts a configured price list. Unset cache prices default
// to the input price (documented in docs/protocol/models.md).
func pricing(p *config.ModelPricing) *providers.Pricing {
	if p == nil {
		return nil
	}
	out := &providers.Pricing{
		InputPerMTok: p.InputPerMTok, OutputPerMTok: p.OutputPerMTok,
		CacheReadPerMTok: p.InputPerMTok, CacheWritePerMTok: p.InputPerMTok,
	}
	if p.CacheReadPerMTok != nil {
		out.CacheReadPerMTok = *p.CacheReadPerMTok
	}
	if p.CacheWritePerMTok != nil {
		out.CacheWritePerMTok = *p.CacheWritePerMTok
	}
	if p.Multiplier != nil {
		out.Multiplier = *p.Multiplier
	}
	return out
}

// discoverer builds the /v1/models client of an openai or anthropic
// provider (nil for other types).
func discoverer(pc config.ProviderConfig, hc *http.Client) *providers.Discoverer {
	key := ""
	if pc.APIKeyEnv != "" {
		key = os.Getenv(pc.APIKeyEnv)
	}
	h := http.Header{}
	base := strings.TrimSuffix(pc.BaseURL, "/")
	var url string
	switch pc.Type {
	case "openai":
		if base == "" {
			base = "https://api.openai.com/v1"
		}
		url = base + "/models"
		if key != "" {
			h.Set("Authorization", "Bearer "+key)
		}
	case "anthropic":
		if base == "" {
			base = "https://api.anthropic.com"
		}
		url = base + "/v1/models?limit=1000"
		if key != "" {
			h.Set("x-api-key", key)
		}
		h.Set("anthropic-version", anthropicVersion)
	default:
		return nil
	}
	return &providers.Discoverer{URL: url, Header: h, Client: hc, Timeout: pc.DiscoveryTimeout.D()}
}

// priceTable answers pricing lookups from configuration only, without
// discovery, so it is safe inside a commit hook (no network).
type priceTable map[string]*providers.Pricing

func newPriceTable(cfg *config.Config) priceTable {
	t := priceTable{}
	for name, pc := range cfg.Providers.Registry {
		for _, mc := range pc.Models {
			p := pricing(mc.Pricing)
			if p == nil {
				continue
			}
			t[name+"\x00"+mc.ID] = p
			for _, a := range mc.Aliases {
				t[name+"\x00"+a] = p
			}
		}
	}
	return t
}

func (t priceTable) lookup(_ context.Context, provider, model string) *providers.Pricing {
	return t[provider+"\x00"+model]
}

// defaultAnthropicCacheTTL is the lifetime of an Anthropic prompt-cache
// entry (the 5-minute tier, refreshed on every read).
const defaultAnthropicCacheTTL = 5 * time.Minute

// cacheTTL returns a provider's prompt-cache lifetime: the configured
// prompt_cache_ttl, else 5m for type anthropic, else 0 (unknown).
func cacheTTL(cfg *config.Config, provider string) time.Duration {
	pc, ok := cfg.Providers.Registry[provider]
	if !ok {
		return 0
	}
	if d := pc.PromptCacheTTL.D(); d > 0 {
		return d
	}
	if pc.Type == "anthropic" {
		return defaultAnthropicCacheTTL
	}
	return 0
}

// publicBaseURL returns a provider's endpoint for display: the
// configured base_url (or the default of its type) without credentials,
// query or fragment.
func publicBaseURL(pc config.ProviderConfig) string {
	base := strings.TrimSuffix(pc.BaseURL, "/")
	if base == "" {
		switch pc.Type {
		case "openai":
			base = "https://api.openai.com/v1"
		case "anthropic":
			base = "https://api.anthropic.com"
		default:
			return ""
		}
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return ""
	}
	u.User, u.RawQuery, u.Fragment = nil, "", ""
	return u.String()
}
