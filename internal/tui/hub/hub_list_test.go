package hub

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// kx presses a key given as "ctrl+f", "shift+up", "alt+1", "tab", "f1"
// or a single character, through the keymap like the app does.
func kx(h *Hub, e dialogs.Env, k string) tea.Msg {
	var mod tea.KeyMod
	for {
		switch {
		case strings.HasPrefix(k, "ctrl+"):
			mod, k = mod|tea.ModCtrl, strings.TrimPrefix(k, "ctrl+")
			continue
		case strings.HasPrefix(k, "shift+"):
			mod, k = mod|tea.ModShift, strings.TrimPrefix(k, "shift+")
			continue
		case strings.HasPrefix(k, "alt+"):
			mod, k = mod|tea.ModAlt, strings.TrimPrefix(k, "alt+")
			continue
		}
		break
	}
	codes := map[string]rune{"tab": tea.KeyTab, "up": tea.KeyUp, "down": tea.KeyDown, "enter": tea.KeyEnter, "esc": tea.KeyEscape,
		"f1": tea.KeyF1, "space": tea.KeySpace, "home": tea.KeyHome, "right": tea.KeyRight, "backspace": tea.KeyBackspace}
	msg := tea.KeyPressMsg{Mod: mod}
	if c, ok := codes[k]; ok {
		msg.Code = c
		if k == "space" {
			msg.Text = " "
		}
	} else {
		msg.Code = []rune(k)[0]
		if mod == 0 {
			msg.Text = k
		}
	}
	var cmd tea.Cmd
	handled := false
	if r := e.Keys.Resolve(h.Contexts(), msg, t0); r.Action != "" {
		handled, cmd = h.HandleAction(e, r.Action, r.Key)
	}
	if !handled {
		_, cmd = h.HandleKey(e, msg)
	}
	if cmd == nil {
		return nil
	}
	return cmd()
}

// msgs flattens a batch into its messages.
func msgs(m tea.Msg) []tea.Msg {
	b, ok := m.(tea.BatchMsg)
	if !ok {
		if m == nil {
			return nil
		}
		return []tea.Msg{m}
	}
	var out []tea.Msg
	for _, c := range b {
		if c != nil {
			out = append(out, msgs(c())...)
		}
	}
	return out
}

func find[T any](m tea.Msg) (T, bool) {
	for _, x := range msgs(m) {
		if v, ok := x.(T); ok {
			return v, true
		}
	}
	var z T
	return z, false
}

func newHub(o Options) (*Hub, dialogs.Env) {
	o.CanSubmit, o.CanApprove = true, true
	h := New(o)
	h.SetOverview(entries(), "", t0, false)
	return h, env(term.Unicode)
}

// HUB-06: Enter on a group header folds it; Alt+1..9 attach the n-th
// session drawn.
func TestHubHeaderCollapseAndAltDigit(t *testing.T) {
	h, e := newHub(Options{})
	h.View(e, 100, 30)
	if m, ok := find[AttachIntent](kx(h, e, "alt+2")); !ok || m.SessionID != "c" {
		t.Fatalf("alt+2: %#v (visible %v)", m, h.visible)
	}
	kx(h, e, "home")
	kx(h, e, "alt+down") // the Running header
	if h.Selected() != "§h:running" {
		t.Fatalf("alt+down: %q", h.Selected())
	}
	p, ok := find[PrefsIntent](kx(h, e, "enter"))
	if !ok || len(p.Prefs.Collapsed) != 1 || p.Prefs.Collapsed[0] != "running" {
		t.Fatalf("enter on the header: %#v", p)
	}
	out := plain(h.View(e, 100, 30))
	// Claude Code: a folded group reads its name and its row count.
	if !strings.Contains(out, "❯ Working 2\n") || strings.Contains(out, "busy") {
		t.Fatalf("collapsed Working:\n%s", out)
	}
	if !strings.Contains(out, "enter to expand") {
		t.Fatalf("footer on a collapsed header:\n%s", out)
	}
	kx(h, e, "enter")
	if out := plain(h.View(e, 100, 30)); !strings.Contains(out, "busy") {
		t.Fatalf("expanded again:\n%s", out)
	}
	if m := kx(h, e, "alt+9"); m != nil {
		t.Fatalf("alt+9 with 5 rows: %#v", m)
	}
	if !strings.Contains(plain(h.View(e, 100, 30)), "no row 9 on screen") {
		t.Fatal("alt+9 hint missing")
	}
}

// HUB-12: Ctrl+X on a header arms every row of the group (Claude Code:
// each reads "ctrl+x again to remove", the footer "ctrl+x to confirm");
// a second press within 2 s removes them all, the session the user came
// from included (Claude Code 2.1.358, live: `ctrl+x to remove all` on a
// group that holds only that session, whose row is armed and removed;
// sxh left it out before); the arm lapses after 2 s.
func TestHubRemoveGroupTwice(t *testing.T) {
	h, e := newHub(Options{CameFrom: "c"})
	kx(h, e, "home")
	kx(h, e, "alt+down") // Running: c (came from) and e
	if m := kx(h, e, "ctrl+x"); m != nil {
		t.Fatalf("ctrl+x on a header acted at once: %#v", m)
	}
	out := plain(h.View(e, 100, 30))
	if strings.Count(out, "ctrl+x again to remove") != 2 || !strings.Contains(out, "ctrl+x to confirm") {
		t.Fatalf("the group is not armed (two rows, the came-from one too):\n%s", out)
	}
	m, ok := kx(h, e, "ctrl+x").(DeleteManyIntent)
	if !ok || len(m.SessionIDs) != 2 || m.SessionIDs[0] != "c" || m.SessionIDs[1] != "e" || m.Label != "Working" {
		t.Fatalf("second ctrl+x: %#v", m)
	}
	// A group that holds only the session the view was opened from
	// offers the key too.
	own, e2 := newHub(Options{CameFrom: "b", Attached: "b"})
	kx(own, e2, "home")
	kx(own, e2, "up")
	if out := plain(own.View(e2, 100, 30)); !strings.Contains(out, "ctrl+x to remove all") {
		t.Fatalf("no remove all on a group of the own session:\n%s", out)
	}
	kx(own, e2, "ctrl+x")
	if m, ok := kx(own, e2, "ctrl+x").(DeleteManyIntent); !ok || len(m.SessionIDs) != 1 || m.SessionIDs[0] != "b" {
		t.Fatalf("remove all on the own session's group: %#v", m)
	}
	// The arm lapses after 2 s: a late second press arms again.
	kx(h, e, "ctrl+x")
	e.Now = t0.Add(2 * time.Second)
	if out := plain(h.View(e, 100, 30)); strings.Contains(out, "again to remove") || strings.Contains(out, "to confirm") {
		t.Fatalf("the arm outlived 2 s:\n%s", out)
	}
}

// HUB-03, HUB-11: Ctrl+T pins (the Pinned group comes first), Shift+↑/↓
// reorder inside a group, and the choices go to the app to store.
func TestHubPinAndReorder(t *testing.T) {
	h, e := newHub(Options{})
	kx(h, e, "home")
	kx(h, e, "end") // d (failed: Completed, as Claude Code)
	p, ok := find[PrefsIntent](kx(h, e, "ctrl+t"))
	if !ok || len(p.Prefs.Pinned) != 1 || p.Prefs.Pinned[0] != "d" {
		t.Fatalf("ctrl+t: %#v", p)
	}
	out := plain(h.View(e, 100, 30))
	if i, j := strings.Index(out, "  Pinned\n"), strings.Index(out, "Needs input"); i < 0 || i > j {
		t.Fatalf("Pinned is not first:\n%s", out)
	}
	if strings.Count(out, "∙ broke") != 1 {
		t.Fatalf("a pinned row is listed twice:\n%s", out)
	}
	// Working: c (5m) then e (1m); Shift+↓ on c swaps them.
	h.sel = "c"
	p, ok = find[PrefsIntent](kx(h, e, "shift+down"))
	if !ok || strings.Join(p.Prefs.Order["running"], ",") != "e,c" {
		t.Fatalf("shift+down: %#v", p)
	}
	out = plain(h.View(e, 100, 30))
	if strings.Index(out, "queued") > strings.Index(out, "busy") {
		t.Fatalf("order not applied:\n%s", out)
	}
	// The stored prefs come back: a new hub shows the same order and pin.
	h2 := New(Options{Prefs: p.Prefs})
	h2.SetOverview(entries(), "", t0, false)
	if out2 := plain(h2.View(e, 100, 30)); !strings.Contains(out2, "  Pinned\n") || strings.Index(out2, "queued") > strings.Index(out2, "busy") {
		t.Fatalf("prefs not restored:\n%s", out2)
	}
}

// HUB-03: a failure is Completed whether or not it was looked at (Claude
// Code lists a failed session under Completed with a red ∙); peeking still
// stores the seen marker (HUB-18).
func TestHubSeenFailure(t *testing.T) {
	h, e := newHub(Options{})
	if g := h.groupOf(h.Entry("d")); g != GroupIdle {
		t.Fatalf("unseen failure in %v", g)
	}
	h.sel = "d"
	if _, ok := find[PrefsIntent](kx(h, e, "space")); !ok {
		t.Fatal("peeking a failure did not store the seen marker")
	}
	if g := h.groupOf(h.Entry("d")); g != GroupIdle {
		t.Fatalf("seen failure in %v", g)
	}
}

// HUB-11, HUB-22: Ctrl+R renames in place as Claude Code does: the name
// cell becomes the editor (prefilled, caret drawn as an inverse cell, no
// terminal cursor), the activity and age stay, the footer says "enter to
// save · esc to cancel"; Enter saves the trimmed name at once with no
// notice; Esc cancels.
func TestHubRenameInPlace(t *testing.T) {
	h, e := newHub(Options{})
	h.sel = "c"
	kx(h, e, "ctrl+r")
	lines := h.View(e, 100, 30)
	out := plain(append([]string(nil), lines...))
	if !strings.Contains(out, "enter to save · esc to cancel") {
		t.Fatalf("footer:\n%s", out)
	}
	if _, _, ok := h.Cursor(e, 100, 30); ok {
		t.Fatal("the terminal cursor shows while renaming (the field draws its caret)")
	}
	row := ""
	for i, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "busy") {
			row = lines[i]
		}
	}
	if !strings.Contains(ansi.Strip(row), "Reading go.mod") || !strings.Contains(row, "\x1b[7") {
		t.Fatalf("the row lost its activity or the caret cell:\n%q", row)
	}
	if h.ren.Value() != "busy" {
		t.Fatalf("not prefilled with the name: %q", h.ren.Value())
	}
	if m := kx(h, e, "up"); m != nil || h.Selected() != "c" || h.mode != "rename" {
		t.Fatal("up moved the selection while renaming")
	}
	h.ren.SetValue("") // backspace is not in kx's table: clear directly
	typeIn(h, e, "  tests x ")
	m, ok := kx(h, e, "enter").(RenameIntent)
	if !ok || m.SessionID != "c" || m.Name != "tests x" || m.Old != "busy" {
		t.Fatalf("enter: %#v", m)
	}
	if h.Entry("c").Name != "tests x" || h.Notice(t0) != "" {
		t.Fatalf("the row does not show the new name at once, or a notice shows: %q", h.Notice(t0))
	}
	kx(h, e, "ctrl+r")
	typeIn(h, e, "zzz")
	if m := kx(h, e, "esc"); m != nil || h.Entry("c").Name != "tests x" {
		t.Fatalf("esc: %#v %q", m, h.Entry("c").Name)
	}
	// An empty name changes nothing.
	kx(h, e, "ctrl+r")
	h.ren.SetValue("")
	if m := kx(h, e, "enter"); m != nil || h.Entry("c").Name != "tests x" {
		t.Fatalf("empty name: %#v %q", m, h.Entry("c").Name)
	}
	// Alt+R stays an alias.
	kx(h, e, "alt+r")
	if h.mode != "rename" {
		t.Fatal("alt+r")
	}
	kx(h, e, "esc")
}

// HUB-22: Ctrl+R on a group header does nothing (Claude Code renames only
// its custom groups there); typed text then goes to the dispatch input.
func TestHubRenameHeaderNoop(t *testing.T) {
	h, e := newHub(Options{})
	kx(h, e, "home")
	kx(h, e, "alt+down")
	if m := kx(h, e, "ctrl+r"); m != nil || h.mode != "" {
		t.Fatalf("ctrl+r on a header: %#v mode %q", m, h.mode)
	}
}

// HUB-22: the saved name survives an overview that left before the save,
// is replaced once an overview carries it, and a failed save puts the old
// name back with a notice.
func TestHubRenamePendingAndFailure(t *testing.T) {
	h, e := newHub(Options{})
	h.sel = "a"
	kx(h, e, "ctrl+r")
	h.ren.SetValue("fresh")
	m := kx(h, e, "enter").(RenameIntent)
	h.SetOverview(entries(), "", t0.Add(time.Second), false) // stale: still "idle one"
	if h.Entry("a").Name != "fresh" {
		t.Fatalf("a stale overview put the old name back: %q", h.Entry("a").Name)
	}
	h.RenameDone(m, nil, t0.Add(2*time.Second))
	es := entries()
	es[0].Name = "fresh"
	h.SetOverview(es, "", t0.Add(3*time.Second), false)
	if _, ok := h.renamed["a"]; ok {
		t.Fatal("the confirmed name is still pending")
	}
	if out := plain(h.View(e, 100, 30)); !strings.Contains(out, "fresh") {
		t.Fatalf("list:\n%s", out)
	}
	// Failure.
	kx(h, e, "ctrl+r")
	h.ren.SetValue("doomed")
	m = kx(h, e, "enter").(RenameIntent)
	h.RenameDone(m, errors.New("session not found"), t0.Add(4*time.Second))
	if h.Entry("a").Name != "fresh" {
		t.Fatalf("the old name did not come back: %q", h.Entry("a").Name)
	}
	if n := h.Notice(t0.Add(4 * time.Second)); !strings.HasPrefix(n, "Couldn't rename: session not found") {
		t.Fatalf("notice %q", n)
	}
}

// HUB-22: the rename field scrolls like Claude Code's: a window ending at
// the caret with … on each clipped side, always exactly the column wide.
func TestRenameField(t *testing.T) {
	th := env(term.Unicode).Theme
	g := term.Unicode
	text := []rune("my-job-with-a-very-long-name-here")
	for _, c := range []struct {
		cur  int
		want string
	}{
		{len(text), "…g-name-here "},
		{len(text) - 3, "…ong-name-he…"},
		{0, "my-job-with-…"},
	} {
		got := renameField(th, g, text, c.cur, 13)
		if p := ansi.Strip(got); p != c.want || term.Width(got) != 13 {
			t.Errorf("cur %d: %q (width %d), want %q", c.cur, p, term.Width(got), c.want)
		}
	}
	if got := ansi.Strip(renameField(th, g, []rune("short"), 5, 13)); got != "short        " {
		t.Errorf("short: %q", got)
	}
}

// HUB-05: the name column is as wide as the longest name, at least 12 and
// at most max(40, width/3) (Claude Code's agents view).
func TestHubNameColumnWidth(t *testing.T) {
	h, e := newHub(Options{})
	es := entries()
	es[0].Name = strings.Repeat("n", 60)
	h.SetOverview(es, "", t0, false)
	h.View(e, 120, 30)
	if h.nameW != 40 {
		t.Fatalf("120 columns: name width %d, want 40", h.nameW)
	}
	h.View(e, 160, 30)
	if h.nameW != 53 {
		t.Fatalf("160 columns: name width %d, want 53", h.nameW)
	}
	// Narrow: the name leaves room for the activity (a shell job's last
	// line), below 80 columns.
	for w, want := range map[int]int{80: 40, 60: 28, 40: 16} {
		h.View(e, w, 30)
		if h.nameW != want {
			t.Fatalf("%d columns: name width %d, want %d", w, h.nameW, want)
		}
	}
	h.SetOverview(entries(), "", t0, false)
	h.View(e, 120, 30)
	if h.nameW != len("wants approval") {
		t.Fatalf("short names: width %d", h.nameW)
	}
}

// HUB-11: Ctrl+f filters with tokens; Esc clears.
func TestHubFind(t *testing.T) {
	h, e := newHub(Options{})
	es := entries()
	es[0].WorkspacePath, es[2].WorkspacePath = "/src/web", "/src/api"
	es[0].Metadata = map[string]string{"team": "frontend"}
	h.SetOverview(es, "", t0, false)
	h.sel = "d"
	// Claude Code (capture 337-cc-find): Ctrl+F turns the input into the
	// name filter `⌕ n:`, the first row is selected, the footer reads
	// `enter to open · esc to clear`.
	kx(h, e, "ctrl+f")
	out := plain(h.View(e, 100, 30))
	if !strings.Contains(out, "\n⌕ n:\n") || !strings.Contains(out, "\n  enter to open · esc to clear") || strings.Contains(out, "describe a task") {
		t.Fatalf("ctrl+f:\n%s", out)
	}
	if h.Selected() != "b" {
		t.Fatalf("the first session is not selected while finding: %q", h.Selected())
	}
	typeIn(h, e, "state:running")
	out = plain(h.View(e, 100, 30))
	if !strings.Contains(out, "busy") || !strings.Contains(out, "queued") || strings.Contains(out, "idle one") || !strings.Contains(out, "\n⌕ n:state:running\n") {
		t.Fatalf("state:running:\n%s", out)
	}
	lines := strings.Split(out, "\n")
	if x, y, ok := h.Cursor(e, 100, 30); !ok || !strings.HasPrefix(lines[y], "⌕ n:") || x != len("⌕ n:state:running")-len("⌕")+1 {
		t.Fatalf("cursor not after the query (%d,%d):\n%s", x, y, out)
	}
	for q, want := range map[string]string{"ws:web": "idle one", "name:broke": "broke", "tag:front": "idle one", "approval": "wants approval"} {
		h.setFilter(q)
		if out := plain(h.View(e, 100, 30)); !strings.Contains(out, want) || strings.Count(out, "\n  ∙ ")+strings.Count(out, "\n❯ ")+strings.Count(out, "\n  ✻ ") != 1 {
			t.Errorf("%s:\n%s", q, out)
		}
	}
	h.setFilter("name:nothing")
	// Claude Code 2.1.358 (live): `No sessions match "<query>"`, and the
	// footer offers nothing to open.
	if out := plain(h.View(e, 100, 30)); !strings.Contains(out, "\n  No sessions match \"name:nothing\"\n") || !strings.Contains(out, "\n  esc to clear") || strings.Contains(out, "enter to open") {
		t.Fatalf("no match:\n%s", out)
	}
	// Esc clears the filter and brings the selection back.
	kx(h, e, "esc")
	if out := plain(h.View(e, 100, 30)); strings.Contains(out, "⌕") || !strings.Contains(out, "idle one") || !strings.Contains(out, "describe a task") {
		t.Fatalf("esc did not clear:\n%s", out)
	}
	if h.Selected() != "d" {
		t.Fatalf("esc did not bring the selection back: %q", h.Selected())
	}
	// Enter opens the selected match.
	kx(h, e, "ctrl+f")
	typeIn(h, e, "busy")
	if m, ok := find[AttachIntent](kx(h, e, "enter")); !ok || m.SessionID != "c" {
		t.Fatalf("enter while finding: %#v", m)
	}
	if out := plain(h.View(e, 100, 30)); strings.Contains(out, "⌕") {
		t.Fatalf("the filter stayed after the open:\n%s", out)
	}
	// A task typed so far becomes the filter (`ctrl+f to find`).
	typeIn(h, e, "broke")
	kx(h, e, "ctrl+f")
	if out := plain(h.View(e, 100, 30)); !strings.Contains(out, "\n⌕ n:broke\n") || h.Input() != "" || h.Selected() != "d" {
		t.Fatalf("typed text did not become the filter (input %q, selected %q):\n%s", h.Input(), h.Selected(), out)
	}
}

func TestHubGroupByWorkspace(t *testing.T) {
	h, e := newHub(Options{Workspace: "/src/web"})
	es := entries()
	for i := range es {
		es[i].WorkspacePath = "/src/api"
	}
	es[0].WorkspacePath = "/src/web"
	h.SetOverview(es, "", t0, false)
	p, ok := find[PrefsIntent](kx(h, e, "alt+g"))
	if !ok || p.Prefs.GroupBy != GroupByWorkspace {
		t.Fatalf("alt+g: %#v", p)
	}
	out := plain(h.View(e, 100, 30))
	if i, j := strings.Index(out, "/src/web\n"), strings.Index(out, "/src/api\n"); i < 0 || j < 0 || i > j {
		t.Fatalf("workspace groups (the hub's first):\n%s", out)
	}
	if strings.Contains(out, "Needs you") {
		t.Fatalf("state groups still shown:\n%s", out)
	}
}

// HUB-13: Tab shows a row's subagents from session.tree, indented; Enter
// on a child opens it in its root's child view.
func TestHubTabChildren(t *testing.T) {
	h, e := newHub(Options{})
	es := entries()
	es[2].Children, es[2].ChildrenRunning = 2, 1
	h.SetOverview(es, "", t0, false)
	h.sel = "c"
	if m := kx(h, e, "tab"); m != (TreeIntent{SessionID: "c"}) {
		t.Fatalf("tab: %#v", m)
	}
	h.SetTree("c", state.TreeNode{SessionID: "c", Children: []state.TreeNode{
		{SessionID: "k1", Kind: "subagent", Status: state.AgentRunning, SubagentType: "Explore", Description: "scan the parser", Activity: "Reading lexer.go", CreatedAt: t0.Add(-time.Minute)},
		{SessionID: "k2", Kind: "subagent", Status: state.AgentCompleted, SubagentType: "general-purpose", Description: "write tests", UpdatedAt: t0.Add(-30 * time.Second),
			Children: []state.TreeNode{{SessionID: "k3", Kind: "subagent", Status: state.AgentFailed, Description: "nested"}}},
	}})
	out := plain(h.View(e, 100, 30))
	for _, want := range []string{"Explore: scan the parser", "Reading lexer.go", "general-purpose: write te", "nested"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	kx(h, e, "down")
	if m, ok := kx(h, e, "enter").(AttachChildIntent); !ok || m.RootID != "c" || m.ChildID != "k1" {
		t.Fatalf("enter on a child: %#v", m)
	}
	kx(h, e, "tab") // fold from a child row: back on the root
	if h.Selected() != "c" || strings.Contains(plain(h.View(e, 100, 30)), "scan the parser") {
		t.Fatalf("tab did not fold: %q", h.Selected())
	}
	h.sel = "a"
	if m := kx(h, e, "tab"); m != nil {
		t.Fatalf("tab on a row without subagents: %#v", m)
	}
}

// HUB-11: ? shows Claude Code's shortcut grid in place of the footer
// (? or Esc closes it), F1 lists every key; Ctrl+S switches views,
// /resume opens the sessions browser, Alt+a, Ctrl+l and Ctrl+q.
func TestHubHelpAndOverlays(t *testing.T) {
	h, e := newHub(Options{Root: true})
	h.sel = "a" // a finished row
	kx(h, e, "?")
	out := plain(h.View(e, 120, 40))
	for _, want := range []string{"ctrl+r to rename", "ctrl+s to switch views", "ctrl+t to pin to top", "esc to quit",
		"ctrl+f to find", "ctrl+j to add a line", "? to close", "alt+↑/↓ to jump groups", "@ to mention", "ctrl+x to remove",
		"alt+1-5 to open"} {
		if !strings.Contains(out, want) {
			t.Errorf("shortcuts lack %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "for shortcuts") {
		t.Errorf("the footer shows under the grid:\n%s", out)
	}
	kx(h, e, "?")
	// Claude Code (337-cc-help-working, -header, pinned-help): the grid
	// follows the row: `ctrl+x to stop` while it works, `ctrl+t to
	// unpin` once pinned, and no rename, pin or Ctrl+X on a header.
	h.sel = "c"
	kx(h, e, "?")
	if out := plain(h.View(e, 120, 40)); !strings.Contains(out, "ctrl+x to stop") || strings.Contains(out, "ctrl+x to remove") {
		t.Errorf("grid on a working row:\n%s", out)
	}
	kx(h, e, "?")
	kx(h, e, "ctrl+t")
	kx(h, e, "?")
	if out := plain(h.View(e, 120, 40)); !strings.Contains(out, "ctrl+t to unpin") || strings.Contains(out, "to pin to top") {
		t.Errorf("grid on a pinned row:\n%s", out)
	}
	kx(h, e, "?")
	kx(h, e, "ctrl+t")
	kx(h, e, "ctrl+up")
	kx(h, e, "?")
	if out := plain(h.View(e, 120, 40)); strings.Contains(out, "to rename") || strings.Contains(out, "to pin") || strings.Contains(out, "ctrl+x") || strings.Contains(out, "to reorder") || !strings.Contains(out, "ctrl+f to find") {
		t.Errorf("grid on a header:\n%s", out)
	}
	kx(h, e, "?")
	h.sel = "a"
	if strings.Contains(plain(h.View(e, 120, 40)), "to rename") {
		t.Fatal("? did not close the grid")
	}
	kx(h, e, "f1")
	out = plain(h.View(e, 100, 40))
	if !strings.Contains(out, "Agent hub keys") || !strings.Contains(out, "ctrl+t / alt+p") {
		t.Fatalf("f1:\n%s", out)
	}
	kx(h, e, "esc")
	typeIn(h, e, "why?")
	if h.Input() != "why?" {
		t.Fatalf("? while typing: %q", h.Input())
	}
	h.in.Clear()
	if p, ok := find[PrefsIntent](kx(h, e, "ctrl+s")); !ok || p.Prefs.GroupBy != GroupByWorkspace {
		t.Fatalf("ctrl+s: %#v", p)
	}
	kx(h, e, "ctrl+s")
	typeIn(h, e, "/resume")
	if _, ok := kx(h, e, "enter").(SessionsIntent); !ok {
		t.Fatal("/resume")
	}
	if _, ok := kx(h, e, "alt+a").(ApprovalsIntent); !ok {
		t.Fatal("alt+a")
	}
	if _, ok := kx(h, e, "ctrl+l").(RefreshIntent); !ok {
		t.Fatal("ctrl+l")
	}
	if m, ok := kx(h, e, "ctrl+q").(LeaveIntent); !ok || !m.Quit {
		t.Fatalf("ctrl+q: %#v", m)
	}
}

// HUB-07, HUB-08: a question shows in the peek; a number then Enter
// answers it, typed text answers as "other".
func TestHubPeekQuestion(t *testing.T) {
	h, e := newHub(Options{})
	es := entries()
	es[1].PendingApprovals, es[1].PendingInteractions = 0, 1
	h.SetOverview(es, "", t0, false)
	h.sel = "b"
	kx(h, e, "space")
	q := state.Interaction{ID: "q1", SessionID: "b", Kind: state.KindQuestion, State: state.InteractionPending,
		Payload: json.RawMessage(`{"questions":[{"question":"Which database?","header":"DB","options":[{"label":"Postgres"},{"label":"SQLite","description":"embedded"}]}]}`)}
	h.SetPeek(PeekData{SessionID: "b", Questions: []state.Interaction{q}})
	out := plain(h.View(e, 100, 30))
	for _, want := range []string{"Which database?", "1. Postgres", "2. SQLite — embedded", "1-9 to pick"} {
		if !strings.Contains(out, want) {
			t.Errorf("peek lacks %q:\n%s", want, out)
		}
	}
	if m := kx(h, e, "2"); m != nil {
		t.Fatalf("a digit answered at once: %#v", m)
	}
	if !strings.Contains(plain(h.View(e, 100, 30)), "❯ 2. SQLite") {
		t.Fatal("the picked option is not marked")
	}
	m, ok := kx(h, e, "enter").(QuestionIntent)
	if !ok || m.InteractionID != "q1" || m.Answers["Which database?"] != "SQLite" {
		t.Fatalf("enter: %#v", m)
	}
	typeIn(h, e, "MySQL please")
	m, ok = kx(h, e, "enter").(QuestionIntent)
	if a, _ := m.Answers["Which database?"].(map[string]string); !ok || a["other"] != "MySQL please" {
		t.Fatalf("typed answer: %#v", m)
	}
}

// HUB-09: c adds a comment sent with the decision; digits pick an
// option; a high-risk approval needs a second press.
func TestHubPeekCommentDigitsAndHighRisk(t *testing.T) {
	h, e := newHub(Options{})
	es := entries()
	es[1].AttachedClients = 1 // another client looks at it (HUB-07)
	h.SetOverview(es, "", t0, false)
	h.sel = "b"
	kx(h, e, "space")
	ap := state.Approval{ID: "ap", SessionID: "b", Tool: "Bash", State: state.ApprovalPending,
		Input: json.RawMessage(`{"command":"rm -rf build"}`), Scopes: []string{"once", "session"}}
	ap.Risk, ap.Reason = state.RiskHigh, "deletes files"
	h.SetPeek(PeekData{SessionID: "b", Approvals: []state.Approval{ap}})
	out := plain(h.View(e, 100, 30))
	for _, want := range []string{"risk: high · deletes files", "a approve · s approve for this session · r reject · c comment", "1 other client attached"} {
		if !strings.Contains(out, want) {
			t.Errorf("peek lacks %q:\n%s", want, out)
		}
	}
	if m := kx(h, e, "a"); m != nil {
		t.Fatalf("a high-risk approval went out on the first press: %#v", m)
	}
	if !strings.Contains(plain(h.View(e, 100, 30)), "press the same key again") {
		t.Fatal("no second-press notice")
	}
	if d, ok := kx(h, e, "a").(DecideIntent); !ok || !d.Approve || d.Scope != "" {
		t.Fatalf("second a: %#v", d)
	}
	// Digits: 2 is "approve for this session" (armed, then sent).
	kx(h, e, "2")
	if d, ok := kx(h, e, "2").(DecideIntent); !ok || d.Scope != "session" {
		t.Fatalf("2 2: %#v", d)
	}
	if d, ok := kx(h, e, "3").(DecideIntent); !ok || d.Approve {
		t.Fatalf("3 (reject, no second press): %#v", d)
	}
	kx(h, e, "c")
	typeIn(h, e, "use make clean")
	if d, ok := kx(h, e, "enter").(DecideIntent); !ok || d.Approve || d.Note != "use make clean" {
		t.Fatalf("comment then enter: %#v", d)
	}
	// Without c, text never decides.
	typeIn(h, e, "just do it")
	if m := kx(h, e, "enter"); m != nil {
		t.Fatalf("plain text decided: %#v", m)
	}
}

// HUB-14: a row entering Needs you flashes (not on the first overview,
// not with reduced motion).
func TestHubRowFlash(t *testing.T) {
	h, e := newHub(Options{Motion: anim.MotionFull})
	if len(h.flash) != 0 {
		t.Fatal("the first overview flashed")
	}
	es := entries()
	es[2].Status, es[2].NeedsInput, es[2].PendingApprovals = StatusNeedsInput, true, 1
	h.SetOverview(es, "", t0, false)
	f, ok := h.flash["c"]
	if !ok || f.until != t0.Add(240*time.Millisecond) {
		t.Fatalf("flash %+v", h.flash)
	}
	if n := h.NextFrame(t0); n != f.until && !n.Before(f.until) {
		t.Fatalf("next frame %v, flash ends %v", n, f.until)
	}
	r := New(Options{Motion: anim.MotionReduced})
	r.SetOverview(entries(), "", t0, false)
	r.SetOverview(es, "", t0, false)
	if len(r.flash) != 0 {
		t.Fatal("reduced motion flashed")
	}
	_ = e
}

// HUB-05, HUB-16: the cost column above 100 columns (only when reported),
// the workspace column at 160, the attachment badge and the shared chip.
func TestHubWideColumns(t *testing.T) {
	h, e := newHub(Options{})
	es := entries()
	es[2].SubtreeUsage = &state.TokenUsage{InputTokens: 9000, OutputTokens: 1000, CostMicroUSD: 420_000}
	es[2].WorkspacePath, es[4].WorkspacePath = "/src/api", "/src/api"
	es[2].AttachedClients = 2
	h.SetOverview(es, "", t0, false)
	out := plain(h.View(e, 160, 30))
	for _, want := range []string{"$0.42", "/src/api", "busy ● 2", "shared"} {
		if !strings.Contains(out, want) {
			t.Errorf("160 columns lack %q:\n%s", want, out)
		}
	}
	// No token count in a row (Claude Code 2.1.358 has none; sxh drew
	// `10k tok` beside the cost).
	if strings.Contains(out, " tok") {
		t.Fatalf("a token count in a row:\n%s", out)
	}
	if !strings.Contains(out, "2 sessions edit the same workspace (/src/api)") {
		t.Fatalf("no shared-workspace warning:\n%s", out)
	}
	h.notes.Clear() // the warning names the workspace; once only
	h.SetOverview(es, "", t0, false)
	if got := h.Notice(t0); got != "" {
		t.Fatalf("the warning came back: %q", got)
	}
	if out := plain(h.View(e, 100, 30)); strings.Contains(out, "$0.42") || strings.Contains(out, "/src/api") {
		t.Fatalf("100 columns show cost or workspace:\n%s", out)
	}
	if got := costText(&state.TokenUsage{CostMicroUSD: 1_234_567, UnpricedCalls: 1}); got != "$1.23+" {
		t.Fatalf("cost %q", got)
	}
	if got := costText(&state.TokenUsage{InputTokens: 5}); got != "" {
		t.Fatalf("unpriced usage shows %q", got)
	}
}

// HUB-10: /new edits every default in one form; Enter saves, Esc keeps
// the old ones.
func TestHubNewForm(t *testing.T) {
	h, e := newHub(Options{Workspace: "/src/web", CanWorktree: true})
	es := entries()
	es[0].WorkspacePath = "/src/api"
	h.SetOverview(es, "", t0, false)
	typeIn(h, e, "/new")
	kx(h, e, "enter")
	out := plain(h.View(e, 100, 30))
	for _, want := range []string{"Defaults of the next sessions", "Model", "Effort", "Permission mode", "Isolation", "Workspace"} {
		if !strings.Contains(out, want) {
			t.Fatalf("form lacks %q:\n%s", want, out)
		}
	}
	typeIn(h, e, "big")
	kx(h, e, "down")  // effort
	kx(h, e, "right") // low
	kx(h, e, "right") // medium
	kx(h, e, "down")  // mode
	kx(h, e, "right") // acceptEdits
	kx(h, e, "right") // plan
	kx(h, e, "down")  // isolation: worktree, the default (Claude Code)
	kx(h, e, "down")  // workspace
	kx(h, e, "right") // /src/api
	kx(h, e, "enter")
	d := h.Defaults()
	if d.Model != "big" || d.Effort != "medium" || d.Mode != "plan" || d.Isolate != "worktree" || d.Workspace != "/src/api" {
		t.Fatalf("defaults %+v", d)
	}
	if out := plain(h.View(e, 100, 30)); !strings.Contains(out, "New sessions: big · medium effort · /src/api") {
		t.Fatalf("defaults line:\n%s", out)
	}
	typeIn(h, e, "run the build")
	m, ok := kx(h, e, "enter").(DispatchIntent)
	if !ok || !m.Worktree || m.Workspace != "/src/api" || m.Model != "big" || m.Effort != "medium" || m.Mode != "plan" {
		t.Fatalf("dispatch %#v", m)
	}
	typeIn(h, e, "/new")
	kx(h, e, "enter")
	typeIn(h, e, "zzz")
	kx(h, e, "esc")
	if h.Defaults().Model != "big" {
		t.Fatalf("esc saved: %+v", h.Defaults())
	}
}

// SESS-04: the form has a title for the next session and a choice of
// running it in the foreground; an unset effort and permission mode
// show what the hub was opened with.
func TestHubNewFormTitleAndRun(t *testing.T) {
	h, e := newHub(Options{Workspace: "/src/web", Effort: "high", Mode: "plan"})
	h.SetOverview(entries(), "", t0, false)
	typeIn(h, e, "/new")
	kx(h, e, "enter")
	out := plain(h.View(e, 100, 30))
	for _, want := range []string{"Title", "named after the task", "Run", "background", "high", "plan"} {
		if !strings.Contains(out, want) {
			t.Fatalf("form lacks %q:\n%s", want, out)
		}
	}
	for i := 0; i < 5; i++ {
		kx(h, e, "down")
	}
	typeIn(h, e, "Fix the build")
	kx(h, e, "down")
	kx(h, e, "right") // foreground
	kx(h, e, "enter")
	if d := h.Defaults(); d.Title != "Fix the build" || !d.Foreground || d.Effort != "" || d.Mode != "" {
		t.Fatalf("defaults %+v", d)
	}
	typeIn(h, e, "run the build")
	m, ok := kx(h, e, "enter").(DispatchIntent)
	if !ok || m.Name != "Fix the build" || !m.Attach {
		t.Fatalf("dispatch %#v", m)
	}
	if h.Defaults().Title != "" || !h.Defaults().Foreground {
		t.Fatalf("after the dispatch: %+v", h.Defaults())
	}
}

// HUB-10, Claude Code 2.1.341 (live, hub-slash-*.txt): the "/" menu
// lists the session's commands with their kind, above the input and in
// place of the footer; /model, /effort and /fast are the view's own; a
// skill is completed by Enter and started in a new session by the next;
// any other command is refused with Claude Code's line and stays typed;
// a name the menu does not know is a task. sxh's /isolate, /mode and /new
// still run typed.
func TestHubSlashMenu(t *testing.T) {
	cmds := []MenuCommand{
		{Name: "my-skill", Kind: "skill", Description: "Mine.", Dispatch: true, Scope: "project"},
		{Name: "add-dir", Description: "Add a working directory"},
		{Name: "batch", Kind: "skill", Description: "Plan a large change", Dispatch: true},
		{Name: "effort", Description: "Set the effort level"},
		{Name: "help", Description: "Show help and available commands"},
		{Name: "model", Description: "Set the AI model"},
		{Name: "a-very-long-skill-name-for-width-test", Kind: "skill", Description: "Width test skill.", Dispatch: true},
	}
	h, e := newHub(Options{CanSubmit: true, Commands: func() []MenuCommand { return cmds }})
	typeIn(h, e, "/")
	view := h.View(e, 100, 30)
	out := plain(view)
	for _, want := range []string{
		"  ❯ /my-skill                        skill · Mine.",
		"    /add-dir                         command · Add a working directory",
		"    /model                           model · Set model for new sessions from this window (not\n                                     saved)\n",
		"    …long-skill-name-for-width-test  skill · Width test skill.",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("menu lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "/isolate") || strings.Contains(out, "for shortcuts") {
		t.Fatalf("menu lists sxh's own commands or keeps the footer:\n%s", out)
	}
	// Under the menu an empty row, the input between its rules, and the
	// footer's row empty.
	row := func(i int) string { return strings.TrimSpace(plain([]string{view[len(view)-i]})) }
	if tail := plain(view[len(view)-6:]); !strings.HasPrefix(row(6), "/") || row(5) != "" || !strings.HasPrefix(row(4), "─") || row(1) != "" {
		t.Fatalf("the menu is not above the input:\n%s", tail)
	}
	// Names holding the query, those it starts first; the first row
	// selected (live: `/x` lists /context, /exit, /export, /sandbox).
	h.in.Clear()
	typeIn(h, e, "/e")
	out = plain(h.View(e, 100, 30))
	if i, j := strings.Index(out, "❯ /effort"), strings.Index(out, "…long-skill-name"); i < 0 || j < i || strings.Contains(out, "/batch") || strings.Contains(out, "/add-dir") {
		t.Fatalf("/e:\n%s", out)
	}
	// More matches than rows: cut with "…" and `↓ N more`.
	many := append([]MenuCommand{}, cmds...)
	for _, n := range []string{"aa", "ab", "ac", "ad", "ae", "af", "ag", "ah", "ai", "aj", "ak", "al", "am", "an"} {
		many = append(many, MenuCommand{Name: n, Description: strings.Repeat("long words ", 12)})
	}
	g, _ := newHub(Options{CanSubmit: true, Commands: func() []MenuCommand { return many }})
	typeIn(g, e, "/")
	if out := plain(g.View(e, 100, 30)); !strings.Contains(out, "long words long w…\n") || !strings.Contains(out, "more\n\n─") {
		t.Fatalf("many:\n%s", out)
	}
	// A refused command stays typed, with Claude Code's line.
	h.in.Clear()
	typeIn(h, e, "/help")
	if m := kx(h, e, "enter"); m != nil {
		t.Fatalf("/help emitted %#v", m)
	}
	if out := plain(h.View(e, 100, 30)); !strings.Contains(out, "/help isn't available in agent view. Open a session and run it there") || h.in.Value() != "/help" {
		t.Fatalf("refusal: %q\n%s", h.in.Value(), out)
	}
	// /stop (D345-17, Claude Code 2.1.345): not in the menu, and typed
	// it starts no session: the draft stays and the hint says where to
	// run it.
	h.in.Clear()
	typeIn(h, e, "/stop")
	if m := kx(h, e, "enter"); m != nil {
		t.Fatalf("/stop emitted %#v", m)
	}
	if out := plain(h.View(e, 100, 30)); !strings.Contains(out, "/stop isn't available in agent view. Open a session and run it there") || h.in.Value() != "/stop" {
		t.Fatalf("/stop: %q\n%s", h.in.Value(), out)
	}
	// A skill: Enter completes it, Enter again dispatches it.
	h.in.Clear()
	typeIn(h, e, "/bat")
	if m := kx(h, e, "enter"); m != nil || h.in.Value() != "/batch" {
		t.Fatalf("first enter: %#v %q", m, h.in.Value())
	}
	m := kx(h, e, "enter")
	if d, ok := m.(DispatchIntent); !ok || d.Command != "batch" || d.Text != "/batch" {
		t.Fatalf("second enter: %#v", m)
	}
	// An unknown name is a task.
	typeIn(h, e, "/nothing-like-it")
	if d, ok := kx(h, e, "enter").(DispatchIntent); !ok || d.Text != "/nothing-like-it" || d.Command != "" {
		t.Fatalf("unknown name: %#v", d)
	}
	h.in.Clear()
	typeIn(h, e, "/isolate worktree")
	kx(h, e, "enter")
	if h.isolate() != "shared" || !strings.Contains(plain(h.View(e, 100, 30)), "worktree sessions need daemon support") {
		t.Fatalf("isolate without support: %+v", h.Defaults())
	}
}

// MSG-18: waiting messages are listed per sender, at most three lines
// then one line for the rest; a `!` reply asks to run the command; with
// no sender data the overview count stays.
func TestHubPeekQueuedFrom(t *testing.T) {
	h, e := newHub(Options{CanShell: true, CanSubmit: true})
	es := entries()
	es[0].QueuedMessages = 9
	h.SetOverview(es, "", t0, false)
	h.sel = es[0].SessionID
	kx(h, e, "space")
	if out := plain(h.View(e, 100, 40)); !strings.Contains(out, "queued 9 message(s)") {
		t.Fatalf("no count before the senders are read:\n%s", out)
	}
	h.SetPeek(PeekData{SessionID: es[0].SessionID, Queued: []QueuedFrom{{"@a", 4}, {"@b", 2}, {"ci", 1}, {"@d", 1}, {"@e", 1}}})
	out := plain(h.View(e, 100, 40))
	for _, want := range []string{"queued 4 · from @a", "queued 2 · from @b", "queued 1 · from ci", "queued 2 · from 2 other senders"} {
		if !strings.Contains(out, want) {
			t.Errorf("peek lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "queued 9 message(s)") || strings.Contains(out, "from @d") {
		t.Errorf("peek shows the count or a fourth sender:\n%s", out)
	}
	for _, r := range "!ls -la" {
		kx(h, e, string(r))
	}
	m, ok := kx(h, e, "enter").(ReplyIntent)
	if !ok || m.Mode != "shell" || m.Text != "ls -la" {
		t.Fatalf("! reply: %#v", m)
	}
}

// HUB-07: the failed peek shows the daemon's error code and retryable flag.
func TestHubPeekFailedCodeAndRetryable(t *testing.T) {
	h, e := newHub(Options{CanShell: true, CanSubmit: true})
	es := entries()
	h.SetOverview(es, "", t0, false)
	h.sel = "d"
	kx(h, e, "space")
	h.SetPeek(PeekData{SessionID: "d", Turn: &state.Turn{ID: "td", Status: state.TurnFailed, Error: "provider fake: rate_limit: slow down",
		Metadata: map[string]string{"error_code": "rate_limit", "error_retryable": "true"}}})
	out := plain(h.View(e, 100, 40))
	for _, want := range []string{"failed: provider fake: rate_limit: slow down", "code rate_limit · retryable"} {
		if !strings.Contains(out, want) {
			t.Errorf("peek lacks %q:\n%s", want, out)
		}
	}
	h.SetPeek(PeekData{SessionID: "d", Turn: &state.Turn{ID: "td", Status: state.TurnFailed, Error: "malformed",
		Metadata: map[string]string{"error_code": "bad_request", "error_retryable": "false"}}})
	if out := plain(h.View(e, 100, 40)); !strings.Contains(out, "code bad_request · not retryable") {
		t.Errorf("peek lacks the non-retryable code:\n%s", out)
	}
}

// HUB-22: /rename <name> in the peek reply renames at once, even while the
// session works (Claude Code runs /rename from the peek immediately).
func TestHubPeekSlashRename(t *testing.T) {
	h, e := newHub(Options{})
	h.sel = "c" // running
	kx(h, e, "space")
	typeIn(h, e, "/rename  steady name ")
	m, ok := find[RenameIntent](kx(h, e, "enter"))
	if !ok || m.SessionID != "c" || m.Name != "steady name" || m.Old != "busy" {
		t.Fatalf("/rename: %#v", m)
	}
	if h.Entry("c").Name != "steady name" {
		t.Fatalf("row name %q", h.Entry("c").Name)
	}
}

// HUB-08, HUB-12: /archive in the peek reply archives (reversible),
// while Ctrl+X twice deletes.
func TestHubPeekSlashArchiveVersusCtrlX(t *testing.T) {
	h, e := newHub(Options{})
	h.sel = "a"
	kx(h, e, "space")
	typeIn(h, e, "/archive")
	if m, ok := find[ArchiveIntent](kx(h, e, "enter")); !ok || m.SessionID != "a" {
		t.Fatalf("/archive: %#v", m)
	}
	kx(h, e, "esc")
	h.sel = "a"
	kx(h, e, "ctrl+x")
	if m, ok := find[DeleteIntent](kx(h, e, "ctrl+x")); !ok || m.SessionID != "a" {
		t.Fatalf("ctrl+x twice: %#v", m)
	}
}

// HUB-05, HUB-15: the row glyphs and their colours are Claude Code's
// agents view (2.1.336 bundle: Yr/br/hr; live captures cc-15).
func TestRowGlyphLikeClaudeCode(t *testing.T) {
	g := term.Unicode
	now := t0
	fresh := now.Add(-time.Second)
	cases := []struct {
		name     string
		e        Entry
		animate  bool
		selected bool
		motion   anim.Motion
		glyph    string
		tok      theme.Token
	}{
		{"spinning, not selected", Entry{Status: StatusRunning, LastActivityAt: fresh}, true, false, anim.MotionFull, "", theme.Subtle},
		{"spinning, selected", Entry{Status: StatusRunning, LastActivityAt: fresh}, true, true, anim.MotionFull, "", theme.Suggestion},
		{"quiet running", Entry{Status: StatusRunning}, false, true, anim.MotionFull, "✻", theme.Subtle},
		{"starting spins", Entry{Status: StatusStarting}, false, false, anim.MotionFull, "", theme.Subtle},
		{"reduced motion", Entry{Status: StatusRunning, LastActivityAt: fresh}, true, false, anim.MotionReduced, "●", theme.Subtle},
		{"needs you", Entry{Status: StatusNeedsInput, PendingApprovals: 1}, false, false, anim.MotionFull, "✻", theme.Warning},
		// A session whose turn completed is still live in sxh-daemon:
		// Claude Code's finished session with a live process (2.1.337,
		// 337b-cc-06), a steady ✻ in the success colour.
		{"done", Entry{Status: StatusIdle, TurnID: "t"}, false, false, anim.MotionFull, "✻", theme.Success},
		// Shell jobs (HUB-25): the spinner or a steady ✻ while they run,
		// ∙ once ended (no process is left): done, failed, stopped.
		{"shell job printing", Entry{Status: StatusRunning, LastActivityAt: fresh, Shell: &Shell{State: ShellRunning}}, true, false, anim.MotionFull, "", theme.Subtle},
		{"shell job quiet", Entry{Status: StatusRunning, Shell: &Shell{State: ShellRunning}}, false, false, anim.MotionFull, "✻", theme.Subtle},
		{"shell job done", Entry{Status: StatusIdle, Shell: &Shell{State: ShellDone}}, false, false, anim.MotionFull, "∙", theme.Success},
		{"shell job failed", Entry{Status: StatusFailed, Shell: &Shell{State: ShellFailed, ExitCode: 3}}, false, false, anim.MotionFull, "∙", theme.Error},
		{"shell job stopped", Entry{Status: StatusStopped, Shell: &Shell{State: ShellStopped}}, false, false, anim.MotionFull, "∙", theme.Subtle},
		// HUB-26: a stopped session is dim, also on a daemon that still
		// says idle for it (the cancelled turn tells).
		{"stopped", Entry{Status: StatusStopped, TurnID: "t"}, false, false, anim.MotionFull, "∙", theme.Subtle},
		{"stopped, older daemon", Entry{Status: StatusIdle, TurnID: "t", TurnStatus: "CANCELLED"}, false, false, anim.MotionFull, "∙", theme.Subtle},
		{"never ran", Entry{Status: StatusIdle}, false, false, anim.MotionFull, "∙", theme.Subtle},
		{"failed", Entry{Status: StatusFailed, TurnID: "t"}, false, false, anim.MotionFull, "∙", theme.Error},
		{"interrupted", Entry{Status: StatusInterrupted, TurnID: "t"}, false, false, anim.MotionFull, "∙", theme.Subtle},
		// Claude Code 2.1.337 (bundle `Zr`): a /loop session takes ✢
		// where others take ✻; a busy one still spins.
		{"loop done", Entry{Status: StatusIdle, TurnID: "t", Intent: "/loop 5m check the build"}, false, false, anim.MotionFull, "✢", theme.Success},
		{"loop quiet", Entry{Status: StatusRunning, Intent: "  /LOOP check"}, false, false, anim.MotionFull, "✢", theme.Subtle},
		{"loop needs you", Entry{Status: StatusNeedsInput, PendingApprovals: 1, Intent: "/loop x"}, false, false, anim.MotionFull, "✢", theme.Warning},
		{"loop spinning", Entry{Status: StatusRunning, LastActivityAt: fresh, Intent: "/loop x"}, true, false, anim.MotionFull, "", theme.Subtle},
		{"not a loop", Entry{Status: StatusIdle, TurnID: "t", Intent: "run /loop later"}, false, false, anim.MotionFull, "✻", theme.Success},
		// overview_working (Claude Code 2.1.351, hubstate probes): a
		// failed session whose process is live keeps ✻ in red; one that
		// failed to start has nothing left (∙).
		{"failed, live", Entry{Status: StatusFailed, TurnID: "t", working: true}, false, false, anim.MotionFull, "✻", theme.Error},
		{"failed to start", Entry{Status: StatusFailed, StartError: "exit 1 before init", working: true}, false, false, anim.MotionFull, "∙", theme.Error},
		{"working, quiet", Entry{Status: StatusWorking, TurnID: "t", working: true}, false, false, anim.MotionFull, "✻", theme.Subtle},
		{"working, busy", Entry{Status: StatusWorking, TurnID: "t", Busy: true, working: true}, true, false, anim.MotionFull, "", theme.Subtle},
		{"loop working", Entry{Status: StatusWorking, TurnID: "t", Intent: "/loop 5m x", working: true}, false, false, anim.MotionFull, "✢", theme.Subtle},
		{"done, background shell", Entry{Status: StatusIdle, TurnID: "t", BackgroundShells: 1, working: true}, true, false, anim.MotionFull, "", theme.Success},
		{"done, then Esc", Entry{Status: StatusIdle, TurnID: "t", TurnStatus: "CANCELLED", working: true}, false, false, anim.MotionFull, "✻", theme.Success},
	}
	for _, c := range cases {
		e := c.e
		glyph, tok := rowGlyph(&e, groupOf(&e), g, c.motion, now, c.animate, c.selected)
		want := c.glyph
		if want == "" {
			want = spinFrames[int(now.UnixNano()/int64(spinStep))%len(spinFrames)]
		}
		if glyph != want || tok != c.tok {
			t.Errorf("%s: %q %v, want %q %v", c.name, glyph, tok, want, c.tok)
		}
	}
	// The spinner: · ✢ * ✶ ✻ ✽ out and back, one step per 120 ms.
	var seq []string
	base := time.Unix(0, 0)
	for i := 0; i < 12; i++ {
		e := Entry{Status: StatusRunning, LastActivityAt: base}
		gl, _ := rowGlyph(&e, GroupRunning, g, anim.MotionFull, base.Add(time.Duration(i)*120*time.Millisecond), true, false)
		seq = append(seq, gl)
	}
	if got := strings.Join(seq, " "); got != "· ✢ * ✶ ✻ ✽ ✽ ✻ ✶ * ✢ ·" {
		t.Errorf("spinner cycle %q", got)
	}
}

// HUB-05: the age counts from the session's creation and freezes at its
// last activity once the turn ended (Claude Code: a finished row shows how
// long it ran).
func TestRowAgeFrozenWhenDone(t *testing.T) {
	created := t0.Add(-10 * time.Minute)
	run := Entry{Status: StatusRunning, CreatedAt: created}
	if got := rowAge(&run, GroupRunning, t0); got != "10m" {
		t.Errorf("running: %q", got)
	}
	wait := Entry{Status: StatusNeedsInput, CreatedAt: created, WaitSince: t0.Add(-time.Minute)}
	if got := rowAge(&wait, GroupNeedsYou, t0); got != "10m" {
		t.Errorf("needs you: %q", got)
	}
	done := Entry{Status: StatusIdle, TurnID: "t", CreatedAt: created, LastActivityAt: created.Add(42 * time.Second)}
	for _, now := range []time.Time{t0, t0.Add(time.Hour)} {
		if got := rowAge(&done, GroupIdle, now); got != "42s" {
			t.Errorf("done at %v: %q, want the frozen run time 42s", now, got)
		}
	}
}

// HUB-11: Ctrl+Up/Down jump between groups as Alt+Up/Down (Claude Code's
// agents:previousGroup / agents:nextGroup bind both).
func TestHubCtrlArrowsJumpGroups(t *testing.T) {
	e := env(term.Unicode)
	h := New(Options{CanSubmit: true})
	h.SetOverview(entries(), "", t0, false)
	kx(h, e, "home")
	kx(h, e, "ctrl+down")
	down := h.Selected()
	kx(h, e, "ctrl+up")
	up := h.Selected()
	g := New(Options{CanSubmit: true})
	g.SetOverview(entries(), "", t0, false)
	kx(g, e, "home")
	kx(g, e, "alt+down")
	if down != g.Selected() || !strings.HasPrefix(down, "§h:") {
		t.Fatalf("ctrl+down landed on %q, alt+down on %q", down, g.Selected())
	}
	kx(g, e, "alt+up")
	if up != g.Selected() {
		t.Fatalf("ctrl+up landed on %q, alt+up on %q", up, g.Selected())
	}
}

// HUB-12: deleting a parent session deletes its subagent tree in the
// daemon (session.delete deleted_ids); the hub drops the parent's row and
// its expanded subagent rows at once, even rows the daemon did not list,
// and removing a subagent drops its own descendants only.
func TestHubRemovedDropsSubagentRows(t *testing.T) {
	h, e := newHub(Options{})
	es := entries()
	es[2].Children, es[2].ChildrenRunning = 2, 1
	h.SetOverview(es, "", t0, false)
	h.sel = "c"
	kx(h, e, "tab")
	h.SetTree("c", state.TreeNode{SessionID: "c", Children: []state.TreeNode{
		{SessionID: "k1", Kind: "subagent", ParentSessionID: "c", Status: state.AgentRunning, Description: "scan the parser"},
		{SessionID: "k2", Kind: "subagent", ParentSessionID: "c", Status: state.AgentCompleted, Description: "write tests",
			Children: []state.TreeNode{{SessionID: "k3", Kind: "subagent", ParentSessionID: "k2", Status: state.AgentFailed, Description: "nested"}}},
	}})
	if out := plain(h.View(e, 100, 30)); !strings.Contains(out, "nested") {
		t.Fatalf("tree not shown:\n%s", out)
	}
	// Removing a subagent drops its descendants, not its siblings.
	h.Removed("k2")
	out := plain(h.View(e, 100, 30))
	if strings.Contains(out, "write tests") || strings.Contains(out, "nested") || !strings.Contains(out, "scan the parser") {
		t.Fatalf("after removing k2:\n%s", out)
	}
	// Removing the parent drops every subagent row with it.
	h.Removed("c")
	out = plain(h.View(e, 100, 30))
	for _, gone := range []string{"busy", "scan the parser"} {
		if strings.Contains(out, gone) {
			t.Errorf("%q outlived its parent:\n%s", gone, out)
		}
	}
	if _, ok := h.entries["c"]; ok {
		t.Error("entry c kept")
	}
	if _, ok := h.trees["c"]; ok || h.expanded["c"] {
		t.Error("the removed row's tree is kept")
	}
	if !strings.Contains(out, "idle one") {
		t.Fatalf("an unrelated row left:\n%s", out)
	}
}

// HUB-22: Claude Code 2.1.336 prefills the rename field with the
// session's own name (state.name) and leaves it empty for a session
// labelled from its prompt (owner capture 2026-12-05: "> ✻ ▮  sxh  11s",
// the dispatch input keeping "describe a task for a new session", footer
// "enter to save · esc to cancel"). With a daemon that reports
// name_source, a name given at creation is such a label: the field starts
// empty; a name set by a rename is the user's and prefills it.
func TestHubRenameStartsEmptyForADerivedName(t *testing.T) {
	h, e := newHub(Options{NameSource: true})
	h.sel = "c"
	kx(h, e, "ctrl+r")
	if h.mode != "rename" || h.ren.Value() != "" {
		t.Fatalf("derived name: mode %q field %q", h.mode, h.ren.Value())
	}
	lines := h.View(e, 100, 30)
	out := plain(append([]string(nil), lines...))
	// The dispatch input keeps its placeholder (sxh's words, HUB-10).
	for _, want := range []string{"enter to save · esc to cancel", "❯ describe a task"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q:\n%s", want, out)
		}
	}
	row := ""
	for i, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "Reading go.mod") {
			row = lines[i]
		}
	}
	// The name cell is the empty field: an inverse blank caret right after
	// the glyph, the activity stays.
	if !strings.HasPrefix(ansi.Strip(row), "❯ ✻  ") || strings.Contains(ansi.Strip(row), "busy") || !strings.Contains(row, "\x1b[7") {
		t.Fatalf("row while renaming: %q", row)
	}
	// Enter on the empty field saves nothing and leaves the editor.
	if m := kx(h, e, "enter"); m != nil || h.mode != "" || h.Entry("c").Name != "busy" {
		t.Fatalf("empty enter: %#v mode %q", m, h.mode)
	}
	// Typing the derived label again makes it the user's (Claude Code
	// saves any non-empty name).
	kx(h, e, "ctrl+r")
	typeIn(h, e, "busy")
	m, ok := kx(h, e, "enter").(RenameIntent)
	if !ok || m.Name != "busy" || m.Old != "busy" || m.OldSource != "" || h.Entry("c").NameSource != "user" {
		t.Fatalf("retyped label: %#v %q", m, h.Entry("c").NameSource)
	}
	// Now a user name: Ctrl+R starts from it, white space collapsed.
	kx(h, e, "ctrl+r")
	if h.ren.Value() != "busy" {
		t.Fatalf("user name not prefilled: %q", h.ren.Value())
	}
	kx(h, e, "esc")
	// A failed save puts the old name and its source back.
	h.sel = "a"
	kx(h, e, "ctrl+r")
	typeIn(h, e, "fresh")
	m = kx(h, e, "enter").(RenameIntent)
	h.RenameDone(m, errors.New("session not found"), t0.Add(time.Second))
	if a := h.Entry("a"); a.Name != "idle one" || a.NameSource != "" {
		t.Fatalf("after a failure: %q %q", a.Name, a.NameSource)
	}
	// An overview entry whose name a rename set (name_source "user").
	es := entries()
	es[0].Name, es[0].NameSource = "my  name", "user"
	h.SetOverview(es, "", t0.Add(2*time.Second), false)
	kx(h, e, "ctrl+r")
	if h.ren.Value() != "my name" {
		t.Fatalf("overview user name: %q", h.ren.Value())
	}
}

// HUB-10: the "/" menu wraps a description at spaces only, as Claude
// Code 2.1.341 does (`… before` / `auto-summarizing`).
func TestHubSlashMenuWrapsAtSpaces(t *testing.T) {
	if got := wrapSpaces("command · Set how full the context gets before auto-summarizing", 61); len(got) != 2 || got[1] != "auto-summarizing" {
		t.Fatalf("%q", got)
	}
}
