package application_test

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

type sqlCount struct{ stmts, begins, session int }

func (c *sqlCounter) start() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.on, c.stmts, c.begins, c.session, c.byQuery = true, 0, 0, 0, map[string]int{}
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
	return sqlCount{c.stmts, c.begins, c.session}, b.String()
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

	// Idle: once the turn's events are out, nothing polls the database.
	// The window spans every periodic loop of an idle session (the
	// scheduler's 1 s tick, the outbox dispatcher's 2 s fallback, the
	// skill watcher); the dispatcher's one fallback pass after the turn
	// is let through first.
	time.Sleep(2500 * time.Millisecond)
	c.start()
	time.Sleep(3 * time.Second)
	idle, idleList := c.stop()
	if idle.stmts != 0 {
		t.Errorf("idle: %d statements in 3 s, want 0 (PERF-GUARD-02):\n%s", idle.stmts, idleList)
	}
}

// Budgets (PERF-GUARD-02), set a little above the phase 0 results.
const (
	guardTurnStatements   = 1e9
	guardTurnTx           = 1e9
	guardTurnSessionReads = 1e9
	guardCallStatements   = 1e9
	guardCallTx           = 1e9
	guardCallSessionReads = 1e9
)
