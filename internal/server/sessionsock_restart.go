package server

// Session sockets across daemon restarts (docs/protocol/transport.md
// "Session sockets across restarts"; docs/cc-parity/session-sockets.md).
//
// Claude Code serves each session's sockets from that session's own
// process, so they outlive a restart of its daemon. sxh sessions live in
// the daemon, so the daemon keeps their sockets alive itself:
//
//   - a planned restart (SIGHUP, runtime.restart, `sxh daemon restart`)
//     hands every listening socket to the next daemon process by
//     descriptor inheritance (handover.go): the socket file never
//     disappears and connection attempts wait in the socket's queue
//     until the successor accepts them (Freeze, Handoff, adopt);
//   - after a crash the next daemon binds the socket of every session
//     that is still open again, at the same path with the same token,
//     read from the session's key file (rebind).
//
// The connections themselves end at the restart (their state lives in
// the old process); clients reconnect to the same path with the same
// token and resume their event stream from the last sequence they saw.

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
)

// HandoverSocket is a session socket on its way to a successor daemon:
// File is a duplicate of the listening descriptor.
type HandoverSocket struct {
	SessionID, Path, Token string
	StartedAt              time.Time
	File                   *os.File
}

// owned reports whether p is the path of a socket this daemon serves.
// Called with ss.mu held.
func (ss *SessionSockets) owned(p string) bool {
	for _, so := range ss.socks {
		if so.path == p {
			return true
		}
	}
	return false
}

// adopt serves the session sockets an earlier daemon handed over. A
// socket whose session is gone or archived, or that is not in this
// daemon's socket folder (the configuration changed), is closed and its
// file removed; its key and registry files are reaped next.
func (ss *SessionSockets) adopt(list []InheritedSocket) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, in := range list {
		if in.Listener == nil {
			continue
		}
		sess, err := ss.srv.app.SessionGet(ctx, in.SessionID)
		ss.mu.Lock()
		ok := err == nil && sess.Status != session.Archived && filepath.Dir(in.Path) == ss.dir &&
			ss.socks[in.SessionID] == nil && !ss.owned(in.Path) && in.Token != ""
		if ok {
			var so *sessionSock
			if so, err = ss.bind(sess, in.Path, in.Token, in.StartedAt, in.Listener); err == nil {
				ss.socks[in.SessionID] = so
				ss.srv.log.Info("session socket taken over from the previous daemon", "session_id", in.SessionID, "socket", in.Path)
			}
			ok = err == nil
		}
		ss.mu.Unlock()
		if !ok {
			closeInherited(in.Listener, in.Path)
		}
	}
}

// closeInherited closes an inherited listener nobody will serve and
// removes its socket file.
func closeInherited(ln net.Listener, path string) {
	if ul, ok := ln.(*net.UnixListener); ok {
		ul.SetUnlinkOnClose(false)
	}
	_ = ln.Close()
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSocket != 0 && !liveWithin(path, 250*time.Millisecond) {
		_ = os.Remove(path)
	}
}

// keyRecord is the content of a session key file.
type keyRecord struct {
	Token      string `json:"token"`
	SessionID  string `json:"session_id"`
	SocketPath string `json:"socket_path"`
}

// rebind binds again, after an unclean stop (crash, kill -9), the socket
// of every session that is still open: same path, same token, read from
// its key file (0600). Sessions archived or deleted since, sockets in
// another folder and sockets something else serves are left to reap.
func (ss *SessionSockets) rebind() {
	if ss.opts.RegistryDir == "" {
		return
	}
	entries, _ := os.ReadDir(ss.opts.RegistryDir)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".key") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(ss.opts.RegistryDir, e.Name()))
		var k keyRecord
		if err != nil || json.Unmarshal(raw, &k) != nil || k.Token == "" || k.SessionID == "" || filepath.Dir(k.SocketPath) != ss.dir {
			continue
		}
		ss.mu.Lock()
		taken := ss.socks[k.SessionID] != nil || ss.owned(k.SocketPath)
		ss.mu.Unlock()
		if taken || liveWithin(k.SocketPath, 250*time.Millisecond) {
			continue
		}
		sess, err := ss.srv.app.SessionGet(ctx, k.SessionID)
		if err != nil || sess.Status == session.Archived {
			continue
		}
		started := ss.registryStarted(k.SocketPath)
		ss.mu.Lock()
		so, err := ss.bind(sess, k.SocketPath, k.Token, started, nil)
		if err == nil {
			ss.socks[k.SessionID] = so
		}
		ss.mu.Unlock()
		if err != nil {
			ss.srv.log.Warn("session socket not bound again", "session_id", k.SessionID, "socket", k.SocketPath, "err", err)
			continue
		}
		ss.srv.log.Info("session socket bound again after an unclean stop", "session_id", k.SessionID, "socket", k.SocketPath)
	}
}

// registryStarted reads started_at from a socket's registry file (now
// when it has none).
func (ss *SessionSockets) registryStarted(path string) time.Time {
	raw, err := os.ReadFile(filepath.Join(ss.opts.RegistryDir, filepath.Base(strings.TrimSuffix(path, ".sock"))+".json"))
	var r struct {
		StartedAt int64 `json:"started_at"`
	}
	if err == nil && json.Unmarshal(raw, &r) == nil && r.StartedAt > 0 {
		return time.UnixMilli(r.StartedAt)
	}
	return time.Now()
}

// Freeze prepares a handover: no session socket opens or closes until
// Thaw or Handoff, and the result lists every open socket with a
// duplicate of its listening descriptor (the caller closes the files).
func (ss *SessionSockets) Freeze() ([]HandoverSocket, error) {
	if ss == nil {
		return nil, nil
	}
	ss.mu.Lock()
	defer ss.mu.Unlock()
	ss.frozen = true
	out := make([]HandoverSocket, 0, len(ss.socks))
	for _, so := range ss.socks {
		f, err := so.t.ListenerFile()
		if err != nil {
			for _, h := range out {
				_ = h.File.Close()
			}
			ss.frozen = false
			return nil, err
		}
		out = append(out, HandoverSocket{SessionID: so.id, Path: so.path, Token: so.token, StartedAt: so.startedAt, File: f})
	}
	return out, nil
}

// Thaw ends a handover that did not happen.
func (ss *SessionSockets) Thaw() {
	if ss == nil {
		return
	}
	ss.mu.Lock()
	ss.frozen = false
	ss.mu.Unlock()
}

// Handoff stops serving the session sockets after a handover: every
// connection is closed gracefully (answers being sent are flushed), and
// the socket, key and registry files stay for the successor.
func (ss *SessionSockets) Handoff(ctx context.Context) {
	if ss == nil {
		return
	}
	ss.mu.Lock()
	if ss.stopped {
		ss.mu.Unlock()
		return
	}
	ss.stopped = true
	list := make([]*sessionSock, 0, len(ss.socks))
	for _, so := range ss.socks {
		list = append(list, so)
	}
	ss.socks = map[string]*sessionSock{}
	ss.mu.Unlock()
	close(ss.stop)
	<-ss.done
	var wg sync.WaitGroup
	for _, so := range list {
		wg.Add(1)
		go func(so *sessionSock) {
			defer wg.Done()
			_ = so.t.Handoff(ctx)
		}(so)
	}
	wg.Wait()
	ss.shuts.Wait()
}
