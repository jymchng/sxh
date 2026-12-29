package execution

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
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

// A command stopped at its timeout gets SIGTERM first, as Claude Code's
// Bash tool sends it: a trap runs, and the shell ends with 143. What it
// writes once stopped is not part of the result (Claude Code's result is
// made when the stop begins).
func TestRunTimeoutSendsSIGTERMFirst(t *testing.T) {
	mark := filepath.Join(t.TempDir(), "term")
	res, _ := runTrapped(t, `trap 'echo got-term; echo x > `+mark+`; exit 143' TERM; echo begun; sleep 30 & wait`,
		300*time.Millisecond, 0, "begun")
	if out := string(res.Stdout); out != "begun\n" {
		t.Fatalf("output %q: want what was written before the stop", out)
	}
	if _, err := os.Stat(mark); err != nil {
		t.Fatalf("the trap did not run (no SIGTERM): %v", err)
	}
	if res.ExitCode != 143 {
		t.Fatalf("exit = %d, want 143", res.ExitCode)
	}
}

// A process that ignores SIGTERM is killed after the grace period.
func TestRunTimeoutEscalatesToSIGKILL(t *testing.T) {
	_, d := runTrapped(t, `trap '' TERM; echo ready; sleep 30`, 200*time.Millisecond, 300*time.Millisecond, "ready")
	if d < 450*time.Millisecond || d > 10*time.Second {
		t.Fatalf("ended after %v: want the timeout plus the grace period", d)
	}
}

// runTrapped runs a bash command that sets a SIGTERM trap and then
// prints marker, until it is stopped at its timeout with the trap set:
// a stop that comes first (bash starts slowly on a loaded machine) ends
// it with the SIGTERM, and the output, which stops at the stop, lacks the
// marker; that attempt is retried with a longer timeout.
func runTrapped(t *testing.T, command string, timeout, grace time.Duration, marker string) (Result, time.Duration) {
	t.Helper()
	for attempt := 0; attempt < 5; attempt++ {
		start := time.Now()
		res, err := Run(context.Background(), "/bin/bash", []string{"-c", command}, Options{Timeout: timeout, Grace: grace})
		d := time.Since(start)
		if err != nil || !res.TimedOut {
			t.Fatalf("%+v %v", res, err)
		}
		if strings.Contains(string(res.Stdout), marker) {
			return res, d
		}
		timeout *= 2
	}
	t.Fatal("the trap was never set before the stop")
	return Result{}, 0
}

// MergeOutput keeps the order the command wrote stdout and stderr in.
func TestRunMergeOutputKeepsOrder(t *testing.T) {
	var want strings.Builder
	for i := 1; i <= 50; i++ {
		want.WriteString("o" + strconv.Itoa(i) + "\ne" + strconv.Itoa(i) + "\n")
	}
	var mu sync.Mutex
	var streams []string
	res, err := RunShell(context.Background(), `i=1; while [ $i -le 50 ]; do echo o$i; echo e$i >&2; i=$((i+1)); done`, Options{
		Timeout: 10 * time.Second, MergeOutput: true,
		OnOutput: func(stream string, _ []byte) { mu.Lock(); streams = append(streams, stream); mu.Unlock() },
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(res.Stdout) != want.String() || len(res.Stderr) != 0 {
		t.Fatalf("merged output out of order:\n%q\nstderr %q", res.Stdout, res.Stderr)
	}
	for _, s := range streams {
		if s != "stdout" {
			t.Fatalf("stream %q: merged output is one stream", s)
		}
	}
}

// Output written before the stop is kept even when the reader is behind
// (it was still in the pipe at the stop): the stop drains the pipe
// before the cut.
func TestRunStopKeepsOutputStillInThePipe(t *testing.T) {
	for _, merge := range []bool{true, false} {
		// The first delivery holds the reader past the stop: the rest of
		// the output is in the pipe then.
		var first sync.Once
		res, err := Run(context.Background(), "/bin/bash", []string{"-c", `for i in $(seq 1 3000); do echo line$i; done; echo err-end >&2; sleep 30`},
			Options{Timeout: 1500 * time.Millisecond, MergeOutput: merge, OnOutput: func(string, []byte) {
				first.Do(func() { time.Sleep(2500 * time.Millisecond) })
			}})
		if err != nil || !res.TimedOut {
			t.Fatalf("merge=%v: %+v %v", merge, res, err)
		}
		all := string(res.Stdout) + string(res.Stderr)
		if !strings.Contains(all, "line3000\n") || !strings.Contains(all, "err-end") {
			t.Fatalf("merge=%v: output written before the stop lost (%d bytes)", merge, len(all))
		}
	}
}

// A command that ended by itself never has the jobs it left running
// terminated: the run's context, closed as Run returns, is no timeout
// (one in many runs was, as the machine's load had it).
func TestRunLeavesTheJobsOfAnEndedCommand(t *testing.T) {
	dir := t.TempDir()
	const runs = 60
	for i := 0; i < runs; i++ {
		if _, err := RunShell(context.Background(),
			fmt.Sprintf(`( n=0; while [ ! -e go ]; do n=$((n+1)); [ $n -gt 600 ] && exit; sleep 0.1; done; : > done%d ) >/dev/null 2>&1 &`, i),
			Options{Dir: dir, MergeOutput: true, Timeout: time.Minute}); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var got []string
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if got, _ = filepath.Glob(filepath.Join(dir, "done*")); len(got) == runs {
			return
		}
	}
	t.Fatalf("%d of %d jobs were terminated", runs-len(got), runs)
}

// A job the command leaves running adds nothing to the result, which is
// made when the shell exits (Claude Code 2.1.358, live: oddbg5, oddbg7);
// what the job writes later is read and dropped, so it is neither
// blocked nor ended by a closed pipe. The job writes only once Run has
// returned, so nothing depends on timing.
func TestRunResultEndsWithTheShell(t *testing.T) {
	dir := t.TempDir()
	var seen strings.Builder
	var mu sync.Mutex
	res, err := RunShell(context.Background(),
		`( n=0; while [ ! -e go ]; do n=$((n+1)); [ $n -gt 3000 ] && exit; sleep 0.02; done; i=0; while [ $i -lt 10000 ]; do echo late; echo late >&2; i=$((i+1)); done; touch done ) & echo now`,
		Options{Dir: dir, MergeOutput: true, Timeout: time.Minute, OnOutput: func(_ string, p []byte) {
			mu.Lock()
			seen.Write(p)
			mu.Unlock()
		}})
	if err != nil || res.ExitCode != 0 || string(res.Stdout) != "now\n" {
		t.Fatalf("%q %+v %v, want only what the shell wrote", res.Stdout, res, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Minute)
	for {
		if _, err := os.Stat(filepath.Join(dir, "done")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the job did not finish: its output pipe was closed or is not read")
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if seen.String() != "now\n" {
		t.Fatalf("OnOutput saw %d bytes, want only the shell's line", seen.Len())
	}
}
