package app

import (
	"encoding/json"
	"github.com/sxh-io/sxh/internal/tui/anim"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/resume"
	"github.com/sxh-io/sxh/internal/tui/hub"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// The hub's list keys, peek questions, dispatch defaults and the footer's
// `← N done`, through the app with a FakeLink (HUB-03, 05, 06, 07, 08,
// 10, 11, 12, 13, 14).

// selectKey moves the hub selection to a row key (a session id or a
// group header such as "§h:running").
func (f *fixture) selectKey(k string) {
	f.t.Helper()
	f.key("home")
	f.key("alt+up")
	for i := 0; i < 20 && f.hub().Selected() != k; i++ {
		f.key("down")
	}
	if f.hub().Selected() != k {
		f.t.Fatalf("could not select %s (at %s)", k, f.hub().Selected())
	}
}

func TestTUI5HubTabChildrenOpensChildView(t *testing.T) {
	f := hubFixture(t)
	entries := hubEntries()
	entries[0]["children"], entries[0]["children_running"] = 2, 2
	r := agentsRouter()
	r["session.overview"] = okv(map[string]any{"sessions": entries})
	f.route(r)
	f.link.AttachFn = func(id string, role daemonlink.Role) (state.Snapshot, error) {
		if id == "ses-1" {
			return f.link.Snap, nil
		}
		return childSnapshot(id), nil
	}
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.m.openHub(false)
	f.advance(0)
	f.selectKey("ses-1")
	f.key("tab")
	if p := f.lastCall("session.tree"); p["session_id"] != "ses-1" {
		t.Fatalf("session.tree %+v", p)
	}
	f.has("Explore: Inspect long fil", "Explore: List project fun", "waiting for approval")
	f.key("down")
	if f.hub().Selected() != "§c:ses-1/ses-c1" && !strings.Contains(f.hub().Selected(), "ses-c1") {
		t.Fatalf("down from the root selected %q", f.hub().Selected())
	}
	f.key("enter")
	if f.m.hub() != nil || f.m.s.ID() != "ses-c1" || childView(f.m) == nil {
		t.Fatalf("enter on a child row: hub open %v, session %s", f.m.hub() != nil, f.m.s.ID())
	}
}

func TestTUI5HubRenameAndArchiveGroup(t *testing.T) {
	f := hubFixture(t)
	f.route(router{
		"session.overview": okv(map[string]any{"sessions": hubEntries()}),
		"session.update":   okv(map[string]any{"id": "ses-3", "name": "docs pass"}),
		"session.archive":  okv(map[string]any{"status": "ARCHIVED"}),
		"session.delete":   okv(map[string]any{"deleted": true}),
	})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.m.openHub(false)
	f.advance(0)
	f.selectKey("ses-3")
	f.key("ctrl+r")
	f.has("enter to save · esc to cancel")
	for i := 0; i < len("docs sweep"); i++ {
		f.key("backspace")
	}
	f.typeText("docs pass")
	f.key("enter")
	if p := f.lastCall("session.update"); p["session_id"] != "ses-3" || p["name"] != "docs pass" {
		t.Fatalf("session.update %+v", p)
	}
	controller := false
	for _, a := range f.link.CallsTo("session.attach") {
		controller = controller || (a.Args[0] == "ses-3" && a.Args[1] == daemonlink.RoleController)
	}
	if !controller {
		t.Fatal("rename without a controller attachment")
	}
	f.has("docs pass")
	if strings.Contains(f.screen(), "renamed") {
		t.Fatalf("a rename notice shows (Claude Code shows none):\n%s", f.screen())
	}
	// Ctrl+X on the Completed header arms the group; a second press
	// deletes every session in it (Claude Code: no dialog), except the
	// attached one (ses-1).
	f.selectKey("§h:idle")
	f.key("ctrl+x")
	f.has("ctrl+x again to remove", "ctrl+x to confirm")
	if len(f.link.CallsTo("session.archive"))+len(f.link.CallsTo("session.delete")) != 0 {
		t.Fatal("removed on the first press")
	}
	f.key("ctrl+x")
	var ids []string
	for _, c := range f.link.CallsTo("session.delete") {
		p, _ := c.Args[0].(map[string]any)
		ids = append(ids, p["session_id"].(string))
	}
	if strings.Join(ids, ",") != "ses-4" {
		t.Fatalf("deleted %v", ids)
	}
	if strings.Contains(f.screen(), "Couldn't remove") {
		t.Fatalf("removal failed:\n%s", f.screen())
	}
}

func TestTUI5HubSessionsApprovalsAndPrefs(t *testing.T) {
	f := hubFixture(t)
	f.route(router{
		"session.overview": okv(map[string]any{"sessions": hubEntries()}),
		"session.list":     okv(map[string]any{"sessions": []any{map[string]any{"id": "ses-1", "name": "calc-mod", "status": "IDLE"}}}),
		"permission.list":  okv(map[string]any{"approvals": []any{}}),
	})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.m.openHub(false)
	f.advance(0)
	f.typeText("/resume")
	f.key("enter")
	if f.m.dlg.Get(resume.ID) == nil {
		t.Fatalf("/resume did not open the sessions browser:\n%s", f.screen())
	}
	f.key("esc")
	f.key("alt+a")
	if f.m.dlg.Get("approvals") == nil {
		t.Fatalf("alt+a did not open the approvals overlay:\n%s", f.screen())
	}
	f.key("esc")
	// Pins and grouping are stored in <state>/tui/hub.json and come back.
	f.selectKey("ses-4")
	f.key("ctrl+t")
	f.key("ctrl+s")
	path := filepath.Join(filepath.Dir(f.m.o.HistoryPath), "tui", "hub.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var p hub.Prefs
	if err := json.Unmarshal(raw, &p); err != nil || len(p.Pinned) != 1 || p.Pinned[0] != "ses-4" || p.GroupBy != hub.GroupByWorkspace {
		t.Fatalf("stored prefs %s (%v)", raw, err)
	}
	f.key("esc")
	f.m.openHub(false)
	f.advance(0)
	f.has("  Pinned")
	if got := f.m.hub().Prefs(); got.GroupBy != hub.GroupByWorkspace {
		t.Fatalf("prefs not reloaded: %+v", got)
	}
}

func TestTUI5HubPeekAnswersQuestion(t *testing.T) {
	f := hubFixture(t)
	entries := hubEntries()
	entries[1]["pending_approvals"], entries[1]["pending_interactions"] = 0, 1
	q := map[string]any{"id": "in-1", "session_id": "ses-2", "kind": state.KindQuestion, "state": state.InteractionPending,
		"payload": map[string]any{"questions": []any{map[string]any{"question": "Which parser?", "options": []any{
			map[string]any{"label": "hand-written"}, map[string]any{"label": "generated", "description": "from the grammar"}}}}}}
	f.route(router{
		"session.overview":   okv(map[string]any{"sessions": entries}),
		"interaction.list":   okv(map[string]any{"interactions": []any{q}}),
		"interaction.answer": okv(map[string]any{"id": "in-1", "state": "answered"}),
	})
	f.link.AttachFn = func(id string, role daemonlink.Role) (state.Snapshot, error) {
		s := peekSnapshot(id)
		s.Approvals = nil
		return s, nil
	}
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.m.openHub(false)
	f.advance(0)
	f.selectKey("ses-2")
	f.key("space")
	f.has("Which parser?", "1. hand-written", "2. generated — from the grammar")
	f.key("2")
	f.key("enter")
	p := f.lastCall("interaction.answer")
	ans, _ := p["answer"].(map[string]any)
	answers, _ := ans["answers"].(map[string]any)
	if p["interaction_id"] != "in-1" || answers["Which parser?"] != "generated" || p["idempotency_key"] == "" {
		t.Fatalf("interaction.answer %+v", p)
	}
	f.has("answered")
}

func TestTUI5HubDispatchDefaultsWorktreeAndShell(t *testing.T) {
	f := hubFixture(t)
	// A daemon without session_background: the worktree is made at once.
	delete(f.m.o.Caps.Features, "session_background")
	f.m.o.Caps.Methods["session.create_worktree"] = true
	f.m.o.Caps.Methods["session.shell"] = true
	f.m.o.Caps.Methods["session.configure"] = true
	f.route(router{
		"session.overview":        okv(map[string]any{"sessions": hubEntries()}),
		"session.create_worktree": okv(map[string]any{"id": "ses-w", "name": "wt", "workspace_path": "/wt", "status": "IDLE"}),
		"session.shell":           okv(map[string]any{"shell_id": "shl-1", "exit_code": 0}),
	})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.m.openHub(false)
	f.advance(0)
	// New sessions default to a git worktree (Claude Code 2.1.341); the
	// header names the model and effort they start with.
	f.has("New sessions: ", "describe a task for a new session")
	for _, c := range []string{"/model big-model", "/effort high", "/mode plan"} {
		f.typeText(c)
		f.key("enter")
	}
	f.has("New sessions: big-model · high effort · /home/dev/src/calc")
	if len(f.link.CallsTo("session.configure")) != 0 {
		t.Fatal("a hub default changed the open session")
	}
	f.typeText("refactor the lexer")
	f.key("enter")
	if p := f.lastCall("session.create_worktree"); p["workspace_path"] != "/home/dev/src/calc" || p["name"] != "refactor the lexer" {
		t.Fatalf("create_worktree %+v", p)
	}
	cfg := f.link.CallsTo("session.configure")
	if len(cfg) != 1 || cfg[0].Args[0] != "ses-w" {
		t.Fatalf("configure %+v", cfg)
	}
	ch, _ := cfg[0].Args[1].(map[string]any)
	if ch["model"] != "big-model" || ch["effort"] != "high" || ch["permission_mode"] != "plan" {
		t.Fatalf("configure changes %+v", ch)
	}
	if sub := f.link.CallsTo("turn.submit"); len(sub) != 1 || sub[0].Args[0] != "ses-w" {
		t.Fatalf("turn.submit %+v", sub)
	}
	// /isolate ask: y worktree, n shared.
	f.typeText("/isolate ask")
	f.key("enter")
	f.typeText("second task")
	f.key("enter")
	f.has("Start it in a new git worktree?")
	f.key("n")
	if len(f.link.CallsTo("session.create")) != 1 || len(f.link.CallsTo("session.create_worktree")) != 1 {
		t.Fatalf("n did not start a shared session: %d / %d", len(f.link.CallsTo("session.create")), len(f.link.CallsTo("session.create_worktree")))
	}
	// /isolate shared: a plain session.
	f.typeText("/isolate shared")
	f.key("enter")
	f.typeText("third task")
	f.key("enter")
	if len(f.link.CallsTo("session.create")) != 2 || len(f.link.CallsTo("session.create_worktree")) != 1 {
		t.Fatal("/isolate shared did not start a shared session")
	}
	// "!": a shell job in a new session, in the workspace even when new
	// sessions default to a worktree.
	f.typeText("/isolate worktree")
	f.key("enter")
	f.typeText("!")
	f.typeText("make test")
	f.key("enter")
	if p := f.lastCall("session.shell"); p["command"] != "make test" || p["idempotency_key"] == "" {
		t.Fatalf("session.shell %+v", p)
	}
	if len(f.link.CallsTo("session.create_worktree")) != 1 {
		t.Fatal("a shell job got a worktree")
	}
	// HUB-25: the row is live at once; no result notice, no failure.
	f.has("! make test", "starting…")
	f.lacks("exited")
	f.lacks("not dispatched")
	// Unknown and invalid commands keep the text.
	f.typeText("/effort huge")
	f.key("enter")
	f.has("Unknown effort 'huge'. Use low, medium, high, xhigh, max, or default")
	if f.hub().Input() != "/effort huge" {
		t.Fatalf("invalid command lost the text: %q", f.hub().Input())
	}
}

// HUB-10: with feature session_background the default worktree is
// Claude Code 2.1.341's: a plain session marked background, which the
// worktree.bgIsolation guard moves into its own worktree before its
// first edit.
func TestTUI5HubDispatchDefaultWorktreeIsBackground(t *testing.T) {
	f := hubFixture(t)
	f.m.o.Caps.Features["session_background"] = true
	f.m.o.Caps.Methods["session.configure"] = true
	f.route(router{"session.overview": okv(map[string]any{"sessions": hubEntries()})})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.m.openHub(false)
	f.advance(0)
	f.has("New sessions: ")
	f.typeText("refactor the lexer")
	f.key("enter")
	if n := len(f.link.CallsTo("session.create_worktree")); n != 0 {
		t.Fatalf("create_worktree called %d times", n)
	}
	cs := f.link.CallsTo("session.create")
	cfg := f.link.CallsTo("session.configure")
	if len(cs) != 1 || len(cfg) != 1 {
		t.Fatalf("create %+v configure %+v", cs, cfg)
	}
	if ch, _ := cfg[0].Args[1].(map[string]any); ch["background"] != "true" {
		t.Fatalf("configure changes %+v", ch)
	}
	if sub := f.link.CallsTo("turn.submit"); len(sub) != 1 {
		t.Fatalf("turn.submit %+v", sub)
	}
}

// hubfollow: every dispatch from the agents view is a background
// session, as Claude Code 2.1.351's (`claude --bg`): a shared one is
// marked background too, with bg_isolation "none" so the
// worktree.bgIsolation guard leaves it in the workspace (feature
// session_bg_isolation); without the feature it stays a plain session.
func TestTUI5HubSharedDispatchIsBackground(t *testing.T) {
	for _, withFeature := range []bool{true, false} {
		f := hubFixture(t)
		f.m.o.Caps.Features["session_background"] = true
		f.m.o.Caps.Features["session_bg_isolation"] = withFeature
		f.m.o.Caps.Methods["session.configure"] = true
		f.route(router{"session.overview": okv(map[string]any{"sessions": hubEntries()})})
		f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
		f.m.openHub(false)
		f.advance(0)
		f.typeText("/isolate shared")
		f.key("enter")
		f.typeText("fix the parser")
		f.key("enter")
		if n := len(f.link.CallsTo("session.create_worktree")); n != 0 {
			t.Fatalf("create_worktree called %d times", n)
		}
		cfg := f.link.CallsTo("session.configure")
		if !withFeature {
			for _, c := range cfg {
				if ch, _ := c.Args[1].(map[string]any); ch["background"] != nil {
					t.Fatalf("background without session_bg_isolation: %+v", ch)
				}
			}
			continue
		}
		if len(cfg) != 1 {
			t.Fatalf("configure %+v", cfg)
		}
		if ch, _ := cfg[0].Args[1].(map[string]any); ch["background"] != "true" || ch["bg_isolation"] != "none" {
			t.Fatalf("configure changes %+v", ch)
		}
	}
}

// hubfollow: the session the agents view is opened from becomes a
// background session, as Claude Code 2.1.351 makes the REPL it leaves a
// background job with bgIsolation "none" (its turns are classified at
// their end); a session without a conversation is left alone.
func TestTUI5HubMovesTheOriginSessionToTheBackground(t *testing.T) {
	for _, withTalk := range []bool{true, false} {
		f := hubFixture(t)
		f.m.o.Caps.Features["session_background"] = true
		f.m.o.Caps.Features["session_bg_isolation"] = true
		f.m.o.Caps.Methods["session.configure"] = true
		f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
		if withTalk {
			announcedUser(f, "turn-1", "hello")
		}
		if cmd := f.m.openHub(false); cmd != nil {
			cmd()
		}
		cfg := f.link.CallsTo("session.configure")
		if !withTalk {
			if len(cfg) != 0 {
				t.Fatalf("an empty session was configured: %+v", cfg)
			}
			continue
		}
		if len(cfg) != 1 {
			t.Fatalf("configure %+v", cfg)
		}
		if ch, _ := cfg[0].Args[1].(map[string]any); ch["background"] != "true" || ch["bg_isolation"] != "none" {
			t.Fatalf("configure changes %+v", ch)
		}
	}
}

func TestTUI5HubAtCompletion(t *testing.T) {
	f := hubFixture(t)
	entries := hubEntries()
	entries[3]["workspace_path"] = "/home/dev/src/web"
	r := agentsRouter()
	r["session.overview"] = okv(map[string]any{"sessions": entries})
	f.route(r)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.m.openHub(false)
	f.advance(0)
	f.typeText("@rev")
	f.has("* reviewer", "Reviews diffs for bugs")
	f.key("tab")
	if f.hub().Input() != "@agent-reviewer " {
		t.Fatalf("tab inserted %q", f.hub().Input())
	}
	f.typeText("check the diff in @web")
	f.has("+ /home/dev/src/web")
	f.key("enter") // picks the workspace
	f.typeText("please")
	f.key("enter")
	cs := f.link.CallsTo("session.create")
	if len(cs) != 1 || cs[0].Args[1] != "/home/dev/src/web" {
		t.Fatalf("session.create %+v", cs)
	}
	if sub := f.link.CallsTo("turn.submit"); len(sub) != 1 || sub[0].Args[1] != "@agent-reviewer check the diff in please" {
		t.Fatalf("turn.submit %+v", sub)
	}
}

// The footer cues follow Claude Code's fleet hint ($G, 2.5 s; HUB-14):
// with a session waiting, a finished one colours the need-you count
// instead of `← N done`; with none waiting, `← N done` counts the
// sessions that finished well since the last overview (not failed ones)
// and leaves after 2.5 s; reduced motion shows no cue.
func TestTUI5FooterDone(t *testing.T) {
	f := hubFixture(t)
	entries := hubEntries()
	f.route(router{"session.overview": func(map[string]any) (any, error) { return map[string]any{"sessions": entries}, nil }})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	poll := func() {
		f.m.openHub(false)
		f.advance(0)
		f.key("esc")
	}
	poll()
	if st := foot(f.m); st.cue != "" || st.done != 0 {
		t.Fatalf("the first overview cued: %+v", st)
	}
	entries[2]["status"] = "idle" // docs sweep finished; ses-2 still waits
	poll()
	if !strings.Contains(f.screen(), "← 1 agent") || strings.Contains(f.screen(), "done") {
		t.Fatalf("want `← 1 agent` without `done`:\n%s", f.screen())
	}
	if got := f.m.statusValue(hub.ValNeedCue); got != "done" {
		t.Fatalf("need-you cue %q, want done", got)
	}
	f.advance(2500 * time.Millisecond)
	if got := f.m.statusValue(hub.ValNeedCue); got != "" {
		t.Fatalf("the cue did not fade after 2.5 s: %q", got)
	}
	if !strings.Contains(f.screen(), "← 1 agent") {
		t.Fatalf("the need-you count left while a session waits:\n%s", f.screen())
	}
	// Nothing waits any more: no cue; then one finishes: `← 1 done`.
	entries[1]["status"], entries[1]["needs_input"] = "running", false
	entries[3]["status"] = "running"
	poll()
	if strings.Contains(f.screen(), "← 1 agent") || strings.Contains(f.screen(), "done") {
		t.Fatalf("a cue with nothing waiting or done:\n%s", f.screen())
	}
	entries[1]["status"] = "idle"
	entries[3]["status"] = "failed" // failures are not `done`
	poll()
	if !strings.Contains(f.screen(), "← 1 done") {
		t.Fatalf("no `← 1 done`:\n%s", f.screen())
	}
	f.advance(2400 * time.Millisecond)
	if !strings.Contains(f.screen(), "← 1 done") {
		t.Fatalf("`← 1 done` left before 2.5 s:\n%s", f.screen())
	}
	f.advance(100 * time.Millisecond)
	if strings.Contains(f.screen(), "done") {
		t.Fatalf("`← N done` did not expire after 2.5 s:\n%s", f.screen())
	}
	// Reduced motion: no cue.
	f.m.o.Motion = anim.MotionReduced
	entries[1]["status"] = "running"
	poll()
	entries[1]["status"] = "idle"
	poll()
	if strings.Contains(f.screen(), "done") {
		t.Fatalf("a cue with reduced motion:\n%s", f.screen())
	}
}

func TestTUI5HubAttachedBadge(t *testing.T) {
	f := hubFixture(t)
	entries := hubEntries()
	entries[2]["attached_clients"] = 2
	entries[0]["attached_clients"] = 1 // only this client
	f.route(router{"session.overview": okv(map[string]any{"sessions": entries})})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.m.openHub(false)
	f.advance(0)
	f.has("docs sweep ● 2")
	if strings.Contains(f.screen(), "calc-mod ●") {
		t.Fatalf("this client counted as another:\n%s", f.screen())
	}
}

// HUB-17: with events.subscribe_all the hub says `live`, re-reads the
// overview right after a lifecycle event and polls only as a safety net;
// a lost feed falls back to polling and is reopened.
func TestTUI5HubLiveFeed(t *testing.T) {
	var feed <-chan string
	old := feedWait
	feedWait = func(ch <-chan string) tea.Cmd { feed = ch; return nil }
	t.Cleanup(func() { feedWait = old })
	f := hubFixture(t)
	f.m.o.Caps.Methods["events.subscribe_all"] = true
	f.link.Global = make(chan string, 4)
	entries := hubEntries()
	f.route(router{"session.overview": func(map[string]any) (any, error) { return map[string]any{"sessions": entries}, nil }})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.m.openHub(false)
	f.advance(0)
	f.advance(0)
	if feed == nil || len(f.link.CallsTo("events.subscribe_all")) != 1 {
		t.Fatalf("no feed: %+v", f.link.CallsTo("events.subscribe_all"))
	}
	// A live feed adds nothing to the counts line (Claude Code 2.1.341).
	f.has("1 awaiting input")
	f.lacks("refreshing every 2s")
	n := len(f.link.CallsTo("session.overview"))
	f.advance(2100 * time.Millisecond)
	if len(f.link.CallsTo("session.overview")) != n {
		t.Fatal("a live hub still polls every 2 s")
	}
	entries[2]["status"], entries[2]["activity"] = "idle", ""
	f.send(feedEventMsg{ch: feed, ok: true})
	f.advance(300 * time.Millisecond)
	if len(f.link.CallsTo("session.overview")) != n+1 {
		t.Fatal("a feed event did not refresh the overview")
	}
	if _, run, _ := f.hub().Counts(); run != 0 {
		t.Fatalf("running = %d after the refresh", run)
	}
	// The feed ends: polling again, then a new subscription.
	f.send(feedEventMsg{ch: feed})
	f.has("refreshing every 2s")
	f.advance(5100 * time.Millisecond)
	f.advance(0)
	if len(f.link.CallsTo("events.subscribe_all")) != 2 {
		t.Fatalf("the feed was not reopened: %d", len(f.link.CallsTo("events.subscribe_all")))
	}
	f.lacks("refreshing every 2s")
}

// HUB-07: a parent's peek counts its children (`1 running · 1 needs input
// · 1 done`) and shows two of them, the waiting one first; a finished
// turn lists the files it changed (session.changes).
func TestTUI5HubPeekChildrenAndFiles(t *testing.T) {
	f := hubFixture(t)
	f.m.o.Caps.Methods["session.changes"] = true
	f.route(router{
		"session.overview": okv(map[string]any{"sessions": hubEntries()}),
		"session.tree": okv(map[string]any{"root": map[string]any{"session_id": "ses-3", "children": []any{
			map[string]any{"session_id": "k1", "kind": "subagent", "status": "completed", "subagent_type": "Explore", "description": "map the docs"},
			map[string]any{"session_id": "k2", "kind": "subagent", "status": "running", "subagent_type": "Explore", "description": "check links", "activity": "Reading index.md"},
			map[string]any{"session_id": "k3", "kind": "subagent", "status": "running", "pending_approvals": 1, "description": "fix anchors"},
		}}}),
		"permission.list":  okv(map[string]any{"approvals": []any{}}),
		"interaction.list": okv(map[string]any{"interactions": []any{}}),
		"session.changes": okv(map[string]any{"turns": []any{map[string]any{"turn_id": "t-3", "files": []any{
			map[string]any{"path": "docs/a.md"}, map[string]any{"path": "docs/b.md"}}}}}),
	})
	f.link.AttachFn = func(id string, role daemonlink.Role) (state.Snapshot, error) {
		s := peekSnapshot(id)
		s.Turns = []state.Turn{{ID: "t-3", SessionID: id, Status: state.TurnCompleted}}
		return s, nil
	}
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.m.openHub(false)
	f.advance(0)
	f.selectKey("ses-3")
	f.key("space")
	f.has("1 running · 1 needs input · 1 done", "fix anchors · waiting for approval", "Explore: check links · Reading index.md",
		"done: 2 files changed (docs/a.md, docs/b.md)")
	f.lacks("map the docs")
	if p := f.lastCall("session.changes"); p["turn_id"] != "t-3" {
		t.Fatalf("session.changes %+v", p)
	}
}

// MSG-18: the peek lists the session's waiting messages by sender,
// `queued N · from @<handle>` (handles from session.peers scope all, the
// stored label for a client relay), and a `!` reply runs the command in
// the session (session.shell as controller), never an approval.
func TestTUI5HubPeekQueuedFromAndShell(t *testing.T) {
	f := hubFixture(t)
	f.m.o.Caps.Methods["session.messages"] = true
	f.m.o.Caps.Methods["session.shell"] = true
	if f.m.o.Caps.Features == nil {
		f.m.o.Caps.Features = map[string]bool{}
	}
	f.m.o.Caps.Features["message_handles"] = true
	entries := hubEntries()
	entries[0]["queued_messages"] = 3
	f.route(router{
		"session.overview": okv(map[string]any{"sessions": entries}),
		"interaction.list": okv(map[string]any{"interactions": []any{}}),
		"permission.list":  okv(map[string]any{"approvals": []any{}}),
		"session.messages": func(p map[string]any) (any, error) {
			if p["session_id"] != "ses-1" || p["state"] != "pending" || p["direction"] != "inbox" {
				t.Errorf("session.messages %+v", p)
			}
			return map[string]any{"queued_messages": 3, "messages": []any{
				map[string]any{"message_id": "m3", "from_session_id": "", "from_label": "ci-bot"},
				map[string]any{"message_id": "m2", "from_session_id": "ses-3", "from_label": "docs sweep"},
				map[string]any{"message_id": "m1", "from_session_id": "ses-3", "from_label": "docs sweep"},
			}}, nil
		},
		"session.peers": func(p map[string]any) (any, error) {
			if p["scope"] != "all" {
				t.Errorf("session.peers %+v", p)
			}
			return map[string]any{"self": map[string]any{"session_id": "ses-1", "handle": "calc-mod"},
				"sessions": []any{map[string]any{"session_id": "ses-3", "handle": "docs-sweep"}}}, nil
		},
		"session.shell": okv(map[string]any{"exit_code": 2}),
	})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.m.openHub(false)
	f.advance(0)
	f.selectKey("ses-1")
	f.key("space")
	f.has("queued 2 · from @docs-sweep", "queued 1 · from ci-bot")
	f.typeText("!make test")
	f.key("enter")
	p := f.lastCall("session.shell")
	if p["session_id"] != "ses-1" || p["command"] != "make test" {
		t.Fatalf("session.shell %+v", p)
	}
	f.has("! make test started") // HUB-25: the row shows the job from here
	if len(f.link.CallsTo("turn.submit")) != 0 {
		t.Fatal("a ! reply became a prompt")
	}
}
