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
