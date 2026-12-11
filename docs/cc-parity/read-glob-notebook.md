# read_file, search_files and notebook_edit as Claude Code's Read, Glob and NotebookEdit

Owner request (2026-12-06): "Align sxh tools with Claude Code tools, 100%
alignment. Build … NotebookEdit." Reference: Claude Code 2.1.336 (the Read,
Glob and NotebookEdit tools of its bundle: prompts, input schemas,
`validateInput`, `call`, `mapToolResultToToolResultBlockParam` and
`renderToolResultMessage`). Requirements: TOOL-20 … TOOL-27
(`docs/tui/research/requirements.md` §1.9a). Model-facing texts name sxh and
sxh's tool names (`read_file`, `edit_file`, `search_text`, `execute_shell`),
per owner decision; otherwise they are Claude Code's, word for word.

Capability strings: `tool_read`, `tool_glob`, `tool_notebook_edit`
([permissions](../protocol/permissions.md)) and `tool_result_media`
([turns](../protocol/turns.md), "Media and read summaries").

## read_file = Read

### Text (TOOL-20)

| Case | Claude Code | sxh |
|---|---|---|
| Output format | `cat -n`: line number, a tab, the line | same (`N\t<line>`) |
| Input | `file_path`, `offset`, `limit`, `pages`, `allow_large`; numbers may come as strings or one-element arrays; a negative offset or a limit below 1 is dropped | `path` (or `file_path`), same fields and coercions; the `Read` alias maps Claude Code's input |
| Default range | whole file within the limits ("reads up to 2000 lines" in the prompt) | same |
| Size limit | whole-file read over 256 KiB: `File content (<size>) exceeds maximum allowed size (<max>). Use offset and limit parameters …` | same text |
| Token limit | 25000 tokens: `File content (N tokens) exceeds maximum allowed tokens (25000). …`, or the first page with the `[Truncated: PARTIAL view — …]` banner | same texts; a cut read is a partial read for TOOL-01 |
| Token count (2.1.341, live) | estimate = Math.round(UTF-16 length / 4), / 2 for JSON and notebooks; at most cap / 4: not counted; otherwise `POST /v1/messages/count_tokens?beta=true` with the session's model, the text (a notebook: its cells JSON) as the one user message and `"tools": []`, betas `claude-code-20250219,interleaved-thinking-2025-05-14,context-management-2025-06-27,token-counting-2024-11-01`; a failed count falls back to the estimate | same on an Anthropic provider; an OpenAI-compatible provider has no count_tokens, so the estimate is used, as Claude Code does when the count fails ([differences](../differences-from-cc.md#read-token-count-on-openai-compatible-providers-2026-12-11)) |
| First page | lines 1-n, n = floor(lines × cap / tokens × 0.85); one long line: the first floor(characters × cap / tokens × 0.85) UTF-16 units | same |
| Banner (2.1.341, live) | `[Truncated: PARTIAL view — <absolute path>: …]` as a role `system` message after the tool result (it carries the last cache breakpoint), not in the result | same (`tools.Result.SystemNote`, stored as an `api_system` item); a model that takes no mid-conversation system message gets it as a `<system-reminder>`, as every system message |
| Line range over the limit | `The requested line range contains over <size> of text, …` | same |
| `allow_large` | lifts the limits to the room left in the context | lifts them to a fixed 100000 tokens (a tool does not know the room left) |
| Empty file | `<system-reminder>Warning: the file exists but the contents are empty.</system-reminder>` | same |
| Offset past the end | `<system-reminder>Warning: the file exists but is shorter than the provided offset (N). The file has M lines.</system-reminder>` | same |
| Missing file | `File does not exist. Note: your current working directory is <cwd>.` plus its did-you-mean guesses | same, with the workspace root as the cwd |
| Directory | `EISDIR: illegal operation on a directory, read '<path>'` | same |
| Binary extension | refused before the permission prompt: `This tool cannot read binary files. The file appears to be a binary .<ext> file. …` | same (`tools.Validator`) |
| UTF-16 (BOM) and CRLF | decoded; CRLF shown as LF | same |
| Re-reading an unchanged file | 2.1.336 no longer returns the `File unchanged since last read` stub (`readOutputDropsFileUnchanged` in its remote protocol versions; the strings stay only to recognise old transcripts) | no stub: the file is read again |
| Read state | a read records the file for Edit/Write/NotebookEdit | same (`filestate.go`); a notebook read counts |

### Images (TOOL-21)

Claude Code sniffs PNG, JPEG, GIF and WebP by their magic bytes, returns an
`image` content block in the tool_result, and scales an image over
2000x2000 or about 3.75 MB of raw bytes down (re-encoding as JPEG),
adding `[Image: original WxH, displayed at wxh. Multiply coordinates by F
to map to original image.]`. A file with an image extension whose bytes are
not an image is refused with its `Detected: …` text. sxh does the same in
Go. The row shows `Read image (<size>)`.

Tool results with images and documents travel as `tools.Result.Parts` →
`providers.ToolResultBlock.Parts`:

- Anthropic: the tool_result's `content` is the list of blocks (`image` and
  `document` with a base64 `source`, `text`), as Claude Code sends it.
- OpenAI-compatible: a `tool` message holds text only, so the text goes in
  the tool message and the images and documents of all the round's results
  follow in one user message (`Content of the tool result <call_id>:`,
  `image_url` data URLs, `file` parts for PDFs).
- The `tool_result` item keeps `parts`, so a resumed session sends the same
  blocks; history token estimates count about 1600 tokens per image.

### PDFs (TOOL-22)

| Case | Claude Code | sxh |
|---|---|---|
| Up to 10 pages, up to 20 MB | one `document` block | same |
| More than 10 pages, no `pages` | `This PDF has N pages, which is too many to read at once. Use the pages parameter …` | same |
| `pages` | `"3"`, `"1-5"`, `"10-"`; at most 20 pages; invalid ranges refused before the prompt with its texts | same texts |
| Page images | pages rendered with pdftoppm, one image block each, `PDF pages extracted: …` | same (needs poppler-utils) |
| Errors | password-protected, empty page tree, outside the document, corrupted, not a PDF | same texts |
| Row | `Read PDF (<size>)`, `Read N pages (<size>)` | same |

### Notebooks (TOOL-23)

Each cell as `<cell id="…">` (with `<cell_type>`/language marks for non-code
cells), its source, then its outputs: text, `stream`, `execute_result`,
`display_data`, errors (`ename: evalue` and the traceback), images as image
blocks; outputs over the limit become `Outputs are too large to include. Use
execute_shell with: cat <notebook_path> | jq '.cells[N].outputs'`. Cells
without an id are named `cell-N`. Size and token limits use Claude Code's
texts. Row: `Read N cells`, or `No cells found in notebook`.

## search_files = Glob (TOOL-24)

| Case | Claude Code | sxh |
|---|---|---|
| Input | `pattern`, `path` (optional; its "DO NOT enter undefined or null" note) | same |
| Selection | `rg --files --glob <pattern> --sort=modified`, hidden and ignored files included, links not followed | same rules, walked in Go |
| Absolute pattern | searched below the folders before its first glob character | same |
| Order | modification time | same |
| Limit | 100 paths, then `(Showing N of M matching files; K more are not listed. Narrow the pattern or path to see the rest.)` | same |
| No match | `No files found` | same |
| Bad path | `Directory does not exist: <path>. Note: your current working directory is <cwd>.`, `Path is not a directory: <path>` | same |
| Paths | relative to the cwd | relative to the workspace root, absolute outside it |
| Row | `Search(pattern: "…", path: "…")`, `Found N files` | same |

## notebook_edit = NotebookEdit (TOOL-25)

| Case | Claude Code | sxh |
|---|---|---|
| Input | `notebook_path`, `cell_id`, `new_source`, `cell_type` (`code`/`markdown`), `edit_mode` (`replace` default, `insert`, `delete`) | same; `path` also taken |
| Read first | the notebook must have been read, and not changed since (Edit's texts) | same (TOOL-01 state; `File has not been read yet. …`, `File has been modified since read, …`) |
| Not a notebook | `File must be a Jupyter notebook (.ipynb file). For editing other file types, use the FileEdit tool.` | same, naming `edit_file` |
| Insert without a type | `Cell type is required when using edit_mode=insert.` | same |
| No cell id | `Cell ID must be specified when not inserting a new cell.` | same |
| Unknown cell | `Cell with ID "<id>" not found in notebook.`, `Cell with index N does not exist in notebook.` (`cell-N`) | same |
| Missing or broken file | `Notebook file does not exist.`, `Notebook is not valid JSON.` | same |
| Insert | after `cell_id`, or first without one; nbformat ≥ 4.5 gives the new cell a random id | same (8 hex digits) |
| Replace | the source replaced; a code cell's outputs cleared and `execution_count` null; changing to markdown drops them | same |
| Write-back | `JSON.stringify(nb, null, 1)`, key order kept, final newline as before | same |
| Results | `Updated cell <id> with <source>`, `Inserted cell <id> with <source>` (or `a new cell`), `Deleted cell <id>` | same |
| edit_file on a notebook | `File is a Jupyter Notebook. Use the NotebookEdit to edit this file.` | same, naming `notebook_edit` |
| Permission | a file edit (`Edit(…)`/`NotebookEdit(…)` rules, acceptEdits) | same (effect write; `NotebookEdit` rules map to the file edit tools) |
| Row | `Edit Notebook(<path>@<cell>)`, `Updated cell <id>:` and the source | same |

## list_directory (TOOL-27)

Claude Code 2.1.336 has no LS tool: the model lists folders with Glob or
Bash. sxh keeps `list_directory`: it is a read-only tool that `Read(…)`
rules already cover, the TUI groups it ("Listed N directories"), older
sessions call it, and it costs the model one short description. Removing it
would be a protocol and history change for no behaviour gain; it can be
dropped later if the owner wants the tool list identical.

## Remaining differences

- `allow_large` lifts the limits to a fixed 100000 tokens, not to the room
  left in the context.
- Glob and the notebook reader run in Go, not through ripgrep; their
  results are the same for ordinary trees.
- Image scaling is pure Go: a WebP over the size limits cannot be scaled
  (no WebP decoder in the standard library). PDF page images need
  `pdftoppm`/`pdfinfo`.
- Claude Code's text mode for very long PDFs (`isReadAsText`, behind a
  flag) is not taken.
- OpenAI-compatible providers get images and PDFs in a user message after
  the tool messages; whether a gateway accepts `file` parts depends on it.
- OpenAI-compatible providers have no `count_tokens`: Read sizes a large
  text with the estimate, as Claude Code does when its count fails.
- Paths in results are relative to the workspace root, not to a shell cwd.
- `list_directory` exists in sxh and not in Claude Code (above).
