# Team mail in a transcript: Claude Code 2.1.341

How Claude Code draws each kind of `<teammate-message>` block, in the
normal view and with ctrl+o. Read beside the 2.1.337 bundle (`uu`, `LT`,
`NT`, `ki`, `bi`, `dn`, `hT`, `nx`, `dx`, `ux`, `li`, the parser `au`);
the rows below match that code.

## How the captures were made

2026-12-13, Claude Code 2.1.341 (the linux-x64 binary) in tmux on a private
socket (`tmux -S`), `env -i`, HOME and CLAUDE_CONFIG_DIR in a scratch
directory with an onboarded state file and the workspace `/tmp/tmp1/ws`
trusted, a dummy key, `ANTHROPIC_BASE_URL` and the proxies on a dead local
port (no request is needed), `CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=1`,
100 columns by 120 rows.

No model ran: each capture is `claude --resume <id>` of a hand-written
session file (`projects/<workspace>/<id>.jsonl`) whose user messages hold
the mail and whose assistant messages (`A<n> …`) mark the cases. A lead's
mail is in the peer frame (`Another Claude session sent a message:` …
`This came from another Claude session — …`); a teammate's is the blocks
alone. `*.txt` is `capture-pane -p` (trailing spaces removed, runs of more
than three blank rows cut to three: the screen's filler), `*.ansi` is
`capture-pane -e -p`; `*-expanded` is after ctrl+o.

## Cases

`a`: A2 a message with `color="blue" summary="Short summary"`; A3 four
messages (mate, mate, peer, mate); A4 `shutdown_rejected`; A5
`shutdown_approved`; A6 `task_assignment`; A7 `task_completed`; A8
`teammate_terminated`.

`b`: A9 `idle_notification` with `summary`, `completedTaskId` and a
two-line `result`; A10 a message with a summary, then an idle notice; A11
a teammate's opening task from `team-lead` (no colour, a summary, Markdown
body); A12 `shutdown_request` followed by the instruction the teammate's
copy carries; A13 `shutdown_request` alone.

`c`: A14 `plan_approval_request`, then an idle notice; A15 a block
followed by text that is no block; A16 an unknown JSON body with a
summary; A17 idle `failed` (with `failureReason`), then `interrupted`.

## What they show

- Two blank rows above the mail (the message's margin and the first
  block's), one between blocks, one before the next message. A panel
  has one more under it.
- A message: dim `› Message from @<name> (ctrl+o to expand)` (colour 246,
  the `›` too). Neither the summary nor the text shows. Messages that
  follow each other from one sender are one row, `2 messages from
  @<name>`; a row from another sender between them splits the count.
  ctrl+o: `@ <name>❯` in the sender's colour (blue 110, green 35; cyan
  37 when the block has no colour), the summary after it in the text
  colour, the body as Markdown two columns in.
- `shutdown_approved` draws nothing in the normal view; ctrl+o shows it
  as a message (`@ mate❯` over the JSON, sanitized: `paneId` became
  `[invalid id]`).
- Panels are round boxes as wide as the screen, the title bold in the box
  colour, a blank row, the body: `Shutdown request from <name>` (warning,
  220; `Reason: <reason>`; the instruction dim under the box from column
  0, no blank row between); `Shutdown rejected by <name>` (inactive, 246;
  the reason between dashed rules, then dim `Teammate is still working.
  You can ask it to shut down again later.`); `Task #<id> assigned by
  <name>` (cyan, 37; the subject bold, a blank row, the description dim);
  `Teammate stopped (from <name>)` (inactive; the message).
- ctrl+o adds, after the panel's blank row, dim `  Request ID: "<id>"`
  (the id in double quotes) to the shutdown and plan panels.
- A completed task: `@ <name>❯` then `  ⎿  ✔ Completed task #<id>
  (<subject>)` (`✔` green 114, the subject dim), the same in both views.
- Idle: `● Teammate @<name> finished` and the first line of the result,
  dim, with `…` when there is more; `failed: <reason>` and `was
  interrupted` likewise. ctrl+o: ` (task #<id>)` dim after the verb, dim
  `  Last DM: <summary>`, the whole result as Markdown.
- A closing tag that neither the end of the text nor another block
  follows does not end the block: the rest of the text is its body (A15).
- A line that fills the width exactly is followed by one a cell shorter
  (A12: 100 then 99 cells, the word cut one cell early).

sxh: `internal/tui/hub/teammail.go`, tests `TestTeamMailAsClaudeCode`
(these rows at 100 columns), `TestTeamMailColours`,
`TestTeammateOpeningTaskIsMail`, `TestParseTeamMail`.
