package transcript

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// REND-24: Claude Code's collapsed tool groups (research
// docs/cc-parity/research/tool-groups.md).

func TestClassifyShell(t *testing.T) {
	cases := []struct {
		cmd  string
		want groupKind
	}{
		{"grep -rn foo .", gkSearch},
		{"rg TODO internal", gkSearch},
		{"find . -name '*.go'", gkSearch},
		{"find . -name '*.go' -exec grep -l x {} +", gkSearch},
		{"find . -name '*.tmp' -delete", gkShell},
		{"find . -exec rm {} \\;", gkShell},
		{"cat go.mod", gkRead},
		{"head -20 a.go | tail -5", gkRead},
		{"cat a.go | grep x", gkSearch},
		{"ls -la", gkList},
		{"ls | grep x", gkList},
		{"tree -L 2", gkList},
		{"echo hi", gkShell},             // only neutral commands
		{"echo start; cat a.go", gkRead}, // neutral words are skipped
		{"grep x a 2>/dev/null", gkSearch},
		{"grep x a 2>&1 | head", gkSearch},
		{"grep x a > out.txt", gkShell},
		{"sort -o out a", gkShell},
		{"sort a | uniq -c", gkRead},
		{"cat <<EOF > f\nx\nEOF", gkShell},
		{"cat $(ls)", gkShell},
		{"go test ./...", gkShell},
		{"make", gkShell},
		{"ls && rm -rf x", gkShell},
		{"# list files\nls", gkList},
		{"grep 'a|b' x", gkSearch}, // a quoted pipe is not a pipeline
		{"", gkShell},
	}
	for _, c := range cases {
		if got := classifyShell(c.cmd); got != c.want {
			t.Errorf("classifyShell(%q) = %d, want %d", c.cmd, got, c.want)
		}
	}
}

func TestShellHint(t *testing.T) {
	if got := shellHint("go test ./...", "…"); len(got) != 1 || got[0] != "$ go test ./..." {
		t.Fatalf("one line: %q", got)
	}
	got := shellHint("a\n\n  b\nc\nd\ne\nf\ng", "…")
	if len(got) != 5 || got[0] != "$ a" || got[1] != "b" || got[4] != "e…" {
		t.Fatalf("five non-empty lines, then …: %q", got)
	}
	got = shellHint(strings.Repeat("x", 400), "…")
	if n := len([]rune(got[0])); n != 300 || !strings.HasSuffix(got[0], "…") {
		t.Fatalf("300 characters: %d %q", n, got[0][len(got[0])-5:])
	}
}

func TestGroupShellWording(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "look")
	f.runTool("T1", "c1", "Grep", map[string]any{"query": "a"}, "x", false)
	f.runTool("T1", "c2", "Glob", map[string]any{"pattern": "*.go"}, "x", false)
	f.runTool("T1", "c3", "Read", map[string]any{"path": "a.go"}, "x", false)
	f.runTool("T1", "c4", "Read", map[string]any{"path": "a.go"}, "x", false)
	f.runTool("T1", "c5", "list_directory", map[string]any{"path": "."}, "x", false)
	f.runTool("T1", "c6", "Bash", map[string]any{"command": "ls internal"}, "x", false)
	f.runTool("T1", "c7", "Bash", map[string]any{"command": "make"}, "x", false)
	f.runTool("T1", "c8", "Bash", map[string]any{"command": "make test"}, "boom", true)
	f.runTool("T1", "c9", "Bash", map[string]any{"command": "make lint"}, "x", false)
	f.assistant("T1", "Done.")
	f.runTool("T1", "c10", "Bash", map[string]any{"command": "git status"}, "x", false)
	f.finish("T1", state.TurnCompleted, "")
	o := opts()
	scr := screenText(m, f.s, 120, 20, o)
	for _, want := range []string{
		// Order, plurals, a file read twice counted once, failures.
		"  Searched for 2 patterns, read 1 file, listed 2 directories, ran 3 shell commands · 1 failed (ctrl+o to expand)",
		// Assistant text ends a group; one call is a group of one.
		"  Ran 1 shell command (ctrl+o to expand)",
	} {
		if !strings.Contains(scr, want) {
			t.Fatalf("missing %q:\n%s", want, scr)
		}
	}
	if strings.Contains(scr, "Bash(") || strings.Contains(scr, "boom") {
		t.Fatalf("members stay folded:\n%s", scr)
	}

	// Running: present participles, the elapsed time from 2 s, the hint
	// of the running call.
	m = New()
	f = newFx(t).withModel(m)
	f.at = t0.Add(-10 * time.Second)
	f.startTurn("T1", "look")
	f.runTool("T1", "c1", "Grep", map[string]any{"query": "needle"}, "x", false)
	f.at = t0.Add(-time.Second)
	f.call("T1", "c2", "Grep", map[string]any{"query": "hay"})
	f.toolStarted("T1", "c2", "Grep")
	o = opts()
	scr = screenText(m, f.s, 80, 12, o)
	if !strings.Contains(scr, "Searching for 2 patterns… (ctrl+o to expand)") || !strings.Contains(scr, `  ⎿  "hay"`) {
		t.Fatalf("running group under 2 s:\n%s", scr)
	}
	o.Now = t0.Add(3 * time.Second)
	if scr = screenText(m, f.s, 80, 12, o); !strings.Contains(scr, "Searching for 2 patterns · 4s… (ctrl+o to expand)") {
		t.Fatalf("running group elapsed:\n%s", scr)
	}
	if !m.Animating(f.s, o) {
		t.Fatal("a running group ticks")
	}
	o.Motion = anim.MotionOff
	if scr = screenText(m, f.s, 80, 12, o); strings.Contains(scr, "4s") || m.Animating(f.s, o) {
		t.Fatalf("motion off: no ticking elapsed time:\n%s", scr)
	}
}

func TestGroupBackgroundShellKeepsRow(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "serve")
	f.runTool("T1", "c1", "Bash", map[string]any{"command": "npm run dev", "run_in_background": true}, "started", false)
	f.runTool("T1", "c2", "Bash", map[string]any{"command": "make"}, "ok", false)
	f.finish("T1", state.TurnCompleted, "")
	scr := screenText(m, f.s, 80, 20, opts())
	if !strings.Contains(scr, "● Bash(npm run dev)") || !strings.Contains(scr, "  Ran 1 shell command (ctrl+o to expand)") {
		t.Fatalf("a background shell keeps its row:\n%s", scr)
	}
}

// MCP calls (mcp__<server>__<tool>) fold too: "called <server>[ N times]",
// the servers in call order (CC mcpCallLabels), "calling …" while running,
// the query in quotes as the hint.
func TestGroupMCPWording(t *testing.T) {
	if mcpServer("mcp__github__search") != "github" || mcpServer("mcp____x") != "" || mcpServer("Read") != "" {
		t.Fatal("mcpServer")
	}
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "look")
	f.runTool("T1", "c1", "Read", map[string]any{"path": "a.go"}, "x", false)
	f.runTool("T1", "c2", "mcp__github__search_issues", map[string]any{"query": "bug"}, "x", false)
	f.runTool("T1", "c3", "mcp__linear__list", map[string]any{}, "x", false)
	f.runTool("T1", "c4", "mcp__github__get_issue", map[string]any{"id": 3}, "x", false)
	f.runTool("T1", "c5", "Bash", map[string]any{"command": "make"}, "x", false)
	f.assistant("T1", "Done.")
	f.runTool("T1", "c6", "mcp__github__get_issue", map[string]any{"id": 4}, "x", false)
	f.finish("T1", state.TurnCompleted, "")
	scr := screenText(m, f.s, 120, 20, opts())
	for _, want := range []string{
		"  Read 1 file, called github, linear 3 times, ran 1 shell command (ctrl+o to expand)",
		"  Called github (ctrl+o to expand)",
	} {
		if !strings.Contains(scr, want) {
			t.Fatalf("missing %q:\n%s", want, scr)
		}
	}

	m = New()
	f = newFx(t).withModel(m)
	f.at = t0.Add(-time.Second)
	f.startTurn("T1", "look")
	f.runTool("T1", "c1", "mcp__github__search_issues", map[string]any{"query": "flaky test"}, "x", false)
	f.call("T1", "c2", "mcp__github__get_issue", map[string]any{"id": 7})
	f.toolStarted("T1", "c2", "mcp__github__get_issue")
	scr = screenText(m, f.s, 80, 12, opts())
	if !strings.Contains(scr, "Calling github 2 times… (ctrl+o to expand)") || !strings.Contains(scr, `  ⎿  "flaky test"`) {
		t.Fatalf("running MCP group:\n%s", scr)
	}
}

// Memory tool calls fold by command (MEM-13): a view of a file is a
// recall (distinct files), a view of a directory a search (no count),
// the other commands writes; they close the label and set no hint.
func TestGroupMemoryWording(t *testing.T) {
	for _, c := range []struct {
		args map[string]any
		want groupKind
	}{
		{map[string]any{"command": "view", "path": "/memories"}, gkMemSearch},
		{map[string]any{"command": "view", "path": "/memories/project/"}, gkMemSearch},
		{map[string]any{"command": "view", "path": "/memories/user/prefs.md"}, gkMemRead},
		{map[string]any{"command": "create", "path": "/memories/project/a.md"}, gkMemWrite},
		{map[string]any{"command": "str_replace"}, gkMemWrite},
		{map[string]any{"command": "insert"}, gkMemWrite},
		{map[string]any{"command": "delete"}, gkMemWrite},
		{map[string]any{"command": "rename"}, gkMemWrite},
		{map[string]any{"command": "frobnicate"}, gkNone},
	} {
		raw, _ := json.Marshal(c.args)
		if got := toolGroupKind("memory", raw); got != c.want {
			t.Errorf("%v: kind %d, want %d", c.args, got, c.want)
		}
	}

	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "remember")
	f.runTool("T1", "c1", "Read", map[string]any{"path": "a.go"}, "x", false)
	f.runTool("T1", "c2", "memory", map[string]any{"command": "view", "path": "/memories"}, "x", false)
	f.runTool("T1", "c3", "memory", map[string]any{"command": "view", "path": "/memories/project/MEMORY.md"}, "x", false)
	f.runTool("T1", "c4", "memory", map[string]any{"command": "view", "path": "/memories/project/MEMORY.md"}, "x", false)
	f.runTool("T1", "c5", "memory", map[string]any{"command": "view", "path": "/memories/user/prefs.md"}, "x", false)
	f.runTool("T1", "c6", "memory", map[string]any{"command": "str_replace", "path": "/memories/project/MEMORY.md"}, "x", false)
	f.assistant("T1", "Noted.")
	f.runTool("T1", "c7", "memory", map[string]any{"command": "create", "path": "/memories/project/b.md"}, "x", false)
	f.finish("T1", state.TurnCompleted, "")
	scr := screenText(m, f.s, 120, 20, opts())
	for _, want := range []string{
		"  Read 1 file, recalled 2 memories, searched memories, wrote 1 memory (ctrl+o to expand)",
		"  Wrote 1 memory (ctrl+o to expand)",
	} {
		if !strings.Contains(scr, want) {
			t.Fatalf("missing %q:\n%s", want, scr)
		}
	}

	m = New()
	f = newFx(t).withModel(m)
	f.at = t0.Add(-time.Second)
	f.startTurn("T1", "remember")
	f.runTool("T1", "c1", "Read", map[string]any{"path": "notes.txt"}, "x", false)
	f.call("T1", "c2", "memory", map[string]any{"command": "view", "path": "/memories/user/prefs.md"})
	f.toolStarted("T1", "c2", "memory")
	scr = screenText(m, f.s, 80, 12, opts())
	if !strings.Contains(scr, "Reading 1 file, recalling 1 memory… (ctrl+o to expand)") || !strings.Contains(scr, "  ⎿  notes.txt") {
		t.Fatalf("running memory group (the hint stays on the last file read):\n%s", scr)
	}
}

// A call to an MCP tool that does not exist pops out of the group, as in
// Claude Code 2.1.339 (captured): the group splits around its error row.
func TestGroupUnknownMCPToolPopsOut(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "ghost")
	f.runTool("T1", "c1", "mcp__probe__peek", map[string]any{"q": "a"}, "x", false)
	f.runTool("T1", "c2", "mcp__ghost__thing", map[string]any{"x": 1}, "Error: No such tool available: mcp__ghost__thing", true)
	f.runTool("T1", "c3", "mcp__probe__peek", map[string]any{"q": "b"}, "x", false)
	f.assistant("T1", "done")
	f.finish("T1", state.TurnCompleted, "")
	scr := screenText(m, f.s, 120, 20, opts())
	if strings.Count(scr, "  Called probe (ctrl+o to expand)") != 2 || !strings.Contains(scr, "⎿  Error: No such tool available: mcp__ghost__thing") ||
		strings.Contains(scr, "failed") || strings.Contains(scr, "ghost - thing") {
		t.Fatalf("screen:\n%s", scr)
	}
}

// Claude Code counts its file tools in the memory directories as memory
// activity ("recalled 1 memory, wrote 1 memory"); the daemon marks such
// calls in their result (data.memory). A memory recall shows "Recalled N
// memories".
func TestGroupMemoryFileTools(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "remember")
	mem := func(callID, name, path, kind string) {
		f.call("T1", callID, name, map[string]any{"file_path": path})
		f.toolStarted("T1", callID, name)
		f.item("T1", state.ItemToolResult, map[string]any{
			"call_id": callID, "output": map[string]any{"output": "x", "is_error": false, "data": map[string]any{"memory": kind}},
		})
		f.toolEnded("T1", callID, name, false)
	}
	f.runTool("T1", "c1", "Read", map[string]any{"file_path": "a.go"}, "x", false)
	mem("c2", "Read", "/m/memory/build.md", "read")
	mem("c3", "Grep", "/m/memory", "search")
	mem("c4", "Write", "/m/memory/new.md", "write")
	mem("c5", "Edit", "/m/memory/MEMORY.md", "write")
	f.item("T1", ItemContext, map[string]any{"source": "relevant_memories",
		"text": "<system-reminder>\nMemory: /m/memory/a.md:\n\nA\n</system-reminder>\n<system-reminder>\nThis memory is 3 days old.\n\nMemory: /m/memory/b.md:\n\nB\n</system-reminder>"})
	f.assistant("T1", "Noted.")
	f.finish("T1", state.TurnCompleted, "")
	scr := screenText(m, f.s, 120, 20, opts())
	for _, want := range []string{
		"  Read 1 file, recalled 1 memory, searched memories, wrote 2 memories (ctrl+o to expand)",
		"  Recalled 2 memories",
	} {
		if !strings.Contains(scr, want) {
			t.Fatalf("missing %q:\n%s", want, scr)
		}
	}
	if strings.Contains(scr, "/m/memory/a.md") || strings.Contains(scr, "system-reminder") {
		t.Fatalf("the recalled text is shown:\n%s", scr)
	}
}
