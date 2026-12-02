package execution

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestRunEcho(t *testing.T) {
	res, err := Run(context.Background(), "/bin/echo", []string{"hello"}, Options{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 || strings.TrimSpace(string(res.Stdout)) != "hello" {
		t.Fatalf("result wrong: %+v", res)
	}
}

func TestRunExitCodeAndStderr(t *testing.T) {
	res, err := RunShell(context.Background(), "echo out; echo err >&2; exit 3", Options{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("nonzero exit must not be a Go error: %v", err)
	}
	if res.ExitCode != 3 {
		t.Fatalf("exit = %d", res.ExitCode)
	}
	if strings.TrimSpace(string(res.Stdout)) != "out" || strings.TrimSpace(string(res.Stderr)) != "err" {
		t.Fatalf("streams wrong: %+v", res)
	}
}

func TestRunTimeoutKillsProcessGroup(t *testing.T) {
	// A grandchild that would outlive a naive kill.
	res, err := RunShell(context.Background(), `sleep 30 & wait`, Options{Timeout: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if !res.TimedOut || !res.Killed {
		t.Fatalf("timeout flags wrong: %+v", res)
	}
	if res.Duration > 3*time.Second {
		t.Fatalf("kill took too long: %v", res.Duration)
	}
}

func TestRunOutputCap(t *testing.T) {
	res, err := RunShell(context.Background(), `yes A | head -c 10000000`, Options{Timeout: 10 * time.Second, MaxOutputBytes: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(res.Stdout)) != 1000 {
		t.Fatalf("output not capped: %d", len(res.Stdout))
	}
}

func TestRunCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	res, err := RunShell(ctx, "sleep 30", Options{Timeout: time.Minute})
	if err == nil {
		t.Fatal("cancelled run must error")
	}
	if res.Duration > 3*time.Second {
		t.Fatalf("cancellation took too long: %v", res.Duration)
	}
}

func TestRunBadCommand(t *testing.T) {
	if _, err := Run(context.Background(), "/does/not/exist", nil, Options{}); err == nil {
		t.Fatal("missing binary must error")
	}
}

func TestRunWorkingDirAndEnv(t *testing.T) {
	res, err := RunShell(context.Background(), "pwd; echo $SXH_TEST_VAR", Options{
		Dir: "/tmp",
		Env: []string{"PATH=/usr/bin:/bin", "SXH_TEST_VAR=42"},
	})
	if err != nil {
		t.Fatal(err)
	}
	out := string(res.Stdout)
	if !strings.Contains(out, "/tmp") || !strings.Contains(out, "42") {
		t.Fatalf("dir/env wrong: %q", out)
	}
}
