# `claude agents` versus `sxh agents`: parity study (2026-12-04)

Owner report (2026-12-04): in `claude agents` (Claude Code 2.1.336) Ctrl+R
renames the selected session; sxh had Alt+R. This study compares the two
agent views side by side (functionality, keys and confirmations, layout,
animations and live updates), lists what was aligned and what stays
different, and names the owner decisions.

Requirement rows: HUB-05, HUB-11, HUB-12, HUB-15, HUB-21, HUB-22, HUB-23,
HUB-24, HUB-25, HUB-26, HUB-27, HUB-28, HUB-29 to HUB-36
(`docs/tui/research/requirements.md` §1.14), decision D3.

Sections 1 to 7 are the study of Claude Code 2.1.336. Section 8 repeats it
on **Claude Code 2.1.337** (2026-12-07): the cursor after a row leaves the
list, and a second side-by-side pass over every hub state. Section 9
(2026-12-07, same version) closes the three open points of §8.4: shell
jobs, stopped sessions and the hub's own session, studied with hooks on
every event and model sessions next to shell jobs. It also corrects the
row glyph of a finished model session (§9.5): rows 117 and 134 of the
tables below describe ended **jobs**. Section 10 (2026-12-07, same
version) closes the differences §9.7 listed: row names and generated
titles, a job's output view, replies to a job, the session a view was
opened from, and what else showed in those flows.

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
| Header | Logo, `Claude Code v…`, `New sessions: <model> · <effort> · <dir>`, counts line | `sxh agents · sxh v… · sxh-daemon v…`, `new: <model> · <effort> · <dir> · <isolation>` (`new worktree` by default), counts line, `left <name>` when opened from a session | Kept (sxh shows the daemon and the session you came from) |
| Counts line | `1 awaiting input · 2 working · 2 completed`, `nothing running` | was `2 need you · 1 running · 1 idle`; now `1 awaiting input · 1 working · 2 completed · refreshing every 2s` | **Aligned** (owner decision 2026-12-04, HUB-04); `refreshing` says it polls |
| Terminal title | `N awaiting input · claude agents` | was `N need you · sxh agents`; now `N awaiting input · sxh agents` | **Aligned** (HUB-04) |
| Groups | `Pinned`, `Needs input`, `Working`, `Completed` (+ `Ready for review`); a failed or stopped session is `Completed` with a red or dim `∙` (bundle `Gs()`: `failure`/`stopped` → done; live: `echo bad; exit 3` under Completed, cc-15) | was `Pinned`, `Needs you`, `Running`, `Failed`, `Idle` (unseen failures under `Needs you`); now `Pinned`, `Needs input`, `Working`, `Completed`, failures under `Completed` | **Aligned** (owner decision 2026-12-04, HUB-03); group descriptions are Claude Code's too |
| Completed order | Newest finished first (cc-15) | `Completed`: newest activity first | Same |
| Row | marker, glyph, name (column as wide as the longest, 12 to max(40, w/3)), activity, age | same, plus `↳N` children, `shared`, tokens and cost above 100 columns | Aligned in f133dc5 (name width) |
| Selected row | marker and name in the selection colour (153); other names dim (246) | same since this change | **Aligned** |
| Session you came from | bold name | bold name | Same |
| Unnamed session label | First three words of the prompt and `…` | The prompt (dispatch sets the name) | Difference kept (sxh names the session at dispatch) |
| Dispatch input | `describe a task for a new session` | `describe a task for a new session` | Matching since 2026-12-10 (was `start a task · @ for agent or workspace`; 2.1.341 capture docs/mods/captures/83) |
| Footer | `<model> · enter to open · space to reply · ctrl+x to remove · ? for shortcuts` | same words | Aligned in f133dc5 |
| Empty view | three groups with a line each, a paragraph | same; the paragraph is Claude Code 2.1.341's with "sxh" for "Claude" (2026-12-10); Working's line ends "New ones default to a git worktree": Claude Code's fixed text, shown always, as Claude Code shows it (also after `/isolate shared` or `ask` and when the daemon cannot isolate, where it is not true; owner rule 2026-12-10: follow Claude Code exactly, quirks included); when rows are short the paragraph stays and the groups are cut from the bottom, as Claude Code at 60x20 (docs/mods/captures/84-2.1.341-agents-hub-empty-60x20.txt) | Matching (2026-12-10): new sessions default to a git worktree, as in Claude Code |
| Dispatch isolation | a dispatched session starts in the folder and moves into its own git worktree under `.claude/worktrees/` before its first edit (`worktree.bgIsolation`; nothing outside git); a shell job runs in the folder | the same by default (2026-12-10): the hub marks the new session background (`session.configure` `background`), so the `worktree.bgIsolation` guard makes it call EnterWorktree before its first edit; a shell job runs in the workspace. sxh's `/isolate shared\|worktree\|ask` and the `/new` form's Isolation field change the default; a daemon without `session_background` gets the worktree at once (`session.create_worktree`) | Matching |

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
4. **Stalled turns** (closed 2026-12-18, hubstate): sxh listed a running
   turn that sxh-daemon reports stalled under `Needs input` with a
   `stalled` chip; Claude Code has no such signal, and sxh now keeps the
   turn under `Working` (`docs/cc-parity/captures/cc-2.1.351/hubstate`).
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

Points 10 to 12 below are closed: §9.

Kept by earlier owner decisions or sxh requirements (§7 still applies):

1. **Header lines**: sxh names the client, the daemon, the defaults of new
   sessions and the refresh mode; Claude Code shows its logo block.
2. **Dispatch placeholder** (HUB-10): aligned 2026-12-10 to Claude Code's
   `describe a task for a new session` (2.1.341, docs/mods/captures/83);
   sxh's own `start a task · @ for agent or workspace, ! for a shell job`
   is gone.
3. **Notice line** (HUB-21): aligned in §10.6. A notice stands in the
   footer's row in both, and the exit line is Claude Code's. What stays
   is how long a notice shows (§10.9 point 1).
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

## 9. Shell jobs, stopped sessions, the hub's own session (2026-12-07)

Owner decision of 2026-12-07: close the three open points of §8.4 so that
`sxh agents` reads like `claude agents` 2.1.337 with live shell jobs and
model sessions. Requirement rows HUB-25 to HUB-28.

### 9.1 Method

- Claude Code 2.1.337 as in §8.1: tmux (`tmux -S <private socket>`), 120x30
  and then 60 and 40 columns, an isolated `CLAUDE_CONFIG_DIR` and a
  throwaway git project, every `CLAUDE*` and `ANTHROPIC*` variable of the
  surrounding session dropped, the gateway `http://127.0.0.1:4000`, model
  `gpt-6-luna`, `claude agents --model gpt-6-luna --permission-mode
  default`.
- **Hooks**: the isolated `settings.json` configures one command on every
  hook event; it appends its stdin JSON with a timestamp to a log. The
  timeline is `captures/agents-hub-parity/337b-cc-27-hooks.md`.
- **Provider settings**: background sessions do not inherit `ANTHROPIC_*`
  from the environment of `claude agents`. With the variables only in the
  environment a dispatched session ends in `StopFailure
  (authentication_failed)` and sits under `Needs input` with `login
  required — run /login` (`337b-cc-15`). The study puts them in the `env`
  block of the isolated `settings.json`.
- **Timing**: the screen was sampled every 0.1 s and every change logged
  with its time; the jobs print their own clock (`echo "tick $(date +%s.%N)"`),
  so the delay between a line printed and a line shown is read from the
  screen.
- **State files**: each job has a `state.json` under the isolated config
  (`state`, `detail`, `tempo`, `output.result`, `template`); read to name
  the states behind the rows.
- Screens: `captures/agents-hub-parity/337b-cc-*` (Claude Code) and
  `337b-sxh-*` (sxh, branch `worktree-agent-hubshell`). The project path is
  written `/tmp/hp/cc` and `/tmp/hp/ws` in them.

### 9.2 Shell jobs (`!command`)

What Claude Code does:

| Moment | Claude Code 2.1.337 | Capture |
|---|---|---|
| Enter on `!cmd` | The row is under `Working` about 0.5 s later, selected. Name: the first three words of the command and `…` (at most 25 columns). Activity `starting…`, the spinner turning. No hook fires for a shell job (`template: exec`). | `337b-cc-03` |
| While it runs | The activity is the job's last non-empty output line. The output is sampled about every 2 s: a line shows 1.1 to 2.9 s after it was printed. The spinner turns during the sample period in which the output changed, then the row holds a steady dim `✻`. A job that prints nothing (`sleep 300`) holds `✻` with an empty activity. The age counts. | `337b-cc-03`, `337b-cc-04` |
| It ends with exit 0 | Under `Completed`, newest first: `∙` in the success colour (114), the last non-empty line, or `(no output)`. The age is frozen at the run time (`41s`). | `337b-cc-02`, `337b-cc-05` |
| It fails | `∙` in the error colour (211): `exit 3 — bad` (the code, a dash, the last line), `exit 2` without output, `exit 1 — oops` (stderr is output), `exit 127 — /bin/bash: line 1: nosuchcommand_zz: command not found`, `SIGKILL (137)` for a signal. | `337b-cc-09` |
| Text | Escape sequences are removed, a tab is a space, a long line is cut with `…`. The activity text is always dim (246). | `337b-cc-09` |
| Ctrl+X while it runs | The job stops. The row stays in `Working` for 2 s as `∙ <name>  stopped · ctrl+x again to remove` in the error colour, the footer reads `ctrl+x to confirm`; then it is the first row of `Completed`: `∙` dim (246), activity `stopped` (the last line is gone). `state.json`: `state: stopped, detail: stopped`. | `337b-cc-06`, `337b-cc-07`, `337b-cc-08` |
| Space | The peek is the row's line, an empty line and `❯ reply`; footer `enter to open · space to close · ctrl+x to remove`. A reply to an ended job answers `That session isn't running — restart it first`. | `337b-cc-10` to `337b-cc-12` |
| Enter | Opens the job's output; an ended one reads `— failed · Ctrl+Z to return —`. | `337b-cc-13`, `337b-cc-14` |

What sxh did (v0.1.22): the hub called `session.shell` and waited for the
command. The row read `idle` under `Completed` while the command ran, and
a command that outlived the call's 15 s deadline (retried once: about 30 s)
came back into the dispatch input as `not dispatched: … sxh-daemon did not
answer in time` although it kept running.

What sxh does now (HUB-25):

- **Dispatch**. `session.shell {async: true}` (feature `shell_async`)
  returns `{shell_id, async: true}` as soon as the command runs; the hub
  shows the row at once (`starting…`, the spinner), selected. On a daemon
  without the feature the hub leaves the synchronous call running and
  treats only a refusal in the first 1.5 s as a failure. There is no
  `exited N` notice and no false `not dispatched`.
- **Daemon**. The command runs detached from the call and the connection,
  is never moved to the background automatically and has no default
  timeout. The daemon keeps each session's latest user command in the
  table `shell_jobs` (state `running|done|failed|stopped`, exit code,
  signal, last line, times) and the last line of a running one in memory.
  `session.overview` reports it as `shell` with Claude Code's texts as
  `activity` (feature `overview_shell`). A command that ran when the
  daemon stopped is `stopped` after the restart; archiving or ending the
  session stops it.
- **Row while it runs**. Under `Working`; the activity is the last output
  line. The hub polls every 2 s while a job runs (Claude Code's sample
  period; the event feed carries no output), and the spinner turns for
  the poll period in which the hub saw the output change (2.8 s), else a
  steady `✻`. A silent job shows no text. No `shared` chip and no
  shared-workspace warning for jobs.
- **Row when it ended**. Under `Completed` with `∙`: success colour and
  the last line or `(no output)`; error colour and `exit N — line`, `exit
  N`, `SIGKILL (137)`; the age frozen.
- **Ctrl+X** on a running job sends `session.shell_cancel`; the row arms
  in place (`stopped · ctrl+x again to remove`, footer `ctrl+x to
  confirm`) and then reads `stopped`, dim, as the first row of
  `Completed`.
- **Peek**: the head line (`<name> · <activity>`), an empty line and the
  reply field; no `no messages yet`.
- Below 80 columns the name column leaves room for the activity (28
  columns at 60, 16 at 40): a job is named after its whole command.

Measured on sxh (same sampler; the machine ran other test suites at the
time, load average near 30): the row 1.7 to 1.9 s after Enter, a line
shown 0.5 to 1.8 s after it was printed, the ended state 0.6 to 0.7 s
after the end (the durable `user_shell` event refreshes the hub at once).

### 9.3 A stopped session

Claude Code: a stopped job or session is `∙` dim under `Completed` with
the activity `stopped` (`state.json` `state: stopped, detail: stopped`).
sxh-daemon said `idle` for a session whose turn was cancelled, and the hub
showed `idle`.

Now (HUB-26): `session.overview` has the status `stopped` (feature
`overview_stopped`) with the activity `stopped`, for a cancelled turn and
for a stopped shell job. The hub shows `∙` dim and `stopped` dim, and does
the same on a daemon without the feature (`status: idle` with
`turn_status: CANCELLED`). `state:stopped` in the find field matches it.

### 9.4 The hub's own session

Claude Code:

- A fresh `claude agents` lists **nothing** (`nothing running`, the three
  group descriptions, the paragraph; `337b-cc-01`). It has no session of
  its own. A pre-warmed spare session exists (its `SessionStart` hook
  fires when the view starts; `state.json` has `spare: true`) and is not
  listed; a dispatched task claims it (`UserPromptSubmit` carries the
  spare's `session_id`) and a new spare starts (`SessionStart`).
- Opened **from a session** (`←` on an empty prompt, footer `← for
  agents`), the view lists that session as `current session`: before any
  prompt under `Needs input` (`✻ current session  cc  0s`, `337b-cc-20`),
  after a turn under `Completed`, bold, `✻` in the success colour with
  `replied pong` (`337b-cc-22`). A notice reads `Your session moved to the
  background · enter opens it · esc returns to it · ctrl+c twice exits
  [and ends it]`; the footer starts with `enter to return`.

sxh listed the session `sxh agents` was attached to (a new `ws-MMDD-HHMM`
or the workspace's latest one).

Now (HUB-27):

- Plain `sxh agents` (no `-c`, `-r`, `-w`, `-n`, no prompt) creates a
  **holder** session and marks it with the metadata key `hub_holder`. The
  daemon flags it in `session.overview` (`hub_holder: true`, feature
  `hub_holder`); hubs do not list it or count it, and the `/resume`
  picker, the startup picker and `sxh -c` skip it. The hub starts on
  `nothing running` (`337b-sxh-01`).
- Leaving the hub deletes the holder (no `sxh --resume` line for it). A
  holder that was used (a turn, a shell command, a queued turn, a child)
  is kept and loses the mark. A hub whose terminal went away cannot
  delete its holder: the next hub deletes holders that have no client
  attached, are older than a minute and were never used.
- `sxh agents -c`, `-r`, `-w`, `-n` or with a prompt, and the hub opened
  from a session (`/hub`, `←`), keep the session and list it, as Claude
  Code lists `current session`.

### 9.5 A finished model session

The earlier passes (§4, §8) saw ended rows only for shell jobs and wrote
`∙` for every ended row. With model sessions next to shell jobs (`337b-cc-16`,
`337b-cc-19`):

- A session whose turn ended shows a steady **`✻` in the success colour**
  (114), not `∙`. The bundle function that picks the glyph (`Zr`) returns
  `∙` only for a job that is terminal **and** has no live process;
  a finished session keeps its worker for a while (the supervisor log
  later reads `bg retire <id>: <cause>, idle Nm`), a shell job has none.
- Its activity is the turn's last assistant message (`pong`,
  `state.json` `output.result`); the age is frozen at the run time (`6s`).
- Hooks: `UserPromptSubmit`, `Stop` (`last_assistant_message`), then a
  `Notification` from the agents view itself: `agent_completed`, `"<name>
  finished"`. With a tool: `PreToolUse`, `PermissionRequest`,
  `Notification agent_needs_input` (`"<name> needs your input: approve
  Bash: …"`), `PostToolUse`, `Stop`.
- Waiting for an approval: `✻` in the warning colour (220) under `Needs
  input`, activity `approve Bash: <command>`; the peek shows that line,
  `waiting 48s` and `❯ enter to open and answer` (`337b-cc-17`,
  `337b-cc-18`). While the tool runs the activity is the tool's
  description and the spinner turns.

Now (HUB-28): a session whose latest turn completed shows a steady `✻` in
the success colour, and `session.overview` gives the turn's final
assistant text (one line, at most 400 bytes) as its `activity` (feature
`overview_result`); the hub shows `idle` when there is none. In sxh the
session stays live in sxh-daemon, so the row never changes to `∙`. A
session that never ran, a failed, an interrupted or a stopped one keep
`∙`.

### 9.6 Side by side

| | Claude Code 2.1.337 | sxh |
|---|---|---|
| Fresh start | `nothing running` (`337b-cc-01`) | `nothing running · live` (`337b-sxh-01`) |
| Job printing | `✢ for i in…  w1 14  14s` | `· ! for i in $(seq 1 40); do echo w1 $i; …  w1 14  14s` |
| Silent job | `✻ sleep 300  10s` | `✻ ! sleep 300  11s` |
| Done | `∙ echo a1  a1  0s` | `∙ ! echo a1  a1  0s` |
| Failed | `∙ echo bad; exit…  exit 3 — bad  1s` | `∙ ! echo bad; exit 3  exit 3 — bad  0s` |
| Signal | `∙ kill -9 $$  SIGKILL (137)` | `∙ ! kill -9 $$  SIGKILL (137)` |
| No output | `∙ true  (no output)` | `∙ ! true  (no output)` |
| Armed stop | `∙ sleep 300  stopped · ctrl+x again to remove`, footer `ctrl+x to confirm` | the same (`337b-sxh-06`) |
| Stopped | `∙ sleep 300  stopped` | `∙ ! sleep 300  stopped` |
| Finished session | `✻ pong response  pong  6s` | `✻ reply with the single word pong and not…  pong  8.9k tok  2s` |
| 60 and 40 columns | `337b-cc-25`, `337b-cc-26` | `337b-sxh-13`, `337b-sxh-14` |

### 9.7 Differences kept

All ten points are closed by §10, except point 9 (chips, an owner
decision). Point by point: 1 → §10.2; 2, 3 and 7 → §10.6; 4 → §10.4;
5 → §10.3; 6 and 10 → §10.7; 8 → §10.6 (the command's lines count from
1). The list below is the state before §10.

1. **Row names**. Claude Code labels a job with the first three words of
   its command and a session with a generated title (`pong response`);
   sxh names a job `! <command>` and a session after its prompt, cut by
   the name column (the earlier naming decision, §7).
2. **`starting…`**. Claude Code shows it until the first output sample;
   sxh until sxh-daemon lists the job (well under a second), then an
   empty activity until the first line.
3. **A dispatched model session** reads its prompt as activity in Claude
   Code until the first tool; sxh shows `starting…` then `running` (the
   name column already is the prompt).
4. **Reply to an ended job**. Claude Code refuses (`That session isn't
   running — restart it first`); in sxh the job's session is an ordinary
   session and a reply starts a model turn in it.
5. **Enter on a job** opens Claude Code's raw output view (`Ctrl+Z to
   return`); sxh attaches to the job's session, which shows the command
   and its output as a `!` command.
6. **The session a hub came from** keeps its name and the line `left
   <name> · enter returns · esc returns`; Claude Code calls it `current
   session` with its notice. Before its first prompt Claude Code lists it
   under `Needs input`; sxh under `Completed` with `∙`.
7. **Retiring**. Claude Code turns a finished session's `✻` into `∙` once
   its idle worker is retired; sxh sessions stay live.
8. **Exit code 127 text** depends on the shell that ran the command; the
   line number in bash's message differs (`line 1` in Claude Code, the
   snapshot's line in sxh).
9. **Chips**: tokens and cost stay on model rows (§8.4 point 5).
10. **Esc in a root hub** quits sxh (`esc to quit`, earlier design); not
    studied here.

### 9.8 Tests

- Daemon: `internal/server/shell_async_l3_test.go`
  (TestShellAsyncJobRunsAndCompletes, TestShellAsyncJobOutcomes,
  TestShellAsyncJobStopped, TestOverviewHubHolder);
  `internal/agents/overview_test.go` (TestOverviewStoppedSession,
  TestOverviewShellJob).
- Hub: `internal/tui/hub/hub_shell_test.go` (TestHubShellJobRows,
  TestHubShellJobSpinsWhileOutputChanges, TestHubStopShellJob,
  TestHubStoppedSessionActivity, TestHubHolderNotListed);
  TestRowGlyphLikeClaudeCode, TestHubNameColumnWidth.
- App: `internal/tui/app/tui5_hub_shell_test.go`
  (TestTUI5GoldenHubShellJobs with the golden screens
  `tui5_hub-shell-jobs_*`, TestTUI5HubShellJobAsync,
  TestTUI5HubShellJobOlderDaemon, TestTUI5HubHolderNotListed,
  TestHubHolderRemoveAndSweep); `cmd/sxh`:
  TestSelectSessionSkipsHubHolders.
- End to end (real daemon, pty and tmux backends): `tests/tui`
  TestHubShellJobsLikeClaudeCode, TestHubRowGlyphsLikeClaudeCode.
- Live: `scripts/e2e-hub-parity.sh` steps 0, 1, 12 and 13;
  `WITH_CLAUDE=1` runs the shell jobs of step 12 in `claude agents` too
  and compares the glyph and the activity text of every job row.

## 10. Row names, a job's output, replies, the current session (2026-12-07)

Owner request of 2026-12-07: close every difference §9.7 left, and what
else shows in the same flows. Requirement rows HUB-29 to HUB-36. What
stays different is in §10.9, each point with the owner decision behind
it.

### 10.1 Method

- Claude Code 2.1.337 as in §9.1: tmux (`tmux -S <private socket>`), 120x30
  and 80 columns, an isolated `CLAUDE_CONFIG_DIR` whose `settings.json`
  holds the provider variables in its `env` block, a throwaway git
  project, the gateway `http://127.0.0.1:4000`, model `gpt-6-luna`.
- Three views side by side: a root `claude agents`; a `claude` session
  that opens its agents view with `←` on an empty prompt (the view "opened
  from a session"); a second root `claude agents` that sees that session
  from outside.
- **Keys with times**: the footer's row was sampled every 0.1 s after a
  key to read how long a line stays (`Press Ctrl-C again to exit`: 800 ms;
  `Cleared · ctrl+y to restore`: 5 s; the output-gone line: until the next
  key).
- **The 2.1.337 bundle** was read for the rules behind the screens: the
  row label (`tn`), the namer's request (`agent_namer`), the retype
  timing (`Sa`, `Xp`), the sampler of an exec job (its `blocked` state),
  the texts of the refusals, the count in the exit line (`runningCount`),
  the footer's `see more` (`/(?:^| · )approve /` on the row's `needs`).
- **The supervisor's log** in the isolated config, for when a worker is
  retired (`bg retire … settled, idle 68m`).
- Screens: `captures/agents-hub-parity/337c-cc-*` (Claude Code) and
  `337c-sxh-*` (sxh, branch `worktree-agent-hubjobs`). Paths are written
  `/tmp/hp/cc` and `/tmp/hp/ws`.

### 10.2 Row names

| | Claude Code 2.1.337 | sxh now |
|---|---|---|
| A row without a name | The first three words of the prompt, or of the command for a `!` job, and `…` when there is more, at most 25 columns: `reply with the…`, `for i in…`, `sleep 300`, `read -p 'name?…`. | The same (HUB-29). `session.overview` carries the first prompt as `intent`; the name given at creation (`ws-1207-1015`, `! sleep 300`) never shows. |
| The generated title | Once the session's turn said or did something (its first text or tool call, or its end) the supervisor asks the model for a `2-4 word lowercase label for this job` with the prompt and the agent's first words as quoted data, at most 32 output tokens. It refuses placeholders (`untitled`), answers to the quoted text (`i cannot …`), markup and names of jobs that are not over, and asks up to three times. `pong response`. A `!` job is never named. | sxh-daemon does the same for the sessions a hub lists, on the session's provider and model, and stores the name with `name_source: "auto"` (HUB-31, feature `session_auto_name`, config `agents.auto_name`). Names of finished sessions may repeat, as there. |
| The retype animation | The title is typed over the label from the left, one character per step; the rest of the old label stays, dim. A step is `max(16 ms, 360 ms / length)`. Only for a row's first real name. | The same (`internal/tui/hub/retype.go`); the name column holds the old label's tail until the animation ends. Not with reduced motion. |
| Ctrl+R | Starts from the real name, generated ones included; an empty field for a row without one. | The same. |
| A session without a prompt | `current session` in the view opened from it, `new session` from another view. | The same (HUB-33). |

### 10.3 Enter on a `!` job: its output

| Moment | Claude Code 2.1.337 | Capture |
|---|---|---|
| Enter on a running job | The job's terminal takes the whole screen: no header, no list, no footer. The output so far, then what the job prints, live. | `337c-cc-02` |
| Keys | Every key goes to the job's terminal: text is echoed by it, Enter ends the line, PgUp arrives as `^[[5~`. There is no scrollback: a job that printed 100 lines shows the last rows. | `337c-cc-03`, `337c-cc-20` |
| Ctrl+C | Interrupts the job. The view closes, the row reads `stopped` under `Completed`, and the footer's row reads `That session was stopped`. | `337c-cc-07` |
| The job ends while open | A dim line follows the output: `— done · Ctrl+Z to return —`. The view stays; only Ctrl+Z acts. | `337c-cc-04` |
| Ctrl+Z | Back to the list: the job is selected, its name bold, the footer starts `enter to return`. | `337c-cc-05` |
| Enter on a finished job | Its output and `— done · Ctrl+Z to return —`, for five minutes after it ended. | `337c-cc-05` |
| Enter on a stopped job, or on one that ended more than five minutes ago | Nothing opens. The footer's row reads `Output no longer available — this shell command has exited` (error colour) until the next key. | `337c-cc-06` |

sxh now (HUB-30): sxh-daemon runs a shell job on a pseudo terminal, keeps
its last 256 KiB of output while it runs and five minutes after, and
drops it at once when the job is stopped (feature `shell_terminal`:
`session.shell_output`, `session.shell_input`). The hub draws the output
with a terminal emulator at the screen's size and sizes the job's
terminal to it; keys, pastes and the terminal's answers go to the job in
the order typed. The texts, the end line, Ctrl+C, Ctrl+Z and the
no-scrollback behaviour are Claude Code's (`337c-sxh-02` to `-05`). A
dispatched job is a job at once: Enter right after the dispatch opens
its output, not its session, and the hub asks sxh-daemon for the row
without delay.

### 10.4 A reply to a job

| | Claude Code 2.1.337 | Capture |
|---|---|---|
| Space on a job | The peek holds the job's line (the last output line, `exit 3 — bad`, `stopped`), an empty row and `❯ reply`; its border is dim. No command, no transcript. | `337c-cc-08` |
| Reply to a running job | The text and Enter are written to the job's terminal. The row and the peek read the reply, then the job's next line. | `337c-cc-08` |
| Reply to a finished job | Refused. The text stays in the field, a dim line under it reads `That session isn't running — restart it first`, the footer `enter to send · esc to close · ctrl+x to remove`. | `337b-cc-12` |
| Reply to a job whose output is gone | The same, with `Output no longer available — this shell command has exited`. | `337c-cc-19` |
| The unsent reply | Each row keeps its own reply and its refusal line while the view is open. | |

sxh now: the same (HUB-30, `337c-sxh-06` to `-08`). sxh-daemon tells the
two refusals apart (`session.shell_input`: conflict, or not found once
the output is gone).

### 10.5 A job that waits at a prompt

Claude Code samples a job every 2 s. Output that ends in an unfinished
line (no newline after it) followed by 2 s of quiet makes the job
`blocked`: the row moves to `Needs input` with a steady `✻` in the
warning colour and the unfinished line as its activity (`name?` for `read
-p 'name? '`), and the counts line counts it as `awaiting input`
(`337c-cc-22`). The echo of keys typed without Enter in the output view
does the same. The next output puts the job back under `Working`.

sxh now (HUB-35): sxh-daemon reports such a job with `shell.waiting` and
the status `needs_input` (feature `overview_shell_waiting`); the hub
lists it as Claude Code does and puts it back under `Working` when a
reply is sent (`337c-sxh-16`).

### 10.6 Smaller rules

| | Claude Code 2.1.337 | sxh now |
|---|---|---|
| `starting…` | A dispatched row reads `starting…` with the spinner turning: a `!` job until the first sample, 2 s after the start, whatever it printed before (`337c-cc-09`); a model session until its worker runs. | The same for a `!` job (`337c-sxh-09`); a model session reads `starting…` until sxh-daemon lists its turn (HUB-32). |
| A dispatched model session | Reads its prompt as activity until its first tool call or text. | The same: a running turn that reports nothing reads its prompt (`session.overview` `activity`, feature `overview_intent`; `337c-sxh-10`, with the generated title after it). |
| A finished session's glyph | `✻` (success) while its worker lives; the supervisor retires a settled worker that is not attached and not pinned after an hour of idleness, and the row reads `∙` from then on. | `∙` an hour after the last activity, never for a pinned row, a row another client is attached to or this client's own session (HUB-32). |
| A task under four characters | Not dispatched; the footer's row reads `Too short. Describe the task` and the text stays (`337c-cc-01`). A `!` command may be shorter. | The same (`337c-sxh-01`). |
| Notices | A hint or an error stands in the footer's row; the key hints are back when it leaves. | The same (HUB-32); how long a notice stays is HUB-21 (§10.9). |
| The peek over a notice | With the peek open its key hints are the last row; a notice shown before is back when the peek closes (`337c-cc-25`). | The same (HUB-36). |
| Ctrl+C once | Always arms the exit: `Press Ctrl-C again to exit`, and ` · 1 agent will keep running` when rows are working or awaiting input, for 800 ms. It also clears a typed task (`337c-cc-23`) or closes the peek, whose typed reply stays the row's. | The same (HUB-36). |
| A cleared task | After Ctrl+C or Esc twice: `Cleared · ctrl+y to restore` for 5 s; Ctrl+Y brings the text back; typing, Ctrl+F or a selection move takes the line away (`337c-cc-24`). | The same (`337c-sxh-18`). |
| `space to see more` | In the footer of a row that waits for an approval (`approve Bash: …`), its own or a subagent's; every other row reads `space to reply`. | The same. |
| A command that does not exist | `exit 127 — /bin/bash: line 1: nosuchcommand_zz: command not found`. | The same: sxh-daemon's shell prologue and the command are one script line (`internal/shellenv`), so the shell counts the command's lines from 1, for the Bash tool too. It read `line 13` before. The shell snapshot leaves out the hook for a missing command (`command_not_found_handle`, defined by an interactive shell's rc file on Ubuntu), which printed `nosuchcommand_zz: command not found` without the shell's prefix (`337c-sxh-17`). |

### 10.7 The session a view was opened from

| | Claude Code 2.1.337 | Capture |
|---|---|---|
| Before its first prompt | Under `Needs input`: `✻ current session`, bold, with the directory's name as activity while it is selected and `send a prompt to start` otherwise. Footer `enter to return · space to reply · ? for shortcuts`. | `337c-cc-14`, `337c-cc-15` |
| The notice | Over the list: `Your session moved to the background · enter opens it · esc returns to it · ctrl+c twice exits`, with ` and ends it` for a session without a prompt and ` and it keeps running` for a working one. It wraps at words at 80 columns. | `337c-cc-14`, `337c-cc-17`, `337c-cc-21` |
| From another view | `new session`, `send a prompt to start`, not bold. | `337c-cc-16` |
| After its turn | Under `Completed` with its generated name, bold (selection colour when selected, default colour otherwise). | `337c-cc-18` |
| Ctrl+C twice | Leaves Claude Code; a session that never got a prompt is ended and no resume line is printed. | |
| Esc in a root view | Leaves Claude Code (`esc to quit` in the `?` grid). | |

sxh now (HUB-33): the same rows, notice, endings and wrapping
(`337c-sxh-11` to `-15`); leaving sxh from that hub deletes a session that
never got a prompt and that no other client is attached to. The line `left
<name> · enter returns · esc returns` is gone. Esc in a root hub leaves
sxh. `sxh session list` no longer lists the session that only holds a
root hub (`--all` does; HUB-34).

### 10.8 Protocol

- `shell_terminal`: `session.shell_output {session_id, shell_id?, offset,
  wait_ms}`, `session.shell_input {session_id, shell_id?, input, cols,
  rows}`, `session.shell {job}`, `OverviewEntry.shell_job`
  (`docs/protocol/workspace.md`, "The terminal of a shell job").
- `overview_intent`: `OverviewEntry.intent`; the activity of a running
  turn that reports none is its prompt (`docs/protocol/agents.md` §3.5).
- `session_auto_name`: generated names, `name_source: "auto"`, config
  `agents.auto_name` (`agents.md` §3.8).
- `overview_shell_waiting`: `shell.waiting`, status `needs_input`
  (`agents.md` §3.5).

All four are advertised in `runtime.capabilities`. The hub gates each
behaviour on its feature: on an older daemon rows keep the session title,
Enter on a job attaches to its session, a reply is a prompt, and a job at
a prompt stays under `Working`.

### 10.9 What stays, by owner decision

1. **How long a notice stays** (HUB-21, owner report of 2026-12-03 that
   hub notices never left): sxh's notices leave after 8 s, or after their
   own time. Claude Code's hint line has no timer; it leaves when the
   task text changes, the selection moves or the find field opens, which
   take a notice away in sxh too. The times Claude Code does set are
   the same in sxh (800 ms, 5 s, 2 s for the Ctrl+X arm).
2. **`ctrl+x to remove` on the session this client is attached to**
   (HUB-24): sxh does not offer it, since sxh-daemon refuses to delete a
   session with an attached client.
3. **Row chips** (HUB-05, §8.4 point 5): tokens, `approval ×1`, `shared`,
   `↳n` stay on sxh's rows.
4. **The peek of a model session** (HUB-07, HUB-09, §8.4 point 4): the
   last exchange and the pending decision with its keys.
5. **Header and placeholder** (§8.4 points 1 and 2), the order inside
   `Needs input` and `Working` (HUB-03: stable), `f1 for all keys` and
   sxh's extra keys (§8.4 points 6 to 9).

### 10.10 Tests

- Daemon: `internal/execution/pty_test.go`;
  `internal/server/shell_terminal_l3_test.go`
  (TestShellTerminalOutputAndInput, TestShellTerminalInterrupt,
  TestShellJobWaitingForInput, TestShellTerminalCapability);
  `internal/server/agents_namer_l3_test.go` (TestOverviewIntentAndPrompt,
  TestSessionAutoName, TestSessionAutoNameRefusesNonLabels,
  TestSessionAutoNameOff); `internal/application`: TestCleanName,
  TestNamerPrompt, TestShellJobWaiting; `internal/agents`:
  TestOverviewShellJob; `internal/shellenv`: TestCommandLinesCountFromOne,
  TestSnapshotCapturesAliasesFunctionsAndEnv (the hook for a missing
  command is left out);
  `internal/cli`: TestListedSessionsHideHubHolders.
- Hub: `internal/tui/hub/hub_jobs_test.go` (TestIntentLabel,
  TestHubRowLabels, TestHubRetypeAnimation,
  TestHubJobStartingUntilFirstSample, TestHubFinishedSessionRetires,
  TestHubTooShort, TestHubCurrentSession, TestHubJobOutputView,
  TestHubJobOutputEnds, TestHubJobReplies, TestHubJobWaitingForInput,
  TestHubCtrlCClearsAndClosesPeek, TestHubFooterSeeMore,
  TestHubFindClearsNotice, TestHubDispatchedJobIsAJobAtOnce).
- App: the hub golden screens of `internal/tui/app` were regenerated
  (labels, `current session`, the notice in the footer's row).
- End to end (real daemon, pty and tmux backends): `tests/tui`
  TestHubJobOutputViewLikeClaudeCode,
  TestHubCurrentSessionAndGeneratedTitle,
  TestHubJobWaitsForInputLikeClaudeCode.
- Live: `scripts/e2e-hub-parity.sh` steps 1 and 14 to 22. With
  `WITH_CLAUDE=1` the job rows, the output views, the peeks, the notices,
  the refusal lines, the waiting job, the cleared task and Ctrl+C in the
  peek are run in `claude agents` too and compared line by line.

## 11. Grouping by the job state (hubstate, 2026-12-18)

Owner report: sessions were not classified as Claude Code does. Claude
Code 2.1.351's agents view groups a job by its worker (busy, waiting,
shell) and then by the state its end-of-turn classifier writes; sxh
grouped by the turn's status alone (a completed turn was always
`Completed`, a failed one always `Completed` with `∙`, a cancelled one
`stopped`, a stalled one `Needs input`). The rule, the probe, the case
table (Claude Code, sxh before, sxh after) and the captures are in
[captures/cc-2.1.351/hubstate/NOTES.md](captures/cc-2.1.351/hubstate/NOTES.md);
the knowledge entry is 06-agents-and-background.md ("Which group a job is
in"). sxh-daemon reports it with feature `overview_working`
(`docs/protocol/agents.md` §3.5). The turn lost by a daemon crash, the
stop of a session with background agents, which sessions are classified
and the sandbox network needs text were matched afterwards (§12).

## 12. Respawn, stop and classification (hubfollow, 2026-12-18)

Owner rule "follow what Claude Code does". The five cases, Claude Code
2.1.351 against sxh before and after, are in
[captures/cc-2.1.351/hubfollow/NOTES.md](captures/cc-2.1.351/hubfollow/NOTES.md):
a turn lost in a crash is resumed after 10 s with Claude Code's resume
prompt (`exit -1; respawning` meanwhile; features `overview_respawn`,
`daemon.workers.respawnDelay`), a daemon stop reads `stopped`, every
dispatch and the session the agents view was opened from are background
sessions (feature `session_bg_isolation`), a stop also stops the
session's background agents, shells, monitors and wake-ups (feature
`overview_stop_work`), and the sandbox network prompt needs `allow
network: <host>` (an elicitation `MCP input: <server>`).
