package sqlguard

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/events/subscription"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

// sqlCounter counts the statements and write transactions the daemon
// runs (sqlite.Observer), and its reads of a session row.
type sqlCounter struct {
	mu      sync.Mutex
	on      bool
	stmts   int
	begins  int
	session int
	byQuery map[string]int
	state0  application.StateCounters
}

func (c *sqlCounter) Statement(q string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.on {
		return
	}
	c.stmts++
	if strings.HasPrefix(q, "SELECT id, name, workspace_path,") && strings.Contains(q, "FROM sessions WHERE id = ?") {
		c.session++
	}
	q = strings.Join(strings.Fields(q), " ")
	if len(q) > 110 {
		q = q[:110]
	}
	c.byQuery[q]++
}

func (c *sqlCounter) Begin() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.on {
		c.begins++
	}
}

type sqlCount struct {
	stmts, begins, session int
	// state: the session rows and settings snapshots the daemon worked
	// out (not answered from a call scope, PERF-DMN-11).
	state application.StateCounters
}

func (c *sqlCounter) start() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.on, c.stmts, c.begins, c.session, c.byQuery = true, 0, 0, 0, map[string]int{}
	c.state0 = application.ReadStateCounters()
}

func (c *sqlCounter) stop() (sqlCount, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.on = false
	type kv struct {
		q string
		n int
	}
	var list []kv
	for q, n := range c.byQuery {
		list = append(list, kv{q, n})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].n > list[j].n || list[i].n == list[j].n && list[i].q < list[j].q })
	var b strings.Builder
	for _, e := range list {
		fmt.Fprintf(&b, "%6d  %s\n", e.n, e.q)
	}
	st := application.ReadStateCounters()
	st.SessionReads -= c.state0.SessionReads
	st.SessionHits -= c.state0.SessionHits
	st.Snapshots -= c.state0.Snapshots
	st.SnapshotHits -= c.state0.SnapshotHits
	return sqlCount{c.stmts, c.begins, c.session, st}, b.String()
}

// PERF-GUARD-02: the database work of a turn, counted through the
// storage observer on in-process services with the fake provider, so a
// change that brings back per-call session reloads, unprepared statements
// or a polling loop fails here instead of in a profile. The budgets are
// upper bounds a little above what phase 0 measured (docs/perf/results/
// phase0-dmn.md): before it, one tool call cost about 600 statements,
// 12 write transactions and 430 session-row reads.
func TestSQLCountGuard(t *testing.T) {
	var c sqlCounter
	// The whole daemon (every area of internal/modules/all), as the
	// load driver measures it.
	d := daemontest.Start(t, daemontest.Options{})
	app := d.App
	app.DB().SetObserver(&c)
	ctx := context.Background()
	ws := filepath.Join(t.TempDir(), "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if err := os.WriteFile(filepath.Join(ws, fmt.Sprintf("f%02d.txt", i)), []byte(strings.Repeat("line\n", 40)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sess, err := app.SessionCreate(ctx, "guard", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	sub := app.Bus().Subscribe(sess.ID, subscription.Durable, 4096)
	defer sub.Unsubscribe()
	f := d.Fake()
	turn := func(input string) {
		t.Helper()
		tr, err := app.TurnSubmit(ctx, sess.ID, input, "")
		if err != nil {
			t.Fatal(err)
		}
		wctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		for {
			ev, ok := sub.Next(wctx)
			if !ok {
				t.Fatalf("turn %s: no turn.completed", tr.ID)
			}
			if ev.Type == "turn.completed" && strings.Contains(string(ev.Payload), tr.ID) {
				return
			}
		}
	}
	// A first turn warms the session up (skills listing, first prompt
	// assembly), as the load driver's first turn does.
	f.SetSteps(fake.TextStep{Chunks: []string{"warm"}})
	turn("warm up")

	f.SetSteps(fake.TextStep{Chunks: []string{"plain answer"}})
	c.start()
	turn("no tools")
	plain, plainList := c.stop()

	const calls = 20
	steps := make([]fake.Step, 0, calls+1)
	for i := 0; i < calls; i++ {
		steps = append(steps, fake.ToolCallStep{CallID: fmt.Sprintf("c%d", i), Tool: "Read",
			Args: []byte(fmt.Sprintf(`{"file_path":%q}`, filepath.Join(ws, fmt.Sprintf("f%02d.txt", i))))})
	}
	steps = append(steps, fake.TextStep{Chunks: []string{"read them all"}})
	f.SetSteps(steps...)
	c.start()
	turn("read every file")
	tools, toolList := c.stop()
	per := func(v, base int) float64 { return float64(v-base) / calls }
	t.Logf("no-tool turn: %d statements, %d write tx, %d session reads", plain.stmts, plain.begins, plain.session)
	t.Logf("20-tool turn: %d statements, %d write tx, %d session reads", tools.stmts, tools.begins, tools.session)
	t.Logf("per tool call: %.1f statements, %.1f write tx, %.1f session reads",
		per(tools.stmts, plain.stmts), per(tools.begins, plain.begins), per(tools.session, plain.session))
	t.Logf("no-tool turn: session rows worked out %d (%d from a call scope), settings snapshots %d (%d from a call scope)",
		plain.state.SessionReads, plain.state.SessionHits, plain.state.Snapshots, plain.state.SnapshotHits)
	t.Logf("20-tool turn: session rows worked out %d (%d from a call scope), settings snapshots %d (%d from a call scope)",
		tools.state.SessionReads, tools.state.SessionHits, tools.state.Snapshots, tools.state.SnapshotHits)
	perState := func(v, base int64) float64 { return float64(v-base) / calls }
	if testing.Verbose() {
		t.Logf("no-tool turn statements:\n%s", plainList)
		t.Logf("20-tool turn statements:\n%s", toolList)
	}
	check := func(what string, got, budget float64) {
		t.Helper()
		if got > budget {
			t.Errorf("%s = %.1f, budget %.1f (PERF-GUARD-02)\nno-tool turn:\n%s\n20-tool turn:\n%s", what, got, budget, plainList, toolList)
		}
	}
	check("statements per no-tool turn", float64(plain.stmts), guardTurnStatements)
	check("write tx per no-tool turn", float64(plain.begins), guardTurnTx)
	check("session reads per no-tool turn", float64(plain.session), guardTurnSessionReads)
	check("statements per tool call", per(tools.stmts, plain.stmts), guardCallStatements)
	check("write tx per tool call", per(tools.begins, plain.begins), guardCallTx)
	check("session reads per tool call", per(tools.session, plain.session), guardCallSessionReads)
	// PERF-DMN-11: the hooks and notices of a call share one session
	// row and one settings snapshot (call scope).
	check("session rows worked out per tool call", perState(tools.state.SessionReads, plain.state.SessionReads), guardCallSessionRows)
	check("settings snapshots worked out per tool call", perState(tools.state.Snapshots, plain.state.Snapshots), guardCallSnapshots)

	// Idle: once the turn's work is done, nothing polls the database.
	// The turn's tail (the outbox dispatcher's one fallback pass after
	// activity, a cache refilled once after the last write) is over when
	// no statement ran for longer than the period of every loop of an
	// idle session (the scheduler's 1 s tick, the dispatcher's 2 s
	// fallback, the 5 s stall check, the skill watcher); a loop that
	// polls never lets that happen. Then a second such window must stay
	// empty too. A slow machine runs fewer loop iterations in a window,
	// never more statements, so it cannot fail for being slow.
	const quiet = 6 * time.Second
	c.start()
	last, lastAt := 0, time.Now()
	for deadline := time.Now().Add(60 * time.Second); time.Since(lastAt) < quiet; {
		if time.Now().After(deadline) {
			_, list := c.stop()
			t.Fatalf("idle: the database is never quiet for %s after the turn (PERF-GUARD-02):\n%s", quiet, list)
		}
		time.Sleep(100 * time.Millisecond)
		c.mu.Lock()
		n := c.stmts
		c.mu.Unlock()
		if n != last {
			last, lastAt = n, time.Now()
		}
	}
	c.start()
	time.Sleep(quiet)
	idle, idleList := c.stop()
	if idle.stmts != 0 {
		t.Errorf("idle: %d statements in 6 s, want 0 (PERF-GUARD-02):\n%s", idle.stmts, idleList)
	}
}

// Budgets (PERF-GUARD-02): phase 0 measured 199–237 statements, 13–16
// write transactions and 4–10 session-row reads in a no-tool turn, and
// 79–81 statements, 7.5–8.1 write transactions and no session-row read
// per tool call (before phase 0 the load driver measured about 830 / 17
// / 480 per no-tool turn and 600 / 12 / 430 per tool call). The margins
// absorb what timing changes (the outbox marker batches its updates).
// The PRD targets (30 statements and 2 write transactions per tool
// call) need the session state and batched writes of PERF-DMN-10..13,
// which lower these budgets.
const (
	guardTurnStatements   = 300
	guardTurnTx           = 20
	guardTurnSessionReads = 15
	guardCallStatements   = 100
	guardCallTx           = 10
	guardCallSessionReads = 1
	// PERF-DMN-11: a live session's row is read once per write of the
	// session rows (SessionState.row), by every reader, listeners
	// included (measured 0.05 per tool call, from 23 before the call
	// scope and 2.2–5.2 with it); the settings snapshot is built once
	// for the tool call's scope and once for the next model call's, and
	// event listeners read through the session's call scope
	// (listenerScope), so the count no longer depends on when they run
	// (measured 2.0–2.1, from 47, then 2.3–2.7).
	guardCallSessionRows = 1
	guardCallSnapshots   = 3
)
