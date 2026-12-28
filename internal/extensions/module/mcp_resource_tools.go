package extmodule

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/tools"
)

// Claude Code's MCP resource tools (2.1.339, captured: names,
// descriptions, schemas and results): ListMcpResourcesTool,
// ReadMcpResourceTool and ReadMcpResourceDirTool. They are offered
// while a connected server declares resources, deferred behind
// ToolSearch like the MCP tools. ReadMcpResourceDirTool
// (`resources/directory/read`) is sent by Claude Code 2.1.339 but
// answers "Directory listing is not enabled in this build." for every
// connected server; sxh does the same.

const (
	ListMcpResourcesName   = "ListMcpResourcesTool"
	ReadMcpResourceName    = "ReadMcpResourceTool"
	ReadMcpResourceDirName = "ReadMcpResourceDirTool"
)

const readMcpResourceDirDescription = "\nList the direct children of a directory resource on an MCP server (`resources/directory/read`).\n\nParameters:\n- server (required): The name of the MCP server to read from\n- uri (required): The URI of the directory resource\n\nThe listing is not recursive. Each entry carries its own `uri`; subdirectories appear with mimeType \"inode/directory\" \u2014 call this tool again on a subdirectory's `uri` to descend.\n\nOnly usable against a server that has declared support for directory listing; other servers return an error.\n"

var readMcpResourceDirSchema = json.RawMessage(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"server":{"description":"The MCP server name","type":"string"},"uri":{"description":"The directory resource URI to list","type":"string"}},"required":["server","uri"],"additionalProperties":false}`)

type readResourceDirTool struct {
	m         *Module
	workspace string
}

func (t *readResourceDirTool) Definition() tools.Definition {
	return tools.Definition{
		Name: ReadMcpResourceDirName, Description: readMcpResourceDirDescription, InputSchema: readMcpResourceDirSchema,
		Effects: []tools.Effect{tools.EffectRead},
	}
}

// Summary implements tools.Summarizer.
func (t *readResourceDirTool) Summary(input json.RawMessage) string {
	var in struct {
		Server, URI string
	}
	_ = json.Unmarshal(input, &in)
	return fmt.Sprintf(`List directory "%s" from server "%s"`, in.URI, in.Server)
}

func (t *readResourceDirTool) Execute(_ context.Context, input json.RawMessage) (tools.Result, error) {
	var in struct {
		Server string `json:"server"`
		URI    string `json:"uri"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return tools.Result{}, fmt.Errorf("invalid input: %w", err)
	}
	names, states := t.m.resourceServers(t.workspace)
	if _, ok := states[in.Server]; !ok {
		return serverNotFound(in.Server, names), nil
	}
	return tools.Result{Output: "Directory listing is not enabled in this build.", IsError: true}, nil
}

const listMcpResourcesDescription = "\nList available resources from configured MCP servers.\nEach returned resource will include all standard MCP resource fields plus a 'server' field \nindicating which server the resource belongs to.\n\nParameters:\n- server (optional): The name of a specific MCP server to get resources from. If not provided,\n  resources from all servers will be returned.\n"

const readMcpResourceDescription = "\nReads a specific resource from an MCP server, identified by server name and resource URI.\n\nParameters:\n- server (required): The name of the MCP server from which to read the resource\n- uri (required): The URI of the resource to read\n"

var (
	listMcpResourcesSchema = json.RawMessage(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"server":{"description":"Optional server name to filter resources by","type":"string"}},"additionalProperties":false}`)
	readMcpResourceSchema  = json.RawMessage(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"server":{"description":"The MCP server name","type":"string"},"uri":{"description":"The resource URI to read","type":"string"}},"required":["server","uri"],"additionalProperties":false}`)
)

// resourceTools are the three tools of a session's workspace.
func (m *Module) resourceTools(workspace string) []tools.Tool {
	return []tools.Tool{&listResourcesTool{m: m, workspace: workspace}, &readResourceTool{m: m, workspace: workspace},
		&readResourceDirTool{m: m, workspace: workspace}}
}

// resourceServers are the connected servers of a workspace, by name.
func (m *Module) resourceServers(workspace string) (names []string, states map[string]mcp.State) {
	states = map[string]mcp.State{}
	for _, st := range m.pool.States(workspace) {
		if st.Status != mcp.StatusConnected {
			continue
		}
		names = append(names, st.Name)
		states[st.Name] = st
	}
	return names, states
}

func serverNotFound(server string, names []string) tools.Result {
	return tools.Result{Output: fmt.Sprintf("Server %q not found. Available servers: %s", server, strings.Join(names, ", ")), IsError: true}
}

type listResourcesTool struct {
	m         *Module
	workspace string
}

func (t *listResourcesTool) Definition() tools.Definition {
	return tools.Definition{
		Name: ListMcpResourcesName, Description: listMcpResourcesDescription, InputSchema: listMcpResourcesSchema,
		Effects: []tools.Effect{tools.EffectRead},
	}
}

// Summary implements tools.Summarizer.
func (t *listResourcesTool) Summary(input json.RawMessage) string {
	var in struct {
		Server string `json:"server"`
	}
	_ = json.Unmarshal(input, &in)
	if in.Server != "" {
		return `List MCP resources from server "` + in.Server + `"`
	}
	return "List all MCP resources"
}

func (t *listResourcesTool) Execute(_ context.Context, input json.RawMessage) (tools.Result, error) {
	var in struct {
		Server string `json:"server"`
	}
	if len(input) > 0 {
		if err := json.Unmarshal(input, &in); err != nil {
			return tools.Result{}, fmt.Errorf("invalid input: %w", err)
		}
	}
	names, states := t.m.resourceServers(t.workspace)
	if in.Server != "" {
		if _, ok := states[in.Server]; !ok {
			return serverNotFound(in.Server, names), nil
		}
		names = []string{in.Server}
	}
	// Claude Code's row: the resource's own fields, then "server".
	type row struct {
		Name        string `json:"name,omitempty"`
		Title       string `json:"title,omitempty"`
		URI         string `json:"uri"`
		Description string `json:"description,omitempty"`
		MimeType    string `json:"mimeType,omitempty"`
		Server      string `json:"server"`
	}
	rows := []row{}
	for _, n := range names {
		for _, r := range states[n].Resources {
			rows = append(rows, row{Name: r.Name, Title: r.Title, URI: r.URI, Description: r.Description, MimeType: r.MimeType, Server: n})
		}
	}
	if len(rows) == 0 {
		return tools.Result{Output: "No resources found. MCP servers may still provide tools even if they have no resources."}, nil
	}
	b, _ := json.Marshal(rows)
	return tools.Result{Output: string(b), Data: map[string]any{"count": len(rows)}}, nil
}

type readResourceTool struct {
	m         *Module
	workspace string
}

func (t *readResourceTool) Definition() tools.Definition {
	return tools.Definition{
		Name: ReadMcpResourceName, Description: readMcpResourceDescription, InputSchema: readMcpResourceSchema,
		Effects: []tools.Effect{tools.EffectRead},
	}
}

// Summary implements tools.Summarizer.
func (t *readResourceTool) Summary(input json.RawMessage) string {
	var in struct {
		Server, URI string
	}
	_ = json.Unmarshal(input, &in)
	return fmt.Sprintf(`Read resource "%s" from server "%s"`, in.URI, in.Server)
}

func (t *readResourceTool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var in struct {
		Server string `json:"server"`
		URI    string `json:"uri"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return tools.Result{}, fmt.Errorf("invalid input: %w", err)
	}
	if in.Server == "" || in.URI == "" {
		return tools.Result{}, fmt.Errorf("server and uri are required")
	}
	names, states := t.m.resourceServers(t.workspace)
	st, ok := states[in.Server]
	if !ok {
		return serverNotFound(in.Server, names), nil
	}
	if !st.Server.HasResources {
		return tools.Result{Output: fmt.Sprintf("Server %q does not support resources", in.Server), IsError: true}, nil
	}
	if cc, ok := tools.CallFrom(ctx); ok {
		t.m.noteServerUsed(ctx, cc.SessionID, t.workspace, in.Server)
	}
	contents, err := t.m.pool.ReadResource(ctx, t.workspace, in.Server, in.URI)
	if err != nil {
		if ctx.Err() != nil {
			return tools.Result{}, ctx.Err()
		}
		// The server's own words (Claude Code 2.1.358, live:
		// "Resource not found: mem://none").
		var rpc *mcp.RPCError
		if errors.As(err, &rpc) && rpc.Message != "" {
			return tools.Result{Output: rpc.Message, IsError: true}, nil
		}
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	type content struct {
		URI         string `json:"uri"`
		MimeType    string `json:"mimeType,omitempty"`
		BlobSavedTo string `json:"blobSavedTo,omitempty"`
		Text        string `json:"text,omitempty"`
		Blob        string `json:"blob,omitempty"`
	}
	out := struct {
		Contents []content `json:"contents"`
	}{Contents: []content{}}
	dir := ""
	if cc, ok := tools.CallFrom(ctx); ok && cc.SessionID != "" && t.m.app != nil {
		dir = t.m.app.ToolResultsDir(cc.SessionID)
	}
	for _, c := range contents {
		if c.Blob != "" {
			// A binary content goes to a file of the session's
			// tool-results folder and the model gets its path (Claude
			// Code 2.1.358, live, capture cc-2.1.358/extensions-runtime,
			// case mc1). Without a folder the content stays as it is.
			if raw, err := base64.StdEncoding.DecodeString(c.Blob); err == nil {
				if path := saveMCPResource(raw, c.MimeType, dir); path != "" {
					out.Contents = append(out.Contents, content{URI: c.URI, MimeType: c.MimeType, BlobSavedTo: path,
						Text: fmt.Sprintf("[Resource from %s at %s] Binary content (%s, %d bytes) saved to %s", in.Server, c.URI, c.MimeType, len(raw), path)})
					continue
				}
			}
		}
		out.Contents = append(out.Contents, content{URI: c.URI, MimeType: c.MimeType, Text: c.Text, Blob: c.Blob})
	}
	b, _ := json.Marshal(out)
	return tools.Result{Output: string(b)}, nil
}

// saveMCPResource writes a resource's binary content to
// dir/mcp-resource-<id>.<ext> and returns the path; "" when it cannot.
// The ending follows the content's type (seen live: png for image/png;
// the others are the usual ones, "bin" for an unknown type).
func saveMCPResource(raw []byte, mimeType, dir string) string {
	if dir == "" {
		return ""
	}
	ext := map[string]string{
		"image/png": "png", "image/jpeg": "jpg", "image/gif": "gif", "image/webp": "webp", "image/svg+xml": "svg",
		"application/pdf": "pdf", "application/json": "json", "application/zip": "zip", "text/plain": "txt",
		"audio/mpeg": "mp3", "audio/wav": "wav", "video/mp4": "mp4",
	}[strings.ToLower(strings.TrimSpace(strings.SplitN(mimeType, ";", 2)[0]))]
	if ext == "" {
		ext = "bin"
	}
	const letters = "abcdefghijklmnopqrstuvwxyz"
	var rnd [12]byte
	_, _ = rand.Read(rnd[:])
	id := make([]byte, len(rnd))
	for i, b := range rnd {
		id[i] = letters[int(b)%len(letters)]
	}
	path := filepath.Join(dir, "mcp-resource-"+string(id)+"."+ext)
	if os.MkdirAll(dir, 0o700) != nil || os.WriteFile(path, raw, 0o600) != nil {
		return ""
	}
	return path
}

// metaRequiresUserInteraction is the _meta key of an MCP tool that
// always needs the user (Claude Code).
const metaRequiresUserInteraction = "anthropic/requiresUserInteraction"

// requiresUserInteraction reports whether a session's tool is an MCP
// tool its server marked with _meta["anthropic/requiresUserInteraction"]:
// its calls ask in every permission mode (permissions.UserInteractionFunc).
// So does complete_authentication of a server waiting for a sign-in.
func (m *Module) requiresUserInteraction(ctx context.Context, sessionID, tool string) bool {
	if !strings.HasPrefix(tool, MCPToolPrefix) {
		return false
	}
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off {
		return false
	}
	if m.isCompleteTool(snap, tool) {
		return true
	}
	for _, st := range m.pool.States(snap.key) {
		if st.Status != mcp.StatusConnected || !strings.HasPrefix(tool, MCPToolPrefix+st.Name+"__") {
			continue
		}
		for _, t := range st.Tools {
			if MCPName(st.Name, t.Name) == tool {
				return string(t.Meta[metaRequiresUserInteraction]) == "true"
			}
		}
	}
	return false
}

// needsUser is the permission gate's source of the calls that always
// ask a person (permissions.UserInteractionFunc): an MCP tool marked
// requiresUserInteraction, and an McpEvents subscription.
func (m *Module) needsUser(ctx context.Context, sessionID, tool string, input json.RawMessage) (bool, string) {
	if tool == McpEventsName {
		return m.eventsNeedsUser(input)
	}
	if !m.requiresUserInteraction(ctx, sessionID, tool) {
		return false, ""
	}
	if snap := m.sessionView(ctx, sessionID); snap != nil && m.isCompleteTool(snap, tool) {
		return true, PastedURLReason
	}
	return true, ""
}
