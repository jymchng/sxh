package mcpcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	neturl "net/url"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/version"
)

// Statuses of "mcp list" and "mcp get" (Claude Code's texts).
const (
	statusConnected  = "✔ Connected"
	statusFailed     = "✘ Failed to connect"
	statusError      = "✘ Connection error"
	statusNeedsAuth  = "! Needs authentication"
	statusPending    = "⏸ Pending approval (run `sxh` here and approve when asked)"
	statusNotChecked = "- Not checked (folder not trusted; run `sxh` here)"
	statusDisabled   = "⊘ Disabled for this project (re-enable via /mcp)"
	// statusToolsFailed: connected, but tools/list failed (2.1.351).
	statusToolsFailed = "! Connected · tools fetch failed"
	// statusBlocked is a server the managed policy refuses (Claude
	// Code's text).
	statusBlocked = "✘ Blocked by enterprise managed policy"
)

// health is the outcome of a server check.
type health struct {
	status string
	issue  string
}

// timeout is MCP_TIMEOUT (milliseconds), 30 seconds by default.
func (e *Env) timeout() time.Duration {
	if v := e.getenv("MCP_TIMEOUT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return time.Duration(n) * time.Millisecond
		}
	}
	return 30 * time.Second
}

// check connects to a server as "claude mcp list" does: stdio servers of
// the user, plugin and managed scopes are not started in a folder
// nobody has trusted; a remote server's headersHelper runs only in a
// trusted folder.
func (e *Env) check(ctx context.Context, v *view, s mcp.Resolved) health {
	cfg := s.ServerConfig
	if !v.trusted && cfg.Transport() == "stdio" && cfg.Scope != mcp.ScopeLocal && cfg.Scope != mcp.ScopeProject {
		return health{status: statusNotChecked}
	}
	if !v.trusted && cfg.HeadersHelper != "" {
		fmt.Fprintf(e.Stderr, "MCP server '%s': headersHelper not run — this workspace has no persisted trust; accept the trust dialog here once interactively, or set projects[\"%s\"].hasTrustDialogAccepted in %s.\n",
			cfg.Name, v.store.Key(), v.store.GlobalPath())
		cfg.HeadersHelper = ""
	}
	limit := e.timeout()
	pool := mcp.NewPool(mcp.PoolOptions{
		Self:           mcp.ClientInfo{Name: "sxh", Version: version.Version},
		StartupTimeout: limit, HTTPClient: e.HTTPClient, Tokens: e.Tokens,
	})
	defer pool.Close()
	ws := v.store.Project
	pool.Register(ws, cfg)
	st, err := pool.Ensure(ctx, ws, cfg.Name)
	switch {
	case err == nil && st.Status == mcp.StatusConnected && st.ToolsError != "":
		return health{status: statusToolsFailed, issue: st.ToolsError}
	case err == nil && st.Status == mcp.StatusConnected:
		return health{status: statusConnected}
	case st.Status == mcp.StatusNeedsAuth || mcp.IsAuthRequired(err):
		return health{status: statusNeedsAuth}
	case errors.Is(err, context.DeadlineExceeded) || (err != nil && strings.Contains(err.Error(), "context deadline exceeded")):
		return health{status: statusFailed, issue: fmt.Sprintf("MCP server \"%s\" connection timed out after %dms", cfg.Name, limit.Milliseconds())}
	case err != nil:
		return health{status: statusFailed, issue: issueText(err, cfg)}
	}
	return health{status: statusFailed}
}

// issueText words a connection failure as Claude Code does ("<CODE>:
// <message>").
func issueText(err error, cfg mcp.ServerConfig) string {
	msg := err.Error()
	host, origin := "", ""
	if u, perr := neturl.Parse(cfg.URL); perr == nil {
		host, origin = u.Hostname(), u.Scheme+"://"+u.Host
	}
	var dnsErr *net.DNSError
	var badURL *mcp.BadURLError
	transport := cfg.Transport()
	refused := strings.Contains(msg, "connection refused")
	notFound := errors.As(err, &dnsErr) || strings.Contains(msg, "no such host")
	switch {
	case errors.As(err, &badURL):
		return badURL.Text
	case transport == "stdio" && (errors.Is(err, exec.ErrNotFound) || strings.Contains(msg, "executable file not found")):
		return fmt.Sprintf("ENOENT: Executable not found in $PATH: \"%s\"", cfg.Command)
	case transport == "stdio" && strings.Contains(msg, "no such file or directory"):
		return fmt.Sprintf("ENOENT: no such file or directory, posix_spawn '%s'", cfg.Command)
	case transport == "stdio" && strings.Contains(msg, "permission denied"):
		return fmt.Sprintf("EACCES: permission denied, posix_spawn '%s'", cfg.Command)
	case transport == "stdio":
		return "CONNECTION_CLOSED: Connection closed"
	case transport == "ws" && (refused || notFound):
		code := "ECONNREFUSED"
		if notFound {
			code = "ENOTFOUND"
		}
		return fmt.Sprintf("%s: WebSocket connection to '%s' failed: Failed to connect", code, origin)
	case notFound:
		text := "getaddrinfo ENOTFOUND " + host
		if transport == "sse" {
			return "SSE error: " + text
		}
		return "ENOTFOUND: " + text
	case refused:
		text := "ECONNREFUSED: Unable to connect. Is the computer able to access the url?"
		if transport == "sse" {
			return "SSE error: " + text
		}
		return text
	case strings.Contains(msg, "HTTP 404"):
		return fmt.Sprintf("MCP endpoint not found at %s. Check the URL in your MCP config.", origin)
	}
	msg = strings.TrimPrefix(msg, "mcp: server "+cfg.Name+": ")
	return strings.TrimPrefix(msg, "mcp: ")
}

// state is the status of a listed server without a connection, or "".
func (v *view) state(name string) string {
	switch {
	case v.pending[name]:
		return statusPending
	case v.rejected[name]:
		return v.rejectedStatus
	case v.off[name]:
		return statusDisabled
	}
	return ""
}

// lineOf is one line of "mcp list".
func lineOf(s mcp.Resolved, h health) string {
	status := h.status
	if h.issue != "" {
		status += " — " + h.issue
	}
	shown := shownEntry(s)
	if s.URL != "" {
		return fmt.Sprintf("%s: %s (%s) - %s", s.Name, shown.URL, strings.ToUpper(s.Transport()), status)
	}
	// Claude Code 2.1.358: a command without arguments is followed by one
	// space, not two.
	return fmt.Sprintf("%s: %s - %s", s.Name, strings.Join(append([]string{shown.Command}, shown.Args...), " "), status)
}

// shownEntry is the definition as written (references reduced to
// ${VAR}, so a default never shows); managed and dynamic definitions are
// shown as resolved.
func shownEntry(s mcp.Resolved) mcp.ServerConfig {
	c := s.ServerConfig
	src := s.Unexpanded
	c.URL, c.Command = mcp.MaskString(src.URL), mcp.MaskString(src.Command)
	c.Args = nil
	for _, a := range src.Args {
		c.Args = append(c.Args, mcp.MaskString(a))
	}
	c.Env, c.Headers = map[string]string{}, map[string]string{}
	for k, v := range src.Env {
		c.Env[k] = mcp.MaskString(v)
	}
	for k, v := range src.Headers {
		c.Headers[k] = mcp.MaskString(v)
	}
	return c
}

// stateOf is a status as "mcp list --json" names it (Claude Code
// 2.1.349, live 2.1.351).
func stateOf(status string) string {
	switch status {
	case statusConnected:
		return "connected"
	case statusToolsFailed:
		return "tools-failed"
	case statusNeedsAuth:
		return "needs-auth"
	case statusPending:
		return "pending-approval"
	case statusNotChecked:
		return "not-checked"
	case statusDisabled:
		return "disabled"
	case statusBlocked:
		return "blocked"
	}
	return "failed"
}

// jsonLine is one server of "mcp list --json": one JSON object per line,
// displayUrl for a remote server.
func jsonLine(s mcp.Resolved, h health) string {
	type line struct {
		Name       string `json:"name"`
		Type       string `json:"type"`
		DisplayURL string `json:"displayUrl,omitempty"`
		State      string `json:"state"`
	}
	l := line{Name: s.Name, Type: s.Transport(), State: stateOf(h.status)}
	if s.URL != "" {
		l.DisplayURL = shownEntry(s).URL
	}
	b, _ := json.Marshal(l)
	return string(b)
}

func cmdList(ctx context.Context, e *Env, asJSON bool) error {
	v := e.load()
	var shown []mcp.Resolved
	for _, s := range v.servers {
		if !v.rejected[s.Name] {
			shown = append(shown, s)
		}
	}
	isBlocked := map[string]bool{}
	for _, s := range v.blocked {
		isBlocked[s.Name] = true
		shown = append(shown, s)
	}
	if len(shown) == 0 {
		if asJSON {
			// Nothing is printed (Claude Code 2.1.351).
			return nil
		}
		e.ink(e.Stdout, "No MCP servers configured. Use `sxh mcp add` to add a server.")
		e.printDiagnostics(v)
		return nil
	}
	// In a terminal Claude Code's Ink frame shows the line while the
	// checks run and replaces it with the result.
	checking := "Checking MCP server health…\n\n"
	if e.Term.StdoutTTY {
		checking += "\n"
	}
	if !asJSON {
		fmt.Fprint(e.Stdout, checking)
	}
	results := make([]health, len(shown))
	var wg sync.WaitGroup
	sem := make(chan struct{}, batchSize(e))
	for i, s := range shown {
		if isBlocked[s.Name] {
			results[i] = health{status: statusBlocked} // never connected
			continue
		}
		if st := v.state(s.Name); st != "" {
			results[i] = health{status: st}
			continue
		}
		wg.Add(1)
		go func(i int, s mcp.Resolved) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i] = e.check(ctx, v, s)
		}(i, s)
	}
	wg.Wait()
	if asJSON {
		for i, s := range shown {
			fmt.Fprintln(e.Stdout, jsonLine(s, results[i]))
		}
		return nil
	}
	if e.Term.StdoutTTY {
		fmt.Fprint(e.Stdout, "\r\x1b[3A\x1b[J")
	}
	lines := make([]string, len(shown))
	for i, s := range shown {
		lines[i] = lineOf(s, results[i])
	}
	e.ink(e.Stdout, strings.Join(lines, "\n"))
	e.printDiagnostics(v)
	return nil
}

// batchSize is MCP_SERVER_CONNECTION_BATCH_SIZE (3 by default).
func batchSize(e *Env) int {
	if n, err := strconv.Atoi(e.getenv("MCP_SERVER_CONNECTION_BATCH_SIZE")); err == nil && n > 0 {
		return n
	}
	return 3
}

func cmdGet(ctx context.Context, p parsed, e *Env) error {
	name := p.args[0]
	v := e.load()
	s, ok := v.find(name)
	if !ok {
		return e.failX(notFoundPending(name, v.usable(), len(v.pending) > 0))
	}
	h := health{status: v.state(name)}
	if h.status == "" {
		h = e.check(ctx, v, s)
	}
	shown := shownEntry(s)
	lines := []string{name + ":", "  Scope: " + mcp.ScopeLabel(s.Scope), "  Status: " + h.status}
	if h.issue != "" {
		lines = append(lines, "  Issue: "+h.issue)
	}
	raw, _ := mcp.ParseObject(s.Raw)
	if s.URL != "" {
		lines = append(lines, "  Type: "+s.Transport(), "  URL: "+shown.URL)
		if raw.Has("headers") && s.Unexpanded.Headers != nil {
			lines = append(lines, "  Headers:")
			hdrs, _ := mcp.ParseObject(mustGet(raw, "headers"))
			for _, f := range hdrs {
				lines = append(lines, fmt.Sprintf("    %s: %s", f.Key, mcp.RedactValue(f.Key, shown.Headers[f.Key])))
			}
		}
		if s.Transport() != "ws" && s.OAuth != nil && (s.OAuth.ClientID != "" || s.OAuth.CallbackPort != 0) {
			var parts []string
			if s.OAuth.ClientID != "" {
				parts = append(parts, "client_id configured")
				if e.hasClientSecret(s.ServerConfig) {
					parts = append(parts, "client_secret configured")
				}
			}
			if s.OAuth.CallbackPort != 0 {
				parts = append(parts, fmt.Sprintf("callback_port %d", s.OAuth.CallbackPort))
			}
			lines = append(lines, "  OAuth: "+strings.Join(parts, ", "))
		}
	} else {
		// Claude Code 2.1.358 leaves out "Args:" without arguments and
		// "Environment:" without variables (an "env": {} too).
		lines = append(lines, "  Type: stdio", "  Command: "+shown.Command)
		if len(shown.Args) > 0 {
			lines = append(lines, "  Args: "+strings.Join(shown.Args, " "))
		}
		if env, _ := mcp.ParseObject(mustGet(raw, "env")); raw.Has("env") && len(env) > 0 {
			lines = append(lines, "  Environment:")
			for _, f := range env {
				lines = append(lines, fmt.Sprintf("    %s=%s", f.Key, mcp.RedactValue(f.Key, shown.Env[f.Key])))
			}
		}
	}
	if s.HasTimeout {
		note := ""
		if s.TimeoutMS < 1000 {
			note = " (ignored: below 1000ms minimum)"
		}
		lines = append(lines, fmt.Sprintf("  Timeout: %dms%s", s.TimeoutMS, note))
	}
	switch s.Scope {
	case mcp.ScopeLocal, mcp.ScopeProject, mcp.ScopeUser:
		lines = append(lines, "", fmt.Sprintf("To remove this server, run: sxh mcp remove %s -s %s", name, s.Scope))
	case mcp.ScopeEnterprise:
		lines = append(lines, "", "To remove this server, edit "+v.store.DescribeFile(mcp.ScopeEnterprise))
	case mcp.ScopeManaged:
		lines = append(lines, "", "This server is provided by your organization's managed settings and cannot be removed locally.")
	}
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " ")
	}
	e.ink(e.Stdout, strings.Join(lines, "\n"))
	return nil
}

func mustGet(o mcp.Object, key string) json.RawMessage {
	raw, _ := o.Get(key)
	return raw
}

func (e *Env) hasClientSecret(cfg mcp.ServerConfig) bool {
	if e.Tokens == nil {
		return false
	}
	t, err := e.Tokens.Load(mcp.ClientSecretKey(cfg))
	return err == nil && t != nil && t.ClientSecret != ""
}
