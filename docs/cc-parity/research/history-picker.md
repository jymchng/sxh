# Ctrl+R history picker (Claude Code 2.1.339)

Captured 2026-12-09 from the live `/root/.local/share/claude/versions/2.1.339`
in tmux (`tmux -S <socket>`), isolated: `env -i` with a private `HOME` and
`CLAUDE_CONFIG_DIR`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`,
`ANTHROPIC_BASE_URL` on the local gateway, `HTTPS_PROXY` on a dead local
port, a dummy API key, no login. `history.jsonl` held prompts of two
projects and three sessions (one multi-line, one ten lines long). The
screens, from the picker's top rule down, are
`internal/tui/dialogs/historypick/testdata/cc-*.txt` (120x40, 100x30,
99x30, 80x24, 60x20, 120x14, 120x10); `TestPickerMatchesClaudeCodeScreens`
compares sxh with them, ages masked. Code: bundle 2.1.337 `yxe` (picker),
`_Do` / `hxe` (searchable list), `LEo` (empty texts), class `eut`
(matcher), `kAd` → `readTimestamped` (scopes, dedup).

## Layout

```
────────────────────────────────────────────────────────── (─, default colour)
  Search prompts · everywhere              (bold; "· scope" suggestion colour)
    ↑ 2 more                                ╭──────────────────────────────╮
    1d ago   what does alpha/main.go do?    │ Reply with the word cherry   │
    5h ago   line one of a multi-line prompt│ only                         │
  ❯ 25s ago  Reply with the word cherry only╰──────────────────────────────╯
  ⌕ Filter history…                        (⌕ suggestion; F reverse; rest dim)

  ↑/↓ to navigate · ctrl+s to change scope · Enter to use · Esc to cancel
```

- List: 8 rows at most (`h - chrome - 3` on short screens, never under 2),
  newest prompt at the bottom and focused (`❯`, prompt text in the
  suggestion colour), age column 8 cells, dim (`25s ago`, `40m ago`,
  `5h ago`, `1d ago`, `2w`, `3mo`, `1y`), then the first line of the
  prompt as typed, cut with `…` at `max(20, column - 9)`, where column is
  `(w-6)/2` from 100 columns, else `w-6`.
- When the list scrolls and has more than 2 rows, its top row is
  `↑ N more  ↓ M more` (dim, the parts that are not zero); a 2-row list
  shows `↑` / `↓` in the pointer column instead.
- Preview of the focused prompt: rounded dim box, blank lines dropped, at
  most 6 lines wrapped to `max(20, w - column - 12)` (wide) or
  `max(20, w - 10)`, then `… +N lines`. From 100 columns it is right of
  the list (2 columns apart, to 2 columns from the right edge, as tall as
  the list); below 100 it is under the list, full width, 8 rows when the
  screen has room, none when fewer than 4 rows are left.
- The pane keeps 3 transcript rows above it.
- Empty texts: `No prompts yet`, `No prompts match "<query cut at 40>"`,
  `Couldn't read prompt history`. Without prompts the hint line is
  `ctrl+s to change scope · Esc to cancel`. In vim mode the hints add
  `Esc i / for commands`. The hint line wraps at the pane width.

## Keys

- Opens on `everywhere`, the filter pre-filled with the draft.
- Typing filters: prompts containing the query (as typed or with pastes
  expanded) first, then the prompts holding its characters in order,
  each group newest first; any change puts the focus back on the newest.
- ↑ / Ctrl+P / Ctrl+R (`historySearch:next`): older; ↓ / Ctrl+N: newer;
  PgUp/PgDn: a page. The wheel scrolls the list; a click uses the row.
- Ctrl+S (`historySearch:cycleScope`): everywhere → session → project →
  everywhere; the focus goes back to the newest.
- Enter or Tab: the prompt replaces the draft (collapsed pastes as
  placeholders), not sent. Esc or Ctrl+C: closes, the draft unchanged.
- Each prompt shows once (its newest use); `project` is this project's
  prompts, `session` this session's.
