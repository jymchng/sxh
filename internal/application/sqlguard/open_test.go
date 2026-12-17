package sqlguard

import (
	"context"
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

// openStep is one step of the launch's second session.open, as the
// client sends it (cmd/sxh/startup_open.go openSession for a new
// session in the TUI, captured from a real launch).
type openStep struct {
	method string
	params map[string]any
}

func launchSteps(ws, clientID string, n int) []openStep {
	sid := "$session"
	return []openStep{
		{"session.create", map[string]any{"idempotency_key": fmt.Sprintf("open-guard-%d", n), "interactive": true,
			"name": fmt.Sprintf("ws-guard-%d", n), "workspace_path": ws}},
		{"session.attach", map[string]any{"client_id": clientID, "role": "approver", "session_id": sid}},
		{"session.env.set", map[string]any{"env": map[string]string{"LANG": "C.UTF-8", "LC_ALL": "C.UTF-8",
			"PATH": "/usr/local/bin:/usr/bin:/bin", "TERM": "xterm-256color"}, "session_id": sid}},
		{"session.code_mode", map[string]any{"background": false, "env": nil, "interactive": true, "session_id": sid}},
		{"session.attach", map[string]any{"accept": []string{"compact_delta"}, "client_id": clientID, "load_mods": true,
			"role": "approver", "session_id": sid}},
		{"session.snapshot", map[string]any{"session_id": sid, "tail_items": 200}},
		{"settings.get", map[string]any{"session_id": sid}},
		{"session.presence", map[string]any{"session_id": sid}},
		{"session.tasks", map[string]any{"session_id": sid}},
		{"session.messages", map[string]any{"limit": 50, "session_id": sid, "state": "pending"}},
	}
}

// stepCount is the database work and the time of one step.
type stepCount struct {
	method  string
	stmts   int
	begins  int
	events  int
	wall    time.Duration
	cpu     time.Duration
	queries string
}

func procCPU() time.Duration {
	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

// runLaunch sends the launch's steps one by one on c (the work of the
// open is the same: each step goes through Handle), counting each.
func runLaunch(t *testing.T, c *client.Client, cnt *sqlCounter, ws string, n int) []stepCount {
	t.Helper()
	ctx := context.Background()
	sid := ""
	var out []stepCount
	for _, st := range launchSteps(ws, c.ClientID(), n) {
		params := map[string]any{}
		for k, v := range st.params {
			if v == "$session" {
				v = sid
			}
			params[k] = v
		}
		var res json.RawMessage
		cnt.start()
		cpu0, t0 := procCPU(), time.Now()
		err := c.Do(ctx, st.method, params, &res)
		wall, cpu := time.Since(t0), procCPU()-cpu0
		got, list := cnt.stop()
		if err != nil && st.method != "session.presence" && st.method != "session.tasks" && st.method != "session.messages" {
			t.Fatalf("%s: %v", st.method, err)
		}
		if st.method == "session.create" {
			var r struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal(res, &r)
			sid = r.ID
		}
		out = append(out, stepCount{method: st.method, stmts: got.stmts, begins: got.begins + got.marks, events: got.events,
			wall: wall, cpu: cpu, queries: list})
	}
	return out
}

func guardWorkspace(t *testing.T) string {
	t.Helper()
	ws := filepath.Join(t.TempDir(), "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", ws).CombinedOutput(); err != nil {
		t.Logf("git init: %v %s", err, out)
	}
	return ws
}

// PERF-DMN-18: the database work of a launch's session.open (a new
// session in the TUI: create, attach, launch environment, Code Mode,
// attach with mods, snapshot, settings, the hooks' steps), counted
// through the storage observer on the whole daemon. Every write stays
// immediate (owner decision O-DMN-1); the guard holds the number of
// statements and write transactions so that a step that brings back a
// per-row transaction, a reread or an extra event fails here.
func TestSessionOpenSQLGuard(t *testing.T) {
	var cnt sqlCounter
	d := daemontest.Start(t, daemontest.Options{})
	cnt.marks = d.App.Dispatcher().MarkRounds
	d.App.DB().SetObserver(&cnt)
	ws := guardWorkspace(t)
	c := d.Client(t)
	// The first launch warms the daemon up (as a running daemon is when
	// sxh starts): its probes and caches.
	runLaunch(t, c, &cnt, ws, 0)
	runs := 1
	if v, err := strconv.Atoi(os.Getenv("SXH_PERF_OPEN_RUNS")); err == nil && v > 0 {
		runs = v
	}
	var all [][]stepCount
	for i := 1; i <= runs; i++ {
		all = append(all, runLaunch(t, c, &cnt, ws, i))
	}
	last := all[len(all)-1]
	total := stepCount{method: "total"}
	for _, s := range last {
		total.stmts += s.stmts
		total.begins += s.begins
		total.events += s.events
	}
	for i, s := range last {
		walls := make([]time.Duration, 0, runs)
		cpus := make([]time.Duration, 0, runs)
		for _, r := range all {
			walls = append(walls, r[i].wall)
			cpus = append(cpus, r[i].cpu)
		}
		sort.Slice(walls, func(a, b int) bool { return walls[a] < walls[b] })
		sort.Slice(cpus, func(a, b int) bool { return cpus[a] < cpus[b] })
		t.Logf("%-18s %4d statements %3d write tx %3d events; wall p50 %v, cpu p50 %v", s.method, s.stmts, s.begins, s.events,
			walls[len(walls)/2].Round(10*time.Microsecond), cpus[len(cpus)/2].Round(10*time.Microsecond))
		if testing.Verbose() {
			t.Logf("%s statements:\n%s", s.method, s.queries)
		}
	}
	var sums []time.Duration
	var csums []time.Duration
	for _, r := range all {
		var w, cp time.Duration
		for _, s := range r {
			w += s.wall
			cp += s.cpu
		}
		sums = append(sums, w)
		csums = append(csums, cp)
	}
	sort.Slice(sums, func(a, b int) bool { return sums[a] < sums[b] })
	sort.Slice(csums, func(a, b int) bool { return csums[a] < csums[b] })
	t.Logf("launch: %d statements, %d write tx, %d events; wall p50 %v, cpu p50 %v (%d runs)", total.stmts, total.begins,
		total.events, sums[len(sums)/2].Round(10*time.Microsecond), csums[len(csums)/2].Round(10*time.Microsecond), runs)
	var why []string
	if total.stmts > guardOpenStatements {
		why = append(why, fmt.Sprintf("statements %d > %d", total.stmts, guardOpenStatements))
	}
	if total.begins > guardOpenTx {
		why = append(why, fmt.Sprintf("write tx %d > %d", total.begins, guardOpenTx))
	}
	if len(why) > 0 {
		var b strings.Builder
		for _, s := range last {
			fmt.Fprintf(&b, "%s: %d statements, %d write tx\n%s", s.method, s.stmts, s.begins, s.queries)
		}
		t.Errorf("session.open launch: %s (PERF-DMN-18)\n%s", strings.Join(why, ", "), b.String())
	}
}

// Budgets (PERF-DMN-18), the counts of a launch on a warm daemon.
const (
	guardOpenStatements = 100000
	guardOpenTx         = 100000
)
