package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// unixTransport serves the newline-delimited JSON-RPC protocol on a Unix
// domain socket. Server-pushed notifications (method "event") travel as
// JSON lines in the same framing.
// UnixTransport serves the newline-delimited JSON-RPC protocol.
type UnixTransport struct {
	srv     *Server
	path    string
	ln      net.Listener
	wg      sync.WaitGroup
	mu      sync.Mutex
	conns   map[net.Conn]struct{}
	stopped bool
}

func NewUnixTransport(srv *Server, path string) *UnixTransport {
	return &UnixTransport{srv: srv, path: path, conns: map[net.Conn]struct{}{}}
}

// Start removes a stale socket and listens.
func (t *UnixTransport) Start() error {
	if t.path == "" {
		return fmt.Errorf("unix: socket path is required")
	}
	if err := os.Remove(t.path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("unix: remove stale socket: %w", err)
	}
	ln, err := net.Listen("unix", t.path)
	if err != nil {
		return fmt.Errorf("unix: listen %s: %w", t.path, err)
	}
	t.ln = ln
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
	return nil
}

// Path returns the socket path.
func (t *UnixTransport) Path() string { return t.path }

// Stop closes the listener, terminates connections and removes the socket.
func (t *UnixTransport) Stop(_ context.Context) error {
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
		_ = ln.Close()
	}
	for _, c := range conns {
		_ = c.Close()
	}
	t.wg.Wait()
	if err := os.Remove(t.path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (t *UnixTransport) serveConn(conn net.Conn) {
	defer t.wg.Done()
	ci := t.srv.newConnInfo(context.Background(), "unix", "unix-"+observabilityRand(), t.srv.auth.AnonymousRole(), 256)
	defer func() {
		ci.closeConn()
		t.srv.hub.remove(ci)
	}()

	t.mu.Lock()
	t.conns[conn] = struct{}{}
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		delete(t.conns, conn)
		t.mu.Unlock()
		_ = conn.Close()
	}()

	// Writer goroutine: serialises notifications and responses.
	writeCh := ci.out.ch
	done := make(chan struct{})
	go func() {
		defer close(done)
		w := bufio.NewWriter(conn)
		for msg := range writeCh {
			if _, err := w.Write(append(msg.data, '\n')); err != nil {
				return
			}
			if err := w.Flush(); err != nil {
				return
			}
		}
	}()

	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 64*1024), maxRequestBytes)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var raw json.RawMessage
		if err := json.Unmarshal(line, &raw); err != nil {
			resp := jsonrpc.NewErrorResponse(nil, jsonrpc.ParseError(err.Error()))
			if b, err := jsonrpc.Encode(resp); err == nil {
				ci.Send(b, "durable") // responses are never dropped
			}
			continue
		}
		req, rerr := jsonrpc.ParseRequest(raw)
		if rerr != nil {
			resp := jsonrpc.NewErrorResponse(nil, rerr)
			if b, err := jsonrpc.Encode(resp); err == nil {
				ci.Send(b, "durable")
			}
			continue
		}
		// Handle with a per-request timeout; heavy calls (turn submit)
		// return quickly, long work is asynchronous by design.
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		resp := t.srv.Handle(withConn(ctx, ci), ci, req)
		cancel()
		if resp != nil {
			if b, err := jsonrpc.Encode(resp); err == nil {
				ci.Send(b, "durable")
			}
		}
	}
	// Drain path: closing the outbound queue ends the writer goroutine.
	ci.closeConn()
	<-done
}

var _ = methods.ProtocolVersion
