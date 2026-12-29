package hub

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/term"
)

// OWN-129: the view does not list a terminal's session nothing was ever
// typed in (Claude Code 2.1.358, live: `claude` started and left, then
// `claude agents`: no row), but only where nothing is lost by it: a
// session with an attached client, a name the person gave, a draft, a
// message or a command waiting, a child, a background job that waits
// for its first prompt, and every session of a daemon that does not
// mark jobs, keep their rows.
func TestEmptyTerminalSessionsAreNotListed(t *testing.T) {
	t0 := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	base := func(id string) Entry {
		return Entry{SessionID: id, Name: "ws-" + id, Status: StatusIdle, WorkspacePath: "/w/proj", CreatedAt: t0.Add(-time.Minute)}
	}
	with := func(id string, f func(*Entry)) Entry {
		e := base(id)
		f(&e)
		return e
	}
	es := []Entry{
		base("empty"),
		with("attached", func(e *Entry) { e.AttachedClients = 1 }),
		with("named", func(e *Entry) { e.Name, e.NameSource = "my plan", "user" }),
		with("drafted", func(e *Entry) {}),
		with("message", func(e *Entry) { e.QueuedMessages = 1 }),
		with("command", func(e *Entry) { e.PendingCommand = "/compact" }),
		with("parent", func(e *Entry) { e.Children = 1 }),
		with("bgjob", func(e *Entry) { e.BackgroundJob = true }),
		with("prompted", func(e *Entry) { e.TurnID, e.Intent = "t1", "fix the parser" }),
		with("queued", func(e *Entry) { e.QueuedTurns = 1 }),
	}
	listed := func(o Options) map[string]bool {
		h := New(o)
		h.SetOverview(es, "", t0, false)
		out := map[string]bool{}
		for id := range h.entries {
			out[id] = true
		}
		return out
	}
	draft := func(id string) bool { return id == "drafted" }
	got := listed(Options{Intent: true, NameSource: true, BackgroundJobs: true, HasDraft: draft, Root: true, CanSubmit: true})
	if got["empty"] {
		t.Errorf("the empty terminal session is listed")
	}
	for _, id := range []string{"attached", "named", "drafted", "message", "command", "parent", "bgjob", "prompted", "queued"} {
		if !got[id] {
			t.Errorf("%s is not listed", id)
		}
	}
	// The count of the header follows the rows.
	h := New(Options{Intent: true, NameSource: true, BackgroundJobs: true, Root: true})
	h.SetOverview([]Entry{base("empty")}, "", t0, false)
	if out := plain(h.View(env(term.Unicode), 120, 30)); strings.Contains(out, "new session ") || strings.Contains(out, "awaiting input") || !strings.Contains(out, "nothing running") {
		t.Errorf("the empty session shows:\n%s", out)
	}
	// The session the view was opened from stays, empty or not.
	if got := listed(Options{Intent: true, NameSource: true, BackgroundJobs: true, CameFrom: "empty", Moved: true}); !got["empty"] {
		t.Errorf("the view's own session is not listed")
	}
	// A daemon that does not mark jobs, or does not tell whose a name
	// is: everything stays.
	if got := listed(Options{Intent: true, NameSource: true, Root: true}); !got["empty"] {
		t.Errorf("without background_job the empty session left")
	}
	if got := listed(Options{Intent: true, BackgroundJobs: true, Root: true}); !got["empty"] {
		t.Errorf("without name_source a session with a name left")
	}
}
