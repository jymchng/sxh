package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// RouteSpec declares one protocol method together with its
// authorization. Every method is registered through a RouteSpec, so the
// authorization rules live next to the handler and no central switch has
// to be edited when a workstream adds methods.
//
// Authorization (see Server.authorize):
//  1. Transport: the connection's transport role (anonymous, token,
//     runtime.auth) must be at least Transport (empty = observer).
//  2. Attachment: when Role is above observer and Session is set, the
//     client must hold an active attachment on the resolved session
//     with at least Role. Observer methods are reads gated only by the
//     transport.
type RouteSpec struct {
	Method string
	// Role is the minimum attachment role on the target session
	// (observer means read access; no attachment required).
	Role attachment.Role
	// Transport is the minimum transport role ("" = observer).
	Transport attachment.Role
	// Session resolves the target session from the params. Required for
	// session-scoped mutations (Role above observer).
	Session SessionResolver
	// NoAttachment skips the attachment check (session.attach/detach
	// manage the attachment relationship themselves).
	NoAttachment bool
	// Concurrent runs the handler on its own goroutine instead of the
	// connection's in-order request loop (bounded per connection, see
	// dispatch), for slow methods that must not stall the connection
	// (model calls). Its response may overtake earlier requests'.
	Concurrent bool
	// ReadOnly marks a handler that only reads: on a streaming
	// connection it runs on the read lane (see LaneRead), beside the
	// connection's ordered requests. The routes the TUI waits on are
	// listed in concurrentReads (lanes.go).
	ReadOnly bool
	// Timeout bounds a Concurrent handler (0 = DefaultConcurrentTimeout),
	// or a ReadOnly or an ordered one (0 = DefaultRequestTimeout); a
	// Concurrent or ReadOnly one is also cancelled when the connection
	// closes.
	Timeout time.Duration
	Handler methods.Handler
}

// SessionResolver extracts the target session id of a request. It
// returns an RPC error when the referenced object does not exist.
type SessionResolver func(ctx context.Context, s *Server, params json.RawMessage) (string, *jsonrpc.Error)

// RouteModule builds a group of routes for a server instance.
type RouteModule func(s *Server) []RouteSpec

var (
	routeModulesMu sync.Mutex
	routeModules   = map[string]RouteModule{}
)

// RegisterRoutes registers a route module under a unique name. Call it
// from an init() — in internal/server/routes_<area>.go or in the area's
// own package (linked through internal/modules/all). Modules are built
// in name order; two modules declaring the same method is a programming
// error that panics at server construction (and fails the route
// contract test).
func RegisterRoutes(name string, m RouteModule) {
	if name == "" || m == nil {
		panic("server: RegisterRoutes requires a name and a module")
	}
	routeModulesMu.Lock()
	defer routeModulesMu.Unlock()
	if _, dup := routeModules[name]; dup {
		panic("server: duplicate route module " + name)
	}
	routeModules[name] = m
}

var (
	featuresMu sync.Mutex
	features   = map[string]bool{}
)

// coreFeatures are advertised by every daemon.
var coreFeatures = []string{
	"durable_events", "ephemeral_events", "replay", "replay_to_live",
	"multi_client", "approvals", "tools", "checkpoints", "artifacts",
	"turn_queue", "session_configure", "session_lineage", "events_gap",
	"usage_events", "tool_output_stream",
}

// RegisterFeatures adds feature strings to runtime.capabilities
// (features). Call it from the area's init(); duplicates are ignored.
func RegisterFeatures(names ...string) {
	featuresMu.Lock()
	defer featuresMu.Unlock()
	for _, n := range names {
		if n != "" {
			features[n] = true
		}
	}
}

// Features lists the advertised features: the core list, then the
// registered ones sorted.
func Features() []string {
	featuresMu.Lock()
	extra := make([]string, 0, len(features))
	for n := range features {
		extra = append(extra, n)
	}
	featuresMu.Unlock()
	sort.Strings(extra)
	out := append([]string(nil), coreFeatures...)
	seen := map[string]bool{}
	for _, n := range out {
		seen[n] = true
	}
	for _, n := range extra {
		if !seen[n] {
			out = append(out, n)
		}
	}
	return out
}

// buildRoutes assembles every registered route module.
func (s *Server) buildRoutes() {
	routeModulesMu.Lock()
	names := make([]string, 0, len(routeModules))
	for n := range routeModules {
		names = append(names, n)
	}
	mods := make([]RouteModule, 0, len(names))
	sort.Strings(names)
	for _, n := range names {
		mods = append(mods, routeModules[n])
	}
	routeModulesMu.Unlock()

	reg := methods.New()
	specs := map[string]RouteSpec{}
	for i, build := range mods {
		for _, spec := range build(s) {
			if spec.Method == "" || spec.Handler == nil {
				panic(fmt.Sprintf("server: route module %s declares an incomplete route %q", names[i], spec.Method))
			}
			if _, dup := specs[spec.Method]; dup {
				panic(fmt.Sprintf("server: method %s registered twice (module %s)", spec.Method, names[i]))
			}
			if spec.Role == "" {
				spec.Role = attachment.Observer
			}
			if concurrentReads[spec.Method] && !spec.Concurrent {
				spec.ReadOnly = true
			}
			if spec.Role != attachment.Observer && spec.Session == nil && !spec.NoAttachment {
				panic(fmt.Sprintf("server: %s requires role %s but resolves no session", spec.Method, spec.Role))
			}
			specs[spec.Method] = spec
			reg.Register(spec.Method, spec.Handler)
		}
	}
	s.reg = reg
	s.specs = specs
}

// Spec returns the route spec of a method (contract tests, capability
// discovery).
func (s *Server) Spec(method string) (RouteSpec, bool) {
	spec, ok := s.specs[method]
	return spec, ok
}

// errShuttingDown answers a request during the daemon's stop.
func errShuttingDown() *jsonrpc.Error { return jsonrpc.Unavailable("daemon is shutting down") }

// Handle executes one JSON-RPC request for a connection.
func (s *Server) Handle(ctx context.Context, ci *ConnInfo, req *jsonrpc.Request) *jsonrpc.Response {
	if s.app.ShuttingDown() {
		return jsonrpc.NewErrorResponse(req.ID, errShuttingDown())
	}
	spec, ok := s.specs[req.Method]
	if !ok {
		return jsonrpc.NewErrorResponse(req.ID, jsonrpc.MethodNotFound(req.Method))
	}
	// During the daemon's start, requests that need its recovery wait
	// for it (readygate.go, PERF-BOOT-11).
	ctx, release, rpcErr := s.awaitReady(ctx, ci, req)
	if rpcErr != nil {
		return jsonrpc.NewErrorResponse(req.ID, rpcErr)
	}
	defer release()
	if ci != nil && ci.scope != "" {
		if rpcErr := s.checkScope(ctx, ci.scope, spec, req.Method, req.Params); rpcErr != nil {
			return jsonrpc.NewErrorResponse(req.ID, rpcErr)
		}
	}
	ctx, rpcErr = s.authorize(ctx, ci, spec, req.Params)
	if rpcErr != nil {
		return jsonrpc.NewErrorResponse(req.ID, rpcErr)
	}
	result, rpcErr := spec.Handler(ctx, req.Params)
	if rpcErr != nil {
		return jsonrpc.NewErrorResponse(req.ID, rpcErr)
	}
	if req.IsNotification() {
		return nil
	}
	return jsonrpc.NewResult(req.ID, result)
}

// authorize enforces the route's transport and attachment requirements
// and returns ctx carrying the application.Caller.
func (s *Server) authorize(ctx context.Context, ci *ConnInfo, spec RouteSpec, params json.RawMessage) (context.Context, *jsonrpc.Error) {
	caller := application.Caller{TransportRole: transportRole(ci), Terminal: atTerminal(ci)}
	if ci != nil {
		caller.ClientID = ci.ClientID()
	}
	if spec.Transport != "" && spec.Transport != attachment.Observer {
		if caller.TransportRole.Level() < spec.Transport.Level() {
			return ctx, jsonrpc.Unauthorized(string(spec.Transport) + " role required")
		}
	}
	if spec.NoAttachment || spec.Role == attachment.Observer || spec.Session == nil {
		return application.WithCaller(ctx, caller), nil
	}
	sessionID, rerr := spec.Session(ctx, s, params)
	if rerr != nil {
		return ctx, rerr
	}
	if sessionID == "" {
		return ctx, jsonrpc.InvalidParams("session_id is required")
	}
	att, err := s.app.AttachmentFor(ctx, sessionID, caller.ClientID)
	if err != nil {
		return ctx, jsonrpc.Unauthorized("client is not attached to session " + sessionID)
	}
	if att.Role.Level() < spec.Role.Level() {
		return ctx, jsonrpc.Denied(string(spec.Role) + " role required")
	}
	caller.SessionID, caller.Role = sessionID, att.Role
	return application.WithCaller(ctx, caller), nil
}

// ---- session resolvers ----

// SessionParam resolves params.session_id.
func SessionParam(_ context.Context, _ *Server, params json.RawMessage) (string, *jsonrpc.Error) {
	var p struct {
		SessionID string `json:"session_id"`
	}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return "", jsonrpc.InvalidParams(err.Error())
		}
	}
	return p.SessionID, nil
}

// SessionFromApproval resolves the session of params.approval_id.
func SessionFromApproval(ctx context.Context, s *Server, params json.RawMessage) (string, *jsonrpc.Error) {
	var p struct {
		ApprovalID string `json:"approval_id"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", jsonrpc.InvalidParams(err.Error())
	}
	if p.ApprovalID == "" {
		return "", jsonrpc.InvalidParams("approval_id is required")
	}
	a, err := s.app.ApprovalGet(ctx, p.ApprovalID)
	if err != nil {
		return "", appErr(err)
	}
	return a.SessionID, nil
}

// SessionFromTurn resolves params.session_id, or the session owning
// params.turn_id when no session_id is given. A session_id that does not
// own the turn is rejected.
func SessionFromTurn(ctx context.Context, s *Server, params json.RawMessage) (string, *jsonrpc.Error) {
	var p struct {
		SessionID string `json:"session_id"`
		TurnID    string `json:"turn_id"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", jsonrpc.InvalidParams(err.Error())
	}
	if p.TurnID == "" {
		return p.SessionID, nil
	}
	tr, err := s.app.TurnLookup(ctx, p.TurnID)
	if err != nil {
		return "", appErr(err)
	}
	if p.SessionID != "" && p.SessionID != tr.SessionID {
		return "", jsonrpc.NotFound("turn " + p.TurnID + " does not belong to session " + p.SessionID)
	}
	return tr.SessionID, nil
}

// SessionFromExecution resolves the session owning params.execution_id
// (execution ids are turn ids).
func SessionFromExecution(ctx context.Context, s *Server, params json.RawMessage) (string, *jsonrpc.Error) {
	var p struct {
		ExecutionID string `json:"execution_id"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", jsonrpc.InvalidParams(err.Error())
	}
	if p.ExecutionID == "" {
		return "", jsonrpc.InvalidParams("execution_id is required")
	}
	tr, err := s.app.TurnLookup(ctx, p.ExecutionID)
	if err != nil {
		return "", appErr(err)
	}
	return tr.SessionID, nil
}

// Helpers for route modules outside this package.

// App returns the application services handlers call into.
func (s *Server) App() *application.Services { return s.app }

// Logger returns the server logger.
func (s *Server) Logger() *slog.Logger { return s.log }

// MapError maps an application error onto a protocol error the way the
// core routes do (not found, conflict, invalid params, timeout,
// internal).
func MapError(err error) *jsonrpc.Error { return appErr(err) }

// ConnFrom returns the connection a handler is serving (nil when the
// call is not bound to a connection).
func ConnFrom(ctx context.Context) *ConnInfo { return connFrom(ctx) }

// ClientIDFrom names the requesting client (for audit fields such as
// "by"); "" when unknown.
func ClientIDFrom(ctx context.Context) string {
	if ci := connFrom(ctx); ci != nil {
		return ci.ClientID()
	}
	return ""
}

// DecodeParams unmarshals params into v, mapping failures to
// InvalidParams.
func DecodeParams(params json.RawMessage, v any) *jsonrpc.Error {
	if len(params) == 0 {
		params = json.RawMessage("{}")
	}
	if err := json.Unmarshal(params, v); err != nil {
		return jsonrpc.InvalidParams(err.Error())
	}
	return nil
}
