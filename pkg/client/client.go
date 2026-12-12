package client

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
)

// Options configure a client connection.
type Options struct {
	// Token is the bearer token. The HTTP and WebSocket transports always
	// need one; the Unix socket only with auth.tokens (runtime.auth).
	Token string
	// TokenFile names a file to read the token from when Token is empty
	// (DialHTTP and DialWS). When both are empty and the URL is a
	// loopback address, DefaultTokenFile() is tried: the token the local
	// daemon generated in <data_dir>/http.token.
	TokenFile string
	ClientID  string // stable client identity for attachments/reconnect
	// MaxPendingEvents bounds, per event stream, the durable events that
	// were received but not yet handed to the consumer. Exceeding it
	// closes the stream with a *StreamClosedError wrapping
	// ErrStreamOverflow (resume with replay from its Cursor). Zero selects
	// DefaultMaxPendingEvents.
	MaxPendingEvents int
	// RequestTimeout, when positive, is the deadline applied to every
	// call whose context has none (Do and every typed helper). A call
	// that exceeds it returns context.DeadlineExceeded; the connection
	// stays usable and a late response is discarded. Zero keeps calls
	// bounded only by their context.
	RequestTimeout time.Duration
	// OnNotification, when set, receives every server notification that
	// is not an event stream frame (for example client.prefs.changed),
	// on the read loop: it must return quickly and never call the client.
	OnNotification func(method string, params json.RawMessage)
}

// ErrClosed is returned after the client is closed. Errors caused by a
// lost connection also match ErrClosed (and ErrConnectionLost) with
// errors.Is.
var ErrClosed = errors.New("client: closed")

// ErrConnectionLost reports that the transport failed underneath the
// client (daemon restart, socket closed by the server, network error).
var ErrConnectionLost = errors.New("client: connection lost")

// connLostError wraps the transport failure that ended the client.
type connLostError struct{ cause error }

func (e *connLostError) Error() string {
	if e.cause == nil {
		return ErrConnectionLost.Error()
	}
	return ErrConnectionLost.Error() + ": " + e.cause.Error()
}
func (e *connLostError) Unwrap() error { return e.cause }
func (e *connLostError) Is(target error) bool {
	return target == ErrConnectionLost || target == ErrClosed
}

// wire is a bidirectional JSON transport.
type wire interface {
	send([]byte) error
	receive() ([]byte, error)
	close() error
}

// Client is one protocol connection.
type Client struct {
	mu       sync.Mutex
	nextID   atomic.Int64
	pending  map[int64]chan json.RawMessage
	wire     wire
	opts     Options
	baseURL  string // http mode
	pollMode bool

	subsMu sync.Mutex
	subs   map[uint64]*EventStream
	// orphans hold frames that arrive before Subscribe() registers the
	// stream (the server pump starts sending replay immediately); they are
	// drained on registration. Overflow is recoverable: the stream detects
	// the resulting sequence gap and backfills through events.replay.
	orphans     map[uint64][]streamItem
	orphanTrunc map[uint64]bool
	// retired subscription ids (unsubscribed, superseded by a
	// resubscribe, or ended by the server): late frames are dropped.
	retired       map[uint64]struct{}
	pollSeq       uint64
	ended         bool
	orphanDropped atomic.Int64
	// global routes frames of events.subscribe_all subscriptions (see
	// agents.go); nil until the first SubscribeAll. Guarded by subsMu.
	global map[uint64]*GlobalStream

	closed   atomic.Bool
	endOnce  sync.Once
	wireOnce sync.Once
	done     chan struct{}
	errMu    sync.Mutex
	err      error
	maxPend  int
}

// New builds a client over an established wire.
func New(w wire, opts Options) *Client {
	if opts.ClientID == "" {
		opts.ClientID = "sdk-" + fmt.Sprintf("%d", time.Now().UnixNano())
	}
	maxPend := opts.MaxPendingEvents
	if maxPend <= 0 {
		maxPend = DefaultMaxPendingEvents
	}
	c := &Client{
		wire:        w,
		opts:        opts,
		pending:     map[int64]chan json.RawMessage{},
		subs:        map[uint64]*EventStream{},
		orphans:     map[uint64][]streamItem{},
		orphanTrunc: map[uint64]bool{},
		retired:     map[uint64]struct{}{},
		done:        make(chan struct{}),
		maxPend:     maxPend,
	}
	if _, isHTTP := w.(*httpWire); !isHTTP {
		go c.readLoop()
	} else {
		c.pollMode = true
	}
	return c
}

// DialUnix connects over the Unix socket transport.
func DialUnix(ctx context.Context, path string, opts Options) (*Client, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, fmt.Errorf("client: dial unix %s: %w", path, err)
	}
	return New(&unixWire{conn: conn, r: bufio.NewReader(conn)}, opts), nil
}

// DialWS connects over the WebSocket transport.
func DialWS(ctx context.Context, rawURL string, opts Options) (*Client, error) {
	if err := resolveToken(&opts, rawURL); err != nil {
		return nil, err
	}
	h := http.Header{}
	if opts.Token != "" {
		h.Set("Authorization", "Bearer "+opts.Token)
	}
	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	u := rawURL
	sep := "?"
	if strings.Contains(rawURL, "?") {
		sep = "&"
	}
	if opts.ClientID != "" {
		u += sep + "client_id=" + opts.ClientID
	}
	conn, resp, err := dialer.DialContext(ctx, u, h)
	if err != nil {
		if resp != nil {
			if rerr := refusalFrom(resp); rerr != nil {
				err = rerr
			}
			_ = resp.Body.Close()
		}
		return nil, fmt.Errorf("client: dial ws %s: %w", rawURL, err)
	}
	return New(&wsWire{conn: conn}, opts), nil
}

// DialHTTP connects over the HTTP transport (polling subscriptions).
func DialHTTP(ctx context.Context, baseURL string, opts Options) (*Client, error) {
	baseURL = strings.TrimSuffix(baseURL, "/")
	if err := resolveToken(&opts, baseURL); err != nil {
		return nil, err
	}
	w := &httpWire{baseURL: baseURL, opts: opts, hc: &http.Client{Timeout: 30 * time.Second}}
	if _, err := w.post(ctx, "runtime.health", map[string]any{}); err != nil {
		return nil, fmt.Errorf("client: dial http %s: %w", baseURL, err)
	}
	return New(w, opts), nil
}

// ClientID returns this client's identity (attachment key).
func (c *Client) ClientID() string { return c.opts.ClientID }

// Done is closed when the client can no longer be used: after Close or
// when the connection is lost.
func (c *Client) Done() <-chan struct{} { return c.done }

// Err reports why the client ended: nil while it is usable, ErrClosed
// after Close, or an error matching ErrConnectionLost (and ErrClosed)
// when the transport failed.
func (c *Client) Err() error {
	c.errMu.Lock()
	defer c.errMu.Unlock()
	return c.err
}

func (c *Client) errOrClosed() error {
	if err := c.Err(); err != nil {
		return err
	}
	return ErrClosed
}

// OrphanFramesDropped counts frames for not-yet-registered subscriptions
// that exceeded the orphan buffer (the stream recovers them by replay).
func (c *Client) OrphanFramesDropped() int64 { return c.orphanDropped.Load() }

// Close terminates the connection and all subscriptions. Streams closed
// this way end normally (EventStream.Err returns nil).
func (c *Client) Close() error {
	c.end(ErrClosed, true)
	return c.closeWire()
}

func (c *Client) closeWire() error {
	var err error
	c.wireOnce.Do(func() { err = c.wire.close() })
	return err
}

// end transitions the client to its terminal state exactly once: pending
// calls fail, streams are stopped (user close) or ended with a visible
// connection-lost error after delivering what they already received.
func (c *Client) end(reason error, userClose bool) {
	c.endOnce.Do(func() {
		c.errMu.Lock()
		c.err = reason
		c.errMu.Unlock()
		c.closed.Store(true)

		c.mu.Lock()
		for id, ch := range c.pending {
			close(ch)
			delete(c.pending, id)
		}
		c.mu.Unlock()

		c.subsMu.Lock()
		c.ended = true
		streams := make([]*EventStream, 0, len(c.subs))
		for _, s := range c.subs {
			streams = append(streams, s)
		}
		c.subs = map[uint64]*EventStream{}
		c.orphans = map[uint64][]streamItem{}
		c.orphanTrunc = map[uint64]bool{}
		c.subsMu.Unlock()

		for _, s := range streams {
			if userClose {
				s.stop(nil)
				continue
			}
			s.push(streamItem{kind: itemEnd, err: &StreamClosedError{
				SessionID:      s.session,
				SubscriptionID: s.SubscriptionID(),
				Reason:         reason.Error(),
				Err:            reason,
			}})
		}
		close(c.done)
	})
}

// Do executes one JSON-RPC call.
func (c *Client) Do(ctx context.Context, method string, params any, result any) error {
	if c.closed.Load() {
		return c.errOrClosed()
	}
	if c.opts.RequestTimeout > 0 {
		if _, has := ctx.Deadline(); !has {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, c.opts.RequestTimeout)
			defer cancel()
		}
	}
	paramsRaw, err := json.Marshal(params)
	if err != nil {
		return fmt.Errorf("client: encode params: %w", err)
	}
	id := c.nextID.Add(1)
	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return err
	}

	if c.pollMode {
		return c.doHTTP(ctx, method, paramsRaw, result)
	}

	if err := ctx.Err(); err != nil {
		return err // do not send a request nobody will wait for
	}
	ch := make(chan json.RawMessage, 1)
	c.mu.Lock()
	if c.closed.Load() {
		c.mu.Unlock()
		return c.errOrClosed()
	}
	c.pending[id] = ch
	c.mu.Unlock()
	if err := c.wire.send(raw); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		if c.closed.Load() {
			return c.errOrClosed()
		}
		return fmt.Errorf("client: send: %w", err)
	}
	select {
	case respRaw, ok := <-ch:
		if !ok {
			return c.errOrClosed()
		}
		var resp jsonrpc.Response
		if err := json.Unmarshal(respRaw, &resp); err != nil {
			return fmt.Errorf("client: bad response: %w", err)
		}
		if resp.Error != nil {
			return &RPCError{Code: resp.Error.Code, Message: resp.Error.Message, Data: resp.Error.Data}
		}
		if result != nil && resp.Result != nil {
			b, _ := json.Marshal(resp.Result)
			if err := json.Unmarshal(b, result); err != nil {
				return fmt.Errorf("client: decode result: %w", err)
			}
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	}
}

func (c *Client) doHTTP(ctx context.Context, method string, paramsRaw json.RawMessage, result any) error {
	w := c.wire.(*httpWire)
	raw, err := w.post(ctx, method, json.RawMessage(paramsRaw))
	if err != nil {
		return err
	}
	var resp jsonrpc.Response
	if err := json.Unmarshal(raw, &resp); err != nil {
		return fmt.Errorf("client: bad response: %w", err)
	}
	if resp.Error != nil {
		return &RPCError{Code: resp.Error.Code, Message: resp.Error.Message, Data: resp.Error.Data}
	}
	if result != nil && resp.Result != nil {
		b, _ := json.Marshal(resp.Result)
		if err := json.Unmarshal(b, result); err != nil {
			return fmt.Errorf("client: decode result: %w", err)
		}
	}
	return nil
}

// readLoop dispatches responses and notifications. It never blocks on a
// consumer: stream frames go to per-stream queues drained by each
// stream's own goroutine. When the transport fails, every pending call
// fails and every stream ends with an error matching ErrConnectionLost.
func (c *Client) readLoop() {
	for {
		raw, err := c.wire.receive()
		if err != nil {
			c.end(&connLostError{cause: err}, false)
			_ = c.closeWire()
			return
		}
		var probe struct {
			ID     *json.RawMessage `json:"id"`
			Method string           `json:"method"`
			Params json.RawMessage  `json:"params"`
		}
		if err := json.Unmarshal(raw, &probe); err != nil {
			continue
		}
		if probe.ID != nil && probe.Method == "" {
			var id int64
			if json.Unmarshal(*probe.ID, &id) == nil {
				c.mu.Lock()
				ch, ok := c.pending[id]
				if ok {
					delete(c.pending, id)
				}
				c.mu.Unlock()
				if ok {
					select {
					case ch <- raw:
					default:
					}
				}
			}
			continue
		}
		switch probe.Method {
		case notifyEvent:
			var frame struct {
				SubscriptionID uint64          `json:"subscription_id"`
				Kind           string          `json:"kind"`
				Envelope       events.Envelope `json:"envelope"`
			}
			if json.Unmarshal(probe.Params, &frame) != nil {
				continue
			}
			durable := frame.Kind == string(events.KindDurable) ||
				(frame.Kind == "" && frame.Envelope.Sequence > 0)
			c.route(frame.SubscriptionID, streamItem{
				kind: itemEvent, sub: frame.SubscriptionID, durable: durable, env: frame.Envelope,
			})
		case notifyGap:
			var n gapNotice
			if json.Unmarshal(probe.Params, &n) != nil {
				continue
			}
			c.route(n.SubscriptionID, streamItem{
				kind: itemGap, sub: n.SubscriptionID,
				reason: fmt.Sprintf("server reported gap (expected %d, got %d, cursor %d)", n.Expected, n.Got, n.Cursor),
			})
		case notifyClosed:
			var n closedNotice
			if json.Unmarshal(probe.Params, &n) != nil {
				continue
			}
			c.route(n.SubscriptionID, streamItem{kind: itemClosed, sub: n.SubscriptionID, reason: n.Reason})
		default:
			if c.opts.OnNotification != nil && probe.Method != "" && probe.ID == nil {
				c.opts.OnNotification(probe.Method, probe.Params)
			}
		}
	}
}

// RPCError is a protocol-level failure.
type RPCError struct {
	Code    int
	Message string
	Data    any
}

func (e *RPCError) Error() string {
	if e.Data != nil {
		return fmt.Sprintf("rpc %d: %s (%v)", e.Code, e.Message, e.Data)
	}
	return fmt.Sprintf("rpc %d: %s", e.Code, e.Message)
}

// IsNotFound reports a protocol not-found failure.
func IsNotFound(err error) bool { return hasCode(err, jsonrpc.CodeNotFound) }

// IsConflict reports a protocol conflict failure (e.g. turn.submit on a
// busy session without queue).
func IsConflict(err error) bool { return hasCode(err, jsonrpc.CodeConflict) }

func hasCode(err error, code int) bool {
	var re *RPCError
	if errors.As(err, &re) {
		return re.Code == code
	}
	return false
}

// ---- typed helpers (map results; see session.go for typed DTOs) ----

// Health returns runtime health.
func (c *Client) Health(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	err := c.Do(ctx, "runtime.health", map[string]any{}, &out)
	return out, err
}

// SessionCreate creates a session.
func (c *Client) SessionCreate(ctx context.Context, name, workspacePath, idempotencyKey string) (map[string]any, error) {
	var out map[string]any
	err := c.Do(ctx, "session.create", map[string]any{
		"name": name, "workspace_path": workspacePath, "idempotency_key": idempotencyKey,
	}, &out)
	return out, err
}

// SessionAttach attaches this client to a session with a role.
func (c *Client) SessionAttach(ctx context.Context, sessionID, role string) (map[string]any, error) {
	var out map[string]any
	err := c.Do(ctx, "session.attach", map[string]any{
		"session_id": sessionID, "client_id": c.opts.ClientID, "role": role,
	}, &out)
	return out, err
}

// TurnSubmit submits one user request.
func (c *Client) TurnSubmit(ctx context.Context, sessionID, input, idempotencyKey string) (map[string]any, error) {
	var out map[string]any
	err := c.Do(ctx, "turn.submit", map[string]any{
		"session_id": sessionID, "input": input, "idempotency_key": idempotencyKey,
	}, &out)
	return out, err
}

// TurnCancel cancels a turn.
func (c *Client) TurnCancel(ctx context.Context, sessionID, turnID string) (map[string]any, error) {
	var out map[string]any
	err := c.Do(ctx, "turn.cancel", map[string]any{"session_id": sessionID, "turn_id": turnID}, &out)
	return out, err
}

// TurnCancelRestoring cancels a turn for a client that puts the turn's
// prompt back into its input: a user's turn that produced nothing is
// taken out of the conversation (feature cancel_drops_prompt; a durable
// session.rewound with reason "cancelled_before_output" follows
// turn.cancelled).
func (c *Client) TurnCancelRestoring(ctx context.Context, sessionID, turnID string) (map[string]any, error) {
	var out map[string]any
	err := c.Do(ctx, "turn.cancel", map[string]any{"session_id": sessionID, "turn_id": turnID, "restore_prompt": true}, &out)
	return out, err
}

// Approve resolves an approval.
func (c *Client) Approve(ctx context.Context, approvalID, note string) (map[string]any, error) {
	var out map[string]any
	err := c.Do(ctx, "permission.approve", map[string]any{"approval_id": approvalID, "note": note}, &out)
	return out, err
}

// Deny rejects an approval.
func (c *Client) Deny(ctx context.Context, approvalID, note string) (map[string]any, error) {
	var out map[string]any
	err := c.Do(ctx, "permission.deny", map[string]any{"approval_id": approvalID, "note": note}, &out)
	return out, err
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// ---- wire implementations ----

// unixWire is newline-delimited JSON over a Unix socket.
type unixWire struct {
	conn   net.Conn
	r      *bufio.Reader
	sendMu sync.Mutex
}

func (u *unixWire) send(data []byte) error {
	u.sendMu.Lock()
	defer u.sendMu.Unlock()
	_, err := u.conn.Write(append(data, '\n'))
	return err
}

func (u *unixWire) receive() ([]byte, error) {
	line, err := u.r.ReadBytes('\n')
	if err != nil {
		return nil, err
	}
	return line, nil
}

func (u *unixWire) close() error { return u.conn.Close() }

// wsWire is JSON text frames over WebSocket.
type wsWire struct {
	conn   *websocket.Conn
	sendMu sync.Mutex
}

func (w *wsWire) send(data []byte) error {
	w.sendMu.Lock()
	defer w.sendMu.Unlock()
	return w.conn.WriteMessage(websocket.TextMessage, data)
}

func (w *wsWire) receive() ([]byte, error) {
	_, data, err := w.conn.ReadMessage()
	return data, err
}

func (w *wsWire) close() error { return w.conn.Close() }

// httpWire performs single-shot RPC posts.
type httpWire struct {
	baseURL string
	opts    Options
	hc      *http.Client
}

func (h *httpWire) post(ctx context.Context, method string, params any) (json.RawMessage, error) {
	body := map[string]any{"jsonrpc": "2.0", "id": time.Now().UnixNano(), "method": method, "params": params}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.baseURL+"/rpc", strings.NewReader(string(raw)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Sxh-Client", h.opts.ClientID)
	if h.opts.Token != "" {
		req.Header.Set("Authorization", "Bearer "+h.opts.Token)
	}
	resp, err := h.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if rerr := refusalFrom(resp); rerr != nil {
		return nil, rerr
	}
	var out json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

func (h *httpWire) send([]byte) error { return errors.New("client: http wire is single-shot") }
func (h *httpWire) receive() ([]byte, error) {
	return nil, errors.New("client: http wire has no reader")
}
func (h *httpWire) close() error { return nil }
