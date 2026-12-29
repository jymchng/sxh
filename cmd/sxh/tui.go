// Command sxh is the full-screen terminal client for sxh-daemon (docs/tui).
// Sessions are daemon-owned: quitting never stops them.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sxh-io/sxh/internal/cli"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/credstore"
	"github.com/sxh-io/sxh/internal/devprof"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/mattn/go-isatty"
	"golang.org/x/sys/unix"

	"github.com/sxh-io/sxh/internal/cli/cmdline"

	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/tui/app"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
	"github.com/sxh-io/sxh/internal/version"
)

// Exit codes (D15).
const (
	exitOK    = 0
	exitError = 1
	// exitNotFound: `-c`/`-r` found no session; Claude Code 2.1.339
	// exits 1 ("No conversation found to continue", captured 2026-12-10).
	exitNotFound = 1
	// exitTurnFailed: a -p turn failed; Claude Code prints the error as
	// the result and exits 1 (D15's 10 is superseded).
	exitTurnFailed  = 1
	exitNeedsApprov = 11
	exitHangup      = 129
	// exitTerminated: SIGTERM in -p (Claude Code: 143, no result).
	exitTerminated = 143
)

// optValue is an option with an optional value: `-r` alone or `-r <id>`.
type optValue struct {
	set bool
	val string
}

type options struct {
	cont        bool
	resume      optValue
	worktree    optValue // -w [name]: a new session in a new git worktree
	effort      string
	addDirs     []string
	forkSession bool
	// allowAccountSwitch: --allow-account-switch, print mode resumes a
	// session that began with another API key.
	allowAccountSwitch bool
	noShellEnv         bool // --no-shell-env: do not pass the launch environment (launchenv.go)
	role               string
	name               string
	workspace          string
	model              string
	permMode           string // the daemon's name: "default" for --permission-mode manual
	permModeFlag       bool   // --permission-mode was given
	skipPerms          bool
	allowSkip          bool
	socket             string
	// daemonSocket is the socket the client connected to (the init
	// message's messaging_socket_path in print mode).
	daemonSocket string
	config       string
	noAutostart  bool
	reduced      bool
	motion       string
	theme        string
	linear       bool
	print        bool
	// setupFrom: the session's event sequence before the launch's Setup
	// hooks ran (runSetupHooks, print mode): the run writes their lines.
	setupFrom    *int64
	setupTrigger string // "init" or "maintenance": the name of the hooks' lines (Setup:init)
	// bgExec: `--bg --exec <command>`, a background shell job
	// (fleetflags.go).
	bgExec *bgExec
	// bgStartError: `sxh --bg` with an option the session program
	// refuses (OWN-050): the detail of the session that failed before it
	// started, and bgStartErrText the parser's error (fleetflags.go).
	bgStartError, bgStartErrText string
	// printPrompt is the print-mode input read before the daemon is
	// reached (printInputRead): the prompt argument and piped stdin.
	printPrompt    string
	printInputRead bool
	// printPiped: print mode read part of its input from piped stdin.
	printPiped bool
	// toolListPrompt: what looks like a prompt read as the last value of
	// a tool list flag (toolListPromptOf).
	toolListPrompt, toolListFlag string

	version bool
	// hub starts the terminal UI on the agent hub (`sxh agents`).
	hub          bool
	hubIfAllowed bool // --agents-view-if-allowed: the hub unless the agent view is off
	// bare: `sxh` was run with no argument at all; only then does
	// defaultToAgentsView open the agents view (Claude Code 2.1.337).
	bare          bool
	args          []string
	settingsFlags // --profile, --settings, --setting-sources (profile.go)
	launchFlags   // the rest of Claude Code's options (launchflags.go)
	// parsed is the command line as given, for the checks that need to
	// know whether an option was present.
	parsed *cmdline.Parsed
}

// errHelp is parseFlags' error when it printed the help page.
var errHelp = errors.New("help requested")

// errVersion is parseFlags' error when it printed the version.
var errVersion = errors.New("version requested")

// usageError is a command-line error with its full text; the launch
// prints it and exits with status 1, as Claude Code does.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

func usagef(format string, args ...any) error { return &usageError{msg: fmt.Sprintf(format, args...)} }

// movedCommands are the words Claude Code 2.1.346 answers with the
// command that took their place instead of starting a session (live:
// `claude login`, `claude logout`, also with more words after them;
// `status`, `help` and `code` still start a session at a terminal).
var movedCommands = map[string]string{"login": "auth login", "logout": "auth logout"}

// stdoutIsTerminal reports whether stdout is a terminal (a variable for
// the tests).
var stdoutIsTerminal = func() bool { return isatty.IsTerminal(os.Stdout.Fd()) }

// crossGlyph is the cross of the unknown-command answer: Claude Code's
// figures.cross, "✘", and "×" on the Linux console (TERM=linux), which
// has no such glyph (live 2.1.346, both).
func crossGlyph() string {
	if os.Getenv("TERM") == "linux" {
		return "×"
	}
	return "✘"
}

// parseFlags parses the arguments of `sxh [options] [prompt]` (no
// subcommand). Help and the version go to out; a wrong command line is
// returned as an error whose text is the message to print.
func parseFlags(args []string, out io.Writer) (*options, error) {
	root := rootCommand()
	root.Commands = nil // every word is the prompt here
	args, bgx, err := splitBgExec(args)
	if err != nil {
		return nil, err
	}
	p, err := root.Parse(args)
	startErr, startText := "", ""
	if rest, detail, ok := bgStartFailure(root, args, err); ok {
		startErr, startText = detail, err.Error()
		p, err = root.Parse(rest)
	}
	if err != nil {
		return nil, err
	}
	o, err := optionsOf(p, out)
	if o != nil {
		o.bare = len(args) == 0
		o.bgExec = bgx
		o.bgStartError, o.bgStartErrText = startErr, startText
		o.toolListPrompt, o.toolListFlag = toolListPromptOf(args)
	}
	return o, err
}

// optionsOf turns the parsed root options into the launch options,
// with Claude Code's validation (study 2.1).
func optionsOf(p *cmdline.Parsed, out io.Writer) (*options, error) {
	if p.Help {
		fmt.Fprint(out, p.Command.Help(helpWidth(out)))
		return nil, errHelp
	}
	if p.Has("version") {
		fmt.Fprintln(out, versionLine())
		return nil, errVersion
	}
	o := &options{parsed: p, args: p.Args}
	launchResumeFlags = resumeFlags(p)
	o.cont = p.Has("continue")
	o.resume = optValue{set: p.Has("resume"), val: p.String("resume")}
	o.worktree = optValue{set: p.Has("worktree"), val: p.String("worktree")}
	o.forkSession = p.Has("fork-session")
	o.allowAccountSwitch = p.Has("allow-account-switch")
	o.name = p.String("name")
	o.workspace = p.String("workspace")
	o.model = p.String("model")
	o.addDirs = p.Strings("add-dir")
	o.skipPerms = p.Has("dangerously-skip-permissions")
	o.allowSkip = p.Has("allow-dangerously-skip-permissions")
	o.noShellEnv = p.Has("no-shell-env")
	o.socket = p.String("socket")
	o.config = p.String("daemon-settings")
	o.noAutostart = p.Has("no-autostart")
	o.reduced = p.Has("reduced-motion")
	o.motion = p.String("motion")
	o.theme = p.String("theme")
	o.linear = p.Has("linear") || p.Has("ax-screen-reader") || p.Has("screen-reader")
	o.print = p.Has("print")
	// Flags Claude Code reads from argv outside its option table
	// (2.1.339, captured). --teammate-mode, --task-budget and
	// --messaging-socket-path are accepted here without an effect of
	// their own: the TUI reads --teammate-mode from the command line
	// for its agent teams (internal/tui/app/teammate_panes.go), sxh has
	// no task budget, and its sessions message through sxh-daemon.
	if p.Has("handle-uri") {
		// dispatch handles --handle-uri <uri> before the options are parsed;
		// what reaches here has no link.
		if _, err := parseDeepLink(p.String("handle-uri")); err != nil {
			return nil, usagef("Deep link error: %v", err)
		}
		return nil, usagef("Deep link error: --handle-uri is handled by `sxh --handle-uri <uri>` alone")
	}
	if p.Has("tree-ready-file") && p.String("project-config-root") == "" {
		return nil, usagef("Error: --tree-ready-file requires a --project-config-root outside the working directory")
	}
	if p.Has("agents-view-if-allowed") {
		if o.print {
			return nil, usagef("'sxh agents' requires an interactive terminal (output is piped or redirected) — use 'sxh agents --json' for a machine-readable list.")
		}
		o.hubIfAllowed = true
	}
	if !o.print && len(p.Args) > 0 {
		// A first word one letter away from a subcommand is a typo, not
		// a prompt (Claude Code 2.1.339, captured: `claude updat`); so
		// are `login` and `logout`, which name `auth login` and `auth
		// logout` (Claude Code 2.1.345; live 2.1.346).
		near := ""
		if stdoutIsTerminal() {
			// Not at a terminal the word gets removedWord's notice.
			near = movedCommands[p.Args[0]]
		}
		if near == "" {
			near = rootCommand().NearCommand(p.Args[0])
		}
		if near != "" {
			return nil, usagef("%s unknown command %q\n  └ Did you mean sxh %s?\n\nRun sxh --help to list commands, or sxh -p %q to send as a prompt.", crossGlyph(), p.Args[0], near, p.Args[0])
		}
	}
	o.role = "approver"
	if p.Has("role") {
		o.role = p.String("role")
	}
	if p.Has("permission-mode") {
		o.permMode = p.String("permission-mode")
		o.permModeFlag = true
		if o.permMode == "manual" {
			o.permMode = "default" // the flag's name of the default mode
		}
	}
	if p.Has("effort") {
		o.effort = effortLevel(p.String("effort"))
	}
	if p.Has("profile") {
		o.profile, o.profileSet = strings.TrimSpace(p.String("profile")), true
	}
	o.settings = p.String("settings")
	o.managed = strings.TrimSpace(p.String("managed-settings"))
	if o.managed != "" {
		var m map[string]json.RawMessage
		if json.Unmarshal([]byte(o.managed), &m) != nil || m == nil {
			return nil, usagef("Error: Invalid JSON provided to --managed-settings")
		}
	}
	if p.Has("setting-sources") {
		o.sources, o.sourcesSet = p.String("setting-sources"), true
	}
	if err := o.launchFlags.read(p); err != nil {
		return nil, err
	}
	if o.planRequired && o.permMode == "" && !o.skipPerms {
		// Plan mode is required before implementation: start in it.
		o.permMode = "plan"
	}
	if o.print && o.role == "observer" {
		return nil, usagef("Error: --role observer cannot send a prompt (--print)")
	}
	return o, nil
}

// versionLine is `sxh --version`: Claude Code's shape, `2.1.337 (Claude
// Code)`, with sxh's name.
func versionLine() string { return version.String() + " (sxh)" }

// helpWidth is the width help is wrapped to: the terminal's when out is
// one, else commander's 80.
func helpWidth(out io.Writer) int {
	if f, ok := out.(*os.File); ok && isatty.IsTerminal(f.Fd()) {
		if ws, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ); err == nil && ws.Col > 0 {
			return int(ws.Col)
		}
	}
	return cmdline.HelpWidth
}

func main() {
	envx.ApplyTmpDir()
	// A key stored with `sxh auth set` selects its provider when none
	// is configured (config.LoadRuntime), as in sxh-daemon.
	config.StoredKey = credstore.Probe
	// SXH_CPUPROFILE and SXH_TRACE (docs/troubleshooting.md): profiles of
	// the whole run, for lag reports.
	devprof.Start(os.Stderr)
	args, err := argsFromEnv(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		devprof.Stop()
		os.Exit(exitError)
	}
	code := dispatch(args)
	devprof.Stop()
	os.Exit(code)
}

// run starts the terminal UI (or the headless run) for the arguments of
// `sxh [options] [prompt]`.
func run(args []string) int {
	o, err := parseFlags(args, os.Stdout)
	if code, done := parseOutcome(err); done {
		return code
	}
	return launch(o)
}

// parseOutcome maps a parse result to the exit status: help and the
// version exit 0, a wrong command line prints its message and exits 1
// (commander's status, which Claude Code keeps).
func parseOutcome(err error) (code int, done bool) {
	switch {
	case err == nil:
		return 0, false
	case errors.Is(err, errHelp), errors.Is(err, errVersion):
		return exitOK, true
	}
	fmt.Fprintln(os.Stderr, err.Error())
	return exitError, true
}

// launch runs sxh with parsed options.
func launch(o *options) int {
	// Until the version policy answered (launchGate, PERF-BOOT-02),
	// every message waits for it, and a refusal ends the launch first.
	if refuseNoService(o.parsed, launchStderr()) {
		return exitError
	}
	if code, done := o.launchFlags.before(o); done {
		if launchGate.refused() {
			return exitError
		}
		return code
	}
	if wantsBypass(o) && rootOutsideSandbox() && !daemonAllowsBypass(o.config) {
		// Claude Code 2.1.337 refuses the same way (its message, exit 1).
		fmt.Fprintln(launchStderr(), "--dangerously-skip-permissions cannot be used with root/sudo privileges for security reasons")
		return exitError
	}
	// The system's Reduce Motion setting is read beside the launch's
	// requests (two commands on Linux); configFrom joins the answer.
	prefs.WarmSystemReducedMotion()
	cfgDir := sxhConfigDir()
	// Preferences come from the settings files, through the daemon
	// (config.go); a tui.json left from sxh up to 0.1.28 is not read.
	userHome, _ := os.UserHomeDir()
	formerNotes := formerFileNotes(cfgDir, userHome)
	for _, n := range formerNotes {
		fmt.Fprintln(launchStderr(), "sxh: warning: "+n)
	}
	// The file sxh reads paths from is the file an autostarted daemon gets.
	o.config = config.ResolvePath(o.config)
	socket, dataDir, perr := daemonPaths(o.config, o.socket)
	o.daemonSocket = socket
	if perr != nil {
		fmt.Fprintln(launchStderr(), "sxh: warning:", perr)
	}
	if launchGate.refusedEarly() {
		return exitError
	}
	workspace := o.workspace
	if workspace == "" {
		workspace, _ = os.Getwd()
	}
	if abs, err := filepath.Abs(workspace); err == nil {
		workspace = abs
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	clientID := clientIdentity()
	autostart := autostartPref(cfgDir)
	ectx, ecancel := context.WithCancel(ctx)
	defer ecancel()
	progressRows := 0
	start := daemonlink.AutostartOptions{
		Socket: socket, DataDir: dataDir, ConfigPath: o.config, ClientID: clientID,
		Disabled: o.noAutostart || !autostart,
		Progress: func(msg string) {
			if launchGate.refused() {
				ecancel() // refused: no daemon is started
				return
			}
			fmt.Fprintln(os.Stderr, msg)
			progressRows++
		},
		// A daemon older than this sxh restarts in place on its new
		// binary, keeping its sockets (attached clients carry on).
		Upgrade: true, Version: version.String(),
		ProcessWrapper: config.ProcessWrapperSetting(o.config),
	}
	logFrom := daemonLogSize(dataDir)
	err := daemonlink.EnsureDaemon(ectx, start)
	ecancel()
	if err != nil {
		if launchGate.refused() {
			return exitError
		}
		fmt.Fprintln(os.Stderr, "sxh:", startFailure(err, logFrom))
		return exitError
	}
	// Started: the "Starting sxh-daemon…" rows go, so the first screen
	// is Claude Code's (which has no daemon to wait for).
	eraseProgressRows(os.Stderr, progressRows)
	lo := daemonlink.Options{Socket: socket, ClientID: clientID, ModelRequesting: o.print}
	if !start.Disabled {
		// A daemon that dies under the TUI (a crash, kill -9) is started
		// again; it binds the session sockets at the same paths.
		respawn := start
		respawn.Progress, respawn.Upgrade = nil, false
		lo.Respawn = func(ctx context.Context) error { return daemonlink.EnsureDaemon(ctx, respawn) }
	}
	dctx, dcancel := context.WithTimeout(ctx, 3*time.Second)
	link, err := daemonlink.Dial(dctx, lo)
	dcancel()
	if err != nil {
		if launchGate.refused() {
			return exitError
		}
		fmt.Fprintf(os.Stderr, "sxh: cannot connect to sxh-daemon at %s: %v\n", socket, err)
		return exitError
	}
	defer link.Close()
	// `sxh agents`: the list of sessions is asked for first, beside
	// everything the launch reads, so that the first frame has the rows
	// also when this launch started the daemon (OWN-122). It is dropped
	// below when the view does not open after all.
	var hubRows *app.HubOverview
	if o.hub && !o.print && !o.background {
		hubRows = app.ReadHubOverview(ctx, link)
	}
	// The capabilities and the facts read before the session is picked
	// come in one session.open (startup_open.go, PERF-BOOT-10).
	opened := openFacts(ctx, link, o, workspace)
	caps, err := link.Capabilities(ctx)
	if err != nil {
		if launchGate.refused() {
			return exitError
		}
		fmt.Fprintln(os.Stderr, "sxh: runtime.capabilities:", err)
		return exitError
	}

	store := prefStore(link, workspace)
	pv, perr := store.Load(ctx)
	// The version policy is joined here, before any further message or
	// UI: the daemon's settings answer it, or the child process does.
	launchGate.fromDaemon(pv)
	if launchGate.refused() {
		return exitError
	}
	if perr != nil && caps.Gate(daemonlink.GateSettings) {
		fmt.Fprintln(os.Stderr, "sxh: warning: preferences not read:", perr)
	}
	tc := configFrom(pv, os.Getenv)
	// CLAUDE_AX_SCREEN_READER, when set, replaces the axScreenReader
	// setting (A11Y-03): a falsy value turns the settings' mode off.
	envSR, envSet := term.ScreenReaderEnv(term.OSEnv)
	if envSet {
		tc.ScreenReader = envSR
	}

	stdoutTTY := isatty.IsTerminal(os.Stdout.Fd()) || isatty.IsCygwinTerminal(os.Stdout.Fd())
	tcaps := term.Probe(term.OSEnv, stdoutTTY, o.linear || tc.ScreenReader)
	// Where Claude Code draws 24-bit colour the themes carry its RGB
	// values, and the renderer passes them through (OWN-122).
	theme.UseTrueColor(tcaps.TrueColor)
	if n := screenReaderNotice(pv, o.linear || tc.ScreenReader || tcaps.Linear, config.UserSettingsPath()); n != "" {
		fmt.Fprintln(os.Stderr, n)
	}
	if !o.linear && tc.ScreenReader {
		// Claude Code 2.1.351 says where the mode comes from:
		// "[Screen Reader Mode: on via env]" for the variable, "via
		// settings" for axScreenReader (live capture, D347-43).
		tcaps.LinearReason = "settings"
		if envSet {
			tcaps.LinearReason = "env"
		}
	}

	// First run without a model provider: say so instead of running
	// prompts that cannot be answered.
	setup, noKey := firstRun(ctx, link, tcaps.Home)
	firstStart := !onboardingDone()
	if o.print {
		// -p: the start-up count is written off the critical path, and
		// joined before the run ends (PERF-BOOT-07).
		recorded := make(chan struct{})
		go func() { defer close(recorded); recordPrintStartup() }()
		defer func() { <-recorded }()
	} else {
		recordStartup(setup == "")
	}
	if setup != "" && (o.print || tcaps.Linear) {
		fmt.Fprintln(os.Stderr, setup)
		if o.print {
			return exitError
		}
	}

	if defaultToAgentsView(o, pv, stdoutTTY && isatty.IsTerminal(os.Stdin.Fd())) {
		o.hubIfAllowed = true
	}
	if o.hubIfAllowed && app.AgentViewOff(pv, os.Getenv) == "" {
		o.hub = true
	}
	if why := app.AgentViewOff(pv, os.Getenv); why != "" && (o.background || o.hub) {
		what := "--bg"
		if o.hub {
			what = "`sxh agents`"
		}
		fmt.Fprintln(os.Stderr, "sxh: "+what+" "+why)
		return exitError
	}
	if o.background {
		// A background session is the interactive session `sxh agents`
		// attaches to (bgPrintConflict), so it starts as one: in auto
		// mode when nothing chose a mode. Claude Code 2.1.351's stopped
		// --bg session comes back in auto mode when resumed (live,
		// captures cc-2.1.351/follow351); sxh's came back in manual
		// mode.
		link.SetInteractive(o.bgExec == nil)
		return background(ctx, link, caps, o, workspace, os.Stdout, os.Stderr)
	}
	if skipPromptHistory(envx.Get) {
		o.noPersist = true
	}
	link.SetNoPersistence(o.noPersist)
	if o.print {
		restoreGlobalFromBackup(os.Stderr)
		return headless(ctx, link, caps, o, workspace)
	}
	// A person sits at this client: the sessions it creates start in
	// auto mode unless a mode is chosen (as Claude Code's do). Piped
	// output is treated as a print run.
	link.SetInteractive(stdoutTTY)

	// `sxh agents` opens the agent hub first (HUB-01). Plain, a holder
	// session sits behind it (below); with -c or a prompt the latest
	// session of the workspace (or a new one), with -w a new worktree
	// session.
	if o.fromPR.set {
		id, err := fromPR(ctx, link, workspace, o.fromPR.val, isatty.IsTerminal(os.Stdin.Fd()), os.Stdin, os.Stderr)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return exitError
		}
		o.resume = optValue{set: true, val: id}
	}
	if o.tmux {
		// Claude Code checks tmux before it makes the worktree, and
		// names a worktree given no name.
		if msg := tmuxMissingError(); msg != "" {
			fmt.Fprintln(os.Stderr, msg)
			return exitError
		}
		if o.worktree.val == "" {
			o.worktree.val = tmuxWorktreeName()
		}
	}
	hubStart := o.hub
	// Plain `sxh agents` has no session of its own, as Claude Code's
	// agents view (HUB-27): a new session holds the hub, marked so that
	// no hub lists it, and it is deleted at exit when nothing ran in it.
	// With -c, -r, -w, a name or a prompt the session behind the hub is
	// a real one and is listed.
	hubHolder := hubStart && !o.cont && !o.resume.set && !o.worktree.set && !o.forkSession && o.name == "" && len(o.args) == 0 &&
		caps.Gate(daemonlink.GateOverview)
	// The agents view's list is asked for now, beside the steps that
	// make the session behind it: the first frame has the rows, as
	// Claude Code's agents view has (OWN-121, hubOverviewWait).
	if !hubStart || !caps.Gate(daemonlink.GateOverview) || tcaps.Linear {
		hubRows = nil
	} else if hubRows == nil {
		hubRows = app.ReadHubOverview(ctx, link)
	}
	sel := selection{cont: o.cont || (hubStart && !o.worktree.set && !hubHolder), resume: o.resume.set, id: o.resume.val, name: o.name, workspace: workspace,
		fork: o.forkSession, worktree: o.worktree.set, worktreeName: o.worktree.val, gate: caps.Gate,
		created: &app.WorktreeInfo{}, sessionID: o.sessionID}
	interactive := !tcaps.Linear && stdoutTTY
	// Claude Code skips the trust dialog when stdout is not a terminal
	// (piped or redirected output), as with -p.
	// Demo mode (IS_DEMO) asks for folder trust like any launch (Claude
	// Code 2.1.341 and later; OWN-041).
	sel.untrustedOK = !stdoutTTY || o.ignoreTrust
	if interactive && isatty.IsTerminal(os.Stdin.Fd()) {
		sel.picker = func(query string) (string, error) {
			th, _ := theme.Resolve(firstNonEmpty(o.theme, tc.Theme, "dark"), filepath.Join(cfgDir, "themes"), tcaps.NoColor)
			keys, _ := keymap.LoadFile(filepath.Join(cfgDir, "keybindings.json"))
			return app.PickSession(ctx, app.PickOptions{
				Link: link, Workspace: workspace, Query: query, Term: tcaps, Theme: th, Keys: keys,
			}, tea.WithContext(ctx))
		}
	}
	// The trust question comes first, as in Claude Code, also when a
	// session of this workspace is continued (-c, the -r picker, the
	// hub): what the session creates later (/clear) needs the answer.
	// Only -r <id> skips it, because that session may live elsewhere. It
	// is asked once per launch: the home folder's Yes is not recorded.
	asked := false
	askTrust := func() (bool, int) {
		if asked || sel.untrustedOK {
			return true, exitOK
		}
		asked = true
		if o.tmux {
			// Claude Code's --tmux start asks nothing: it refuses.
			if _, need, err := app.TrustNeeded(ctx, link, caps, workspace); err == nil && need {
				fmt.Fprintln(os.Stderr, tmuxUntrustedError)
				return false, exitError
			}
			return true, exitOK
		}
		return workspaceTrust(ctx, link, caps, workspace, tcaps, interactive, false, os.Stderr)
	}
	if !(sel.resume && sel.id != "") {
		if ok, code := askTrust(); !ok {
			return code
		}
	}
	if asked && !o.tmux && !demoMode() {
		if !externalImports(ctx, link, caps, workspace, tcaps, interactive, os.Stderr) {
			return exitOK
		}
	}
	// A launch in bypassPermissions mode is confirmed once (PERM-30).
	// Demo mode skips this start-up step and records no answer (Claude
	// Code 2.1.346, captures/cc-2.1.346/demo-mode).
	if startsInBypass(o) && interactive && !tc.SkipDangerousModePermissionPrompt && !demoMode() {
		ans, err := app.RunBypassWarning(ctx, app.TrustOptions{Term: tcaps}, colorOptions(tcaps)...)
		switch {
		case err != nil:
			fmt.Fprintln(os.Stderr, "sxh: bypass permissions warning:", err)
			return exitError
		case ans == app.BypassDeclined:
			return exitError
		case ans == app.BypassCancelled:
			return exitOK
		}
		if _, err := store.Set(ctx, prefs.SkipDangerous, true); err != nil {
			fmt.Fprintln(os.Stderr, "sxh: warning: the answer was not saved:", err)
		}
	}
	// Development channels are confirmed at every launch (Claude Code
	// 2.1.351, captures/cc-2.1.351/signedin 28): "Exit" and Esc end the
	// program.
	if len(o.devChannels) > 0 && interactive && !demoMode() {
		ans, err := app.RunDevChannelsWarning(ctx, app.TrustOptions{Term: tcaps}, o.devChannels, colorOptions(tcaps)...)
		switch {
		case err != nil:
			fmt.Fprintln(os.Stderr, "sxh: development channels warning:", err)
			return exitError
		case ans == app.BypassDeclined:
			return exitError
		case ans == app.BypassCancelled:
			return exitOK
		}
	}
	// The session's steps and the TUI's start-up reads in one
	// session.open (startup_open.go): before the selection when it
	// creates the session, after it when it picks one.
	plan := sessionPlan{create: !sel.cont && !sel.resume && !sel.worktree, name: sel.name, workspace: workspace,
		interactive: interactive, ask: interactive && !demoMode(), attach: !tcaps.Linear && !o.tmux, role: daemonlink.Role(o.role)}
	fastOpen := opened && !hubStart && !sel.fork
	if fastOpen && plan.create {
		openSession(ctx, link, caps, o, plan)
	}
	sid, code, err := selectSession(ctx, link, sel, os.Stdin, os.Stderr)
	if fastOpen && !plan.create && err == nil && !sel.worktree {
		plan.sid = sid
		openSession(ctx, link, caps, o, plan)
	}
	if hubStart && err != nil && code == exitNotFound && !o.cont {
		// Nothing to continue: a new session sits behind the hub.
		sel.cont = false
		if ok, code := askTrust(); !ok {
			return code
		}
		sid, code, err = selectSession(ctx, link, sel, os.Stdin, os.Stderr)
	}
	if untrusted(err) && o.tmux {
		// Claude Code's --tmux start asks for no trust: it refuses.
		fmt.Fprintln(os.Stderr, tmuxUntrustedError)
		return exitError
	}
	if untrusted(err) {
		if ok, code := workspaceTrust(ctx, link, caps, workspace, tcaps, interactive, true, os.Stderr); !ok {
			return code
		}
		sid, code, err = selectSession(ctx, link, sel, os.Stdin, os.Stderr)
	}
	if errors.Is(err, errCancelled) {
		return code // the picker was left: 1, as Claude Code, no message
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, selectErrorText(err))
		return code
	}
	// The settings first: --managed-settings and --settings can
	// restrict the model --model names.
	if code := applySettingsFlags(ctx, link, caps, sid, o, os.Stderr); code != 0 {
		return code
	}
	if code := applySessionFlags(ctx, link, caps, sid, o); code != 0 {
		return code
	}
	// --agent with a name the session has no agent of: Claude Code
	// 2.1.358 refuses the launch in the terminal too (live, captures
	// cc-2.1.358/session-marks/agent-unknown.txt: the same line as under
	// -p, exit 1). Before, sxh started and named the missing agent in
	// its header.
	if msg := unknownAgentFlag(ctx, link, sid, o.agent); msg != "" {
		fmt.Fprintln(os.Stderr, msg)
		if !o.cont && !o.resume.set {
			discardSession(ctx, link, sid) // the session this launch made is not left behind
		}
		return exitError
	}
	if o.initOnly {
		return exitOK // --init-only: the Setup and SessionStart hooks ran
	}
	// Code Mode (CODEMODE-01..03): the daemon decides; the first
	// interactive start asks the opt-in.
	var askCodeMode func() string
	if interactive && !demoMode() {
		askCodeMode = func() string {
			ans, err := app.RunCodeModeOptIn(ctx, app.TrustOptions{Term: tcaps}, colorOptions(tcaps)...)
			switch {
			case err != nil || ans == app.CodeModeQuit:
				return ""
			case ans == app.CodeModeAccepted:
				return "accept"
			}
			return "decline"
		}
	}
	codeMode, ok := codeModeStart(ctx, link, caps, sid, interactive, false, askCodeMode, os.Stderr)
	if !ok {
		return exitOK
	}
	if msg := resumeOptionsError(o); msg != "" {
		fmt.Fprintln(os.Stderr, msg)
		return exitError
	}
	if code, done := applyResumeAt(ctx, link, caps, sid, o, os.Stdout, os.Stderr); done || code != 0 {
		return code
	}
	if len(o.args) == 0 && o.replyOnResume && (o.resume.set || o.cont) {
		if p := replyPrompt(ctx, link, sid); p != "" {
			o.args = []string{p}
		}
	}
	if o.tmux {
		return tmuxLaunch(ctx, link, sid, os.Stderr)
	}

	if tcaps.Linear {
		if opened && !hubStart {
			// runLinear's attach and tail snapshot in one request.
			_, _ = link.Open(ctx, daemonlink.OpenRequest{SessionID: sid, Steps: link.AttachSteps(daemonlink.LoadMods(ctx), sid, daemonlink.Role(o.role), 0)})
		}
		return runLinear(ctx, link, sid, daemonlink.Role(o.role), tcaps, os.Stdin, os.Stdout)
	}

	if opened && !hubStart && !pendingAttach(link) {
		// The configuration went call by call: the attach, the snapshot
		// and the start-up calls still come in one session.open.
		openAttach(ctx, link, caps, o, sid)
	}
	snap, err := daemonlink.AttachTail(daemonlink.LoadMods(ctx), link, sid, daemonlink.Role(o.role), 0)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sxh: attach:", err)
		return exitError
	}
	holder := ""
	if hubHolder {
		// Marked once attached (session.update needs the attachment).
		if err := link.Call(ctx, "session.update", map[string]any{"session_id": sid, "metadata": map[string]string{app.MetaHubHolder: "1"}}, nil); err == nil {
			holder = sid
			// Holders of hubs whose terminal went away.
			go func() {
				sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				if hubRows == nil {
					app.SweepHubHolders(sctx, link, sid, time.Now())
				} else if rows, err := hubRows.Wait(); err == nil {
					// The overview read for the first frame serves.
					app.SweepHubHoldersOf(sctx, link, rows, sid, time.Now())
				}
			}()
		}
	}

	// With the session known, its own layers (flag settings, profile)
	// take part in the preferences, and writes are authorized by it.
	store.SetSession(sid)
	prefsFresh := false
	if v, err := store.Load(ctx); err == nil {
		pv = v
		tc = configFrom(pv, os.Getenv)
		prefsFresh = v.Loaded
	}

	themeName := o.theme
	if themeName == "" {
		themeName = tc.Theme
	}
	ts := terminalOptions(tc, tcaps, os.Getenv)
	if themeName == "" && firstStart && !tcaps.Linear && stdoutTTY && isatty.IsTerminal(os.Stdin.Fd()) {
		// The first start (LAUNCH-16): Claude Code's onboarding step
		// "Choose the text style that looks best with your terminal".
		// The choice is saved as the theme setting; Ctrl+C leaves.
		resolve := func(name string) *theme.Theme {
			th, err := themeLoader(name, "", tcaps.NoColor, tcaps.Profile == colorprofile.ANSI, ts.highContrast)()
			if err != nil {
				return nil
			}
			return th
		}
		name, ok, cerr := app.RunThemeChooser(ctx, app.ThemeChooserOptions{Term: tcaps, Current: "auto", Resolve: resolve,
			Version: version.String(), NoSyntax: ts.noSyntax, SyntaxEnv: ts.syntaxEnv}, colorOptions(tcaps)...)
		if cerr != nil || !ok {
			return exitOK
		}
		themeName = name
		if v, err := store.Set(ctx, prefs.Theme, name); err == nil {
			pv = v
			tc = configFrom(pv, os.Getenv)
		} else {
			fmt.Fprintln(os.Stderr, "sxh: theme not saved:", err)
		}
	}
	if themeName == "" {
		themeName = "dark"
	}
	// Safe mode (--safe-mode, SXH_SAFE_MODE): no custom theme, no
	// keybindings file, and only a managed status line, as Claude Code.
	safe := o.safeMode || snap.Session.Config["reduced_mode"] == "safe"
	themesDir := filepath.Join(cfgDir, "themes")
	if safe {
		themesDir = ""
	}
	loadTheme := themeLoader(themeName, themesDir, tcaps.NoColor,
		tcaps.Profile == colorprofile.ANSI, ts.highContrast) // 16-colour terminals follow the palette
	th, terr := loadTheme()
	if terr != nil {
		fmt.Fprintln(os.Stderr, "sxh: theme:", terr)
		th, _ = theme.Resolve("dark", "", tcaps.NoColor)
	}
	keysPath := filepath.Join(cfgDir, "keybindings.json")
	keys, diags := keymap.Default(), []keymap.Diagnostic(nil)
	if !safe {
		keys, diags = keymap.LoadFile(keysPath)
	}
	for _, d := range diags {
		fmt.Fprintln(os.Stderr, "sxh: keybindings:", d)
	}
	motion, merr := resolveMotion(o.motion, o.reduced, os.Getenv, tc.Motion)
	if merr != nil {
		fmt.Fprintln(os.Stderr, "sxh:", merr)
	}
	var warnings []string
	if tcaps.InTmux {
		warnings = term.TmuxWarnings(term.OSEnv, term.ExecTmux)
	}
	if n := tmuxSessionNotice(envx.Get); n != "" {
		warnings = append(warnings, n)
	}
	// D352-07: a config directory variable that still holds "~".
	if n, _ := sxhhome.TildeNotice(); n != "" {
		warnings = append(warnings, n)
	}
	unsaved := ""
	if o.noPersist {
		unsaved = "Transcript saving is off \u2014 " + envSkipPromptHistory + " is set \u00b7 --resume will not find this session; if unintended, unset it and restart"
	}
	if tc.Mouse != nil {
		tcaps.Mouse = tcaps.Mouse && *tc.Mouse
	}

	header := transcript.Header{
		Version:       version.String(),
		DaemonVersion: caps.Version,
		Model:         snap.Session.Config["model"],
		Provider:      snap.Session.Config["provider"],
		Cwd:           term.HomeRel(snap.Session.WorkspacePath, tcaps.Home),
		Mark:          state.HeaderMark(snap.Session),
		Notice:        firstNonEmpty(setup, noKey),
	}
	header.CodeMode, header.CodeModeWarning = codeMode.Line, codeMode.Warning
	if codeMode.Notice != "" {
		header.CodeMode = codeMode.Notice
	}
	if len(o.channels) > 0 {
		header.Channels, header.ChannelsFlag = strings.Join(o.channels, ", "), "--channels"
		if len(o.devChannels) > 0 {
			header.ChannelsFlag = "--dangerously-load-development-channels"
		}
	}
	safeExit := ""
	if safe {
		safeExit = safeModeExit(o.safeFlag)
		header.SafeMode = strings.ToUpper(safeExit[:1]) + safeExit[1:] + " to turn customizations back on"
	}
	// In the background: sxh-cli:// links are registered with the
	// operating system and this folder is remembered for its GitHub
	// repository (deeplink_register.go).
	deepLinkHousekeeping(workspace, pv.String(prefs.U("disableDeepLinkRegistration")), func(format string, args ...any) {
		o.debug.logf("deeplink", format, args...)
	})
	inbox := make(chan tea.Msg, 4)
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, syscall.SIGHUP, syscall.SIGCONT)
	defer signal.Stop(sigs)
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	hungUp := false
	go func() {
		for s := range sigs {
			switch s {
			case syscall.SIGHUP:
				// bubbletea does not handle SIGHUP: quit (restoring the
				// terminal) and force the exit if Run hangs on a dead TTY.
				hungUp = true
				stop()
				time.AfterFunc(500*time.Millisecond, func() { os.Exit(exitHangup) })
			case syscall.SIGCONT:
				inbox <- tea.ResumeMsg{}
			}
		}
	}()

	// The prompt a deep link supplied is marked as such in the prompt
	// hint (app.LaunchPromptHint).
	app.LaunchPromptFromLink = o.launchFlags.deepLink != ""
	if hubRows != nil {
		// Nearly always there already: the steps above took longer
		// than the overview. A daemon that is slow to answer holds the
		// first frame no longer than this; the hub then opens on
		// `Loading sessions…` and takes the answer when it comes. A
		// daemon this launch started is waited for too (OWN-122): it
		// reads the history facts the last daemon kept on disk
		// (application/agents_hubcache_file.go), so its first overview
		// costs about what a later one does.
		hubRows.WaitFor(hubOverviewWait)
	}
	info, err := app.Run(runCtx, app.Options{
		Link: link, Caps: caps, Role: daemonlink.Role(o.role), Snapshot: snap, LaunchEnviron: launchEnviron(o), StartAs: startAsAgent,
		ModeFromFlag: o.permModeFlag,
		Term:         tcaps, Theme: th, Keys: keys, Motion: motion,
		Header: header, HistoryPath: filepath.Join(cfgDir, sxhhome.HistoryFile), NoHistory: o.noPersist, Unsaved: unsaved,
		Workspace: workspace, Version: version.String(), Socket: socket,
		PlainVerbs: tc.SpinnerVerbs == "plain", TimeFormat: tc.Clock,
		Title: tc.Title == nil || *tc.Title, ConfigDir: cfgDir, Inbox: inbox, Hub: hubStart, HubHolder: holder, HubModeGiven: o.permMode != "" || o.skipPerms, HubOverview: hubRows,
		Resumed:    (o.cont || o.resume.set) && !o.forkSession,
		TurnNotify: ts.notify, Progress: ts.progress, CopyOnSelect: ts.copyOnSelect, NoSyntax: ts.noSyntax, SyntaxEnv: ts.syntaxEnv,
		FocusView: ts.focusView, Prefs: store, PrefValues: pv, PrefsFresh: prefsFresh,
		ReloadTheme: loadTheme, Warnings: append(append(warnings, formerNotes...), launchNotices(o)...), FormerFiles: formerNotes,
		KeysPath: keysPath, KeyDiagnostics: diags,
		EditorMode: tc.editorMode(), VimRemaps: tc.VimInsertModeRemaps,
		Prompt:  strings.Join(o.args, " "),
		Prefill: o.prefill,
		Notify:  tc.notify(),
		// Deviation from Claude Code (owner decision 2026-12-08):
		// bypassPermissions is always in the Shift+Tab cycle; sxh-daemon
		// still refuses it unless daemon.permissions.allowBypass is on
		// and disableBypassPermissionsMode is not set, and a refused
		// bypass is skipped.
		BypassInCycle: true,
		SafeMode:      safe,
		SafeModeExit:  safeExit,
		Worktree:      sel.created,
		// Claude Code's auto-updater (OWN-101): a release build checks at
		// start and every 30 minutes and installs in the background.
		AutoUpdate: func(ctx context.Context) app.UpdateResult {
			r := cli.AutoUpdate(ctx)
			return app.UpdateResult{Status: r.Status, Version: r.Version}
		},
	}, append(colorOptions(tcaps), tea.WithContext(context.Background()))...)
	if info.Err != nil && !errors.Is(info.Err, tea.ErrInterrupted) {
		writeCrash(info.Err)
		return exitError
	}
	if err != nil && !errors.Is(err, tea.ErrInterrupted) && !errors.Is(err, tea.ErrProgramKilled) && !hungUp {
		fmt.Fprintln(os.Stderr, "sxh:", err)
	}
	if holder != "" && !hungUp {
		// The hub's holder goes with the hub; nothing to resume there.
		cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if app.RemoveHubHolder(cctx, link, holder) && info.SessionID == holder {
			info.SessionID = ""
		}
		cancel()
	}
	if discardUnsaved(link, info) {
		info.NoResume = true
	}
	printExitLine(os.Stdout, info)
	if hungUp {
		return exitHangup
	}
	return exitOK
}

// hubOverviewWait is how long `sxh agents` holds its first frame for the
// list of sessions (OWN-121).
const hubOverviewWait = 100 * time.Millisecond

func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}

// launchResumeFlags are the launch flags the exit line repeats before
// `--resume <id>`: "" or the flags with a space after them.
var launchResumeFlags string

// resumeNever are the options the exit line never repeats. Claude Code
// 2.1.358 (live, each flag alone, `hi`, `/exit`) leaves out --name,
// --session-id, --fork-session, --continue and --worktree; --resume is
// the line's own, and --tmux, --from-pr and --prefill belong to the
// launch they came with (not seen in Claude Code). sxh also leaves out
// --system-prompt and --append-system-prompt, which Claude Code repeats
// when the text is one plain word: a prompt may hold a secret, and the
// line stays in the terminal's scrollback (docs/differences-from-cc.md).
var resumeNever = map[string]bool{
	"name": true, "session-id": true, "fork-session": true, "continue": true,
	"worktree": true, "resume": true, "tmux": true, "from-pr": true, "prefill": true,
	"print": true, "system-prompt": true, "append-system-prompt": true,
	"managed-settings": true, "handle-uri": true,
}

// resumeFlags is the launch flags as the exit line repeats them, as
// Claude Code 2.1.358 does (live): every option as it was written
// (`--model=sonnet`, `-d api`, `--model sonnet --model haiku`,
// `--allowedTools Read Write`), in the order given, without the prompt.
// An option is left out whole when one of its tokens has a character
// outside letters, digits and `_ . - / : = + @` (seen: a space, `,`, `%`,
// `~`, `$`, `*`, `#`, `!`, brackets, braces, quotes, `|`, `;`, `&`, `<`,
// `?`, `^`, a backslash and `é` all drop the flag), so nothing printed
// ever needs quoting, and inline JSON (--settings, --mcp-config,
// --agents) is never printed.
func resumeFlags(p *cmdline.Parsed) string {
	var b strings.Builder
	for _, u := range p.Uses() {
		if resumeNever[u.Key] || len(u.Tokens) == 0 {
			continue
		}
		safe := true
		for _, t := range u.Tokens {
			if !shellPlain(t) {
				safe = false
				break
			}
		}
		if !safe {
			continue
		}
		b.WriteString(strings.Join(u.Tokens, " "))
		b.WriteByte(' ')
	}
	return b.String()
}

// shellPlain reports a token a shell reads as itself.
func shellPlain(t string) bool {
	if t == "" {
		return false
	}
	for i := 0; i < len(t); i++ {
		c := t[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("_./:=+@-", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// printExitLine prints the resume hint (design §1.3) as Claude Code
// 2.1.337 does: dim, a blank line, "Resume this session with:", the
// command on its own line, then a blank line. sxh adds `(still running)`
// when a turn is active (LAUNCH-13) and counts the background work that
// keeps running (LAUNCH-14), under the detach design (STANCE-02).
func printExitLine(w io.Writer, info app.ExitInfo) {
	if info.SessionID == "" {
		return
	}
	if info.Backgrounded {
		// /background: Claude Code's block, no resume hint.
		fmt.Fprint(w, backgroundedText(runtimedir.SessionShort(info.SessionID)))
		return
	}
	if info.Removed {
		// Ctrl+X twice on the session the agents view was opened from,
		// then Esc: Claude Code 2.1.341's line, plain, after a blank one.
		fmt.Fprint(w, removedText(info.SessionID))
		return
	}
	if info.NoResume {
		return // left from the agents view: Claude Code prints nothing
	}
	cmd := "sxh " + launchResumeFlags + "--resume " + info.SessionID
	if info.Active {
		cmd += " (still running)"
	}
	lines := []string{"", "Resume this session with:", cmd}
	if s := keepsRunning(info); s != "" {
		lines = append(lines, s)
	}
	lines = append(lines, "")
	dim := false
	if f, ok := w.(*os.File); ok && isatty.IsTerminal(f.Fd()) && os.Getenv("NO_COLOR") == "" {
		dim = true
	}
	for _, ln := range lines {
		if dim && ln != "" {
			ln = "\x1b[2m" + ln + "\x1b[22m"
		}
		fmt.Fprintln(w, ln)
	}
}

// removedText is what sxh prints when it is left after the user removed
// its session from the agents view.
func removedText(id string) string {
	return "\nYour session moved to the background. Resume it with: sxh --resume " + id + "\n"
}

// keepsRunning is `2 processes and 1 agent keep running in sxh-daemon`
// ("" when nothing runs in the background).
func keepsRunning(info app.ExitInfo) string {
	var parts []string
	for _, c := range []struct {
		n         int
		one, many string
	}{
		{info.Shells, "process", "processes"},
		{info.Monitors, "monitor", "monitors"},
		{info.Agents, "agent", "agents"},
		{info.Workflows, "workflow", "workflows"},
	} {
		switch {
		case c.n == 1:
			parts = append(parts, "1 "+c.one)
		case c.n > 1:
			parts = append(parts, fmt.Sprintf("%d %s", c.n, c.many))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	verb := "keep"
	if len(parts) == 1 && strings.HasPrefix(parts[0], "1 ") {
		verb = "keeps"
	}
	list := parts[0]
	if len(parts) > 1 {
		list = strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
	}
	return list + " " + verb + " running in sxh-daemon"
}

// clientIdentity is stable for the process: re-attach after a reconnect
// uses the same id, and other clients see who decided an approval.
func clientIdentity() string {
	user := os.Getenv("USER")
	if user == "" {
		user = "user"
	}
	host, _ := os.Hostname()
	if i := strings.IndexByte(host, '.'); i > 0 {
		host = host[:i]
	}
	return fmt.Sprintf("sxh/%s@%s/%d", user, host, os.Getpid())
}

// writeCrash writes the crash log and tells the user where it is.
func writeCrash(err error) {
	dir := filepath.Join(sxhConfigDir(), sxhhome.DebugDir)
	_ = os.MkdirAll(dir, 0o700)
	path := filepath.Join(dir, fmt.Sprintf("crash-%s.log", time.Now().Format("20060102-150405")))
	body := fmt.Sprintf("%v\n\n%s\n", err, debug.Stack())
	if werr := os.WriteFile(path, []byte(body), 0o600); werr == nil {
		fmt.Fprintf(os.Stderr, "sxh crashed: %v\ncrash log: %s\n", firstLine(err.Error()), path)
	} else {
		fmt.Fprintf(os.Stderr, "sxh crashed: %v\n", err)
	}
	fmt.Fprintf(os.Stderr, "If the terminal is left in a bad state:\n  %s\n", term.RecoveryHint)
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// startsInBypass reports a launch that starts in bypassPermissions mode.
func startsInBypass(o *options) bool {
	if o.permMode != "" {
		return o.permMode == "bypassPermissions" // --permission-mode wins over the flag
	}
	return o.skipPerms
}

// wantsBypass reports a launch that asks for bypassPermissions, at the
// start or in the shift+tab cycle.
func wantsBypass(o *options) bool {
	return o.skipPerms || o.allowSkip || o.permMode == "bypassPermissions"
}

// rootOutsideSandbox reports the superuser outside a deliberate sandbox.
// Claude Code 2.1.337 refuses bypassPermissions there unless IS_SANDBOX=1
// or CLAUDE_CODE_BUBBLEWRAP is set (getuid()===0 && IS_SANDBOX!=="1" &&
// !CLAUDE_CODE_BUBBLEWRAP); sxh reads both, also as SXH_IS_SANDBOX and
// SXH_BUBBLEWRAP.
func rootOutsideSandbox() bool {
	if runtime.GOOS == "windows" || os.Geteuid() != 0 {
		return false
	}
	return envx.Get("IS_SANDBOX") != "1" && envx.Get("CLAUDE_CODE_BUBBLEWRAP") == ""
}

// daemonAllowsBypass reports daemon.permissions.allowBypass in the
// settings the daemon reads. Deviation from Claude Code (owner decision
// 2026-12-08, docs/differences-from-cc.md §8): that explicit opt-in also
// lifts the refusal under root.
func daemonAllowsBypass(cfgPath string) bool {
	cfg, err := config.LoadRuntime(config.ResolvePath(cfgPath), nil)
	return err == nil && cfg.Permissions.AllowBypass
}

// safeModeExit says how to leave safe mode, by what turned it on
// (Claude Code: "restart without --safe-mode", "unset
// CLAUDE_CODE_SAFE_MODE").
func safeModeExit(flag bool) string {
	if flag {
		return "restart without --safe-mode"
	}
	name := "SXH_SAFE_MODE"
	if os.Getenv(name) == "" && os.Getenv("CLAUDE_CODE_SAFE_MODE") != "" {
		name = "CLAUDE_CODE_SAFE_MODE"
	}
	return "unset " + name
}

// onboardingDone reports whether an earlier start completed the
// first-run steps (hasCompletedOnboarding in ~/.sxh.json). Under "go
// test" only an explicit SXH_CONFIG_DIR is read, as recordStartup
// writes.
func onboardingDone() bool {
	if testing.Testing() && !sxhhome.Overridden() {
		return true
	}
	l := sxhhome.Default()
	if !l.Valid() {
		return true
	}
	g, err := l.ReadGlobal()
	return err != nil || g.HasCompletedOnboarding
}

// defaultToAgentsView reports whether the global defaultToAgentsView
// setting opens the agents view at this launch: as Claude Code 2.1.337
// (`m=getGlobalConfig().defaultToAgentsView===!0, P=J||m&&se===void 0`,
// behind "no arguments, stdin and stdout are terminals"), only for a
// plain `sxh` at a terminal. A prompt, a flag or piped input starts a
// conversation as before; the disableAgentView setting still wins.
func defaultToAgentsView(o *options, pv *prefs.Values, tty bool) bool {
	return o.bare && tty && !o.print && !o.background && !o.hub && pv.Bool(prefs.DefaultToAgents, false)
}

// eraseProgressRows clears the last n rows written to f, a terminal, and
// leaves the cursor at the first of them.
func eraseProgressRows(f *os.File, n int) {
	if n <= 0 || !isatty.IsTerminal(f.Fd()) {
		return
	}
	fmt.Fprint(f, strings.Repeat("\x1b[1A\r\x1b[2K", n))
}
