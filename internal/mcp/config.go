package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/config"
)

// Scopes of a server definition.
const (
	ScopeUser    = "user"    // daemon config (mcp.servers)
	ScopeProject = "project" // <workspace>/.mcp.json (trusted workspace + approval)
	ScopeLocal   = "local"   // the user's private servers for one project (LocalFileName)
	ScopePlugin  = "plugin"  // an enabled plugin
)

// ServerConfig is one resolved server definition.
type ServerConfig struct {
	Name   string
	Scope  string
	Source string // file or config key that declared it
	Plugin string // plugin name for ScopePlugin
	config.MCPServer
}

// Transport names the transport: "stdio", "http" or "sse".
func (c ServerConfig) Transport() string {
	switch {
	case c.IsSSE():
		return "sse"
	case c.IsHTTP():
		return "http"
	}
	return "stdio"
}

// Fingerprint identifies the definition (what would run or be
// contacted). An approval is bound to it, so editing a project server's
// command or URL asks again.
func (c ServerConfig) Fingerprint() string {
	keys := func(m map[string]string) []string {
		out := make([]string, 0, len(m))
		for k, v := range m {
			out = append(out, k+"="+v)
		}
		sort.Strings(out)
		return out
	}
	parts := []any{c.Name, c.Command, c.Args, keys(c.Env), c.Cwd, c.URL, keys(c.Headers)}
	if c.IsSSE() {
		parts = append(parts, "sse")
	}
	b, _ := json.Marshal(parts)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

// Summary is a one-line description for approval prompts: the command
// line or the URL. Header and env values are never included.
func (c ServerConfig) Summary() string {
	if c.IsHTTP() {
		return c.URL
	}
	return strings.TrimSpace(c.Command + " " + strings.Join(c.Args, " "))
}

// ProjectFilePath is the project server file of a workspace.
func ProjectFilePath(workspace string) string { return filepath.Join(workspace, ".mcp.json") }

var envRefRE = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(:-([^}]*))?\}`)

// expandEnv replaces ${VAR} and ${VAR:-default} with the daemon's
// environment.
func expandEnv(s string) string {
	return envRefRE.ReplaceAllStringFunc(s, func(m string) string {
		g := envRefRE.FindStringSubmatch(m)
		if v, ok := os.LookupEnv(g[1]); ok && v != "" {
			return v
		}
		return g[3]
	})
}

func expandServer(s config.MCPServer) config.MCPServer {
	s.Command = expandEnv(s.Command)
	s.URL = expandEnv(s.URL)
	s.Cwd = expandEnv(s.Cwd)
	if len(s.Args) > 0 {
		args := make([]string, len(s.Args))
		for i, a := range s.Args {
			args[i] = expandEnv(a)
		}
		s.Args = args
	}
	expandMap := func(m map[string]string) map[string]string {
		if len(m) == 0 {
			return m
		}
		out := make(map[string]string, len(m))
		for k, v := range m {
			out[k] = expandEnv(v)
		}
		return out
	}
	s.Env, s.Headers = expandMap(s.Env), expandMap(s.Headers)
	return s
}

// ParseServers decodes a server map in the ".mcp.json" shape
// ({"mcpServers": {name: {...}}}; a bare {name: {...}} map is accepted
// too), validates every server and expands ${VAR} references. Invalid
// servers are skipped and reported.
func ParseServers(b []byte, scope, source string) ([]ServerConfig, []error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, []error{fmt.Errorf("%s: invalid JSON: %w", source, err)}
	}
	raw, wrapped := doc["mcpServers"]
	servers := map[string]json.RawMessage{}
	if wrapped {
		if err := json.Unmarshal(raw, &servers); err != nil {
			return nil, []error{fmt.Errorf("%s: mcpServers must be an object: %w", source, err)}
		}
	} else {
		servers = doc
	}
	names := make([]string, 0, len(servers))
	for n := range servers {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []ServerConfig
	var errs []error
	for _, name := range names {
		var s config.MCPServer
		if err := json.Unmarshal(servers[name], &s); err != nil {
			errs = append(errs, fmt.Errorf("%s: server %q: %w", source, name, err))
			continue
		}
		if err := config.ValidateMCPServer(name, s); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", source, err))
			continue
		}
		out = append(out, ServerConfig{Name: name, Scope: scope, Source: source, MCPServer: expandServer(s)})
	}
	return out, errs
}

// LoadProjectFile reads <workspace>/.mcp.json. A missing file yields no
// servers.
func LoadProjectFile(workspace string) ([]ServerConfig, []error) {
	p := ProjectFilePath(workspace)
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, []error{err}
	}
	return ParseServers(b, ScopeProject, p)
}

// LocalFileName is the file of local-scope servers in the user's sxh
// directory. It has the shape of Claude Code's ~/.claude.json:
// {"projects": {"<absolute workspace path>": {"mcpServers": {...}}}}.
// Local servers are the user's own, private to one project, kept out
// of the repository, and need no approval.
const LocalFileName = "mcp-local.json"

// LoadLocalFile reads the local-scope servers of a workspace from
// path (LocalFileName in the user directory). A missing file, or one
// without the workspace, yields no servers.
func LoadLocalFile(path, workspace string) ([]ServerConfig, []error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, []error{err}
	}
	var doc struct {
		Projects map[string]json.RawMessage `json:"projects"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, []error{fmt.Errorf("%s: invalid JSON: %w", path, err)}
	}
	want := filepath.Clean(workspace)
	for k, raw := range doc.Projects {
		if filepath.Clean(k) != want {
			continue
		}
		var entry struct {
			MCPServers json.RawMessage `json:"mcpServers"`
		}
		if json.Unmarshal(raw, &entry) != nil || len(entry.MCPServers) == 0 {
			return nil, nil
		}
		return ParseServers([]byte(`{"mcpServers":`+string(entry.MCPServers)+`}`), ScopeLocal, path)
	}
	return nil, nil
}

// FromConfig converts the daemon's mcp.servers into server definitions
// sorted by name.
func FromConfig(servers map[string]config.MCPServer) []ServerConfig {
	names := make([]string, 0, len(servers))
	for n := range servers {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]ServerConfig, 0, len(names))
	for _, n := range names {
		out = append(out, ServerConfig{Name: n, Scope: ScopeUser, Source: "config:mcp.servers", MCPServer: expandServer(servers[n])})
	}
	return out
}

// Dial connects to a server and performs the MCP handshake. workspace
// is the default working directory of a stdio server. onNotification
// receives server notifications and must not block.
func Dial(ctx context.Context, cfg ServerConfig, workspace string, self ClientInfo, httpClient *http.Client, onNotification func(method string, params json.RawMessage)) (*Client, error) {
	return dial(ctx, cfg, workspace, self, httpClient, nil, onNotification)
}

// dial is Dial with the server's OAuth grant (nil: none).
func dial(ctx context.Context, cfg ServerConfig, workspace string, self ClientInfo, httpClient *http.Client, auth *authState, onNotification func(method string, params json.RawMessage)) (*Client, error) {
	var t transport
	if cfg.IsSSE() {
		t = newSSETransport(cfg.URL, cfg.Headers, httpClient, auth)
	} else if cfg.IsHTTP() {
		t = newHTTPTransport(cfg.URL, cfg.Headers, httpClient, auth)
	} else {
		dir := cfg.Cwd
		switch {
		case dir == "":
			dir = workspace
		case !filepath.IsAbs(dir):
			dir = filepath.Join(workspace, dir)
		}
		env := make([]string, 0, len(cfg.Env)+1)
		for k, v := range cfg.Env {
			env = append(env, k+"="+v)
		}
		sort.Strings(env)
		if workspace != "" {
			env = append(env, "SXH_PROJECT_DIR="+workspace, "CLAUDE_PROJECT_DIR="+workspace)
		}
		t = newStdioTransport(cfg.Command, cfg.Args, env, dir)
	}
	c, err := newClient(t, onNotification)
	if err != nil {
		return nil, err
	}
	if err := c.initialize(ctx, self); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}
