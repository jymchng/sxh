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
)

func init() { RegisterEphemeral(IDESelectionChanged, IDEAtMentioned) }
