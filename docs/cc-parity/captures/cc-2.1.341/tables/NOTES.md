# Markdown tables: Claude Code 2.1.341 (OWN-014 P10)

## How the captures were made

2026-12-12, Claude Code 2.1.341 (the linux-x64 binary) in tmux on a private
socket (`tmux -S`), with HOME and CLAUDE_CONFIG_DIR set to a fresh copy of an
onboarded parity home under `/tmp/salvtui/c/<case>/home`, the workspace
`/tmp/salvtui/c/<case>/ws` trusted, `ANTHROPIC_BASE_URL` pointing at a local
scripted stub of the Messages API (it answers a prompt `cap-<name> go` with a
fixed script of text, thinking and tool calls), a dummy key, never logged in.
`*.txt` is `capture-pane -p`, `*.ansi` is `capture-pane -e -p` (colours).
The code read beside the captures is the 2.1.337 bundle (2.1.341 ships
bytecode; its strings were checked to be the same).

## Files and what they show

- `table-80.txt/.ansi` (80 columns): a table whose natural width is larger
  than the terminal keeps its grid. The grid is drawn at indent 2 and is
  at most columns−4 wide; every column keeps at least its longest word,
  the spare width is shared in proportion to what each column lacks; cells
  wrap inside the grid; shorter cells of a row are centred vertically
  (their extra line goes below when the difference is odd); the header is
  centred and **not bold**; a rule follows the header and every row. A
  wrapped line that starts after a break inside a word keeps the leading
  space (` keyword search`: wrap-ansi with trim off).
- `table-120.txt` (120 columns): the same table; two-line cells beside
  one-line cells.
- `table-small.txt`: a small table keeps its natural widths (at least 3
  cells a column) with left, right and centre alignment.
- `table-40.txt` (40 columns): the narrow form. When the grid cannot fit,
  each row is a record: bold `Header:` and the value, continuation lines
  indented 2, a `─` rule of min(width, 40) cells between records.
- `table-tall-120.txt` (120 columns): a cell that would need more than 4
  lines also gives the record form, even when the grid would fit.

From the 2.1.337 code: more than 200 rows are cut with a dim
`… +N more rows` line.

sxh: `internal/tui/transcript/markdown.go` (table, tableRecords); tests
TestMarkdownTableWrapsCellsInGrid, TestMarkdownTableAlignment,
TestMarkdownTableFallback, TestMarkdownTableRowCap, with the expected text
copied from these files.
