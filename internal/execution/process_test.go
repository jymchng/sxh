package execution

import (
	"context"
	"strings"
	"sync"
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

// B8: Env is appended to the parent environment, not a replacement.
func TestRunInheritsParentEnv(t *testing.T) {
	t.Setenv("SXH_PARENT_VAR", "inherited")
	t.Setenv("HOME", "/home/sxh-test")
	res, err := RunShell(context.Background(), `echo "$SXH_PARENT_VAR|$HOME|$SXH_EXTRA|$PATH"`, Options{
		Env: []string{"SXH_EXTRA=extra"},
	})
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(strings.TrimSpace(string(res.Stdout)), "|")
	if len(parts) != 4 || parts[0] != "inherited" || parts[1] != "/home/sxh-test" || parts[2] != "extra" || parts[3] == "" {
		t.Fatalf("environment not inherited: %q", res.Stdout)
	}
	// Later entries override inherited values.
	res, err = RunShell(context.Background(), `echo "$SXH_PARENT_VAR"`, Options{Env: []string{"SXH_PARENT_VAR=override"}})
	if err != nil || strings.TrimSpace(string(res.Stdout)) != "override" {
		t.Fatalf("override failed: %q %v", res.Stdout, err)
	}
	// ReplaceEnv runs with exactly Env.
	res, err = Run(context.Background(), "/bin/sh", []string{"-c", `echo "[$SXH_PARENT_VAR]"`}, Options{ReplaceEnv: true, Env: []string{"PATH=/usr/bin:/bin"}})
	if err != nil || strings.TrimSpace(string(res.Stdout)) != "[]" {
		t.Fatalf("ReplaceEnv leaked parent env: %q %v", res.Stdout, err)
	}
}

func TestRunOnOutputStreamsWhileRunning(t *testing.T) {
	var mu sync.Mutex
	var chunks []string
	var firstAt time.Time
	start := time.Now()
	res, err := RunShell(context.Background(), `echo one; echo err >&2; sleep 0.3; echo two`, Options{
		MaxOutputBytes: 3, // buffered result truncated; the stream sees everything
		OnOutput: func(stream string, p []byte) {
			mu.Lock()
			if firstAt.IsZero() {
				firstAt = time.Now()
			}
			chunks = append(chunks, stream+":"+string(p))
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	joined := strings.Join(chunks, "")
	early := firstAt.Sub(start) < res.Duration
	mu.Unlock()
	if !strings.Contains(joined, "stdout:one") || !strings.Contains(joined, "stdout:two") || !strings.Contains(joined, "stderr:err") {
		t.Fatalf("streamed chunks = %q", joined)
	}
	if !early {
		t.Fatal("output must stream while the process runs, not after it exits")
	}
	if string(res.Stdout) != "one" {
		t.Fatalf("buffered stdout must stay capped: %q", res.Stdout)
	}
}
