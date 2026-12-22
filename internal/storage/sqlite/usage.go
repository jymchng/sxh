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
	// WebSearchRequests counts the web searches the provider ran for
	// the call (migration 0055).
	WebSearchRequests int64
	// Attribution says what the call worked for (migration 0046).
	Attribution UsageAttribution
}

// UsageAttribution is what a model call is attributed to (SESS-25).
type UsageAttribution struct {
	// AgentType is the child agent type of the session that made the
	// call ("" for a main conversation).
	AgentType string
	// Skill, Plugin and MCPServer name the skill, plugin and MCP server
	// whose work the call continued ("" when none).
	Skill     string
	Plugin    string
	MCPServer string
	// ScheduleID is the schedule that started the call's turn.
	ScheduleID string
	// Effort is the effort the call was sent with.
	Effort string
	// Subagent: the call was made by a child session; Workflow: by a
	// workflow agent.
	Subagent bool
	Workflow bool
	// AlwaysOnTokens is the size of the context every request of the
	// session starts with (system prompt, tools, instructions) when it
	// is over 40,000 tokens; LargeToolResultTokens the tokens of large
	// tool results (over 10,000) the request carried.
	AlwaysOnTokens        int64
	LargeToolResultTokens int64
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
	// WebSearchRequests sums the provider-side web searches.
	WebSearchRequests int64
	// SafetyStops counts the responses the model's safeguards stopped.
	SafetyStops int64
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
	a := u.Attribution
	_, err := r.ExecContext(ctx, `INSERT INTO usage_records
		(id, session_id, turn_id, iteration, provider, model, input_tokens, output_tokens,
		 cache_read_tokens, cache_write_tokens, duration_ms, priced, cost_micro_usd, stop_reason, created_at,
		 agent_type, skill, plugin, mcp_server, schedule_id, effort, subagent, workflow,
		 always_on_tokens, large_tool_result_tokens, web_search_requests)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		u.ID, u.SessionID, u.TurnID, u.Iteration, u.Provider, u.Model, u.InputTokens, u.OutputTokens,
		u.CacheReadTokens, u.CacheWriteTokens, u.DurationMS, priced, u.CostMicroUSD, u.StopReason, nano(u.CreatedAt),
		a.AgentType, a.Skill, a.Plugin, a.MCPServer, a.ScheduleID, a.Effort, boolInt(a.Subagent), boolInt(a.Workflow),
		a.AlwaysOnTokens, a.LargeToolResultTokens, u.WebSearchRequests)
	if err != nil {
		return fmt.Errorf("sqlite: insert usage record: %w", err)
	}
	return nil
}

const usageSums = `COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0),
	COALESCE(SUM(cache_read_tokens),0), COALESCE(SUM(cache_write_tokens),0),
	COALESCE(SUM(CASE WHEN priced=1 THEN cost_micro_usd ELSE 0 END),0),
	COALESCE(SUM(duration_ms),0), COUNT(*), COALESCE(SUM(priced),0), COALESCE(SUM(web_search_requests),0),
	COALESCE(SUM(CASE WHEN stop_reason='refusal' THEN 1 ELSE 0 END),0)`

func (t *UsageTotals) dest() []any {
	return []any{&t.InputTokens, &t.OutputTokens, &t.CacheReadTokens, &t.CacheWriteTokens,
		&t.CostMicroUSD, &t.APIMS, &t.Requests, &t.PricedRequests, &t.WebSearchRequests, &t.SafetyStops}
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

// UsageCut leaves out of a session report the records of the session's
// own later turns: those of SessionID, of another turn than TurnID,
// created after TurnID's last record. A turn without records cuts
// nothing. The zero value cuts nothing.
type UsageCut struct {
	SessionID string
	TurnID    string
}

// filter adds the cut to a WHERE clause.
func (c UsageCut) filter(where string, args []any) (string, []any) {
	if c.SessionID == "" || c.TurnID == "" {
		return where, args
	}
	where = "(" + where + `) AND NOT (session_id = ? AND turn_id <> ? AND created_at >
		(SELECT COALESCE(MAX(created_at), 9223372036854775807) FROM usage_records WHERE session_id = ? AND turn_id = ?))`
	return where, append(append([]any(nil), args...), c.SessionID, c.TurnID, c.SessionID, c.TurnID)
}

// TotalsTx aggregates the records of the given sessions.
func (u UsageRepo) TotalsTx(ctx context.Context, r Runner, sessionIDs []string) (UsageTotals, error) {
	return u.TotalsCutTx(ctx, r, sessionIDs, UsageCut{})
}

// TotalsCutTx is TotalsTx without the records cut leaves out.
func (UsageRepo) TotalsCutTx(ctx context.Context, r Runner, sessionIDs []string, cut UsageCut) (UsageTotals, error) {
	where, args := sessionFilter("session_id", sessionIDs)
	where, args = cut.filter(where, args)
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

// UsageBucket is the usage of one session and model in one 15-minute
// slot (Slot is the slot start in unix nanoseconds; First and Last are
// the first and last call in it). runtime.usage {stats} folds slots into
// the client's days and hours, so time zones with a 30 or 45 minute
// offset land on the right day.
type UsageBucket struct {
	Slot      int64
	SessionID string
	Provider  string
	Model     string
	First     int64
	Last      int64
	UsageTotals
}

// usageSlot is the bucket width of RuntimeBucketsTx.
const usageSlot = int64(15 * time.Minute)

// RuntimeBucketsTx aggregates every session's records since a point in
// time (zero: all) per 15-minute slot, session and model, oldest first.
func (UsageRepo) RuntimeBucketsTx(ctx context.Context, r Runner, since time.Time) ([]UsageBucket, error) {
	var floor int64
	if !since.IsZero() {
		floor = nano(since)
	}
	rows, err := r.QueryContext(ctx, `SELECT (created_at / ?) * ? AS slot, session_id, provider, model,
		MIN(created_at), MAX(created_at), `+usageSums+`
		FROM usage_records WHERE created_at >= ?
		GROUP BY slot, session_id, provider, model ORDER BY slot`, usageSlot, usageSlot, floor)
	if err != nil {
		return nil, fmt.Errorf("sqlite: usage buckets: %w", err)
	}
	defer rows.Close()
	var out []UsageBucket
	for rows.Next() {
		var b UsageBucket
		if err := rows.Scan(append([]any{&b.Slot, &b.SessionID, &b.Provider, &b.Model, &b.First, &b.Last}, b.dest()...)...); err != nil {
			return nil, fmt.Errorf("sqlite: scan usage bucket: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ByModelTx aggregates per (provider, model), ordered by provider, model.
// A zero since means all records.
func (u UsageRepo) ByModelTx(ctx context.Context, r Runner, sessionIDs []string) ([]UsageByModel, error) {
	return u.ByModelCutTx(ctx, r, sessionIDs, UsageCut{})
}

// ByModelCutTx is ByModelTx without the records cut leaves out.
func (UsageRepo) ByModelCutTx(ctx context.Context, r Runner, sessionIDs []string, cut UsageCut) ([]UsageByModel, error) {
	where, args := sessionFilter("session_id", sessionIDs)
	where, args = cut.filter(where, args)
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
func (u UsageRepo) ByTurnTx(ctx context.Context, r Runner, sessionIDs []string, limit int) ([]UsageByTurn, error) {
	return u.ByTurnCutTx(ctx, r, sessionIDs, limit, UsageCut{})
}

// ByTurnCutTx is ByTurnTx without the records cut leaves out.
func (UsageRepo) ByTurnCutTx(ctx context.Context, r Runner, sessionIDs []string, limit int, cut UsageCut) ([]UsageByTurn, error) {
	where, args := sessionFilter("session_id", sessionIDs)
	where, args = cut.filter(where, args)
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
