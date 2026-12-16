package daemonlink

import (
	"bufio"
	"context"
	"encoding/json"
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
	if mode == "signal" {
		if fd, err := strconv.Atoi(os.Getenv(readyEnv)); err == nil {
			f := os.NewFile(uintptr(fd), "ready")
			_, _ = f.Write([]byte{'1'})
			_ = f.Close()
		}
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
