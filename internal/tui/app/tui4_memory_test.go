package app

import (
	"errors"
	"os/exec"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// /memory, /init, /remember, /output-style, /add-dir and /remove-dir
// (CMD-34, CMD-35, CMD-41, MEM-11, MEM-12, MEM-14, MEM-17) against a
// scripted FakeLink. The same commands run against a real daemon in
// tui4_daemon_test.go.

const (
	memUserRoot    = "/var/lib/sxh/memory/user"
	memProjectRoot = "/var/lib/sxh/memory/3f1c9a2b7d4e5f60"
)

func instructionFiles() obj {
	return obj{
		"files": []obj{
			{"path": "/home/dev/.sxh/AGENTS.md", "scope": "user", "bytes": 412, "loaded": true},
			{"path": "/home/dev/src/calc/AGENTS.md", "scope": "project", "bytes": 2210, "loaded": true},
			{"path": "/home/dev/src/calc/docs/style.md", "scope": "project", "bytes": 65536, "loaded": true,
				"imported_by": "/home/dev/src/calc/AGENTS.md", "truncated": true},
			{"path": "/home/dev/src/calc/docs/naming.md", "scope": "project", "bytes": 300, "loaded": true,
				"imported_by": "/home/dev/src/calc/docs/style.md"},
			{"path": "/home/dev/src/calc/CLAUDE.local.md", "scope": "local", "bytes": 90, "loaded": true},
			{"path": "/home/dev/src/calc/.sxh/rules/go.md", "scope": "rule", "bytes": 0, "loaded": false,
				"on_demand": true, "globs": []string{"**/*.go", "go.mod"}},
		},
		"diagnostics": []obj{
			{"path": "/home/dev/secret.md", "code": "external_import_untrusted",
				"message": "import outside the repository\x1b[31m is not loaded", "imported_by": "/home/dev/src/calc/AGENTS.md"},
		},
		"total_bytes": 68548,
	}
}

func memoryEntries() []obj {
	return []obj{
		{"scope": "user", "path": "MEMORY.md", "bytes": 120, "modified_at": "2026-12-02T10:00:00Z"},
		{"scope": "project", "path": "MEMORY.md", "bytes": 96, "modified_at": "2026-12-02T11:58:00Z"},
		{"scope": "project", "path": "topics/build.md", "bytes": 2048, "modified_at": "2026-12-01T09:30:00Z"},
	}
}

func scriptMemory(l *daemonlink.FakeLink) {
	l.Respond("instructions.list", instructionFiles())
	l.Respond("memory.list", obj{"entries": memoryEntries(), "index_file": "MEMORY.md",
		"roots": obj{"user": memUserRoot, "project": memProjectRoot}})
	l.Handle("memory.get", func(p any) (any, error) {
		return obj{"content": "# Build notes\n\n- 2026-12-01: run `make check` before pushing\n- 2026-12-02: the\x1b[2J calc tests need CGO_ENABLED=0\n",
			"bytes": 2048, "modified_at": "2026-12-01T09:30:00Z"}, nil
	})
	l.Handle("memory.delete", func(p any) (any, error) {
		return obj{"deleted": []string{"topics/build.md"}}, nil
	})
}

// localFiles makes exactly the given path prefixes exist on "this
// machine" for the test.
func localFiles(t *testing.T, prefixes ...string) {
	t.Helper()
	old := statLocal
	statLocal = func(p string) bool {
		for _, pre := range prefixes {
			if strings.HasPrefix(p, pre) {
				return true
			}
		}
		return false
	}
	t.Cleanup(func() { statLocal = old })
}

// captureEditor replaces the editor launch: it records the commands and
// reports exit with err.
func captureEditor(t *testing.T, err error) *[]*exec.Cmd {
	t.Helper()
	var ran []*exec.Cmd
	old := execEditor
	execEditor = func(c *exec.Cmd, done func(error) tea.Msg) tea.Cmd {
		ran = append(ran, c)
		return func() tea.Msg { return done(err) }
	}
	t.Cleanup(func() { execEditor = old })
	return &ran
}

func memoryFixture(t *testing.T) *fixture {
	localFiles(t, "/home/dev/", "/var/lib/sxh/memory/")
	return newTUI4Fixture(t, scriptMemory, "instructions", "memory")
}

// noEnsure keeps the tests off the file system: missing files are not
// created.
func noEnsure(t *testing.T, readOnly bool) *[]string {
	t.Helper()
	var made []string
	old := ensureLocal
	ensureLocal = func(p string, dir bool) (bool, error) {
		made = append(made, p)
		return readOnly, nil
	}
	t.Cleanup(func() { ensureLocal = old })
	return &made
}

func TestGoldenMemoryInstructions(t *testing.T) {
	goldens(t, "memory-instructions", memoryFixture, func(f *fixture) {
		f.command("/memory")
		f.key("down")
	})
}

// /memory as Claude Code 2.1.337: "Memory", the Auto-memory toggle, the
// files (User instructions, Project instructions, other files by path,
// imports as "L <file>  @-imported"), "Open auto-memory folder", Learn
// more.
func TestMemoryInstructionsTab(t *testing.T) {
	f := memoryFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/memory")
	if f.topID() != "memory" {
		t.Fatalf("top %q", f.topID())
	}
	f.mustContain("Memory", "Auto-memory", "on",
		"User instructions", "Saved in ~/.sxh/AGENTS.md",
		"Project instructions", "Checked in at ./AGENTS.md",
		"L ./docs/style.md", "@-imported", "  L ./docs/naming.md", "./CLAUDE.local.md",
		"Open auto-memory folder", "Learn more: https://github.com/jymchng/sxh/blob/main/docs/protocol/memory.md",
		"↑/↓ to navigate · Space to toggle · Esc to close")
	for _, gone := range []string{"Memories", "go.md", "secret.md", "Instructions  "} {
		if strings.Contains(f.screen(), gone) {
			t.Fatalf("%q shown:\n%s", gone, f.screen())
		}
	}
	if s := f.screen(); strings.Index(s, "User instructions") > strings.Index(s, "Project instructions") {
		t.Fatalf("files out of order:\n%s", s)
	}
	f.key("down")
	f.mustContain("↑/↓ to navigate · Enter to select · Esc to close")
}

// Missing user and project files are offered (and created when opened);
// outside a git repository the project file is "Saved in".
func TestMemoryMissingFilesAreOffered(t *testing.T) {
	localFiles(t, "/home/dev/.sxh/", "/home/dev/src/calc/AGENTS.md") // no .git
	made := noEnsure(t, false)
	captureEditor(t, nil)
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("instructions.list", obj{"files": []obj{}, "diagnostics": []obj{}, "total_bytes": 0})
		l.Respond("memory.list", obj{"entries": []obj{}, "roots": obj{}, "index_file": "MEMORY.md"})
	}, "instructions", "memory")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/memory")
	f.mustContain("User instructions", "Saved in ~/.sxh/AGENTS.md", "Project instructions", "Saved in ./AGENTS.md")
	if strings.Contains(f.screen(), "auto-memory folder") {
		t.Fatalf("folder offered without a root:\n%s", f.screen())
	}
	f.key("down")
	f.key("down")
	f.key("enter")
	if len(*made) != 1 || (*made)[0] != "/home/dev/src/calc/AGENTS.md" {
		t.Fatalf("created %v", *made)
	}
}

// Enter opens the file in the editor and closes the dialog; the record
// (system) is "Opened <path>" with Claude Code's editor hint.
func TestMemoryEditOpensEditorAndRereads(t *testing.T) {
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "myedit --wait")
	noEnsure(t, false)
	ran := captureEditor(t, nil)
	localFiles(t, "/home/dev/", "/var/lib/sxh/memory/")
	f := newTUI4Fixture(t, withRecords(scriptMemory), append([]string{"instructions", "memory"}, recFeatures...)...)
	f.command("/memory")
	f.key("down")
	f.key("enter") // User instructions
	if len(*ran) != 1 {
		t.Fatalf("editor ran %d times", len(*ran))
	}
	if got := strings.Join((*ran)[0].Args, " "); got != "myedit --wait /home/dev/.sxh/AGENTS.md" {
		t.Fatalf("editor command %q", got)
	}
	if f.topID() == "memory" {
		t.Fatal("dialog still open")
	}
	wantRecord(t, f, "memory", "", "Opened ~/.sxh/AGENTS.md\n\n> Using $EDITOR=\"myedit --wait\". To change editor, set $EDITOR or $VISUAL environment variable.", "system", false)

	// No variable: the other hint; the auto-memory folder opens too.
	t.Setenv("EDITOR", "")
	f.command("/memory")
	for i := 0; i < 7; i++ {
		f.key("down")
	}
	f.key("enter")
	if last := (*ran)[len(*ran)-1].Args; last[len(last)-1] != memProjectRoot {
		t.Fatalf("folder: %v", last)
	}
	wantRecord(t, f, "memory", "", "Opened "+memProjectRoot+"\n\n> To use a different editor, set the $EDITOR or $VISUAL environment variable.", "system", false)
}

func TestMemoryEditorFailureIsShown(t *testing.T) {
	noEnsure(t, true)
	localFiles(t, "/home/dev/", "/var/lib/sxh/memory/")
	captureEditor(t, errors.New("exit status 1"))
	f := newTUI4Fixture(t, withRecords(scriptMemory), append([]string{"instructions", "memory"}, recFeatures...)...)
	f.command("/memory")
	f.key("down")
	f.key("enter")
	wantRecord(t, f, "memory", "", "Couldn't open ~/.sxh/AGENTS.md: exit status 1", "system", false)
	// No editor: Claude Code's text, with the read-only note.
	captureEditor(t, &exec.Error{Name: "vi", Err: exec.ErrNotFound})
	f.command("/memory")
	f.key("down")
	f.key("enter")
	wantRecord(t, f, "memory", "", "Couldn't open ~/.sxh/AGENTS.md in an editor. If no editor is configured, set $EDITOR or $VISUAL, then run /memory again.\n\n> This file is read-only, so your changes may not save. Check its permissions.", "system", false)
}

func TestMemoryFilesOnTheDaemonHost(t *testing.T) {
	ran := captureEditor(t, nil)
	noEnsure(t, false)
	localFiles(t) // nothing is on this machine
	f := newTUI4Fixture(t, withRecords(scriptMemory), append([]string{"instructions", "memory"}, recFeatures...)...)
	f.command("/memory")
	f.key("down")
	f.key("enter")
	wantRecord(t, f, "memory", "", "Couldn't open ~/.sxh/AGENTS.md: it is not on this machine (it lives on the sxh-daemon host)", "system", false)
	if len(*ran) != 0 {
		t.Fatalf("editor ran for a file that is not here: %v", (*ran)[0].Args)
	}
}

func TestEditorCommandFallsBackToVi(t *testing.T) {
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "")
	if c := memoryEditorCmd("/x/AGENTS.md"); strings.Join(c.Args, " ") != "vi /x/AGENTS.md" {
		t.Fatalf("fallback %v", c.Args)
	}
	t.Setenv("VISUAL", "code -w")
	t.Setenv("EDITOR", "nano")
	if c := memoryEditorCmd("/x/AGENTS.md"); strings.Join(c.Args, " ") != "code -w /x/AGENTS.md" {
		t.Fatalf("VISUAL %v", c.Args)
	}
	if h := editorHint(); h != `> Using $VISUAL="code -w". To change editor, set $EDITOR or $VISUAL environment variable.` {
		t.Fatalf("hint %q", h)
	}
}

// Space toggles Auto-memory (autoMemoryEnabled in the user settings).
func TestMemoryAutoMemoryToggle(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptMemory(l)
		l.Respond("settings.update", obj{})
	}, "instructions", "memory")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/memory")
	f.typeText(" ")
	var p struct {
		Scope, Key, Op string
		Value          bool
	}
	lastParams(t, f.link, "settings.update", &p)
	if p.Scope != "user" || p.Key != "autoMemoryEnabled" || p.Op != "set" || p.Value {
		t.Fatalf("params %+v", p)
	}
	f.mustContain("Auto-memory", "off")
	f.key("enter")
	lastParams(t, f.link, "settings.update", &p)
	if !p.Value {
		t.Fatalf("second toggle %+v", p)
	}
}

func TestMemoryDisabledHidesTheMemoriesTab(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptMemory(l)
		l.Handle("memory.list", func(any) (any, error) {
			return nil, &daemonlink.RPCError{Method: "memory.list", Code: daemonlink.CodeUnavailable, Message: "memory is disabled"}
		})
	}, "instructions", "memory")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/memory")
	f.mustContain("User instructions", "Auto-memory", "off · disabled in sxh-daemon")
	if strings.Contains(f.screen(), "auto-memory folder") {
		t.Fatalf("folder offered although memory is disabled:\n%s", f.screen())
	}
	f.typeText(" ")
	if len(f.link.CallsTo("settings.update")) != 0 {
		t.Fatal("toggle saved while memory is disabled")
	}
}

func TestMemoryListErrorIsShown(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptMemory(l)
		l.Handle("memory.list", func(any) (any, error) { return nil, errors.New("database is locked") })
		l.Handle("instructions.list", func(any) (any, error) { return nil, errors.New("session not found") })
	}, "instructions", "memory")
	f.command("/memory")
	if f.topID() != "notice" {
		t.Fatalf("top %q", f.topID())
	}
	f.mustContain("instructions.list failed: session not found", "memory.list failed: database is locked")
}

func TestMemoryGates(t *testing.T) {
	// Closed: the command says what it needs.
	g := newTUI4Fixture(t, nil)
	g.command("/memory")
	if g.topID() != "" || !strings.Contains(g.toastText(), "needs daemon instructions or memory support") {
		t.Fatalf("closed gate: top %q toast %q", g.topID(), g.toastText())
	}
	// Only memory: the default files and the folder.
	f := newTUI4Fixture(t, scriptMemory, "memory")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/memory")
	f.mustContain("User instructions", "Open auto-memory folder")
	if n := len(f.link.CallsTo("instructions.list")); n != 0 {
		t.Fatalf("instructions.list called with its gate closed")
	}
	// Only instructions.
	h := newTUI4Fixture(t, scriptMemory, "instructions")
	h.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	h.command("/memory")
	h.mustContain("User instructions", "./CLAUDE.local.md")
	if n := len(h.link.CallsTo("memory.list")); n != 0 {
		t.Fatalf("memory.list called with its gate closed")
	}
}

func TestMemoryUpdatedEventRereadsTheLists(t *testing.T) {
	f := memoryFixture(t)
	f.emit(f.ev("memory.updated", obj{"scope": "project", "path": "MEMORY.md", "op": "updated", "by": "model"}))
	if n := len(f.link.CallsTo("memory.list")); n != 0 {
		t.Fatalf("memory.list read without an open pane")
	}
	f.command("/memory")
	f.emit(f.ev("memory.updated", obj{"scope": "project", "path": "MEMORY.md", "op": "updated", "by": "model"}))
	if n := len(f.link.CallsTo("memory.list")); n != 2 {
		t.Fatalf("memory.list calls after memory.updated: %d, want 2", n)
	}
}

// ---- /init ----

func scriptInit(exists bool) func(l *daemonlink.FakeLink) {
	return func(l *daemonlink.FakeLink) {
		target := "AGENTS.md"
		l.Respond("instructions.init_prompt", obj{"prompt": "Please analyze this codebase and write " + target + ".", "target": target, "exists": exists})
	}
}

func submitted(l *daemonlink.FakeLink) []string {
	var out []string
	for _, c := range l.CallsTo("turn.submit") {
		out = append(out, c.Args[1].(string))
	}
	return out
}

func TestGoldenInit(t *testing.T) {
	goldens(t, "init-exists", func(t *testing.T) *fixture { return newTUI4Fixture(t, scriptInit(true), "instructions") },
		func(f *fixture) { f.command("/init") })
}

func TestInitSubmitsTheDaemonPrompt(t *testing.T) {
	f := newTUI4Fixture(t, scriptInit(false), "instructions")
	f.command("/init")
	if got := submitted(f.link); len(got) != 1 || got[0] != "Please analyze this codebase and write AGENTS.md." {
		t.Fatalf("submitted %q", got)
	}
	if f.toastText() != "Asking the model to write AGENTS.md" {
		t.Fatalf("toast %q", f.toastText())
	}
	var p struct {
		SessionID string `json:"session_id"`
	}
	lastParams(t, f.link, "instructions.init_prompt", &p)
	if p.SessionID != "ses-1" {
		t.Fatalf("params %+v", p)
	}
}

func TestInitSaysWhenTheFileExists(t *testing.T) {
	f := newTUI4Fixture(t, scriptInit(true), "instructions")
	f.command("/init")
	if f.toastText() != "AGENTS.md exists: the model will suggest changes to it" {
		t.Fatalf("toast %q", f.toastText())
	}
	if got := submitted(f.link); len(got) != 1 {
		t.Fatalf("submitted %q", got)
	}
}

func TestInitErrorsAndGate(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Handle("instructions.init_prompt", func(any) (any, error) { return nil, errors.New("session not found") })
	}, "instructions")
	f.command("/init")
	if f.toastText() != "instructions.init_prompt failed: session not found" || len(submitted(f.link)) != 0 {
		t.Fatalf("toast %q submitted %q", f.toastText(), submitted(f.link))
	}
	e := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("instructions.init_prompt", obj{"prompt": "  ", "target": "AGENTS.md"})
	}, "instructions")
	e.command("/init")
	if !strings.Contains(e.toastText(), "nothing was sent") || len(submitted(e.link)) != 0 {
		t.Fatalf("empty prompt: toast %q submitted %q", e.toastText(), submitted(e.link))
	}
	g := newTUI4Fixture(t, nil)
	g.command("/init")
	if !strings.Contains(g.toastText(), "needs daemon init_prompt support") || len(g.link.CallsTo("instructions.init_prompt")) != 0 {
		t.Fatalf("closed gate: toast %q", g.toastText())
	}
}

// ---- /remember ----

func scriptRemember(l *daemonlink.FakeLink) {
	l.Handle("memory.remember", func(p any) (any, error) {
		m := p.(map[string]any)
		return obj{"scope": m["scope"], "path": "MEMORY.md", "line": "- 2026-12-02: " + m["text"].(string)}, nil
	})
}

func TestGoldenRemember(t *testing.T) {
	goldens(t, "remember-saved", func(t *testing.T) *fixture { return newTUI4Fixture(t, scriptRemember, "memory") },
		func(f *fixture) { f.command("/remember prefer tabs over spaces") })
}

func TestRememberSavesToTheProjectByDefault(t *testing.T) {
	f := newTUI4Fixture(t, scriptRemember, "memory")
	f.command("/remember prefer tabs --user is not a flag here")
	var p struct {
		SessionID string `json:"session_id"`
		Text      string `json:"text"`
		Scope     string `json:"scope"`
	}
	lastParams(t, f.link, "memory.remember", &p)
	if p.SessionID != "ses-1" || p.Scope != "project" || p.Text != "prefer tabs --user is not a flag here" {
		t.Fatalf("params %+v", p)
	}
	if f.topID() != "notice" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	f.mustContain("⎿  Saved memory: MEMORY.md (project)", "- 2026-12-02: prefer tabs --user is not a flag here")
}

// MEM-14: a leading type word is sent as type; a type word alone is the
// note itself; near-duplicates are listed before the saved line.
func TestRememberTypeAndNearDuplicates(t *testing.T) {
	for in, want := range map[string][3]string{
		"feedback prefer tabs":       {"project", "feedback", "prefer tabs"},
		"--user Reference docs at x": {"user", "reference", "docs at x"},
		"feedback":                   {"project", "", "feedback"},
		"projects are fun":           {"project", "", "projects are fun"},
	} {
		scope, typ, text, ok := rememberArgsTyped(in)
		if !ok || [3]string{scope, typ, text} != want {
			t.Errorf("rememberArgsTyped(%q) = %q %q %q", in, scope, typ, text)
		}
	}
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Handle("memory.remember", func(p any) (any, error) {
			m := p.(map[string]any)
			if m["type"] != "feedback" {
				t.Errorf("type %v", m["type"])
			}
			return obj{"scope": "project", "path": "MEMORY.md", "line": "- 2026-12-03 (feedback): " + m["text"].(string),
				"near_duplicates": []string{"- 2026-12-01: prefer tabs"}}, nil
		})
	}, "memory")
	f.command("/remember feedback prefer tabs please")
	f.mustContain("Similar memories already saved:", "- 2026-12-01: prefer tabs", "Saved memory: MEMORY.md (project)", "(feedback): prefer tabs please")
}

func TestRememberUserScope(t *testing.T) {
	for _, flag := range []string{"--user", "-u"} {
		f := newTUI4Fixture(t, scriptRemember, "memory")
		f.command("/remember " + flag + " reply in English")
		var p struct{ Text, Scope string }
		lastParams(t, f.link, "memory.remember", &p)
		if p.Scope != "user" || p.Text != "reply in English" {
			t.Fatalf("%s: params %+v", flag, p)
		}
		f.mustContain("Saved memory: MEMORY.md (user)")
	}
	if scope, text, ok := rememberArgs("--user --project  x y "); scope != "project" || text != "x y" || !ok {
		t.Fatalf("flags: %q %q %v", scope, text, ok)
	}
}

func TestRememberUsageErrorsAndGate(t *testing.T) {
	f := newTUI4Fixture(t, scriptRemember, "memory")
	for _, cmd := range []string{"/remember", "/remember --user"} {
		f.command(cmd)
		if f.toastText() != rememberUsage || len(f.link.CallsTo("memory.remember")) != 0 {
			t.Fatalf("%s: toast %q", cmd, f.toastText())
		}
	}
	e := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Handle("memory.remember", func(any) (any, error) { return nil, errors.New("note is empty") })
	}, "memory")
	e.command("/remember x")
	if e.toastText() != "memory.remember failed: note is empty" || e.topID() != "" {
		t.Fatalf("error: top %q toast %q", e.topID(), e.toastText())
	}
	d := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Handle("memory.remember", func(any) (any, error) {
			return nil, &daemonlink.RPCError{Method: "memory.remember", Code: daemonlink.CodeUnavailable, Message: "memory is disabled"}
		})
	}, "memory")
	d.command("/remember x")
	d.mustContain("Nothing was saved: memory is disabled in sxh-daemon (memory.disabled).")
	g := newTUI4Fixture(t, nil)
	g.command("/remember x")
	if !strings.Contains(g.toastText(), "needs daemon memory_remember support") {
		t.Fatalf("closed gate: toast %q", g.toastText())
	}
}

// ---- /output-style ----
// /output-style without an argument prints the list (TOOL-65,
// local_command_cmds_test.go); there is no picker.

func scriptStyles(l *daemonlink.FakeLink) {
	l.Respond("output_style.list", obj{
		"styles": []obj{
			{"name": "default", "description": "The standard sxh voice", "source": "builtin"},
			{"name": "explanatory", "description": "Explains its choices while it works", "source": "builtin"},
			{"name": "learning", "description": "Asks you to write small pieces yourself", "source": "builtin"},
			{"name": "Terse", "description": "Short answers\x1b[31m, no preamble", "source": "user", "path": "/home/dev/.config/sxh/output-styles/terse.md"},
			{"name": "Review Notes", "description": "Findings first", "source": "project", "path": "/home/dev/src/calc/.sxh/output-styles/review.md"},
		},
		"current":  "explanatory",
		"problems": []obj{{"path": "/home/dev/src/calc/.sxh/output-styles/bad.md", "message": "frontmatter: missing closing ---"}},
	})
}

func scriptMissingStyle(l *daemonlink.FakeLink) {
	l.Respond("output_style.list", obj{
		"styles":  []obj{{"name": "default", "description": "The standard sxh voice", "source": "builtin"}},
		"current": "terse", "current_missing": true, "problems": []obj{},
	})
}

func stylesFixture(t *testing.T) *fixture { return newTUI4Fixture(t, scriptStyles, "output_styles") }

func TestOutputStyleArgumentSetsDirectly(t *testing.T) {
	f := stylesFixture(t)
	f.command("/output-style review notes")
	if ch := configureChanges(t, f.link); ch["output_style"] != "Review Notes" {
		t.Fatalf("changes %v", ch)
	}
	if f.topID() != "" || f.toastText() != "Set output style to Review Notes · applies from the next turn" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
}

func TestOutputStyleErrorsAndGate(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Handle("output_style.list", func(any) (any, error) { return nil, errors.New("session not found") })
	}, "output_styles")
	f.command("/output-style")
	if f.topID() != "" || f.toastText() != "output_style.list failed: session not found" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	g := newTUI4Fixture(t, nil)
	g.command("/output-style")
	if g.topID() != "" || !strings.Contains(g.toastText(), "needs daemon output_styles support") {
		t.Fatalf("closed gate: top %q toast %q", g.topID(), g.toastText())
	}
}

// ---- /add-dir, /remove-dir ----

func scriptRoots(l *daemonlink.FakeLink) {
	l.Respond("workspace.roots", obj{"primary": "/home/dev/src/calc", "roots": []string{"/home/dev/src/shared"}})
	l.Handle("session.add_dir", func(p any) (any, error) {
		path := p.(map[string]any)["path"].(string)
		if path == "/home/dev/src/calc/sub" {
			return obj{"primary": "/home/dev/src/calc", "roots": []string{"/home/dev/src/shared"}}, nil
		}
		return obj{"primary": "/home/dev/src/calc", "roots": []string{"/home/dev/src/shared", path}, "added": path}, nil
	})
	l.Handle("session.remove_dir", func(p any) (any, error) {
		return obj{"primary": "/home/dev/src/calc", "roots": []string{}, "removed": p.(map[string]any)["path"]}, nil
	})
}

func rootsFixture(t *testing.T) *fixture { return newTUI4Fixture(t, scriptRoots, "workspace_roots") }

func TestGoldenAddDir(t *testing.T) {
	goldens(t, "add-dir-added", rootsFixture, func(f *fixture) { f.command("/add-dir ~/src/lib") })
}

func TestAddDirResolvesThePath(t *testing.T) {
	for arg, want := range map[string]string{
		"~/src/lib":        "/home/dev/src/lib",
		"~":                "/home/dev",
		"../shared-lib":    "/home/dev/src/shared-lib",
		"vendor/x/":        "/home/dev/src/calc/vendor/x",
		"/opt/data/./sets": "/opt/data/sets",
		`"/opt/my data"`:   "/opt/my data",
	} {
		f := rootsFixture(t)
		f.command("/add-dir " + arg)
		var p struct {
			SessionID string `json:"session_id"`
			Path      string `json:"path"`
		}
		lastParams(t, f.link, "session.add_dir", &p)
		if p.Path != want || p.SessionID != "ses-1" {
			t.Fatalf("/add-dir %s sent %+v, want path %s", arg, p, want)
		}
	}
}

func TestAddDirShowsTheOutcome(t *testing.T) {
	f := rootsFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/add-dir ~/src/lib")
	if f.topID() != "notice" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	f.mustContain("Added ~/src/lib as a working directory for this session · /remove-dir to remove it")
	// A no-op (already covered) is said, not reported as an addition.
	f.command("/add-dir sub")
	f.mustContain("~/src/calc/sub is already accessible within the current working directory ~/src/calc.")
	if strings.Contains(f.screen(), "Added") {
		t.Fatalf("a no-op reported an addition:\n%s", f.screen())
	}
	// Without a path: the dialog, not the roots.
	f.command("/add-dir")
	if f.topID() != "add-dir" || len(f.link.CallsTo("workspace.roots")) != 0 {
		t.Fatalf("/add-dir: top %q", f.topID())
	}
}

func TestRemoveDir(t *testing.T) {
	f := rootsFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/remove-dir ~/src/shared")
	var p struct{ Path string }
	lastParams(t, f.link, "session.remove_dir", &p)
	if p.Path != "/home/dev/src/shared" {
		t.Fatalf("params %+v", p)
	}
	f.mustContain("Removed ~/src/shared from the working directories · applies from the next turn", "Workspace roots: ~/src/calc (primary)")
	f.key("esc")
	f.command("/remove-dir")
	if !strings.HasPrefix(f.toastText(), "Usage: /remove-dir <path>") {
		t.Fatalf("usage toast %q", f.toastText())
	}
}

func TestAddDirErrorsAndGate(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		for _, method := range []string{"session.add_dir", "session.remove_dir", "workspace.roots"} {
			l.Handle(method, func(any) (any, error) { return nil, errors.New("path is not a directory") })
		}
	}, "workspace_roots")
	for cmd, method := range map[string]string{"/add-dir /nope": "session.add_dir", "/remove-dir /nope": "session.remove_dir"} {
		f.command(cmd)
		if f.topID() != "" || f.toastText() != method+" failed: path is not a directory" {
			t.Fatalf("%s: top %q toast %q", cmd, f.topID(), f.toastText())
		}
	}
	g := newTUI4Fixture(t, nil)
	for _, cmd := range []string{"/add-dir /x", "/remove-dir /x"} {
		g.command(cmd)
		if g.topID() != "" || !strings.Contains(g.toastText(), "needs daemon workspace_roots support") {
			t.Fatalf("%s closed gate: top %q toast %q", cmd, g.topID(), g.toastText())
		}
	}
}
