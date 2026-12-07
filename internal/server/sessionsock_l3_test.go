package server_test

// L3 tests of the session sockets (feature session_sockets,
// docs/protocol/transport.md "Session sockets").

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/server"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

func startSocks(t *testing.T, o server.SessionSocketOptions) *daemontest.Daemon {
	t.Helper()
	return daemontest.Start(t, daemontest.Options{SessionSockets: true, SessionSocketOptions: o})
}

func sockDir(d *daemontest.Daemon) string {
	return filepath.Join(d.Dir, "rt", runtimedir.SessionDirName)
}

func mkSession(t *testing.T, d *daemontest.Daemon, c *client.Client, name string) string {
	t.Helper()
	ws := filepath.Join(d.Dir, name)
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := c.SessionCreate(context.Background(), name, ws, "")
	if err != nil {
		t.Fatal(err)
	}
	return s["id"].(string)
}

func attachSock(t *testing.T, c *client.Client, sid, role string) client.SessionSocket {
	t.Helper()
	att, err := c.SessionAttach(context.Background(), sid, role)
	if err != nil {
		t.Fatal(err)
	}
	ss, ok := client.SessionSocketFrom(att)
	if !ok {
		t.Fatalf("no session socket in %v", att)
	}
	return ss
}

func gone(t *testing.T, path string, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s is still there", path)
}

func TestSessionSocketOpensWithFilesAndCapability(t *testing.T) {
	d := startSocks(t, server.SessionSocketOptions{})
	ctx := context.Background()
	c := d.Client(t)
	caps, err := c.Capabilities(ctx)
	if err != nil || !slices.Contains(caps.Features, server.FeatureSessionSockets) {
		t.Fatalf("capabilities: %v %v", caps, err)
	}
	sid := mkSession(t, d, c, "one")
	ss := attachSock(t, c, sid, "controller")
	short := runtimedir.SessionShort(sid)
	if ss.Path != filepath.Join(sockDir(d), short+".sock") || len(ss.Token) != 32 {
		t.Fatalf("socket %+v", ss)
	}
	fi, err := os.Lstat(ss.Path)
	if err != nil || fi.Mode()&os.ModeSocket == 0 || fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket file: %v %v", fi, err)
	}
	if di, err := os.Stat(sockDir(d)); err != nil || di.Mode().Perm() != 0o700 {
		t.Fatalf("socket dir: %v %v", di, err)
	}
	// A second attach returns the same socket.
	if again := attachSock(t, c, sid, "controller"); again != ss {
		t.Fatalf("second attach: %+v", again)
	}
	got, err := c.SessionGet(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := c.Do(ctx, "session.get", map[string]any{"session_id": sid}, &raw); err != nil || raw["socket_path"] != ss.Path {
		t.Fatalf("session.get socket_path: %v %v (%v)", raw["socket_path"], err, got.ID)
	}
	// Registry and key file (Claude Code's ~/.claude/sessions/<pid>.json
	// and <pid>.<sha256>.key).
	reg := filepath.Join(d.Dir, "sessions", short+".json")
	rb, err := os.ReadFile(reg)
	if err != nil {
		t.Fatal(err)
	}
	var rec map[string]any
	if err := json.Unmarshal(rb, &rec); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"pid", "session_id", "cwd", "started_at", "version", "kind", "socket_path", "name", "status", "updated_at"} {
		if _, ok := rec[k]; !ok {
			t.Errorf("registry lacks %s: %s", k, rb)
		}
	}
	if rec["session_id"] != sid || rec["socket_path"] != ss.Path || rec["status"] != "idle" {
		t.Fatalf("registry: %s", rb)
	}
	// STORE-15: the same facts under the keys of Claude Code's file.
	for _, k := range []string{"sessionId", "startedAt", "updatedAt", "statusUpdatedAt", "messagingSocketPath", "entrypoint", "nameSource"} {
		if _, ok := rec[k]; !ok {
			t.Errorf("registry lacks Claude Code's %s: %s", k, rb)
		}
	}
	if rec["sessionId"] != sid || rec["messagingSocketPath"] != ss.Path || rec["startedAt"] != rec["started_at"] ||
		rec["nameSource"] != "derived" || rec["entrypoint"] != "daemon" {
		t.Fatalf("registry, Claude Code's keys: %s", rb)
	}
	keys, _ := filepath.Glob(filepath.Join(d.Dir, "sessions", short+".*.key"))
	if len(keys) != 1 {
		t.Fatalf("key files: %v", keys)
	}
	if ki, err := os.Stat(keys[0]); err != nil || ki.Mode().Perm() != 0o600 || len(filepath.Base(keys[0])) != len(short)+1+64+4 {
		t.Fatalf("key file %s: %v %v", keys[0], ki, err)
	}
	kb, _ := os.ReadFile(keys[0])
	if !strings.Contains(string(kb), ss.Token) {
		t.Fatal("the key file does not hold the token")
	}

	// The session's own traffic works on its socket, mutations included.
	sc, err := client.DialSession(ctx, ss, client.Options{ClientID: c.ClientID()})
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	if _, err := sc.SessionAttach(ctx, sid, "controller"); err != nil {
		t.Fatal(err)
	}
	d.Fake().SetSteps(fake.TextStep{Chunks: []string{"hi"}})
	stream, err := sc.Subscribe(ctx, sid, 0, 256)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sc.TurnSubmit(ctx, sid, "hello", ""); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(10 * time.Second)
	for done := false; !done; {
		select {
		case env := <-stream.C:
			done = env.Type == "turn.completed"
		case <-deadline:
			t.Fatal("turn.completed did not arrive on the session socket")
		}
	}
}

// rawConn opens a raw connection to a socket.
func rawConn(t *testing.T, path string) (net.Conn, *bufio.Reader) {
	t.Helper()
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn, bufio.NewReader(conn)
}

// closedWithoutAnswer asserts the daemon closes the connection and
// sends nothing.
func closedWithoutAnswer(t *testing.T, conn net.Conn, r *bufio.Reader, what string) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	line, err := r.ReadString('\n')
	if err == nil || line != "" {
		t.Fatalf("%s: got %q, %v; want a close without an answer", what, line, err)
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		t.Fatalf("%s: the connection stayed open", what)
	}
}

func TestSessionSocketRequiresAuthFirst(t *testing.T) {
	d := startSocks(t, server.SessionSocketOptions{FirstLine: 300 * time.Millisecond})
	c := d.Client(t)
	sid := mkSession(t, d, c, "auth")
	ss := attachSock(t, c, sid, "controller")

	for name, line := range map[string]string{
		"blank line":      "\n",
		"unparseable":     "{nope\n",
		"other method":    `{"jsonrpc":"2.0","id":1,"method":"session.get","params":{"session_id":"` + sid + `"}}` + "\n",
		"bad token":       `{"jsonrpc":"2.0","id":1,"method":"runtime.auth","params":{"token":"0000"}}` + "\n",
		"auth as notice":  `{"jsonrpc":"2.0","method":"runtime.auth","params":{"token":"` + ss.Token + `"}}` + "\n",
		"health 1st line": `{"jsonrpc":"2.0","id":1,"method":"runtime.health"}` + "\n",
	} {
		conn, r := rawConn(t, ss.Path)
		if _, err := conn.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
		closedWithoutAnswer(t, conn, r, name)
	}
	// A silent connection is closed after the first-line deadline.
	conn, r := rawConn(t, ss.Path)
	closedWithoutAnswer(t, conn, r, "silent")

	// The right token: answered, then the connection serves the session.
	conn, r = rawConn(t, ss.Path)
	_, _ = conn.Write([]byte(`{"jsonrpc":"2.0","id":1,"method":"runtime.auth","params":{"token":"` + ss.Token + `"}}` + "\n"))
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	line, err := r.ReadString('\n')
	if err != nil || !strings.Contains(line, `"role":"admin"`) || !strings.Contains(line, sid) {
		t.Fatalf("auth answer: %q %v", line, err)
	}
	time.Sleep(400 * time.Millisecond) // past the first-line deadline: still open
	_, _ = conn.Write([]byte(`{"jsonrpc":"2.0","id":2,"method":"runtime.health"}` + "\n"))
	if line, err := r.ReadString('\n'); err != nil || !strings.Contains(line, `"id":2`) {
		t.Fatalf("after auth: %q %v", line, err)
	}
}

func TestSessionSocketServesOnlyItsSession(t *testing.T) {
	d := startSocks(t, server.SessionSocketOptions{})
	ctx := context.Background()
	c := d.Client(t)
	a, b := mkSession(t, d, c, "a"), mkSession(t, d, c, "b")
	ssA := attachSock(t, c, a, "admin")
	attachSock(t, c, b, "admin")
	sc, err := client.DialSession(ctx, ssA, client.Options{ClientID: c.ClientID()})
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	if _, err := sc.SessionAttach(ctx, a, "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := sc.SessionGet(ctx, a); err != nil {
		t.Fatalf("own session: %v", err)
	}
	refused := func(method string, params map[string]any) {
		t.Helper()
		err := sc.Do(ctx, method, params, nil)
		var re *client.RPCError
		if !errors.As(err, &re) || re.Code != -32000 || !strings.Contains(err.Error(), "serves session "+a+" only") {
			t.Fatalf("%s %v: %v", method, params, err)
		}
	}
	refused("session.get", map[string]any{"session_id": b})
	refused("events.subscribe", map[string]any{"session_id": b})
	refused("events.replay", map[string]any{"session_id": b})
	refused("conversation.history", map[string]any{"session_id": b})
	refused("turn.submit", map[string]any{"session_id": b, "input": "x"})
	refused("session.attach", map[string]any{"session_id": b, "role": "admin"})
	refused("session.list", map[string]any{})
	refused("session.overview", map[string]any{})
	refused("events.subscribe_all", map[string]any{})
	refused("session.delete", map[string]any{"session_id": a})
	refused("permission.list", map[string]any{})
	refused("worker.list", map[string]any{})
	refused("session.get", map[string]any{"session_id": a, "parent_session_id": b})

	// A turn of session B named by id only is refused too.
	d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	tb, err := c.TurnSubmit(ctx, b, "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	refused("turn.get", map[string]any{"turn_id": tb["id"]})
	refused("turn.cancel", map[string]any{"turn_id": tb["id"]})

	// Session sockets of other sessions are not reachable with A's token.
	conn, r := rawConn(t, attachSock(t, c, b, "admin").Path)
	_, _ = conn.Write([]byte(`{"jsonrpc":"2.0","id":1,"method":"runtime.auth","params":{"token":"` + ssA.Token + `"}}` + "\n"))
	closedWithoutAnswer(t, conn, r, "A's token on B's socket")
}

func TestSessionSocketClosedOnArchiveDeleteIdleAndStop(t *testing.T) {
	d := startSocks(t, server.SessionSocketOptions{Idle: 300 * time.Millisecond, Check: 50 * time.Millisecond})
	ctx := context.Background()
	c := d.Client(t)
	reg := func(sid string) string {
		return filepath.Join(d.Dir, "sessions", runtimedir.SessionShort(sid)+".json")
	}

	// Archive (a session must be archived before it is deleted): the socket, its registry and key files go; connections close.
	a := mkSession(t, d, c, "arch")
	ssA := attachSock(t, c, a, "admin")
	sc, err := client.DialSession(ctx, ssA, client.Options{ClientID: c.ClientID()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.SessionArchive(ctx, a, "other"); err != nil {
		t.Fatal(err)
	}
	gone(t, ssA.Path, 2*time.Second)
	gone(t, reg(a), 2*time.Second)
	select {
	case <-sc.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("a connection to an archived session's socket stayed open")
	}
	if keys, _ := filepath.Glob(filepath.Join(d.Dir, "sessions", "*.key")); len(keys) != 0 {
		t.Fatalf("key files left: %v", keys)
	}
	// An archived session gets no socket.
	if att, err := c.SessionAttach(ctx, a, "observer"); err == nil {
		if _, ok := client.SessionSocketFrom(att); ok {
			t.Fatal("an archived session got a socket")
		}
	}

	// Idle: nobody connected for the idle timeout. A connection keeps it.
	i := mkSession(t, d, c, "idle")
	ssI := attachSock(t, c, i, "admin")
	held, err := client.DialSession(ctx, ssI, client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(600 * time.Millisecond)
	if _, err := os.Lstat(ssI.Path); err != nil {
		t.Fatal("a socket with a connection was closed as idle")
	}
	held.Close()
	gone(t, ssI.Path, 3*time.Second)
	// Attaching again reopens it.
	ssI2 := attachSock(t, c, i, "admin")
	if _, err := os.Lstat(ssI2.Path); err != nil {
		t.Fatal("not reopened")
	}

	// Daemon stop removes every socket and the folder.
	d.Stop()
	gone(t, ssI2.Path, time.Second)
	gone(t, sockDir(d), time.Second)
	gone(t, reg(i), time.Second)
}

func TestSessionSocketMovedAsideAndReaped(t *testing.T) {
	d := startSocks(t, server.SessionSocketOptions{})
	c := d.Client(t)
	sid := mkSession(t, d, c, "aside")
	short := runtimedir.SessionShort(sid)
	main := filepath.Join(sockDir(d), short+".sock")

	// A live socket holds the session's name: the daemon moves aside.
	ln, err := net.Listen("unix", main)
	if err != nil {
		t.Fatal(err)
	}
	ss := attachSock(t, c, sid, "admin")
	base := filepath.Base(ss.Path)
	if !strings.HasPrefix(base, short+"-") || len(base) != len(short)+1+8+len(".sock") {
		t.Fatalf("moved-aside name: %s", ss.Path)
	}
	if _, err := os.Lstat(main); err != nil {
		t.Fatal("the live socket of someone else was removed")
	}
	ln.Close()

	// A dead socket left by a crash is reaped at the next start, and the
	// session gets its own name again.
	d.Stop()
	dead, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(sockDir(d), "deadbeef.sock"), Net: "unix"})
	if err != nil {
		if err := os.MkdirAll(sockDir(d), 0o700); err != nil {
			t.Fatal(err)
		}
		dead, err = net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(sockDir(d), "deadbeef.sock"), Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
	}
	dead.SetUnlinkOnClose(false)
	dead.Close()
	stale := filepath.Join(d.Dir, "sessions", "deadbeef.json")
	_ = os.MkdirAll(filepath.Dir(stale), 0o700)
	if err := os.WriteFile(stale, []byte(`{"socket_path":"`+filepath.Join(sockDir(d), "deadbeef.sock")+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	d.Restart(t)
	gone(t, filepath.Join(sockDir(d), "deadbeef.sock"), time.Second)
	gone(t, stale, time.Second)
	c2 := d.Client(t)
	if ss2 := attachSock(t, c2, sid, "admin"); ss2.Path != main {
		t.Fatalf("after restart: %s", ss2.Path)
	}
}

func TestSessionSocketsOffWithoutOption(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	c := d.Client(t)
	caps, err := c.Capabilities(ctx)
	if err != nil || slices.Contains(caps.Features, server.FeatureSessionSockets) {
		t.Fatalf("features: %v %v", caps, err)
	}
	sid := mkSession(t, d, c, "off")
	att, err := c.SessionAttach(ctx, sid, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := client.SessionSocketFrom(att); ok {
		t.Fatal("a socket without session sockets")
	}
}

// Archiving a session over its own socket answers, then the socket goes.
func TestSessionSocketArchiveOverItself(t *testing.T) {
	d := startSocks(t, server.SessionSocketOptions{})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c := d.Client(t)
	sid := mkSession(t, d, c, "self")
	ss := attachSock(t, c, sid, "admin")
	sc, err := client.DialSession(ctx, ss, client.Options{ClientID: c.ClientID()})
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	if _, err := sc.SessionAttach(ctx, sid, "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := sc.SessionArchive(ctx, sid, "other"); err != nil {
		t.Fatalf("archive over the session socket: %v", err)
	}
	gone(t, ss.Path, 3*time.Second)
}
