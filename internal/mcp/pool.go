package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"sync"
	"time"
)

// Status is the connection state of a pooled server.
type Status string

const (
	StatusIdle       Status = "idle"       // known, not started yet (lazy)
	StatusConnecting Status = "connecting" // handshake in progress
	StatusConnected  Status = "connected"
	StatusFailed     Status = "failed" // last attempt failed or the connection dropped
)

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
	// Restarts counts connection attempts after the first success or
	// failure; NextRetry is when the pool reconnects on its own (zero
	// when no retry is scheduled).
	Restarts  int
	NextRetry time.Time
}

// PoolOptions configures a Pool. Zero values select the defaults.
type PoolOptions struct {
	Self           ClientInfo
	StartupTimeout time.Duration // connect + initialize + listing (15s)
	CallTimeout    time.Duration // one call (120s)
	BackoffBase    time.Duration // first retry delay (1s), doubling
	BackoffMax     time.Duration // retry delay cap (60s)
	// MaxAutoRestarts bounds automatic reconnects after a failure (5);
	// Restart or a successful connection resets the count.
	MaxAutoRestarts int
	HTTPClient      *http.Client
	// OnChange is called (outside pool locks) after every state change.
	OnChange func(State)
}

func (o *PoolOptions) defaults() {
	if o.StartupTimeout <= 0 {
		o.StartupTimeout = 15 * time.Second
	}
	if o.CallTimeout <= 0 {
		o.CallTimeout = 120 * time.Second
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

type entry struct {
	key poolKey

	// connMu serializes connection attempts for this server.
	connMu sync.Mutex

	mu       sync.Mutex
	cfg      ServerConfig
	client   *Client
	state    State
	failures int
	timer    *time.Timer
	gen      int // bumped on every (re)connect/stop; stale watchers exit
	removed  bool
}

// Pool keeps one MCP connection per (workspace, server name). Servers
// start lazily on first use, reconnect with exponential backoff after a
// failure, and report every state change through OnChange.
type Pool struct {
	opts PoolOptions

	mu      sync.Mutex
	entries map[poolKey]*entry
	closed  bool
}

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
	return s
}

func (p *Pool) changed(e *entry) {
	if p.opts.OnChange != nil {
		p.opts.OnChange(e.snapshot())
	}
}

// Register makes a server known for a workspace without starting it. A
// definition whose fingerprint differs from the registered one replaces
// it and drops the running connection. It returns the current state.
func (p *Pool) Register(workspace string, cfg ServerConfig) State {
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
	if old != nil {
		_ = old.Close()
	}
	if !same && !fresh {
		p.changed(e)
	}
	return e.snapshot()
}

// Remove forgets a server and closes its connection.
func (p *Pool) Remove(workspace, name string) {
	key := poolKey{workspace, name}
	p.mu.Lock()
	e := p.entries[key]
	delete(p.entries, key)
	p.mu.Unlock()
	if e != nil {
		p.stop(e, true)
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
	e.state.Error = ""
	e.state.NextRetry = time.Time{}
	e.mu.Unlock()
	if c != nil {
		_ = c.Close()
	}
}

func (p *Pool) entry(workspace, name string) *entry {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.entries[poolKey{workspace, name}]
}

// State returns the state of one server.
func (p *Pool) State(workspace, name string) (State, bool) {
	e := p.entry(workspace, name)
	if e == nil {
		return State{}, false
	}
	return e.snapshot(), true
}

// States lists the servers registered for a workspace, sorted by name.
func (p *Pool) States(workspace string) []State {
	p.mu.Lock()
	var list []*entry
	for k, e := range p.entries {
		if k.workspace == workspace {
			list = append(list, e)
		}
	}
	p.mu.Unlock()
	out := make([]State, 0, len(list))
	for _, e := range list {
		out = append(out, e.snapshot())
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
	_, st, err := p.connect(ctx, workspace, name, false)
	return st, err
}

// Client returns the connected client of a server, connecting it when
// needed.
func (p *Pool) Client(ctx context.Context, workspace, name string) (*Client, error) {
	c, _, err := p.connect(ctx, workspace, name, false)
	return c, err
}

// Restart drops the connection (and the child process) and connects
// again immediately, ignoring any backoff.
func (p *Pool) Restart(ctx context.Context, workspace, name string) (State, error) {
	e := p.entry(workspace, name)
	if e == nil {
		return State{}, fmt.Errorf("%w: %s", ErrUnknownServer, name)
	}
	p.stop(e, false)
	e.mu.Lock()
	e.failures = 0
	e.state.Restarts++
	e.mu.Unlock()
	_, st, err := p.connect(ctx, workspace, name, true)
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

func (p *Pool) connect(ctx context.Context, workspace, name string, force bool) (*Client, State, error) {
	e := p.entry(workspace, name)
	if e == nil {
		return nil, State{}, fmt.Errorf("%w: %s", ErrUnknownServer, name)
	}
	e.connMu.Lock()
	defer e.connMu.Unlock()

	e.mu.Lock()
	if e.removed {
		e.mu.Unlock()
		return nil, State{}, fmt.Errorf("%w: %s", ErrUnknownServer, name)
	}
	if e.client != nil {
		c := e.client
		e.mu.Unlock()
		return c, e.snapshot(), nil
	}
	if !force && e.state.Status == StatusFailed && time.Now().Before(e.state.NextRetry) {
		msg := e.state.Error
		e.mu.Unlock()
		return nil, e.snapshot(), fmt.Errorf("%w: %s", ErrBackoff, msg)
	}
	cfg := e.cfg
	e.gen++
	gen := e.gen
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	e.state.Status = StatusConnecting
	e.state.Error = ""
	e.state.NextRetry = time.Time{}
	e.mu.Unlock()
	p.changed(e)

	startCtx, cancel := context.WithTimeout(ctx, p.opts.StartupTimeout)
	defer cancel()
	client, err := Dial(startCtx, cfg, workspace, p.opts.Self, p.opts.HTTPClient, func(method string, _ json.RawMessage) {
		p.onNotification(e, gen, method)
	})
	var tools []Tool
	var prompts []Prompt
	var resources []Resource
	if err == nil {
		tools, prompts, resources, err = listEverything(startCtx, client)
		if err != nil {
			_ = client.Close()
		}
	}

	e.mu.Lock()
	if e.gen != gen || e.removed {
		// Replaced, stopped or removed while connecting.
		e.mu.Unlock()
		if err == nil {
			_ = client.Close()
		}
		return nil, e.snapshot(), fmt.Errorf("mcp: server %s changed while connecting", name)
	}
	if err != nil {
		p.failLocked(e, gen, err)
		e.mu.Unlock()
		p.changed(e)
		return nil, e.snapshot(), fmt.Errorf("mcp: server %s: %w", name, err)
	}
	e.client = client
	e.failures = 0
	e.state.Status = StatusConnected
	e.state.Error = ""
	e.state.Server = client.Info()
	e.state.Tools, e.state.Prompts, e.state.Resources = tools, prompts, resources
	e.mu.Unlock()
	p.changed(e)

	go p.watch(e, gen, client)
	return client, e.snapshot(), nil
}

// failLocked records a failure and schedules an automatic retry. e.mu
// must be held.
func (p *Pool) failLocked(e *entry, gen int, err error) {
	e.client = nil
	e.failures++
	e.state.Status = StatusFailed
	e.state.Error = err.Error()
	e.state.Tools, e.state.Prompts, e.state.Resources = nil, nil, nil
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
		_, _, _ = p.connect(context.Background(), ws, name, true)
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
	err := c.Err()
	if err == nil {
		err = ErrClosed
	}
	p.failLocked(e, gen, err)
	e.mu.Unlock()
	p.changed(e)
}

func listEverything(ctx context.Context, c *Client) (tools []Tool, prompts []Prompt, resources []Resource, err error) {
	info := c.Info()
	optional := func(err error) error {
		var rpcErr *RPCError
		if errors.As(err, &rpcErr) && rpcErr.Code == codeMethodNotFound {
			return nil
		}
		return err
	}
	if info.HasTools {
		if tools, err = c.ListTools(ctx); optional(err) != nil {
			return nil, nil, nil, fmt.Errorf("tools/list: %w", err)
		}
	}
	if info.HasPrompts {
		if prompts, err = c.ListPrompts(ctx); optional(err) != nil {
			return nil, nil, nil, fmt.Errorf("prompts/list: %w", err)
		}
	}
	if info.HasResources {
		if resources, err = c.ListResources(ctx); optional(err) != nil {
			return nil, nil, nil, fmt.Errorf("resources/list: %w", err)
		}
	}
	return tools, prompts, resources, nil
}

// onNotification refreshes the cached lists on list_changed.
func (p *Pool) onNotification(e *entry, gen int, method string) {
	switch method {
	case "notifications/tools/list_changed", "notifications/prompts/list_changed", "notifications/resources/list_changed":
	default:
		return
	}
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
		var err error
		switch method {
		case "notifications/tools/list_changed":
			tools, err = c.ListTools(ctx)
		case "notifications/prompts/list_changed":
			prompts, err = c.ListPrompts(ctx)
		default:
			resources, err = c.ListResources(ctx)
		}
		if err != nil {
			return
		}
		e.mu.Lock()
		if e.gen != gen || e.client != c {
			e.mu.Unlock()
			return
		}
		switch method {
		case "notifications/tools/list_changed":
			e.state.Tools = tools
		case "notifications/prompts/list_changed":
			e.state.Prompts = prompts
		default:
			e.state.Resources = resources
		}
		e.mu.Unlock()
		p.changed(e)
	}()
}

// CallTimeout is the configured bound of one call.
func (p *Pool) CallTimeout() time.Duration { return p.opts.CallTimeout }

// StartupTimeout is the configured bound of one connection attempt
// (connect, initialize and listing).
func (p *Pool) StartupTimeout() time.Duration { return p.opts.StartupTimeout }

// CallTool calls a tool of a server (connecting it when needed) within
// the pool's call timeout.
func (p *Pool) CallTool(ctx context.Context, workspace, server, tool string, arguments json.RawMessage) (CallResult, error) {
	c, err := p.Client(ctx, workspace, server)
	if err != nil {
		return CallResult{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, p.opts.CallTimeout)
	defer cancel()
	return c.CallTool(ctx, tool, arguments)
}

// GetPrompt renders a prompt of a server.
func (p *Pool) GetPrompt(ctx context.Context, workspace, server, prompt string, arguments map[string]string) (PromptResult, error) {
	c, err := p.Client(ctx, workspace, server)
	if err != nil {
		return PromptResult{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, p.opts.CallTimeout)
	defer cancel()
	return c.GetPrompt(ctx, prompt, arguments)
}

// ReadResource reads a resource of a server.
func (p *Pool) ReadResource(ctx context.Context, workspace, server, uri string) ([]ResourceContent, error) {
	c, err := p.Client(ctx, workspace, server)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, p.opts.CallTimeout)
	defer cancel()
	return c.ReadResource(ctx, uri)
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
