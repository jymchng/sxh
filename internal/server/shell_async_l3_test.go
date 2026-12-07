package server_test

// L3 tests of shell jobs: session.shell {async} and the session.overview
// rows of a session whose latest run is a user shell command, as Claude
// Code 2.1.337 lists a `!` job of its agents view
// (docs/cc-parity/agents-hub-parity.md §9, features shell_async,
// overview_shell, overview_stopped, hub_holder).

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/pkg/client"
)

func overviewOf(t *testing.T, c *client.Client, sid string) client.OverviewEntry {
	t.Helper()
	ov, err := c.SessionOverview(context.Background(), client.OverviewOptions{})
	if err != nil {
		t.Fatalf("session.overview: %v", err)
	}
	for _, e := range ov.Sessions {
		if e.SessionID == sid {
			return e
		}
	}
	t.Fatalf("session %s is not in the overview", sid)
	return client.OverviewEntry{}
}

// HUB-25: an async command answers at once; the session reads running
// with its last output line while the command runs, then idle with the
// last line, and the outcome is recorded as a user_shell item.
func TestShellAsyncJobRunsAndCompletes(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")

	start := time.Now()
	res, err := c.SessionShell(ctx, sid, "echo one; sleep 1.2; printf 'two\\n\\n'", client.ShellOptions{IdempotencyKey: "job-1", Async: true})
	if err != nil || !res.Async || res.ShellID == "" || res.ItemID != "" {
		t.Fatalf("async session.shell: %+v %v", res, err)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("the async call waited for the command (%s)", took)
	}
	// A retry while it runs is the same answer, not a second command.
	again, err := c.SessionShell(ctx, sid, "echo one; sleep 1.2; printf 'two\\n\\n'", client.ShellOptions{IdempotencyKey: "job-1", Async: true})
	if err != nil || !again.Async || again.ShellID != res.ShellID {
		t.Fatalf("async retry: %+v %v (first %s)", again, err, res.ShellID)
	}
	waitFor(t, "the running row with its first line", func() bool {
		e := overviewOf(t, c, sid)
		return e.Status == "running" && e.Activity == "one" && e.Shell != nil && e.Shell.State == "running" && e.Shell.ShellID == res.ShellID
	})
	waitFor(t, "the finished row", func() bool {
		e := overviewOf(t, c, sid)
		return e.Shell != nil && e.Shell.State == "done"
	})
	e := overviewOf(t, c, sid)
	if e.Status != "idle" || e.Activity != "two" || e.Shell.ExitCode != 0 || e.Shell.EndedAt.IsZero() || e.Shell.Command == "" {
		t.Fatalf("finished job: status %q activity %q shell %+v", e.Status, e.Activity, e.Shell)
	}
	if e.LastActivityAt.Before(e.Shell.EndedAt.Add(-time.Second)) {
		t.Fatalf("last activity %s is before the job's end %s", e.LastActivityAt, e.Shell.EndedAt)
	}
	// The outcome is in the conversation.
	waitFor(t, "the user_shell item", func() bool {
		return len(itemsOfType(listItems(t, c, sid), "user_shell")) == 1
	})
}

// HUB-25: failures read as Claude Code's shell jobs: `exit 3 — <last
// line>`, `exit 2` without output, `(no output)` for a silent success.
func TestShellAsyncJobOutcomes(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	for _, tc := range []struct {
		cmd, status, state, activity string
		exit                         int
	}{
		{"echo bad; exit 3", "failed", "failed", "exit 3 — bad", 3},
		{"exit 2", "failed", "failed", "exit 2", 2},
		{"true", "idle", "done", "(no output)", 0},
		{"printf '\\033[31mred\\033[0m\\ttab\\n'", "idle", "done", "red tab", 0},
		{"echo out; echo err >&2", "idle", "done", "err", 0},
		{"kill -9 $$", "failed", "failed", "SIGKILL (137)", 137},
	} {
		sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
		if res, err := c.SessionShell(ctx, sid, tc.cmd, client.ShellOptions{Async: true}); err != nil || !res.Async {
			t.Fatalf("%s: %+v %v", tc.cmd, res, err)
		}
		waitFor(t, "the end of "+tc.cmd, func() bool {
			e := overviewOf(t, c, sid)
			return e.Shell != nil && e.Shell.State != "running"
		})
		e := overviewOf(t, c, sid)
		if e.Status != tc.status || e.Shell.State != tc.state || e.Activity != tc.activity || e.Shell.ExitCode != tc.exit {
			t.Errorf("%s: status %q state %q activity %q exit %d, want %q %q %q %d", tc.cmd, e.Status, e.Shell.State, e.Activity, e.Shell.ExitCode,
				tc.status, tc.state, tc.activity, tc.exit)
		}
		if tc.status == "failed" && e.Error != tc.activity {
			t.Errorf("%s: error %q, want %q", tc.cmd, e.Error, tc.activity)
		}
	}
}

// HUB-25, HUB-26: session.shell_cancel stops a running job; the row reads
// stopped (status and activity), and archiving a session stops its job.
func TestShellAsyncJobStopped(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	res, err := c.SessionShell(ctx, sid, "echo once; sleep 60", client.ShellOptions{Async: true})
	if err != nil || !res.Async {
		t.Fatalf("async session.shell: %+v %v", res, err)
	}
	waitFor(t, "the running row", func() bool { return overviewOf(t, c, sid).Activity == "once" })
	if ok, err := c.SessionShellCancel(ctx, sid, res.ShellID, ""); err != nil || !ok {
		t.Fatalf("shell_cancel: %v %v", ok, err)
	}
	waitFor(t, "the stopped row", func() bool { return overviewOf(t, c, sid).Status == "stopped" })
	e := overviewOf(t, c, sid)
	if e.Activity != "stopped" || e.Shell == nil || e.Shell.State != "stopped" {
		t.Fatalf("stopped job: activity %q shell %+v", e.Activity, e.Shell)
	}

	// Archiving a session stops its running job.
	sid2 := newSession(t, c, filepath.Join(d.Dir, "ws"), "admin")
	if res, err := c.SessionShell(ctx, sid2, "sleep 60", client.ShellOptions{Async: true}); err != nil || !res.Async {
		t.Fatalf("async session.shell: %+v %v", res, err)
	}
	waitFor(t, "the second running row", func() bool { return overviewOf(t, c, sid2).Status == "running" })
	if e := overviewOf(t, c, sid2); e.Activity != "" {
		t.Fatalf("a silent job has no activity text, got %q", e.Activity)
	}
	if _, err := c.SessionArchive(ctx, sid2, ""); err != nil {
		t.Fatalf("archive: %v", err)
	}
	waitFor(t, "the archived session's job to stop", func() bool {
		ov, err := c.SessionOverview(ctx, client.OverviewOptions{IncludeArchived: true})
		if err != nil {
			return false
		}
		for _, e := range ov.Sessions {
			if e.SessionID == sid2 {
				return e.Shell != nil && e.Shell.State == "stopped"
			}
		}
		return false
	})
}

// HUB-27: a session marked hub_holder is flagged in the overview, and a
// later metadata update that does not name the mark keeps it.
func TestOverviewHubHolder(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	if overviewOf(t, c, sid).HubHolder {
		t.Fatal("a plain session reads as a hub holder")
	}
	if err := c.Do(ctx, "session.update", map[string]any{"session_id": sid, "metadata": map[string]string{"hub_holder": "1"}}, nil); err != nil {
		t.Fatalf("session.update: %v", err)
	}
	if !overviewOf(t, c, sid).HubHolder {
		t.Fatal("hub_holder is not reported")
	}
	if err := c.Do(ctx, "session.update", map[string]any{"session_id": sid, "metadata": map[string]string{"tag": "x"}}, nil); err != nil {
		t.Fatalf("session.update: %v", err)
	}
	if !overviewOf(t, c, sid).HubHolder {
		t.Fatal("a metadata update dropped hub_holder")
	}
}
