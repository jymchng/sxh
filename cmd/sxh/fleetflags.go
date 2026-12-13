package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/cli"
	"github.com/sxh-io/sxh/internal/cli/cmdline"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// Claude Code's fleet and runner flags (owner decision OWN-038,
// knowledge 09:137), as 2.1.346 has them (live) and 2.1.337 codes them:
//
//   - `--bg --exec <command>` (or --exec=<command>) starts a background
//     shell job: a session of its own that runs the command (here a
//     shell job of sxh-daemon, session.shell {async, job}). Only --name
//     composes with it.
//   - `--hard-fail`, `-m`, `--routine`, `--nested-model-access` and
//     `--nested-model-call-budget` are no options of the session
//     program: `error: unknown option '<flag>'`, exit 1, as sxh's parser
//     answers. Claude Code's --bg dispatcher lets them through and the
//     job then fails with that same error ("exit 1 before init — error:
//     unknown option '--hard-fail'"); sxh prints the error at once.
//   - `--nested-model-access`, `--nested-model-allow` and
//     `--nested-model-call-budget` are options of `claude
//     self-hosted-runner`, which serves an organization's claude.ai
//     cloud sessions: sxh checks them with Claude Code's texts and stops
//     where Anthropic's service begins (selfHostedRunnerCommand).

// bgExec is a parsed `--bg --exec`.
type bgExec struct {
	command string
	name    string   // --name
	ignored []string // the other flags (a warning)
}

var bgExecFirstWord = regexp.MustCompile(`^(--bg$|--background$|--name(=|$)|-n)`)

// valueFlags are the root options that take a value as their next word.
func valueFlags() map[string]bool {
	out := map[string]bool{}
	for _, o := range rootOptions() {
		head, _, takes := strings.Cut(o.Flags, " <")
		if !takes || o.EqOnly {
			continue
		}
		for _, f := range strings.Split(head, ",") {
			if f = strings.TrimSpace(f); strings.HasPrefix(f, "-") {
				out[f] = true
			}
		}
	}
	return out
}

// splitBgExec takes `--exec <command>` out of a --bg command line, as
// Claude Code's background dispatcher does. Without --bg, or without
// --exec, the arguments come back unchanged (and --exec alone stays an
// unknown option).
func splitBgExec(args []string) ([]string, *bgExec, error) {
	end := len(args)
	for i, a := range args {
		if a == "--" {
			end = i
			break
		}
	}
	takes := valueFlags()
	isValue := make([]bool, len(args))
	bg, at := false, -1
	for i := 0; i < end; i++ {
		a := args[i]
		if isValue[i] {
			continue
		}
		switch {
		case a == "--bg" || a == "--background":
			bg = true
		case at < 0 && (a == "--exec" || strings.HasPrefix(a, "--exec=")):
			at = i
		case takes[a] && i+1 < len(args) && at < 0:
			isValue[i+1] = true
		}
		if at >= 0 {
			break
		}
	}
	if at < 0 {
		return args, nil, nil
	}
	if !bg {
		for _, a := range args[at+1 : end] {
			bg = bg || a == "--bg" || a == "--background"
		}
		if !bg {
			return args, nil, nil
		}
	}
	x := &bgExec{}
	rest := append([]string(nil), args[:at]...)
	if _, v, ok := strings.Cut(args[at], "="); ok {
		x.command = v
		rest = append(rest, args[at+1:]...)
	} else {
		x.command = strings.Join(args[at+1:], " ")
	}
	if strings.TrimSpace(x.command) == "" {
		return nil, nil, usagef("--exec requires a command.")
	}
	for i, a := range args[:at] {
		ahead := !isValue[i] && !strings.HasPrefix(a, "-")
		if i == 0 {
			ahead = !bgExecFirstWord.MatchString(a)
		}
		if ahead {
			return nil, nil, usagef("--exec can't follow %q, so nothing was started. Remove it, also if an alias adds it: sxh --bg --exec <command>", a)
		}
	}
	kept := []string{"--bg"}
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		if i < len(isValue) && i < at && isValue[i] {
			continue
		}
		switch {
		case a == "--bg" || a == "--background":
		case a == "--name" || a == "-n":
			if i+1 < len(rest) {
				x.name = rest[i+1]
				i++
			}
		case strings.HasPrefix(a, "--name="):
			x.name = strings.TrimPrefix(a, "--name=")
		case strings.HasPrefix(a, "-n") && !strings.HasPrefix(a, "--"):
			x.name = a[2:]
		case a == "-p" || a == "--print":
			return nil, nil, usagef("%s", bgPrintConflict)
		case strings.HasPrefix(a, "-") && a != "--":
			x.ignored = append(x.ignored, a)
		}
	}
	if x.name != "" {
		kept = append(kept, "--name", x.name)
	}
	return kept, x, nil
}

// backgroundExec runs `sxh --bg --exec <command>`: a new session whose
// shell job is the command. It prints Claude Code's lines, with the
// name or the command after the id.
func backgroundExec(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, o *options, workspace string, stdout, stderr io.Writer) int {
	x := o.bgExec
	if len(x.ignored) > 0 {
		fmt.Fprintf(stderr, "warning: --exec ignores %s (only --name composes)\n", strings.Join(x.ignored, " "))
	}
	if !caps.Gate(daemonlink.GateShellAsync) {
		fmt.Fprintln(stderr, "sxh: --exec needs a sxh-daemon with shell jobs (feature shell_async); update the daemon")
		return exitError
	}
	label := x.name
	if label == "" {
		label = x.command
	}
	sel := selection{name: firstLine(label), workspace: workspace, gate: caps.Gate, untrustedOK: o.ignoreTrust}
	sid, code, err := selectSession(ctx, link, sel, nil, stderr)
	if untrusted(err) {
		fmt.Fprintf(stderr, "Workspace not trusted. Run `sxh` in %s once and accept the trust prompt, then retry.\n", workspace)
		return exitError
	}
	if err != nil {
		fmt.Fprintln(stderr, "sxh:", err)
		return code
	}
	if _, err := link.Attach(ctx, sid, daemonlink.RoleController); err != nil {
		fmt.Fprintln(stderr, "sxh: attach:", err)
		return exitError
	}
	defer func() { _ = link.Detach(context.Background(), sid) }()
	upd := map[string]any{"session_id": sid, "metadata": map[string]string{cli.MetaBackground: cli.BackgroundRunning}}
	if err := link.Call(ctx, "session.update", upd, nil); err != nil {
		o.debug.logf("session", "--bg --exec: session.update: %v", err)
	}
	params := map[string]any{"session_id": sid, "command": x.command, "idempotency_key": newKey(), "async": true}
	if caps.Gate(daemonlink.GateShellTerminal) {
		params["job"] = true
	}
	if err := link.Call(ctx, "session.shell", params, nil); err != nil {
		fmt.Fprintln(stderr, "sxh: --exec:", err)
		return exitError
	}
	fmt.Fprint(stdout, backgroundedText(runtimedir.SessionShort(sid), firstLine(label)))
	return exitOK
}

// The self-hosted runner's limits and texts (Claude Code 2.1.346, live).
const (
	runnerBudgetMax    = 999999999
	runnerUsage        = "Run 'sxh self-hosted-runner --help' for usage."
	runnerNeedsAllow   = "--nested-model-access needs a list of models: set --nested-model-allow <models> or SELF_HOSTED_RUNNER_NESTED_MODEL_ALLOW to the comma-separated ids that a nested sxh may use, for example <model-id>,<prefix>*. Name every model that it uses: its main model, its small model for side tasks, and any subagent, fallback or advisor model. The runner forwards calls only to listed models, because it does not apply managed settings' model restrictions or ask before a model billed to usage credits."
	runnerNoSecret     = "No environment secret provided. Use --environment-secret-file or set SELF_HOSTED_RUNNER_ENVIRONMENT_SECRET."
	runnerNotAvailable = "sxh cannot start a self-hosted runner: a runner serves an organization's claude.ai cloud sessions, which are Anthropic's service. sxh sessions run in sxh-daemon on this machine (sxh --bg, sxh agents)."
	// exitRunnerUsage is the runner's status for a refused command line.
	exitRunnerUsage = 2
)

// selfHostedRunnerCommand is `sxh self-hosted-runner`: Claude Code's
// command of that name, up to where Anthropic's cloud begins. The
// nested-model options are checked as Claude Code checks them (the
// budget's range, the allow list --nested-model-access needs, no
// proxy-authorization beside it), then the environment secret is asked
// for, and a command line that passes all of it is refused: there is no
// service for the runner to register with.
func selfHostedRunnerCommand() *cmdline.Command {
	return &cmdline.Command{
		Name: "self-hosted-runner", Hidden: true,
		Summary: "Not available in sxh: runs an organization's Claude Code cloud sessions on this computer",
		Desc:    "A self-hosted runner runs an organization's Claude Code cloud sessions on this computer. sxh has no cloud sessions: its sessions run in sxh-daemon on this machine. The options are checked as Claude Code checks them, then the command stops.",
		Options: []*cmdline.Option{
			{Flags: "--environment-secret-file <path>", Desc: "Path to environment secret file (or set SELF_HOSTED_RUNNER_ENVIRONMENT_SECRET)"},
			{Flags: "--nested-model-access", Desc: "Let a nested sxh in a session call models through the runner [env: SELF_HOSTED_RUNNER_NESTED_MODEL_ACCESS]"},
			{Flags: "--nested-model-allow <models>", Desc: "Comma-separated model ids (or <prefix>*) a nested sxh may use [env: SELF_HOSTED_RUNNER_NESTED_MODEL_ALLOW]"},
			{Flags: "--nested-model-call-budget <n>", Desc: "Model calls a nested sxh may make per session, 0 to 999999999 [env: SELF_HOSTED_RUNNER_NESTED_MODEL_CALL_BUDGET]"},
			{Flags: "--proxy-authorization-command <shell command>", Desc: "Not with --nested-model-access"},
			{Flags: "--proxy-authorization-file <path>", Desc: "Not with --nested-model-access"},
		},
		Run: func(p *cmdline.Parsed) int { return selfHostedRunner(p, os.Getenv, os.Stderr) },
	}
}

func selfHostedRunner(p *cmdline.Parsed, getenv func(string) string, stderr io.Writer) int {
	fail := func(msg string) int {
		fmt.Fprintf(stderr, "error: %s\n%s\n", msg, runnerUsage)
		return exitRunnerUsage
	}
	value := func(flag, env string) (string, bool) {
		if p.Has(flag) {
			return p.String(flag), true
		}
		v := getenv(env)
		return v, v != ""
	}
	if v, ok := value("nested-model-call-budget", "SELF_HOSTED_RUNNER_NESTED_MODEL_CALL_BUDGET"); ok {
		name := "--nested-model-call-budget"
		if !p.Has("nested-model-call-budget") {
			name = "SELF_HOSTED_RUNNER_NESTED_MODEL_CALL_BUDGET"
		}
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || n < 0 || n > runnerBudgetMax || strings.TrimSpace(v) != strconv.Itoa(n) {
			return fail(fmt.Sprintf("%s must be a whole number from 0 to %d (got: %q)", name, runnerBudgetMax, v))
		}
	}
	access := p.Has("nested-model-access") || runnerEnvOn(getenv("SELF_HOSTED_RUNNER_NESTED_MODEL_ACCESS"))
	if access {
		if v, _ := value("nested-model-allow", "SELF_HOSTED_RUNNER_NESTED_MODEL_ALLOW"); strings.TrimSpace(v) == "" {
			return fail(runnerNeedsAllow)
		}
		if p.Has("proxy-authorization-command") || p.Has("proxy-authorization-file") ||
			getenv("SELF_HOSTED_RUNNER_PROXY_AUTHORIZATION_COMMAND") != "" || getenv("SELF_HOSTED_RUNNER_PROXY_AUTHORIZATION_FILE") != "" {
			return fail("--nested-model-access cannot be combined with --proxy-authorization-command / --proxy-authorization-file: the runner might send nested model calls past that proxy. Remove one of the two.")
		}
		if getenv("ANTHROPIC_UNIX_SOCKET") != "" {
			return fail("--nested-model-access cannot be used while ANTHROPIC_UNIX_SOCKET is set in the runner's environment: sessions would send their model calls through that socket, but the runner would send nested model calls straight to Anthropic's API. Unset ANTHROPIC_UNIX_SOCKET or turn off --nested-model-access.")
		}
	}
	if _, ok := value("environment-secret-file", "SELF_HOSTED_RUNNER_ENVIRONMENT_SECRET"); !ok {
		return fail(runnerNoSecret)
	}
	return fail(runnerNotAvailable)
}

// runnerEnvOn is Claude Code's reading of a boolean variable (unset is off).
func runnerEnvOn(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}
