package daemonlink_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/server"
	"github.com/sxh-io/sxh/pkg/client"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// daemon is an in-process sxh-daemon (the tests/e2e pattern) whose socket
// transport can be stopped and restarted to drop every connection.
type daemon struct {
	app    *application.Services
	srv    *server.Server
	unix   *server.UnixTransport
	socket string
	dir    string
	fake   *fake.Fake
}

func startDaemon(t *testing.T) *daemon {
	t.Helper()
	dir := t.TempDir()
	// The socket has a folder of its own with a short path: a unix socket
	// path holds 103 bytes on macOS (107 on Linux), which
	// $TMPDIR/<test name><number>/001/tui.sock exceeds there (bind:
	// invalid argument).
	sockDir, err := os.MkdirTemp("", "sxl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	cfg := config.Default()
	noTitle := false // no session title request taking a scripted step (daemontest does the same)
	cfg.Agents.AutoName = &noTitle
	cfg.Workspace.RequireTrust = false // sessions in temporary folders nobody trusted
	cfg.DataDir = dir
	cfg.Database.Path = filepath.Join(dir, "tui.db")
	cfg.Socket.Path = filepath.Join(sockDir, "tui.sock")
	cfg.HTTP.Enabled = false
	cfg.Artifacts.Dir = filepath.Join(dir, "artifacts")
	cfg.Log.Level = "error"
	cfg.Workers.Embedded = 2
	cfg.Workers.ApprovalWaitTimeout = config.Duration(20 * time.Second)
	cfg.Permissions.Rules = append(cfg.Permissions.Rules, config.RuleConfig{Tools: []string{"Bash"}, Effect: "ask"})
	app, err := application.New(context.Background(), &cfg, observability.NewNopLogger())
	if err != nil {
		t.Fatalf("start daemon: %v", err)
	}
	srv := server.New(app, &cfg)
	d := &daemon{app: app, srv: srv, socket: cfg.Socket.Path, dir: dir}
	d.listen(t)
	fk, err := app.Providers().Get("fake")
	if err != nil {
		t.Fatal(err)
	}
	d.fake = fk.(*fake.Fake)
	t.Cleanup(func() {
		if d.unix != nil {
			_ = d.unix.Stop(context.Background())
		}
		srv.Close()
		_ = app.Close(context.Background())
	})
	return d
}

func (d *daemon) listen(t *testing.T) {
	t.Helper()
	d.unix = server.NewUnixTransport(d.srv, d.socket)
	if err := d.unix.Start(); err != nil {
		t.Fatalf("unix transport: %v", err)
	}
}

// drop stops the socket transport (closing every connection).
func (d *daemon) drop(t *testing.T) {
	t.Helper()
	if err := d.unix.Stop(context.Background()); err != nil {
		t.Fatalf("stop transport: %v", err)
	}
	d.unix = nil
}

// mirror applies everything a Stream delivers to a state.Session.
type mirror struct {
	mu    sync.Mutex
	s     *state.Session
	conns []state.ConnState
	gaps  int
}

func (m *mirror) Send(msg tea.Msg) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch msg := msg.(type) {
	case daemonlink.EventsMsg:
		for _, e := range msg.Events {
			m.s.Apply(e)
		}
	case daemonlink.ConnMsg:
		m.conns = append(m.conns, msg.State)
	case daemonlink.GapMsg:
		m.gaps++
	}
}

func (m *mirror) with(fn func(s *state.Session) bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return fn(m.s)
}

func waitFor(t *testing.T, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

func dialLink(t *testing.T, d *daemon, id string) *daemonlink.Client {
	t.Helper()
	l, err := daemonlink.Dial(context.Background(), daemonlink.Options{
		Socket: d.socket, ClientID: id, Heartbeat: 150 * time.Millisecond,
		Backoff: func(int) time.Duration { return 100 * time.Millisecond },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}

func turnDone(s *state.Session, id string) bool {
	t := s.Turn(id)
	return t != nil && state.IsTerminalTurn(t.Status)
}

// TestIntegrationTurnApprovalAndReconnect drives a real daemon through
// daemonlink + state: capabilities, create, attach snapshot, submit,
// streamed tool call needing approval, approve (and a duplicate decision),
// completion; then a dropped connection, events produced while
// disconnected, reconnect with re-attach and backfill, and a second turn.
func TestIntegrationTurnApprovalAndReconnect(t *testing.T) {
	d := startDaemon(t)
	ctx := context.Background()
	d.fake.SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "Bash", Args: []byte(`{"command":"env echo hi-from-shell"}`)},
		fake.TextStep{Chunks: []string{"the shell ", "said hi"}},
	)
	link := dialLink(t, d, "tui-test")
	caps, err := link.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !caps.Features["approvals"] || !caps.HasMethod("events.replay") {
		t.Fatalf("capabilities %+v", caps)
	}
	if caps.Gate(daemonlink.GateTurnQueue) {
		t.Log("daemon advertises turn_queue")
	}
	info, err := link.CreateSession(ctx, "", filepath.Join(d.dir, "ws"), "k1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(info.Name, "ws-") {
		t.Fatalf("default session name %q", info.Name)
	}
	snap, err := link.Attach(ctx, info.ID, daemonlink.RoleApprover)
	if err != nil {
		t.Fatal(err)
	}
	m := &mirror{s: state.New()}
	m.s.Load(snap)
	sctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() { _ = link.Stream(sctx, info.ID, snap.Cursor, m) }()
	waitFor(t, "connected", func() bool { return m.with(func(*state.Session) bool { return len(m.conns) > 0 }) })

	turn, err := link.Submit(ctx, info.ID, "run the shell", daemonlink.SubmitOptions{IdempotencyKey: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	var approvalID string
	waitFor(t, "approval", func() bool {
		return m.with(func(s *state.Session) bool {
			for _, a := range s.PendingApprovals() {
				approvalID = a.ID
				return a.CallID == "c1" // linked to the streamed tool call
			}
			return false
		})
	})
	if _, err := link.Decide(ctx, approvalID, daemonlink.Decision{Approve: true}); err != nil {
		t.Fatal(err)
	}
	// A second decision is a conflict reported as AlreadyDecidedError.
	_, err = link.Decide(ctx, approvalID, daemonlink.Decision{Approve: false})
	var ad *daemonlink.AlreadyDecidedError
	if !errors.As(err, &ad) || ad.Approval.ResolvedBy != "tui-test" {
		t.Fatalf("duplicate decision error = %v", err)
	}
	waitFor(t, "turn 1 completed", func() bool { return m.with(func(s *state.Session) bool { return turnDone(s, turn.ID) }) })
	m.with(func(s *state.Session) bool {
		if tt := s.Turn(turn.ID); tt.Status != state.TurnCompleted {
			t.Fatalf("turn status %s", tt.Status)
		}
		_, out, isErr := s.ToolResult("c1").ToolResult()
		if isErr || !strings.Contains(out, "hi-from-shell") {
			t.Fatalf("tool result %q err=%v", out, isErr)
		}
		var text []string
		for _, it := range s.Items() {
			if it.Missing {
				t.Fatalf("item %s could not be fetched", it.ID)
			}
			if it.Type == state.ItemAssistant {
				text = append(text, it.Text())
			}
		}
		if got := strings.Join(text, ""); !strings.Contains(got, "the shell said hi") {
			t.Fatalf("assistant text %q", got)
		}
		return true
	})

	// Drop every connection; while the TUI is away another client runs a
	// turn; on reconnect the TUI re-attaches and backfills it.
	d.drop(t)
	waitFor(t, "reconnecting", func() bool {
		return m.with(func(*state.Session) bool { return m.conns[len(m.conns)-1] == state.ConnReconnecting })
	})
	d.listen(t)
	other, err := client.DialUnix(ctx, d.socket, client.Options{ClientID: "other"})
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.SessionAttach(ctx, info.ID, "controller"); err != nil {
		t.Fatal(err)
	}
	d.fake.SetSteps(fake.TextStep{Chunks: []string{"while you were away"}})
	res, err := other.TurnSubmit(ctx, info.ID, "second", "t2")
	if err != nil {
		t.Fatal(err)
	}
	t2 := res["id"].(string)
	waitFor(t, "reconnected and backfilled", func() bool {
		return m.with(func(s *state.Session) bool {
			return m.conns[len(m.conns)-1] == state.ConnConnected && turnDone(s, t2)
		})
	})
	// The re-attach kept our role: a third turn's mutations still work.
	d.fake.SetSteps(fake.TextStep{Chunks: []string{"third"}})
	t3, err := link.Submit(ctx, info.ID, "third", daemonlink.SubmitOptions{IdempotencyKey: "t3"})
	if err != nil {
		t.Fatalf("submit after reconnect: %v", err)
	}
	waitFor(t, "turn 3", func() bool { return m.with(func(s *state.Session) bool { return turnDone(s, t3.ID) }) })
	m.with(func(s *state.Session) bool {
		latest := s.Cursor()
		if s.PendingGap() != nil {
			t.Fatalf("unfilled gap after reconnect at %d", latest)
		}
		found := false
		for _, it := range s.Items() {
			if it.Type == state.ItemAssistant && strings.Contains(it.Text(), "while you were away") {
				found = true
			}
		}
		if !found {
			t.Fatal("events from while disconnected were not backfilled")
		}
		return true
	})
}

// TestIntegrationRestreamKeepsConnection: cancelling a session's stream
// to stream another one (a session switch) ends that subscription only;
// the shared connection stays up, so the next stream and calls made
// meanwhile do not fail and reconnect.
func TestIntegrationRestreamKeepsConnection(t *testing.T) {
	d := startDaemon(t)
	ctx := context.Background()
	link := dialLink(t, d, "tui-restream")
	a, err := link.CreateSession(ctx, "a", filepath.Join(d.dir, "wa"), "ka")
	if err != nil {
		t.Fatal(err)
	}
	b, err := link.CreateSession(ctx, "b", filepath.Join(d.dir, "wb"), "kb")
	if err != nil {
		t.Fatal(err)
	}
	snapA, err := link.Attach(ctx, a.ID, daemonlink.RoleApprover)
	if err != nil {
		t.Fatal(err)
	}
	ma := &mirror{s: state.New()}
	actx, stopA := context.WithCancel(ctx)
	doneA := make(chan struct{})
	go func() { defer close(doneA); _ = link.Stream(actx, a.ID, snapA.Cursor, ma) }()
	waitFor(t, "stream a connected", func() bool { return ma.with(func(*state.Session) bool { return len(ma.conns) > 0 }) })

	snapB, err := link.Attach(ctx, b.ID, daemonlink.RoleApprover)
	if err != nil {
		t.Fatal(err)
	}
	_ = link.Detach(ctx, a.ID)
	mb := &mirror{s: state.New()}
	bctx, stopB := context.WithCancel(ctx)
	defer stopB()
	go func() { _ = link.Stream(bctx, b.ID, snapB.Cursor, mb) }()
	waitFor(t, "stream b connected", func() bool { return mb.with(func(*state.Session) bool { return len(mb.conns) > 0 }) })
	stopA()
	<-doneA
	for i := 0; i < 5; i++ {
		if err := link.Call(ctx, "session.get", map[string]any{"session_id": b.ID}, nil); err != nil {
			t.Fatalf("a call after the old stream ended: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	mb.with(func(*state.Session) bool {
		for _, c := range mb.conns {
			if c != state.ConnConnected {
				t.Fatalf("stream b saw %v after stream a was cancelled: %v", c, mb.conns)
			}
		}
		return true
	})
}

// TestIntegrationSubscribeAll: the global feed signals lifecycle events of
// any session (HUB-17) and ends when its context ends.
func TestIntegrationSubscribeAll(t *testing.T) {
	d := startDaemon(t)
	ctx := context.Background()
	link := dialLink(t, d, "tui-feed")
	fctx, stop := context.WithCancel(ctx)
	ch, err := link.SubscribeAll(fctx)
	if err != nil {
		t.Fatal(err)
	}
	a, err := link.CreateSession(ctx, "a", filepath.Join(d.dir, "wa"), "ka")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-ch:
		if id != a.ID {
			t.Fatalf("feed signalled %q, want %q", id, a.ID)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no feed event for session.created")
	}
	stop()
	select {
	case _, ok := <-ch:
		for ok {
			_, ok = <-ch
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the feed did not end with its context")
	}
	if err := link.Call(ctx, "session.get", map[string]any{"session_id": a.ID}, nil); err != nil {
		t.Fatalf("the connection did not survive the feed: %v", err)
	}
}
