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
- **Default-mode wording**: this Claude Code build has auto mode, so its
  default reads `⏸ manual mode on`; sxh has no auto mode and shows nothing
  for the default, as Claude Code does without auto mode.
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
