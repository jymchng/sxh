package usage

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/settings"
)

// The modelPricing setting of Claude Code (managed settings only):
// "Price usage at your organization's contracted rates instead of list
// price". overrides maps a model id to its USD-per-million-token rates
// (input, output, cacheRead, cacheWrite5m and cacheWrite1h, or the
// legacy cacheWrite for both, and a longPrompt row for prompts above a
// size); multiplier scales the price of the other models. It changes every spend figure (/usage, the status line,
// total_cost_usd, --max-budget-usd).

// managedPricer wraps the providers' price table with modelPricing.
func (m *Module) managedPricer(base Pricer) Pricer {
	return func(ctx context.Context, provider, model string) *providers.Pricing {
		p := base(ctx, provider, model)
		snap, err := m.app.Settings(ctx, "")
		if err != nil || snap == nil {
			return p
		}
		return applyModelPricing(p, snap, model)
	}
}

func applyModelPricing(p *providers.Pricing, snap *settings.Snapshot, model string) *providers.Pricing {
	managed := func(key string) any {
		if e := snap.Entry(key); e != nil && e.Set && e.Scope == settings.ScopeManaged {
			return e.Value
		}
		return nil
	}
	var rows map[string]map[string]any
	if v := managed("modelPricing.overrides"); v != nil {
		// The value of a record key is kept as JSON text.
		if b, err := json.Marshal(v); err == nil {
			_ = json.Unmarshal(b, &rows)
		}
	}
	if rows != nil {
		if row := rows[model]; row != nil {
			num := func(k string) (float64, bool) { f, ok := row[k].(float64); return f, ok }
			out := &providers.Pricing{}
			out.InputPerMTok, _ = num("input")
			out.OutputPerMTok, _ = num("output")
			out.CacheReadPerMTok, _ = num("cacheRead")
			if w, ok := num("cacheWrite"); ok {
				out.CacheWritePerMTok, out.CacheWrite1hPerMTok = w, w
			}
			if w, ok := num("cacheWrite5m"); ok {
				out.CacheWritePerMTok = w
			}
			if w, ok := num("cacheWrite1h"); ok {
				out.CacheWrite1hPerMTok = w
			}
			if lp, _ := row["longPrompt"].(map[string]any); lp != nil {
				f := func(k string) float64 { v, _ := lp[k].(float64); return v }
				if above := int64(f("abovePromptTokens")); above > 0 {
					out.LongPromptAbove = above
					out.LongPrompt = &providers.Pricing{InputPerMTok: f("input"), OutputPerMTok: f("output"), CacheReadPerMTok: f("cacheRead"),
						CacheWritePerMTok: f("cacheWrite5m"), CacheWrite1hPerMTok: f("cacheWrite1h")}
				}
			}
			return out
		}
	}
	if f, ok := managed("modelPricing.multiplier").(float64); ok && f > 0 && p != nil {
		c := *p
		c.Multiplier = c.Factor() * f
		return &c
	}
	return p
}
