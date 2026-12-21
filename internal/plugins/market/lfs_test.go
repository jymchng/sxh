package market

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Claude Code 2.1.353 (D353-47; captures/cc-2.1.353/plugin-lfs): plugin
// and marketplace git commands switch the Git LFS filters off, so a
// repository that uses LFS installs on a machine whose git config names
// a git-lfs that is missing, and the install line says that files came
// as pointers.
func TestInstallFromRepositoryWithGitLFS(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	m, mkt, _ := fixture(t)
	root := t.TempDir()
	// The user's git config requires an LFS filter that cannot run.
	global := filepath.Join(root, "gitconfig")
	write(t, global, "[filter \"lfs\"]\n\tsmudge = git-lfs-missing smudge -- %f\n\tprocess = git-lfs-missing filter-process\n\tclean = git-lfs-missing clean -- %f\n\trequired = true\n")
	repo := func(name string, files map[string]string) string {
		dir := filepath.Join(root, name)
		write(t, filepath.Join(dir, ".claude-plugin", "plugin.json"), `{"name":"`+name+`","version":"1.0.0"}`)
		for f, body := range files {
			write(t, filepath.Join(dir, f), body)
		}
		for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"commit", "-q", "-m", "init"}} {
			cmd := exec.Command("git", append([]string{"-c", "filter.lfs.clean=", "-c", "filter.lfs.smudge=", "-c", "filter.lfs.process=", "-c", "filter.lfs.required=false"}, args...)...)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v %s", args, err, out)
			}
		}
		return dir
	}
	pointer := "version https://git-lfs.github.com/spec/v1\noid sha256:4d7a214614ab2935c943f9e0ff69d22eadbb8f32b1258daaa5e2ca24d17e2393\nsize 12345\n"
	withLFS := repo("lp", map[string]string{".gitattributes": "*.bin filter=lfs diff=lfs merge=lfs -text\n", "assets/big.bin": pointer})
	plain := repo("lr", map[string]string{".gitattributes": "*.bin filter=lfs diff=lfs merge=lfs -text\n", "notes.txt": "about version https://git-lfs.github.com/spec/v1\n"})
	write(t, filepath.Join(mkt, ".claude-plugin", "marketplace.json"), `{"name":"local-mkt","owner":{"name":"me"},"plugins":[
	 {"name":"lp","source":{"source":"url","url":"file://`+withLFS+`"}},
	 {"name":"lr","source":{"source":"url","url":"file://`+plain+`"}}]}`)
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	ctx := context.Background()
	src, err := ParseSource(mkt, "/")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddMarketplace(ctx, src, ScopeUser); err != nil {
		t.Fatal(err)
	}
	res, err := m.Install(ctx, "lp@local-mkt", "")
	if err != nil {
		t.Fatalf("install of a repository that uses Git LFS: %v", err)
	}
	want := `Successfully installed plugin: lp@local-mkt (scope: user). Note: "lp" came with Git LFS pointers in place of some files. If it doesn't work, ask its author to move them out of Git LFS`
	if got := res.Message(); got != want {
		t.Fatalf("message:\n%s\nwant\n%s", got, want)
	}
	if b := readFile(t, filepath.Join(res.ReadFrom, "assets", "big.bin")); b != pointer {
		t.Fatalf("the pointer file was changed: %q", b)
	}
	res, err = m.Install(ctx, "lr@local-mkt", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Message(); strings.Contains(got, "LFS") || got != "Successfully installed plugin: lr@local-mkt (scope: user)" {
		t.Fatalf("message without pointers: %s", got)
	}

	// An update whose new version holds a pointer says so too, after the
	// update line (a space, and a closing period).
	write(t, filepath.Join(plain, "assets", "late.bin"), pointer)
	write(t, filepath.Join(plain, ".claude-plugin", "plugin.json"), `{"name":"lr","version":"1.1.0"}`)
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "-m", "two"}} {
		cmd := exec.Command("git", append([]string{"-c", "filter.lfs.clean=", "-c", "filter.lfs.smudge=", "-c", "filter.lfs.process=", "-c", "filter.lfs.required=false"}, args...)...)
		cmd.Dir = plain
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	up, err := m.Update(ctx, "lr@local-mkt", "")
	if err != nil {
		t.Fatal(err)
	}
	if want := `Plugin "lr" updated from 1.0.0 to 1.1.0 for scope user. Restart to apply changes. Note: "lr" came with Git LFS pointers in place of some files. If it doesn't work, ask its author to move them out of Git LFS.`; up.Message() != want {
		t.Fatalf("update message:\n%s\nwant\n%s", up.Message(), want)
	}
}
