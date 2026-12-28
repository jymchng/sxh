package mcpcli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/mcp/mcpsettings"
	"github.com/sxh-io/sxh/internal/mcp/mcptest"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/tools"
)

func TestMain(m *testing.M) {
	mcptest.MaybeServeStdio()
	os.Exit(m.Run())
}

type testEnv struct {
	*Env
	home, proj     string
	stdout, stderr *bytes.Buffer
	values         mcpsettings.Values
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	te := &testEnv{home: t.TempDir(), proj: t.TempDir(), stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
	te.Env = &Env{
		Stdin: strings.NewReader(""), Stdout: te.stdout, Stderr: te.stderr,
		Cwd: te.proj, Home: sxhhome.At(te.home), ManagedDir: filepath.Join(te.home, "managed"),
		Getenv:        func(string) (string, bool) { return "", false },
		Settings:      func(string, bool) mcpsettings.Values { return te.values },
		LocalSettings: func(p string) string { return filepath.Join(p, ".sxh", "settings.local.json") },
		Tokens:        &mcp.FileTokenStore{Path: filepath.Join(te.home, "mcp-oauth.json")},
		GOOS:          "linux",
	}
	return te
}

// run executes "sxh mcp <args>" and returns stdout, stderr and the status.
func (te *testEnv) run(args ...string) (string, string, int) {
	te.stdout.Reset()
	te.stderr.Reset()
	code := RunContext(context.Background(), args, te.Env)
	return te.stdout.String(), te.stderr.String(), code
}

func (te *testEnv) trust(t *testing.T) {
	t.Helper()
	if err := te.Home.UpdateGlobal(func(g *sxhhome.Global) error {
		g.ProjectState(te.proj).HasTrustDialogAccepted = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func stdioServer(t *testing.T) (string, []string) {
	cmd, env := mcptest.Command()
	var args []string
	for k, v := range env {
		args = append(args, "-e", k+"="+v)
	}
	return cmd, args
}

// CONF-105: "sxh mcp add" with Claude Code's outputs, files and errors.
func TestAddOutputsAndErrors(t *testing.T) {
	te := newTestEnv(t)
	global := filepath.Join(te.home, ".sxh.json")
	out, _, code := te.run("add", "srv1", "--", "echo", "hi")
	if code != 0 || out != "Added stdio MCP server srv1 with command: echo hi to local config\nFile modified: "+global+" [project: "+te.proj+"]\n" {
		t.Fatalf("%d %q", code, out)
	}
	out, _, _ = te.run("add", "-t", "http", "web", "https://example.invalid/mcp", "-H", "X-A: b")
	if out != "Added HTTP MCP server web with URL: https://example.invalid/mcp to local config\nHeaders: {\n  \"X-A\": \"b\"\n}\nFile modified: "+global+" [project: "+te.proj+"]\n" {
		t.Fatalf("%q", out)
	}
	out, _, _ = te.run("add", "-t", "sse", "-s", "user", "ev", "https://example.invalid/sse")
	if out != "Added SSE MCP server ev with URL: https://example.invalid/sse to user config\nFile modified: "+global+"\n" {
		t.Fatalf("%q", out)
	}
	out, _, _ = te.run("add", "-s", "project", "p1", "--", "echo", "proj")
	if out != "Added stdio MCP server p1 with command: echo proj to project config\nFile modified: "+filepath.Join(te.proj, ".mcp.json")+"\n" {
		t.Fatalf("%q", out)
	}
	_, errOut, _ := te.run("add", "urlish", "https://example.invalid/mcp")
	if errOut != "\nWarning: The command \"https://example.invalid/mcp\" looks like a URL, but is treated as a stdio server because --transport wasn't set.\n"+
		"If this is an HTTP server, use: sxh mcp add --transport http urlish https://example.invalid/mcp\n"+
		"If this is an SSE server, use: sxh mcp add --transport sse urlish https://example.invalid/mcp\n" {
		t.Fatalf("%q", errOut)
	}
	errs := []struct {
		args []string
		want string
	}{
		{[]string{"add", "srv1", "--", "echo"}, "MCP server srv1 already exists in local config\n"},
		{[]string{"add", "bad name", "--", "echo"}, "Invalid name bad name. Names can only contain letters, numbers, hyphens, and underscores.\n"},
		{[]string{"add", "-t", "ws", "w", "wss://x"}, "Invalid transport type: ws. Must be one of: stdio, sse, http (or streamable-http)\n"},
		{[]string{"add", "-s", "bogus", "x", "y"}, "Invalid scope: bogus. Must be one of: local, user, project, dynamic, enterprise, claudeai, managed, agent\n"},
		{[]string{"add", "-t", "http", "hb", "https://x", "-H", "nocolon"}, "Invalid header format: \"nocolon\". Expected format: \"Header-Name: value\"\n"},
		{[]string{"add", "envb", "-e", "NOEQ", "--", "node"}, "Invalid environment variable format: NOEQ, environment variables should be added as: -e KEY1=value1 -e KEY2=value2\n"},
		{[]string{"add"}, "error: missing required argument 'name'\n"},
		{[]string{"add", "onlyname"}, "error: missing required argument 'commandOrUrl'\n"},
		{[]string{"add", "nosep", "echo", "-y", "z"}, "error: unknown option '-y'\n"},
		{[]string{"add", "x", "-s"}, "error: option '-s, --scope <scope>' argument missing\n"},
		{[]string{"add", "-t", "http", "cp", "https://x", "--callback-port", "abc"}, "Error: --callback-port must be a whole number from 1 to 65535\n"},
		{[]string{"add", "-s", "project", "p1", "--", "echo"}, "MCP server p1 already exists in .mcp.json\n"},
		{[]string{"add", "-s", "dynamic", "dd", "--", "echo"}, "Cannot add MCP server to scope: dynamic\n"},
		{[]string{"list", "--scpoe"}, "error: unknown option '--scpoe'\n"},
		{[]string{"bogus"}, "error: unknown command 'bogus'\n(Did you mean logout?)\n"},
	}
	for _, c := range errs {
		_, errOut, code := te.run(c.args...)
		if code != 1 || errOut != c.want {
			t.Errorf("%v: %d %q, want %q", c.args, code, errOut, c.want)
		}
	}
	// -e is variadic: it takes the values that follow it up to "--".
	te.run("add", "multi", "-e", "A=1", "B=2", "--", "node", "x.js")
	var g struct {
		Projects map[string]struct {
			MCPServers map[string]json.RawMessage `json:"mcpServers"`
		} `json:"projects"`
	}
	data, _ := os.ReadFile(global)
	_ = json.Unmarshal(data, &g)
	if got := string(g.Projects[te.proj].MCPServers["multi"]); !strings.Contains(got, `"env":{"A":"1","B":"2"}`) && !strings.Contains(got, `"A": "1"`) {
		t.Fatalf("multi = %s", got)
	}
	_, errOut, _ = te.run("add", "cs", "--client-id", "x", "--", "echo")
	// D352-61: Claude Code 2.1.352 dropped XAA from the warning, the
	// option and the entry's oauth object.
	if errOut != "Warning: --client-id, --client-secret, and --callback-port only work with HTTP/SSE servers and are ignored for stdio.\n" {
		t.Fatalf("%q", errOut)
	}
	if _, errOut, code := te.run("add", "--xaa", "x2", "--", "echo"); code != 1 || errOut != "error: unknown option '--xaa'\n" {
		t.Fatalf("--xaa: %d %q", code, errOut)
	}
	if out, errOut, code := te.run("add-json", "xs", `{"type":"http","url":"https://example.invalid/mcp","oauth":{"clientId":"a","xaa":"no"}}`); code != 0 {
		t.Fatalf("add-json with oauth.xaa: %d %q %q", code, out, errOut)
	}
	data, _ = os.ReadFile(global)
	g.Projects = nil
	_ = json.Unmarshal(data, &g)
	if got := string(g.Projects[te.proj].MCPServers["xs"]); strings.Contains(got, "xaa") || !strings.Contains(got, "clientId") {
		t.Fatalf("xs = %s", got)
	}
}

// CONF-106: "sxh mcp add-json", including stdin and --client-secret.
func TestAddJSON(t *testing.T) {
	te := newTestEnv(t)
	out, _, code := te.run("add-json", "j1", `{"type":"http","url":"https://e.invalid/m","headers":{"K":"v"}}`)
	if code != 0 || out != "Added http MCP server j1 to local config\n" {
		t.Fatalf("%d %q", code, out)
	}
	_, errOut, code := te.run("add-json", "j2", `{"type":"http"}`)
	if code != 1 || errOut != "Invalid configuration: url: expected string, received undefined\n" {
		t.Fatalf("%d %q", code, errOut)
	}
	_, errOut, _ = te.run("add-json", "j3", "-")
	if errOut != "There is no JSON on stdin. Pipe it in, or pass it as the argument.\n" {
		t.Fatalf("%q", errOut)
	}
	te.Stdin = strings.NewReader(`{"type":"ws","url":"wss://e.invalid/w"}`)
	out, _, _ = te.run("add-json", "-s", "user", "j4", "-")
	if out != "Added ws MCP server j4 to user config\n" {
		t.Fatalf("%q", out)
	}
	te.Getenv = func(k string) (string, bool) {
		if k == "MCP_CLIENT_SECRET" {
			return "s3cret", true
		}
		return "", false
	}
	if _, _, code := te.run("add-json", "--client-secret", "oa", `{"type":"http","url":"https://o.invalid/mcp","oauth":{"clientId":"cid"}}`); code != 0 {
		t.Fatal(code)
	}
	cfg := mcp.ServerConfig{Name: "oa"}
	cfg.Type, cfg.URL = "http", "https://o.invalid/mcp"
	if tok, _ := te.Tokens.Load(mcp.ClientSecretKey(cfg)); tok == nil || tok.ClientSecret != "s3cret" || tok.ClientID != "cid" {
		t.Fatalf("client secret = %+v", tok)
	}
	out, _, _ = te.run("get", "oa")
	if !strings.Contains(out, "  OAuth: client_id configured, client_secret configured\n") {
		t.Fatalf("%q", out)
	}
	// remove forgets the credentials of a remote server.
	te.run("remove", "oa")
	if tok, _ := te.Tokens.Load(mcp.ClientSecretKey(cfg)); tok != nil {
		t.Fatal("client secret left after remove")
	}
}

// CONF-107: list and get: health checks, statuses, the untrusted
// folder rule, pending project servers, not-found messages.
func TestListAndGet(t *testing.T) {
	te := newTestEnv(t)
	cmd, envArgs := stdioServer(t)
	// -e is variadic (commander): it comes after the name, and "--" ends it.
	te.run(append(append([]string{"add", "-s", "user", "okuser"}, envArgs...), "--", cmd)...)
	te.run(append(append([]string{"add", "okloc"}, envArgs...), "--", cmd)...)
	te.run("add", "-s", "project", "p1", "--", "echo", "proj")
	te.run("add-json", "jt", `{"command":"sxh-no-such-program","timeout":500}`)
	out, _, code := te.run("list")
	want := "Checking MCP server health…\n\n" +
		"okuser: " + cmd + " - - Not checked (folder not trusted; run `sxh` here)\n" +
		"p1: echo proj - ⏸ Pending approval (run `sxh` here and approve when asked)\n" +
		"okloc: " + cmd + " - ✔ Connected\n" +
		"jt: sxh-no-such-program - ✘ Failed to connect — ENOENT: Executable not found in $PATH: \"sxh-no-such-program\"\n"
	if code != 0 || out != want {
		t.Fatalf("list:\n%s\nwant:\n%s", out, want)
	}
	te.trust(t)
	out, _, _ = te.run("get", "okuser")
	if !strings.HasPrefix(out, "okuser:\n  Scope: User config (available in all your projects)\n  Status: ✔ Connected\n  Type: stdio\n  Command: "+cmd+"\n  Environment:\n") ||
		!strings.HasSuffix(out, "\nTo remove this server, run: sxh mcp remove okuser -s user\n") {
		t.Fatalf("get:\n%s", out)
	}
	out, _, _ = te.run("get", "jt")
	if !strings.Contains(out, "  Timeout: 500ms (ignored: below 1000ms minimum)\n") || strings.Contains(out, "Environment") {
		t.Fatalf("get jt:\n%s", out)
	}
	out, _, _ = te.run("get", "p1")
	if out != "p1:\n  Scope: Project config (shared via .mcp.json)\n  Status: ⏸ Pending approval (run `sxh` here and approve when asked)\n  Type: stdio\n  Command: echo\n  Args: proj\n\nTo remove this server, run: sxh mcp remove p1 -s project\n" {
		t.Fatalf("get p1:\n%q", out)
	}
	_, errOut, code := te.run("get", "nope")
	if code != 1 || errOut != "No MCP server named \"nope\". Configured servers: jt, okloc, okuser (.mcp.json servers are awaiting approval — run `sxh` in this directory to review them.)\n" {
		t.Fatalf("%q", errOut)
	}
	_, errOut, _ = te.run("get", "okloo")
	if errOut != "No MCP server named \"okloo\". Did you mean \"okloc\"? Run `sxh mcp list` to see all. (.mcp.json servers are awaiting approval — run `sxh` in this directory to review them.)\n" {
		t.Fatalf("%q", errOut)
	}
	// An approval in the settings connects it; a switch-off shows it.
	te.values.Enabled = []string{"p1"}
	out, _, _ = te.run("get", "p1")
	if !strings.Contains(out, "Status: ✘ Failed to connect") {
		t.Fatalf("approved p1:\n%s", out)
	}
	if err := te.store().SetServerOff("okloc", true); err != nil {
		t.Fatal(err)
	}
	out, _, _ = te.run("get", "okloc")
	if !strings.Contains(out, "Status: ⊘ Disabled for this project (re-enable via /mcp)") {
		t.Fatalf("disabled okloc:\n%s", out)
	}
	te.values.Disabled = []string{"p1"}
	te.values.Enabled = nil
	out, _, _ = te.run("get", "p1")
	if !strings.Contains(out, "Status: ✘ Rejected (see disabledMcpjsonServers in settings)") {
		t.Fatalf("rejected p1:\n%s", out)
	}
	empty := newTestEnv(t)
	out, _, _ = empty.run("list")
	if out != "No MCP servers configured. Use `sxh mcp add` to add a server.\n" {
		t.Fatalf("%q", out)
	}
	_, errOut, _ = empty.run("get", "a")
	if errOut != "No MCP server named \"a\". Run `sxh mcp add` to add one.\n" {
		t.Fatalf("%q", errOut)
	}
}

// CONF-108: remove from one scope, from every scope that has the name,
// and the ambiguous case.
func TestRemove(t *testing.T) {
	te := newTestEnv(t)
	global := filepath.Join(te.home, ".sxh.json")
	te.run("add", "srv1", "--", "echo", "hi")
	te.run("add", "-s", "user", "srv1", "--", "echo", "user")
	_, errOut, code := te.run("remove", "srv1")
	want := "MCP server \"srv1\" exists in multiple scopes:\n" +
		"  - Local config (private to you in this project) (" + global + " [project: " + te.proj + "])\n" +
		"  - User config (available in all your projects) (" + global + ")\n\n" +
		"To remove from a specific scope, use:\n  sxh mcp remove srv1 -s local\n  sxh mcp remove srv1 -s user\n"
	if code != 1 || errOut != want {
		t.Fatalf("%q", errOut)
	}
	out, _, _ := te.run("remove", "srv1", "-s", "user")
	if out != "Removed MCP server srv1 from user config\nFile modified: "+global+"\n" {
		t.Fatalf("%q", out)
	}
	out, _, _ = te.run("remove", "srv1")
	if out != "Removed MCP server \"srv1\" from local config\nFile modified: "+global+" [project: "+te.proj+"]\n" {
		t.Fatalf("%q", out)
	}
	_, errOut, _ = te.run("remove", "zzz")
	if errOut != "No MCP server named \"zzz\". Run `sxh mcp add` to add one.\n" {
		t.Fatalf("%q", errOut)
	}
	_, errOut, _ = te.run("remove", "zzz", "-s", "local")
	if errOut != "No MCP server named \"zzz\" in local scope\n" {
		t.Fatalf("%q", errOut)
	}
}

// CONF-109: reset-project-choices clears the approvals of the global
// file and of the local settings file.
func TestResetProjectChoices(t *testing.T) {
	te := newTestEnv(t)
	te.run("add", "-s", "project", "p1", "--", "echo")
	if err := te.store().SetProjectChoice("p1", true, true, false); err != nil {
		t.Fatal(err)
	}
	local := te.LocalSettings(te.proj)
	_ = os.MkdirAll(filepath.Dir(local), 0o755)
	_ = os.WriteFile(local, []byte(`{"model":"x","enabledMcpjsonServers":["p1"],"enableAllProjectMcpServers":true}`), 0o644)
	out, _, code := te.run("reset-project-choices")
	if code != 0 || out != "Project-scoped (.mcp.json) server approvals and rejections stored for this project have been reset.\nYou will be prompted for approval next time you start sxh.\n" {
		t.Fatalf("%d %q", code, out)
	}
	if c := te.store().Choices(); len(c.Enabled) != 0 || c.EnableAll {
		t.Fatalf("global choices left: %+v", c)
	}
	data, _ := os.ReadFile(local)
	if strings.Contains(string(data), "Mcp") || !strings.Contains(string(data), `"model"`) {
		t.Fatalf("local settings = %s", data)
	}
	// Still approved by another settings file.
	te.values.EnableAll = true
	out, _, _ = te.run("reset-project-choices")
	if !strings.Contains(out, "1 server (p1) is still approved by other settings and will connect automatically without prompting.") {
		t.Fatalf("%q", out)
	}
}

// CONF-103: the organization's policy and managed-mcp.json refuse an
// addition with Claude Code's messages.
func TestAddPolicyAndEnterprise(t *testing.T) {
	te := newTestEnv(t)
	te.values.Policy = mcp.Policy{Denied: []mcp.PolicyEntry{{ServerName: "bad"}}}
	_, errOut, code := te.run("add", "bad", "--", "echo")
	if code != 1 || errOut != "Cannot add MCP server \"bad\": server is explicitly blocked by enterprise policy\n" {
		t.Fatalf("%q", errOut)
	}
	_ = os.MkdirAll(te.ManagedDir, 0o755)
	_ = os.WriteFile(filepath.Join(te.ManagedDir, "managed-mcp.json"), []byte(`{"mcpServers":{"corp":{"type":"http","url":"https://corp.invalid/mcp"}}}`), 0o644)
	_, errOut, _ = te.run("add", "x", "--", "echo")
	if errOut != "Cannot add MCP server: enterprise MCP configuration is active and has exclusive control over MCP servers\n" {
		t.Fatalf("%q", errOut)
	}
	_, errOut, _ = te.run("remove", "corp")
	if errOut != "MCP server \"corp\" is provided by your organization (Enterprise config (managed by your organization)) and cannot be removed locally.\n" {
		t.Fatalf("%q", errOut)
	}
	out, _, _ := te.run("get", "corp")
	if !strings.Contains(out, "  Scope: Enterprise config (managed by your organization)\n") || !strings.Contains(out, "To remove this server, edit "+filepath.Join(te.ManagedDir, "managed-mcp.json")) {
		t.Fatalf("%s", out)
	}
}

// CONF-110: login and logout of a remote server (OAuth with PKCE, the
// redirect to the loopback listener), and Claude Code's refusals.
func TestLoginLogout(t *testing.T) {
	as := mcptest.NewOAuth(mcptest.NewServer().HTTPHandler())
	hs := httptest.NewServer(as)
	defer hs.Close()
	as.Base = hs.URL
	te := newTestEnv(t)
	te.run("add", "-t", "http", "remote", hs.URL+"/mcp")
	te.run("add", "st", "--", "echo")
	_, errOut, code := te.run("login", "st")
	if code != 1 || errOut != "\"st\" doesn't support OAuth login — it's only available for HTTP and SSE servers.\n" {
		t.Fatalf("%q", errOut)
	}
	_, errOut, _ = te.run("logout", "st")
	if errOut != "\"st\" doesn't use OAuth — there are no stored credentials to clear.\n" {
		t.Fatalf("%q", errOut)
	}
	// Without a terminal the sign-in cannot wait for a pasted URL.
	out, errOut, code := te.run("login", "--no-browser", "remote")
	if code != 1 || out != "" ||
		!strings.HasSuffix(errOut, "this isn't an interactive terminal. Re-run in one — e.g. `ssh -t` — and paste the redirect URL when prompted.\n") {
		t.Fatalf("%d %q %q", code, out, errOut)
	}
	// The "browser" follows the authorization URL to the loopback.
	pr, pw := io.Pipe()
	defer pw.Close()
	te.Stdin, te.StdinTTY = pr, true
	te.OpenBrowser = func(u string) error {
		go func() {
			if resp, err := http.Get(u); err == nil {
				resp.Body.Close()
			}
		}()
		return nil
	}
	out, errOut, code = te.run("login", "remote")
	if code != 0 || !strings.HasSuffix(out, "Authenticated with \"remote\". Its tools are now available in sxh.\n") {
		t.Fatalf("%d %q %q", code, out, errOut)
	}
	// D354-67: a login without a terminal does not sign the user out.
	te.StdinTTY = false
	if _, _, code = te.run("login", "remote"); code != 1 {
		t.Fatalf("login without a terminal: exit %d", code)
	}
	out, _, _ = te.run("get", "remote")
	if !strings.Contains(out, "Status: ✔ Connected") {
		t.Fatalf("after login:\n%s", out)
	}
	out, _, code = te.run("logout", "remote")
	if code != 0 || out != "Signed out of \"remote\". Run `sxh mcp login remote` to authenticate again.\n" {
		t.Fatalf("%q", out)
	}
	out, _, _ = te.run("get", "remote")
	if !strings.Contains(out, "Status: ! Needs authentication") {
		t.Fatalf("after logout:\n%s", out)
	}
}

// CONF-111: help texts and the commander rules.
func TestHelpAndParser(t *testing.T) {
	te := newTestEnv(t)
	out, _, code := te.run("--help")
	if code != 0 || out != helpMCP {
		t.Fatal("mcp --help")
	}
	_, errOut, code := te.run()
	if code != 1 || errOut != helpMCP {
		t.Fatal("mcp without a command prints its help on stderr, status 1")
	}
	out, _, _ = te.run("help", "add")
	if out != helpAdd {
		t.Fatal("help add")
	}
	out, _, _ = te.run("remove", "--help")
	if out != helpRemove {
		t.Fatal("remove --help")
	}
	out, _, _ = te.run("list", "extra")
	if out != "No MCP servers configured. Use `sxh mcp add` to add a server.\n" {
		t.Fatalf("extra arguments are accepted: %q", out)
	}
	_, errOut, _ = te.run("add", "x", "y", "--trasport", "http")
	if errOut != "error: unknown option '--trasport'\n(Did you mean --transport?)\n" {
		t.Fatalf("%q", errOut)
	}
	out, _, _ = te.run("add", "--scope=user", "eq", "--", "echo")
	if !strings.Contains(out, "to user config") {
		t.Fatalf("%q", out)
	}
	_, errOut, _ = te.run("add-from-claude-desktop")
	if errOut != "Unsupported platform - Claude Desktop integration only works on macOS and WSL.\n" {
		t.Fatalf("%q", errOut)
	}
}

type echoTool struct{}

func (echoTool) Definition() tools.Definition {
	return tools.Definition{Name: "echo", Description: "Echo", InputSchema: json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}}}`)}
}

func (echoTool) Execute(_ context.Context, in json.RawMessage) (tools.Result, error) {
	var a struct{ Text string }
	_ = json.Unmarshal(in, &a)
	return tools.Result{Output: "echo: " + a.Text}, nil
}

// CONF-112: "sxh mcp serve" answers initialize, tools/list and
// tools/call over newline-delimited JSON-RPC.
func TestServe(t *testing.T) {
	reg := tools.NewRegistry()
	_ = reg.Register(echoTool{})
	in := strings.NewReader(strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"echo","arguments":{"text":"hi"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"nope"}`,
	}, "\n") + "\n")
	var out bytes.Buffer
	if err := serveRegistry(context.Background(), reg, in, &out, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var m struct {
			ID     json.RawMessage
			Result json.RawMessage
			Error  json.RawMessage
		}
		_ = json.Unmarshal([]byte(line), &m)
		got[string(m.ID)] = string(m.Result) + string(m.Error)
	}
	if !strings.Contains(got["1"], `"protocolVersion":"2025-06-18"`) || !strings.Contains(got["1"], `"listChanged":true`) || !strings.Contains(got["1"], `"name":"sxh"`) {
		t.Fatalf("initialize = %s", got["1"])
	}
	if !strings.Contains(got["2"], `"name":"echo"`) || !strings.Contains(got["2"], `"inputSchema"`) {
		t.Fatalf("tools/list = %s", got["2"])
	}
	if got["3"] != `{"content":[{"text":"echo: hi","type":"text"}]}` {
		t.Fatalf("tools/call = %s", got["3"])
	}
	if !strings.Contains(got["4"], "-32601") {
		t.Fatalf("unknown method = %s", got["4"])
	}
}

// O-04/O-05 (Claude Code 2.1.349, live 2.1.351): "mcp list --json" prints
// one object per server; "list [options]" in the mcp help; a tools/list
// error is "! Connected · tools fetch failed — <message>".
func TestListJSON(t *testing.T) {
	te := newTestEnv(t)
	cmd, envArgs := stdioServer(t)
	te.run(append(append([]string{"add", "okloc"}, envArgs...), "--", cmd)...)
	te.run(append(append([]string{"add", "tf", "-e", mcptest.ToolsErrorEnv + "=nope"}, envArgs...), "--", cmd)...)
	te.run("add", "-s", "project", "p1", "--", "echo", "proj")
	te.run("add", "-t", "http", "h", "http://127.0.0.1:9/mcp")
	out, _, code := te.run("list", "--json")
	want := `{"name":"p1","type":"stdio","state":"pending-approval"}` + "\n" +
		`{"name":"okloc","type":"stdio","state":"connected"}` + "\n" +
		`{"name":"tf","type":"stdio","state":"tools-failed"}` + "\n" +
		`{"name":"h","type":"http","displayUrl":"http://127.0.0.1:9/mcp","state":"failed"}` + "\n"
	if code != 0 || out != want {
		t.Fatalf("list --json:\n%s\nwant:\n%s", out, want)
	}
	out, _, _ = te.run("list")
	if !strings.Contains(out, "tf: "+cmd+" - ! Connected · tools fetch failed — nope\n") {
		t.Fatalf("list:\n%s", out)
	}
	if out, _, _ := newTestEnv(t).run("list", "--json"); out != "" {
		t.Fatalf("no servers: %q", out)
	}
	if out, _, _ := te.run("--help"); !strings.Contains(out, "\n  list [options]                        List configured MCP servers.") {
		t.Fatalf("help:\n%s", out)
	}
	if out, _, _ := te.run("list", "--help"); strings.Contains(out, "--json") {
		t.Fatalf("list help shows --json:\n%s", out)
	}
}
