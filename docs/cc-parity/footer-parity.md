# The session footer (the line under the prompt input): Claude Code vs sxh

Study of Claude Code 2.1.337 (bundle and live runs in tmux, 2026-12-07) and
the changes that align sxh's session footer with it. Owner report: during a
turn Claude Code's footer reads

```
  ⏵⏵ auto mode on (shift+tab to cycle) · esc to interrupt
```

and sxh's footer showed less (`⏵⏵ auto on · esc to interrupt`).
Requirement rows: COMP-38, COMP-39, COMP-40
(`docs/tui/research/requirements.md`). The hub screen has its own footer
and is not part of this study.

Evidence sources:

- **B**: the JavaScript in the Claude Code 2.1.337 binary
  (`/root/.local/share/claude/versions/2.1.337`). Names are minified and
  change between releases; they are quoted to make the evidence findable.
  The footer's left side is the component `XEe`, called by `tne`
  (which also draws `Press Ctrl-C again to exit`, `Pasting…` and
  `paste again to expand`), inside the prompt footer `Xwt`. The mode
  indicator is `cx`; the mode table sits next to `qlr`, `YP`, `a_t`, `E6`.
- **L**: live Claude Code 2.1.337 in tmux (`tmux -S`, 120x30 and narrower),
  an isolated `CLAUDE_CONFIG_DIR`, dark theme, `--model gpt-6-luna` through
  the local gateway, a throwaway project. Screens are kept in
  `captures/footer-parity/claude-code/` (`.txt` plain, `.ansi` with
  colours).
- **S**: sxh, live in tmux against the same gateway before the change
  (`captures/footer-parity/sxh-before/`) and after it
  (`captures/footer-parity/sxh-after/`), and its tests (§5).

## 1. What Claude Code does

### 1.1 Composition (B)

`XEe` has two code paths, chosen by the feature flag `tengu_copper_thistle`
(default off). Every live run took the default path, described here. The
other path shows the cycle hint only when no other hint shows; sxh does not
follow it.

The row is one line, `height: 1`, `overflow: hidden`, inside a box padded
two columns on each side. It is built from, in this order:

1. the mode indicator, with the cycle hint as its child;
2. fixed boxes (`flexShrink: 0`): footer indicators, `← for agents` in a
   background session, the pull-request status, footer links, the
   background-tasks pill, the artifacts pill;
3. the hints, one text with `wrap: "truncate"`, joined with a dim ` · `:
   `/tasks to see subagents`, `esc to interrupt`, `ctrl+t to hide tasks`
   (or `show tasks`), `? for shortcuts`, the agents hint (`← for agents`,
   `← N agents`, `← N done`), feedback drafts, the copy hint for a
   selection, the voice hint, `↓ to manage` (or `enter to view tasks`
   while the pill has the focus), `enter to view artifacts`.

Every part is followed by a dim ` · ` when another part follows.

Special rows replace all of it: `! for shell mode` in shell mode (an early
return of `XEe`), `Press Ctrl-C again to exit`, `Pasting…`,
`paste again to expand` (`tne`). A permission dialog, a question or any
other modal pane replaces the composer and the footer together.

### 1.2 The mode indicator (B, L)

Mode table (B): `<symbol> <indicator> on`, in the mode's colour.

| Mode | Text | Colour token | 256-colour, dark theme (L) |
|---|---|---|---|
| `default` | `⏸ manual mode on` | `inactive` | 246 |
| `acceptEdits` | `⏵⏵ accept edits on` | `autoAccept` | 147 |
| `plan` | `⏸ plan mode on` | `planMode` | 73 |
| `auto` | `⏵⏵ auto mode on` | `warning` | 220 |
| `bypassPermissions` | `⏵⏵ bypass permissions on` | `error` | 211 |
| `dontAsk` | `⏵⏵ don't ask on` | `error` | 211 (`captures/permission-modes/claude-code/start-m-dontask-late.ansi`) |

- The indicator shows in every mode, the default one included, whenever
  the client can change the mode (`fx()`: always in a local session). It
  does not depend on auto mode: with
  `--settings '{"permissions":{"disableAutoMode":"disable"}}'` the cycle is
  manual, accept edits, plan, and the default still reads
  `⏸ manual mode on · ? for shortcuts` (L, `noauto-idle.txt`,
  `noauto-cycle-3.txt`).
- The cycle hint `(shift+tab to cycle)` is a dim child of the indicator,
  after one space. The key is the binding's (`chat:cycleMode`). It shows
  when all of these hold (B: `ma && xc && Qd`):
  - the mode is not the default one (`ma`): bypass and don't ask included
    (L: `⏵⏵ bypass permissions on (shift+tab to cycle)`, `bypass-idle.txt`);
  - there is no background-tasks pill beside a non-default mode
    (`da < 2`), no dialog owns the keys, and the row is wide enough for
    the footer's other fixed parts (pull request, links, indicators: 48 to
    60 columns);
  - `Od` fits the row between its margins (`Qd`): `Od` is
    `<symbol> <indicator> on (shift+tab to cycle)`, then the fixed texts
    (`← for agents` in a background session, pull request, links), then,
    only while `esc to interrupt` shows, `/tasks to see subagents` when it
    shows and `esc to interrupt…` (with the ellipsis), all joined with
    ` · `.
- It does not depend on the composer: with a draft the mode and its cycle
  hint stay (L, `auto-typed.txt`).

### 1.3 The hints (B, L)

- `showKeyHints` is false while the composer holds a draft (or a vim
  mode indicator shows). Then `esc to interrupt`, `ctrl+t to hide tasks`
  and `↓ to manage` are not built. `showHint` (for `? for shortcuts`) is
  false with a draft, during history search, and when a custom status line
  is configured. The agents hint needs an empty composer too.
- `esc to interrupt` shows while a turn runs and Esc would stop it
  (`canInterrupt`).
- `? for shortcuts` is pushed only when the hint list is still empty, there
  is no background-tasks pill, the mode shown is the default one, and
  `showHint` holds. The agents hint is pushed after it:
  `⏸ manual mode on · ? for shortcuts · ← for agents` (L,
  `bypass-cycle-2.txt`).
- `↓ to manage` shows with the pill or while subagents are listed in the
  panel under the footer.

### 1.4 States captured live (L)

All at 120 columns unless a width is given. File names are in
`captures/footer-parity/claude-code/`.

| State | Footer | Capture |
|---|---|---|
| Idle, auto (the start mode of this build), first 10 s | `⏵⏵ auto mode on (shift+tab to cycle) · ← for agents` | `idle-auto-120` |
| Idle, auto | `⏵⏵ auto mode on (shift+tab to cycle)` | `idle-auto-120-after` |
| Idle, manual (default) | `⏸ manual mode on · ? for shortcuts` | `cycle-1` |
| Idle, accept edits | `⏵⏵ accept edits on (shift+tab to cycle)` | `cycle-2` |
| Idle, plan | `⏸ plan mode on (shift+tab to cycle)` | `cycle-3` |
| Idle, bypass (`--dangerously-skip-permissions`) | `⏵⏵ bypass permissions on (shift+tab to cycle)` | `bypass-idle`, `bypass-cycle-5` |
| Draft, manual | `⏸ manual mode on` | `manual-typed` |
| Draft, auto | `⏵⏵ auto mode on (shift+tab to cycle)` | `auto-typed` |
| Turn, manual | `⏸ manual mode on · esc to interrupt` | `manual-turn-2` |
| Turn, auto | `⏵⏵ auto mode on (shift+tab to cycle) · esc to interrupt` | `auto-turn-1` |
| Turn, draft in the composer | `⏸ manual mode on` / `⏵⏵ auto mode on (shift+tab to cycle)` | `manual-turn-typed`, `auto-turn-draft` |
| Turn, a message queued | `⏵⏵ auto mode on (shift+tab to cycle) · esc to interrupt` (unchanged; the composer placeholder reads `Press up to edit queued messages`) | `auto-turn-queued` |
| Turn, one background shell | `⏵⏵ auto mode on · 1 shell · esc to interrupt · ↓ to manage` | `auto-turn-bg-1` |
| Idle, one background shell | `⏵⏵ auto mode on · 1 shell · ↓ to manage` | `auto-turn-bg-4` |
| Same, manual / accept edits | `⏸ manual mode on · 1 shell · ↓ to manage` / `⏵⏵ accept edits on · 1 shell · ↓ to manage` | `manual-bg`, `accept-bg` |
| Same, pill focused (Down) | `⏵⏵ accept edits on · 1 shell · enter to view tasks` (the pill inverse) | `accept-bg-focused` |
| Same, draft | `⏵⏵ accept edits on · 1 shell` | `accept-bg-typed` |
| Turn, a subagent running | `⏵⏵ auto mode on (shift+tab to cycle) · esc to interrupt · ↓ to manage`, the agent panel under it | `sub2-turn-1` |
| Waiting for a background agent | `⏵⏵ auto mode on (shift+tab to cycle) · ↓ to manage` | `sub2-turn-2` |
| Shell mode (`!`) | `! for shell mode` alone, colour 211 | `shell-mode` |
| Ctrl+C once | `Press Ctrl-C again to exit` alone, dim | `ctrl-c` |
| Dialog open (permission request, notice) | no composer and no footer; the dialog's own key row is last | `perm-dialog`, `dialog-automode` |
| Custom status line configured | the status line on its own row above; `⏸ manual mode on` without `? for shortcuts` | `statusline-default-idle`, `statusline-accept-idle-later` |

A fresh session also shows the agents hint `· ← for agents` at the end of
the row for its first seconds (first row of the table); the `bypass-idle`,
`bypass-cycle-*`, `noauto-*` and `statusline-default-idle` captures were
taken in that window and carry it.

Not reached live (the gateway model had no todo tool): the todo list's
`ctrl+t to hide tasks`. From the bundle (`KSt`): it follows
`esc to interrupt`.

### 1.5 Colours (L, `.ansi` captures)

- The mode indicator: the mode's colour (§1.2).
- The cycle hint, every separator and every hint: dim (grey 246 in the
  256-colour dark theme).
- The background-tasks pill: the `background` colour (44); inverse while it
  has the focus, with no padding.
- `! for shell mode`: `bashBorder` (211).

### 1.6 Narrow widths (B, L)

The row is the terminal width minus two columns on each side.

| Columns | Auto, idle | Auto, turn | Accept edits, one background shell |
|---|---|---|---|
| 60 | | `⏵⏵ auto mode on (shift+tab to cycle) · esc to interrupt` | |
| 59 | | `⏵⏵ auto mode on · esc to interrupt` | |
| 50 | | | `⏵⏵ accept edits on · 1 shell · ↓ to manage` |
| 45 | | | `⏵⏵ accept edits on · 1 shell · ↓ to mana…` |
| 40 | `⏵⏵ auto mode on (shift+tab to cycle)` | | `⏵⏵ accept edits on · 1 shell · ↓ to…` |
| 39 | `⏵⏵ auto mode on` | | |
| 36 | | `⏵⏵ auto mode on · esc to interr…` | `⏵⏵ accept edits on · 1 shell · …` |
| 30 | | `⏵⏵ auto mode on · esc to …` | `⏵⏵ accept edits on · 1 she` |
| 24 | | `⏵⏵ auto mode on · e…` | |

Every filled cell is a capture (`auto-idle-w40`, `auto-idle-w39`,
`auto-turn-w60` to `auto-turn-w24`, `accept-bg-w50` to `accept-bg-w30`);
an empty cell was not captured.

- The cycle hint goes first: `⏵⏵ auto mode on (shift+tab to cycle)` is 36
  cells and shows from 40 columns; during a turn ` · esc to interrupt…`
  adds 20 and it shows from 60.
- The mode and the pill never shrink. The hints are cut as one text: the
  first cells that fit, then `…`.
- With no room for a hint the fixed parts are clipped at the edge, without
  an ellipsis.

## 2. sxh before

Live, same gateway (`captures/footer-parity/sxh-before/`):

| State | Claude Code | sxh before |
|---|---|---|
| Idle, default | `⏸ manual mode on · ? for shortcuts` | `? for shortcuts` |
| Idle, bypass | `⏵⏵ bypass permissions on (shift+tab to cycle)` | `⏵⏵ auto on · ? for shortcuts` |
| Turn, bypass (the owner's report) | `… (shift+tab to cycle) · esc to interrupt` | `⏵⏵ auto on · esc to interrupt` |
| Turn, default | `⏸ manual mode on · esc to interrupt` | `esc to interrupt` |
| Turn, draft | mode and cycle hint only | `⏵⏵ auto on · esc to interrupt` |
| Draft, background shell | `<mode> · 1 shell` | `<mode> · 1 shell · ↓ to manage` |
| Shell mode | `! for shell mode` alone | `! for shell mode`, then the mode and the hints |
| `? for shortcuts` beside the agents hint | `? for shortcuts · ← for agents` | `← for agents · ? for shortcuts` |
| Don't ask | `⏵⏵ don't ask on`, error colour | `⏸ don't ask on`, grey |
| Narrow | cycle hint by the fit rule; hints cut with `…`; margins on both sides | detail dropped when the whole row did not fit, then whole hints dropped from the end; no right margin |
| Custom status line | no `? for shortcuts` | `? for shortcuts` kept |

Already the same: the words and colours of accept edits and plan, the dim
hints and separators, the pill right after the mode with `↓ to manage`
last, `Press Ctrl-C again to exit` replacing the footer, a modal pane
replacing composer and footer.

## 3. sxh now

`internal/tui/statusline` lays the row out as `XEe` does.

- **Mode** (`segments.go`, `modeSegment`): every mode shows; the default
  one reads `⏸ manual mode on`. It is hidden only when the daemon reports
  no permission modes (a session without `permission_mode` on a daemon
  without the `permission_modes` feature). `dontAsk` uses `⏵⏵` and the
  error colour; `auto` reads `⏵⏵ auto mode on` in the warning yellow
  (220) and `bypassPermissions` reads `⏵⏵ bypass permissions on` in the
  error colour (211), Claude Code's words (owner decision 2026-12-07;
  `permission-modes.md`).
- **Cycle hint**: after every mode but the default one, bypass included,
  when the cycle key is bound and the session can be configured. Dropped
  beside the background-tasks pill, and when `<mode> on (<key> to cycle)`
  plus ` · esc to interrupt…` (while that hint shows) does not fit
  (`statusline.go`, `parts`, `layoutLeft`).
- **Hints** (`statusline.go`, `HintPriority`): hidden while the composer
  holds a draft, unless a footer pill has the focus. Order:
  `esc to interrupt`, `ctrl+t to hide tasks`, `? for shortcuts`, the agents
  hint, `↓ to manage`.
- **`? for shortcuts`** (`Segment.Fallback`): only with the default mode,
  no other key hint before it, no pill, no custom status line.
- **Shell mode** (`Segment.Exclusive`): `! for shell mode` alone.
- **Narrow** (`layoutLeft`, `cut`): two-column margins on both sides; the
  state segments (mode, pending approvals, pill) whole; hints cut with
  `…`; clip at the edge when no hint fits.

After the change (120 columns unless given). The captures in
`captures/footer-parity/sxh-after/` were taken on 2026-12-05, when sxh had
no auto mode and its bypass mode read `⏵⏵ auto on`; since 2026-12-07 sxh
has the auto mode and both labels are Claude Code's
(`permission-modes.md`, `captures/permission-modes/sxh/`), so the rows
below read as the tests and the live script now show them:

| State | sxh now |
|---|---|
| Idle, default | `⏸ manual mode on · ? for shortcuts` |
| Idle, accept edits / plan | `⏵⏵ accept edits on (shift+tab to cycle)` / `⏸ plan mode on (shift+tab to cycle)` |
| Idle, auto (the start mode) | `⏵⏵ auto mode on (shift+tab to cycle)` |
| Idle, bypass | `⏵⏵ bypass permissions on (shift+tab to cycle)` |
| Turn, auto | `⏵⏵ auto mode on (shift+tab to cycle) · esc to interrupt` |
| Turn, auto, 59 columns and narrower | `⏵⏵ auto mode on · esc to interrupt` |
| Turn, bypass | `⏵⏵ bypass permissions on (shift+tab to cycle) · esc to interrupt` |
| Turn, draft | `⏵⏵ auto mode on (shift+tab to cycle)` |
| Turn, a message queued | `⏵⏵ auto mode on (shift+tab to cycle) · esc to interrupt` |
| Turn, one background shell | `⏵⏵ auto mode on · 1 shell · esc to interrupt · ↓ to manage` |
| Idle, one background shell | `⏵⏵ auto mode on · 1 shell · ↓ to manage` |
| Same, draft | `⏵⏵ auto mode on · 1 shell` |
| Same, pill focused | `⏵⏵ auto mode on ·  1 shell  · enter to view tasks` |
| Shell mode | `! for shell mode` |

Colours match the Claude Code captures: 246 manual, 147 accept edits, 73
plan, 220 auto, 211 bypass, don't ask and shell mode, 246 for the cycle
hint, separators and hints.

## 4. Differences left

Deliberate (owner decisions, kept):

- The bypass label (`⏵⏵ auto on`, owner decision 2026-12-05) and the
  missing auto mode (plan D5) are no longer differences: the owner
  reversed both on 2026-12-07 ("match Claude Code word for word"). See
  `permission-modes.md`.
- **Right status on the footer row**: `ctx N%` and the custom status line
  show on the right of the footer (plan A2); Claude Code gives the status
  line its own row above the footer.
- **Warning row** under the footer (`tmux focus-events off · …`,
  connection state): sxh's own (LAUNCH-18, CFG-09).
- **Pending approvals** (`● 1 request waiting · /approvals`, PERM-19):
  sxh's own state segment, after the mode.

Open points:

- **Start mode**: closed on 2026-12-07. An interactive sxh session
  starts in `auto`, as Claude Code's (`permission-modes.md` §3).
- **Background-tasks pill** (`internal/tui/hub/footer.go`, not touched
  here, the hub is being reworked on another branch): Claude Code draws
  the pill in its `background` colour (cyan 44) and, focused, inverse
  without padding; sxh draws it dim and, focused, inverse in the suggestion
  colour with one space of padding on each side.
- **Running subagents** (same file): sxh shows its own pill
  `← N agents · ↓ to manage`; Claude Code shows only `↓ to manage` and the
  agent panel (`← N agents` there counts other sessions waiting for input).
- **`/tasks to see subagents`**: a Claude Code hint in some subagent
  states (B); not in sxh.
- **Vim mode**: Claude Code prefixes the footer with `-- INSERT --` and
  hides the key hints while it shows (B); sxh shows the vim mode on the
  composer's top rule (COMP-27). Not examined live.
- **Clipped separator**: when the hints have no room at all, Claude Code
  can leave a dangling ` ·` at the edge; sxh ends on the last state
  segment. Below sxh's 40-column minimum in practice.

## 5. Tests

- `internal/tui/statusline`: `TestFooterMatchesClaudeCodeStates` (every
  state of §1.4), `TestFooterNarrowAsClaudeCode` (the widths of §1.6 and
  every width from 20 to 140), `TestFooterModeColours`,
  `TestFooterModeNeedsDaemonSupport`, `TestFooterRightStatusBesideMode`,
  and the updated `TestFooterIdleAndBusy`, `TestFooterModeOnlyFromDaemon`,
  `TestFooterBypassReadsAutoOn`, `TestRegisterSegmentSeam`,
  `TestFooterRightOverride`.
- `internal/tui/app` (the real segments, the hub package's pill
  included): `TestFooterStatesAsClaudeCode`,
  `TestFooterNarrowWidthsAsClaudeCode`, `TestFooterFocusValueName`,
  `TestFooterParityGoldens` (goldens `footer-default-idle`,
  `footer-auto-turn`, `footer-auto-turn-draft`, `footer-bypass-turn`,
  `footer-accept-shell-turn` at 120x40, 80x24, 60x20 and 40x12), and the
  updated `TestModeCycleWaitsForDaemon`, `TestModeCycleBypassAndRefusal`,
  `TestLiveModesTodosQuestion`, `TestTUI5FooterShellsPillMidTurn`.
  Regenerated goldens: `running_*` (a draft during a turn: no hint),
  `statusline-*` (no `? for shortcuts` beside a custom status line),
  `tui3_*` and `tui5_*` screens with a mode, todos or agents (hint order,
  cycle hint, `…`).
- Live (tmux, gpt-6-luna): the states of §3.
- The live scripts that start sxh with `--dangerously-skip-permissions`
  (`scripts/e2e-goal-parity.sh`, `e2e-midturn-queue.sh`,
  `e2e-session-sockets.sh`, `e2e-skill-invocation.sh`) now wait for
  a mode indicator or `for shortcuts` at start
  (`mode on|permissions on|edits on|for shortcuts`): the bypass footer no
  longer carries `? for shortcuts`.
