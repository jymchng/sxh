package cmdline

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func testRoot() *Command {
	number := func(v string) error {
		if v == "" || strings.Trim(v, "0123456789.") != "" {
			return errors.New("must be a number")
		}
		return nil
	}
	return &Command{
		Name: "claude", AnyArgs: true,
		Args: []Arg{{Name: "[prompt]", Desc: "Your prompt"}},
		Options: []*Option{
			{Flags: "--add-dir <directories...>"},
			{Flags: "--allowedTools, --allowed-tools <tools...>"},
			{Flags: "--bg, --background"},
			{Flags: "-c, --continue"},
			{Flags: "-d, --debug [filter]"},
			{Flags: "--model <model>"},
			{Flags: "-n, --name <name>"},
			{Flags: "--output-format <format>", Choices: []string{"text", "json", "stream-json"}},
			{Flags: "-p, --print"},
			{Flags: "-r, --resume [value]"},
			{Flags: "--max-turns <turns>", Hidden: true, Check: number},
			{Flags: "--tmux", EqOnly: true, Accept: []string{"classic"}},
			{Flags: "-v, --version", Immediate: true},
			{Flags: "--verbose"},
			{Flags: "-w, --worktree [name]"},
		},
		Commands: []*Command{
			{Name: "doctor", Summary: "Check"},
			{Name: "setup-token", StrictArgs: true},
			{Name: "stop", Aliases: []string{"kill"}, Args: []Arg{{Name: "<id>"}}},
			{Name: "mcp", HelpCommand: true, Commands: []*Command{
				{Name: "get", Args: []Arg{{Name: "<name>"}}},
				{Name: "list"},
				{Name: "login", Args: []Arg{{Name: "<name>"}}},
				{Name: "logout", Args: []Arg{{Name: "<name>"}}},
				{Name: "add", Args: []Arg{{Name: "<name>"}, {Name: "<commandOrUrl>"}, {Name: "[args...]"}},
					Options: []*Option{{Flags: "-e, --env <env...>"}, {Flags: "-s, --scope <scope>"}}},
			}},
		},
	}
}

// CONF-40: the accepted forms of options, as commander parses them.
func TestParseForms(t *testing.T) {
	type want struct {
		cmd    string
		args   []string
		has    []string
		values map[string][]string
		help   bool
	}
	cases := []struct {
		name string
		argv []string
		want want
	}{
		{"prompt only", []string{"fix the bug"}, want{cmd: "claude", args: []string{"fix the bug"}}},
		{"long with value", []string{"--model", "opus", "hi"}, want{cmd: "claude", args: []string{"hi"}, values: map[string][]string{"model": {"opus"}}}},
		{"long equals", []string{"--model=p/m", "hi"}, want{cmd: "claude", args: []string{"hi"}, values: map[string][]string{"model": {"p/m"}}}},
		{"required value may look like an option", []string{"--model", "--x"}, want{cmd: "claude", values: map[string][]string{"model": {"--x"}}}},
		{"short flags combined", []string{"-pc", "hi"}, want{cmd: "claude", args: []string{"hi"}, has: []string{"print", "continue"}}},
		{"short with attached value", []string{"-nscratch"}, want{cmd: "claude", values: map[string][]string{"name": {"scratch"}}}},
		{"short with value", []string{"-n", "scratch", "-p", "hi"}, want{cmd: "claude", args: []string{"hi"}, has: []string{"print"}, values: map[string][]string{"name": {"scratch"}}}},
		{"optional value given", []string{"-r", "abc"}, want{cmd: "claude", values: map[string][]string{"resume": {"abc"}}}},
		{"optional value left out before an option", []string{"-r", "-p", "hi"}, want{cmd: "claude", args: []string{"hi"}, has: []string{"resume", "print"}}},
		{"optional value left out at the end", []string{"--debug"}, want{cmd: "claude", has: []string{"debug"}}},
		{"optional equals", []string{"--debug=hooks,mcp"}, want{cmd: "claude", values: map[string][]string{"debug": {"hooks,mcp"}}}},
		{"optional value in a short combination stays a flag", []string{"-dp", "hi"}, want{cmd: "claude", args: []string{"hi"}, has: []string{"debug", "print"}}},
		{"variadic", []string{"--add-dir", "a", "b", "--model", "m", "hi"}, want{cmd: "claude", args: []string{"hi"}, values: map[string][]string{"add-dir": {"a", "b"}, "model": {"m"}}}},
		{"variadic repeated", []string{"--add-dir", "a", "--add-dir", "b"}, want{cmd: "claude", values: map[string][]string{"add-dir": {"a", "b"}}}},
		{"variadic ended by --", []string{"--add-dir", "a", "--", "b"}, want{cmd: "claude", args: []string{"b"}, values: map[string][]string{"add-dir": {"a"}}}},
		{"both spellings", []string{"--allowedTools", "Bash(git *) Edit", "--allowed-tools", "Read"}, want{cmd: "claude", values: map[string][]string{"allowed-tools": {"Bash(git *) Edit", "Read"}}}},
		{"two long names", []string{"--bg", "hi"}, want{cmd: "claude", args: []string{"hi"}, has: []string{"background"}}},
		{"second long name", []string{"--background"}, want{cmd: "claude", has: []string{"background"}}},
		{"equals-only value", []string{"--tmux=classic", "-w"}, want{cmd: "claude", has: []string{"worktree"}, values: map[string][]string{"tmux": {"classic"}}}},
		{"version ends the parsing", []string{"--bogus", "--version", "--other"}, want{cmd: "claude", has: []string{"version"}}},
		{"version in a short group", []string{"-pv", "--bogus"}, want{cmd: "claude", has: []string{"print", "version"}}},
		{"extra operands are kept", []string{"stop", "a", "b"}, want{cmd: "stop", args: []string{"a", "b"}}},
		{"equals-only flag alone takes nothing", []string{"--tmux", "hi"}, want{cmd: "claude", args: []string{"hi"}, has: []string{"tmux"}}},
		{"options after the prompt", []string{"hi", "--verbose"}, want{cmd: "claude", args: []string{"hi"}, has: []string{"verbose"}}},
		{"double dash", []string{"--", "--model", "doctor"}, want{cmd: "claude", args: []string{"--model", "doctor"}}},
		{"subcommand", []string{"doctor"}, want{cmd: "doctor"}},
		{"subcommand after root options", []string{"--verbose", "mcp", "list"}, want{cmd: "list"}},
		{"alias", []string{"kill", "abc"}, want{cmd: "stop", args: []string{"abc"}}},
		{"second operand is no command", []string{"hi", "doctor"}, want{cmd: "claude", args: []string{"hi", "doctor"}}},
		{"an unknown word is the prompt", []string{"config", "list"}, want{cmd: "claude", args: []string{"config", "list"}}},
		{"help", []string{"--help"}, want{cmd: "claude", help: true}},
		{"help after a word is the root's", []string{"config", "--help"}, want{cmd: "claude", args: []string{"config"}, help: true}},
		{"help before a command is the root's", []string{"-h", "mcp"}, want{cmd: "claude", args: []string{"mcp"}, help: true}},
		{"help of a subcommand", []string{"mcp", "add", "-h"}, want{cmd: "add", help: true}},
		{"help command", []string{"mcp", "help", "add"}, want{cmd: "add", help: true}},
		{"help command alone", []string{"mcp", "help"}, want{cmd: "mcp", help: true}},
		{"subcommand variadic and passthrough", []string{"mcp", "add", "-e", "A=1", "B=2", "--", "srv", "node", "--flag"}, want{cmd: "add", args: []string{"srv", "node", "--flag"}, values: map[string][]string{"env": {"A=1", "B=2"}}}},
		{"help beats a missing argument", []string{"mcp", "get", "--help"}, want{cmd: "get", help: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := testRoot().Parse(tc.argv)
			if err != nil {
				t.Fatalf("Parse(%q): %v", tc.argv, err)
			}
			if p.Command.Name != tc.want.cmd {
				t.Errorf("command = %q, want %q", p.Command.Name, tc.want.cmd)
			}
			if !reflect.DeepEqual(p.Args, tc.want.args) && len(p.Args)+len(tc.want.args) > 0 {
				t.Errorf("args = %q, want %q", p.Args, tc.want.args)
			}
			if p.Help != tc.want.help {
				t.Errorf("help = %v, want %v", p.Help, tc.want.help)
			}
			for _, k := range tc.want.has {
				if !p.Has(k) {
					t.Errorf("option %s not set", k)
				}
			}
			for k, v := range tc.want.values {
				if !p.Has(k) || !reflect.DeepEqual(p.Strings(k), v) {
					t.Errorf("%s = %q (set %v), want %q", k, p.Strings(k), p.Has(k), v)
				}
				if p.String(k) != v[len(v)-1] {
					t.Errorf("String(%s) = %q, want %q", k, p.String(k), v[len(v)-1])
				}
			}
		})
	}
}

// CONF-41: commander's error texts (Claude Code 2.1.337, study 1.4 and
// 2.1).
func TestParseErrors(t *testing.T) {
	cases := []struct {
		argv []string
		want string
	}{
		{[]string{"--bogus"}, "error: unknown option '--bogus'"},
		{[]string{"-p", "--bogus=1", "hi"}, "error: unknown option '--bogus=1'"},
		{[]string{"--modle", "x", "-p", "hi"}, "error: unknown option '--modle'\n(Did you mean --model?)"},
		{[]string{"-x"}, "error: unknown option '-x'"},
		{[]string{"-p", "--model"}, "error: option '--model <model>' argument missing"},
		{[]string{"--output-format", "bogus"}, "error: option '--output-format <format>' argument 'bogus' is invalid. Allowed choices are text, json, stream-json."},
		{[]string{"--output-format=bogus"}, "error: option '--output-format <format>' argument 'bogus' is invalid. Allowed choices are text, json, stream-json."},
		{[]string{"--max-turns", "abc"}, "error: option '--max-turns <turns>' argument 'abc' is invalid. must be a number"},
		{[]string{"mcp", "bogus"}, "error: unknown command 'bogus'\n(Did you mean logout?)"},
		{[]string{"mcp", "get"}, "error: missing required argument 'name'"},
		// Claude Code 2.1.339 refuses extra operands only where
		// commander is told to (setup-token, agents, purge,
		// accept-program); doctor and stop take them.
		{[]string{"setup-token", "extra"}, "error: too many arguments for 'setup-token'. Expected 0 arguments but got 1."},
		{[]string{"--worktree", "--tmux=foo", "hi"}, "error: unknown option '--tmux=foo'"},
		{[]string{"doctor", "--json"}, "error: unknown option '--json'"},
	}
	for _, tc := range cases {
		_, err := testRoot().Parse(tc.argv)
		var ce *Error
		if !errors.As(err, &ce) {
			t.Errorf("Parse(%q) = %v, want an *Error", tc.argv, err)
			continue
		}
		if ce.Error() != tc.want {
			t.Errorf("Parse(%q)\n got %q\nwant %q", tc.argv, ce.Error(), tc.want)
		}
	}
}

func TestGivenOrderAndParent(t *testing.T) {
	p, err := testRoot().Parse([]string{"--verbose", "-p", "mcp", "add", "-s", "user", "n", "cmd"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Command.Path() != "claude mcp add" {
		t.Errorf("path = %q", p.Command.Path())
	}
	if p.String("scope") != "user" {
		t.Errorf("scope = %q", p.String("scope"))
	}
	root := p.Parent.Parent
	if got := root.Given(); !reflect.DeepEqual(got, []string{"verbose", "print"}) {
		t.Errorf("root options = %q", got)
	}
}

// CONF-42: the help layout is commander's as Claude Code configures it.
// The expected pages are Claude Code 2.1.337's own (study 1.2), so the
// test checks the layout engine against the real output.
func TestHelpLayoutMatchesClaudeCode(t *testing.T) {
	scope := &Option{Flags: "-s, --scope <scope>", Desc: `Configuration scope (local, user, or project) (default: "local")`}
	mcp := &Command{Name: "mcp", Summary: "Configure and manage MCP servers", HelpCommand: true, Commands: []*Command{
		{Name: "add", Summary: "Add an MCP server", Options: []*Option{scope}, Args: []Arg{{Name: "<name>"}, {Name: "<commandOrUrl>"}, {Name: "[args...]"}}},
		{Name: "add-from-claude-desktop", Summary: "Import MCP servers from Claude Desktop (Mac and WSL only)", Options: []*Option{scope}},
		{Name: "add-json", Summary: "Add an MCP server (stdio, SSE, HTTP, or WebSocket) with a JSON string, or - to read it from stdin", Options: []*Option{scope}, Args: []Arg{{Name: "<name>"}, {Name: "<json>"}}},
		{Name: "get", Summary: "Get details about an MCP server.", Args: []Arg{{Name: "<name>"}}},
		{Name: "list", Summary: "List configured MCP servers."},
		{Name: "remove", Summary: "Remove an MCP server", Args: []Arg{{Name: "<name>"}},
			Options: []*Option{{Flags: "-s, --scope <scope>", Desc: "Configuration scope (local, user, or project); if not set, removes it from whichever scope has it"}}},
		{Name: "serve", Summary: "Start the Claude Code MCP server", Options: []*Option{
			{Flags: "-d, --debug", Desc: "Enable debug mode"}, {Flags: "--verbose", Desc: "Override the verbose setting"}}},
	}}
	root := &Command{Name: "claude", Commands: []*Command{mcp,
		{Name: "auth", Commands: []*Command{{Name: "status", Summary: "Show authentication status", Options: []*Option{
			{Flags: "--json", Desc: "Output as JSON (default)"}, {Flags: "--text", Desc: "Output as plain text"}}}}},
		{Name: "plugin", Aliases: []string{"plugins"}, Commands: []*Command{
			{Name: "test", Usage: "[dir]", Summary: "Run a mod's tests", Args: []Arg{{Name: "[dir]", Desc: "The mod's folder (default: the current folder)"}},
				After: "Runs every test."},
			{Name: "init", Aliases: []string{"new"}, Summary: "Scaffold a new plugin", Args: []Arg{{Name: "<name>"}},
				Options: []*Option{{Flags: "-f, --force", Desc: "Overwrite an existing .claude-plugin/ at the target"}}},
		}},
		{Name: "attach", Text: "Usage: claude attach <id|name>\n\n  Open the background session in this terminal.\n"},
	}}
	if _, err := root.Parse(nil); err != nil {
		t.Fatal(err)
	}
	pages := map[*Command]string{
		mcp: `Usage: claude mcp [options] [command]

Configure and manage MCP servers

Options:
  -h, --help                            Display help for command

Commands:
  add [options] <name> <commandOrUrl> [args...]
      Add an MCP server
  add-from-claude-desktop [options]     Import MCP servers from Claude Desktop
                                        (Mac and WSL only)
  add-json [options] <name> <json>      Add an MCP server (stdio, SSE, HTTP, or
                                        WebSocket) with a JSON string, or - to
                                        read it from stdin
  get <name>                            Get details about an MCP server.
  help [command]                        display help for command
  list                                  List configured MCP servers.
  remove [options] <name>               Remove an MCP server
  serve [options]                       Start the Claude Code MCP server
`,
		mcp.Find("remove"): `Usage: claude mcp remove [options] <name>

Remove an MCP server

Options:
  -h, --help           Display help for command
  -s, --scope <scope>  Configuration scope (local, user, or project); if not
                       set, removes it from whichever scope has it
`,
		mcp.Find("serve"): `Usage: claude mcp serve [options]

Start the Claude Code MCP server

Options:
  -d, --debug  Enable debug mode
  -h, --help   Display help for command
  --verbose    Override the verbose setting
`,
		root.Find("auth").Find("status"): `Usage: claude auth status [options]

Show authentication status

Options:
  -h, --help  Display help for command
  --json      Output as JSON (default)
  --text      Output as plain text
`,
		root.Find("plugin").Find("test"): `Usage: claude plugin test [dir]

Run a mod's tests

Arguments:
  dir         The mod's folder (default: the current folder)

Options:
  -h, --help  Display help for command

Runs every test.
`,
		root.Find("plugin").Find("init"): `Usage: claude plugin init|new [options] <name>

Scaffold a new plugin

Options:
  -f, --force  Overwrite an existing .claude-plugin/ at the target
  -h, --help   Display help for command
`,
		root.Find("attach"): "Usage: claude attach <id|name>\n\n  Open the background session in this terminal.\n",
	}
	for cmd, want := range pages {
		if got := cmd.Help(0); got != want {
			t.Errorf("help of %s:\n--- got\n%s--- want\n%s", cmd.Path(), got, want)
		}
	}
}

func TestHelpWideTermAndChoices(t *testing.T) {
	c := &Command{Name: "claude", Summary: "Claude Code - starts an interactive session by default, use -p/--print for non-interactive output",
		Args: []Arg{{Name: "[prompt]", Desc: "Your prompt"}}, AnyArgs: true,
		Options: []*Option{
			{Flags: "--allowedTools, --allowed-tools <tools...>", Desc: `Comma or space-separated list of tool names to allow (e.g. "Bash(git *) Edit")`},
			{Flags: "--allow-dangerously-skip-permissions", Desc: "Enable bypassing all permission checks as an option, without it being enabled by default. Recommended only for sandboxes with no internet access."},
			{Flags: "--input-format <format>", Desc: `Input format (only works with --print): "text" (default), or "stream-json" (realtime streaming input)`, Choices: []string{"text", "stream-json"}},
			{Flags: "--permission-prompts <target>", Desc: "Who answers", Choices: []string{"host", "none"}, Extra: `default: "host"`},
			{Flags: "-c, --continue", Desc: "Continue the most recent conversation in the current directory"},
			{Flags: "--secret", Hidden: true},
		},
		Commands: []*Command{{Name: "update", Aliases: []string{"upgrade"}, Summary: "Check for updates"}},
	}
	want := `Usage: claude [options] [command] [prompt]

Claude Code - starts an interactive session by default, use -p/--print for
non-interactive output

Arguments:
  prompt                                Your prompt

Options:
  --allow-dangerously-skip-permissions  Enable bypassing all permission checks
                                        as an option, without it being enabled
                                        by default. Recommended only for
                                        sandboxes with no internet access.
  --allowedTools, --allowed-tools <tools...>
      Comma or space-separated list of tool names to allow (e.g. "Bash(git *)
      Edit")
  -c, --continue                        Continue the most recent conversation in
                                        the current directory
  -h, --help                            Display help for command
  --input-format <format>               Input format (only works with --print):
                                        "text" (default), or "stream-json"
                                        (realtime streaming input) (choices:
                                        "text", "stream-json")
  --permission-prompts <target>         Who answers (choices: "host", "none",
                                        default: "host")

Commands:
  update|upgrade                        Check for updates
`
	if got := c.Help(0); got != want {
		t.Errorf("--- got\n%s--- want\n%s", got, want)
	}
}

// CONF-43: as commander, "--" ends the options but its first operand
// still selects a command, which then takes the rest as operands; the
// options given before a command are read with WithParent.
func TestDoubleDashSelectsCommandAndWithParent(t *testing.T) {
	sub := &Command{Name: "doctor", AnyArgs: true}
	root := &Command{Name: "x", AnyArgs: true, Options: []*Option{{Flags: "-n, --name <name>"}, {Flags: "-c, --continue"}},
		Commands: []*Command{sub, {Name: "agents", Options: []*Option{{Flags: "--json"}, {Flags: "-n, --name <name>"}}}}}
	p, err := root.Parse([]string{"--", "doctor", "--help"})
	if err != nil || p.Command != sub || p.Help || len(p.Args) != 1 || p.Args[0] != "--help" {
		t.Fatalf("-- doctor --help: %+v %v", p, err)
	}
	p, err = root.Parse([]string{"--", "not", "a", "command"})
	if err != nil || p.Command != root || strings.Join(p.Args, " ") != "not a command" {
		t.Fatalf("-- prompt: %+v %v", p, err)
	}
	p, err = root.Parse([]string{"-c", "-n", "a", "agents", "--json", "-n", "b"})
	if err != nil || p.Command.Name != "agents" {
		t.Fatalf("agents: %+v %v", p, err)
	}
	m := p.WithParent()
	if !m.Has("continue") || !m.Has("json") || m.String("name") != "b" || p.Has("continue") {
		t.Fatalf("WithParent: %+v", m)
	}
}

// commander checks the required options before the unknown ones
// (Claude Code 2.1.358: `claude gateway --bogus` says that --config is
// missing, `claude gateway --bogus --config x` that --bogus is unknown).
func TestRequiredOptionBeforeUnknown(t *testing.T) {
	root := &Command{Name: "sxh", Commands: []*Command{{
		Name:    "gateway",
		Options: []*Option{{Flags: "--check <checks...>"}, {Flags: "--config <path>", Required: true}},
		Run:     func(*Parsed) int { return 0 },
	}}}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"gateway"}, "error: required option '--config <path>' not specified"},
		{[]string{"gateway", "--bogus"}, "error: required option '--config <path>' not specified"},
		{[]string{"gateway", "--check", "config", "--bogus"}, "error: required option '--config <path>' not specified"},
		{[]string{"gateway", "--bogus", "--config", "x"}, "error: unknown option '--bogus'"},
		{[]string{"gateway", "--config"}, "error: option '--config <path>' argument missing"},
		{[]string{"gateway", "--config", "x"}, ""},
	} {
		_, err := root.Parse(c.args)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%v: %q, want %q", c.args, got, c.want)
		}
	}
	// A help page is not refused for it.
	if p, err := root.Parse([]string{"gateway", "--help"}); err != nil || !p.Help {
		t.Fatalf("help: %v", err)
	}
}

// Uses keeps every option as written, in order: sxh's exit line repeats
// the launch flags from it (Claude Code 2.1.358: `claude --model=sonnet
// --resume <id>`, `claude -d api --resume <id>`).
func TestUsesAsWritten(t *testing.T) {
	p, err := testRoot().Parse([]string{"--model", "a", "hello there", "--model=b", "-d", "api", "--allowedTools", "Read", "Write", "--verbose", "-cp", "--tmux=classic", "-nx"})
	if err != nil {
		t.Fatal(err)
	}
	want := []Use{
		{"model", []string{"--model", "a"}},
		{"model", []string{"--model=b"}},
		{"debug", []string{"-d", "api"}},
		{"allowed-tools", []string{"--allowedTools", "Read", "Write"}},
		{"verbose", []string{"--verbose"}},
		{"continue", []string{"-c"}},
		{"print", []string{"-p"}},
		{"tmux", []string{"--tmux=classic"}},
		{"name", []string{"-nx"}},
	}
	if got := p.Uses(); !reflect.DeepEqual(got, want) {
		t.Fatalf("uses:\n got %v\nwant %v", got, want)
	}
}
