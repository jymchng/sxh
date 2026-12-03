package main

import (
	"fmt"
	"io"

	"github.com/sxh-io/sxh/internal/cli"
)

// dispatch chooses between the two faces of the sxh binary. When the
// first argument is a subcommand name (daemon, session, turn, events,
// worker, permission, config, plugin, version) the command-line client runs;
// anything else (no arguments, flags, a prompt) starts the terminal UI.
//
// Only the first argument is examined, so a prompt that equals a
// subcommand name is sent by putting anything before it: `sxh -- session`
// or after a flag, `sxh -n scratch session`.
func dispatch(args []string) int {
	if isCommand(args) {
		return cli.Run(args)
	}
	return run(args)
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

Terminal UI flags:
`)
}
