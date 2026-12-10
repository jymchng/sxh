package mcpcli

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/mcp"
)

var sgrRE = regexp.MustCompile("\x1b\\[[0-9;?]*[A-Za-z]|\x1b\\]8;;[^\x1b]*\x1b\\\\")

func plainText(s string) string { return sgrRE.ReplaceAllString(s, "") }

// CONF-116: chalk's colour level from the environment.
func TestColorLevel(t *testing.T) {
	cases := []struct {
		env  map[string]string
		tty  bool
		want int
	}{
		{map[string]string{"TERM": "xterm-256color"}, false, 0},
		{map[string]string{"TERM": "xterm-256color"}, true, 2},
		{map[string]string{"TERM": "xterm"}, true, 1},
		{map[string]string{"TERM": "dumb"}, true, 0},
		{map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor"}, true, 3},
		{map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor", "TMUX": "x"}, true, 2},
		{map[string]string{"TERM": "xterm-kitty"}, true, 3},
		{map[string]string{"TERM": "xterm-256color", "NO_COLOR": "1"}, true, 0},
		{map[string]string{"TERM": "xterm-256color", "NO_COLOR": "1", "FORCE_COLOR": "2"}, true, 2},
		{map[string]string{"FORCE_COLOR": "0", "TERM": "xterm-256color"}, true, 0},
		{map[string]string{"FORCE_COLOR": "false", "TERM": "xterm-256color"}, true, 0},
		{map[string]string{"FORCE_COLOR": "", "TERM": "dumb"}, false, 1},
		{map[string]string{"FORCE_COLOR": "3"}, false, 3},
		{map[string]string{"CI": "1", "GITHUB_ACTIONS": "true"}, true, 3},
		{map[string]string{}, true, 0},
	}
	for _, c := range cases {
		got := ColorLevel(func(k string) (string, bool) { v, ok := c.env[k]; return v, ok }, c.tty)
		if got != c.want {
			t.Errorf("ColorLevel(%v, tty=%v) = %d, want %d", c.env, c.tty, got, c.want)
		}
	}
	if rgbToAnsi256(colSuccess) != 114 || rgbToAnsi256(colInactive) != 246 || rgbToAnsi256(colWarning) != 220 || rgbToAnsi256(colError) != 211 || rgbToAnsi256(colSuggestion) != 153 {
		t.Fatal("256-colour conversion")
	}
}

// CONF-116: Ink's wrapping (wrap-ansi, hard) at the terminal's width.
func TestWrapText(t *testing.T) {
	if got := wrapText("aaa bbb ccc", 7); got != "aaa bbb\nccc" {
		t.Fatalf("%q", got)
	}
	if got := wrapText("abcdefghij", 4); got != "abcd\nefgh\nij" {
		t.Fatalf("%q", got)
	}
	if got := wrapText("\x1b[31mred word\x1b[39m", 3); plainText(got) != "red\nwo\nrd" {
		t.Fatalf("%q", got)
	}
}

func ttyEnv(t *testing.T, level int) *testEnv {
	te := newTestEnv(t)
	te.Term = Terminal{StdoutTTY: true, StderrTTY: true, Columns: 200, ColorLevel: level}
	return te
}

// CONF-116: symbols, red errors and the replaced health line in a
// terminal; none of them when the output is not a terminal.
func TestTerminalOutput(t *testing.T) {
	te := ttyEnv(t, 1)
	out, _, code := te.run("add", "srv1", "--", "echo", "hi")
	if code != 0 || !strings.HasPrefix(out, "✔ Added stdio MCP server srv1 with command: echo hi to local config\n") {
		t.Fatalf("add: %q", out)
	}
	_, errOut, code := te.run("add", "srv1", "--", "echo", "hi")
	if code != 1 || errOut != "\x1b[31m✘ MCP server srv1 already exists in local config\x1b[39m\n" {
		t.Fatalf("duplicate: %d %q", code, errOut)
	}
	_, errOut, _ = te.run("get", "nope")
	if !strings.HasPrefix(errOut, "\x1b[31m✘ No MCP server named \"nope\"") {
		t.Fatalf("get: %q", errOut)
	}
	out, _, _ = te.run("list")
	if !strings.HasPrefix(out, "Checking MCP server health…\n\n\n\r\x1b[3A\x1b[Jsrv1: echo hi - ") {
		t.Fatalf("list: %q", out)
	}
	out, _, _ = te.run("remove", "srv1")
	if !strings.HasPrefix(out, "✔ Removed MCP server \"srv1\" from local config\nFile modified: ") {
		t.Fatalf("remove: %q", out)
	}
	// Screen reader mode keeps the words.
	te.Term.ScreenReader = true
	_, errOut, _ = te.run("add", "-t", "http", "cp", "https://e.invalid/m", "--callback-port", "abc")
	if plainText(errOut) != "Error: --callback-port must be a whole number from 1 to 65535\n" {
		t.Fatalf("screen reader: %q", errOut)
	}
	// Standard error not a terminal: no symbols, still red.
	te.Term = Terminal{StdoutTTY: true, Columns: 80, ColorLevel: 1}
	_, errOut, _ = te.run("get", "nope")
	if !strings.HasPrefix(errOut, "\x1b[31mNo MCP server named") {
		t.Fatalf("no symbols: %q", errOut)
	}
}

// CONF-116: the "MCP config diagnostics" block of "mcp list".
func TestListDiagnostics(t *testing.T) {
	te := newTestEnv(t)
	if err := os.WriteFile(filepath.Join(te.proj, ".mcp.json"), []byte(`{"mcpServers":`), 0o644); err != nil {
		t.Fatal(err)
	}
	out, _, _ := te.run("list")
	want := "No MCP servers configured. Use `sxh mcp add` to add a server.\n\nMCP config diagnostics ✘\n\n" +
		"For help configuring MCP servers, see: https://code.claude.com/docs/en/mcp\n\n" +
		"[Has errors] Project config (shared via .mcp.json)\nLocation: " + mcp.ProjectFilePath(te.proj) + "\n" +
		" └ [Error] MCP config is not a valid JSON (line 1, column 15)\n\n"
	if out != want {
		t.Fatalf("got %q\nwant %q", out, want)
	}
	if err := os.WriteFile(filepath.Join(te.proj, ".mcp.json"), []byte(`{"mcpServers":{"srv1":{"command":"echo","args":["p"]},"bad":{"type":"http"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	te.run("add", "srv1", "--", "echo", "hi")
	out, _, _ = te.run("list")
	for _, s := range []string{
		"MCP config diagnostics ⚠\n",
		"[Has warnings] Project config (shared via .mcp.json)\n",
		" └ [Warning] [bad] mcpServers.bad: Skipped — invalid MCP server config for \"bad\": url: expected string, received undefined\n",
		"[Conflicting scopes]\n├ Server \"srv1\" is defined in multiple scopes with different endpoints: project (echo p), local (echo hi). OAuth tokens are stored per endpoint, so authenticating in one context will not carry over.\n" +
			"└ Keep the correct endpoint and remove the others: `sxh mcp remove srv1 -s project` or `sxh mcp remove srv1 -s local`\n\n",
	} {
		if !strings.Contains(out, s) {
			t.Fatalf("missing %q in\n%s", s, out)
		}
	}
	if line, col := mcp.Position([]byte("\n {\n \"a\": x}"), 10); line != 3 || col != 7 {
		t.Fatalf("Position: %d %d", line, col)
	}
}

// pipeKeys feeds key presses to the dialog one by one.
func pipeKeys(t *testing.T, keys ...string) io.Reader {
	r, w := io.Pipe()
	go func() {
		for _, k := range keys {
			time.Sleep(80 * time.Millisecond)
			if _, err := w.Write([]byte(k)); err != nil {
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
		w.Close()
	}()
	t.Cleanup(func() { w.Close() })
	return r
}

// CONF-116: add-from-claude-desktop's multi-select dialog.
func TestDesktopPicker(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, "Library", "Application Support", "Claude")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	desk := `{"mcpServers":{"alpha":{"command":"echo","args":["a"]},"beta":{"command":"echo","args":["b"]},"srv1":{"command":"echo","args":["dup"]}}}`
	if err := os.WriteFile(filepath.Join(dir, desktopFile), []byte(desk), 0o644); err != nil {
		t.Fatal(err)
	}
	te := ttyEnv(t, 2)
	te.GOOS = "darwin"
	te.run("add", "srv1", "--", "echo", "hi")

	// ↓ Space (beta off), ↓ Enter (srv1 on), End Enter: import.
	te.StdinTTY = true
	te.Stdin = pipeKeys(t, "\x1b[B", " ", "j", "\r", "\x1b[F", "\r")
	out, _, code := te.run("add-from-claude-desktop")
	plain := plainText(out)
	for _, s := range []string{
		"  Import MCP servers from Claude Desktop\n  Found 3 MCP servers in Claude Desktop.\n\n",
		"  ⚠ Some of these names are taken. If selected, those servers get a number added to the name.\n\n  Which servers do you want to import?\n\n",
		"  ❯ ✔ alpha\n    ✔ beta\n    ◯ srv1   already exists\n      Import selected\n\n  ↑/↓ to navigate · space to toggle · enter to select · esc to cancel",
		"    ✔ alpha\n    ◯ beta\n    ✔ srv1   already exists\n  ❯   Import selected\n\n  Importing…\n",
		"\nImported 2 MCP servers to local config.\n",
	} {
		if !strings.Contains(plain, s) {
			t.Fatalf("code %d, missing %q in\n%s", code, s, plain)
		}
	}
	if !strings.Contains(out, "\x1b[38;5;114m✔\x1b[39m") || !strings.Contains(out, "\x1b[38;5;153m❯\x1b[39m") {
		t.Fatalf("colours: %q", out)
	}
	list, _, _ := te.run("get", "srv1_1")
	if !strings.Contains(list, "Args: dup") {
		t.Fatalf("renamed server: %q", list)
	}

	// Esc cancels.
	te.Stdin = pipeKeys(t, "\x1b")
	out, _, code = te.run("add-from-claude-desktop", "-s", "user")
	if code != 0 || !strings.HasSuffix(out, "\nNo servers were imported.\n") {
		t.Fatalf("esc: %d %q", code, out)
	}
	// Ctrl+D twice cancels; the first press shows the hint.
	te.Stdin = pipeKeys(t, "\x04", "\x04")
	out, _, _ = te.run("add-from-claude-desktop", "-s", "user")
	if !strings.Contains(plainText(out), "  Press Ctrl-D again to cancel") || !strings.HasSuffix(out, "\nNo servers were imported.\n") {
		t.Fatalf("ctrl-d: %q", out)
	}
	// Ctrl+C twice leaves without a word.
	te.Stdin = pipeKeys(t, "\x03", "\x03")
	out, _, code = te.run("add-from-claude-desktop", "-s", "user")
	if code != 0 || strings.Contains(out, "imported") || strings.Contains(out, "Imported") {
		t.Fatalf("ctrl-c: %d %q", code, out)
	}
	// Not a terminal: the default selection (names not taken).
	te.StdinTTY = false
	te.Term = Terminal{}
	out, _, _ = te.run("add-from-claude-desktop", "-s", "user")
	if !strings.HasSuffix(out, "\nImported 1 MCP server to user config.\n") {
		t.Fatalf("non-tty: %q", out)
	}
}

// CONF-117: with strictPluginOnlyCustomization locking MCP, "mcp add"
// refuses, the user, project and local servers are left out (their
// warnings too; errors still show), and "mcp remove" still edits the
// files, as in Claude Code.
func TestStrictPluginOnlyCustomization(t *testing.T) {
	te := newTestEnv(t)
	te.trust(t)
	te.run("add", "-s", "user", "usr", "--", "echo", "u")
	if err := os.WriteFile(filepath.Join(te.proj, ".mcp.json"), []byte(`{"mcpServers":{"proj":{"command":"echo"},"bad":{"type":"http"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	te.values.Locked = true
	const refused = "Cannot add MCP server: your organization's managed settings allow only MCP servers that plugins provide. Install a plugin that provides this server, or ask your administrator to make it available.\n"
	for _, args := range [][]string{{"add", "x", "--", "echo"}, {"add", "-s", "user", "x", "--", "echo"}, {"add-json", "x", `{"command":"echo"}`}} {
		if _, errOut, code := te.run(args...); code != 1 || errOut != refused {
			t.Fatalf("%v: %d %q", args, code, errOut)
		}
	}
	if out, _, _ := te.run("list"); out != "No MCP servers configured. Use `sxh mcp add` to add a server.\n" {
		t.Fatalf("list: %q", out)
	}
	if _, errOut, code := te.run("get", "usr"); code != 1 || errOut != "No MCP server named \"usr\". Run `sxh mcp add` to add one.\n" {
		t.Fatalf("get: %d %q", code, errOut)
	}
	if err := os.WriteFile(filepath.Join(te.proj, ".mcp.json"), []byte(`{"mcpServers":`), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, _, _ := te.run("list"); !strings.Contains(out, "[Error] MCP config is not a valid JSON (line 1, column 15)") {
		t.Fatalf("list errors: %q", out)
	}
	if out, _, code := te.run("remove", "usr"); code != 0 || !strings.HasPrefix(out, "Removed MCP server \"usr\" from user config") {
		t.Fatalf("remove: %d %q", code, out)
	}
}

// A server the managed policy refuses is listed as Claude Code lists
// it, and never started.
func TestListBlockedByPolicy(t *testing.T) {
	te := newTestEnv(t)
	te.run("add", "locked", "--", "definitely-not-a-command-xyz")
	te.values.Policy.Denied = []mcp.PolicyEntry{{ServerName: "locked"}}
	out, _, _ := te.run("list")
	if !strings.Contains(out, "locked: definitely-not-a-command-xyz  - ✘ Blocked by enterprise managed policy") &&
		!strings.Contains(out, "locked: definitely-not-a-command-xyz - ✘ Blocked by enterprise managed policy") {
		t.Fatalf("list = %q", out)
	}
}
