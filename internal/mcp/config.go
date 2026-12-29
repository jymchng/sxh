package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/config"
)

// ServerConfig is one resolved server definition.
type ServerConfig struct {
	Name string
	// Scope is one of the Scope* constants (scopes.go).
	Scope string
	// Source is the file (or origin) that declared it.
	Source string
	Plugin string // plugin name for ScopePlugin
	// MCPServer is the definition with its ${VAR} references expanded.
	config.MCPServer
	// Unexpanded is the definition as written; Raw the entry's JSON.
	Unexpanded config.MCPServer
	Raw        json.RawMessage
	// Missing lists the referenced variables that are not set;
	// ExpandedFromEnv says that the entry has references at all.
	Missing         []string
	ExpandedFromEnv bool
	// Seq is the entry's place in its file's "mcpServers", from 0
	// (Claude Code lists a scope's servers as written).
	Seq int
	// TimeoutMS is the entry's "timeout" (HasTimeout: it sets one).
	TimeoutMS  int64
	HasTimeout bool
	// HeadersHelper, AlwaysLoad and AuthServerMetadataURL are the entry's
	// "headersHelper", "alwaysLoad" and "oauth.authServerMetadataUrl".
	HeadersHelper         string
	AlwaysLoad            bool
	AuthServerMetadataURL string
	// HeadersHelperRefused, when set, is why the headersHelper is not run
	// (a local or project server in a workspace without persisted
	// trust); the connection fails with it.
	HeadersHelperRefused string
	// Bundle is the MCPB archive a plugin's server comes from (nil for
	// a written definition); its definition is generated again with the
	// saved option values when the server set is built.
	Bundle *Bundle
}

// Transport names the transport: "stdio", "http" or "sse".
func (c ServerConfig) Transport() string {
	switch {
	case c.IsWS():
		return "ws"
	case c.IsSSE():
		return "sse"
	case c.IsHTTP():
		return "http"
	}
	return "stdio"
}

// IsStdio reports a server sxh starts as a child process.
func (c ServerConfig) IsStdio() bool {
	return !c.IsHTTP() && c.Command != ""
}

// IsWS reports the WebSocket transport (type "ws").
func (c ServerConfig) IsWS() bool {
	return c.URL != "" && c.Type == "ws"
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
	if c.HeadersHelper != "" {
		parts = append(parts, "headersHelper", c.HeadersHelper)
	}
	if c.IsSSE() {
		parts = append(parts, "sse")
	}
	if c.IsWS() {
		parts = append(parts, "ws")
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

// ParseServers decodes a server map in the ".mcp.json" shape
// ({"mcpServers": {name: {...}}}; a bare {name: {...}} map is accepted
// too, as plugins write it), validates every server and expands ${VAR}
// references. Invalid servers are skipped and reported.
func ParseServers(b []byte, scope, source string) ([]ServerConfig, []error) {
	doc, err := ParseObject(b)
	if err != nil {
		return nil, []error{fmt.Errorf("%s: invalid JSON: %w", source, err)}
	}
	servers := doc
	if raw, wrapped := doc.Get("mcpServers"); wrapped {
		if servers, err = ParseObject(raw); err != nil || jsonKind(raw) != "object" {
			return nil, []error{fmt.Errorf("%s: mcpServers must be an object", source)}
		}
	}
	defs, diags := ParseServerMap(servers, scope, source)
	var errs []error
	for _, d := range diags {
		errs = append(errs, d)
	}
	out := make([]ServerConfig, 0, len(defs))
	for _, d := range defs {
		if !config.ValidMCPServerName(d.Name) {
			errs = append(errs, fmt.Errorf("%s: server name %q is invalid (letters, digits, '-', '_'; no \"__\")", source, d.Name))
			continue
		}
		out = append(out, toConfig(d, scope, source))
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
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

// FromConfig converts servers given in process (tests, embedders) into
// user-scope definitions sorted by name.
func FromConfig(servers map[string]config.MCPServer) []ServerConfig {
	names := make([]string, 0, len(servers))
	for n := range servers {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]ServerConfig, 0, len(names))
	for _, n := range names {
		s := servers[n]
		raw, _ := json.Marshal(s)
		out = append(out, ServerConfig{Name: n, Scope: ScopeUser, Source: "config:mcp.servers", MCPServer: expandServer(s),
			Unexpanded: s, Raw: raw, ExpandedFromEnv: HasEnvRef(s)})
	}
	return out
}

// Dial connects to a server and performs the MCP handshake. workspace
// is the default working directory of a stdio server. onNotification
// receives server notifications and must not block.
func Dial(ctx context.Context, cfg ServerConfig, workspace string, self ClientInfo, httpClient *http.Client, onNotification func(method string, params json.RawMessage)) (*Client, error) {
	return dial(ctx, cfg, workspace, self, httpClient, nil, Handlers{Notification: onNotification})
}

// dial is Dial with the server's OAuth grant (nil: none).
func dial(ctx context.Context, cfg ServerConfig, workspace string, self ClientInfo, httpClient *http.Client, auth *authState, h Handlers) (*Client, error) {
	return dialEnv(ctx, cfg, workspace, self, httpClient, auth, h, nil)
}

// BadURLError: a remote server's address is not a URL, or not one of the
// transport's schemes. The texts are Claude Code 2.1.358's (live, `mcp
// list` and `mcp get`).
type BadURLError struct{ Text string }

func (e *BadURLError) Error() string { return e.Text }

func checkRemoteURL(cfg ServerConfig) error {
	if cfg.IsWS() || !cfg.IsHTTP() && !cfg.IsSSE() {
		return nil
	}
	u, err := neturl.Parse(cfg.URL)
	if err != nil || u.Scheme == "" || u.Host == "" && (u.Scheme == "http" || u.Scheme == "https") {
		return &BadURLError{"'url' is not a valid URL. Update the server's config and reconnect."}
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return &BadURLError{"Stopped an MCP request because its address is not http or https. Check the server's address in your settings, or ask the server's owner to fix the addresses it gives."}
	}
	return nil
}

// dialEnv is dial with the variables of the session a stdio server runs
// for (sessionEnv, below the server's own env).
func dialEnv(ctx context.Context, cfg ServerConfig, workspace string, self ClientInfo, httpClient *http.Client, auth *authState, h Handlers, sessionEnv []string) (*Client, error) {
	if err := checkRemoteURL(cfg); err != nil {
		return nil, err
	}
	headers := cfg.Headers
	if cfg.IsHTTP() {
		h, err := withHelperHeaders(ctx, cfg)
		if err != nil {
			return nil, err
		}
		headers = h
	}
	// peer names what is started or contacted, for the remembered
	// verdicts of the version probe ("" for transports not probed).
	var peer string
	var mk func() transport
	switch {
	case cfg.IsWS():
		mk = func() transport { return newWSTransport(cfg.URL, headers, httpClient) }
	case cfg.IsSSE():
		mk = func() transport { return newSSETransport(cfg.URL, headers, httpClient, auth) }
	case cfg.IsHTTP():
		peer = "http\x00" + cfg.URL
		mk = func() transport { return newHTTPTransport(cfg.URL, headers, httpClient, auth) }
	default:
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
		peer = "stdio\x00" + dir + "\x00" + cfg.Command + "\x00" + strings.Join(cfg.Args, "\x00") + "\x00" + strings.Join(env, "\x00")
		// The session's variables (not part of the remembered peer: the
		// same server for another session speaks the same revision);
		// the server's own env wins over them.
		if len(sessionEnv) > 0 {
			env = append(append([]string(nil), sessionEnv...), env...)
		}
		mk = func() transport {
			t := newStdioTransport(cfg.Command, cfg.Args, env, dir)
			t.onStderr = h.Stderr
			return t
		}
	}
	c, err := newClient(mk(), h)
	if err != nil {
		return nil, err
	}
	c.self = self
	// Revision 2026-07-28: server/discover first (stdio and streamable
	// HTTP servers, as Claude Code), unless the server is remembered as
	// one of an earlier revision.
	if _, legacy := legacyPeers.Load(peer); peer != "" && !legacy && negotiationAuto() {
		v, res, err := c.probe(ctx, strings.HasPrefix(peer, "stdio"), probeTimeout(ctx, strings.HasPrefix(peer, "stdio")))
		switch v {
		case verdictModern:
			c.adoptModern(res)
			return c, nil
		case verdictError:
			_ = c.Close()
			return nil, err
		case verdictLegacyRestart:
			// The server closed on the probe: start it again for the
			// handshake of its revision.
			legacyPeers.Store(peer, true)
			_ = c.Close()
			if c, err = newClient(mk(), h); err != nil {
				return nil, err
			}
			c.self = self
		default:
			legacyPeers.Store(peer, true)
		}
	}
	if err := c.initialize(ctx, self); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}
