package mcpcli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"

	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/version"
	"github.com/sxh-io/sxh/internal/workspace"
)

// Serve is "sxh mcp serve": an MCP server over standard input and output
// (one JSON-RPC message per line) that offers sxh's built-in tools over
// the current directory, as "claude mcp serve" offers Claude Code's. The
// calls run without permission prompts: the MCP client that connects is
// the one that asks its user.
func Serve(ctx context.Context, e *Env, debug, _ bool) error {
	ws, err := workspace.New(e.Cwd)
	if err != nil {
		return e.fail(err.Error())
	}
	reg, err := builtin.RegistryFor(ws, builtin.DefaultShellConfig())
	if err != nil {
		return e.fail(err.Error())
	}
	return serveRegistry(ctx, reg, e.Stdin, e.Stdout, func(format string, a ...any) {
		if debug {
			fmt.Fprintf(e.Stderr, "[sxh mcp serve] "+format+"\n", a...)
		}
	})
}

// serveProtocolVersions are the MCP revisions the server speaks, newest
// first.
var serveProtocolVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

type rpcIn struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcErr struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func serveRegistry(ctx context.Context, reg *tools.Registry, in io.Reader, out io.Writer, logf func(string, ...any)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var writeMu sync.Mutex
	send := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			return
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		_, _ = out.Write(append(b, '\n'))
	}
	reply := func(id json.RawMessage, result any, e *rpcErr) {
		msg := map[string]any{"jsonrpc": "2.0", "id": id}
		if e != nil {
			msg["error"] = e
		} else {
			msg["result"] = result
		}
		send(msg)
	}
	var callsMu sync.Mutex
	calls := map[string]context.CancelFunc{}
	var wg sync.WaitGroup
	defer wg.Wait()

	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64*1024), 64<<20)
	for sc.Scan() {
		var m rpcIn
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			reply(json.RawMessage("null"), nil, &rpcErr{-32700, "Parse error"})
			continue
		}
		logf("<- %s", m.Method)
		isRequest := len(m.ID) > 0 && string(m.ID) != "null"
		switch m.Method {
		case "initialize":
			var p struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			_ = json.Unmarshal(m.Params, &p)
			v := serveProtocolVersions[0]
			for _, s := range serveProtocolVersions {
				if s == p.ProtocolVersion {
					v = s
				}
			}
			reply(m.ID, map[string]any{
				"protocolVersion": v,
				"capabilities":    map[string]any{"tools": map[string]any{"listChanged": true}},
				"serverInfo":      map[string]any{"name": "sxh", "version": version.Version},
			}, nil)
		case "ping":
			reply(m.ID, map[string]any{}, nil)
		case "tools/list":
			var list []map[string]any
			for _, d := range reg.List() {
				schema := d.InputSchema
				if len(schema) == 0 {
					schema = json.RawMessage(`{"type":"object"}`)
				}
				list = append(list, map[string]any{"name": d.Name, "description": d.Description, "inputSchema": schema})
			}
			if list == nil {
				list = []map[string]any{}
			}
			reply(m.ID, map[string]any{"tools": list}, nil)
		case "tools/call":
			var p struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if err := json.Unmarshal(m.Params, &p); err != nil || p.Name == "" {
				reply(m.ID, nil, &rpcErr{-32602, "Invalid params"})
				continue
			}
			t, err := reg.Get(p.Name)
			if err != nil {
				reply(m.ID, nil, &rpcErr{-32602, fmt.Sprintf("Tool %s not found", p.Name)})
				continue
			}
			args := p.Arguments
			if len(args) == 0 || string(args) == "null" {
				args = json.RawMessage("{}")
			}
			cctx, ccancel := context.WithCancel(ctx)
			key := string(m.ID)
			callsMu.Lock()
			calls[key] = ccancel
			callsMu.Unlock()
			wg.Add(1)
			go func(id json.RawMessage) {
				defer wg.Done()
				defer func() {
					callsMu.Lock()
					delete(calls, key)
					callsMu.Unlock()
					ccancel()
				}()
				res, err := t.Execute(tools.WithCall(cctx, tools.CallContext{Tool: p.Name, CallID: key}), args)
				if err != nil {
					reply(id, map[string]any{"content": []map[string]any{{"type": "text", "text": err.Error()}}, "isError": true}, nil)
					return
				}
				reply(id, callResult(res), nil)
			}(m.ID)
		case "notifications/cancelled":
			var p struct {
				RequestID json.RawMessage `json:"requestId"`
			}
			_ = json.Unmarshal(m.Params, &p)
			callsMu.Lock()
			if c := calls[string(p.RequestID)]; c != nil {
				c()
			}
			callsMu.Unlock()
		default:
			if isRequest {
				reply(m.ID, nil, &rpcErr{-32601, "Method not found"})
			}
		}
	}
	return sc.Err()
}

// callResult is a tool result as MCP content.
func callResult(r tools.Result) map[string]any {
	var content []map[string]any
	if len(r.Parts) > 0 {
		for _, p := range r.Parts {
			switch p.Type {
			case tools.PartText:
				content = append(content, map[string]any{"type": "text", "text": p.Text})
			case tools.PartImage:
				content = append(content, map[string]any{"type": "image", "data": p.Data, "mimeType": p.MediaType})
			default:
				content = append(content, map[string]any{"type": "resource", "resource": map[string]any{
					"uri": "data:" + p.MediaType, "mimeType": p.MediaType, "blob": p.Data}})
			}
		}
	} else {
		content = []map[string]any{{"type": "text", "text": r.Output}}
	}
	out := map[string]any{"content": content}
	if r.IsError {
		out["isError"] = true
	}
	return out
}
