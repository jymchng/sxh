package tui

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// This file is the whole contract between the scenarios and sxh:
// how it is launched and the stable strings it shows. When the TUI
// changes a flag or a wording, this is the only file to touch. Sources:
// docs/tui/research/tui-design.md §2 (visual grammar), §5 (input) and
// docs/tui/plan.md §2 (decisions).

// ---- launch ----

// tuiArgs builds the command line: connect to the scenario's daemon and
// never start one (the scenarios own the daemon's life cycle, including
// its crashes).
func tuiArgs(d *harness.Daemon, extra ...string) []string {
	return append([]string{"--socket", d.Socket, "--no-autostart"}, extra...)
}

// resumeArgs resumes a session by id (design §1.3: the exit line prints
// `sxh --resume <id>`).
func resumeArgs(sessionID string) []string { return []string{"--resume", sessionID} }

// continueArgs continues the newest session of the working directory
// (`sxh -c`).
func continueArgs() []string { return []string{"-c"} }

// tuiEnv is the hermetic environment of the TUI process. HermeticEnv
// pins TERM and isolates HOME and XDG_*; writeTUIConfig puts the TUI's
// settings into that private home (~/.sxh).
func tuiEnv(d *harness.Daemon, home string) []string {
	return harness.HermeticEnv(home,
		"SXH_SOCKET_PATH="+d.Socket,
		"SXH_DATA_DIR="+d.DataDir,
		"SXH_TUI_MOTION=off",
	)
}

// tuiConfig is the user settings of every scenario's TUI: animation
// off (the spinner glyph is static and counters repaint only with other
// changes, so screens settle) and the default dark theme. The TUI reads
// its preferences through sxh-daemon, from the daemon's user settings
// file; the harness daemon has its own home, so tuiEnv also sets
// SXH_TUI_MOTION=off, and writeTUIConfig writes the file for TUIs that
// start their own daemon under the same home.
var tuiConfig = map[string]any{"theme": "dark", "sxhTui": map[string]any{"motion": "off"}}

// writeTUIConfig writes tuiConfig as <home>/.sxh/settings.json.
func writeTUIConfig(t *testing.T, home string) {
	t.Helper()
	dir := filepath.Join(home, ".sxh")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(tuiConfig)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

var (
	usageOnce sync.Once
	usageText string
)

// tuiHasFlag reports whether the sxh under test has a command-line
// flag, read from its -h output. Scenarios for features that need a flag
// the TUI does not have yet skip with a TODO instead of failing.
func tuiHasFlag(t *testing.T, name string) bool {
	t.Helper()
	bin := harness.TUIBinary(t)
	usageOnce.Do(func() {
		// Never with the environment of the test process: the binary
		// must not see the developer's HOME (on 2026-12-07 this call
		// made an earlier sxh move the developer's real directories).
		cmd := exec.Command(bin, "-h")
		cmd.Env = harness.HermeticEnv(t.TempDir())
		out, _ := cmd.CombinedOutput()
		usageText = string(out)
	})
	return regexp.MustCompile(`(?m)^\s+-{1,2}` + regexp.QuoteMeta(name) + `\b`).MatchString(usageText)
}

// observerArgs would start the TUI attached read-only. sxh has no
// such flag yet (it always attaches as approver); TestObserverCannotSubmit
// skips until `--role observer` exists.
func observerArgs() []string { return []string{"--role", "observer"} }

// hasFeature reports whether the daemon advertises a runtime.capabilities
// feature (or method), the same rule the TUI's feature gates use.
func (f *fixture) hasFeature(name string) bool {
	f.t.Helper()
	caps := f.do("runtime.capabilities", map[string]any{})
	for _, key := range []string{"features", "methods"} {
		for _, v := range asList(caps[key]) {
			if s, _ := v.(string); s == name {
				return true
			}
		}
	}
	return false
}

func asList(v any) []any { l, _ := v.([]any); return l }

// resumeID finds the session id on the exit line. The line may wrap on
// a narrow terminal, so it is read with white space removed.
func resumeID(s harness.Screen) (string, bool) {
	m := resumeLineFlat.FindStringSubmatch(s.Flat())
	if m == nil {
		return "", false
	}
	return m[1], true
}

// exitLineShown is a WaitFor condition for the exit line.
func exitLineShown(s harness.Screen) bool { _, ok := resumeID(s); return ok }

// ---- visual grammar (design §2.1, §2.3) ----

const (
	promptGlyph   = "❯"                // composer prompt and user messages
	bulletGlyph   = "●"                // assistant text and tool headers
	resultGlyph   = "⎿"                // tool results and traces
	hintShortcuts = "? for shortcuts"  // footer, idle only
	hintInterrupt = "esc to interrupt" // footer, while a turn runs
	// hintTasks ends the footer while background tasks run; it replaces
	// "? for shortcuts" when idle (Claude Code 2.1.336).
	hintTasks = "↓ to manage"

	modeAcceptEdits = "accept edits on"
	modePlan        = "plan mode on"
	modeAuto        = "auto mode on"

	permissionQuestion = "Do you want to proceed?" // permission pane (§2.4.1)
)

var (
	// The default mode shows "manual mode on" or no mode segment at all.
	anyModeOn = regexp.MustCompile(`(accept edits|plan|auto|bypass permissions|don't ask) (mode )?on`)

	// Numbered permission options: "1. Yes" first, a "No" option later.
	optionYes = regexp.MustCompile(`1\. Yes`)
	optionNo  = regexp.MustCompile(`\d\. No`)

	// A shell tool row: "● Bash(echo …)" (the daemon's Bash).
	shellToolRow = regexp.MustCompile(`● ?(Bash|Shell|Bash)\(`)

	// Tool row states (§2.3).
	toolRejected   = regexp.MustCompile(`(?i)not run|rejected|denied`)
	approvedByPeer = regexp.MustCompile(`(?i)approved by`)

	// "⎿  Interrupted · What should sxh do instead?"
	turnInterrupted = regexp.MustCompile(`(?i)interrupted`)

	// Toast on the first Ctrl+C: "Press Ctrl-C again to exit".
	exitHint = regexp.MustCompile(`(?i)ctrl.c again to exit`)

	// Exit line on the main screen:
	// "Resume this session with:" then "sxh --resume <id> (still running)"
	// matched with white space removed (resumeID); ids are "ses_<hex>".
	// The launch flags are repeated before --resume (OWN-122: `sxh
	// --socket <path> --no-autostart --resume <id>`).
	resumeLineFlat = regexp.MustCompile(`sxh[-\w./:=+@]*?--resume(ses_[0-9A-Za-z]+)`)

	// Warning row while the daemon is unreachable:
	// "⚠ sxh-daemon connection lost · reconnecting in 4s".
	reconnecting = regexp.MustCompile(`(?i)reconnecting|connection lost`)

	// Plan approval pane (§2.4.2): "Ready to code?" … "1. Yes, and
	// auto-accept edits".
	planApproval = regexp.MustCompile(`(?i)ready to code|would you like to proceed`)

	// Paste collapse placeholder (plan D4): "[Pasted text #1 +5 lines]".
	pastedPlaceholder = regexp.MustCompile(`\[Pasted text #\d+ \+\d+ lines\]`)

	// Slash menu rows: "    /help    Show help…", the selected row with a
	// "❯ " marker (Claude Code 2.1.337's overlay above the composer, five
	// rows, no "more" line). The composer row ("❯ /mo") has no description
	// column.
	slashRow   = regexp.MustCompile(`(?m)^\s*(❯ )?/[a-z][a-z-]*\s{2,}\S`)
	slashHelp  = regexp.MustCompile(`(?m)^\s*(❯ )?/help\s{2,}\S`)
	slashModel = regexp.MustCompile(`(?m)^\s*(❯ )?/model\s{2,}\S`)
	slashMore  = regexp.MustCompile(`↓ \d+ more`)

	// The help dialog opened by /help.
	helpDialog = regexp.MustCompile(`(?i)shortcuts|commands`)

	// Toast for a feature the daemon lacks: "<what> needs daemon support (<gate>)".
	needsSupport = regexp.MustCompile(`needs daemon support`)

	// Composer placeholder or banner for a read-only attachment.
	readOnly = regexp.MustCompile(`(?i)observer|read only`)
)
