// Package usage records the token usage and cost of model calls and
// answers the usage queries of the protocol (session.usage,
// runtime.usage, the session_totals carried by usage.recorded).
//
// Nothing here is estimated: figures come from provider usage reports,
// cost exists only for models with a configured price list, and line
// counts only for edits whose delta is derivable.
package usage

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// Pricer returns the price list of a model, or nil when none is known.
type Pricer func(ctx context.Context, provider, model string) *providers.Pricing

// Service records and reports usage.
type Service struct {
	db     sqlite.Runner
	repo   sqlite.UsageRepo
	pricer Pricer
	now    func() time.Time
	// ttl returns a provider's prompt-cache lifetime (0 = unknown); nil
	// means unknown for every provider.
	ttl func(provider string) time.Duration
	// limits holds the provider-reported rate limits (nil = none).
	limits *providers.LimitTracker
}

// SetCacheTTL installs the prompt-cache lifetime lookup.
func (s *Service) SetCacheTTL(f func(provider string) time.Duration) { s.ttl = f }

// SetLimits installs the rate-limit tracker.
func (s *Service) SetLimits(t *providers.LimitTracker) { s.limits = t }

func (s *Service) cacheTTL(provider string) time.Duration {
	if s.ttl == nil {
		return 0
	}
	return s.ttl(provider)
}

// New builds a service reading through db (the connection pool). pricer
// may be nil (everything is then unpriced).
func New(db sqlite.Runner, pricer Pricer) *Service {
	return &Service{db: db, pricer: pricer, now: time.Now}
}

// Call is one completed model call.
type Call struct {
	SessionID        string
	TurnID           string
	Iteration        int
	Provider         string
	Model            string
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	DurationMS       int64
	StopReason       string
	// Purpose is "" for a conversation call, else PurposeCompaction,
	// PurposeSideQuery or PurposeTitle.
	Purpose string
	// Effort is the effort sent with the call.
	Effort string
	// Hint is the request change the caller noticed since the session's
	// previous conversation call (zero = none noticed). It names the
	// cause of a prompt-cache miss, should this call be one.
	Hint CacheHint
}

// Purposes of a model call other than the conversation loop.
const (
	PurposeCompaction = "compaction"
	PurposeSideQuery  = "side_query"
	PurposeTitle      = "title"
)

// Recorded is the outcome of recording a call.
type Recorded struct {
	Priced       bool
	CostMicroUSD int64
	// Miss is set when the call was a prompt-cache miss; Rebuild when it
	// rebuilt the cache after a compaction.
	Miss    *dto.CacheMiss
	Rebuild bool
	// SessionTotals are the session's totals including this call.
	SessionTotals dto.UsageTotals
}

// RecordTx prices and stores one call and returns the session totals. r
// must be the transaction that also appends the usage.recorded event, so
// the record and its event commit together.
func (s *Service) RecordTx(ctx context.Context, r sqlite.Runner, c Call) (Recorded, error) {
	if c.SessionID == "" {
		return Recorded{}, fmt.Errorf("usage: session id is required")
	}
	rec := &sqlite.UsageRecord{
		SessionID: c.SessionID, TurnID: c.TurnID, Iteration: c.Iteration,
		Provider: c.Provider, Model: c.Model,
		InputTokens: c.InputTokens, OutputTokens: c.OutputTokens,
		CacheReadTokens: c.CacheReadTokens, CacheWriteTokens: c.CacheWriteTokens,
		DurationMS: c.DurationMS, StopReason: c.StopReason,
		Purpose: c.Purpose, Effort: c.Effort, CreatedAt: s.now(),
	}
	var out Recorded
	if c.Purpose == "" {
		cc, err := s.repo.CacheContextTx(ctx, r, c.SessionID)
		if err != nil {
			return Recorded{}, err
		}
		miss, rebuild := judgeCache(c, cc, rec.CreatedAt, s.cacheTTL(c.Provider))
		if miss != nil {
			rec.CacheMissTokens, rec.CacheMissCause, rec.CacheMissDetail = miss.Tokens, miss.Cause, miss.Detail
			out.Miss = miss
		}
		rec.CacheRebuild, out.Rebuild = rebuild, rebuild
	}
	if s.pricer != nil {
		if p := s.pricer(ctx, c.Provider, c.Model); p != nil {
			rec.Priced = true
			rec.CostMicroUSD = p.CostMicroUSD(c.InputTokens, c.OutputTokens, c.CacheReadTokens, c.CacheWriteTokens)
			out.Priced, out.CostMicroUSD = true, rec.CostMicroUSD
		}
	}
	if err := s.repo.InsertTx(ctx, r, rec); err != nil {
		return Recorded{}, err
	}
	t, err := s.repo.TotalsTx(ctx, r, []string{c.SessionID})
	if err != nil {
		return Recorded{}, err
	}
	out.SessionTotals = Totals(t)
	return out, nil
}

// EnrichEvent is the usage.recorded commit hook: it reads the call from
// the event payload written by the agent loop ({turn_id, iteration,
// provider, model, input_tokens, output_tokens, cache_read_tokens,
// cache_write_tokens, duration_ms, stop_reason}), records it through r
// and adds `priced`, `cost_micro_usd` (priced calls only) and
// `session_totals` to the payload.
func (s *Service) EnrichEvent(ctx context.Context, r sqlite.Runner, sessionID string, payload map[string]any) error {
	c := Call{
		SessionID:        sessionID,
		TurnID:           str(payload["turn_id"]),
		Iteration:        int(num(payload["iteration"])),
		Provider:         str(payload["provider"]),
		Model:            str(payload["model"]),
		InputTokens:      num(payload["input_tokens"]),
		OutputTokens:     num(payload["output_tokens"]),
		CacheReadTokens:  num(payload["cache_read_tokens"]),
		CacheWriteTokens: num(payload["cache_write_tokens"]),
		DurationMS:       num(payload["duration_ms"]),
		StopReason:       str(payload["stop_reason"]),
		Purpose:          str(payload["purpose"]),
		Effort:           str(payload["effort"]),
	}
	if h, ok := payload[cacheHintKey].(CacheHint); ok {
		c.Hint = h
	}
	delete(payload, cacheHintKey)
	rec, err := s.RecordTx(ctx, r, c)
	if err != nil {
		return err
	}
	if rec.Miss != nil {
		payload["cache_miss"] = rec.Miss
	}
	if rec.Rebuild {
		payload["cache_rebuild"] = true
	}
	if l := s.Limits(c.Provider); len(l) > 0 {
		payload["rate_limits"] = l
	}
	payload["priced"] = rec.Priced
	if rec.Priced {
		payload["cost_micro_usd"] = rec.CostMicroUSD
	} else {
		delete(payload, "cost_micro_usd")
	}
	payload["session_totals"] = rec.SessionTotals
	return nil
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func num(v any) int64 {
	switch n := v.(type) {
	case int:
		return int64(n)
	case int32:
		return int64(n)
	case int64:
		return n
	case float64:
		return int64(n)
	case json.Number:
		i, _ := n.Int64()
		return i
	}
	return 0
}

// Totals converts storage totals to the wire shape.
func Totals(t sqlite.UsageTotals) dto.UsageTotals {
	out := dto.UsageTotals{
		Input: t.InputTokens, Output: t.OutputTokens,
		CacheRead: t.CacheReadTokens, CacheWrite: t.CacheWriteTokens,
		APIMS: t.APIMS, Requests: t.Requests,
		Priced:           t.Requests > 0 && t.PricedRequests == t.Requests,
		UnpricedRequests: t.Requests - t.PricedRequests,
	}
	if t.PricedRequests > 0 {
		c := t.CostMicroUSD
		out.CostMicroUSD = &c
	}
	return out
}

// SessionTotals returns a session's own totals (children excluded).
func (s *Service) SessionTotals(ctx context.Context, sessionID string) (dto.UsageTotals, error) {
	t, err := s.repo.TotalsTx(ctx, s.db, []string{sessionID})
	if err != nil {
		return dto.UsageTotals{}, err
	}
	return Totals(t), nil
}

// MaxByTurn bounds the by_turn list of a session report (most recent).
const MaxByTurn = 500

// Session builds the session.usage report. With includeChildren the
// usage of the sessions spawned by this one (subagents, transitively) is
// rolled into every figure.
func (s *Service) Session(ctx context.Context, sessionID string, includeChildren bool) (*dto.SessionUsageResult, error) {
	ids := []string{sessionID}
	out := &dto.SessionUsageResult{SessionID: sessionID, IncludeChildren: includeChildren}
	if includeChildren {
		kids, err := s.repo.DescendantSessionIDsTx(ctx, s.db, sessionID)
		if err != nil {
			return nil, err
		}
		out.Children = kids
		ids = append(ids, kids...)
	}
	t, err := s.repo.TotalsTx(ctx, s.db, ids)
	if err != nil {
		return nil, err
	}
	out.Totals = Totals(t)
	out.APIMS = t.APIMS

	bm, err := s.repo.ByModelTx(ctx, s.db, ids)
	if err != nil {
		return nil, err
	}
	out.ByModel = s.modelUsage(ctx, bm)

	bt, err := s.repo.ByTurnTx(ctx, s.db, ids, MaxByTurn)
	if err != nil {
		return nil, err
	}
	out.ByTurn = make([]dto.TurnUsage, 0, len(bt))
	for _, x := range bt {
		out.ByTurn = append(out.ByTurn, dto.TurnUsage{
			TurnID: x.TurnID, SessionID: x.SessionID, At: x.First, UsageTotals: Totals(x.UsageTotals),
		})
	}

	// Wall time is the session's own turns: child sessions run inside
	// the parent's turns, adding them would count that time twice.
	wall, err := s.repo.TurnWallTx(ctx, s.db, []string{sessionID}, s.now())
	if err != nil {
		return nil, err
	}
	out.WallMS = wall

	lines, err := s.repo.LineTotalsTx(ctx, s.db, ids)
	if err != nil {
		return nil, err
	}
	if lines.Calls > lines.Unknown {
		a, r := lines.Added, lines.Removed
		out.LinesAdded, out.LinesRemoved = &a, &r
		out.LinesPartial = lines.Unknown > 0
	}
	pc, err := s.PromptCache(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	out.PromptCache = pc
	seen := map[string]bool{}
	for _, m := range out.ByModel {
		if !seen[m.Provider] {
			seen[m.Provider] = true
			out.Limits = append(out.Limits, s.Limits(m.Provider)...)
		}
	}
	return out, nil
}

// Runtime builds the runtime.usage report over every session. A zero
// since covers the whole history.
func (s *Service) Runtime(ctx context.Context, since time.Time) (*dto.RuntimeUsageResult, error) {
	t, sessions, err := s.repo.RuntimeTotalsTx(ctx, s.db, since)
	if err != nil {
		return nil, err
	}
	bm, err := s.repo.RuntimeByModelTx(ctx, s.db, since)
	if err != nil {
		return nil, err
	}
	out := &dto.RuntimeUsageResult{Totals: Totals(t), ByModel: s.modelUsage(ctx, bm), Sessions: sessions}
	for _, p := range s.limits.Providers() {
		out.Limits = append(out.Limits, s.Limits(p)...)
	}
	if !since.IsZero() {
		u := since.UTC()
		out.Since = &u
	}
	return out, nil
}

// modelUsage converts per-model aggregates, stating each row's cost
// basis and the multiplier configured for the model today.
func (s *Service) modelUsage(ctx context.Context, in []sqlite.UsageByModel) []dto.ModelUsage {
	out := make([]dto.ModelUsage, 0, len(in))
	for _, m := range in {
		row := dto.ModelUsage{Provider: m.Provider, Model: m.Model, UsageTotals: Totals(m.UsageTotals)}
		switch {
		case m.PricedRequests == 0:
			row.CostBasis = dto.CostBasisUnpriced
		case m.PricedRequests == m.Requests:
			row.CostBasis = dto.CostBasisConfigured
		default:
			row.CostBasis = dto.CostBasisPartial
		}
		if s.pricer != nil && m.PricedRequests > 0 {
			if p := s.pricer(ctx, m.Provider, m.Model); p != nil && p.EffectiveMultiplier() != 1 {
				row.Multiplier = p.EffectiveMultiplier()
			}
		}
		out = append(out, row)
	}
	return out
}

// Limits returns a provider's reported rate limits in wire shape.
func (s *Service) Limits(provider string) []dto.ProviderLimit {
	var out []dto.ProviderLimit
	for _, l := range s.limits.Get(provider) {
		d := dto.ProviderLimit{Provider: provider, Limit: l.Name, ObservedAt: l.ObservedAt.UTC()}
		if l.HasLimit {
			v := l.Limit
			d.Max = &v
		}
		if l.HasRemaining {
			v := l.Remaining
			d.Remaining = &v
		}
		if pct, ok := l.UsedPercent(); ok {
			d.UsedPercentage = &pct
		}
		if !l.ResetsAt.IsZero() {
			t := l.ResetsAt.UTC()
			d.ResetsAt = &t
		}
		out = append(out, d)
	}
	return out
}

// RecordLines stores the line delta of one successful file-writing tool
// call. known=false records that a write happened whose delta is
// unknown.
func (s *Service) RecordLines(ctx context.Context, sessionID, turnID, callID, tool string, known bool, added, removed int64) error {
	return s.RecordLinesTx(ctx, s.db, sessionID, turnID, callID, tool, known, added, removed)
}

// RecordLinesTx is RecordLines through r (the transaction committing the
// call's tool_result).
func (s *Service) RecordLinesTx(ctx context.Context, r sqlite.Runner, sessionID, turnID, callID, tool string, known bool, added, removed int64) error {
	return s.repo.InsertLineChangeTx(ctx, r, &sqlite.LineChange{
		SessionID: sessionID, TurnID: turnID, CallID: callID, Tool: tool,
		Known: known, Added: added, Removed: removed,
	})
}

// LineDelta derives the lines added and removed by replacing old with
// new text (an edit_file style replacement): identical leading and
// trailing lines are not counted.
func LineDelta(oldText, newText string) (added, removed int64) {
	a, b := splitLines(oldText), splitLines(newText)
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a, b = a[1:], b[1:]
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	return int64(len(b)), int64(len(a))
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// ParseSince parses the runtime.usage `since` parameter: an RFC 3339
// timestamp or a duration back from now ("24h", "7d").
func ParseSince(v string, now time.Time) (time.Time, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, nil
	}
	if strings.HasSuffix(v, "d") {
		var days int
		if _, err := fmt.Sscanf(v, "%dd", &days); err == nil && days > 0 && fmt.Sprintf("%dd", days) == v {
			return now.Add(-time.Duration(days) * 24 * time.Hour), nil
		}
	}
	if d, err := time.ParseDuration(v); err == nil && d > 0 {
		return now.Add(-d), nil
	}
	return time.Time{}, fmt.Errorf("since must be an RFC 3339 timestamp or a positive duration such as 24h or 7d")
}
