package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/pkg/client"
)

// D348-45, D347-37: purge purges the project's subfolders and inner
// worktrees, names the worktrees outside the project folder whose
// transcripts stay, and says where memory it keeps lives (Claude Code
// 2.1.351, docs/cc-parity/captures/cc-2.1.351/purge/).
func TestPurgeWorktreeAndMemoryNotes(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	home := t.TempDir()
	t.Setenv(sxhhome.EnvDir, home)
	purgeDial = func(context.Context) (*client.Client, error) { return nil, errors.New("no daemon") }
	t.Cleanup(func() { purgeDial = func(ctx context.Context) (*client.Client, error) { return connect(ctx) } })
	l := sxhhome.Default()
	base := realOrSelf(t.TempDir())
	proj, wt, inner, gone, plain := filepath.Join(base, "proj"), filepath.Join(base, "wt"), filepath.Join(base, "proj", "inner"), filepath.Join(base, "gone", "wt2"), filepath.Join(base, "plain")
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=a@b", "-c", "user.name=a"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	for _, d := range []string{proj, plain, filepath.Join(base, "gone")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	git(proj, "init", "-q")
	git(proj, "commit", "-q", "--allow-empty", "-m", "init")
	git(proj, "worktree", "add", "-q", wt)
	git(proj, "worktree", "add", "-q", inner)
	git(proj, "worktree", "add", "-q", gone)
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(proj, "sub2")
	_ = os.MkdirAll(sub, 0o755)
	mk := func(dir string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(l.Project(dir), "memory"), 0o700); err != nil {
			t.Fatal(err)
		}
		rec := fmt.Sprintf(`{"type":"user","cwd":%q,"sessionId":"x"}`+"\n", dir)
		if err := os.WriteFile(filepath.Join(l.Project(dir), "a.jsonl"), []byte(rec), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{proj, wt, inner, gone, sub, plain} {
		mk(d)
	}
	// A folder whose name extends the project's but is another project.
	other := proj + "-x"
	mk(other)

	dry := func(path string) string {
		t.Helper()
		var out bytes.Buffer
		p, _ := run(t, purgeCommand(), path, "--dry-run")
		if err := purge(context.Background(), p, strings.NewReader(""), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}

	got := dry(proj)
	for _, want := range []string{
		"  dir:    " + l.Project(proj) + "\n           project transcripts (.jsonl) and memory/\n",
		"  dir:    " + l.Project(inner) + "\n",
		"  dir:    " + l.Project(sub) + "\n",
		"Purging deletes data only on this computer.\nTranscripts stay for sessions in " + gone + "\nTranscripts stay for sessions in " + wt +
			"\nGit's worktree list can be wrong or miss some worktrees, such as removed ones.\nCheck that each path belongs to this project, then run `sxh purge <path>`.\nDry run: 3 item(s) would be deleted.\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("main checkout plan lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, l.Project(other)) {
		t.Errorf("another project was planned:\n%s", got)
	}

	// A linked worktree: its memory is the main checkout's.
	got = dry(wt)
	for _, want := range []string{
		"           project transcripts (.jsonl) and memory/; any memory kept elsewhere stays\n",
		"Memory stays in " + filepath.Join(l.Project(proj), "memory") + "\n  It belongs to " + proj + ", whose subfolders and worktrees share it.\n",
		"Purging deletes data only on this computer.\n" + worktreesMayStay + "\nDry run: 1 item(s) would be deleted.\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("worktree plan lacks %q:\n%s", want, got)
		}
	}

	// Not a repository, with an autoMemoryDirectory in its settings.
	if err := os.MkdirAll(filepath.Join(plain, ".sxh"), 0o755); err != nil {
		t.Fatal(err)
	}
	set := filepath.Join(plain, ".sxh", "settings.json")
	if err := os.WriteFile(set, []byte(`{"autoMemoryDirectory":"/elsewhere"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got = dry(plain)
	for _, want := range []string{
		"; any memory kept elsewhere stays\n",
		"Memory may stay in the autoMemoryDirectory set in " + set + "\n  A project can name any folder there. Check what's there before you delete it.\n",
		worktreesMayStay + "\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("plain plan lacks %q:\n%s", want, got)
		}
	}
}

// D352-18, D353-19: a project folder shared with a similarly named
// project (my-app, my_app) loses only the purged project's sessions;
// the other's sessions, the memory and other files stay and are named
// (Claude Code 2.1.353, docs/cc-parity/captures/cc-2.1.353/purge-shared/).
func TestPurgeSharedFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv(sxhhome.EnvDir, home)
	purgeDial = func(context.Context) (*client.Client, error) { return nil, errors.New("no daemon") }
	t.Cleanup(func() { purgeDial = func(ctx context.Context) (*client.Client, error) { return connect(ctx) } })
	l := sxhhome.Default()
	base := realOrSelf(t.TempDir())
	mine, other := filepath.Join(base, "my-app"), filepath.Join(base, "my_app")
	dir := l.Project(mine)
	if dir != l.Project(other) {
		t.Fatalf("the two projects do not share a folder: %s, %s", dir, l.Project(other))
	}
	write := func(rel, text string) {
		t.Helper()
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("1111.jsonl", fmt.Sprintf(`{"type":"user","cwd":%q}`+"\n", mine))
	write("1111/subagents/a.jsonl", "{}\n")
	write("2222.jsonl", fmt.Sprintf(`{"type":"user","cwd":%q}`+"\n", other))
	write("2222/tool-results/a.txt", "x")
	write("memory/MEMORY.md", "notes")
	// The other project's task list is not this project's to delete.
	for _, id := range []string{"1111", "2222"} {
		if err := os.MkdirAll(l.Tasks(id), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	var out bytes.Buffer
	p, _ := run(t, purgeCommand(), mine, "--yes")
	if err := purge(context.Background(), p, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{
		"  dir:    " + dir + "\n           project transcripts (.jsonl)\n",
		worktreesMayStay + "\nSessions stay for a folder with a similar name: " + other +
			"\n  If that's this project's old path, run `sxh purge <path>` for it too.\n" +
			"These stay, because they may belong to " + other + ":\n  " + filepath.Join(dir, "memory") +
			"\n  If no other project needs them, delete them by hand.\nDeleted:\n",
		"  project transcripts (.jsonl)\nPurged 2 items for " + mine + ".\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "and memory/") {
		t.Errorf("the plan names memory/:\n%s", got)
	}
	for _, gone := range []string{filepath.Join(dir, "1111.jsonl"), filepath.Join(dir, "1111"), l.Tasks("1111")} {
		if exists(gone) {
			t.Errorf("%s was left", gone)
		}
	}
	for _, kept := range []string{filepath.Join(dir, "2222.jsonl"), filepath.Join(dir, "2222", "tool-results", "a.txt"), filepath.Join(dir, "memory", "MEMORY.md"), l.Tasks("2222")} {
		if !exists(kept) {
			t.Errorf("%s was deleted", kept)
		}
	}
}

// D353-19: a subfolder's sessions are purged with the project even when
// the first transcript of its folder is another folder's.
func TestPurgeSubfolderBehindSimilarName(t *testing.T) {
	home := t.TempDir()
	t.Setenv(sxhhome.EnvDir, home)
	purgeDial = func(context.Context) (*client.Client, error) { return nil, errors.New("no daemon") }
	t.Cleanup(func() { purgeDial = func(ctx context.Context) (*client.Client, error) { return connect(ctx) } })
	l := sxhhome.Default()
	base := realOrSelf(t.TempDir())
	proj := filepath.Join(base, "proj")
	sub, alike := filepath.Join(proj, "sub"), filepath.Join(base, "proj-sub")
	dir := l.Project(sub)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, cwd := range map[string]string{"aaaa": alike, "bbbb": sub} {
		rec := fmt.Sprintf(`{"type":"user","cwd":%q}`+"\n", cwd)
		if err := os.WriteFile(filepath.Join(dir, name+".jsonl"), []byte(rec), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	p, _ := run(t, purgeCommand(), proj, "--yes")
	if err := purge(context.Background(), p, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(dir, "bbbb.jsonl")) || !exists(filepath.Join(dir, "aaaa.jsonl")) {
		t.Errorf("want bbbb gone and aaaa kept:\n%s", out.String())
	}
	if want := "Sessions stay for a folder with a similar name: " + alike + "\n"; !strings.Contains(out.String(), want) {
		t.Errorf("output lacks %q:\n%s", want, out.String())
	}
}
