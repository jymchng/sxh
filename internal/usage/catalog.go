package usage

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
)

// anthropicVersion is sent with Anthropic model discovery requests.
const anthropicVersion = "2023-06-01"

// BuildCatalog builds the model catalog from the provider
// configuration: configured model entries (capabilities from config,
// else the id heuristic), optional endpoint discovery, the single
// default model, and fallback targets. hc is used for discovery (nil =
// netx.Client(0)).
func BuildCatalog(cfg *config.Config, hc *http.Client) *providers.Catalog {
	return BuildCatalogWithKeys(cfg, hc, nil)
}

// AddKeyFunc gives a provider's discovery requests its other key
// sources (application.Services.DiscoveryKey): its apiKeyHelper, then
// the key stored with `sxh auth set`.
type AddKeyFunc func(provider string) func(context.Context, http.Header) (http.Header, error)

// BuildCatalogWithKeys is BuildCatalog whose discovery requests take a
// key from addKey when their environment holds none.
func BuildCatalogWithKeys(cfg *config.Config, hc *http.Client, addKey AddKeyFunc) *providers.Catalog {
	specs := make([]providers.ProviderSpec, 0, len(cfg.Providers.Registry))
	for name, pc := range cfg.Providers.Registry {
		spec := providers.ProviderSpec{
			Name: name, Type: pc.Type, DefaultModel: pc.Model, FallbackModel: pc.FallbackModel,
			// The provider set up from the environment defaults as
			// Claude Code does: its "default" alias (opus[1m], moved
			// by ANTHROPIC_DEFAULT_OPUS_MODEL).
			ClaudeDefault: cfg.Providers.Detected && pc.Type == "anthropic" && pc.Model == config.DefaultAnthropicModel && len(pc.Models) == 0,
		}
		for _, mc := range pc.Models {
			spec.Models = append(spec.Models, modelInfo(name, pc.Type, priceClass(pc, mc), mc))
		}
		if len(pc.AllowedModels) > 0 {
			patterns := append([]string(nil), pc.AllowedModels...)
			spec.Allowed = func(id string) bool { return config.MatchModelPatterns(patterns, id) }
		}
		if pc.DiscoverModels {
			spec.Discoverer = discoverer(pc, hc)
			if spec.Discoverer != nil && cfg.DataDir != "" {
				spec.Discoverer.CachePath = ModelCachePath(cfg.DataDir, name)
			}
			if spec.Discoverer != nil && addKey != nil {
				spec.Discoverer.AddKey = addKey(name)
			}
		}
		specs = append(specs, spec)
	}
	return providers.NewCatalog(cfg.Providers.Default, specs...).WithOrder(cfg.Providers.Order)
}

// ModelCachePath is the file a provider's discovered model listing is
// kept in: <data_dir>/cache/models/<provider>.json.
func ModelCachePath(dataDir, provider string) string {
	return filepath.Join(dataDir, "cache", "models", provider+".json")
}

// modelInfo resolves one configured entry: stated capabilities win over
// the heuristic.
func modelInfo(provider, typ, priceTyp string, mc config.ModelConfig) providers.ModelInfo {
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
		RejectsDisabledThinking: mc.RejectsDisabledThinking && thinking,
		EffortCostIndex:         mc.EffortCostIndex,
		Pricing:                 pricing(priceTyp, mc.Pricing), Aliases: append([]string(nil), mc.Aliases...),
		Source: providers.SourceConfig,
	}
}

// priceClass is the provider type whose cache prices apply to model mc
// of pc: "anthropic" also for a Claude model an openai provider sends
// cache_control breakpoints for (a gateway in front of Anthropic,
// Bedrock or Vertex bills its cache reads and writes as Anthropic does).
func priceClass(pc config.ProviderConfig, mc config.ModelConfig) string {
	if pc.Type == "openai" && providers.NeedsCacheControl(mc.ID) {
		policy := providers.CacheControlPolicy{Force: pc.CacheControl.Ptr(), Models: pc.ModelCacheControl()}
		if policy.For(mc.ID) {
			return "anthropic"
		}
	}
	return pc.Type
}

// pricing converts a configured price list of a provider of type typ.
// Unset cache prices default, on an anthropic provider, to the Anthropic
// API's factors of the input price (a read a tenth, a five-minute write
// 1.25 times, a one-hour write twice) and elsewhere to the input price;
// an unset one-hour write price of a non-anthropic provider is the
// five-minute one (documented in docs/protocol/models.md).
func pricing(typ string, p *config.ModelPricing) *providers.Pricing {
	if p == nil {
		return nil
	}
	out := &providers.Pricing{
		InputPerMTok: p.InputPerMTok, OutputPerMTok: p.OutputPerMTok,
		CacheReadPerMTok: p.InputPerMTok, CacheWritePerMTok: p.InputPerMTok,
	}
	if typ == "anthropic" {
		out.CacheReadPerMTok = p.InputPerMTok * providers.CacheReadFactor
		out.CacheWritePerMTok = p.InputPerMTok * providers.CacheWrite5mFactor
		out.CacheWrite1hPerMTok = p.InputPerMTok * providers.CacheWrite1hFactor
	}
	if p.CacheReadPerMTok != nil {
		out.CacheReadPerMTok = *p.CacheReadPerMTok
	}
	if p.CacheWritePerMTok != nil {
		out.CacheWritePerMTok = *p.CacheWritePerMTok
		if typ != "anthropic" {
			out.CacheWrite1hPerMTok = 0
		}
	}
	if p.CacheWrite1hPerMTok != nil {
		out.CacheWrite1hPerMTok = *p.CacheWrite1hPerMTok
	}
	if p.Multiplier != nil {
		out.Multiplier = *p.Multiplier
	}
	return out
}

// discoverer builds the /v1/models client of an openai or anthropic
// provider (nil for other types).
func discoverer(pc config.ProviderConfig, hc *http.Client) *providers.Discoverer {
	d := &providers.Discoverer{Client: hc, Timeout: pc.DiscoveryTimeout.D(), TTL: pc.DiscoveryTTL.D()}
	d.URL, d.Header = discoveryRequest(pc, nil)
	if d.URL == "" {
		return nil
	}
	if pc.APIKeyHelper != "" && pc.APIKeyFrom(nil) == "" {
		// The helper's key is asked for at each fetch (it expires).
		d.Request = func(ctx context.Context) (string, http.Header) {
			return discoveryRequestKey(pc, nil, helperKey(ctx, pc))
		}
	}
	if hc == nil {
		// A session's settings "env" can change the key, headers and
		// base URL of its discovery requests (and their network).
		d.FromEnv = func(lookup netx.Lookup) (string, http.Header) { return discoveryRequest(pc, lookup) }
	}
	return d
}

// discoveryRequest is the listing URL and headers of a provider under
// lookup (nil = the process environment); "" for other types.
func discoveryRequest(pc config.ProviderConfig, lookup netx.Lookup) (string, http.Header) {
	key := pc.APIKeyFrom(lookup)
	return discoveryRequestKey(pc, lookup, key)
}

// helperKey is the key of the provider's apiKeyHelper ("" when it fails:
// the listing request then fails and says so).
func helperKey(ctx context.Context, pc config.ProviderConfig) string {
	key, _ := pc.HelperKey(ctx, false)
	return key
}

func discoveryRequestKey(pc config.ProviderConfig, lookup netx.Lookup, key string) (string, http.Header) {
	h := http.Header{}
	base := strings.TrimSuffix(pc.BaseURLFrom(lookup), "/")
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
		return "", nil
	}
	// Custom headers (header_env, custom_headers_env) apply to discovery
	// too; a configured credential header replaces the key header.
	if custom, err := pc.RequestHeadersFrom(lookup); err == nil && len(custom) > 0 {
		req := &http.Request{Header: h}
		if pc.Type == "anthropic" {
			providers.ApplyHeaders(req, custom, "x-api-key", "x-api-key", "Authorization")
		} else {
			providers.ApplyHeaders(req, custom, "Authorization", "Authorization")
		}
	}
	return url, h
}

// priceTable answers pricing lookups from configuration only, without
// discovery, so it is safe inside a commit hook (no network).
type priceTable map[string]*providers.Pricing

func newPriceTable(cfg *config.Config) priceTable {
	t := priceTable{}
	for name, pc := range cfg.Providers.Registry {
		for _, mc := range pc.Models {
			p := pricing(priceClass(pc, mc), mc.Pricing)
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
