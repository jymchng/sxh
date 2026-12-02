// Package jsonrpc implements the JSON-RPC 2.0 message model used by the
// sxh public protocol: request and response encoding, the standard error
// codes and the sxh application error codes. It is transport independent;
// the Unix socket, HTTP and WebSocket transports in
// [github.com/sxh-io/sxh/internal/server] and the SDK in
// [github.com/sxh-io/sxh/pkg/client] all share these types (the method
// names and payload DTOs live in
// [github.com/sxh-io/sxh/internal/protocol/methods] and
// [github.com/sxh-io/sxh/internal/protocol/dto]).
//
// # Messages
//
// A [Request] has the "jsonrpc" version, an optional raw ID, a method and
// raw params. A request without an ID (or with a null ID) is a
// notification ([Request.IsNotification]) and gets no response. A
// [Response] carries the request ID and either a Result or an [Error].
// [NewResult] and [NewErrorResponse] build responses, [NewNotification]
// builds a server push (no ID) such as the "event" notification, and
// [Encode] serialises any message.
//
// # Server-side parsing
//
//	req, rpcErr := jsonrpc.ParseRequest(frame)
//	if rpcErr != nil { /* reply with NewErrorResponse(nil, rpcErr) */ }
//	var p struct{ SessionID string `json:"session_id"` }
//	if rpcErr := jsonrpc.DecodeParams(req, &p); rpcErr != nil { ... }
//	return jsonrpc.NewResult(req.ID, result)
//
// [ParseRequest] reports [CodeParseError] for malformed JSON and
// [CodeInvalidRequest] when the version is not "2.0" or the method is
// missing. It decodes a single request object; JSON-RPC batch arrays are
// not supported and are reported as parse errors. [DecodeParams] treats absent or null params as the zero
// value and reports [CodeInvalidParams] when decoding fails.
//
// # Error model
//
// [Error] is the wire error object (code, message, optional data) and
// also implements the Go error interface. The standard codes are
// -32700 (parse error), -32600 (invalid request), -32601 (method not
// found), -32602 (invalid params) and -32603 (internal error). The sxh
// application range is -32000 unauthorized, -32001 not found, -32002
// conflict (invalid transition, role dominance, duplicate decision),
// -32003 timeout, -32004 denied (attachment role insufficient) and -32005
// unavailable (shutting down); the constructors ([MethodNotFound],
// [NotFound], [Conflict], and so on) set the code and a short fixed
// message and put the detail in Data. The codes are documented in
// docs/protocol.md.
//
// All types are plain data and the functions are pure, so the package is
// safe for concurrent use. One caveat: Result is tagged omitempty, so a
// response built with a nil result carries neither "result" nor "error"
// on the wire; handlers should return a non-nil result value.
package jsonrpc
