package event

const (
	// IDESelectionChanged reports the selection of the editor connected
	// to a session (its MCP server "ide" sent selection_changed; Claude
	// Code's ideSelection, docs/protocol/ide.md). Payload: {file_path,
	// text, line_start, line_count}; line_start is 1-based, line_count 0
	// with an empty selection (the cursor in a file).
	IDESelectionChanged = "ide.selection_changed"
	// IDEAtMentioned reports the editor's at_mentioned notification (the
	// user sent a file or lines to the session from the editor): payload
	// {file_path, line_start?, line_end?}, 1-based.
	IDEAtMentioned = "ide.at_mentioned"
	// IDEDiffOpened: the pending Edit or Write of an approval is shown
	// as a diff in the session's editor (ide.diff.open); the answer
	// given there answers the prompt. Payload: {approval_id, ide_name,
	// tab_name}.
	IDEDiffOpened = "ide.diff_opened"
	// IDEDiffClosed: the editor's diff of an approval is gone. Payload:
	// {approval_id, outcome}: "saved" (accepted, with the editor's
	// text), "accepted" (the tab was closed), "rejected", "answered"
	// (the prompt was answered elsewhere) or "failed" (the editor did
	// not show it or went away: the prompt still waits).
	IDEDiffClosed = "ide.diff_closed"
)

func init() { RegisterEphemeral(IDESelectionChanged, IDEAtMentioned, IDEDiffOpened, IDEDiffClosed) }
