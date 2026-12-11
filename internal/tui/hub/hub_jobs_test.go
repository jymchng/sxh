package hub

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Claude Code 2.1.337 parity of the agents hub (docs/cc-parity/
// agents-hub-parity.md §10): row labels, the retype animation, the
// output view of a shell job, replies to a job, the session the hub came
// from, `starting…`, retiring and `Too short`.

func rowOf(t *testing.T, out, text string) string {
	t.Helper()
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, text) {
			return l
		}
	}
	t.Fatalf("no row %q:\n%s", text, out)
	return ""
}

// HUB-29: Claude Code's label of a row without a real name is the first
// three words of its prompt or command and `…`, at most 25 columns.
func TestIntentLabel(t *testing.T) {
	for in, want := range map[string]string{
		"":                                "",
		"ls":                              "ls",
		"sleep 300":                       "sleep 300",
		"echo a b":                        "echo a b",
		"reply with the single word":      "reply with the…",
		"  for   i in 1 2 3; do x; done":  "for i in…",
		"echo fresh; sleep 4; echo done2": "echo fresh; sleep…",
		"supercalifragilisticexpialidocious-and-more words x": "supercalifragilisticexpi…",
	} {
		if got := intentLabel(in); got != want {
			t.Errorf("intentLabel(%q) = %q, want %q", in, got, want)
		}
		if w := term.Width(intentLabel(in)); w > labelMax {
			t.Errorf("intentLabel(%q) is %d columns wide", in, w)
		}
	}
}

// HUB-29: on a daemon that reports the intent a row reads its real name
// (the user's or a generated one), else the intent label; the name given
// at creation is a placeholder. An older daemon keeps the session title.
func TestHubRowLabels(t *testing.T) {
	es := []Entry{
		{SessionID: "auto", Name: "pong response", NameSource: "auto", Intent: "reply with the single word pong", Status: StatusIdle, TurnID: "t1", Activity: "pong", CreatedAt: t0.Add(-time.Minute), LastActivityAt: t0.Add(-50 * time.Second)},
		{SessionID: "user", Name: "my name", NameSource: "user", Intent: "do a lot of things", Status: StatusIdle, TurnID: "t2", CreatedAt: t0.Add(-time.Minute)},
		{SessionID: "plain", Name: "ws-1207-1040", Intent: "fix the flaky parser test", Status: StatusRunning, TurnID: "t3", Activity: "fix the flaky parser test", CreatedAt: t0.Add(-time.Minute)},
		{SessionID: "job", Name: "! for i in 1 2 3; do echo $i; done", Intent: "for i in 1 2 3; do echo $i; done", ShellJob: true, Status: StatusIdle, Activity: "3",
			Shell: &Shell{ShellID: "s1", State: ShellDone, LastLine: "3", StartedAt: t0.Add(-time.Minute)}, CreatedAt: t0.Add(-time.Minute)},
		{SessionID: "other", Name: "ws-1207-0900", Status: StatusIdle, WorkspacePath: "/w/proj", CreatedAt: t0.Add(-time.Minute)},
	}
	h := New(Options{Intent: true, Terminal: true, NameSource: true, CanSubmit: true, Root: true})
	h.SetOverview(es, "", t0, false)
	out := plain(h.View(env(term.Unicode), 120, 30))
	for _, want := range []string{"✻ pong response ", "my name ", "fix the flaky… ", "∙ for i in… ", "✻ new session "} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q:\n%s", want, out)
		}
	}
	for _, not := range []string{"ws-1207", "! for i"} {
		if strings.Contains(out, not) {
			t.Errorf("placeholder name %q shows:\n%s", not, out)
		}
	}
	// The running model session reads its prompt until it does something.
	if r := rowOf(t, out, "fix the flaky…"); !strings.Contains(r, "fix the flaky parser test") {
		t.Errorf("working row: %q", r)
	}
	// A session that never got a prompt is under Needs input.
	if r := rowOf(t, out, "new session"); !strings.Contains(r, "send a prompt to start") {
		t.Errorf("never prompted: %q", r)
	}
	if strings.Index(out, "Needs input") > strings.Index(out, "new session") || !strings.Contains(out, "1 awaiting input") {
		t.Errorf("the never prompted session is not under Needs input:\n%s", out)
	}
	// Ctrl+R starts from a real name only, generated ones included.
	if h.renamePrefill(h.Entry("auto")) != "pong response" || h.renamePrefill(h.Entry("plain")) != "" {
		t.Errorf("rename prefill: %q %q", h.renamePrefill(h.Entry("auto")), h.renamePrefill(h.Entry("plain")))
	}

	old := New(Options{CanSubmit: true, Root: true})
	old.SetOverview(es, "", t0, false)
	// (the input's placeholder reads "describe a task for a new session")
	out = strings.ReplaceAll(plain(old.View(env(term.Unicode), 120, 30)), "for a new session", "")
	if !strings.Contains(out, "ws-1207-1040") || strings.Contains(out, "new session") || strings.Contains(out, "Needs input\n") && strings.Contains(out, "send a prompt") {
		t.Errorf("an older daemon's rows changed:\n%s", out)
	}
}

// HUB-31: the first real name of a row is typed over the label it had,
// one character per step, 360 ms in all (at least 16 ms a step); a
// reduced-motion terminal shows it at once.
func TestHubRetypeAnimation(t *testing.T) {
	if n, step := retypeStep("reply with the…", "pong response"); n != 15 || step != 24*time.Millisecond {
		t.Fatalf("step: %d x %s", n, step)
	}
	if n, step := retypeStep(strings.Repeat("x", 40), "y"); n != 40 || step != 16*time.Millisecond {
		t.Fatalf("long label step: %d x %s", n, step)
	}
	for n, want := range map[int]string{0: "reply with the…", 1: "peply with the…", 4: "pongy with the…", 13: "pong responsee…", 14: "pong response…", 15: "pong response", 99: "pong response"} {
		if got, _ := retypeFrame("reply with the…", "pong response", n); got != want {
			t.Errorf("frame %d: %q, want %q", n, got, want)
		}
	}
	// A shorter old label: the new one grows past it.
	if got, _ := retypeFrame("ls", "list files", 5); got != "list " {
		t.Errorf("growing frame: %q", got)
	}

	e := Entry{SessionID: "s", Name: "ws-1", Intent: "reply with the single word pong", Status: StatusIdle, TurnID: "t", Activity: "pong", CreatedAt: t0.Add(-time.Minute)}
	wide := Entry{SessionID: "w", Name: "a row with a long name", NameSource: "user", Intent: "x y z", Status: StatusIdle, TurnID: "t", CreatedAt: t0.Add(-time.Hour)}
	h := New(Options{Intent: true, Motion: anim.MotionFull, Root: true})
	h.SetOverview([]Entry{e, wide}, "", t0, false)
	if !h.NextFrame(t0).IsZero() {
		t.Fatalf("a quiet list asks for frames")
	}
	e.Name, e.NameSource = "pong response", "auto"
	h.SetOverview([]Entry{e, wide}, "", t0, false)
	ev := env(term.Unicode)
	at := func(d time.Duration) string {
		ev.Now = t0.Add(d)
		return rowOf(t, plain(h.View(ev, 100, 24)), "pong")
	}
	if r := at(0); !strings.Contains(r, "peply with the…") {
		t.Errorf("first frame: %q", r)
	}
	if nf := h.NextFrame(t0); nf.IsZero() || nf.Sub(t0) > 24*time.Millisecond {
		t.Errorf("next frame %s", nf.Sub(t0))
	}
	if r := at(100 * time.Millisecond); !strings.Contains(r, "pong  with the…") {
		t.Errorf("frame at 100 ms: %q", r)
	}
	if r := at(400 * time.Millisecond); !strings.Contains(r, "✻ pong response ") {
		t.Errorf("after the animation: %q", r)
	}
	if !h.NextFrame(t0.Add(400 * time.Millisecond)).IsZero() {
		t.Errorf("frames go on after the animation")
	}
	// A row alone: the name column holds the old label's tail while the
	// animation runs (no cut inside a character), then fits the name.
	a := New(Options{Intent: true, Motion: anim.MotionFull, Root: true})
	solo := Entry{SessionID: "s", Name: "ws-1", Intent: "reply with the single word pong", Status: StatusIdle, TurnID: "t", Activity: "pong", CreatedAt: t0.Add(-time.Minute)}
	a.SetOverview([]Entry{solo}, "", t0, false)
	solo.Name, solo.NameSource = "pong response", "auto"
	a.SetOverview([]Entry{solo}, "", t0, false)
	for _, c := range []struct {
		d    time.Duration
		want string
	}{{0, "✻ peply with the…  pong"}, {200 * time.Millisecond, "✻ pong resph the…  pong"},
		{330 * time.Millisecond, "✻ pong response…  pong"}, {400 * time.Millisecond, "✻ pong response  pong"}} {
		d, want := c.d, c.want
		ev.Now = t0.Add(d)
		lines := a.View(ev, 100, 24)
		for _, l := range lines {
			if !utf8.ValidString(l) {
				t.Errorf("at %s a row is cut inside a character: %q", d, l)
			}
		}
		if r := rowOf(t, plain(lines), "pong"); !strings.Contains(r, want) {
			t.Errorf("alone at %s: %q, want %q", d, r, want)
		}
	}
	// A later rename is shown at once.
	e.Name, e.NameSource = "renamed", "user"
	h.SetOverview([]Entry{e, wide}, "", t0.Add(time.Second), false)
	if r := at(time.Second); !strings.Contains(r, "✻ renamed ") {
		t.Errorf("rename animated: %q", r)
	}

	// Reduced motion: no animation.
	q := New(Options{Intent: true, Motion: anim.MotionReduced, Root: true})
	e2 := Entry{SessionID: "s", Name: "ws-1", Intent: "reply with pong now", Status: StatusIdle, TurnID: "t", CreatedAt: t0.Add(-time.Minute)}
	q.SetOverview([]Entry{e2}, "", t0, false)
	e2.Name, e2.NameSource = "pong response", "auto"
	q.SetOverview([]Entry{e2}, "", t0, false)
	if out := plain(q.View(env(term.Unicode), 100, 24)); !strings.Contains(out, "pong response") || !q.NextFrame(t0).IsZero() {
		t.Errorf("reduced motion animates:\n%s", out)
	}
}

// HUB-32: a shell job reads `starting…` and spins until its first output
// sample (2 s after it started), then its last line or nothing.
func TestHubJobStartingUntilFirstSample(t *testing.T) {
	job := func(started time.Duration, line string) []Entry {
		return []Entry{{SessionID: "j", Name: "! sleep 9", Intent: "sleep 9", ShellJob: true, Status: StatusRunning, Activity: line,
			CreatedAt: t0.Add(-started), LastActivityAt: t0.Add(-started),
			Shell: &Shell{ShellID: "s", State: ShellRunning, LastLine: line, StartedAt: t0.Add(-started)}}}
	}
	h := New(Options{Intent: true, Terminal: true, Motion: anim.MotionFull, Root: true})
	h.SetOverview(job(500*time.Millisecond, "first line"), "", t0, false)
	if r := rowOf(t, plain(h.View(env(term.Unicode), 100, 24)), "sleep 9"); !strings.Contains(r, "starting…") || strings.Contains(r, "first line") {
		t.Errorf("a job half a second old: %q", r)
	}
	if !spinning(h.Entry("j"), t0) {
		t.Errorf("a starting job does not spin")
	}
	if nf := h.NextFrame(t0); nf.IsZero() {
		t.Errorf("no frame while starting")
	}
	h.SetOverview(job(3*time.Second, "first line"), "", t0, false)
	if r := rowOf(t, plain(h.View(env(term.Unicode), 100, 24)), "sleep 9"); strings.Contains(r, "starting…") || !strings.Contains(r, "first line") {
		t.Errorf("a job 3 s old: %q", r)
	}
	h = New(Options{Intent: true, Terminal: true, Motion: anim.MotionFull, Root: true})
	h.SetOverview(job(time.Minute, ""), "", t0, false)
	if r := rowOf(t, plain(h.View(env(term.Unicode), 100, 24)), "sleep 9"); strings.Contains(r, "starting…") || !strings.Contains(r, "✻ sleep 9") {
		t.Errorf("a silent job: %q", r)
	}
}

// HUB-32: a finished session's ✻ becomes ∙ four hours after its last
// activity (Claude Code 2.1.341 retires the idle worker; one hour
// before); never for the pinned
// row, an attached one or this client's own.
func TestHubFinishedSessionRetires(t *testing.T) {
	done := func(id string, ago time.Duration) Entry {
		return Entry{SessionID: id, Name: id + " title", NameSource: "auto", Intent: "x y z", Status: StatusIdle, TurnID: "t", TurnStatus: "COMPLETED",
			Activity: "done", CreatedAt: t0.Add(-ago - time.Minute), LastActivityAt: t0.Add(-ago)}
	}
	watched := done("watched", 5*time.Hour)
	watched.AttachedClients = 1
	h := New(Options{Intent: true, Root: true, Attached: "mine"})
	h.SetOverview([]Entry{done("fresh", 239*time.Minute), done("old", 241*time.Minute), watched, done("mine", 6*time.Hour)}, "", t0, false)
	out := plain(h.View(env(term.Unicode), 100, 24))
	for text, glyph := range map[string]string{"fresh title": "✻", "old title": "∙", "watched title": "✻", "mine title": "✻"} {
		if r := rowOf(t, out, text); !strings.Contains(r, glyph+" "+text) {
			t.Errorf("%s: %q", text, r)
		}
	}
}

// HUB-32: Claude Code's `Too short. Describe the task` for a task under
// four characters; the notice stands in the footer's row.
func TestHubTooShort(t *testing.T) {
	e := env(term.Unicode)
	h := New(Options{CanSubmit: true, CanShell: true, Intent: true, Root: true})
	h.SetOverview(nil, "", t0, false)
	typeIn(h, e, "abc")
	if m := key(h, e, "enter"); m != nil {
		t.Fatalf("a 3 character task was dispatched: %#v", m)
	}
	lines := strings.Split(plain(h.View(e, 100, 24)), "\n")
	if last := lines[len(lines)-1]; last != "  Too short. Describe the task" {
		t.Errorf("last row %q", last)
	}
	if h.Input() != "abc" {
		t.Errorf("input %q", h.Input())
	}
	typeIn(h, e, "d")
	if lines := strings.Split(plain(h.View(e, 100, 24)), "\n"); !strings.Contains(lines[len(lines)-1], "enter to create") {
		t.Errorf("typing does not bring the footer back: %q", lines[len(lines)-1])
	}
	if m, ok := key(h, e, "enter").(DispatchIntent); !ok || m.Text != "abcd" {
		t.Errorf("a 4 character task: %#v", m)
	}
	// A shell job may be shorter.
	typeIn(h, e, "!ls")
	if m, ok := key(h, e, "enter").(DispatchIntent); !ok || !m.Shell || m.Text != "ls" {
		t.Errorf("!ls: %#v", m)
	}
}

// HUB-33: the session the hub was opened from reads `current session`
// under Needs input until its first prompt, with Claude Code's notice;
// leaving sxh from there ends it.
func TestHubCurrentSession(t *testing.T) {
	e := env(term.Unicode)
	mine := Entry{SessionID: "me", Name: "ws-1207-1040", Status: StatusIdle, WorkspacePath: "/home/dev/proj", AttachedClients: 1, CreatedAt: t0.Add(-9 * time.Second)}
	other := Entry{SessionID: "o", Name: "x", NameSource: "user", Intent: "a b c", Status: StatusIdle, TurnID: "t", Activity: "done", CreatedAt: t0.Add(-time.Hour), LastActivityAt: t0.Add(-time.Hour)}
	h := New(Options{Intent: true, CanSubmit: true, CameFrom: "me", Moved: true})
	h.SetOverview([]Entry{mine, other}, "", t0, false)
	out := plain(h.View(e, 120, 30))
	if !strings.Contains(out, "\n  Your session moved to the background · enter to open · esc to return · ctrl+c twice to exit and end it\n") {
		t.Errorf("notice:\n%s", out)
	}
	// Selected, it reads its directory; `enter to return`.
	if r := rowOf(t, out, "current session"); !strings.HasPrefix(r, "❯ ✻ current session") || !strings.Contains(r, "  proj ") {
		t.Errorf("selected row: %q", r)
	}
	if !strings.Contains(out, "1 awaiting input · 1 completed") || !strings.Contains(out, "\n  enter to return · space to reply") {
		t.Errorf("counts or footer:\n%s", out)
	}
	key(h, e, "down")
	key(h, e, "down")
	if r := rowOf(t, plain(h.View(e, 120, 30)), "current session"); !strings.Contains(r, "send a prompt to start") {
		t.Errorf("unselected row: %q", r)
	}
	// The name is bold, in the default colour when not selected.
	if r := rowOf(t, strings.Join(h.View(e, 120, 30), "\n"), "current session"); !strings.Contains(r, "\x1b[1mcurrent session") {
		t.Errorf("not bold: %q", r)
	}
	// Ctrl+C twice: quit and end the session.
	h.Interrupt(e)
	_, cmd := h.Interrupt(e)
	if cmd == nil {
		t.Fatalf("second Ctrl+C does nothing")
	}
	if m, ok := cmd().(LeaveIntent); !ok || !m.Quit || m.End != "me" {
		t.Errorf("leave: %#v", cmd())
	}

	// Narrow: the notice wraps at words.
	out = plain(h.View(e, 60, 24))
	if !strings.Contains(out, "\n  Your session moved to the background · enter to open ·\n  esc to return · ctrl+c twice to exit and end it\n") {
		t.Errorf("wrapped notice:\n%s", out)
	}

	// Working or idle after a turn (Needs input, Claude Code 2.1.341
	// live): it keeps running; stopped or failed (Completed): nothing
	// more; another client is attached to a fresh one: it is not ended.
	for _, c := range []struct {
		e    Entry
		tail string
		end  string
	}{
		{Entry{SessionID: "me", Name: "n", Intent: "do it now please", Status: StatusRunning, TurnID: "t", AttachedClients: 1, CreatedAt: t0}, "ctrl+c twice to exit and keep it running\n", ""},
		{Entry{SessionID: "me", Name: "n", Intent: "do it now please", Status: StatusIdle, TurnID: "t", TurnStatus: "COMPLETED", AttachedClients: 1, CreatedAt: t0}, "ctrl+c twice to exit and keep it running\n", ""},
		{Entry{SessionID: "me", Name: "n", Intent: "do it now please", Status: StatusInterrupted, TurnID: "t", TurnStatus: "INTERRUPTED", AttachedClients: 1, CreatedAt: t0}, "ctrl+c twice to exit\n", ""},
		{Entry{SessionID: "me", Name: "n", Intent: "do it now please", Status: StatusFailed, TurnID: "t", TurnStatus: "FAILED", AttachedClients: 1, CreatedAt: t0}, "ctrl+c twice to exit\n", ""},
		{Entry{SessionID: "me", Name: "n", Status: StatusIdle, AttachedClients: 2, CreatedAt: t0}, "ctrl+c twice to exit\n", ""},
	} {
		h := New(Options{Intent: true, CanSubmit: true, CameFrom: "me", Moved: true})
		h.SetOverview([]Entry{c.e}, "", t0, false)
		if out := plain(h.View(e, 120, 30)); !strings.Contains(out, c.tail) {
			t.Errorf("notice lacks %q:\n%s", c.tail, out)
		}
		if got := h.endOnExit(); got != c.end {
			t.Errorf("endOnExit %q, want %q", got, c.end)
		}
	}

	// A hub reached from a session this client opened through a hub, a
	// root hub and an older daemon show no notice and end nothing.
	for _, o := range []Options{
		{Intent: true, CameFrom: "me"},
		{Intent: true, Attached: "me", Root: true, Moved: true},
	} {
		h := New(o)
		h.SetOverview([]Entry{mine}, "", t0, false)
		if out := plain(h.View(e, 120, 30)); strings.Contains(out, "moved to the background") || h.endOnExit() != "" {
			t.Errorf("%+v: notice or end:\n%s", o, out)
		}
	}
	// Seen from another hub it is `new session`.
	r := New(Options{Intent: true, Root: true})
	r.SetOverview([]Entry{mine}, "", t0, false)
	if row := rowOf(t, plain(r.View(e, 120, 30)), "new session"); !strings.Contains(row, "send a prompt to start") {
		t.Errorf("from another hub: %q", row)
	}
}

func jobEntry(id, cmd, state, line string) Entry {
	e := Entry{SessionID: id, Name: "! " + cmd, Intent: cmd, ShellJob: true, Status: StatusIdle, Activity: line,
		CreatedAt: t0.Add(-time.Minute), LastActivityAt: t0.Add(-30 * time.Second),
		Shell: &Shell{ShellID: "shl_" + id, State: state, LastLine: line, StartedAt: t0.Add(-time.Minute)}}
	switch state {
	case ShellRunning:
		e.Status = StatusRunning
	case ShellStopped:
		e.Status, e.Activity = StatusStopped, "stopped"
	case ShellFailed:
		e.Status = StatusFailed
	}
	return e
}

func jobHub() *Hub {
	h := New(Options{Intent: true, Terminal: true, CanSubmit: true, CanShell: true, Root: true})
	h.SetOverview([]Entry{
		jobEntry("run", "read x; echo got $x", ShellRunning, ""),
		jobEntry("done", "echo a1", ShellDone, "a1"),
		jobEntry("stop", "sleep 500", ShellStopped, ""),
		{SessionID: "model", Name: "m", NameSource: "user", Intent: "a b c", Status: StatusIdle, TurnID: "t", Activity: "ok", CreatedAt: t0.Add(-time.Hour)},
	}, "", t0, false)
	return h
}

func selectRow(t *testing.T, h *Hub, e dialogs.Env, id string) {
	t.Helper()
	for _, k := range []string{"up", "down"} {
		for i := 0; i < 12 && h.Selected() != id; i++ {
			key(h, e, k)
		}
	}
	if h.Selected() != id {
		t.Fatalf("cannot select %s", id)
	}
}

// HUB-30: Enter on a shell job opens its output: the job's terminal on
// the whole screen, every key goes to the job, Ctrl+Z returns to the
// list with the job marked as the one the user came from.
func TestHubJobOutputView(t *testing.T) {
	e := env(term.Unicode)
	h := jobHub()
	selectRow(t, h, e, "run")
	if m, ok := key(h, e, "enter").(OpenJobIntent); !ok || m.SessionID != "run" || m.ShellID != "shl_run" {
		t.Fatalf("enter on a job: %#v", m)
	}
	selectRow(t, h, e, "model")
	if _, ok := key(h, e, "enter").(AttachIntent); !ok {
		t.Fatalf("enter on a model session does not attach")
	}
	// An older daemon: the job's session is attached to.
	old := New(Options{CanSubmit: true, Root: true})
	old.SetOverview([]Entry{jobEntry("run", "sleep 9", ShellRunning, "")}, "", t0, false)
	if _, ok := key(old, e, "enter").(AttachIntent); !ok {
		t.Fatalf("an older daemon's job row does not attach")
	}

	h.OpenOutput("run", "shl_run", []byte("tick 1\r\ntick 2\r\n"), ShellRunning, t0)
	if sid, shell, open := h.Output(); !open || sid != "run" || shell != "shl_run" || !h.OutputRunning() {
		t.Fatalf("output: %s %s %v", sid, shell, open)
	}
	lines := h.View(e, 60, 10)
	if out := plain(append([]string{}, lines...)); len(lines) != 10 || !strings.HasPrefix(out, "tick 1\ntick 2\n") || strings.Contains(out, "Working") {
		t.Fatalf("view (%d rows):\n%s", len(lines), out)
	}
	h.OutputData("run", "shl_run", []byte("\x1b[31mred\x1b[0m line\r\n"), false, ShellRunning, t0)
	if out := plain(h.View(e, 60, 10)); !strings.Contains(out, "tick 2\nred line\n") {
		t.Fatalf("appended output:\n%s", out)
	}
	// Output of another job or after a restart of the ring.
	h.OutputData("done", "shl_done", []byte("nope\r\n"), false, ShellRunning, t0)
	if strings.Contains(plain(h.View(e, 60, 10)), "nope") {
		t.Fatalf("another job's output shows")
	}
	h.OutputData("run", "shl_run", []byte("later\r\n"), true, ShellRunning, t0)
	if out := plain(h.View(e, 60, 10)); !strings.HasPrefix(out, "later\n") {
		t.Fatalf("restarted output:\n%s", out)
	}

	// Keys are the job's input, as a terminal sends them.
	raw := func(msg tea.KeyPressMsg) tea.Msg {
		handled, cmd := h.RawKey(e, msg)
		if !handled {
			t.Fatalf("the view left %q to the hub", msg.Keystroke())
		}
		if cmd == nil {
			return nil
		}
		return cmd()
	}
	for k, want := range map[string]string{"a": "a", "enter": "\r", "ctrl+c": "\x03", "ctrl+d": "\x04", "esc": "\x1b", "up": "\x1b[A", "space": " ", "?": "?", "ctrl+x": "\x18"} {
		m, ok := raw(keyMsg(k)).(JobInputIntent)
		if data, _, _ := h.TakeOutputInput(); !ok || data != want || m.SessionID != "run" || m.ShellID != "shl_run" {
			t.Errorf("%s: %#v with %q, want %q", k, m, data, want)
		}
	}
	raw(tea.KeyPressMsg{Code: tea.KeyPgUp})
	if data, _, _ := h.TakeOutputInput(); data != "\x1b[5~" {
		t.Errorf("pgup: %q", data)
	}
	// Keys typed before the app sent the first are queued in order.
	for _, k := range []string{"h", "e", "l", "l", "o", "enter"} {
		raw(keyMsg(k))
	}
	if data, _, _ := h.TakeOutputInput(); data != "hello\r" {
		t.Errorf("typed line: %q", data)
	}
	// A paste is input too; line breaks are Enter.
	h.Paste("one\ntwo")
	if data, _, _ := h.TakeOutputInput(); data != "one\rtwo" {
		t.Errorf("paste: %q", data)
	}
	// The view's size is reported once per change.
	h.OutputSized(0, 0)
	if _, cols, rows := h.TakeOutputInput(); cols != 60 || rows != 10 {
		t.Errorf("size: %dx%d", cols, rows)
	}
	if _, cols, _ := h.TakeOutputInput(); cols != 0 {
		t.Errorf("the size is reported twice")
	}

	// Ctrl+Z returns: the list, the job selected and marked.
	if m, ok := raw(keyMsg("ctrl+z")).(CloseJobIntent); !ok || m.SessionID != "run" {
		t.Fatalf("ctrl+z: %#v", m)
	}
	if _, _, open := h.Output(); open || h.Selected() != "run" {
		t.Fatalf("after ctrl+z: open %v, selected %s", open, h.Selected())
	}
	out := plain(h.View(e, 100, 24))
	if !strings.Contains(out, "Working") || !strings.Contains(out, "\n  enter to return · ") {
		t.Errorf("the list after the view:\n%s", out)
	}
	if handled, _ := h.RawKey(e, keyMsg("a")); handled {
		t.Errorf("the closed view takes keys")
	}
}

// HUB-30: the job ends while its output is open: Claude Code's dim line,
// the view stays and only Ctrl+Z acts; a stopped job closes the view with
// `That session was stopped`; output that is gone opens no view.
func TestHubJobOutputEnds(t *testing.T) {
	e := env(term.Unicode)
	for state, word := range map[string]string{ShellDone: "done", ShellFailed: "failed"} {
		h := jobHub()
		h.OpenOutput("run", "shl_run", []byte("up\r\n"), ShellRunning, t0)
		h.OutputData("run", "shl_run", []byte("end\r\n"), false, state, t0)
		out := plain(h.View(e, 60, 10))
		if !strings.HasPrefix(out, "up\nend\n\n— "+word+" · ctrl+z to return —\n") || h.OutputRunning() {
			t.Fatalf("%s:\n%s", state, out)
		}
		if raw := strings.Join(h.View(e, 60, 10), "\n"); !strings.Contains(raw, "\x1b[2m— "+word) {
			t.Errorf("the end line is not dim: %q", raw)
		}
		if handled, cmd := h.RawKey(e, keyMsg("a")); !handled || cmd != nil {
			t.Errorf("a key acts in an ended view")
		}
		if _, cmd := h.RawKey(e, keyMsg("ctrl+z")); cmd == nil {
			t.Errorf("ctrl+z does not leave an ended view")
		}
	}
	// Opened after the end: the same line.
	h := jobHub()
	h.OpenOutput("done", "shl_done", []byte("a1\r\n"), ShellDone, t0)
	if out := plain(h.View(e, 60, 10)); !strings.HasPrefix(out, "a1\n\n— done · ctrl+z to return —\n") {
		t.Fatalf("an ended job's view:\n%s", out)
	}

	h = jobHub()
	h.OpenOutput("run", "shl_run", []byte("up\r\n"), ShellRunning, t0)
	h.OutputStopped("run", t0)
	lines := strings.Split(plain(h.View(e, 100, 24)), "\n")
	if _, _, open := h.Output(); open || lines[len(lines)-1] != "  That session was stopped" {
		t.Fatalf("stopped: open %v, last row %q", open, lines[len(lines)-1])
	}

	h = jobHub()
	h.OutputGone("stop", t0)
	lines = strings.Split(plain(h.View(e, 100, 24)), "\n")
	if _, _, open := h.Output(); open || lines[len(lines)-1] != "  Output no longer available — this shell command has exited" {
		t.Fatalf("gone: open %v, last row %q", open, lines[len(lines)-1])
	}
	if raw := h.View(e, 100, 24); !strings.Contains(raw[len(raw)-1], "\x1b[") {
		t.Errorf("the error line has no colour: %q", raw[len(raw)-1])
	}
}

// HUB-30: the peek of a job is its line; a reply to a running job is its
// input and shows on the row; an ended job refuses it with Claude Code's
// line under the reply, which stays; each row keeps its own unsent reply.
func TestHubJobReplies(t *testing.T) {
	e := env(term.Unicode)
	h := jobHub()
	selectRow(t, h, e, "done")
	key(h, e, "space")
	out := plain(h.View(e, 100, 24))
	if !strings.Contains(out, "│ a1 ") || strings.Contains(out, "echo a1 ·") || !strings.Contains(out, "│ ❯ reply ") {
		t.Fatalf("job peek:\n%s", out)
	}
	typeIn(h, e, "what did this print")
	// The daemon knows whether the output is still kept.
	m, ok := key(h, e, "enter").(ReplyIntent)
	if !ok || m.Mode != "job" || m.SessionID != "done" || m.ShellID != "shl_done" || m.Text != "what did this print" {
		t.Fatalf("reply to an ended job: %#v", m)
	}
	h.ReplyRefused("done", "what did this print", false)
	out = plain(h.View(e, 100, 24))
	if !strings.Contains(out, "│ ❯ what did this print ") || !strings.Contains(out, "│ That session isn't running — restart it first ") ||
		!strings.Contains(out, "\n  enter to send · esc to close · ctrl+x to remove") {
		t.Fatalf("refused reply:\n%s", out)
	}
	h.ReplyRefused("done", "what did this print", true)
	if out = plain(h.View(e, 100, 24)); !strings.Contains(out, "│ Output no longer available — this shell command has exited ") {
		t.Fatalf("refused reply, output gone:\n%s", out)
	}
	// Esc closes the peek; the reply and the refusal are the row's.
	key(h, e, "esc")
	selectRow(t, h, e, "stop")
	key(h, e, "space")
	if out = plain(h.View(e, 100, 24)); strings.Contains(out, "what did this print") || !strings.Contains(out, "│ stopped ") {
		t.Fatalf("another row shows the reply:\n%s", out)
	}
	// A stopped job's output is gone at once: refused without a call.
	typeIn(h, e, "again")
	if m := key(h, e, "enter"); m != nil {
		t.Fatalf("reply to a stopped job: %#v", m)
	}
	if out = plain(h.View(e, 100, 24)); !strings.Contains(out, "│ ❯ again ") || !strings.Contains(out, "│ Output no longer available — this shell command has exited ") {
		t.Fatalf("stopped job reply:\n%s", out)
	}
	key(h, e, "esc")
	selectRow(t, h, e, "done")
	key(h, e, "space")
	if out = plain(h.View(e, 100, 24)); !strings.Contains(out, "│ ❯ what did this print ") || !strings.Contains(out, "Output no longer available") {
		t.Fatalf("the row's reply did not come back:\n%s", out)
	}
	key(h, e, "esc")

	// A running job takes the reply: the row reads it until the job
	// prints again.
	selectRow(t, h, e, "run")
	key(h, e, "space")
	if out = plain(h.View(e, 100, 24)); !strings.Contains(out, "│ ❯ reply ") || strings.Contains(out, "steer") {
		t.Fatalf("running job peek:\n%s", out)
	}
	typeIn(h, e, "hello there")
	m, ok = key(h, e, "enter").(ReplyIntent)
	if !ok || m.Mode != "job" || m.SessionID != "run" || m.ShellID != "shl_run" || m.Text != "hello there" {
		t.Fatalf("reply to a running job: %#v", m)
	}
	out = plain(h.View(e, 100, 24))
	if r := rowOf(t, out, "read x; echo…"); !strings.Contains(r, "hello there") {
		t.Errorf("the row does not read the reply: %q", r)
	}
	if !strings.Contains(out, "│ hello there ") || !strings.Contains(out, "│ ❯ reply ") {
		t.Errorf("the peek after the reply:\n%s", out)
	}
	// It ended before the reply arrived: refused, the text is back.
	h.ReplyRefused("run", "hello there", false)
	if out = plain(h.View(e, 100, 24)); !strings.Contains(out, "│ ❯ hello there ") || !strings.Contains(out, "That session isn't running — restart it first") {
		t.Errorf("late refusal:\n%s", out)
	}
	// A model session's reply is a prompt, as before.
	key(h, e, "esc")
	selectRow(t, h, e, "model")
	key(h, e, "space")
	typeIn(h, e, "thanks")
	if m, ok := key(h, e, "enter").(ReplyIntent); !ok || m.Mode == "job" {
		t.Errorf("reply to a model session: %#v", m)
	}
}

// HUB-35: a running job that waits at a prompt (shell.waiting, status
// needs_input) is listed under Needs input with a steady ✻ in the warning
// colour and its prompt; a reply puts it back under Working at once.
func TestHubJobWaitingForInput(t *testing.T) {
	e := env(term.Unicode)
	h := New(Options{Intent: true, Terminal: true, CanSubmit: true, CanShell: true, Root: true, Motion: anim.MotionFull})
	job := jobEntry("ask", "read -p 'name? ' x; echo got $x", ShellRunning, "name?")
	job.Shell.StartedAt, job.Shell.OutputAt = t0.Add(-10*time.Second), t0.Add(-9*time.Second)
	job.CreatedAt = job.Shell.StartedAt
	job.Status, job.Shell.Waiting = StatusNeedsInput, true
	h.SetOverview([]Entry{job, jobEntry("done", "echo a1", ShellDone, "a1")}, "", t0, false)
	selectRow(t, h, e, "ask")
	lines := h.View(e, 100, 24)
	out := plain(append([]string(nil), lines...))
	if !strings.Contains(out, "1 awaiting input · 1 completed") || !strings.Contains(out, "  Needs input\n❯ ✻ read -p 'name?…") || strings.Contains(out, "Working") {
		t.Fatalf("waiting job:\n%s", out)
	}
	row := rowOf(t, out, "read -p")
	if !strings.Contains(row, "  name? ") || !strings.HasSuffix(strings.TrimRight(row, " "), " 10s") {
		t.Errorf("row: %q", row)
	}
	for _, l := range lines {
		if strings.Contains(l, "read -p") && !strings.Contains(l, e.Theme.Render(theme.Warning, "✻")) {
			t.Errorf("the glyph is not a steady warning ✻: %q", l)
		}
	}
	if h.Animating(t0) {
		t.Error("a waiting job animates")
	}
	if !strings.HasSuffix(out, "\n  enter to open · space to reply · ctrl+x to remove · ? for shortcuts") {
		t.Errorf("footer:\n%s", out)
	}
	// The peek is the prompt; the reply is the job's input.
	key(h, e, "space")
	if out = plain(h.View(e, 100, 24)); !strings.Contains(out, "│ name? ") || !strings.Contains(out, "│ ❯ reply ") {
		t.Fatalf("peek:\n%s", out)
	}
	typeIn(h, e, "bob")
	if m, ok := key(h, e, "enter").(ReplyIntent); !ok || m.Mode != "job" || m.Text != "bob" {
		t.Fatalf("reply: %#v", m)
	}
	out = plain(h.View(e, 100, 24))
	if !strings.Contains(out, "1 working · 1 completed") || !strings.Contains(out, "  Working\n") || strings.Contains(out, "Needs input") {
		t.Fatalf("after the reply:\n%s", out)
	}
	if r := rowOf(t, out, "read -p"); !strings.Contains(r, "  bob ") {
		t.Errorf("the row does not read the reply: %q", r)
	}
	// Ctrl+X stops a waiting job as a running one.
	h2 := New(Options{Intent: true, Terminal: true, CanSubmit: true, CanShell: true, Root: true})
	h2.SetOverview([]Entry{job}, "", t0, false)
	if m, ok := key(h2, e, "ctrl+x").(StopIntent); !ok || m.SessionID != "ask" || m.ShellID != "shl_ask" {
		t.Errorf("ctrl+x on a waiting job: %#v", m)
	}
}

// lastRow is the last screen row at e.Now.
func lastRow(h *Hub, e dialogs.Env) string {
	lines := strings.Split(plain(h.View(e, 100, 24)), "\n")
	return lines[len(lines)-1]
}

// HUB-36: the first Ctrl+C always arms the exit, clears a typed task
// (`Cleared · ctrl+y to restore` for 5 s, Ctrl+Y brings it back; the
// same after Esc twice) and closes the peek, the typed reply staying the
// row's; the peek's key hints stand over a notice shown before it opened
// (Claude Code 2.1.337).
func TestHubCtrlCClearsAndClosesPeek(t *testing.T) {
	e := env(term.Unicode)
	h := jobHub()
	at := func(d time.Duration) dialogs.Env { e.Now = t0.Add(d); return e }
	// jobHub has one running job.
	const exit = "  Press Ctrl-C again to exit · 1 agent will keep running"
	// A typed task.
	typeIn(h, e, "some task text")
	if _, cmd := h.Interrupt(e); cmd != nil || h.Input() != "" {
		t.Fatalf("first Ctrl+C: input %q, a command %v", h.Input(), cmd != nil)
	}
	if r := lastRow(h, e); r != exit {
		t.Errorf("after Ctrl+C: %q", r)
	}
	if r := lastRow(h, at(900*time.Millisecond)); r != "  Cleared · ctrl+y to restore" {
		t.Errorf("after the exit notice: %q", r)
	}
	if r := lastRow(h, at(5100*time.Millisecond)); !strings.Contains(r, "for shortcuts") {
		t.Errorf("5 s after the clear: %q", r)
	}
	key(h, at(5200*time.Millisecond), "ctrl+y")
	if h.Input() != "some task text" {
		t.Errorf("ctrl+y restored %q", h.Input())
	}
	// A second Ctrl+C inside the window leaves.
	h.Interrupt(at(6 * time.Second))
	if _, cmd := h.Interrupt(at(6500 * time.Millisecond)); cmd == nil {
		t.Fatal("the second Ctrl+C does not leave")
	} else if m, ok := cmd().(LeaveIntent); !ok || !m.Quit {
		t.Fatalf("second Ctrl+C: %#v", m)
	}

	// Nothing running: the plain line.
	h = New(Options{Intent: true, Root: true})
	h.SetOverview([]Entry{jobEntry("done", "echo a1", ShellDone, "a1")}, "", t0, false)
	h.Interrupt(at(0))
	if r := lastRow(h, e); r != "  Press Ctrl-C again to exit" {
		t.Errorf("nothing running: %q", r)
	}

	// Esc twice.
	h = jobHub()
	e.Now = t0
	typeIn(h, e, "another task")
	key(h, e, "esc")
	if r := lastRow(h, e); r != "  esc again to clear" {
		t.Errorf("first Esc: %q", r)
	}
	key(h, e, "esc")
	if r := lastRow(h, e); r != "  Cleared · ctrl+y to restore" || h.Input() != "" {
		t.Errorf("second Esc: %q, input %q", r, h.Input())
	}
	if r := lastRow(h, at(4900*time.Millisecond)); r != "  Cleared · ctrl+y to restore" {
		t.Errorf("4.9 s later: %q", r)
	}
	if r := lastRow(h, at(5100*time.Millisecond)); !strings.Contains(r, "for shortcuts") {
		t.Errorf("5.1 s later: %q", r)
	}
	// Typing takes the hint away at once.
	e.Now = t0
	h = jobHub()
	typeIn(h, e, "abcd")
	key(h, e, "esc")
	key(h, e, "esc")
	typeIn(h, e, "x")
	if r := lastRow(h, e); !strings.Contains(r, "enter to create") {
		t.Errorf("typing after the clear: %q", r)
	}

	// Ctrl+C in the peek closes it and arms the exit; the reply stays
	// the row's.
	h = jobHub()
	e.Now = t0
	selectRow(t, h, e, "done")
	key(h, e, "space")
	typeIn(h, e, "zz")
	if _, cmd := h.Interrupt(e); cmd != nil {
		t.Fatal("Ctrl+C in the peek left")
	}
	out := plain(h.View(e, 100, 24))
	if strings.Contains(out, "│") || !strings.HasSuffix(out, exit) {
		t.Fatalf("Ctrl+C in the peek:\n%s", out)
	}
	key(h, at(2*time.Second), "space")
	if out = plain(h.View(e, 100, 24)); !strings.Contains(out, "│ ❯ zz ") {
		t.Fatalf("the reply did not stay the row's:\n%s", out)
	}
	key(h, e, "esc")

	// The peek's hints stand over an earlier notice; it is back when the
	// peek closes.
	h = jobHub()
	e.Now = t0
	selectRow(t, h, e, "stop")
	h.OutputGone("stop", t0)
	const gone = "  Output no longer available — this shell command has exited"
	if r := lastRow(h, e); r != gone {
		t.Fatalf("the notice: %q", r)
	}
	key(h, at(time.Second), "space")
	if out = plain(h.View(e, 100, 24)); !strings.HasSuffix(out, "\n  enter to open · space to close · ctrl+x to remove") || strings.Count(out, "Output no longer available") != 0 {
		t.Fatalf("the peek over a notice:\n%s", out)
	}
	typeIn(h, e, "again")
	key(h, e, "enter")
	if out = plain(h.View(e, 100, 24)); !strings.Contains(out, "│ Output no longer available — this shell command has exited ") || !strings.HasSuffix(out, "╯\n  enter to send · esc to close · ctrl+x to remove") {
		t.Fatalf("a refused reply over a notice:\n%s", out)
	}
	key(h, at(2*time.Second), "esc")
	if r := lastRow(h, e); r != gone {
		t.Errorf("after the peek closed: %q", r)
	}
	if r := lastRow(h, at(9*time.Second)); !strings.Contains(r, "for shortcuts") {
		t.Errorf("the notice did not leave: %q", r)
	}
}

// HUB-33: `space to see more` on a row that waits for an approval (its
// own or a subagent's); a question, a waiting job and every other row
// read `space to reply` (Claude Code 2.1.337).
func TestHubFooterSeeMore(t *testing.T) {
	e := env(term.Unicode)
	h := New(Options{Intent: true, Terminal: true, CanSubmit: true, Root: true})
	row := func(id string, f func(*Entry)) Entry {
		r := Entry{SessionID: id, Name: id, NameSource: "user", Intent: "a b c", Status: StatusNeedsInput, TurnID: "t", Activity: "x", CreatedAt: t0.Add(-time.Minute)}
		f(&r)
		return r
	}
	h.SetOverview([]Entry{
		row("approval", func(r *Entry) { r.PendingApprovals = 1 }),
		row("child", func(r *Entry) { r.ChildrenNeedingInput = 1; r.Status = StatusRunning }),
		row("question", func(r *Entry) { r.PendingInteractions = 1 }),
		row("idle", func(r *Entry) { r.Status = StatusIdle }),
	}, "", t0, false)
	for id, want := range map[string]string{"approval": "space to see more", "child": "space to see more", "question": "space to reply", "idle": "space to reply"} {
		selectRow(t, h, e, id)
		if r := lastRow(h, e); !strings.Contains(r, " · "+want+" · ") {
			t.Errorf("%s: %q, want %q", id, r, want)
		}
	}
}

// HUB-36: Ctrl+F takes a hint away (Claude Code: `Cleared · ctrl+y to
// restore` leaves when the find field opens).
func TestHubFindClearsNotice(t *testing.T) {
	e := env(term.Unicode)
	h := jobHub()
	typeIn(h, e, "abcd")
	key(h, e, "esc")
	key(h, e, "esc")
	if r := lastRow(h, e); r != "  Cleared · ctrl+y to restore" {
		t.Fatalf("after Esc twice: %q", r)
	}
	key(h, e, "ctrl+f")
	if r := lastRow(h, e); !strings.Contains(r, "enter to open · esc to clear") {
		t.Errorf("find footer: %q", r)
	}
	key(h, e, "esc")
	if r := lastRow(h, e); !strings.Contains(r, "for shortcuts") {
		t.Errorf("after the find: %q", r)
	}
	// Moving the selection takes a notice away too.
	selectRow(t, h, e, "stop")
	h.OutputGone("stop", t0)
	if r := lastRow(h, e); !strings.Contains(r, "Output no longer available") {
		t.Fatalf("the notice: %q", r)
	}
	key(h, e, "up")
	if r := lastRow(h, e); !strings.Contains(r, "for shortcuts") {
		t.Errorf("after ↑: %q", r)
	}
}

// HUB-30: a `!` job is a job from its dispatch, before sxh-daemon lists
// it: Enter opens its output (not the session) and a reply is its input.
func TestHubDispatchedJobIsAJobAtOnce(t *testing.T) {
	e := env(term.Unicode)
	h := jobHub()
	h.Dispatched("new", "read x", t0, "read x")
	h.DispatchedJob("new")
	if m, ok := key(h, e, "enter").(OpenJobIntent); !ok || m.SessionID != "new" || m.ShellID != "" {
		t.Fatalf("enter on a job just dispatched: %#v", m)
	}
	key(h, e, "space")
	typeIn(h, e, "hello")
	if m, ok := key(h, e, "enter").(ReplyIntent); !ok || m.SessionID != "new" || m.Mode != "job" || m.Text != "hello" {
		t.Fatalf("a reply to a job just dispatched: %#v", m)
	}
	// A dispatched task stays a session.
	h.Dispatched("task", "a b c d", t0, "a b c d")
	if m, ok := key(h, e, "enter").(AttachIntent); !ok || m.SessionID != "task" {
		t.Fatalf("enter on a task just dispatched: %#v", m)
	}
}

// TestMovedSessionIdleAwaits: the session the hub was opened from, idle
// after a turn, is listed under Needs input (Claude Code 2.1.341 live:
// `1 awaiting input`, `✻ hi  OK.`); a session reached through a hub, or
// one dispatched from it, goes to Completed.
func TestMovedSessionIdleAwaits(t *testing.T) {
	e := env(term.Unicode)
	idle := Entry{SessionID: "me", Name: "hi", Intent: "hi", Status: StatusIdle, TurnID: "t", TurnStatus: "COMPLETED", Activity: "OK.", AttachedClients: 1, CreatedAt: t0.Add(-time.Minute)}
	for _, c := range []struct {
		moved bool
		want  string
	}{{true, "1 awaiting input"}, {false, "1 completed"}} {
		h := New(Options{Intent: true, CanSubmit: true, CameFrom: "me", Moved: c.moved})
		h.SetOverview([]Entry{idle}, "", t0, false)
		out := plain(h.View(e, 120, 30))
		if !strings.Contains(out, c.want) {
			t.Errorf("moved %v: want %q:\n%s", c.moved, c.want, out)
		}
		if g := h.groupOf(h.entries["me"]); (g == GroupNeedsYou) != c.moved {
			t.Errorf("moved %v: group %v", c.moved, g)
		}
	}
}

// CMD-110: after /clear Claude Code 2.1.341's agents view keeps one row
// (live, cc-clear-hub): the old session is not listed, the new one reads
// `current session` (its title stays on the prompt rule) until it runs
// something, then its name; the counts are `1 awaiting input`.
func TestHubClearKeepsOneRow(t *testing.T) {
	e := env(term.Unicode)
	old := Entry{SessionID: "old", Name: "demo-one", NameSource: "user", Intent: "list the files", Status: StatusIdle, TurnID: "t", TurnStatus: "COMPLETED", Activity: "There is a.txt.", Cleared: true, CreatedAt: t0.Add(-time.Minute)}
	mine := Entry{SessionID: "me", Name: "demo-one", NameSource: "user", ClearedFrom: "old", Status: StatusIdle, WorkspacePath: "/home/dev/ws", AttachedClients: 1, CreatedAt: t0.Add(-9 * time.Second)}
	h := New(Options{Intent: true, CanSubmit: true, CameFrom: "me", Moved: true})
	h.SetOverview([]Entry{old, mine}, "", t0, false)
	out := plain(h.View(e, 120, 30))
	if strings.Contains(out, "There is a.txt.") || strings.Contains(out, "completed") || !strings.Contains(out, "1 awaiting input") {
		t.Errorf("old session listed:\n%s", out)
	}
	if r := rowOf(t, out, "current session"); !strings.HasPrefix(r, "❯ ✻ current session") || !strings.Contains(r, "  ws ") {
		t.Errorf("row: %q\n%s", r, out)
	}
	// Once it ran a turn the row takes the name.
	mine.TurnID, mine.TurnStatus, mine.Intent, mine.Activity = "t2", "COMPLETED", "say hello", "OK."
	h.SetOverview([]Entry{old, mine}, "", t0, false)
	if out := plain(h.View(e, 120, 30)); !strings.Contains(out, "✻ demo-one") || strings.Contains(out, "There is a.txt.") {
		t.Errorf("after a prompt:\n%s", out)
	}
	// Someone who resumed the old conversation sees it again.
	old.AttachedClients = 1
	h.SetOverview([]Entry{old, mine}, "", t0, false)
	if out := plain(h.View(e, 120, 30)); !strings.Contains(out, "There is a.txt.") {
		t.Errorf("attached old session hidden:\n%s", out)
	}
}

// CMD-110: when the agents view had opened before /clear, Claude Code
// 2.1.341's background job keeps the old conversation's row (live,
// cc-clear-hub k3: `✻ demo-three  There is a.txt.`, `1 awaiting input`,
// `… and keep it running`) until the new session runs something.
func TestHubClearAfterHubKeepsOldRow(t *testing.T) {
	e := env(term.Unicode)
	old := Entry{SessionID: "old", Name: "demo-three", NameSource: "user", Intent: "list the files", Status: StatusIdle, TurnID: "t", TurnStatus: "COMPLETED", Activity: "There is a.txt.", Cleared: true, CreatedAt: t0.Add(-time.Minute)}
	mine := Entry{SessionID: "me", Name: "demo-three", NameSource: "user", ClearedFrom: "old", Status: StatusIdle, WorkspacePath: "/home/dev/ws", AttachedClients: 1, CreatedAt: t0.Add(-9 * time.Second)}
	h := New(Options{Intent: true, CanSubmit: true, CameFrom: "me", Moved: true, ClearedHeld: "old"})
	h.SetOverview([]Entry{old, mine}, "", t0, false)
	out := plain(h.View(e, 120, 30))
	if r := rowOf(t, out, "demo-three"); !strings.HasPrefix(r, "❯ ✻ demo-three") || !strings.Contains(r, "There is a.txt.") {
		t.Errorf("row: %q\n%s", r, out)
	}
	if !strings.Contains(out, "1 awaiting input") || strings.Contains(out, "completed") || !strings.Contains(out, "and keep it running") {
		t.Errorf("counts or notice:\n%s", out)
	}
	if h.entries["old"] != nil || h.entries["me"] == nil {
		t.Errorf("entries %v", h.entries)
	}
	mine.TurnID, mine.TurnStatus, mine.Intent, mine.Activity = "t2", "COMPLETED", "say hello", "OK."
	h.SetOverview([]Entry{old, mine}, "", t0, false)
	if out := plain(h.View(e, 120, 30)); strings.Contains(out, "There is a.txt.") || !strings.Contains(out, "✻ demo-three") {
		t.Errorf("after a prompt:\n%s", out)
	}
}
