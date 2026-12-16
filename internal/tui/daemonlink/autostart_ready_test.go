package daemonlink

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// The test binary doubles as a fake sxh-daemon (fakeDaemonEnv set): it
// listens on its -socket after a delay, answers runtime.health, and
// signals readiness on the pipe when asked to.
const fakeDaemonEnv = "SXH_TEST_FAKE_DAEMON"

func TestMain(m *testing.M) {
	if mode := os.Getenv(fakeDaemonEnv); mode != "" {
		fakeDaemon(mode)
		return
	}
	os.Exit(m.Run())
}

func fakeDaemon(mode string) {
	sock := ""
	for i, a := range os.Args {
		if a == "-socket" && i+1 < len(os.Args) {
			sock = os.Args[i+1]
		}
	}
	time.Sleep(300 * time.Millisecond) // a boot
	ln, err := net.Listen("unix", sock)
	if err != nil {
		os.Exit(3)
	}
	dir := filepath.Dir(sock)
	var pipe *os.File
	if fd, err := strconv.Atoi(os.Getenv(readyEnv)); err == nil {
		pipe = os.NewFile(uintptr(fd), "ready")
	}
	switch mode {
	case "signal":
		_, _ = pipe.Write([]byte{'1'})
		_ = pipe.Close()
	case "twophase", "twophasefail":
		// PERF-BOOT-11: bound first; the start ends when the test says
		// so ("go"), or fails once a client has seen it answer.
		_, _ = pipe.Write([]byte{boundByte})
		go func() {
			for {
				if _, err := os.Stat(filepath.Join(dir, "pinged")); err == nil {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			if mode == "twophasefail" {
				os.Exit(1)
			}
			for {
				if _, err := os.Stat(filepath.Join(dir, "go")); err == nil {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			_, _ = pipe.Write([]byte{'1'})
			_ = pipe.Close()
		}()
	}
	deadline := time.Now().Add(30 * time.Second)
	_ = ln.(*net.UnixListener).SetDeadline(deadline)
	for {
		c, err := ln.Accept()
		if err != nil {
			os.Exit(0)
		}
		go func() {
			defer c.Close()
			r := bufio.NewReader(c)
			for {
				line, err := r.ReadBytes('\n')
				if err != nil {
					return
				}
				var req struct {
					ID int64 `json:"id"`
				}
				_ = json.Unmarshal(line, &req)
				b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"status": "ok", "version": "0.0.0"}})
				_, _ = c.Write(append(b, '\n'))
				_ = os.WriteFile(filepath.Join(dir, "pinged"), nil, 0o600)
			}
		}()
	}
}

// PERF-BOOT-04: the spawned daemon says when it listens through the
// readiness pipe; the client waits on it, not on a poll. The fallback
// poll is an hour here: a client that polled would time out.
func TestAutostartReadinessPipe(t *testing.T) {
	old := readyPollFallback
	readyPollFallback = time.Hour
	defer func() { readyPollFallback = old }()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "sxr")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	t.Setenv(fakeDaemonEnv, "signal")
	sock := filepath.Join(dir, "s.sock")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := EnsureDaemon(ctx, AutostartOptions{Socket: sock, ClientID: "t", DataDir: dir, Binary: exe, Wait: time.Minute}); err != nil {
		t.Fatalf("EnsureDaemon: %v", err)
	}
	if err := ping(context.Background(), sock, "t"); err != nil {
		t.Fatalf("not listening: %v", err)
	}
}

// PERF-BOOT-04: a daemon that does not signal (an older sxh-daemon, or a
// launcher that drops the pipe) is still found by the poll.
func TestAutostartWithoutReadinessSignal(t *testing.T) {
	old := readyPollFallback
	readyPollFallback = 50 * time.Millisecond
	defer func() { readyPollFallback = old }()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "sxr")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	t.Setenv(fakeDaemonEnv, "silent")
	sock := filepath.Join(dir, "s.sock")
	if err := EnsureDaemon(context.Background(), AutostartOptions{Socket: sock, ClientID: "t", DataDir: dir, Binary: exe, Wait: time.Minute}); err != nil {
		t.Fatalf("EnsureDaemon: %v", err)
	}
}

// fakeDaemonDir runs EnsureDaemon against the fake daemon in mode.
func fakeDaemonStart(t *testing.T, mode string) (string, chan error) {
	t.Helper()
	old := readyPollFallback
	readyPollFallback = time.Hour
	t.Cleanup(func() { readyPollFallback = old })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "sxr")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv(fakeDaemonEnv, mode)
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		done <- EnsureDaemon(ctx, AutostartOptions{Socket: filepath.Join(dir, "s.sock"), ClientID: "t", DataDir: dir, Binary: exe, Wait: time.Minute})
	}()
	return dir, done
}

func waitFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never appeared", path)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// PERF-BOOT-11: a daemon that starts in two phases answers once bound;
// the start is done when it says so on the pipe, not at the first
// answer.
func TestAutostartTwoPhaseWaitsForReady(t *testing.T) {
	dir, done := fakeDaemonStart(t, "twophase")
	waitFile(t, filepath.Join(dir, "pinged"))
	select {
	case err := <-done:
		t.Fatalf("EnsureDaemon returned while the daemon was recovering: %v", err)
	default:
	}
	if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("EnsureDaemon: %v", err)
	}
}

// PERF-BOOT-11: a daemon that fails after it bound its socket (its
// recovery failed) is reported as any failed start.
func TestAutostartTwoPhaseFailureIsAFailedStart(t *testing.T) {
	_, done := fakeDaemonStart(t, "twophasefail")
	err := <-done
	var se *StartError
	if !errors.As(err, &se) || se.Err.Error() != "sxh-daemon exited during start-up" {
		t.Fatalf("EnsureDaemon: %v", err)
	}
}
