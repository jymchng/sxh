package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
)

// UsageRecord is the token usage of one completed model call.
type UsageRecord struct {
	ID               string
	SessionID        string
	TurnID           string
	Iteration        int
	Provider         string
	Model            string
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	// DurationMS is the API time of the call (request to stream end).
	DurationMS int64
	// Priced is true when a price list was known at call time; only then
	// is CostMicroUSD meaningful.
	Priced       bool
	CostMicroUSD int64
	StopReason   string
	CreatedAt    time.Time
	// Purpose is "" for a call of the conversation loop, else
	// "compaction", "side_query" or "title".
	Purpose string
	// Effort is the effort level sent with the call ("" = none).
	Effort string
	// CacheMissTokens > 0 marks a prompt-cache miss: prompt tokens the
	// call re-processed although an earlier call had put them in the
	// provider's cache. CacheMissCause and CacheMissDetail say why.
	CacheMissTokens int64
	CacheMissCause  string
	CacheMissDetail string
	// CacheRebuild marks an expected rebuild (first call after a
	// compaction).
	CacheRebuild bool
}

// UsageTotals aggregates usage records. The four token figures are
// disjoint. CostMicroUSD covers the priced requests only.
type UsageTotals struct {
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	CostMicroUSD     int64
	APIMS            int64
	Requests         int64
	PricedRequests   int64
}

// UsageByModel is one (provider, model) aggregate.
type UsageByModel struct {
	Provider string
	Model    string
	UsageTotals
}

// UsageByTurn is one turn's aggregate.
type UsageByTurn struct {
	SessionID string
	TurnID    string
	First     time.Time
	UsageTotals
}

// LineChange is the line delta of one file-writing tool call.
type LineChange struct {
	SessionID string
	TurnID    string
	CallID    string
	Tool      string
	// Known is false when the call wrote a file but its line counts could
	// not be derived.
	Known   bool
	Added   int64
	Removed int64
}

// LineTotals aggregates line changes. Calls counts every recorded write;
// Unknown counts those without derivable line counts.
type LineTotals struct {
	Added   int64
	Removed int64
	Calls   int64
	Unknown int64
}

// UsageRepo persists usage accounting (migration 0008). It is stateless;
// methods take a Runner like every other repository.
type UsageRepo struct{}

// InsertTx stores one usage record.
func (UsageRepo) InsertTx(ctx context.Context, r Runner, u *UsageRecord) error {
	if u.ID == "" {
		u.ID = domain.NewID("usg")
	}
	if u.CreatedAt.IsZero() {
		u.CreatedAt = now()
	}
	priced := 0
	if u.Priced {
		priced = 1
	}
	rebuild := 0
	if u.CacheRebuild {
		rebuild = 1
	}
	_, err := r.ExecContext(ctx, `INSERT INTO usage_records
		(id, session_id, turn_id, iteration, provider, model, input_tokens, output_tokens,
		 cache_read_tokens, cache_write_tokens, duration_ms, priced, cost_micro_usd, stop_reason, created_at,
		 purpose, effort, cache_miss_tokens, cache_miss_cause, cache_miss_detail, cache_rebuild)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		u.ID, u.SessionID, u.TurnID, u.Iteration, u.Provider, u.Model, u.InputTokens, u.OutputTokens,
		u.CacheReadTokens, u.CacheWriteTokens, u.DurationMS, priced, u.CostMicroUSD, u.StopReason, nano(u.CreatedAt),
		u.Purpose, u.Effort, u.CacheMissTokens, u.CacheMissCause, u.CacheMissDetail, rebuild)
	if err != nil {
		return fmt.Errorf("sqlite: insert usage record: %w", err)
	}
	return nil
}

const usageSums = `COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0),
	COALESCE(SUM(cache_read_tokens),0), COALESCE(SUM(cache_write_tokens),0),
	COALESCE(SUM(CASE WHEN priced=1 THEN cost_micro_usd ELSE 0 END),0),
	COALESCE(SUM(duration_ms),0), COUNT(*), COALESCE(SUM(priced),0)`

func (t *UsageTotals) dest() []any {
	return []any{&t.InputTokens, &t.OutputTokens, &t.CacheReadTokens, &t.CacheWriteTokens,
		&t.CostMicroUSD, &t.APIMS, &t.Requests, &t.PricedRequests}
}

// sessionFilter renders "session_id IN (?,...)"; an empty list matches
// nothing.
func sessionFilter(column string, ids []string) (string, []any) {
	if len(ids) == 0 {
		return "1=0", nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return column + " IN (?" + strings.Repeat(",?", len(ids)-1) + ")", args
}

// TotalsTx aggregates the records of the given sessions.
func (UsageRepo) TotalsTx(ctx context.Context, r Runner, sessionIDs []string) (UsageTotals, error) {
	where, args := sessionFilter("session_id", sessionIDs)
	var t UsageTotals
	err := r.QueryRowContext(ctx, `SELECT `+usageSums+` FROM usage_records WHERE `+where, args...).Scan(t.dest()...)
	if err != nil {
		return UsageTotals{}, fmt.Errorf("sqlite: usage totals: %w", err)
	}
	return t, nil
}

// RuntimeTotalsTx aggregates every record created at or after since (the
// zero time means all records). It also reports how many sessions
// contributed.
func (UsageRepo) RuntimeTotalsTx(ctx context.Context, r Runner, since time.Time) (UsageTotals, int64, error) {
	var (
		t        UsageTotals
		sessions int64
		floor    int64
	)
	if !since.IsZero() {
		floor = nano(since)
	}
	dest := append(t.dest(), &sessions)
	err := r.QueryRowContext(ctx, `SELECT `+usageSums+`, COUNT(DISTINCT session_id)
		FROM usage_records WHERE created_at >= ?`, floor).Scan(dest...)
	if err != nil {
		return UsageTotals{}, 0, fmt.Errorf("sqlite: runtime usage totals: %w", err)
	}
	return t, sessions, nil
}

// ByModelTx aggregates per (provider, model), ordered by provider, model.
// A zero since means all records.
func (UsageRepo) ByModelTx(ctx context.Context, r Runner, sessionIDs []string) ([]UsageByModel, error) {
	where, args := sessionFilter("session_id", sessionIDs)
	return queryByModel(ctx, r, where, args)
}

// RuntimeByModelTx is ByModelTx over every session since a point in time.
func (UsageRepo) RuntimeByModelTx(ctx context.Context, r Runner, since time.Time) ([]UsageByModel, error) {
	var floor int64
	if !since.IsZero() {
		floor = nano(since)
	}
	return queryByModel(ctx, r, "created_at >= ?", []any{floor})
}

func queryByModel(ctx context.Context, r Runner, where string, args []any) ([]UsageByModel, error) {
	rows, err := r.QueryContext(ctx, `SELECT provider, model, `+usageSums+`
		FROM usage_records WHERE `+where+` GROUP BY provider, model ORDER BY provider, model`, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: usage by model: %w", err)
	}
	defer rows.Close()
	var out []UsageByModel
	for rows.Next() {
		var m UsageByModel
		if err := rows.Scan(append([]any{&m.Provider, &m.Model}, m.dest()...)...); err != nil {
			return nil, fmt.Errorf("sqlite: scan usage by model: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ByTurnTx aggregates per turn in chronological order of each turn's
// first record. limit > 0 keeps only the most recent limit turns.
func (UsageRepo) ByTurnTx(ctx context.Context, r Runner, sessionIDs []string, limit int) ([]UsageByTurn, error) {
	where, args := sessionFilter("session_id", sessionIDs)
	q := `SELECT session_id, turn_id, MIN(created_at) AS first, ` + usageSums + `
		FROM usage_records WHERE ` + where + ` GROUP BY session_id, turn_id`
	if limit > 0 {
		q = `SELECT * FROM (` + q + ` ORDER BY first DESC LIMIT ?) ORDER BY first ASC`
		args = append(args, limit)
	} else {
		q += ` ORDER BY first ASC`
	}
	rows, err := r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: usage by turn: %w", err)
	}
	defer rows.Close()
	var out []UsageByTurn
	for rows.Next() {
		var (
			t     UsageByTurn
			first int64
		)
		if err := rows.Scan(append([]any{&t.SessionID, &t.TurnID, &first}, t.dest()...)...); err != nil {
			return nil, fmt.Errorf("sqlite: scan usage by turn: %w", err)
		}
		t.First = fromNano(first)
		out = append(out, t)
	}
	return out, rows.Err()
}

// ListBySessionTx returns a session's records in insertion order.
func (UsageRepo) ListBySessionTx(ctx context.Context, r Runner, sessionID string) ([]UsageRecord, error) {
	rows, err := r.QueryContext(ctx, `SELECT id, session_id, turn_id, iteration, provider, model,
		input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, duration_ms, priced,
		cost_micro_usd, stop_reason, created_at
		FROM usage_records WHERE session_id=? ORDER BY created_at, rowid`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list usage records: %w", err)
	}
	defer rows.Close()
	var out []UsageRecord
	for rows.Next() {
		var (
			u       UsageRecord
			priced  int
			created int64
		)
		if err := rows.Scan(&u.ID, &u.SessionID, &u.TurnID, &u.Iteration, &u.Provider, &u.Model,
			&u.InputTokens, &u.OutputTokens, &u.CacheReadTokens, &u.CacheWriteTokens, &u.DurationMS,
			&priced, &u.CostMicroUSD, &u.StopReason, &created); err != nil {
			return nil, fmt.Errorf("sqlite: scan usage record: %w", err)
		}
		u.Priced, u.CreatedAt = priced == 1, fromNano(created)
		out = append(out, u)
	}
	return out, rows.Err()
}

// InsertLineChangeTx records the line delta of one file-writing call.
func (UsageRepo) InsertLineChangeTx(ctx context.Context, r Runner, c *LineChange) error {
	known := 0
	if c.Known {
		known = 1
	}
	_, err := r.ExecContext(ctx, `INSERT INTO usage_line_changes
		(id, session_id, turn_id, call_id, tool, known, added, removed, created_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		domain.NewID("uln"), c.SessionID, c.TurnID, c.CallID, c.Tool, known, c.Added, c.Removed, nano(now()))
	if err != nil {
		return fmt.Errorf("sqlite: insert line change: %w", err)
	}
	return nil
}

// LineTotalsTx aggregates the line changes of the given sessions.
func (UsageRepo) LineTotalsTx(ctx context.Context, r Runner, sessionIDs []string) (LineTotals, error) {
	where, args := sessionFilter("session_id", sessionIDs)
	var t LineTotals
	err := r.QueryRowContext(ctx, `SELECT COALESCE(SUM(CASE WHEN known=1 THEN added ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN known=1 THEN removed ELSE 0 END),0), COUNT(*),
		COALESCE(SUM(CASE WHEN known=0 THEN 1 ELSE 0 END),0)
		FROM usage_line_changes WHERE `+where, args...).Scan(&t.Added, &t.Removed, &t.Calls, &t.Unknown)
	if err != nil {
		return LineTotals{}, fmt.Errorf("sqlite: line totals: %w", err)
	}
	return t, nil
}

// TurnWallTx sums the wall time of the sessions' turns in milliseconds:
// started_at to completed_at, or to at for turns still running.
func (UsageRepo) TurnWallTx(ctx context.Context, r Runner, sessionIDs []string, at time.Time) (int64, error) {
	where, args := sessionFilter("session_id", sessionIDs)
	args = append([]any{nano(at)}, args...)
	var ns sql.NullInt64
	err := r.QueryRowContext(ctx, `SELECT SUM(MAX(COALESCE(completed_at, ?) - started_at, 0))
		FROM turns WHERE started_at IS NOT NULL AND `+where, args...).Scan(&ns)
	if err != nil {
		return 0, fmt.Errorf("sqlite: turn wall time: %w", err)
	}
	return ns.Int64 / int64(time.Millisecond), nil
}

// DescendantSessionIDsTx lists the sessions spawned (directly or
// transitively) by a session through parent_session_id, e.g. subagents.
// Forks are excluded: a fork is an independent conversation, not work
// done on behalf of its origin.
func (UsageRepo) DescendantSessionIDsTx(ctx context.Context, r Runner, sessionID string) ([]string, error) {
	rows, err := r.QueryContext(ctx, `WITH RECURSIVE kids(id, depth) AS (
			SELECT id, 1 FROM sessions WHERE parent_session_id = ? AND kind <> 'fork'
			UNION
			SELECT s.id, k.depth + 1 FROM sessions s JOIN kids k ON s.parent_session_id = k.id
			WHERE s.kind <> 'fork' AND k.depth < 16
		) SELECT DISTINCT id FROM kids ORDER BY id`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("sqlite: descendant sessions: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("sqlite: scan descendant session: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// CacheContext is what RecordTx needs to judge a call's prompt-cache use:
// the session's previous conversation call and what happened since.
type CacheContext struct {
	// HasPrev is false for the session's first conversation call.
	HasPrev    bool
	PrevPrompt int64 // input + cache read + cache write of that call
	PrevModel  string
	PrevProv   string
	PrevEffort string
	PrevAt     time.Time
	// CompactedSince is true when a compaction call was recorded after
	// the previous conversation call.
	CompactedSince bool
	// CacheSeen is true when any earlier call of the session reported
	// cache reads or writes.
	CacheSeen bool
}

// CacheContextTx reads the cache context of a session's next
// conversation call.
func (UsageRepo) CacheContextTx(ctx context.Context, r Runner, sessionID string) (CacheContext, error) {
	var (
		c       CacheContext
		created int64
	)
	err := r.QueryRowContext(ctx, `SELECT input_tokens + cache_read_tokens + cache_write_tokens, model, provider, effort, created_at
		FROM usage_records WHERE session_id=? AND purpose='' ORDER BY created_at DESC, rowid DESC LIMIT 1`, sessionID).
		Scan(&c.PrevPrompt, &c.PrevModel, &c.PrevProv, &c.PrevEffort, &created)
	if err == sql.ErrNoRows {
		return c, nil
	}
	if err != nil {
		return c, fmt.Errorf("sqlite: usage cache context: %w", err)
	}
	c.HasPrev, c.PrevAt = true, fromNano(created)
	var compacted, seen int64
	err = r.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(CASE WHEN purpose='compaction' AND created_at >= ? THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN cache_read_tokens + cache_write_tokens > 0 THEN 1 ELSE 0 END),0)
		FROM usage_records WHERE session_id=?`, created, sessionID).Scan(&compacted, &seen)
	if err != nil {
		return c, fmt.Errorf("sqlite: usage cache context: %w", err)
	}
	c.CompactedSince, c.CacheSeen = compacted > 0, seen > 0
	return c, nil
}

// CacheStats summarises the prompt-cache use of one session's
// conversation calls (purpose '').
type CacheStats struct {
	Requests         int64
	InputTokens      int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	Misses           int64
	Rebuilds         int64
	// Last conversation call (zero LastAt when there is none).
	LastAt       time.Time
	LastPrompt   int64
	LastProvider string
	// Last miss (zero LastMissAt when there is none).
	LastMissAt     time.Time
	LastMissTokens int64
	LastMissCause  string
	LastMissDetail string
}

// CacheStatsTx aggregates a session's conversation calls.
func (UsageRepo) CacheStatsTx(ctx context.Context, r Runner, sessionID string) (CacheStats, error) {
	var c CacheStats
	err := r.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(input_tokens),0), COALESCE(SUM(cache_read_tokens),0),
		COALESCE(SUM(cache_write_tokens),0), COALESCE(SUM(CASE WHEN cache_miss_tokens > 0 THEN 1 ELSE 0 END),0),
		COALESCE(SUM(cache_rebuild),0)
		FROM usage_records WHERE session_id=? AND purpose=''`, sessionID).
		Scan(&c.Requests, &c.InputTokens, &c.CacheReadTokens, &c.CacheWriteTokens, &c.Misses, &c.Rebuilds)
	if err != nil {
		return c, fmt.Errorf("sqlite: usage cache stats: %w", err)
	}
	if c.Requests == 0 {
		return c, nil
	}
	var at int64
	err = r.QueryRowContext(ctx, `SELECT created_at, input_tokens + cache_read_tokens + cache_write_tokens, provider
		FROM usage_records WHERE session_id=? AND purpose='' ORDER BY created_at DESC, rowid DESC LIMIT 1`, sessionID).
		Scan(&at, &c.LastPrompt, &c.LastProvider)
	if err != nil {
		return c, fmt.Errorf("sqlite: usage cache stats: %w", err)
	}
	c.LastAt = fromNano(at)
	if c.Misses > 0 {
		err = r.QueryRowContext(ctx, `SELECT created_at, cache_miss_tokens, cache_miss_cause, cache_miss_detail
			FROM usage_records WHERE session_id=? AND purpose='' AND cache_miss_tokens > 0
			ORDER BY created_at DESC, rowid DESC LIMIT 1`, sessionID).
			Scan(&at, &c.LastMissTokens, &c.LastMissCause, &c.LastMissDetail)
		if err != nil {
			return c, fmt.Errorf("sqlite: usage cache stats: %w", err)
		}
		c.LastMissAt = fromNano(at)
	}
	return c, nil
}

// UsageBucket is the usage of one session and model within one hour.
type UsageBucket struct {
	// Hour is the start of the hour (UTC).
	Hour      time.Time
	SessionID string
	Provider  string
	Model     string
	// Subagent is true for a child session's usage.
	Subagent bool
	UsageTotals
}

// HourlyBucketsTx aggregates every usage record per (hour, session,
// provider, model), oldest first. The caller folds the hours into days
// of the reader's time zone.
func (UsageRepo) HourlyBucketsTx(ctx context.Context, r Runner) ([]UsageBucket, error) {
	const hour = int64(time.Hour)
	rows, err := r.QueryContext(ctx, `SELECT u.created_at / ? AS h, u.session_id, u.provider, u.model,
		COALESCE((SELECT kind FROM sessions s WHERE s.id = u.session_id), '') = 'subagent', `+usageSums+`
		FROM usage_records u GROUP BY h, u.session_id, u.provider, u.model ORDER BY h`, hour)
	if err != nil {
		return nil, fmt.Errorf("sqlite: usage buckets: %w", err)
	}
	defer rows.Close()
	var out []UsageBucket
	for rows.Next() {
		var (
			b UsageBucket
			h int64
		)
		if err := rows.Scan(append([]any{&h, &b.SessionID, &b.Provider, &b.Model, &b.Subagent}, b.dest()...)...); err != nil {
			return nil, fmt.Errorf("sqlite: scan usage bucket: %w", err)
		}
		b.Hour = time.Unix(0, h*hour).UTC()
		out = append(out, b)
	}
	return out, rows.Err()
}

// SessionSpan is the first and last recorded activity of a session.
type SessionSpan struct {
	SessionID string
	Title     string
	First     time.Time
	Last      time.Time
	// WallMS is the summed wall time of the session's finished turns.
	WallMS int64
}

// LongestSessionTx returns the session with the largest summed turn wall
// time among sessions with a usage record at or after since (ok=false
// when there is none).
func (UsageRepo) LongestSessionTx(ctx context.Context, r Runner, since time.Time) (SessionSpan, bool, error) {
	var floor int64
	if !since.IsZero() {
		floor = nano(since)
	}
	var (
		s           SessionSpan
		first, last int64
		title       sql.NullString
	)
	err := r.QueryRowContext(ctx, `SELECT t.session_id, s.name,
			SUM(MAX(COALESCE(t.completed_at, t.started_at) - t.started_at, 0)) AS wall,
			MIN(t.started_at), MAX(COALESCE(t.completed_at, t.started_at))
		FROM turns t JOIN sessions s ON s.id = t.session_id
		WHERE t.started_at IS NOT NULL AND t.session_id IN
			(SELECT DISTINCT session_id FROM usage_records WHERE created_at >= ?)
			AND s.kind <> 'subagent'
		GROUP BY t.session_id ORDER BY wall DESC, t.session_id LIMIT 1`, floor).
		Scan(&s.SessionID, &title, &s.WallMS, &first, &last)
	if err == sql.ErrNoRows {
		return s, false, nil
	}
	if err != nil {
		return s, false, fmt.Errorf("sqlite: longest session: %w", err)
	}
	s.Title = title.String
	s.WallMS /= int64(time.Millisecond)
	s.First, s.Last = fromNano(first), fromNano(last)
	return s, true, nil
}
