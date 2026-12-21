package methods

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
)

// Protocol version negotiated through runtime.capabilities.
const ProtocolVersion = "1.0"

// Session methods.
const (
	SessionCreate = "session.create"
	SessionList   = "session.list"
	SessionGet    = "session.get"
	SessionUpdate = "session.update"
	// SessionGenerateName names a session from its conversation.
	SessionGenerateName = "session.generate_name"
	SessionArchive      = "session.archive"
	// ClientPrefsGet / ClientPrefsSet read and write per-principal client
	// preferences (HUB-18).
	ClientPrefsGet = "client.prefs.get"
	ClientPrefsSet = "client.prefs.set"
	// SessionTerminate stops a session for good (HUB-12).
	SessionTerminate = "session.terminate"
	SessionDelete    = "session.delete"
	SessionAttach    = "session.attach"
	SessionDetach    = "session.detach"
	// SessionConfigure sets permission_mode, provider, model, effort and
	// system_prompt (applied from the next model call).
	SessionConfigure = "session.configure"
)

// Turn methods.
const (
	TurnSubmit = "turn.submit"
	// InputImageUpload sends an image of a prompt in chunks (feature
	// image_input).
	InputImageUpload = "input.image.upload"
	TurnCancel       = "turn.cancel"
	TurnGet          = "turn.get"
	TurnList         = "turn.list"
	// Turn queue (QUEUED turns behind the active one).
	TurnQueueList   = "turn.queue.list"
	TurnQueueRemove = "turn.queue.remove"
)

// Conversation methods.
const (
	ConversationList    = "conversation.list"
	ConversationGet     = "conversation.get"
	ConversationHistory = "conversation.history"
)

// Event methods.
const (
	EventsSubscribe   = "events.subscribe"
	EventsUnsubscribe = "events.unsubscribe"
	EventsReplay      = "events.replay"
	EventsLatest      = "events.latest"
)

// Permission methods.
const (
	PermissionList    = "permission.list"
	PermissionGet     = "permission.get"
	PermissionApprove = "permission.approve"
	PermissionDeny    = "permission.deny"
)

// Worker methods.
const (
	WorkerList   = "worker.list"
	WorkerGet    = "worker.get"
	WorkerCancel = "worker.cancel"
)

// Tool methods.
const (
	ToolsList = "tools.list"
	ToolsGet  = "tools.get"
)

// Runtime methods.
const (
	RuntimeAuth         = "runtime.auth"
	RuntimeHealth       = "runtime.health"
	RuntimeStatus       = "runtime.status"
	RuntimeShutdown     = "runtime.shutdown"
	RuntimeRestart      = "runtime.restart"
	RuntimeCapabilities = "runtime.capabilities"
	// RuntimeHeapdump writes a heap profile of the daemon (feature
	// heap_dump; the /heapdump command).
	RuntimeHeapdump = "runtime.heapdump"
	// RuntimeKeys reports each provider's key source and the credential
	// variables of the daemon's environment, never a value (feature
	// restart_env; docs/protocol/keys.md).
	RuntimeKeys = "runtime.keys"
	// SessionKeysSet replaces the provider key variables of the shell
	// that started or resumed a session (feature session_keys, approver;
	// docs/protocol/keys.md). Values stay in the daemon's memory.
	SessionKeysSet = "session.keys.set"
)

// Notification methods pushed by the daemon.
const (
	NotifyEvent = "event"
	// NotifyEventsGap ends a subscription that could not deliver a
	// contiguous durable stream: params {subscription_id, session_id,
	// expected, got, cursor}. Clients resubscribe from cursor.
	NotifyEventsGap = "events.gap"
	// NotifyEventsClosed ends a subscription abnormally: params
	// {subscription_id, session_id, reason, cursor}.
	NotifyEventsClosed = "events.closed"
	// NotifyClientPrefsChanged tells a principal's other connections that
	// a preference document changed: params {key, revision, updated_by}.
	NotifyClientPrefsChanged = "client.prefs.changed"
)

// Handler executes one method: params in, result out, RPC error out.
type Handler func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error)

// Registry maps method names to handlers.
type Registry struct {
	handlers map[string]Handler
}

// New creates an empty registry.
func New() *Registry {
	return &Registry{handlers: map[string]Handler{}}
}

// Register installs a handler.
func (r *Registry) Register(name string, h Handler) {
	r.handlers[name] = h
}

// Lookup returns the handler for a method.
func (r *Registry) Lookup(name string) (Handler, bool) {
	h, ok := r.handlers[name]
	return h, ok
}

// Names lists registered methods sorted (capability discovery).
func (r *Registry) Names() []string {
	out := make([]string, 0, len(r.handlers))
	for n := range r.handlers {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Dispatch executes a request against the registry.
func (r *Registry) Dispatch(ctx context.Context, req *jsonrpc.Request) (any, *jsonrpc.Error) {
	h, ok := r.Lookup(req.Method)
	if !ok {
		return nil, jsonrpc.MethodNotFound(req.Method)
	}
	return h(ctx, req.Params)
}
