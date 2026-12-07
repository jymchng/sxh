# `claude agents` versus `sxh agents`: parity study (2026-12-04)

Owner report (2026-12-04): in `claude agents` (Claude Code 2.1.336) Ctrl+R
renames the selected session; sxh had Alt+R. This study compares the two
agent views side by side (functionality, keys and confirmations, layout,
animations and live updates), lists what was aligned and what stays
different, and names the owner decisions.

Requirement rows: HUB-05, HUB-11, HUB-12, HUB-15, HUB-21, HUB-22, HUB-23,
HUB-24 (`docs/tui/research/requirements.md` §1.14), decision D3.

Sections 1 to 7 are the study of Claude Code 2.1.336. Section 8 repeats it
on **Claude Code 2.1.337** (2026-12-07): the cursor after a row leaves the
list, and a second side-by-side pass over every hub state.

## 1. Method and evidence

- **Claude Code 2.1.336**, native build
  (`~/.local/share/claude/versions/2.1.336`, build 2026-12-03). Run in tmux
  (`tmux -S <private socket>`, 120x30) with an isolated
  `CLAUDE_CONFIG_DIR`, the gateway at `http://127.0.0.1:4000` and model
  `gpt-6-luna`; shell jobs (`!` in the dispatch input) need no model, one
  model session was used to get a `Needs input` row. All jobs, the
  transient supervisor and the configuration were removed afterwards.
- **Captures** in `captures/agents-hub-parity/`: `cc-01` list, `cc-02`
  … `cc-07` rename (Ctrl+R, typing, caret, scrolling field, saved, Esc,
  empty name), `cc-08` `?` grid, `cc-09`/`cc-10` Ctrl+X armed and expired,
  `cc-11` Ctrl+R on a header, `cc-12` Ctrl+T, `cc-13` Ctrl+S, `cc-14`
  Ctrl+F, `cc-15` live rows (working, quiet, needs input, done, failed).
  Most include the ANSI of the selected row (colours below are xterm-256
  indices from those captures).
- **Byte-stream timing**: `tmux pipe-pane` into a time-stamping reader for
  104 s with two working shell jobs (634 glyph writes, median interval
  116 ms; the earlier pass in `agent-hub-research.md` §8, §13.6 measured
  the same cycle on 2.1.33x).
- **Bundle** (strings of the native binary; minified names are those of
  2.1.336 and change between builds):
  - key context `Agents`: `ctrl+s agents:switchView`, `ctrl+t
    agents:togglePin`, `ctrl+f agents:find`, `ctrl+r agents:rename`,
    `ctrl+up`/`meta+up agents:previousGroup`, `ctrl+down`/`meta+down
    agents:nextGroup`;
  - spinner frames `Swt()`: `["·","✢","*","✶","✻","✽"]` followed by the
    same reversed (Ghostty gets `✳` for `*`), stepped by `br()` with a
    120 ms clock (`Ju(reduced ? null : 120)`, `frames[floor(t/120) % 12]`);
    reduced motion returns `XTr = "●"`;
  - row glyph `Yr()`: `∙` (`Ngs`) when the session ended and its process
    is not busy; the spinner while the process is `busy` or running a
    shell; `✢` for a scheduled (`/loop`) session; `✻` otherwise;
  - row colour `hr()`: `Done` success, `Failed` error, `Stopped` inactive,
    working none (dim unless selected), blocked or waiting warning, idle
    dim;
  - name column `df()`: `min(max(40, cols/3), max(12, longest name))`;
    unnamed sessions are labelled with the first three words of the prompt
    and `…` (at most 25 columns, `sn()`);
  - first-name animation `ba()`/`Qp()`: when a session gets its first
    name, the label is retyped from the old one, one character per
    `max(16, 360/len)` ms (about 360 ms), the typed part in the row colour
    and the rest dim;
  - age `Nb()`: from creation to now, or to the first terminal time once
    the session ended; a view timer re-renders every 30 s (10 s with
    reduced motion, 1 s when a `/loop` fires within a minute), otherwise
    ages move when the data changes;
  - Ctrl+X armed text: `ctrl+x again to remove`, `stopped · ctrl+x again
    to remove` after a stop (`Io()` is always `remove`), in the error
    colour; a refused removal shows `not removed · <reason>`;
  - counts line: `N awaiting input · N working · N completed` or `nothing
    running`; terminal title `N awaiting input · claude agents`.
- **sxh**: `internal/tui/hub` at this branch, the golden screens in
  `internal/tui/app/testdata/golden/tui5_hub*`, and the live script
  `scripts/e2e-hub-parity.sh`.

## 2. Layout

| Element | Claude Code 2.1.336 | sxh | Status |
|---|---|---|---|
| Header | Logo, `Claude Code v…`, `New sessions: <model> · <effort> · <dir>`, counts line | `sxh agents · sxh v… · sxh-daemon v…`, `new: <model> · <effort> · <dir> · <isolation>`, counts line, `left <name>` when opened from a session | Kept (sxh shows the daemon and the session you came from) |
| Counts line | `1 awaiting input · 2 working · 2 completed`, `nothing running` | was `2 need you · 1 running · 1 idle`; now `1 awaiting input · 1 working · 2 completed · refreshing every 2s` | **Aligned** (owner decision 2026-12-04, HUB-04); `refreshing` says it polls |
| Terminal title | `N awaiting input · claude agents` | was `N need you · sxh agents`; now `N awaiting input · sxh agents` | **Aligned** (HUB-04) |
| Groups | `Pinned`, `Needs input`, `Working`, `Completed` (+ `Ready for review`); a failed or stopped session is `Completed` with a red or dim `∙` (bundle `Gs()`: `failure`/`stopped` → done; live: `echo bad; exit 3` under Completed, cc-15) | was `Pinned`, `Needs you`, `Running`, `Failed`, `Idle` (unseen failures under `Needs you`); now `Pinned`, `Needs input`, `Working`, `Completed`, failures under `Completed` | **Aligned** (owner decision 2026-12-04, HUB-03); group descriptions are Claude Code's too |
| Completed order | Newest finished first (cc-15) | `Completed`: newest activity first | Same |
| Row | marker, glyph, name (column as wide as the longest, 12 to max(40, w/3)), activity, age | same, plus `↳N` children, `shared`, tokens and cost above 100 columns | Aligned in f133dc5 (name width) |
| Selected row | marker and name in the selection colour (153); other names dim (246) | same since this change | **Aligned** |
| Session you came from | bold name | bold name | Same |
| Unnamed session label | First three words of the prompt and `…` | The prompt (dispatch sets the name) | Difference kept (sxh names the session at dispatch) |
| Dispatch input | `describe a task for a new session` | `start a task · @ for agent or workspace` | Kept (HUB-10 wording) |
| Footer | `<model> · enter to open · space to reply · ctrl+x to remove · ? for shortcuts` | same words | Aligned in f133dc5 |
| Empty view | three groups with a line each, a paragraph | same structure, sxh words | Same structure |

## 3. Keys and confirmations

| Key | Claude Code | sxh before | sxh now |
|---|---|---|---|
| Ctrl+R | Rename in place: the name cell becomes the editor (selection colour, inverse caret, `…` where it scrolls), prefilled with the session's own name (`state.name`, white space collapsed) and **empty for a session that has none** (labelled from its prompt: owner capture 2026-12-05, `> ✻ ▮  sxh  11s`; live 2026-12-05: an unnamed `!` job opens an empty field, the same job once named opens `my job▮`); the dispatch input keeps its placeholder; footer `enter to save · esc to cancel`; Enter saves the trimmed name at once with no notice (no length limit); an empty name does nothing; Esc or Ctrl+C cancels; ↑/↓ do nothing; nothing on a header (cc-02…cc-07, cc-11; bundle `eh()`, `startRename`) | Alt+R opened a separate input; then prefilled with any name | Same as Claude Code (HUB-22): sxh-daemon records `name_source: "user"` when session.update sets a name (feature `session_name_source`), and the field starts empty unless the name is the user's (the name sxh gives at creation, the prompt or `<workspace>-<time>`, plays Claude Code's prompt label); typing the label again saves it as the user's; Alt+R stays an alias |
| `/rename <name>` in the peek reply | Renames at once | Not available | Same |
| Ctrl+T | Pin to top (`Pinned` group), again to unpin (cc-12) | Alt+P | Ctrl+T; Alt+P alias |
| Ctrl+S | Switch views: state or directory (cc-13) | Alt+G; Ctrl+S opened the sessions browser | Ctrl+S; Alt+G alias; sessions browser via `/resume` |
| Ctrl+F | Find (cc-14) | Ctrl+F | Same |
| Ctrl+X | First press stops a running session and arms the row: activity `ctrl+x again to remove` (`stopped · …` after a stop) in red, footer `ctrl+x to confirm`; a second press within 2 s removes the job for good (`claude rm`); on a header it arms and removes the whole group; no dialog (cc-09, cc-10) | `x`/Alt+X with `x again to archive` notice; group removal behind a dialog; then (f133dc5) Ctrl+X archiving | Same as Claude Code (HUB-12): the second press **deletes** the session (session.archive then session.delete, owner decision 2026-12-04); the attached session is never deleted |
| Ctrl+↑/↓, Alt+↑/↓ | Jump between groups (both bindings) | Alt+↑/↓ only | **Ctrl+↑/↓ added** |
| Alt+1..9 | Open the n-th row | Same | Same |
| `?` | Shortcut grid in place of the footer, `?` or Esc closes it (cc-08) | Full help list | Claude Code's grid; F1 keeps the full list |
| Ctrl+J | Newline in the dispatch input | Same | Same |
| Space | Peek / reply | Same | Same |
| Enter | Open the session; on a header fold the group | Same | Same |
| Esc | Close popups, clear the input, quit | Same ladder | Same |

## 4. Animations and timings

| Item | Claude Code 2.1.336 | sxh before | sxh now |
|---|---|---|---|
| Working row glyph | `· ✢ * ✶ ✻ ✽` and back (12 steps), 120 ms per step (live median 116 ms), period 1.44 s | Braille `⠋⠙…` at 160 ms | **Claude Code's frames at 120 ms** |
| Shared phase | All spinning rows show the same glyph | Same (one clock) | Same |
| Which rows spin | Rows whose process is busy (a shell job printing, a model turn working) and rows still starting | Running rows with activity in the last 5 s | Same rule, plus rows still starting (**aligned**) |
| Spinner colour | Selection colour on the selected row, dim elsewhere | Accent | **Aligned** |
| Quiet live row | Steady `✻`, dim | Steady `◐` | **`✻` dim** |
| Needs input | Steady `✻` in warning (220), no pulse (cc-15) | `▲` warning | **`✻` warning** |
| Ended rows | `∙` success (114), failure (211), stopped (dim) | `○` idle, `✘` failed | **`∙` with the same colours**; interrupted and never-run rows dim |
| Reduced motion | Static `●` for busy rows | Static `•` | **`●`** |
| Not visible / unfocused | Clock stops when the view is not visible | Animations freeze while the terminal is unfocused (TERM-18) | Same in effect |
| Idle cost | 0 bytes while nothing works | Zero timers when nothing animates | Same |
| Row age | From creation; frozen at the end of the run for ended rows; refreshed on data changes or every 30 s | Running: from creation; needs you: from the wait start; idle: since last activity, ticking | **From creation; frozen at the last activity once ended** (finished rows stop ticking); the coalesced ticker for live rows is kept |
| First name arrives | Label retyped from the old one in about 360 ms | sxh does not auto-name sessions | Not applicable |
| Row moves between groups, removal, pin | One frame, no transition | One frame | Same |
| Ctrl+X arm | 2 s, on the row | 2 s, on the row (f133dc5) | Same |
| Notices | Leave after 8 s (HUB-21) | Same | Same |

## 5. Live updates

| Situation | Claude Code | sxh |
|---|---|---|
| A dispatched task | Row appears in `Working` at once, selected, spinner while starting; the label is the prompt's first words until the session names itself | Row appears in `Running` as `starting`, selected, spinner (now spinning while starting); named by the prompt |
| A turn prints or works | Activity text replaced in place; spinner while busy | Activity from session.overview, refreshed by the live event feed or every 2 s polling; spinner for 5 s after the last activity |
| Waiting for input | Row moves to `Needs input` in one frame with `✻` (warning) and the question as activity (`answer: Do you prefer red or blue? (Red · Blue)`, cc-15); counts line and terminal title change; a conversation's footer shows `← N agents` (bundle: `P(n, "agent")`) | Row moves to `Needs input` with `✻` (warning), the reason chip (`approval ×1`, `question`) and the request as activity; counts line and title change; the conversation footer shows `← N agents` (`← 1 agent`; with running subagents `← 2 agents · 1 awaiting input`), HUB-14 |
| A turn ends | Row moves to `Completed` (newest first) with `∙`, age frozen at the run time | Same |
| A turn fails | `∙` in red under `Completed`, activity `exit 3 — bad` | Same (`∙` in red under `Completed`, the error as activity; the row flashes red for 400 ms, an sxh addition) |
| Removal | Row leaves at once, no notice; the job is deleted | Same; the session is deleted in sxh-daemon |
| Order of working rows | Not stable (follows activity) | Stable by creation (HUB-03, deliberate: rows do not jump under the cursor) |

## 6. What changed in sxh

- f133dc5, ce0d9ce (previous agent): Ctrl+R rename in place, `/rename` in
  the peek, Ctrl+T, Ctrl+S, Ctrl+X stop-then-remove, `?` grid, footer
  words, name column width, the attached session of a root hub.
- This change: Claude Code's row glyphs and colours (spinner frames at
  120 ms, `✻` quiet or needs you, `∙` ended, `●` reduced motion, selection
  colour on the selected row's glyph and name, other names dim), rows
  starting spin, Claude Code's age (from creation, frozen once ended),
  Ctrl+↑/↓ group jumps, the live script checks the glyphs and Ctrl+↑.
- Owner decisions of 2026-12-04, second round: the hub uses Claude Code's
  words (groups `Needs input`, `Working`, `Completed`; failures under
  `Completed`; counts `N awaiting input · N working · N completed`; title
  `N awaiting input · sxh agents`; the group descriptions; the
  conversation footer `← N agents`), and Ctrl+X twice deletes the session
  (session.archive, then session.delete, as admin; gate session.delete).

Tests: `internal/tui/hub` TestRowGlyphLikeClaudeCode,
TestRowAgeFrozenWhenDone, TestHubCtrlArrowsJumpGroups,
TestHubGroupsGlyphsAndCounts, TestGroupOf, TestHubSeenFailure,
TestHubRemoveGroupTwice; `internal/tui/app`
TestTUI5HubReducedMotionAndASCII, TestTUI5HubStopThenArchive (archive then
delete), TestTUI5HubRenameAndArchiveGroup, TestTUI5HubClosedGates,
TestTUI5FooterDone, TestLiveTUI5Hub (against sxh-daemon: the session is
gone) and the `tui5_hub*` goldens; `tests/tui`
TestHubRowGlyphsLikeClaudeCode, TestHubCtrlXDeletesLikeClaudeCode,
TestHubRenameCtrlR, TestHubNoticeLeaves;
live `scripts/e2e-hub-parity.sh` (WITH_CLAUDE=1 also drives `claude
agents`).

## 7. Differences kept, and decisions for the owner

Decided on 2026-12-04 and done: Claude Code's group, counts and title words
with failures under `Completed` (was item 1 and 2), and Ctrl+X deleting the
session (was item 6).

1. **Working rows keep a stable order** in sxh; Claude Code reorders them
   by activity, which moves rows under the cursor.
2. **Unnamed sessions**: sxh names a dispatched session with its prompt;
   Claude Code shows the prompt's first three words until the model names
   it, then retypes the label (about 360 ms). Needs a daemon auto-name
   feature before the animation applies. Ctrl+R treats such a name as
   Claude Code treats its prompt label (an empty field, 2026-12-05); a
   session sxh-daemon created before `session_name_source`, or one an
   older daemon serves, keeps the old prefill (every name counts as the
   user's there).
3. **Ages of live rows** tick on sxh's coalesced schedule (2 s under a
   minute); Claude Code moves them only on data changes or every 30 s.
4. **Stalled turns**: sxh lists a running turn that sxh-daemon reports
   stalled under `Needs input` with a `stalled` chip; Claude Code has no
   such signal.
5. **Deleting a parent session** (closed 2026-12-05): sxh-daemon's
   session.delete removes the whole subagent tree (feature
   `session_delete_tree`), stopping still-running subagents first, as
   Claude Code's `claude rm` kills the job with its in-process subagents
   and refuses when the kill is not confirmed; the hub drops the child
   rows at once (deleted_ids). Terminate stays on Alt+Shift+X with a
   confirmation.
6. **ASCII glyph set** (`!`, `- \ | /`, `*`, `x`, `.`) is sxh's; Claude
   Code has none.
7. **Ghostty**: Claude Code swaps `*` for `✳` in Ghostty; sxh uses one set.
8. **Directory view** (Ctrl+S): Claude Code adds a state word and uses `⏹`
   stopped and `✗` failed there; sxh's workspace grouping keeps the state
   glyphs.

## 8. Claude Code 2.1.337 (2026-12-07)

Owner requests of 2026-12-07: check Ctrl+R again, find where the cursor
goes after a session is removed and do the same, and align the rest of the
hub screen.

### 8.1 Method, and what changed in Claude Code since 2.1.336

- **Claude Code 2.1.337**, native build
  (`~/.local/share/claude/versions/2.1.337`), run as in §1: tmux
  (`tmux -S <private socket>`, 120x30), an isolated `CLAUDE_CONFIG_DIR`,
  every `CLAUDE*` and `ANTHROPIC*` variable of the surrounding session
  dropped, the gateway at `http://127.0.0.1:4000`, model `gpt-6-luna`.
  Shell jobs (`!echo a1`, `!for i in $(seq 1 600); do echo w1 $i; sleep 1;
  done`) give finished and working rows with no model call. All jobs, the
  transient supervisor, the tmux servers and the configuration were
  removed afterwards.
- **Bundle**: the agents view's functions were cut out of the 2.1.336 and
  2.1.337 binaries and compared after normalising the minified names. The
  selection class (`focusedIdx`, `followId`, `followOrigin`, `syncRows`,
  `clampFocus`, `navigateTo`, `jumpToHeader`, `beginReorder`; minified
  `kp`), the delete confirmation (`arm`, `armSection`, `armHeader`,
  `disarm`; `eh`), the Ctrl+X action (`Yu`), the footer (`Ru`), the `?`
  grid (`ed`), the group jumps and the rename are the same code (similarity
  0.99 or more), and no string of the agents view changed. The key context
  `Agents` is unchanged: `ctrl+s agents:switchView`, `ctrl+t
  agents:togglePin`, `ctrl+f agents:find`, `ctrl+r agents:rename`,
  `ctrl+up`/`meta+up agents:previousGroup`, `ctrl+down`/`meta+down
  agents:nextGroup` (`agents:setGroup` exists behind a gate and shows
  nowhere).
- **Conclusion**: nothing in the agents view changed between 2.1.336 and
  2.1.337. Every difference closed below was a gap of the first study
  (states it did not open: a typed task, shell mode, the peek's footer,
  the `?` grid on a working row, a pinned row and a header, a folded
  group, narrow widths, and the cursor after a removal).
- **Captures**: `captures/agents-hub-parity/337-cc-NN-*.md` (Claude Code)
  and `337-sxh-NN-*.md` (sxh after this change), same names for the same
  state. Runs of empty rows are squeezed to one.
- **Ctrl+R** (item 1): unchanged in 2.1.337 and sxh still matches. An
  unnamed job gets an empty field, a renamed one its name, the footer
  reads `enter to save · esc to cancel`, the dispatch placeholder stays,
  Enter saves with no notice (`337-cc-14-rename` … `337-cc-17`, and
  `337-sxh-19-rename` … `337-sxh-22`; `scripts/e2e-hub-parity.sh` checks
  both live).

### 8.2 The cursor after a row leaves the list

Claude Code keeps an index (`focusedIdx`) and the id of the row it follows
(`followId`). While the followed row is listed the index is set to it, so
new rows, a reorder, a pin or a row leaving above do not move the cursor
off its row. When the followed row is no longer listed, `syncRows` drops
`followId`, keeps `focusedIdx` and `clampFocus` bounds it to the list.
Group headers are rows of that list. Run live with shell jobs:

| Case | Claude Code 2.1.337 | sxh now |
|---|---|---|
| Ctrl+X twice on a row with a row below | the row below | same (`337-sxh-05-ctrlx-removed`) |
| … on the last row of a group, a group follows | the next group's header | same (`337-sxh-10-removed-to-header`) |
| … on the only row of a group (its header leaves too) | the first row of the next group | same (`337-sxh-08-removed-only-row`) |
| … on the last row of the list | the row above | same |
| … on the only row | the empty state | same |
| Ctrl+X twice on the header of the first group | the next group's header | same |
| … on the header of the last group | the last row of the list | same |
| A row above or below the selected one is removed elsewhere (`claude rm`) | the selection stays on its row | same |
| The selected row is removed elsewhere | as Ctrl+X twice: the row now at that place | same |
| After any of these, a row above is removed elsewhere | the cursor is bound to the index, not to a row, until the user moves it: it slides to the row that takes the place | same |
| A header reached this way | no group action: footer `enter to collapse · ? for shortcuts`, Ctrl+X does nothing (the header's jobs need `followOrigin` to be the group); ↓ then ↑ gives `ctrl+x to remove all` back | same |
| The peek is open | the peek follows to the new row (`337-cc-23-peek-removed`); on a header it closes (`337-cc-24`) | same (`337-sxh-29-peek-removed`) |
| First Ctrl+X on a working row | the row is stopped and armed where it is, under `Working`, for the 2 s of the arm (`337-cc-04-ctrlx-stopped`), then moves to `Completed` with the cursor | same (`337-sxh-06`, `337-sxh-07`) |
| The cursor moves while a row is armed | the arm ends | same |

`claude agents` has no archive for local jobs (the action is always
`remove`; archiving exists for cloud sessions only), so there is one rule
for every way a row leaves.

In sxh the hub's selection is a row key. `syncSel` (`internal/tui/hub/
hub.go`) records the selected row's index at every look, and when the key
is gone it selects the row at that index (the last row when the list got
shorter) and marks the selection as held by index (`selLoose`) until the
user selects a row. It covers Ctrl+X twice, the group removal, `/archive`
and `/delete` from the peek reply, and rows that leave on a refresh.

### 8.3 What was aligned in sxh

| Area | Claude Code 2.1.337 | sxh before | sxh now |
|---|---|---|---|
| Cursor after a removal | §8.2 | the first row of the list | §8.2 |
| Armed working row | stays in its group while armed | moved to `Completed` at once | stays |
| Footer, session row | `enter to open · space to reply · ctrl+x to remove · ? for shortcuts`, the Ctrl+X hint on working rows too | the Ctrl+X hint on finished rows only | same as Claude Code (never on the attached session) |
| Footer, came-from row | `enter to return` | `enter to open` | `enter to return` |
| Footer by width | `space to reply` from 55 columns, `ctrl+x …` from 80 (`337-cc-30` … `33`) | every hint, cut with `…` | same thresholds |
| Footer, header | `enter to collapse` or `enter to expand`, `ctrl+x to remove all`, `? for shortcuts` | `ctrl+x to remove all` also on a header reached by a removal | same as Claude Code |
| Footer, typed task | `enter to create · esc×2 to clear · ctrl+f to find` | `enter to create · ctrl+enter to open it · esc to clear · ctrl+f to find` | same as Claude Code |
| Esc on a typed task | first Esc: `esc again to clear`; second clears | one Esc cleared | same as Claude Code |
| Shell mode | `[ctrl+x to remove ·] ! for shell mode` | the typed-task footer | same as Claude Code |
| While a task is typed | no row has the marker, the selected name is not dimmed, ↑/↓ stay with the text | the marker stayed, ↑/↓ moved the list on a one-row input | same as Claude Code |
| Find (Ctrl+F) | the input becomes `⌕ n:<query>`; the first match is selected; Enter opens it; Esc clears and selects the earlier row; a typed task becomes the query | a `filter ❯` line in the header; Enter kept the filter | same as Claude Code (the query still takes `state:`, `ws:`, `agent:`, `tag:`) |
| Peek | the panel takes the place of the input and its two rules | the panel sat above the input | same as Claude Code |
| Peek footer | `enter to open · space to close · ctrl+x to remove`; armed `… ctrl+x to confirm`; typed reply `enter to send · esc to close · ctrl+x to remove` | armed: `ctrl+x to confirm` alone; a typed reply kept the plain footer and Esc cleared the reply before it closed the peek | same as Claude Code |
| `?` grid | by row: rename, pin or `ctrl+t to unpin`, `ctrl+x to stop` (working) or `ctrl+x to remove` (ended) on a session row only; none on a header | one grid for every row | same as Claude Code |
| Folded group | bold name and dim count: `Working 1` | `▸ Working · 1 session hidden` | `Working 1` |
| `Pinned` and directory headers | no count | `Pinned (1)`, `/path (4)` | no count |
| Pin, unpin, switch of view | no message | `pinned …`, `grouped by …` notices | none |
| A dispatched row | `starting…` | `starting` | `starting…` |
| Empty state | the paragraph sits right above the input | under the group descriptions | above the input |
| Nothing to remove under a header | nothing happens | a notice | nothing |

### 8.4 Differences kept, and open points

Kept by earlier owner decisions or sxh requirements (§7 still applies):

1. **Header lines**: sxh names the client, the daemon, the defaults of new
   sessions and the refresh mode; Claude Code shows its logo block.
2. **Dispatch placeholder** (HUB-10): `start a task · @ for agent or
   workspace, ! for a shell job`; Claude Code `describe a task for a new
   session`.
3. **Notice line** (HUB-21): sxh shows hints and results on a line above
   the footer (`Press Ctrl-C again to exit · sessions keep running in
   sxh-daemon`, `not dispatched: …`); Claude Code swaps the footer row.
   `esc again to clear` is in the footer row in both.
4. **Peek content** (HUB-07, HUB-09): sxh shows the last exchange, the
   pending approval or question with its keys (`a to approve · r to reject
   · c to comment`); Claude Code shows the last output line.
5. **Row chips** (HUB-05): `approval ×1`, `shared`, tokens, `↳n`, ` ● n`.
6. **`f1 for all keys`** in the `?` grid, and `shift+↑/↓ to reorder` on
   every session row: sxh reorders in every group, Claude Code only pinned
   rows and the directory view.
7. **Find**: the caret is the terminal cursor (Claude Code draws an inverse
   cell); sxh's filter tokens.
8. **`ctrl+enter to start and open`** is bound in sxh and listed under F1;
   Claude Code has the hint behind a gate and does not show it, so the grid
   does not either.
9. **Narrow header** (HUB-16): which header lines stay at 80, 60 and 40
   columns is sxh's design.

Open points outside the hub package, for the owner:

10. **Shell jobs (`!`)**. Claude Code runs the job in the background: the
    row is under `Working` with the last output line as its activity, and
    `stopped` once stopped. sxh calls `session.shell` and waits for the
    command (`internal/tui/app/cmd_hub.go`): the row reads `idle` under
    `Completed` while the command runs, and a command that runs longer
    than the call's deadline (about 30 s) is reported as not dispatched and
    put back in the input although it keeps running. Seen live with the
    `for … sleep 1` job above.
11. **Activity of a stopped session**: Claude Code `stopped`; sxh-daemon's
    overview says `idle`.
12. **The hub's own session**: `sxh agents` is attached to a session (a
    new `ws-MMDD-HHMM` or the workspace's latest) and lists it, without
    Ctrl+X; Claude Code's agents view has no session of its own and starts
    with `nothing running`.

### 8.5 Tests

- `internal/tui/hub` (`hub_select_test.go`, HUB-23):
  TestHubSelectionAfterRemove, TestHubSelectionAfterRemoveOnlyRowOfGroup,
  TestHubSelectionWhenRowsLeaveOnRefresh,
  TestHubSelectionStaysAtIndexUntilMoved, TestHubSelectionAfterGroupRemove,
  TestHubHeaderReachedByRemovalHasNoGroupAction,
  TestHubArmedRowStaysInItsGroup, TestHubMovingDisarms,
  TestHubPeekFollowsRemoval,
  TestHubSelectionAfterRemovePinnedAndWorkspaceView.
- `internal/tui/hub` (HUB-24): TestHubFind, TestHubHelpAndOverlays,
  TestHubHeaderCollapseAndAltDigit, TestHubPinAndReorder,
  TestHubGroupByWorkspace, TestHubKeysEmitIntents (Esc twice),
  TestDispatchUpDownCaretVersusList (no marker while typing).
- `internal/tui/app`: TestTUI5HubPeekFollowsRemoval; golden screens
  `tui5_hub-armed`, `tui5_hub-removed-group-end`,
  `tui5_hub-removed-only-row`, `tui5_hub-removed-last-row`,
  `tui5_hub-find`, `tui5_hub-shortcuts`, `tui5_hub-shortcuts-header`, and
  the regenerated `tui5_hub`, `tui5_hub-empty`, `tui5_hub-peek`,
  `tui5_hub-peek-reply`, `tui5_hub-multiline`.
- Live: `scripts/e2e-hub-parity.sh` (steps 9 to 11; `WITH_CLAUDE=1` runs
  the removal in `claude agents` too and compares the selected row).
