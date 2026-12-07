package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Shell jobs, stopped sessions and the hub's own session in the agent hub
// (HUB-25, HUB-26, HUB-27), as Claude Code 2.1.337 shows them
// (docs/cc-parity/agents-hub-parity.md §9).

// shellJobEntries is session.overview with shell jobs in every state, a
// stopped session and a finished model session.
func shellJobEntries() []map[string]any {
	ago := func(d time.Duration) string { return fixedNow.Add(-d).Format(time.RFC3339) }
	job := func(id, state string, more map[string]any) map[string]any {
		m := map[string]any{"shell_id": "shl-" + id, "command": id, "state": state}
		for k, v := range more {
			m[k] = v
		}
		return m
	}
	return []map[string]any{
		{"session_id": "ses-w1", "name": "! for i in $(seq 1 600); do echo w1 $i; …", "status": "running", "activity": "w1 14",
			"created_at": ago(14 * time.Second), "last_activity_at": ago(time.Second), "shell": job("w1", "running", map[string]any{"last_line": "w1 14"})},
		{"session_id": "ses-sl", "name": "! sleep 300", "status": "running", "created_at": ago(10 * time.Second),
			"last_activity_at": ago(10 * time.Second), "shell": job("sl", "running", nil)},
		{"session_id": "ses-md", "name": "pong response", "status": "idle", "activity": "pong", "turn_id": "t-9", "turn_status": "COMPLETED",
			"created_at": ago(3 * time.Minute), "last_activity_at": ago(3*time.Minute - 6*time.Second)},
		{"session_id": "ses-st", "name": "! sleep 500", "status": "stopped", "activity": "stopped", "created_at": ago(4 * time.Minute),
			"last_activity_at": ago(2 * time.Minute), "shell": job("st", "stopped", nil)},
		{"session_id": "ses-ms", "name": "refactor parser", "status": "stopped", "activity": "stopped", "turn_id": "t-2", "turn_status": "CANCELLED",
			"created_at": ago(20 * time.Minute), "last_activity_at": ago(18 * time.Minute)},
		{"session_id": "ses-bad", "name": "! echo bad; exit 3", "status": "failed", "activity": "exit 3 — bad", "error": "exit 3 — bad",
			"created_at": ago(30 * time.Minute), "last_activity_at": ago(30*time.Minute - time.Second), "shell": job("bad", "failed", map[string]any{"exit_code": 3, "last_line": "bad"})},
		{"session_id": "ses-a1", "name": "! echo a1", "status": "idle", "activity": "a1", "created_at": ago(40 * time.Minute),
			"last_activity_at": ago(40 * time.Minute), "shell": job("a1", "done", map[string]any{"last_line": "a1"})},
		// The holder of this root hub and of another one: never listed.
		{"session_id": "ses-1", "name": "ws-1202-1200", "status": "idle", "hub_holder": true, "created_at": ago(time.Minute)},
		{"session_id": "ses-h2", "name": "ws-1202-1158", "status": "idle", "hub_holder": true, "created_at": ago(3 * time.Minute)},
	}
}

func TestTUI5GoldenHubShellJobs(t *testing.T) {
	tui5Golden(t, "hub-shell-jobs", func(f *fixture) {
		f.route(router{"session.overview": okv(map[string]any{"sessions": shellJobEntries()})})
		f.m.o.HubHolder = "ses-1"
		f.m.openHub(true)
		f.advance(0)
	})
}

// HUB-25: with shell_async the dispatch asks for an async command, the
// row is listed at once, the overview's job row is under Working with its
// last line, the hub polls at 2 s while a job runs even on a live feed,
// and Ctrl+X stops the job with session.shell_cancel.
func TestTUI5HubShellJobAsync(t *testing.T) {
	f := hubFixture(t, append(append([]string(nil), tui5Features...), "shell_async")...)
	f.m.o.Caps.Methods["session.shell"] = true
	f.m.o.Caps.Methods["session.shell_cancel"] = true
	f.route(router{
		"session.overview": okv(map[string]any{"sessions": []any{}}),
		"session.shell": func(p map[string]any) (any, error) {
			if p["async"] != true {
				t.Errorf("session.shell without async: %+v", p)
			}
			return map[string]any{"shell_id": "shl-w1", "async": true}, nil
		},
		"session.shell_cancel": okv(map[string]any{"cancelled": true}),
	})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	f.m.openHub(true)
	f.advance(0)
	f.has("nothing running")
	f.typeText("!")
	f.typeText("for i in $(seq 1 600); do echo w1 $i; sleep 1; done")
	f.key("enter")
	p := f.lastCall("session.shell")
	if p["command"] != "for i in $(seq 1 600); do echo w1 $i; sleep 1; done" || p["idempotency_key"] == "" {
		t.Fatalf("session.shell %+v", p)
	}
	f.has("1 working", "! for i in $(seq 1 600)", "starting…")
	f.lacks("not dispatched")
	f.lacks("exited")
	if f.hub().Input() != "" {
		t.Fatalf("the command came back into the input: %q", f.hub().Input())
	}
	// The overview has the job: Working, last line, and Ctrl+X stops it.
	sid := f.hub().Selected()
	entry := map[string]any{"session_id": sid, "name": "! for i in $(seq 1 600); do echo w1 $i; …", "status": "running", "activity": "w1 3",
		"created_at": fixedNow.Format(time.RFC3339), "last_activity_at": fixedNow.Format(time.RFC3339),
		"shell": map[string]any{"shell_id": "shl-w1", "command": "x", "state": "running", "last_line": "w1 3"}}
	f.route(router{"session.overview": okv(map[string]any{"sessions": []any{entry}}),
		"session.shell_cancel": okv(map[string]any{"cancelled": true})})
	f.advance(600 * time.Millisecond)
	f.has("1 working", "w1 3")
	f.lacks("idle")
	n := len(f.link.CallsTo("session.overview"))
	f.advance(2100 * time.Millisecond)
	if len(f.link.CallsTo("session.overview")) <= n {
		t.Fatal("a running job is not polled every 2 s")
	}
	f.key("ctrl+x")
	c := f.lastCall("session.shell_cancel")
	if c["session_id"] != sid || c["shell_id"] != "shl-w1" {
		t.Fatalf("session.shell_cancel %+v", c)
	}
	if len(f.link.CallsTo("turn.cancel")) != 0 {
		t.Fatal("a shell job was stopped as a turn")
	}
	f.has("stopped · ctrl+x again to remove")
}

// HUB-25: a daemon without shell_async answers session.shell when the
// command ends. The dispatch does not wait for it: the row is live after
// a short grace, and the call's deadline is not a dispatch failure (the
// command keeps running in sxh-daemon). A refusal within the grace still
// puts the command back.
func TestTUI5HubShellJobOlderDaemon(t *testing.T) {
	old := shellJobGrace
	shellJobGrace = 40 * time.Millisecond
	defer func() { shellJobGrace = old }()

	f := hubFixture(t)
	f.m.o.Caps.Methods["session.shell"] = true
	release := make(chan struct{})
	defer close(release)
	f.route(router{
		"session.overview": okv(map[string]any{"sessions": []any{}}),
		"session.shell": func(p map[string]any) (any, error) {
			if _, ok := p["async"]; ok {
				t.Errorf("async sent to a daemon without shell_async: %+v", p)
			}
			<-release // the command runs longer than any call deadline
			return nil, errors.New("session.shell: sxh-daemon did not answer in time")
		},
	})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	f.m.openHub(true)
	f.advance(0)
	f.typeText("!")
	f.typeText("sleep 600")
	f.key("enter")
	f.has("1 working", "! sleep 600", "starting…")
	f.lacks("not dispatched")
	if f.hub().Input() != "" {
		t.Fatalf("the command came back into the input: %q", f.hub().Input())
	}

	// A refusal comes back at once.
	g := hubFixture(t)
	g.m.o.Caps.Methods["session.shell"] = true
	g.route(router{
		"session.overview": okv(map[string]any{"sessions": []any{}}),
		"session.shell":    func(map[string]any) (any, error) { return nil, errors.New("session is TERMINATED") },
	})
	g.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	g.m.openHub(true)
	g.advance(0)
	g.typeText("!")
	g.typeText("make test")
	g.key("enter")
	g.has("not dispatched: session is TERMINATED")
	if g.hub().Input() != "make test" {
		t.Fatalf("the refused command is not back in the input: %q", g.hub().Input())
	}
}

// HUB-27: a root hub on a holder session starts on the empty state and
// lists no holder; the footer's agent count ignores holders as well.
func TestTUI5HubHolderNotListed(t *testing.T) {
	f := hubFixture(t)
	f.m.o.HubHolder = "ses-1"
	f.route(router{"session.overview": okv(map[string]any{"sessions": []any{
		map[string]any{"session_id": "ses-1", "name": "ws-1202-1200", "status": "idle"}, // unflagged: an older daemon
		map[string]any{"session_id": "ses-h2", "name": "ws-1202-1158", "status": "idle", "hub_holder": true},
	}})})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	f.m.openHub(true)
	f.advance(0)
	f.has("nothing running", "Sessions at work, even after you exit")
	f.lacks("ws-1202")
	if s := f.screen(); strings.Contains(s, "completed") && !strings.Contains(s, "Completed\n") {
		t.Fatalf("counts on an empty hub:\n%s", s)
	}
	if o := f.hub().Options(); o.Holder != "ses-1" || !o.Root {
		t.Fatalf("hub options %+v", o)
	}
	if n := foot(f.m).others; n != 0 {
		t.Fatalf("the footer counts %d other sessions (holders)", n)
	}
}

// HUB-27: the holder goes with its hub. An unused holder is deleted; a
// holder that was used (a turn, a shell command, queued turns, children)
// only loses its mark; holders that other hubs left behind (nobody
// attached, older than a minute, unused) are swept.
func TestHubHolderRemoveAndSweep(t *testing.T) {
	ago := func(d time.Duration) string { return fixedNow.Add(-d).Format(time.RFC3339) }
	f := hubFixture(t)
	f.route(router{
		"session.overview": okv(map[string]any{"sessions": []any{
			map[string]any{"session_id": "mine", "hub_holder": true, "attached_clients": 1, "created_at": ago(time.Hour)},
			map[string]any{"session_id": "used", "hub_holder": true, "turn_id": "t-1", "created_at": ago(time.Hour)},
			map[string]any{"session_id": "job", "hub_holder": true, "created_at": ago(time.Hour), "shell": map[string]any{"shell_id": "s", "state": "done"}},
			map[string]any{"session_id": "live", "hub_holder": true, "attached_clients": 1, "created_at": ago(time.Hour)},
			map[string]any{"session_id": "new", "hub_holder": true, "created_at": ago(10 * time.Second)},
			map[string]any{"session_id": "stale", "hub_holder": true, "created_at": ago(time.Hour)},
			map[string]any{"session_id": "real", "created_at": ago(time.Hour)},
		}}),
		"session.archive": okv(map[string]any{"status": "ARCHIVED"}),
		"session.delete":  okv(map[string]any{"deleted": true}),
		"session.update":  okv(map[string]any{}),
	})
	deleted := func() []string {
		var ids []string
		for _, c := range f.link.CallsTo("session.delete") {
			p, _ := c.Args[0].(map[string]any)
			ids = append(ids, p["session_id"].(string))
		}
		return ids
	}
	if n := SweepHubHolders(f.m.ctx, f.link, "mine", fixedNow); n != 1 {
		t.Fatalf("swept %d holders, want 1 (deleted %v)", n, deleted())
	}
	if got := deleted(); len(got) != 1 || got[0] != "stale" {
		t.Fatalf("swept %v, want only the stale holder", got)
	}
	// The hub leaves: its unused holder is deleted.
	if !RemoveHubHolder(f.m.ctx, f.link, "mine") {
		t.Fatal("the unused holder was kept")
	}
	if got := deleted(); len(got) != 2 || got[1] != "mine" {
		t.Fatalf("deleted %v", got)
	}
	// A used holder stays as an ordinary session: only the mark goes.
	if RemoveHubHolder(f.m.ctx, f.link, "used") {
		t.Fatal("a used holder was removed")
	}
	if len(deleted()) != 2 {
		t.Fatalf("a used holder was deleted: %v", deleted())
	}
	up := f.lastCall("session.update")
	md, _ := up["metadata"].(map[string]string)
	if v, ok := md[MetaHubHolder]; up["session_id"] != "used" || !ok || v != "" {
		t.Fatalf("session.update %+v", up)
	}
	// A holder that is gone already counts as removed.
	if !RemoveHubHolder(f.m.ctx, f.link, "nowhere") {
		t.Fatal("a missing holder is not removed")
	}
}
