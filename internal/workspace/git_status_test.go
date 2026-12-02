package workspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func entryMap(entries []StatusEntry) map[string]StatusEntry {
	m := map[string]StatusEntry{}
	for _, e := range entries {
		m[e.Path] = e
	}
	return m
}

func fileMap(files []DiffFile) map[string]DiffFile {
	m := map[string]DiffFile{}
	for _, f := range files {
		m[f.Path] = f
	}
	return m
}

func TestStatusEntries(t *testing.T) {
	root := gitRepo(t)
	ctx := context.Background()
	write(t, root, "keep.txt", "k\n")
	write(t, root, "old name.txt", "line one\nline two\nline three\n")
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "-q", "-m", "second")

	write(t, root, "a.txt", "changed")       // unstaged modification
	write(t, root, "staged.txt", "s\n")      // staged addition
	write(t, root, "new dir/untracked", "u") // untracked, in a directory with a space
	gitIn(t, root, "add", "staged.txt")
	gitIn(t, root, "mv", "old name.txt", "new name.txt")
	if err := os.Remove(filepath.Join(root, "keep.txt")); err != nil {
		t.Fatal(err)
	}

	st, err := NewGit(root).StatusEntries(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !st.IsRepo || st.Branch != "main" || st.Detached || len(st.Head) < 40 {
		t.Fatalf("header: %+v", st)
	}
	if st.HasUpstream || st.Upstream != "" {
		t.Fatalf("no upstream expected: %+v", st)
	}
	m := entryMap(st.Entries)
	if e := m["a.txt"]; e.Index != "." || e.Worktree != "M" {
		t.Errorf("a.txt: %+v", e)
	}
	if e := m["staged.txt"]; e.Index != "A" || e.Worktree != "." {
		t.Errorf("staged.txt: %+v", e)
	}
	if e := m["new dir/untracked"]; !e.Untracked || e.Index != "?" || e.Worktree != "?" {
		t.Errorf("untracked: %+v (all: %+v)", e, st.Entries)
	}
	if e := m["new name.txt"]; e.Index != "R" || e.OrigPath != "old name.txt" {
		t.Errorf("rename: %+v", e)
	}
	if e := m["keep.txt"]; e.Worktree != "D" {
		t.Errorf("deleted: %+v", e)
	}
}

func TestStatusUpstreamAheadBehind(t *testing.T) {
	origin := gitRepo(t)
	clone := filepath.Join(t.TempDir(), "clone")
	gitIn(t, origin, "clone", "-q", origin, clone)
	gitIn(t, clone, "config", "user.email", "t@sxh.local")
	gitIn(t, clone, "config", "user.name", "t")
	write(t, clone, "local.txt", "x")
	gitIn(t, clone, "add", "-A")
	gitIn(t, clone, "commit", "-q", "-m", "local")
	write(t, origin, "remote.txt", "x")
	gitIn(t, origin, "add", "-A")
	gitIn(t, origin, "commit", "-q", "-m", "remote")
	gitIn(t, clone, "fetch", "-q")

	st, err := NewGit(clone).StatusEntries(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !st.HasUpstream || st.Upstream != "origin/main" || st.Ahead != 1 || st.Behind != 1 {
		t.Fatalf("upstream: %+v", st)
	}
	if len(st.Entries) != 0 {
		t.Fatalf("clean tree expected: %+v", st.Entries)
	}

	gitIn(t, clone, "checkout", "-q", "--detach")
	st, _ = NewGit(clone).StatusEntries(context.Background())
	if !st.Detached || st.Branch != "" {
		t.Fatalf("detached: %+v", st)
	}
}

func TestStatusAndDiffOutsideRepository(t *testing.T) {
	dir := t.TempDir()
	st, err := NewGit(dir).StatusEntries(context.Background())
	if err != nil || st.IsRepo || !strings.Contains(st.Reason, "not a git repository") || st.Entries == nil {
		t.Fatalf("status: %v %+v", err, st)
	}
	d, err := NewGit(dir).DiffFull(context.Background(), DiffOptions{})
	if err != nil || d.IsRepo || !strings.Contains(d.Reason, "not a git repository") || d.Files == nil {
		t.Fatalf("diff: %v %+v", err, d)
	}
}

func TestDiffTrackedUntrackedAndBinary(t *testing.T) {
	root := gitRepo(t)
	ctx := context.Background()
	write(t, root, "a.txt", "content\nmore\n")
	write(t, root, "new.txt", "one\ntwo\n")
	write(t, root, "noeol.txt", "x")
	write(t, root, "empty.txt", "")
	write(t, root, "blob.bin", "PNG\x00\x01\x02binary")
	write(t, root, ".gitignore", "*.log\n")
	write(t, root, "noise.log", "ignored")
	if err := os.Chmod(filepath.Join(root, "new.txt"), 0o755); err != nil {
		t.Fatal(err)
	}

	d, err := NewGit(root).DiffFull(ctx, DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !d.IsRepo || d.Base != "HEAD" || d.Truncated {
		t.Fatalf("result: %+v", d)
	}
	m := fileMap(d.Files)
	if f := m["a.txt"]; f.Untracked || f.Added != 2 || f.Removed != 1 {
		t.Errorf("a.txt: %+v", f)
	}
	if f := m["new.txt"]; !f.Untracked || f.Added != 2 || f.Removed != 0 || f.Binary {
		t.Errorf("new.txt: %+v", f)
	}
	if f := m["blob.bin"]; !f.Untracked || !f.Binary || f.Added != 0 {
		t.Errorf("blob.bin: %+v", f)
	}
	if f, ok := m["empty.txt"]; !ok || !f.Untracked || f.Added != 0 {
		t.Errorf("empty.txt: %+v", f)
	}
	if _, ok := m["noise.log"]; ok {
		t.Error("ignored file in diff")
	}
	for _, want := range []string{
		"diff --git a/a.txt b/a.txt", "-content", "+more",
		"diff --git a/new.txt b/new.txt\nnew file mode 100755\n--- /dev/null\n+++ b/new.txt\n@@ -0,0 +1,2 @@\n+one\n+two\n",
		"+++ b/noeol.txt\n@@ -0,0 +1 @@\n+x\n\\ No newline at end of file\n",
		"Binary files /dev/null and b/blob.bin differ",
		"diff --git a/empty.txt b/empty.txt\nnew file mode 100644\n",
	} {
		if !strings.Contains(d.Diff, want) {
			t.Errorf("diff lacks %q:\n%s", want, d.Diff)
		}
	}
	if strings.Contains(d.Diff, "\x00") {
		t.Error("binary content leaked into the diff")
	}

	// stat_only: counts without the patch text.
	s, err := NewGit(root).DiffFull(ctx, DiffOptions{StatOnly: true})
	if err != nil || s.Diff != "" || len(s.Files) != len(d.Files) {
		t.Fatalf("stat only: %v %+v", err, s)
	}

	// path filter covers tracked and untracked files.
	p, err := NewGit(root).DiffFull(ctx, DiffOptions{Path: "new.txt"})
	if err != nil || len(p.Files) != 1 || p.Files[0].Path != "new.txt" || strings.Contains(p.Diff, "a.txt") {
		t.Fatalf("path filter: %v %+v", err, p)
	}
	p, err = NewGit(root).DiffFull(ctx, DiffOptions{Path: filepath.Join(root, "a.txt")})
	if err != nil || len(p.Files) != 1 || p.Files[0].Path != "a.txt" {
		t.Fatalf("absolute path filter: %v %+v", err, p)
	}
	if _, err := NewGit(root).DiffFull(ctx, DiffOptions{Path: "../outside"}); err == nil {
		t.Fatal("path escape accepted")
	}

	// staged: only the index, never untracked files.
	gitIn(t, root, "add", "new.txt")
	st, err := NewGit(root).DiffFull(ctx, DiffOptions{Staged: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Files) != 1 || st.Files[0].Path != "new.txt" || st.Files[0].Untracked {
		t.Fatalf("staged files: %+v", st.Files)
	}
	if strings.Contains(st.Diff, "blob.bin") || strings.Contains(st.Diff, "a.txt") {
		t.Fatalf("staged diff shows unstaged changes:\n%s", st.Diff)
	}

	// A tracked binary change is marked binary by git itself.
	gitIn(t, root, "add", "blob.bin")
	gitIn(t, root, "commit", "-q", "-m", "bin")
	write(t, root, "blob.bin", "PNG\x00\x09changed")
	b, err := NewGit(root).DiffFull(ctx, DiffOptions{Path: "blob.bin"})
	if err != nil || len(b.Files) != 1 || !b.Files[0].Binary || b.Files[0].Untracked {
		t.Fatalf("tracked binary: %v %+v", err, b.Files)
	}
	if !strings.Contains(b.Diff, "Binary files") {
		t.Fatalf("tracked binary patch: %q", b.Diff)
	}
}

func TestDiffTruncation(t *testing.T) {
	root := gitRepo(t)
	ctx := context.Background()
	write(t, root, "a.txt", strings.Repeat("changed line\n", 400))
	write(t, root, "big-untracked.txt", strings.Repeat("u\n", 500))
	d, err := NewGit(root).DiffFull(ctx, DiffOptions{MaxBytes: 600})
	if err != nil {
		t.Fatal(err)
	}
	if !d.Truncated || len(d.Diff) > 600 || !strings.HasSuffix(d.Diff, "\n") {
		t.Fatalf("truncated=%v len=%d", d.Truncated, len(d.Diff))
	}
	if len(d.Files) != 2 {
		t.Fatalf("file statistics must stay complete: %+v", d.Files)
	}
	// The cut can also fall inside an untracked file.
	d, err = NewGit(root).DiffFull(ctx, DiffOptions{MaxBytes: 6000})
	if err != nil {
		t.Fatal(err)
	}
	if !d.Truncated || !strings.Contains(d.Diff, "big-untracked.txt") || !strings.HasSuffix(d.Diff, "\n") {
		t.Fatalf("truncated=%v len=%d", d.Truncated, len(d.Diff))
	}

	// One huge untracked file is cut at the per-file cap and marked.
	write(t, root, "huge.txt", strings.Repeat("0123456789abcdef\n", 20000))
	h, err := NewGit(root).DiffFull(ctx, DiffOptions{Path: "huge.txt", MaxBytes: MaxDiffBytes})
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Files) != 1 || !h.Files[0].Truncated || h.Files[0].Added == 0 || h.Files[0].Added >= 20000 {
		t.Fatalf("huge untracked file: %+v", h.Files)
	}
}

func TestDiffBeforeFirstCommitAndInSubdirectory(t *testing.T) {
	root := t.TempDir()
	gitIn(t, root, "init", "-q", "-b", "main")
	write(t, root, "first.txt", "hello\n")
	write(t, root, "staged.txt", "s\n")
	gitIn(t, root, "add", "staged.txt")
	ctx := context.Background()
	d, err := NewGit(root).DiffFull(ctx, DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	m := fileMap(d.Files)
	if d.Base != "empty tree" || !m["first.txt"].Untracked || m["staged.txt"].Added != 1 || m["staged.txt"].Untracked {
		t.Fatalf("unborn branch: %+v", d)
	}
	st, err := NewGit(root).StatusEntries(ctx)
	if err != nil || st.Head != "" || st.Branch != "main" {
		t.Fatalf("unborn status: %v %+v", err, st)
	}

	// A workspace that is a subdirectory of the repository sees only its
	// own changes, with workspace-relative paths.
	repo := gitRepo(t)
	write(t, repo, "sub/inner.txt", "v1\n")
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-q", "-m", "sub")
	write(t, repo, "sub/inner.txt", "v2\n")
	write(t, repo, "sub/fresh.txt", "f\n")
	write(t, repo, "a.txt", "outside the workspace")
	sub := filepath.Join(repo, "sub")
	sd, err := NewGit(sub).DiffFull(ctx, DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	sm := fileMap(sd.Files)
	if len(sd.Files) != 2 || sm["inner.txt"].Added != 1 || !sm["fresh.txt"].Untracked {
		t.Fatalf("subdirectory diff: %+v", sd.Files)
	}
	ss, err := NewGit(sub).StatusEntries(ctx)
	if err != nil {
		t.Fatal(err)
	}
	se := entryMap(ss.Entries)
	if len(ss.Entries) != 2 || se["inner.txt"].Worktree != "M" || !se["fresh.txt"].Untracked {
		t.Fatalf("subdirectory status: %+v", ss.Entries)
	}
}

func TestCreateSessionWorktree(t *testing.T) {
	repo := gitRepo(t)
	base := t.TempDir()
	ctx := context.Background()

	res, err := CreateSessionWorktree(ctx, WorktreeSpec{Repo: repo, Name: "feature-x", BaseDir: base})
	if err != nil {
		t.Fatal(err)
	}
	realBase, _ := filepath.EvalSymlinks(base)
	if res.Branch != "sxh/feature-x" || !res.Created || !strings.HasPrefix(res.Path, realBase) || filepath.Base(res.Path) != "feature-x" {
		t.Fatalf("result: %+v", res)
	}
	if data, err := os.ReadFile(filepath.Join(res.Path, "a.txt")); err != nil || string(data) != "content" {
		t.Fatalf("worktree content: %v %q", err, data)
	}
	if b, _ := NewGit(res.Path).CurrentBranch(ctx); b != "sxh/feature-x" {
		t.Fatalf("branch in worktree: %q", b)
	}
	// The worktree and its source share one repository key.
	if a, b := RepoKey(ctx, repo), RepoKey(ctx, res.Path); a != b {
		t.Fatalf("repo keys differ: %q vs %q", a, b)
	}
	plain := t.TempDir()
	realPlain, _ := filepath.EvalSymlinks(plain)
	if RepoKey(ctx, plain) != realPlain {
		t.Fatalf("repo key outside a repository: %q", RepoKey(ctx, plain))
	}

	// Same name again: the branch is checked out there already.
	if _, err := CreateSessionWorktree(ctx, WorktreeSpec{Repo: repo, Name: "feature-x", BaseDir: base}); err == nil {
		t.Fatal("duplicate worktree accepted")
	}
	// An existing branch is reused; an explicit path is honoured.
	gitIn(t, repo, "branch", "existing")
	explicit := filepath.Join(t.TempDir(), "wt")
	res, err = CreateSessionWorktree(ctx, WorktreeSpec{Repo: repo, Branch: "existing", Path: explicit})
	if err != nil {
		t.Fatal(err)
	}
	if res.Created || res.Branch != "existing" || !strings.HasPrefix(res.Name, "wt-") {
		t.Fatalf("existing branch: %+v", res)
	}
	// Generated names are unique.
	r1, err1 := CreateSessionWorktree(ctx, WorktreeSpec{Repo: repo, BaseDir: base})
	r2, err2 := CreateSessionWorktree(ctx, WorktreeSpec{Repo: repo, BaseDir: base})
	if err1 != nil || err2 != nil || r1.Path == r2.Path || r1.Branch == r2.Branch {
		t.Fatalf("generated: %v %v %+v %+v", err1, err2, r1, r2)
	}

	for name, spec := range map[string]WorktreeSpec{
		"not a repo":     {Repo: t.TempDir(), BaseDir: base},
		"bad name":       {Repo: repo, Name: "../evil", BaseDir: base},
		"option branch":  {Repo: repo, Name: "ok1", Branch: "--force", BaseDir: base},
		"bad branch":     {Repo: repo, Name: "ok2", Branch: "a..b", BaseDir: base},
		"relative path":  {Repo: repo, Name: "ok3", Path: "relative/wt"},
		"non-empty path": {Repo: repo, Name: "ok4", Path: repo},
		"no base dir":    {Repo: repo, Name: "ok5"},
	} {
		if _, err := CreateSessionWorktree(ctx, spec); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestParseStatusV2Unmerged(t *testing.T) {
	raw := "# branch.oid abc\x00# branch.head main\x00# branch.upstream origin/main\x00# branch.ab +2 -3\x00" +
		"u UU N... 100644 100644 100644 100644 h1 h2 h3 conflict file.txt\x00" +
		"2 R. N... 100644 100644 100644 h1 h2 R100 to.txt\x00from.txt\x00" +
		"! ignored.txt\x00"
	res := parseStatusV2([]byte(raw))
	if res.Head != "abc" || res.Upstream != "origin/main" || res.Ahead != 2 || res.Behind != 3 || !res.HasUpstream {
		t.Fatalf("header: %+v", res)
	}
	if len(res.Entries) != 2 {
		t.Fatalf("entries: %+v", res.Entries)
	}
	if e := res.Entries[0]; !e.Unmerged || e.Path != "conflict file.txt" || e.Index != "U" || e.Worktree != "U" {
		t.Fatalf("unmerged: %+v", e)
	}
	if e := res.Entries[1]; e.Path != "to.txt" || e.OrigPath != "from.txt" || e.Index != "R" {
		t.Fatalf("rename: %+v", e)
	}
}
