package shellenv

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func shadowShell(t *testing.T, self []string) (bash, file string) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("Linux only")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	out, _ := exec.Command("pgrep", "--help").CombinedOutput()
	if !strings.Contains(string(out), "--ignore-ancestors") {
		t.Skip("pgrep has no --ignore-ancestors")
	}
	file = filepath.Join(t.TempDir(), "shadows.sh")
	if err := os.WriteFile(file, []byte(procShadows(self)), 0o600); err != nil {
		t.Fatal(err)
	}
	return bash, file
}

// D348-53, D349-39: under the snapshot's shadows `pkill -f` does not end
// the command that ran it and `pgrep -f` does not list its shell.
func TestProcShadowsLeaveTheCommandsShell(t *testing.T) {
	bash, file := shadowShell(t, nil)
	marker := "sxhshadow" + filepath.Base(t.TempDir())
	script := ". " + file + "; " +
		"exec -a " + marker + "-sleeper sleep 300 & sp=$!; sleep 0.2; " +
		"n=$(pgrep -f " + marker + " | wc -l); echo found=$n; " +
		"[ \"$(pgrep -f " + marker + ")\" = \"$sp\" ] && echo only-the-sleeper; " +
		"pkill -f " + marker + "; echo pkill=$?; sleep 0.2; " +
		"kill -0 $sp 2>/dev/null && echo sleeper-alive || echo sleeper-gone; echo survived"
	out, err := exec.Command(bash, "-c", script).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, want := range []string{"found=1", "only-the-sleeper", "pkill=0", "sleeper-gone", "survived"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// pkill skips sxh's own processes and says so; pgrep leaves them out.
func TestProcShadowsSkipSxh(t *testing.T) {
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("no sleep")
	}
	if r, err := filepath.EvalSymlinks(sleep); err == nil {
		sleep = r
	}
	// "sleep" stands for sxh's program here.
	bash, file := shadowShell(t, []string{sleep})
	marker := "sxhself" + filepath.Base(t.TempDir())
	script := ". " + file + "; " +
		"exec -a " + marker + " sleep 300 & sp=$!; sleep 0.2; " +
		"pgrep -f " + marker + "; echo pgrep=$?; " +
		"pkill -f " + marker + "; echo pkill=$?; sleep 0.2; " +
		"kill -0 $sp 2>/dev/null && echo kept; kill $sp"
	out, _ := exec.Command(bash, "-c", script).CombinedOutput()
	for _, want := range []string{"pgrep=1", "pkill: skipped PID ", " to keep sxh running.", "pkill=1", "kept"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}
