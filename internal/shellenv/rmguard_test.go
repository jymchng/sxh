package shellenv

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// D347-04 (Claude Code 2.1.347): the rm guard first on PATH refuses to
// remove the home folder, a folder that holds it, the disk or a
// top-level folder, also from a script; anything else reaches the real
// rm. The "real" rm here is a stand-in that only prints its arguments.
func TestRmGuard(t *testing.T) {
	base := t.TempDir()
	guard := filepath.Join(base, "rm-guard")
	fake := filepath.Join(base, "bin")
	home := filepath.Join(base, "home", "u")
	work := filepath.Join(home, "proj")
	for _, d := range []string{guard, fake, work} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(guard, "rm"), []byte(RmGuardScript(guard)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fake, "rm"), []byte("#!/bin/sh\necho REAL \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(home, filepath.Join(work, "homelink")); err != nil {
		t.Fatal(err)
	}
	sh := Shell{Path: "/bin/sh", Kind: Posix}
	if _, err := os.Stat("/bin/bash"); err == nil {
		sh = Shell{Path: "/bin/bash", Kind: Bash}
	}
	run := func(cmd string) (string, bool) {
		argv := sh.Argv(WrapOptions{Command: cmd, PathFirst: guard})
		c := exec.Command(argv[0], argv[1:]...)
		c.Dir = work
		c.Env = []string{"HOME=" + home, "PATH=" + fake + ":/usr/bin:/bin"}
		out, err := c.CombinedOutput()
		return string(out), err == nil
	}
	for _, cmd := range []string{
		"rm -rf ~", "rm -rf \"$HOME\"", "rm -rf " + filepath.Dir(home), "rm -rf /", "rm -rf /usr",
		"rm -r -- /etc", "rm -rf homelink/", "sh -c 'rm -rf \"$HOME\"'",
		"printf 'rm -rf /usr\\n' > s.sh; sh s.sh",
	} {
		out, ok := run(cmd)
		if ok || !strings.Contains(out, RmGuardRefusal) || strings.Contains(out, "REAL") {
			t.Errorf("%q: ok=%v out=%q", cmd, ok, out)
		}
	}
	for cmd, want := range map[string]string{
		"rm -rf build":         "REAL -rf build",
		"rm homelink":          "REAL homelink",
		"rm -f " + work + "/x": "REAL -f " + work + "/x",
		"rm -- -rf":            "REAL -- -rf",
	} {
		out, ok := run(cmd)
		if !ok || strings.TrimSpace(out) != want {
			t.Errorf("%q: ok=%v out=%q", cmd, ok, out)
		}
	}
	// The real rm runs without the guard on its PATH.
	if out, _ := run("rm x; echo \"$PATH\""); !strings.HasPrefix(out, "REAL x\n"+guard+":") {
		t.Errorf("PATH: %q", out)
	}
}

// The guard is not installed with a data directory in the temporary
// directory (Claude Code: not with a temporary config folder).
func TestInstallRmGuardSkipsTemp(t *testing.T) {
	// A folder under os.TempDir() itself: t.TempDir() may be elsewhere
	// (go test puts it under GOTMPDIR when that is set).
	base, err := os.MkdirTemp(os.TempDir(), "rmguard-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	if dir, err := InstallRmGuard(filepath.Join(base, RmGuardDir)); err != nil || dir != "" {
		t.Fatalf("installed in the temporary directory: %q %v", dir, err)
	}
	if dir, err := InstallRmGuard(filepath.Join("/tmp", "sxh-rmguard-test", RmGuardDir)); err != nil || dir != "" {
		t.Fatalf("installed under /tmp: %q %v", dir, err)
	}
}
