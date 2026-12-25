# Protocol: the connected editor (selection, diagnostics, diff)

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

## The editor's tools and notifications

The daemon holds the editor's connection (the session's MCP server `ide`,
set by `/ide` through `session.configure {mcp_config}`). As Claude Code
2.1.337 does:

- of the editor's tools the model is offered only
  `mcp__ide__getDiagnostics` and `mcp__ide__executeCode`, with the
  permission of any MCP tool; the others (`openDiff`, `close_tab`,
  `closeAllDiffTabs`, …) are the daemon's own;
- once the server is connected the daemon sends it the notification
  `ide_connected {pid}`. The pid is the daemon's: it is the process
  that holds the connection (Claude Code sends its own, the terminal's);
- `/mcp`, its verbs and its argument completion leave the server `ide`
  out (the client hides it; `mcp.list` still returns it).

Claude Code's `log_event` notification only feeds its telemetry, and its
2.1.337 bundle never calls `openFile`: sxh sends neither.

## New diagnostics after an edit (feature `ide_diagnostics`)

Before `Edit` or `Write` runs, the daemon asks the editor for the file's
problems (`getDiagnostics {uri: "file://<path>"}`, at most 500 ms; after
3 timeouts in a row no more baselines are taken until the server
reconnects; never with the server named `Claude Code JetBrains Plugin`).
Before the next model request it asks for all problems
(`getDiagnostics {}`, at most 2 s) and keeps, for the files with a
baseline, those that were not in it (same message, severity, source,
code and range). `_claude_fs_right:<path>` entries, the editor's right
side of a diff, replace the file's when they changed. Each turn starts
with no baselines, and asks the editor to close the diff tabs it left
(`closeAllDiffTabs`).

New problems are a notice of kind `ide_diagnostics` (an `api_system`
item `{kind, text, state}`, after the output style reminder; Claude
Code's `diagnostics` attachment):

```
<new-diagnostics>The following new diagnostic issues were detected:

a.go:
  ✘ [Line 3:9] undefined: y [UndeclaredName] (compiler)</new-diagnostics>
```

Symbols: `✘` Error, `⚠` Warning, `ℹ` Info, `★` Hint, `●` otherwise;
`[code]` and `(source)` only when the editor gave them. The list is cut
at 4000 characters (`…[truncated]`). The text comes from files: tags
that would close or open the frame or a system reminder are made inert.
`state` is JSON `{"files":[{"uri","diagnostics":[{"message","severity",
"range":{"start":{"line","character"},"end":{…}},"code","source"}]}]}`
for clients. Like every attachment the notice is left out under
`CLAUDE_CODE_DISABLE_ATTACHMENTS` and in simple mode.

The TUI shows `Found 2 new diagnostic issues in 1 file (ctrl+o to
expand)`, and in the detailed transcript each file (`a.go (file://):`)
with its lines.

## A proposed edit as a diff in the editor (feature `ide_diff`)

### `ide.diff.open`

Params `{approval_id, ide_name?, running_in_windows?}`; role approver;
the session is the approval's. Result `{opened, ide_name?, tab_name?,
reason?}`.

The approval must be a pending `Edit` or `Write` of a session whose
`ide` server is connected. The daemon then calls the editor's
`openDiff {old_file_path, new_file_path, new_file_contents, tab_name}`
(both paths the file's; the contents are the whole file after the
edit; the tab is named `✻ [Claude Code] <file> (<6 characters>) ⧉`) and
answers at once with `opened: true`. With `running_in_windows` under
WSL the paths are given as `wslpath -w` prints them. `opened: false`
comes with `reason`: `not_connected`, `not_pending`, `not_an_edit`,
`notebook` (`.ipynb`), `unreadable`, `too_large`, `no_change`.

The client decides to ask: Claude Code's `diffTool` (`auto`, the
default, or `terminal`) is a preference of the person at the terminal,
and the client knows the editor's name and lock file.

### What the editor answers

| Editor | Outcome | The approval |
|---|---|---|
| `FILE_SAVED` and the saved text | `saved` | approved by `ide`; when the text differs from the proposal, with `updated_input` (Edit: `old_string` the whole file, `new_string` the saved text; Write: `content`), so the permission rules check what will be written; nothing left to change: denied |
| `TAB_CLOSED` | `accepted` | approved as proposed |
| `DIFF_REJECTED` | `rejected` | denied and the turn interrupted, like "No" in the prompt |
| anything else, an error, a lost connection | `failed` | stays pending |
| (a client answered the prompt first) | `answered` | as that client decided |

The tab is closed in every case (`close_tab {tab_name}`).

When the person changed the text, the tool result tells the model: Edit
`The file <path> has been updated successfully.  The user modified your
proposed changes before accepting them. .`, Write `The file <path> has
been updated successfully. The user modified your proposed content
before accepting it.` (`File created successfully at: <path> The user
…` for a new file). This holds for any `updated_input` a person sends
with an approval of Edit or Write that changes what is written.

### Events (ephemeral)

- `ide.diff_opened {approval_id, ide_name, tab_name}`: the editor shows
  the change.
- `ide.diff_closed {approval_id, outcome}`: it no longer does
  (`saved`, `accepted`, `rejected`, `answered`, `failed`).

### The client (sxh's TUI)

While the editor shows the change the prompt is titled `Opened changes
in <editor> ⧉` and has no diff; in the terminal of an editor of VS
Code's family the dim line `Save file to continue…` stands under the
file name. Its answers work as always. After `failed` the prompt shows
its own diff again (Claude Code keeps the title; see
`docs/differences-from-cc.md`). `/config` has the row `Diff tool`
(`terminal`, `auto`) while the session has an editor.
