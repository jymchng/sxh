package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"

	"github.com/sxh-io/sxh/internal/cli/cmdline"
)

// Claude Code 2.1.337's commands that have no daemon behind them, or
// whose service sxh does not have (docs/cli.md "Commands"). Each keeps
// Claude Code's name, arguments, options and help; a command whose
// service sxh lacks answers with one line saying so and exit status 1.

// acceptProgramCommand is `accept-program [path]`. Claude Code pins the
// path of the programs it starts itself (git, bwrap) and asks before
// running a moved one; sxh starts programs through PATH under the
// permission rules and keeps no such list, so there is never anything
// to accept. The answers are Claude Code's own for that case.
func acceptProgramCommand() *cmdline.Command {
	return &cmdline.Command{
		Name: "accept-program", StrictArgs: true, Args: []cmdline.Arg{{Name: "[path]"}},
		Summary: "Let sxh run a moved or newly installed program, such as git or bwrap. With no path, list what changed.",
		Run: func(p *cmdline.Parsed) int {
			if len(p.Args) == 0 {
				fmt.Println("Nothing to accept.")
				return 0
			}
			fmt.Fprintf(os.Stderr, "Nothing was saved: on this system sxh doesn't use a saved path for %s.\n", filepath.Base(p.Args[0]))
			return 1
		},
	}
}

// autoModeCommand is `auto-mode` (automode.go, which parses its own
// subcommands and prints Claude Code's help page).
func autoModeCommand() *cmdline.Command {
	return &cmdline.Command{
		Name: "auto-mode", Raw: true, Summary: "Inspect or reset auto mode configuration",
		Run: func(p *cmdline.Parsed) int {
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
			defer stop()
			return autoModeCmd(ctx, p.Args, os.Stdin, os.Stdout, os.Stderr)
		},
	}
}

// pluginCommand is `plugin|plugins`, run by sxh-daemon's plugin command
// (pluginCmd), which has Claude Code's subcommands.
func pluginCommand() *cmdline.Command {
	return &cmdline.Command{
		Name: "plugin", Aliases: []string{"plugins"}, Raw: true, Summary: "Manage sxh plugins",
		Run: func(p *cmdline.Parsed) int { return pluginCmd(p.Args) },
	}
}

// gatewayCommand is `gateway`: Claude Code's enterprise auth and
// telemetry gateway. sxh talks to model providers directly (each with
// its own key source), so there is no gateway to run.
func gatewayCommand() *cmdline.Command {
	c := unavailable(&cmdline.Command{
		Name: "gateway", Summary: "Run the enterprise auth/telemetry gateway",
		Options: []*cmdline.Option{
			opt("--check <checks...>", "Run these checks (comma or space-separated) and exit without starting. Available: config"),
			opt("--config <path>", "Path to gateway YAML config"),
		},
	}, "sxh has no enterprise gateway: sxh-daemon calls each provider directly, with the key source of its entry under \"providers\" in ~/.sxh/settings.json")
	refuse := c.Run
	c.Run = func(p *cmdline.Parsed) int {
		if !p.Has("config") {
			// commander's check of the required option comes first.
			fmt.Fprintln(os.Stderr, "error: required option '--config <path>' not specified")
			return 1
		}
		return refuse(p)
	}
	return c
}

// importCommand is `import [source]`. In Claude Code the command only
// points at the /import dialog of an interactive session; sxh has no
// importer for other agents' configuration.
func importCommand() *cmdline.Command {
	c := &cmdline.Command{
		Name: "import", Args: []cmdline.Arg{{Name: "[source]", Desc: "Which agent to import from (codex, gemini, cursor)"}},
		Summary: "Import config from another AI coding agent into sxh",
		Options: []*cmdline.Option{
			opt("--dry-run", "Show what would be imported without writing anything"),
			{Flags: "--yes", Desc: "Skip the interactive picker. In non-interactive mode, pass --yes=<digest> from the `/import` preview.", EqOnly: true},
		},
	}
	c.Run = func(*cmdline.Parsed) int {
		// Claude Code 2.1.339's own text: the command is not built yet.
		fmt.Fprintln(os.Stderr, "`sxh import` is not yet available in this build. Run `sxh` and use /mcp or edit ~/.sxh/settings.json directly.")
		return 1
	}
	return c
}

// setupTokenCommand is `setup-token`: a long-lived token of a Claude
// subscription. sxh has no account sign-in.
func setupTokenCommand() *cmdline.Command {
	return unavailable(&cmdline.Command{
		Name: "setup-token", StrictArgs: true, Summary: "Set up a long-lived authentication token (requires Claude subscription)",
	}, noSignIn)
}

// ultrareviewCommand is `ultrareview [target]`: a review run on
// Anthropic's cloud. sxh has no cloud sessions.
func ultrareviewCommand() *cmdline.Command {
	return unavailable(&cmdline.Command{
		Name: "ultrareview", Args: []cmdline.Arg{{Name: "[target]"}}, Usage: "[target] [options]",
		Summary: "Run a cloud-hosted multi-agent code review of the current branch (or a PR number / base branch) and print the findings",
		Options: []*cmdline.Option{
			opt("--json", "Print the raw bugs.json payload instead of formatted findings"),
			opt("--no-post", "Don't post the findings to the PR (the default)"),
			opt("--post", "Post the finished review's findings to the PR as you (PR targets only; one plain comment, not a review)"),
			{Flags: "--timeout <minutes>", Desc: "Maximum minutes to wait for the review to finish", Extra: "default: 45"},
			opt("--trust-workspace", "Trust the current folder for this run only, without asking (for scripts and CI). Takes no value: put a PR number or base branch before it. Use it only on folders you trust: the folder's git configuration and sxh project settings can run programs"),
		},
	}, "sxh has no cloud sessions to run a review on; ask for a review in a session (for example with a review skill)")
}
