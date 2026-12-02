// Command sxh is the sxh CLI. It is a thin client: every command
// communicates with the daemon through the public protocol — the CLI
// contains no execution implementation.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/version"
	"github.com/sxh-io/sxh/pkg/client"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	cfg, cfgErr := config.Load(os.Getenv("SXH_CONFIG"), nil)
	if cfgErr != nil {
		fatal("config: %v", cfgErr)
	}

	cmd := os.Args[1]
	args := os.Args[2:]
	switch cmd {
	case "daemon":
		daemonCmd(ctx, cfg, args)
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
	case "config":
		configCmd(args)
	case "version":
		fmt.Println(version.Full())
	default:
		usage()
		os.Exit(2)
	}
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

func daemonCmd(ctx context.Context, cfg *config.Config, args []string) {
	sub := ""
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "start":
		exe, err := os.Executable()
		if err != nil {
			fatal("%v", err)
		}
		daemonBin := filepath.Join(filepath.Dir(exe), "sxhd")
		if _, err := os.Stat(daemonBin); err != nil {
			daemonBin, err = exec.LookPath("sxhd")
			if err != nil {
				fatal("sxhd not found next to sxh or in PATH")
			}
		}
		proc := exec.Command(daemonBin, args[1:]...)
		proc.Stdout = os.Stdout
		proc.Stderr = os.Stderr
		proc.Env = os.Environ()
		if err := proc.Start(); err != nil {
			fatal("start: %v", err)
		}
		// Wait for the socket to answer health checks.
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			c, err := client.DialUnix(ctx, cfg.Socket.Path, client.Options{})
			if err == nil {
				if _, err := c.Health(ctx); err == nil {
					_ = c.Close()
					fmt.Println("sxh daemon started, socket:", cfg.Socket.Path)
					return
				}
				_ = c.Close()
			}
			time.Sleep(150 * time.Millisecond)
		}
		fatal("daemon did not become healthy in time")
	case "stop":
		pidPath := filepath.Join(cfg.DataDir, "sxh.pid")
		raw, err := os.ReadFile(pidPath)
		if err != nil {
			fatal("pid file: %v (daemon not started here?)", err)
		}
		pid, err := strconv.Atoi(string(trimSpace(raw)))
		if err != nil {
			fatal("pid file corrupt: %v", err)
		}
		proc, err := os.FindProcess(pid)
		if err != nil {
			fatal("%v", err)
		}
		if err := proc.Signal(syscall.SIGTERM); err != nil {
			fatal("signal: %v", err)
		}
		fmt.Println("sxh daemon stopping, pid:", pid)
	case "status":
		c := dial(ctx, cfg)
		defer c.Close()
		h, err := c.Health(ctx)
		if err != nil {
			fatal("health: %v", err)
		}
		printJSON(h)
	default:
		fmt.Println("usage: sxh daemon start|stop|status")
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
		must(c.Do(ctx, "session.create", map[string]any{"name": *name, "workspace_path": *ws}, &out))
		printJSON(out)
	case "list":
		_ = fs.Parse(args[1:])
		c := dial(ctx, cfg)
		defer c.Close()
		var out struct {
			Sessions []map[string]any `json:"sessions"`
		}
		must(c.Do(ctx, "session.list", map[string]any{}, &out))
		printJSON(out.Sessions)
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

func configCmd(args []string) {
	fs := flag.NewFlagSet("config", flag.ExitOnError)
	path := fs.String("config", "", "configuration file")
	_ = fs.Parse(args)
	if fs.NArg() == 0 || fs.Arg(0) != "validate" {
		fmt.Println("usage: sxh config validate [--config path]")
		os.Exit(2)
	}
	if _, err := config.Load(*path, nil); err != nil {
		fatal("invalid: %v", err)
	}
	fmt.Println("configuration OK")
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

func usage() {
	fmt.Print(`sxh — durable, multi-client autonomous coding-agent runtime

Usage:
  sxh daemon start|stop|status       manage the local daemon
  sxh session create|list|get|attach|archive
  sxh turn submit|cancel
  sxh events replay|subscribe
  sxh worker list
  sxh permission list|approve|deny
  sxh config validate
  sxh version
`)
}
