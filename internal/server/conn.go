// Package server exposes the sxh public protocol over three transports
// (Unix socket, HTTP, WebSocket). All transports share one handler
// registry and DTO set; the protocol is transport independent. Clients
// are attachments, never owners: disconnecting never terminates sessions.
package server

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/events/subscription"
)

// outMsg is one outbound frame with its drop policy class.
type outMsg struct {
	data []byte
	kind events.Kind
}

// outbound is a bounded, per-connection send queue. Ephemeral frames are
// dropped under pressure; durable overflow signals the connection should
// be closed so the client can reconnect and replay (no silent durable
// loss).
type outbound struct {
	ch      chan outMsg
	closed  atomic.Bool
	dropped atomic.Int64
}

func newOutbound(capacity int) *outbound {
	if capacity <= 0 {
		capacity = 256
	}
	return &outbound{ch: make(chan outMsg, capacity)}
}

// push enqueues a frame. It returns false when the frame could not be
// queued: ephemeral frames are dropped, durable frames must close the
// connection.
func (o *outbound) push(data []byte, kind events.Kind) bool {
	if o.closed.Load() {
		return false
	}
	select {
	case o.ch <- outMsg{data: data, kind: kind}:
		return true
	default:
		o.dropped.Add(1)
		return false
	}
}

func (o *outbound) close() {
	if o.closed.CompareAndSwap(false, true) {
		close(o.ch)
	}
}

// ConnInfo is the per-connection protocol context. It carries its own
// lifetime context so subscription pumps outlive individual requests and
// die exactly when the connection dies.
type ConnInfo struct {
	clientID  string
	adopted   bool
	transport string
	role      attachment.Role
	out       *outbound
	srv       *Server

	ctx    context.Context
	cancel context.CancelFunc

	mu   sync.Mutex
	subs map[uint64]*subPump
}

// Ctx returns the connection-lifetime context.
func (ci *ConnInfo) Ctx() context.Context { return ci.ctx }

// subPump is one live subscription feeding the connection.
type subPump struct {
	id     uint64
	cancel context.CancelFunc
	stream streamLike
	eph    *subscription.Subscription
}

// streamLike narrows replay.Stream for the server.
type streamLike interface {
	Next(ctx context.Context) (env events.Envelope, err error)
	Cursor() int64
	Close()
}

// Send enqueues a frame for the connection writer. Ephemeral frames may
// be dropped under pressure (counted); durable frames return false on
// overflow, which callers treat as a close signal.
func (ci *ConnInfo) Send(data []byte, kind events.Kind) bool {
	return ci.out.push(data, kind)
}

// ClientID returns the connection's client identity.
func (ci *ConnInfo) ClientID() string { return ci.clientID }

// adopt binds the connection to an explicit protocol client identity
// (first session.attach wins; later adoptions of a DIFFERENT id are
// rejected so attachments stay stable). It reports whether the id was
// adopted.
func (ci *ConnInfo) adopt(clientID string) bool {
	ci.mu.Lock()
	defer ci.mu.Unlock()
	if clientID == "" {
		return false
	}
	if ci.clientID == clientID {
		return true
	}
	if ci.adopted {
		return false
	}
	old := ci.clientID
	ci.clientID = clientID
	ci.adopted = true
	ci.srv.hub.rename(old, ci)
	return true
}

// Role returns the connection's transport role.
func (ci *ConnInfo) Role() attachment.Role { return ci.role }

// SetRole upgrades the transport role (runtime.auth). Upgrade only, never
// downgrade.
func (ci *ConnInfo) SetRole(r attachment.Role) {
	if r.Level() > ci.role.Level() {
		ci.role = r
	}
}

// Transport returns the transport name.
func (ci *ConnInfo) Transport() string { return ci.transport }

// closeConn tears the connection down: pumps cancelled, queue closed.
func (ci *ConnInfo) closeConn() {
	ci.mu.Lock()
	for _, p := range ci.subs {
		p.cancel()
		p.stream.Close()
		if p.eph != nil {
			p.eph.Unsubscribe()
		}
	}
	ci.subs = map[uint64]*subPump{}
	ci.mu.Unlock()
	ci.cancel()
	ci.out.close()
}

// Hub tracks live connections per client.
type Hub struct {
	mu     sync.RWMutex
	conns  map[string]map[*ConnInfo]struct{}
	closed bool
}

func newHub() *Hub { return &Hub{conns: map[string]map[*ConnInfo]struct{}{}} }

func (h *Hub) add(ci *ConnInfo) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	if h.conns[ci.clientID] == nil {
		h.conns[ci.clientID] = map[*ConnInfo]struct{}{}
	}
	h.conns[ci.clientID][ci] = struct{}{}
}

func (h *Hub) remove(ci *ConnInfo) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if m := h.conns[ci.clientID]; m != nil {
		delete(m, ci)
		if len(m) == 0 {
			delete(h.conns, ci.clientID)
		}
	}
}

// rename re-keys a connection after identity adoption.
func (h *Hub) rename(oldID string, ci *ConnInfo) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if m := h.conns[oldID]; m != nil {
		delete(m, ci)
		if len(m) == 0 {
			delete(h.conns, oldID)
		}
	}
	if h.conns[ci.clientID] == nil {
		h.conns[ci.clientID] = map[*ConnInfo]struct{}{}
	}
	h.conns[ci.clientID][ci] = struct{}{}
}

// Clients lists connected client IDs.
func (h *Hub) Clients() []string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]string, 0, len(h.conns))
	for id := range h.conns {
		out = append(out, id)
	}
	return out
}

// Connections returns the number of live connections.
func (h *Hub) Connections() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	n := 0
	for _, m := range h.conns {
		n += len(m)
	}
	return n
}

func (h *Hub) closeAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.closed = true
	for _, m := range h.conns {
		for ci := range m {
			ci.closeConn()
		}
	}
	h.conns = map[string]map[*ConnInfo]struct{}{}
}
