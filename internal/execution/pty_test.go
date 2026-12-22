package execution

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestRunPTYOutputAndExit(t *testing.T) {
	var mu sync.Mutex
	var seen strings.Builder
	res, err := RunPTY(context.Background(), "/bin/sh", []string{"-c", "echo out; echo err >&2; test -t 0 && echo tty; exit 3"}, PTYOptions{
		OnOutput: func(p []byte) { mu.Lock(); seen.Write(p); mu.Unlock() },
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 3 || res.Signal != "" {
		t.Fatalf("exit = %d signal %q", res.ExitCode, res.Signal)
	}
	got := strings.ReplaceAll(string(res.Stdout), "\r\n", "\n")
	if got != "out\nerr\ntty\n" {
		t.Fatalf("output = %q", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if seen.String() != string(res.Stdout) {
		t.Fatalf("OnOutput saw %q, result %q", seen.String(), res.Stdout)
	}
}

// What is written to the terminal is the program's input, echoed as a
// terminal does; a 0x03 byte interrupts it (SIGINT).
func TestRunPTYInputAndInterrupt(t *testing.T) {
	term := make(chan *PTY, 1)
	done := make(chan PTYResult, 1)
	go func() {
		res, _ := RunPTY(context.Background(), "/bin/sh", []string{"-c", `read x; echo "got $x"`}, PTYOptions{OnStart: func(p *PTY) { term <- p }})
		done <- res
	}()
	p := <-term
	if _, err := p.Write([]byte("abc\r")); err != nil {
		t.Fatal(err)
	}
	select {
	case res := <-done:
		got := strings.ReplaceAll(string(res.Stdout), "\r\n", "\n")
		if got != "abc\ngot abc\n" || res.ExitCode != 0 {
			t.Fatalf("output = %q exit %d", got, res.ExitCode)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the command did not read its input")
	}
	if _, err := p.Write([]byte("x")); err == nil {
		t.Fatal("writing to an ended terminal succeeded")
	}

	go func() {
		res, _ := RunPTY(context.Background(), "/bin/sh", []string{"-c", "sleep 30"}, PTYOptions{OnStart: func(p *PTY) { term <- p }})
		done <- res
	}()
	p = <-term
	time.Sleep(200 * time.Millisecond) // the shell started sleep
	if _, err := p.Write([]byte{3}); err != nil {
		t.Fatal(err)
	}
	select {
	case res := <-done:
		if res.Signal != "INT" || res.ExitCode != 130 {
			t.Fatalf("after ^C: exit %d signal %q", res.ExitCode, res.Signal)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("^C did not interrupt the command")
	}
}

func TestRunPTYCancelAndTimeout(t *testing.T) {
	// The cancel comes once the command wrote "a" (seen on the
	// terminal): that output must be in the result.
	ctx, cancel := context.WithCancel(context.Background())
	var once sync.Once
	start := time.Now()
	res, err := RunPTY(ctx, "/bin/sh", []string{"-c", "echo a; sleep 30"}, PTYOptions{Grace: 500 * time.Millisecond,
		OnOutput: func(p []byte) {
			if strings.Contains(string(p), "a") {
				once.Do(cancel)
			}
		}})
	if err == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("cancel: err %v after %s", err, time.Since(start))
	}
	if !strings.Contains(string(res.Stdout), "a") {
		t.Fatalf("output before the cancel lost: %q", res.Stdout)
	}
	res, err = RunPTY(context.Background(), "/bin/sh", []string{"-c", "sleep 30"}, PTYOptions{Timeout: 200 * time.Millisecond, Grace: 500 * time.Millisecond})
	if err != nil || !res.TimedOut {
		t.Fatalf("timeout: %+v %v", res, err)
	}
}

func TestRunPTYResize(t *testing.T) {
	term := make(chan *PTY, 1)
	done := make(chan PTYResult, 1)
	go func() {
		res, _ := RunPTY(context.Background(), "/bin/sh", []string{"-c", "read x; stty size"}, PTYOptions{Cols: 80, Rows: 24, OnStart: func(p *PTY) { term <- p }})
		done <- res
	}()
	p := <-term
	if err := p.Resize(100, 30); err != nil {
		t.Fatal(err)
	}
	_, _ = p.Write([]byte("\r"))
	select {
	case res := <-done:
		if !strings.Contains(string(res.Stdout), "30 100") {
			t.Fatalf("stty size after the resize: %q", res.Stdout)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no answer")
	}
}

// A command that leaves a process holding the terminal: the result
// comes after a short wait, with the output written before the command
// ended, however late the reading goroutine runs.
func TestRunPTYBackgroundHolderKeepsOutput(t *testing.T) {
	start := time.Now()
	res, err := RunPTY(context.Background(), "/bin/sh", []string{"-c", "sleep 30 & i=0; while [ $i -lt 2000 ]; do echo line$i; i=$((i+1)); done"}, PTYOptions{Timeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("the result waited %v for the background process", d)
	}
	if !strings.Contains(string(res.Stdout), "line1999") {
		t.Fatalf("output lost: %d bytes, ends %q", len(res.Stdout), tailOf(string(res.Stdout)))
	}
}

func tailOf(s string) string {
	if len(s) > 80 {
		return s[len(s)-80:]
	}
	return s
}

// A process that ignores the hang-up stays on the terminal after the
// shell: the run ends all the same, with the output, also after a resize.
func TestRunPTYEndsBesideAProcessThatStays(t *testing.T) {
	start := time.Now()
	res, err := RunPTY(context.Background(), "/bin/sh", []string{"-c", `trap "" HUP; sleep 20 & echo $!; echo up`}, PTYOptions{
		OnStart: func(p *PTY) {
			if err := p.Resize(90, 30); err != nil {
				t.Error(err)
			}
		},
	})
	pid, rest, _ := strings.Cut(string(res.Stdout), "\r\n")
	if n, perr := strconv.Atoi(pid); perr == nil {
		defer syscall.Kill(n, syscall.SIGKILL)
	}
	if err != nil || res.ExitCode != 0 || rest != "up\r\n" {
		t.Fatalf("%+v %v", res, err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("the run ended after %s, with the process that stayed", d)
	}
}
