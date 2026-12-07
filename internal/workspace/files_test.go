package workspace

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

func paths(files []FileEntry) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		out = append(out, f.Path)
	}
	return out
}

func has(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func TestListFilesGitHonoursGitignore(t *testing.T) {
	root := gitRepo(t)
	write(t, root, ".gitignore", "ignored.log\nbuild/\n")
	write(t, root, "ignored.log", "x")
	write(t, root, "build/out.bin", "x")
	write(t, root, "src/main.go", "package main")
	write(t, root, "src/util/strings.go", "package util")
	write(t, root, "untracked.txt", "new")
	ws, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ws.ListFiles(context.Background(), ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got := paths(res.Files)
	for _, want := range []string{"a.txt", ".gitignore", "src/main.go", "src/util/strings.go", "untracked.txt"} {
		if !has(got, want) {
			t.Errorf("missing %s in %v", want, got)
		}
	}
	for _, bad := range []string{"ignored.log", "build/out.bin"} {
		if has(got, bad) {
			t.Errorf("gitignored %s listed", bad)
		}
	}
	for _, f := range res.Files {
		if strings.HasPrefix(f.Path, ".git/") {
			t.Errorf(".git content listed: %s", f.Path)
		}
		if f.Path == "a.txt" && (f.Size == nil || *f.Size != int64(len("content"))) {
			t.Errorf("size of a.txt: %v", f.Size)
		}
	}
	if res.Truncated || res.NextCursor != "" || res.Total != len(res.Files) {
		t.Errorf("unexpected paging state: %+v", res)
	}

	// A tracked file deleted from the work tree is not offered.
	if err := os.Remove(filepath.Join(root, "a.txt")); err != nil {
		t.Fatal(err)
	}
	res, err = ws.ListFiles(context.Background(), ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if has(paths(res.Files), "a.txt") {
		t.Error("deleted tracked file listed")
	}
}

func TestListFilesIncludeDirs(t *testing.T) {
	root := gitRepo(t)
	write(t, root, "src/util/strings.go", "package util")
	ws, _ := New(root)
	res, err := ws.ListFiles(context.Background(), ListOptions{IncludeDirs: true})
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, f := range res.Files {
		kinds[f.Path] = f.Kind
	}
	if kinds["src"] != KindDir || kinds["src/util"] != KindDir || kinds["src/util/strings.go"] != KindFile {
		t.Fatalf("kinds: %v", kinds)
	}
	res, _ = ws.ListFiles(context.Background(), ListOptions{})
	for _, f := range res.Files {
		if f.Kind == KindDir {
			t.Fatalf("directory %s listed without include_dirs", f.Path)
		}
	}
}

func TestListFilesNonGitWalkCapsAndSkips(t *testing.T) {
	root := t.TempDir()
	write(t, root, "node_modules/pkg/index.js", "x")
	write(t, root, ".git/config", "x") // a stray directory, not a repository
	for i := 0; i < 30; i++ {
		write(t, root, filepath.Join("d", "f"+string(rune('a'+i%26))+string(rune('a'+i/26))+".txt"), "x")
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	ws, _ := New(root)
	res, err := ws.ListFiles(context.Background(), ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 30 || res.Truncated {
		t.Fatalf("want 30 files, got %d (truncated=%v): %v", len(res.Files), res.Truncated, paths(res.Files))
	}
	for _, f := range res.Files {
		if strings.HasPrefix(f.Path, "node_modules/") || strings.HasPrefix(f.Path, ".git/") || f.Path == "link" {
			t.Errorf("unexpected entry %s", f.Path)
		}
	}
	res, err = ws.ListFiles(context.Background(), ListOptions{MaxFiles: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 10 || !res.Truncated {
		t.Fatalf("cap: %d files truncated=%v", len(res.Files), res.Truncated)
	}
	// An exhausted time budget truncates instead of hanging.
	big := t.TempDir()
	for i := 0; i < 300; i++ {
		write(t, big, filepath.Join("x", "f"+strings.Repeat("a", i%7)+string(rune('a'+i%26))+string(rune('a'+(i/26)%26))+".txt"), "x")
	}
	ws2, _ := New(big)
	res, err = ws2.ListFiles(context.Background(), ListOptions{Budget: time.Nanosecond})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated {
		t.Fatalf("expected a truncated walk, got %d files", len(res.Files))
	}
}

func TestListFilesRankingAndPaging(t *testing.T) {
	root := t.TempDir()
	for _, p := range []string{
		"internal/server/routes.go", "internal/server/routes_core.go", "docs/routes.md",
		"cmd/router/main.go", "README.md", "internal/workspace/roots.go", "x/r/o/u/t/e/s.txt",
	} {
		write(t, root, p, "x")
	}
	ws, _ := New(root)
	ctx := context.Background()
	res, err := ws.ListFiles(ctx, ListOptions{Query: "routes.go"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) == 0 || res.Files[0].Path != "internal/server/routes.go" {
		t.Fatalf("best match: %v", paths(res.Files))
	}
	if has(paths(res.Files), "README.md") {
		t.Fatal("non-matching file returned")
	}
	// Matching is anywhere in the path and case-insensitive.
	res, _ = ws.ListFiles(ctx, ListOptions{Query: "SERVER/rou"})
	if len(res.Files) != 0 {
		t.Fatalf("an upper-case query is case-sensitive: %v", paths(res.Files))
	}
	res, _ = ws.ListFiles(ctx, ListOptions{Query: "server rou"})
	if len(res.Files) < 2 || !strings.HasPrefix(res.Files[0].Path, "internal/server/routes") {
		t.Fatalf("path query: %v", paths(res.Files))
	}
	res, _ = ws.ListFiles(ctx, ListOptions{Query: "readme"})
	if len(res.Files) != 1 || res.Files[0].Path != "README.md" {
		t.Fatalf("case-insensitive: %v", paths(res.Files))
	}
	// A contiguous base-name hit outranks a scattered subsequence.
	res, _ = ws.ListFiles(ctx, ListOptions{Query: "routes"})
	last := res.Files[len(res.Files)-1].Path
	if last != "x/r/o/u/t/e/s.txt" {
		t.Fatalf("scattered match should rank last: %v", paths(res.Files))
	}

	// Paging walks every match exactly once, in a stable order.
	var seen []string
	cursor := ""
	for page := 0; page < 10; page++ {
		res, err := ws.ListFiles(ctx, ListOptions{Limit: 3, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		if res.Total != 7 {
			t.Fatalf("total: %d", res.Total)
		}
		seen = append(seen, paths(res.Files)...)
		if res.NextCursor == "" {
			break
		}
		cursor = res.NextCursor
	}
	if len(seen) != 7 {
		t.Fatalf("paged %d entries: %v", len(seen), seen)
	}
	for i := 1; i < len(seen); i++ {
		if seen[i-1] >= seen[i] {
			t.Fatalf("pages not ordered or duplicated: %v", seen)
		}
	}
	if _, err := ws.ListFiles(ctx, ListOptions{Cursor: "nope"}); err == nil {
		t.Fatal("invalid cursor accepted")
	}
	if _, err := ws.ListFiles(ctx, ListOptions{Cursor: "-1"}); err == nil {
		t.Fatal("negative cursor accepted")
	}
	if res, err := ws.ListFiles(ctx, ListOptions{Cursor: "999"}); err != nil || len(res.Files) != 0 || res.NextCursor != "" {
		t.Fatalf("cursor past the end: %v %+v", err, res)
	}
	if _, err := ws.ListFiles(ctx, ListOptions{Query: strings.Repeat("a", 300)}); err == nil {
		t.Fatal("oversized query accepted")
	}
}

func TestFuzzyScore(t *testing.T) {
	if _, ok := FuzzyScore("xyz", "internal/a.go"); ok {
		t.Fatal("non-subsequence matched")
	}
	if _, ok := FuzzyScore("ba", "ab"); ok {
		t.Fatal("order must matter")
	}
	exact, _ := FuzzyScore("main.go", "cmd/main.go")
	scattered, ok := FuzzyScore("main.go", "m/a/i/n/x.g/o")
	if !ok || exact <= scattered {
		t.Fatalf("exact %d must beat scattered %d", exact, scattered)
	}
	short, _ := FuzzyScore("util", "util.go")
	long, _ := FuzzyScore("util", "a/very/long/path/to/some/util.go")
	if short <= long {
		t.Fatalf("shorter path %d must beat longer %d", short, long)
	}
	if _, ok := FuzzyScore("Main", "cmd/main.go"); ok {
		t.Fatal("smart case: an upper-case query must be case-sensitive")
	}
	if _, ok := FuzzyScore("Main", "cmd/Main.go"); !ok {
		t.Fatal("smart case: exact case must match")
	}
	if s, ok := FuzzyScore("  ", "a"); !ok || s != 0 {
		t.Fatal("blank query matches everything")
	}
}

func TestListFilesConfinedToRoots(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "ws")
	write(t, root, "in.txt", "x")
	write(t, parent, "outside.txt", "secret")
	extra := filepath.Join(parent, "extra")
	write(t, extra, "lib/e.txt", "x")
	other := filepath.Join(parent, "other")
	write(t, other, "o.txt", "x")
	// A symlink out of the workspace is never followed or offered.
	if err := os.Symlink(other, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}

	ws, _ := New(root)
	res, err := ws.ListFiles(context.Background(), ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := paths(res.Files); len(got) != 1 || got[0] != "in.txt" {
		t.Fatalf("listing leaked outside the root: %v", got)
	}

	if errs := ws.SetExtraRoots([]string{extra}); len(errs) != 0 {
		t.Fatal(errs)
	}
	res, err = ws.ListFiles(context.Background(), ListOptions{IncludeDirs: true})
	if err != nil {
		t.Fatal(err)
	}
	realExtra, _ := filepath.EvalSymlinks(extra)
	got := paths(res.Files)
	if !has(got, "in.txt") || !has(got, filepath.Join(realExtra, "lib/e.txt")) || !has(got, filepath.Join(realExtra, "lib")) {
		t.Fatalf("extra root not listed with absolute paths: %v", got)
	}
	for _, p := range got {
		if strings.Contains(p, "outside.txt") || strings.Contains(p, "o.txt") {
			t.Fatalf("leak: %v", got)
		}
	}
	// Every listed path of an extra root resolves through the workspace.
	if _, err := ws.Resolve(filepath.Join(realExtra, "lib/e.txt")); err != nil {
		t.Fatalf("listed path does not resolve: %v", err)
	}
}

func TestExtraRoots(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "ws")
	extra := filepath.Join(parent, "extra")
	write(t, root, "a.txt", "a")
	write(t, extra, "b.txt", "b")
	write(t, parent, "secret.txt", "s")
	ws, _ := New(root)

	if _, err := ws.Resolve(filepath.Join(extra, "b.txt")); err == nil {
		t.Fatal("path outside every root accepted before add")
	}
	errs := ws.SetExtraRoots([]string{extra, filepath.Join(parent, "missing"), filepath.Join(root, "sub"), root, extra})
	if len(errs) != 2 { // "missing" and the non-existent "sub"
		t.Fatalf("errors: %v", errs)
	}
	realExtra, _ := filepath.EvalSymlinks(extra)
	if got := ws.ExtraRoots(); len(got) != 1 || got[0] != realExtra {
		t.Fatalf("extra roots: %v", got)
	}
	if got := ws.Roots(); len(got) != 2 || got[0] != ws.Root() {
		t.Fatalf("roots: %v", got)
	}
	data, err := ws.ReadFile(filepath.Join(realExtra, "b.txt"), 0)
	if err != nil || string(data) != "b" {
		t.Fatalf("read in extra root: %v %q", err, data)
	}
	if err := ws.WriteFile(filepath.Join(realExtra, "new/c.txt"), []byte("c")); err != nil {
		t.Fatalf("write in extra root: %v", err)
	}
	entries, err := ws.ListDir(realExtra)
	if err != nil || len(entries) != 2 {
		t.Fatalf("list extra root: %v %v", err, entries)
	}
	for _, e := range entries {
		if !filepath.IsAbs(e.Path) {
			t.Fatalf("entry of an extra root must be absolute: %+v", e)
		}
	}
	// Still confined: siblings, traversal and symlink escapes are refused.
	for _, bad := range []string{
		filepath.Join(parent, "secret.txt"),
		filepath.Join(realExtra, "..", "secret.txt"),
		"../extra/b.txt/../../secret.txt",
		realExtra + "-suffix/x",
	} {
		if _, err := ws.Resolve(bad); err == nil {
			t.Errorf("escape accepted: %s", bad)
		}
	}
	if err := os.Symlink(filepath.Join(parent, "secret.txt"), filepath.Join(realExtra, "ln")); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Resolve(filepath.Join(realExtra, "ln")); err == nil {
		t.Error("symlink escape from an extra root accepted")
	}
	// A file is not a root.
	if _, err := CanonicalRoot(filepath.Join(root, "a.txt")); err == nil {
		t.Error("file accepted as root")
	}
	if _, err := CanonicalRoot("  "); err == nil {
		t.Error("blank root accepted")
	}
	ws.SetExtraRoots(nil)
	if _, err := ws.Resolve(filepath.Join(realExtra, "b.txt")); err == nil {
		t.Error("removed root still accepted")
	}
	if !Within("/a/b", "/a/b/c") || Within("/a/b", "/a/bc") || !Within("/a/b", "/a/b") {
		t.Error("Within")
	}
}

// CONF-166: IncludeIgnored (respectGitignore false) lists the files
// .gitignore excludes too; .git itself stays out.
func TestListFilesIncludeIgnored(t *testing.T) {
	root := gitRepo(t)
	write(t, root, ".gitignore", "ignored.log\n")
	write(t, root, "ignored.log", "x")
	ws, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ws.ListFiles(context.Background(), ListOptions{IncludeIgnored: true})
	if err != nil {
		t.Fatal(err)
	}
	got := paths(res.Files)
	if !has(got, "ignored.log") || !has(got, "a.txt") {
		t.Fatalf("listing %v", got)
	}
	for _, p := range got {
		if strings.HasPrefix(p, ".git/") {
			t.Fatalf(".git content listed: %s", p)
		}
	}
}
