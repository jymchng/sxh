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

// OWN-122 (docs/perf/results/hub-open.md, "A daemon that was just
// started"): the first session.overview of a new daemon read the history
// of every session once, so `sxh agents` that started the daemon showed
// `Loading sessions…` before its rows, where Claude Code's first frame
// holds them. The history facts are kept on disk when a daemon closes
// (<data dir>/cache/hub-rest.json) and the next daemon's first overview
// reads no session's history; its answer is what a full read answers.
// An entry whose session changed since it was written is not used.
func TestHubOverviewAfterARestartReadsNoHistory(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	ws := filepath.Join(t.TempDir(), "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	turn := func(sid, input string) {
		t.Helper()
		app := d.App
		d.Fake().SetSteps(fake.TextStep{Chunks: []string{"the answer to " + input}})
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
	overview := func() string {
		t.Helper()
		list, err := d.App.Agents().Overview(ctx, application.OverviewOptions{IncludeArchived: true})
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(list)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	// settle reads overviews until one reads no session's history.
	settle := func() {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for quiet := 0; quiet < 3; {
			before := d.App.Agents().HubHistoryLoads()
			overview()
			if d.App.Agents().HubHistoryLoads() == before {
				quiet++
			} else {
				quiet = 0
			}
			if time.Now().After(deadline) {
				t.Fatal("the overview keeps reading sessions that did not change")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	full := func() string {
		t.Helper()
		ag := d.App.Agents()
		ag.SetHubHistoryCache(false)
		defer ag.SetHubHistoryCache(true)
		return overview()
	}
	var ids []string
	for i := 0; i < 6; i++ {
		s, err := d.App.SessionCreate(ctx, fmt.Sprintf("s%d", i), ws, "")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, s.ID)
		if i != 5 { // one session never ran a turn
			turn(s.ID, fmt.Sprintf("the first prompt of session %d", i))
		}
	}
	settle()
	file := filepath.Join(d.Dir, "cache", "hub-rest.json")

	d.Restart(t)
	kept, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("the closing daemon wrote no history facts: %v", err)
	}
	ag := d.App.Agents()
	loads := ag.HubHistoryLoads()
	first := overview()
	if n := ag.HubHistoryLoads() - loads; n != 0 {
		t.Errorf("the first overview after a restart read the history of %d sessions, want 0 (they are in %s)", n, file)
	}
	if want := full(); first != want {
		t.Errorf("the first overview after a restart differs from a full read\nkept: %s\nfull: %s", first, want)
	}
	settle()

	// A session that changed after the file was written is read again:
	// the old file is put back over the one the closing daemon writes.
	turn(ids[0], "a second prompt")
	settle()
	d.Stop()
	if err := os.WriteFile(file, kept, 0o600); err != nil {
		t.Fatal(err)
	}
	d.Restart(t)
	ag = d.App.Agents()
	loads = ag.HubHistoryLoads()
	stale := overview()
	if n := ag.HubHistoryLoads() - loads; n != 1 {
		t.Errorf("with an older file the first overview read %d sessions, want 1 (the one that changed)", n)
	}
	if want := full(); stale != want {
		t.Errorf("the overview from an older file differs from a full read\nkept: %s\nfull: %s", stale, want)
	}
	if !strings.Contains(stale, "the answer to a second prompt") {
		t.Errorf("the changed session's row is the old one: %s", stale)
	}

	// A file that cannot be read costs a full read and nothing else.
	d.Stop()
	if err := os.WriteFile(file, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	d.Restart(t)
	if got, want := overview(), full(); got != want {
		t.Errorf("after an unreadable file the overview differs from a full read\ngot:  %s\nfull: %s", got, want)
	}
}
