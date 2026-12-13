# Idle footer and the narrow footer: Claude Code 2.1.346 (14:327, 14:682)

Captured live on 2026-12-13 with tmux (`tmux -S`), under `env -i` with a
copy of the onboarded template home, the parity stub on 127.0.0.1 and
the dummy key. The working folder is shown as `/tmp/probe/ws`.

| File | What |
|---|---|
| narrow-40-start.txt, narrow-40-start.ansi | 40x24, right after the start: the effort notice `◐ medium · /effort` is on the notice row above the composer's upper rule, right-aligned. The footer has one row. |
| narrow-40-later.txt | The same session more than 10 s later: the notice is gone, nothing replaces it. |
| idle-100.txt | 100x30, idle for more than a minute: the footer is the mode row alone. |

## Facts

- **14:682.** At 40 columns the effort notice is drawn where it is drawn
  at every other width: on the notice row above the composer,
  right-aligned. The footer has no second row `◉ <level> · /effort`. The
  older observation (ux-research.md §12.1) does not hold for 2.1.346.
- **14:327.** An idle session writes one change after its start: the
  effort notice leaves after about 10 s. Watched for 60 s at 100
  columns, sampled every 0.4 s, nothing else changes in the footer or
  the notice row (no rotating hint). The "first change 17.7 s after
  start, next 10.0 s later" of animation-research.md #16 is the notice
  appearing once start-up ends and leaving 10 s later.
- sxh draws the same: `internal/tui/app/effort.go` (`effortNoticeFor`
  = 10 s, `effortText`), `internal/tui/statusline/notice.go`
  (`NoticeRows`).
