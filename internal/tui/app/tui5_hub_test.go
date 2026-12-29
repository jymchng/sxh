package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/hub"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// Agent hub behaviour (HUB-*), driven through the app with a FakeLink.

func hubFixture(t *testing.T, features ...string) *fixture {
	t.Helper()
	f := tui5Fixture(t, features...)
	f.route(router{
		"session.overview":   okv(map[string]any{"sessions": hubEntries()}),
		"turn.steer":         okv(map[string]any{"ok": true}),
		"session.archive":    okv(map[string]any{"id": "ses-4", "status": "ARCHIVED"}),
		"session.delete":     okv(map[string]any{"deleted": true}),
		"permission.approve": okv(map[string]any{"id": "ap-9", "state": "APPROVED"}),
	})
	f.link.AttachFn = func(id string, role daemonlink.Role) (state.Snapshot, error) { return peekSnapshot(id), nil }
	f.link.Snap.Cursor = 1000
	return f
}

func (f *fixture) hub() *hub.Hub {
	f.t.Helper()
	h := f.m.hub()
	if h == nil {
		f.t.Fatalf("the hub is not open:\n%s", f.screen())
	}
	return h
}

// selectRow moves the hub selection to a session.
func (f *fixture) selectRow(id string) {
	f.t.Helper()
	f.key("home")
	for i := 0; i < 10 && f.hub().Selected() != id; i++ {
		f.key("down")
	}
	if f.hub().Selected() != id {
		f.t.Fatalf("could not select %s", id)
	}
}

// HUB-01: one ← on an empty prompt opens the hub (Claude Code 2.1.341).
func TestTUI5HubOpenLeftAndLeave(t *testing.T) {
	f := hubFixture(t)
	f.key("left")
	f.hub()
	f.advance(0)
	f.has("Needs input", "refactor parser", "docs sweep", "New sessions: ")
	if len(f.link.CallsTo("session.overview")) == 0 {
		t.Fatal("no overview poll")
	}
	// Polling continues every 2 s while the hub is open.
	n := len(f.link.CallsTo("session.overview"))
	f.advance(2100 * time.Millisecond)
	if len(f.link.CallsTo("session.overview")) <= n {
		t.Fatal("the hub did not poll again")
	}
	f.key("esc")
	if f.m.hub() != nil {
		t.Fatal("esc did not leave the hub")
	}
	// ← with text in the composer moves the cursor and never opens the hub.
	f.typeText("abc")
	f.key("left")
	f.key("left")
	if f.m.hub() != nil {
		t.Fatal("← in text opened the hub")
	}
}

func TestTUI5HubCommandAndCounts(t *testing.T) {
	f := hubFixture(t)
	f.typeText("/hub")
	f.key("enter")
	f.advance(0)
	nu, run, done := f.hub().Counts()
	if nu != 1 || run != 1 || done != 2 {
		t.Fatalf("counts %d %d %d", nu, run, done)
	}
	if f.hub().Title() != "1 awaiting input · sxh agents" {
		t.Fatalf("title %q", f.hub().Title())
	}
	// The subagent entry is not listed on its own.
	f.lacks("explore child")
}

func TestTUI5HubDispatch(t *testing.T) {
	f := hubFixture(t)
	f.m.openHub(false)
	f.advance(0)
	f.typeText("fi")
	f.key("enter")
	f.has("Too short. Describe the task")
	f.typeText("x the flaky parser test")
	f.key("enter")
	cs := f.link.CallsTo("session.create")
	if len(cs) != 1 || cs[0].Args[0] != "fix the flaky parser test" {
		t.Fatalf("session.create %+v", cs)
	}
	sub := f.link.CallsTo("turn.submit")
	if len(sub) != 1 || sub[0].Args[1] != "fix the flaky parser test" {
		t.Fatalf("turn.submit %+v", sub)
	}
	if f.m.s.ID() != "ses-1" {
		t.Fatal("enter dispatch attached")
	}
	marked := false
	for _, c := range f.link.CallsTo("session.update") {
		marked = marked || strings.Contains(fmt.Sprint(c.Args), "started_from:agents_view")
	}
	if !marked || state.HeaderMark(state.SessionInfo{Metadata: map[string]string{"started_from": "agents_view"}}) != "@sxh" || state.HeaderMark(state.SessionInfo{}) != "" {
		t.Fatalf("the session is not marked as started here: %+v", f.link.CallsTo("session.update"))
	}
	f.has("fix the flaky parser test", "starting")
	// Multi-line text (Alt+Enter and Ctrl+J are newlines, as in the
	// conversation); Ctrl+Enter dispatches it and attaches.
	f.typeText("write the changelog")
	f.key("alt+enter")
	f.typeText("for 0.2")
	f.key("ctrl+j")
	f.typeText("and tag it")
	if len(f.link.CallsTo("session.create")) != 1 || f.m.hub() == nil {
		t.Fatal("a newline key dispatched")
	}
	f.has("write the changelog", "for 0.2", "and tag it")
	f.key("ctrl+enter")
	if len(f.link.CallsTo("session.create")) != 2 || f.m.hub() != nil {
		t.Fatalf("ctrl+enter did not dispatch and attach (hub open: %v)", f.m.hub() != nil)
	}
	if sub := f.link.CallsTo("turn.submit"); len(sub) != 2 || sub[1].Args[1] != "write the changelog\nfor 0.2\nand tag it" {
		t.Fatalf("turn.submit %+v", sub)
	}
}

func TestTUI5HubAttachKeepsDraft(t *testing.T) {
	f := hubFixture(t)
	f.typeText("half-written prompt")
	f.m.openHub(false)
	f.advance(0)
	f.selectRow("ses-3")
	f.key("enter")
	if f.m.s.ID() != "ses-3" || f.m.hub() != nil {
		t.Fatalf("enter did not attach: %s", f.m.s.ID())
	}
	if d := f.link.CallsTo("session.detach"); len(d) != 1 || d[0].Args[0] != "ses-1" {
		t.Fatalf("detach %+v", d)
	}
	if f.m.comp.Value() != "" {
		t.Fatalf("draft leaked into another session: %q", f.m.comp.Value())
	}
	f.m.openHub(false)
	f.advance(0)
	f.selectRow("ses-1")
	f.key("right")
	if f.m.s.ID() != "ses-1" || f.m.comp.Value() != "half-written prompt" {
		t.Fatalf("return lost the draft: %s %q", f.m.s.ID(), f.m.comp.Value())
	}
}

func TestTUI5HubPeekDecide(t *testing.T) {
	f := hubFixture(t)
	f.m.openHub(false)
	f.advance(0)
	f.selectRow("ses-2")
	f.key("space")
	f.has("approve Bash:", "go test ./parser/...", "a approve")
	if d := f.link.CallsTo("session.detach"); len(d) != 1 || d[0].Args[0] != "ses-2" {
		t.Fatalf("peek observer not detached: %+v", d)
	}
	f.key("a")
	// TUI-3's decision path: attach as approver, approve, detach.
	if p := f.lastCall("permission.approve"); p["approval_id"] != "ap-9" {
		t.Fatalf("approve %+v", p)
	}
	approver := false
	for _, a := range f.link.CallsTo("session.attach") {
		approver = approver || (a.Args[0] == "ses-2" && a.Args[1] == daemonlink.RoleApprover)
	}
	if !approver {
		t.Fatalf("no approver attachment: %+v", f.link.CallsTo("session.attach"))
	}
	f.has("approved")
	// A reply never decides an approval.
	f.typeText("looks fine")
	f.key("enter")
	f.has("a reply never decides an approval")
	f.key("esc") // Claude Code: Esc closes the peek, a typed reply or not
	if f.hub() == nil {
		t.Fatal("esc left the hub")
	}
	if f.hub().PeekOpen() != "" {
		t.Fatal("esc did not close the peek")
	}
}

func TestTUI5HubPeekReplySteers(t *testing.T) {
	f := hubFixture(t)
	f.m.openHub(false)
	f.advance(0)
	f.selectRow("ses-3")
	f.key("space")
	f.typeText("also update the index page")
	f.key("enter")
	p := f.lastCall("turn.steer")
	if p["session_id"] != "ses-3" || p["turn_id"] != "t-3" || p["input"] != "also update the index page" {
		t.Fatalf("turn.steer %+v", p)
	}
	// sxh-daemon authorizes by attachment: the hub attaches as controller.
	controller := false
	for _, a := range f.link.CallsTo("session.attach") {
		controller = controller || (a.Args[0] == "ses-3" && a.Args[1] == daemonlink.RoleController)
	}
	if !controller {
		t.Fatalf("no controller attachment: %+v", f.link.CallsTo("session.attach"))
	}
	f.has("the agent reads it at its next step")
	// An idle session gets a new turn.
	f.key("esc")
	f.selectRow("ses-1")
	f.key("space")
	f.typeText("and the README")
	f.key("enter")
	if sub := f.link.CallsTo("turn.submit"); len(sub) != 1 || sub[0].Args[0] != "ses-1" {
		t.Fatalf("submit %+v", sub)
	}
}

func TestTUI5HubStopThenArchive(t *testing.T) {
	f := hubFixture(t)
	f.m.openHub(false)
	f.advance(0)
	f.selectRow("ses-3")
	f.key("ctrl+x")
	if c := f.link.CallsTo("turn.cancel"); len(c) != 1 || c[0].Args[0] != "ses-3" || c[0].Args[1] != "t-3" {
		t.Fatalf("cancel %+v", c)
	}
	f.key("ctrl+x")
	// The second press deletes it for good, as Claude Code: sxh-daemon
	// deletes archived sessions only, so archive, then delete.
	if p := f.lastCall("session.archive"); p["session_id"] != "ses-3" {
		t.Fatalf("archive %+v", p)
	}
	if p := f.lastCall("session.delete"); p["session_id"] != "ses-3" {
		t.Fatalf("delete %+v", p)
	}
	// The attached session is never deleted from the hub.
	f.selectRow("ses-1")
	f.key("ctrl+x")
	f.key("ctrl+x")
	if len(f.link.CallsTo("session.archive")) != 1 || len(f.link.CallsTo("session.delete")) != 1 {
		t.Fatal("deleted the attached session")
	}
	f.has("cannot remove the session you are attached to")
}

// HUB-23: the peeked row is removed (Ctrl+X twice inside the peek): the
// selection and the peek move to the row that took its place, and that
// row's peek is loaded (Claude Code 2.1.337, capture 337-cc-peek-removed).
func TestTUI5HubPeekFollowsRemoval(t *testing.T) {
	f := hubFixture(t)
	var peeked []string
	f.link.AttachFn = func(id string, role daemonlink.Role) (state.Snapshot, error) {
		if role == daemonlink.RoleObserver {
			peeked = append(peeked, id)
		}
		return peekSnapshot(id), nil
	}
	gone := hubRemoval(f) // Working: lint pass (ses-6), docs sweep (ses-3)
	f.selectRow("ses-6")
	f.key("space")
	if f.hub().PeekOpen() != "ses-6" {
		t.Fatalf("peek %q", f.hub().PeekOpen())
	}
	f.key("ctrl+x")
	f.has("ctrl+x to confirm")
	f.key("ctrl+x")
	gone("ses-6")
	f.advance(0)
	f.advance(100 * time.Millisecond) // a frame between two overviews
	if got := f.hub().Selected(); got != "ses-3" {
		t.Fatalf("after the removal the selection is %q, want ses-3 (the row below)", got)
	}
	if got := f.hub().PeekOpen(); got != "ses-3" {
		t.Fatalf("the peek did not follow: %q", got)
	}
	f.has("│ docs sweep", "enter to open · space to close")
	if len(peeked) == 0 || peeked[len(peeked)-1] != "ses-3" {
		t.Fatalf("the peek of the new row was not loaded: %v", peeked)
	}
}

func TestTUI5HubClosedGates(t *testing.T) {
	// No overview: session.list + pending approvals, still polling.
	f := tui5Fixture(t, "subagents")
	delete(f.m.o.Caps.Methods, "session.archive")
	delete(f.m.o.Caps.Methods, "session.delete")
	f.link.List = []state.SessionInfo{
		{ID: "ses-1", Name: "calc-mod", Status: "ACTIVE", UpdatedAt: fixedNow},
		{ID: "ses-7", Name: "other work", Status: "ACTIVE", UpdatedAt: fixedNow.Add(-time.Hour)},
	}
	f.route(router{"permission.list": okv(map[string]any{"approvals": []any{map[string]any{"id": "ap-1", "session_id": "ses-7", "tool": "Bash", "state": "PENDING"}}})})
	f.m.openHub(false)
	f.advance(0)
	if len(f.link.CallsTo("session.list")) == 0 || len(f.link.CallsTo("session.overview")) != 0 {
		t.Fatalf("fallback not used: %+v", f.link.Calls())
	}
	// sxh-daemon parses the state before upper-casing it: "pending" is -32602.
	if p := f.lastCall("permission.list"); p["state"] != "PENDING" {
		t.Fatalf("permission.list %+v", p)
	}
	f.has("other work", "Needs input")
	// Fork and archive are gated.
	f.selectRow("ses-7")
	f.key("alt+f")
	f.has("forking needs daemon fork support")
	f.key("ctrl+x")
	f.key("ctrl+x")
	f.has("removing needs daemon support (session.delete)")
	if len(f.link.CallsTo("session.archive"))+len(f.link.CallsTo("session.delete")) != 0 {
		t.Fatal("archive or delete called with the gate closed")
	}
}

func TestTUI5HubRootCtrlC(t *testing.T) {
	f := hubFixture(t)
	f.m.o.Hub = true
	f.m.openHub(true)
	f.advance(0)
	f.has("? for shortcuts")
	f.typeText("draft task")
	f.key("ctrl+c")
	if f.hub() == nil || strings.Contains(f.screen(), "draft task") {
		t.Fatal("ctrl+c did not clear the hub input")
	}
	f.key("ctrl+c")
	f.has("Press Ctrl-C again to exit")
	f.key("ctrl+c")
	if !f.m.quiting {
		t.Fatal("double ctrl+c did not quit")
	}
}

func TestTUI5HubReducedMotionAndASCII(t *testing.T) {
	f := hubFixture(t)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	f.m.openHub(false)
	f.advance(0)
	// Claude Code's agents-view spinner (· ✢ * ✶ ✻ ✽ and back, 120 ms).
	f.has("· docs sweep")
	f.advance(120 * time.Millisecond)
	f.has("✢ docs sweep")
	g := hubFixture(t)
	g.m.o.Motion = anim.MotionReduced
	g.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	g.m.openHub(false)
	g.advance(0)
	g.has("● docs sweep")
	g.advance(120 * time.Millisecond)
	g.has("● docs sweep")
}

// TestTUI5HubPeekChildApproval: a root row whose subagent waits for an
// approval (HUB-13) peeks the child's request (session.tree, then
// permission.list for the child) and decides it against the child.
func TestTUI5HubPeekChildApproval(t *testing.T) {
	f := hubFixture(t)
	entries := hubEntries()
	entries[2]["children_needing_input"] = 1 // docs sweep's child waits
	in := map[string]any{"command": "rm -rf build/"}
	f.route(router{
		"session.overview": okv(map[string]any{"sessions": entries}),
		"session.tree": okv(map[string]any{"root": map[string]any{"session_id": "ses-3", "children": []any{
			map[string]any{"session_id": "ses-3c", "kind": "subagent", "description": "Clean the build tree", "subagent_type": "general-purpose", "pending_approvals": 1},
		}}}),
		"permission.list": func(p map[string]any) (any, error) {
			if p["session_id"] != "ses-3c" || p["state"] != "PENDING" {
				t.Errorf("permission.list %+v", p)
			}
			return map[string]any{"approvals": []any{map[string]any{"id": "ap-c3", "turn_id": "kt", "tool": "Bash", "state": "PENDING", "input": in}}}, nil
		},
		"permission.approve": okv(map[string]any{"id": "ap-c3", "state": "APPROVED"}),
	})
	f.m.openHub(false)
	f.advance(0)
	f.has("from a subagent")
	f.selectRow("ses-3")
	f.key("space")
	f.has("approve Bash:", "rm -rf build/", "from Clean the build tree", "a approve")
	f.key("a")
	if p := f.lastCall("permission.approve"); p["approval_id"] != "ap-c3" {
		t.Fatalf("approve %+v", p)
	}
	// The decision is made on the child: TUI-3's path attaches to it as approver.
	child := false
	for _, a := range f.link.CallsTo("session.attach") {
		child = child || (a.Args[0] == "ses-3c" && a.Args[1] == daemonlink.RoleApprover)
	}
	if !child {
		t.Fatalf("no approver attachment on the child: %+v", f.link.CallsTo("session.attach"))
	}
	f.has("approved")

	// Without session.tree the peek shows the root's own state only.
	f2 := hubFixture(t, "session_overview")
	delete(f2.m.o.Caps.Methods, "session.tree")
	f2.route(router{"session.overview": okv(map[string]any{"sessions": entries})})
	f2.m.openHub(false)
	f2.advance(0)
	f2.selectRow("ses-3")
	f2.key("space")
	if len(f2.link.CallsTo("session.tree")) != 0 {
		t.Fatal("session.tree called with the gate closed")
	}
	f2.has("Editing docs/protocol.md")
}

// SHELL-1 launch environment: a session dispatched from the hub gets the
// launcher's allow-listed environment before its first turn (as the
// launcher's own session does); without a launch environment (an
// observer, --no-shell-env) nothing is sent.
func TestTUI5HubDispatchSendsLaunchEnv(t *testing.T) {
	f := hubFixture(t)
	f.m.o.Caps.Features["shell_launch_env"] = true
	f.m.o.Caps.Methods["session.env.set"] = true
	f.m.o.LaunchEnviron = []string{"VIRTUAL_ENV=/venv/a", "LD_PRELOAD=/x.so", "PATH=/venv/a/bin:/usr/bin"}
	f.route(router{
		"session.overview": okv(map[string]any{"sessions": hubEntries()}),
		"shell.status":     okv(map[string]any{"env_allow": []string{"PATH", "VIRTUAL_ENV"}}),
		"session.env.set":  okv(map[string]any{"session_id": "ses-fake"}),
		"session.attach":   okv(map[string]any{}),
	})
	f.m.openHub(false)
	f.advance(0)
	f.typeText("fix the flaky parser test")
	f.key("enter")
	p := f.lastCall("session.env.set")
	env, _ := p["env"].(map[string]string)
	if p["session_id"] != "ses-fake" || env["VIRTUAL_ENV"] != "/venv/a" || env["PATH"] != "/venv/a/bin:/usr/bin" || len(env) != 2 {
		t.Fatalf("session.env.set %+v", p)
	}
	calls := f.link.Calls()
	envAt, submitAt := -1, -1
	for i, c := range calls {
		switch c.Method {
		case "session.env.set":
			envAt = i
		case "turn.submit":
			submitAt = i
		}
	}
	if envAt < 0 || submitAt < envAt {
		t.Fatalf("env set at %d, first turn at %d", envAt, submitAt)
	}

	g := hubFixture(t)
	g.m.o.Caps.Features["shell_launch_env"] = true
	g.m.o.Caps.Methods["session.env.set"] = true
	g.m.openHub(false)
	g.advance(0)
	g.typeText("fix the flaky parser test")
	g.key("enter")
	if n := len(g.link.CallsTo("session.env.set")); n != 0 || len(g.link.CallsTo("turn.submit")) != 1 {
		t.Fatalf("no launch environment: %d env calls", n)
	}
}

// HUB-12: Alt+Shift+x asks, then terminates the session for good
// (session.terminate); without the daemon feature it says so.
func TestTUI5HubTerminateAfterConfirmation(t *testing.T) {
	f := hubFixture(t)
	f.m.o.Caps.Methods["session.terminate"] = true
	f.route(router{
		"session.overview":  okv(map[string]any{"sessions": hubEntries()}),
		"session.terminate": okv(map[string]any{"session_id": "ses-3", "terminated": true, "children": []any{"ses-9"}}),
	})
	f.m.openHub(false)
	f.advance(0)
	f.selectRow("ses-3")
	f.key("alt+shift+x")
	f.has("Terminate", "enter or y to terminate")
	if len(f.link.CallsTo("session.terminate")) != 0 {
		t.Fatal("terminated before the confirmation")
	}
	f.key("y")
	if p := f.lastCall("session.terminate"); p["session_id"] != "ses-3" {
		t.Fatalf("terminate %+v", p)
	}
	f.has("and 1 subagent")
	// Esc cancels the question.
	f.key("alt+shift+x")
	f.key("esc")
	if n := len(f.link.CallsTo("session.terminate")); n != 1 {
		t.Fatalf("esc still terminated (%d calls)", n)
	}
	// Without the daemon method the key is refused with the reason.
	delete(f.m.o.Caps.Methods, "session.terminate")
	f.key("alt+shift+x")
	f.key("y")
	f.has("terminating needs daemon support (session_terminate)")
}

// HUB-12: sxh-daemon deletes a parent session with its subagent tree
// (session.delete deleted_ids, feature session_delete_tree); the hub
// drops the row and its Tab-expanded subagent rows at once. An older
// daemon answers without the list: the removed row still leaves.
func TestTUI5HubDeleteDropsSubagentRows(t *testing.T) {
	f := hubFixture(t)
	f.route(router{
		"session.overview": okv(map[string]any{"sessions": hubEntries()}),
		"turn.cancel":      okv(map[string]any{"ok": true}),
		"session.archive":  okv(map[string]any{"id": "ses-3", "status": "ARCHIVED"}),
		"session.delete":   okv(map[string]any{"deleted": true, "deleted_ids": []string{"ses-3", "ses-3c"}}),
		"session.tree": okv(map[string]any{"root": map[string]any{"session_id": "ses-3", "children": []any{
			map[string]any{"session_id": "ses-3c", "kind": "subagent", "parent_session_id": "ses-3", "description": "Clean the build tree", "subagent_type": "general-purpose", "status": "running"},
		}}}),
	})
	f.m.openHub(false)
	f.advance(0)
	f.selectRow("ses-3")
	f.key("tab")
	f.has("Clean the build tree")
	if sel := f.hub().Selected(); sel != "ses-3" {
		t.Fatalf("selection after tab: %q", sel)
	}
	f.key("ctrl+x")
	f.key("ctrl+x")
	if p := f.lastCall("session.delete"); p["session_id"] != "ses-3" {
		t.Fatalf("delete %+v", p)
	}
	if f.hub().Entry("ses-3") != nil {
		t.Error("the parent row outlived the delete")
	}
	if out := f.screen(); strings.Contains(out, "Clean the build tree") || strings.Contains(out, "docs sweep") {
		t.Errorf("rows outlived the delete:\n%s", out)
	}
	if f.hub().Entry("ses-4") == nil {
		t.Fatal("an unrelated row left")
	}

	f.route(router{
		"session.overview": okv(map[string]any{"sessions": hubEntries()}),
		"session.archive":  okv(map[string]any{"id": "ses-4", "status": "ARCHIVED"}),
		"session.delete":   okv(map[string]any{"deleted": true}),
	})
	f.selectRow("ses-4")
	f.key("ctrl+x")
	f.key("ctrl+x")
	if f.hub().Entry("ses-4") != nil || f.hub().Entry("ses-2") == nil {
		t.Fatal("older daemon: the removed row is kept or another row left")
	}
}

// TestHubRoundTripKeepsCaretPastesAndScroll (SESS-21): a hub round trip
// gives the session back its draft with the caret where the user left
// it and its collapsed paste, and the parked transcript (scroll position
// and expansions) rather than a rebuilt one.
func TestHubRoundTripKeepsCaretPastesAndScroll(t *testing.T) {
	f := hubFixture(t)
	f.typeText("see ")
	long := strings.Repeat("pasted line\n", 40)
	f.paste(long)
	f.typeText(" now")
	f.key("left")
	f.key("left")
	value, caret := f.m.comp.Value(), f.m.comp.Cursor()
	if !strings.Contains(f.m.comp.Expanded(), "pasted line") || strings.Contains(value, "pasted line\npasted line") {
		t.Fatalf("the paste was not collapsed: %q", value)
	}
	tr := f.m.tr
	f.m.openHub(false)
	f.advance(0)
	f.selectRow("ses-3")
	f.key("enter")
	if f.m.s.ID() != "ses-3" || f.m.comp.Value() != "" {
		t.Fatalf("switch: %s %q", f.m.s.ID(), f.m.comp.Value())
	}
	f.m.openHub(false)
	f.advance(0)
	f.selectRow("ses-1")
	f.key("right")
	if f.m.s.ID() != "ses-1" {
		t.Fatalf("not back: %s", f.m.s.ID())
	}
	if got := f.m.comp.Value(); got != value {
		t.Fatalf("draft %q, want %q", got, value)
	}
	if got := f.m.comp.Cursor(); got != caret {
		t.Fatalf("caret %d, want %d", got, caret)
	}
	if !strings.Contains(f.m.comp.Expanded(), long) {
		t.Fatalf("the collapsed paste was lost: %q", f.m.comp.Expanded())
	}
	if f.m.tr != tr {
		t.Fatal("the transcript (scroll, expansions) was rebuilt instead of restored")
	}
}

// HUB-26 (hubstate): on a daemon with overview_working, Ctrl+X on a
// working row sends turn.cancel {stop}, so the row reads stopped, where
// Esc in a conversation leaves the session as it was (Claude Code
// 2.1.351).
func TestHubStopMarksTheTurnStopped(t *testing.T) {
	f := hubFixture(t)
	f.m.o.Caps.Features["overview_working"] = true
	f.m.openHub(false)
	f.advance(0)
	f.selectRow("ses-3")
	f.key("ctrl+x")
	c := f.link.CallsTo("turn.cancel")
	if len(c) != 1 || c[0].Args[0] != "ses-3" || c[0].Args[1] != "t-3" || len(c[0].Args) < 3 || c[0].Args[2] != "stop" {
		t.Fatalf("cancel %+v", c)
	}
}

// OWN-122: Ctrl+C twice in a session that moved to the background (the
// agents view was opened from it, then left with Esc) does not leave in
// Claude Code 2.1.358: the agents view opens on the session's row with
// `session still running · ctrl+x to stop · enter to return · ? for
// shortcuts` (live, captures cc-2.1.358/exit-running). sxh left at
// once. Ctrl+C twice in the view leaves; a session that never moved
// leaves as before.
func TestCtrlCTwiceInAMovedSessionShowsItStillRunning(t *testing.T) {
	f := hubFixture(t)

	// A session nothing was asked in is no background job.
	f.key("left")
	f.hub()
	f.key("esc")
	f.key("ctrl+c")
	f.advance(100 * time.Millisecond)
	f.key("ctrl+c")
	if !f.m.quiting {
		t.Fatal("ctrl+c twice in an empty session did not exit")
	}

	f = hubFixture(t)
	user := f.ev("message.created", map[string]any{"item_id": "it-u", "turn_id": "turn-1", "type": state.ItemUser})
	user.Item = item("it-u", "turn-1", state.ItemUser, 1, map[string]any{"text": "go"})
	f.emit(user)
	f.key("left")
	f.hub()
	f.advance(0)
	f.has("Your session moved to the background")
	f.key("esc")
	if f.m.hub() != nil {
		t.Fatal("esc did not leave the hub")
	}
	f.key("ctrl+c")
	f.has("ctrl+c again to exit")
	f.advance(100 * time.Millisecond)
	f.key("ctrl+c")
	if f.m.quiting {
		t.Fatal("ctrl+c twice left a session that moved to the background")
	}
	h := f.hub()
	f.advance(0)
	if h.Selected() != "ses-1" {
		t.Fatalf("the session's row is not selected: %q", h.Selected())
	}
	f.has("session still running · ctrl+x to stop · enter to return · ? for shortcuts")
	f.lacks("again to exit")
	f.has("Your session moved to the background") // as there
	// Another row has its own keys.
	f.key("down")
	f.lacks("session still running")
	f.key("up")
	f.has("session still running")
	f.key("ctrl+c")
	f.advance(100 * time.Millisecond)
	f.key("ctrl+c")
	if !f.m.quiting {
		t.Fatalf("ctrl+c twice in the agents view did not exit:\n%s", f.screen())
	}
}

// Feature hub_commands: a slash command replied from the agents view is
// kept in the session's metadata, and the client that opens the session
// takes the commands and runs them as if typed there (Claude Code
// 2.1.358 types the reply into its background session, where `/effort`
// or `/model` then runs; live 2026-12-28).
func TestHubCommandReplyIsKeptAndRunsOnAttach(t *testing.T) {
	f := hubFixture(t, "hub_commands")
	f.route(router{
		"session.get":    okv(map[string]any{"id": "ses-2", "metadata": map[string]string{"hub_commands": `["/status"]`}}),
		"session.update": okv(map[string]any{"id": "ses-2"}),
	})
	f.run(queueCmd(f, "ses-2", "/effort low"), 0)
	var p struct {
		SessionID string            `json:"session_id"`
		Metadata  map[string]string `json:"metadata"`
	}
	lastParams(t, f.link, "session.update", &p)
	if p.SessionID != "ses-2" || p.Metadata["hub_commands"] != `["/status","/effort low"]` {
		t.Fatalf("kept: %+v", p)
	}
	// The client that opens a session holding commands clears them and
	// runs them.
	info := f.m.s.Info()
	info.Metadata = map[string]string{"hub_commands": `["/nosuchcommand-zz"]`}
	f.m.s.Load(state.Snapshot{Session: info})
	f.run(f.m.runAttachHooks(), 0)
	lastParams(t, f.link, "session.update", &p)
	if p.Metadata["hub_commands"] != "" {
		t.Fatalf("not cleared: %+v", p)
	}
	f.has("Unknown command: /nosuchcommand-zz")
}

func queueCmd(f *fixture, id, line string) tea.Cmd {
	return func() tea.Msg {
		if err := queueHubCommand(f.m.ctx, f.link, id, line); err != nil {
			f.t.Errorf("queueHubCommand: %v", err)
		}
		return nil
	}
}

// OWN-122, Claude Code 2.1.358 (live): a plain `claude agents` has no
// permission mode in its footer; `agents --permission-mode auto` and the
// view opened from a session show `⏵⏵ auto mode ·`. A mode that skips
// the questions is always shown.
func TestPlainAgentsViewShowsNoMode(t *testing.T) {
	footer := func(holder string, given bool, mode string) string {
		f := hubFixture(t)
		info := f.m.s.Info()
		info.Config = map[string]string{"permission_mode": mode}
		f.m.s.Load(state.Snapshot{Session: info})
		f.m.o.HubHolder, f.m.o.HubModeGiven = holder, given
		f.run(f.m.openHub(holder != ""), 0)
		rows := strings.Split(strings.TrimRight(f.screen(), "\n"), "\n")
		return rows[len(rows)-1]
	}
	if got := footer("ses-holder", false, "auto"); strings.Contains(got, "auto mode") || !strings.Contains(got, "enter to open") {
		t.Errorf("plain agents view: %q", got)
	}
	if got := footer("ses-holder", true, "auto"); !strings.Contains(got, "⏵⏵ auto mode · ") {
		t.Errorf("agents --permission-mode auto: %q", got)
	}
	if got := footer("", false, "auto"); !strings.Contains(got, "⏵⏵ auto mode · ") {
		t.Errorf("opened from a session: %q", got)
	}
	if got := footer("ses-holder", false, "bypassPermissions"); !strings.Contains(got, "⏵⏵ bypass permissions · ") {
		t.Errorf("a plain agents view in bypass mode: %q", got)
	}
}
