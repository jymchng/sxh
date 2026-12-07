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
