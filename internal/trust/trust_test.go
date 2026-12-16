package trust

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

func testDB(t *testing.T) *sqlite.DB {
	t.Helper()
	var b [6]byte
	_, _ = rand.Read(b[:])
	db, err := sqlite.Open(context.Background(), fmt.Sprintf("file:sxh_trust_%s?mode=memory&cache=shared", hex.EncodeToString(b[:])), time.Second, 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := sqlite.Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	return db
}

func mkdir(t *testing.T, parts ...string) string {
	t.Helper()
	p := filepath.Join(parts...)
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func write(t *testing.T, content string, parts ...string) string {
	t.Helper()
	p := filepath.Join(parts...)
	mkdir(t, filepath.Dir(p))
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTrustAncestorsAndOverrides(t *testing.T) {
	ctx := context.Background()
	s := New(testDB(t))
	root, _ := Canonical(t.TempDir())
	parent := mkdir(t, root, "parent")
	child := mkdir(t, parent, "child")
	grand := mkdir(t, child, "grand")
	other := mkdir(t, root, "other")

	st, err := s.Get(ctx, child)
	if err != nil || st.Trusted || st.Decided || st.Path != child {
		t.Fatalf("undecided: %+v %v", st, err)
	}
	if _, err := s.Set(ctx, parent, true, "cli-1"); err != nil {
		t.Fatal(err)
	}
	st, _ = s.Get(ctx, grand)
	if !st.Trusted || !st.Decided || !st.Inherited() || st.DecidedPath != parent || st.DecidedBy != "cli-1" || st.DecidedAt.IsZero() {
		t.Fatalf("ancestor trust must cover subdirectories: %+v", st)
	}
	if ok, _ := s.Trusted(ctx, other); ok {
		t.Fatal("a sibling must not be trusted")
	}
	if ok, _ := s.Trusted(ctx, root); ok {
		t.Fatal("the parent of a trusted directory must not be trusted")
	}
	// The nearest decision wins: an explicit "no" on the child.
	if _, err := s.Set(ctx, child, false, "cli-2"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.Trusted(ctx, grand); ok {
		t.Fatal("nearest decision (untrusted child) must win")
	}
	st, _ = s.Get(ctx, child)
	if st.Trusted || !st.Decided || st.Inherited() {
		t.Fatalf("explicit untrusted: %+v", st)
	}
	if ok, _ := s.Trusted(ctx, parent); !ok {
		t.Fatal("parent stays trusted")
	}
	// A path that does not exist yet is still covered by its ancestor.
	if ok, _ := s.Trusted(ctx, filepath.Join(parent, "new", "dir")); !ok {
		t.Fatal("non-existent subdirectory of a trusted directory")
	}
}

func TestTrustPathValidationAndSymlinks(t *testing.T) {
	ctx := context.Background()
	s := New(testDB(t))
	for _, bad := range []string{"", "relative/path", "a\x00b"} {
		if _, err := s.Get(ctx, bad); !errors.Is(err, ErrBadPath) {
			t.Errorf("Get(%q): %v", bad, err)
		}
		if _, err := s.Set(ctx, bad, true, "c"); !errors.Is(err, ErrBadPath) {
			t.Errorf("Set(%q): %v", bad, err)
		}
		if _, err := s.Trusted(ctx, bad); err == nil {
			t.Errorf("Trusted(%q) accepted", bad)
		}
	}
	root, _ := Canonical(t.TempDir())
	if _, err := s.Set(ctx, filepath.Join(root, "missing"), true, "c"); !errors.Is(err, ErrBadPath) {
		t.Fatalf("missing directory: %v", err)
	}
	if _, err := s.Set(ctx, write(t, "x", root, "file.txt"), true, "c"); !errors.Is(err, ErrBadPath) {
		t.Fatalf("file: %v", err)
	}
	real := mkdir(t, root, "real")
	link := filepath.Join(root, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("symlinks unavailable")
	}
	st, err := s.Set(ctx, link, true, "c")
	if err != nil || st.Path != real {
		t.Fatalf("symlink must be canonicalised: %+v %v", st, err)
	}
	if ok, _ := s.Trusted(ctx, real); !ok {
		t.Fatal("trust through the link applies to the real path")
	}
	if ok, _ := s.Trusted(ctx, link+"/"); !ok {
		t.Fatal("trailing slash")
	}
}

func TestListing(t *testing.T) {
	root, _ := Canonical(t.TempDir())
	repo := mkdir(t, root, "repo")
	mkdir(t, repo, ".git")
	ws := mkdir(t, repo, "pkg", "app")

	if got := Listing(ws); len(got) != 0 {
		t.Fatalf("empty workspace: %+v", got)
	}
	write(t, "above the git root", root, "AGENTS.md") // not collected
	write(t, "rules", repo, "AGENTS.md")
	write(t, "rules", repo, "pkg", "CLAUDE.md")
	write(t, "rules", ws, "CLAUDE.local.md")
	write(t, "rules", ws, ".sxh", "AGENTS.md")
	write(t, `{"mcpServers":{"a":{},"b":{}}}`, ws, ".mcp.json")
	write(t, `{"rules":[{"tool":"x","effect":"allow"}]}`, ws, ".sxh", "permissions.json")
	write(t, `{"hooks":{"PreToolUse":[]}}`, ws, ".sxh", "hooks.json")
	write(t, `{"hooks":{"A":[],"B":[]},"permissions":{"allow":["x","y"],"deny":["z"]}}`, ws, ".claude", "settings.json")
	write(t, "#!/bin/sh", ws, ".sxh", "hooks", "pre.sh")
	write(t, "cmd", ws, ".sxh", "commands", "deploy.md")
	write(t, "cmd", ws, ".sxh", "commands", "sub", "x.md")
	write(t, "not a command", ws, ".sxh", "commands", "notes.txt")
	write(t, "skill", ws, ".claude", "skills", "pdf", "SKILL.md")
	write(t, "not json", ws, ".sxh", "settings.json")

	got := Listing(ws)
	by := map[string][]Entry{}
	for _, e := range got {
		if !filepath.IsAbs(e.Path) {
			t.Errorf("path not absolute: %+v", e)
		}
		by[e.Kind] = append(by[e.Kind], e)
	}
	want := map[string]int{KindInstructions: 4, KindMCP: 1, KindPermissions: 2, KindHooks: 3, KindCommands: 2, KindSkills: 1, KindSettings: 2}
	for kind, n := range want {
		if len(by[kind]) != n {
			t.Errorf("%s: got %d entries %+v, want %d", kind, len(by[kind]), by[kind], n)
		}
	}
	if d := by[KindMCP][0].Detail; d != "2 servers" {
		t.Errorf("mcp detail %q", d)
	}
	details := map[string]bool{}
	for _, e := range by[KindPermissions] {
		details[e.Detail] = true
	}
	if !details["1 rule"] || !details["2 allow rules, 1 deny rule"] {
		t.Errorf("permission details: %+v", by[KindPermissions])
	}
	for i := 1; i < len(got); i++ {
		a, b := got[i-1], got[i]
		if a.Kind > b.Kind || (a.Kind == b.Kind && a.Path > b.Path) {
			t.Fatalf("not sorted at %d: %+v %+v", i, a, b)
		}
	}
	if got := Listing("relative"); got == nil || len(got) != 0 {
		t.Fatalf("invalid path listing: %+v", got)
	}
}

// TOOL-84: a Yes for the home folder, or a folder containing it, is never
// recorded (it would cover every project below), as Claude Code keeps
// that answer for one session; a No can be recorded, and folders below
// the home folder are trusted as usual.
func TestTrustHomeFolder(t *testing.T) {
	ctx := context.Background()
	s := New(testDB(t))
	root, _ := Canonical(t.TempDir())
	home := mkdir(t, root, "home", "dev")
	proj := mkdir(t, home, "src", "calc")
	s.SetHome(home)

	for _, p := range []string{home, filepath.Dir(home), root} {
		if _, err := s.Set(ctx, p, true, "alice"); !errors.Is(err, ErrHomeFolder) {
			t.Fatalf("Set(%s, true) = %v, want ErrHomeFolder", p, err)
		}
		if st, err := s.Get(ctx, p); err != nil || !st.Home || st.Trusted || st.Decided {
			t.Fatalf("Get(%s) = %+v %v", p, st, err)
		}
	}
	st, err := s.Set(ctx, proj, true, "alice")
	if err != nil || !st.Trusted || st.Home {
		t.Fatalf("Set(project below home) = %+v %v", st, err)
	}
	if st, err := s.Get(ctx, home); err != nil || st.Trusted {
		t.Fatalf("home after trusting a project: %+v %v", st, err)
	}
	if st, err := s.Set(ctx, home, false, "alice"); err != nil || st.Trusted || !st.Decided || !st.Home {
		t.Fatalf("Set(home, false) = %+v %v", st, err)
	}
	// No home folder known: nothing is special.
	s.SetHome("")
	if st, err := s.Set(ctx, root, true, "alice"); err != nil || !st.Trusted || st.Home {
		t.Fatalf("without a home folder: %+v %v", st, err)
	}
}

// Claude Code's ~/.claude.json projects[<dir>].hasTrustDialogAccepted
// trusts a folder and its subfolders; sxh reads ~/.sxh.json the same
// way, after its own records: a recorded decision on the folder or a
// nearer one wins, a false in the file trusts nothing, an entry for the
// home folder (or above) is ignored, and a file inside the folder asked
// about is never read (a project cannot trust itself).
func TestTrustGlobalFile(t *testing.T) {
	ctx := context.Background()
	s := New(testDB(t))
	root, _ := Canonical(t.TempDir())
	home := mkdir(t, root, "home")
	s.SetHome(home)
	proj := mkdir(t, home, "src", "calc")
	sub := mkdir(t, proj, "pkg")
	other := mkdir(t, home, "src", "other")
	declined := mkdir(t, home, "src", "declined")
	global := write(t, fmt.Sprintf(`{"projects": {%q: {"hasTrustDialogAccepted": true}, %q: {"hasTrustDialogAccepted": false}, %q: {"hasTrustDialogAccepted": true}, %q: {"hasTrustDialogAccepted": true}}}`,
		proj, other, home, declined), home, ".sxh.json")
	s.SetGlobalFile(global)

	for _, p := range []string{proj, sub} {
		st, err := s.Get(ctx, p)
		if err != nil || !st.Trusted || !st.Decided || st.DecidedPath != proj || st.DecidedBy != DecidedByGlobalFile {
			t.Fatalf("Get(%s) = %+v %v", p, st, err)
		}
	}
	if st, err := s.Get(ctx, other); err != nil || st.Trusted || st.Decided {
		t.Fatalf("a false in the file: %+v %v", st, err)
	}
	if st, err := s.Get(ctx, home); err != nil || st.Trusted {
		t.Fatalf("the home folder trusted from the file: %+v %v", st, err)
	}
	// The daemon's own No on the folder wins over the file's Yes.
	if _, err := s.Set(ctx, declined, false, "alice"); err != nil {
		t.Fatal(err)
	}
	if st, err := s.Get(ctx, declined); err != nil || st.Trusted || st.DecidedBy != "alice" {
		t.Fatalf("recorded No: %+v %v", st, err)
	}
	// A global file inside the project is never read.
	inner := write(t, fmt.Sprintf(`{"projects": {%q: {"hasTrustDialogAccepted": true}}}`, other), other, ".data", ".sxh.json")
	s.SetGlobalFile(inner)
	if st, err := s.Get(ctx, other); err != nil || st.Trusted {
		t.Fatalf("a project trusted by its own file: %+v %v", st, err)
	}
	// No file: nothing changes.
	s.SetGlobalFile("")
	if st, err := s.Get(ctx, proj); err != nil || st.Trusted {
		t.Fatalf("without a global file: %+v %v", st, err)
	}
}

// PERF-DMN-05: the global file is parsed once while it is unchanged, and
// an edit (in place, or replaced by a rename as the daemon writes it)
// counts at the next Get, as before.
func TestTrustGlobalFileEdits(t *testing.T) {
	ctx := context.Background()
	s := New(testDB(t))
	root, _ := Canonical(t.TempDir())
	home := mkdir(t, root, "home")
	s.SetHome(home)
	proj := mkdir(t, home, "src", "calc")
	accept := func(v bool) string {
		return fmt.Sprintf(`{"projects": {%q: {"hasTrustDialogAccepted": %v}}}`, proj, v)
	}
	global := write(t, accept(true), home, ".sxh.json")
	s.SetGlobalFile(global)
	trusted := func() bool {
		t.Helper()
		st, err := s.Get(ctx, proj)
		if err != nil {
			t.Fatal(err)
		}
		return st.Trusted
	}
	if !trusted() || !trusted() {
		t.Fatal("trusted by the file")
	}
	first := s.readGlobal()
	if s.readGlobal() != first {
		t.Fatal("an unchanged file is parsed again")
	}
	// In place, a different size.
	if err := os.WriteFile(global, []byte(accept(false)), 0o644); err != nil {
		t.Fatal(err)
	}
	if trusted() {
		t.Fatal("an edit in place is not seen")
	}
	// Replaced by a rename, the same size as before.
	tmp := write(t, accept(true)+" ", home, ".sxh.json.tmp")
	if err := os.Rename(tmp, global); err != nil {
		t.Fatal(err)
	}
	if !trusted() {
		t.Fatal("a replaced file is not seen")
	}
	// Removed: no trust from it.
	if err := os.Remove(global); err != nil {
		t.Fatal(err)
	}
	if trusted() {
		t.Fatal("a removed file still trusts")
	}
}
