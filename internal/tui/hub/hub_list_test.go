package hub

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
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
		"f1": tea.KeyF1, "space": tea.KeySpace, "home": tea.KeyHome, "right": tea.KeyRight}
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
	if m, ok := find[AttachIntent](kx(h, e, "alt+3")); !ok || m.SessionID != "c" {
		t.Fatalf("alt+3: %#v (visible %v)", m, h.visible)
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
	if !strings.Contains(out, "▸ Running · 2 sessions hidden") || strings.Contains(out, "busy") {
		t.Fatalf("collapsed Running:\n%s", out)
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

// HUB-12: x on a header archives the whole group after a confirmation;
// the session the user came from is left out.
func TestHubArchiveGroupConfirm(t *testing.T) {
	h, e := newHub(Options{CameFrom: "c"})
	kx(h, e, "home")
	kx(h, e, "alt+down") // Running: c (came from) and e
	if m := kx(h, e, "x"); m != nil {
		t.Fatalf("x on a header acted at once: %#v", m)
	}
	out := plain(h.View(e, 100, 30))
	if !strings.Contains(out, "Archive 1 session in Running?") {
		t.Fatalf("no confirmation:\n%s", out)
	}
	if m := kx(h, e, "n"); m != nil {
		t.Fatalf("n confirmed: %#v", m)
	}
	kx(h, e, "x")
	m, ok := kx(h, e, "enter").(ArchiveManyIntent)
	if !ok || len(m.SessionIDs) != 1 || m.SessionIDs[0] != "e" || m.Label != "Running" {
		t.Fatalf("enter: %#v", m)
	}
}

// HUB-03, HUB-11: Alt+p pins (the Pinned group comes first), Shift+↑/↓
// reorder inside a group, and the choices go to the app to store.
func TestHubPinAndReorder(t *testing.T) {
	h, e := newHub(Options{})
	kx(h, e, "home")
	kx(h, e, "end") // a (idle)
	p, ok := find[PrefsIntent](kx(h, e, "alt+p"))
	if !ok || len(p.Prefs.Pinned) != 1 || p.Prefs.Pinned[0] != "a" {
		t.Fatalf("alt+p: %#v", p)
	}
	out := plain(h.View(e, 100, 30))
	if i, j := strings.Index(out, "Pinned (1)"), strings.Index(out, "Needs you"); i < 0 || i > j {
		t.Fatalf("Pinned is not first:\n%s", out)
	}
	if strings.Count(out, "○ idle one") != 1 {
		t.Fatalf("a pinned row is listed twice:\n%s", out)
	}
	// Needs you: d (2h) then b (1m); Shift+↓ on d swaps them.
	h.sel = "d"
	p, ok = find[PrefsIntent](kx(h, e, "shift+down"))
	if !ok || strings.Join(p.Prefs.Order["needs-you"], ",") != "b,d" {
		t.Fatalf("shift+down: %#v", p)
	}
	out = plain(h.View(e, 100, 30))
	if strings.Index(out, "wants approval") > strings.Index(out, "broke") {
		t.Fatalf("order not applied:\n%s", out)
	}
	// The stored prefs come back: a new hub shows the same order and pin.
	h2 := New(Options{Prefs: p.Prefs})
	h2.SetOverview(entries(), "", t0, false)
	if out2 := plain(h2.View(e, 100, 30)); !strings.Contains(out2, "Pinned (1)") || strings.Index(out2, "wants approval") > strings.Index(out2, "broke") {
		t.Fatalf("prefs not restored:\n%s", out2)
	}
}

// HUB-03: a failure looked at moves to Failed and stays there; a newer
// failure of the same session needs you again.
func TestHubSeenFailure(t *testing.T) {
	h, e := newHub(Options{})
	h.sel = "d"
	if _, ok := find[PrefsIntent](kx(h, e, "space")); !ok {
		t.Fatal("peeking a failure did not store the seen marker")
	}
	if g := h.groupOf(h.Entry("d")); g != GroupFailed {
		t.Fatalf("seen failure in %v", g)
	}
	es := entries()
	es[3].UpdatedAt, es[3].LastActivityAt = t0, t0 // failed again
	h.SetOverview(es, "", t0.Add(time.Second), false)
	if g := h.groupOf(h.Entry("d")); g != GroupNeedsYou {
		t.Fatalf("a new failure in %v", g)
	}
}

// HUB-11: Alt+r renames in place; Esc cancels.
func TestHubRenameInPlace(t *testing.T) {
	h, e := newHub(Options{})
	h.sel = "c"
	kx(h, e, "alt+r")
	out := plain(h.View(e, 100, 30))
	if !strings.Contains(out, "enter to save · esc to cancel") {
		t.Fatalf("rename row:\n%s", out)
	}
	if _, y, ok := h.Cursor(e, 100, 30); !ok || !strings.Contains(strings.Split(out, "\n")[y], "busy") {
		t.Fatalf("cursor not on the renamed row (%d):\n%s", y, out)
	}
	for range "busy" {
		kx(h, e, "backspace")
	}
	h.ren.SetValue("") // backspace is not in kx's table: clear directly
	typeIn(h, e, "tests x")
	m, ok := kx(h, e, "enter").(RenameIntent)
	if !ok || m.SessionID != "c" || m.Name != "tests x" {
		t.Fatalf("enter: %#v", m)
	}
	if h.Entry("c").Name != "tests x" {
		t.Fatal("the row does not show the new title")
	}
	kx(h, e, "alt+r")
	typeIn(h, e, "zzz")
	if m := kx(h, e, "esc"); m != nil || h.Entry("c").Name != "tests x" {
		t.Fatalf("esc: %#v %q", m, h.Entry("c").Name)
	}
}

// HUB-11: Ctrl+f filters with tokens; Esc clears.
func TestHubFind(t *testing.T) {
	h, e := newHub(Options{})
	es := entries()
	es[0].WorkspacePath, es[2].WorkspacePath = "/src/web", "/src/api"
	es[0].Metadata = map[string]string{"team": "frontend"}
	h.SetOverview(es, "", t0, false)
	kx(h, e, "ctrl+f")
	typeIn(h, e, "state:running")
	out := plain(h.View(e, 100, 30))
	if !strings.Contains(out, "busy") || !strings.Contains(out, "queued") || strings.Contains(out, "idle one") || !strings.Contains(out, "2 of 5") {
		t.Fatalf("state:running:\n%s", out)
	}
	if _, y, ok := h.Cursor(e, 100, 30); !ok || !strings.Contains(strings.Split(out, "\n")[y], "filter") {
		t.Fatalf("cursor not on the filter (%d):\n%s", y, out)
	}
	kx(h, e, "enter") // keep the filter, back to the list
	if !strings.Contains(plain(h.View(e, 100, 30)), "ctrl+f to edit") {
		t.Fatal("kept filter line missing")
	}
	for q, want := range map[string]string{"ws:web": "idle one", "name:broke": "broke", "tag:front": "idle one", "approval": "wants approval"} {
		h.setFilter(q)
		if out := plain(h.View(e, 100, 30)); !strings.Contains(out, want) || !strings.Contains(out, "1 of 5") {
			t.Errorf("%s:\n%s", q, out)
		}
	}
	h.setFilter("name:nothing")
	if out := plain(h.View(e, 100, 30)); !strings.Contains(out, "no session matches the filter") {
		t.Fatalf("no match:\n%s", out)
	}
	kx(h, e, "esc")
	if out := plain(h.View(e, 100, 30)); strings.Contains(out, "filter") || !strings.Contains(out, "idle one") {
		t.Fatalf("esc did not clear:\n%s", out)
	}
}

// HUB-11: Alt+g switches to one group per workspace.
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
	if i, j := strings.Index(out, "/src/web (1)"), strings.Index(out, "/src/api (4)"); i < 0 || j < 0 || i > j {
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

// HUB-11: ? and F1 list the keys; Ctrl+s, Alt+a, Ctrl+l and Ctrl+q.
func TestHubHelpAndOverlays(t *testing.T) {
	h, e := newHub(Options{})
	kx(h, e, "?")
	out := plain(h.View(e, 100, 40))
	for _, want := range []string{"Agent hub keys", "alt+p", "Pin or unpin the session", "ctrl+f", "shift+up"} {
		if !strings.Contains(out, want) {
			t.Errorf("help lacks %q:\n%s", want, out)
		}
	}
	kx(h, e, "x") // any key closes
	if strings.Contains(plain(h.View(e, 100, 40)), "Agent hub keys") {
		t.Fatal("help stayed open")
	}
	kx(h, e, "f1")
	if !strings.Contains(plain(h.View(e, 100, 40)), "Agent hub keys") {
		t.Fatal("f1 did not open help")
	}
	kx(h, e, "esc")
	typeIn(h, e, "why?")
	if h.Input() != "why?" {
		t.Fatalf("? while typing: %q", h.Input())
	}
	h.in.Clear()
	if _, ok := kx(h, e, "ctrl+s").(SessionsIntent); !ok {
		t.Fatal("ctrl+s")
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
	ap := state.Approval{ID: "ap", SessionID: "b", Tool: "execute_shell", State: state.ApprovalPending,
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
	for _, want := range []string{"$0.42", "10k tok", "/src/api", "busy ● 2", "shared"} {
		if !strings.Contains(out, want) {
			t.Errorf("160 columns lack %q:\n%s", want, out)
		}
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
	kx(h, e, "down")  // isolation
	kx(h, e, "right") // worktree
	kx(h, e, "down")  // workspace
	kx(h, e, "right") // /src/api
	kx(h, e, "enter")
	d := h.Defaults()
	if d.Model != "big" || d.Effort != "medium" || d.Mode != "plan" || d.Isolate != "worktree" || d.Workspace != "/src/api" {
		t.Fatalf("defaults %+v", d)
	}
	if out := plain(h.View(e, 100, 30)); !strings.Contains(out, "new: big · effort medium · plan · /src/api · new worktree") {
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

// HUB-10: "/" lists the hub commands; without worktree support /isolate
// worktree is refused.
func TestHubSlashMenu(t *testing.T) {
	h, e := newHub(Options{})
	typeIn(h, e, "/")
	out := plain(h.View(e, 100, 30))
	for _, want := range []string{"/model", "/effort", "/mode", "/isolate", "/new"} {
		if !strings.Contains(out, want) {
			t.Fatalf("menu lacks %s:\n%s", want, out)
		}
	}
	h.in.Clear()
	typeIn(h, e, "/isolate worktree")
	kx(h, e, "enter")
	if h.Defaults().Isolate != "shared" || !strings.Contains(plain(h.View(e, 100, 30)), "worktree sessions need daemon support") {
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
