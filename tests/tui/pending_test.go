package tui

import "testing"

// Scenarios for features that are still being built. Each one skips
// with TODO(<work package>) so `go test -v` lists what is missing; none
// of them asserts anything yet. When a package lands, replace the skip
// with the scenario (docs/tui/plan.md §3 has the package contents,
// docs/tui/research/test-plan.md §2(d) the scenario list).

// TUI-2: composer and keys.

func TestTODOHistorySearch(t *testing.T) {
	todo(t, "TUI-2", "Ctrl+R history search over earlier prompts, scoped to the workspace")
}

func TestTODOQueuedPromptsAndTakeBack(t *testing.T) {
	todo(t, "TUI-2", "type and submit while a turn runs: the prompt shows as queued, Up takes it back, it runs after the turn")
}

func TestTODOShellModeAndFileMentions(t *testing.T) {
	todo(t, "TUI-2", "`!` shell mode (user_shell) and `@` file completion (workspace_files)")
}

func TestTODOExternalEditorAndVimMode(t *testing.T) {
	todo(t, "TUI-2", "Ctrl+G opens $EDITOR on the draft; vim mode keys")
}

// TUI-3: approvals, modes, plan. Shift+Tab and plan mode already have
// scenarios (TestShiftTabModeCycle, TestPlanModeFlow) that skip until
// the daemon advertises permission modes.

func TestTODOScopedApprovals(t *testing.T) {
	todo(t, "TUI-3", "/permissions (the \"Yes, and don't ask again for …\" answer has TestToolApprovalDontAskAgain)")
}

func TestTODOQuestionPane(t *testing.T) {
	todo(t, "TUI-3", "the model asks a question (interactions): the question pane, answer, turn continues")
}

func TestTODOTodoPanel(t *testing.T) {
	todo(t, "TUI-3", "todo list panel updates live from session.todos at small sizes")
}

// TUI-4: sessions, model, context.

func TestTODOResumePicker(t *testing.T) {
	todo(t, "TUI-4", "`sxh -r` without an id: the full-screen picker with preview and rename")
}

func TestTODOModelPicker(t *testing.T) {
	todo(t, "TUI-4", "/model opens the model picker (model_switch); the footer shows the new model")
}

func TestTODOContextUsageCompact(t *testing.T) {
	todo(t, "TUI-4", "/context, /usage, /cost and /compact against the daemon's context and usage methods")
}

func TestTODORewindAndFork(t *testing.T) {
	todo(t, "TUI-4", "Esc Esc rewind, /branch and /fork (rewind, fork)")
}

// TUI-5: background work, agents, hub. Test-plan scenario 15.

func TestTODOSubagentsAndBackgroundTasks(t *testing.T) {
	todo(t, "TUI-5", "subagent rows, the agents panel and /tasks render live scripted subagent and background-process events at small sizes without overflow")
}

func TestTODOHubScreen(t *testing.T) {
	todo(t, "TUI-5", "hub screen: peek, reply and approve across sessions; message lines")
}

// TUI-6: transcript and terminal.

func TestTODOTranscriptDetailAndSearch(t *testing.T) {
	todo(t, "TUI-6", "Ctrl+O detail view, transcript search and prompt jumps")
}

func TestTODOMouseSelectionAndCopy(t *testing.T) {
	todo(t, "TUI-6", "mouse wheel scroll, drag selection and copy (OSC 52, native and tmux clipboards)")
}

func TestTODOThemesAndLinearMode(t *testing.T) {
	todo(t, "TUI-6", "light, daltonized and ANSI themes; --linear screen-reader output; title, progress and notifications")
}
