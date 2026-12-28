package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mattn/go-isatty"

	"github.com/sxh-io/sxh/internal/cli"
	"github.com/sxh-io/sxh/internal/cli/cmdline"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/version"
)

// rootCommand is sxh's command line: `sxh [options] [command]
// [prompt]`, Claude Code 2.1.337's (docs/cli.md): its options
// (flags.go), its commands (internal/cli.Tree, agents and attach here)
// and sxh's own commands, marked "(sxh only)".
func rootCommand() *cmdline.Command {
	root := &cmdline.Command{
		Name:    "sxh",
		Desc:    "sxh - starts an interactive session by default, use -p/--print for non-interactive output",
		Args:    []cmdline.Arg{{Name: "[prompt]", Desc: "Your prompt"}},
		AnyArgs: true,
		Options: rootOptions(),
		After:   "If the terminal is left in a bad state:\n  " + term.RecoveryHint + "\n",
	}
	root.Commands = append(cli.Tree(), agentsCommand(), attachCommand(), selfHostedRunnerCommand())
	return root
}

// dispatch runs a command line: a command when the first operand names
// one (commander's rule: options may come before it, and `--` does not
// stop it), otherwise a session with the operands as the prompt.
// Options given before a command apply to it where they make sense:
// --daemon-settings and --socket name the daemon it talks to.
func dispatch(args []string) int {
	if len(args) == 1 && args[0] == "-V" {
		// Claude Code's fast path: -V alone prints the version (it is
		// no option otherwise).
		fmt.Println(versionLine())
		return exitOK
	}
	// A deep link handed over by the operating system is handled before
	// anything else is read (Claude Code scans argv for --handle-uri).
	if uri, ok := handleURIArg(args); ok {
		return handleDeepLinkURI(uri, hostDeepLinkEnv(), os.Stderr)
	}
	root := rootCommand()
	args, bgx, err := splitBgExec(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		return exitError
	}
	p, err := root.Parse(args)
	startErr, startText := "", ""
	if rest, detail, ok := bgStartFailure(root, args, err); ok {
		// `sxh --bg` with an option the session program refuses: the
		// session is created and failed before it started (OWN-050).
		startErr, startText = detail, err.Error()
		p, err = root.Parse(rest)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		return exitError
	}
	if p.Command == root {
		o, err := optionsOf(p, os.Stdout)
		if code, done := parseOutcome(err); done {
			return code
		}
		o.bgExec = bgx
		o.bgStartError, o.bgStartErrText = startErr, startText
		if code, done := removedWord(o, isatty.IsTerminal(os.Stdout.Fd())); done {
			return code
		}
		// The version policy is checked while the launch goes on and
		// joined before its first message (versiongate.go).
		launchGate = newVersionGate(versionPolicy, os.Stderr)
		defer func() { launchGate = nil }()
		return launch(o)
	}
	if p.Help && !p.Command.Raw {
		fmt.Fprint(os.Stdout, p.Command.Help(helpWidth(os.Stdout)))
		return exitOK
	}
	for k, v := range daemonEnv(p) {
		_ = os.Setenv(k, v)
	}
	if launchesUI(p) {
		// `sxh agents` is a launch like plain `sxh`: its version policy
		// is checked while the launch goes on and joined before its
		// first message (versiongate.go), not by a child process run
		// before anything else (OWN-121).
		launchGate = newVersionGate(versionPolicy, os.Stderr)
		defer func() { launchGate = nil }()
	} else if refuseVersion(topCommand(p)) {
		return exitError
	}
	if p.Command.Run == nil {
		// A command that only has subcommands, given none: commander
		// prints its help on stderr and exits with status 1.
		fmt.Fprint(os.Stderr, p.Command.Help(helpWidth(os.Stderr)))
		return exitError
	}
	return p.Command.Run(p)
}

// versionPolicy is Claude Code's startup check of the organization's
// requiredMinimumVersion and requiredMaximumVersion (managed settings,
// read through sxh-daemon): the refusal, or "". Off under go test,
// where the check would read the machine's policy.
var versionPolicy = func() string {
	if testing.Testing() {
		return ""
	}
	return cli.StartupVersionPolicy(version.String())
}

// refuseVersion prints the version policy's refusal; update, install
// and doctor are exempt, as in Claude Code, so a refused version can
// still be replaced or diagnosed.
func refuseVersion(command string) bool {
	switch command {
	case "update", "install", "doctor":
		return false
	}
	if msg := versionPolicy(); msg != "" {
		fmt.Fprintln(os.Stderr, msg)
		return true
	}
	return false
}

// launchesUI reports a command that goes through launch, whose version
// gate answers the policy: `sxh agents`, the agents view. Its --json
// listing is a plain command and checks first.
func launchesUI(p *cmdline.Parsed) bool {
	return topCommand(p) == "agents" && p.Command.Name == "agents" && !p.Has("json") && !p.Help
}

// topCommand is the name of a parsed command's top-level command.
func topCommand(p *cmdline.Parsed) string {
	name := ""
	for q := p; q != nil && q.Command != nil; q = q.Parent {
		if q.Parent != nil {
			name = q.Command.Name
		}
	}
	return name
}

// daemonEnv is the environment the options given before a command set
// for it: --daemon-settings and --socket name the daemon the command
// talks to ($SXH_DAEMON_SETTINGS, $SXH_SOCKET_PATH).
func daemonEnv(p *cmdline.Parsed) map[string]string {
	env := map[string]string{}
	for parent := p.Parent; parent != nil; parent = parent.Parent {
		if parent.Has("daemon-settings") {
			env[config.EnvSettings] = parent.String("daemon-settings")
		}
		if parent.Has("socket") {
			env["SXH_SOCKET_PATH"] = parent.String("socket")
		}
	}
	return env
}

// route is the command a command line runs ("sxh" for a session).
func route(args []string) (string, error) {
	p, err := rootCommand().Parse(args)
	if err != nil {
		return "", err
	}
	return p.Command.Path(), nil
}

// removedWords are words Claude Code answers with advice when they
// would start a session nobody can see (study 1.3): `claude login` is
// `claude auth login`, ... The exit status is 0 for migrate-installer,
// 1 for the others.
//
// Claude Code's list has "config" too (`claude config` is gone there).
// In sxh `config` is a command (plan.md D22, an sxh addition by owner
// request, 2026-12-12; docs/differences-from-cc.md), so the word never
// reaches this list: `sxh config list` runs the command, at a terminal
// or not.
var removedWords = map[string]string{
	"help":              "For help, run sxh --help",
	"login":             "To log in, run sxh auth login",
	"logout":            "To log out, run sxh auth logout",
	"status":            "To see whether you are logged in, run sxh auth status",
	"migrate-installer": "To move to the native installer, run sxh install",
	"code":              "To run a command, put it right after sxh, without \"code\", as in sxh mcp list",
}

// removedWord prints Claude Code's notice for a removed word used as
// the prompt of a launch whose output is not a terminal (`sxh login >
// out`): such a launch would start a session nobody sees. At a
// terminal the word is a prompt like any other.
func removedWord(o *options, stdoutTTY bool) (code int, done bool) {
	if o.print || stdoutTTY || len(o.args) == 0 {
		return 0, false
	}
	advice, ok := removedWords[o.args[0]]
	if !ok {
		return 0, false
	}
	fmt.Fprintf(os.Stderr, "%q isn't an sxh command, so this would have started a session. sxh stopped because output isn't going to a terminal and this folder isn't trusted, so no prompt could ask you to trust it. Nothing from this folder ran.\n", o.args[0])
	fmt.Fprintf(os.Stderr, "%s. To start a session, run this at a terminal. If you trust this folder, add -p and a prompt instead: -p runs the folder's hooks and settings.\n", advice)
	if o.args[0] == "migrate-installer" {
		return exitOK, true
	}
	return exitError, true
}

// agentsCommand is `sxh agents`: the agent hub (the terminal UI opens on
// it), or with --json the sessions as Claude Code's JSON array. Its
// options are the defaults of the sessions dispatched from the hub.
func agentsCommand() *cmdline.Command {
	return &cmdline.Command{
		Name: "agents", StrictArgs: true, Summary: "Manage background agents",
		Options: []*cmdline.Option{
			opt("--add-dir <directory>", "Another directory sxh can access in dispatched sessions (repeatable)"),
			opt("--agent <agent>", "Default agent for sessions dispatched from agent view. Overrides the 'agent' setting."),
			opt("--all", "With --json: also include completed background sessions"),
			opt("--allow-dangerously-skip-permissions", "Make bypass-permissions mode available to dispatched sessions without defaulting to it"),
			opt("--cwd <path>", "Show only background sessions started under <path>"),
			opt("--dangerously-skip-permissions", "Alias for --permission-mode bypassPermissions"),
			opt("--effort <level>", "Default effort level for sessions dispatched from agent view"),
			opt("--json", "Print active sessions (interactive and background) as a JSON array and exit (for scripts; works without a terminal)"),
			opt("--mcp-config <config>", "MCP server configuration to apply to dispatched sessions (repeatable)"),
			opt("--model <model>", "Default model for sessions dispatched from agent view"),
			opt("--permission-mode <mode>", "Default permission mode for sessions dispatched from agent view"),
			repeat(opt("--plugin-dir <path>", "Load plugins from this directory for the agent view and dispatched sessions; a folder of plugins loads each child (repeatable)")),
			repeat(hidden("--plugin-dir-no-mcp <path>")),
			opt("--restricted", "Start dispatched sessions in restricted mode"),
			opt("--setting-sources <sources>", "Comma-separated list of setting sources to load (user, project, local)."),
			opt("--settings <file-or-json>", "Settings file or JSON string to apply to the agent view and dispatched sessions"),
			hidden("--managed-settings <json>"),
			opt("--strict-mcp-config", "Only use built-in MCP servers and those from --mcp-config in dispatched sessions"),
		},
		Run: func(p *cmdline.Parsed) int {
			if p.Has("json") {
				// The sessions are in the store when no daemon runs
				// (a reboot, a stopped daemon): Claude Code 2.1.358
				// lists its background sessions then too (live).
				if o, err := optionsOf(p.WithParent(), io.Discard); err == nil {
					startDaemonForStore(o)
				}
				return cli.AgentsJSON(os.Stdout, p.Has("all"), p.String("cwd"))
			}
			if p.Has("permission-mode") && !contains(permissionModes, p.String("permission-mode")) && p.String("permission-mode") != "default" {
				if launchGate.refused() {
					return exitError // the version policy's refusal comes first
				}
				fmt.Fprintf(os.Stderr, "error: option '--permission-mode <mode>' argument '%s' is invalid. Allowed choices are %s.\n", p.String("permission-mode"), strings.Join(permissionModes, ", "))
				return exitError
			}
			o, err := optionsOf(p.WithParent(), os.Stdout)
			if err != nil && launchGate.refused() {
				return exitError
			}
			if code, done := parseOutcome(err); done {
				return code
			}
			o.hub = true
			return launch(o)
		},
	}
}

// attachCommand is `sxh attach <id|name>`: the terminal UI on a
// session, found by the short id `sxh --bg` prints, its id or its name.
func attachCommand() *cmdline.Command {
	return &cmdline.Command{
		Name: "attach", Args: []cmdline.Arg{{Name: "<id|name>"}}, AnyArgs: true,
		Summary: "Open a background session in this terminal. <id> is the short id that `sxh --bg` prints and `sxh agents` lists. Part of the session name works too",
		Text:    "Usage: sxh attach <id|name>\n\n  Open the background session in this terminal (← to return to agent view · ctrl+z to drop back to your shell). The session keeps running either way. Part of the session name works in place of the id. Put a name with spaces in quotes.\n",
		Run: cli.IgnoreExtra(func(p *cmdline.Parsed) int {
			if len(p.Args) != 1 {
				fmt.Fprintln(os.Stderr, "Usage: sxh attach <id|name>")
				return exitError
			}
			// With no daemon running the session is still in the store:
			// the daemon is started first, as Claude Code 2.1.358's
			// `claude attach <id>` starts its background service and opens
			// the session (live; before, sxh answered `No session
			// matching` until something else had started the daemon).
			if o, err := optionsOf(p.WithParent(), os.Stdout); err == nil {
				startDaemonForAttach(o)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			sid, startErr, err := cli.ResolveSessionStart(ctx, p.Args[0])
			cancel()
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				return exitError
			}
			if startErr != "" {
				// Failed before it started (OWN-050): Claude Code
				// refuses to attach.
				fmt.Fprintln(os.Stderr, cli.StartFailedText(runtimedir.SessionShort(sid), startErr))
				return exitError
			}
			o, err := optionsOf(p.WithParent(), os.Stdout)
			if code, done := parseOutcome(err); done {
				return code
			}
			o.args = nil
			o.resume = optValue{set: true, val: sid}
			return launch(o)
		}),
	}
}

// startDaemonForStore starts sxh-daemon for `sxh agents --json` when
// none answers and the data directory holds a store: its sessions are
// listed, where the list was empty before. A home that never ran sxh
// starts nothing and lists nothing.
func startDaemonForStore(o *options) {
	_, dataDir, _ := daemonPaths(config.ResolvePath(o.config), o.socket)
	if dataDir == "" {
		return
	}
	if _, err := os.Stat(filepath.Join(dataDir, "sxh.db")); err != nil {
		return
	}
	startDaemonForAttach(o)
}

// ensureDaemon is daemonlink.EnsureDaemon (a test replaces it).
var ensureDaemon = daemonlink.EnsureDaemon

// startDaemonForAttach starts sxh-daemon when none answers, with the
// launch's own rules (--no-autostart and the autostart preference keep
// it off). Errors are left to the launch that follows.
func startDaemonForAttach(o *options) {
	socket, dataDir, _ := daemonPaths(config.ResolvePath(o.config), o.socket)
	if o.noAutostart || !autostartPref(sxhConfigDir()) || launchGate.refused() {
		return // a launch the version policy refuses starts no daemon
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rows := 0
	_ = ensureDaemon(ctx, daemonlink.AutostartOptions{
		Socket: socket, DataDir: dataDir, ConfigPath: config.ResolvePath(o.config), ClientID: clientIdentity(),
		Progress:       func(msg string) { fmt.Fprintln(os.Stderr, msg); rows++ },
		Upgrade:        true,
		Version:        version.String(),
		ProcessWrapper: config.ProcessWrapperSetting(config.ResolvePath(o.config)),
	})
	eraseProgressRows(os.Stderr, rows)
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
