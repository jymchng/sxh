package daemonlink

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/pkg/client"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// Options configure a real Link.
type Options struct {
	Socket   string
	ClientID string // stable per TUI process: re-attach after reconnect uses it
	// Dial overrides the dialer (tests); defaults to client.DialUnix.
	Dial func(ctx context.Context, socket string, o client.Options) (*client.Client, error)
	// RPCTimeout bounds every call (default 15s).
	RPCTimeout time.Duration
	// SubmitTimeout bounds turn.submit (default SubmitTimeout).
	SubmitTimeout time.Duration
	// Heartbeat is the liveness probe interval (default 1s). The SDK has no
	// disconnect signal, so a failing runtime.health marks the link down.
	Heartbeat time.Duration
	// Backoff overrides the reconnect schedule (tests).
	Backoff func(attempt int) time.Duration
	// Coalesce is the longest an event batch is held while events keep
	// arriving (default 16ms); a batch is sent as soon as the stream has
	// nothing more queued.
	Coalesce time.Duration
	// Quiet is how long a lost connection is retried quietly before the
	// link reports it (ConnReconnecting): a daemon restart closes every
	// connection for a moment while the sockets stay, and the link
	// resumes on the same paths within it (default 2s). Calls made
	// meanwhile wait for the resumed connection.
	Quiet time.Duration
	// Respawn starts the daemon again when its socket refuses
	// connections (it crashed or was killed); nil only redials. The TUI
	// passes autostart here.
	Respawn func(ctx context.Context) error
	// ModelRequesting asks for the optional model.requesting events
	// (sxh -p writes Claude Code's system/status "requesting" from them);
	// the TUI does not use them and leaves it off.
	ModelRequesting bool
}

// quietRetry paces redials inside the quiet window.
const quietRetry = 100 * time.Millisecond

// Client is the real Link over a Unix socket.
type Client struct {
	opts Options

	mu       sync.Mutex
	redialMu sync.Mutex // one redial at a time
	c        *client.Client
	attached map[string]Role // session -> role, re-sent after reconnect
	// keys are the key variables of this shell each session was given
	// (session.keys.set, OWN-100), sent again after a reconnect: a
	// restarted daemon keeps no session keys.
	keys   map[string]map[string]string
	closed bool
	// sess holds the session sockets in use (feature session_sockets):
	// the attached session's stream, snapshot and turn calls ride its own
	// connection, so another session's traffic never delays them and
	// theirs never delays the control connection (hub, global feed).
	sess map[string]*sessionConn
	// noSnapshotAll is set once the daemon answered session.snapshot
	// without the history (no session_snapshot_tail): Attach then loads
	// it with the older five calls.
	noSnapshotAll atomic.Bool
	// untrusted holds the workspaces the user accepted for this run
	// only (the home folder's trust dialog): CreateSession passes
	// untrusted "allow" for them.
	untrusted map[string]bool
	// interactive: a person sits at this client (SetInteractive).
	interactive bool
	// unsaved: the sessions this client creates are not saved
	// (SetNoPersistence); created are their ids.
	unsaved bool
	created []string
	// prefsChanged carries the keys of client.prefs.changed
	// notifications (PrefsChanges).
	prefsChanged chan string
	// primes holds session.open's answers (open.go).
	primes primeSet
}

// sessionConn is the connection to one session's socket.
type sessionConn struct {
	sock client.SessionSocket
	c    *client.Client // nil while down
}

var _ Link = (*Client)(nil)

// Dial connects to sxh-daemon. It does not autostart the daemon (see
// EnsureDaemon).
func Dial(ctx context.Context, o Options) (*Client, error) {
	if o.Dial == nil {
		o.Dial = client.DialUnix
	}
	if o.RPCTimeout <= 0 {
		o.RPCTimeout = 15 * time.Second
	}
	if o.SubmitTimeout <= 0 {
		o.SubmitTimeout = max(SubmitTimeout, o.RPCTimeout)
	}
	if o.Heartbeat <= 0 {
		o.Heartbeat = time.Second
	}
	if o.Backoff == nil {
		o.Backoff = DefaultBackoff
	}
	if o.Coalesce <= 0 {
		o.Coalesce = 16 * time.Millisecond
	}
	if o.Quiet <= 0 {
		o.Quiet = 2 * time.Second
	}
	l := &Client{opts: o, attached: map[string]Role{}, sess: map[string]*sessionConn{}, prefsChanged: make(chan string, 8)}
	c, err := o.Dial(ctx, o.Socket, client.Options{Token: os.Getenv("SXH_AUTH_TOKEN"), ClientID: o.ClientID, OnNotification: l.notified, CompactDeltas: true, ContextEvents: true, ModelRequestingEvents: o.ModelRequesting})
	if err != nil {
		return nil, err
	}
	l.c = c
	return l, nil
}

// ClientID returns the stable client identity.
func (l *Client) ClientID() string { return l.opts.ClientID }

// conn returns the live SDK client or ErrDisconnected.
func (l *Client) conn() (*client.Client, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil, client.ErrClosed
	}
	if l.c != nil {
		select {
		case <-l.c.Done():
			l.c = nil // the daemon closed it (a restart, a crash)
		default:
		}
	}
	if l.c == nil {
		return nil, ErrDisconnected
	}
	return l.c, nil
}

// await returns get's connection; while it is down, it redials the
// control socket and waits for the connection to come back, up to the
// quiet window: across a daemon restart a call waits for the resumed
// connection instead of failing.
func (l *Client) await(ctx context.Context, get func() (*client.Client, error)) (*client.Client, error) {
	c, err := get()
	if !errors.Is(err, ErrDisconnected) {
		return c, err
	}
	deadline := time.Now().Add(l.opts.Quiet)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		_ = l.redialControl(ctx, false)
		if c, err = get(); !errors.Is(err, ErrDisconnected) {
			return c, err
		}
		select {
		case <-ctx.Done():
		case <-time.After(50 * time.Millisecond):
		}
	}
	return c, err
}

// longCallKey marks a context whose calls have no RPCTimeout.
type longCallKey struct{}

// LongCall makes the calls made with ctx wait past RPCTimeout, for a
// method that works for minutes (commands.builtin_prompt of /insights);
// the caller bounds it by cancelling ctx.
func LongCall(ctx context.Context) context.Context {
	return context.WithValue(ctx, longCallKey{}, true)
}

// do performs one RPC with the default timeout, translating SDK errors.
func (l *Client) do(ctx context.Context, method string, params, result any) error {
	if ok, err := l.fromPrimes(ctx, method, params, result); ok {
		return err
	}
	return l.doWire(ctx, method, params, result)
}

// doWire performs one RPC on the control connection, never from kept
// answers.
func (l *Client) doWire(ctx context.Context, method string, params, result any) error {
	c, err := l.await(ctx, l.conn)
	if err != nil {
		return err
	}
	cancel := context.CancelFunc(func() {})
	if ctx.Value(longCallKey{}) == nil {
		ctx, cancel = context.WithTimeout(ctx, l.opts.RPCTimeout)
	}
	defer cancel()
	return translate(method, c.Do(ctx, method, params, result))
}

func translate(method string, err error) error {
	if err == nil {
		return nil
	}
	var re *client.RPCError
	if errors.As(err, &re) {
		return &RPCError{Method: method, Code: re.Code, Message: re.Message, Data: re.Data}
	}
	if errors.Is(err, client.ErrClosed) {
		return ErrDisconnected
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%s: sxh-daemon did not answer in time", method)
	}
	return err
}

// Call performs an arbitrary RPC.
func (l *Client) Call(ctx context.Context, method string, params, result any) error {
	return l.do(ctx, method, params, result)
}

// Capabilities probes runtime.capabilities.
func (l *Client) Capabilities(ctx context.Context) (Capabilities, error) {
	var out struct {
		ProtocolVersion string     `json:"protocol_version"`
		Version         string     `json:"version"`
		Methods         []string   `json:"methods"`
		Features        []string   `json:"features"`
		Roles           []string   `json:"roles"`
		Runtime         RuntimeDir `json:"runtime"`
	}
	if err := l.do(ctx, "runtime.capabilities", map[string]any{}, &out); err != nil {
		return Capabilities{}, err
	}
	c := CapabilitiesFrom(out.Version, out.Methods, out.Features)
	c.ProtocolVersion, c.Roles, c.Runtime = out.ProtocolVersion, out.Roles, out.Runtime
	return c, nil
}

// Health calls runtime.health.
func (l *Client) Health(ctx context.Context) (Health, error) {
	var h Health
	err := l.do(ctx, "runtime.health", map[string]any{}, &h)
	return h, err
}

// Sessions lists sessions.
func (l *Client) Sessions(ctx context.Context, f SessionFilter) ([]state.SessionInfo, error) {
	params := map[string]any{}
	if f.Status != "" {
		params["status"] = f.Status
	}
	if f.Limit > 0 {
		params["limit"] = f.Limit
	}
	var out struct {
		Sessions []state.SessionInfo `json:"sessions"`
	}
	err := l.do(ctx, "session.list", params, &out)
	return out.Sessions, err
}

// Session fetches one session.
func (l *Client) Session(ctx context.Context, id string) (state.SessionInfo, error) {
	var s state.SessionInfo
	err := l.do(ctx, "session.get", map[string]any{"session_id": id}, &s)
	return s, err
}

// clearedFromKey carries the session a /clear replaces.
type clearedFromKey struct{}

// ClearedFrom marks ctx so that CreateSession makes the session that
// replaces id on /clear (session.create {cleared_from}, feature
// session_create_cleared_from): the mods stay loaded and move to it.
func ClearedFrom(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, clearedFromKey{}, id)
}

// exitReasonKey marks a context whose Detach ends the client's run.
type exitReasonKey struct{}

// ExitReason marks ctx so that Detach tells the daemon the client is
// leaving the session for good (session.detach {reason}, feature
// session_detach_reason): when no other client stays attached, the
// session's mods end with session.end and this reason, as Claude Code's
// do when it exits ("prompt_input_exit" after an interactive run,
// "other" after a headless one).
func ExitReason(ctx context.Context, reason string) context.Context {
	if reason == "" {
		return ctx
	}
	return context.WithValue(ctx, exitReasonKey{}, reason)
}

// loadModsKey marks a context whose Attach loads the session's mods.
type loadModsKey struct{}

// LoadMods marks ctx so that Attach asks the daemon to load the
// session's mods now (session.attach {load_mods}, feature
// session_attach_load_mods), as Claude Code loads them when it starts:
// the terminal that runs the session asks, a viewer does not.
func LoadMods(ctx context.Context) context.Context {
	return context.WithValue(ctx, loadModsKey{}, true)
}

// userNamedKey marks a context whose CreateSession name is the user's.
type userNamedKey struct{}

// UserNamed marks ctx so that CreateSession records its name as the
// user's own (session.create {name_source: "user"}, feature
// session_create_name_source): the name given with sxh --name, shown on
// the prompt box's rule as Claude Code shows it. named false returns ctx.
func UserNamed(ctx context.Context, named bool) context.Context {
	if !named {
		return ctx
	}
	return context.WithValue(ctx, userNamedKey{}, true)
}

// CreateSession creates a session. The daemon requires a name; an empty
// one becomes DefaultSessionName(workspace).
func (l *Client) CreateSession(ctx context.Context, name, workspace, idemKey string) (state.SessionInfo, error) {
	var s state.SessionInfo
	err := l.do(ctx, "session.create", l.createParams(ctx, name, workspace, idemKey), &s)
	if err == nil {
		l.noteCreated(s.ID)
	}
	return s, err
}

// SetNoPersistence makes the sessions this client creates from now on
// unsaved ones (session.create {no_persistence}, feature
// session_no_persistence): Claude Code's --no-session-persistence and
// CLAUDE_CODE_SKIP_PROMPT_HISTORY. The caller deletes them when it
// leaves (Unsaved).
func (l *Client) SetNoPersistence(v bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.unsaved = v
}

// Unsaved are the sessions this client created unsaved.
func (l *Client) Unsaved() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.created...)
}

// noteCreated records a session this client created unsaved.
func (l *Client) noteCreated(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.unsaved && id != "" {
		l.created = append(l.created, id)
	}
}

// createParams are the params of CreateSession's session.create.
func (l *Client) createParams(ctx context.Context, name, workspace, idemKey string) map[string]any {
	userNamed := name != "" && ctx.Value(userNamedKey{}) != nil
	if name == "" {
		name = DefaultSessionName(workspace, time.Now())
	}
	params := map[string]any{"name": name, "workspace_path": workspace, "idempotency_key": idemKey}
	if userNamed {
		params["name_source"] = "user"
	}
	if from, _ := ctx.Value(clearedFromKey{}).(string); from != "" {
		params["cleared_from"] = from
	}
	l.mu.Lock()
	if l.untrusted[workspace] {
		params["untrusted"] = "allow"
	}
	if l.interactive {
		params["interactive"] = true
	}
	if l.unsaved {
		params["no_persistence"] = true
	}
	l.mu.Unlock()
	return params
}

// SetInteractive marks the client as one a person sits at: sessions it
// creates start in the auto permission mode when nothing chose a mode
// (session.create {interactive}, feature auto_mode), as Claude Code's
// interactive sessions do. A print or piped run leaves it off.
func (l *Client) SetInteractive(v bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.interactive = v
}

// AllowUntrusted makes CreateSession create sessions in workspace with
// untrusted "allow" for the life of this link: the user said Yes to a
// trust question whose answer is not recorded (the home folder, as in
// Claude Code "Yes lasts for this session only"). The workspace stays
// untrusted in the daemon.
func (l *Client) AllowUntrusted(workspace string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.untrusted == nil {
		l.untrusted = map[string]bool{}
	}
	l.untrusted[workspace] = true
}

func (l *Client) attach(ctx context.Context, sessionID string, role Role) error {
	_, err := l.attachOn(ctx, nil, sessionID, role)
	return err
}

// attachOn attaches on c (nil: the control connection) and returns the
// session socket the daemon offered, if any.
func (l *Client) attachOn(ctx context.Context, c *client.Client, sessionID string, role Role) (client.SessionSocket, error) {
	var out map[string]any
	params := l.attachParams(ctx, sessionID, role)
	if c == nil {
		// Never await here: redialControl attaches through this.
		var err error
		if c, err = l.conn(); err != nil {
			return client.SessionSocket{}, err
		}
	}
	if ctl, _ := l.conn(); c == ctl {
		// The launch's attach may come from session.open (open.go).
		if ok, err := l.fromPrimes(ctx, "session.attach", params, &out); ok {
			if err != nil {
				return client.SessionSocket{}, err
			}
			ss, _ := client.SessionSocketFrom(out)
			return ss, nil
		}
	}
	rctx, cancel := context.WithTimeout(ctx, l.opts.RPCTimeout)
	err := translate("session.attach", c.Do(rctx, "session.attach", params, &out))
	cancel()
	if err != nil {
		return client.SessionSocket{}, err
	}
	ss, _ := client.SessionSocketFrom(out)
	return ss, nil
}

// attachParams are the params of the link's session.attach.
func (l *Client) attachParams(ctx context.Context, sessionID string, role Role) map[string]any {
	// Compact delta frames (PERF-WIRE-14): the SDK turns them back into
	// the events they stand for; an older daemon ignores the request.
	params := map[string]any{"session_id": sessionID, "client_id": l.opts.ClientID, "role": string(role), "accept": client.AcceptCompactDelta}
	if load, _ := ctx.Value(loadModsKey{}).(bool); load {
		params["load_mods"] = true
	}
	return params
}

// openSession connects to the session's socket and attaches there with
// the same client id and role (mutations authorize against the
// connection's client). Any failure leaves the session on the control
// connection: older daemons offer no socket.
func (l *Client) openSession(ctx context.Context, sessionID string, role Role, ss client.SessionSocket) {
	if ss.Path == "" {
		l.dropSession(sessionID)
		return
	}
	if !l.connectSession(ctx, sessionID, role, ss) {
		l.dropSession(sessionID)
	}
}

// connectSession connects to a session socket, authenticates with its
// token and attaches there, and makes it the session's connection. It
// reports whether that worked (the session's state is unchanged when it
// did not).
func (l *Client) connectSession(ctx context.Context, sessionID string, role Role, ss client.SessionSocket) bool {
	dctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	c, err := l.opts.Dial(dctx, ss.Path, client.Options{ClientID: l.opts.ClientID, OnNotification: l.notified, CompactDeltas: true, ContextEvents: true, ModelRequestingEvents: l.opts.ModelRequesting})
	if err == nil {
		err = c.Do(dctx, "runtime.auth", map[string]any{"token": ss.Token}, nil)
		if err == nil {
			_, err = l.attachOn(dctx, c, sessionID, role)
		}
		if err != nil {
			_ = c.Close()
		}
	}
	if err != nil {
		return false
	}
	l.mu.Lock()
	old := l.sess[sessionID]
	if l.closed {
		l.mu.Unlock()
		_ = c.Close()
		return true
	}
	l.sess[sessionID] = &sessionConn{sock: ss, c: c}
	l.mu.Unlock()
	if old != nil && old.c != nil {
		_ = old.c.Close()
	}
	return true
}

// dropSession stops using a session's socket.
func (l *Client) dropSession(sessionID string) {
	l.mu.Lock()
	old := l.sess[sessionID]
	delete(l.sess, sessionID)
	l.mu.Unlock()
	if old != nil && old.c != nil {
		_ = old.c.Close()
	}
}

// SessionSocket reports the session socket the link uses for a session
// ("" when it uses the control connection).
func (l *Client) SessionSocket(sessionID string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if sc := l.sess[sessionID]; sc != nil && sc.c != nil {
		return sc.sock.Path
	}
	return ""
}

// connFor returns the connection that carries a session's traffic: its
// session socket when one is up, else the control connection.
func (l *Client) connFor(sessionID string) (*client.Client, error) {
	l.mu.Lock()
	if sc := l.sess[sessionID]; sc != nil && sc.c != nil && !l.closed {
		c := sc.c
		l.mu.Unlock()
		select {
		case <-c.Done():
		default:
			return c, nil
		}
		l.mu.Lock()
		if cur := l.sess[sessionID]; cur == sc {
			sc.c = nil
		}
	}
	l.mu.Unlock()
	return l.conn()
}

// doFor performs one RPC on a session's connection.
func (l *Client) doFor(ctx context.Context, sessionID, method string, params, result any) error {
	if ok, err := l.fromPrimes(ctx, method, params, result); ok {
		return err
	}
	c, err := l.await(ctx, func() (*client.Client, error) { return l.connFor(sessionID) })
	if err != nil {
		return err
	}
	d := l.opts.RPCTimeout
	if method == "turn.submit" {
		d = l.opts.SubmitTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	return translate(method, c.Do(ctx, method, params, result))
}

// SubmitTimeout is how long turn.submit may take. sxh-daemon answers it
// once the turn has started, and a turn's start can take long: its
// UserPromptSubmit hooks run first (two minutes at most,
// application.TurnStartHookTimeout), and a print run holds the turn
// until each MCP server has connected or failed (30 s each by default,
// as Claude Code does). The daemon bounds the request itself (140 s,
// server.TurnSubmitTimeout), so the client waits a little longer. With the 15 s of other
// calls `sxh -p` ended with "submit: turn.submit: sxh-daemon did not
// answer in time" ("connection lost" in older builds) while a server's
// first tools/list hung, although the daemon went on to run the turn.
const SubmitTimeout = 150 * time.Second

// Attach attaches and loads the snapshot with the whole history. The
// cursor comes from events.latest read BEFORE the records, so every later
// change arrives as an event after the cursor; records already
// containing it are upserted idempotently by the reducer.
func (l *Client) Attach(ctx context.Context, sessionID string, role Role) (state.Snapshot, error) {
	return l.AttachTail(ctx, sessionID, role, -1)
}

// AttachTail attaches and loads the snapshot with the newest tail items
// (PERF-HIST-01, -05; tail < 0: every item). The snapshot's HasMore and
// FirstSeq say what is not loaded; OlderItems pages it in. A daemon
// without session_snapshot_tail gets today's full attach (PERF-HIST-08).
func (l *Client) AttachTail(ctx context.Context, sessionID string, role Role, tail int) (state.Snapshot, error) {
	c, err := l.await(ctx, l.conn)
	if err != nil {
		return state.Snapshot{}, err
	}
	ss, err := l.attachOn(ctx, c, sessionID, role)
	if err != nil {
		return state.Snapshot{}, err
	}
	l.mu.Lock()
	l.attached[sessionID] = role
	l.mu.Unlock()
	l.openSession(ctx, sessionID, role, ss)
	return l.snapshot(ctx, sessionID, tail)
}

// AttachOnly attaches without loading a snapshot: the configuration
// steps of a launch (PERF-HIST-04), which only need the attachment. An
// attachment with the same role already held is kept as it is.
func (l *Client) AttachOnly(ctx context.Context, sessionID string, role Role) error {
	l.mu.Lock()
	held, ok := l.attached[sessionID]
	l.mu.Unlock()
	if ok && held == role {
		return nil
	}
	c, err := l.await(ctx, l.conn)
	if err != nil {
		return err
	}
	ss, err := l.attachOn(ctx, c, sessionID, role)
	if err != nil {
		return err
	}
	l.mu.Lock()
	l.attached[sessionID] = role
	l.mu.Unlock()
	l.openSession(ctx, sessionID, role, ss)
	return nil
}

func (l *Client) snapshot(ctx context.Context, sessionID string, tail int) (state.Snapshot, error) {
	if !l.noSnapshotAll.Load() {
		if snap, ok := l.snapshotTail(ctx, sessionID, tail); ok {
			return snap, nil
		}
	}
	var snap state.Snapshot
	var latest struct {
		Sequence int64 `json:"sequence"`
	}
	if err := l.doFor(ctx, sessionID, "events.latest", map[string]any{"session_id": sessionID}, &latest); err != nil {
		return snap, err
	}
	snap.Cursor = latest.Sequence
	if err := l.doFor(ctx, sessionID, "session.get", map[string]any{"session_id": sessionID}, &snap.Session); err != nil {
		return snap, err
	}
	var items struct {
		Items []state.Item `json:"items"`
	}
	if err := l.doFor(ctx, sessionID, "conversation.history", map[string]any{"session_id": sessionID}, &items); err != nil {
		return snap, err
	}
	snap.Items = items.Items
	var turns struct {
		Turns []state.Turn `json:"turns"`
	}
	if err := l.doFor(ctx, sessionID, "turn.list", map[string]any{"session_id": sessionID}, &turns); err != nil {
		return snap, err
	}
	snap.Turns = turns.Turns
	var appr struct {
		Approvals []state.Approval `json:"approvals"`
	}
	if err := l.doFor(ctx, sessionID, "permission.list", map[string]any{"session_id": sessionID}, &appr); err != nil {
		return snap, err
	}
	snap.Approvals = appr.Approvals
	return snap, nil
}

// snapshotTail loads the snapshot in one call (PERF-WIRE-16:
// session.snapshot {tail_items}, feature session_snapshot_tail): the
// session, the newest tail items (every item when tail < 0) with their
// turns and approvals, and the cursor read before them; with -1 the same
// records the five calls of the older path load. ok is false when the
// daemon answered without them (an older daemon: the link then keeps the
// older path) or the call failed (the older path reports the error).
func (l *Client) snapshotTail(ctx context.Context, sessionID string, tail int) (state.Snapshot, bool) {
	if tail == 0 {
		tail = DefaultTailItems
	}
	var out struct {
		Session    state.SessionInfo `json:"session"`
		Cursor     int64             `json:"cursor"`
		Items      []state.Item      `json:"items"`
		Turns      []state.Turn      `json:"turns"`
		Approvals  []state.Approval  `json:"approvals"`
		ItemsTotal *int64            `json:"items_total"`
		HasMore    bool              `json:"has_more"`
		FirstSeq   int64             `json:"first_seq"`
	}
	err := l.doFor(ctx, sessionID, "session.snapshot", map[string]any{"session_id": sessionID, "tail_items": tail}, &out)
	if err != nil {
		var re *RPCError
		if errors.As(err, &re) && re.Code == jsonrpcMethodNotFound {
			l.noSnapshotAll.Store(true)
		}
		return state.Snapshot{}, false
	}
	if out.ItemsTotal == nil {
		l.noSnapshotAll.Store(true)
		return state.Snapshot{}, false
	}
	if out.Items == nil {
		out.Items = []state.Item{}
	}
	if out.Turns == nil {
		out.Turns = []state.Turn{}
	}
	if out.Approvals == nil {
		out.Approvals = []state.Approval{}
	}
	snap := state.Snapshot{Session: out.Session, Cursor: out.Cursor, Items: out.Items, Turns: out.Turns, Approvals: out.Approvals}
	if tail > 0 && out.HasMore && out.FirstSeq > 0 {
		snap.HasMore, snap.FirstSeq = true, out.FirstSeq
	}
	return snap, true
}

// DefaultTailItems is the tail an attach asks for (PRD-05: at least two
// screens of items; the SDK's default).
const DefaultTailItems = client.DefaultTailItems

// OlderItems returns the limit items before beforeSeq with the turns and
// approvals they need (conversation.list {before_seq, limit}, feature
// conversation_list_before). A daemon that ignored before_seq (it lists
// from the start) is caught: an item at or after beforeSeq is an error.
func (l *Client) OlderItems(ctx context.Context, sessionID string, beforeSeq int64, limit int) (state.Page, error) {
	params := map[string]any{"session_id": sessionID, "before_seq": beforeSeq}
	if limit > 0 {
		params["limit"] = limit
	}
	var out struct {
		Items     []state.Item     `json:"items"`
		Turns     []state.Turn     `json:"turns"`
		Approvals []state.Approval `json:"approvals"`
		HasMore   bool             `json:"has_more"`
		FirstSeq  int64            `json:"first_seq"`
	}
	if err := l.doFor(ctx, sessionID, "conversation.list", params, &out); err != nil {
		return state.Page{}, err
	}
	for i := range out.Items {
		if out.Items[i].Seq >= beforeSeq {
			return state.Page{}, fmt.Errorf("conversation.list ignored before_seq %d", beforeSeq)
		}
	}
	return state.Page{Items: out.Items, Turns: out.Turns, Approvals: out.Approvals, HasMore: out.HasMore, FirstSeq: out.FirstSeq}, nil
}

// jsonrpcMethodNotFound is the JSON-RPC code of an unknown method.
const jsonrpcMethodNotFound = -32601

// Detach detaches this client.
func (l *Client) Detach(ctx context.Context, sessionID string) error {
	l.mu.Lock()
	delete(l.attached, sessionID)
	l.mu.Unlock()
	defer l.dropSession(sessionID)
	params := map[string]any{"session_id": sessionID, "client_id": l.opts.ClientID}
	if reason, _ := ctx.Value(exitReasonKey{}).(string); reason != "" {
		params["reason"] = reason
	}
	return l.do(ctx, "session.detach", params, nil)
}

// Submit submits a turn.
func (l *Client) Submit(ctx context.Context, sessionID, input string, o SubmitOptions) (state.Turn, error) {
	params := map[string]any{"session_id": sessionID, "input": input}
	if len(o.Images) > 0 {
		// The text block, then one image block per image; an image goes
		// up first, in chunks that fit an inbound message.
		blocks := []any{map[string]any{"type": "text", "text": input}}
		for _, im := range o.Images {
			id, err := l.uploadImage(ctx, sessionID, im.Data)
			if err != nil {
				return state.Turn{}, err
			}
			blocks = append(blocks, map[string]any{"type": "image", "image_id": id})
		}
		params["input"] = blocks
	}
	if o.IdempotencyKey != "" {
		params["idempotency_key"] = o.IdempotencyKey
	}
	if o.Queue {
		params["queue"] = true
	}
	if o.Effort != "" {
		params["effort"] = o.Effort
	}
	if o.Delivery != "" {
		params["delivery"] = o.Delivery
	}
	if o.Command != nil {
		params["command"] = o.Command
	}
	if o.IgnoreWorkflowKeyword {
		params["workflow_keyword_ignored"] = true
	}
	if o.IDESelection != nil {
		params["ide_selection"] = o.IDESelection
	}
	if o.UnknownCommand != nil {
		params["unknown_command"] = o.UnknownCommand
	}
	if o.MaxTurns != 0 {
		params["max_turns"] = o.MaxTurns
	}
	var t state.Turn
	err := l.doFor(ctx, sessionID, "turn.submit", params, &t)
	return t, err
}

// imageChunk is the raw size of one input.image.upload chunk (its base64
// stays well under the daemon's 1 MiB message limit).
const imageChunk = 384 << 10

// uploadImage sends an image with input.image.upload and returns its id.
func (l *Client) uploadImage(ctx context.Context, sessionID string, data []byte) (string, error) {
	id := ""
	for off := 0; ; off += imageChunk {
		end := min(off+imageChunk, len(data))
		params := map[string]any{"session_id": sessionID, "data": base64.StdEncoding.EncodeToString(data[off:end])}
		if id != "" {
			params["image_id"] = id
		}
		if end == len(data) {
			params["last"] = true
		}
		var res struct {
			ImageID string `json:"image_id"`
		}
		if err := l.doFor(ctx, sessionID, "input.image.upload", params, &res); err != nil {
			return "", err
		}
		id = res.ImageID
		if end == len(data) {
			return id, nil
		}
	}
}

// Cancel cancels a turn.
func (l *Client) Cancel(ctx context.Context, sessionID, turnID string) error {
	return l.doFor(ctx, sessionID, "turn.cancel", map[string]any{"session_id": sessionID, "turn_id": turnID}, nil)
}

// CancelRestoring cancels a turn whose prompt the client puts back into
// its composer: the daemon takes a user's turn that produced nothing out
// of the conversation (turn.cancel {restore_prompt}, feature
// cancel_drops_prompt; an older daemon ignores the parameter).
func (l *Client) CancelRestoring(ctx context.Context, sessionID, turnID string) error {
	return l.doFor(ctx, sessionID, "turn.cancel", map[string]any{"session_id": sessionID, "turn_id": turnID, "restore_prompt": true}, nil)
}

// CancelStopping cancels a turn the user stopped from an agents view
// (Claude Code's Ctrl+X on a working row): the session reads "stopped"
// afterwards (turn.cancel {stop}, feature overview_working; an older
// daemon ignores the parameter).
func (l *Client) CancelStopping(ctx context.Context, sessionID, turnID string) error {
	return l.doFor(ctx, sessionID, "turn.cancel", map[string]any{"session_id": sessionID, "turn_id": turnID, "stop": true}, nil)
}

// Decide approves or denies. A duplicate decision (-32002) becomes an
// AlreadyDecidedError carrying the approval as decided by the other client.
func (l *Client) Decide(ctx context.Context, approvalID string, d Decision) (state.Approval, error) {
	method := "permission.deny"
	if d.Approve {
		method = "permission.approve"
	}
	params := map[string]any{"approval_id": approvalID}
	if d.Note != "" {
		params["note"] = d.Note
	}
	if d.Scope != "" && d.Scope != "once" {
		params["scope"] = d.Scope
	}
	if !d.Approve && d.Deny != "" {
		params[d.Deny] = true
	}
	var a state.Approval
	err := l.do(ctx, method, params, &a)
	if IsCode(err, CodeConflict) {
		if got, gerr := l.Approval(ctx, approvalID); gerr == nil && !got.Pending() {
			return got, &AlreadyDecidedError{Approval: got}
		}
	}
	return a, err
}

// Approval fetches one approval.
func (l *Client) Approval(ctx context.Context, approvalID string) (state.Approval, error) {
	var a state.Approval
	err := l.do(ctx, "permission.get", map[string]any{"approval_id": approvalID}, &a)
	return a, err
}

// Workers lists workers.
func (l *Client) Workers(ctx context.Context) ([]state.Worker, error) {
	var out struct {
		Workers []state.Worker `json:"workers"`
	}
	err := l.do(ctx, "worker.list", map[string]any{}, &out)
	return out.Workers, err
}

// CancelWorker cancels an execution.
func (l *Client) CancelWorker(ctx context.Context, executionID string) error {
	return l.do(ctx, "worker.cancel", map[string]any{"execution_id": executionID}, nil)
}

// Configure calls session.configure (contract D1).
func (l *Client) Configure(ctx context.Context, sessionID string, changes map[string]any) (state.SessionInfo, error) {
	params := map[string]any{"session_id": sessionID}
	for k, v := range changes {
		params[k] = v
	}
	var s state.SessionInfo
	err := l.doFor(ctx, sessionID, "session.configure", params, &s)
	return s, err
}

// Close closes the connection.
func (l *Client) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	for id, sc := range l.sess {
		if sc.c != nil {
			_ = sc.c.Close()
		}
		delete(l.sess, id)
	}
	if l.c != nil {
		err := l.c.Close()
		l.c = nil
		return err
	}
	return nil
}

// ---- reconnect plumbing (used by Stream) ----

// markDown drops the current connection.
func (l *Client) markDown(c *client.Client) {
	// Answers kept from session.open stand for calls on the lost
	// connection only: after it, every call goes to the daemon.
	l.DropPrimes()
	l.mu.Lock()
	if l.c == c && l.c != nil {
		_ = l.c.Close()
		l.c = nil
	}
	for _, sc := range l.sess {
		if sc.c == c && c != nil {
			_ = c.Close()
			sc.c = nil
		}
	}
	l.mu.Unlock()
}

// reopenSession brings a session's socket back after its connection
// died. It first reconnects to the same path with the same token: across
// a daemon restart the socket stays (handed to the new process) or is
// bound again (after a crash), so this is the usual way back. Otherwise
// it re-attaches on the control connection (the daemon reopens the
// socket, maybe at a new path) and connects again; on failure the
// session falls back to the control connection.
func (l *Client) reopenSession(ctx context.Context, sessionID string) {
	l.mu.Lock()
	sc := l.sess[sessionID]
	role, attached := l.attached[sessionID]
	l.mu.Unlock()
	if sc == nil || sc.c != nil || !attached {
		return
	}
	if sc.sock.Path != "" && l.connectSession(ctx, sessionID, role, sc.sock) {
		return
	}
	ss, err := l.attachOn(ctx, nil, sessionID, role)
	if errors.Is(err, ErrDisconnected) {
		return // the control connection is down too: redial reopens it
	}
	if err != nil {
		l.dropSession(sessionID)
		return
	}
	l.openSession(ctx, sessionID, role, ss)
}

// redial reconnects the control socket when it is down, re-attaches
// every attached session with its role and reopens their session
// sockets that are down.
func (l *Client) redial(ctx context.Context) error {
	return l.redialControl(ctx, true)
}

// redialControl reconnects the control socket when its connection is
// down (a live one is kept) and re-attaches every attached session on
// it; reopen also reconnects the session sockets that are down. A socket
// that refuses connections (no daemon: it crashed) is started again with
// Respawn.
func (l *Client) redialControl(ctx context.Context, reopen bool) error {
	l.redialMu.Lock()
	defer l.redialMu.Unlock()
	if _, err := l.conn(); err == nil {
		if reopen {
			l.reopenDown(ctx)
		}
		return nil
	} else if errors.Is(err, client.ErrClosed) {
		return err
	}
	dial := func() (*client.Client, error) {
		dctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		c, err := l.opts.Dial(dctx, l.opts.Socket, client.Options{Token: os.Getenv("SXH_AUTH_TOKEN"), ClientID: l.opts.ClientID, OnNotification: l.notified, CompactDeltas: true, ContextEvents: true, ModelRequestingEvents: l.opts.ModelRequesting})
		if err != nil {
			return nil, err
		}
		if _, err := c.Health(dctx); err != nil {
			_ = c.Close()
			return nil, err
		}
		return c, nil
	}
	c, err := dial()
	if err != nil && IsNotRunning(err) && l.opts.Respawn != nil {
		if rerr := l.opts.Respawn(ctx); rerr != nil {
			return fmt.Errorf("%w; starting sxh-daemon again: %v", err, rerr)
		}
		c, err = dial()
	}
	if err != nil {
		return err
	}
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		_ = c.Close()
		return client.ErrClosed
	}
	if l.c != nil {
		_ = l.c.Close()
	}
	l.c = c
	roles := make(map[string]Role, len(l.attached))
	for k, v := range l.attached {
		roles[k] = v
	}
	l.mu.Unlock()
	for sid, role := range roles {
		ss, err := l.attachOn(ctx, nil, sid, role)
		if err != nil {
			l.markDown(c)
			return fmt.Errorf("re-attach %s: %w", sid, err)
		}
		l.resendKeys(ctx, c, sid, role)
		if !reopen {
			continue
		}
		l.mu.Lock()
		sc, uses := l.sess[sid]
		up := uses && sc.c != nil
		l.mu.Unlock()
		if !up && (uses || ss.Path != "") {
			l.openSession(ctx, sid, role, ss)
		}
	}
	return nil
}

// reopenDown reconnects the session sockets whose connection is down.
func (l *Client) reopenDown(ctx context.Context) {
	l.mu.Lock()
	var down []string
	for sid, sc := range l.sess {
		if sc.c == nil {
			down = append(down, sid)
		}
	}
	l.mu.Unlock()
	for _, sid := range down {
		l.reopenSession(ctx, sid)
	}
}

// DefaultSessionName is "<workspace base>-<MMDD-HHMM>".
func DefaultSessionName(workspace string, now time.Time) string {
	base := filepath.Base(filepath.Clean(workspace))
	if base == "." || base == "/" || base == "" {
		base = "session"
	}
	return base + "-" + now.Format("0102-1504")
}

// IsDefaultSessionName reports a name DefaultSessionName gave a session
// of workspace (one nobody chose).
func IsDefaultSessionName(name, workspace string) bool {
	base := DefaultSessionName(workspace, time.Time{})
	base = strings.TrimSuffix(base, "0101-0000")
	rest, ok := strings.CutPrefix(name, base)
	if !ok || len(rest) != len("0102-1504") || rest[4] != '-' {
		return false
	}
	for i, c := range rest {
		if i != 4 && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// DefaultBackoff is 0.5s, 1s, 2s, 4s, then 8s, each with ±20% jitter.
func DefaultBackoff(attempt int) time.Duration {
	base := 500 * time.Millisecond
	for i := 1; i < attempt && base < 8*time.Second; i++ {
		base *= 2
	}
	if base > 8*time.Second {
		base = 8 * time.Second
	}
	jitter := time.Duration(float64(base) * 0.2 * (2*randFloat() - 1))
	return base + jitter
}

// rememberKeys keeps the key variables sent to a session, to send them
// again after a reconnect.
func (l *Client) rememberKeys(sid string, keys map[string]string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.keys == nil {
		l.keys = map[string]map[string]string{}
	}
	l.keys[sid] = keys
}

// resendKeys sends a session's key variables again on a new connection
// (the daemon may have restarted: it kept none). Only an approver
// attachment may; a failure leaves the daemon's keys.
func (l *Client) resendKeys(ctx context.Context, c *client.Client, sid string, role Role) {
	l.mu.Lock()
	keys, ok := l.keys[sid]
	l.mu.Unlock()
	if !ok || role != RoleApprover {
		return
	}
	rctx, cancel := context.WithTimeout(ctx, l.opts.RPCTimeout)
	defer cancel()
	_ = c.Do(rctx, "session.keys.set", map[string]any{"session_id": sid, "keys": keys}, nil)
}
