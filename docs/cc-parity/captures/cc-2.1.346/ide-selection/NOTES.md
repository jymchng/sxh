# Claude Code 2.1.346: the connected editor's selection (knowledge 01:104)

Probe of 2026-12-13 (gap wave 2, package D). Claude Code 2.1.346 in tmux
(150x40), a scratch HOME copied from the start template, a recording
parity stub as the API (dummy key), and a small MCP server playing the
editor: a lock file `<home>/.claude/ide/<port>.lock` with `ideName
"Visual Studio Code"`, transport SSE, `CLAUDE_CODE_SSE_PORT=<port>`. The
probe server sent `selection_changed` and `at_mentioned` notifications on
command. Home paths are replaced by a placeholder of the same length.

| File | What |
|---|---|
| 01-selection-chip.txt | `selection_changed` lines 1-3 of a.txt, end at character 0: `❯ [⧉ 2 lines selected]` (the pill in colour 74, the draft after it) |
| 02-after-submit.txt | after `what is this`: `⎿  ⧉ Selected 2 lines from a.txt in Visual Studio Code` (2 and a.txt bold) |
| 03-opened-chip.txt | selection without text (cursor in b.txt): `[⧉ In b.txt]` |
| 04-after-opened.txt | after the prompt: no row for an opened file |
| 05-consumed.txt | next prompt: no pill, no attachment (the selection was consumed) |
| 06-denied.txt | settings `Read(./secret.txt)` denied, a selection in secret.txt: the pill shows, but no row and no attachment |
| ide-requests-excerpt.json | the last user message and what follows it in the requests with the attachments (texts cut at 600 characters) |

Findings:

- The selection text goes to the model in the system message after the
  prompt: `The user selected the lines 2 to 3 from <absolute path>:\n<text>\n\nThis may or may not be related to the current task.`
  merged with the adjacent system message (after `# Environment` with a
  blank line). Opened file: `The user opened the file <absolute path> in
  the IDE. This may or may not be related to the current task.`
- Once, on the very first prompt of the first run in a fresh home, the
  selection came as a `<system-reminder>` block at the start of the user
  message instead (seq of the first request in the excerpt). Later
  prompts, a new process and the first prompt after `/clear` all used the
  system message.
- A selection ending at character 0 counts one line less (lines 1-3 with
  end character 0 = 2 lines).
- `[⧉ 1 line selected]` for one line.
- sxh: docs/protocol/ide.md, feature `ide_selection`.
