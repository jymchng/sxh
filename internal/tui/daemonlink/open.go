package daemonlink

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// session.open (PERF-BOOT-10, feature session_open; docs/protocol.md):
// the launch sends, in one request, the requests its code is about to
// make (steps, run in order) and the reads its first screen makes
// (reads, answered by session.open.read notifications). The answers are
// kept here, and the launch code then runs unchanged: each of its calls
// that matches a kept answer gets that answer instead of a round trip.
// So every message, dialog and decision stays where it was, and a call
// nobody foresaw simply goes to the daemon.
//
// Rules that keep the answers as fresh as the calls they replace:
//
//   - a step's answer is used once, by the first matching call;
//   - a read's answer is used once per time it was asked, and only for
//     primeTTL; the reads run after the steps, so they are at least as
//     new as the snapshot's cursor (later changes come as events);
//   - a call that matches nothing and may change state (anything but a
//     read) drops every kept answer: the requests after it go to the
//     daemon, as they would have.

// SessionPlaceholder stands, in OpenCall params, for the session of the
// open (OpenRequest.SessionID, or the session a step creates).
const SessionPlaceholder = "$session"

// primeTTL bounds how long a kept answer may stand in for a call.
const primeTTL = 10 * time.Second

// ErrOpenUnsupported: the daemon has no session.open (an older one);
// the caller makes its requests one by one.
var ErrOpenUnsupported = errors.New("sxh-daemon has no session.open")

// OpenCall is one step or read of a session.open.
type OpenCall struct {
	Method string
	Params map[string]any
	// View "values": settings.get with the values only (PERF-BOOT-06).
	View string
	// StopIf ends the steps after this one when the answer has these
	// members (Code Mode's opt-in: the question is asked first).
	StopIf map[string]any
	// Loose names params members a call may differ in and still match
	// (a session.create's idempotency key and default name are made
	// again when the launch code sends it).
	Loose []string
	// Optional: as a step, an error does not end the steps.
	Optional bool
	// KeepOnWrite: as a read, its answer stays when a call that may
	// change state goes to the daemon (a fact no session request
	// changes: shell.status's allow-list).
	KeepOnWrite bool
}

// OpenRequest is a session.open.
type OpenRequest struct {
	// SessionID is the session the steps work on; empty when a step
	// creates it.
	SessionID string
	Steps     []OpenCall
	Reads     []OpenCall
}

// OpenResult is what session.open answered.
type OpenResult struct {
	SessionID string
	// Answered is the number of steps answered (all unless one failed
	// or stopped the open).
	Answered int
	Stopped  bool
}

// primeEntry is one kept answer.
type primeEntry struct {
	method  string
	params  map[string]any // with the session filled in
	key     string         // canonical params
	loose   []string
	keep    bool          // OpenCall.KeepOnWrite
	ready   chan struct{} // closed once result/err are set
	result  json.RawMessage
	err     error
	expires time.Time
}

// openReads are the reads of one session.open still to come.
type openReads struct {
	entries []*primeEntry // by index
	left    int
}

// primeSet holds the kept answers of a link.
type primeSet struct {
	live   atomic.Int32 // entries kept (fast path: 0 = nothing to look up)
	mu     sync.Mutex
	record []*primeEntry
	reads  []*primeEntry
	opens  map[string]*openReads // open id → its reads still coming
	seq    atomic.Int64
	// used counts the calls answered from kept answers (tests).
	used atomic.Int64
}

func (p *primeSet) count() {
	p.live.Store(int32(len(p.record) + len(p.reads)))
}

// dropAll forgets every kept answer (the reads still under way are
// dropped as they come).
func (p *primeSet) dropAll() {
	p.record = nil
	kept := p.reads[:0]
	for _, e := range p.reads {
		if e.keep {
			kept = append(kept, e)
		}
	}
	p.reads = kept
	p.count()
}

// PrimedCalls reports how many calls were answered from session.open's
// kept answers (tests and the start-up trace).
func (l *Client) PrimedCalls() int64 { return l.primes.used.Load() }

// PendingPrimes reports the kept answers not used yet (tests).
func (l *Client) PendingPrimes() (steps, reads []string) {
	l.primes.mu.Lock()
	defer l.primes.mu.Unlock()
	for _, e := range l.primes.record {
		steps = append(steps, e.method)
	}
	for _, e := range l.primes.reads {
		reads = append(reads, e.method)
	}
	return steps, reads
}

// DropPrimes forgets the kept answers, all of them.
func (l *Client) DropPrimes() {
	l.primes.mu.Lock()
	l.primes.record, l.primes.reads = nil, nil
	l.primes.count()
	l.primes.mu.Unlock()
}

// Open sends session.open. A daemon without it gives ErrOpenUnsupported
// (nothing is kept). Any other failure is returned as is, with nothing
// kept: the caller's calls then go to the daemon one by one.
func (l *Client) Open(ctx context.Context, req OpenRequest) (OpenResult, error) {
	openID := "o" + strconv.FormatInt(l.primes.seq.Add(1), 10)
	reads := make([]*primeEntry, len(req.Reads))
	for i, r := range req.Reads {
		reads[i] = &primeEntry{method: r.Method, params: r.Params, keep: r.KeepOnWrite, ready: make(chan struct{})}
	}
	if len(reads) > 0 {
		l.primes.mu.Lock()
		if l.primes.opens == nil {
			l.primes.opens = map[string]*openReads{}
		}
		l.primes.opens[openID] = &openReads{entries: reads, left: len(reads)}
		l.primes.mu.Unlock()
	}
	forget := func() {
		l.primes.mu.Lock()
		delete(l.primes.opens, openID)
		l.primes.mu.Unlock()
	}
	wire := func(cs []OpenCall) []map[string]any {
		out := make([]map[string]any, 0, len(cs))
		for _, c := range cs {
			m := map[string]any{"method": c.Method}
			if c.Params != nil {
				m["params"] = c.Params
			}
			if c.View != "" {
				m["view"] = c.View
			}
			if len(c.StopIf) > 0 {
				m["stop_if"] = c.StopIf
			}
			if c.Optional {
				m["optional"] = true
			}
			out = append(out, m)
		}
		return out
	}
	params := map[string]any{"open_id": openID, "steps": wire(req.Steps)}
	if req.SessionID != "" {
		params["session_id"] = req.SessionID
	}
	if len(req.Reads) > 0 {
		params["reads"] = wire(req.Reads)
	}
	var out struct {
		SessionID string `json:"session_id"`
		Steps     []struct {
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  *wireError      `json:"error"`
		} `json:"steps"`
		Stopped bool `json:"stopped"`
		Reads   int  `json:"reads"`
	}
	if err := l.doWire(ctx, "session.open", params, &out); err != nil {
		forget()
		var re *RPCError
		if errors.As(err, &re) && re.Code == jsonrpcMethodNotFound {
			return OpenResult{}, ErrOpenUnsupported
		}
		return OpenResult{}, err
	}
	sid := out.SessionID
	expires := time.Now().Add(primeTTL)
	record := make([]*primeEntry, 0, len(out.Steps))
	for i, st := range out.Steps {
		if i >= len(req.Steps) {
			break
		}
		c := req.Steps[i]
		e := &primeEntry{method: c.Method, params: fillSession(c.Params, sid), loose: c.Loose, ready: make(chan struct{}), expires: expires}
		e.key = canonical(e.params, e.loose)
		e.result = st.Result
		if st.Error != nil {
			e.err = st.Error.rpc(c.Method)
		}
		close(e.ready)
		record = append(record, e)
	}
	l.primes.mu.Lock()
	l.primes.record = append(l.primes.record, record...)
	if out.Reads > 0 && len(reads) > 0 {
		for _, e := range reads {
			e.params = fillSession(e.params, sid)
			e.key = canonical(e.params, nil)
			e.expires = expires
		}
		l.primes.reads = append(l.primes.reads, reads...)
	} else {
		delete(l.primes.opens, openID)
	}
	l.primes.count()
	l.primes.mu.Unlock()
	return OpenResult{SessionID: sid, Answered: len(out.Steps), Stopped: out.Stopped}, nil
}

// wireError is a JSON-RPC error inside session.open's answers.
type wireError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data"`
}

func (w *wireError) rpc(method string) error {
	return &RPCError{Method: method, Code: w.Code, Message: w.Message, Data: w.Data}
}

// openRead takes a session.open.read notification.
func (l *Client) openRead(params json.RawMessage) {
	var n struct {
		OpenID string          `json:"open_id"`
		Index  int             `json:"index"`
		Method string          `json:"method"`
		Result json.RawMessage `json:"result"`
		Error  *wireError      `json:"error"`
	}
	if json.Unmarshal(params, &n) != nil {
		return
	}
	l.primes.mu.Lock()
	var e *primeEntry
	if o := l.primes.opens[n.OpenID]; o != nil && n.Index >= 0 && n.Index < len(o.entries) {
		e = o.entries[n.Index]
		select {
		case <-e.ready:
			e = nil // answered twice: keep the first
		default:
			if o.left--; o.left == 0 {
				delete(l.primes.opens, n.OpenID)
			}
			e.result = n.Result
			if n.Error != nil {
				e.err = n.Error.rpc(e.method)
			}
			close(e.ready)
		}
	}
	l.primes.mu.Unlock()
}

// fromPrimes answers a call from a kept answer: ok reports that it did
// (err is then the call's own error). A call that matches nothing and
// may change state drops the kept answers.
func (l *Client) fromPrimes(ctx context.Context, method string, params, result any) (bool, error) {
	if l.primes.live.Load() == 0 {
		return false, nil
	}
	pm, okParams := asMap(params)
	now := time.Now()
	l.primes.mu.Lock()
	var e *primeEntry
	for i, r := range l.primes.record {
		if r.method == method && okParams && r.key == canonical(pm, r.loose) {
			if !now.After(r.expires) {
				e = r
			}
			l.primes.record = append(l.primes.record[:i:i], l.primes.record[i+1:]...)
			break
		}
	}
	if e == nil {
		for i, r := range l.primes.reads {
			if r.method == method && okParams && r.key == canonical(pm, nil) {
				l.primes.reads = append(l.primes.reads[:i:i], l.primes.reads[i+1:]...)
				if !now.After(r.expires) {
					e = r
				}
				break
			}
		}
	}
	if e == nil && !keepsPrimes(method) {
		l.primes.dropAll()
	}
	l.primes.count()
	l.primes.mu.Unlock()
	if e == nil {
		return false, nil
	}
	wait := time.NewTimer(l.opts.RPCTimeout)
	defer wait.Stop()
	select {
	case <-e.ready:
	case <-ctx.Done():
		return true, ctx.Err()
	case <-wait.C:
		return false, nil // the read never came: ask the daemon
	}
	l.primes.used.Add(1)
	if e.err != nil {
		return true, e.err
	}
	if result != nil && len(e.result) > 0 && string(e.result) != "null" {
		if err := json.Unmarshal(e.result, result); err != nil {
			return true, fmt.Errorf("%s: %w", method, err)
		}
	}
	return true, nil
}

// keepsPrimes lists the calls that leave the kept answers standing when
// they go to the daemon: reads, and the start-up reports that change
// none of the kept answers (session.presence: the terminal's focus;
// config.rows: the settings rows a mod describes).
func keepsPrimes(method string) bool {
	return readMethods[method] || method == "session.presence" || method == "config.rows" ||
		method == "runtime.health" || method == "runtime.auth" || method == "events.subscribe" || method == "events.unsubscribe"
}

// IsRead reports a method the link counts as a read (a session.open may
// ask it as a read, but session.tasks and session.messages, which the
// daemon runs as steps).
func IsRead(method string) bool { return readMethods[method] }

// readMethods are routes that only read (the daemon's read lane,
// internal/server/lanes.go, plus a few older reads).
var readMethods = map[string]bool{
	"agent.definitions.list": true, "artifact.get": true, "client.prefs.get": true, "commands.list": true,
	"conversation.get": true, "conversation.history": true, "conversation.list": true, "events.latest": true,
	"events.replay": true, "instructions.list": true, "interaction.get": true, "interaction.list": true,
	"memory.get": true, "memory.list": true, "model.list": true, "mods.list": true, "monitor.get": true,
	"monitor.list": true, "output_style.list": true, "page.get": true, "page.list": true, "permission.get": true,
	"permission.list": true, "permission.rules.list": true, "process.get": true, "process.list": true,
	"process.logs": true, "profiles.get": true, "profiles.list": true, "runtime.capabilities": true,
	"runtime.keys": true, "runtime.status": true, "runtime.usage": true, "sandbox.status": true,
	"schedule.get": true, "schedule.list": true, "session.changes": true, "session.checkpoints": true,
	"session.context": true, "session.get": true, "session.goal.get": true, "session.list": true,
	"session.overview": true, "session.peers": true, "session.snapshot": true, "session.todos": true,
	"session.tree": true, "session.usage": true, "settings.get": true, "shell.status": true, "tools.get": true,
	"turn.get": true, "turn.list": true, "turn.queue.list": true, "worker.get": true, "worker.list": true,
	"workflow.get": true, "workflow.list": true, "workflow.named": true, "workspace.files": true,
	"workspace.roots": true, "workspace.trust.get": true, "session.tasks": true, "session.messages": true,
}

// fillSession returns params with SessionPlaceholder values replaced by
// sid.
func fillSession(params map[string]any, sid string) map[string]any {
	if params == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(params))
	for k, v := range params {
		if s, ok := v.(string); ok && s == SessionPlaceholder {
			v = sid
		}
		out[k] = v
	}
	return out
}

// asMap turns call params into a generic map (false: not an object).
func asMap(params any) (map[string]any, bool) {
	if params == nil {
		return map[string]any{}, true
	}
	if m, ok := params.(map[string]any); ok {
		return m, true
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, false
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return nil, false
	}
	return m, true
}

// canonical is params as sorted JSON without the loose members, so two
// calls with the same members match whatever their types or order.
func canonical(params map[string]any, loose []string) string {
	m := params
	if len(loose) > 0 {
		m = make(map[string]any, len(params))
		for k, v := range params {
			m[k] = v
		}
		for _, k := range loose {
			delete(m, k)
		}
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return "!"
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&v) != nil {
		return "!"
	}
	raw, _ = json.Marshal(v)
	return string(raw)
}

// CreateStep is the session.create CreateSession(ctx, name, workspace,
// key) sends, as a step: the key and a default name are loose (the
// launch code makes them again).
func (l *Client) CreateStep(ctx context.Context, name, workspace string) OpenCall {
	loose := []string{"idempotency_key"}
	if name == "" {
		loose = append(loose, "name")
	}
	// A key of its own: the daemon's idempotency must not take it for
	// another launch's create.
	key := "open-" + strconv.FormatInt(time.Now().UnixNano(), 36) + "-" + strconv.FormatInt(l.primes.seq.Add(1), 36)
	return OpenCall{Method: "session.create", Params: l.createParams(ctx, name, workspace, key), Loose: loose}
}

// AttachSteps are the requests AttachTail(ctx, link, sid, role, tail)
// sends on a daemon with session_snapshot_tail, as steps of the open's
// session: the attach and the tail snapshot.
func (l *Client) AttachSteps(ctx context.Context, sessionID string, role Role, tail int) []OpenCall {
	if tail == 0 {
		tail = DefaultTailItems
	}
	return []OpenCall{
		{Method: "session.attach", Params: l.attachParams(ctx, sessionID, role)},
		{Method: "session.snapshot", Params: map[string]any{"session_id": sessionID, "tail_items": tail}},
	}
}

// PeekRead reads a kept read's answer without using it up (the launch
// plans its steps from it; the call it stands for still gets it). It
// reports false when no such read is kept or it did not come in time.
func (l *Client) PeekRead(ctx context.Context, method string, params map[string]any, result any) bool {
	key := canonical(params, nil)
	l.primes.mu.Lock()
	var e *primeEntry
	for _, r := range l.primes.reads {
		if r.method == method && r.key == key {
			e = r
			break
		}
	}
	l.primes.mu.Unlock()
	if e == nil {
		return false
	}
	wait := time.NewTimer(l.opts.RPCTimeout)
	defer wait.Stop()
	select {
	case <-e.ready:
	case <-ctx.Done():
		return false
	case <-wait.C:
		return false
	}
	if e.err != nil {
		return false
	}
	return result == nil || len(e.result) == 0 || json.Unmarshal(e.result, result) == nil
}
