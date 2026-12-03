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
			{"path": "/home/dev/.config/sxh/AGENTS.md", "scope": "user", "bytes": 412, "loaded": true},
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

func TestGoldenMemoryInstructions(t *testing.T) {
	goldens(t, "memory-instructions", memoryFixture, func(f *fixture) {
		f.command("/memory")
		f.key("down")
	})
}

func TestGoldenMemoryInstructionDetail(t *testing.T) {
	goldens(t, "memory-instruction-detail", memoryFixture, func(f *fixture) {
		f.command("/memory")
		f.key("down")
		f.key("down")
		f.key("enter")
	})
}

func TestGoldenMemoryMemories(t *testing.T) {
	goldens(t, "memory-memories", memoryFixture, func(f *fixture) {
		f.command("/memory")
		f.key("right")
		f.key("down")
	})
}

func TestGoldenMemoryContent(t *testing.T) {
	goldens(t, "memory-content", memoryFixture, func(f *fixture) {
		f.command("/memory")
		f.key("right")
		f.key("down")
		f.key("down")
		f.key("enter")
	})
}

func TestGoldenMemoryDeleteConfirm(t *testing.T) {
	goldens(t, "memory-delete", memoryFixture, func(f *fixture) {
		f.command("/memory")
		f.key("right")
		f.key("down")
		f.key("down")
		f.key("enter")
		f.key("2")
	})
}

func TestGoldenMemoryDisabled(t *testing.T) {
	goldens(t, "memory-disabled", func(t *testing.T) *fixture {
		localFiles(t, "/home/dev/")
		return newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
			scriptMemory(l)
			l.Handle("memory.list", func(any) (any, error) {
				return nil, &daemonlink.RPCError{Method: "memory.list", Code: daemonlink.CodeUnavailable, Message: "memory is disabled"}
			})
		}, "instructions", "memory")
	}, func(f *fixture) { f.command("/memory") })
}

func TestMemoryInstructionsTab(t *testing.T) {
	f := memoryFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/memory")
	if f.topID() != "memory" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	f.mustContain("Memory", "Instructions", "Memories",
		"5 files loaded · 66.9KB in the prompt · 1 file not loaded",
		"User instructions", "~/.config/sxh/AGENTS.md", "412B · loaded",
		"Project instructions", "AGENTS.md", "2.2KB · loaded",
		"L docs/style.md", "64KB · loaded · imported by AGENTS.md · truncated",
		"· L docs/naming.md", "imported by style.md",
		"Local instructions", "CLAUDE.local.md",
		"Rules", ".sxh/rules/go.md", "0B · not loaded: on demand for **/*.go, go.mod",
		"Diagnostics", "⚠ 1 diagnostic")
	var p struct {
		SessionID string `json:"session_id"`
	}
	lastParams(t, f.link, "instructions.list", &p)
	if p.SessionID != "ses-1" {
		t.Fatalf("params %+v", p)
	}
	f.key("esc")
	if f.topID() != "" {
		t.Fatalf("Esc left %q open", f.topID())
	}
}

func TestMemoryInstructionDetailAndDiagnostics(t *testing.T) {
	f := memoryFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/memory")
	for i := 0; i < 5; i++ {
		f.key("down")
	}
	f.key("enter")
	f.mustContain(".sxh/rules/go.md", "Scope:", "rule", "Status:", "not loaded: on demand for **/*.go, go.mod", "1. Open in $EDITOR", "2. Back to the list")
	f.key("esc")
	f.key("down")
	f.key("enter")
	f.mustContain("1 diagnostic", "~/secret.md", "external_import_untrusted · import outside the repository is not loaded", "(imported by AGENTS.md)")
	if s := f.screen(); strings.Contains(s, "\x1b") || strings.Contains(s, "[31m") {
		t.Fatalf("daemon text not sanitised:\n%s", s)
	}
	f.key("enter") // Back to the list
	f.mustContain("User instructions")
}

func TestMemoryMemoriesTabReadsContent(t *testing.T) {
	f := memoryFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/memory")
	f.key("right")
	f.mustContain("3 memory files · index MEMORY.md", "User memory (/var/lib/sxh/memory/user)",
		"Project memory (/var/lib/sxh/memory/3f1c9a2b7d4e5f60)", "topics/build.md", "2KB · yesterday", "96B · 2 minutes ago · index")
	if n := len(f.link.CallsTo("memory.get")); n != 0 {
		t.Fatalf("memory.get called %d times before Enter", n)
	}
	f.key("down")
	f.key("down")
	f.key("enter")
	var p struct {
		SessionID, Scope, Path string
	}
	lastParams(t, f.link, "memory.get", &p)
	if p.Scope != "project" || p.Path != "topics/build.md" {
		t.Fatalf("memory.get params %+v", p)
	}
	f.mustContain("topics/build.md", "Scope:", "project", "File:", memProjectRoot+"/topics/build.md", "Size:", "2KB",
		"1. Open in $EDITOR", "2. Delete this memory file", "3. Back to the list",
		"# Build notes", "- 2026-12-01: run `make check` before pushing", "- 2026-12-02: the calc tests need CGO_ENABLED=0")
	if s := f.screen(); strings.Contains(s, "\x1b") || strings.Contains(s, "[2J") {
		t.Fatalf("memory content not sanitised:\n%s", s)
	}
	f.key("3")
	f.mustContain("User memory")
}

func TestMemoryGetErrorIsShown(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptMemory(l)
		l.Handle("memory.get", func(any) (any, error) { return nil, errors.New("memory file not found") })
	}, "instructions", "memory")
	f.command("/memory")
	f.key("right")
	f.key("enter")
	f.mustContain("memory.get failed: memory file not found", "User memory")
}

func TestMemoryDeleteAsksFirst(t *testing.T) {
	f := memoryFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/memory")
	f.key("right")
	f.key("down")
	f.key("down")
	f.key("enter")
	f.key("2")
	f.mustContain("Delete memory topics/build.md?", "This deletes the project memory file topics/build.md on the sxh-daemon host.",
		"1. No, keep it", "2. Yes, delete it")
	f.key("enter") // the default keeps the file
	if n := len(f.link.CallsTo("memory.delete")); n != 0 {
		t.Fatalf("memory.delete called %d times after keeping", n)
	}
	f.mustContain("2. Delete this memory file")
	f.key("2")
	f.key("esc") // Esc on the question deletes nothing either
	if n := len(f.link.CallsTo("memory.delete")); n != 0 {
		t.Fatalf("memory.delete called %d times after Esc", n)
	}
	f.key("enter")
	f.key("2")
	// The daemon's list no longer holds the file once it is deleted.
	f.link.Respond("memory.list", obj{"entries": memoryEntries()[:2], "index_file": "MEMORY.md",
		"roots": obj{"user": memUserRoot, "project": memProjectRoot}})
	lists := len(f.link.CallsTo("memory.list"))
	f.key("2")
	var p struct {
		SessionID, Scope, Path string
	}
	lastParams(t, f.link, "memory.delete", &p)
	if p.Scope != "project" || p.Path != "topics/build.md" {
		t.Fatalf("memory.delete params %+v", p)
	}
	if n := len(f.link.CallsTo("memory.list")); n != lists+1 {
		t.Fatalf("memory.list not read again after the delete (%d → %d)", lists, n)
	}
	f.mustContain("2 memory files", "Deleted project memory topics/build.md")
	if strings.Contains(f.screen(), "2KB") {
		t.Fatalf("deleted file still listed:\n%s", f.screen())
	}
}

func TestMemoryDeleteErrorIsShown(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptMemory(l)
		l.Handle("memory.delete", func(any) (any, error) { return nil, errors.New("controller attachment required") })
	}, "instructions", "memory")
	f.command("/memory")
	f.key("right")
	f.key("enter")
	f.key("2")
	f.key("2")
	f.mustContain("memory.delete failed: controller attachment required", "Delete memory MEMORY.md?")
	if strings.Contains(f.screen(), "Deleted") {
		t.Fatalf("a failed delete reported success:\n%s", f.screen())
	}
}

func TestMemoryEditOpensEditorAndRereads(t *testing.T) {
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "myedit --wait")
	ran := captureEditor(t, nil)
	f := memoryFixture(t)
	f.command("/memory")
	f.key("down")
	f.typeText("e")
	if len(*ran) != 1 {
		t.Fatalf("editor ran %d times", len(*ran))
	}
	if got := strings.Join((*ran)[0].Args, " "); got != "myedit --wait /home/dev/src/calc/AGENTS.md" {
		t.Fatalf("editor command %q", got)
	}
	if n := len(f.link.CallsTo("instructions.list")); n != 2 {
		t.Fatalf("instructions.list calls after the editor: %d, want 2", n)
	}
	// The detail view's first action does the same.
	f.key("enter")
	f.key("enter")
	if len(*ran) != 2 {
		t.Fatalf("editor ran %d times after the action", len(*ran))
	}
	// A memory file: e in its detail view, then the content is read again.
	f.key("esc")
	f.key("right")
	f.key("enter")
	gets := len(f.link.CallsTo("memory.get"))
	f.typeText("e")
	if len(*ran) != 3 || (*ran)[2].Args[len((*ran)[2].Args)-1] != memUserRoot+"/MEMORY.md" {
		t.Fatalf("editor for the memory file: %d runs, last %v", len(*ran), (*ran)[len(*ran)-1].Args)
	}
	if n := len(f.link.CallsTo("memory.get")); n != gets+1 {
		t.Fatalf("memory.get not read again after the editor (%d → %d)", gets, n)
	}
}

func TestMemoryEditorFailureIsShown(t *testing.T) {
	captureEditor(t, errors.New("exit status 1"))
	f := memoryFixture(t)
	f.command("/memory")
	f.typeText("e")
	f.mustContain("editor failed: exit status 1")
}

func TestMemoryFilesOnTheDaemonHost(t *testing.T) {
	ran := captureEditor(t, nil)
	localFiles(t) // nothing is on this machine
	f := newTUI4Fixture(t, scriptMemory, "instructions", "memory")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/memory")
	f.typeText("e")
	f.mustContain("~/.config/sxh/AGENTS.md is not on this machine: it lives on the sxh-daemon host")
	f.key("enter")
	f.mustContain("This file is not on this machine: it lives on the sxh-daemon host and cannot be opened in $EDITOR from here.")
	f.key("1") // the disabled action
	f.typeText("e")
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
	f.mustContain("Instructions", "User instructions", "Memory is disabled in sxh-daemon (memory.disabled): there are no memory files to show.")
	if strings.Contains(f.screen(), "Memories") {
		t.Fatalf("Memories tab shown although memory is disabled:\n%s", f.screen())
	}
	f.key("right") // one tab: nothing to switch to
	f.mustContain("User instructions")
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
	// Only memory: one tab, and the pane says why instructions are missing.
	f := newTUI4Fixture(t, scriptMemory, "memory")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/memory")
	f.mustContain("Memories", "User memory", "Listing instruction files needs daemon support (instructions).")
	if n := len(f.link.CallsTo("instructions.list")); n != 0 {
		t.Fatalf("instructions.list called with its gate closed")
	}
	// Only instructions.
	h := newTUI4Fixture(t, scriptMemory, "instructions")
	h.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	h.command("/memory")
	h.mustContain("User instructions", "Listing memory files needs daemon support (memory).")
	if n := len(h.link.CallsTo("memory.list")); n != 0 {
		t.Fatalf("memory.list called with its gate closed")
	}
}

func TestMemoryEmptyLists(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("instructions.list", obj{"files": []obj{}, "diagnostics": []obj{}, "total_bytes": 0})
		l.Respond("memory.list", obj{"entries": []obj{}, "roots": obj{}, "index_file": "MEMORY.md"})
	}, "instructions", "memory")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/memory")
	f.mustContain("0 files loaded", "No instruction files. /init asks the model to write AGENTS.md.")
	f.key("enter") // nothing to open
	f.typeText("e")
	f.key("right")
	f.mustContain("0 memory files", "No memory files yet. /remember <text> saves a note")
	f.key("enter")
	if n := len(f.link.CallsTo("memory.get")); n != 0 {
		t.Fatalf("memory.get called on an empty list")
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

func TestGoldenOutputStylePicker(t *testing.T) {
	goldens(t, "output-style-picker", stylesFixture, func(f *fixture) { f.command("/output-style") })
}

func TestGoldenOutputStyleMissing(t *testing.T) {
	goldens(t, "output-style-missing", func(t *testing.T) *fixture { return newTUI4Fixture(t, scriptMissingStyle, "output_styles") },
		func(f *fixture) { f.command("/output-style") })
}

func TestOutputStylePickerSelects(t *testing.T) {
	f := stylesFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/output-style")
	if f.topID() != "output-style" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	f.mustContain("Output style", "Built-in styles", "❯ ✔ explanatory", "current · Explains its choices while it works",
		"User styles", "Terse", "Short answers, no preamble", "Project styles", "Review Notes", "Problems", "1 problem")
	if s := f.screen(); strings.Contains(s, "\x1b") || strings.Contains(s, "[31m") {
		t.Fatalf("daemon text not sanitised:\n%s", s)
	}
	f.key("down")
	f.key("down")
	f.key("down")
	f.key("enter")
	if ch := configureChanges(t, f.link); ch["output_style"] != "Review Notes" {
		t.Fatalf("changes %v", ch)
	}
	if f.topID() != "" || f.toastText() != "Set output style to Review Notes · applies from the next turn" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
}

func TestOutputStylePickerProblemsAndEsc(t *testing.T) {
	f := stylesFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/output-style")
	for i := 0; i < 6; i++ {
		f.key("down")
	}
	f.key("enter")
	f.mustContain("1 problem", "/home/dev/src/calc/.sxh/output-styles/bad.md", "frontmatter: missing closing ---")
	f.key("esc")
	f.mustContain("Built-in styles")
	f.key("esc")
	if f.topID() != "" || len(f.link.CallsTo("session.configure")) != 0 {
		t.Fatalf("Esc: top %q, configure calls %d", f.topID(), len(f.link.CallsTo("session.configure")))
	}
}

func TestOutputStyleMissingCurrentIsReported(t *testing.T) {
	f := newTUI4Fixture(t, scriptMissingStyle, "output_styles")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/output-style")
	f.mustContain("The configured style \"terse\" is missing (its file was removed), so no style is applied.")
	if strings.Contains(f.screen(), "✔") {
		t.Fatalf("a style is marked current although the configured one is missing:\n%s", f.screen())
	}
	f.key("enter")
	if ch := configureChanges(t, f.link); ch["output_style"] != "default" {
		t.Fatalf("changes %v", ch)
	}
	if f.toastText() != "Cleared the output style (default) · applies from the next turn" {
		t.Fatalf("toast %q", f.toastText())
	}
}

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

func TestGoldenAddDirList(t *testing.T) {
	goldens(t, "add-dir-list", rootsFixture, func(f *fixture) { f.command("/add-dir") })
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

func TestAddDirShowsTheRoots(t *testing.T) {
	f := rootsFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/add-dir ~/src/lib")
	if f.topID() != "notice" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	f.mustContain("⎿  Added ~/src/lib as a working directory · applies from the next turn",
		"Workspace roots: ~/src/calc (primary) · ~/src/shared · ~/src/lib")
	// A no-op (already covered) is said, not reported as an addition.
	f.command("/add-dir sub")
	f.mustContain("~/src/calc/sub is already inside the workspace roots: nothing changed")
	if strings.Contains(f.screen(), "Added") {
		t.Fatalf("a no-op reported an addition:\n%s", f.screen())
	}
	// Without a path: the current roots.
	f.command("/add-dir")
	f.mustContain("Workspace roots: ~/src/calc (primary) · ~/src/shared")
	if strings.Contains(f.screen(), "No additional directories") {
		t.Fatalf("wrong empty note:\n%s", f.screen())
	}
	f.link.Respond("workspace.roots", obj{"primary": "/home/dev/src/calc", "roots": []string{}})
	f.command("/add-dir")
	f.mustContain("No additional directories. /add-dir <path> adds one.")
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
	for cmd, method := range map[string]string{"/add-dir /nope": "session.add_dir", "/remove-dir /nope": "session.remove_dir", "/add-dir": "workspace.roots"} {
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
