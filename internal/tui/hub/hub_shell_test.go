package hub

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// shellEntries is a hub with shell jobs in every state (Claude Code
// 2.1.337, captures 337b-cc-03 … 337b-cc-05), a stopped session and a
// finished model session.
func shellEntries() []Entry {
	ago := func(d time.Duration) time.Time { return t0.Add(-d) }
	return []Entry{
		{SessionID: "w1", Name: "! for i in $(seq 1 40); do echo w1 $i; …", Status: StatusRunning, Activity: "w1 14",
			CreatedAt: ago(14 * time.Second), LastActivityAt: ago(time.Second), Shell: &Shell{ShellID: "shl_w1", State: ShellRunning, LastLine: "w1 14"}},
		{SessionID: "sl", Name: "! sleep 300", Status: StatusRunning, CreatedAt: ago(10 * time.Second), LastActivityAt: ago(10 * time.Second),
			Shell: &Shell{ShellID: "shl_sl", State: ShellRunning}},
		{SessionID: "a1", Name: "! echo a1", Status: StatusIdle, Activity: "a1", CreatedAt: ago(time.Minute), LastActivityAt: ago(time.Minute),
			Shell: &Shell{ShellID: "shl_a1", State: ShellDone, LastLine: "a1"}},
		{SessionID: "bad", Name: "! echo bad; exit 3", Status: StatusFailed, Activity: "exit 3 — bad", CreatedAt: ago(50 * time.Second),
			LastActivityAt: ago(49 * time.Second), Shell: &Shell{ShellID: "shl_bad", State: ShellFailed, ExitCode: 3, LastLine: "bad"}},
		{SessionID: "st", Name: "! sleep 500", Status: StatusStopped, Activity: "stopped", CreatedAt: ago(3 * time.Minute),
			LastActivityAt: ago(time.Minute), Shell: &Shell{ShellID: "shl_st", State: ShellStopped}},
		{SessionID: "ms", Name: "refactor", Status: StatusStopped, Activity: "stopped", TurnID: "t1", TurnStatus: "CANCELLED",
			CreatedAt: ago(10 * time.Minute), LastActivityAt: ago(8 * time.Minute)},
		{SessionID: "md", Name: "pong response", Status: StatusIdle, Activity: "pong", TurnID: "t2", TurnStatus: "COMPLETED",
			CreatedAt: ago(20 * time.Minute), LastActivityAt: ago(20*time.Minute - 6*time.Second)},
	}
}

// HUB-25: a running shell job is under Working with its last output line
// (nothing when it printed nothing yet), a finished one under Completed
// with ∙ and Claude Code's text; ages freeze at the end.
func TestHubShellJobRows(t *testing.T) {
	h := New(Options{Workspace: "/w", CanSubmit: true, Motion: anim.MotionFull, Live: true})
	h.SetOverview(shellEntries(), "", t0, false)
	out := plain(h.View(env(term.Unicode), 120, 30))
	if !strings.Contains(out, "2 working · 5 completed") {
		t.Errorf("counts:\n%s", out)
	}
	lines := strings.Split(out, "\n")
	row := func(name string) string {
		for _, l := range lines {
			if strings.Contains(l, name) {
				return l
			}
		}
		t.Fatalf("no row %q:\n%s", name, out)
		return ""
	}
	fields := func(name string) []string { return strings.Fields(strings.TrimPrefix(row(name), "❯")) }
	spin := spinFrames[int(t0.UnixNano()/int64(spinStep))%len(spinFrames)]
	if r := row("! for i in"); !strings.Contains(r, spin+" ! for i in") || !strings.Contains(r, "w1 14") || !strings.HasSuffix(r, "14s") {
		t.Errorf("printing job: %q", r)
	}
	// A job that printed nothing: a steady ✻, no activity text, never
	// "idle" or "working".
	if f := fields("! sleep 300"); f[0] != "✻" || strings.Join(f[1:], " ") != "! sleep 300 10s" {
		t.Errorf("quiet job: %q", row("! sleep 300"))
	}
	for name, want := range map[string]string{
		"! echo a1":          "∙ ! echo a1 a1 0s",
		"! echo bad; exit 3": "∙ ! echo bad; exit 3 exit 3 — bad 1s",
		"! sleep 500":        "∙ ! sleep 500 stopped 2m",
		"refactor":           "∙ refactor stopped 2m",
		"pong response":      "✻ pong response pong 6s",
	} {
		if got := strings.Join(fields(name), " "); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	if w, c := strings.Index(out, "Working"), strings.Index(out, "Completed"); w < 0 || c < w || strings.Index(out, "! sleep 300") > c || strings.Index(out, "! echo a1") < c {
		t.Errorf("groups:\n%s", out)
	}
	if strings.Contains(out, "idle") {
		t.Errorf("a shell job or a stopped session reads idle:\n%s", out)
	}
	if !h.Animating(t0) {
		t.Error("the printing job does not spin")
	}
}

// HUB-25: the spinner of a job row turns for the poll period in which the
// hub saw the job's output change (Claude Code samples a job every 2 s):
// a job that prints in every period never stops, a silent one holds ✻.
func TestHubShellJobSpinsWhileOutputChanges(t *testing.T) {
	h := New(Options{Motion: anim.MotionFull, Live: true})
	job := func(line string, out time.Time) []Entry {
		return []Entry{{SessionID: "j", Name: "! loop", Status: StatusRunning, CreatedAt: t0,
			Shell: &Shell{ShellID: "shl", State: ShellRunning, LastLine: line, StartedAt: t0, OutputAt: out}}}
	}
	spins := func(at time.Time) bool { return spinning(h.Entry("j"), at) }
	// Just started, nothing printed: `starting…` time, the row spins.
	h.SetOverview(job("", time.Time{}), "", t0.Add(500*time.Millisecond), false)
	if !spins(t0.Add(time.Second)) {
		t.Fatal("a job that just started does not spin")
	}
	// Still silent two polls later: steady.
	h.SetOverview(job("", time.Time{}), "", t0.Add(2500*time.Millisecond), false)
	h.SetOverview(job("", time.Time{}), "", t0.Add(4500*time.Millisecond), false)
	if spins(t0.Add(4500 * time.Millisecond)) {
		t.Fatal("a silent job spins")
	}
	// Output seen at a poll: spinning through the whole next period,
	// whatever the age of the line itself.
	at := t0.Add(6500 * time.Millisecond)
	h.SetOverview(job("tick 1", at.Add(-1900*time.Millisecond)), "", at, false)
	for _, d := range []time.Duration{0, time.Second, PollEvery, PollEvery + 500*time.Millisecond} {
		if !spins(at.Add(d)) {
			t.Fatalf("a job whose output changed does not spin %v after the poll", d)
		}
	}
	// The same line at the next polls: the spinner stops.
	h.SetOverview(job("tick 1", at.Add(-1900*time.Millisecond)), "", at.Add(PollEvery), false)
	h.SetOverview(job("tick 1", at.Add(-1900*time.Millisecond)), "", at.Add(2*PollEvery), false)
	if spins(at.Add(2 * PollEvery)) {
		t.Fatal("a job that stopped printing still spins")
	}
	// A hub opened onto a job that has been silent for long: steady.
	g := New(Options{Motion: anim.MotionFull})
	g.SetOverview(job("old line", t0.Add(-time.Hour)), "", t0.Add(time.Minute), false)
	if spinning(g.Entry("j"), t0.Add(time.Minute)) {
		t.Fatal("a long-silent job spins when first seen")
	}
}

// HUB-25: Ctrl+X on a running shell job stops the job (not a turn), and
// arms the row like any working row.
func TestHubStopShellJob(t *testing.T) {
	h := New(Options{Workspace: "/w", CanSubmit: true, CanApprove: true, Motion: anim.MotionFull})
	h.SetOverview(shellEntries(), "", t0, false)
	e := env(term.Unicode)
	h.sel = "sl"
	m, ok := find[StopIntent](kx(h, e, "ctrl+x"))
	if !ok || m.SessionID != "sl" || m.ShellID != "shl_sl" || m.TurnID != "" {
		t.Fatalf("ctrl+x on a running job: %#v %v", m, ok)
	}
	h.Stopped("sl", t0)
	if out := plain(h.View(e, 120, 30)); !strings.Contains(out, "stopped · ctrl+x again to remove") {
		t.Errorf("no armed stopped row:\n%s", out)
	}
	if d, ok := find[DeleteIntent](kx(h, e, "ctrl+x")); !ok || d.SessionID != "sl" {
		t.Fatalf("second ctrl+x: %#v", d)
	}
	// A finished job has nothing to stop: the first press only arms.
	h.sel = "a1"
	if _, ok := find[StopIntent](kx(h, e, "ctrl+x")); ok {
		t.Fatal("ctrl+x on a finished job sent a stop")
	}
}

// HUB-26: a stopped session reads `stopped`, dim, also from a daemon that
// reports it idle with a cancelled turn and no activity text.
func TestHubStoppedSessionActivity(t *testing.T) {
	old := Entry{SessionID: "x", Name: "old daemon", Status: StatusIdle, TurnID: "t", TurnStatus: "CANCELLED"}
	if got := activityText(&old, groupOf(&old)); got != "stopped" {
		t.Errorf("older daemon: %q", got)
	}
	cur := Entry{SessionID: "y", Name: "new daemon", Status: StatusStopped, Activity: "stopped", TurnID: "t"}
	if got, g := activityText(&cur, groupOf(&cur)), groupOf(&cur); got != "stopped" || g != GroupIdle {
		t.Errorf("status stopped: %q in %v", got, g)
	}
	done := Entry{SessionID: "z", Status: StatusIdle, TurnID: "t", TurnStatus: "COMPLETED"}
	if got := activityText(&done, groupOf(&done)); got != "idle" {
		t.Errorf("a completed session without a result: %q", got)
	}
	h := New(Options{Motion: anim.MotionFull})
	h.SetOverview([]Entry{old, cur, done}, "", t0, false)
	h.filter = "state:stopped"
	if rows := h.listRows(); len(rows) != 3 { // the header and the two stopped rows
		t.Errorf("state:stopped lists %d rows", len(rows))
	}
}

// HUB-27: the session that only holds a root hub is never listed: a fresh
// `sxh agents` starts on the empty state (`nothing running`), as Claude
// Code's agents view has no session of its own. The daemon flags holders
// (hub_holder); the hub also hides its own on a daemon that does not.
func TestHubHolderNotListed(t *testing.T) {
	h := New(Options{Workspace: "/w", Root: true, Attached: "hold", Holder: "hold", CanSubmit: true, Motion: anim.MotionFull})
	h.SetOverview([]Entry{
		{SessionID: "hold", Name: "ws-1207-0612", Status: StatusIdle},                   // this hub's holder, unflagged
		{SessionID: "other", Name: "ws-1207-0610", Status: StatusIdle, HubHolder: true}, // another hub's holder
	}, "", t0, false)
	out := plain(h.View(env(term.Unicode), 120, 30))
	if !strings.Contains(out, "nothing running") || strings.Contains(out, "ws-1207") {
		t.Fatalf("a fresh root hub is not empty:\n%s", out)
	}
	if a, w, c := h.Counts(); a+w+c != 0 {
		t.Fatalf("counts %d %d %d", a, w, c)
	}
	// A dispatched job is listed and removable (no row is "attached").
	h.SetOverview([]Entry{
		{SessionID: "hold", Name: "ws-1207-0612", Status: StatusIdle, HubHolder: true},
		{SessionID: "j", Name: "! echo a1", Status: StatusIdle, Activity: "a1", Shell: &Shell{State: ShellDone}},
	}, "", t0, false)
	out = plain(h.View(env(term.Unicode), 120, 30))
	if !strings.Contains(out, "1 completed") || !strings.Contains(out, "ctrl+x to remove") {
		t.Fatalf("the job row:\n%s", out)
	}
	// The session list fallback (no session.overview) hides holders too.
	list := FromSessions([]state.SessionInfo{
		{ID: "hold", Name: "ws", Metadata: map[string]string{MetaHubHolder: "1"}},
		{ID: "real", Name: "real"},
	}, nil)
	if len(list) != 1 || list[0].SessionID != "real" {
		t.Fatalf("FromSessions kept a holder: %+v", list)
	}
}
