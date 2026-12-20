package server

// Features of gap-wave-2 package D (2026-12-13; docs/protocol/agents.md,
// docs/protocol/ide.md):
//   - session_start_error: a background session `sxh --bg` created with
//     an option the session program refuses (owner decision OWN-050)
//     carries metadata start_error and start_prompt; session.overview
//     reports it as failed with start_error and start_prompt until it
//     runs something, and its jobs/<short>/state.json says failed;
//   - ide_selection: the "ide" server's selection_changed and
//     at_mentioned notifications become the events ide.selection_changed
//     and ide.at_mentioned; turn.submit takes ide_selection, Claude
//     Code's selected_lines_in_ide and opened_file_in_ide.
func init() {
	RegisterFeatures("session_start_error", "ide_selection")
	// unknown_command: turn.submit's unknown_command, Claude Code
	// 2.1.351's note before a prompt that starts with a slash command
	// the client has no command for (print mode).
	RegisterFeatures("unknown_command") // application.FeatureUnknownCommand
}
