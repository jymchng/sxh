package main

import (
	"fmt"
	"github.com/sxh-io/sxh/internal/config"
	"io"
	"os"
	"strings"

	"github.com/sxh-io/sxh/internal/cli"
)

// dispatch chooses between the two faces of the sxh binary. When the
// first argument is a subcommand name (daemon, session, turn, events,
// worker, permission, config, plugin, version) the command-line client runs;
// anything else (no arguments, flags, a prompt) starts the terminal UI.
//
// Only the first argument is examined, so a prompt that equals a
// subcommand name is sent by putting anything before it: `sxh -- session`
// or after a flag, `sxh -n scratch session`. The exception is the two
// flags that name the daemon, --daemon-settings and --socket: written before a
// subcommand (`sxh --daemon-settings s.json daemon stop`) they apply to it
// instead of starting the terminal UI with the subcommand as its prompt.
func dispatch(args []string) int {
	if env, rest, ok := leadingDaemonFlags(args); ok && isCommand(rest) {
		if !informational(rest) && !migrateHome(os.Stderr) {
			return exitError
		}
		for k, v := range env {
			_ = os.Setenv(k, v)
		}
		return cli.Run(rest)
	}
	if isCommand(args) {
		if !informational(args) && !migrateHome(os.Stderr) {
			return exitError
		}
		return cli.Run(args)
	}
	// The terminal UI moves the files after it read its flags (run):
	// -h and --version never touch the user's directories.
	return run(args)
}

// informational reports whether a command only prints what the binary
// is (its version, its usage). Such a command reads none of the user's
// files, so it does not move the files of earlier versions either.
func informational(args []string) bool {
	if len(args) > 0 && (args[0] == "version" || args[0] == "help") {
		return true
	}
	if len(args) > 1 && args[1] == "help" { // sxh profile help
		return true
	}
	for _, a := range args {
		switch a {
		case "-h", "-help", "--help":
			return true
		case "--":
			return false
		}
	}
	return false
}

// leadingDaemonFlags strips the --daemon-settings/--socket flags (either
// dash form, "flag value" or "flag=value") that start args and returns
// them as the environment the command-line client reads
// (SXH_DAEMON_SETTINGS, SXH_SOCKET_PATH) with the arguments that follow. ok is false when args
// start with anything else or a flag has no value.
func leadingDaemonFlags(args []string) (env map[string]string, rest []string, ok bool) {
	vars := map[string]string{"daemon-settings": config.EnvSettings, "socket": "SXH_SOCKET_PATH"}
	env = map[string]string{}
	for len(args) > 0 {
		name, val, hasVal := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(args[0], "-"), "-"), "=")
		key, known := vars[name]
		if !known || !strings.HasPrefix(args[0], "-") {
			break
		}
		if !hasVal {
			if len(args) < 2 {
				return nil, nil, false
			}
			val, args = args[1], args[1:]
		}
		if val == "" {
			return nil, nil, false
		}
		env[key] = val
		args = args[1:]
	}
	return env, args, len(env) > 0
}

// isCommand reports whether args select a subcommand.
func isCommand(args []string) bool { return len(args) > 0 && cli.IsCommand(args[0]) }

// usageHeader is the first part of `sxh --help`: both faces, then the
// subcommands. The terminal UI flags follow it.
func usageHeader(w io.Writer) {
	fmt.Fprint(w, `sxh — durable, multi-client coding agent

Usage:
  sxh [flags] [prompt]     start the terminal UI (optionally with a first prompt)
  sxh agents               start the terminal UI on the agent hub
  sxh <command> [args]     run a command

`)
	fmt.Fprint(w, cli.Usage)
	fmt.Fprint(w, `
A prompt that is also a command name goes after "--" or after the flags:
  sxh -- session
  sxh -n scratch "session"
--daemon-settings and --socket may also come before a command and apply to it:
  sxh --daemon-settings s.json daemon stop

Terminal UI flags:
`)
}
