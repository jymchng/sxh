package app

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/resume"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

func scriptSessions(l *daemonlink.FakeLink) {
	ws := "/home/dev/src/calc"
	l.Respond("session.list", map[string]any{"sessions": []map[string]any{
		{"id": "ses-1", "name": "calc-mod", "workspace_path": ws, "status": "ACTIVE", "updated_at": fixedNow.Add(-15 * time.Second)},
		{"id": "ses-2", "name": "fix flaky test", "workspace_path": ws, "status": "ACTIVE", "updated_at": fixedNow.Add(-2 * time.Hour),
			"metadata": map[string]string{"worktree_branch": "main"}, "size_bytes": 23654, "current_turn_id": "t9"},
		{"id": "ses-3", "name": "explore parser", "workspace_path": ws, "status": "PAUSED", "updated_at": fixedNow.Add(-30 * time.Hour), "kind": "fork"},
		{"id": "ses-4", "name": "other project", "workspace_path": "/home/dev/src/other", "status": "ACTIVE", "updated_at": fixedNow.Add(-time.Minute)},
		{"id": "ses-5", "name": "old", "workspace_path": ws, "status": "ARCHIVED", "updated_at": fixedNow.Add(-time.Hour)},
	}})
	l.Respond("conversation.list", map[string]any{"items": []map[string]any{
		{"id": "i1", "type": "user_message", "content": map[string]any{"text": "fix the flaky test in parser_test.go"}},
		{"id": "i2", "type": "tool_call", "content": map[string]any{"name": "Read"}},
		{"id": "i3", "type": "assistant_message", "content": map[string]any{"text": "The test races on the shared map.\nI added a mutex."}},
	}})
	l.Respond("session.update", map[string]any{"id": "ses-2", "name": "renamed"})
}

func resumeFixture(t *testing.T) *fixture {
	return newTUI4Fixture(t, scriptSessions, "session_list", "session_rename", "fork")
}

func TestGoldenResumePicker(t *testing.T) {
	goldens(t, "resume-picker", resumeFixture, func(f *fixture) {
		f.command("/resume")
	})
}

func TestGoldenResumePickerPreview(t *testing.T) {
	goldens(t, "resume-preview", resumeFixture, func(f *fixture) {
		f.command("/resume")
		f.key("space")
	})
}

func TestResumePickerListsWorkspaceAndAttaches(t *testing.T) {
	f := resumeFixture(t)
	f.command("/resume")
	if f.topID() != resume.ID {
		t.Fatalf("top %q", f.topID())
	}
	// Claude Code 2.1.341 (live): the one-row search field, the
	// project's folder name, and no row for the current session.
	f.mustContain("Resume session", "⌕ type to search", "    calc",
		"fix flaky test", "2 hours ago · main · 23.1KB · running", "explore parser", "yesterday · HEAD · paused")
	s := f.screen()
	if strings.Contains(s, "other project") || strings.Contains(s, "old") || strings.Contains(s, "calc-mod") || strings.Contains(s, "ctrl+w") {
		t.Fatalf("other workspace or archived listed:\n%s", s)
	}
	// All projects (Claude Code 2.1.351, live): no heading, every row
	// ends with its folder, and the hint offers the way back.
	f.key("ctrl+a")
	f.mustContain("other project", "· ~/src/other", "2 hours ago · main · 23.1KB · running · ~/src/calc", "ctrl+a to only show current repo")
	if s := f.screen(); strings.Contains(s, "All workspaces") || strings.Contains(s, "    calc\n") {
		t.Fatalf("a heading over all projects:\n%s", s)
	}
	f.key("ctrl+a")
	// Type to search, Enter attaches.
	f.typeText("flaky")
	if strings.Contains(f.screen(), "explore parser") {
		t.Fatal("search did not filter")
	}
	f.link.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-2", Name: "fix flaky test", WorkspacePath: "/home/dev/src/calc", Status: "ACTIVE"}}
	f.key("enter")
	if f.m.s.ID() != "ses-2" {
		t.Fatalf("not switched: %s; calls %v", f.m.s.ID(), methodNames(f.link))
	}
	if len(f.link.CallsTo("session.detach")) == 0 {
		t.Fatal("old session not detached")
	}
	if !strings.Contains(f.toastText(), "Resumed fix flaky test") {
		t.Fatalf("toast %q", f.toastText())
	}
}

func TestResumePickerEscAndEmptyState(t *testing.T) {
	f := resumeFixture(t)
	f.command("/resume")
	f.key("esc")
	if f.topID() != "" || f.toastText() != "Resume cancelled" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	g := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("session.list", map[string]any{"sessions": []any{}})
	}, "session_list")
	g.command("/resume")
	g.mustContain("No sessions in this project yet")
}

func TestResumePickerRenameAndPreview(t *testing.T) {
	f := resumeFixture(t)
	f.command("/resume")
	// Space opens the preview pane (Claude Code 2.1.358, live,
	// captures/cc-2.1.358/sessions/resume-preview.txt): the session as
	// the detailed view draws it, a rule, the facts and the keys. The
	// list is gone meanwhile; Esc brings it back.
	f.key("space")
	f.mustContain("❯ fix the flaky test in parser_test.go", "● The test races on the shared map.",
		"  ────", "    2 messages · main\n", "    enter to resume · esc to go back")
	for _, gone := range []string{"Resume session", "space to preview", "Preview ·"} {
		f.lacks(gone)
	}
	f.key("ctrl+r") // no key of the list works in the pane
	f.typeText("x")
	f.lacks("New session name")
	f.key("esc")
	if f.topID() != resume.ID {
		t.Fatalf("esc in the preview closed the picker: top %q", f.topID())
	}
	f.mustContain("Resume session", "space to preview")
	f.lacks("esc to go back")
	// Enter in the pane resumes the session.
	f.key("space")
	f.key("enter")
	if len(f.link.CallsTo("session.attach")) == 0 && f.m.s.ID() != "ses-2" {
		t.Fatalf("enter in the preview did not resume: session %s", f.m.s.ID())
	}
	f = resumeFixture(t)
	f.command("/resume")
	f.key("ctrl+r")
	for range "fix flaky test" {
		f.key("backspace")
	}
	f.typeText("renamed")
	f.key("enter")
	var p struct{ SessionID, Name string }
	lastParams(t, f.link, "session.update", &struct {
		SessionID *string `json:"session_id"`
		Name      *string `json:"name"`
	}{&p.SessionID, &p.Name})
	if p.SessionID != "ses-2" || p.Name != "renamed" {
		t.Fatalf("params %+v", p)
	}
	f.mustContain("renamed")
}

func TestResumeWithArgument(t *testing.T) {
	f := resumeFixture(t)
	f.link.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-3", Name: "explore parser", Status: "PAUSED"}}
	f.command("/resume explore parser")
	if f.m.s.ID() != "ses-3" {
		t.Fatalf("not resumed by name: %s", f.m.s.ID())
	}
	g := resumeFixture(t)
	g.command("/resume nothing-like-this")
	g.mustContain("Session nothing-like-this was not found.")
	h := resumeFixture(t)
	h.command("/resume ses-") // an id prefix does not match (Claude Code)
	h.mustContain("Session ses- was not found.")
	if h.topID() == resume.ID {
		t.Fatal("picker opened")
	}
}

func TestRenameCommand(t *testing.T) {
	f := resumeFixture(t)
	f.command("/rename better name")
	var p struct {
		SessionID string `json:"session_id"`
		Name      string `json:"name"`
	}
	lastParams(t, f.link, "session.update", &p)
	if p.SessionID != "ses-1" || p.Name != "better name" {
		t.Fatalf("params %+v", p)
	}
	f.mustContain("⎿ \u00a0Session renamed to: better name")
	// Without an argument a daemon that cannot generate a name gets a
	// name field.
	f.command("/rename")
	if f.topID() != "rename" {
		t.Fatalf("top %q", f.topID())
	}
	f.mustContain("Rename session", "New session name:")
	f.key("esc")
	// Gate closed: listed with its reason.
	g := newTUI4Fixture(t, nil)
	g.command("/rename x")
	if !strings.Contains(g.toastText(), "session_rename") {
		t.Fatalf("toast %q", g.toastText())
	}
}

// A rename by another client: session.updated without the name triggers
// session.get; with the name (BE-B) the mirror follows the event alone.
func TestSessionUpdatedRefreshesName(t *testing.T) {
	f := resumeFixture(t)
	f.link.List = []state.SessionInfo{{ID: "ses-1", Name: "renamed elsewhere", Status: "ACTIVE", Metadata: map[string]string{"name_source": "user"}}}
	f.emit(f.ev("session.updated", map[string]any{"session_id": "ses-1", "status": "ACTIVE"}))
	if len(f.link.CallsTo("session.get")) != 1 {
		t.Fatalf("session.get not called: %v", methodNames(f.link))
	}
	if f.m.s.Info().Name != "renamed elsewhere" {
		t.Fatalf("name %q", f.m.s.Info().Name)
	}
	f.mustContain("renamed elsewhere")
	f.emit(f.ev("session.updated", map[string]any{"session_id": "ses-1", "status": "ACTIVE", "name": "from event"}))
	if len(f.link.CallsTo("session.get")) != 1 || f.m.s.Info().Name != "from event" {
		t.Fatalf("event with name: calls %v name %q", methodNames(f.link), f.m.s.Info().Name)
	}
	f.mustContain("from event")
	// Metadata (another client's /color) follows the event too, and an
	// empty map clears it.
	f.emit(f.ev("session.updated", map[string]any{"session_id": "ses-1", "status": "ACTIVE", "name": "from event",
		"metadata": map[string]string{"color": "red"}}))
	if f.m.s.Info().Metadata["color"] != "red" || len(f.link.CallsTo("session.get")) != 1 {
		t.Fatalf("metadata %v", f.m.s.Info().Metadata)
	}
	f.emit(f.ev("session.updated", map[string]any{"session_id": "ses-1", "status": "ACTIVE", "name": "from event",
		"metadata": map[string]string{}}))
	if len(f.m.s.Info().Metadata) != 0 {
		t.Fatalf("metadata not cleared: %v", f.m.s.Info().Metadata)
	}
}

func TestRenameUpdatesMirror(t *testing.T) {
	f := resumeFixture(t)
	f.link.Respond("session.update", map[string]any{"id": "ses-1", "name": "new name", "status": "ACTIVE"})
	f.command("/rename new name")
	if f.m.s.Info().Name != "new name" {
		t.Fatalf("mirror name %q", f.m.s.Info().Name)
	}
}

func TestBranchSwitchesToFork(t *testing.T) {
	f := resumeFixture(t)
	conversation(f, 1)
	// A title the user gave is named in "Back to the original" (Claude
	// Code 2.1.341); a generated one is not (TestGoldenBranchResult).
	f.emit(f.ev("session.updated", map[string]any{"session_id": "ses-1", "name": "calc-mod", "metadata": map[string]any{"name_source": "user"}}))
	f.link.Respond("session.fork", map[string]any{"id": "ses-fork", "name": "trybranch", "workspace_path": "/home/dev/src/calc", "status": "ACTIVE"})
	f.link.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-fork", Name: "trybranch", WorkspacePath: "/home/dev/src/calc", Status: "ACTIVE"}}
	f.command("/branch trybranch")
	var p struct {
		SessionID string `json:"session_id"`
		Name      string `json:"name"`
	}
	lastParams(t, f.link, "session.fork", &p)
	if p.SessionID != "ses-1" || p.Name != "trybranch" {
		t.Fatalf("params %+v", p)
	}
	if f.m.s.ID() != "ses-fork" {
		t.Fatalf("not switched: %s", f.m.s.ID())
	}
	f.mustContain(`Branched session "trybranch". You're now in the new one (ses-fork).`, `/resume ses-1 ("calc-mod")`, "`sxh -r ses-1`")
}

func TestGoldenBranchResult(t *testing.T) {
	goldens(t, "branch-result", resumeFixture, func(f *fixture) {
		conversation(f, 1)
		f.link.Respond("session.fork", map[string]any{"id": "ses-fork", "name": "trybranch"})
		f.link.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-fork", Name: "trybranch", WorkspacePath: "/home/dev/src/calc", Status: "ACTIVE"}}
		f.command("/branch trybranch")
	})
}

func TestForkInBackgroundWithPrompt(t *testing.T) {
	f := resumeFixture(t)
	conversation(f, 1)
	f.link.Respond("session.fork", map[string]any{"id": "ses_fork1234567890", "name": "calc-mod"})
	f.command("/fork summarise the chunks")
	if f.m.s.ID() != "ses-1" {
		t.Fatal("/fork must keep the user in the current session")
	}
	// The copy keeps the session's name, as Claude Code's /fork.
	var fp struct {
		Name string `json:"name"`
	}
	lastParams(t, f.link, "session.fork", &fp)
	if fp.Name != "calc-mod" {
		t.Fatalf("fork name %q", fp.Name)
	}
	subs := f.link.CallsTo("turn.submit")
	if len(subs) != 1 || subs[0].Args[0] != "ses_fork1234567890" || subs[0].Args[1] != "summarise the chunks" {
		t.Fatalf("submit %+v", subs)
	}
	// Outside a git checkout there is no "edits this checkout" chip
	// (Claude Code 2.1.341 shows it for a fork sharing the checkout).
	f.mustContain("session running · calc-mod · fork1234")
	f.mustNotContain("edits this checkout")
	// Without a prompt: no turn.
	g := resumeFixture(t)
	conversation(g, 1)
	g.link.Respond("session.fork", map[string]any{"id": "ses-f2", "name": "copy"})
	g.command("/fork")
	if len(g.link.CallsTo("turn.submit")) != 0 {
		t.Fatal("/fork without a prompt must not start a turn")
	}
	g.mustContain("session waiting for a prompt · copy · ses-f2")
	// Nothing to copy yet.
	h := resumeFixture(t)
	h.command("/fork")
	if h.toastText() != "Nothing to fork yet. Send a message first." || len(h.link.CallsTo("session.fork")) != 0 {
		t.Fatalf("empty fork: toast %q", h.toastText())
	}
}

func TestForkAndBranchRecords(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(scriptSessions), append([]string{"session_list", "session_rename", "fork"}, recFeatures...)...)
	f.command("/branch")
	wantRecord(t, f, "branch", "", "Couldn't branch the session: No messages to branch", "", false)
	f.command("/fork")
	wantRecord(t, f, "fork", "", "Nothing to fork yet. Send a message first.", "", false)
	conversation(f, 1)
	f.link.Handle("session.fork", func(any) (any, error) { return nil, errors.New("disk full") })
	f.command("/fork go on")
	wantRecord(t, f, "fork", "go on", "Couldn't fork: disk full. This session is unaffected; try again.", "", false)
	f.command("/branch")
	wantRecord(t, f, "branch", "", "Couldn't branch the session: disk full", "", false)
	f.link.Respond("session.fork", map[string]any{"id": "ses_abcdef0123", "name": "calc-mod"})
	f.command("/fork")
	wantRecord(t, f, "fork", "", "session waiting for a prompt · calc-mod · abcdef01", "system", false)
	// /branch without a name: the name is not quoted.
	f.link.Respond("session.fork", map[string]any{"id": "ses-fork", "name": "question 1 (Branch)"})
	f.link.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-fork", Name: "question 1 (Branch)", WorkspacePath: "/home/dev/src/calc", Status: "ACTIVE"}}
	f.command("/branch")
	wantRecord(t, f, "branch", "", "Branched session. You're now in the new one (ses-fork). Back to the original: /resume ses-1, or `sxh -r ses-1` in a new terminal.", "system", false)
}

func TestBranchGateClosed(t *testing.T) {
	g := newTUI4Fixture(t, nil)
	g.command("/branch")
	if !strings.Contains(g.toastText(), "needs daemon fork support") {
		t.Fatalf("toast %q", g.toastText())
	}
}

// CMD-02: /clear starts a new session in the same workspace and only
// detaches the old one: nothing archives or deletes it, so it stays
// resumable (sxh -r, /resume).
func TestClearKeepsTheOldSessionResumable(t *testing.T) {
	f := newTUI4Fixture(t, nil)
	f.link.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-2", WorkspacePath: "/home/dev/src/calc", Status: "ACTIVE"}}
	f.command("/clear")
	if f.m.s.ID() != "ses-2" {
		t.Fatalf("attached %q", f.m.s.ID())
	}
	create := f.link.CallsTo("session.create")
	if len(create) != 1 || create[0].Args[1] != "/home/dev/src/calc" {
		t.Fatalf("session.create %+v", create)
	}
	if d := f.link.CallsTo("session.detach"); len(d) != 1 || d[0].Args[0] != "ses-1" {
		t.Fatalf("session.detach %+v", d)
	}
	for _, m := range []string{"session.archive", "session.delete"} {
		if len(f.link.CallsTo(m)) != 0 {
			t.Fatalf("/clear called %s", m)
		}
	}
	// Claude Code's /clear shows nothing.
	if f.toastText() != "" {
		t.Fatalf("toast %q", f.toastText())
	}
}

// CMD-02: /clear keeps the permission mode, as in Claude Code (it is
// process state there): the new session is configured with the old
// session's mode, so --dangerously-skip-permissions survives /clear.
func TestClearKeepsPermissionMode(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Snap.Session.Config["permission_mode"] = "bypassPermissions"
	})
	f.link.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-2", WorkspacePath: "/home/dev/src/calc", Status: "ACTIVE", Config: map[string]string{}}}
	f.command("/clear")
	cfg := f.link.CallsTo("session.configure")
	if len(cfg) != 1 || cfg[0].Args[0] == "ses-1" || cfg[0].Args[1].(map[string]any)["permission_mode"] != "bypassPermissions" {
		t.Fatalf("session.configure %+v", cfg)
	}
}

// CONF-175: showClearContextOnPlanAccept: the plan pane offers "Yes,
// clear context and auto-accept edits" first; it declines the plan,
// stops the turn and implements the plan in a new session.
func TestPlanClearContext(t *testing.T) {
	f := newTUI4Fixture(t, nil, tui3Features...)
	f.m.prefs = f.m.prefs.With(prefs.ShowClearContextPlan, true)
	f.configChanged("plan")
	f.turnStarted("turn-1", "plan it")
	planRequested(f, "int-1")
	if s := f.screen(); !strings.Contains(s, "1. Yes, clear context and auto-accept edits") || !strings.Contains(s, "2. Yes, auto-accept edits") {
		t.Fatalf("plan pane:\n%s", s)
	}
	f.link.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-2", WorkspacePath: "/home/dev/src/calc", Status: "ACTIVE", Config: map[string]string{}}}
	f.key("1")
	if c := f.link.CallsTo("interaction.cancel"); len(c) != 1 {
		t.Fatalf("interaction.cancel %+v", c)
	}
	cfg := f.link.CallsTo("session.configure")
	if len(cfg) != 1 || cfg[0].Args[1].(map[string]any)["permission_mode"] != "acceptEdits" {
		t.Fatalf("session.configure %+v", cfg)
	}
	sub := f.link.CallsTo("turn.submit")
	if len(sub) != 1 || !strings.Contains(fmt.Sprint(sub[0].Args...), "Implement the following plan:\n\n# Plan: Add mod()") {
		t.Fatalf("turn.submit %+v", sub)
	}
	if f.m.sid() != "ses-2" {
		t.Fatalf("still on %s", f.m.sid())
	}
}

// Claude Code 2.1.341 (live): a project with no session to resume keeps
// its own heading ("No sessions in this project yet") even when other
// projects have sessions, offers ctrl+b outside git, and names the
// branch HEAD there.
func TestResumeEmptyProjectAsClaudeCode(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("session.list", map[string]any{"sessions": []map[string]any{
			{"id": "ses-4", "name": "other project", "workspace_path": "/home/dev/src/other", "status": "ACTIVE", "updated_at": fixedNow.Add(-time.Minute)},
		}})
	}, "session_list")
	f.command("/resume")
	f.mustContain("    calc", "No sessions in this project yet", "ctrl+a to show all projects")
	if s := f.screen(); strings.Contains(s, "other project") || strings.Contains(s, "All workspaces") {
		t.Fatalf("fell back to all projects:\n%s", s)
	}
	f.key("ctrl+b")
	f.mustContain("    calc · HEAD", "No sessions in this project yet")
}

// The /resume picker as Claude Code 2.1.351 (live, captures
// cc-2.1.351/follow351): a background session's row carries `bg` after
// its age, then the branch and the transcript's size; a session nobody
// named reads as its first prompt; a session nothing was asked in and a
// print run's session are not listed; two sessions are a blank row
// apart; the whole hint shows, wrapped four columns short of the width.
func TestResumePickerRowsAsClaudeCode(t *testing.T) {
	ws := "/home/dev/src/calc"
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("session.list", map[string]any{"sessions": []map[string]any{
			{"id": "ses-bg", "name": "background prompt one", "workspace_path": ws, "status": "ACTIVE", "updated_at": fixedNow.Add(-14 * time.Second),
				"metadata":   map[string]string{"background": "stopped", "name_source": "user"},
				"has_prompt": true, "first_prompt": "background prompt one", "size_bytes": 177357},
			{"id": "ses-fg", "name": "calc-1220-2011", "workspace_path": ws, "status": "ACTIVE", "updated_at": fixedNow.Add(-25 * time.Second),
				"has_prompt": true, "first_prompt": "hello one\nand a second line", "size_bytes": 159130},
			{"id": "ses-named", "name": "my-1220-2011", "workspace_path": ws, "status": "ACTIVE", "updated_at": fixedNow.Add(-40 * time.Second),
				"metadata": map[string]string{"name_source": "user"}, "has_prompt": true, "first_prompt": "not the title"},
			{"id": "ses-empty", "name": "calc-1220-2012", "workspace_path": ws, "status": "ACTIVE", "updated_at": fixedNow.Add(-30 * time.Second),
				"has_prompt": false},
			{"id": "ses-print", "name": "calc-1220-2013", "workspace_path": ws, "status": "ACTIVE", "updated_at": fixedNow.Add(-20 * time.Second),
				"config": map[string]string{"entrypoint": "sdk-cli"}, "has_prompt": true, "first_prompt": "print prompt"},
		}})
	}, "session_list")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	f.command("/resume")
	if sent := f.link.CallsTo("session.list"); len(sent) == 0 || !strings.Contains(fmt.Sprint(sent[len(sent)-1]), "facts") {
		t.Fatalf("session.list asked without facts: %v", sent)
	}
	s := f.screen()
	want := strings.Join([]string{
		"  ❯ background prompt one",
		"    14 seconds ago · bg · HEAD · 173.2KB",
		"",
		"    hello one",
		"    25 seconds ago · HEAD · 155.4KB",
		"",
		"    my-1220-2011",
		"    40 seconds ago · HEAD",
		"",
		"  space to preview · enter to resume · ctrl+a to show all projects · ctrl+b to only show current branch · ctrl+r to",
		"  rename · ctrl+e to archive · esc to close",
	}, "\n")
	if !strings.Contains(trimRows(s), want) {
		t.Fatalf("picker rows:\n%s\nwant\n%s", s, want)
	}
	for _, bad := range []string{"calc-1220", "print prompt", "not the title", "second line"} {
		if strings.Contains(s, bad) {
			t.Fatalf("%q listed:\n%s", bad, s)
		}
	}
	// 80 columns: the same hint, on more rows (no short form).
	f.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	if s := trimRows(f.screen()); !strings.Contains(s, "  space to preview · enter to resume · ctrl+a to show all projects · ctrl+b to\n  only show current branch · ctrl+r to rename · ctrl+e to archive · esc to\n  close") {
		t.Fatalf("hint at 80 columns:\n%s", s)
	}
}

// The preview pane of a long session starts at its top and scrolls:
// ↓ at the right of the last row while more is below, ↑ on the first
// while more is above; the arrows move a row, the page keys a page,
// Home and End to the ends; the rule, the facts and the keys are its
// last rows (Claude Code 2.1.358, live, 2026-12-28).
func TestResumePreviewScrolls(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptSessions(l)
		var items []map[string]any
		for i := 1; i <= 30; i++ {
			items = append(items,
				map[string]any{"id": fmt.Sprintf("u%d", i), "type": "user_message", "seq": 2 * i, "content": map[string]any{"text": fmt.Sprintf("prompt number %d", i)}},
				map[string]any{"id": fmt.Sprintf("a%d", i), "type": "assistant_message", "seq": 2*i + 1, "content": map[string]any{"text": "OK."}})
		}
		l.Respond("conversation.list", map[string]any{"items": items})
	}, "session_list", "session_rename", "fork")
	f.command("/resume")
	f.key("space")
	rows := strings.Split(trimRows(f.screen()), "\n")
	last := rows[len(rows)-1]
	if !strings.HasSuffix(last, "↓") || strings.Contains(f.screen(), "↑") || !strings.Contains(f.screen(), "❯ prompt number 1\n") {
		t.Fatalf("the pane does not start at the top with ↓ below:\n%s", f.screen())
	}
	f.lacks("esc to go back")
	f.key("down")
	f.mustContain("↑", "↓")
	f.key("end")
	f.mustContain("❯ prompt number 30", "    60 messages · main\n", "    enter to resume · esc to go back", "↑")
	if strings.Contains(f.screen(), "↓") {
		t.Fatalf("↓ at the end:\n%s", f.screen())
	}
	f.key("pgup")
	f.mustContain("↑", "↓")
	f.key("home")
	if strings.Contains(f.screen(), "↑") || !strings.Contains(f.screen(), "❯ prompt number 1\n") {
		t.Fatalf("home did not go to the top:\n%s", f.screen())
	}
}

// Claude Code 2.1.358 (live): `/resume` in a session branched twice lists
// the first branch and the original, each on a row of its own (`say hi
// (Branch)`, `say hi`), with no word for a fork in the row and no `→ to
// expand` in the hint. sxh folded a session and its forks into one row
// (`… · fork`, `→ to expand`).
func TestResumePickerListsForksFlat(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		ws := "/home/dev/src/calc"
		l.Respond("session.list", map[string]any{"sessions": []map[string]any{
			{"id": "ses-1", "name": "say hi (Branch)", "workspace_path": ws, "status": "ACTIVE", "updated_at": fixedNow, "kind": "fork", "parent_session_id": "ses-b"},
			{"id": "ses-b", "name": "say hi (Branch)", "workspace_path": ws, "status": "ACTIVE", "updated_at": fixedNow.Add(-7 * time.Second), "kind": "fork", "parent_session_id": "ses-o"},
			{"id": "ses-o", "name": "say hi", "workspace_path": ws, "status": "ACTIVE", "updated_at": fixedNow.Add(-25 * time.Second)},
		}})
	}, "session_list", "session_rename", "fork")
	f.command("/resume")
	f.mustContain("❯ say hi (Branch)", "7 seconds ago · HEAD", "    say hi\n", "25 seconds ago · HEAD")
	if s := f.screen(); strings.Contains(s, "to expand") || strings.Contains(s, "· fork") {
		t.Fatalf("a fork group in the picker:\n%s", s)
	}
}
