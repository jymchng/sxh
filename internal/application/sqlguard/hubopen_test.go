package sqlguard

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/events/subscription"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

// guardOverviewStatements bounds the statements of one session.overview
// when no session changed since the last one, whatever the number of
// sessions (OWN-121, docs/perf/results/hub-open.md): 12 when the guard
// landed (2026-12-25), none of them over the events table or every
// turn. Before it an overview ran four statements over the whole events,
// turns and items tables, two to three per session, and read one
// state.json per session.
const guardOverviewStatements = 13

// guardOverviewLoads bounds the sessions whose history is read again
// after one turn of one session (the turn's end, then the job state its
// classifier writes).
const guardOverviewLoads = 4

// PERF-GUARD-02, the agents view's share (docs/perf/prd-06-perf-guards.md):
// what session.overview costs is counted, not timed. An overview of
// sessions at rest runs a fixed number of statements, none of them per
// session and none over the whole history; a turn in one session makes
// the next overview read that session again and no other; and what the
// kept facts answer is what a full read answers.
func TestHubOverviewSQLGuard(t *testing.T) {
	c := sqlCounter{skipFiles: true}
	d := daemontest.Start(t, daemontest.Options{})
	app := d.App
	app.DB().SetObserver(&c)
	ctx := context.Background()
	ws := filepath.Join(t.TempDir(), "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	d.Fake().SetSteps(fake.TextStep{Chunks: []string{"the answer"}})
	ag := app.Agents()
	if ag == nil {
		t.Fatal("no agents module")
	}
	turn := func(sid, input string) {
		t.Helper()
		sub := app.Bus().Subscribe(sid, subscription.Durable, 4096)
		defer sub.Unsubscribe()
		tr, err := app.TurnSubmit(ctx, sid, input, "")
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
				for app.Workers().ActiveCount() > 0 {
					if wctx.Err() != nil {
						t.Fatalf("turn %s: the execution did not end", tr.ID)
					}
					time.Sleep(time.Millisecond)
				}
				return
			}
		}
	}
	var ids []string
	add := func(n int) {
		t.Helper()
		for i := 0; i < n; i++ {
			s, err := app.SessionCreate(ctx, fmt.Sprintf("s%d", len(ids)), ws, "")
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, s.ID)
			if len(ids)%4 != 0 { // every fourth session never ran a turn
				turn(s.ID, fmt.Sprintf("the first prompt of session %d", len(ids)))
			}
		}
	}
	overview := func() string {
		t.Helper()
		list, err := ag.Overview(ctx, application.OverviewOptions{IncludeArchived: true})
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(list)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	// settle reads overviews until one reads no session's history: the
	// job state of an ended turn is written a moment after the turn.
	// It returns how many sessions were read on the way.
	settle := func() int64 {
		t.Helper()
		start := ag.HubHistoryLoads()
		deadline := time.Now().Add(30 * time.Second)
		quiet := 0
		for quiet < 3 {
			before := ag.HubHistoryLoads()
			overview()
			if ag.HubHistoryLoads() == before {
				quiet++
			} else {
				quiet = 0
			}
			if time.Now().After(deadline) {
				t.Fatal("the overview keeps reading sessions that did not change")
			}
			time.Sleep(20 * time.Millisecond)
		}
		return ag.HubHistoryLoads() - start
	}
	count := func() (int, string) {
		t.Helper()
		loads := ag.HubHistoryLoads()
		c.start()
		overview()
		n, list := c.stop()
		if got := ag.HubHistoryLoads() - loads; got != 0 {
			t.Errorf("an overview of sessions at rest read the history of %d sessions, want 0", got)
		}
		return n.stmts, list
	}
	// same compares the kept facts with a full read.
	same := func(when string) {
		t.Helper()
		kept := overview()
		ag.SetHubHistoryCache(false)
		full := overview()
		ag.SetHubHistoryCache(true)
		if kept != full {
			t.Errorf("%s: the overview from the kept facts differs from a full read\nkept: %s\nfull: %s", when, kept, full)
		}
		settle()
	}

	add(12)
	settle()
	few, fewList := count()
	same("12 sessions")
	add(12)
	settle()
	many, manyList := count()
	t.Logf("statements per overview: %d with 12 sessions, %d with 24", few, many)
	if testing.Verbose() {
		t.Logf("24 sessions:\n%s", manyList)
	}
	if many != few {
		t.Errorf("an overview of 24 sessions runs %d statements and one of 12 runs %d: its cost grows with the sessions (PERF-GUARD-02)\n12:\n%s\n24:\n%s",
			many, few, fewList, manyList)
	}
	if many > guardOverviewStatements {
		t.Errorf("statements per overview = %d, budget %d (PERF-GUARD-02)\n%s", many, guardOverviewStatements, manyList)
	}
	for _, q := range strings.Split(manyList, "\n") {
		// No statement walks the events table or every turn.
		if strings.Contains(q, "FROM events") || strings.Contains(q, "MAX(created_at)") || strings.Contains(q, "MIN(created_at)") {
			t.Errorf("an overview of sessions at rest reads the history: %s", strings.TrimSpace(q))
		}
	}
	same("24 sessions")

	// One session runs a turn: it is read again, and no other.
	turn(ids[0], "a second prompt")
	if got := settle(); got < 1 || got > guardOverviewLoads {
		t.Errorf("after a turn of one session the overviews read the history of %d sessions, want 1 to %d", got, guardOverviewLoads)
	}
	if n, list := count(); n != many {
		t.Errorf("statements per overview after the turn = %d, want %d\n%s", n, many, list)
	}
	same("after a turn")

	// Renamed, archived, deleted: each shows in the next overview.
	if _, err := app.SessionUpdate(ctx, ids[1], "renamed", nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(overview(), `"renamed"`) {
		t.Error("the new name of a session is missing from the overview")
	}
	if _, err := app.SessionArchive(ctx, ids[2]); err != nil {
		t.Fatal(err)
	}
	if err := app.SessionDelete(ctx, ids[2]); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(overview(), ids[2]) {
		t.Error("a deleted session is still in the overview")
	}
	same("after a rename and a delete")
}
