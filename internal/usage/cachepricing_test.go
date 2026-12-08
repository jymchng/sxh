package usage

import (
	"testing"

	"github.com/sxh-io/sxh/internal/config"
)

// An anthropic model's unset cache prices are the Anthropic API's
// factors of its input price, as Claude Code prices them: read 0.1, a
// five-minute write 1.25, a one-hour write 2 (prompt-caching.md). Other
// providers keep the input price.
func TestCachePriceDefaults(t *testing.T) {
	p := pricing("anthropic", &config.ModelPricing{InputPerMTok: 8, OutputPerMTok: 40})
	if p.CacheReadPerMTok != 0.8 || p.CacheWritePerMTok != 10 || p.CacheWrite1hPerMTok != 16 {
		t.Fatalf("anthropic defaults = %+v", p)
	}
	w := 9.0
	p = pricing("anthropic", &config.ModelPricing{InputPerMTok: 8, CacheWritePerMTok: &w})
	if p.CacheWritePerMTok != 9 || p.CacheWrite1hPerMTok != 16 {
		t.Fatalf("anthropic with a 5m price = %+v", p)
	}
	p = pricing("openai", &config.ModelPricing{InputPerMTok: 2})
	if p.CacheReadPerMTok != 2 || p.CacheWritePerMTok != 2 || p.CacheWrite1hPerMTok != 0 {
		t.Fatalf("openai defaults = %+v", p)
	}
}

// CACHE-17: a Claude model an openai provider sends cache_control
// breakpoints for (a gateway in front of Anthropic) is priced with the
// Anthropic factors; a model without breakpoints keeps the input price.
func TestGatewayClaudeCachePrices(t *testing.T) {
	no, yes := config.AutoBoolFalse, config.AutoBoolTrue
	gw := config.ProviderConfig{Type: "openai", Models: []config.ModelConfig{
		{ID: "anthropic/claude-opus-5-5", Pricing: &config.ModelPricing{InputPerMTok: 8}},
		{ID: "gpt-6-luna", Pricing: &config.ModelPricing{InputPerMTok: 2}},
		{ID: "claude-off", CacheControl: no, Pricing: &config.ModelPricing{InputPerMTok: 8}},
		{ID: "gemini-2.5-pro", CacheControl: yes, Pricing: &config.ModelPricing{InputPerMTok: 2}},
	}}
	for i, want := range []string{"anthropic", "openai", "openai", "openai"} {
		if got := priceClass(gw, gw.Models[i]); got != want {
			t.Errorf("%s: price class %q, want %q", gw.Models[i].ID, got, want)
		}
	}
	gw.CacheControl = no
	if got := priceClass(gw, gw.Models[0]); got != "openai" {
		t.Errorf("provider cacheControl false: %q", got)
	}
	cfg := &config.Config{}
	cfg.Providers.Default = "gw"
	cfg.Providers.Registry = map[string]config.ProviderConfig{"gw": {Type: "openai", Models: gw.Models[:1]}}
	p := newPriceTable(cfg)["gw\x00anthropic/claude-opus-5-5"]
	if p == nil || p.CacheReadPerMTok != 0.8 || p.CacheWritePerMTok != 10 || p.CacheWrite1hPerMTok != 16 {
		t.Fatalf("price table = %+v", p)
	}
}
