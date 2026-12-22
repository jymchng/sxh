package sandbox

import (
	"bytes"
	"errors"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The wrapper of the macOS sandbox (it runs on Linux too): a command ends
// with the process it belongs to, and otherwise runs as it would alone.
func TestEndWith(t *testing.T) {
	daemon := exec.Command("sleep", "600")
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = daemon.Process.Kill() }()
	start := func(in string, argv ...string) (*exec.Cmd, *bytes.Buffer) {
		argv = endWith(daemon.Process.Pid, argv)
		c, out := exec.Command(argv[0], argv[1:]...), &bytes.Buffer{}
		c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		c.Stdin, c.Stdout = strings.NewReader(in), out
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		return c, out
	}
	gone := func(pgid int) {
		t.Helper()
		for end := time.Now().Add(30 * time.Second); !errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				_ = syscall.Kill(-pgid, syscall.SIGKILL)
				t.Fatal("processes of the command are left")
			}
		}
	}

	c, out := start("in", "/bin/sh", "-c", `cat; echo " $1 $#"; exit 3`, "x", "a b", "")
	var ee *exec.ExitError
	if err := c.Wait(); !errors.As(err, &ee) || ee.ExitCode() != 3 || out.String() != "in a b 2\n" {
		t.Fatalf("a command that ends: %v %q", err, out)
	}
	gone(c.Process.Pid)

	c, _ = start("", "/bin/sh", "-c", "sleep 600 & sleep 600")
	_ = daemon.Process.Kill()
	_ = daemon.Wait()
	if err := c.Wait(); err == nil {
		t.Fatal("the command ended by itself")
	}
	gone(c.Process.Pid)
}
