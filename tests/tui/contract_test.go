package tui

import (
	"regexp"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// This file is the whole contract between the scenarios and sxh-tui:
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
// `sxh-tui --resume <id>`).
func resumeArgs(sessionID string) []string { return []string{"--resume", sessionID} }

// tuiEnv is the hermetic environment of the TUI process. HermeticEnv
// already pins TERM, isolates HOME/XDG_* and switches animation off
// (SXH_TUI_REDUCED_MOTION=1 and SXH_TUI_MOTION=off).
func tuiEnv(d *harness.Daemon, home string) []string {
	return harness.HermeticEnv(home,
		"SXH_SOCKET_PATH="+d.Socket,
		"SXH_DATA_DIR="+d.DataDir,
	)
}

// ---- visual grammar (design §2.1, §2.3) ----

const (
	promptGlyph   = "❯"                // composer prompt and user messages
	bulletGlyph   = "●"                // assistant text and tool headers
	resultGlyph   = "⎿"                // tool results and traces
	hintShortcuts = "? for shortcuts"  // footer, idle only
	hintInterrupt = "esc to interrupt" // footer, while a turn runs

	modeAcceptEdits = "accept edits on" // footer mode segment
	modePlan        = "plan mode on"

	permissionQuestion = "Do you want to proceed?" // permission pane (§2.4.1)
)

var (
	// The default mode shows "manual mode on" or no mode segment at all.
	anyModeOn = regexp.MustCompile(`(accept edits|plan|bypass permissions|don't ask) (mode )?on`)

	// Numbered permission options: "1. Yes" first, a "No" option later.
	optionYes = regexp.MustCompile(`1\. Yes`)
	optionNo  = regexp.MustCompile(`\d\. No`)

	// A shell tool row: "● Bash(echo …)" (the daemon's execute_shell).
	shellToolRow = regexp.MustCompile(`● ?(Bash|Shell|execute_shell)\(`)

	// Tool row states (§2.3).
	toolRejected   = regexp.MustCompile(`(?i)not run|rejected|denied`)
	approvedByPeer = regexp.MustCompile(`(?i)approved by`)

	// "⎿  Interrupted · What should the agent do instead?"
	turnInterrupted = regexp.MustCompile(`(?i)interrupted`)

	// Toast on the first Ctrl+C: "Press Ctrl-C again to exit".
	exitHint = regexp.MustCompile(`(?i)ctrl.c again to exit`)

	// Exit line on the main screen:
	// "Session <name> keeps running in sxhd · resume: sxh-tui --resume <id>".
	resumeLine = regexp.MustCompile(`sxh-tui --resume (\S+)`)

	// Warning row while the daemon is unreachable:
	// "⚠ sxhd connection lost · reconnecting in 4s".
	reconnecting = regexp.MustCompile(`(?i)reconnecting|connection lost`)

	// Plan approval pane (§2.4.2): "Ready to code?" … "1. Yes, and
	// auto-accept edits".
	planApproval = regexp.MustCompile(`(?i)ready to code|would you like to proceed`)

	// Paste collapse placeholder (plan D4): "[Pasted text #1 +5 lines]".
	pastedPlaceholder = regexp.MustCompile(`\[Pasted text #\d+ \+\d+ lines\]`)

	// Slash menu rows.
	slashHelp  = regexp.MustCompile(`(?m)^\s*/help\b`)
	slashModel = regexp.MustCompile(`(?m)^\s*/model\b`)
)
