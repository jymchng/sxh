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
	return newFixtureWith(t, scriptMemory, "instructions", "memory")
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
		return newFixtureWith(t, func(l *daemonlink.FakeLink) {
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
	f := newFixtureWith(t, func(l *daemonlink.FakeLink) {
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
	f.mustContain("Delete memory topics/build.md?", "This deletes the project memory file topics/build.md on the sxhd host.",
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
	f := newFixtureWith(t, func(l *daemonlink.FakeLink) {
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
	f := newFixtureWith(t, scriptMemory, "instructions", "memory")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/memory")
	f.typeText("e")
	f.mustContain("~/.config/sxh/AGENTS.md is not on this machine: it lives on the sxhd host")
	f.key("enter")
	f.mustContain("This file is not on this machine: it lives on the sxhd host and cannot be opened in $EDITOR from here.")
	f.key("1") // the disabled action
	f.typeText("e")
	if len(*ran) != 0 {
		t.Fatalf("editor ran for a file that is not here: %v", (*ran)[0].Args)
	}
}

func TestEditorCommandFallsBackToVi(t *testing.T) {
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "")
	if c := editorCommand("/x/AGENTS.md"); strings.Join(c.Args, " ") != "vi /x/AGENTS.md" {
		t.Fatalf("fallback %v", c.Args)
	}
	t.Setenv("VISUAL", "code -w")
	t.Setenv("EDITOR", "nano")
	if c := editorCommand("/x/AGENTS.md"); strings.Join(c.Args, " ") != "code -w /x/AGENTS.md" {
		t.Fatalf("VISUAL %v", c.Args)
	}
}

func TestMemoryDisabledHidesTheMemoriesTab(t *testing.T) {
	f := newFixtureWith(t, func(l *daemonlink.FakeLink) {
		scriptMemory(l)
		l.Handle("memory.list", func(any) (any, error) {
			return nil, &daemonlink.RPCError{Method: "memory.list", Code: daemonlink.CodeUnavailable, Message: "memory is disabled"}
		})
	}, "instructions", "memory")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/memory")
	f.mustContain("Instructions", "User instructions", "Memory is disabled in sxhd (memory.disabled): there are no memory files to show.")
	if strings.Contains(f.screen(), "Memories") {
		t.Fatalf("Memories tab shown although memory is disabled:\n%s", f.screen())
	}
	f.key("right") // one tab: nothing to switch to
	f.mustContain("User instructions")
}

func TestMemoryListErrorIsShown(t *testing.T) {
	f := newFixtureWith(t, func(l *daemonlink.FakeLink) {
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
	g := newFixtureWith(t, nil)
	g.command("/memory")
	if g.topID() != "" || !strings.Contains(g.toastText(), "needs sxhd instructions or memory support") {
		t.Fatalf("closed gate: top %q toast %q", g.topID(), g.toastText())
	}
	// Only memory: one tab, and the pane says why instructions are missing.
	f := newFixtureWith(t, scriptMemory, "memory")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/memory")
	f.mustContain("Memories", "User memory", "Listing instruction files needs sxhd support (instructions).")
	if n := len(f.link.CallsTo("instructions.list")); n != 0 {
		t.Fatalf("instructions.list called with its gate closed")
	}
	// Only instructions.
	h := newFixtureWith(t, scriptMemory, "instructions")
	h.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	h.command("/memory")
	h.mustContain("User instructions", "Listing memory files needs sxhd support (memory).")
	if n := len(h.link.CallsTo("memory.list")); n != 0 {
		t.Fatalf("memory.list called with its gate closed")
	}
}

func TestMemoryEmptyLists(t *testing.T) {
	f := newFixtureWith(t, func(l *daemonlink.FakeLink) {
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
