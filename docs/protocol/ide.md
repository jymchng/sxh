# Protocol: the connected editor's selection

Requirement 01:104 (knowledge base). The editor connected with `/ide` is
the session's MCP server `ide` (see [extensions](extensions.md)). Its
notifications reach the session's clients as events, and a prompt can
carry the selection the client shows, as Claude Code 2.1.346 does
(captures `docs/cc-parity/captures/cc-2.1.346/ide-selection/`).

Feature string (`runtime.capabilities.features`): `ide_selection` — the
two events and the `turn.submit` parameter below.

## Events (ephemeral)

- `ide.selection_changed {file_path, text, line_start, line_count}` — the
  `ide` server sent `selection_changed` (`{selection: {start, end}
  {line, character}, text, filePath}`, 0-based). `line_start` is
  `start.line + 1`; `line_count` is `end.line - start.line + 1`, one
  less when the selection ends at character 0 (the line after the last
  selected one); `text` is empty when nothing is selected (the cursor in
  a file). A notification without `start` or `end` is ignored. Not sent
  to subagent sessions.
- `ide.at_mentioned {file_path, line_start?, line_end?}` — the `ide`
  server sent `at_mentioned` (`{filePath, lineStart?, lineEnd?}`,
  0-based): the user sent a file or lines to the session from the
  editor. Lines are 1-based here. Claude Code inserts `@<path>#L3-5 `
  (`#L3 ` for one line, nothing without lines) at the caret, after a
  space unless the caret follows whitespace; the path is relative to the
  working directory when the file is inside it.

## `turn.submit` `ide_selection`

`turn.submit {..., ide_selection: {file_path, text?, line_start?,
line_count?, ide_name?}}` sends the selection the client offered with the
prompt (Claude Code consumes it: the next prompt has none until the editor
sends another). It is stored in the turn metadata `ide_selection` and, when
the turn starts, becomes (only for a user prompt, not with attachments
disabled):

- with `text` and `line_start`: Claude Code's `selected_lines_in_ide`, a
  system note after the prompt: `The user selected the lines <a> to <b>
  from <file_path>:\n<text>\n\nThis may or may not be related to the
  current task.` (`<b>` is `line_start + line_count - 1`; the text is cut
  at 2000 characters followed by `\n... (truncated)`), and the item's
  `mentions` row `{type: "ide_selection", path, detail: "2 lines", name:
  <ide_name or "IDE">}` (the path relative to the working directory),
  drawn `⎿  ⧉ Selected 2 lines from a.txt in Visual Studio Code`;
- without `text`: Claude Code's `opened_file_in_ide`, the note `The user
  opened the file <file_path> in the IDE. This may or may not be related
  to the current task.`, and no row.

A file a `Read` deny rule covers gives neither (the client still shows the
pill, as Claude Code does).

## The client (sxh's TUI)

The composer shows the selection as a pill before the draft, in the `ide`
theme colour (Claude Code's rgb(71,130,200), 256-colour 74):
`[⧉ 2 lines selected] `, `[⧉ 1 line selected] `, or `[⧉ In a.txt] ` with
nothing selected (the label cut in the middle at 32 columns, `]` shown as
`)`). Backspace at the start of the draft removes it, and that selection is
not offered again; the pill goes when the `ide` server is no longer
connected (`mcp.status_changed`).
