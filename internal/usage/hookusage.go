package usage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// HookUsage holds the usage figures carried by hook inputs (EXT-24):
// the last model call of a session and the totals of one turn. Nothing
// here is estimated except the re-caching cost, which needs a price.

// LastCall is the most recent model call of a session.
type LastCall struct {
	Provider, Model string
	// ContextTokens is the window of that call: input + cache read +
	// cache write + output (Claude Code's context_tokens).
	ContextTokens int64
	At            time.Time
}

// LastCall returns the session's most recent recorded model call (ok
// false when there is none).
func (s *Service) LastCall(ctx context.Context, sessionID string) (LastCall, bool, error) {
	var (
		out                            LastCall
		in, outTok, cacheRead, cacheWr int64
		created                        int64
	)
	err := s.db.QueryRowContext(ctx, `SELECT provider, model, input_tokens, output_tokens,
		cache_read_tokens, cache_write_tokens, created_at
		FROM usage_records WHERE session_id=? ORDER BY created_at DESC, rowid DESC LIMIT 1`, sessionID).
		Scan(&out.Provider, &out.Model, &in, &outTok, &cacheRead, &cacheWr, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return LastCall{}, false, nil
	}
	if err != nil {
		return LastCall{}, false, fmt.Errorf("usage: last call: %w", err)
	}
	out.ContextTokens = in + cacheRead + cacheWr + outTok
	out.At = time.Unix(0, created)
	return out, true, nil
}

// TurnUsage is the usage of one turn.
type TurnUsage struct {
	InputTokens, OutputTokens         int64
	CacheReadTokens, CacheWriteTokens int64
	Requests                          int64
	Priced                            bool
	CostMicroUSD                      int64
}

// TurnTotals sums the recorded calls of one turn (ok false when the
// turn reported no usage).
func (s *Service) TurnTotals(ctx context.Context, sessionID, turnID string) (TurnUsage, bool, error) {
	var (
		t      TurnUsage
		priced int64
	)
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0),
		COALESCE(SUM(cache_read_tokens),0), COALESCE(SUM(cache_write_tokens),0), COUNT(*),
		COALESCE(SUM(priced),0), COALESCE(SUM(cost_micro_usd),0)
		FROM usage_records WHERE session_id=? AND turn_id=?`, sessionID, turnID).
		Scan(&t.InputTokens, &t.OutputTokens, &t.CacheReadTokens, &t.CacheWriteTokens, &t.Requests, &priced, &t.CostMicroUSD)
	if err != nil {
		return TurnUsage{}, false, fmt.Errorf("usage: turn totals: %w", err)
	}
	if t.Requests == 0 {
		return TurnUsage{}, false, nil
	}
	t.Priced = priced == t.Requests
	return t, true, nil
}

// CacheWriteUSD estimates the cost of writing tokens to the prompt
// cache on a model (ok false when the model has no price list, or its
// list has no cache-write price).
func (s *Service) CacheWriteUSD(ctx context.Context, provider, model string, tokens int64) (float64, bool) {
	if s.pricer == nil {
		return 0, false
	}
	p := s.pricer(ctx, provider, model)
	if p == nil || p.CacheWritePerMTok <= 0 {
		return 0, false
	}
	return float64(tokens) / 1e6 * p.CacheWritePerMTok * p.Factor(), true
}
