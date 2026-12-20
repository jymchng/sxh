package providers

import (
	"context"
	"net/http"
	"strings"
)

// The session id headers of a model request (OWN-078).
//
// Claude Code 2.1.353 sends X-Claude-Code-Session-Id on every request of
// a conversation: the session's UUID (the --session-id value when one is
// given), the same on --resume and --continue, a new one after
// --fork-session, and the main conversation's id in a subagent's
// requests (live capture, docs/cc-parity/captures/cc-2.1.353/session-id).
// The value equals metadata.user_id's session_id. LLM gateways key on
// it: Command Code's Provider API refuses a request without a session id
// (session_id_required, from 2026-12-23) and reads
// X-Claude-Code-Session-Id when its own CommandCode-Session-Id is absent.
//
// sxh sends the conversation's sxh session id (the root session's for a
// subagent or a teammate, as Request.Metadata) as:
//
//   - X-SXH-Session-Id and X-Session-Id (the header OpenCode, Kilo Code
//     and Crush send, which gateways such as Command Code also read), on
//     every model request;
//   - X-Claude-Code-Session-Id, on every model request except those to
//     api.anthropic.com, which get no Claude Code identity (owner
//     decision 2026-12-10, docs/differences-from-cc.md).
//
// A provider's custom headers of the same name win (headers, headerEnv,
// customHeadersEnv, customHeadersHelper).

const (
	// HeaderSXHSessionID carries sxh's session id.
	HeaderSXHSessionID = "X-SXH-Session-Id"
	// HeaderSessionID is the generic session id header (OpenCode's).
	HeaderSessionID = "X-Session-Id"
	// HeaderClaudeCodeSessionID is Claude Code's session id header.
	HeaderClaudeCodeSessionID = "X-Claude-Code-Session-Id"
	// AnthropicAPIHost is Anthropic's own API host.
	AnthropicAPIHost = "api.anthropic.com"
)

type sessionIDKey struct{}

// WithSessionID returns ctx carrying the id of the conversation its model
// requests belong to ("" leaves ctx unchanged).
func WithSessionID(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, sessionIDKey{}, id)
}

// SessionIDFrom returns the conversation id ctx carries ("" for none).
func SessionIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(sessionIDKey{}).(string)
	return id
}

// RequestContext returns ctx carrying the session id of req's metadata
// when ctx carries none, so an adapter's requests have the session id
// headers whichever way the call was made.
func RequestContext(ctx context.Context, req Request) context.Context {
	if SessionIDFrom(ctx) == "" && req.Metadata != nil {
		return WithSessionID(ctx, req.Metadata.SessionID)
	}
	return ctx
}

// setSessionHeaders adds the session id headers of the conversation the
// request's context carries, leaving alone a header already set (a
// provider's custom header of that name).
func setSessionHeaders(req *http.Request) {
	id := SessionIDFrom(req.Context())
	if id == "" || !validSessionID(id) {
		return
	}
	for _, h := range []string{HeaderSXHSessionID, HeaderSessionID} {
		if req.Header.Get(h) == "" {
			req.Header.Set(h, id)
		}
	}
	if req.URL != nil && strings.EqualFold(req.URL.Hostname(), AnthropicAPIHost) {
		return
	}
	if req.Header.Get(HeaderClaudeCodeSessionID) == "" {
		req.Header.Set(HeaderClaudeCodeSessionID, id)
	}
}

// validSessionID reports whether id can be sent as a header value:
// printable ASCII, at most 256 bytes.
func validSessionID(id string) bool {
	if len(id) > 256 {
		return false
	}
	for i := 0; i < len(id); i++ {
		if id[i] < 0x20 || id[i] > 0x7e {
			return false
		}
	}
	return true
}
