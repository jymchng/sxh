package application

// The hub reads' history facts (OWN-121, docs/perf/results/hub-open.md).
//
// session.overview, session.tree and session.peers need, for every
// session, four things only its history decides: its latest turn, the
// time of its last event, its usage sums and its first prompt. They were
// read with four statements that walk the whole events and turns tables,
// so one overview cost as much as the database is old (15 s of a cold
// 220 MB database for 2,000 sessions), and a hub asks for several.
//
// They are now read per session, through the (session_id, …) indexes,
// and kept for a session at rest: one with no turn in flight. What is
// kept is tied to the session's change stamp, read with every hub read:
//
//   - the session row's version (every status and current-turn change
//     of a session increments it);
//   - the last sequence numbers of its events and of its conversation
//     items (the sequences table, written in the transaction of every
//     event and item).
//
// A session whose stamp differs, or that has a turn in flight, is read
// again, so nothing has to tell the cache about a change, and a hub read
// costs a fixed number of statements plus the sessions that changed.

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// hubStamp is the change stamp of a session's history.
type hubStamp struct {
	version  int64
	evt, itm int64
}

// hubRest is what a session's history decides.
type hubRest struct {
	stamp     hubStamp
	latest    sqlite.TurnBrief
	hasLatest bool
	lastEvent time.Time
	usage     sqlite.RunUsage
	hasUsage  bool
	intent    string
	// result is the final text of latest when it completed (turnResult).
	result    string
	hasResult bool
}

// hubRestCache keeps hubRest by session id.
type hubRestCache struct {
	mu sync.Mutex
	m  map[string]*hubRest
	// loads counts the sessions read from the database (tests, and the
	// guard of docs/perf/prd-06-perf-guards.md).
	loads atomic.Int64
	// off reads every session every time (tests compare both ways).
	off atomic.Bool
	// The facts on disk (agents_hubcache_file.go): restored says the
	// file was looked at, dirty that m changed since the last write,
	// saving that a write is scheduled; saveMu orders the writes.
	// closed: the module closed, a scheduled write does nothing.
	restored, dirty, saving, closed bool
	saveMu                          sync.Mutex
}

// HubHistoryLoads is how many sessions' history facts the hub reads
// have read from the database so far (PERF-GUARD-02's hub budget).
func (m *AgentsModule) HubHistoryLoads() int64 { return m.rest.loads.Load() }

// SetHubHistoryCache turns the kept history facts on or off (on by
// default); off, every hub read reads every session. For tests that
// compare the two.
func (m *AgentsModule) SetHubHistoryCache(on bool) {
	m.rest.off.Store(!on)
	if !on {
		m.rest.mu.Lock()
		m.rest.m = nil
		m.rest.mu.Unlock()
	}
}

// atRest reports a session with no turn in flight: its history changes
// only with its stamp.
func atRest(s *session.Session) bool {
	return s.CurrentTurnID == "" && s.Status != session.Active
}

// hubChunk bounds the session ids of one statement.
const hubChunk = 400

// hubHistory fills d with the history facts of every session of list.
func (m *AgentsModule) hubHistory(ctx context.Context, list []*session.Session, d *hubData) error {
	r := m.s.db.SQL()
	stamps, err := hubStamps(ctx, r)
	if err != nil {
		return err
	}
	c := &m.rest
	use := make(map[string]*hubRest, len(list))
	var need []*session.Session
	changed := false
	c.mu.Lock()
	c.restoreLocked(m.hubRestPath())
	for _, s := range list {
		st := stamps[s.ID]
		st.version = s.Version
		if e := c.m[s.ID]; e != nil && e.stamp == st && atRest(s) {
			use[s.ID] = e
			continue
		}
		need = append(need, s)
	}
	c.mu.Unlock()
	// Chunk by chunk, each kept as soon as it is read: a read that runs
	// out of time (a cold database with thousands of sessions) leaves
	// what it read to the next one.
	for start := 0; start < len(need); start += hubChunk {
		chunk := need[start:min(start+hubChunk, len(need))]
		loaded, err := m.loadRest(ctx, r, chunk)
		if err != nil {
			return err
		}
		c.loads.Add(int64(len(chunk)))
		c.mu.Lock()
		for _, s := range chunk {
			e := loaded[s.ID]
			// The stamp read before the facts: a change in between
			// gives the session another stamp, and it is read again.
			e.stamp = stamps[s.ID]
			e.stamp.version = s.Version
			use[s.ID] = e
			if atRest(s) && !c.off.Load() {
				if c.m == nil {
					c.m = map[string]*hubRest{}
				}
				c.m[s.ID] = e
				changed = true
			}
		}
		c.mu.Unlock()
	}
	c.mu.Lock()
	if len(c.m) > len(list) {
		// Sessions that were deleted leave the cache.
		keep := make(map[string]*hubRest, len(list))
		for _, s := range list {
			if e := c.m[s.ID]; e != nil {
				keep[s.ID] = e
			}
		}
		c.m = keep
		changed = true
	}
	c.mu.Unlock()
	if changed {
		m.hubRestChanged()
	}
	d.latest = make(map[string]sqlite.TurnBrief, len(use))
	d.lastEvent = make(map[string]time.Time, len(use))
	d.usage = map[string]sqlite.RunUsage{}
	d.firstPrompts = make(map[string]string, len(use))
	d.turnResults = make(map[string]string, len(use))
	for id, e := range use {
		if e.hasLatest {
			d.latest[id] = e.latest
		}
		if !e.lastEvent.IsZero() {
			d.lastEvent[id] = e.lastEvent
		}
		if e.hasUsage {
			d.usage[id] = e.usage
		}
		if e.intent != "" {
			d.firstPrompts[id] = e.intent
		}
		if e.hasResult {
			d.turnResults[e.latest.TurnID] = e.result
		}
	}
	return nil
}

// hubStamps reads the event and item sequence of every session.
func hubStamps(ctx context.Context, r sqlite.Runner) (map[string]hubStamp, error) {
	rows, err := r.QueryContext(ctx, `SELECT scope, last FROM sequences`)
	if err != nil {
		return nil, fmt.Errorf("hub stamps: %w", err)
	}
	defer rows.Close()
	out := map[string]hubStamp{}
	for rows.Next() {
		var scope string
		var last int64
		if err := rows.Scan(&scope, &last); err != nil {
			return nil, err
		}
		kind, id, ok := strings.Cut(scope, ":")
		if !ok {
			continue
		}
		st := out[id]
		switch kind {
		case "evt":
			st.evt = last
		case "itm":
			st.itm = last
		default:
			continue
		}
		out[id] = st
	}
	return out, rows.Err()
}

// loadRest reads the history facts of the sessions of need (at most
// hubChunk of them).
func (m *AgentsModule) loadRest(ctx context.Context, r sqlite.Runner, need []*session.Session) (map[string]*hubRest, error) {
	out := make(map[string]*hubRest, len(need))
	for _, s := range need {
		out[s.ID] = &hubRest{}
	}
	{
		chunk := need
		ids := make([]string, len(chunk))
		args := make([]any, len(chunk))
		for i, s := range chunk {
			ids[i], args[i] = s.ID, s.ID
		}
		in := `(?` + strings.Repeat(",?", len(ids)-1) + `)`
		// The latest turn that is not queued (AgentRepo.LatestTurnsTx,
		// by session).
		rows, err := r.QueryContext(ctx, `SELECT t.session_id, t.id, t.status, t.error,
				COALESCE(json_extract(t.metadata,'$.source'),''),
				COALESCE(json_extract(t.metadata,'$.error_code'),''),
				COALESCE(json_extract(t.metadata,'$.error_retryable'),''), t.created_at, t.updated_at
			FROM sessions s JOIN turns t ON t.id = (SELECT l.id FROM turns l INDEXED BY idx_turns_session
				WHERE l.session_id = s.id AND l.status <> 'QUEUED' ORDER BY l.created_at DESC LIMIT 1)
			WHERE s.id IN `+in, args...)
		if err != nil {
			return nil, fmt.Errorf("hub latest turns: %w", err)
		}
		for rows.Next() {
			var b sqlite.TurnBrief
			var created, updated int64
			var retryable string
			if err := rows.Scan(&b.SessionID, &b.TurnID, &b.Status, &b.Error, &b.Source, &b.ErrorCode, &retryable, &created, &updated); err != nil {
				rows.Close()
				return nil, err
			}
			b.Retryable = retryable == "true"
			b.CreatedAt, b.UpdatedAt = time.Unix(0, created).UTC(), time.Unix(0, updated).UTC()
			e := out[b.SessionID]
			e.latest, e.hasLatest = b, true
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		// The time of the last event (AgentRepo.LastEventTimesTx) and
		// the first prompt (the input of the first turn a user or a
		// client submitted).
		rows, err = r.QueryContext(ctx, `SELECT s.id,
				COALESCE((SELECT e.occurred_at FROM events e INDEXED BY idx_events_session_seq
					WHERE e.session_id = s.id AND e.type NOT IN ('session.stalled','session.unstalled','session.job_state')
					ORDER BY e.sequence DESC LIMIT 1), 0),
				COALESCE((SELECT substr(t.input, 1, 2000) FROM turns t INDEXED BY idx_turns_session
					WHERE t.session_id = s.id AND t.input <> '' AND COALESCE(json_extract(t.metadata,'$.source'),'') IN ('', 'user')
					ORDER BY t.created_at LIMIT 1), '')
			FROM sessions s WHERE s.id IN `+in, args...)
		if err != nil {
			return nil, fmt.Errorf("hub last events: %w", err)
		}
		for rows.Next() {
			var id, input string
			var at int64
			if err := rows.Scan(&id, &at, &input); err != nil {
				rows.Close()
				return nil, err
			}
			e := out[id]
			if at != 0 {
				e.lastEvent = time.Unix(0, at).UTC()
			}
			e.intent = oneLine(input, intentMax)
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		usage, err := m.runs.UsageBySessionTx(ctx, r, ids)
		if err != nil {
			return nil, err
		}
		for id, u := range usage {
			e := out[id]
			e.usage, e.hasUsage = u, true
		}
	}
	// The result of each latest turn that completed: its final
	// assistant text (turnResult), all in one statement.
	byTurn := map[string]*hubRest{}
	var turnArgs []any
	for _, e := range out {
		if e.hasLatest && e.latest.Status == string(turn.Completed) {
			byTurn[e.latest.TurnID] = e
			turnArgs = append(turnArgs, e.latest.TurnID)
		}
	}
	if len(turnArgs) > 0 {
		args := append([]any{string(conversation.AssistantMessage)}, turnArgs...)
		rows, err := r.QueryContext(ctx, `SELECT t.id, (SELECT c.content FROM conversation_items c INDEXED BY idx_items_turn
				WHERE c.turn_id = t.id AND c.type = ? ORDER BY c.seq DESC LIMIT 1)
			FROM turns t WHERE t.id IN (?`+strings.Repeat(",?", len(turnArgs)-1)+`)`, args...)
		if err != nil {
			return nil, fmt.Errorf("hub turn results: %w", err)
		}
		for rows.Next() {
			var id string
			var raw sql.NullString
			if err := rows.Scan(&id, &raw); err != nil {
				rows.Close()
				return nil, err
			}
			e := byTurn[id]
			e.hasResult = true
			if raw.Valid {
				e.result = resultLine(raw.String)
			}
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// hubShellSessions lists the sessions with a process recorded as
// running or a monitor recorded as active: the only ones whose
// background shells and monitors are worth counting.
func (m *AgentsModule) hubShellSessions(ctx context.Context) (map[string]bool, error) {
	rows, err := m.s.db.SQL().QueryContext(ctx, `SELECT session_id FROM processes WHERE status = ?
		UNION SELECT session_id FROM monitors WHERE state = ?`, string(procs.StatusRunning), string(procs.MonitorActive))
	if err != nil {
		return nil, fmt.Errorf("running shells: %w", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}
