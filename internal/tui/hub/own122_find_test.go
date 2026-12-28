package hub

import (
	"strings"
	"testing"
	"time"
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
