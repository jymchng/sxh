package shellenv

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// D353-15 (Claude Code 2.1.353): the snapshot's find refuses -prune
// with -delete and deletes nothing; other finds run as written.
func TestFindShadowRefusesPruneWithDelete(t *testing.T) {
	const want = "find: -prune does nothing with -delete, because -delete visits each folder's contents first. Nothing was deleted. Use -exec rm {} + in place of -delete.\n"
	for _, sh := range []string{"bash", "zsh"} {
		bin, err := exec.LookPath(sh)
		if err != nil {
			continue
		}
		dir := t.TempDir()
		file := filepath.Join(dir, "shadow.sh")
		if err := os.WriteFile(file, []byte(findShadow), 0o600); err != nil {
			t.Fatal(err)
		}
		tree := filepath.Join(dir, "tree")
		for _, f := range []string{"keep/a.txt", "other/b.txt", "my file.txt"} {
			p := filepath.Join(tree, f)
			_ = os.MkdirAll(filepath.Dir(p), 0o755)
			if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		run := func(script string) (string, int) {
			cmd := exec.Command(bin, "-c", ". "+Quote(file)+"; cd "+Quote(tree)+"; "+script)
			out, err := cmd.CombinedOutput()
			code := 0
			if ee, ok := err.(*exec.ExitError); ok {
				code = ee.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			return string(out), code
		}
		out, code := run("find . -name keep -prune -o -type f -delete")
		if out != want || code != 2 {
			t.Errorf("%s: %q, status %d", sh, out, code)
		}
		for _, f := range []string{"keep/a.txt", "other/b.txt"} {
			if _, err := os.Stat(filepath.Join(tree, f)); err != nil {
				t.Errorf("%s: %s was deleted", sh, f)
			}
		}
		// Arguments reach find as written.
		if out, code := run("find . -name 'my file.txt' -print; find . -name keep -prune -o -name b.txt -print"); out != "./my file.txt\n./other/b.txt\n" || code != 0 {
			t.Errorf("%s: plain find: %q, status %d", sh, out, code)
		}
		if out, code := run("find . -name b.txt -delete; ls other | wc -l"); strings.TrimSpace(out) != "0" || code != 0 {
			t.Errorf("%s: -delete alone: %q, status %d", sh, out, code)
		}
		if out, code := run("find"); !strings.Contains(out, "./keep/a.txt") || code != 0 {
			t.Errorf("%s: bare find: %q, status %d", sh, out, code)
		}
	}
}

// D353-55 (Claude Code 2.1.353): a login file that replaces the shell
// with exec leaves no capture in a login shell; the snapshot is then
// taken from a shell that reads the rc files only, so their functions
// (module, spack) are there for a command.
func TestSnapshotLoginFileThatExecsAShell(t *testing.T) {
	home := t.TempDir()
	_ = os.WriteFile(filepath.Join(home, ".bash_profile"), []byte("exec bash\n"), 0o644)
	_ = os.WriteFile(filepath.Join(home, ".bashrc"), []byte("module() { echo \"module-$1\"; }\nexport FROM_RC=1\n"), 0o644)
	s := newSnap(t, home, 30*time.Second)
	st := s.Refresh(context.Background())
	if st.State != StateReady || st.Mode != ModeRc {
		t.Fatalf("status: %+v", st)
	}
	out, _ := run(t, s.opts.Shell.Argv(WrapOptions{Command: `module load; echo "rc=$FROM_RC"`, Snapshot: st.Path}), home, testEnv(home))
	if out != "module-load\nrc=1\n" {
		t.Fatalf("out=%q", out)
	}
}
