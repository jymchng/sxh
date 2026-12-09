package usage

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/events"
)

// Usage series on /metrics (HEAD-22): Claude Code's OTel metrics
// claude_code.token.usage (type input, output, cacheRead, cacheCreation)
// and claude_code.cost.usage, as pull counters on the daemon's own
// endpoint. Nothing is pushed anywhere.
//
//	sxh_tokens_total{type, model, provider, session_kind}
//	sxh_cost_usd_total{model, provider, session_kind}   priced requests only
//	sxh_model_requests_total{model, provider, session_kind}
//
// type is input, output, cache_read or cache_write (input excludes the
// cache figures); session_kind is main or child.
const (
	MetricTokens   = "sxh_tokens_total"
	MetricCostUSD  = "sxh_cost_usd_total"
	MetricRequests = "sxh_model_requests_total"
)

// registerMetrics counts every committed usage.recorded.
func (m *Module) registerMetrics() {
	m.app.OnEvent(event.UsageRecorded, func(ctx context.Context, env events.Envelope) {
		reg := m.app.Metrics()
		if reg == nil {
			return
		}
		var p struct {
			Provider     string `json:"provider"`
			Model        string `json:"model"`
			Input        int64  `json:"input_tokens"`
			Output       int64  `json:"output_tokens"`
			CacheRead    int64  `json:"cache_read_tokens"`
			CacheWrite   int64  `json:"cache_write_tokens"`
			Priced       bool   `json:"priced"`
			CostMicroUSD int64  `json:"cost_micro_usd"`
		}
		if json.Unmarshal(env.Payload, &p) != nil {
			return
		}
		kind := "main"
		if m.facts(ctx, env.SessionID).subagent {
			kind = "child"
		}
		labels := []string{"model", p.Model, "provider", p.Provider, "session_kind", kind}
		for _, t := range []struct {
			name string
			n    int64
		}{{"input", p.Input}, {"output", p.Output}, {"cache_read", p.CacheRead}, {"cache_write", p.CacheWrite}} {
			if t.n > 0 {
				reg.AddCounter(MetricTokens, float64(t.n), append([]string{"type", t.name}, labels...)...)
			}
		}
		reg.IncCounter(MetricRequests, labels...)
		if p.Priced {
			reg.AddCounter(MetricCostUSD, float64(p.CostMicroUSD)/1e6, labels...)
		}
	})
}
