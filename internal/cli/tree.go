package cli

import (
	"context"
	"errors"
	"fmt"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"io"
	"os"
	"os/signal"
	"sort"

	"github.com/sxh-io/sxh/internal/cli/cmdline"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/pkg/client"
)

// Tree returns the subcommands of sxh for the command-line parser:
// Claude Code's commands (docs/cli.md), written as parsed commands with
// Claude Code's arguments, options and help, then sxh's own commands
// ([Commands]), which keep parsing their arguments themselves. cmd/sxh
// adds the two commands that open the terminal UI (agents, attach).
func Tree() []*cmdline.Command {
	cmds := []*cmdline.Command{
		acceptProgramCommand(), authCommand(), autoModeCommand(), configCommand(), doctorCommand(),
		gatewayCommand(), importCommand(), installCommand(), logsCommand(), pluginCommand(),
		purgeCommand(), respawnCommand(), rmCommand(), setupTokenCommand(), stopCommand(),
		ultrareviewCommand(), updateCommand(),
	}
	have := map[string]bool{}
	for _, c := range cmds {
		have[c.Name] = true
	}
	for _, name := range Commands {
		if have[name] {
			continue
		}
		name := name
		cmds = append(cmds, &cmdline.Command{
			Name: name, Raw: true, Summary: ownSummaries[name],
			Run: func(p *cmdline.Parsed) int { return Run(append([]string{name}, p.Args...)) },
		})
	}
	sort.SliceStable(cmds, func(i, j int) bool { return cmds[i].Name < cmds[j].Name })
	return cmds
}

// ownSummaries describe sxh's own commands in `sxh --help`.
var ownSummaries = map[string]string{
	"daemon":       "start|stop|status|restart|env: manage the local daemon, sxh-daemon (sxh only)",
	"session":      "create|list|get|attach|archive: sessions of sxh-daemon as JSON (sxh only)",
	"turn":         "submit|cancel: send or cancel a turn (sxh only)",
	"events":       "replay|subscribe: a session's event log (sxh only)",
	"worker":       "list: the daemon's workers (sxh only)",
	"permission":   "list|approve|deny: waiting approvals (sxh only)",
	"message":      "send <to> <text> | list <session>: messages between sessions (sxh only)",
	"peers":        "List the sessions a session can message (sxh only)",
	"memory":       "list|show|search|save|edit|forget|export|import: the memory store (sxh only)",
	"instructions": "show: the instruction files a session loads (sxh only)",
	"profile":      "list|show|create|edit|delete: settings profiles (sxh only)",
	"mcp":          "Configure and manage MCP servers",
	"version":      "Print the version and build (sxh only)",
}

// plain is an error printed as it stands, without the "sxh:" prefix:
// the messages that are Claude Code's own.
type plain string

func (e plain) Error() string { return string(e) }

func plainf(format string, args ...any) error { return plain(fmt.Sprintf(format, args...)) }

// exitCode is an error that only carries an exit status (the message
// was printed already).
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

// clientFunc is a parsed command that talks to sxh-daemon. It writes
// its result to w and returns an error for a failure: a [plain] error
// is printed as it stands, any other after "sxh: "; both exit with
// status 1.
type clientFunc func(ctx context.Context, c *client.Client, w io.Writer, p *cmdline.Parsed) error

// localFunc is a parsed command that needs no daemon.
type localFunc func(w io.Writer, p *cmdline.Parsed) error

// viaDaemon makes the Run of a command that needs the daemon. offline
// is returned when no daemon answers (nil: the usual "is the daemon
// running?" message).
func viaDaemon(fn clientFunc, offline func(p *cmdline.Parsed) error) func(*cmdline.Parsed) int {
	return func(p *cmdline.Parsed) int {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		c, err := connect(ctx)
		if err != nil {
			if offline != nil {
				return report(os.Stderr, offline(p))
			}
			return report(os.Stderr, err)
		}
		defer c.Close()
		return report(os.Stderr, fn(ctx, c, os.Stdout, p))
	}
}

// local makes the Run of a command that needs no daemon.
func local(fn localFunc) func(*cmdline.Parsed) int {
	return func(p *cmdline.Parsed) int { return report(os.Stderr, fn(os.Stdout, p)) }
}

// connect dials the daemon of the current configuration (the settings
// files, $SXH_DAEMON_SETTINGS, $SXH_SOCKET_PATH).
func connect(ctx context.Context) (*client.Client, error) {
	cfg, err := config.LoadRuntime("", nil)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	runtimedir.ForClient(cfg)
	c, err := client.DialUnix(ctx, cfg.Socket.Path, client.Options{
		Token: os.Getenv("SXH_AUTH_TOKEN"), ClientID: fmt.Sprintf("sxh-cli-%d", os.Getpid()),
	})
	if err != nil {
		return nil, fmt.Errorf("connect: %v (is the daemon running? `sxh daemon start`)", err)
	}
	return c, nil
}

// AutostartAllowed says whether a command may start sxh-daemon when
// none answers: the user's sxhTui.autostart preference (cmd/sxh sets
// it; the default allows it).
var AutostartAllowed = func() bool { return true }

// ensureDaemon starts sxh-daemon (replaced in tests).
var ensureDaemon = func(ctx context.Context) error {
	opts, err := startPlan(startFlags{})
	if err != nil {
		return err
	}
	return daemonlink.EnsureDaemon(ctx, opts)
}

// connectStarting is connect for the commands Claude Code runs in its
// own process (`auto-mode`, `purge`): Claude Code needs nothing
// running for them, so sxh starts its daemon when none answers, as the
// interactive sxh and `sxh -p` do. With sxhTui.autostart false, or
// when the daemon cannot be started, the error is connect's.
func connectStarting(ctx context.Context) (*client.Client, error) {
	c, err := connect(ctx)
	if err == nil || !AutostartAllowed() {
		return c, err
	}
	if serr := ensureDaemon(ctx); serr != nil {
		return nil, err
	}
	return connect(ctx)
}

// report prints a command's error and returns the exit status.
func report(stderr io.Writer, err error) int {
	var pl plain
	var code exitCode
	switch {
	case err == nil:
		return 0
	case errors.As(err, &code):
		return int(code)
	case errors.As(err, &pl):
		fmt.Fprintln(stderr, string(pl))
	default:
		fmt.Fprintln(stderr, "sxh:", err)
	}
	return 1
}

// unavailable makes a command (or a subcommand) of a service sxh has no
// counterpart for: the name and its options are accepted, and the
// command answers with one line and exit status 1.
func unavailable(c *cmdline.Command, why string) *cmdline.Command {
	path := c.Name
	c.Raw = false
	c.Run = func(p *cmdline.Parsed) int {
		fmt.Fprintf(os.Stderr, "sxh %s: %s\n", p.Command.Path()[len("sxh "):], why)
		return 1
	}
	_ = path
	return c
}

func opt(flags, desc string) *cmdline.Option { return &cmdline.Option{Flags: flags, Desc: desc} }
