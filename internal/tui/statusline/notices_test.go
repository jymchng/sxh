package statusline

import (
	"testing"
	"time"
)

var n0 = time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

func text(q *Notices, at time.Time) string {
	n, _ := q.At(at)
	return n.Text
}

// A notice leaves after Claude Code's 8 s default, or its own timeout.
func TestNoticeExpires(t *testing.T) {
	var q Notices
	q.Add(Notice{Key: "a", Text: "cannot archive the session you are attached to"}, n0)
	if got := text(&q, n0.Add(7999*time.Millisecond)); got == "" {
		t.Fatal("gone before 8 s")
	}
	if d := q.Deadline(n0); !d.Equal(n0.Add(DefaultNoticeTimeout)) {
		t.Fatalf("deadline %v", d)
	}
	if got := text(&q, n0.Add(8*time.Second)); got != "" {
		t.Fatalf("still shown after 8 s: %q", got)
	}
	q.Add(Notice{Key: "b", Text: "b", Timeout: 2 * time.Second}, n0)
	if text(&q, n0.Add(time.Second)) != "b" || text(&q, n0.Add(2*time.Second)) != "" {
		t.Fatal("own timeout not kept")
	}
	if !q.Deadline(n0.Add(3 * time.Second)).IsZero() {
		t.Fatal("a deadline with nothing shown")
	}
}

// Notices that wait their turn show one after another, each for its
// whole time, starting when the previous one ended.
func TestNoticeQueue(t *testing.T) {
	var q Notices
	q.Add(Notice{Key: "a", Text: "a", Priority: NoticeMedium}, n0)
	q.Add(Notice{Key: "b", Text: "b", Priority: NoticeMedium}, n0.Add(time.Second))
	q.Add(Notice{Key: "c", Text: "c", Priority: NoticeHigh}, n0.Add(2*time.Second))
	for _, c := range []struct {
		at   time.Duration
		want string
	}{{0, "a"}, {7 * time.Second, "a"}, {8 * time.Second, "c"}, {15 * time.Second, "c"}, {16 * time.Second, "b"}, {24 * time.Second, ""}} {
		if got := text(&q, n0.Add(c.at)); got != c.want {
			t.Fatalf("at %v: %q, want %q", c.at, got, c.want)
		}
	}
	// At is pure; Advance moves the queue the same way.
	q.Advance(n0.Add(17 * time.Second))
	if n, _ := q.Current(); n.Text != "b" || q.Len() != 1 {
		t.Fatalf("after Advance: %q (%d)", n.Text, q.Len())
	}
}

// An immediate notice replaces the one on screen; a replaced notice that
// was not immediate waits again, an immediate one is dropped.
func TestNoticeImmediatePreempts(t *testing.T) {
	var q Notices
	q.Add(Notice{Key: "r", Text: "renamed", Priority: NoticeHigh}, n0)
	q.Add(Notice{Key: "k", Text: "grouped by state"}, n0.Add(time.Second))
	if got := text(&q, n0.Add(time.Second)); got != "grouped by state" {
		t.Fatalf("immediate did not preempt: %q", got)
	}
	if got := text(&q, n0.Add(9*time.Second)); got != "renamed" {
		t.Fatalf("the preempted notice was lost: %q", got)
	}
	q.Add(Notice{Key: "k1", Text: "one"}, n0.Add(10*time.Second))
	q.Add(Notice{Key: "k2", Text: "two"}, n0.Add(11*time.Second))
	if got := text(&q, n0.Add(11*time.Second)); got != "two" {
		t.Fatalf("got %q", got)
	}
	if got := text(&q, n0.Add(19*time.Second)); got != "renamed" {
		t.Fatalf("an immediate notice came back or renamed was lost: %q", got)
	}
}

// A notice with the key of a shown or queued one is dropped, unless it
// folds into it (the shown one restarts its time).
func TestNoticeKeyFold(t *testing.T) {
	var q Notices
	q.Add(Notice{Key: "x", Text: "first", Priority: NoticeHigh}, n0)
	q.Add(Notice{Key: "x", Text: "dup", Priority: NoticeHigh}, n0.Add(time.Second))
	if got := text(&q, n0.Add(time.Second)); got != "first" || q.Len() != 1 {
		t.Fatalf("duplicate key kept: %q (%d)", got, q.Len())
	}
	count := func(old, n Notice) Notice { n.Text = old.Text + "+"; return n }
	q.Add(Notice{Key: "x", Text: "x", Priority: NoticeHigh, Fold: count}, n0.Add(5*time.Second))
	if got := text(&q, n0.Add(12*time.Second)); got != "first+" {
		t.Fatalf("fold into the shown notice: %q", got)
	}
	if got := text(&q, n0.Add(13*time.Second)); got != "" {
		t.Fatalf("fold did not restart from the fold: %q", got)
	}
	q.Add(Notice{Key: "y", Text: "on screen", Priority: NoticeHigh}, n0.Add(20*time.Second))
	q.Add(Notice{Key: "z", Text: "a", Priority: NoticeHigh, Fold: count}, n0.Add(20*time.Second))
	q.Add(Notice{Key: "z", Text: "b", Priority: NoticeHigh, Fold: count}, n0.Add(21*time.Second))
	if q.Len() != 2 {
		t.Fatalf("queued fold added a notice: %d", q.Len())
	}
	if got := text(&q, n0.Add(28*time.Second)); got != "a+" {
		t.Fatalf("fold into the queued notice: %q", got)
	}
}

// Invalidates drops listed keys; Remove and KeyPressed retire notices;
// a long notice gives way to a short one and comes back.
func TestNoticeInvalidatesRemoveKeysLong(t *testing.T) {
	var q Notices
	q.Add(Notice{Key: "progress", Text: "renaming…", Priority: NoticeMedium, Timeout: time.Hour}, n0)
	q.Add(Notice{Key: "short", Text: "grouped", Priority: NoticeHigh}, n0.Add(time.Second))
	if got := text(&q, n0.Add(time.Second)); got != "grouped" {
		t.Fatalf("long notice kept the screen: %q", got)
	}
	if got := text(&q, n0.Add(10*time.Second)); got != "renaming…" {
		t.Fatalf("long notice did not come back: %q", got)
	}
	q.Add(Notice{Key: "renamed", Text: "renamed", Priority: NoticeHigh, Invalidates: []string{"progress"}}, n0.Add(10*time.Second))
	if got := text(&q, n0.Add(10*time.Second)); got != "renamed" || q.Len() != 1 {
		t.Fatalf("invalidated progress: %q (%d)", got, q.Len())
	}
	q.Remove("renamed", n0.Add(11*time.Second))
	if q.Len() != 0 {
		t.Fatal("Remove kept it")
	}
	q.Add(Notice{Key: "k", Text: "until a key", Timeout: -1}, n0)
	if got := text(&q, n0.Add(time.Hour)); got != "until a key" || !q.Deadline(n0).IsZero() {
		t.Fatalf("key notice: %q", got)
	}
	q.KeyPressed(n0.Add(time.Hour))
	if q.Len() != 0 {
		t.Fatal("KeyPressed kept it")
	}
	q.Add(Notice{Key: "pin", Text: "pinned", Pinned: true}, n0)
	q.Add(Notice{Key: "p", Text: "over the pin"}, n0)
	if text(&q, n0) != "over the pin" || text(&q, n0.Add(9*time.Second)) != "pinned" {
		t.Fatal("pinned notice")
	}
	q.Filter(func(Notice) bool { return false }, n0)
	q.Remove("pin", n0)
	if _, ok := q.At(n0); ok {
		t.Fatal("Filter/Remove kept notices")
	}
}
