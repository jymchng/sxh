// Package mcp is a Model Context Protocol client: JSON-RPC 2.0 over a
// stdio child process or streamable HTTP, with the subset of the
// protocol sxh uses (initialize, tools, prompts, resources and the
// list_changed notifications), plus a pool that keeps one connection per
// (server, workspace).
//
// It is hand-rolled on encoding/json: the surface is small and the
// daemon keeps a minimal dependency set (the official Go SDK would add
// JSON-schema, OAuth and several transitive modules for features the
// daemon does not use).
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// ChannelCapability is the experimental server capability of Claude
// Code's channels (server-pushed messages into a session), and
// MethodChannel the notification that carries one message.
const (
	ChannelCapability = "claude/channel"
	MethodChannel     = "notifications/claude/channel"
)

// Claude Code's channel permission relay: a channel server that also
// declares the experimental ChannelPermissionCapability is sent each
// permission prompt (MethodChannelPermissionRequest {request_id,
// tool_name, description, input_preview}) and may answer it with
// MethodChannelPermission {request_id, behavior: "allow"|"deny"}.
const (
	ChannelPermissionCapability    = "claude/channel/permission"
	MethodChannelPermission        = "notifications/claude/channel/permission"
	MethodChannelPermissionRequest = "notifications/claude/channel/permission_request"
)

// ProtocolVersion is the MCP revision the client offers in initialize:
// the one Claude Code 2.1.339 offers (captured). A server answers with
// the revision it speaks, and the connection uses that one.
const ProtocolVersion = "2025-11-25"

// ErrClosed is returned by calls on a closed connection.
var ErrClosed = errors.New("mcp: connection closed")

// ErrSessionEnded: the connection is over because the server no longer
// knows its session (it answered a request with 404, or said so with
// another status). Every call that was waiting on the connection gets
// it, not only the one the server refused.
var ErrSessionEnded = errors.New("mcp: the server ended the session")

// ErrNotRun: the server did not take the request up (the connection was
// over before the request went out, or the server refused it unread), so
// sending it again cannot run it twice.
var ErrNotRun = errors.New("mcp: the request did not reach the server")

// CallErrorText is Claude Code's text of a call that failed in the
// connection ("" for any other error): the connection ended under it,
// the server refused the connection, or it was cut off (2.1.354; the
// last two are its HTTP client's words).
func CallErrorText(err error) string {
	switch {
	case errors.Is(err, ErrClosed), errors.Is(err, ErrSessionEnded):
		return "Connection closed"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "ECONNREFUSED: Unable to connect. Is the computer able to access the url?"
	case errors.Is(err, syscall.ECONNRESET), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "ECONNRESET: The socket connection was closed unexpectedly. For more information, pass `verbose: true` in the second argument to fetch()"
	}
	return ""
}

// connError is a failed request's error with what is known about it;
// its text is err's.
type connError struct {
	err    error
	ended  bool // ErrSessionEnded
	notRun bool // ErrNotRun
	noConn bool // ErrNotConnected
}

func (e *connError) Error() string { return e.err.Error() }
func (e *connError) Unwrap() error { return e.err }
func (e *connError) Is(target error) bool {
	return e.ended && target == ErrSessionEnded || e.notRun && target == ErrNotRun || e.noConn && target == ErrNotConnected
}

// RPCError is a JSON-RPC error returned by the server.
type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string { return fmt.Sprintf("mcp: server error %d: %s", e.Code, e.Message) }

// JSON-RPC error codes.
const (
	codeMethodNotFound = -32601
	codeInternalError  = -32603
)

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// transport carries JSON-RPC messages. send delivers one message; every
// message received from the server is passed to the handler given to
// start. Done is closed when the connection is gone.
type transport interface {
	start(handle func(msg []byte)) error
	send(ctx context.Context, msg []byte) error
	// setProtocolVersion tells the transport the negotiated version
	// (HTTP sends it as a header).
	setProtocolVersion(v string)
	close() error
	done() <-chan struct{}
	// err explains why the connection ended (nil for a clean close).
	err() error
}

// Tool is a server tool.
type Tool struct {
	Name        string          `json:"name"`
	Title       string          `json:"title,omitempty"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
	Annotations *ToolAnnotation `json:"annotations,omitempty"`
	// Meta is the tool's _meta (for example
	// "anthropic/maxResultSizeChars").
	Meta map[string]json.RawMessage `json:"_meta,omitempty"`
}

// ToolAnnotation carries the server's (untrusted) hints about a tool.
type ToolAnnotation struct {
	Title           string `json:"title,omitempty"`
	ReadOnlyHint    bool   `json:"readOnlyHint,omitempty"`
	IdempotentHint  bool   `json:"idempotentHint,omitempty"`
	DestructiveHint bool   `json:"destructiveHint,omitempty"`
	OpenWorldHint   bool   `json:"openWorldHint,omitempty"`
}

// Prompt is a server prompt template.
type Prompt struct {
	Name        string           `json:"name"`
	Title       string           `json:"title,omitempty"`
	Description string           `json:"description,omitempty"`
	Arguments   []PromptArgument `json:"arguments,omitempty"`
}

// PromptArgument is one named prompt argument.
type PromptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

// Resource is a server resource.
type Resource struct {
	URI         string `json:"uri"`
	Name        string `json:"name,omitempty"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

// Content is one content block of a tool result or prompt message.
type Content struct {
	Type     string           `json:"type"`
	Text     string           `json:"text,omitempty"`
	Data     string           `json:"data,omitempty"` // base64 (image, audio)
	MimeType string           `json:"mimeType,omitempty"`
	URI      string           `json:"uri,omitempty"` // resource_link
	Name     string           `json:"name,omitempty"`
	Resource *ResourceContent `json:"resource,omitempty"`
	// Description and Title are a resource link's.
	Description string `json:"description,omitempty"`
	Title       string `json:"title,omitempty"`
}

// ResourceContent is the content of a resource (text or base64 blob).
type ResourceContent struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType,omitempty"`
	Text     string `json:"text,omitempty"`
	Blob     string `json:"blob,omitempty"`
}

// CallResult is the result of tools/call.
type CallResult struct {
	Content           []Content       `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent,omitempty"`
	IsError           bool            `json:"isError,omitempty"`
	// Meta is the result's _meta ($.mcp.call hands it to a mod).
	Meta map[string]json.RawMessage `json:"_meta,omitempty"`
}

// PromptMessage is one message of a rendered prompt.
type PromptMessage struct {
	Role    string  `json:"role"`
	Content Content `json:"content"`
}

// PromptResult is the result of prompts/get.
type PromptResult struct {
	Description string          `json:"description,omitempty"`
	Messages    []PromptMessage `json:"messages"`
}

// ServerInfo is what the server reported in initialize.
type ServerInfo struct {
	Name            string
	Version         string
	ProtocolVersion string
	Instructions    string
	HasTools        bool
	HasPrompts      bool
	HasResources    bool
	// HasChannel: the server declared the experimental "claude/channel"
	// capability (it may push notifications/claude/channel messages).
	HasChannel bool
	// HasChannelPermission: it also declared the experimental
	// "claude/channel/permission" capability (it may answer permission
	// prompts relayed to it).
	HasChannelPermission bool
	// Modern: the connection speaks revision 2026-07-28 (it answered
	// server/discover). HasSkills: the server declared the skills
	// extension (skills/list, skills/get), which sxh uses only on a
	// modern connection, as Claude Code does.
	Modern    bool
	HasSkills bool
	// HasEvents: the server declared the events extension
	// (events/list, events/poll, events/stream; revision 2026-07-28).
	// EventsListChanged: it sends notifications/events/list_changed.
	HasEvents         bool
	EventsListChanged bool
}

// RequestHandler answers a server-to-client request (elicitation/create).
// It runs on its own goroutine; ctx ends when the connection closes or
// the server cancels the request. The result is marshalled as the
// JSON-RPC result; an *RPCError is returned as is, any other error as
// an internal error.
type RequestHandler func(ctx context.Context, method string, params json.RawMessage) (any, error)

// MethodElicit is the server-to-client request that asks the user for
// input (MCP elicitation, form mode).
const MethodElicit = "elicitation/create"

// Handlers are the callbacks of a connection. Both are optional.
type Handlers struct {
	// Notification receives server notifications (method, params). It
	// is called from the transport's reader and must not block.
	Notification func(method string, params json.RawMessage)
	// Request answers elicitation/create. When it is nil the client
	// does not declare the elicitation capability and refuses the
	// request with "method not found".
	Request RequestHandler
	// Roots returns the folders the server may ask for with roots/list
	// (absolute paths). When it is nil the client does not declare the
	// roots capability and refuses the request.
	Roots func() []string
	// Stderr, when set, receives each stderr line of a stdio server
	// (the server's log). It must not block.
	Stderr func(line string)
}

// RootURI is the file URI of a root folder.
func RootURI(path string) string {
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	return u.String()
}

// ContentText flattens content blocks into model-facing text. Binary
// blocks are described, never inlined.
func ContentText(blocks []Content) string {
	var parts []string
	for _, c := range blocks {
		switch c.Type {
		case "text":
			parts = append(parts, c.Text)
		case "image", "audio":
			parts = append(parts, fmt.Sprintf("[%s %s, %d base64 bytes omitted]", c.Type, c.MimeType, len(c.Data)))
		case "resource_link":
			parts = append(parts, fmt.Sprintf("[resource %s %s]", c.Name, c.URI))
		case "resource":
			if c.Resource != nil {
				if c.Resource.Text != "" {
					parts = append(parts, c.Resource.Text)
				} else {
					parts = append(parts, fmt.Sprintf("[resource %s %s, %d base64 bytes omitted]", c.Resource.URI, c.Resource.MimeType, len(c.Resource.Blob)))
				}
			}
		default:
			parts = append(parts, fmt.Sprintf("[%s content]", c.Type))
		}
	}
	return strings.Join(parts, "\n")
}

// ResultText is the text of one content block of a tool's result as the
// model reads it (Claude Code 2.1.358, live, capture
// cc-2.1.358/extensions-runtime, case mc1): a resource's text says where
// it is from, a link gives its name, address and description. Other
// blocks read as in ContentText.
func ResultText(server string, c Content) string {
	switch {
	case c.Type == "resource" && c.Resource != nil && c.Resource.Text != "":
		return "[Resource from " + server + " at " + c.Resource.URI + "] " + c.Resource.Text
	case c.Type == "resource_link":
		text := "[Resource link: " + c.Name + "] " + c.URI
		if c.Description != "" {
			text += " (" + c.Description + ")"
		}
		return text
	}
	return ContentText([]Content{c})
}

// ResultTexts joins the ResultText of the blocks, one a line.
func ResultTexts(server string, blocks []Content) string {
	var parts []string
	for _, c := range blocks {
		parts = append(parts, ResultText(server, c))
	}
	return strings.Join(parts, "\n")
}

// Client is one initialized MCP connection.
type Client struct {
	t      transport
	nextID atomic.Int64
	// progressSeq numbers the progress tokens of tools/call.
	progressSeq atomic.Int64

	mu      sync.Mutex
	pending map[string]chan rpcMessage

	// OnNotification receives server notifications (method, params). It
	// is called from the transport's reader and must not block.
	onNotification func(method string, params json.RawMessage)
	// onRequest answers server-to-client requests (nil: none).
	onRequest RequestHandler
	// roots lists the roots (nil: the capability is not declared).
	roots func() []string
	// progress holds, by progress token, when the server last sent a
	// notifications/progress of a running tools/call (unix nanoseconds).
	progress sync.Map
	// inbound cancels the server requests being answered, by id.
	inbound map[string]context.CancelFunc

	info ServerInfo
	// self is sxh's clientInfo; modern is true on a 2026-07-28
	// connection (server/discover, no initialize).
	self   ClientInfo
	modern bool
	// streams holds the handler of each open events/stream request, by
	// its id (events.go).
	streams sync.Map
	// forms counts the server's forms (elicitation/create) being
	// answered. While one is open no HTTP request times out and no
	// tool call counts as silent (Claude Code 2.1.348, D348-40).
	forms atomic.Int32
	// handoff, set by the pool before a reconnect or sign-in closes
	// this connection, returns the connection that replaces it: the
	// open forms stay open and their answers go there (D348-40).
	handoff atomic.Pointer[func() *Client]
}

// ClientInfo identifies sxh in initialize.
type ClientInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

func newClient(t transport, h Handlers) (*Client, error) {
	c := &Client{t: t, pending: map[string]chan rpcMessage{}, onNotification: h.Notification,
		onRequest: h.Request, roots: h.Roots, inbound: map[string]context.CancelFunc{}}
	switch x := t.(type) {
	case *httpTransport:
		x.forms = &c.forms
	case *sseTransport:
		x.forms = &c.forms
	}
	if err := t.start(c.handle); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Client) handle(raw []byte) {
	raw = []byte(strings.TrimSpace(string(raw)))
	if len(raw) == 0 {
		return
	}
	if raw[0] == '[' { // batch
		var batch []json.RawMessage
		if json.Unmarshal(raw, &batch) == nil {
			for _, m := range batch {
				c.handle(m)
			}
		}
		return
	}
	var msg rpcMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		return
	}
	switch {
	case msg.Method != "" && len(msg.ID) > 0:
		// Server-to-client request. ping and roots/list are answered
		// here; elicitation goes to the request handler (on its own
		// goroutine: it waits for a person); everything else (sampling)
		// is refused.
		resp := rpcMessage{JSONRPC: "2.0", ID: msg.ID}
		switch {
		case msg.Method == "ping":
			resp.Result = json.RawMessage(`{}`)
		case msg.Method == MethodElicit && c.onRequest != nil:
			go c.answerRequest(msg)
			return
		case msg.Method == "roots/list" && c.roots != nil:
			// Claude Code's answer: one {uri} per root, no name.
			list := []map[string]string{}
			for _, r := range c.roots() {
				list = append(list, map[string]string{"uri": RootURI(r)})
			}
			resp.Result, _ = json.Marshal(map[string]any{"roots": list})
		default:
			// Claude Code declares no sampling capability and registers
			// no handler for it: the MCP SDK's answer to a request with
			// no handler is -32601 "Method not found" (2.1.337 _onrequest).
			resp.Error = &RPCError{Code: codeMethodNotFound, Message: "Method not found"}
		}
		c.reply(resp)
	case msg.Method == "notifications/progress":
		var p struct {
			Token json.RawMessage `json:"progressToken"`
		}
		if json.Unmarshal(msg.Params, &p) == nil && len(p.Token) > 0 {
			if at, ok := c.progress.Load(strings.Trim(string(p.Token), `"`)); ok {
				at.(*atomic.Int64).Store(time.Now().UnixNano())
			}
		}
		if c.onNotification != nil {
			c.onNotification(msg.Method, msg.Params)
		}
	case msg.Method == "notifications/cancelled":
		var p struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(msg.Params, &p) == nil && len(p.RequestID) > 0 {
			c.mu.Lock()
			cancel := c.inbound[strings.Trim(string(p.RequestID), `"`)]
			c.mu.Unlock()
			if cancel != nil {
				cancel()
			}
		}
		if c.onNotification != nil {
			c.onNotification(msg.Method, msg.Params)
		}
	case strings.HasPrefix(msg.Method, "notifications/events/") && msg.Method != MethodEventsListChanged:
		// A push stream's notification goes to its subscription.
		c.streamNotification(msg.Method, msg.Params)
	case msg.Method != "":
		if c.onNotification != nil {
			c.onNotification(msg.Method, msg.Params)
		}
	case len(msg.ID) > 0:
		key := strings.Trim(string(msg.ID), `"`)
		c.mu.Lock()
		ch := c.pending[key]
		delete(c.pending, key)
		c.mu.Unlock()
		if ch != nil {
			ch <- msg
		}
	}
}

// reply sends a response to a server request (best effort).
func (c *Client) reply(resp rpcMessage) {
	if b, err := json.Marshal(resp); err == nil {
		go func() { _ = c.t.send(context.Background(), b) }()
	}
}

// answerRequest runs the request handler for one server request and
// sends its result. The handler's context ends when the connection
// closes or the server cancels the request.
func (c *Client) answerRequest(msg rpcMessage) {
	ctx, cancel := context.WithCancel(context.Background())
	key := strings.Trim(string(msg.ID), `"`)
	c.mu.Lock()
	c.inbound[key] = cancel
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.inbound, key)
		c.mu.Unlock()
		cancel()
	}()
	go func() {
		select {
		case <-c.t.done():
			// A reconnect or a sign-in keeps the form open (2.1.348).
			if c.handoff.Load() == nil {
				cancel()
			}
		case <-ctx.Done():
		}
	}()
	c.forms.Add(1)
	resp := rpcMessage{JSONRPC: "2.0", ID: msg.ID}
	res, err := c.onRequest(ctx, msg.Method, msg.Params)
	c.touchCalls() // before the count: the idle check reads it first
	c.forms.Add(-1)
	if err == nil {
		var b []byte
		if b, err = json.Marshal(res); err == nil {
			resp.Result = b
		}
	}
	if err != nil {
		var rpcErr *RPCError
		if errors.As(err, &rpcErr) {
			resp.Error = rpcErr
		} else {
			resp.Error = &RPCError{Code: codeInternalError, Message: err.Error()}
		}
	}
	select {
	case <-c.t.done():
		if h := c.handoff.Load(); h != nil {
			if next := (*h)(); next != nil && next != c {
				next.reply(resp)
			}
		}
		return
	default:
	}
	c.reply(resp)
}

// HandOff keeps this connection's open forms open when it closes for a
// reconnect or a sign-in: next returns the connection that replaces it,
// which their answers go to.
func (c *Client) HandOff(next func() *Client) { c.handoff.Store(&next) }

// call sends a request and waits for its response, ctx or the end of
// the connection. On a 2026-07-28 connection the request carries the
// _meta envelope and the result its resultType (modernCall).
func (c *Client) call(ctx context.Context, method string, params any, result any) error {
	if c.modern {
		return c.modernCall(ctx, method, params, result)
	}
	var raw json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return fmt.Errorf("mcp: encode %s params: %w", method, err)
		}
		raw = b
	}
	res, err := c.roundTrip(ctx, nil, method, raw, true)
	if err != nil {
		return err
	}
	if result != nil && len(res) > 0 {
		if err := json.Unmarshal(res, result); err != nil {
			return fmt.Errorf("mcp: decode %s result: %w", method, err)
		}
	}
	return nil
}

// roundTrip sends one request and returns its raw result. id nil takes
// the next numeric id. cancelNote sends notifications/cancelled when
// ctx ends first (not for the version probe).
func (c *Client) roundTrip(ctx context.Context, id json.RawMessage, method string, params json.RawMessage, cancelNote bool) (json.RawMessage, error) {
	if id == nil {
		id = json.RawMessage(strconv.FormatInt(c.nextID.Add(1), 10))
	}
	key := strings.Trim(string(id), `"`)
	msg := rpcMessage{JSONRPC: "2.0", ID: id, Method: method, Params: params}
	b, err := json.Marshal(msg)
	if err != nil {
		return nil, err
	}
	ch := make(chan rpcMessage, 1)
	c.mu.Lock()
	c.pending[key] = ch
	c.mu.Unlock()
	drop := func() {
		c.mu.Lock()
		delete(c.pending, key)
		c.mu.Unlock()
	}
	select {
	case <-c.t.done():
		drop()
		return nil, &connError{err: c.closedErr(), notRun: true}
	default:
	}
	// A server that stopped reading must not block the caller past its
	// context, so the write runs on its own goroutine.
	sent := make(chan error, 1)
	go func() { sent <- c.t.send(ctx, b) }()
	select {
	case err := <-sent:
		var end *sseEndError
		if errors.As(err, &end) {
			// The POST's event stream ended. Without the answer on
			// it, the request was cut off.
			drop()
			select {
			case resp := <-ch:
				return respResult(resp)
			default:
			}
			return nil, &CutOffError{Method: method, ID: id}
		}
		if err != nil {
			drop()
			// A response that arrived on the stream before it broke.
			select {
			case resp := <-ch:
				return respResult(resp)
			default:
			}
			return nil, fmt.Errorf("mcp: send %s: %w", method, err)
		}
	case <-ctx.Done():
		drop()
		return nil, ctx.Err()
	case <-c.t.done():
		drop()
		return nil, c.closedUnder(sent)
	}
	select {
	case resp := <-ch:
		return respResult(resp)
	case <-ctx.Done():
		drop()
		if cancelNote {
			// Tell the server to stop working on it (best effort).
			c.notify("notifications/cancelled", map[string]any{"requestId": id, "reason": ctx.Err().Error()})
		}
		return nil, ctx.Err()
	case <-c.t.done():
		drop()
		return nil, c.closedErr()
	}
}

func respResult(resp rpcMessage) (json.RawMessage, error) {
	if resp.Error != nil {
		return nil, resp.Error
	}
	return resp.Result, nil
}

func (c *Client) closedErr() error {
	if err := c.t.err(); err != nil {
		closed := fmt.Errorf("%w: %v", ErrClosed, err)
		if errors.Is(err, ErrSessionEnded) {
			return &connError{err: closed, ended: true}
		}
		return closed
	}
	return ErrClosed
}

// closedUnder is the error of a request whose connection ended while it
// was being sent. The transport ends the connection before it returns
// from the send that the server refused, so what that send reports is
// waited for: it tells the refused request from the others, which the
// server may be running. The end of the connection cancels the send.
func (c *Client) closedUnder(sent <-chan error) error {
	err := c.closedErr()
	wait := time.NewTimer(time.Second)
	defer wait.Stop()
	select {
	case serr := <-sent:
		if errors.Is(serr, ErrNotRun) {
			return &connError{err: err, ended: errors.Is(serr, ErrSessionEnded), notRun: true}
		}
	case <-wait.C:
	}
	return err
}

func (c *Client) notify(method string, params any) {
	msg := rpcMessage{JSONRPC: "2.0", Method: method}
	if params != nil {
		if b, err := json.Marshal(params); err == nil {
			msg.Params = b
		}
	}
	if b, err := json.Marshal(msg); err == nil {
		go func() { _ = c.t.send(context.Background(), b) }()
	}
}

// Notify sends a notification to the server.
func (c *Client) Notify(method string, params any) { c.notify(method, params) }

// capabilities is the client's capabilities object. Claude Code
// 2.1.339's (captured): {"roots":{"listChanged":true},
// "elicitation":{"form":{},"url":{}}}. skills adds the skills extension
// (2026-07-28: declared on skills/list and skills/get, as Claude Code
// does).
func (c *Client) capabilities(skills bool) map[string]any { return c.capabilitiesFor(skills, false) }

// capabilitiesFor adds the events extension to the requests that use it
// (events/*, and the subscriptions/listen that asks for
// notifications/events/list_changed), as SEP-3415 lets a client do.
func (c *Client) capabilitiesFor(skills, events bool) map[string]any {
	caps := map[string]any{}
	if c.roots != nil {
		caps["roots"] = map[string]any{"listChanged": true}
	}
	if c.onRequest != nil {
		caps["elicitation"] = map[string]any{"form": map[string]any{}, "url": map[string]any{}}
	}
	if skills {
		caps["extensions"] = map[string]any{SkillsExtension: map[string]any{}}
	}
	if events {
		caps["extensions"] = map[string]any{EventsExtension: map[string]any{}}
	}
	return caps
}

// initialize performs the MCP handshake (the revisions before
// 2026-07-28).
func (c *Client) initialize(ctx context.Context, self ClientInfo) error {
	var res struct {
		ProtocolVersion string `json:"protocolVersion"`
		Capabilities    struct {
			Tools        json.RawMessage            `json:"tools"`
			Prompts      json.RawMessage            `json:"prompts"`
			Resources    json.RawMessage            `json:"resources"`
			Experimental map[string]json.RawMessage `json:"experimental"`
		} `json:"capabilities"`
		ServerInfo struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
		Instructions string `json:"instructions"`
	}
	c.self = self
	err := c.call(ctx, "initialize", map[string]any{
		"protocolVersion": ProtocolVersion,
		"capabilities":    c.capabilities(false),
		"clientInfo":      self,
	}, &res)
	if err != nil {
		return err
	}
	c.info = ServerInfo{
		Name:            res.ServerInfo.Name,
		Version:         res.ServerInfo.Version,
		ProtocolVersion: res.ProtocolVersion,
		Instructions:    res.Instructions,
		HasTools:        len(res.Capabilities.Tools) > 0,
		HasPrompts:      len(res.Capabilities.Prompts) > 0,
		HasResources:    len(res.Capabilities.Resources) > 0,
		HasChannel:      len(res.Capabilities.Experimental[ChannelCapability]) > 0,

		HasChannelPermission: len(res.Capabilities.Experimental[ChannelPermissionCapability]) > 0,
	}
	if res.ProtocolVersion != "" {
		c.t.setProtocolVersion(res.ProtocolVersion)
	}
	// The initialized notification must be on the wire before the first
	// request, so it is sent synchronously.
	b, _ := json.Marshal(rpcMessage{JSONRPC: "2.0", Method: "notifications/initialized"})
	if err := c.t.send(ctx, b); err != nil {
		// Claude Code 2.1.348 (D348-38): a server that answers the
		// notification with an error status still serves its tools; only
		// a lost connection or a sign-in failure ends the setup.
		var hs *httpStatusError
		if !errors.As(err, &hs) || hs.Status == 401 || hs.Status == 403 {
			return fmt.Errorf("mcp: send initialized: %w", err)
		}
	}
	return nil
}

// Info returns what the server reported in initialize.
func (c *Client) Info() ServerInfo { return c.info }

// Done is closed when the connection is gone.
func (c *Client) Done() <-chan struct{} { return c.t.done() }

// Err explains why the connection ended.
func (c *Client) Err() error { return c.t.err() }

// Close ends the connection (and the child process for stdio).
func (c *Client) Close() error { return c.t.close() }

// maxPages bounds cursor pagination of the list methods.
const maxPages = 50

func listAll[T any](ctx context.Context, c *Client, method, field string) ([]T, error) {
	return listChecked[T](ctx, c, method, field, nil)
}

// listChecked is listAll with check run on each page's result first: its
// issues fail the whole list (InvalidResultError).
func listChecked[T any](ctx context.Context, c *Client, method, field string, check func(res map[string]json.RawMessage) []string) ([]T, error) {
	var out []T
	cursor := ""
	for page := 0; page < maxPages; page++ {
		var params any
		if cursor != "" {
			params = map[string]any{"cursor": cursor}
		}
		var res map[string]json.RawMessage
		if err := c.call(ctx, method, params, &res); err != nil {
			return nil, err
		}
		if check != nil {
			if issues := check(res); len(issues) > 0 {
				return nil, &InvalidResultError{Method: method, Issues: issues}
			}
		}
		var items []T
		if raw := res[field]; len(raw) > 0 {
			if err := json.Unmarshal(raw, &items); err != nil {
				return nil, fmt.Errorf("mcp: decode %s: %w", method, err)
			}
		}
		out = append(out, items...)
		cursor = ""
		if raw := res["nextCursor"]; len(raw) > 0 {
			_ = json.Unmarshal(raw, &cursor)
		}
		if cursor == "" {
			break
		}
	}
	return out, nil
}

// ListTools returns every tool (all pages). A page Claude Code's MCP SDK
// refuses fails the whole list with an *InvalidResultError
// (toolsIssues).
func (c *Client) ListTools(ctx context.Context) ([]Tool, error) {
	return listChecked[Tool](ctx, c, "tools/list", "tools", toolsIssues)
}

// InvalidResultError is a result that does not match the MCP schema, in
// the words of Claude Code 2.1.341's MCP SDK (zod): "Invalid result for
// tools/list: tools.2.inputSchema.required: Invalid input: expected
// array, received null", the issues joined with ", ".
type InvalidResultError struct {
	Method string
	Issues []string
}

func (e *InvalidResultError) Error() string {
	return "Invalid result for " + e.Method + ": " + strings.Join(e.Issues, ", ")
}

// toolsIssues checks a tools/list page as Claude Code 2.1.341 does
// (checked live, docs/cc-parity/captures/cc-2.1.341/slash-mz/cc-bad-*):
// tools is an array of objects; name is a string; title and description
// are strings when present; inputSchema is an object whose type is
// "object", whose properties (when present) is an object and whose
// required (when present) is an array of strings. null is not "absent".
// Nothing else is checked: outputSchema, a property's own schema and
// anyOf at the top are taken as they are. Issues come in the schema's
// order (name, title, description, inputSchema; type, properties,
// required), tool by tool.
func toolsIssues(res map[string]json.RawMessage) []string {
	var issues []string
	bad := func(path, want string, v any, present bool) {
		issues = append(issues, path+": Invalid input: expected "+want+", received "+zodKind(v, present))
	}
	raw, ok := res["tools"]
	var list any
	if ok {
		_ = json.Unmarshal(raw, &list)
	}
	tools, isArr := list.([]any)
	if !ok || !isArr {
		bad("tools", "array", list, ok)
		return issues
	}
	for i, t := range tools {
		p := "tools." + strconv.Itoa(i)
		obj, isObj := t.(map[string]any)
		if !isObj {
			bad(p, "object", t, true)
			continue
		}
		str := func(key string, required bool) {
			v, present := obj[key]
			if _, isStr := v.(string); isStr || (!present && !required) {
				return
			}
			bad(p+"."+key, "string", v, present)
		}
		str("name", true)
		str("title", false)
		str("description", false)
		v, present := obj["inputSchema"]
		schema, isObj := v.(map[string]any)
		if !isObj {
			bad(p+".inputSchema", "object", v, present)
			continue
		}
		sp := p + ".inputSchema"
		if schema["type"] != "object" {
			issues = append(issues, sp+`.type: Invalid input: expected "object"`)
		}
		if v, present := schema["properties"]; present {
			if _, isObj := v.(map[string]any); !isObj {
				bad(sp+".properties", "record", v, true)
			}
		}
		if v, present := schema["required"]; present {
			req, isArr := v.([]any)
			if !isArr {
				bad(sp+".required", "array", v, true)
			}
			for j, r := range req {
				if _, isStr := r.(string); !isStr {
					bad(sp+".required."+strconv.Itoa(j), "string", r, true)
				}
			}
		}
	}
	return issues
}

// zodKind names a JSON value as zod's "received ..." does.
func zodKind(v any, present bool) string {
	if !present {
		return "undefined"
	}
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case float64:
		return "number"
	case bool:
		return "boolean"
	case []any:
		return "array"
	}
	return "object"
}

// ListPrompts returns every prompt (all pages).
func (c *Client) ListPrompts(ctx context.Context) ([]Prompt, error) {
	return listAll[Prompt](ctx, c, "prompts/list", "prompts")
}

// ListResources returns every resource (all pages).
func (c *Client) ListResources(ctx context.Context) ([]Resource, error) {
	return listAll[Resource](ctx, c, "resources/list", "resources")
}

// CallTool invokes a tool. A tool-level failure is a CallResult with
// IsError set, not an error.
func (c *Client) CallTool(ctx context.Context, name string, arguments json.RawMessage) (CallResult, error) {
	return c.CallToolWith(ctx, name, arguments, CallOptions{})
}

// CallOptions are the details of one tools/call.
type CallOptions struct {
	// ToolUseID is the model's id of the call: sent as
	// _meta["claudecode/toolUseId"], as Claude Code does.
	ToolUseID string
	// Idle aborts a call whose server sent neither its response nor a
	// progress notification for that long (0: no limit). Server names
	// the server in the error.
	Idle   time.Duration
	Server string
	// Tick is how often the silence is checked (0: IdleTick).
	Tick time.Duration
}

// IdleTick is how often a running call's silence is checked (Claude
// Code's watchdog: 30 s, so a shorter limit is noticed at the tick).
const IdleTick = 30 * time.Second

// IdleTimeoutError ends a call whose server stayed silent past the idle
// limit. Its text is Claude Code's (captured from 2.1.339).
type IdleTimeoutError struct {
	Server, Tool string
	Silent       time.Duration
}

func (e *IdleTimeoutError) Error() string {
	return fmt.Sprintf(`MCP server "%s" tool "%s" sent no response or progress for %ds; aborting. If this server is configured in your MCP settings, set a per-server "timeout" (ms) to allow longer silent runs for just this server; otherwise set CLAUDE_CODE_MCP_TOOL_IDLE_TIMEOUT (ms) globally (0 disables).`,
		e.Server, e.Tool, int(e.Silent.Round(time.Second)/time.Second))
}

// CallToolWith is CallTool with options. Every call carries a progress
// token (Claude Code: _meta.progressToken), so a server may report
// progress, which also keeps a long call from the idle limit.
func (c *Client) CallToolWith(ctx context.Context, name string, arguments json.RawMessage, o CallOptions) (CallResult, error) {
	if len(arguments) == 0 || string(arguments) == "null" {
		arguments = json.RawMessage(`{}`)
	}
	token := c.progressSeq.Add(1)
	key := strconv.FormatInt(token, 10)
	meta := map[string]any{"progressToken": token}
	if o.ToolUseID != "" {
		meta["claudecode/toolUseId"] = o.ToolUseID
	}
	last := &atomic.Int64{}
	last.Store(time.Now().UnixNano())
	c.progress.Store(key, last)
	defer c.progress.Delete(key)
	var idleErr atomic.Pointer[IdleTimeoutError]
	if o.Idle > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		go func() {
			every := o.Tick
			if every <= 0 {
				every = IdleTick
			}
			tick := time.NewTicker(every)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					if c.forms.Load() > 0 {
						// A person is answering the server's form.
						last.Store(time.Now().UnixNano())
						continue
					}
					if silent := time.Since(time.Unix(0, last.Load())); silent >= o.Idle {
						idleErr.Store(&IdleTimeoutError{Server: o.Server, Tool: name, Silent: silent})
						cancel()
						return
					}
				}
			}
		}()
	}
	var res CallResult
	err := c.call(ctx, "tools/call", map[string]any{"name": name, "arguments": arguments, "_meta": meta}, &res)
	if e := idleErr.Load(); e != nil && err != nil {
		return res, e
	}
	return res, err
}

// touchCalls restarts the silence of every running call: a form of the
// server was just answered, and its time does not count (D348-40). The
// idle check alone would see an open form only at its ticks.
func (c *Client) touchCalls() {
	now := time.Now().UnixNano()
	c.progress.Range(func(_, v any) bool {
		if last, ok := v.(*atomic.Int64); ok {
			last.Store(now)
		}
		return true
	})
}

// GetPrompt renders a prompt with string arguments.
func (c *Client) GetPrompt(ctx context.Context, name string, arguments map[string]string) (PromptResult, error) {
	if arguments == nil {
		arguments = map[string]string{}
	}
	var res PromptResult
	err := c.call(ctx, "prompts/get", map[string]any{"name": name, "arguments": arguments}, &res)
	return res, err
}

// ReadResource reads a resource by URI.
func (c *Client) ReadResource(ctx context.Context, uri string) ([]ResourceContent, error) {
	var res struct {
		Contents []ResourceContent `json:"contents"`
	}
	err := c.call(ctx, "resources/read", map[string]any{"uri": uri}, &res)
	return res.Contents, err
}

// CutOffError: the event stream answering a request ended before the
// answer came (a server or proxy that closed the connection). Only a
// call made with a withCutOff context gets it; others go on waiting,
// since a server may answer later on its notification stream.
type CutOffError struct {
	Method string
	ID     json.RawMessage
}

func (e *CutOffError) Error() string { return e.Method + " was cut off" }

// sseEndError is what the HTTP transport's send returns to a withCutOff
// caller when the POST's event stream ended; cause is the read error,
// nil for a clean end.
type sseEndError struct{ cause error }

func (e *sseEndError) Error() string {
	if e.cause != nil {
		return "event stream ended: " + e.cause.Error()
	}
	return "event stream ended"
}

type cutOffKey struct{}

// withCutOff marks a call that wants a CutOffError.
func withCutOff(ctx context.Context) context.Context {
	return context.WithValue(ctx, cutOffKey{}, true)
}

func cutOffWanted(ctx context.Context) bool {
	v, _ := ctx.Value(cutOffKey{}).(bool)
	return v
}
