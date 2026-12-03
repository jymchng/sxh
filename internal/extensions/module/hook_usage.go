package extmodule

import (
	"context"
	"math"
	"time"

	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/usage"
)

// promptCacheTTL is the prompt-cache lifetime assumed for
// prompt_cache_likely_expired: Claude Code's default 5-minute TTL (its
// 1-hour TTL is an Anthropic subscription feature sxh cannot detect).
const promptCacheTTL = 5 * time.Minute

// usageService returns the usage accounting of the daemon (nil when the
// usage module is not loaded).
func (m *Module) usageService() *usage.Service {
	if um := usage.FromServices(m.app); um != nil {
		return um.Usage()
	}
	return nil
}

// resumeUsage adds Claude Code's resume fields to a SessionStart input
// (EXT-24): seconds since the last response, its context window,
// whether the prompt cache has likely expired and, for a priced model,
// the estimated cost of writing that context to the cache again.
// Nothing is added when the session has no recorded model call.
func (m *Module) resumeUsage(ctx context.Context, sessionID string, p *hooks.Payload) {
	svc := m.usageService()
	if svc == nil {
		return
	}
	last, ok, err := svc.LastCall(ctx, sessionID)
	if err != nil || !ok {
		return
	}
	secs := int64(math.Max(0, math.Round(time.Since(last.At).Seconds())))
	tokens := last.ContextTokens
	expired := time.Duration(secs)*time.Second >= promptCacheTTL
	p.Model = last.Model
	p.SecondsSinceLastResponse = &secs
	p.ContextTokens = &tokens
	p.PromptCacheLikelyExpired = &expired
	if usd, ok := svc.CacheWriteUSD(ctx, last.Provider, last.Model, tokens); ok {
		usd = math.Round(usd*1e6) / 1e6
		p.EstimatedCacheWriteUSD = &usd
	}
}

// turnUsage returns the usage of a turn for a Stop hook input (nil when
// the provider reported none).
func (m *Module) turnUsage(ctx context.Context, sessionID, turnID string) *hooks.TurnUsage {
	svc := m.usageService()
	if svc == nil || turnID == "" {
		return nil
	}
	t, ok, err := svc.TurnTotals(ctx, sessionID, turnID)
	if err != nil || !ok {
		return nil
	}
	out := &hooks.TurnUsage{
		InputTokens: t.InputTokens, OutputTokens: t.OutputTokens,
		CacheReadInputTokens: t.CacheReadTokens, CacheCreationInputTokens: t.CacheWriteTokens,
		Requests: t.Requests,
	}
	if t.Priced {
		usd := float64(t.CostMicroUSD) / 1e6
		out.CostUSD = &usd
	}
	return out
}
