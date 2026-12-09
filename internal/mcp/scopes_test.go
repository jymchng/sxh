package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/sxhhome"
)

// CONF-101: entries are validated and stored with Claude Code's schema
// (captured from "claude mcp add-json" 2.1.337).
func TestEntrySchemaAsClaudeCode(t *testing.T) {
	cases := []struct{ in, written string }{
		{`{"env":{"B":"1"},"command":"x","timeout":5000,"foo":1}`, `{"command":"x","args":[],"env":{"B":"1"},"timeout":5000}`},
		{`{"url":"https://x.invalid/","type":"streamable-http","headers":{},"oauth":{"clientId":"c"},"bar":2}`, `{"type":"http","url":"https://x.invalid/","headers":{},"oauth":{"clientId":"c"}}`},
		{`{"type":"stdio","command":"x","cwd":"/tmp","disabled":true}`, `{"type":"stdio","command":"x","args":[]}`},
		{`{"type":"http","url":"https://x.invalid","headersHelper":"echo"}`, `{"type":"http","url":"https://x.invalid","headersHelper":"echo"}`},
		{`{"type":"sse","url":"https://x.invalid","oauth":{"callbackPort":99999}}`, `{"type":"sse","url":"https://x.invalid","oauth":{"callbackPort":99999}}`},
		{`{"type":"ws","url":"wss://x.invalid","oauth":{"clientId":"x"}}`, `{"type":"ws","url":"wss://x.invalid"}`},
		{`{"type":"http","url":"not a url"}`, `{"type":"http","url":"not a url"}`},
		{`{"type":"http","url":"https://a","request_timeout_ms":900000}`, `{"type":"http","url":"https://a","timeout":300000}`},
		{`{"type":"http","url":"https://a","alwaysLoad":true,"orgMaxPermission":"allow"}`, `{"type":"http","url":"https://a","alwaysLoad":true}`},
	}
	for _, c := range cases {
		e, err := ParseEntry(json.RawMessage(c.in))
		if err != nil {
			t.Fatalf("%s: %v", c.in, err)
		}
		got, _ := e.Written.MarshalJSON()
		if string(got) != c.written {
			t.Errorf("%s\n got  %s\n want %s", c.in, got, c.written)
		}
	}
	bad := map[string]string{
		`{"type":"http"}`:                      "url: expected string, received undefined",
		`notjson`:                              "not a JSON object. Check its quotes, commas and braces.",
		`{"type":"foo","url":"x"}`:             `unknown "type". Use "stdio", "sse", "http" (or "streamable-http") or "ws".`,
		`{"url":"https://x.invalid"}`:          `it has a "url" but no "type". Add "type": "http" (or "sse" / "ws").`,
		`{"mcpServers":{"a":{"command":"x"}}}`: `leave out the "mcpServers" wrapper and the server name. Pass only the settings inside them.`,
		`{}`:                                   `it needs a "command" for a local server, or a "type" and a "url" for a remote one.`,
		`{"command":""}`:                       "command: Command cannot be empty",
		`{"command":"x","args":"a"}`:           "args: expected array, received string",
		`{"command":"x","env":{"A":1}}`:        "env.A: expected string, received number",
		`{"command":"x","timeout":-1}`:         "timeout: Too small: expected number to be >0",
		`{"command":"x","timeout":1.5}`:        "timeout: Invalid input: expected int, received number",
		`{"type":"http","url":"https://a","oauth":{"authServerMetadataUrl":"http://a/x"}}`: "oauth.authServerMetadataUrl: authServerMetadataUrl must use https://",
	}
	for in, want := range bad {
		_, err := ParseEntry(json.RawMessage(in))
		if err == nil || EntryMessage(err) != want {
			t.Errorf("%s: %v, want %q", in, err, want)
		}
	}
}

// CONF-104: ${VAR} and ${VAR:-default} expansion; an unset variable
// without a default stays as written and is reported.
func TestExpandAsClaudeCode(t *testing.T) {
	env := map[string]string{"SET": "v", "EMPTY": ""}
	get := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	out, missing := ExpandString("a=${SET} b=${EMPTY:-d} c=${UNSET:-dflt} d=${NOPE}", get)
	if out != "a=v b= c=dflt d=${NOPE}" || strings.Join(missing, ",") != "NOPE" {
		t.Fatalf("%q %v", out, missing)
	}
	if MaskString("Bearer ${TOKEN:-secret}") != "Bearer ${TOKEN}" {
		t.Fatal("a default must not be shown")
	}
}

// CONF-100: the local scope is keyed by the canonical git root (the
// main checkout of a linked worktree), else the directory.
func TestProjectKeyGitRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git", "worktrees", "wt"), 0o755); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "a", "b")
	_ = os.MkdirAll(sub, 0o755)
	if got := ProjectKey(sub); got != root {
		t.Fatalf("subdirectory key = %s, want %s", got, root)
	}
	wt := filepath.Join(t.TempDir(), "wt")
	_ = os.MkdirAll(wt, 0o755)
	_ = os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+filepath.Join(root, ".git", "worktrees", "wt")+"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, ".git", "worktrees", "wt", "commondir"), []byte("../..\n"), 0o644)
	if got := ProjectKey(wt); got != root {
		t.Fatalf("worktree key = %s, want %s", got, root)
	}
	plain := t.TempDir()
	if got := ProjectKey(plain); got != plain {
		t.Fatalf("plain key = %s", got)
	}
}

// CONF-100: local and user servers live in ~/.sxh.json, project servers
// in .mcp.json, with Claude Code's messages for duplicates and misses.
func TestStoreScopes(t *testing.T) {
	home, proj := t.TempDir(), t.TempDir()
	st := &Store{Home: sxhhome.At(home), Project: proj}
	for _, scope := range []string{ScopeLocal, ScopeUser, ScopeProject} {
		if _, err := st.Add("s", StdioEntry("echo", []string{"hi"}, nil), scope); err != nil {
			t.Fatal(scope, err)
		}
	}
	if _, err := st.Add("s", StdioEntry("echo", nil, nil), ScopeLocal); err == nil || err.Error() != "MCP server s already exists in local config" {
		t.Fatal(err)
	}
	if _, err := st.Add("s", StdioEntry("echo", nil, nil), ScopeProject); err == nil || err.Error() != "MCP server s already exists in .mcp.json" {
		t.Fatal(err)
	}
	if _, err := st.Add("d", StdioEntry("echo", nil, nil), ScopeDynamic); err == nil || err.Error() != "Cannot add MCP server to scope: dynamic" {
		t.Fatal(err)
	}
	var g map[string]any
	data, _ := os.ReadFile(filepath.Join(home, ".sxh.json"))
	_ = json.Unmarshal(data, &g)
	if _, ok := g["mcpServers"].(map[string]any)["s"]; !ok {
		t.Fatalf("user scope: %s", data)
	}
	if _, ok := g["projects"].(map[string]any)[proj].(map[string]any)["mcpServers"].(map[string]any)["s"]; !ok {
		t.Fatalf("local scope: %s", data)
	}
	pj, _ := os.ReadFile(filepath.Join(proj, ".mcp.json"))
	if string(pj) != "{\n  \"mcpServers\": {\n    \"s\": {\n      \"type\": \"stdio\",\n      \"command\": \"echo\",\n      \"args\": [\n        \"hi\"\n      ],\n      \"env\": {}\n    }\n  }\n}" {
		t.Fatalf(".mcp.json = %s", pj)
	}
	if err := st.Remove("x", ScopeLocal); err == nil || err.Error() != `No MCP server named "x" in local scope` {
		t.Fatal(err)
	}
	if err := st.Remove("x", ScopeProject); err == nil || err.Error() != `No MCP server named "x" in .mcp.json` {
		t.Fatal(err)
	}
	if err := st.Remove("s", ScopeUser); err != nil || st.Has(ScopeUser, "s") {
		t.Fatal(err)
	}
	if got := st.DescribeFile(ScopeLocal); got != filepath.Join(home, ".sxh.json")+" [project: "+proj+"]" {
		t.Fatal(got)
	}
}

func defs(t *testing.T, scope string, doc string) []Definition {
	t.Helper()
	d, diags := ParseConfigDocument([]byte(doc), scope, scope)
	if len(diags) > 0 {
		t.Fatalf("%v", diags)
	}
	return d
}

// CONF-102: precedence and name collisions as Claude Code (local >
// project > user > plugin, managed and dynamic over them; the first
// definition keeps its place); the project scope needs approval; a
// stronger scope hides a pending or rejected project server;
// managed-mcp.json has exclusive control; --strict-mcp-config keeps only
// the dynamic servers.
func TestResolvePrecedence(t *testing.T) {
	user := defs(t, ScopeUser, `{"mcpServers":{"a":{"command":"user-a"},"b":{"command":"user-b"}}}`)
	proj := defs(t, ScopeProject, `{"mcpServers":{"b":{"command":"proj-b"},"p":{"command":"proj-p"},"q":{"command":"proj-q"}}}`)
	local := defs(t, ScopeLocal, `{"mcpServers":{"a":{"command":"local-a"}}}`)
	dyn := defs(t, ScopeDynamic, `{"mcpServers":{"d":{"command":"dyn-d"}}}`)
	approval := func(n string) string {
		switch n {
		case "b":
			return Approved
		case "q":
			return Rejected
		}
		return Pending
	}
	res := Resolve(Inputs{User: user, Project: proj, Local: local, Dynamic: dyn, Approval: approval})
	var got []string
	for _, s := range res.Servers {
		got = append(got, s.Name+"="+s.Command+":"+s.Scope+":"+s.State)
	}
	want := "a=local-a:local:,b=proj-b:project:,p=proj-p:project:pending,q=proj-q:project:rejected,d=dyn-d:dynamic:"
	if strings.Join(got, ",") != want {
		t.Fatalf("got  %s\nwant %s", strings.Join(got, ","), want)
	}
	ent := defs(t, ScopeEnterprise, `{"mcpServers":{"e":{"command":"ent"}}}`)
	res = Resolve(Inputs{User: user, Local: local, Dynamic: dyn, Enterprise: ent, EnterprisePresent: true})
	if len(res.Servers) != 1 || res.Servers[0].Name != "e" {
		t.Fatalf("enterprise = %+v", res.Servers)
	}
	res = Resolve(Inputs{User: user, Local: local, Dynamic: dyn, Strict: true})
	if len(res.Servers) != 1 || res.Servers[0].Name != "d" {
		t.Fatalf("strict = %+v", res.Servers)
	}
	if err := CheckDynamic(true, true, 0); err == nil || err.Error() != "You cannot use --strict-mcp-config when an enterprise MCP config is present" {
		t.Fatal(err)
	}
	if err := CheckDynamic(true, false, 1); err == nil || err.Error() != "You cannot dynamically configure MCP servers when an enterprise MCP config is present" {
		t.Fatal(err)
	}
}

// CONF-103: allowedMcpServers / deniedMcpServers: the deny list wins;
// an allow list matches by command, URL pattern or name; the
// organization's own servers need no allow entry.
func TestPolicy(t *testing.T) {
	stdio := ServerConfig{Name: "s", Scope: ScopeUser}
	stdio.Command, stdio.Args = "npx", []string{"srv"}
	remote := ServerConfig{Name: "r", Scope: ScopeUser}
	remote.URL, remote.Type = "https://mcp.example.com/x", "http"
	p := Policy{Denied: []PolicyEntry{{ServerName: "bad"}}, AllowedSet: true, Allowed: []PolicyEntry{
		{ServerCommand: []string{"npx", "srv"}}, {ServerURL: "https://*.example.com/*"}}}
	if !p.Allows("s", stdio) || !p.Allows("r", remote) {
		t.Fatal("allow list")
	}
	other := stdio
	other.Args = []string{"other"}
	if p.Allows("s", other) {
		t.Fatal("command not on the allow list")
	}
	if p.Allows("bad", stdio) {
		t.Fatal("deny list must win")
	}
	managed := remote
	managed.Scope, managed.URL = ScopeManaged, "https://elsewhere.test/"
	if !p.Allows("m", managed) {
		t.Fatal("managed servers need no allow entry")
	}
	e, _ := ParseEntry(StdioEntry("x", nil, nil))
	if err := p.CheckAdd("bad", e, ScopeLocal); err == nil || err.Error() != `Cannot add MCP server "bad": server is explicitly blocked by enterprise policy` {
		t.Fatal(err)
	}
	if err := p.CheckAdd("y", e, ScopeLocal); err == nil || err.Error() != `Cannot add MCP server "y": not allowed by enterprise policy` {
		t.Fatal(err)
	}
}

// CONF-113: headersHelper: run through the shell with the server's name
// and URL; its headers replace the static ones; refused in a workspace
// without persisted trust.
func TestHeadersHelper(t *testing.T) {
	cfg := ServerConfig{Name: "h"}
	cfg.URL, cfg.Type = "https://h.invalid/mcp", "http"
	cfg.Headers = map[string]string{"A": "static", "B": "kept"}
	cfg.HeadersHelper = `printf '{"A":"%s","C":"%s"}' "$CLAUDE_CODE_MCP_SERVER_NAME" "$SXH_MCP_SERVER_URL"`
	got, err := withHelperHeaders(context.Background(), cfg)
	if err != nil || got["A"] != "h" || got["B"] != "kept" || got["C"] != cfg.URL {
		t.Fatalf("%v %v", got, err)
	}
	cfg.HeadersHelper = "echo nope"
	if _, err := withHelperHeaders(context.Background(), cfg); err == nil || !strings.Contains(err.Error(), "not a JSON object") {
		t.Fatal(err)
	}
	cfg.HeadersHelperRefused = "no trust"
	if _, err := withHelperHeaders(context.Background(), cfg); err == nil || err.Error() != "headersHelper not run: no trust" {
		t.Fatal(err)
	}
}

// A plugin server with the endpoint of a configured server, or of an
// earlier plugin server, is left out (Claude Code 2.1.339, captured).
func TestResolveDropsDuplicatePluginEndpoints(t *testing.T) {
	user := defs(t, ScopeUser, `{"mcpServers":{"mine":{"type":"http","url":"https://example.com/mcp"},"tool":{"command":"srv","args":["--x"]}}}`)
	plugin := []ServerConfig{
		{Name: "plugin_kit_remote", Scope: ScopePlugin, Plugin: "kit", URL: "https://example.com/mcp/", Type: "http"},
		{Name: "plugin_kit_local", Scope: ScopePlugin, Plugin: "kit", Command: "srv", Args: []string{"--x"}},
		{Name: "plugin_kit_other", Scope: ScopePlugin, Plugin: "kit", Command: "srv", Args: []string{"--y"}},
		{Name: "plugin_two_other", Scope: ScopePlugin, Plugin: "two", Command: "srv", Args: []string{"--y"}},
	}
	res := Resolve(Inputs{User: user, Plugin: plugin})
	var got []string
	for _, s := range res.Servers {
		got = append(got, s.Name)
	}
	if strings.Join(got, ",") != "plugin_kit_other,mine,tool" {
		t.Fatalf("servers = %v", got)
	}
	if strings.Join(res.Duplicates, ",") != "plugin_kit_remote = mine,plugin_kit_local = tool,plugin_two_other = plugin_kit_other" {
		t.Fatalf("duplicates = %v", res.Duplicates)
	}
}
