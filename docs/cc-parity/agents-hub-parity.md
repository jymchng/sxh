# `claude agents` versus `sxh agents`: parity study (2026-12-04)

Owner report (2026-12-04): in `claude agents` (Claude Code 2.1.336) Ctrl+R
renames the selected session; sxh had Alt+R. This study compares the two
agent views side by side (functionality, keys and confirmations, layout,
animations and live updates), lists what was aligned and what stays
different, and names the owner decisions.

Requirement rows: HUB-05, HUB-11, HUB-12, HUB-15, HUB-21, HUB-22
(`docs/tui/research/requirements.md` §1.14), decision D3.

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
