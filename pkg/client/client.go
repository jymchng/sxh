// Package client is the official Go SDK for the sxh public protocol. It
// speaks JSON-RPC 2.0 over Unix sockets, WebSocket and HTTP, supports
// typed session/turn helpers, durable replay and live subscriptions with
// cursor tracking. The SDK contains no daemon business logic.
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
	Token    string // bearer token (auth-enabled daemons)
	ClientID string // stable client identity for attachments/reconnect
}

// ErrClosed is returned after the client is closed.
var ErrClosed = errors.New("client: closed")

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
	// orphan frames arrive before Subscribe() registers the stream (the
	// server pump starts sending replay immediately); they are buffered
	// here and drained on registration.
	orphans map[uint64][]events.Envelope

	closed atomic.Bool
}

// New builds a client over an established wire.
func New(w wire, opts Options) *Client {
	if opts.ClientID == "" {
		opts.ClientID = "sdk-" + fmt.Sprintf("%d", time.Now().UnixNano())
	}
	c := &Client{wire: w, opts: opts, pending: map[int64]chan json.RawMessage{}, subs: map[uint64]*EventStream{}, orphans: map[uint64][]events.Envelope{}}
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
	conn, _, err := dialer.DialContext(ctx, u, h)
	if err != nil {
		return nil, fmt.Errorf("client: dial ws %s: %w", rawURL, err)
	}
	return New(&wsWire{conn: conn}, opts), nil
}

// DialHTTP connects over the HTTP transport (polling subscriptions).
func DialHTTP(ctx context.Context, baseURL string, opts Options) (*Client, error) {
	baseURL = strings.TrimSuffix(baseURL, "/")
	w := &httpWire{baseURL: baseURL, opts: opts, hc: &http.Client{Timeout: 30 * time.Second}}
	if _, err := w.post(ctx, "runtime.health", map[string]any{}); err != nil {
		return nil, fmt.Errorf("client: dial http %s: %w", baseURL, err)
	}
	return New(w, opts), nil
}

// ClientID returns this client's identity (attachment key).
func (c *Client) ClientID() string { return c.opts.ClientID }

// Close terminates the connection and all subscriptions.
func (c *Client) Close() error {
	if c.closed.CompareAndSwap(false, true) {
		// Snapshot under the lock, then close streams WITHOUT holding it:
		// closeOnce re-acquires subsMu internally.
		c.subsMu.Lock()
		streams := make([]*EventStream, 0, len(c.subs))
		for _, s := range c.subs {
			streams = append(streams, s)
		}
		c.subs = map[uint64]*EventStream{}
		c.subsMu.Unlock()
		for _, s := range streams {
			s.closeOnce()
		}
		c.mu.Lock()
		for id, ch := range c.pending {
			close(ch)
			delete(c.pending, id)
		}
		c.mu.Unlock()
		return c.wire.close()
	}
	return nil
}

// Do executes one JSON-RPC call.
func (c *Client) Do(ctx context.Context, method string, params any, result any) error {
	if c.closed.Load() {
		return ErrClosed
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

	ch := make(chan json.RawMessage, 1)
	c.mu.Lock()
	c.pending[id] = ch
	c.mu.Unlock()
	if err := c.wire.send(raw); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return fmt.Errorf("client: send: %w", err)
	}
	select {
	case respRaw, ok := <-ch:
		if !ok {
			return ErrClosed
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
		return &RPCError{Code: resp.Error.Code, Message: resp.Error.Message}
	}
	if result != nil && resp.Result != nil {
		b, _ := json.Marshal(resp.Result)
		if err := json.Unmarshal(b, result); err != nil {
			return fmt.Errorf("client: decode result: %w", err)
		}
	}
	return nil
}

// readLoop dispatches responses and event notifications.
func (c *Client) readLoop() {
	for {
		raw, err := c.wire.receive()
		if err != nil {
			c.closed.Store(true)
			c.mu.Lock()
			for id, ch := range c.pending {
				close(ch)
				delete(c.pending, id)
			}
			c.mu.Unlock()
			return
		}
		var probe struct {
			ID     *json.RawMessage `json:"id"`
			Method string           `json:"method"`
			Params json.RawMessage  `json:"params"`
			Result json.RawMessage  `json:"result"`
			Error  *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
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
		if probe.Method == "event" {
			var frame struct {
				SubscriptionID uint64          `json:"subscription_id"`
				Envelope       events.Envelope `json:"envelope"`
			}
			if json.Unmarshal(probe.Params, &frame) == nil {
				c.subsMu.Lock()
				if s, ok := c.subs[frame.SubscriptionID]; ok {
					s.enqueue(frame.Envelope)
				} else if len(c.orphans[frame.SubscriptionID]) < 4096 {
					c.orphans[frame.SubscriptionID] = append(c.orphans[frame.SubscriptionID], frame.Envelope)
				}
				c.subsMu.Unlock()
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
func IsNotFound(err error) bool {
	var re *RPCError
	if errors.As(err, &re) {
		return re.Code == jsonrpc.CodeNotFound
	}
	return false
}

// ---- typed helpers ----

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

// Subscribe opens a live event stream from a cursor. Over HTTP it falls
// back to polling events.replay; gaps remain detectable via sequence
// numbers (see docs/protocol.md).
func (c *Client) Subscribe(ctx context.Context, sessionID string, cursor int64, buffer int) (*EventStream, error) {
	if c.pollMode {
		return c.pollSubscribe(ctx, sessionID, cursor)
	}
	var out struct {
		SubscriptionID uint64 `json:"subscription_id"`
		Cursor         int64  `json:"cursor"`
	}
	params := map[string]any{"session_id": sessionID, "cursor": cursor, "buffer": buffer}
	if err := c.Do(ctx, "events.subscribe", params, &out); err != nil {
		return nil, err
	}
	s := &EventStream{
		C:       make(chan events.Envelope, max(buffer, 16)),
		id:      out.SubscriptionID,
		client:  c,
		session: sessionID,
		done:    make(chan struct{}),
	}
	s.cursor.Store(cursor)
	c.subsMu.Lock()
	c.subs[out.SubscriptionID] = s
	// Drain frames that raced ahead of the registration (server pumps
	// start replay before the subscribe response is written).
	for _, env := range c.orphans[out.SubscriptionID] {
		s.enqueue(env)
	}
	delete(c.orphans, out.SubscriptionID)
	c.subsMu.Unlock()
	return s, nil
}

// EventStream is a live event subscription with cursor tracking. The
// cursor is atomic: the read loop advances it while the consumer reads.
type EventStream struct {
	C       chan events.Envelope
	id      uint64
	cursor  atomic.Int64
	client  *Client
	session string
	close   sync.Once
	done    chan struct{}
}

func (s *EventStream) enqueue(env events.Envelope) {
	select {
	case s.C <- env:
		if env.Sequence > s.cursor.Load() {
			s.cursor.Store(env.Sequence)
		}
	default:
		// Local buffer overflow: the consumer is behind; record the gap.
		// Durable events remain retrievable via Replay from Cursor().
	}
}

// Cursor returns the highest sequence delivered so far.
func (s *EventStream) Cursor() int64 { return s.cursor.Load() }

// Next blocks for the next event; ok=false when closed or ctx cancelled.
// Next blocks for the next event; ok=false when closed or ctx cancelled.
// After Unsubscribe the channel is closed: buffered events drain first,
// then Next reports ok=false (a closed channel is always "ready", so the
// ok flag must be checked explicitly).
func (s *EventStream) Next(ctx context.Context) (events.Envelope, bool) {
	for {
		select {
		case env, ok := <-s.C:
			if !ok {
				return events.Envelope{}, false
			}
			return env, true
		case <-s.done:
			// Draining: keep reading until the channel itself closes.
			select {
			case env, ok := <-s.C:
				if !ok {
					return events.Envelope{}, false
				}
				return env, true
			default:
				return events.Envelope{}, false
			}
		case <-ctx.Done():
			return events.Envelope{}, false
		}
	}
}

// Unsubscribe closes the subscription.
func (s *EventStream) Unsubscribe() {
	s.closeOnce()
}

func (s *EventStream) closeOnce() {
	s.close.Do(func() {
		if s.client != nil && !s.client.closed.Load() && !s.client.pollMode && s.id != 0 {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = s.client.Do(ctx, "events.unsubscribe", map[string]any{"subscription_id": s.id}, nil)
		}
		if s.client != nil {
			s.client.subsMu.Lock()
			delete(s.client.subs, s.id)
			s.client.subsMu.Unlock()
		}
		close(s.C)
		if s.done == nil {
			s.done = make(chan struct{})
		}
		close(s.done)
	})
}

// pollSubscribe implements subscriptions over HTTP by replay polling.
func (c *Client) pollSubscribe(ctx context.Context, sessionID string, cursor int64) (*EventStream, error) {
	s := &EventStream{
		C:       make(chan events.Envelope, 64),
		client:  c,
		session: sessionID,
		done:    make(chan struct{}),
	}
	s.cursor.Store(cursor)
	c.subsMu.Lock()
	c.subs[0] = s
	c.subsMu.Unlock()
	go func() {
		ticker := time.NewTicker(150 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				var page struct {
					Events []events.Envelope `json:"events"`
					Cursor int64             `json:"cursor"`
				}
				err := c.Do(ctx, "events.replay", map[string]any{
					"session_id": sessionID, "after": s.cursor.Load(), "limit": 256,
				}, &page)
				if err != nil {
					continue
				}
				for _, env := range page.Events {
					if env.Sequence > s.cursor.Load() {
						s.enqueue(env)
					}
				}
				if page.Cursor > s.cursor.Load() {
					s.cursor.Store(page.Cursor)
				}
			}
		}
	}()
	return s, nil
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
