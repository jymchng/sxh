package daemonlink

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/events"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// FakeCall records one Link call made against a FakeLink.
type FakeCall struct {
	Method string
	Args   []any
}

// FakeLink is an in-memory Link for app and view tests. Tests script it by
// setting the hooks and pushing events with Emit; every call is recorded.
type FakeLink struct {
	mu   sync.Mutex
	id   string
	Caps Capabilities
	Snap state.Snapshot // returned by Attach (Session.ID defaults to the requested id)
	// Tail > 0: AttachTail returns only the newest Tail items of Snap
	// (history paging); OlderFn, when set, answers OlderItems.
	Tail    int
	OlderFn func(sessionID string, beforeSeq int64, limit int) (state.Page, error)
	List    []state.SessionInfo
	calls   []FakeCall
	seq     int64
	out     Sender
	ready   chan struct{}
	err     error // returned by every RPC while set (simulated outage)

	// Hooks; nil means a sensible default.
	SubmitFn func(sessionID, input string, o SubmitOptions) (state.Turn, error)
	CancelFn func(sessionID, turnID string) error
	DecideFn func(approvalID string, d Decision) (state.Approval, error)
	// handlers answer Call by method (see Handle in fake_calls.go).
	handlers map[string]FakeHandler
	// ConfigureErr, when set, is session.configure's answer (a refusal).
	ConfigureErr error
	// CallFn answers Call (the generic RPC escape hatch); nil returns
	// "method not found".
	CallFn func(method string, params, result any) error
	// ApprovalFn answers permission.get (default: an empty approval).
	ApprovalFn func(approvalID string) (state.Approval, error)
	// AttachFn answers Attach for sessions other than Snap's.
	AttachFn func(sessionID string, role Role) (state.Snapshot, error)
	// Global is the global lifecycle feed SubscribeAll returns (nil: the
	// call fails).
	Global chan string
}

var (
	_ Link        = (*FakeLink)(nil)
	_ HistoryLink = (*FakeLink)(nil)
	_ HistoryLink = (*Client)(nil)
)

// NewFake returns a FakeLink advertising today's daemon features.
func NewFake() *FakeLink {
	return &FakeLink{
		id:    "fake-client",
		Caps:  CapabilitiesFrom("0.0.0-fake", nil, []string{"durable_events", "ephemeral_events", "replay", "replay_to_live", "multi_client", "approvals", "tools"}),
		ready: make(chan struct{}),
	}
}

func (f *FakeLink) record(method string, args ...any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, FakeCall{Method: method, Args: args})
	return f.err
}

// Calls returns the recorded calls.
func (f *FakeLink) Calls() []FakeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]FakeCall(nil), f.calls...)
}

// CallsTo returns the recorded calls to method.
func (f *FakeLink) CallsTo(method string) []FakeCall {
	var out []FakeCall
	for _, c := range f.Calls() {
		if c.Method == method {
			out = append(out, c)
		}
	}
	return out
}

// SetError makes every RPC fail with err (nil restores).
func (f *FakeLink) SetError(err error) {
	f.mu.Lock()
	f.err = err
	f.mu.Unlock()
}

// Event builds the next durable event for the attached session.
func (f *FakeLink) Event(typ string, payload any) state.Event {
	f.mu.Lock()
	f.seq++
	seq := f.seq
	sid := f.Snap.Session.ID
	f.mu.Unlock()
	return state.Event{Envelope: events.Envelope{
		ID: fmt.Sprintf("ev-%d", seq), Type: typ, Version: 1, SessionID: sid,
		Sequence: seq, OccurredAt: time.Unix(1_800_000_000+seq, 0).UTC(), Payload: mustJSON(payload),
	}}
}

// Ephemeral builds an ephemeral (sequence 0) event.
func (f *FakeLink) Ephemeral(typ string, payload any) state.Event {
	f.mu.Lock()
	sid := f.Snap.Session.ID
	f.mu.Unlock()
	return state.Event{Envelope: events.Envelope{Type: typ, Version: 1, SessionID: sid, Payload: mustJSON(payload)}}
}

func mustJSON(v any) json.RawMessage {
	if v == nil {
		return nil
	}
	if raw, ok := v.(json.RawMessage); ok {
		return raw
	}
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// Emit delivers events to the running Stream as one EventsMsg. It waits
// (up to 5s) for Stream to start.
func (f *FakeLink) Emit(evs ...state.Event) {
	f.sender().Send(EventsMsg{SessionID: f.Snap.Session.ID, Events: evs})
}

// Send delivers an arbitrary message (ConnMsg, GapMsg) to the Stream's
// sender.
func (f *FakeLink) Send(m any) { f.sender().Send(m) }

func (f *FakeLink) sender() Sender {
	select {
	case <-f.ready:
	case <-time.After(5 * time.Second):
		panic("FakeLink: Stream was never started")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.out
}

// Streaming reports whether Stream has started.
func (f *FakeLink) Streaming() bool {
	select {
	case <-f.ready:
		return true
	default:
		return false
	}
}

func (f *FakeLink) ClientID() string { return f.id }

func (f *FakeLink) Capabilities(ctx context.Context) (Capabilities, error) {
	return f.Caps, f.record("runtime.capabilities")
}

func (f *FakeLink) Health(ctx context.Context) (Health, error) {
	return Health{Status: "ok", Version: f.Caps.Version}, f.record("runtime.health")
}

func (f *FakeLink) Sessions(ctx context.Context, sf SessionFilter) ([]state.SessionInfo, error) {
	return f.List, f.record("session.list", sf)
}

func (f *FakeLink) Session(ctx context.Context, id string) (state.SessionInfo, error) {
	if err := f.record("session.get", id); err != nil {
		return state.SessionInfo{}, err
	}
	for _, s := range f.List {
		if s.ID == id {
			return s, nil
		}
	}
	if f.Snap.Session.ID == id {
		return f.Snap.Session, nil
	}
	return state.SessionInfo{}, &RPCError{Method: "session.get", Code: CodeNotFound, Message: "session not found"}
}

func (f *FakeLink) CreateSession(ctx context.Context, name, workspace, idemKey string) (state.SessionInfo, error) {
	if err := f.record("session.create", name, workspace, idemKey); err != nil {
		return state.SessionInfo{}, err
	}
	s := state.SessionInfo{ID: "ses-fake", Name: name, WorkspacePath: workspace, Status: "ACTIVE"}
	f.mu.Lock()
	f.List = append(f.List, s)
	f.mu.Unlock()
	return s, nil
}

// AllowUntrusted records the call, as Client.AllowUntrusted.
func (f *FakeLink) AllowUntrusted(workspace string) { _ = f.record("allow_untrusted", workspace) }

func (f *FakeLink) Attach(ctx context.Context, sessionID string, role Role) (state.Snapshot, error) {
	if err := f.record("session.attach", sessionID, role); err != nil {
		return state.Snapshot{}, err
	}
	if fn := f.AttachFn; fn != nil && f.Snap.Session.ID != "" && sessionID != f.Snap.Session.ID {
		return fn(sessionID, role)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Snap.Session.ID == "" {
		f.Snap.Session.ID = sessionID
		f.Snap.Session.Status = "ACTIVE"
	}
	if f.seq < f.Snap.Cursor {
		f.seq = f.Snap.Cursor
	}
	return f.Snap, nil
}

func (f *FakeLink) Detach(ctx context.Context, sessionID string) error {
	return f.record("session.detach", sessionID)
}

func (f *FakeLink) Stream(ctx context.Context, sessionID string, after int64, out Sender) error {
	f.mu.Lock()
	if f.Snap.Session.ID != "" && sessionID != f.Snap.Session.ID {
		// Another session (a subagent's, which sxh -p follows): Emit
		// sends the fake's own session's events, and those keep going
		// to that session's stream.
		f.calls = append(f.calls, FakeCall{Method: "events.subscribe", Args: []any{sessionID, after}})
		f.mu.Unlock()
		<-ctx.Done()
		return ctx.Err()
	}
	f.out = out
	f.calls = append(f.calls, FakeCall{Method: "events.subscribe", Args: []any{sessionID, after}})
	select {
	case <-f.ready:
	default:
		close(f.ready)
	}
	f.mu.Unlock()
	out.Send(ConnMsg{SessionID: sessionID, State: state.ConnConnected})
	<-ctx.Done()
	return ctx.Err()
}

func (f *FakeLink) Submit(ctx context.Context, sessionID, input string, o SubmitOptions) (state.Turn, error) {
	if err := f.record("turn.submit", sessionID, input, o); err != nil {
		return state.Turn{}, err
	}
	if f.SubmitFn != nil {
		return f.SubmitFn(sessionID, input, o)
	}
	n := len(f.CallsTo("turn.submit"))
	return state.Turn{ID: fmt.Sprintf("turn-%d", n), SessionID: sessionID, Status: state.TurnPending, Input: input}, nil
}

// CancelRestoring records a turn.cancel with the extra argument
// "restore_prompt".
func (f *FakeLink) CancelRestoring(ctx context.Context, sessionID, turnID string) error {
	if err := f.record("turn.cancel", sessionID, turnID, "restore_prompt"); err != nil {
		return err
	}
	if f.CancelFn != nil {
		return f.CancelFn(sessionID, turnID)
	}
	return nil
}

// CancelStopping records a turn.cancel with the extra argument "stop".
func (f *FakeLink) CancelStopping(ctx context.Context, sessionID, turnID string) error {
	if err := f.record("turn.cancel", sessionID, turnID, "stop"); err != nil {
		return err
	}
	if f.CancelFn != nil {
		return f.CancelFn(sessionID, turnID)
	}
	return nil
}

func (f *FakeLink) Cancel(ctx context.Context, sessionID, turnID string) error {
	if err := f.record("turn.cancel", sessionID, turnID); err != nil {
		return err
	}
	if f.CancelFn != nil {
		return f.CancelFn(sessionID, turnID)
	}
	return nil
}

func (f *FakeLink) Decide(ctx context.Context, approvalID string, d Decision) (state.Approval, error) {
	if err := f.record("permission.decide", approvalID, d); err != nil {
		return state.Approval{}, err
	}
	if f.DecideFn != nil {
		return f.DecideFn(approvalID, d)
	}
	st := state.ApprovalApproved
	if !d.Approve {
		st = state.ApprovalDenied
	}
	return state.Approval{ID: approvalID, State: st, ResolvedBy: f.id, ResolutionNote: d.Note}, nil
}

func (f *FakeLink) Approval(ctx context.Context, approvalID string) (state.Approval, error) {
	if err := f.record("permission.get", approvalID); err != nil {
		return state.Approval{}, err
	}
	if f.ApprovalFn != nil {
		return f.ApprovalFn(approvalID)
	}
	return state.Approval{ID: approvalID}, nil
}

func (f *FakeLink) Workers(ctx context.Context) ([]state.Worker, error) {
	return nil, f.record("worker.list")
}

func (f *FakeLink) CancelWorker(ctx context.Context, executionID string) error {
	return f.record("worker.cancel", executionID)
}

func (f *FakeLink) Configure(ctx context.Context, sessionID string, changes map[string]any) (state.SessionInfo, error) {
	if err := f.record("session.configure", sessionID, changes); err != nil {
		return state.SessionInfo{}, err
	}
	if !f.Caps.Gate(GateSessionConfigure) {
		return state.SessionInfo{}, &RPCError{Method: "session.configure", Code: CodeMethodNotFound, Message: "method not found"}
	}
	if f.ConfigureErr != nil {
		return state.SessionInfo{}, f.ConfigureErr
	}
	return f.Snap.Session, nil
}

func (f *FakeLink) Call(ctx context.Context, method string, params, result any) error {
	if err := f.record(method, params); err != nil {
		return err
	}
	if h := f.handler(method); h != nil {
		return answer(h, params, result)
	}
	if f.CallFn != nil {
		return f.CallFn(method, params, result)
	}
	return &RPCError{Method: method, Code: CodeMethodNotFound, Message: "method not found: " + method}
}

func (f *FakeLink) Close() error { return f.record("close") }

// ErrFakeOutage is a convenient error for SetError.
var ErrFakeOutage = errors.New("fake outage")

// AttachTail answers as Attach; with Tail > 0 the snapshot holds only the
// newest Tail items of Snap (the turns and approvals all of them), and
// OlderItems pages the rest.
func (f *FakeLink) AttachTail(ctx context.Context, sessionID string, role Role, tail int) (state.Snapshot, error) {
	snap, err := f.Attach(ctx, sessionID, role)
	if err != nil || tail < 0 {
		return snap, err
	}
	f.mu.Lock()
	n := f.Tail
	f.mu.Unlock()
	if n <= 0 || len(snap.Items) <= n || sessionID != snap.Session.ID {
		return snap, nil
	}
	cut := len(snap.Items) - n
	snap.Items = append([]state.Item(nil), snap.Items[cut:]...)
	snap.HasMore, snap.FirstSeq = true, snap.Items[0].Seq
	return snap, nil
}

// AttachOnly records an attach without a snapshot.
func (f *FakeLink) AttachOnly(ctx context.Context, sessionID string, role Role) error {
	return f.record("session.attach", sessionID, role)
}

// OlderItems pages Snap's items before beforeSeq (limit 0: all).
func (f *FakeLink) OlderItems(ctx context.Context, sessionID string, beforeSeq int64, limit int) (state.Page, error) {
	if err := f.record("conversation.list", sessionID, beforeSeq, limit); err != nil {
		return state.Page{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if fn := f.OlderFn; fn != nil {
		return fn(sessionID, beforeSeq, limit)
	}
	var older []state.Item
	for _, it := range f.Snap.Items {
		if it.Seq > 0 && it.Seq < beforeSeq {
			older = append(older, it)
		}
	}
	p := state.Page{}
	if limit > 0 && len(older) > limit {
		older = older[len(older)-limit:]
		p.HasMore = true
	}
	p.Items = append([]state.Item(nil), older...)
	if len(older) > 0 {
		p.FirstSeq = older[0].Seq
	}
	return p, nil
}
