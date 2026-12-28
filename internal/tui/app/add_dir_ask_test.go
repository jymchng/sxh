package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// TOOL-75: /add-dir <path> checks the path first, then asks Claude Code's
// "Yes, for this session / Yes, and remember this directory / No".
func TestAddDirAsksFirst(t *testing.T) {
	var saved []any
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Handle("session.add_dir", func(p any) (any, error) {
			m := p.(map[string]any)
			path := m["path"].(string)
			if path == "/nope" {
				return nil, &daemonlink.RPCError{Code: -32602, Message: "Path /nope was not found."}
			}
			return map[string]any{"primary": "/home/dev/src/calc", "roots": []string{}, "added": path}, nil
		})
		l.Handle("settings.update", func(p any) (any, error) {
			saved = append(saved, p.(map[string]any)["value"])
			return map[string]any{"scope": "local", "changed": true}, nil
		})
	}), append([]string{"workspace_roots", "add_dir_check"}, recFeatures...)...)

	f.command("/add-dir /nope")
	wantRecord(t, f, "add-dir", "/nope", "Path /nope was not found.", "", false)
	if f.topID() != "" {
		t.Fatalf("a bad path asked: top %q", f.topID())
	}

	f.command("/add-dir /opt/lib")
	if f.topID() != addDirAskID {
		t.Fatalf("top %q", f.topID())
	}
	f.mustContain("Add directory to workspace", "/opt/lib", "Yes, for this session", "Yes, and remember this directory", "No")
	f.key("esc")
	wantRecord(t, f, "add-dir", "/opt/lib", "Did not add /opt/lib as a working directory.", "", false)

	f.command("/add-dir /opt/lib")
	f.key("enter")
	wantRecord(t, f, "add-dir", "/opt/lib", "Added /opt/lib as a working directory for this session · /permissions to manage", "", false)
	if len(saved) != 0 {
		t.Fatal("a session-only addition was saved")
	}

	f.command("/add-dir /opt/lib")
	f.key("down")
	f.key("enter")
	wantRecord(t, f, "add-dir", "/opt/lib", "Added /opt/lib as a working directory and saved to local settings · /permissions to manage", "", false)
	if len(saved) != 1 {
		t.Fatalf("settings.update calls: %v", saved)
	}
	n := 0
	for _, c := range f.link.CallsTo("session.add_dir") {
		if len(c.Args) > 0 && strings.Contains(fmt.Sprint(c.Args[len(c.Args)-1]), "check:true") {
			n++
		}
	}
	if n != 4 {
		t.Fatalf("check calls = %d", n)
	}
}

// TOOL-76: the /add-dir dialog completes directory names.
func TestDirSuggest(t *testing.T) {
	base := t.TempDir()
	for _, d := range []string{"alpha", "Alps", "beta", ".hidden"} {
		if err := os.Mkdir(filepath.Join(base, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(base, "alfile"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	got := dirSuggest("al", base, "")
	if len(got) != 2 || got[0].Display != "Alps/" || got[1].Display != "alpha/" || got[1].Value != filepath.Join(base, "alpha")+"/" {
		t.Fatalf("al: %+v", got)
	}
	if got := dirSuggest(base+"/b", "/", ""); len(got) != 1 || got[0].Display != "beta/" {
		t.Fatalf("abs: %+v", got)
	}
	if got := dirSuggest(".", base, ""); len(got) != 0 {
		t.Fatalf("hidden shown: %+v", got)
	}
}

func TestAddDirDialogTabCompletes(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(nil), append([]string{"workspace_roots"}, recFeatures...)...)
	dir := shortTempDir(t) // the completed path is read off an 80-column field
	if err := os.Mkdir(filepath.Join(dir, "project"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.command("/add-dir")
	f.typeText(dir + "/pro")
	f.mustContain("project/", "tab to complete")
	f.key("tab")
	f.mustContain(dir + "/project/")
	if !strings.Contains(f.screen(), "Directory path") {
		t.Fatalf("no field label:\n%s", f.screen())
	}
}

// Claude Code asks "Adding a new directory:" before an untrusted
// directory is added; "No, leave it out" keeps "Did not add <path> as a
// working directory." with the path as typed.
func TestAddDirAsksForTrust(t *testing.T) {
	trusted := false
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Handle("session.add_dir", func(p any) (any, error) {
			return map[string]any{"primary": "/home/dev/src/calc", "roots": []string{}, "added": p.(map[string]any)["path"]}, nil
		})
		l.Handle("workspace.trust.get", func(any) (any, error) {
			return map[string]any{"path": "/opt/lib", "trusted": trusted, "required": true, "repo_root": "/opt",
				"disclosures": map[string]any{"allow_rules": map[string]any{"count": 2, "items": []string{"Bash(make *)", "Read"}, "sources": []string{".sxh/settings.json"}},
					"additional_directories": map[string]any{"count": 0, "items": []string{}, "sources": []string{}},
					"hook_sources":           []string{".sxh/settings.json"}, "command_helper_sources": []string{}, "settings_files": []string{".sxh/settings.json"}}}, nil
		})
		l.Handle("workspace.trust.set", func(any) (any, error) {
			trusted = true
			return map[string]any{"path": "/opt/lib", "trusted": true}, nil
		})
	}), append([]string{"workspace_roots", "add_dir_check", "workspace_trust"}, recFeatures...)...)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/add-dir /opt/lib")
	if f.topID() != addDirTrustID {
		t.Fatalf("top %q", f.topID())
	}
	// Claude Code 2.1.341 (live, captures/cc-2.1.341/slash-mz/cc-add-dir-*):
	// the folder's settings are not named (they do not apply to an added
	// directory), and the guide follows the paragraph after a blank line.
	// Claude Code 2.1.358: the rule over it is `▔` (OWN-122).
	if scr := f.screen(); !strings.Contains(scr, strings.Repeat("▔", 20)+"\n   Adding a new directory:") {
		t.Fatalf("the rule over the question:\n%s", scr)
	}
	f.mustContain("Adding a new directory:", "/opt/lib", "This directory is part of the repository at /opt.",
		"Your answer holds for this session.", "everything below it.\n\n   Learn more: https://code.claude.com/docs/en/permissions\n\n   ❯ No, leave it out", "Yes, add it")
	for _, no := range []string{"1. No", "pre-approves", "configures hooks", "These will apply", "Trusting it loads"} {
		if strings.Contains(f.screen(), no) {
			t.Fatalf("%q in:\n%s", no, f.screen())
		}
	}
	f.key("2") // no numbers: a digit decides nothing
	if f.topID() != addDirTrustID {
		t.Fatalf("a digit answered: top %q", f.topID())
	}
	f.key("enter") // "No, leave it out" has the focus
	wantRecord(t, f, "add-dir", "/opt/lib", "Did not add /opt/lib as a working directory.", "", false)
	f.command("/add-dir /opt/lib")
	f.key("down")
	f.key("enter")
	if !trusted || f.topID() != addDirAskID {
		t.Fatalf("trusted %v top %q", trusted, f.topID())
	}
}

// TestAddDirInsideTexts (CMD-114, CMD-115): Claude Code 2.1.341's texts
// for /add-dir of a folder inside the working directory, by what the
// session loads from it, with the folder named as typed.
func TestAddDirInsideTexts(t *testing.T) {
	f := rootsFixture(t)
	r := workspaceRoots{Primary: "/home/dev/src/calc", Inside: "/home/dev/src/calc/sub"}
	head := "./sub/ is inside the current working directory ~/src/calc; "
	for _, c := range []struct {
		loads    []string
		included bool
		want     string
	}{
		{[]string{"skills", "agents"}, false, "loading its skills, commands, and agents for this session."},
		{[]string{"skills", "agents"}, true, "its skills, commands, and agents are already included for this session."},
		{[]string{"skills"}, false, "loading its skills and commands for this session."},
		{[]string{"agents"}, true, "its agents are already included for this session."},
		{nil, false, "skills, commands, and agents from additional directories are disabled in this session, so nothing was loaded."},
	} {
		r.Loads, r.Included = c.loads, c.included
		got, ok := f.m.insideCwdText("/home/dev/src/calc/sub", "./sub/", r)
		if !ok || got != head+c.want {
			t.Errorf("%v %v: %q", c.loads, c.included, got)
		}
	}
	// An older daemon says nothing of loading: nothing was loaded.
	if got, _ := f.m.insideCwdText("/home/dev/src/calc/sub", "", workspaceRoots{Primary: "/home/dev/src/calc"}); !strings.HasSuffix(got, "so nothing was loaded.") || !strings.HasPrefix(got, "~/src/calc/sub is inside") {
		t.Errorf("older daemon: %q", got)
	}
	// The primary folder itself, as typed.
	if got := f.m.addDirOutcome("/home/dev/src/calc", ".", workspaceRoots{Primary: "/home/dev/src/calc"}, nil); got != ". is already the current working directory." {
		t.Errorf("primary: %q", got)
	}
}

// TestAgentTypesAvailableRow (CMD-116): new agent types announced to the
// model show Claude Code 2.1.341's "⎿  1 agent type available".
func TestAgentTypesAvailableRow(t *testing.T) {
	f := rootsFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.emit(f.eph("agents.announced", map[string]any{"count": 1}), f.eph("skills.announced", map[string]any{"count": 2}))
	f.mustContain("⎿ \u00a01 agent type available")
	f.mustContain("⎿ \u00a02 skills available")
}

// announcedUser adds the user row of a turn. Items carry their
// conversation seq (1, 2, …), not the event's sequence, as the daemon's
// do.
func announcedUser(f *fixture, turn, text string) {
	ev := f.ev("message.created", map[string]any{"item_id": turn + "-u", "turn_id": turn, "type": state.ItemUser})
	ev.Item = item(turn+"-u", turn, state.ItemUser, 1, map[string]any{"text": text})
	f.emit(ev)
}

// announcedReply adds the assistant's answer (conversation seq 2).
func announcedReply(f *fixture, turn, text string) state.Event {
	ev := f.ev("message.created", map[string]any{"item_id": turn + "-a", "turn_id": turn, "type": state.ItemAssistant})
	ev.Item = item(turn+"-a", turn, state.ItemAssistant, 2, map[string]any{"text": text})
	return ev
}

// rowsAfter returns the n screen rows after the first row containing
// want.
func rowsAfter(t *testing.T, screen, want string, n int) []string {
	t.Helper()
	ls := strings.Split(screen, "\n")
	for i, l := range ls {
		if strings.Contains(l, want) {
			return append([]string(nil), ls[i+1:min(i+1+n, len(ls))]...)
		}
	}
	t.Fatalf("no row %q in\n%s", want, screen)
	return nil
}

// OWN-069 (CMD-116): Claude Code 2.1.341 hangs "⎿  1 agent type
// available" and "⎿  2 skills available" right under the prompt, agent
// types first, with no blank row above or between them (captures
// cc-2.1.341/slash-a-l/add-dir-skills.txt, skill-invocation/
// 13-queued-done.txt); a blank row then separates the answer.
func TestAnnouncedRowsHangUnderThePrompt(t *testing.T) {
	// 40 columns: the prompt wraps. late: the answer is already there
	// when the announcements arrive.
	for _, c := range []struct {
		w    int
		late bool
	}{{120, false}, {40, false}, {120, true}} {
		f := newTUI4Fixture(t, scriptRoots, "workspace_roots", "announced_rows")
		f.send(tea.WindowSizeMsg{Width: c.w, Height: 40})
		announcedUser(f, "turn-1", "hello again, use the skill and the components to revamp this website")
		if c.late {
			f.emit(announcedReply(f, "turn-1", "Done."))
		}
		f.emit(f.ev("agents.announced", map[string]any{"count": 1, "turn_id": "turn-1"}),
			f.ev("skills.announced", map[string]any{"count": 2, "turn_id": "turn-1"}))
		if !c.late {
			f.emit(announcedReply(f, "turn-1", "Done."))
		}
		got := rowsAfter(t, f.screen(), "website", 4)
		want := []string{"  ⎿ \u00a01 agent type available", "  ⎿ \u00a02 skills available", "", "● Done."}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("%+v: rows under the prompt %q, want %q\n%s", c, got, want, f.screen())
		}
	}
}

// OWN-069: the row is placed by the announcement's sequence, so one read
// back after the answer exists (resume: events.replay on attach, as
// Claude Code shows it again in skill-invocation/16-resumed.txt) still
// lands under its prompt, once, even though the snapshot's cursor is past
// it; the ctrl+o transcript view shows it the same way.
func TestAnnouncedRowSurvivesResume(t *testing.T) {
	f := newTUI4Fixture(t, scriptRoots, "workspace_roots", "announced_rows")
	f.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	announcedUser(f, "turn-1", "/my-skill Queued Quentin")
	announced := f.ev("skills.announced", map[string]any{"count": 1, "turn_id": "turn-1"})
	f.emit(announced, announcedReply(f, "turn-1", "Ahoy, Queued Quentin!"))
	f.link.Respond("events.replay", map[string]any{"events": []any{announced.Envelope}})
	// The resumed session's snapshot: the daemon's items, not the row
	// this client built.
	var items []state.Item
	for _, it := range f.m.s.Items() {
		if !strings.HasPrefix(it.ID, "announced-") {
			items = append(items, *it)
		}
	}
	var turns []state.Turn
	for _, t := range f.m.s.Turns() {
		turns = append(turns, *t)
	}
	f.m.tr.Sync(f.m.s, f.m.s.Load(state.Snapshot{Session: f.m.s.Info(), Items: items, Turns: turns, Cursor: announced.Sequence + 5}))
	f.run(f.m.runAttachHooks(), 0)
	f.run(f.m.runAttachHooks(), 0)
	if n := strings.Count(f.screen(), "skill available"); n != 1 {
		t.Fatalf("%d rows\n%s", n, f.screen())
	}
	want := []string{"  ⎿ \u00a01 skill available", "", "● Ahoy, Queued Quentin!"}
	if got := rowsAfter(t, f.screen(), "Queued Quentin", 3); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("rows %q\n%s", got, f.screen())
	}
	args := f.link.CallsTo("events.replay")[0].Args[0].(map[string]any)
	if ty, _ := args["types"].([]string); strings.Join(ty, ",") != "agents.announced,skills.announced" {
		t.Fatalf("events.replay %v", args)
	}
	f.key("ctrl+o")
	if got := rowsAfter(t, f.screen(), "Queued Quentin", 1); len(got) != 1 || got[0] != "  ⎿ \u00a01 skill available" {
		t.Fatalf("ctrl+o: %q\n%s", got, f.screen())
	}
}

// TestRootsChangedRefreshesTheMenu (CMD-115): after /add-dir the "/"
// menu lists the folder's commands and skills at once, as Claude Code
// 2.1.341 does: workspace.roots_changed fetches commands.list again.
func TestRootsChangedRefreshesTheMenu(t *testing.T) {
	f := newTUI4Fixture(t, scriptRoots, "workspace_roots", "commands")
	before := len(f.link.CallsTo("commands.list"))
	f.emit(f.ev("workspace.roots_changed", map[string]any{"session_id": "ses-1", "roots": []string{}, "loaded": "/home/dev/src/calc/sub"}))
	if after := len(f.link.CallsTo("commands.list")); after != before+1 {
		t.Fatalf("commands.list calls: %d, then %d", before, after)
	}
}
