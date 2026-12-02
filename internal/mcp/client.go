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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// ProtocolVersion is the MCP revision the client offers.
const ProtocolVersion = "2025-06-18"

// ErrClosed is returned by calls on a closed connection.
var ErrClosed = errors.New("mcp: connection closed")

// RPCError is a JSON-RPC error returned by the server.
type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string { return fmt.Sprintf("mcp: server error %d: %s", e.Code, e.Message) }

// codeMethodNotFound is the JSON-RPC "method not found" code.
const codeMethodNotFound = -32601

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
}

// ToolAnnotation carries the server's (untrusted) hints about a tool.
type ToolAnnotation struct {
	Title        string `json:"title,omitempty"`
	ReadOnlyHint bool   `json:"readOnlyHint,omitempty"`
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

// Client is one initialized MCP connection.
type Client struct {
	t      transport
	nextID atomic.Int64

	mu      sync.Mutex
	pending map[string]chan rpcMessage

	// OnNotification receives server notifications (method, params). It
	// is called from the transport's reader and must not block.
	onNotification func(method string, params json.RawMessage)

	info ServerInfo
}

// ClientInfo identifies sxh in initialize.
type ClientInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

func newClient(t transport, onNotification func(string, json.RawMessage)) (*Client, error) {
	c := &Client{t: t, pending: map[string]chan rpcMessage{}, onNotification: onNotification}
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
		// Server-to-client request. ping is answered; everything else
		// (sampling, elicitation, roots) is not supported.
		resp := rpcMessage{JSONRPC: "2.0", ID: msg.ID}
		if msg.Method == "ping" {
			resp.Result = json.RawMessage(`{}`)
		} else {
			resp.Error = &RPCError{Code: codeMethodNotFound, Message: "method not supported by sxh: " + msg.Method}
		}
		if b, err := json.Marshal(resp); err == nil {
			go func() { _ = c.t.send(context.Background(), b) }()
		}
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

// call sends a request and waits for its response, ctx or the end of
// the connection.
func (c *Client) call(ctx context.Context, method string, params any, result any) error {
	id := c.nextID.Add(1)
	key := strconv.FormatInt(id, 10)
	msg := rpcMessage{JSONRPC: "2.0", ID: json.RawMessage(key), Method: method}
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return fmt.Errorf("mcp: encode %s params: %w", method, err)
		}
		msg.Params = b
	}
	b, err := json.Marshal(msg)
	if err != nil {
		return err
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
		return c.closedErr()
	default:
	}
	// A server that stopped reading must not block the caller past its
	// context, so the write runs on its own goroutine.
	sent := make(chan error, 1)
	go func() { sent <- c.t.send(ctx, b) }()
	select {
	case err := <-sent:
		if err != nil {
			drop()
			return fmt.Errorf("mcp: send %s: %w", method, err)
		}
	case <-ctx.Done():
		drop()
		return ctx.Err()
	case <-c.t.done():
		drop()
		return c.closedErr()
	}
	select {
	case resp := <-ch:
		if resp.Error != nil {
			return resp.Error
		}
		if result != nil && len(resp.Result) > 0 {
			if err := json.Unmarshal(resp.Result, result); err != nil {
				return fmt.Errorf("mcp: decode %s result: %w", method, err)
			}
		}
		return nil
	case <-ctx.Done():
		drop()
		// Tell the server to stop working on it (best effort).
		c.notify("notifications/cancelled", map[string]any{"requestId": id, "reason": ctx.Err().Error()})
		return ctx.Err()
	case <-c.t.done():
		drop()
		return c.closedErr()
	}
}

func (c *Client) closedErr() error {
	if err := c.t.err(); err != nil {
		return fmt.Errorf("%w: %v", ErrClosed, err)
	}
	return ErrClosed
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

// initialize performs the MCP handshake.
func (c *Client) initialize(ctx context.Context, self ClientInfo) error {
	var res struct {
		ProtocolVersion string `json:"protocolVersion"`
		Capabilities    struct {
			Tools     json.RawMessage `json:"tools"`
			Prompts   json.RawMessage `json:"prompts"`
			Resources json.RawMessage `json:"resources"`
		} `json:"capabilities"`
		ServerInfo struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
		Instructions string `json:"instructions"`
	}
	err := c.call(ctx, "initialize", map[string]any{
		"protocolVersion": ProtocolVersion,
		"capabilities":    map[string]any{},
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
	}
	if res.ProtocolVersion != "" {
		c.t.setProtocolVersion(res.ProtocolVersion)
	}
	// The initialized notification must be on the wire before the first
	// request, so it is sent synchronously.
	b, _ := json.Marshal(rpcMessage{JSONRPC: "2.0", Method: "notifications/initialized"})
	if err := c.t.send(ctx, b); err != nil {
		return fmt.Errorf("mcp: send initialized: %w", err)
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

// ListTools returns every tool (all pages).
func (c *Client) ListTools(ctx context.Context) ([]Tool, error) {
	return listAll[Tool](ctx, c, "tools/list", "tools")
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
	if len(arguments) == 0 || string(arguments) == "null" {
		arguments = json.RawMessage(`{}`)
	}
	var res CallResult
	err := c.call(ctx, "tools/call", map[string]any{"name": name, "arguments": arguments}, &res)
	return res, err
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
