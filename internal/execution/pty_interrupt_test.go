package execution

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// ptyHelperEnv makes the test binary a helper program (see
// TestPTYHelperProcess) instead of running the tests.
const ptyHelperEnv = "SXH_EXECUTION_PTY_HELPER"

// TestPTYHelperProcess is not a test: run with ptyHelperEnv set, it
// prints "up" once it runs and blocks; SIGINT ends it by the signal (the
// Go runtime re-raises it with the default action).
func TestPTYHelperProcess(t *testing.T) {
	if os.Getenv(ptyHelperEnv) != "1" {
		t.Skip("helper process")
	}
	os.Stdout.WriteString("up\n")
	time.Sleep(time.Hour)
}

// A ^C typed the moment the program announced itself interrupts it, run
// after run: RunPTY reports the program ended by SIGINT (exit 130).
//
// A shell command (`sh -c 'echo up; sleep 60'`) cannot give this
// guarantee: a ^C that lands while the shell forks sleep reaches the
// child before execve, under the shell's own SIGINT handler, and execve
// forgets it; sleep runs on and the shell waits for it (dash and bash,
// about 1 run in 60). The helper prints only once it runs, so the
// terminal's SIGINT always finds it.
func TestRunPTYInterruptRightAfterOutput(t *testing.T) {
	runs := 30
	if testing.Short() {
		runs = 10
	}
	for i := 0; i < runs; i++ {
		var (
			mu   sync.Mutex
			all  strings.Builder
			sent bool
		)
		term := make(chan *PTY, 1)
		var p *PTY
		start := time.Now()
		res, err := RunPTY(context.Background(), os.Args[0], []string{"-test.run=^TestPTYHelperProcess$"}, PTYOptions{
			Env:     []string{ptyHelperEnv + "=1"},
			Timeout: 10 * time.Second,
			OnStart: func(x *PTY) { term <- x },
			OnOutput: func(b []byte) {
				mu.Lock()
				defer mu.Unlock()
				all.Write(b)
				if !sent && strings.Contains(all.String(), "up") {
					if p == nil {
						p = <-term
					}
					sent = true
					_, _ = p.Write([]byte{3})
				}
			},
		})
		if err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
		if res.Signal != "INT" || res.ExitCode != 130 || res.TimedOut {
			t.Fatalf("run %d: exit %d signal %q timed out %v after %s, output %q", i, res.ExitCode, res.Signal, res.TimedOut, time.Since(start), res.Stdout)
		}
	}
}
