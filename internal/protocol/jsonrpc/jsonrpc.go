package jsonrpc

import (
	"encoding/json"
	"fmt"
)

// Version is the JSON-RPC version string.
const Version = "2.0"

// Standard and application error codes.
const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603

	// Application range (-32000..-32099), documented in docs/protocol.md.
	CodeUnauthorized = -32000
	CodeNotFound     = -32001
	CodeConflict     = -32002
	CodeTimeout      = -32003
	CodeDenied       = -32004
	CodeUnavailable  = -32005
)

// Error is a JSON-RPC error object.
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// Error implements the error interface.
func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	return fmt.Sprintf("jsonrpc %d: %s", e.Code, e.Message)
}

// Convenience constructors for the standard errors.
func ParseError(data any) *Error {
	return &Error{Code: CodeParseError, Message: "parse error", Data: data}
}

// InvalidRequest builds a -32600 error; data describes what is wrong.
func InvalidRequest(data any) *Error {
	return &Error{Code: CodeInvalidRequest, Message: "invalid request", Data: data}
}

// MethodNotFound builds a -32601 error carrying the unknown method name.
func MethodNotFound(method string) *Error {
	return &Error{Code: CodeMethodNotFound, Message: "method not found", Data: method}
}

// InvalidParams builds a -32602 error.
func InvalidParams(msg string) *Error {
	return &Error{Code: CodeInvalidParams, Message: "invalid params", Data: msg}
}

// InternalError builds a -32603 error.
func InternalError(msg string) *Error {
	return &Error{Code: CodeInternalError, Message: "internal error", Data: msg}
}

// Application error constructors used by the server layer.
func Unauthorized(msg string) *Error {
	return &Error{Code: CodeUnauthorized, Message: "unauthorized", Data: msg}
}

// NotFound, Conflict, Timeout and Denied build the application errors
// -32001 (unknown entity), -32002 (invalid transition, role dominance or
// duplicate decision), -32003 (timeout) and -32004 (attachment role
// insufficient); msg becomes the error's Data.
func NotFound(msg string) *Error { return &Error{Code: CodeNotFound, Message: "not found", Data: msg} }
func Conflict(msg string) *Error { return &Error{Code: CodeConflict, Message: "conflict", Data: msg} }
func Timeout(msg string) *Error  { return &Error{Code: CodeTimeout, Message: "timeout", Data: msg} }
func Denied(msg string) *Error   { return &Error{Code: CodeDenied, Message: "denied", Data: msg} }

// Unavailable builds a -32005 error (for example while shutting down).
func Unavailable(msg string) *Error {
	return &Error{Code: CodeUnavailable, Message: "unavailable", Data: msg}
}

// Request is one JSON-RPC 2.0 request or notification.
type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// IsNotification reports whether the request carries no ID.
func (r *Request) IsNotification() bool {
	return len(r.ID) == 0 || string(r.ID) == "null"
}

// Response is one JSON-RPC 2.0 response. Exactly one of Result/Error is
// set on the wire.
type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// NewResult builds a success response.
func NewResult(id json.RawMessage, result any) *Response {
	return &Response{JSONRPC: Version, ID: id, Result: result}
}

// NewErrorResponse builds a failure response.
func NewErrorResponse(id json.RawMessage, rpcErr *Error) *Response {
	return &Response{JSONRPC: Version, ID: id, Error: rpcErr}
}

// NewNotification builds a server-push notification (no ID).
func NewNotification(method string, params any) ([]byte, error) {
	return json.Marshal(map[string]any{
		"jsonrpc": Version,
		"method":  method,
		"params":  params,
	})
}

// ParseRequest decodes and validates one request envelope.
func ParseRequest(data []byte) (*Request, *Error) {
	var req Request
	if err := json.Unmarshal(data, &req); err != nil {
		return nil, ParseError(err.Error())
	}
	if req.JSONRPC != Version {
		return nil, InvalidRequest(fmt.Sprintf("jsonrpc must be %q", Version))
	}
	if req.Method == "" {
		return nil, InvalidRequest("method is required")
	}
	if !req.IsNotification() {
		if !json.Valid(req.ID) {
			return nil, InvalidRequest("id must be a string, number or null")
		}
	}
	return &req, nil
}

// DecodeParams unmarshals params into dst; absent params decode into the
// zero value.
func DecodeParams(req *Request, dst any) *Error {
	if len(req.Params) == 0 || string(req.Params) == "null" {
		return nil
	}
	if err := json.Unmarshal(req.Params, dst); err != nil {
		return InvalidParams(err.Error())
	}
	return nil
}

// Encode serialises a response or any other message.
func Encode(v any) ([]byte, error) {
	return json.Marshal(v)
}
