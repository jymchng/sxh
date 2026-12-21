package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/version"
	"github.com/sxh-io/sxh/pkg/client"
)

// Commands are the subcommand names, in usage order. cmd/sxh runs the
// CLI when its first argument is one of them.
var Commands = []string{"daemon", "session", "turn", "events", "worker", "permission", "message", "peers", "memory", "instructions", "plugin", "mcp", "version"}

// IsCommand reports whether name is a subcommand.
func IsCommand(name string) bool {
	for _, c := range Commands {
		if c == name {
			return true
		}
	}
	return false
}

// Run executes one subcommand (args[0] is its name) and returns the
// process exit status. Failures inside a subcommand print "sxh: ..." on
// standard error and exit with status 1.
func Run(args []string) int {
	if len(args) == 0 || !IsCommand(args[0]) {
		fmt.Fprint(os.Stderr, Usage)
		return 2
	}
	cmd, args := args[0], args[1:]
	switch cmd {
	case "version":
		fmt.Println(version.Full())
		return 0
	case "plugin":
		return pluginCmd(args)
	case "mcp":
		return MCPCmd(args)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if cmd == "auto-mode" {
		return autoModeCmd(ctx, args, os.Stdin, os.Stdout, os.Stderr)
	}
	if fn, ok := clientCmds[cmd]; ok {
		cfg, cfgErr := config.LoadRuntime("", nil)
		if cfgErr != nil {
			fatal("config: %v", cfgErr)
		}
		runtimedir.ForClient(cfg)
		c := dial(ctx, cfg)
		defer c.Close()
		return runSub(ctx, c, fn, args)
	}
	if len(args) == 0 {
		args = []string{""} // the subcommand prints its usage
	}

	if cmd == "daemon" {
		daemonCmd(ctx, args)
		return 0
	}
	cfg, cfgErr := config.LoadRuntime("", nil)
	if cfgErr != nil {
		fatal("config: %v", cfgErr)
	}
	runtimedir.ForClient(cfg) // the default socket is in the runtime directory

	switch cmd {
	case "session":
		sessionCmd(ctx, cfg, args)
	case "turn":
		turnCmd(ctx, cfg, args)
	case "events":
		eventsCmd(ctx, cfg, args)
	case "worker":
		workerCmd(ctx, cfg, args)
	case "permission":
		permissionCmd(ctx, cfg, args)
	case "profile":
		return profileCmd(ctx, cfg, args)
	}
	return 0
}

// clientCmds are the subcommands written as testable funcs.
var clientCmds = map[string]subcmd{
	"message": messageCmd, "peers": peersCmd, "memory": memoryCmd, "instructions": instructionsCmd,
}

// dial connects to the daemon over the Unix socket.
func dial(ctx context.Context, cfg *config.Config) *client.Client {
	c, err := client.DialUnix(ctx, cfg.Socket.Path, client.Options{
		Token: os.Getenv("SXH_AUTH_TOKEN"),
	})
	if err != nil {
		fatal("connect: %v (is the daemon running? `sxh daemon start`)", err)
	}
	return c
}

// startFlags are the `sxh daemon start` flags. They mirror sxh-daemon's.
type startFlags struct {
	config, socket, db, http, logLevel string
	// drain bounds how long `sxh daemon restart` lets running turns
	// finish before the daemon hands over.
	drain time.Duration
}

func parseStartFlags(args []string) startFlags {
	var f startFlags
	fs := flag.NewFlagSet("daemon start", flag.ExitOnError)
	fs.StringVar(&f.config, "settings", "", "extra settings for the daemon: a settings JSON file or a JSON object (default: $"+config.EnvSettings+"); "+config.DefaultPath()+" is read in any case")
	fs.Func("config", "removed: config.json is no longer read (use --settings with a settings file)", func(string) error {
		return errors.New(config.FormerFlagMessage)
	})
	fs.StringVar(&f.socket, "socket", "", "override unix socket path")
	fs.StringVar(&f.db, "db", "", "override database path")
	fs.StringVar(&f.http, "http", "", "override HTTP listen address")
	fs.StringVar(&f.logLevel, "log-level", "", "override log level")
	fs.DurationVar(&f.drain, "drain", 30*time.Second, "restart: how long running turns may finish before the daemon hands over")
	_ = fs.Parse(args)
	return f
}

// startPlan resolves what `sxh daemon start` runs: the flag settings
// (--settings, $SXH_DAEMON_SETTINGS), the socket the daemon will
// listen on, and the sxh-daemon arguments. The resolved file and socket
// are always passed explicitly, so the daemon and this CLI agree on them.
func startPlan(f startFlags) (opts daemonlink.AutostartOptions, err error) {
	path := config.ResolvePath(f.config)
	cfg, err := config.LoadRuntime(path, func(c *config.Config) {
		if f.socket != "" {
			c.Socket.Path = f.socket
		}
	})
	if err != nil {
		return opts, err
	}
	runtimedir.ForClient(cfg) // the default socket is in the runtime directory
	var extra []string
	for _, kv := range [][2]string{{"-db", f.db}, {"-http", f.http}, {"-log-level", f.logLevel}} {
		if kv[1] != "" {
			extra = append(extra, kv[0], kv[1])
		}
	}
	return daemonlink.AutostartOptions{
		Socket: cfg.Socket.Path, DataDir: cfg.DataDir, ConfigPath: path,
		ClientID: "cli", ExtraArgs: extra, Wait: 10 * time.Second,
		ProcessWrapper: config.ProcessWrapperSetting(path),
		// A running daemon whose binary was replaced since it started
		// restarts onto it (never an older one; OWN-101), as from sxh.
		Upgrade: true, Version: version.String(),
	}, nil
}

// clientPlan resolves the configuration that `sxh daemon stop|status`
// talk to: the settings files with the --settings flag (or
// $SXH_DAEMON_SETTINGS), with -socket overriding the socket. The flags may follow the subcommand.
func clientPlan(f startFlags) (*config.Config, error) {
	cfg, err := config.LoadRuntime(config.ResolvePath(f.config), func(c *config.Config) {
		if f.socket != "" {
			c.Socket.Path = f.socket
		}
	})
	if err != nil {
		return nil, err
	}
	runtimedir.ForClient(cfg) // the default socket is in the runtime directory
	return cfg, nil
}

// stopDaemon stops the daemon of cfg. It signals the process named by
// the pid file beside the socket (config.PIDPath) when that process is
// alive and is an sxh-daemon; otherwise (a daemon that predates that
// file, a stale pid file) it asks the daemon on the socket to shut down
// (runtime.shutdown). It then waits, so a following start does not race
// the old daemon: for the process to end (pid; up to shutdown_timeout +
// 10 s), or for the socket to stop answering (up to 10 s). It returns how
// the daemon was found.
func stopDaemon(ctx context.Context, cfg *config.Config) (string, error) {
	how := ""
	pidPath := config.PIDPath(cfg.Socket.Path)
	if pid, ok := daemonPID(pidPath); ok && syscall.Kill(pid, syscall.SIGTERM) == nil {
		how = "pid " + strconv.Itoa(pid)
		// Wait for the process itself to end, not only its socket: it
		// closes the socket first and still holds the database (and its
		// lock) while it shuts down, so a start right after would fail.
		limit := cfg.ShutdownTimeout.D() + 10*time.Second
		deadline := time.Now().Add(limit)
		for time.Now().Before(deadline) {
			if err := syscall.Kill(pid, 0); err != nil && !errors.Is(err, syscall.EPERM) {
				return how, nil
			}
			time.Sleep(100 * time.Millisecond)
		}
		return how, fmt.Errorf("the daemon (%s) is still running after %s", how, limit)
	}
	if how == "" {
		c, err := client.DialUnix(ctx, cfg.Socket.Path, client.Options{Token: os.Getenv("SXH_AUTH_TOKEN")})
		if err != nil {
			return "", fmt.Errorf("no daemon is running for this configuration: no live pid in %s and %s does not answer (%v)",
				pidPath, cfg.Socket.Path, err)
		}
		err = c.Do(ctx, "runtime.shutdown", map[string]any{}, nil)
		_ = c.Close()
		// A refusal (an RPC error, e.g. a role below admin) is final; a
		// connection the daemon closed while stopping is not, and the wait
		// below confirms the stop.
		var rpcErr *client.RPCError
		if errors.As(err, &rpcErr) {
			return "", fmt.Errorf("runtime.shutdown on %s: %w", cfg.Socket.Path, err)
		}
		how = "socket " + cfg.Socket.Path
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		dctx, cancel := context.WithTimeout(ctx, time.Second)
		c, err := client.DialUnix(dctx, cfg.Socket.Path, client.Options{Token: os.Getenv("SXH_AUTH_TOKEN")})
		cancel()
		if err != nil {
			return how, nil
		}
		_ = c.Close()
		time.Sleep(200 * time.Millisecond)
	}
	return how, fmt.Errorf("the daemon (%s) is still answering on %s after 10s", how, cfg.Socket.Path)
}

// restartCarried names the variables the last restartDaemon carried
// from this shell to the new daemon.
var restartCarried []string

// restartNote explains why restartDaemon carried no key ("" when it
// could).
var restartNote string

// restartDaemon restarts the daemon of cfg in place (runtime.restart;
// SIGHUP to the pid file's process when the socket does not answer): the
// new daemon process inherits the control socket and every session
// socket, so clients keep their socket paths and session tokens. It
// waits until a new daemon answers and returns both pids.
func restartDaemon(ctx context.Context, cfg *config.Config, drain time.Duration) (int, int, error) {
	pidPath := config.PIDPath(cfg.Socket.Path)
	oldPID, havePID := daemonPID(pidPath)
	dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	c, err := client.DialUnix(dctx, cfg.Socket.Path, client.Options{Token: os.Getenv("SXH_AUTH_TOKEN")})
	cancel()
	if err == nil {
		// The provider key variables of this shell go to the new daemon
		// (runtime.keys names them; values only over the socket, never
		// on a command line or in a log). A variable this shell has not
		// set stays as the old daemon had it.
		env := map[string]string{}
		kctx, kcancel := context.WithTimeout(ctx, 15*time.Second)
		restartNote = ""
		if insideSession() {
			// A session's shell holds the session's environment (a
			// project's settings env may set a key): it is never spread
			// to the daemon from there.
			restartNote = "Run inside an sxh session: no provider key was taken from this shell. To give sxh-daemon a key, run `sxh daemon restart` in your own terminal, outside sxh."
		} else if st, kerr := c.Keys(kctx, nil); kerr == nil {
			env = client.CallerKeyEnv(st, os.LookupEnv)
		} else if rpcErr := (*client.RPCError)(nil); errors.As(kerr, &rpcErr) && rpcErr.Code == -32601 {
			restartNote = "This sxh-daemon predates runtime.keys: it keeps its environment and takes no key from this shell (the new one will)."
		}
		kcancel()
		rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		var res client.RestartResult
		res, err = c.Restart(rctx, drain, env)
		if rpcErr := (*client.RPCError)(nil); len(env) > 0 && errors.As(err, &rpcErr) && rpcErr.Code == -32004 {
			// The daemon refuses keys from this process (a session's
			// child): restart without them.
			restartNote = "sxh-daemon took no provider key from this shell: " + fmt.Sprint(rpcErr.Data)
			env = nil
			res, err = c.Restart(rctx, drain, nil)
		}
		cancel()
		_ = c.Close()
		if rpcErr := (*client.RPCError)(nil); errors.As(err, &rpcErr) && strings.Contains(rpcErr.Message, "already under way") {
			// The daemon restarts already (it restarts itself when its
			// own settings or binary change, OWN-101): wait for that one.
			err = nil
			if len(env) > 0 {
				restartNote = "sxh-daemon was already restarting, so the provider keys of this shell were not carried: run `sxh daemon restart` again to carry them."
			}
			env = nil
		}
		if err == nil && res.PID > 0 {
			oldPID = res.PID
		}
		if err == nil {
			// The names this call carried (res.CarriedEnv also lists
			// earlier restarts').
			restartCarried = nil
			ignored := map[string]bool{}
			for _, n := range res.IgnoredEnv {
				ignored[n] = true
			}
			for n := range env {
				if !ignored[n] {
					restartCarried = append(restartCarried, n)
				}
			}
			sort.Strings(restartCarried)
		}
		var rpcErr *client.RPCError
		if errors.As(err, &rpcErr) {
			if rpcErr.Code == -32601 {
				return 0, 0, fmt.Errorf("this sxh-daemon cannot restart in place (it predates runtime.restart): run `sxh daemon stop` then `sxh daemon start`")
			}
			return 0, 0, fmt.Errorf("runtime.restart on %s: %w", cfg.Socket.Path, err)
		}
	}
	if err != nil {
		if !havePID {
			return 0, 0, fmt.Errorf("no daemon is running for this configuration: no live pid in %s and %s does not answer (%v)", pidPath, cfg.Socket.Path, err)
		}
		if err := syscall.Kill(oldPID, syscall.SIGHUP); err != nil {
			return 0, 0, fmt.Errorf("signal pid %d: %w", oldPID, err)
		}
	}
	// The old daemon lets running turns finish (drain), starts the new
	// one and waits up to 30 s for it to load its configuration.
	deadline := time.Now().Add(drain + 45*time.Second)
	for time.Now().Before(deadline) {
		if pid, ok := daemonPID(pidPath); ok && pid != oldPID {
			hctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			c, err := client.DialUnix(hctx, cfg.Socket.Path, client.Options{Token: os.Getenv("SXH_AUTH_TOKEN")})
			if err == nil {
				_, err = c.Health(hctx)
				_ = c.Close()
			}
			cancel()
			if err == nil {
				return oldPID, pid, nil
			}
		}
		select {
		case <-ctx.Done():
			return 0, 0, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	log := filepath.Join(cfg.DataDir, sxhhome.DaemonLogFile)
	return 0, 0, fmt.Errorf("the daemon (pid %d) did not restart within %s; it keeps serving when the new process fails to start (see %s)", oldPID, drain+45*time.Second, log)
}

// daemonPID reads a daemon pid file and reports the pid when that
// process is alive and, where /proc tells, runs sxh-daemon: a stale file
// whose pid was reused by another program is never signalled.
func daemonPID(path string) (int, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(string(trimSpace(raw)))
	if err != nil || pid <= 0 {
		return 0, false
	}
	if err := syscall.Kill(pid, 0); err != nil && !errors.Is(err, syscall.EPERM) {
		return 0, false // no such process
	}
	if cmdline, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline")); err == nil {
		argv0, _, _ := strings.Cut(string(cmdline), "\x00")
		if !strings.Contains(filepath.Base(argv0), "sxh") {
			return 0, false
		}
	}
	return pid, true
}

func daemonCmd(ctx context.Context, args []string) {
	sub := args[0]
	if sub == "start" {
		opts, err := startPlan(parseStartFlags(args[1:]))
		if err != nil {
			fatal("config: %v", err)
		}
		started := false
		opts.Progress = func(msg string) {
			if strings.HasPrefix(msg, "Upgrading ") {
				fmt.Println(msg) // a running daemon restarts onto its new binary
				return
			}
			started = true
		}
		if err := daemonlink.EnsureDaemon(ctx, opts); err != nil {
			fatal("%v", err)
		}
		if started {
			fmt.Println("sxh daemon started, socket:", opts.Socket)
		} else {
			fmt.Println("sxh daemon is already running, socket:", opts.Socket)
		}
		return
	}
	flags := parseStartFlags(args[1:])
	cfg, err := clientPlan(flags)
	if err != nil {
		fatal("config: %v", err)
	}
	switch sub {
	case "restart":
		oldPID, newPID, err := restartDaemon(ctx, cfg, flags.drain)
		if err != nil {
			fatal("%v", err)
		}
		fmt.Printf("sxh daemon restarted, pid %d -> %d; its sockets stayed open\n", oldPID, newPID)
		if len(restartCarried) > 0 {
			fmt.Printf("Provider key variables taken from this shell: %s\n", strings.Join(restartCarried, ", "))
		}
		if restartNote != "" {
			fmt.Println(restartNote)
		}
	case "stop":
		how, err := stopDaemon(ctx, cfg)
		if err != nil {
			fatal("%v", err)
		}
		fmt.Println("sxh daemon stopped,", how)
	case "env":
		c := dial(ctx, cfg)
		defer c.Close()
		asJSON := false
		for _, a := range args[1:] {
			if a == "--json" || a == "-json" {
				asJSON = true
			}
		}
		if err := daemonEnv(ctx, os.Stdout, c, asJSON); err != nil {
			fatal("%v", err)
		}
	case "status":
		c := dial(ctx, cfg)
		defer c.Close()
		h, err := c.Health(ctx)
		if err != nil {
			fatal("health: %v", err)
		}
		printJSON(h)
	default:
		fmt.Println("usage: sxh daemon start|stop|status|restart|env")
		os.Exit(2)
	}
}

func sessionCmd(ctx context.Context, cfg *config.Config, args []string) {
	fs := flag.NewFlagSet("session", flag.ExitOnError)
	sub := args[0]
	switch sub {
	case "create":
		name := fs.String("name", "", "session name")
		ws := fs.String("workspace", "", "workspace directory")
		_ = fs.Parse(args[1:])
		if *name == "" || *ws == "" {
			fatal("--name and --workspace are required")
		}
		c := dial(ctx, cfg)
		defer c.Close()
		var out map[string]any
		// A command cannot show the trust dialog (as Claude Code's -p):
		// a workspace nobody decided about is accepted and stays
		// untrusted; one somebody distrusted is still refused.
		must(c.Do(ctx, "session.create", map[string]any{"name": *name, "workspace_path": *ws, "untrusted": "allow"}, &out))
		printJSON(out)
	case "list":
		all := fs.Bool("all", false, "include the sessions that only hold an agent hub (sxh agents)")
		_ = fs.Parse(args[1:])
		c := dial(ctx, cfg)
		defer c.Close()
		var out struct {
			Sessions []map[string]any `json:"sessions"`
		}
		must(c.Do(ctx, "session.list", map[string]any{}, &out))
		printJSON(listedSessions(out.Sessions, *all))
	case "get":
		id := fs.String("id", "", "session id")
		_ = fs.Parse(args[1:])
		c := dial(ctx, cfg)
		defer c.Close()
		var out map[string]any
		must(c.Do(ctx, "session.get", map[string]any{"session_id": *id}, &out))
		printJSON(out)
	case "attach":
		id := fs.String("id", "", "session id")
		role := fs.String("role", "observer", "attachment role")
		_ = fs.Parse(args[1:])
		c := dial(ctx, cfg)
		defer c.Close()
		var att map[string]any
		must(c.Do(ctx, "session.attach", map[string]any{"session_id": *id, "client_id": "cli", "role": *role}, &att))
		fmt.Println("attached as", *role)
		var latest struct {
			Sequence int64 `json:"sequence"`
		}
		must(c.Do(ctx, "events.latest", map[string]any{"session_id": *id}, &latest))
		s, err := c.Subscribe(ctx, *id, latest.Sequence, 128)
		if err != nil {
			fatal("subscribe: %v", err)
		}
		defer s.Unsubscribe()
		for {
			env, ok := s.Next(ctx)
			if !ok {
				return
			}
			fmt.Printf("%s #%d %s %s\n", env.OccurredAt.Format("15:04:05"), env.Sequence, env.Type, string(env.Payload))
		}
	case "archive":
		id := fs.String("id", "", "session id")
		_ = fs.Parse(args[1:])
		c := dial(ctx, cfg)
		defer c.Close()
		var out map[string]any
		must(c.Do(ctx, "session.archive", map[string]any{"session_id": *id}, &out))
		printJSON(out)
	default:
		fmt.Println("usage: sxh session create|list|get|attach|archive")
		os.Exit(2)
	}
}

func turnCmd(ctx context.Context, cfg *config.Config, args []string) {
	fs := flag.NewFlagSet("turn", flag.ExitOnError)
	sub := args[0]
	switch sub {
	case "submit":
		id := fs.String("session", "", "session id")
		input := fs.String("input", "", "user request")
		_ = fs.Parse(args[1:])
		c := dial(ctx, cfg)
		defer c.Close()
		_, _ = c.SessionAttach(ctx, *id, "controller")
		var out map[string]any
		must(c.Do(ctx, "turn.submit", map[string]any{"session_id": *id, "input": *input}, &out))
		printJSON(out)
	case "cancel":
		id := fs.String("session", "", "session id")
		turnID := fs.String("turn", "", "turn id")
		_ = fs.Parse(args[1:])
		c := dial(ctx, cfg)
		defer c.Close()
		_, _ = c.SessionAttach(ctx, *id, "controller")
		var out map[string]any
		must(c.Do(ctx, "turn.cancel", map[string]any{"session_id": *id, "turn_id": *turnID}, &out))
		printJSON(out)
	default:
		fmt.Println("usage: sxh turn submit|cancel")
		os.Exit(2)
	}
}

func eventsCmd(ctx context.Context, cfg *config.Config, args []string) {
	fs := flag.NewFlagSet("events", flag.ExitOnError)
	after := fs.Int64("after", 0, "replay after sequence")
	limit := fs.Int("limit", 100, "page size")
	sub := args[0]
	switch sub {
	case "replay":
		id := fs.String("session", "", "session id")
		_ = fs.Parse(args[1:])
		c := dial(ctx, cfg)
		defer c.Close()
		var out struct {
			Events []map[string]any `json:"events"`
			Cursor int64            `json:"cursor"`
		}
		must(c.Do(ctx, "events.replay", map[string]any{"session_id": *id, "after": *after, "limit": *limit}, &out))
		printJSON(out)
	case "subscribe":
		id := fs.String("session", "", "session id")
		_ = fs.Parse(args[1:])
		c := dial(ctx, cfg)
		defer c.Close()
		var latest struct {
			Sequence int64 `json:"sequence"`
		}
		must(c.Do(ctx, "events.latest", map[string]any{"session_id": *id}, &latest))
		s, err := c.Subscribe(ctx, *id, latest.Sequence, 128)
		if err != nil {
			fatal("subscribe: %v", err)
		}
		defer s.Unsubscribe()
		for {
			env, ok := s.Next(ctx)
			if !ok {
				return
			}
			fmt.Printf("%s %s %s\n", env.SessionID, env.Type, string(env.Payload))
		}
	default:
		fmt.Println("usage: sxh events replay|subscribe")
		os.Exit(2)
	}
}

func workerCmd(ctx context.Context, cfg *config.Config, args []string) {
	if args[0] != "list" {
		fmt.Println("usage: sxh worker list")
		os.Exit(2)
	}
	c := dial(ctx, cfg)
	defer c.Close()
	var out struct {
		Workers []map[string]any `json:"workers"`
	}
	must(c.Do(ctx, "worker.list", map[string]any{}, &out))
	printJSON(out.Workers)
}

func permissionCmd(ctx context.Context, cfg *config.Config, args []string) {
	sub := args[0]
	switch sub {
	case "list":
		c := dial(ctx, cfg)
		defer c.Close()
		var out struct {
			Approvals []map[string]any `json:"approvals"`
		}
		must(c.Do(ctx, "permission.list", map[string]any{}, &out))
		printJSON(out.Approvals)
	case "approve", "deny":
		fs := flag.NewFlagSet("permission", flag.ExitOnError)
		id := fs.String("id", "", "approval id")
		note := fs.String("note", "", "decision note")
		_ = fs.Parse(args[1:])
		c := dial(ctx, cfg)
		defer c.Close()
		method := "permission.approve"
		if sub == "deny" {
			method = "permission.deny"
		}
		var out map[string]any
		must(c.Do(ctx, method, map[string]any{"approval_id": *id, "note": *note}, &out))
		printJSON(out)
	default:
		fmt.Println("usage: sxh permission list|approve|deny")
		os.Exit(2)
	}
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func trimSpace(b []byte) []byte {
	out := b
	for len(out) > 0 && (out[0] == ' ' || out[0] == '\n' || out[0] == '\t' || out[0] == '\r') {
		out = out[1:]
	}
	for len(out) > 0 && (out[len(out)-1] == ' ' || out[len(out)-1] == '\n' || out[len(out)-1] == '\t' || out[len(out)-1] == '\r') {
		out = out[:len(out)-1]
	}
	return out
}

func must(err error) {
	if err != nil {
		fatal("%v", err)
	}
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "sxh: "+format+"\n", args...)
	os.Exit(1)
}

// Usage lists the subcommands.
const Usage = `Commands:
  sxh daemon start|stop|status|restart|env  manage the local daemon (sxh-daemon)
  sxh auth set|remove|status <provider>  stored API keys and where each provider's key comes from
  sxh session create|list|get|attach|archive
  sxh turn submit|cancel
  sxh events replay|subscribe
  sxh worker list
  sxh permission list|approve|deny
  sxh message send <to> <text> | list <session>
  sxh peers [--session <session>] [--all]
  sxh memory list|show|search|save|edit|forget|export|import
  sxh instructions show
  sxh plugin validate [--json] <path>
  sxh plugin install|uninstall|enable|disable|update|list|details|marketplace|init|tag   plugins and marketplaces (sxh plugin help)
  sxh mcp add|add-json|get|list|remove|...   MCP servers (sxh mcp help)
  sxh profile list|show|create|edit|delete   settings profiles (sxh profile help)
  sxh config path|init|get|set|unset|add|remove|list|keys|describe|edit|validate   the settings files (sxh config --help)
  sxh auto-mode defaults|config|critique|reset   the auto mode rules (sxh auto-mode help)
  sxh version
`

// pluginCmd runs `sxh plugin …` in the sxh-daemon binary, which links
// the extension loaders validation needs; the client links no daemon
// package (ARCH-01). It needs no running daemon.
func pluginCmd(args []string) int {
	bin, err := daemonlink.FindDaemon()
	if err != nil {
		fmt.Fprintf(os.Stderr, "sxh: plugin: sxh-daemon not found next to sxh or on PATH: %v\n", err)
		return 1
	}
	cmd := exec.Command(bin, append([]string{"plugin"}, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode()
		}
		fmt.Fprintf(os.Stderr, "sxh: plugin: %v\n", err)
		return 1
	}
	return 0
}

// listedSessions are the sessions `sxh session list` prints: without all,
// not the ones that only hold an agent hub (metadata hub_holder, HUB-27).
// Claude Code's agents view has no session of its own, so `sxh agents`
// leaves none in a listing either.
func listedSessions(sessions []map[string]any, all bool) []map[string]any {
	if all {
		return sessions
	}
	out := make([]map[string]any, 0, len(sessions))
	for _, s := range sessions {
		if md, ok := s["metadata"].(map[string]any); ok {
			if v, _ := md["hub_holder"].(string); v != "" {
				continue
			}
		}
		out = append(out, s)
	}
	return out
}
