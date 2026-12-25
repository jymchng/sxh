package server

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/events/subscription"
)

// kindResponse classifies RPC responses for the outbound queue: like
// durable notifications they are never dropped.
const kindResponse = events.KindDurable

// DefaultStallTimeout is how long a response or durable frame may wait
// for room in a connection's outbound queue before the connection is
// declared stalled and closed (the client reconnects and replays).
const DefaultStallTimeout = 60 * time.Second

// writerDrainTimeout bounds how long closeConn waits for the transport
// writer to flush queued responses before closing the socket.
const writerDrainTimeout = time.Second

// outbound is a per-connection send queue with two classes:
//
//   - main carries responses and durable notifications in order. They are
//     never dropped: a full queue applies backpressure to the producer
//     for up to the stall timeout, after which the push fails and the
//     caller closes the connection (visible to the client, which
//     reconnects and replays from its cursor).
//   - eph carries ephemeral notifications. A text delta queued behind
//     another of the same stream merges into it (PERF-WIRE-13: merged,
//     never dropped; the frame is encoded again when the writer takes
//     it); other ephemeral frames are dropped (and counted) when the
//     queue is full.
//
// The writer prefers main over eph.
type outbound struct {
	main      chan []byte
	done      chan struct{}
	closeOnce sync.Once
	dropped   atomic.Int64
	merged    atomic.Int64
	stall     time.Duration

	ephMu    sync.Mutex
	eph      []ephFrame
	ephLen   atomic.Int32
	ephCap   int
	ephReady chan struct{}
}

// ephFrame is a queued ephemeral frame; m is set for a mergeable delta.
type ephFrame struct {
	data []byte
	m    *frameMerge
}

// frameMerge is a delta frame that later deltas of its stream merge
// into while it waits in the queue.
type frameMerge struct {
	sub     uint64
	session string
	compact bool
	run     *events.DeltaRun
}

// frame encodes the merged delta in the form of its first frame.
func (f *frameMerge) frame() []byte {
	if f.compact {
		return compactFrame(f.sub, f.run.Delta())
	}
	b, err := eventFrame(f.sub, f.session, string(events.KindEphemeral), f.run.Envelope())
	if err != nil {
		return nil
	}
	return b
}

// ephHardCap bounds the ephemeral queue for deltas that merge with no
// queued frame (other ephemeral frames stop at the queue's capacity).
func (o *outbound) ephHardCap() int { return 4 * o.ephCap }

func newOutbound(capacity, ephCapacity int, stall time.Duration) *outbound {
	if capacity <= 0 {
		capacity = 256
	}
	if ephCapacity <= 0 {
		ephCapacity = capacity
	}
	if stall <= 0 {
		stall = DefaultStallTimeout
	}
	return &outbound{
		main:     make(chan []byte, capacity),
		done:     make(chan struct{}),
		stall:    stall,
		ephCap:   ephCapacity,
		ephReady: make(chan struct{}, 1),
	}
}

// push enqueues a frame. Ephemeral frames never block (dropped when the
// queue is full; push still reports true). Responses and durable frames
// block up to the stall timeout; false means the frame was not queued
// (connection closed or stalled) and the connection must be closed.
func (o *outbound) push(data []byte, kind events.Kind) bool {
	select {
	case <-o.done:
		return false
	default:
	}
	if kind == events.KindEphemeral {
		o.pushEph(ephFrame{data: data})
		return true
	}
	select {
	case o.main <- data:
		return true
	default:
	}
	t := time.NewTimer(o.stall)
	defer t.Stop()
	select {
	case o.main <- data:
		return true
	case <-o.done:
		return false
	case <-t.C:
		return false
	}
}

// pushDelta enqueues a delta frame that merges into the last queued
// frame of its stream (d is the delta of f's run).
func (o *outbound) pushDelta(data []byte, m *frameMerge, d events.Delta) bool {
	select {
	case <-o.done:
		return false
	default:
	}
	o.ephMu.Lock()
	if n := len(o.eph); n > 0 {
		last := o.eph[n-1].m
		if last != nil && last.sub == m.sub && last.run.Add(d) {
			o.ephMu.Unlock()
			o.merged.Add(1)
			return true
		}
	}
	o.ephMu.Unlock()
	o.pushEph(ephFrame{data: data, m: m})
	return true
}

// pushEph appends an ephemeral frame (dropped past the capacity, or the
// hard capacity for a delta).
func (o *outbound) pushEph(f ephFrame) {
	o.ephMu.Lock()
	limit := o.ephCap
	if f.m != nil {
		limit = o.ephHardCap()
	}
	if len(o.eph) >= limit {
		o.ephMu.Unlock()
		o.dropped.Add(1)
		return
	}
	o.eph = append(o.eph, f)
	o.ephLen.Store(int32(len(o.eph)))
	o.ephMu.Unlock()
	select {
	case o.ephReady <- struct{}{}:
	default:
	}
}

// popEph takes the oldest ephemeral frame (encoded again when deltas
// merged into it).
func (o *outbound) popEph() ([]byte, bool) {
	if o.ephLen.Load() == 0 {
		return nil, false
	}
	o.ephMu.Lock()
	if len(o.eph) == 0 {
		o.ephMu.Unlock()
		return nil, false
	}
	f := o.eph[0]
	o.eph[0] = ephFrame{}
	o.eph = o.eph[1:]
	if len(o.eph) == 0 {
		o.eph = nil
	}
	o.ephLen.Store(int32(len(o.eph)))
	o.ephMu.Unlock()
	if f.m != nil && f.m.run.Len() > 1 {
		if b := f.m.frame(); b != nil {
			return b, true
		}
	}
	return f.data, true
}

// next returns the next frame for the transport writer, preferring
// responses and durable frames. After close it keeps returning queued
// main frames (so responses already accepted are flushed) and then
// reports false.
func (o *outbound) next() ([]byte, bool) {
	for {
		select {
		case d := <-o.main:
			return d, true
		default:
		}
		if d, ok := o.popEph(); ok {
			return d, true
		}
		select {
		case d := <-o.main:
			return d, true
		case <-o.ephReady:
			continue
		case <-o.done:
			select {
			case d := <-o.main:
				return d, true
			default:
				return nil, false
			}
		}
	}
}

// pending reports whether frames are queued (writers flush when idle).
func (o *outbound) pending() bool { return len(o.main) > 0 || o.ephLen.Load() > 0 }

func (o *outbound) close() { o.closeOnce.Do(func() { close(o.done) }) }

// ConnInfo is the per-connection protocol context. It carries its own
// lifetime context so subscription pumps outlive individual requests and
// die exactly when the connection dies.
type ConnInfo struct {
	clientID  string
	adopted   bool
	transport string
	role      attachment.Role
	// principal keys per-principal state (client.prefs): "local" unless
	// the connection presented a configured auth token (routes_prefs.go).
	principal string
	// scope is the session a session socket connection serves ("" on
	// the control socket); see sessionsock.go.
	scope string
	// peerPID is the client process of a Unix socket connection (0 when
	// unknown); loopback: an HTTP or WebSocket client on loopback.
	// runtime.restart's env checks both (peer.go).
	peerPID int
	// peerVerdict is judgePeer's answer at accept ("" = env allowed).
	peerVerdict string
	// peerTTY: the client process had a controlling terminal at accept.
	peerTTY  bool
	loopback bool
	out      *outbound
	srv      *Server

	ctx    context.Context
	cancel context.CancelFunc

	mu   sync.Mutex
	subs map[uint64]*subPump

	// closeFn closes the underlying transport connection; writerDone is
	// closed when the transport writer exits (both nil for HTTP).
	closeFn    func()
	writerDone <-chan struct{}
	closeOnce  sync.Once

	// slots bounds the concurrent requests of the connection (dispatch).
	slotsOnce sync.Once
	slots     chan struct{}
	// readSlots bounds the read-lane requests of the connection.
	readSlotsOnce sync.Once
	readSlots     chan struct{}
	// lanes orders the connection's requests per session
	// (PERF-WIRE-10, dispatch.go).
	lanesOnce sync.Once
	lanes     *lanes
	// compact: the client asked for compact delta frames (PERF-WIRE-14).
	compact atomic.Bool
}

// newConnInfo creates a connection context and registers it. parentCtx
// is the transport/server lifetime; the connection context dies when the
// connection closes or the server shuts down.
func (s *Server) newConnInfo(parentCtx context.Context, transport, clientID string, role attachment.Role, outCapacity int) *ConnInfo {
	return s.newConnInfoSized(parentCtx, transport, clientID, role, outCapacity, outCapacity)
}

// Outbound queue sizes of a streaming connection (Unix socket,
// WebSocket).
const (
	// streamQueueFrames bounds the responses and durable frames queued
	// for the writer (backpressure, then the stall rule).
	streamQueueFrames = 256
	// EphemeralQueueFrames bounds the ephemeral frames (output chunks,
	// progress) queued for the writer; more are dropped and counted
	// (PERF-WIRE-05: 1,024, up from 256). Text deltas merge instead
	// (PERF-WIRE-13) and are never dropped below four times this.
	// The queue holds slices, so its memory is small.
	EphemeralQueueFrames = 1024
)

// newStreamConnInfo creates the connection context of a streaming
// transport.
func (s *Server) newStreamConnInfo(parentCtx context.Context, transport, clientID string, role attachment.Role) *ConnInfo {
	return s.newConnInfoSized(parentCtx, transport, clientID, role, streamQueueFrames, EphemeralQueueFrames)
}

func (s *Server) newConnInfoSized(parentCtx context.Context, transport, clientID string, role attachment.Role, outCapacity, ephCapacity int) *ConnInfo {
	ctx, cancel := context.WithCancel(parentCtx)
	ci := &ConnInfo{
		clientID:  clientID,
		transport: transport,
		role:      role,
		out:       newOutbound(outCapacity, ephCapacity, s.stallTimeout),
		srv:       s,
		ctx:       ctx,
		cancel:    cancel,
		subs:      map[uint64]*subPump{},
	}
	s.hub.add(ci)
	return ci
}

// bindTransport tells the connection how to close its socket and when
// its writer has drained (B14: closing a connection closes the real
// network connection).
func (ci *ConnInfo) bindTransport(closeFn func(), writerDone <-chan struct{}) {
	ci.mu.Lock()
	defer ci.mu.Unlock()
	ci.closeFn = closeFn
	ci.writerDone = writerDone
}

// Ctx returns the connection-lifetime context.
func (ci *ConnInfo) Ctx() context.Context { return ci.ctx }

// subPump is one live subscription feeding the connection.
type subPump struct {
	id     uint64
	cancel context.CancelFunc
	stream streamLike
	eph    *subscription.Subscription
	once   sync.Once
}

// stop is idempotent and safe to call concurrently (the pump's own exit
// path and closeConn/unsubscribe may race).
func (p *subPump) stop() {
	p.once.Do(func() {
		p.cancel()
		p.stream.Close()
		if p.eph != nil {
			p.eph.Unsubscribe()
		}
	})
}

// streamLike narrows replay.Stream for the server.
type streamLike interface {
	Next(ctx context.Context) (env events.Envelope, err error)
	Cursor() int64
	Close()
}

// Send enqueues a frame for the connection writer. Ephemeral frames may
// be dropped under pressure (counted). Responses and durable frames are
// never dropped silently: if one cannot be queued (stalled or closed
// connection) the connection is closed and Send returns false.
func (ci *ConnInfo) Send(data []byte, kind events.Kind) bool {
	if ci.out.push(data, kind) {
		return true
	}
	if kind != events.KindEphemeral {
		ci.closeConn()
	}
	return false
}

// Dropped reports the ephemeral frames dropped on this connection.
func (ci *ConnInfo) Dropped() int64 { return ci.out.dropped.Load() }

// Merged reports the deltas merged into a queued one on this connection
// (PERF-WIRE-13).
func (ci *ConnInfo) Merged() int64 { return ci.out.merged.Load() }

// acceptCompact records the client's session.attach / events.subscribe
// {accept: ["compact_delta"]}: its deltas go as compact frames.
func (ci *ConnInfo) acceptCompact(accept []string) {
	for _, a := range accept {
		if a == FeatureCompactDelta {
			ci.compact.Store(true)
		}
	}
}

// ClientID returns the connection's client identity.
func (ci *ConnInfo) ClientID() string {
	ci.mu.Lock()
	defer ci.mu.Unlock()
	return ci.clientID
}

// adopt binds the connection to an explicit protocol client identity
// (first session.attach wins; later adoptions of a DIFFERENT id are
// rejected so attachments stay stable). It reports whether the id was
// adopted.
func (ci *ConnInfo) adopt(clientID string) bool {
	ci.mu.Lock()
	if clientID == "" {
		ci.mu.Unlock()
		return false
	}
	if ci.clientID == clientID {
		ci.mu.Unlock()
		return true
	}
	if ci.adopted {
		ci.mu.Unlock()
		return false
	}
	old := ci.clientID
	ci.clientID = clientID
	ci.adopted = true
	ci.mu.Unlock()
	ci.srv.hub.rename(old, ci)
	return true
}

// Role returns the connection's transport role.
func (ci *ConnInfo) Role() attachment.Role {
	ci.mu.Lock()
	defer ci.mu.Unlock()
	return ci.role
}

// SetRole upgrades the transport role (runtime.auth). Upgrade only, never
// downgrade.
func (ci *ConnInfo) SetRole(r attachment.Role) {
	ci.mu.Lock()
	defer ci.mu.Unlock()
	if r.Level() > ci.role.Level() {
		ci.role = r
	}
}

// Transport returns the transport name.
func (ci *ConnInfo) Transport() string { return ci.transport }

// closeConn tears the connection down exactly once: pumps stopped,
// context cancelled, queue closed, and — once the writer flushed the
// responses already queued (bounded) — the network connection closed so
// the peer observes the close instead of a silent stall.
func (ci *ConnInfo) closeConn() {
	ci.closeOnce.Do(func() {
		ci.mu.Lock()
		subs := ci.subs
		ci.subs = map[uint64]*subPump{}
		closeFn, writerDone := ci.closeFn, ci.writerDone
		ci.mu.Unlock()
		for _, p := range subs {
			p.stop()
		}
		ci.cancel()
		ci.out.close()
		if closeFn == nil {
			return
		}
		go func() {
			if writerDone != nil {
				select {
				case <-writerDone:
				case <-time.After(writerDrainTimeout):
				}
			}
			closeFn()
		}()
	})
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
	id := ci.ClientID()
	if h.conns[id] == nil {
		h.conns[id] = map[*ConnInfo]struct{}{}
	}
	h.conns[id][ci] = struct{}{}
}

func (h *Hub) remove(ci *ConnInfo) {
	h.mu.Lock()
	defer h.mu.Unlock()
	id := ci.ClientID()
	if m := h.conns[id]; m != nil {
		delete(m, ci)
		if len(m) == 0 {
			delete(h.conns, id)
		}
	}
}

// live reports whether a client has a connection.
func (h *Hub) live(clientID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.conns[clientID]) > 0
}

// clientGraceForDetach is how long a client whose last connection
// dropped has to come back before its attachments are dropped (a
// reconnecting client re-attaches in that time).
var clientGraceForDetach = 2 * time.Second

// connGone runs after a persistent connection (unix socket, WebSocket)
// closed: when the client has no connection left after the grace, it is
// detached from every session, as session.detach would (its idle MCP
// processes stop). HTTP requests are one connection each and never
// count.
func (s *Server) connGone(ci *ConnInfo) {
	id := ci.ClientID()
	if id == "" || s.app == nil {
		return
	}
	go func() {
		time.Sleep(clientGraceForDetach)
		if s.hub.live(id) || s.hub.isClosed() {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		s.app.ClientGone(ctx, id)
	}()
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
	id := ci.ClientID()
	if h.conns[id] == nil {
		h.conns[id] = map[*ConnInfo]struct{}{}
	}
	h.conns[id][ci] = struct{}{}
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

// isClosed reports whether the daemon is shutting its connections down
// (attachments then outlive the connections, for the restart).
func (h *Hub) isClosed() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.closed
}

func (h *Hub) closeAll() {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	var all []*ConnInfo
	for _, m := range h.conns {
		for ci := range m {
			all = append(all, ci)
		}
	}
	h.conns = map[string]map[*ConnInfo]struct{}{}
	h.mu.Unlock()
	for _, ci := range all {
		ci.closeConn()
	}
}
