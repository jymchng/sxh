package execution

import (
	"os/exec"
	"runtime"
	"syscall"
	"testing"
	"time"
)

// D348-37: a group whose id now belongs to another process's group is
// not signalled (Claude Code 2.1.348).
func TestGroupReusedIsNotSignalled(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs /proc")
	}
	cmd := exec.Command("sleep", "30")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); <-done })

	own := GroupOf(cmd.Process.Pid)
	if own.Start == 0 || own.Reused() {
		t.Fatalf("own group: %+v reused=%v", own, own.Reused())
	}
	// The same id, but a leader with another start time: someone else's
	// group now.
	other := Group{ID: own.ID, Start: own.Start + 1}
	if !other.Reused() {
		t.Fatal("a group led by another process is not seen as reused")
	}
	if err := other.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
		t.Fatal("a reused group id was signalled")
	case <-time.After(150 * time.Millisecond):
	}
	if !own.Terminate(2 * time.Second) {
		t.Fatal("own group not stopped")
	}
	<-done
}

// A process that has the pid but does not lead a group leaves the id
// to our group's members.
func TestGroupNotLeaderIsNotReuse(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs /proc")
	}
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	g := Group{ID: cmd.Process.Pid, Start: 1}
	if g.Reused() {
		t.Fatal("a process that leads no group made the id reused")
	}
}
