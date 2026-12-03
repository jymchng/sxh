// Command sxh-tui is the full-screen terminal client for sxhd (docs/tui).
// Sessions are daemon-owned: quitting never stops them.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/mattn/go-isatty"

	"github.com/sxh-io/sxh/internal/tui/app"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
	"github.com/sxh-io/sxh/internal/version"
)

// Exit codes (D15).
const (
	exitOK          = 0
	exitError       = 1
	exitNotFound    = 5
	exitTurnFailed  = 10
	exitNeedsApprov = 11
	exitInterrupted = 130
	exitHangup      = 129
)

// optValue is a flag with an optional value: `-r` alone or `-r=<id>`.
type optValue struct {
	set bool
	val string
}

func (o *optValue) String() string   { return o.val }
func (o *optValue) IsBoolFlag() bool { return true }
func (o *optValue) Set(s string) error {
	o.set = true
	if s != "true" {
		o.val = s
	}
	return nil
}

type options struct {
	cont         bool
	resume       optValue
	name         string
	workspace    string
	model        string
	permMode     string
	skipPerms    bool
	allowSkip    bool
	socket       string
	config       string
	noAutostart  bool
	reduced      bool
	motion       string
	theme        string
	linear       bool
	print        bool
	outputFormat string
	version      bool
	args         []string
}

func parseFlags(args []string, stderr io.Writer) (*options, error) {
	o := &options{}
	fs := flag.NewFlagSet("sxh-tui", flag.ContinueOnError)
	fs.SetOutput(stderr)
	both := func(p *bool, short, long, usage string) {
		fs.BoolVar(p, short, false, usage)
		fs.BoolVar(p, long, false, usage)
	}
	str := func(p *string, short, long, usage string) {
		if short != "" {
			fs.StringVar(p, short, "", usage)
		}
		fs.StringVar(p, long, "", usage)
	}
	both(&o.cont, "c", "continue", "continue the most recent session in this workspace")
	fs.Var(&o.resume, "r", "resume a session by id (no id: pick one)")
	fs.Var(&o.resume, "resume", "resume a session by id (no id: pick one)")
	str(&o.name, "n", "name", "name for a new session")
	str(&o.workspace, "", "workspace", "workspace directory (default: current directory)")
	str(&o.model, "", "model", "model for the session (needs sxhd support)")
	str(&o.permMode, "", "permission-mode", "permission mode: default|acceptEdits|plan|dontAsk|bypassPermissions (needs sxhd support)")
	fs.BoolVar(&o.skipPerms, "dangerously-skip-permissions", false, "start in bypassPermissions mode (sxhd must allow it)")
	fs.BoolVar(&o.allowSkip, "allow-dangerously-skip-permissions", false, "accepted for Claude Code compatibility: bypassPermissions is always in the shift+tab cycle (sxhd must allow it)")
	str(&o.socket, "", "socket", "sxhd socket path")
	str(&o.config, "", "config", "sxhd configuration file (also SXH_CONFIG)")
	fs.BoolVar(&o.noAutostart, "no-autostart", false, "do not start sxhd when it is not running")
	fs.BoolVar(&o.reduced, "reduced-motion", false, "reduce animation")
	fs.StringVar(&o.motion, "motion", "", "animation: full|reduced|off (also SXH_TUI_MOTION, tui.json \"motion\")")
	str(&o.theme, "", "theme", "theme: "+strings.Join(theme.Names(), ", ")+" or a custom theme name")
	fs.BoolVar(&o.linear, "linear", false, "append-only output (screen readers, logs)")
	fs.BoolVar(&o.linear, "screen-reader", false, "alias of --linear")
	both(&o.print, "p", "print", "headless: send the prompt (args or stdin), print the reply, exit")
	fs.StringVar(&o.outputFormat, "output-format", "text", "headless output: text (json, stream-json: not yet)")
	fs.BoolVar(&o.version, "version", false, "print the version and exit")
	fs.Usage = func() {
		fmt.Fprintf(stderr, "Usage: sxh-tui [flags] [prompt]\n       sxh-tui agents   (open the agent hub)\n\n")
		fs.PrintDefaults()
		fmt.Fprintf(stderr, "\nIf the terminal is left in a bad state:\n  %s\n", term.RecoveryHint)
	}
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	o.args = fs.Args()
	if o.resume.set && o.resume.val == "" && len(o.args) > 0 && !o.print {
		o.resume.val, o.args = o.args[0], o.args[1:]
	}
	return o, nil
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	o, err := parseFlags(args, os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	if err != nil {
		return 2
	}
	if o.version {
		fmt.Println("sxh-tui " + version.String())
		return exitOK
	}
	cfgDir := sxhConfigDir()
	tc, err := loadTUIConfig(filepath.Join(cfgDir, "tui.json"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "sxh-tui: warning: ignoring tui.json:", err)
	}
	if o.socket == "" {
		o.socket = expandHome(tc.Socket)
	}
	socket, dataDir, perr := daemonPaths(o.config, o.socket)
	if perr != nil {
		fmt.Fprintln(os.Stderr, "sxh-tui: warning:", perr)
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
	autostart := tc.Autostart == nil || *tc.Autostart
	if err := daemonlink.EnsureDaemon(ctx, daemonlink.AutostartOptions{
		Socket: socket, DataDir: dataDir, ConfigPath: o.config, ClientID: clientID,
		Disabled: o.noAutostart || !autostart,
		Progress: func(msg string) { fmt.Fprintln(os.Stderr, msg) },
	}); err != nil {
		fmt.Fprintln(os.Stderr, "sxh-tui:", err)
		return exitError
	}
	dctx, dcancel := context.WithTimeout(ctx, 3*time.Second)
	link, err := daemonlink.Dial(dctx, daemonlink.Options{Socket: socket, ClientID: clientID})
	dcancel()
	if err != nil {
		fmt.Fprintf(os.Stderr, "sxh-tui: cannot connect to sxhd at %s: %v\n", socket, err)
		return exitError
	}
	defer link.Close()
	caps, err := link.Capabilities(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sxh-tui: runtime.capabilities:", err)
		return exitError
	}

	stdoutTTY := isatty.IsTerminal(os.Stdout.Fd()) || isatty.IsCygwinTerminal(os.Stdout.Fd())
	tcaps := term.Probe(term.OSEnv, stdoutTTY, o.linear || tc.ScreenReader)
	if !o.linear && tc.ScreenReader {
		tcaps.LinearReason = "config"
	}

	if o.print {
		return headless(ctx, link, caps, o, workspace)
	}

	// `sxh-tui agents` opens the agent hub first (HUB-01); the latest
	// session of the workspace (or a new one) sits behind it.
	hubStart := len(o.args) > 0 && o.args[0] == "agents"
	if hubStart {
		o.args = o.args[1:]
	}
	sel := selection{cont: o.cont || hubStart, resume: o.resume.set, id: o.resume.val, name: o.name, workspace: workspace}
	interactive := !tcaps.Linear && stdoutTTY
	if !sel.cont && !sel.resume {
		if ok, code := workspaceTrust(ctx, link, caps, workspace, tcaps, interactive, false, os.Stderr); !ok {
			return code
		}
	}
	sid, code, err := selectSession(ctx, link, sel, os.Stdin, os.Stderr)
	if hubStart && err != nil && code == exitNotFound && !o.cont {
		// Nothing to continue: a new session sits behind the hub.
		sel.cont = false
		if ok, code := workspaceTrust(ctx, link, caps, workspace, tcaps, interactive, false, os.Stderr); !ok {
			return code
		}
		sid, code, err = selectSession(ctx, link, sel, os.Stdin, os.Stderr)
	}
	if untrusted(err) {
		if ok, code := workspaceTrust(ctx, link, caps, workspace, tcaps, interactive, true, os.Stderr); !ok {
			return code
		}
		sid, code, err = selectSession(ctx, link, sel, os.Stdin, os.Stderr)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "sxh-tui:", err)
		return code
	}
	if code := applySessionFlags(ctx, link, caps, sid, o); code != 0 {
		return code
	}

	if tcaps.Linear {
		return runLinear(ctx, link, sid, tcaps, os.Stdin, os.Stdout)
	}

	snap, err := link.Attach(ctx, sid, daemonlink.RoleApprover)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sxh-tui: attach:", err)
		return exitError
	}

	themeName := o.theme
	if themeName == "" {
		themeName = tc.Theme
	}
	if themeName == "" {
		themeName = "dark"
	}
	ts := terminalOptions(tc, tcaps, os.Getenv)
	loadTheme := themeLoader(themeName, filepath.Join(cfgDir, "themes"), tcaps.NoColor,
		tcaps.Profile == colorprofile.ANSI, ts.highContrast) // 16-colour terminals follow the palette
	th, terr := loadTheme()
	if terr != nil {
		fmt.Fprintln(os.Stderr, "sxh-tui: theme:", terr)
		th, _ = theme.Resolve("dark", "", tcaps.NoColor)
	}
	keysPath := filepath.Join(cfgDir, "keybindings.json")
	keys, diags := keymap.LoadFile(keysPath)
	for _, d := range diags {
		fmt.Fprintln(os.Stderr, "sxh-tui: keybindings:", d)
	}
	motion, merr := resolveMotion(o.motion, o.reduced, os.Getenv, tc.Motion)
	if merr != nil {
		fmt.Fprintln(os.Stderr, "sxh-tui:", merr)
	}
	var warnings []string
	if tcaps.InTmux {
		warnings = term.TmuxWarnings(term.OSEnv, term.ExecTmux)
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
	}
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

	info, err := app.Run(runCtx, app.Options{
		Link: link, Caps: caps, Role: daemonlink.RoleApprover, Snapshot: snap,
		Term: tcaps, Theme: th, Keys: keys, Motion: motion,
		Header: header, HistoryPath: filepath.Join(stateHome(), "sxh", "history.jsonl"),
		Workspace: workspace, Version: version.String(), Socket: socket,
		PlainVerbs: tc.SpinnerVerbs == "plain", Clock24: tc.Clock == "24h",
		Title: tc.Title == nil || *tc.Title, Inbox: inbox, Hub: hubStart,
		TurnNotify: ts.notify, Progress: ts.progress, CopyOnSelect: ts.copyOnSelect, NoSyntax: ts.noSyntax,
		FocusView: ts.focusView, SaveFocus: saveFocusView(filepath.Join(cfgDir, "tui.json")),
		ReloadTheme: loadTheme, Warnings: warnings,
		KeysPath: keysPath, KeyDiagnostics: diags, ConfigPath: filepath.Join(cfgDir, "tui.json"),
		EditorMode: tc.editorMode(), VimRemaps: tc.VimInsertModeRemaps,
		Prompt: strings.Join(o.args, " "),
		Notify: tc.notify(),
	}, tea.WithContext(context.Background()))
	if info.Err != nil && !errors.Is(info.Err, tea.ErrInterrupted) {
		writeCrash(info.Err)
		return exitError
	}
	if err != nil && !errors.Is(err, tea.ErrInterrupted) && !errors.Is(err, tea.ErrProgramKilled) && !hungUp {
		fmt.Fprintln(os.Stderr, "sxh-tui:", err)
	}
	printExitLine(os.Stdout, info)
	if hungUp {
		return exitHangup
	}
	return exitOK
}

// printExitLine prints the resume hint (design §1.3).
func printExitLine(w io.Writer, info app.ExitInfo) {
	if info.SessionID == "" {
		return
	}
	name := term.Sanitize(info.Name, term.Inline)
	if name == "" {
		name = info.SessionID
	}
	if info.Active {
		fmt.Fprintf(w, "Session %s keeps running in sxhd · resume: sxh-tui --resume %s\n", name, info.SessionID)
		return
	}
	fmt.Fprintf(w, "Resume this session with: sxh-tui --resume %s\n", info.SessionID)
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
	return fmt.Sprintf("sxh-tui/%s@%s/%d", user, host, os.Getpid())
}

// writeCrash writes the crash log and tells the user where it is.
func writeCrash(err error) {
	dir := filepath.Join(stateHome(), "sxh")
	_ = os.MkdirAll(dir, 0o700)
	path := filepath.Join(dir, fmt.Sprintf("crash-%s.log", time.Now().Format("20060102-150405")))
	body := fmt.Sprintf("%v\n\n%s\n", err, debug.Stack())
	if werr := os.WriteFile(path, []byte(body), 0o600); werr == nil {
		fmt.Fprintf(os.Stderr, "sxh-tui crashed: %v\ncrash log: %s\n", firstLine(err.Error()), path)
	} else {
		fmt.Fprintf(os.Stderr, "sxh-tui crashed: %v\n", err)
	}
	fmt.Fprintf(os.Stderr, "If the terminal is left in a bad state:\n  %s\n", term.RecoveryHint)
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
