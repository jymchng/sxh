package ghproc

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// D348-21: a gh call the caller stops waiting for is not killed; it
// finishes on its own.
func TestStoppedWaitLeavesProcessRunning(t *testing.T) {
	mark := filepath.Join(t.TempDir(), "done")
	cmd := exec.Command("sh", "-c", "sleep 0.5; touch "+mark)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, _, err := Output(ctx, cmd)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 400*time.Millisecond {
		t.Fatalf("Output = %v after %v; want the context's error at once", err, time.Since(start))
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(mark); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the process was stopped before it finished")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestOutput(t *testing.T) {
	so, se, err := Output(context.Background(), exec.Command("sh", "-c", "echo out; echo err >&2; exit 3"))
	var ee *exec.ExitError
	if string(so) != "out\n" || string(se) != "err\n" || !errors.As(err, &ee) || ee.ExitCode() != 3 {
		t.Fatalf("Output = %q %q %v", so, se, err)
	}
}

// After Grace the process is asked to stop with SIGTERM.
func TestGraceThenTerm(t *testing.T) {
	old := Grace
	Grace = 100 * time.Millisecond
	t.Cleanup(func() { Grace = old })
	cmd := exec.Command("sleep", "30")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := Output(ctx, cmd); err == nil {
		t.Fatal("no error for an ended context")
	}
	// An ended context before the start runs nothing.
	if cmd.Process != nil {
		t.Fatal("started after the context ended")
	}
	cmd = exec.Command("sleep", "30")
	ctx, cancel = context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, _, _ = Output(ctx, cmd)
	deadline := time.Now().Add(5 * time.Second)
	for cmd.Process.Signal(syscall.Signal(0)) == nil {
		if time.Now().After(deadline) {
			t.Fatal("the process outlived its grace")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
