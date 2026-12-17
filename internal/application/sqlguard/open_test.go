package sqlguard

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// openStep is one step of a session.open (routes_open.go openCall).
type openStep struct {
	Method   string         `json:"method"`
	Params   map[string]any `json:"params,omitempty"`
	View     string         `json:"view,omitempty"`
	StopIf   map[string]any `json:"stop_if,omitempty"`
	Optional bool           `json:"optional,omitempty"`
}

// launchSteps are the steps of the second session.open of `sxh` in a
// new session (cmd/sxh/startup_open.go openSession, as a real launch
// sends them): create, the launch environment, Code Mode, the attach
// with the mods, the tail snapshot, the settings values and the hooks'
// steps.
func launchSteps(ws, clientID string, n int) []openStep {
	sid := "$session"
	return []openStep{
		{Method: "session.create", Params: map[string]any{"idempotency_key": fmt.Sprintf("open-guard-%d", n), "interactive": true,
			"name": fmt.Sprintf("ws-guard-%d", n), "workspace_path": ws}},
		{Method: "session.attach", Params: map[string]any{"client_id": clientID, "role": "approver", "session_id": sid}},
		{Method: "session.env.set", Params: map[string]any{"env": map[string]string{"LANG": "C.UTF-8", "LC_ALL": "C.UTF-8",
			"PATH": "/usr/local/bin:/usr/bin:/bin", "TERM": "xterm-256color"}, "session_id": sid}},
		{Method: "session.code_mode", Params: map[string]any{"background": false, "env": nil, "interactive": true, "session_id": sid},
			StopIf: map[string]any{"state": "opt_in"}},
		{Method: "session.attach", Params: map[string]any{"accept": []string{"compact_delta"}, "client_id": clientID, "load_mods": true,
			"role": "approver", "session_id": sid}},
		{Method: "session.snapshot", Params: map[string]any{"session_id": sid, "tail_items": 200}},
		{Method: "settings.get", Params: map[string]any{"session_id": sid}, View: "values"},
		{Method: "session.presence", Params: map[string]any{"session_id": sid}, Optional: true},
		{Method: "session.tasks", Params: map[string]any{"session_id": sid}, Optional: true},
		{Method: "session.messages", Params: map[string]any{"limit": 50, "session_id": sid, "state": "pending"}, Optional: true},
	}
}

type openAnswer struct {
	SessionID string `json:"session_id"`
	Stopped   bool   `json:"stopped"`
	Steps     []struct {
		Method string          `json:"method"`
		Error  json.RawMessage `json:"error"`
	} `json:"steps"`
}

func openGuardWorkspace(t *testing.T) string {
	t.Helper()
	ws := filepath.Join(t.TempDir(), "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	// A git repository, as most workspaces are (the create looks it up
	// for the stale worktree sweep).
	if out, err := exec.Command("git", "init", "-q", ws).CombinedOutput(); err != nil {
		t.Logf("git init: %v %s", err, out)
	}
	return ws
}

// openLaunch sends the launch's session.open; it fails the test unless
// every step but the optional ones answered.
func openLaunch(t *testing.T, c *client.Client, ws string, n int) {
	t.Helper()
	steps := launchSteps(ws, c.ClientID(), n)
	var out openAnswer
	if err := c.Do(context.Background(), "session.open", map[string]any{"steps": steps}, &out); err != nil {
		t.Fatalf("session.open: %v", err)
	}
	if out.Stopped || len(out.Steps) != len(steps) {
		t.Fatalf("session.open stopped after %d steps: %+v", len(out.Steps), out)
	}
	for i, st := range out.Steps {
		if len(st.Error) > 0 && !steps[i].Optional {
			t.Fatalf("session.open step %s: %s", st.Method, st.Error)
		}
	}
}

// settle waits until the event listeners have run for every event the
// counted work committed (they read and write too: the home store
// mirror, the hooks) and the outbox marker has marked them all, so that
// the count holds the whole of the launch's work, none of it falls out
// of the window and no marker round straddles its ends. The outbox is
// read through a connection of its own, which the observer does not see.
func settle(t *testing.T, d *daemontest.Daemon, cnt *sqlCounter, delivered0 int64) {
	t.Helper()
	side, err := sql.Open("sqlite", "file:"+d.App.DB().Path()+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer side.Close()
	deadline := time.Now().Add(60 * time.Second)
	for {
		cnt.mu.Lock()
		evs := 0
		for q, n := range cnt.byQuery {
			if strings.HasPrefix(q, "INSERT INTO events ") {
				evs += n
			}
		}
		cnt.mu.Unlock()
		delivered, pending := d.App.ListenerCounts()
		unmarked := -1
		if delivered-delivered0 >= int64(evs) && pending == 0 {
			if err := side.QueryRow(`SELECT COUNT(*) FROM outbox`).Scan(&unmarked); err != nil {
				t.Fatal(err)
			}
			if unmarked == 0 {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the launch did not settle: %d of %d events delivered, %d listener calls pending, %d outbox entries", delivered-delivered0,
				evs, pending, unmarked)
		}
		time.Sleep(time.Millisecond)
	}
}

// launchCount is the database work of one launch: every statement and
// write transaction from the open until its listeners ended, but those
// of the loops that follow the time, not the launch (PERF-GUARD-02
// bounds them apart): the outbox dispatcher's marker rounds and
// discovery, the scheduler's tick (its first after the start, and then
// hourly, prunes ended schedules).
type launchCount struct {
	// stmts: the statements but the session-row reads, which are
	// counted apart (sessionReads): the row cache answers a read unless
	// a write ran meanwhile, so their count depends on how the
	// listeners' reads fall between the steps' writes.
	stmts, sessionReads, begins, events int
	list                                string
}

func countLaunch(t *testing.T, d *daemontest.Daemon, c *client.Client, cnt *sqlCounter, ws string, n int) launchCount {
	t.Helper()
	delivered0, _ := d.App.ListenerCounts()
	cnt.start()
	openLaunch(t, c, ws, n)
	settle(t, d, cnt, delivered0)
	got, list := cnt.stop()
	stmts, begins := got.stmts, got.begins
	var kept []string
	for _, line := range strings.Split(strings.TrimRight(list, "\n"), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		k, _ := strconv.Atoi(f[0])
		switch {
		case strings.Contains(line, "SELECT o.session_id, MAX(e.sequence)"): // Dispatcher.discover
			stmts -= k
			continue
		case strings.Contains(line, "SELECT MIN(CASE WHEN enabled=1 THEN next_run_at END)"): // scheduler tick (Due)
			stmts -= k
			continue
		case strings.Contains(line, "DELETE FROM schedules WHERE end_reason<>''"): // scheduler tick (PruneEnded), its own transaction
			stmts -= k
			begins -= k
			continue
		}
		kept = append(kept, line)
	}
	return launchCount{stmts: stmts - got.session, sessionReads: got.session, begins: begins, events: got.events,
		list: strings.Join(kept, "\n")}
}

// PERF-DMN-18: the database work of a launch's session.open (`sxh` in a
// new session: create, launch environment, Code Mode, the attach with
// the mods, the tail snapshot, the settings, the hooks' steps), counted
// through the storage observer on the whole daemon with session
// sockets, until the event listeners of what it committed have run.
// Every write stays immediate (owner decision O-DMN-1): the guard holds
// the number of statements, write transactions and events, so that a
// step that brings back a per-request read, a sequence read-back, a
// reread of the session row or a transaction of its own fails here.
func TestSessionOpenSQLGuard(t *testing.T) {
	var cnt sqlCounter
	d := daemontest.Start(t, daemontest.Options{SessionSockets: true})
	cnt.marks = d.App.Dispatcher().MarkRounds
	d.App.DB().SetObserver(&cnt)
	ws := openGuardWorkspace(t)
	c := d.Client(t)
	// The first launch warms the daemon up, as a running daemon is when
	// sxh starts (its first session in the folder: probes, caches).
	countLaunch(t, d, c, &cnt, ws, 0)
	got := countLaunch(t, d, c, &cnt, ws, 1)
	t.Logf("launch: %d statements and %d session-row reads, %d write transactions, %d events", got.stmts, got.sessionReads,
		got.begins, got.events)
	if testing.Verbose() {
		t.Logf("statements:\n%s", got.list)
	}
	var why []string
	if got.stmts > guardOpenStatements {
		why = append(why, fmt.Sprintf("%d statements, budget %d", got.stmts, guardOpenStatements))
	}
	if got.sessionReads > guardOpenSessionReads {
		why = append(why, fmt.Sprintf("%d session-row reads, budget %d", got.sessionReads, guardOpenSessionReads))
	}
	if got.begins > guardOpenTx {
		why = append(why, fmt.Sprintf("%d write transactions, budget %d", got.begins, guardOpenTx))
	}
	if got.events > guardOpenEvents {
		why = append(why, fmt.Sprintf("%d events, budget %d", got.events, guardOpenEvents))
	}
	if len(why) > 0 {
		t.Errorf("session.open launch: %s (PERF-DMN-18)\n%s", strings.Join(why, "; "), got.list)
	}
}

// Budgets (PERF-DMN-18): the counts of a launch on a warm daemon.
// Before phase 3's daemon follow-up (P3-DMN) a launch ran 53 statements
// (55-56 with the session-row reads), 4 write transactions and 2 events;
// one statement per sequence (an upsert returning the value, was an
// update and a read), the attachment list cache (Server.authorize read
// it for every request) and the attach answered from the row it wrote
// bring the statements to 47. The session-row reads (2-4 measured in 30
// runs, from 2-3) depend on how the home store's listener and the steps
// interleave with the writes (the row cache keeps a row read before no
// write); the bound is the steps that read the row after a write.
const (
	guardOpenStatements   = 47
	guardOpenSessionReads = 6
	guardOpenTx           = 4
	guardOpenEvents       = 2
)

// stepTiming is the database work and the time of one step.
type stepTiming struct {
	method    string
	stmts     int
	wall, cpu time.Duration
}

func procCPU() time.Duration {
	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

// TestSessionOpenStepTimes (SXH_PERF=1) times each step of the launch's
// session.open, each sent as a one-step open on the same connection (the
// same work through Handle), over SXH_PERF_OPEN_RUNS launches (default
// 50): wall and process CPU per step, p50 and p90. A study tool, not a
// guard (docs/perf/results/phase3-dmn.md).
func TestSessionOpenStepTimes(t *testing.T) {
	if os.Getenv("SXH_PERF") != "1" {
		t.Skip("performance study: set SXH_PERF=1")
	}
	runs := 50
	if v, err := strconv.Atoi(os.Getenv("SXH_PERF_OPEN_RUNS")); err == nil && v > 0 {
		runs = v
	}
	var cnt sqlCounter
	d := daemontest.Start(t, daemontest.Options{SessionSockets: true})
	d.App.DB().SetObserver(&cnt)
	ws := openGuardWorkspace(t)
	c := d.Client(t)
	ctx := context.Background()
	var all [][]stepTiming
	for n := 0; n <= runs; n++ {
		sid := ""
		var row []stepTiming
		for _, st := range launchSteps(ws, c.ClientID(), n) {
			req := map[string]any{"steps": []openStep{st}}
			if sid != "" {
				req["session_id"] = sid
			}
			var out openAnswer
			cnt.start()
			cpu0, t0 := procCPU(), time.Now()
			err := c.Do(ctx, "session.open", req, &out)
			wall, cpu := time.Since(t0), procCPU()-cpu0
			got, _ := cnt.stop()
			if err != nil {
				t.Fatalf("%s: %v", st.Method, err)
			}
			if sid == "" {
				sid = out.SessionID
			}
			row = append(row, stepTiming{method: st.Method, stmts: got.stmts, wall: wall, cpu: cpu})
		}
		if n > 0 { // the first launch warms up
			all = append(all, row)
		}
	}
	pct := func(ds []time.Duration, p int) time.Duration {
		sort.Slice(ds, func(a, b int) bool { return ds[a] < ds[b] })
		return ds[len(ds)*p/100].Round(10 * time.Microsecond)
	}
	for i := range all[0] {
		var w, cp []time.Duration
		st := 0
		for _, r := range all {
			w, cp = append(w, r[i].wall), append(cp, r[i].cpu)
			st += r[i].stmts
		}
		t.Logf("%-18s wall p50 %8v p90 %8v  cpu p50 %8v  statements %.1f", all[0][i].method, pct(w, 50), pct(w, 90), pct(cp, 50),
			float64(st)/float64(len(all)))
	}
	var tw, tc []time.Duration
	for _, r := range all {
		var w, cp time.Duration
		for _, s := range r {
			w, cp = w+s.wall, cp+s.cpu
		}
		tw, tc = append(tw, w), append(tc, cp)
	}
	t.Logf("launch: wall p50 %v p90 %v, cpu p50 %v (%d runs; load %s)", pct(tw, 50), pct(tw, 90), pct(tc, 50), len(all), loadAvg())
}

func loadAvg() string {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return "?"
	}
	f := strings.Fields(string(b))
	if len(f) < 3 {
		return "?"
	}
	return strings.Join(f[:3], " ")
}
