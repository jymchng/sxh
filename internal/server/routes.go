package server

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"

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
	Handler      methods.Handler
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
// from an init() in internal/server/routes_<area>.go. Modules are built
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

// Handle executes one JSON-RPC request for a connection.
func (s *Server) Handle(ctx context.Context, ci *ConnInfo, req *jsonrpc.Request) *jsonrpc.Response {
	if s.app.ShuttingDown() {
		return jsonrpc.NewErrorResponse(req.ID, jsonrpc.Unavailable("daemon is shutting down"))
	}
	spec, ok := s.specs[req.Method]
	if !ok {
		return jsonrpc.NewErrorResponse(req.ID, jsonrpc.MethodNotFound(req.Method))
	}
	if rpcErr := s.authorize(ctx, ci, spec, req.Params); rpcErr != nil {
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

// authorize enforces the route's transport and attachment requirements.
func (s *Server) authorize(ctx context.Context, ci *ConnInfo, spec RouteSpec, params json.RawMessage) *jsonrpc.Error {
	if spec.Transport != "" && spec.Transport != attachment.Observer {
		if transportRole(ci).Level() < spec.Transport.Level() {
			return jsonrpc.Unauthorized(string(spec.Transport) + " role required")
		}
	}
	if spec.NoAttachment || spec.Role == attachment.Observer || spec.Session == nil {
		return nil
	}
	sessionID, rerr := spec.Session(ctx, s, params)
	if rerr != nil {
		return rerr
	}
	if sessionID == "" {
		return jsonrpc.InvalidParams("session_id is required")
	}
	clientID := ""
	if ci != nil {
		clientID = ci.ClientID()
	}
	att, err := s.app.AttachmentFor(ctx, sessionID, clientID)
	if err != nil {
		return jsonrpc.Unauthorized("client is not attached to session " + sessionID)
	}
	if att.Role.Level() < spec.Role.Level() {
		return jsonrpc.Denied(string(spec.Role) + " role required")
	}
	return nil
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
