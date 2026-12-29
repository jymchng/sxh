package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/netx"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Status is the connection state of a pooled server.
type Status string

const (
	StatusIdle       Status = "idle"       // known, not started yet (lazy)
	StatusConnecting Status = "connecting" // handshake in progress
	StatusConnected  Status = "connected"
	StatusFailed     Status = "failed" // last attempt failed or the connection dropped
	// StatusNeedsAuth: the server refused sxh (HTTP 401); it waits for
	// an OAuth sign-in (StartAuth) and is not retried on its own.
	StatusNeedsAuth Status = "needs_auth"
)

// ErrNeedsAuth is returned for a server waiting for an OAuth sign-in.
var ErrNeedsAuth = errors.New("mcp: server needs authentication; sign in from /mcp")

// State is a snapshot of one pooled server.
type State struct {
	Name      string
	Workspace string
	Scope     string
	Source    string
	Plugin    string
	Transport string
	Summary   string
	Status    Status
	Error     string
	Server    ServerInfo
	Tools     []Tool
	Prompts   []Prompt
	Resources []Resource
	// ToolsError is set when the server is connected but its tools/list
	// does not match the MCP schema (Claude Code 2.1.341: "connected ·
	// couldn't load tools" with this Issue; the server gives no tools,
	// its prompts and resources still load).
	ToolsError string
	// LeftOut are the tools not given to the model because their input
	// schema fails Claude Code's check (APISchemaIssue); the server's
	// other tools stay (Claude Code: "4 tools · 1 tool left out").
	LeftOut []LeftOutTool
	// Skills are the skills the server serves (revision 2026-07-28 and
	// the skills extension); SkillsDeclined counts the entries not
	// loaded, by reason (SkillDeclines).
	Skills         []SkillEntry
	SkillsDeclined map[string]int
	// Restarts counts connection attempts after the first success or
	// failure; NextRetry is when the pool reconnects on its own (zero
	// when no retry is scheduled).
	Restarts  int
	NextRetry time.Time
	// RetryOf is the error of the failure the pool is trying again
	// after, while that attempt runs (Status connecting); "" for a first
	// attempt and for one asked for (Restart). A list can then keep
	// showing the server as failed, as Claude Code does, which does not
	// retry on its own a stdio server whose process ended.
	RetryOf string
	// Challenge is the server's last 401 (StatusNeedsAuth).
	Challenge *AuthRequiredError
	// Authenticated is true when an OAuth grant is stored for the
	// server.
	Authenticated bool
	// LogPath is the server's JSONL log (PoolOptions.LogDir; "" before
	// the first connection or without a log).
	LogPath string
}

// PoolOptions configures a Pool. Zero values select the defaults.
type PoolOptions struct {
	Self           ClientInfo
	StartupTimeout time.Duration // connect + initialize + listing (30s, Claude Code's MCP_TIMEOUT default)
	CallTimeout    time.Duration // one call (DefaultCallTimeout)
	BackoffBase    time.Duration // first retry delay (1s), doubling
	BackoffMax     time.Duration // retry delay cap (60s)
	// MaxAutoRestarts bounds automatic reconnects after a failure (5);
	// Restart or a successful connection resets the count.
	MaxAutoRestarts int
	HTTPClient      *http.Client
	// ClientFor, when set and HTTPClient is nil, gives the client of a
	// workspace's remote servers and their OAuth endpoints: the network
	// of the workspace's settings env (proxy, CA, mTLS). It is asked at
	// every connection, so a settings change applies from the next one.
	ClientFor func(workspace string) *http.Client
	// Tokens stores OAuth grants of remote servers (nil: no OAuth).
	Tokens TokenStore
	// OnChange is called (outside pool locks) after every state change.
	OnChange func(State)
	// OnRequest, when set, answers the servers' elicitation/create
	// requests (and makes every connection declare the elicitation
	// capability). It runs on its own goroutine and may block.
	OnRequest func(ctx context.Context, workspace, server, method string, params json.RawMessage) (any, error)
	// OnNotification, when set, receives every server notification
	// (channels use it). It must not block.
	OnNotification func(workspace, server, method string, params json.RawMessage)
	// OnStderr receives each line a local (stdio) server prints on its
	// standard error, the last one without its line end included, for
	// the session's debug log: Claude Code 2.1.353 writes it there as
	// `MCP server "<name>" Server stderr: <line>` (DebugStderrLine).
	OnStderr func(workspace, server, line string)
	// Roots, when set, lists the root folders of a workspace for the
	// servers' roots/list requests (and makes every connection declare
	// the roots capability). nil declares the workspace folder.
	Roots func(workspace string) []string
	// LogDir, when set, is the root of the servers' JSONL logs:
	// <LogDir>/<workspace slug>/mcp-logs-<server>/<start>.jsonl, as
	// Claude Code keeps them under ~/.cache/claude-cli-nodejs. A log
	// holds the connection events and the stderr lines of a stdio
	// server; it starts at the server's first connection.
	LogDir string
	// SessionEnv, when set, gives the variables of a session's own stdio
	// server process (SessionKey): Claude Code starts its stdio servers
	// once per session, with the session's CLAUDE_CODE_SESSION_ID,
	// CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS, ... (envx.SessionEnv). It is
	// asked with "" for a process of a set's own key (no session).
	SessionEnv func(sessionID string) []string
	// SkillsOff, when set, reports that the workspace's settings turn
	// off the skills of MCP servers (the managed setting
	// disableDirectMcpSkills): no server's skills are listed at its
	// next connection, the states carry none, and ReadSkill refuses.
	// It is asked at every use, so a settings change applies at once.
	SkillsOff func(workspace string) bool
}

// ErrSkillsOff is ReadSkill's error while the settings turn off the
// skills of MCP servers.
var ErrSkillsOff = errors.New("mcp: skills from MCP servers are turned off by the managed setting disableDirectMcpSkills")

func (p *Pool) skillsOff(workspace string) bool {
	return p.opts.SkillsOff != nil && p.opts.SkillsOff(workspace)
}

// withoutSkills is the state as the callers see it: without the
// server's skills while the settings turn them off.
func (p *Pool) withoutSkills(st State) State {
	if len(st.Skills) > 0 && p.skillsOff(st.Workspace) {
		st.Skills, st.SkillsDeclined = nil, nil
	}
	return st
}

// httpClient is the client of a workspace's remote servers (nil = the
// transports' default, netx.Client).
func (p *Pool) httpClient(workspace string) *http.Client {
	if p.opts.HTTPClient != nil || p.opts.ClientFor == nil {
		return p.opts.HTTPClient
	}
	return p.opts.ClientFor(WorkspaceDir(workspace))
}

func (o *PoolOptions) defaults() {
	if o.StartupTimeout <= 0 {
		o.StartupTimeout = 30 * time.Second
	}
	if o.CallTimeout <= 0 {
		o.CallTimeout = DefaultCallTimeout
	}
	if o.BackoffBase <= 0 {
		o.BackoffBase = time.Second
	}
	if o.BackoffMax <= 0 {
		o.BackoffMax = time.Minute
	}
	if o.MaxAutoRestarts <= 0 {
		o.MaxAutoRestarts = 5
	}
	if o.Self.Name == "" {
		o.Self = ClientInfo{Name: "sxh", Version: "0"}
	}
}

type poolKey struct{ workspace, name string }

// A pool is keyed by workspace. Sessions whose server set differs from
// their workspace's (servers of --mcp-config, --strict-mcp-config) use
// a key of their own, made with WorkspaceKey: the same directory, other
// connections.

// WorkspaceKey is the pool key of a variant of a workspace's server set
// ("" = the workspace's own set).
func WorkspaceKey(workspace, variant string) string {
	if variant == "" {
		return workspace
	}
	return workspace + "\x00" + variant
}

// WorkspaceDir is the directory of a pool key.
func WorkspaceDir(key string) string {
	if i := strings.IndexAny(key, "\x00\x01"); i >= 0 {
		return key[:i]
	}
	return key
}

// sessionSep separates a session from the server set in a session key.
const sessionSep = "\x01"

// SessionKey is the pool key of one session's view of a server set
// (key, a WorkspaceKey). Through it, every stdio server of the set runs
// as a process of the session's own, as Claude Code starts its stdio
// servers per session; remote servers stay shared with the set's key.
// An empty sessionID returns key.
func SessionKey(key, sessionID string) string {
	if sessionID == "" {
		return key
	}
	return BaseKey(key) + sessionSep + sessionID
}

// BaseKey is the server set of a key (the key without its session).
func BaseKey(key string) string {
	base, _, _ := strings.Cut(key, sessionSep)
	return base
}

// KeySession is the session of a session key ("" for a set's own key).
func KeySession(key string) string {
	_, sid, _ := strings.Cut(key, sessionSep)
	return sid
}

// ctxMutex is a mutex whose Lock gives up with the caller's context.
// The zero value is unlocked.
type ctxMutex struct {
	once sync.Once
	ch   chan struct{}
}

func (m *ctxMutex) init() { m.once.Do(func() { m.ch = make(chan struct{}, 1) }) }

// Lock waits for the mutex or for ctx, whose error it returns.
func (m *ctxMutex) Lock(ctx context.Context) error {
	m.init()
	select {
	case m.ch <- struct{}{}:
		return nil
	default:
	}
	select {
	case m.ch <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *ctxMutex) Unlock() { m.init(); <-m.ch }

type entry struct {
	key poolKey
	// session is the session of a per-session stdio process (an
	// instance of the set's entry under SessionKey); "" for the set's
	// own entry.
	session string

	// connMu serializes connection attempts for this server.
	connMu ctxMutex

	mu     sync.Mutex
	cfg    ServerConfig
	client *Client
	// loading: connect is loading the first lists; early holds the
	// list_changed notifications that came meanwhile.
	loading bool
	early   map[string]bool
	// authClosed is the connection the pool closed last after a
	// request on it was refused for its credentials (checkAuth): it
	// was not lost.
	authClosed *Client
	// relistSeq numbers the lists asked for after a list_changed, by
	// notification; relistDone is the number of the one in the state.
	// A list that was asked for earlier and arrives later is dropped.
	relistSeq, relistDone map[string]uint64
	state                 State
	failures              int
	// lost: the last failure was the end of a working connection, not a
	// connection attempt that failed. attempts counts the attempts that
	// ended.
	lost     bool
	attempts int
	timer    *time.Timer
	gen      int // bumped on every (re)connect/stop; stale watchers exit
	removed  bool
	log      *serverLog
}

// Pool keeps one MCP connection per (workspace, server name). Servers
// start lazily on first use, reconnect with exponential backoff after a
// failure, and report every state change through OnChange.
type Pool struct {
	// limits: workspace key -> [startup, call] bounds (SetLimits).
	limits sync.Map
	opts   PoolOptions

	mu      sync.Mutex
	entries map[poolKey]*entry
	closed  bool

	// gen counts the changes of the pool's servers (Generation).
	gen atomic.Uint64
}

// Generation is a number that changes after every change of a server of
// the pool: registered, replaced or removed, connecting, connected,
// failed, stopped, signed in or out, or its tool, prompt or resource
// list changed. What was derived from the pool's states under one
// value is still valid while it is unchanged (the daemon's per-session
// prompt state, PERF-DMN-10). It is bumped after the change.
func (p *Pool) Generation() uint64 { return p.gen.Load() }

func (p *Pool) bump() { p.gen.Add(1) }

// NewPool creates an empty pool.
func NewPool(opts PoolOptions) *Pool {
	opts.defaults()
	return &Pool{opts: opts, entries: map[poolKey]*entry{}}
}

func (e *entry) snapshot() State {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.state
	s.Tools = append([]Tool(nil), s.Tools...)
	s.Prompts = append([]Prompt(nil), s.Prompts...)
	s.Resources = append([]Resource(nil), s.Resources...)
	s.Skills = append([]SkillEntry(nil), s.Skills...)
	if s.Challenge != nil {
		c := *s.Challenge
		s.Challenge = &c
	}
	return s
}

func (p *Pool) changed(e *entry) {
	p.bump()
	if p.opts.OnChange != nil {
		p.opts.OnChange(p.withoutSkills(e.snapshot()))
	}
}

// Register makes a server known for a workspace without starting it. A
// definition whose fingerprint differs from the registered one replaces
// it and drops the running connection. It returns the current state.
func (p *Pool) Register(workspace string, cfg ServerConfig) State {
	workspace = BaseKey(workspace)
	key := poolKey{workspace, cfg.Name}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return State{Name: cfg.Name, Workspace: workspace, Status: StatusFailed, Error: "pool closed"}
	}
	e := p.entries[key]
	fresh := e == nil
	if fresh {
		e = &entry{key: key}
		p.entries[key] = e
	}
	p.mu.Unlock()

	e.mu.Lock()
	same := !fresh && e.cfg.Fingerprint() == cfg.Fingerprint()
	var old *Client
	if !same {
		old = e.client
		e.client = nil
		e.gen++
		if e.timer != nil {
			e.timer.Stop()
			e.timer = nil
		}
		e.failures = 0
		e.state = State{
			Name: cfg.Name, Workspace: workspace, Status: StatusIdle,
			Transport: cfg.Transport(), Summary: cfg.Summary(),
		}
	}
	e.cfg = cfg
	e.state.Scope, e.state.Source, e.state.Plugin = cfg.Scope, cfg.Source, cfg.Plugin
	e.mu.Unlock()
	p.bump()
	if old != nil {
		_ = old.Close()
	}
	if !same && !fresh {
		p.changed(e)
	}
	// The sessions' own processes follow the definition: a new one
	// drops them (they start again from it), the same one updates
	// where it comes from.
	for _, inst := range p.instances(workspace, cfg.Name, "") {
		if same && cfg.IsStdio() {
			inst.mu.Lock()
			inst.cfg = cfg
			inst.state.Scope, inst.state.Source, inst.state.Plugin = cfg.Scope, cfg.Source, cfg.Plugin
			inst.mu.Unlock()
			p.bump()
			continue
		}
		p.removeEntry(inst)
	}
	return e.snapshot()
}

// instances lists the per-session entries of a set's server (name ""
// = every server; session "" = every session).
func (p *Pool) instances(base, name, session string) []*entry {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []*entry
	for k, e := range p.entries {
		if e.session == "" || BaseKey(k.workspace) != base && base != "" {
			continue
		}
		if (name == "" || k.name == name) && (session == "" || e.session == session) {
			out = append(out, e)
		}
	}
	return out
}

// removeEntry forgets one entry and stops its process.
func (p *Pool) removeEntry(e *entry) {
	p.mu.Lock()
	if p.entries[e.key] == e {
		delete(p.entries, e.key)
	}
	p.mu.Unlock()
	p.stop(e, true)
	p.changed(e)
}

// DropSession stops the stdio processes a session started (its
// SessionKey instances, every server set): the session ended or was
// archived. A later use starts them again.
func (p *Pool) DropSession(sessionID string) {
	if sessionID == "" {
		return
	}
	for _, e := range p.instances("", "", sessionID) {
		p.removeEntry(e)
	}
}

// SessionStates lists the states of a session's own processes (every
// server set).
func (p *Pool) SessionStates(sessionID string) []State {
	var out []State
	for _, e := range p.instances("", "", sessionID) {
		out = append(out, p.withoutSkills(e.snapshot()))
	}
	return out
}

// DropSessionKey stops the processes of one session key (the session
// moved to another server set).
func (p *Pool) DropSessionKey(key string) {
	sid := KeySession(key)
	if sid == "" {
		return
	}
	for _, e := range p.instances(BaseKey(key), "", sid) {
		p.removeEntry(e)
	}
}

// Remove forgets a server and closes its connection, and those of the
// sessions' own processes of it.
func (p *Pool) Remove(workspace, name string) {
	workspace = BaseKey(workspace)
	key := poolKey{workspace, name}
	p.mu.Lock()
	e := p.entries[key]
	delete(p.entries, key)
	p.mu.Unlock()
	p.bump()
	if e != nil {
		p.stop(e, true)
	}
	for _, inst := range p.instances(workspace, name, "") {
		p.removeEntry(inst)
	}
}

func (p *Pool) stop(e *entry, remove bool) {
	e.mu.Lock()
	c := e.client
	e.client = nil
	e.gen++
	e.removed = e.removed || remove
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	e.state.Status = StatusIdle
	e.state.RetryOf = ""
	e.state.Error = ""
	e.state.NextRetry = time.Time{}
	log := e.log
	if remove {
		e.log = nil
	}
	e.mu.Unlock()
	p.bump()
	if c != nil {
		log.debug("Closing connection")
		_ = c.Close()
	}
	if remove {
		log.close()
	}
}

// entry resolves a server of a key. Under a session key, a stdio
// server is the session's own instance (made, idle, on first use from
// the set's entry); a remote one is the set's entry.
func (p *Pool) entry(workspace, name string) *entry {
	p.mu.Lock()
	defer p.mu.Unlock()
	if e := p.entries[poolKey{workspace, name}]; e != nil {
		return e
	}
	sid := KeySession(workspace)
	if sid == "" {
		return nil
	}
	base := p.entries[poolKey{BaseKey(workspace), name}]
	if base == nil || p.closed {
		return nil
	}
	base.mu.Lock()
	cfg, st, removed := base.cfg, base.state, base.removed
	base.mu.Unlock()
	if removed || !cfg.IsStdio() {
		return base
	}
	key := poolKey{workspace, name}
	e := &entry{key: key, session: sid, cfg: cfg}
	e.state = State{
		Name: name, Workspace: workspace, Scope: st.Scope, Source: st.Source, Plugin: st.Plugin,
		Status: StatusIdle, Transport: cfg.Transport(), Summary: cfg.Summary(),
	}
	p.entries[key] = e
	p.bump()
	return e
}

// State returns the state of one server.
func (p *Pool) State(workspace, name string) (State, bool) {
	e := p.entry(workspace, name)
	if e == nil {
		return State{}, false
	}
	return p.withoutSkills(e.snapshot()), true
}

// States lists the servers registered for a workspace, sorted by name.
// Under a session key, a stdio server's state is the session's own
// process's.
func (p *Pool) States(workspace string) []State {
	p.mu.Lock()
	var list []*entry
	var names []string
	session := KeySession(workspace) != ""
	for k, e := range p.entries {
		switch {
		case session && k.workspace == BaseKey(workspace):
			names = append(names, k.name)
		case !session && k.workspace == workspace:
			list = append(list, e)
		}
	}
	p.mu.Unlock()
	for _, n := range names {
		if e := p.entry(workspace, n); e != nil {
			list = append(list, e)
		}
	}
	out := make([]State, 0, len(list))
	for _, e := range list {
		out = append(out, p.withoutSkills(e.snapshot()))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ErrBackoff is returned when a failed server is waiting for its next
// retry.
var ErrBackoff = errors.New("mcp: server failed; waiting before the next retry")

// ErrUnknownServer is returned for a server that is not registered.
var ErrUnknownServer = errors.New("mcp: unknown server")

// Ensure connects a registered server if it is not connected (lazy
// start) and returns its state. A server that failed recently is not
// retried before its backoff expires: the state is returned with
// ErrBackoff.
func (p *Pool) Ensure(ctx context.Context, workspace, name string) (State, error) {
	_, st, err := p.connect(ctx, workspace, name, dialIdle)
	return st, err
}

// TryAgain connects a server that is not connected now, whatever its
// backoff says, and returns its state. Unlike Restart it leaves a
// connected server alone and does not start a new series of automatic
// retries: it is one more try, asked for (a model's call of a failed
// server's tool).
func (p *Pool) TryAgain(ctx context.Context, workspace, name string) (State, error) {
	_, st, err := p.connect(ctx, workspace, name, dialForce)
	return st, err
}

// Client returns the connected client of a server, connecting it when
// needed.
func (p *Pool) Client(ctx context.Context, workspace, name string) (*Client, error) {
	c, _, err := p.connect(ctx, workspace, name, dialIdle)
	return c, err
}

// AfterCall brings a server's state up to date once a call of the
// model's is over, within wait: a server whose connection ended under
// the call is connected again (a stdio server that exited is started
// again), and the lists a list_changed notification asked for are in.
// The model's next request then sees what Claude Code's sees (2.1.358,
// live, capture cc-2.1.358/extensions-runtime, cases mc1 and mc3: the
// call after a server's exit works, and so does the call of a tool the
// server added under the call before).
func (p *Pool) AfterCall(ctx context.Context, workspace, name string, callErr error, wait time.Duration) {
	e := p.entry(workspace, name)
	if e == nil || wait <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	if callErr != nil && errors.Is(callErr, ErrClosed) {
		_, _ = p.callClient(ctx, workspace, name)
	}
	for {
		e.mu.Lock()
		pending := false
		for method, seq := range e.relistSeq {
			if e.client != nil && e.relistDone[method] < seq {
				pending = true
			}
		}
		e.mu.Unlock()
		if !pending {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// callClient is Client for a call the model or the user made: a server
// whose working connection was lost is connected again at once, as
// Claude Code does; one that cannot be reached keeps its backoff.
func (p *Pool) callClient(ctx context.Context, workspace, name string) (*Client, error) {
	c, _, err := p.connect(ctx, workspace, name, dialCall)
	if err != nil && ctx.Err() == nil && !errors.Is(err, ErrNeedsAuth) && !IsAuthRequired(err) && !errors.Is(err, ErrUnknownServer) {
		err = &connError{err: err, noConn: true}
	}
	return c, err
}

// hookRetryWait is how long a hook waits for a server whose last
// connection attempt failed (Claude Code's pYi: 5 s while the server is
// retrying; otherwise the connection timeout).
var hookRetryWait = 5 * time.Second

// hookClient is Client for a hook's call. A hook guards an action, so
// the backoff never skips it: every call tries to connect. A server
// that just failed to connect is waited for hookRetryWait at most; the
// attempt goes on without the hook, and the calls that wait for the
// same attempt share its result.
func (p *Pool) hookClient(ctx context.Context, workspace, name string) (*Client, error) {
	e := p.entry(workspace, name)
	if e == nil {
		return nil, fmt.Errorf("%w: %s", ErrUnknownServer, name)
	}
	e.mu.Lock()
	retrying := e.failures > 0 && !e.lost
	e.mu.Unlock()
	if !retrying {
		c, _, err := p.connect(ctx, workspace, name, dialHook)
		return c, err
	}
	type dialed struct {
		c   *Client
		err error
	}
	done := make(chan dialed, 1)
	go func() {
		c, _, err := p.connect(context.WithoutCancel(ctx), workspace, name, dialHook)
		done <- dialed{c, err}
	}()
	wait := time.NewTimer(hookRetryWait)
	defer wait.Stop()
	select {
	case d := <-done:
		return d.c, d.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-wait.C:
		return nil, fmt.Errorf("mcp: server %s: not connected after %s", name, hookRetryWait)
	}
}

// Notify sends a notification to a server that is connected; it does
// not connect one. It reports whether the notification was handed to
// the connection.
func (p *Pool) Notify(workspace, name, method string, params any) bool {
	e := p.entry(workspace, name)
	if e == nil {
		return false
	}
	e.mu.Lock()
	c, connected := e.client, e.state.Status == StatusConnected
	e.mu.Unlock()
	if c == nil || !connected {
		return false
	}
	c.Notify(method, params)
	return true
}

// Restart drops the connection (and the child process) and connects
// again immediately, ignoring any backoff.
func (p *Pool) Restart(ctx context.Context, workspace, name string) (State, error) {
	e := p.entry(workspace, name)
	if e == nil {
		return State{}, fmt.Errorf("%w: %s", ErrUnknownServer, name)
	}
	// Forms open on the old connection stay open; their answers go to
	// the new one (Claude Code 2.1.348, D348-40).
	e.mu.Lock()
	old := e.client
	e.mu.Unlock()
	if old != nil {
		old.HandOff(func() *Client {
			e.mu.Lock()
			defer e.mu.Unlock()
			return e.client
		})
	}
	p.stop(e, false)
	e.mu.Lock()
	e.failures = 0
	e.state.Restarts++
	e.mu.Unlock()
	_, st, err := p.connect(ctx, workspace, name, dialForce)
	return st, err
}

func (p *Pool) backoff(failures int) time.Duration {
	d := p.opts.BackoffBase
	for i := 1; i < failures && d < p.opts.BackoffMax; i++ {
		d *= 2
	}
	if d > p.opts.BackoffMax {
		d = p.opts.BackoffMax
	}
	return d
}

// dialMode says what connect does with a server that is not connected.
type dialMode int

const (
	// dialIdle waits for the end of the backoff after any failure.
	dialIdle dialMode = iota
	// dialCall connects at once after a lost connection.
	dialCall
	// dialHook connects whatever the backoff.
	dialHook
	// dialForce also connects a server that waits for a sign-in.
	dialForce
)

// ErrNotConnected: the call was not made, because its server could not
// be connected.
var ErrNotConnected = errors.New("mcp: server not connected")

func (p *Pool) connect(ctx context.Context, workspace, name string, mode dialMode) (*Client, State, error) {
	e := p.entry(workspace, name)
	if e == nil {
		return nil, State{}, fmt.Errorf("%w: %s", ErrUnknownServer, name)
	}
	e.mu.Lock()
	attempts := e.attempts
	e.mu.Unlock()
	// A call that waits here for a connection attempt in progress (its
	// server is restarting) ends with its turn: Stop cancels ctx (Claude
	// Code 2.1.353).
	if err := e.connMu.Lock(ctx); err != nil {
		return nil, e.snapshot(), err
	}
	defer e.connMu.Unlock()

	e.mu.Lock()
	if e.removed {
		e.mu.Unlock()
		return nil, State{}, fmt.Errorf("%w: %s", ErrUnknownServer, name)
	}
	unnoticed := false
	if c := e.client; c != nil {
		select {
		case <-c.Done():
			// Its end was not noticed yet (watch).
			p.lostLocked(e, e.gen, c)
			unnoticed = true
		default:
			e.mu.Unlock()
			return c, e.snapshot(), nil
		}
	}
	if mode != dialForce && e.state.Status == StatusNeedsAuth {
		e.mu.Unlock()
		return nil, e.snapshot(), fmt.Errorf("%w (%s)", ErrNeedsAuth, name)
	}
	wait := e.state.Status == StatusFailed && time.Now().Before(e.state.NextRetry)
	switch mode {
	case dialCall:
		wait = wait && !e.lost
	case dialHook:
		// Another caller's attempt failed while this one waited for it.
		wait = wait && !e.lost && e.attempts != attempts
	case dialForce:
		wait = false
	}
	if wait {
		msg := e.state.Error
		e.mu.Unlock()
		if unnoticed {
			p.changed(e)
		}
		return nil, e.snapshot(), fmt.Errorf("%w: %s", ErrBackoff, msg)
	}
	cfg := e.cfg
	e.gen++
	gen := e.gen
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	e.state.RetryOf = ""
	if e.failures > 0 && e.state.Status == StatusFailed {
		e.state.RetryOf = e.state.Error
	}
	e.state.Status = StatusConnecting
	e.state.Error = ""
	e.state.NextRetry = time.Time{}
	if e.log == nil && p.opts.LogDir != "" {
		dir := WorkspaceDir(workspace)
		e.log = &serverLog{path: serverLogPath(p.opts.LogDir, dir, name, time.Now()), cwd: dir}
		e.state.LogPath = e.log.path
	}
	log := e.log
	e.mu.Unlock()
	p.changed(e)

	began := time.Now()
	log.debug(fmt.Sprintf("Starting connection with timeout of %dms", p.StartupTimeoutOf(workspace).Milliseconds()))
	startCtx, cancel := context.WithTimeout(ctx, p.StartupTimeoutOf(workspace))
	defer cancel()
	var auth *authState
	if cfg.IsHTTP() {
		auth = newAuthState(p.opts.Tokens, TokenKey(cfg), p.httpClient(workspace))
	}
	e.mu.Lock()
	e.state.Authenticated = auth != nil && auth.tok != nil
	e.mu.Unlock()
	p.bump()
	handlers := Handlers{Notification: func(method string, params json.RawMessage) {
		p.onNotification(e, gen, method)
		if p.opts.OnNotification != nil {
			p.opts.OnNotification(workspace, name, method, params)
		}
	}}
	if log != nil || p.opts.OnStderr != nil {
		handlers.Stderr = func(line string) {
			log.debug("Server stderr: " + line)
			if p.opts.OnStderr != nil {
				p.opts.OnStderr(workspace, name, line)
			}
		}
	}
	if p.opts.OnRequest != nil {
		handlers.Request = func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			return p.opts.OnRequest(ctx, workspace, name, method, params)
		}
	}
	// roots/list: the workspace folder, as Claude Code answers with its
	// working directory.
	handlers.Roots = func() []string {
		if p.opts.Roots != nil {
			return p.opts.Roots(workspace)
		}
		if dir := WorkspaceDir(workspace); dir != "" {
			return []string{dir}
		}
		return []string{}
	}
	var sessionEnv []string
	if p.opts.SessionEnv != nil && cfg.IsStdio() {
		sessionEnv = p.opts.SessionEnv(e.session)
	}
	client, err := dialEnv(startCtx, cfg, WorkspaceDir(workspace), p.opts.Self, p.httpClient(workspace), auth, handlers, sessionEnv)
	var tools []Tool
	var prompts []Prompt
	var resources []Resource
	var skills SkillListing
	var toolsErr string
	var toolsLog [][2]string
	var leftOut []LeftOutTool
	if err == nil {
		// The server's capabilities are known from initialize on: a
		// channel message it pushes before its tools are listed is
		// delivered, not dropped as from a server without
		// claude/channel (Claude Code 2.1.347, D347-17).
		e.mu.Lock()
		if e.gen == gen && !e.removed {
			e.state.Server = client.Info()
			e.loading, e.early = true, nil
		}
		e.mu.Unlock()
		tools, leftOut, prompts, resources, toolsErr, toolsLog, err = listEverything(startCtx, client)
		// A list_changed that came while the lists were loading: that
		// kind is listed once more, and the newer list is the one kept
		// (Claude Code 2.1.347, D347-16).
		// loading stays set until the client is the entry's: a
		// notification that comes after this point is kept too, and
		// its list asked for once the server is connected.
		e.mu.Lock()
		early := e.early
		if e.gen == gen {
			e.early = nil
		}
		e.mu.Unlock()
		if err == nil && client.Info().HasTools && early["notifications/tools/list_changed"] {
			log.debug("Refreshing tools for a tools/list_changed notification received while the first list was loading")
			if t2, l2, e2, log2, err2 := listTools(startCtx, client); err2 == nil {
				tools, leftOut, toolsErr = t2, l2, e2
				toolsLog = append(toolsLog, log2...)
			}
		}
		if err == nil && client.Info().HasPrompts && early["notifications/prompts/list_changed"] {
			if p2, err2 := client.ListPrompts(startCtx); err2 == nil {
				prompts = p2
			}
		}
		if err == nil && client.Info().HasResources && early["notifications/resources/list_changed"] {
			if r2, err2 := client.ListResources(startCtx); err2 == nil {
				resources = r2
			}
		}
		if err != nil {
			_ = client.Close()
		} else if info := client.Info(); info.Modern && info.HasSkills && !p.skillsOff(workspace) {
			// A failed skills/list skips the server's skills only
			// (Claude Code: "skipping skill discovery").
			skills, _ = client.ListSkills(startCtx)
		}
	}

	e.mu.Lock()
	e.attempts++
	var late map[string]bool
	if e.gen == gen {
		late = e.early
		e.loading, e.early = false, nil
	}
	if e.gen != gen || e.removed {
		// Replaced, stopped or removed while connecting.
		e.mu.Unlock()
		if err == nil {
			_ = client.Close()
		}
		return nil, e.snapshot(), fmt.Errorf("mcp: server %s changed while connecting", name)
	}
	if err != nil {
		ms := time.Since(began).Milliseconds()
		log.debug(RedactURLs(fmt.Sprintf("Connection failed after %dms: %v", ms, err)))
		log.error(RedactURLs(fmt.Sprintf("Connection failed: %v", err)))
		p.failLocked(e, gen, err)
		e.lost = false
		e.mu.Unlock()
		p.changed(e)
		return nil, e.snapshot(), fmt.Errorf("mcp: server %s: %w", name, err)
	}
	log.debug(fmt.Sprintf("Successfully connected (transport: %s) in %dms", cfg.Transport(), time.Since(began).Milliseconds()))
	if info := client.Info(); log != nil {
		caps, _ := json.Marshal(struct {
			HasTools      bool `json:"hasTools"`
			HasPrompts    bool `json:"hasPrompts"`
			HasResources  bool `json:"hasResources"`
			ServerVersion struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"serverVersion"`
			Negotiated string `json:"negotiatedProtocolVersion"`
		}{HasTools: info.HasTools, HasPrompts: info.HasPrompts, HasResources: info.HasResources, ServerVersion: struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		}{info.Name, info.Version}, Negotiated: info.ProtocolVersion})
		log.debug("Connection established with capabilities: " + string(caps))
	}
	for _, l := range toolsLog {
		log.write(l[0], l[1])
	}
	e.client = client
	e.failures, e.lost = 0, false
	e.state.Status = StatusConnected
	e.state.Error, e.state.RetryOf = "", ""
	e.state.Challenge = nil
	e.state.Server = client.Info()
	e.state.Tools, e.state.Prompts, e.state.Resources = tools, prompts, resources
	e.state.ToolsError, e.state.LeftOut = toolsErr, leftOut
	e.state.Skills, e.state.SkillsDeclined = skills.Skills, skills.Declined
	e.mu.Unlock()
	p.changed(e)

	go p.watch(e, gen, client)
	for _, method := range []string{"notifications/tools/list_changed", "notifications/prompts/list_changed", "notifications/resources/list_changed"} {
		if late[method] {
			p.onNotification(e, gen, method)
		}
	}
	return client, e.snapshot(), nil
}

// failLocked records a failure and schedules an automatic retry. e.mu
// must be held. A 401 is not retried: the server waits for a sign-in.
func (p *Pool) failLocked(e *entry, gen int, err error) {
	defer p.bump()
	var challenge *AuthRequiredError
	if errors.As(err, &challenge) {
		c := e.client
		e.client = nil
		if c != nil {
			go func() { _ = c.Close() }()
		}
		e.failures = 0
		e.state.Status = StatusNeedsAuth
		e.state.RetryOf = ""
		e.state.Error = RedactURLs(challenge.Error())
		e.state.Challenge = challenge
		e.state.Tools, e.state.Prompts, e.state.Resources, e.state.Skills = nil, nil, nil, nil
		e.state.NextRetry = time.Time{}
		if e.timer != nil {
			e.timer.Stop()
			e.timer = nil
		}
		return
	}
	e.client = nil
	e.failures++
	e.state.Status = StatusFailed
	e.state.RetryOf = ""
	e.state.Error = RedactURLs(err.Error())
	e.state.Tools, e.state.Prompts, e.state.Resources, e.state.Skills = nil, nil, nil, nil
	delay := p.backoff(e.failures)
	e.state.NextRetry = time.Now().Add(delay)
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	if e.failures > p.opts.MaxAutoRestarts {
		// Give up retrying on our own; the next use after the backoff
		// (or mcp.restart) tries again.
		return
	}
	ws, name := e.key.workspace, e.key.name
	e.timer = time.AfterFunc(delay, func() {
		e.mu.Lock()
		stale := e.gen != gen || e.removed
		if !stale {
			e.state.Restarts++
		}
		e.mu.Unlock()
		if stale || p.isClosed() {
			return
		}
		_, _, _ = p.connect(context.Background(), ws, name, dialForce)
	})
}

func (p *Pool) isClosed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closed
}

// watch marks the server failed when its connection ends unexpectedly.
func (p *Pool) watch(e *entry, gen int, c *Client) {
	<-c.Done()
	e.mu.Lock()
	if e.gen != gen || e.client != c || e.removed {
		e.mu.Unlock()
		return
	}
	p.lostLocked(e, gen, c)
	e.mu.Unlock()
	p.changed(e)
}

// lostLocked records that the working connection c ended. e.mu must be
// held.
func (p *Pool) lostLocked(e *entry, gen int, c *Client) {
	err := c.Err()
	if err == nil {
		err = ErrClosed
	}
	e.log.error(RedactURLs(fmt.Sprintf("Connection closed: %v", err)))
	p.failLocked(e, gen, err)
	e.lost = true
}

// LeftOutTool is a tool not given to the model, with the schema error.
type LeftOutTool struct {
	Name   string
	Reason string
}

// keepTools drops the tools whose input schema fails APISchemaIssue, as
// Claude Code 2.1.341 does, with its log line for each.
func keepTools(tools []Tool) (kept []Tool, left []LeftOutTool, logLines [][2]string) {
	for _, t := range tools {
		if why := APISchemaIssue(t.InputSchema); why != "" {
			left = append(left, LeftOutTool{Name: t.Name, Reason: why})
			logLines = append(logLines, [2]string{"error", fmt.Sprintf("Skipping tool %q: its input schema would be rejected by the API (%s). Other tools from this server remain available.", t.Name, why)})
			continue
		}
		kept = append(kept, t)
	}
	return kept, left, logLines
}

// toolsRetryDelays are the waits before Claude Code 2.1.341 asks again
// for a tools/list it found invalid (live: "retrying in 250ms", 500ms,
// 1000ms, then "Failed to fetch tools: ...").
var toolsRetryDelays = []time.Duration{250 * time.Millisecond, 500 * time.Millisecond, time.Second}

// toolsTransportDelays are the waits before a tools/list that failed in
// transport is asked again, and toolsCutOffDelay the wait after a list
// whose event stream ended without the answer (Claude Code 2.1.351,
// measured: 250 ms, 500 ms; about 1 s).
var (
	toolsTransportDelays = []time.Duration{250 * time.Millisecond, 500 * time.Millisecond}
	toolsCutOffDelay     = time.Second
)

// listTools is tools/list with Claude Code's retries of an invalid
// result, then keepTools. An invalid list after the retries is not an
// error: it comes back as toolsErr (the server stays connected, with no
// tools), and logLines are the server-log lines to write (level,
// message).
//
// Claude Code 2.1.351 also asks again for a first list that did not
// arrive (D347-16, docs/cc-parity/captures/cc-2.1.351/mcp-first-list):
// when the event stream answering it ended without the answer
// ("tools/list was cut off; asking again", once, a second later, the
// first request cancelled), and when the request failed in transport
// ("tools/list failed (<error>); retrying in 250ms", then 500ms: three
// attempts before the connection fails).
func listTools(ctx context.Context, c *Client) (tools []Tool, left []LeftOutTool, toolsErr string, logLines [][2]string, err error) {
	transportFailures := 0
	askedAgain := false
	for attempt := 0; ; attempt++ {
		if askedAgain {
			tools, err = c.ListTools(ctx)
		} else {
			tools, err = c.ListTools(withCutOff(ctx))
		}
		var cut *CutOffError
		if errors.As(err, &cut) && !askedAgain {
			askedAgain = true
			logLines = append(logLines, [2]string{"debug", "tools/list was cut off; asking again"})
			select {
			case <-ctx.Done():
				return nil, nil, "", logLines, ctx.Err()
			case <-time.After(toolsCutOffDelay):
			}
			tools, err = c.ListTools(ctx)
			c.notify("notifications/cancelled", map[string]any{"requestId": cut.ID, "reason": "AbortError: The operation was aborted."})
		}
		var invalid *InvalidResultError
		// A JSON-RPC error to tools/list leaves the server connected
		// with no tools (Claude Code 2.1.351, live: "mcp list" shows
		// "! Connected · tools fetch failed — <message>").
		var rpcErr *RPCError
		if errors.As(err, &rpcErr) {
			return nil, nil, rpcErr.Message, append(logLines, [2]string{"error", "Failed to fetch tools: " + rpcErr.Message}), nil
		}
		if !errors.As(err, &invalid) {
			if err != nil && ctx.Err() == nil && !errors.Is(err, ErrClosed) && transportFailures < len(toolsTransportDelays) {
				d := toolsTransportDelays[transportFailures]
				transportFailures++
				logLines = append(logLines, [2]string{"debug", fmt.Sprintf("tools/list failed (%s); retrying in %dms", err.Error(), d.Milliseconds())})
				select {
				case <-ctx.Done():
					return nil, nil, "", logLines, ctx.Err()
				case <-time.After(d):
				}
				attempt--
				continue
			}
			if err != nil {
				return nil, nil, "", logLines, err
			}
			tools, left, more := keepTools(tools)
			return tools, left, "", append(logLines, more...), nil
		}
		if attempt == len(toolsRetryDelays) {
			return nil, nil, invalid.Error(), append(logLines, [2]string{"error", "Failed to fetch tools: " + invalid.Error()}), nil
		}
		d := toolsRetryDelays[attempt]
		logLines = append(logLines, [2]string{"debug", fmt.Sprintf("tools/list failed (%s); retrying in %dms", invalid.Error(), d.Milliseconds())})
		select {
		case <-ctx.Done():
			return nil, nil, "", logLines, ctx.Err()
		case <-time.After(d):
		}
	}
}

func listEverything(ctx context.Context, c *Client) (tools []Tool, left []LeftOutTool, prompts []Prompt, resources []Resource, toolsErr string, toolsLog [][2]string, err error) {
	info := c.Info()
	optional := func(err error) error {
		var rpcErr *RPCError
		if errors.As(err, &rpcErr) && rpcErr.Code == codeMethodNotFound {
			return nil
		}
		return err
	}
	if info.HasTools {
		if tools, left, toolsErr, toolsLog, err = listTools(ctx, c); optional(err) != nil {
			return nil, nil, nil, nil, "", nil, fmt.Errorf("tools/list: %w", err)
		}
	}
	if info.HasPrompts {
		if prompts, err = c.ListPrompts(ctx); optional(err) != nil {
			return nil, nil, nil, nil, "", nil, fmt.Errorf("prompts/list: %w", err)
		}
	}
	if info.HasResources {
		if resources, err = c.ListResources(ctx); optional(err) != nil {
			return nil, nil, nil, nil, "", nil, fmt.Errorf("resources/list: %w", err)
		}
	}
	return tools, left, prompts, resources, toolsErr, toolsLog, nil
}

// onNotification refreshes the cached lists on list_changed.
func (p *Pool) onNotification(e *entry, gen int, method string) {
	switch method {
	case "notifications/tools/list_changed", "notifications/prompts/list_changed", "notifications/resources/list_changed":
	default:
		return
	}
	e.mu.Lock()
	if e.gen == gen && e.client == nil && e.loading {
		// The first lists are being loaded: connect asks again for
		// this kind once they are in (Claude Code 2.1.347: "Refreshing
		// tools for a tools/list_changed notification received before
		// this handler was registered").
		if e.early == nil {
			e.early = map[string]bool{}
		}
		e.early[method] = true
		e.mu.Unlock()
		return
	}
	// The lists are numbered in the order of their notifications: the
	// answer to an earlier request that arrives after a later one's is
	// not the server's newest list and must not replace it (Claude Code
	// 2.1.353: "new tools disappearing when an older tool list arrived
	// late").
	if e.relistSeq == nil {
		e.relistSeq, e.relistDone = map[string]uint64{}, map[string]uint64{}
	}
	e.relistSeq[method]++
	seq := e.relistSeq[method]
	e.mu.Unlock()
	go func() {
		e.mu.Lock()
		c := e.client
		stale := e.gen != gen || c == nil
		e.mu.Unlock()
		if stale {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), p.opts.StartupTimeout)
		defer cancel()
		var tools []Tool
		var prompts []Prompt
		var resources []Resource
		var toolsErr string
		var leftOut []LeftOutTool
		var err error
		switch method {
		case "notifications/tools/list_changed":
			var invalid *InvalidResultError
			if tools, err = c.ListTools(ctx); errors.As(err, &invalid) {
				tools, toolsErr, err = nil, invalid.Error(), nil
			} else if err == nil {
				tools, leftOut, _ = keepTools(tools)
			}
		case "notifications/prompts/list_changed":
			prompts, err = c.ListPrompts(ctx)
		default:
			resources, err = c.ListResources(ctx)
		}
		if err != nil {
			// Asked and not answered: nothing waits for this list.
			e.mu.Lock()
			if e.relistDone != nil && e.relistDone[method] < seq {
				e.relistDone[method] = seq
			}
			e.mu.Unlock()
			return
		}
		e.mu.Lock()
		if e.gen != gen || e.client != c || seq < e.relistDone[method] {
			e.mu.Unlock()
			return
		}
		e.relistDone[method] = seq
		switch method {
		case "notifications/tools/list_changed":
			e.state.Tools, e.state.ToolsError, e.state.LeftOut = tools, toolsErr, leftOut
		case "notifications/prompts/list_changed":
			e.state.Prompts = prompts
		default:
			e.state.Resources = resources
		}
		e.mu.Unlock()
		p.changed(e)
	}()
}

// DefaultCallTimeout is Claude Code's MCP_TOOL_TIMEOUT default:
// 100,000,000 ms (about 27.8 hours). What ends a stuck call sooner is
// the idle limit (IdleLimit).
const DefaultCallTimeout = 100_000_000 * time.Millisecond

// Idle limits of one call (Claude Code): a server that sends neither
// the response nor a progress notification for that long is given up.
const (
	DefaultIdleRemote = 5 * time.Minute
	DefaultIdleStdio  = 30 * time.Minute
)

// IdleLimit is the idle limit of a server's calls: the entry's
// "timeout" when it sets one (at least one second), else
// CLAUDE_CODE_MCP_TOOL_IDLE_TIMEOUT (milliseconds; 0 disables), else 5
// minutes for a remote server and 30 for a stdio one.
func IdleLimit(cfg ServerConfig) time.Duration {
	if cfg.HasTimeout && cfg.TimeoutMS >= 1000 {
		return time.Duration(cfg.TimeoutMS) * time.Millisecond
	}
	if v := strings.TrimSpace(envx.Get("CLAUDE_CODE_MCP_TOOL_IDLE_TIMEOUT")); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n >= 0 {
			return time.Duration(n) * time.Millisecond
		}
	}
	if cfg.IsHTTP() || cfg.Transport() != "stdio" {
		return DefaultIdleRemote
	}
	return DefaultIdleStdio
}

// CallSpec is one tool call through the pool.
type CallSpec struct {
	Workspace, Server, Tool string
	Arguments               json.RawMessage
	// ToolUseID is the model's id of the call ("" outside a turn).
	ToolUseID string
	// Timeout bounds the call (0: the entry's "timeout", else the
	// pool's call timeout).
	Timeout time.Duration
	// Retry repeats the call once when a remote server's connection
	// failed under it (a tool with readOnlyHint or idempotentHint: the
	// response is presumed lost and calling again is safe). A stdio
	// server that ended is not called again, as in Claude Code.
	Retry bool
}

// Call runs a tool call: Claude Code's _meta, the idle limit, the
// per-server timeout and the retry of CallSpec. A call that did not run
// because its connection was over (the server forgot the session) is
// sent once more on a new connection, whatever Retry says.
func (p *Pool) Call(ctx context.Context, s CallSpec) (CallResult, error) {
	res, c, err := p.callOnce(ctx, s)
	if err == nil || ctx.Err() != nil {
		return res, err
	}
	if errors.Is(err, ErrNotRun) {
		res, _, err = p.callOnce(ctx, s)
		return res, err
	}
	if !s.Retry || !errors.Is(err, ErrClosed) {
		return res, err
	}
	if e := p.entry(s.Workspace, s.Server); e != nil {
		e.mu.Lock()
		remote := e.cfg.IsHTTP() || e.cfg.Transport() != "stdio"
		// The connection did not fail: the pool closed it because the
		// server refused another request's credentials. The server may
		// well have this call and be running it, so it is not sent
		// again (Claude Code 2.1.353: "an MCP tool call could run twice
		// after an HTTP server rejected another request's credentials").
		refused := c != nil && e.authClosed == c
		e.mu.Unlock()
		if !remote || refused {
			return res, err
		}
	}
	res, _, err = p.callOnce(ctx, s)
	return res, err
}

// callOnce sends the call once; c is the connection it went on (nil
// when there was none).
func (p *Pool) callOnce(ctx context.Context, s CallSpec) (res CallResult, c *Client, err error) {
	c, err = p.callClient(ctx, s.Workspace, s.Server)
	if err != nil {
		return CallResult{}, nil, err
	}
	timeout, idle := s.Timeout, time.Duration(0)
	if e := p.entry(s.Workspace, s.Server); e != nil {
		e.mu.Lock()
		cfg := e.cfg
		e.mu.Unlock()
		// An entry's "timeout" (milliseconds, at least one second, as in
		// Claude Code) bounds the calls of that server.
		if cfg.HasTimeout && cfg.TimeoutMS >= 1000 {
			timeout = time.Duration(cfg.TimeoutMS) * time.Millisecond
		}
		idle = IdleLimit(cfg)
	}
	if timeout <= 0 {
		timeout = p.callTimeoutFor(s.Workspace)
	}
	outer := ctx
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	r, err := c.CallToolWith(ctx, s.Tool, s.Arguments, CallOptions{ToolUseID: s.ToolUseID, Idle: idle, Server: s.Server})
	if err != nil && outer.Err() == nil && errors.Is(ctx.Err(), context.DeadlineExceeded) && errors.Is(err, context.DeadlineExceeded) {
		err = &CallTimeoutError{Server: s.Server, Tool: s.Tool, After: timeout}
	}
	return r, c, p.checkAuth(s.Workspace, s.Server, c, err)
}

// CallTimeoutError ends a call that ran past its time limit
// (MCP_TOOL_TIMEOUT or the server's "timeout"). Its text is Claude
// Code's (2.1.358, live, capture cc-2.1.358/extensions-runtime, case
// mc4: "timed out after 1s" for a limit of 1500 ms).
type CallTimeoutError struct {
	Server, Tool string
	After        time.Duration
}

func (e *CallTimeoutError) Error() string {
	secs := int(e.After / time.Second)
	after := fmt.Sprintf("%ds", secs)
	if secs >= 60 {
		after = fmt.Sprintf("%dm %ds", secs/60, secs%60)
	}
	return fmt.Sprintf(`MCP server "%s" tool "%s" timed out after %s`, e.Server, e.Tool, after)
}

// Unwrap keeps the error a deadline's for the callers that ask.
func (e *CallTimeoutError) Unwrap() error { return context.DeadlineExceeded }

// CallTimeoutOf is the time limit of one call of a server.
func (p *Pool) CallTimeoutOf(workspace, server string) time.Duration {
	return p.callTimeoutOf(workspace, server)
}

// CallTimeout is the configured bound of one call.
func (p *Pool) CallTimeout() time.Duration { return p.opts.CallTimeout }

// SetLimits gives the servers of one workspace key their own bounds of a
// connection attempt and of a call (0: the pool's): a session whose
// shell set MCP_TIMEOUT or MCP_TOOL_TIMEOUT.
func (p *Pool) SetLimits(workspace string, startup, call time.Duration) {
	if startup <= 0 && call <= 0 {
		p.limits.Delete(workspace)
		return
	}
	p.limits.Store(workspace, [2]time.Duration{startup, call})
}

// StartupTimeoutOf is the bound of one connection attempt of a
// workspace key's servers.
func (p *Pool) StartupTimeoutOf(workspace string) time.Duration {
	if v, ok := p.limits.Load(workspace); ok {
		if d := v.([2]time.Duration)[0]; d > 0 {
			return d
		}
	}
	return p.opts.StartupTimeout
}

// callTimeoutFor is the bound of one call of a workspace key's servers
// that have no "timeout" of their own.
func (p *Pool) callTimeoutFor(workspace string) time.Duration {
	if v, ok := p.limits.Load(workspace); ok {
		if d := v.([2]time.Duration)[1]; d > 0 {
			return d
		}
	}
	return p.opts.CallTimeout
}

// StartupTimeout is the configured bound of one connection attempt
// (connect, initialize and listing).
func (p *Pool) StartupTimeout() time.Duration { return p.opts.StartupTimeout }

// CallTool calls a tool of a server (connecting it when needed) within
// the pool's call timeout.
func (p *Pool) CallTool(ctx context.Context, workspace, server, tool string, arguments json.RawMessage) (CallResult, error) {
	return p.CallToolWithin(ctx, workspace, server, tool, arguments, p.callTimeoutOf(workspace, server))
}

// callTimeoutOf is the bound of one call of a server: the pool's, or the
// entry's "timeout" (milliseconds, at least one second, as in Claude
// Code).
func (p *Pool) callTimeoutOf(workspace, server string) time.Duration {
	timeout := p.callTimeoutFor(workspace)
	if e := p.entry(workspace, server); e != nil {
		e.mu.Lock()
		if ms := e.cfg.TimeoutMS; e.cfg.HasTimeout && ms >= 1000 {
			timeout = time.Duration(ms) * time.Millisecond
		}
		e.mu.Unlock()
	}
	return timeout
}

// CallHook calls a tool for an mcp_tool hook, within ctx. It connects
// the server whatever its backoff, and answers ErrNotConnected when that
// fails. When the connection ends because the server forgot the session,
// the call is made once more on a new one, even if it may have run:
// Claude Code 2.1.354 does so for every hook call that was waiting on
// the connection ("mcp_tool hooks retry, so they may run twice"). Any
// other failure (refused, cut off, a server that exited) is the hook's
// answer.
func (p *Pool) CallHook(ctx context.Context, workspace, server, tool string, arguments json.RawMessage) (CallResult, error) {
	for again := false; ; again = true {
		c, err := p.hookClient(ctx, workspace, server)
		if err != nil {
			if ctx.Err() != nil {
				return CallResult{}, ctx.Err()
			}
			return CallResult{}, fmt.Errorf("%w: %w", ErrNotConnected, err)
		}
		cctx, cancel := context.WithTimeout(ctx, p.callTimeoutOf(workspace, server))
		res, err := c.CallTool(cctx, tool, arguments)
		cancel()
		if err == nil || again || ctx.Err() != nil || !errors.Is(err, ErrSessionEnded) && !errors.Is(err, ErrNotRun) {
			return res, p.checkAuth(workspace, server, c, err)
		}
	}
}

// onServer runs f on the server's connection, and once more on a new
// one when the server did not take the request up because the
// connection was over.
func (p *Pool) onServer(ctx context.Context, workspace, server string, f func(*Client) error) error {
	for again := false; ; again = true {
		c, err := p.callClient(ctx, workspace, server)
		if err != nil {
			return err
		}
		if err = f(c); err == nil || again || ctx.Err() != nil || !errors.Is(err, ErrNotRun) {
			return p.checkAuth(workspace, server, c, err)
		}
	}
}

// CallToolWithin is CallTool bounded by timeout instead of the pool's
// call timeout (a call moved to the background runs longer).
func (p *Pool) CallToolWithin(ctx context.Context, workspace, server, tool string, arguments json.RawMessage, timeout time.Duration) (res CallResult, err error) {
	if timeout <= 0 {
		timeout = p.callTimeoutFor(workspace)
	}
	err = p.onServer(ctx, workspace, server, func(c *Client) error {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		res, err = c.CallTool(ctx, tool, arguments)
		return err
	})
	return res, err
}

// GetPrompt renders a prompt of a server.
func (p *Pool) GetPrompt(ctx context.Context, workspace, server, prompt string, arguments map[string]string) (res PromptResult, err error) {
	err = p.onServer(ctx, workspace, server, func(c *Client) error {
		ctx, cancel := context.WithTimeout(ctx, p.opts.CallTimeout)
		defer cancel()
		res, err = c.GetPrompt(ctx, prompt, arguments)
		return err
	})
	return res, err
}

// ReadSkill reads and checks the SKILL.md of one of a server's skills
// (ReadSkillMD). The entry must be one the server listed.
func (p *Pool) ReadSkill(ctx context.Context, workspace, server string, e SkillEntry) (text string, err error) {
	if p.skillsOff(workspace) {
		return "", ErrSkillsOff
	}
	err = p.onServer(ctx, workspace, server, func(c *Client) error {
		ctx, cancel := context.WithTimeout(ctx, p.opts.CallTimeout)
		defer cancel()
		text, err = c.ReadSkillMD(ctx, e)
		return err
	})
	return text, err
}

// ReadResource reads a resource of a server.
func (p *Pool) ReadResource(ctx context.Context, workspace, server, uri string) (res []ResourceContent, err error) {
	err = p.onServer(ctx, workspace, server, func(c *Client) error {
		ctx, cancel := context.WithTimeout(ctx, p.opts.CallTimeout)
		defer cancel()
		res, err = c.ReadResource(ctx, uri)
		return err
	})
	return res, err
}

// checkAuth turns a server that refused a call with a 401 (a revoked or
// expired grant that could not be refreshed) into a server waiting for
// a sign-in. It returns err.
func (p *Pool) checkAuth(workspace, name string, c *Client, err error) error {
	if err == nil || !IsAuthRequired(err) {
		return err
	}
	e := p.entry(workspace, name)
	if e == nil {
		return err
	}
	e.mu.Lock()
	if e.client != c {
		e.mu.Unlock()
		return err
	}
	e.gen++
	e.authClosed = c
	p.failLocked(e, e.gen, err)
	e.mu.Unlock()
	p.changed(e)
	return err
}

// Authenticate starts an OAuth sign-in for a remote server. The caller
// runs Flow.Wait and then SaveGrant.
func (p *Pool) Authenticate(ctx context.Context, workspace, name string) (*Flow, error) {
	e := p.entry(workspace, name)
	if e == nil {
		return nil, fmt.Errorf("%w: %s", ErrUnknownServer, name)
	}
	if p.opts.Tokens == nil {
		return nil, errors.New("mcp: OAuth is not available (no token store)")
	}
	e.mu.Lock()
	cfg := e.cfg
	var challenge AuthRequiredError
	if e.state.Challenge != nil {
		challenge = *e.state.Challenge
	}
	e.mu.Unlock()
	if !cfg.IsHTTP() || cfg.IsWS() {
		return nil, fmt.Errorf("mcp: server %s is not an HTTP or SSE server; only those sign in", name)
	}
	hc := p.httpClient(workspace)
	if hc != nil && p.opts.HTTPClient == nil && hc.Timeout == 0 {
		c := *hc
		c.Timeout = 30 * time.Second // as StartAuth's default client
		hc = &c
	}
	o := AuthOptions{HTTPClient: hc, ServerURL: cfg.URL, ResourceMetadata: challenge.ResourceMetadata,
		Scope: challenge.Scope, ClientName: p.opts.Self.Name}
	if cfg.OAuth != nil {
		o.ClientID, o.CallbackPort = cfg.OAuth.ClientID, cfg.OAuth.CallbackPort
		if cfg.OAuth.Scope != "" {
			o.Scope = cfg.OAuth.Scope
		}
	}
	o.AuthServerMetadataURL = cfg.AuthServerMetadataURL
	if o.ClientID != "" {
		if t, err := p.opts.Tokens.Load(ClientSecretKey(cfg)); err == nil && t != nil && t.ClientID == o.ClientID {
			o.ClientSecret = t.ClientSecret
		}
	}
	if o.CallbackPort == 0 {
		o.CallbackPort = CallbackPortFromEnv(os.LookupEnv)
	}
	return StartAuth(ctx, o)
}

// CallbackPortFromEnv is the fixed OAuth callback port of
// SXH_MCP_OAUTH_CALLBACK_PORT or Claude Code's MCP_OAUTH_CALLBACK_PORT
// (0 = pick a free port), for servers whose definition sets none.
func CallbackPortFromEnv(lookup func(string) (string, bool)) int {
	for _, n := range []string{"SXH_MCP_OAUTH_CALLBACK_PORT", "MCP_OAUTH_CALLBACK_PORT"} {
		if v, ok := lookup(n); ok {
			if p, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && p > 0 && p <= 65535 {
				return p
			}
		}
	}
	return 0
}

// SaveGrant stores a grant obtained by Authenticate and reconnects the
// server with it.
func (p *Pool) SaveGrant(ctx context.Context, workspace, name string, t *Token) (State, error) {
	e := p.entry(workspace, name)
	if e == nil {
		return State{}, fmt.Errorf("%w: %s", ErrUnknownServer, name)
	}
	e.mu.Lock()
	cfg := e.cfg
	e.mu.Unlock()
	if t.ServerURL != cfg.URL {
		return e.snapshot(), fmt.Errorf("mcp: server %s changed its URL during the sign-in", name)
	}
	if err := p.opts.Tokens.Save(TokenKey(cfg), t); err != nil {
		return e.snapshot(), err
	}
	return p.Restart(ctx, workspace, name)
}

// ClearAuth revokes a server's stored grant at its authorization
// server (RFC 7009, best effort, as Claude Code's Clear authentication),
// deletes it and disconnects the server; the next connection asks for a
// sign-in again if the server requires one.
func (p *Pool) ClearAuth(ctx context.Context, workspace, name string) (State, error) {
	e := p.entry(workspace, name)
	if e == nil {
		return State{}, fmt.Errorf("%w: %s", ErrUnknownServer, name)
	}
	if p.opts.Tokens == nil {
		return e.snapshot(), nil
	}
	e.mu.Lock()
	cfg, log := e.cfg, e.log
	e.mu.Unlock()
	if t, err := p.opts.Tokens.Load(TokenKey(cfg)); err == nil && t != nil && cfg.IsHTTP() {
		hc := p.httpClient(workspace)
		if hc == nil {
			hc = netx.Client(30 * time.Second)
		} else if p.opts.HTTPClient == nil && hc.Timeout == 0 {
			c := *hc
			c.Timeout = 30 * time.Second
			hc = &c
		}
		logf := func(msg string) { log.debug(msg) }
		if meta, ok := revocationMetadata(ctx, hc, cfg.URL, cfg.AuthServerMetadataURL); !ok {
			logf("No OAuth metadata found")
		} else {
			revokeGrant(ctx, hc, meta, t, logf)
		}
	}
	if err := p.opts.Tokens.Delete(TokenKey(cfg)); err != nil {
		return e.snapshot(), err
	}
	p.stop(e, false)
	e.mu.Lock()
	e.state.Authenticated = false
	e.state.Challenge = nil
	e.mu.Unlock()
	p.changed(e)
	return e.snapshot(), nil
}

// HasGrant reports whether a grant is stored for a server.
func (p *Pool) HasGrant(cfg ServerConfig) bool {
	if p.opts.Tokens == nil || !cfg.IsHTTP() {
		return false
	}
	t, _ := p.opts.Tokens.Load(TokenKey(cfg))
	return t != nil
}

// Close stops every server. The pool cannot be used afterwards.
func (p *Pool) Close() {
	p.mu.Lock()
	p.closed = true
	list := make([]*entry, 0, len(p.entries))
	for _, e := range p.entries {
		list = append(list, e)
	}
	p.entries = map[poolKey]*entry{}
	p.mu.Unlock()
	var wg sync.WaitGroup
	for _, e := range list {
		wg.Add(1)
		go func(e *entry) {
			defer wg.Done()
			p.stop(e, true)
		}(e)
	}
	wg.Wait()
}
