package memory

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

func testEnv() dialogs.Env {
	return dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default(),
		Now: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)}
}

func plain(d *Dialog, w, h int) string {
	return term.StripANSI(strings.Join(d.View(testEnv(), w, h), "\n"))
}

func intent(t *testing.T, cmd tea.Cmd) tea.Msg {
	t.Helper()
	if cmd == nil {
		t.Fatal("no intent")
	}
	return cmd()
}

func TestDecodeProtocolExamples(t *testing.T) {
	var in Instructions
	if err := json.Unmarshal([]byte(`{"files": [
	    {"path": "/home/u/project/AGENTS.md", "scope": "project", "bytes": 2210, "loaded": true},
	    {"path": "/home/u/project/.sxh/rules/go.md", "scope": "rule", "bytes": 0, "loaded": false, "on_demand": true, "globs": ["**/*.go"]}],
	  "diagnostics": [{"path": "/home/u/secret.md", "code": "external_import_untrusted", "message": "…", "imported_by": "/home/u/project/AGENTS.md"}],
	  "total_bytes": 3422}`), &in); err != nil {
		t.Fatal(err)
	}
	if in.TotalBytes != 3422 || !in.Files[1].OnDemand || in.Files[1].Globs[0] != "**/*.go" || in.Diagnostics[0].Code != "external_import_untrusted" {
		t.Fatalf("%+v", in)
	}
	var l List
	if err := json.Unmarshal([]byte(`{"entries": [{"scope": "user", "path": "MEMORY.md", "bytes": 120, "modified_at": "2026-12-02T10:00:00Z"}],
	  "roots": {"project": "/var/lib/sxh/memory/3f1c", "user": "/var/lib/sxh/memory/user/"}, "index_file": "MEMORY.md"}`), &l); err != nil {
		t.Fatal(err)
	}
	if l.Entries[0].ModifiedAt.Hour() != 10 || l.AbsPath("user", "a/b.md") != "/var/lib/sxh/memory/user/a/b.md" || l.AbsPath("nope", "x") != "" {
		t.Fatalf("%+v", l)
	}
}

func TestStatusWording(t *testing.T) {
	for want, f := range map[string]File{
		"loaded":                                  {Loaded: true},
		"loaded (on demand: **/*.go)":             {Loaded: true, OnDemand: true, Globs: []string{"**/*.go"}},
		"loaded (on demand)":                      {Loaded: true, OnDemand: true},
		"not loaded: on demand for *.py, *.pyi":   {OnDemand: true, Globs: []string{"*.py", "*.pyi"}},
		"not loaded: on demand for its directory": {OnDemand: true},
		"not loaded":                              {},
	} {
		if got := status(f); got != want {
			t.Errorf("status(%+v) = %q, want %q", f, got, want)
		}
	}
}

func TestTabsFollowTheData(t *testing.T) {
	in := &Instructions{Files: []File{{Path: "/ws/AGENTS.md", Scope: "project", Bytes: 10, Loaded: true}}}
	mem := &List{Entries: []Entry{{Scope: "project", Path: "MEMORY.md", Bytes: 5}}, Roots: map[string]string{"project": "/mem/p"}, IndexFile: "MEMORY.md"}
	d := New(Data{Instructions: in, Memory: mem, Workspace: "/ws"})
	if got := strings.Join(d.Tabs.Labels, ","); got != "Instructions,Memories" {
		t.Fatalf("tabs %q", got)
	}
	d.HandleAction(testEnv(), keymap.TabsNext, "right")
	// A refresh keeps the selected tab; losing it falls back to the first.
	d.Set(Data{Instructions: in, Memory: mem, Workspace: "/ws"})
	if d.tab() != tabMemories {
		t.Fatalf("tab after Set: %q", d.tab())
	}
	d.Set(Data{Instructions: in, MemoryNote: "memory is off", Workspace: "/ws"})
	if d.tab() != tabInstructions || len(d.Tabs.Labels) != 1 {
		t.Fatalf("tab %q labels %v", d.tab(), d.Tabs.Labels)
	}
	if s := plain(d, 80, 20); !strings.Contains(s, "memory is off") || strings.Contains(s, "Memories") {
		t.Fatalf("note:\n%s", s)
	}
}

func TestIntents(t *testing.T) {
	env := testEnv()
	in := &Instructions{Files: []File{
		{Path: "/ws/AGENTS.md", Scope: "project", Bytes: 10, Loaded: true},
		{Path: "/remote/AGENTS.md", Scope: "user", Bytes: 10, Loaded: true},
	}}
	mem := &List{Entries: []Entry{{Scope: "project", Path: "notes/a.md", Bytes: 5}}, Roots: map[string]string{"project": "/mem/p"}}
	d := New(Data{Instructions: in, Memory: mem, Workspace: "/ws", Local: map[string]bool{"/ws/AGENTS.md": true, "/mem/p/notes/a.md": true}})
	d.View(env, 80, 24)

	// e on a local file asks for the editor; on a remote one it explains.
	_, cmd := d.HandleKey(env, tea.KeyPressMsg{Code: 'e', Text: "e"})
	if e, ok := intent(t, cmd).(Edit); !ok || e.Path != "/ws/AGENTS.md" {
		t.Fatalf("edit intent %#v", e)
	}
	d.HandleAction(env, keymap.SelectNext, "down")
	if _, cmd = d.HandleKey(env, tea.KeyPressMsg{Code: 'e', Text: "e"}); cmd != nil {
		t.Fatal("edit intent for a file that is not on this machine")
	}
	if s := plain(d, 80, 24); !strings.Contains(s, "/remote/AGENTS.md is not on this machine: it lives on the sxh-daemon host") {
		t.Fatalf("flash:\n%s", s)
	}
	// Other keys are swallowed (the pane is modal) and do nothing.
	if handled, cmd := d.HandleKey(env, tea.KeyPressMsg{Code: 'x', Text: "x"}); !handled || cmd != nil {
		t.Fatal("unbound key")
	}

	// Enter on a memory file asks for its content; Show opens it.
	d.HandleAction(env, keymap.TabsNext, "right")
	_, cmd = d.HandleAction(env, keymap.SelectAccept, "enter")
	if g, ok := intent(t, cmd).(Get); !ok || g.Scope != "project" || g.Path != "notes/a.md" {
		t.Fatalf("get intent %#v", g)
	}
	if d.Opened() != "" {
		t.Fatal("detail opened before the content arrived")
	}
	d.Show(Content{Scope: "project", Path: "notes/a.md", Content: "line one\n\tindented\x1b[2J\n", Bytes: 5})
	if scope, path, ok := d.OpenedMemory(); !ok || scope != "project" || path != "notes/a.md" {
		t.Fatalf("opened %q %q %v", scope, path, ok)
	}
	s := plain(d, 80, 24)
	if !strings.Contains(s, "line one") || !strings.Contains(s, "      indented") || strings.Contains(s, "[2J") {
		t.Fatalf("content:\n%s", s)
	}
	// Delete: ask, keep, ask again, confirm.
	d.HandleAction(env, keymap.SelectChoose, "2")
	if s = plain(d, 80, 24); !strings.Contains(s, "Delete memory notes/a.md?") {
		t.Fatalf("confirm:\n%s", s)
	}
	if _, cmd = d.HandleAction(env, keymap.SelectAccept, "enter"); cmd != nil {
		t.Fatal("the default answer must keep the file")
	}
	if _, _, ok := d.OpenedMemory(); !ok {
		t.Fatal("keeping returns to the file")
	}
	d.View(env, 80, 24)
	d.HandleAction(env, keymap.SelectChoose, "2")
	d.View(env, 80, 24)
	_, cmd = d.HandleAction(env, keymap.SelectChoose, "2")
	if del, ok := intent(t, cmd).(Delete); !ok || del.Scope != "project" || del.Path != "notes/a.md" {
		t.Fatalf("delete intent %#v", del)
	}
	d.Back()
	if d.Opened() != "" {
		t.Fatal("Back must return to the list")
	}
}

func TestFramesFitEverySize(t *testing.T) {
	env := testEnv()
	in := &Instructions{TotalBytes: 1 << 20}
	for i := 0; i < 30; i++ {
		in.Files = append(in.Files, File{Path: "/ws/docs/" + strings.Repeat("long-name-", i%5+1) + ".md", Scope: []string{"user", "project", "rule"}[i%3],
			Bytes: int64(i) * 1000, Loaded: i%2 == 0, OnDemand: i%3 == 2, Globs: []string{"**/*.go"}, ImportedBy: "/ws/AGENTS.md"})
	}
	in.Diagnostics = []Diagnostic{{Path: "/x", Code: "too_large", Message: strings.Repeat("big ", 60)}}
	d := New(Data{Instructions: in, Workspace: "/ws"})
	for _, sz := range [][2]int{{120, 40}, {80, 24}, {60, 20}, {40, 12}, {20, 6}} {
		for step := 0; step < 34; step++ {
			lines := d.View(env, sz[0], sz[1])
			if len(lines) > sz[1] {
				t.Fatalf("%dx%d: %d lines", sz[0], sz[1], len(lines))
			}
			for _, l := range lines {
				if term.Width(term.StripANSI(l)) > sz[0] {
					t.Fatalf("%dx%d: line too wide: %q", sz[0], sz[1], term.StripANSI(l))
				}
			}
			d.HandleAction(env, keymap.SelectNext, "down")
		}
		d.HandleAction(env, keymap.SelectAccept, "enter") // the diagnostics
		if lines := d.View(env, sz[0], sz[1]); len(lines) > sz[1] {
			t.Fatalf("%dx%d detail: %d lines", sz[0], sz[1], len(lines))
		}
		d.Back()
	}
}

// MEM-05: every warning sxhd reports is shown, with the file it is about,
// and the new sources have their own groups.
func TestEveryDiagnosticCodeIsShown(t *testing.T) {
	codes := []string{"too_large", "truncated", "budget_exceeded", "import_cycle", "depth_exceeded",
		"external_import_untrusted", "import_not_found", "unreadable", "excluded"}
	in := &Instructions{TotalBytes: 2048, BudgetBytes: 160000, BudgetSource: "context_window", Files: []File{
		{Path: "/etc/sxh/instructions.md", Scope: "managed", Bytes: 10, Loaded: true},
		{Path: "/home/u/.config/sxh/rules/a.md", Scope: "user_rule", Bytes: 10, Loaded: true},
		{Path: "/ws/AGENTS.md", Scope: "project", Bytes: 2028, Loaded: true},
	}}
	for _, c := range codes {
		in.Diagnostics = append(in.Diagnostics, Diagnostic{Path: "/ws/docs/" + c + ".md", Code: c, Message: "why " + c})
	}
	d := New(Data{Instructions: in, Workspace: "/ws", Home: "/home/u"})
	list := plain(d, 110, 40)
	for _, want := range []string{"Managed instructions", "User rules", "Project instructions", "9 diagnostics",
		"budget 156.2KB, 20% of the context window"} {
		if !strings.Contains(list, want) {
			t.Fatalf("list lacks %q:\n%s", want, list)
		}
	}
	if strings.Index(list, "Managed instructions") > strings.Index(list, "User rules") ||
		strings.Index(list, "User rules") > strings.Index(list, "Project instructions") {
		t.Fatalf("the groups are not in resolution order:\n%s", list)
	}
	env := testEnv()
	for i := 0; i < 3; i++ {
		d.HandleAction(env, keymap.SelectNext, "down")
	}
	d.HandleAction(env, keymap.SelectAccept, "enter")
	detail := plain(d, 110, 60)
	for _, c := range codes {
		if !strings.Contains(detail, "docs/"+c+".md") || !strings.Contains(detail, c+" · why "+c) {
			t.Fatalf("detail lacks %s:\n%s", c, detail)
		}
	}
}
