// Package mcpcli is "sxh mcp": the MCP server commands of Claude Code
// 2.1.337's "claude mcp" (add, add-json, add-from-claude-desktop, get,
// list, login, logout, remove, reset-project-choices, serve) with its
// arguments, options, messages and exit statuses, over sxh's files:
// ~/.sxh.json (user and local scopes), <project>/.mcp.json (project
// scope), managed-mcp.json and the settings files.
//
// It runs in the sxh-daemon binary ("sxh mcp" executes "sxh-daemon mcp"),
// which links the settings reader and the built-in tools; it needs no
// running daemon. A running daemon notices the changed files by itself.
package mcpcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/mcp/mcpsettings"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// Env is what the commands read and write. DefaultEnv is the process's.
type Env struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	// StdinTTY says that standard input is a terminal.
	StdinTTY bool
	// Term describes the terminal of standard output and error.
	Term Terminal
	// RawMode puts the input terminal in raw mode for the Desktop
	// import dialog (nil: leave it).
	RawMode func() (restore func(), err error)
	// Cwd is the project directory (the current directory).
	Cwd string
	// Home holds ~/.sxh.json.
	Home sxhhome.Layout
	// ManagedDir holds managed-mcp.json ("" = none).
	ManagedDir string
	// Getenv looks a variable up.
	Getenv func(string) (string, bool)
	// Settings reads the MCP keys of the settings files of a project.
	Settings func(project string, trusted bool) mcpsettings.Values
	// LocalSettings is the local settings file of a project.
	LocalSettings func(project string) string
	// Tokens keeps OAuth grants and client secrets (nil: none).
	Tokens mcp.TokenStore
	// HTTPClient reaches remote servers (nil: the default).
	HTTPClient *http.Client
	// Plugins lists the servers of the enabled plugins (nil: none).
	Plugins func(project string, trusted bool) []mcp.ServerConfig
	// OpenBrowser opens a URL (nil: never).
	OpenBrowser func(string) error
	// ReadSecret reads a secret from the terminal without echo.
	ReadSecret func(prompt string) (string, error)
	// GOOS is the operating system ("" = runtime.GOOS).
	GOOS string
	// Serve runs "sxh mcp serve" (set by the daemon binary).
	Serve func(ctx context.Context, e *Env, debug, verbose bool) error
}

func (e *Env) getenv(k string) string {
	if e.Getenv == nil {
		return os.Getenv(k)
	}
	v, _ := e.Getenv(k)
	return v
}

// lookup is Getenv, else the process environment.
func (e *Env) lookup(k string) (string, bool) {
	if e.Getenv == nil {
		return os.LookupEnv(k)
	}
	return e.Getenv(k)
}

func (e *Env) goos() string {
	if e.GOOS == "" {
		return runtime.GOOS
	}
	return e.GOOS
}

// store is the server store of the project.
func (e *Env) store() *mcp.Store {
	return &mcp.Store{Home: e.Home, Project: filepath.Clean(e.Cwd), ManagedDir: e.ManagedDir}
}

// exitError ends a command with a status after its message was printed.
type exitError struct{ code int }

func (e exitError) Error() string { return fmt.Sprintf("exit status %d", e.code) }

// fail prints msg on standard error and ends the command with status 1
// (Claude Code's "return Ss(message)").
func (e *Env) fail(msg string) error {
	fmt.Fprintln(e.Stderr, e.red(msg))
	return exitError{1}
}

// failX is fail with Claude Code's cross ("return Ss(hc(message, ""))"):
// "✘ message" in a terminal.
func (e *Env) failX(msg string) error {
	return e.fail(e.cross(msg))
}

// commands of "sxh mcp", in help order.
var commands = []*command{
	{name: "add", args: []string{"<name>", "<commandOrUrl>", "[args...]"}, help: helpAdd, opts: []opt{
		{short: "-s", long: "--scope", arg: "<scope>"},
		{short: "-t", long: "--transport", arg: "<transport>"},
		{short: "-e", long: "--env", arg: "<env...>", variadic: true},
		{short: "-H", long: "--header", arg: "<header...>", variadic: true},
		{long: "--client-id", arg: "<clientId>"},
		{long: "--client-secret"},
		{long: "--callback-port", arg: "<port>"},
		{long: "--web"},
	}},
	{name: "add-from-claude-desktop", help: helpDesktop, opts: []opt{{short: "-s", long: "--scope", arg: "<scope>"}}},
	{name: "add-json", args: []string{"<name>", "<json>"}, help: helpAddJSON, opts: []opt{
		{short: "-s", long: "--scope", arg: "<scope>"},
		{long: "--client-secret"},
	}},
	{name: "get", args: []string{"<name>"}, help: helpGet},
	// --json (Claude Code 2.1.349) is hidden: not on the help page.
	{name: "list", help: helpList, opts: []opt{{long: "--json"}}},
	{name: "login", args: []string{"<name>"}, help: helpLogin, opts: []opt{{long: "--no-browser"}}},
	{name: "logout", args: []string{"<name>"}, help: helpLogout},
	{name: "remove", args: []string{"<name>"}, help: helpRemove, opts: []opt{{short: "-s", long: "--scope", arg: "<scope>"}}},
	{name: "reset-project-choices", help: helpReset},
	{name: "serve", help: helpServe, opts: []opt{{short: "-d", long: "--debug"}, {long: "--verbose"}}},
}

func lookup(name string) *command {
	for _, c := range commands {
		if c.name == name {
			return c
		}
	}
	return nil
}

// Run executes "sxh mcp <args>" and returns the exit status.
func Run(args []string, e *Env) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return RunContext(ctx, args, e)
}

// RunContext is Run with a context.
func RunContext(ctx context.Context, args []string, e *Env) int {
	if len(args) == 0 {
		fmt.Fprint(e.Stderr, helpMCP)
		return 1
	}
	switch args[0] {
	case "-h", "--help":
		fmt.Fprint(e.Stdout, helpMCP)
		return 0
	case "help":
		if len(args) > 1 {
			if c := lookup(args[1]); c != nil {
				fmt.Fprint(e.Stdout, c.help)
				return 0
			}
		}
		fmt.Fprint(e.Stdout, helpMCP)
		return 0
	}
	if strings.HasPrefix(args[0], "-") {
		fmt.Fprintf(e.Stderr, "error: unknown option '%s'\n", args[0])
		return 1
	}
	c := lookup(args[0])
	if c == nil {
		names := []string{"help"}
		for _, c := range commands {
			names = append(names, c.name)
		}
		fmt.Fprintf(e.Stderr, "error: unknown command '%s'%s\n", args[0], suggest(args[0], names))
		return 1
	}
	p, err := c.parse(args[1:])
	if err != nil {
		fmt.Fprintln(e.Stderr, err.Error())
		return 1
	}
	if p.help {
		fmt.Fprint(e.Stdout, c.help)
		return 0
	}
	err = run(ctx, c.name, p, e)
	var ex exitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &ex):
		return ex.code
	}
	fmt.Fprintln(e.Stderr, err.Error())
	return 1
}

func run(ctx context.Context, name string, p parsed, e *Env) error {
	switch name {
	case "add":
		if p.set["web"] {
			// Owner decision: no claude.ai connectors.
			return e.fail("Not available in sxh: --web adds a claude.ai connector, and sxh has no claude.ai account")
		}
		return cmdAdd(ctx, p, e)
	case "add-json":
		return cmdAddJSON(ctx, p, e)
	case "add-from-claude-desktop":
		return cmdDesktop(ctx, p, e)
	case "get":
		return cmdGet(ctx, p, e)
	case "list":
		return cmdList(ctx, e, p.set["json"])
	case "login":
		return cmdLogin(ctx, p, e)
	case "logout":
		return cmdLogout(ctx, p, e)
	case "remove":
		return cmdRemove(ctx, p, e)
	case "reset-project-choices":
		return cmdReset(ctx, e)
	case "serve":
		if e.Serve == nil {
			return e.fail("sxh mcp serve is not available in this build")
		}
		return e.Serve(ctx, e, p.set["debug"], p.set["verbose"])
	}
	return nil
}

// Help texts: Claude Code's, with sxh's names. Claude Code's --web
// (claude.ai connectors) is not offered: sxh has no claude.ai account.
// The experimental --xaa is gone from Claude Code 2.1.352 (`error:
// unknown option '--xaa'`), as it is here.
const helpMCP = `Usage: sxh mcp [options] [command]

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
                                        Unapproved .mcp.json servers are shown
                                        as ⏸ Pending approval and not connected
                                        to; approved servers are health-checked
                                        unless disabled for this project. In a
                                        folder you have not trusted, user,
                                        plugin, and managed stdio servers are
                                        not started and show Not checked.
  help [command]                        display help for command
  list [options]                        List configured MCP servers. Unapproved
                                        .mcp.json servers are shown as ⏸ Pending
                                        approval and not connected to; approved
                                        servers are health-checked unless
                                        disabled for this project. In a folder
                                        you have not trusted, user, plugin, and
                                        managed stdio servers are not started
                                        and show Not checked.
  login [options] <name>                Authenticate with an MCP server (HTTP or
                                        SSE)
  logout <name>                         Clear stored OAuth credentials for an
                                        MCP server
  remove [options] <name>               Remove an MCP server
  reset-project-choices                 Reset all approved and rejected
                                        project-scoped (.mcp.json) servers
                                        within this project
  serve [options]                       Start the sxh MCP server
`

const helpAdd = `Usage: sxh mcp add [options] <name> <commandOrUrl> [args...]

Add an MCP server to sxh.

Examples:
  # Add HTTP server:
  sxh mcp add --transport http sentry https://mcp.sentry.dev/mcp

  # Add HTTP server with headers:
  sxh mcp add --transport http corridor https://app.corridor.dev/api/mcp --header "Authorization: Bearer ..."

  # Add stdio server with environment variables:
  sxh mcp add my-server -e API_KEY=xxx -- node ./my-server.js

  # Add stdio server with subprocess flags:
  sxh mcp add my-server -- my-command --some-flag arg1

Options:
  --callback-port <port>       Fixed port for OAuth callback (for servers
                               requiring pre-registered redirect URIs)
  --client-id <clientId>       OAuth client ID for HTTP/SSE servers
  --client-secret              Prompt for OAuth client secret (or set
                               MCP_CLIENT_SECRET env var)
  -e, --env <env...>           Set environment variables (e.g. -e KEY=value)
  -H, --header <header...>     Set headers for HTTP/SSE servers, repeat for more
                               (e.g. -H "X-Api-Key: abc123")
  -h, --help                   Display help for command
  -s, --scope <scope>          Configuration scope (local, user, or project)
                               (default: "local")
  -t, --transport <transport>  Transport type (stdio, sse, http). Defaults to
                               stdio.
  --web                        Not available in sxh: Claude Code adds the
                               server to claude.ai as a connector
`

const helpDesktop = `Usage: sxh mcp add-from-claude-desktop [options]

Import MCP servers from Claude Desktop (Mac and WSL only)

Options:
  -h, --help           Display help for command
  -s, --scope <scope>  Configuration scope (local, user, or project) (default:
                       "local")
`

const helpAddJSON = `Usage: sxh mcp add-json [options] <name> <json>

Add an MCP server (stdio, SSE, HTTP, or WebSocket) with a JSON string, or - to
read it from stdin

Options:
  --client-secret      Prompt for OAuth client secret (or set MCP_CLIENT_SECRET
                       env var)
  -h, --help           Display help for command
  -s, --scope <scope>  Configuration scope (local, user, or project) (default:
                       "local")
`

const helpGet = `Usage: sxh mcp get [options] <name>

Get details about an MCP server. Unapproved .mcp.json servers are shown as ⏸
Pending approval and not connected to; approved servers are health-checked
unless disabled for this project. In a folder you have not trusted, user,
plugin, and managed stdio servers are not started and show Not checked.

Options:
  -h, --help  Display help for command
`

const helpList = `Usage: sxh mcp list [options]

List configured MCP servers. Unapproved .mcp.json servers are shown as ⏸ Pending
approval and not connected to; approved servers are health-checked unless
disabled for this project. In a folder you have not trusted, user, plugin, and
managed stdio servers are not started and show Not checked.

Options:
  -h, --help  Display help for command
`

const helpLogin = `Usage: sxh mcp login [options] <name>

Authenticate with an MCP server (HTTP or SSE)

Options:
  -h, --help    Display help for command
  --no-browser  Print the authorization URL instead of opening a browser (for
                SSH or no-browser sessions — paste the redirect URL back when
                prompted)
`

const helpLogout = `Usage: sxh mcp logout [options] <name>

Clear stored OAuth credentials for an MCP server

Options:
  -h, --help  Display help for command
`

const helpRemove = `Usage: sxh mcp remove [options] <name>

Remove an MCP server

Options:
  -h, --help           Display help for command
  -s, --scope <scope>  Configuration scope (local, user, or project); if not
                       set, removes it from whichever scope has it
`

const helpReset = `Usage: sxh mcp reset-project-choices [options]

Reset all approved and rejected project-scoped (.mcp.json) servers within this
project

Options:
  -h, --help  Display help for command
`

const helpServe = `Usage: sxh mcp serve [options]

Start the sxh MCP server

Options:
  -d, --debug  Enable debug mode
  -h, --help   Display help for command
  --verbose    Override the verbose setting
`
