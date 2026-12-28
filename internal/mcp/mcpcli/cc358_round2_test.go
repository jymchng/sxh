package mcpcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Second round against Claude Code 2.1.358 (OWN-122), each text seen
// live (docs/cc-parity/captures/cc-2.1.358/extensions-cli).

func TestAdd358Texts(t *testing.T) {
	te := newTestEnv(t)
	// No arguments: one space before "to", not two.
	out, _, code := te.run("add", "noargs", "--", "/bin/true")
	if code != 0 || !strings.HasPrefix(out, "Added stdio MCP server noargs with command: /bin/true to local config\n") {
		t.Fatalf("%d %q", code, out)
	}
	// The address is shown without its query and one trailing slash.
	for in, want := range map[string]string{
		"http://127.0.0.1:9/":     "http://127.0.0.1:9",
		"http://127.0.0.1:9/a//":  "http://127.0.0.1:9/a/",
		"http://127.0.0.1:9/?q=1": "http://127.0.0.1:9",
	} {
		name := "u" + strings.Repeat("x", len(in))
		out, _, _ = te.run("add", "-t", "http", name, in)
		if !strings.HasPrefix(out, "Added HTTP MCP server "+name+" with URL: "+want+" to local config\n") {
			t.Errorf("%s: %q", in, out)
		}
		if got, _, _ := te.run("get", name); !strings.Contains(got, "  URL: "+in+"\n") {
			t.Errorf("stored address of %s: %q", in, got)
		}
	}
	errs := []struct {
		args []string
		want string
	}{
		{[]string{"add", "", "/bin/true"}, "Error: Missing a server name.\nUsage: sxh mcp add <name> <command> [args...]\n"},
		{[]string{"add", "claude-in-chrome", "/bin/true"}, "Cannot add MCP server \"claude-in-chrome\": this name is reserved.\n"},
		{[]string{"add", "-s", "user", "-t", "http", "computer-use", "http://x/"}, "Cannot add MCP server \"computer-use\": this name is reserved.\n"},
		{[]string{"add-json", "computer-use", "{bad"}, "Cannot add MCP server \"computer-use\": this name is reserved.\n"},
		{[]string{"add-json", "a", `{"type":"sdk","name":"x"}`}, "Cannot add MCP server \"a\": type \"sdk\" servers are registered by the host application at runtime, not stored in configuration\n"},
		{[]string{"add-json", "a", `{"type":"sdk"}`}, "Invalid configuration: name: expected string, received undefined\n"},
		{[]string{"add-json", "a", `{"type":"sdk","name":5}`}, "Invalid configuration: name: expected string, received number\n"},
		{[]string{"add-json", "a", `{"type":"sse-ide","url":"http://x/","ideName":"x"}`}, "Cannot add MCP server \"a\": type \"sse-ide\" servers are registered by the host application at runtime, not stored in configuration\n"},
		{[]string{"add-json", "a", `{"type":"ws-ide","url":"ws://x/","ideName":"x"}`}, "Cannot add MCP server \"a\": type \"ws-ide\" servers are registered by the host application at runtime, not stored in configuration\n"},
		{[]string{"add-json", "a", `{"type":"ws-ide","url":"ws://x/"}`}, "Invalid configuration: unknown \"type\". Use \"stdio\", \"sse\", \"http\" (or \"streamable-http\") or \"ws\".\n"},
		{[]string{"add-json", "a", `{"type":"claudeai-proxy","url":"http://x/","id":"x"}`}, "Cannot add MCP server \"a\": type \"claudeai-proxy\" is used only by claude.ai connectors — connect the service at claude.ai/customize/connectors, or add it with type \"http\"\n"},
		{[]string{"add-json", "a", `{"type":"claudeai-proxy"}`}, "Invalid configuration: url: expected string, received undefined, id: expected string, received undefined\n"},
	}
	for _, c := range errs {
		_, errOut, code := te.run(c.args...)
		if code != 1 || errOut != c.want {
			t.Errorf("%v: %d %q, want %q", c.args, code, errOut, c.want)
		}
	}
	// Names that only resemble the reserved ones are free.
	if _, errOut, code := te.run("add", "Claude-In-Chrome", "/bin/true"); code != 0 {
		t.Errorf("Claude-In-Chrome: %d %q", code, errOut)
	}
}

func TestGetAndList358Texts(t *testing.T) {
	te := newTestEnv(t)
	te.trust(t)
	te.run("add", "noargs", "--", "/nonexistent/server")
	te.run("add-json", "envempty", `{"command":"/nonexistent/server","args":[],"env":{}}`)
	te.run("add", "withenv", "-e", "A=1", "--", "/nonexistent/server", "x")
	te.run("add", "-t", "http", "nourl", "notaurl")
	te.run("add", "-t", "sse", "ftp", "ftp://x/")
	for _, name := range []string{"noargs", "envempty"} {
		out, _, _ := te.run("get", name)
		if strings.Contains(out, "Args:") || strings.Contains(out, "Environment:") || !strings.Contains(out, "  Command: /nonexistent/server\n\nTo remove") {
			t.Errorf("get %s: %q", name, out)
		}
	}
	if out, _, _ := te.run("get", "withenv"); !strings.Contains(out, "  Args: x\n  Environment:\n    A=1\n") {
		t.Errorf("get withenv: %q", out)
	}
	if out, _, _ := te.run("get", "nourl"); !strings.Contains(out, "  Issue: 'url' is not a valid URL. Update the server's config and reconnect.\n") {
		t.Errorf("get nourl: %q", out)
	}
	out, _, _ := te.run("list")
	for _, want := range []string{
		"noargs: /nonexistent/server - ✘ Failed to connect",
		"envempty: /nonexistent/server - ✘ Failed to connect",
		"withenv: /nonexistent/server x - ✘ Failed to connect",
		"nourl: notaurl (HTTP) - ✘ Failed to connect — 'url' is not a valid URL. Update the server's config and reconnect.\n",
		"ftp: ftp://x/ (SSE) - ✘ Failed to connect — Stopped an MCP request because its address is not http or https. Check the server's address in your settings, or ask the server's owner to fix the addresses it gives.\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("list lacks %q:\n%s", want, out)
		}
	}
}

func TestPendingAndDocument358Texts(t *testing.T) {
	te := newTestEnv(t)
	te.trust(t)
	file := filepath.Join(te.proj, ".mcp.json")
	if err := os.WriteFile(file, []byte(`{"mcpServers":{"p1":{"command":"/bin/true"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, _, _ := te.run("get", "p1"); !strings.Contains(out, "  Status: ⏸ Pending approval (run `sxh` here and approve when asked)\n  Type: stdio\n  Command: /bin/true\n\n") {
		t.Errorf("get p1: %q", out)
	}
	for doc, want := range map[string]string{
		`"x"`:            " └ [Error] Invalid input: expected object, received string\n",
		`5`:              " └ [Error] Invalid input: expected object, received number\n",
		`[]`:             " └ [Error] Invalid input: expected object, received array\n",
		`null`:           " └ [Error] MCP config is not a valid JSON\n",
		`{"servers":{}}`: " └ [Error] mcpServers: Missing \"mcpServers\" — found \"servers\" instead. sxh reads MCP servers from the \"mcpServers\" key.\n",
	} {
		if err := os.WriteFile(file, []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, errOut, _ := te.run("list"); !strings.Contains(out+errOut, want) {
			t.Errorf("%s: want %q in:\n%s%s", doc, want, out, errOut)
		}
	}
}
