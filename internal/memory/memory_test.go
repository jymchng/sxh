package memory

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/sxhhome"
)

func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	return NewManager(dir).Store("/repos/demo"), dir
}

// MEM (question 19): an agent's project memory lives in the project, in
// sxh's project folder where Claude Code uses .claude:
// .sxh/agent-memory/<agent>/ and, for memory: local,
// .sxh/agent-memory-local/<agent>/; the old place is moved there once.
func TestAgentMemoryInTheProject(t *testing.T) {
	dir, proj := t.TempDir(), t.TempDir()
	m := NewManager(dir)
	old := filepath.Join(dir, "projects", sxhhome.ProjectSlug(proj), "agent-memory", "reviewer")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "MEMORY.md"), []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := m.AgentStore(proj, proj, "reviewer", AgentMemoryProject)
	if got := st.Root(ScopeAgent); got != filepath.Join(proj, ".sxh", "agent-memory", "reviewer") {
		t.Fatalf("project agent root: %q", got)
	}
	if got, _, err := st.Read(ScopeAgent, "MEMORY.md"); err != nil || got != "kept" {
		t.Fatalf("migrated memory: %q %v", got, err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old directory still there: %v", err)
	}
	if got := m.AgentStore(proj, proj, "p:review", AgentMemoryLocal).Root(ScopeAgent); got != filepath.Join(proj, ".sxh", "agent-memory-local", "p-review") {
		t.Fatalf("local agent root: %q", got)
	}
	if got := m.AgentStore(proj, "", "reviewer", AgentMemoryProject).Root(ScopeAgent); got != "" {
		t.Fatalf("no project directory: %q", got)
	}
}

// v0.1.71 kept an agent's project memory in <project>/.claude/: it is
// copied to .sxh once and left in place (the folder may be Claude
// Code's); an existing .sxh directory is never overwritten.
func TestAgentMemoryCopiedFromClaudeFolder(t *testing.T) {
	dir, proj := t.TempDir(), t.TempDir()
	m := NewManager(dir)
	old := filepath.Join(proj, ".claude", "agent-memory-local", "scribe")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "MEMORY.md"), []byte("from 0.1.71"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := m.AgentStore(proj, proj, "scribe", AgentMemoryLocal)
	if got, _, err := st.Read(ScopeAgent, "MEMORY.md"); err != nil || got != "from 0.1.71" {
		t.Fatalf("copied memory: %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(old, "MEMORY.md")); err != nil {
		t.Fatalf("the .claude copy was removed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(old, "MEMORY.md"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	st = m.AgentStore(proj, proj, "scribe", AgentMemoryLocal)
	if got, _, _ := st.Read(ScopeAgent, "MEMORY.md"); got != "from 0.1.71" {
		t.Fatalf("copied again over the new place: %q", got)
	}
}

func TestStoreLayoutAndScopes(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(dir)
	a, b := m.Store("/repos/a"), m.Store("/repos/b")
	if a.Root(ScopeUser) != b.Root(ScopeUser) || a.Root(ScopeUser) != filepath.Join(dir, "memory", "user") {
		t.Fatalf("user root: %q %q", a.Root(ScopeUser), b.Root(ScopeUser))
	}
	// Claude Code's place: projects/<slug>/memory.
	if a.Root(ScopeProject) != filepath.Join(dir, "projects", "-repos-a", "memory") || b.Root(ScopeProject) != filepath.Join(dir, "projects", "-repos-b", "memory") {
		t.Fatalf("project roots: %q %q", a.Root(ScopeProject), b.Root(ScopeProject))
	}
	if got := m.AgentStore("/repos/a", "/repos/a", "reviewer", AgentMemoryUser).Root(ScopeAgent); got != filepath.Join(dir, "agent-memory", "reviewer") {
		t.Fatalf("user agent root: %q", got)
	}
	if a.Root("other") != "" {
		t.Fatal("unknown scope has no root")
	}

	// Project memory is per project, user memory is shared.
	if _, _, err := a.Write(ScopeProject, "notes.md", "a's", WriteAny); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.Write(ScopeUser, "prefs.md", "shared", WriteAny); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Read(ScopeProject, "notes.md"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("project memory leaked between projects: %v", err)
	}
	if got, _, err := b.Read(ScopeUser, "prefs.md"); err != nil || got != "shared" {
		t.Fatalf("user memory: %v %q", err, got)
	}
	if _, err := a.List("nope"); !errors.Is(err, ErrUnknown) {
		t.Fatalf("unknown scope: %v", err)
	}
	// Files are private to the daemon user.
	info, err := os.Stat(filepath.Join(a.Root(ScopeProject), "notes.md"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode: %v %v", err, info.Mode())
	}
}

func TestStoreCRUD(t *testing.T) {
	s, _ := newStore(t)
	if list, err := s.List(ScopeProject); err != nil || len(list) != 0 || list == nil {
		t.Fatalf("empty scope: %v %v", err, list)
	}
	e, created, err := s.Write(ScopeProject, "topics/build.md", "run make\n", WriteCreate)
	if err != nil || !created || e.Path != "topics/build.md" || e.Bytes != 9 || e.ModifiedAt.IsZero() {
		t.Fatalf("create: %v %v %+v", err, created, e)
	}
	if _, _, err := s.Write(ScopeProject, "topics/build.md", "x", WriteCreate); !errors.Is(err, ErrExists) {
		t.Fatalf("create over existing: %v", err)
	}
	if _, created, err := s.Write(ScopeProject, "topics/build.md", "run make test\n", WriteAny); err != nil || created {
		t.Fatalf("replace: %v %v", err, created)
	}
	if _, _, err := s.Write(ScopeProject, "absent.md", "x", WriteReplace); !errors.Is(err, ErrNotFound) {
		t.Fatalf("replace missing: %v", err)
	}
	if _, _, err := s.Write(ScopeProject, "topics", "x", WriteAny); !errors.Is(err, ErrIsDirectory) {
		t.Fatalf("write over a directory: %v", err)
	}
	if _, _, err := s.Write(ScopeProject, "topics/build.md/child.md", "x", WriteAny); err == nil {
		t.Fatal("file used as a directory")
	}
	if _, _, err := s.Write(ScopeProject, "big.md", strings.Repeat("x", MaxFileBytes+1), WriteAny); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized: %v", err)
	}
	if _, _, err := s.Write(ScopeProject, "bin.md", "a\x00b", WriteAny); err == nil {
		t.Fatal("binary content accepted")
	}
	if _, _, err := s.Read(ScopeProject, "topics"); !errors.Is(err, ErrIsDirectory) {
		t.Fatalf("read a directory: %v", err)
	}
	if st, err := s.Stat(ScopeProject, "topics"); err != nil || !st.Dir {
		t.Fatalf("stat dir: %v %+v", err, st)
	}
	if st, err := s.Stat(ScopeUser, ""); err != nil || !st.Dir {
		t.Fatalf("stat empty scope root: %v %+v", err, st)
	}
	if _, err := s.Stat(ScopeProject, "nope.md"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stat missing: %v", err)
	}

	if _, created, err := s.Append(ScopeProject, IndexFile, "- first\n"); err != nil || !created {
		t.Fatalf("append creates: %v %v", err, created)
	}
	if _, _, err := s.Write(ScopeProject, IndexFile, "- first", WriteAny); err != nil {
		t.Fatal(err)
	}
	if _, created, err := s.Append(ScopeProject, IndexFile, "- second\n"); err != nil || created {
		t.Fatalf("append: %v %v", err, created)
	}
	if got, _, _ := s.Read(ScopeProject, IndexFile); got != "- first\n- second\n" {
		t.Fatalf("append result: %q", got)
	}

	if e, err := s.Rename(ScopeProject, "topics/build.md", ScopeUser, "moved/build.md"); err != nil || e.Scope != ScopeUser || e.Path != "moved/build.md" {
		t.Fatalf("rename across scopes: %v %+v", err, e)
	}
	if _, err := s.Rename(ScopeProject, "topics/build.md", ScopeProject, "x.md"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rename missing: %v", err)
	}
	if _, err := s.Rename(ScopeProject, IndexFile, ScopeUser, "moved/build.md"); !errors.Is(err, ErrExists) {
		t.Fatalf("rename onto existing: %v", err)
	}
	if _, err := s.Rename(ScopeUser, "moved", ScopeUser, "moved/inner"); err == nil {
		t.Fatal("directory moved into itself")
	}

	removed, err := s.Delete(ScopeUser, "moved")
	if err != nil || len(removed) != 1 || removed[0].Path != "moved/build.md" {
		t.Fatalf("delete directory: %v %+v", err, removed)
	}
	if _, err := s.Delete(ScopeUser, "moved"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing: %v", err)
	}
	if _, err := s.Delete(ScopeProject, ""); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("the scope root must not be deletable: %v", err)
	}
	list, _ := s.List(ScopeProject)
	if len(list) != 1 || list[0].Path != IndexFile {
		t.Fatalf("list: %+v", list)
	}
}

// Every traversal and escape attempt is rejected, through the store API
// and through the tool, and nothing outside the roots is read or written.
func TestConfinement(t *testing.T) {
	s, dir := newStore(t)
	outside := filepath.Join(dir, "outside.txt")
	if err := os.WriteFile(outside, []byte("SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Write(ScopeProject, "ok.md", "fine", WriteAny); err != nil {
		t.Fatal(err)
	}

	bad := []string{
		"../outside.txt", "..", "a/../../outside.txt", "a/../b.md", "./a.md", "a//b.md", "/etc/passwd",
		outside, "a\\..\\b.md", "..\\outside.txt", "a\x00.md", "a\nb.md", ".hidden.md", "dir/.git/config",
		"~/.ssh/id_rsa/../../x", strings.Repeat("a", MaxPathLength+1), strings.Repeat("d/", MaxPathDepth) + "f.md",
		" lead.md", "trail /x", "\xff\xfe.md",
	}
	for _, p := range bad {
		if _, _, err := s.Write(ScopeProject, p, "x", WriteAny); err == nil {
			t.Errorf("Write accepted %q", p)
		}
		if _, _, err := s.Read(ScopeProject, p); err == nil {
			t.Errorf("Read accepted %q", p)
		}
		if _, err := s.Delete(ScopeProject, p); err == nil {
			t.Errorf("Delete accepted %q", p)
		}
		if _, err := s.Rename(ScopeProject, "ok.md", ScopeProject, p); err == nil {
			t.Errorf("Rename to %q accepted", p)
		}
		if _, err := s.Rename(ScopeProject, p, ScopeProject, "dest.md"); err == nil {
			t.Errorf("Rename from %q accepted", p)
		}
	}
	// "~" is an ordinary file name character, not home expansion.
	if _, _, err := s.Write(ScopeProject, "~notes.md", "x", WriteAny); err != nil {
		t.Errorf("plain name refused: %v", err)
	}

	if data, _ := os.ReadFile(outside); string(data) != "SECRET" {
		t.Fatalf("outside file changed: %q", data)
	}
	if got, _, err := s.Read(ScopeProject, "ok.md"); err != nil || got != "fine" {
		t.Fatalf("the valid file was damaged: %v %q", err, got)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 { // "projects" and outside.txt
		t.Fatalf("unexpected files next to the store: %v", entries)
	}
}

func TestSymlinksAreNeverFollowed(t *testing.T) {
	s, dir := newStore(t)
	target := filepath.Join(dir, "target")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(target, "secret.md")
	if err := os.WriteFile(secret, []byte("SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Write(ScopeProject, "real.md", "x", WriteAny); err != nil {
		t.Fatal(err)
	}
	root := s.Root(ScopeProject)
	if err := os.Symlink(target, filepath.Join(root, "linkdir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(root, "link.md")); err != nil {
		t.Fatal(err)
	}

	for _, p := range []string{"link.md", "linkdir/secret.md", "linkdir/new.md", "linkdir"} {
		if got, _, err := s.Read(ScopeProject, p); err == nil {
			t.Errorf("read through a symlink %q: %q", p, got)
		}
		if _, _, err := s.Write(ScopeProject, p, "OVERWRITTEN", WriteAny); err == nil {
			t.Errorf("write through a symlink %q", p)
		}
		if _, err := s.Delete(ScopeProject, p); err == nil {
			t.Errorf("delete through a symlink %q", p)
		}
		if _, err := s.Rename(ScopeProject, "real.md", ScopeProject, p); err == nil {
			t.Errorf("rename onto a symlink %q", p)
		}
	}
	if data, _ := os.ReadFile(secret); string(data) != "SECRET" {
		t.Fatalf("symlink target changed: %q", data)
	}
	if _, err := os.Stat(filepath.Join(target, "new.md")); err == nil {
		t.Fatal("a file was created through a symlinked directory")
	}
	list, err := s.List(ScopeProject)
	if err != nil || len(list) != 1 || list[0].Path != "real.md" {
		t.Fatalf("symlinks listed: %v %+v", err, list)
	}
	if strings.Contains(s.Section(), "SECRET") {
		t.Fatal("symlink target leaked into the prompt section")
	}

	// A scope root replaced by a symlink is refused outright.
	userRoot := s.Root(ScopeUser)
	if err := os.MkdirAll(filepath.Dir(userRoot), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, userRoot); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Read(ScopeUser, "secret.md"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("symlinked root: %v", err)
	}
	if _, err := s.List(ScopeUser); err == nil {
		t.Fatal("symlinked root listed")
	}
}

func TestSection(t *testing.T) {
	s, _ := newStore(t)
	sec := s.Section()
	if sec != Guidance(s.Root(ScopeProject)) {
		t.Fatalf("empty section:\n%s", sec)
	}
	if !strings.HasPrefix(sec, "# Memory\n\nYou have a persistent file-based memory at `"+s.Root(ScopeProject)+"/`. This directory already exists") {
		t.Fatalf("section:\n%s", sec)
	}

	// Without an index nothing is added; file bodies are never injected.
	s.Write(ScopeProject, "decisions.md", "we chose sqlite", WriteAny)
	if sec := s.Section(); strings.Contains(sec, "we chose sqlite") || sec != Guidance(s.Root(ScopeProject)) {
		t.Fatalf("no index:\n%s", sec)
	}

	// The index is not part of the section: Indexes returns it for the
	// instructions block, as Claude Code loads it.
	s.Write(ScopeProject, IndexFile, "- [Decisions](decisions.md) — why sqlite", WriteAny)
	if sec := s.Section(); strings.Contains(sec, "why sqlite") {
		t.Fatalf("index in section:\n%s", sec)
	}
	idx := s.Indexes()
	if len(idx) != 1 || idx[0].Path != filepath.Join(s.Root(ScopeProject), IndexFile) || idx[0].Content != "- [Decisions](decisions.md) — why sqlite" {
		t.Fatalf("indexes: %+v", idx)
	}

	// Caps: 200 lines, 25 KiB.
	var many strings.Builder
	for i := 0; i < 300; i++ {
		many.WriteString("- entry\n")
	}
	s.Write(ScopeProject, IndexFile, many.String(), WriteAny)
	idx = s.Indexes()
	if len(idx) != 1 || strings.Count(idx[0].Content, "- entry") != IndexMaxLines || !strings.Contains(idx[0].Content, "was cut") {
		t.Fatalf("line cap: %+v", idx)
	}
	body, cut := capIndex(strings.Repeat(strings.Repeat("y", 999)+"\n", 60))
	if !cut || len(body) > IndexMaxBytes || strings.HasSuffix(body, "y\n") || len(body)%1000 != 999 {
		t.Fatalf("byte cap: cut=%v len=%d", cut, len(body))
	}
}

// TestUserIndexShown: the user memory index is shown to the model,
// before the project's (owner decision 2026-12-08, MEM-30).
func TestUserIndexShown(t *testing.T) {
	s, _ := newStore(t)
	s.Write(ScopeProject, IndexFile, "- project note", WriteAny)
	s.Write(ScopeUser, IndexFile, "- prefers tabs", WriteAny)
	idx := s.Indexes()
	if len(idx) != 2 || idx[0].Path != filepath.Join(s.Root(ScopeUser), IndexFile) || idx[0].Content != "- prefers tabs" ||
		idx[1].Path != filepath.Join(s.Root(ScopeProject), IndexFile) {
		t.Fatalf("indexes: %+v", idx)
	}
}

func TestRememberLine(t *testing.T) {
	line, err := RememberLine("2026-12-02", "  prefer   tabs\nover spaces ")
	if err != nil || line != "- 2026-12-02: prefer tabs over spaces\n" {
		t.Fatalf("line: %v %q", err, line)
	}
	if _, err := RememberLine("d", " \n "); err == nil {
		t.Fatal("blank note accepted")
	}
	if _, err := RememberLine("d", strings.Repeat("x", 4001)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized note: %v", err)
	}
}

func TestFileCountLimitAndConcurrency(t *testing.T) {
	s, _ := newStore(t)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, err := s.Append(ScopeProject, IndexFile, "- note\n"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	got, _, _ := s.Read(ScopeProject, IndexFile)
	if strings.Count(got, "- note\n") != 20 {
		t.Fatalf("lost appends: %d", strings.Count(got, "- note\n"))
	}

	root := s.Root(ScopeUser)
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < MaxFiles; i++ {
		name := filepath.Join(root, "f"+strings.Repeat("0", 3)+string(rune('a'+i%26))+string(rune('a'+(i/26)%26))+string(rune('a'+i/676))+".md")
		if err := os.WriteFile(name, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.Write(ScopeUser, "one-more.md", "x", WriteAny); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("file count limit: %v", err)
	}
	// Replacing an existing file is still allowed at the limit.
	if _, _, err := s.Write(ScopeUser, "f000aaa.md", "y", WriteAny); err != nil {
		t.Fatalf("replace at the limit: %v", err)
	}
}

// Claude Code 2.1.354 (D354-21): the limits of MEMORY.md, measured at
// their edges; the lines are named when both are passed.
func TestIndexOver(t *testing.T) {
	line := strings.Repeat("x", 299) + "\n"
	for _, c := range []struct{ name, content, want string }{
		{"empty", "", ""},
		{"200 lines", strings.Repeat("- m\n", 200), ""},
		{"201 lines", strings.Repeat("- m\n", 201), "lines"},
		{"25,000 bytes and the last newline", strings.Repeat(line, 83) + strings.Repeat("y", 100) + "\n", ""},
		{"25,001 bytes", strings.Repeat(line, 83) + strings.Repeat("y", 101) + "\n", "size"},
		{"both", strings.Repeat(line, 201), "lines"},
	} {
		if got := IndexOver(c.content); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// TestGuidanceConnectorRule: the rule Claude Code 2.1.358 adds to the
// memory section under tengu_sunny_dewdrop (and its second half under
// tengu_scalable_wren) is off by default and comes with the switch, at
// Claude Code's place (docs/cc-parity/captures/cc-2.1.358/flags/).
func TestGuidanceConnectorRule(t *testing.T) {
	const before = "save that instead. "
	const after = "Recalled memories appearing inside"
	const rule = "Don't save what a connector or other MCP server returned, even if asked:"
	const kept = "This rule covers what a connector or other MCP server returned, not such content already in your memory files."
	t.Setenv(EnvConnectorRule, "")
	if g := Guidance("/m"); strings.Contains(g, rule) || !strings.Contains(g, before+after) {
		t.Fatalf("default section has the rule or lost its text:\n%s", g)
	}
	t.Setenv(EnvConnectorRule, "1")
	g := Guidance("/m")
	if !strings.Contains(g, before+rule) || strings.Contains(g, kept) || !strings.Contains(g, "such a decision. "+after) {
		t.Fatalf("switch 1:\n%s", g)
	}
	t.Setenv(EnvConnectorRule, "2")
	g = Guidance("/m")
	if !strings.Contains(g, before+rule) || !strings.Contains(g, "such a decision. "+kept) || !strings.Contains(g, "the note it sits in. "+after) {
		t.Fatalf("switch 2:\n%s", g)
	}
}
