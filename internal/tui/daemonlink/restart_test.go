package daemonlink_test

// The TUI side of session sockets across daemon restarts, against the
// real sxh-daemon binary: a planned restart (runtime.restart) and a
// kill -9 (the link starts the daemon again with Respawn) leave the link
// on the same session socket path, its event stream resumes from the
// last sequence (no repeat, no gap), and a planned restart shows nothing
// (no ConnReconnecting).

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/runtimedir"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// seqRecorder records durable sequences, turn completions and
// connection messages of a Stream.
type seqRecorder struct {
	mu        sync.Mutex
	seqs      []int64
	completed int
	conn      []daemonlink.ConnMsg
}

func (r *seqRecorder) Send(m tea.Msg) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch v := m.(type) {
	case daemonlink.EventsMsg:
		for _, e := range v.Events {
			if e.Sequence > 0 {
				r.seqs = append(r.seqs, e.Sequence)
			}
			if e.Type == "turn.completed" {
				r.completed++
			}
		}
	case daemonlink.ConnMsg:
		r.conn = append(r.conn, v)
	}
}

func (r *seqRecorder) snapshot() (seqs []int64, completed int, conn []daemonlink.ConnMsg) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]int64(nil), r.seqs...), r.completed, append([]daemonlink.ConnMsg(nil), r.conn...)
}

func TestLinkResumesAcrossDaemonRestartAndCrash(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs sxh-daemon")
	}
	bin := t.TempDir()
	build := exec.Command("go", "build", "-buildvcs=false", "-o", filepath.Join(bin, "sxh-daemon"), "./cmd/sxh-daemon")
	build.Dir = filepath.Join("..", "..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	dir, err := os.MkdirTemp("", "sxhlr")
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "rt", "sxh.sock")
	data := filepath.Join(dir, "data")
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "cfg.json")
	body := fmt.Sprintf(`{"data_dir":%q,"socket":{"path":%q},"http":{"enabled":false},"log":{"level":"info"},"workspace":{"require_trust":false},
		"providers":{"default":"f","registry":{"f":{"type":"fake","model":"fake-1"}}}}`, data, sock)
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfghome"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "statehome"))
	start := daemonlink.AutostartOptions{Socket: sock, DataDir: data, ConfigPath: cfg, ClientID: "tui-restart",
		Binary: filepath.Join(bin, "sxh-daemon"), Wait: 20 * time.Second}
	pidOf := func() int {
		raw, _ := os.ReadFile(config.PIDPath(sock))
		pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
		return pid
	}
	t.Cleanup(func() {
		if pid := pidOf(); pid > 0 {
			_ = syscall.Kill(pid, syscall.SIGTERM)
			for i := 0; i < 100 && syscall.Kill(pid, 0) == nil; i++ {
				time.Sleep(50 * time.Millisecond)
			}
		}
		if t.Failed() {
			raw, _ := os.ReadFile(filepath.Join(data, "daemon.log"))
			t.Logf("daemon log:\n%s", raw)
		}
		_ = os.RemoveAll(dir)
	})
	ctx := context.Background()
	if err := daemonlink.EnsureDaemon(ctx, start); err != nil {
		t.Fatal(err)
	}

	l, err := daemonlink.Dial(ctx, daemonlink.Options{
		Socket: sock, ClientID: "tui-restart",
		Respawn: func(ctx context.Context) error { return daemonlink.EnsureDaemon(ctx, start) },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ws := filepath.Join(dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	sess, err := l.CreateSession(ctx, "restart", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	snap, err := l.Attach(ctx, sess.ID, daemonlink.RoleController)
	if err != nil {
		t.Fatal(err)
	}
	path := l.SessionSocket(sess.ID)
	if path == "" {
		t.Fatal("no session socket")
	}
	rec := &seqRecorder{}
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { _ = l.Stream(sctx, sess.ID, snap.Cursor, rec) }()

	turns := 0
	submit := func(input string) {
		t.Helper()
		turns++
		if _, err := l.Submit(ctx, sess.ID, input, daemonlink.SubmitOptions{IdempotencyKey: input}); err != nil {
			t.Fatalf("submit %q: %v", input, err)
		}
		waitUntil(t, "turn "+input, func() bool { _, done, _ := rec.snapshot(); return done >= turns })
	}
	checkSeqs := func() {
		t.Helper()
		seqs, _, _ := rec.snapshot()
		for i, s := range seqs {
			if want := snap.Cursor + int64(i) + 1; s != want {
				t.Fatalf("sequence %d at %d, want %d (repeat or gap): %v", s, i, want, seqs)
			}
		}
	}
	submit("one")

	// Planned restart: nothing shows; the stream resumes silently.
	oldPID := pidOf()
	if err := l.Call(ctx, "runtime.restart", map[string]any{"drain_ms": 5000}, nil); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "a new daemon", func() bool { p := pidOf(); return p > 0 && p != oldPID && runtimedir.Live(sock) })
	waitUntil(t, "the stream to resume", func() bool {
		_, _, conn := rec.snapshot()
		return len(conn) > 0 && conn[len(conn)-1].Resumed
	})
	submit("two")
	checkSeqs()
	if got := l.SessionSocket(sess.ID); got != path {
		t.Fatalf("session socket after the restart: %q, want %q", got, path)
	}
	_, _, conn := rec.snapshot()
	for _, m := range conn {
		if m.State == state.ConnReconnecting {
			t.Fatalf("a planned restart showed a reconnecting status: %+v", conn)
		}
	}

	// kill -9: the link starts the daemon again; it binds the session
	// socket at the same path with the same token.
	crashed := pidOf()
	if err := syscall.Kill(crashed, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "a daemon after the crash", func() bool { p := pidOf(); return p > 0 && p != crashed && runtimedir.Live(sock) })
	submit("three")
	checkSeqs()
	waitUntil(t, "the session socket again", func() bool { return l.SessionSocket(sess.ID) == path })
	submit("four")
	checkSeqs()
	_, _, conn = rec.snapshot()
	for _, m := range conn {
		t.Logf("conn: %v resumed=%v attempt=%d", m.State, m.Resumed, m.Attempt)
	}
}
