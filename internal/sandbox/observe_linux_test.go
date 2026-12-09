//go:build linux

package sandbox

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The observer reports the file writes the sandbox's mounts refuse, and
// only those (Claude Code 2.1.337's Linux violation monitor): a write
// below a write directory and a read are not reported, and the command
// ends as it would without the observer.
func TestObserveReportsRefusedWrites(t *testing.T) {
	b := backendOrSkip(t)
	if !ObserveSupported() {
		t.Skip("seccomp user notifications that continue are not available here")
	}
	base := t.TempDir()
	root, outside := filepath.Join(base, "root"), filepath.Join(base, "outside")
	for _, d := range []string{root, outside} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"readme", "existing"} {
		if err := os.WriteFile(filepath.Join(outside, f), []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sock := filepath.Join(base, "observe.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	type line struct {
		Tag     string `json:"tag"`
		Syscall string `json:"syscall"`
		Path    string `json:"path"`
		Error   string `json:"observe_init_error"`
	}
	lines := make(chan []line, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			lines <- nil
			return
		}
		defer c.Close()
		var got []line
		sc := bufio.NewScanner(c)
		for sc.Scan() {
			var l line
			if json.Unmarshal(sc.Bytes(), &l) == nil {
				got = append(got, l)
			}
		}
		lines <- got
	}()
	script := strings.Join([]string{
		"echo ok > " + root + "/written",
		"echo x > " + outside + "/f 2>/dev/null || echo write-refused",
		"mkdir " + outside + "/d 2>/dev/null || echo mkdir-refused",
		"rm " + outside + "/existing 2>/dev/null || echo rm-refused",
		"cd " + outside + " && { echo x > relative 2>/dev/null || echo relative-refused; }",
		"cat " + outside + "/readme",
		"exit 7",
	}, "; ")
	w, err := b.Wrap(Spec{
		Argv: []string{"/bin/sh", "-c", script}, WriteDirs: []string{root},
		ObserveSocket: sock, ObserveTag: "run-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(w.Argv, " "), observeArg+" "+sock+" run-1 --") {
		t.Fatalf("the command is not observed: %v", w.Argv)
	}
	out, err := run(t, w)
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 7 {
		t.Fatalf("exit = %v, want the command's 7: %s", err, out)
	}
	for _, want := range []string{"write-refused", "mkdir-refused", "rm-refused", "relative-refused", "x"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "written")); err != nil {
		t.Errorf("the allowed write did not land: %v", err)
	}
	var got []line
	select {
	case got = <-lines:
	case <-time.After(20 * time.Second):
		t.Fatal("the observer's connection did not close")
	}
	if len(got) == 0 || got[0].Tag != "run-1" {
		t.Fatalf("first line = %+v", got)
	}
	seen := map[string]string{}
	for _, l := range got[1:] {
		if l.Error != "" {
			t.Skipf("the filter could not be installed here: %s", l.Error)
		}
		seen[l.Path] = l.Syscall
	}
	for path, calls := range map[string]string{
		filepath.Join(outside, "f"):        "open openat",
		filepath.Join(outside, "d"):        "mkdir mkdirat",
		filepath.Join(outside, "existing"): "unlink unlinkat",
		filepath.Join(outside, "relative"): "open openat",
	} {
		if call := seen[path]; call == "" || !strings.Contains(" "+calls+" ", " "+call+" ") {
			t.Errorf("refused write of %s: reported as %q, want one of %q (all: %v)", path, call, calls, seen)
		}
	}
	for path := range seen {
		if strings.HasPrefix(path, root) || strings.HasSuffix(path, "/readme") {
			t.Errorf("%s was reported: it was not refused", path)
		}
	}
}

// The filter hands over the calls that write, and opens only with flags
// that ask for writing.
func TestObserveProgramShape(t *testing.T) {
	a, ok := archFilter()
	if !ok || len(observedCalls) == 0 {
		t.Skip("no filter for this architecture")
	}
	p := observeProgram(a)
	if len(p) > 255 {
		t.Fatalf("the program has %d instructions: its jumps would overflow", len(p))
	}
	last := p[len(p)-1]
	if last.K != 0x7fc00000 { // SECCOMP_RET_USER_NOTIF
		t.Fatalf("last instruction = %+v", last)
	}
}
