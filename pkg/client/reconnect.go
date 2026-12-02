package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// Backoff paces redial attempts of a reconnecting SessionStream.
type Backoff struct {
	// Initial is the wait before the first redial (default 100ms).
	Initial time.Duration
	// Max caps the wait (default 5s).
	Max time.Duration
	// Multiplier grows the wait per attempt (default 2).
	Multiplier float64
	// MaxAttempts bounds consecutive failed dials before the stream
	// gives up (0 = keep trying until Close).
	MaxAttempts int
}

// Delay returns the wait before redial attempt n (1-based).
func (b Backoff) Delay(n int) time.Duration {
	d, max, mul := b.Initial, b.Max, b.Multiplier
	if d <= 0 {
		d = 100 * time.Millisecond
	}
	if max <= 0 {
		max = 5 * time.Second
	}
	if mul < 1 {
		mul = 2
	}
	for i := 1; i < n && d < max; i++ {
		d = time.Duration(float64(d) * mul)
	}
	if d > max {
		d = max
	}
	return d
}

// Dialer opens a new connection to the daemon.
type Dialer func(ctx context.Context) (*Client, error)

// UnixDialer dials the Unix socket transport with opts. Give opts a
// fixed ClientID so attachments survive reconnects.
func UnixDialer(path string, opts Options) Dialer {
	return func(ctx context.Context) (*Client, error) { return DialUnix(ctx, path, opts) }
}

// WSDialer dials the WebSocket transport with opts.
func WSDialer(url string, opts Options) Dialer {
	return func(ctx context.Context) (*Client, error) { return DialWS(ctx, url, opts) }
}

// SessionStreamOptions configure OpenSessionStream.
type SessionStreamOptions struct {
	// SessionID is the session to follow (required).
	SessionID string
	// Role, when set, attaches the client with this role before
	// subscribing, and re-attaches every new connection (same ClientID,
	// same role) after a reconnect.
	Role string
	// Cursor: durable events with a higher sequence are delivered.
	Cursor int64
	// Buffer sizes the stream's channel (default 256).
	Buffer int
	// Reconnect redials with Dial when the connection is lost, then
	// re-attaches and resubscribes from the last delivered durable
	// sequence. Without it the stream ends with the connection.
	Reconnect bool
	// Backoff paces redials.
	Backoff Backoff
	// Dial opens connections. Required with Reconnect, or when
	// OpenSessionStream is given no client.
	Dial Dialer
	// OnReconnect runs on every new connection after the re-attach and
	// before the resubscribe (e.g. to re-attach other sessions). An
	// error counts as a failed attempt.
	OnReconnect func(ctx context.Context, c *Client) error
}

// SessionStream follows one session's events across reconnects.
//
// Durable events reach C exactly once and in sequence order, also across
// connection losses and daemon restarts: every new subscription starts
// at the last delivered sequence, sequences already delivered are
// dropped, and a gap is filled from events.replay before later events
// are delivered. Ephemeral events of the live connection are passed
// through (and may be missed while disconnected).
//
// With Reconnect the stream emits synthetic events (Sequence 0, payload
// ClientEvent): client.disconnected when the connection is lost,
// client.reconnected once a new connection is attached and subscribed,
// and client.backfilled after the durable events committed while
// disconnected (or recovered for a gap) have been delivered.
type SessionStream struct {
	C chan Envelope

	opts    SessionStreamOptions
	session string

	mu      sync.Mutex
	client  *Client
	owned   []*Client // clients the stream dialed (closed by Close)
	cur     *EventStream
	ready   chan struct{} // closed while a connection is usable
	lastErr error

	cursor     atomic.Int64
	reconnects atomic.Int64
	// backfillTo: deliver client.backfilled once the cursor reaches it.
	backfillFrom, backfillTo int64

	closeOnce sync.Once
	done      chan struct{}
	finished  chan struct{}
	errMu     sync.Mutex
	err       error
}

// ErrNoDialer is returned when a reconnecting stream has no Dial.
var ErrNoDialer = errors.New("client: SessionStream needs Dial to (re)connect")

// OpenSessionStream attaches (when Role is set), subscribes and starts
// following a session. c is the initial connection; nil dials one with
// opts.Dial. The stream never closes c; it closes the connections it
// dialed itself when it ends.
func OpenSessionStream(ctx context.Context, c *Client, opts SessionStreamOptions) (*SessionStream, error) {
	if opts.SessionID == "" {
		return nil, errors.New("client: SessionStream needs a session id")
	}
	if opts.Reconnect && opts.Dial == nil {
		return nil, ErrNoDialer
	}
	buf := opts.Buffer
	if buf <= 0 {
		buf = 256
	}
	s := &SessionStream{
		C:        make(chan Envelope, buf),
		opts:     opts,
		session:  opts.SessionID,
		done:     make(chan struct{}),
		finished: make(chan struct{}),
	}
	s.cursor.Store(opts.Cursor)
	if c == nil {
		if opts.Dial == nil {
			return nil, ErrNoDialer
		}
		var err error
		if c, err = opts.Dial(ctx); err != nil {
			return nil, err
		}
		s.owned = append(s.owned, c)
	}
	es, err := s.connect(ctx, c, false)
	if err != nil {
		s.closeOwned()
		return nil, err
	}
	s.setConn(c, es)
	go s.run()
	return s, nil
}

// connect attaches (optionally), runs OnReconnect, and subscribes c from
// the cursor.
func (s *SessionStream) connect(ctx context.Context, c *Client, reconnect bool) (*EventStream, error) {
	if s.opts.Role != "" {
		if _, err := c.Attach(ctx, s.session, s.opts.Role); err != nil {
			return nil, fmt.Errorf("client: attach %s as %s: %w", s.session, s.opts.Role, err)
		}
	}
	if reconnect && s.opts.OnReconnect != nil {
		if err := s.opts.OnReconnect(ctx, c); err != nil {
			return nil, err
		}
	}
	return c.Subscribe(ctx, s.session, s.cursor.Load(), cap(s.C))
}

func (s *SessionStream) setConn(c *Client, es *EventStream) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.client, s.cur = c, es
	if s.ready == nil {
		s.ready = make(chan struct{})
	}
	select {
	case <-s.ready:
	default:
		close(s.ready)
	}
}

func (s *SessionStream) clearConn() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cur = nil
	select {
	case <-s.ready:
		s.ready = make(chan struct{})
	default:
	}
}

func (s *SessionStream) closed() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// forward outcomes.
type fwdResult int

const (
	fwdEnded fwdResult = iota // the subscription ended: inspect its Err
	fwdStop                   // the stream is closing
	fwdResub                  // a gap could not be filled: resubscribe
)

// run forwards events and reconnects until Close or a terminal error.
func (s *SessionStream) run() {
	defer close(s.finished)
	defer close(s.C)
	defer s.closeOwned()
	for {
		s.mu.Lock()
		es, c := s.cur, s.client
		s.mu.Unlock()
		res := s.forward(es)
		if res == fwdStop || s.closed() {
			return
		}
		var cause error
		if res == fwdResub {
			cause = ErrStreamGap
		} else {
			cause = es.Err()
			if cause == nil {
				// Unsubscribed or the client was closed by its owner.
				s.finish(ErrClosed)
				return
			}
		}
		if !s.opts.Reconnect {
			s.finish(cause)
			return
		}
		s.clearConn()
		if !errors.Is(cause, ErrConnectionLost) && c.Err() == nil {
			// The connection is alive but the subscription ended
			// (closed by the server, overflow, unrecoverable gap):
			// resubscribe from the cursor on the same connection.
			ctx, cancel := s.opCtx()
			next, err := s.connect(ctx, c, false)
			cancel()
			if err == nil {
				s.setConn(c, next)
				continue
			}
			if permanent(err) {
				s.finish(fmt.Errorf("%w; resubscribe: %v", cause, err))
				return
			}
			cause = err
		}
		if !s.emit(EventClientDisconnected, ClientEvent{Cursor: s.cursor.Load(), Reason: cause.Error()}) {
			return
		}
		if !s.redial() {
			return
		}
	}
}

// permanent reports errors a reconnect cannot cure (the session is gone
// or the client may not attach).
func permanent(err error) bool {
	var re *RPCError
	if !errors.As(err, &re) {
		return false
	}
	switch re.Code {
	case -32001, -32004, -32000, -32602: // not found, denied, unauthorized, invalid params
		return true
	}
	return false
}

// forward drains one subscription into C.
func (s *SessionStream) forward(es *EventStream) fwdResult {
	for {
		select {
		case env, ok := <-es.C:
			if !ok {
				return fwdEnded
			}
			if r, cont := s.handle(env); !cont {
				if r == fwdResub {
					es.Unsubscribe()
				}
				return r
			}
		case <-s.done:
			es.Unsubscribe()
			return fwdStop
		}
	}
}

// handle enforces sequence continuity for durable events. cont=false
// ends forwarding with r.
func (s *SessionStream) handle(env Envelope) (r fwdResult, cont bool) {
	if env.Sequence <= 0 {
		return fwdStop, s.send(env)
	}
	last := s.cursor.Load()
	if env.Sequence <= last {
		return fwdEnded, true // already delivered
	}
	if env.Sequence > last+1 {
		if r, ok := s.fill(last, env.Sequence-1); !ok {
			return r, false
		}
		if env.Sequence <= s.cursor.Load() {
			return fwdEnded, true
		}
	}
	return fwdStop, s.deliverDurable(env)
}

func (s *SessionStream) deliverDurable(env Envelope) bool {
	if !s.send(env) {
		return false
	}
	s.cursor.Store(env.Sequence)
	if s.backfillTo > 0 && env.Sequence >= s.backfillTo {
		from, to := s.backfillFrom, s.backfillTo
		s.backfillFrom, s.backfillTo = 0, 0
		return s.emit(EventClientBackfilled, ClientEvent{Cursor: env.Sequence, From: from, To: to, Count: int(to - from)})
	}
	return true
}

// fill replays (from, to] from the store before a later event is
// delivered. ok=false: stop (fwdStop) or resubscribe (fwdResub).
func (s *SessionStream) fill(from, to int64) (fwdResult, bool) {
	s.mu.Lock()
	c := s.client
	s.mu.Unlock()
	ctx, cancel := s.opCtx()
	defer cancel()
	n := 0
	for s.cursor.Load() < to {
		page, err := c.EventsReplay(ctx, s.session, s.cursor.Load(), replayPageSize)
		if s.closed() {
			return fwdStop, false
		}
		if err != nil || len(page.Events) == 0 || page.Events[0].Sequence != s.cursor.Load()+1 {
			return fwdResub, false
		}
		for _, e := range page.Events {
			if e.Sequence > to {
				break
			}
			if e.Sequence != s.cursor.Load()+1 {
				return fwdResub, false
			}
			if !s.send(e) {
				return fwdStop, false
			}
			s.cursor.Store(e.Sequence)
			n++
		}
	}
	if !s.emit(EventClientBackfilled, ClientEvent{Cursor: s.cursor.Load(), From: from, To: to, Count: n}) {
		return fwdStop, false
	}
	return fwdEnded, true
}

// redial reconnects with backoff; false = gave up or closed.
func (s *SessionStream) redial() bool {
	var lastErr error
	for attempt := 1; ; attempt++ {
		if max := s.opts.Backoff.MaxAttempts; max > 0 && attempt > max {
			s.finish(fmt.Errorf("client: reconnect gave up after %d attempts: %w", max, lastErr))
			return false
		}
		select {
		case <-time.After(s.opts.Backoff.Delay(attempt)):
		case <-s.done:
			return false
		}
		ctx, cancel := s.opCtx()
		c, err := s.opts.Dial(ctx)
		if err != nil {
			cancel()
			lastErr = err
			continue
		}
		latest, _, lerr := c.EventsLatest(ctx, s.session)
		var es *EventStream
		if lerr == nil {
			es, err = s.connect(ctx, c, true)
		} else {
			err = lerr
		}
		cancel()
		if err != nil {
			_ = c.Close()
			if permanent(err) {
				s.finish(fmt.Errorf("client: reconnect: %w", err))
				return false
			}
			lastErr = err
			continue
		}
		s.mu.Lock()
		s.owned = append(s.owned, c)
		s.mu.Unlock()
		if s.closed() {
			es.Unsubscribe()
			return false
		}
		s.setConn(c, es)
		s.reconnects.Add(1)
		cursor := s.cursor.Load()
		if latest > cursor {
			s.backfillFrom, s.backfillTo = cursor, latest
		}
		return s.emit(EventClientReconnected, ClientEvent{Cursor: cursor, Attempts: attempt})
	}
}

// emit sends a synthetic client.* event.
func (s *SessionStream) emit(typ string, ev ClientEvent) bool {
	payload, _ := json.Marshal(ev)
	return s.send(Envelope{Type: typ, SessionID: s.session, OccurredAt: time.Now().UTC(), Payload: payload})
}

func (s *SessionStream) send(env Envelope) bool {
	select {
	case s.C <- env:
		return true
	case <-s.done:
		return false
	}
}

func (s *SessionStream) opCtx() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), streamOpTimeout)
	go func() {
		select {
		case <-s.done:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}

func (s *SessionStream) finish(err error) {
	s.errMu.Lock()
	if s.err == nil {
		s.err = err
	}
	s.errMu.Unlock()
	s.closeOnce.Do(func() { close(s.done) })
}

func (s *SessionStream) closeOwned() {
	s.mu.Lock()
	owned := s.owned
	s.owned = nil
	s.mu.Unlock()
	for _, c := range owned {
		_ = c.Close()
	}
}

// Close stops the stream and closes the connections it dialed. Err
// stays nil.
func (s *SessionStream) Close() error {
	s.closeOnce.Do(func() { close(s.done) })
	s.mu.Lock()
	es := s.cur
	s.mu.Unlock()
	if es != nil {
		es.Unsubscribe()
	}
	<-s.finished
	return nil
}

// Next blocks for the next event; ok=false when the stream ended (see
// Err) or ctx is done.
func (s *SessionStream) Next(ctx context.Context) (Envelope, bool) {
	select {
	case env, ok := <-s.C:
		return env, ok
	case <-ctx.Done():
		return Envelope{}, false
	}
}

// Err reports why the stream ended: nil while it runs and after Close.
func (s *SessionStream) Err() error {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	return s.err
}

// Done is closed once the stream has ended and C is closed.
func (s *SessionStream) Done() <-chan struct{} { return s.finished }

// Cursor is the last durable sequence delivered to C.
func (s *SessionStream) Cursor() int64 { return s.cursor.Load() }

// Reconnects counts successful reconnects.
func (s *SessionStream) Reconnects() int64 { return s.reconnects.Load() }

// Client returns the current connection (it may be dead while the
// stream reconnects; see Connected).
func (s *SessionStream) Client() *Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.client
}

// Connected waits until the stream has a usable connection and returns
// it.
func (s *SessionStream) Connected(ctx context.Context) (*Client, error) {
	for {
		s.mu.Lock()
		ready, c := s.ready, s.client
		s.mu.Unlock()
		select {
		case <-ready:
			if c.Err() == nil {
				return c, nil
			}
			// Lost but not yet noticed by run(): wait for the swap.
			select {
			case <-time.After(10 * time.Millisecond):
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-s.finished:
				return nil, s.endErr()
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-s.finished:
			return nil, s.endErr()
		}
	}
}

func (s *SessionStream) endErr() error {
	if err := s.Err(); err != nil {
		return err
	}
	return ErrClosed
}

// Do runs one call on the current connection, waiting for a reconnect
// when the stream is between connections. It does not retry a call
// that fails because the connection was lost (calls are not all
// idempotent); retry with an idempotency key where the method has one.
func (s *SessionStream) Do(ctx context.Context, method string, params, result any) error {
	c, err := s.Connected(ctx)
	if err != nil {
		return err
	}
	return c.Do(ctx, method, params, result)
}
