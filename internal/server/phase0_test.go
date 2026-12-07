package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// The route contract: every registered method has an authorization spec,
// session-scoped mutations resolve their session, and the core table is
// exactly as documented in docs/protocol.md.
func TestRouteContract(t *testing.T) {
	d := newTestDaemon(t)
	names := d.Srv.Registry().Names()
	if len(names) == 0 {
		t.Fatal("no routes")
	}
	for _, m := range names {
		spec, ok := d.Srv.Spec(m)
		if !ok {
			t.Fatalf("%s has no RouteSpec", m)
		}
		if spec.Role.Level() == 0 && spec.Role != attachment.Observer {
			t.Fatalf("%s has an invalid role %q", m, spec.Role)
		}
		if spec.Role != attachment.Observer && spec.Session == nil && !spec.NoAttachment {
			t.Fatalf("%s requires %s without resolving a session", m, spec.Role)
		}
	}
	type want struct {
		role, transport attachment.Role
		noAttach        bool
	}
	obs, ctl, apr, adm := attachment.Observer, attachment.Controller, attachment.Approver, attachment.Admin
	core := map[string]want{
		methods.RuntimeAuth: {role: obs}, methods.RuntimeHealth: {role: obs}, methods.RuntimeStatus: {role: obs},
		methods.RuntimeCapabilities: {role: obs}, methods.RuntimeShutdown: {role: obs, transport: adm},
		methods.SessionCreate: {role: obs, transport: ctl}, methods.SessionList: {role: obs}, methods.SessionGet: {role: obs},
		methods.SessionUpdate: {role: ctl}, methods.SessionConfigure: {role: ctl},
		methods.SessionArchive: {role: adm}, methods.SessionDelete: {role: adm},
		methods.SessionAttach: {role: obs, noAttach: true}, methods.SessionDetach: {role: obs, noAttach: true},
		methods.TurnSubmit: {role: ctl}, methods.TurnCancel: {role: ctl}, methods.TurnGet: {role: obs}, methods.TurnList: {role: obs},
		methods.TurnQueueList: {role: obs}, methods.TurnQueueRemove: {role: ctl},
		methods.ConversationList: {role: obs}, methods.ConversationGet: {role: obs}, methods.ConversationHistory: {role: obs},
		methods.EventsSubscribe: {role: obs}, methods.EventsUnsubscribe: {role: obs}, methods.EventsReplay: {role: obs}, methods.EventsLatest: {role: obs},
		methods.PermissionList: {role: obs}, methods.PermissionGet: {role: obs},
		methods.PermissionApprove: {role: apr}, methods.PermissionDeny: {role: apr},
		methods.WorkerList: {role: obs}, methods.WorkerGet: {role: obs}, methods.WorkerCancel: {role: ctl},
		methods.ToolsList: {role: obs}, methods.ToolsGet: {role: obs},
	}
	for m, w := range core {
		spec, ok := d.Srv.Spec(m)
		if !ok {
			t.Fatalf("core method %s not registered", m)
		}
		tr := spec.Transport
		if tr == "" {
			tr = obs
		}
		wt := w.transport
		if wt == "" {
			wt = obs
		}
		if spec.Role != w.role || tr != wt || spec.NoAttachment != w.noAttach {
			t.Fatalf("%s spec = role %s transport %s noAttach %v; want %+v", m, spec.Role, tr, spec.NoAttachment, w)
		}
	}
}

func TestRegisterRoutesRejectsDuplicates(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("duplicate module name must panic")
		}
	}()
	RegisterRoutes("core", coreRoutes)
}

// worker.cancel used to bypass attachment authorization.
func TestWorkerCancelRequiresControllerAttachment(t *testing.T) {
	d := newTestDaemon(t)
	ctx := context.Background()
	sock := filepath.Join(d.Dir, "wc.sock")
	ut := NewUnixTransport(d.Srv, sock)
	if err := ut.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ut.Stop(context.Background()) })
	f, _ := d.App.Providers().Get("fake")
	fk := f.(*fake.Fake)
	fk.SetSteps(fake.ScriptStep{Text: []string{"hold"}, Hold: "wc"})

	owner, err := client.DialUnix(ctx, sock, client.Options{ClientID: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	sess, err := owner.SessionCreate(ctx, "wc", filepath.Join(d.Dir, "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	sid := sess["id"].(string)
	if _, err := owner.SessionAttach(ctx, sid, "controller"); err != nil {
		t.Fatal(err)
	}
	tr, err := owner.TurnSubmit(ctx, sid, "go", "")
	if err != nil {
		t.Fatal(err)
	}
	turnID := tr["id"].(string)
	hctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := fk.WaitHeld(hctx, "wc"); err != nil {
		t.Fatal(err)
	}

	stranger, err := client.DialUnix(ctx, sock, client.Options{ClientID: "stranger"})
	if err != nil {
		t.Fatal(err)
	}
	defer stranger.Close()
	err = stranger.Do(ctx, methods.WorkerCancel, map[string]any{"execution_id": turnID}, nil)
	if err == nil || !strings.Contains(err.Error(), "not attached") {
		t.Fatalf("unattached worker.cancel must be unauthorized: %v", err)
	}
	if _, err := stranger.SessionAttach(ctx, sid, "observer"); err != nil {
		t.Fatal(err)
	}
	err = stranger.Do(ctx, methods.WorkerCancel, map[string]any{"execution_id": turnID}, nil)
	if err == nil || !strings.Contains(err.Error(), "controller role required") {
		t.Fatalf("observer worker.cancel must be denied: %v", err)
	}
	var res map[string]any
	if err := owner.Do(ctx, methods.WorkerCancel, map[string]any{"execution_id": turnID}, &res); err != nil || res["cancelled"] != true {
		t.Fatalf("controller worker.cancel: %v %v", err, res)
	}
	fk.ReleaseAll()
}

// session.configure and the turn queue over the protocol with the SDK
// helpers.
func TestConfigureAndQueueOverProtocol(t *testing.T) {
	d := newTestDaemon(t)
	ctx := context.Background()
	sock := filepath.Join(d.Dir, "q.sock")
	ut := NewUnixTransport(d.Srv, sock)
	if err := ut.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ut.Stop(context.Background()) })
	f, _ := d.App.Providers().Get("fake")
	fk := f.(*fake.Fake)
	fk.SetSteps(fake.ScriptStep{Text: []string{"hold"}, Hold: "q"}, fake.TextStep{Chunks: []string{"second"}})

	c, err := client.DialUnix(ctx, sock, client.Options{ClientID: "ctl"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	created, err := c.SessionCreate(ctx, "q", filepath.Join(d.Dir, "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	sid := created["id"].(string)
	if _, err := c.SessionAttach(ctx, sid, "controller"); err != nil {
		t.Fatal(err)
	}
	sess, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{Effort: client.String("low"), Model: client.String("m-x")})
	if err != nil || sess.Config["effort"] != "low" || sess.Config["model"] != "m-x" || sess.Kind != "primary" {
		t.Fatalf("configure: %v %+v", err, sess)
	}
	if _, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{Effort: client.String("absurd")}); err == nil || !strings.Contains(err.Error(), "effort") {
		t.Fatalf("invalid effort must be rejected: %v", err)
	}
	first, err := c.TurnSubmitWith(ctx, sid, "one", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := fk.WaitHeld(hctx, "q"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.TurnSubmitWith(ctx, sid, "busy", client.SubmitOptions{}); !client.IsConflict(err) {
		t.Fatalf("busy submit must conflict: %v", err)
	}
	queued, err := c.TurnSubmitWith(ctx, sid, "two", client.SubmitOptions{Queue: true})
	if err != nil || queued.Status != "QUEUED" || queued.Source != "user" {
		t.Fatalf("queued submit: %v %+v", err, queued)
	}
	extra, err := c.TurnSubmitWith(ctx, sid, "three", client.SubmitOptions{Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	list, err := c.TurnQueueList(ctx, sid)
	if err != nil || len(list) != 2 || list[0].ID != queued.ID {
		t.Fatalf("queue list: %v %+v", err, list)
	}
	removed, err := c.TurnQueueRemove(ctx, "", extra.ID)
	if err != nil || removed.Status != "CANCELLED" {
		t.Fatalf("queue remove: %v %+v", err, removed)
	}
	subs, err := c.SessionList(ctx, client.SessionListOptions{Kind: "primary", WorkspacePath: filepath.Join(d.Dir, "ws")})
	if err != nil || len(subs) != 1 {
		t.Fatalf("filtered list: %v %+v", err, subs)
	}
	fk.Release("q")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var tr map[string]any
		if err := c.Do(ctx, methods.TurnGet, map[string]any{"session_id": sid, "turn_id": queued.ID}, &tr); err == nil && tr["status"] == "COMPLETED" {
			_ = first
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("queued turn never completed")
}

// B10: the replay cursor is the last returned sequence even when the
// limit cuts the page short.
func TestReplayCursorPagesWithoutLoops(t *testing.T) {
	d := newTestDaemon(t)
	ctx := context.Background()
	sess, err := d.App.SessionCreate(ctx, "b10", filepath.Join(d.Dir, "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if err := d.App.Events().Durable(ctx, sess.ID, "test.filler", map[string]any{"i": i}); err != nil {
			t.Fatal(err)
		}
	}
	latest, _, _ := d.App.EventsLatest(ctx, sess.ID)
	var seen []int64
	cursor := int64(0)
	for guard := 0; guard < 20; guard++ {
		page, next, rerr := d.Srv.replayPage(ctx, sess.ID, cursor, 2)
		if rerr != nil {
			t.Fatal(rerr)
		}
		if len(page) == 0 {
			if next != cursor {
				t.Fatalf("empty page moved the cursor: %d -> %d", cursor, next)
			}
			break
		}
		if next != page[len(page)-1].Envelope.Sequence {
			t.Fatalf("cursor %d != last returned %d", next, page[len(page)-1].Envelope.Sequence)
		}
		for _, f := range page {
			seen = append(seen, f.Envelope.Sequence)
		}
		cursor = next
	}
	if int64(len(seen)) != latest || seen[len(seen)-1] != latest {
		t.Fatalf("paged %v, latest %d", seen, latest)
	}
}

// B13: a live gap is backfilled from the store.
func TestBackfillClosesGapFromStore(t *testing.T) {
	d := newTestDaemon(t)
	ctx := context.Background()
	sess, _ := d.App.SessionCreate(ctx, "b13", filepath.Join(d.Dir, "ws"), "")
	for i := 0; i < 6; i++ {
		_ = d.App.Events().Durable(ctx, sess.ID, "test.filler", map[string]any{"i": i})
	}
	var got []int64
	last := int64(0)
	ok := d.Srv.backfill(ctx, sess.ID, 1, 6, func(e events.Envelope) bool {
		got = append(got, e.Sequence)
		return true
	}, &last)
	if !ok || last != 5 || len(got) != 4 || got[0] != 2 || got[3] != 5 {
		t.Fatalf("backfill ok=%v last=%d got=%v", ok, last, got)
	}
}

// rawUnix is a line-oriented raw protocol connection (no SDK buffering).
type rawUnix struct {
	conn net.Conn
	rd   *bufio.Reader
}

func dialRaw(t *testing.T, sock string) *rawUnix {
	t.Helper()
	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return &rawUnix{conn: c, rd: bufio.NewReaderSize(c, 1<<20)}
}

func (r *rawUnix) send(t *testing.T, id int, method string, params any) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if _, err := r.conn.Write(append(b, '\n')); err != nil {
		t.Fatal(err)
	}
}

// B13 + B14 end to end: a subscriber that does not read while many large
// durable events are published (so the bus subscription overflows)
// still receives every durable event, contiguously, once it reads.
func TestSlowSubscriberReceivesContiguousDurableStream(t *testing.T) {
	d := newTestDaemon(t)
	ctx := context.Background()
	sock := filepath.Join(d.Dir, "slow.sock")
	ut := NewUnixTransport(d.Srv, sock)
	if err := ut.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ut.Stop(context.Background()) })
	sess, _ := d.App.SessionCreate(ctx, "slow", filepath.Join(d.Dir, "ws"), "")

	r := dialRaw(t, sock)
	r.send(t, 1, methods.EventsSubscribe, map[string]any{"session_id": sess.ID, "cursor": 0, "buffer": 1})
	big := strings.Repeat("x", 4096)
	const n = 600
	for i := 0; i < n; i++ {
		if err := d.App.Events().Durable(ctx, sess.ID, "test.big", map[string]any{"i": i, "pad": big}); err != nil {
			t.Fatal(err)
		}
	}
	latest, _, _ := d.App.EventsLatest(ctx, sess.ID)
	_ = r.conn.SetReadDeadline(time.Now().Add(20 * time.Second))
	last := int64(0)
	for last < latest {
		line, err := r.rd.ReadBytes('\n')
		if err != nil {
			t.Fatalf("read after seq %d of %d: %v", last, latest, err)
		}
		var msg struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		_ = json.Unmarshal(line, &msg)
		switch msg.Method {
		case methods.NotifyEventsGap, methods.NotifyEventsClosed:
			t.Fatalf("subscription ended (%s) though the store had every event: %s", msg.Method, msg.Params)
		case methods.NotifyEvent:
			var fr struct {
				Kind     string `json:"kind"`
				Envelope struct {
					Sequence int64 `json:"sequence"`
				} `json:"envelope"`
			}
			_ = json.Unmarshal(msg.Params, &fr)
			if fr.Kind != "durable" {
				continue
			}
			if fr.Envelope.Sequence != last+1 {
				t.Fatalf("non-contiguous durable delivery: got %d after %d", fr.Envelope.Sequence, last)
			}
			last = fr.Envelope.Sequence
		}
	}
}

// B14: a subscriber that never reads is disconnected after the stall
// timeout (visible close, not a silent stop), and the server drops it.
func TestStalledConnectionIsClosed(t *testing.T) {
	d := newTestDaemon(t)
	d.Srv.SetStallTimeout(200 * time.Millisecond)
	ctx := context.Background()
	sock := filepath.Join(d.Dir, "stall.sock")
	ut := NewUnixTransport(d.Srv, sock)
	if err := ut.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ut.Stop(context.Background()) })
	sess, _ := d.App.SessionCreate(ctx, "stall", filepath.Join(d.Dir, "ws"), "")
	r := dialRaw(t, sock)
	r.send(t, 1, methods.EventsSubscribe, map[string]any{"session_id": sess.ID, "cursor": 0})
	waitConns := func(n int) {
		deadline := time.Now().Add(5 * time.Second)
		for d.Srv.Hub().Connections() != n && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
	}
	waitConns(1)
	// Publish far more than the connection queue (256 frames) plus the
	// kernel socket buffers can hold, then stop so the dispatcher can
	// deliver it; the pump then stalls on the non-reading client and the
	// server must disconnect it.
	big := strings.Repeat("y", 16384)
	for i := 0; i < 700; i++ {
		_ = d.App.Events().Durable(ctx, sess.ID, "test.big", map[string]any{"i": i, "pad": big})
	}
	deadline := time.Now().Add(20 * time.Second)
	for d.Srv.Hub().Connections() > 0 {
		if time.Now().After(deadline) {
			t.Fatal("stalled connection was never closed by the server")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The client observes the close (EOF after the frames already
	// written), never a silent hang.
	_ = r.conn.SetReadDeadline(time.Now().Add(20 * time.Second))
	buf := make([]byte, 1<<20)
	for {
		_, err := r.conn.Read(buf)
		if err == nil {
			continue
		}
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			t.Fatal("stalled connection was never closed by the server")
		}
		break // EOF / reset: closed by the server
	}
}

// B17: Start never unlinks a live daemon's socket or a regular file;
// it does replace a stale socket.
func TestUnixStartSocketSafety(t *testing.T) {
	d := newTestDaemon(t)
	sock := filepath.Join(d.Dir, "live.sock")
	first := NewUnixTransport(d.Srv, sock)
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	second := NewUnixTransport(d.Srv, sock)
	if err := second.Start(); !errors.Is(err, ErrSocketInUse) {
		t.Fatalf("second Start on a live socket: %v", err)
	}
	// The live daemon is still reachable.
	c, err := client.DialUnix(context.Background(), sock, client.Options{})
	if err != nil {
		t.Fatalf("live socket was unlinked: %v", err)
	}
	c.Close()
	_ = first.Stop(context.Background())

	// Regular file: refused, not deleted.
	file := filepath.Join(d.Dir, "notasocket")
	if err := os.WriteFile(file, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := NewUnixTransport(d.Srv, file).Start(); err == nil {
		t.Fatal("Start must refuse a non-socket path")
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != "keep" {
		t.Fatal("non-socket file was touched")
	}

	// Stale socket (listener gone, file left behind): replaced.
	stale := filepath.Join(d.Dir, "stale.sock")
	ln, err := net.Listen("unix", stale)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = ln.Close()
	if _, err := os.Lstat(stale); err != nil {
		t.Fatalf("stale socket fixture missing: %v", err)
	}
	ut := NewUnixTransport(d.Srv, stale)
	if err := ut.Start(); err != nil {
		t.Fatalf("stale socket not replaced: %v", err)
	}
	_ = ut.Stop(context.Background())
}

// Under token auth, an anonymous (observer) connection cannot create
// sessions (transport gate).
func TestSessionCreateRequiresControllerTransport(t *testing.T) {
	_, srv, _ := authDaemon(t)
	ci := srv.newConnInfo(context.Background(), "test", "anon", srv.auth.AnonymousRole(), 4)
	defer ci.closeConn()
	params, _ := json.Marshal(map[string]any{"name": "x", "workspace_path": t.TempDir()})
	resp := srv.Handle(withConn(context.Background(), ci), ci, &jsonrpc.Request{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: methods.SessionCreate, Params: params})
	if resp == nil || resp.Error == nil || !strings.Contains(resp.Error.Data.(string), "controller role required") {
		t.Fatalf("anonymous session.create must be unauthorized: %+v", resp)
	}
	ci.SetRole(attachment.Admin)
	resp = srv.Handle(withConn(context.Background(), ci), ci, &jsonrpc.Request{JSONRPC: "2.0", ID: json.RawMessage(`2`), Method: methods.SessionCreate, Params: params})
	if resp == nil || resp.Error != nil {
		t.Fatalf("admin session.create: %+v", resp)
	}
}

// A connection accepted while the transport stops is closed at once.
// Stop closes the connections it finds and waits for every one to end:
// one it did not find was served for as long as its client kept it open,
// and Stop never returned (seen on macOS, where a client dialled again
// while its daemon stopped: the test binary ran into its 10 minutes).
func TestUnixConnAcceptedWhileStoppingIsClosed(t *testing.T) {
	d := newTestDaemon(t)
	ut := NewUnixTransport(d.Srv, filepath.Join(d.Dir, "late.sock"))
	if err := ut.Start(); err != nil {
		t.Fatal(err)
	}
	if err := ut.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The accept loop's hand-over of a connection, after Stop's list.
	srvSide, cliSide := net.Pipe()
	defer cliSide.Close()
	done := make(chan struct{})
	ut.wg.Add(1)
	go func() { ut.serveConn(srvSide); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a connection accepted after Stop is still served")
	}
	_ = cliSide.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := cliSide.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("the client's read: %v, want EOF", err)
	}
}
