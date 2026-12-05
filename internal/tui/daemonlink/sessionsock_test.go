package daemonlink_test

// The TUI side of the session sockets (feature session_sockets): the
// attached session's traffic rides its own socket, the control
// connection keeps the rest, older daemons keep everything on the
// control socket, and reconnects reopen the session socket.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// recorder collects the messages of a Stream.
type recorder struct {
	mu     sync.Mutex
	types  []string
	states []state.ConnState
}

func (r *recorder) Send(m tea.Msg) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch v := m.(type) {
	case daemonlink.EventsMsg:
		for _, e := range v.Events {
			r.types = append(r.types, e.Type)
		}
	case daemonlink.ConnMsg:
		r.states = append(r.states, v.State)
	}
}

func (r *recorder) count(typ string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, t := range r.types {
		if t == typ {
			n++
		}
	}
	return n
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// dialLog records the sockets a link dials.
type dialLog struct {
	mu    sync.Mutex
	paths []string
}

func (l *dialLog) dial(ctx context.Context, socket string, o client.Options) (*client.Client, error) {
	l.mu.Lock()
	l.paths = append(l.paths, socket)
	l.mu.Unlock()
	return client.DialUnix(ctx, socket, o)
}

func (l *dialLog) dialed(sub string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, p := range l.paths {
		if strings.Contains(p, sub) {
			n++
		}
	}
	return n
}

func linkTo(t *testing.T, d *daemontest.Daemon, log *dialLog) *daemonlink.Client {
	t.Helper()
	l, err := daemonlink.Dial(context.Background(), daemonlink.Options{
		Socket: d.Socket, ClientID: "tui-sessionsock", Dial: log.dial,
		Backoff: func(int) time.Duration { return 50 * time.Millisecond },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func newWS(t *testing.T, d *daemontest.Daemon) string {
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	return ws
}

func TestLinkCarriesSessionOnItsSocket(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{SessionSockets: true})
	log := &dialLog{}
	l := linkTo(t, d, log)
	ctx := context.Background()
	info, err := l.CreateSession(ctx, "s", newWS(t, d), "")
	if err != nil {
		t.Fatal(err)
	}
	snap, err := l.Attach(ctx, info.ID, daemonlink.RoleController)
	if err != nil {
		t.Fatal(err)
	}
	path := l.SessionSocket(info.ID)
	if path == "" || !strings.Contains(path, "/rt/s/") || log.dialed("/rt/s/") != 1 {
		t.Fatalf("session socket %q, dials %v", path, log.paths)
	}
	rec := &recorder{}
	sctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() { _ = l.Stream(sctx, info.ID, snap.Cursor, rec) }()
	waitUntil(t, "connected", func() bool { rec.mu.Lock(); defer rec.mu.Unlock(); return len(rec.states) > 0 })
	d.Fake().SetSteps(fake.TextStep{Chunks: []string{"hello"}})
	if _, err := l.Submit(ctx, info.ID, "hi", daemonlink.SubmitOptions{}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "turn.completed", func() bool { return rec.count("turn.completed") == 1 })

	// The daemon restarts: the stream reconnects, the session socket is
	// reopened and later events arrive on it.
	d.Restart(t)
	waitUntil(t, "the session socket reopened", func() bool { return log.dialed("/rt/s/") >= 2 && l.SessionSocket(info.ID) != "" })
	d.Fake().SetSteps(fake.TextStep{Chunks: []string{"again"}})
	waitUntil(t, "a second turn", func() bool {
		_, err := l.Submit(ctx, info.ID, "again", daemonlink.SubmitOptions{})
		return err == nil
	})
	waitUntil(t, "the second turn.completed", func() bool { return rec.count("turn.completed") == 2 })

	// Detach closes the session connection.
	if err := l.Detach(ctx, info.ID); err != nil {
		t.Fatal(err)
	}
	if l.SessionSocket(info.ID) != "" {
		t.Fatal("still on the session socket after detach")
	}
}

func TestLinkFallsBackToControlSocket(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{}) // an older daemon: no session sockets
	log := &dialLog{}
	l := linkTo(t, d, log)
	ctx := context.Background()
	info, err := l.CreateSession(ctx, "s", newWS(t, d), "")
	if err != nil {
		t.Fatal(err)
	}
	snap, err := l.Attach(ctx, info.ID, daemonlink.RoleController)
	if err != nil {
		t.Fatal(err)
	}
	if l.SessionSocket(info.ID) != "" || len(log.paths) != 1 {
		t.Fatalf("dials %v", log.paths)
	}
	rec := &recorder{}
	sctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() { _ = l.Stream(sctx, info.ID, snap.Cursor, rec) }()
	d.Fake().SetSteps(fake.TextStep{Chunks: []string{"hello"}})
	if _, err := l.Submit(ctx, info.ID, "hi", daemonlink.SubmitOptions{}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "turn.completed", func() bool { return rec.count("turn.completed") == 1 })
}

// The session's socket closes under the link (the session is archived
// by another client): the stream falls back to the control connection.
func TestLinkFallsBackWhenSessionSocketCloses(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{SessionSockets: true})
	log := &dialLog{}
	l := linkTo(t, d, log)
	ctx := context.Background()
	info, err := l.CreateSession(ctx, "s", newWS(t, d), "")
	if err != nil {
		t.Fatal(err)
	}
	snap, err := l.Attach(ctx, info.ID, daemonlink.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	sctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() { _ = l.Stream(sctx, info.ID, snap.Cursor, rec) }()
	waitUntil(t, "connected", func() bool { rec.mu.Lock(); defer rec.mu.Unlock(); return len(rec.states) > 0 })
	other := d.Client(t)
	if _, err := other.SessionAttach(ctx, info.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := other.SessionArchive(ctx, info.ID, "other"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "session.archived on the control connection", func() bool {
		return rec.count("session.archived") == 1 && l.SessionSocket(info.ID) == ""
	})
}
