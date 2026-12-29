package hub

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// OWN-122, Claude Code 2.1.358 (live, `claude agents` beside `sxh
// agents`): the agents view has one input, which is the filter exactly
// while its text starts with `a:`, `n:` or `s:`. Ctrl+F writes `n:`;
// typing `s:` on the empty input finds by state; deleting the prefix
// leaves the filter with what is left as the task. sxh drew a fixed
// `n:` label: Backspace never left the filter and `s:work` read
// `⌕ n:s:work`.
func TestFindPrefixIsTheInputsText(t *testing.T) {
	h, e := newHub(Options{})
	h.SetOverview(entries(), "", t0, false)
	h.sel = "d"
	// Ctrl+F, then Backspace twice: back to the task input, the
	// selection where it was.
	kx(h, e, "ctrl+f")
	if out := plain(h.View(e, 100, 30)); !strings.Contains(out, "\n⌕ n:\n") {
		t.Fatalf("ctrl+f:\n%s", out)
	}
	kx(h, e, "backspace")
	if out := plain(h.View(e, 100, 30)); strings.Contains(out, "⌕") || !strings.Contains(out, "\n❯ n") || h.mode != "" {
		t.Fatalf("one backspace: the filter stayed:\n%s", out)
	}
	kx(h, e, "backspace")
	if out := plain(h.View(e, 100, 30)); strings.Contains(out, "⌕") || !strings.Contains(out, "describe a task") {
		t.Fatalf("two backspaces:\n%s", out)
	}
	if h.Selected() != "d" {
		t.Fatalf("leaving the filter did not bring the selection back: %q", h.Selected())
	}
	// `s:` typed on the empty input is the state filter.
	typeIn(h, e, "s:")
	if out := plain(h.View(e, 100, 30)); !strings.Contains(out, "\n⌕ s:\n") || h.mode != "find" {
		t.Fatalf("s: did not start the filter:\n%s", out)
	}
	typeIn(h, e, "work")
	out := plain(h.View(e, 100, 30))
	if !strings.Contains(out, "\n⌕ s:work\n") || !strings.Contains(out, "busy") || !strings.Contains(out, "queued") ||
		strings.Contains(out, "idle one") || strings.Contains(out, "wants approval") || strings.Contains(out, "broke") {
		t.Fatalf("s:work:\n%s", out)
	}
	lines := strings.Split(out, "\n")
	if x, y, ok := h.Cursor(e, 100, 30); !ok || !strings.HasPrefix(lines[y], "⌕ s:work") || x != len("⌕ s:work")-len("⌕")+1 {
		t.Fatalf("cursor not after the query (%d,%d):\n%s", x, y, out)
	}
	kx(h, e, "esc")
	// `n:` matches names only: "provider" is the activity of "broke".
	kx(h, e, "ctrl+f")
	typeIn(h, e, "provider")
	if out := plain(h.View(e, 100, 30)); !strings.Contains(out, "\n  No sessions match \"n:provider\"\n") || !strings.Contains(out, "\n  esc to clear") {
		t.Fatalf("n: matched an activity:\n%s", out)
	}
	kx(h, e, "esc")
	// A name of several words is one value.
	kx(h, e, "ctrl+f")
	typeIn(h, e, "wants app")
	if out := plain(h.View(e, 100, 30)); !strings.Contains(out, "wants approval") || strings.Contains(out, "idle one") || strings.Contains(out, "No sessions match") {
		t.Fatalf("n:wants app:\n%s", out)
	}
	kx(h, e, "esc")
	// A task that does not start with a prefix stays a task.
	typeIn(h, e, "fix s: handling")
	if out := plain(h.View(e, 100, 30)); strings.Contains(out, "⌕") || h.mode != "" {
		t.Fatalf("a task with s: inside became a filter:\n%s", out)
	}
}

// Claude Code 2.1.358 (live): on a stopped job (`claude stop`) and on a
// failed one the footer reads `enter to resume`, also while finding;
// sxh read `enter to open`.
func TestFooterResumeOnStoppedAndFailedRows(t *testing.T) {
	h, e := newHub(Options{})
	es := entries()
	es = append(es, Entry{SessionID: "s", Name: "halted", Status: StatusStopped, Activity: "stopped", UpdatedAt: t0})
	h.SetOverview(es, "", t0, false)
	for id, want := range map[string]string{"d": "enter to resume", "s": "enter to resume", "a": "enter to open", "c": "enter to open"} {
		h.sel = id
		out := plain(h.View(e, 100, 30))
		last := out[strings.LastIndex(out, "\n")+1:]
		if !strings.HasPrefix(strings.TrimSpace(last), want+" · space to reply") {
			t.Errorf("row %s: footer %q, want %q first", id, last, want)
		}
	}
	kx(h, e, "ctrl+f")
	typeIn(h, e, "halted")
	if out := plain(h.View(e, 100, 30)); !strings.Contains(out, "\n  enter to resume · esc to clear") {
		t.Fatalf("finding a stopped row:\n%s", out)
	}
}

// Claude Code 2.1.358 (live, Ctrl+S in `claude agents`): the directory
// view has no state headers, so each row names its state before its
// text, and a directory's sessions are listed in the order they were
// started. sxh drew the bare text, grouped by state.
func TestDirectoryViewNamesEachRowsState(t *testing.T) {
	h, e := newHub(Options{})
	at := func(m int) time.Time { return t0.Add(time.Duration(m-60) * time.Minute) }
	list := []Entry{
		{SessionID: "1", Name: "halted", Status: StatusStopped, Activity: "stopped", CreatedAt: at(1)},
		{SessionID: "2", Name: "broke", Status: StatusFailed, Activity: "starting…", CreatedAt: at(2)},
		{SessionID: "3", Name: "busy", Status: StatusRunning, TurnID: "t3", Activity: "slowjob reply", CreatedAt: at(3)},
		{SessionID: "4", Name: "asks", Status: StatusNeedsInput, NeedsInput: true, PendingApprovals: 1, TurnID: "t4", Activity: "approve Bash: touch f.txt", CreatedAt: at(4)},
		{SessionID: "5", Name: "finished", Status: StatusIdle, Activity: "all finished", CreatedAt: at(5), LastActivityAt: at(6)},
	}
	for i := range list {
		list[i].WorkspacePath = "/ws/a"
	}
	h.SetOverview(list, "", t0, false)
	kx(h, e, "ctrl+s")
	out := plain(h.View(e, 120, 30))
	want := []string{"halted", "Stopped · stopped", "broke", "Failed · starting…", "busy", "Working · slowjob reply",
		"asks", "Needs input · approve Bash: touch f.txt", "finished", "Done · all finished"}
	pos := 0
	for _, w := range want {
		i := strings.Index(out[pos:], w)
		if i < 0 {
			t.Fatalf("%q is missing or out of order:\n%s", w, out)
		}
		pos += i + len(w)
	}
	// The state view keeps the bare text.
	kx(h, e, "ctrl+s")
	if out := plain(h.View(e, 120, 30)); strings.Contains(out, "Working · ") || strings.Contains(out, "Done · ") || !strings.Contains(out, "slowjob reply") {
		t.Fatalf("state view:\n%s", out)
	}
}

// Claude Code 2.1.358 (live): under Working the row updated last stands
// first: a new session, a prompt sent to one, a tool call in its turn and
// the turn's end each put the row on top. sxh listed by creation time,
// oldest first, so alt+N opened another session than Claude Code's.
func TestWorkingRowsUpdatedLastFirst(t *testing.T) {
	h, e := newHub(Options{})
	at := func(s int) time.Time { return t0.Add(time.Duration(s-600) * time.Second) }
	list := []Entry{
		{SessionID: "old", Name: "oldest", Status: StatusRunning, TurnID: "t1", CreatedAt: at(0), LastActivityAt: at(10)},
		{SessionID: "mid", Name: "middle", Status: StatusRunning, TurnID: "t2", CreatedAt: at(20), LastActivityAt: at(30)},
		{SessionID: "new", Name: "newest", Status: StatusRunning, TurnID: "t3", CreatedAt: at(40), LastActivityAt: at(50)},
	}
	h.SetOverview(list, "", t0, false)
	h.View(e, 100, 30)
	if got := strings.Join(h.visible, " "); got != "new mid old" {
		t.Fatalf("order %q, want the newest first", got)
	}
	if m, ok := find[AttachIntent](kx(h, e, "alt+1")); !ok || m.SessionID != "new" {
		t.Fatalf("alt+1: %#v", m)
	}
	// The oldest one's turn does something: it goes on top.
	list[0].LastActivityAt = at(60)
	h.SetOverview(list, "", t0, false)
	h.View(e, 100, 30)
	if got := strings.Join(h.visible, " "); got != "old new mid" {
		t.Fatalf("order %q after an update of the oldest", got)
	}
}

// Claude Code 2.1.358 (live): the glyph of a session whose request the
// model does not answer keeps turning for minutes (steady once its job
// was not updated for five). sxh stopped it after 5 s.
func TestWaitingRowKeepsSpinning(t *testing.T) {
	en := Entry{SessionID: "s", Status: StatusRunning, TurnID: "t", LastActivityAt: t0}
	if !spinning(&en, t0.Add(4*time.Minute)) {
		t.Fatal("a row in a turn is steady after 4 minutes of silence")
	}
	if spinning(&en, t0.Add(5*time.Minute+time.Second)) {
		t.Fatal("a row in a turn still spins after 5 minutes of silence")
	}
}

// Claude Code 2.1.358 (live): the age of the session the view was opened
// from counts from the move to the background (`hello  OK.  16s` 16 s
// after ←, whatever the session's own age).
func TestMovedSessionAgeStartsAtTheMove(t *testing.T) {
	h, e := newHub(Options{CameFrom: "m", Attached: "m", Moved: true, MovedAt: t0.Add(-16 * time.Second)})
	h.SetOverview([]Entry{
		{SessionID: "m", Name: "hello", Status: StatusIdle, TurnID: "t", Activity: "OK.", CreatedAt: t0.Add(-10 * time.Minute), LastActivityAt: t0.Add(-9 * time.Minute)},
		{SessionID: "o", Name: "other", Status: StatusRunning, TurnID: "t2", CreatedAt: t0.Add(-10 * time.Minute), LastActivityAt: t0},
	}, "", t0, false)
	out := plain(h.View(e, 100, 30))
	var moved, other string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "hello") {
			moved = strings.TrimSpace(l)
		}
		if strings.Contains(l, "other") {
			other = strings.TrimSpace(l)
		}
	}
	if !strings.HasSuffix(moved, " 16s") || !strings.HasSuffix(other, " 10m") {
		t.Fatalf("ages: %q and %q, want 16s and 10m\n%s", moved, other, out)
	}
}

// Claude Code 2.1.358 (live): the session the view was first opened from
// stays under Needs input after another session was opened from the view
// and left again, its age counting from its move. sxh listed it under
// Completed then. A session that did something since is listed by its
// own state.
func TestEarlierMovedSessionStillAwaits(t *testing.T) {
	moved := t0.Add(-4 * time.Minute)
	h, e := newHub(Options{CameFrom: "b", Attached: "b", MovedEarlier: map[string]time.Time{"a": moved, "c": moved}})
	h.SetOverview([]Entry{
		{SessionID: "a", Name: "hello", Status: StatusIdle, TurnID: "t", Activity: "OK.", CreatedAt: t0.Add(-10 * time.Minute), LastActivityAt: t0.Add(-9 * time.Minute)},
		{SessionID: "b", Name: "second", Status: StatusIdle, TurnID: "t2", Activity: "OK.", CreatedAt: t0.Add(-3 * time.Minute), LastActivityAt: t0.Add(-3 * time.Minute), AttachedClients: 1},
		{SessionID: "c", Name: "went on", Status: StatusIdle, TurnID: "t3", Activity: "more", CreatedAt: t0.Add(-10 * time.Minute), LastActivityAt: t0.Add(-time.Minute)},
	}, "", t0, false)
	out := plain(h.View(e, 100, 30))
	needs, done := strings.Index(out, "Needs input"), strings.Index(out, "Completed")
	row := strings.Index(out, "hello")
	if needs < 0 || row < needs || (done >= 0 && row > done) {
		t.Fatalf("the earlier moved session is not under Needs input:\n%s", out)
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "hello") && (!strings.HasSuffix(strings.TrimSpace(l), " 4m") || !strings.Contains(l, "send a prompt to start")) {
			t.Fatalf("its age does not count from the move, or its text is not what it needs: %q", l)
		}
	}
	if other := strings.Index(out, "went on"); done < 0 || other < done {
		t.Fatalf("a session that went on since its move is not under Completed:\n%s", out)
	}
}

// A `!` job started from the view stays a job when an overview read
// during its start lists its session without the job mark: Enter opens
// the job's output, not the session.
func TestDispatchedJobStaysAJob(t *testing.T) {
	h, e := newHub(Options{Terminal: true})
	h.Dispatched("job", "read x; echo…", t0, "read x; echo got $x")
	h.DispatchedJob("job")
	list := append(entries(), Entry{SessionID: "job", Name: "read x; echo…", Status: StatusRunning, CreatedAt: t0, LastActivityAt: t0})
	h.SetOverview(list, "", t0, false)
	h.selectKey("job")
	if m, ok := find[OpenJobIntent](kx(h, e, "enter")); !ok || m.SessionID != "job" {
		t.Fatalf("enter on the job's row: %#v", m)
	}
}

// Claude Code 2.1.358 (live): the header's folder reads `~/ws/proj`
// under the home directory. sxh drew the whole path.
func TestHeaderFolderUnderHome(t *testing.T) {
	h, e := newHub(Options{Workspace: "/home/ana/ws/proj", Home: "/home/ana"})
	out := plain(h.View(e, 120, 40))
	if !strings.Contains(out, "~/ws/proj") || strings.Contains(out, "/home/ana/ws/proj") {
		t.Fatalf("the header's folder:\n%s", out)
	}
}

// Claude Code 2.1.358 and 2.1.351 (live, captures
// cc-2.1.358/terminal-5/ctrl-o-agent-120.txt): the detailed view of a
// backgrounded agent's call is `⎿  Backgrounded agent` without key
// hints, `⎿  Prompt:` with its own connector, and the prompt two cells
// further in. sxh kept the hints and drew both at the result indent.
func TestBackgroundedAgentDetailedRows(t *testing.T) {
	f := newFx(t)
	f.turn("t1", nil, state.TurnRunning)
	f.item("u", "t1", state.ItemUser, map[string]any{"text": "go"})
	f.item("c1", "t1", state.ItemToolCall, map[string]any{"call_id": "k1", "name": "Agent", "arguments": map[string]any{
		"description": "Count lines", "subagent_type": "general-purpose", "prompt": "SUBTASK count the lines of notes.txt", "run_in_background": true}})
	f.item("r1", "t1", state.ItemToolResult, map[string]any{"call_id": "k1", "output": map[string]any{"output": "launched", "data": map[string]any{"background": true}}})
	want := "● Agent(Count lines)\n" +
		"  ⎿  Backgrounded agent\n" +
		"  ⎿  Prompt:\n" +
		"       SUBTASK count the lines of notes.txt"
	if out := strings.ReplaceAll(f.render(120, true), "\u00a0", " "); !strings.Contains(out, want) {
		t.Fatalf("detailed:\n%s", out)
	}
	if out := f.render(120, false); !strings.Contains(out, "Backgrounded agent (↓ to manage · ctrl+o to expand)") || strings.Contains(out, "Prompt:") {
		t.Fatalf("brief:\n%s", out)
	}
}
