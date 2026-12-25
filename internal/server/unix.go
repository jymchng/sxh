package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
)

// UnixTransport serves the newline-delimited JSON-RPC protocol on a Unix
// domain socket. Server-pushed notifications (method "event") travel as
// JSON lines in the same framing.
type UnixTransport struct {
	srv     *Server
	path    string
	ln      net.Listener
	wg      sync.WaitGroup
	mu      sync.Mutex
	conns   map[net.Conn]struct{}
	stopped bool

	// Session socket settings (sessionsock.go); zero for the control
	// socket. scope is the session the socket serves; token is the
	// secret the first line must present (runtime.auth); onConn is told
	// when a connection opens (+1) and closes (-1).
	scope  string
	token  string
	onConn func(delta int)
	// bound is the socket file as bound: Stop removes the path only
	// while it is still that file (a session socket reopened at the same
	// path must not lose its file to the old transport's Stop).
	bound os.FileInfo
}

// sessionSocketGrace bounds the graceful stop of a session socket.
const sessionSocketGrace = 2 * time.Second

func NewUnixTransport(srv *Server, path string) *UnixTransport {
	return &UnixTransport{srv: srv, path: path, conns: map[net.Conn]struct{}{}}
}

// ErrSocketInUse reports that another process is serving the socket.
var ErrSocketInUse = errors.New("unix: socket in use by another daemon")

// Start listens on the socket path. An existing path is removed only
// when it is a stale socket nobody answers on (B17): a socket with a
// live listener fails with ErrSocketInUse, and a non-socket file is never
// deleted.
func (t *UnixTransport) Start() error {
	if t.path == "" {
		return fmt.Errorf("unix: socket path is required")
	}
	if err := removeStaleSocket(t.path); err != nil {
		return err
	}
	ln, err := listenPrivate(t.path)
	if err != nil {
		return fmt.Errorf("unix: listen %s: %w", t.path, err)
	}
	t.serve(ln)
	return nil
}

// StartListener serves a listener bound at the transport's path by an
// earlier daemon and inherited across a restart (handover.go): the
// socket file and its queue of pending connections are kept.
func (t *UnixTransport) StartListener(ln net.Listener) error {
	if t.path == "" {
		return fmt.Errorf("unix: socket path is required")
	}
	if ul, ok := ln.(*net.UnixListener); ok {
		ul.SetUnlinkOnClose(false) // the transport removes its path itself
	}
	t.serve(ln)
	return nil
}

func (t *UnixTransport) serve(ln net.Listener) {
	t.mu.Lock()
	t.ln = ln
	t.mu.Unlock()
	t.bound, _ = os.Lstat(t.path)
	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				if t.mu.Lock(); t.stopped {
					t.mu.Unlock()
					return
				}
				t.mu.Unlock()
				t.srv.log.Warn("unix accept error", "err", err)
				return
			}
			t.wg.Add(1)
			go t.serveConn(conn)
		}
	}()
}

// ListenerFile returns a duplicate of the listening socket's descriptor,
// for a successor daemon to inherit (handover.go). The listener stays
// non-blocking whatever is done with the file (dupListener).
func (t *UnixTransport) ListenerFile() (*os.File, error) {
	t.mu.Lock()
	ln := t.ln
	t.mu.Unlock()
	ul, ok := ln.(*net.UnixListener)
	if !ok || ul == nil {
		return nil, fmt.Errorf("unix: %s is not listening", t.path)
	}
	return dupListener(ul, t.path)
}

// removeStaleSocket deletes path when it is a Unix socket without a live
// listener. Missing paths are fine.
func removeStaleSocket(path string) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("unix: stat %s: %w", path, err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("unix: %s exists and is not a socket; refusing to remove it", path)
	}
	if c, err := net.DialTimeout("unix", path, 500*time.Millisecond); err == nil {
		_ = c.Close()
		return fmt.Errorf("%w: %s", ErrSocketInUse, path)
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("unix: remove stale socket: %w", err)
	}
	return nil
}

// Path returns the socket path.
func (t *UnixTransport) Path() string { return t.path }

// Stop closes the listener, terminates connections and removes the socket.
func (t *UnixTransport) Stop(_ context.Context) error {
	return t.stop(t.scope != "", true)
}

// Handoff stops serving without removing the socket file: a successor
// daemon holds the same listening socket (handover.go), so connection
// attempts queue in its backlog instead of being refused. Every
// connection is closed gracefully: its read side closes, the requests
// being served get their answers, and the client sees the connection
// end and resumes on the successor.
func (t *UnixTransport) Handoff(_ context.Context) error {
	return t.stop(true, false)
}

func (t *UnixTransport) stop(graceful, remove bool) error {
	t.mu.Lock()
	already := t.stopped
	t.stopped = true
	ln := t.ln
	t.ln = nil
	conns := make([]net.Conn, 0, len(t.conns))
	for c := range t.conns {
		conns = append(conns, c)
	}
	t.mu.Unlock()
	if already {
		return nil
	}
	if ln != nil {
		if ul, ok := ln.(*net.UnixListener); ok {
			// Closing must never unlink: Stop removes the path below
			// when it is still this socket, Handoff keeps it.
			ul.SetUnlinkOnClose(false)
		}
		_ = ln.Close()
	}
	if graceful {
		// A session socket (and every socket handed over) stops
		// gracefully: the read side closes, so a request being served
		// (an archive sent on this socket) still gets its answer before
		// the connection closes; connections still open after the grace
		// are closed.
		for _, c := range conns {
			if uc, ok := c.(*net.UnixConn); ok {
				_ = uc.CloseRead()
			}
		}
		done := make(chan struct{})
		go func() { t.wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(sessionSocketGrace):
		}
	}
	for _, c := range conns {
		_ = c.Close()
	}
	t.wg.Wait()
	if !remove {
		return nil
	}
	if t.bound != nil {
		if cur, err := os.Lstat(t.path); err != nil || !os.SameFile(cur, t.bound) {
			return nil // already gone, or another socket now
		}
	}
	if err := os.Remove(t.path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (t *UnixTransport) serveConn(conn net.Conn) {
	defer t.wg.Done()
	if t.onConn != nil {
		t.onConn(1)
		defer t.onConn(-1)
	}
	ci := t.srv.newStreamConnInfo(context.Background(), "unix", "unix-"+observabilityRand(), t.srv.auth.AnonymousRole())
	ci.scope = t.scope
	// Judged now, while the client is the process that connected.
	ci.peerPID = peerPID(conn)
	ci.peerVerdict = judgePeer(ci.peerPID)
	ci.peerTTY = peerHasTTY(ci.peerPID)
	defer func() {
		ci.closeConn()
		t.srv.hub.remove(ci)
		t.srv.connGone(ci)
	}()

	t.mu.Lock()
	if t.stopped {
		// Accepted while the transport stops: stop has taken its list of
		// the connections to close and this one is not on it, so nothing
		// would end it and stop would wait for as long as the client
		// keeps it open. The client sees the connection end.
		t.mu.Unlock()
		_ = conn.Close()
		return
	}
	t.conns[conn] = struct{}{}
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		delete(t.conns, conn)
		t.mu.Unlock()
		_ = conn.Close()
	}()

	// Writer goroutine: serialises responses and notifications. It keeps
	// flushing queued responses after the connection starts closing; the
	// socket itself is closed by closeConn once the writer is done (B14).
	done := make(chan struct{})
	ci.bindTransport(func() { _ = conn.Close() }, done)
	go func() {
		defer close(done)
		w := bufio.NewWriter(conn)
		for {
			data, ok := ci.out.next()
			if !ok {
				_ = w.Flush()
				return
			}
			if _, err := w.Write(data); err != nil {
				return
			}
			if err := w.WriteByte('\n'); err != nil {
				return
			}
			if !ci.out.pending() {
				if err := w.Flush(); err != nil {
					return
				}
			}
		}
	}()

	send := func(resp *jsonrpc.Response) bool {
		b, err := jsonrpc.Encode(resp)
		if err != nil {
			return true
		}
		// Responses are never dropped: if one cannot be queued the
		// connection is closed (visible to the client).
		return ci.Send(b, kindResponse)
	}
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 64*1024), maxRequestBytes)
	authed := t.token == ""
	if !authed {
		// A session socket: the first complete line must authenticate
		// within the deadline (Claude Code closes a silent connection
		// after 30 s).
		_ = conn.SetReadDeadline(time.Now().Add(t.srv.firstLineDeadline()))
	}
	for sc.Scan() {
		line := sc.Bytes()
		if !authed {
			resp, ok := t.authenticate(ci, line)
			if !ok {
				// Claude Code drops a blank, unparseable or other line
				// from a connection that did not authenticate and
				// closes it, without an answer.
				t.srv.log.Warn("session socket: dropped a line from a connection that did not authenticate; closing it", "session_id", t.scope)
				break
			}
			authed = true
			_ = conn.SetReadDeadline(time.Time{})
			if !send(resp) {
				break
			}
			continue
		}
		if len(line) == 0 {
			continue
		}
		var raw json.RawMessage
		if err := json.Unmarshal(line, &raw); err != nil {
			if !send(jsonrpc.NewErrorResponse(nil, jsonrpc.ParseError(err.Error()))) {
				break
			}
			continue
		}
		req, rerr := jsonrpc.ParseRequest(raw)
		if rerr != nil {
			if !send(jsonrpc.NewErrorResponse(nil, rerr)) {
				break
			}
			continue
		}
		// Every request runs on its own goroutine, ordered per session
		// (PERF-WIRE-10, dispatch.go): this goroutine only reads.
		if !t.srv.dispatch(ci, req, send) {
			break
		}
	}
	// Drain path: the ordered requests already read get their answers,
	// then closing the outbound queue lets the writer flush and exit;
	// closeConn then closes the socket.
	ci.drainOrdered()
	ci.closeConn()
	<-done
}
