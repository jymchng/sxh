# Terminal, second round (OWN-122)

Claude Code 2.1.358, 2026-12-28, in tmux (private socket), offline: an
isolated home and `CLAUDE_CONFIG_DIR`, a dummy API key,
`ANTHROPIC_BASE_URL` on the parity stub (`tests/parity/cmd/parity-stub`)
and `HTTPS_PROXY` on a closed port. Screens are `tmux capture-pane -p`,
trailing spaces removed. The home path is replaced by a placeholder of
the same length (`/home/xxx…`). sxh ran beside it with the same keys;
the facts are in `docs/cc-parity/knowledge/14-tui.md`, "Second round,
terminal (OWN-122)".

The stub answers a prompt by its name: `zperm` (Bash `touch perm.txt`),
`zmulti` (a Bash command of four lines), `zwrite` (Write `new.txt`),
`zask` (AskUserQuestion), `znb` (NotebookEdit of a notebook not read),
`zlong` (twelve paragraphs, a code block, a list, a table), `zwrap`
(paragraphs of measured width).

| File | What |
|---|---|
| `ctrl-c-dialogs.txt` | Ctrl+C on `/status` (120x45): the key row after the first press, 1.6 s later, and after two presses 0.25 s apart. Ctrl+C on a Bash permission prompt (100x40): the first press and the second. |
| `permission-rows.txt` | A Bash prompt opened on 28 rows and on 27 rows; a Write prompt opened on 27 rows, the same prompt after a resize to 40 rows, and one opened on 40 rows. Width 100. |
| `refused.txt` | 100x40, empty rows left out: a question closed with Esc; a four-line command waiting and after Esc; the `zwrap` paragraphs. |
| `transcript-search.txt` | Ctrl+O after `zlong` (100x40): the footer, `/` from the top of the transcript, a typed query, Enter, `n`, Esc. |
| `notebook-detail.txt` | A failed NotebookEdit in the detailed view and in the brief view (100x40). |
