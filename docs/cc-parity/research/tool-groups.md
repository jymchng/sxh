# Claude Code collapsed tool groups ("Ran 6 shell commands"): research for sxh parity

Date: 2026-12-03. Subject: Claude Code **2.1.335** (binary strings) and a real
2.1.334 session transcript. This note feeds REND-09 and REND-24 in
`docs/tui/research/requirements.md`.

## Sources and evidence tags

| Tag | Meaning |
|---|---|
| Binary | Minified JavaScript inside the 2.1.335 executable, from a `strings` dump (`cc-strings.txt`, 95 MB). Offsets are byte offsets into that dump; they locate the snippet, they are not stable across builds. Minified names (`zra`, `BM`, …) are the dump's, quoted only to find the code again. |
| Transcript | A real 2.1.334 session (`~/.claude/projects/…/e47adc00-….jsonl` and its subagent transcript). The `.jsonl` keeps raw messages, not rendered rows: it shows which tool sequences a group would fold, not the drawn text. |
| Inferred | A conclusion drawn from the code above, not observed on screen. |

CC was not run live for this note; every wording below is read from the code
that draws it.

## 1. Where it happens

- The transcript is folded before rendering by one pass, `zra(messages, tools,
  {transcriptV2, expandRows, memoryHolders})` (Binary @39162974). It emits a
  synthetic message `{type: "collapsed_read_search", searchCount, readCount,
  listCount, memorySearchCount, memoryReadCount, memoryWriteCount,
  readFilePaths, searchArgs, latestDisplayHint, messages, displayMessage,
  uuid: "collapsed-<uuid of the first member>"}`, plus `bashCount`,
  `gitOpBashCount`, `commits`, `pushes`, `branches`, `prs`, `mcpCallCount`,
  `mcpCallLabels`, `hookCount`, `thoughtForMs` and `latestThinkingSummary`
  when present (`a8i`, Binary @39158596; accumulator `_nt`, Binary @39158033).
- The render-hook registry names the row: `ToolGroup: {drawnBy:
  "CollapsedReadSearchContent"}` (Binary @22810017). The component (`BM`,
  Binary @59008696) draws one header line, optional hint lines, and failure
  rows.
- `grouped_tool_use` is a different fold (several parallel calls of the same
  tool, for example Agent launches) and is not the subject here.

## 2. Which calls are collapsible

`X8e(toolName, input, tools)` decides (Binary @39148835):

| Call | Collapsible as | Notes |
|---|---|---|
| Read | read | `isSearchOrReadCommand() → {isRead: true}` (Binary @38599997) |
| Grep, Glob | search | both return `{isSearch: true}` (Binary @34810729, @34817724) |
| Bash / PowerShell, read-only command | search, read or list | classifier `nZi` (§2.1) |
| Bash / PowerShell, any other command | shell command | **only in fullscreen mode**: `isCollapsible: de \|\| (gm() ? isBashTool : false)`, `isBash: gm() ? !de && isBashTool : void 0`, with `vd=[Bash, PowerShell]` (Binary @30413673) |
| MCP tool | MCP call | "called <server> N times"; a failed call of an unknown server pops out of the group |
| Read of a memory file / Grep or Glob over the memory directory / Edit or Write of a memory file | memory read / search / write | `recalled N memor(y\|ies)` (distinct files), `searched memories` (no count), `wrote N memor(y\|ies)`; no display hint |
| scratchpad edits, REPL helpers | scratchpad / absorbed | not applicable to sxh |
| Edit, Write, Agent, TaskStop, Monitor, WebFetch, everything else | **not collapsible** | they keep their own rows |

Edits are **not** grouped in the normal transcript. `editFileCount`,
`linesAdded`, `linesRemoved`, `otherToolCount` and `agentCount` belong to a
second fold, `t2s` (Binary @39175675), used only by the brief/remote-viewer
view (`transcriptV2` or a delegated session), which collapses a whole turn.

### 2.1 Fullscreen gate

`gm()` is the fullscreen test (Binary @32285925): on for
`CLAUDE_CODE_SESSION_KIND=bg` and `CLAUDE_CODE_NO_FLICKER=1`, off for tmux
`-CC` and Windows over SSH, otherwise the `fullscreen`/`default` setting, a
fresh install, or a server gate. The renderer's mode is
`gm() ? "fullscreen" : "inline"` and `bi() === (mode === "fullscreen")`
(Binary @46973222). The renderer counts shell commands only when `bi()`:
`Cn = N ? Math.max(0, bash - gitOpBashCount) : 0` (in `BM`).

So "Ran N shell commands" is a **fullscreen-mode** behaviour. The owner's
session that showed it ran as `"sessionKind": "bg"` (Transcript), which turns
fullscreen on. sxh is fullscreen only (plan A5), so the fullscreen rules
apply to it.

### 2.2 Read-only shell commands

`nZi(command)` (Binary @39322361) classifies a Bash command. The first word,
and the first word of every simple command in it (split on pipes, `&&`,
`||`, `;`), must be in one of these sets (Binary @39321820):

- search: `find grep rg ag ack locate which whereis`
- read: `cat head tail less more wc stat file strings jq awk cut sort uniq tr`
- list: `ls tree du`
- neutral (skipped): `echo printf true false :`

It is not read-only when a redirection writes anywhere but `/dev/null`, when
`sort` has `-o`/`--output`, when `find` has an action flag such as `-exec`,
`-delete`, or when a `cat` heredoc is involved. The result has one flag per
set seen; the fold tests them in the order list, then search, then read (a
`ls | grep` counts as a listing, a `cat f | grep x` as a search).

## 3. What breaks a group

In `zra` a group is open while members keep coming; it is flushed (`Ve()`)
by any message that is not absorbed:

- Absorbed into the open group: further collapsible tool calls; tool results
  of the group's own calls; thinking blocks with text (they add
  `thoughtForMs`, the time since the previous message, each step capped at
  10 minutes, `Zzs=600000`); PreToolUse hook summaries (counted).
- Deferred, without breaking the group: system messages, attachments, empty
  thinking blocks, and assistant text that is only the "no content" marker.
  They are emitted after the group.
- Breaks the group: assistant text with content, a non-collapsible tool call,
  a user prompt, queued commands and task notifications.
- A group can have **one member**: a lone Read renders as `Read 1 file`, a
  lone shell command as `Ran 1 shell command`.
- Pop-outs: a shell command whose result carries a `bashEditDiff` (it edited
  files) is taken out of the group and rendered as its own row; an MCP call
  of an unknown server pops out when it fails.

Transcript evidence (subagent, 359 calls, every thinking block redacted to
empty text): the sequence reads `… Monitor Bash×6 THINK Bash×3 TEXT Bash …`.
Empty thinking does not break a run, so `Bash×6` folds into one
`Ran 6 shell commands` row and the `Bash×3` after the next thinking block
continues a group until the `TEXT` (assistant prose) closes it; `Monitor`,
`Write` and `TaskStop` always break runs. The main transcript has
`Bash, Bash, Bash` then `Agent`: one `Ran 3 shell commands` row, then the
Agent row.

## 4. Counting

- reads: the number of distinct `file_path`s read
  (`readFilePaths.size`); when no call had a path (only `cat`/`head`…
  through Bash), the number of read operations
  (`g = paths.size > 0 ? paths.size : readOperationCount`, `a8i`). Reading
  the same file twice is `Read 1 file`.
- searches, listings, shell commands: one per call.
- shell commands that committed, pushed, merged or touched a PR are taken out
  of the count and shown as `committed <sha>`, `pushed to <branch>`,
  `merged <ref>`, `created PR #N` parts instead (fullscreen only).

## 5. The header line

Parts are built by `uo(key, verb, object)` (in `BM`, Binary @59022746): the
first part is capitalised, the others are joined with `", "`. The object is
`<bold count> <noun>` (`io`, Binary @59035010) with the plural from
`P(n, noun, nouns = noun + "s")` (Binary @21299572). Order and verbs (done /
running):

| Order | Part | Done | Running |
|---|---|---|---|
| 1 | reasoning | `Thought for <d>` (d ≥ 1s) | `Thinking for <d>` (ticking) |
| 2 | edits (brief view only) | `edited N files +a -r` | `editing …` |
| 3 | git (fullscreen) | `committed <sha>`, `pushed to <b>`, `merged <ref>`, `created PR #N` | same |
| 4 | searches | `searched for N pattern(s)` | `searching for N pattern(s)` |
| 5 | reads | `read N file(s)` | `reading N file(s)` |
| 6 | listings | `listed N director(y\|ies)` | `listing …` |
| 7 | MCP | `called <server>[ N times]` | `calling …` |
| 8 | agents | `ran N agents` | `running …` |
| 9 | other | `called N tools` | `calling …` |
| 10 | shell (fullscreen) | `ran N shell command(s)` | `running N shell command(s)` |
| 11 | memory | `recalled N memor(y\|ies)`, `searched memories`, `wrote N memor(y\|ies)` | `recalling`, `searching`, `writing` |

Examples: `Read 3 files`, `Searched for 2 patterns, read 4 files`,
`Ran 6 shell commands`, `Thought for 12s, searched for 1 pattern, read 2
files, ran 3 shell commands`.

The line is assembled as (Binary, end of `BM`):

```
[glyph] <parts>[ · N failed][ · <elapsed>][…] (ctrl+o to expand)
```

- **glyph.** Running: the tool bullet (`⏺` on macOS, `●` elsewhere), blinking,
  `isUnresolved` (dim; error colour if a member failed). Done: no glyph, a
  2-column blank (`e(g,{minWidth:2})`).
- **colour.** Running: normal text. Done: the whole line dim
  (`dimColor: !isActiveGroup`); the counts stay bold.
- **` · N failed`.** Done only, in the error colour, joined with the dim
  `" · "` separator (`dt`, Binary @47424977). A member counts as failed when
  its result is an error that is not a permission denial or a user
  rejection (`em`, Binary @58865697). Failed calls stay in the group; their
  error text is shown only when expanded. Denials render extra rows under
  the header: `Not run · permission denied`, `Not run · rejected`,
  `N actions blocked by auto mode`.
- **elapsed.** Running only: ` · <d>` from the start of the newest running
  call, shown once it reaches 2 s, ticking each second (`jM`).
- **`…`.** Running only, right after the parts (and elapsed).
- **`(ctrl+o to expand)`.** Dim, with the configured key for
  `app:toggleTranscript` (`zh`, Binary @48191505); hidden inside the
  transcript screen itself.
- **2.1.339 (working-line.md).** The fullscreen renderer draws no
  `(ctrl+o to expand)` at all (`vg()` is null inside the virtual
  message list), and a running group shows the activity of its newest
  running call (`● Verifying the build · 3s`, no `…`); the counting form
  is left for calls that have not started.

## 6. The hint line (running only)

While the group runs, one more block hangs under the header:
`  ⎿  <hint>` in dim text (`"  ⎿  "`, 5 columns). The hint is the
display hint of the running call (the newest member otherwise):

- read: the file path, relative to the working directory;
- search: the pattern in double quotes, `"<pattern>"`;
- shell (and Bash list/read commands): `$ <command>`, every non-empty line
  of the command, at most 5 lines (`…` after the fifth), at most 300
  characters (`KXt`, `X9i=5`, `osr=300`, Binary @39147502);
- MCP: the query in quotes.

For a running shell command the last hint line gets
` (<elapsed> · N lines)` (or ` (<elapsed>)` without output) once it has
run 2 s, from the `bash_progress` events. Nothing else of the output is
shown collapsed: the live tail is visible only expanded.

Thinking that is still streaming replaces the hint with its summary in dim
italics.

## 7. Expanding

- **ctrl+o (transcript screen).** In fullscreen with virtual scroll the fold
  runs with `expandRows: screen === "transcript" && scrollViewport` (Binary
  @59373985), which returns the messages unfolded: every call gets its own
  row. Otherwise the group component gets `verbose: true` and draws each
  member with the normal tool-use row (`Gl`), its result, and thinking
  blocks.
- **Per group.** The render hook passes `verbose: isExpanded`: one group can
  be expanded on its own (a click in fullscreen).
- **`verbose` setting.** The same `verbose` flag: everything expanded.

## 8. Other uses of the same wording

`n2s(searches, reads, active)` (Binary @39181377) builds the short form for a
running subagent's activity: `Searching for 2 patterns, reading 3 files…`
(lowercase after the first part, `…` while active). It is used by the agent
panel and teammate rows (`TBr`), not by the transcript.

## 9. Mapping to sxh

| CC | sxh tool | Group kind |
|---|---|---|
| Read | `read_file` | read (distinct `path`s) |
| Grep / Glob | `search_text` / `search_files` | search |
| (LS) | `list_directory` | list |
| Bash | `execute_shell` | search/read/list by §2.2, else shell command |
| MCP tool | `mcp__<server>__<tool>` | MCP (server label) |
| memory files (Read / Grep / Edit) | `memory` by `command`: `view` of a file / `view` of a directory / `create`, `str_replace`, `insert`, `delete`, `rename` | memory read / search / write |
| Edit / Write | `edit_file`, `write_file` | not grouped |
| git through Bash | `git_status`, `git_diff`, `git_commit` | not grouped (sxh has dedicated git tools with their own rows) |

Decisions and gaps for sxh:

- sxh is fullscreen only, so shell commands fold (CC fullscreen). The REND-07
  output preview and the REND-10 live tail of a shell command show in the
  detailed view (ctrl+o) and when one group is expanded; collapsed, a running
  command shows `⎿  $ <command> (<elapsed> · N lines)`.
- Calls waiting for approval, denied, expired and interrupted calls keep their
  own rows (sxh draws approvals inline). Errors stay in the group as
  `· N failed`.
- A shell command that runs as a managed background process
  (`run_in_background`, promoted with Ctrl+B) folds like any other, as in
  Claude Code (2.1.341 live: `Ran 1 shell command`, `Listed 1 directory,
  ran 1 shell command`; captures cc-2.1.341/slash-a-l/bg-shell-group.txt,
  CMD-112). sxh used to keep its own row (`Running in the background (↓
  to manage)`); that adaptation is gone. The process shows in the footer
  (`1 shell · ↓ to manage`), the tasks dialog and the done row
  (`· 1 shell still running`, until a user record follows the turn).
- PART-R's shell rows and grouping (where each shows):
  - The `(ctrl+b ctrl+b (twice) to run in background)` hint after 15 s: CC
    emits it as a tool-progress entry (`background_hint`, `ToolProgressHint`,
    dim, 5 columns in, Binary @59671843) drawn by the REPL outside the tool
    row, so grouping does not hide it. A running group shows it under its
    `⎿  $ <command>` hint line; the call's own row (detailed view, expanded
    group) shows it under `Running…`.
  - `in <cwd>` for a command running outside the workspace (shell.md: every
    view) follows the group's hint line too. The applied timeout
    (`Running… (3s · timeout 10m)`), the description and the live tail stay
    on the call's own row: CC's group hint carries only `(<elapsed> · N
    lines)`.
  - Shell result notes (`Timed out after`, `Shell cwd was reset to`, …), the
    error text of a failed call and the full-output fetch belong to the
    call's own row; collapsed, a failure counts in `· N failed`. A click on
    the group expands it and fetches the full output of its calls.
  - Interrupted calls keep their own rows (`Interrupted · What should the
    agent do instead?`).
  - The completion flash (REND-18, an sxh addition): a call's own row
    flashes its bullet; collapsed, the group shows a bright bullet for the
    flash (running or just done), then the done group has none, as in CC.
- The elapsed time and the `(<elapsed> · N lines)` suffix are not shown with
  motion off (the row does not tick then). The line count comes from the live
  tail, which the TUI caps at 16 KiB.
- MCP calls fold as `called <server>[ N times]` / `calling …` (the label
  builder in `BM`, Binary @59027184: the labels are the distinct servers in
  call order joined with `", "`, `MCP` when none is known; ` N times` with a
  bold count only when N > 1). The hint is the `query` argument in quotes;
  a call without a query keeps the previous hint. sxh labels a call with the
  server segment of the tool name (CC: the server's display name, with a
  `claude.ai ` prefix dropped).
- Memory parts close the label (`BM`, Binary @59027184, keys `mem-read`,
  `mem-search`, `mem-write`): `recalled <n> memor(y|ies)` counts the distinct
  memory files read (`memoryReadFilePaths`), `searched memories` has no
  count, `wrote <n> memor(y|ies)` counts write calls. Memory calls do not
  change the hint. sxh's `memory` tool is classified by its `command`: a
  `view` of a directory (a scope root, a trailing `/`, or a last segment
  without an extension) is a memory search, a `view` of a file a memory
  read, every other command a write. CC's `local ` prefix (account memory)
  and cloud memory-save parts do not apply.
- **Adaptation:** a failed MCP call stays in the group and counts in
  `· N failed`. CC pops a failed call of an unknown server out of the group
  (`popsOutOnError`); sxh always knows the server from the tool name.
- Not done: git-op parts (`committed <sha>`, …: sxh commits through
  `git_commit`), the `bashEditDiff` pop-out (sxh's shell results carry no edit diff),
  PreToolUse hook counts.
