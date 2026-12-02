package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
	"github.com/sxh-io/sxh/internal/version"
)

// newConnInfo creates a connection context and registers it. parentCtx
// is the transport/server lifetime; the connection context dies when the
// connection closes or the server shuts down.
func (s *Server) newConnInfo(parentCtx context.Context, transport, clientID string, role attachment.Role, outCapacity int) *ConnInfo {
	ctx, cancel := context.WithCancel(parentCtx)
	ci := &ConnInfo{
		clientID:  clientID,
		transport: transport,
		role:      role,
		out:       newOutbound(outCapacity),
		srv:       s,
		ctx:       ctx,
		cancel:    cancel,
		subs:      map[uint64]*subPump{},
	}
	s.hub.add(ci)
	return ci
}

// Handle executes one JSON-RPC request for a connection.
func (s *Server) Handle(ctx context.Context, ci *ConnInfo, req *jsonrpc.Request) *jsonrpc.Response {
	if s.app.ShuttingDown() {
		return jsonrpc.NewErrorResponse(req.ID, jsonrpc.Unavailable("daemon is shutting down"))
	}
	handler, ok := s.reg.Lookup(req.Method)
	if !ok {
		return jsonrpc.NewErrorResponse(req.ID, jsonrpc.MethodNotFound(req.Method))
	}
	if rpcErr := s.authorize(ctx, ci, req); rpcErr != nil {
		return jsonrpc.NewErrorResponse(req.ID, rpcErr)
	}
	result, rpcErr := handler(ctx, req.Params)
	if rpcErr != nil {
		return jsonrpc.NewErrorResponse(req.ID, rpcErr)
	}
	if req.IsNotification() {
		return nil
	}
	return jsonrpc.NewResult(req.ID, result)
}

// authorize enforces transport- and attachment-level authorization.
// Reads are transport-gated; mutations require an attachment with the
// matching role (observer < controller < approver < admin).
func (s *Server) authorize(ctx context.Context, ci *ConnInfo, req *jsonrpc.Request) *jsonrpc.Error {
	switch req.Method {
	case methods.RuntimeAuth, methods.SessionAttach, methods.SessionDetach:
		return nil // attach/detach manage the attachment relationship itself
	case methods.RuntimeShutdown:
		if !ci.role.CanAdmin() {
			return jsonrpc.Unauthorized("admin role required")
		}
		return nil
	}
	// Session-scoped methods carry session_id in params.
	var params struct {
		SessionID string `json:"session_id"`
	}
	if len(req.Params) > 0 {
		_ = json.Unmarshal(req.Params, &params)
	}
	// permission.approve/deny carry no session_id: resolve the session
	// through the approval record before checking the attachment role.
	sessionID := params.SessionID
	if req.Method == methods.PermissionApprove || req.Method == methods.PermissionDeny {
		var ap struct {
			ApprovalID string `json:"approval_id"`
		}
		_ = json.Unmarshal(req.Params, &ap)
		approval, err := s.app.ApprovalGet(ctx, ap.ApprovalID)
		if err != nil {
			return appErr(err)
		}
		sessionID = approval.SessionID
	}
	required := attachmentRoleFor(req.Method)
	if required == attachment.Observer || sessionID == "" {
		return nil // read or attachment-free operation
	}
	att, err := s.app.AttachmentFor(ctx, sessionID, ci.clientID)
	println("AUTHZ-DEBUG session=", sessionID, "attErr=", err != nil)
	if err != nil {
		return jsonrpc.Unauthorized("client is not attached to session " + sessionID)
	}
	println("AUTHZ-DEBUG role=", string(att.Role), "required=", string(required))
	switch {
	case required.CanAdmin():
		if !att.Role.CanAdmin() {
			return jsonrpc.Denied("admin role required")
		}
	case required.CanApprove():
		if !att.Role.CanApprove() {
			return jsonrpc.Denied("approver role required")
		}
	default: // controller-level operations
		if !att.Role.CanControl() {
			return jsonrpc.Denied("controller role required")
		}
	}
	return nil
}

// attachmentRoleFor maps methods onto the minimum attachment role.
func attachmentRoleFor(method string) attachment.Role {
	switch method {
	case methods.TurnSubmit, methods.TurnCancel, methods.SessionUpdate:
		return attachment.Controller
	case methods.PermissionApprove, methods.PermissionDeny:
		return attachment.Approver
	case methods.SessionArchive, methods.SessionDelete:
		return attachment.Admin
	default:
		return attachment.Observer
	}
}

// buildRoutes wires every protocol method to the application layer.
func (s *Server) buildRoutes() {
	app := s.app
	reg := methods.New()

	reg.Register(methods.RuntimeAuth, func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		ci := connFrom(ctx)
		if ci == nil {
			return nil, jsonrpc.InvalidParams("runtime.auth requires a connection")
		}
		var p struct {
			Token string `json:"token"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, jsonrpc.InvalidParams(err.Error())
		}
		role, ok := s.auth.RoleFor(p.Token)
		if !ok {
			return nil, jsonrpc.Unauthorized("unknown token")
		}
		ci.SetRole(role)
		return map[string]any{"role": string(ci.Role())}, nil
	})

	// --- sessions ---
	reg.Register(methods.SessionCreate, func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		var p struct {
			Name           string `json:"name"`
			WorkspacePath  string `json:"workspace_path"`
			IdempotencyKey string `json:"idempotency_key"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, jsonrpc.InvalidParams(err.Error())
		}
		if p.Name == "" || p.WorkspacePath == "" {
			return nil, jsonrpc.InvalidParams("name and workspace_path are required")
		}
		sess, err := app.SessionCreate(ctx, p.Name, p.WorkspacePath, p.IdempotencyKey)
		if err != nil {
			return nil, appErr(err)
		}
		return dto.FromSession(sess), nil
	})
	reg.Register(methods.SessionList, func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		var p struct {
			Status string `json:"status"`
			Limit  int    `json:"limit"`
		}
		_ = json.Unmarshal(params, &p)
		var statuses []string
		if p.Status != "" {
			if _, err := session.ParseStatus(p.Status); err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			statuses = []string{p.Status}
		}
		list, err := app.SessionList(ctx, statuses, p.Limit)
		if err != nil {
			return nil, jsonrpc.InternalError(err.Error())
		}
		out := make([]*dto.Session, 0, len(list))
		for _, sess := range list {
			out = append(out, dto.FromSession(sess))
		}
		return map[string]any{"sessions": out}, nil
	})
	reg.Register(methods.SessionGet, func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		p, perr := sessionParams(params)
		if perr != nil {
			return nil, perr
		}
		sess, err := app.SessionGet(ctx, p.SessionID)
		if err != nil {
			return nil, appErr(err)
		}
		return dto.FromSession(sess), nil
	})
	reg.Register(methods.SessionUpdate, func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		var p struct {
			SessionID string            `json:"session_id"`
			Name      string            `json:"name"`
			Metadata  map[string]string `json:"metadata"`
			Pause     *bool             `json:"pause"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, jsonrpc.InvalidParams(err.Error())
		}
		var sess *session.Session
		var err error
		switch {
		case p.Pause != nil:
			sess, err = app.SessionPause(ctx, p.SessionID, !*p.Pause)
		default:
			sess, err = app.SessionUpdate(ctx, p.SessionID, p.Name, p.Metadata)
		}
		if err != nil {
			return nil, appErr(err)
		}
		return dto.FromSession(sess), nil
	})
	reg.Register(methods.SessionArchive, func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		p, perr := sessionParams(params)
		if perr != nil {
			return nil, perr
		}
		sess, err := app.SessionArchive(ctx, p.SessionID)
		if err != nil {
			return nil, appErr(err)
		}
		return dto.FromSession(sess), nil
	})
	reg.Register(methods.SessionDelete, func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		p, perr := sessionParams(params)
		if perr != nil {
			return nil, perr
		}
		if err := app.SessionDelete(ctx, p.SessionID); err != nil {
			return nil, appErr(err)
		}
		return map[string]any{"deleted": true}, nil
	})
	reg.Register(methods.SessionAttach, func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		var p struct {
			SessionID string `json:"session_id"`
			ClientID  string `json:"client_id"`
			Role      string `json:"role"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, jsonrpc.InvalidParams(err.Error())
		}
		if p.Role == "" {
			p.Role = string(attachment.Observer)
		}
		ci := connFrom(ctx)
		if ci != nil && p.ClientID == "" {
			p.ClientID = ci.clientID
		}
		if p.ClientID == "" {
			return nil, jsonrpc.InvalidParams("client_id is required")
		}
		// Adopt the explicit protocol identity for the lifetime of the
		// connection so later calls authorize against it.
		if ci != nil && !ci.adopt(p.ClientID) && ci.ClientID() != p.ClientID {
			return nil, jsonrpc.Conflict("connection already bound to client " + ci.ClientID())
		}
		att, err := app.SessionAttach(ctx, p.SessionID, p.ClientID, p.Role, transportRole(ci))
		if err != nil {
			return nil, appErr(err)
		}
		return dto.FromAttachment(att), nil
	})
	reg.Register(methods.SessionDetach, func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		var p struct {
			SessionID string `json:"session_id"`
			ClientID  string `json:"client_id"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, jsonrpc.InvalidParams(err.Error())
		}
		ci := connFrom(ctx)
		if ci != nil && p.ClientID == "" {
			p.ClientID = ci.clientID
		}
		ok, err := app.SessionDetach(ctx, p.SessionID, p.ClientID)
		if err != nil {
			return nil, appErr(err)
		}
		return map[string]any{"detached": ok}, nil
	})

	// --- turns ---
	reg.Register(methods.TurnSubmit, func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		var p struct {
			SessionID      string `json:"session_id"`
			Input          string `json:"input"`
			IdempotencyKey string `json:"idempotency_key"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, jsonrpc.InvalidParams(err.Error())
		}
		if strings.TrimSpace(p.Input) == "" {
			return nil, jsonrpc.InvalidParams("input is required")
		}
		tr, err := app.TurnSubmit(ctx, p.SessionID, p.Input, p.IdempotencyKey)
		if err != nil {
			return nil, appErr(err)
		}
		return dto.FromTurn(tr), nil
	})
	reg.Register(methods.TurnCancel, func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		var p struct {
			SessionID string `json:"session_id"`
			TurnID    string `json:"turn_id"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, jsonrpc.InvalidParams(err.Error())
		}
		tr, err := app.TurnCancel(ctx, p.SessionID, p.TurnID)
		if err != nil {
			return nil, appErr(err)
		}
		return dto.FromTurn(tr), nil
	})
	reg.Register(methods.TurnGet, func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		var p struct {
			SessionID string `json:"session_id"`
			TurnID    string `json:"turn_id"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, jsonrpc.InvalidParams(err.Error())
		}
		tr, err := app.TurnGet(ctx, p.SessionID, p.TurnID)
		if err != nil {
			return nil, appErr(err)
		}
		return dto.FromTurn(tr), nil
	})
	reg.Register(methods.TurnList, func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		p, perr := sessionParams(params)
		if perr != nil {
			return nil, perr
		}
		list, err := app.TurnList(ctx, p.SessionID, p.Limit)
		if err != nil {
			return nil, jsonrpc.InternalError(err.Error())
		}
		out := make([]*dto.Turn, 0, len(list))
		for _, tr := range list {
			out = append(out, dto.FromTurn(tr))
		}
		return map[string]any{"turns": out}, nil
	})

	// --- conversation ---
	reg.Register(methods.ConversationList, func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		var p struct {
			SessionID string `json:"session_id"`
			AfterSeq  int64  `json:"after_seq"`
			Limit     int    `json:"limit"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, jsonrpc.InvalidParams(err.Error())
		}
		items, err := app.ConversationList(ctx, p.SessionID, p.AfterSeq, p.Limit)
		if err != nil {
			return nil, jsonrpc.InternalError(err.Error())
		}
		return map[string]any{"items": dto.FromItems(items)}, nil
	})
	reg.Register(methods.ConversationGet, func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		var p struct {
			ItemID string `json:"item_id"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, jsonrpc.InvalidParams(err.Error())
		}
		it, err := app.ConversationGet(ctx, p.ItemID)
		if err != nil {
			return nil, appErr(err)
		}
		return dto.FromItem(it), nil
	})
	reg.Register(methods.ConversationHistory, func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		p, perr := sessionParams(params)
		if perr != nil {
			return nil, perr
		}
		items, err := app.ConversationList(ctx, p.SessionID, 0, 0)
		if err != nil {
			return nil, jsonrpc.InternalError(err.Error())
		}
		return map[string]any{"items": dto.FromItems(items)}, nil
	})

	// --- events ---
	reg.Register(methods.EventsSubscribe, func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		var p struct {
			SessionID string `json:"session_id"`
			Cursor    int64  `json:"cursor"`
			Buffer    int    `json:"buffer"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, jsonrpc.InvalidParams(err.Error())
		}
		ci := connFrom(ctx)
		if ci == nil {
			// HTTP transport: no live push; return the current page and
			// cursor so clients can poll events.replay (documented).
			envs, latest, err := s.replayPage(ctx, p.SessionID, p.Cursor, 256)
			if err != nil {
				return nil, appErr(err)
			}
			return map[string]any{"subscription_id": uint64(0), "events": envs, "cursor": latest}, nil
		}
		subID, cursor, err := s.subscribe(ctx, ci, p.SessionID, p.Cursor, p.Buffer)
		if err != nil {
			return nil, appErr(err)
		}
		return map[string]any{"subscription_id": subID, "cursor": cursor}, nil
	})
	reg.Register(methods.EventsUnsubscribe, func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		var p struct {
			SubscriptionID uint64 `json:"subscription_id"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, jsonrpc.InvalidParams(err.Error())
		}
		ci := connFrom(ctx)
		if ci == nil {
			return nil, jsonrpc.InvalidParams("subscriptions require a streaming transport")
		}
		if !ci.unsubscribe(p.SubscriptionID) {
			return nil, jsonrpc.NotFound("unknown subscription")
		}
		return map[string]any{"unsubscribed": true}, nil
	})
	reg.Register(methods.EventsReplay, func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		var p struct {
			SessionID string   `json:"session_id"`
			After     int64    `json:"after"`
			Limit     int      `json:"limit"`
			Types     []string `json:"types"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, jsonrpc.InvalidParams(err.Error())
		}
		envs, latest, err := s.replayPage(ctx, p.SessionID, p.After, p.Limit, p.Types...)
		if err != nil {
			return nil, appErr(err)
		}
		// events.replay returns raw envelopes (client-side gap detection
		// relies on the sequence field).
		list := make([]events.Envelope, 0, len(envs))
		for _, f := range envs {
			list = append(list, f.Envelope)
		}
		return map[string]any{"events": list, "cursor": latest}, nil
	})
	reg.Register(methods.EventsLatest, func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		p, perr := sessionParams(params)
		if perr != nil {
			return nil, perr
		}
		seq, exists, err := app.EventsLatest(ctx, p.SessionID)
		if err != nil {
			return nil, jsonrpc.InternalError(err.Error())
		}
		return map[string]any{"sequence": seq, "exists": exists}, nil
	})

	// --- permissions ---
	reg.Register(methods.PermissionList, func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		var p struct {
			SessionID string `json:"session_id"`
			State     string `json:"state"`
		}
		_ = json.Unmarshal(params, &p)
		if p.State != "" {
			if _, err := permission.ParseState(p.State); err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			p.State = strings.ToUpper(p.State)
		}
		list, err := app.ApprovalsList(ctx, p.SessionID, p.State)
		if err != nil {
			return nil, jsonrpc.InternalError(err.Error())
		}
		return map[string]any{"approvals": dto.FromApprovals(list)}, nil
	})
	reg.Register(methods.PermissionGet, func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		var p struct {
			ApprovalID string `json:"approval_id"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, jsonrpc.InvalidParams(err.Error())
		}
		a, err := app.ApprovalGet(ctx, p.ApprovalID)
		if err != nil {
			return nil, appErr(err)
		}
		return dto.FromApproval(a), nil
	})
	decide := func(approved bool) func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		return func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				ApprovalID string `json:"approval_id"`
				Note       string `json:"note"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			ci := connFrom(ctx)
			by := "approver"
			if ci != nil {
				by = ci.clientID
			}
			a, err := app.ApprovalDecide(ctx, p.ApprovalID, by, approved, p.Note)
			if err != nil {
				return nil, appErr(err)
			}
			return dto.FromApproval(a), nil
		}
	}
	reg.Register(methods.PermissionApprove, decide(true))
	reg.Register(methods.PermissionDeny, decide(false))

	// --- workers ---
	reg.Register(methods.WorkerList, func(ctx context.Context, _ json.RawMessage) (any, *jsonrpc.Error) {
		list, err := app.WorkersList(ctx)
		if err != nil {
			return nil, jsonrpc.InternalError(err.Error())
		}
		return map[string]any{"workers": dto.FromWorkers(list)}, nil
	})
	reg.Register(methods.WorkerGet, func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		var p struct {
			WorkerID string `json:"worker_id"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, jsonrpc.InvalidParams(err.Error())
		}
		w, err := app.WorkerGet(ctx, p.WorkerID)
		if err != nil {
			return nil, appErr(err)
		}
		return dto.FromWorker(w), nil
	})
	reg.Register(methods.WorkerCancel, func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		var p struct {
			ExecutionID string `json:"execution_id"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, jsonrpc.InvalidParams(err.Error())
		}
		ok, err := app.ExecutionCancel(ctx, p.ExecutionID)
		if err != nil {
			return nil, jsonrpc.InternalError(err.Error())
		}
		return map[string]any{"cancelled": ok}, nil
	})

	// --- tools ---
	reg.Register(methods.ToolsList, func(_ context.Context, _ json.RawMessage) (any, *jsonrpc.Error) {
		return map[string]any{"tools": dto.FromToolDefs(app.ToolsDefinitions())}, nil
	})
	reg.Register(methods.ToolsGet, func(_ context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
		var p struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, jsonrpc.InvalidParams(err.Error())
		}
		d, ok := app.ToolDefinition(p.Name)
		if !ok {
			return nil, jsonrpc.NotFound("unknown tool " + p.Name)
		}
		return dto.FromToolDef(d), nil
	})

	// --- runtime ---
	reg.Register(methods.RuntimeHealth, func(ctx context.Context, _ json.RawMessage) (any, *jsonrpc.Error) {
		h, err := app.RuntimeHealth(ctx)
		if err != nil {
			return nil, jsonrpc.InternalError(err.Error())
		}
		return h, nil
	})
	reg.Register(methods.RuntimeStatus, func(ctx context.Context, _ json.RawMessage) (any, *jsonrpc.Error) {
		st, err := app.RuntimeStatus(ctx)
		if err != nil {
			return nil, jsonrpc.InternalError(err.Error())
		}
		return st, nil
	})
	reg.Register(methods.RuntimeShutdown, func(ctx context.Context, _ json.RawMessage) (any, *jsonrpc.Error) {
		app.Shutdown()
		return map[string]any{"shutting_down": true}, nil
	})
	reg.Register(methods.RuntimeCapabilities, func(_ context.Context, _ json.RawMessage) (any, *jsonrpc.Error) {
		return map[string]any{
			"protocol_version": methods.ProtocolVersion,
			"version":          version.String(),
			"methods":          s.reg.Names(),
			"transports":       []string{"unix", "http", "ws"},
			"roles":            []string{"observer", "controller", "approver", "admin"},
			"features": []string{
				"durable_events", "ephemeral_events", "replay", "replay_to_live",
				"multi_client", "approvals", "tools", "checkpoints", "artifacts",
			},
		}, nil
	})

	s.reg = reg
}

// sessionParams decodes {session_id, limit?} params.
func sessionParams(params json.RawMessage) (*struct {
	SessionID string `json:"session_id"`
	Limit     int    `json:"limit"`
}, *jsonrpc.Error) {
	var p struct {
		SessionID string `json:"session_id"`
		Limit     int    `json:"limit"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, jsonrpc.InvalidParams(err.Error())
	}
	if p.SessionID == "" {
		return nil, jsonrpc.InvalidParams("session_id is required")
	}
	return &p, nil
}

// appErr maps application errors onto protocol errors.
func appErr(err error) *jsonrpc.Error {
	switch {
	case errors.Is(err, application.ErrNotFound):
		return jsonrpc.NotFound(err.Error())
	case errors.Is(err, application.ErrConflict):
		return jsonrpc.Conflict(err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		return jsonrpc.Timeout(err.Error())
	case errors.Is(err, context.Canceled):
		return jsonrpc.InternalError(err.Error())
	default:
		return jsonrpc.InternalError(err.Error())
	}
}

// transportRole resolves the connection's transport role.
func transportRole(ci *ConnInfo) attachment.Role {
	if ci == nil {
		return attachment.Observer
	}
	return ci.role
}
