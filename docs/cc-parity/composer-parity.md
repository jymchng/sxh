# Composer and footer: Claude Code 2.1.336 vs sxh

Owner report (2026-12-04): with a goal set, sxh did not show `◎ /goal active (2m)`
where Claude Code does, and "the entire composer looks different". Both were
run side by side in tmux at 120×40 (Claude Code in `/tmp`, sxh against the
live gateway) and the bundle (`~/.local/share/claude/versions/2.1.336`) was
read where the screen was not enough.

## Layout, bottom of the screen

```
Claude Code 2.1.336                              sxh (after this change)
✶ Photosynthesizing…                             · Calibrating… (1s)
          ctrl+y to paste … · ◎ /goal active (5m)          ctrl+y to paste … · ◎ /goal active (5m)
──────────────────────── <label> ─               ──────────────────────── <session name> ─
❯                                                ❯
──────────────────────────────────               ──────────────────────────────────
  ⏵⏵ accept edits on (shift+tab to cycle)          ⏵⏵ accept edits on (shift+tab to cycle)        <model>
```

The row right above the composer's top rule is Claude Code's **notifications
row**. It is blank when empty. Bundle: a flex row with
`justifyContent:"flex-end"` holding, in order, the notifications column
(usage credits, apiKeyHelper, login, context and memory warnings, the
auto-updater, toasts), `draft stashed`, and the goal component `ORe`, which
takes `withSeparator` when something precedes it. Captured on it:
`◐ medium · /effort` (for a few seconds after start), `ctrl+y to paste
deleted text`, `esc again to clear`, `◎ /goal active (Ns)`.

## Differences found and what changed

| # | Item | Claude Code | sxh before | sxh now |
|---|---|---|---|---|
| 1 | Goal indicator | Notifications row, right-aligned, after notices and a dim ` · `, in the permission colour | Footer, after the mode | Notifications row, as Claude Code (BG-26) |
| 2 | Goal hidden at start | — | The 4 s toast `Goal set: <condition>` pushed `◎ /goal active` out of the footer (the toast fallback kept one state segment) | No `Goal set:` or `Goal cleared` toast (the transcript rows say it, as in Claude Code); a toast never hides the goal |
| 3 | Notices (toasts) | Notifications row, right-aligned, dim | Right side of the footer, replacing the model | Notifications row (COMP-35); a notice too long wraps to two rows above the goal (sxh keeps it readable; Claude Code truncates) |
| 4 | `Press Ctrl-C again to exit` | Replaces the whole footer | Right side of the footer, beside the mode | Replaces the footer |
| 5 | `? for shortcuts` | Only when no other hint shows: absent after `(shift+tab to cycle)`; `⏸ manual mode on · ? for shortcuts` | `<mode> (shift+tab to cycle) · ? for shortcuts` | Absent beside the cycle hint |

## Differences left (not changed here)

- **Model on the footer's right** (`gpt-6-luna`): Claude Code shows nothing
  there. Plan decision A2 keeps `<model> · ctx N%` there by default; owner call.
- **Effort notice at start**: Claude Code shows `◐ medium · /effort` on the
  notifications row for a few seconds after start. sxh shows effort elsewhere
  (REND-23).
- **Placeholder**: Claude Code shows `Try "create a util logging.py that…"` in
  an empty composer on a fresh session; sxh shows none.
- **Top rule label**: Claude Code showed `sxh, ai-slave3` (source not
  identified); sxh shows the session name.
- **Default-mode wording**: resolved 2026-12-07 (`footer-parity.md`,
  COMP-38). Claude Code 2.1.337 reads `⏸ manual mode on` for the default
  mode with auto mode disabled too, and so does sxh now.
- **tmux capability row**: sxh's `tmux focus-events off · …` warning row under
  the footer has no Claude Code counterpart (sxh's TERM detection).

## Tests

- `internal/tui/statusline`: `TestGoalSegmentPlacementAndSeparator` (row,
  alignment, separator, narrow wrap), `TestGoalSegmentText`,
  `TestGoalSegmentPaused`, `TestGoalSegmentBreathes`,
  `TestFooterModeOnlyFromDaemon` (no `?` hint beside the cycle hint).
- `internal/tui/app`: `TestGoalIndicatorNoticeRow`, `TestExitHintReplacesFooter`,
  goldens `tui5_goal-indicator_*`.
- Live (tmux, gpt-6-luna): goal row during the turn, after Esc, with a
  Ctrl+U notice beside it, and Ctrl+C replacing the footer, matching the
  Claude Code captures above.

## Owner report 2026-12-05: mention space, shared history, shells pill

Checked against Claude Code 2.1.336 (bundle
`~/.local/share/claude/versions/2.1.336`, read with `strings`, and a live
run in tmux with no prompt sent).

### `@` mention: a space after a directory

Bundle (typeahead, suggestion type `file`): accepting the selected row
builds the text with `Gbe({…, isComplete:!0})`, which is
`` `@${displayText}${isComplete?" ":""}` `` for files and directories alike
(directories are listed as `docs/cc-parity/`), then closes the menu
(`fs()`); only an MCP resource row with `partial` keeps it open. Tab first
tries `wna(rows)`, the longest common prefix of the rows' text: when it is
longer than the typed query the token becomes `@<prefix>` with no space
(`isComplete:!1`) and the menu keeps listing.

Live (directory `docs/cc-parity/` holding `a.md`, file `src/main.go`):

| Keys | Result |
|---|---|
| `@docs/cc` Tab | `@docs/cc-parity/` (common prefix), menu open |
| Tab again | `@docs/cc-parity/ ` (space), menu closed |
| `@docs/cc` Down Enter | `@docs/cc-parity/ ` (space), menu closed |
| `@src/ma` Tab | `@src/main.go`, menu open |
| Tab again | `@src/main.go ` |

sxh before: a directory row inserted `@dir/` and kept the menu open on the
directory's contents. Now: `@dir/ ` and the menu closes (Tab or Enter), the
row reads `+ dir/`, and Tab completes the common prefix first when the
listing is complete (no more pages) and holds only files and directories
(COMP-17). `workspace.files` does not return the directory itself for a
query ending in `/` (its fuzzy match needs the slash in the path), so the
TUI lists that directory first when a returned path lies under it, as
Claude Code does; live sxh: `@docs/cc` Tab `@docs/cc-parity/` (rows
`❯ + docs/cc-parity/`, `+ docs/cc-parity/a.md`), Tab `@docs/cc-parity/ `. Left as is: Claude Code's menu starts with no row selected
(Enter then sends the prompt); sxh selects the first row.

### `@` mentions, full parity (2026-12-10, Claude Code 2.1.339)

Captured live (tmux, 80x24, isolated Claude Code, stub provider) and in
the bundle. The paragraph above is superseded:

- Position: the list is an overlay right above the prompt's top rule (a
  blank row, then at most 5 rows) drawn over the transcript; nothing is
  pushed, the footer stays, there is no "more" row. Same with a short or
  a long transcript. sxh drew it below the prompt.
- Rows: `+ path` (files and folders), `◇ server:uri` (MCP), `* name
  (agent)`, dim, the selected one in the suggestion colour with `❯`;
  Claude Code's description column and truncation. Path completion rows
  have no icon. No row selected at first; no menu when nothing matches.
- Contents: 15 rows; an empty query lists the top level in directory
  order; a query searches Claude Code's file index with its scorer, and
  agents and resources with its Fuse-like scorer (MCP +0.15), merged by
  score. `./` `../` `/` `~/` `.` `..` `~` complete paths (folders first,
  10 rows, hidden ones left out); a folder inserts `@dir/` and goes on.
- Token: opens after a start or a space, takes letters, digits, `_-./\()[]~:`
  or a quoted string; accept inserts `@x ` or `@"x" ` (a space in x, a
  quoted token, an agent). Tab completes the rows' common prefix when it
  is longer and has no space; otherwise it accepts.
- Sent: see docs/protocol/turns.md §8.2 (message layout, too-large note,
  resource and agent notes, dedup, deny-only). The transcript shows
  `⎿  Read a.txt (3 lines)`, `Listed directory src/`, `Referenced huge.txt
  (not read: too large, 394.5KB)`, `Read MCP resource <name> from <server>`
  under the prompt, dim with the path bold.

Permissions (owner: "Like Claude Code"; checked live 2026-12-10, 2.1.339,
default and dontAsk mode, `~/.claude/settings.json` rules):

| Setting | `@` file | `@server:uri` |
|---|---|---|
| no rule | read | read, no prompt |
| `ask: Read(./asked.txt)` (default or dontAsk mode) | read, no prompt | - |
| file outside the working directories | read, no prompt | - |
| `deny: Read(./secret.txt)` | not read, no row, the text stays | - |
| `ask: ReadMcpResourceTool`, `deny: mcp__docs`, `deny: ReadMcpResourceTool(docs)` | - | read |
| `deny: ReadMcpResourceTool` | - | not read: row `Did not read MCP resource todo from docs (blocked by permission settings)`, note `<mcp-resource server="docs" uri="file:///notes/todo.md">(Not read: this session's permissions do not allow it)</mcp-resource>` in the system message after the prompt |

The 2.1.337 bundle explains it: a mention the user typed in the
composer checks only deny rules (`Xo`/`Yu(..., "deny")`). Any other
prompt runs the tool's full check without asking: `needs_permission`
gives "(Claude must ask first)" and the note "Not read: reading it needs
permission. If you need it and ReadMcpResourceTool is available, call
that tool with this server and uri". sxh has no "typed in the composer"
flag on `turn.submit`, so every user prompt takes the composer path.
Live, `claude -p` attached no `@` resource at all and logged no warning;
its server's resource list was probably not loaded yet. sxh reads it
there too. sxh had denied an ask in dontAsk mode; it now counts only
deny rules (`permissions.Service.DeniedByRule`).

Line counts: `@README.md#L2-3` shows the whole file's count, `Read
README.md (5 lines)`, while only lines 2-3 are attached; sxh did the same
after this check (it showed "2 lines").

Pinned by tests/tui TestMentionListAbovePrompt and TestMentionAcceptInserts
(pty and tmux) and the unit tests listed under COMP-17 and COMP-18.

### Prompt history (Up/Down, Ctrl+R)

`~/.claude/history.jsonl` lines carry `display`, `timestamp`, `project`
and `sessionId`. Up (`readForProject`):

```js
async*readForProject(e,{withClearedDrafts:r=!1}={}){let s=Sr(),o=j(),l=[],d=0,…;
 for await(let h of this.readProjectWindow(e))
   if(h.sessionId===o){…yield await this.toHistoryEntry(h,e),d++}else l.push(h);
 …for(let h of l){if(d>=ke)return;yield await this.toHistoryEntry(h,e),d++}}
```

`readProjectWindow` reads the newest `ke = 100` entries whose `project` is
the current project root. So Up walks **only this project's prompts, this
session's first (newest first), then the other sessions' (newest first)**.

Ctrl+R: the older inline search (`search prompts:` / `no matching prompt:`)
read `readEntries`, every entry of the file (all projects), newest first,
deduplicated. Claude Code 2.1.339 opens the picker instead (`Search prompts · <scope>`) starts at
`everywhere` and Ctrl+S cycles `["session","project","everywhere"]`.

sxh before: Up walked every prompt of the workspace newest first, so in a
second session the first Up showed the other session's last prompt (the
owner's "all sessions share the same history"); Ctrl+R started at "this
workspace". Now: Up puts this session's prompts first, then the
workspace's other prompts, from a window of the 100 newest; other
workspaces never show (COMP-05). Ctrl+R was the inline search until
2026-12-09; it is now Claude Code 2.1.339's picker, `Search prompts ·
everywhere`, Ctrl+S cycling session → project → everywhere (COMP-06,
[research/history-picker.md](research/history-picker.md)).
The workspace is the TUI's `--workspace` (Claude Code's project root);
after the hub switches to a session of another workspace that session's
own prompts still come first.

### Footer: the shells pill and the mode label

Mode label: the bundle's mode table has
`bypassPermissions:{title:"Bypass Permissions",shortTitle:"Bypass",indicator:"bypass permissions",…}`,
`auto:{title:"Auto",shortTitle:"Auto",indicator:"auto mode",…}`,
`acceptEdits:{…indicator:"accept edits"}`, `plan:{…indicator:"plan mode"}`,
`dontAsk:{…indicator:"don't ask"}`, `default:{…indicator:"manual mode"}`,
and the footer renders `` [symbol," ",indicator," on"] `` (`bO`). sxh's
`--dangerously-skip-permissions` session is `bypassPermissions`, which
Claude Code shows as `⏵⏵ bypass permissions on`; `auto on` is not a
Claude Code label for any mode (`⏵⏵ auto mode on` is auto mode, which sxh
does not have). The label stays; `dontAsk` now reads `don't ask on`.

**Owner decision 2026-12-05 (overrides Claude Code):** sxh's
`bypassPermissions` indicator reads `⏵⏵ auto on`, not Claude Code's
`⏵⏵ bypass permissions on` (`internal/tui/statusline/segments.go`; the
linear renderer's mode announcement follows). This is a deliberate
difference: `auto on` is shorter (more footer hints fit at 50-60
columns) and does not collide with Claude Code's own `⏵⏵ auto mode on`
(its auto mode). The captures below predate the decision and show the
old label.

**Owner decision 2026-12-07 (reverses the one above):** "match Claude
Code word for word". `bypassPermissions` reads `⏵⏵ bypass permissions on`
again, and sxh has the auto mode, which reads `⏵⏵ auto mode on`
(`permission-modes.md`).

Pill: Claude Code's footer row is `mode · … · <tasks pill> · <hints>`;
the mode and the pill are `flexShrink:0` boxes and the hints
(`esc to interrupt`, `ctrl+t to hide tasks`, `↓ to manage`) are one
truncated text at the end. Capture (live-craft-session 04):
`⏵⏵ auto mode on · ← 2 agents · 33 background tasks · esc to interrupt · ↓ to manage`;
idle: `⏵⏵ auto mode on · ← 2 agents · 19 background tasks · ↓ to manage`
(no `? for shortcuts` beside the pill); focused (live 18-up3):
`⏵⏵ auto mode on · 6 background tasks · enter to view tasks`.

Root cause in sxh: the pill was the last footer segment (priority 35,
after `esc to interrupt` 20 and `ctrl+t to hide tasks` 30) with
`↓ to manage` glued to it, and the footer drops segments from the end when
the row is too narrow. So the pill was the first thing dropped while the
hints stayed: with a todo list, 76 columns gave
`⏵⏵ bypass permissions on · esc to interrupt · ctrl+t to hide tasks`
(pill gone), and without one any row under 55 columns gave
`⏵⏵ bypass permissions on · esc to interrupt`. The state itself was right
(Down focused the pill). Now the pill is a state segment right after the
mode, `↓ to manage` / `enter to view tasks` is the last hint, `? for
shortcuts` is hidden beside it, and narrow rows drop hints before the pill:
`⏵⏵ bypass permissions on · 1 shell · esc to interrupt · ↓ to manage`.
Left: Claude Code sometimes shows `← N agents` before the pill; sxh keeps
it after `esc to interrupt`. Claude Code cuts the hint text with `…`
where sxh drops whole hints.

Live sxh (tmux, gpt-6-luna, `--dangerously-skip-permissions`, a
foreground `sleep 90` moved to the background with Ctrl+B Ctrl+B while
the turn runs):

```
80:  ⏵⏵ bypass permissions on · 1 shell · esc to interrupt · ↓ to manage
100: ⏵⏵ bypass permissions on · 1 monitor · esc to interrupt · ↓ to manage
56:  ⏵⏵ bypass permissions on · 1 monitor
80, pill focused: ⏵⏵ bypass permissions on ·  1 monitor  · enter to view tasks
100, todos + run_in_background shell + monitor:
     ⏵⏵ bypass permissions on · 2 background tasks · esc to interrupt · ctrl+t to hide tasks
80, same:
     ⏵⏵ bypass permissions on · 2 background tasks · esc to interrupt
```

(The model put a monitor on the moved shell, hence `1 monitor`.)

Tests: `internal/tui/composer` `TestMentionsRowsAndAccept`,
`TestMentionTabCommonPrefix`, `TestHistoryBrowseSessionFirst`,
`TestHistoryBrowseWindow`, `TestSearchScopesHighlightAndCancel`;
`internal/tui/app` `TestMentionsDirectoryAcceptAddsSpace`,
`TestTUI5FooterShellsPillMidTurn` (80/100/120/60/50 columns, focus, idle),
`TestL2TUI5TasksAndHub`, goldens `tui5_bg-shell_*`, `mentions_*`,
`history-search_*`.

## Owner report 2026-12-05: the question dialog's "Type something." row

The owner's sxh capture showed the free-text row indented under the
previous option's description (`     ❯ 4. Type something.▏`) with a drawn
bar caret. Claude Code 2.1.336, live in tmux (gpt-6-luna,
AskUserQuestion with two options), draws it as a select input at the
options' column:

```
  2. delta.txt
     Use delta.txt
❯ 3. Type something.          <- focused, empty: "T" inverse, "ype something." dim
❯ 3. hello wor[l]d            <- typed: normal colour, caret an inverse cell
────────────────────────────────
  4. Chat about this

Enter to select · ↑/↓ to navigate · ctrl+g to edit in Vim · Esc to cancel
```

The terminal cursor is hidden (tmux `cursor_flag=0`); the caret is drawn
(an inverse cell, a blank one after the last character). Multi-select
questions drop the period (`Type something`). Enter on an empty field
declines, Esc declines even with text, the row's number focuses it.
`ctrl+g to edit in <editor>` names the editor with Claude Code's table
(bundle `rP`/`SM()`: `vi`/`vim` → `Vim`, `code` → `VS Code`, `nano`,
`emacs` → `Emacs`, `subl` → `Sublime Text`, …; otherwise the program
name with a capital first letter; nothing set → `vi` → `Vim`).

sxh now matches (`internal/tui/dialogs/question.go` `otherRowView`,
`internal/tui/app/question_editor.go` `editorDisplayName`). The first
pass of this fix placed the terminal cursor on the field instead of
drawing the caret; the live capture showed Claude Code draws it, so sxh
does too. Left: none seen.

Tests: `internal/tui/dialogs` `TestQuestionOtherFocusedEmpty`,
`TestQuestionOtherTyping`; `internal/tui/app`
`TestQuestionOtherCursorAndEditor`, `TestEditorDisplayName`.
