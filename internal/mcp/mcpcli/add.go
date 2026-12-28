package mcpcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/mcp/mcpsettings"
)

// errEnterprise refuses every addition while managed-mcp.json exists.
const errEnterprise = "Cannot add MCP server: enterprise MCP configuration is active and has exclusive control over MCP servers"

// errLocked refuses every addition while the managed settings'
// strictPluginOnlyCustomization locks MCP.
const errLocked = "Cannot add MCP server: your organization's managed settings allow only MCP servers that plugins provide. Install a plugin that provides this server, or ask your administrator to make it available."

// addServer stores a server in a scope with Claude Code's checks, in its
// order: the name, the enterprise file, the entry, the organization's
// policy, then the scope (a name already there).
func (e *Env) addServer(name string, raw json.RawMessage, scope string) (*mcp.Entry, error) {
	if err := mcp.CheckName(name); err != nil {
		return nil, err
	}
	if reservedNames[name] {
		return nil, fmt.Errorf("Cannot add MCP server %q: this name is reserved.", name)
	}
	if err := internalType(name, raw); err != nil {
		return nil, err
	}
	st := e.store()
	if _, _, present := st.Enterprise(); present {
		return nil, errors.New(errEnterprise)
	}
	var values mcpsettings.Values
	if e.Settings != nil {
		values = e.Settings(st.Project, st.Choices().Trusted)
	}
	if values.Locked {
		return nil, errors.New(errLocked)
	}
	entry, err := mcp.ParseEntry(raw)
	if err != nil {
		return nil, fmt.Errorf("Invalid configuration: %s", mcp.EntryMessage(err))
	}
	if e.Settings != nil {
		if err := values.Policy.CheckAdd(name, entry, scope); err != nil {
			return nil, err
		}
	}
	return st.Add(name, raw, scope)
}

// shownURL is a server address as Claude Code 2.1.358 prints it after
// `mcp add` (live): without its query, then without one trailing slash.
// The address is stored whole.
func shownURL(u string) string {
	u, _, _ = strings.Cut(u, "?")
	return strings.TrimSuffix(u, "/")
}

// reservedNames are the server names Claude Code 2.1.358 keeps for its
// own servers (live: `mcp add` and `mcp add-json`, every scope and
// transport, before the configuration is read; the match is exact).
var reservedNames = map[string]bool{"claude-in-chrome": true, "computer-use": true}

// internalType refuses the server types Claude Code's configuration
// schema knows but never stores (live 2.1.358, `mcp add-json`): its
// required members are checked first, as the schema does.
func internalType(name string, raw json.RawMessage) error {
	o, err := mcp.ParseObject(raw)
	if err != nil {
		return nil
	}
	var typ string
	if t, ok := o.Get("type"); !ok || json.Unmarshal(t, &typ) != nil {
		return nil
	}
	var need []string
	why := "servers are registered by the host application at runtime, not stored in configuration"
	switch typ {
	case "sdk":
		need = []string{"name"}
	case "sse-ide", "ws-ide":
		need = []string{"url", "ideName"}
	case "claudeai-proxy":
		need = []string{"url", "id"}
		why = `is used only by claude.ai connectors — connect the service at claude.ai/customize/connectors, or add it with type "http"`
	default:
		return nil
	}
	var missing []string
	for _, k := range need {
		v, ok := o.Get(k)
		var s string
		if !ok {
			missing = append(missing, k+": expected string, received undefined")
		} else if json.Unmarshal(v, &s) != nil {
			missing = append(missing, k+": expected string, received "+mcp.JSONKind(v))
		}
	}
	switch {
	case len(missing) > 0 && typ != "sdk" && typ != "claudeai-proxy":
		// The IDE types with a member missing match no type of the schema.
		return nil
	case len(missing) > 0:
		return fmt.Errorf("Invalid configuration: %s", strings.Join(missing, ", "))
	}
	return fmt.Errorf("Cannot add MCP server %q: type %q %s", name, typ, why)
}

// looksLikeURL is Claude Code's test of a stdio command that is probably
// a server address.
func looksLikeURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "localhost") ||
		strings.HasSuffix(s, "/sse") || strings.HasSuffix(s, "/mcp")
}

func cmdAdd(_ context.Context, p parsed, e *Env) error {
	name, target, args := p.args[0], p.args[1], p.args[2:]
	if name == "" {
		// Claude Code 2.1.358 (live).
		return e.fail("Error: Missing a server name.\nUsage: sxh mcp add <name> <command> [args...]")
	}
	scope, err := mcp.ParseScope(p.value("scope"))
	if err != nil {
		return e.failX(err.Error())
	}
	transport, err := mcp.ParseTransport(p.value("transport"))
	if err != nil {
		return e.failX(err.Error())
	}
	st := e.store()
	if transport == "sse" || transport == "http" {
		label := "HTTP"
		if transport == "sse" {
			label = "SSE"
		}
		var headers mcp.Object
		if p.set["header"] {
			if headers, err = mcp.ParseHeaders(p.values["header"]); err != nil {
				return e.failX(err.Error())
			}
		}
		var port int
		if v := p.value("callback-port"); v != "" {
			n, perr := strconv.ParseFloat(v, 64)
			if perr != nil || n != float64(int(n)) || n <= 0 || n > 65535 {
				return e.fail(e.crossAlt("--callback-port must be a whole number from 1 to 65535", "Error: "))
			}
			port = int(n)
		}
		var oauth *config.MCPOAuth
		if p.value("client-id") != "" || port != 0 {
			oauth = &config.MCPOAuth{ClientID: p.value("client-id"), CallbackPort: port}
		}
		var secret string
		if p.set["client-secret"] && p.value("client-id") != "" {
			if secret, err = e.readClientSecret(); err != nil {
				return e.failX(err.Error())
			}
		}
		raw := mcp.RemoteEntry(transport, target, headers, oauth)
		if _, err := e.addServer(name, raw, scope); err != nil {
			return e.failX(err.Error())
		}
		if secret != "" {
			e.saveClientSecret(name, transport, target, p.value("client-id"), secret)
		}
		fmt.Fprintln(e.Stdout, e.ok(fmt.Sprintf("Added %s MCP server %s with URL: %s to %s config", label, name, shownURL(target), scope)))
		if headers != nil {
			// Secret headers are not echoed (Claude Code).
			fmt.Fprintf(e.Stdout, "Headers: %s\n", indentJSON(mcp.RedactObject(headers)))
		}
	} else {
		if p.set["client-id"] || p.set["client-secret"] || p.set["callback-port"] {
			fmt.Fprintln(e.Stderr, e.warning("--client-id, --client-secret, and --callback-port only work with HTTP/SSE servers and are ignored for stdio.", "Warning: "))
		}
		urlish := looksLikeURL(target)
		if !p.set["transport"] && urlish {
			fmt.Fprint(e.Stderr, "\n"+e.warning(fmt.Sprintf("The command \"%s\" looks like a URL, but is treated as a stdio server because --transport wasn't set.", target), "Warning: ")+"\n")
			fmt.Fprintf(e.Stderr, "If this is an HTTP server, use: sxh mcp add --transport http %s %s\n", name, target)
			fmt.Fprintf(e.Stderr, "If this is an SSE server, use: sxh mcp add --transport sse %s %s\n", name, target)
		}
		env := mcp.Object{}
		if p.set["env"] {
			if env, err = mcp.ParseEnvPairs(p.values["env"]); err != nil {
				return e.failX(err.Error())
			}
		}
		if _, err := e.addServer(name, mcp.StdioEntry(target, args, env), scope); err != nil {
			return e.failX(err.Error())
		}
		fmt.Fprintln(e.Stdout, e.ok(fmt.Sprintf("Added stdio MCP server %s with command: %s to %s config", name, strings.Join(append([]string{target}, args...), " "), scope)))
	}
	fmt.Fprintf(e.Stdout, "File modified: %s\n", st.DescribeFile(scope))
	return nil
}

func indentJSON(o mcp.Object) string {
	return string(o.Indented())
}

// maxStdinJSON is the limit of "add-json <name> -".
const maxStdinJSON = 1 << 20

func (e *Env) readJSONStdin() (string, error) {
	if e.getenv("SXH_SESSION_ID") != "" || e.getenv("SXHCODE") == "1" || e.getenv("CLAUDECODE") == "1" {
		return "", errors.New("Reading the JSON from stdin is refused inside an sxh session, because its permission prompt would not show the server. Run the command outside the session.")
	}
	if e.StdinTTY || e.Stdin == nil {
		return "", errors.New("There is no JSON on stdin. Pipe it in, or pass it as the argument.")
	}
	data, err := io.ReadAll(io.LimitReader(e.Stdin, maxStdinJSON+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxStdinJSON {
		return "", errors.New("The JSON on stdin is over the limit of 1 MiB.")
	}
	if strings.TrimSpace(string(data)) == "" {
		return "", errors.New("There is no JSON on stdin. Pipe it in, or pass it as the argument.")
	}
	return string(data), nil
}

func cmdAddJSON(_ context.Context, p parsed, e *Env) error {
	name, text := p.args[0], p.args[1]
	scope, err := mcp.ParseScope(p.value("scope"))
	if err != nil {
		return e.failX(err.Error())
	}
	if text == "-" {
		if text, err = e.readJSONStdin(); err != nil {
			return e.failX(err.Error())
		}
	}
	raw := json.RawMessage(strings.TrimSpace(text))
	if !json.Valid(raw) {
		raw = json.RawMessage("null")
	}
	// --client-secret applies to an HTTP or SSE entry with an
	// oauth.clientId.
	var secret, clientID, typ, url string
	if p.set["client-secret"] {
		var probe struct {
			Type  string `json:"type"`
			URL   string `json:"url"`
			OAuth *struct {
				ClientID string `json:"clientId"`
			} `json:"oauth"`
		}
		if json.Unmarshal(raw, &probe) == nil && probe.OAuth != nil && probe.URL != "" &&
			(probe.Type == "sse" || probe.Type == "http" || probe.Type == "streamable-http") {
			if secret, err = e.readClientSecret(); err != nil {
				return e.failX(err.Error())
			}
			clientID, url, typ = probe.OAuth.ClientID, probe.URL, probe.Type
			if typ != "sse" {
				typ = "http"
			}
		}
	}
	entry, err := e.addServer(name, raw, scope)
	if err != nil {
		return e.failX(err.Error())
	}
	if secret != "" {
		e.saveClientSecret(name, typ, url, clientID, secret)
	}
	e.ink(e.Stdout, e.ok(fmt.Sprintf("Added %s MCP server %s to %s config", entry.Type, name, scope)))
	return nil
}

// readClientSecret is MCP_CLIENT_SECRET, else a prompt on the terminal.
func (e *Env) readClientSecret() (string, error) {
	if v := e.getenv("MCP_CLIENT_SECRET"); v != "" {
		return v, nil
	}
	if !e.StdinTTY || e.ReadSecret == nil {
		return "", errors.New("No TTY available to prompt for client secret. Set MCP_CLIENT_SECRET env var instead.")
	}
	return e.ReadSecret("Enter OAuth client secret: ")
}

// saveClientSecret keeps the secret beside the OAuth grants.
func (e *Env) saveClientSecret(name, typ, url, clientID, secret string) {
	cfg := mcp.ServerConfig{Name: name, MCPServer: config.MCPServer{Type: typ, URL: url}}
	var err error
	if e.Tokens == nil {
		err = errors.New("no credentials store")
	} else {
		err = e.Tokens.Save(mcp.ClientSecretKey(cfg), &mcp.Token{ClientID: clientID, ClientSecret: secret, ServerURL: url})
	}
	if err != nil {
		fmt.Fprint(e.Stderr, e.warning(fmt.Sprintf("Server added, but the client secret couldn't be saved (%v). Re-run with --client-secret once secure storage is available.\n", err), "Warning: "))
	}
}
