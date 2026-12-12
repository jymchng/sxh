# Mid-input "/" command menu: Claude Code 2.1.341 against sxh (COMP-15)

Owner report (2026-12-12, OWN-008): in Claude Code, a `/` command later in
the input (`/goal … /usage`) still opens the command picker; in sxh it
does not. Verified live, as follows.

## How the captures were made

- 2026-12-12, tmux on a private socket (`tmux -S`), 120x30. Claude Code
  2.1.341 (the npm linux-x64 binary) under `env -i` with HOME and
  CLAUDE_CONFIG_DIR set to a fresh copy of an onboarded parity home (trust
  accepted for the workspace), `ANTHROPIC_BASE_URL` pointing at the local
  parity stub on 127.0.0.1 (it answers "OK."), the parity dummy key,
  `HTTPS_PROXY=http://127.0.0.1:9`, never logged in. sxh v0.1.85 (the
  integration head) under `env -i` with a fresh HOME, a private
  `XDG_RUNTIME_DIR` (its own sxh-daemon), the same stub and key; the
  folder was trusted at the prompt.
- A script typed each input with `send-keys -l`, waited 1.5 s, and saved
  the last rows of `capture-pane -p` and the cursor column. Between cases
  it cleared the input with `C-e C-u` (so "ctrl+y to paste deleted text"
  appears in some rows; it is Claude Code's kill-ring hint, not part of
  the menu). Rows above the menu are earlier transcript and can be ignored.
- Files: `cc-probe.txt` (Claude Code, the main cases), `cc-probe2.txt`
  (Claude Code: exact name, case, alias, Tab and Up after a leading
  command, `/ag`), `cc-probe3.txt` (Claude Code, second session of
  2026-12-12: text typed away from the end, the caret moved before Tab
  and Enter, the bare `/` after a deletion, commands with argument
  values, `@` mentions, and the classic renderer), `sx-before.txt` (sxh
  v0.1.85, the same main cases, before the fix), `sx-after.txt` (sxh
  with the fix, the same cases and those of `cc-probe3.txt`).
- All the menu captures are of the **fullscreen renderer**
  (`CLAUDE_CODE_NO_FLICKER=1`), which sxh follows. The classic renderer
  differs: see "The classic renderer" below.
- The workspace path is scrubbed to a placeholder of the same length
  (`/home/sxh-user1/xxx…`). There are no keys, e-mail addresses or host
  names in these files.

## What Claude Code 2.1.341 does

1. **Trigger.** The menu is worked out **when the text changes**, from
   the word at the caret: the text before the caret ends with `/<word>`,
   where the `/` is at the start of a line or after whitespace and
   `<word>` has no whitespace (the bundle's string table has the pattern
   `(?:^|\s)\/(\S*)$`, bundle-2.1.341.js, offset 73404991), and the
   word runs on to the next whitespace after the caret. **Moving the
   caret does not work it out again**: the menu of the last edit stays.
   That is why `x /us` with the caret moved to Home still shows the
   menu, and `x /us more`, typed to its end, shows none with the caret
   moved back after `/us` (the first reading of these two cases, "the
   whole input ends with the word, wherever the caret is", was wrong:
   see `cc-probe3.txt`). Typed in the middle, `/us` before ` more`
   opens the menu, and Tab gives `x /usage more` with one space. A
   letter typed at Home (`yx /us`) closes it. A letter typed inside the
   word uses the whole word (`x /usa|g` lists `/usage`; `x /c|us` lists
   nothing). `a/us` (no space before the `/`) and `x /us ` (a trailing
   space) show nothing. The first token of the input is the leading
   menu's: `/us more` with the caret after `/us` shows nothing.
2. **Also after a leading command.** `/goal finish the task /us` and
   `/goal /us` show the menu, exactly as plain text does
   (`please check /us`). A token on a later line (`line one⏎/us`) does
   too.
3. **Matches.** A case-insensitive prefix of a command or skill name
   (`/USa` → `/usage`; `/sim` → `/simplify`; `/co` → `/copy`, `/color`,
   `/config`, `/compact`, `/context`; `/c` → `/cd`, `/copy`, `/clear`,
   `/color`, …). Aliases are not matched (`x /qui` shows nothing, while
   a leading `/qui` offers `/exit (quit)`). A bare `/` shows nothing. A
   word that already is a full name (`x /usage`) shows nothing, unless a
   longer name starts with it (`x /status` lists `/status` and
   `/statusline`). No match shows nothing (no "No commands match" row),
   and neither does a path (`x /tmp/us`, `x /us.x`, `x /us/`). The order
   is the leading menu's order for the same prefix.
   A bare `/` reached by deleting (`x /u`, Backspace) while the menu is
   open keeps it open with **every** command, in the leading menu's
   unfiltered order (`/add-dir`, `/autocompact`, `/background`, …), no
   row selected; reached with the menu closed (`x /zz`, Backspace
   twice) it shows nothing.
4. **No row selected.** The menu opens with no `❯` marker. Down selects
   the first row and Up the last.
5. **Keys.** With no row selected, Enter sends the prompt as typed
   (`fix it /us` was sent). Tab completes the first row, or the selected
   one, replacing the word and adding a space (`fix /us` → `fix /usage `,
   `/goal x /us` → `/goal x /usage `). Down then Enter completes the
   same way and does not send. Esc closes the menu; typing reopens it.
   Tab and Enter complete only while the caret is in the word, after
   its `/`: with the caret inside (`x /u|s`) Tab completes; with the
   caret before the `/` or at Home, Tab closes the menu and changes
   nothing, Down still marks the row, and Enter sends the prompt as
   typed.
6. **No ghost text.** Nothing dim follows the caret: the input row reads
   `❯ please check /us` with the reverse-video caret cell after it
   (`capture-pane -e`: `❯ please check /us~[7m ~[0m`).
7. **Commands with argument values, and `@`** (`cc-probe3.txt`). The
   command menu comes before a command's argument values: `/effort lo`
   lists `low`, and `/effort /us`, `/effort lo /us`, `/model /us`,
   `/mcp /us`, `/color /re` and `/effort /lo` (`/loop`, `/login`,
   `/logout`, not `low`) list commands; `/effort /` lists nothing.
   Three commands keep their own completions and never show the command
   menu in their arguments: `/add-dir /us` and `/cd /us` list `usr/`
   (first row marked), and `/add-dir /hel`, `/add-dir x /us`,
   `/cd x /us`, `/resume /us` and `/resume x /us` list nothing.
   `/goal @RE /us` lists `/usage`; `x /us @RE` lists the files. An `@RE`
   typed before a ` /us` lists the files (the edit's word); the caret
   moved onto `@RE` after `/us` was typed keeps `/usage`.

## The classic renderer

Without `CLAUDE_CODE_NO_FLICKER=1` (the classic renderer) Claude Code
2.1.341 shows **no menu** for a mid-input `/word`. It draws ghost text
after the caret instead: the rest of the first match, dim, and ` +N`
when N more names match (`please check /us` + dim `age`; `x /status` +
dim `line +1`; `x /c` + dim `d +8`; `capture-pane -e`:
`❯ please check /us~[7ma~[0;2mge~[0m`, the first ghost letter in the
caret cell). A full name with no longer one (`x /usage`) has no ghost
text. This is the "ghost text" of the old COMP-15 wording. sxh draws
the fullscreen renderer's command menu (design decision of the "/"
overlay, `internal/tui/composer/slashview.go`), so it shows the menu
and no ghost text.

## What sxh v0.1.85 did (sx-before.txt)

| Case | Claude Code | sxh before |
|---|---|---|
| `/goal finish the task /us` | menu with `/usage` | no menu (sxh skipped every input that starts with `/`) |
| `please check /us` | menu, no row selected | menu with `❯ /usage` selected, and the dim ghost text `age` after the caret |
| `fix it /us` + Enter | the prompt is sent | completed to `fix it /usage ` (the preselected row), nothing sent |
| `x /us more`, caret moved after `/us` | no menu | menu (sxh worked the menu out again at every caret move) |
| `x /us`, caret moved to Home | menu | no menu |
| `fix it /co`, `x /c`, `x /sim`, Tab, the second line | same rows | same rows, but the first row selected and ghost text shown |

The fix aligns sxh with every point in the Claude Code list above
(COMP-15 in `docs/tui/research/requirements.md`, knowledge fact in
`docs/cc-parity/knowledge/14-tui.md`).

## sxh after the fix (sx-after.txt)

Captured on 2026-12-12 from the fix branch (`worktree-agent-midslash`),
the same way as `sx-before.txt` (a fresh HOME, a private
`XDG_RUNTIME_DIR`, the parity stub, tmux on a private socket, 120x30),
with the cases of `cc-probe.txt`, `cc-probe2.txt` and `cc-probe3.txt`.
Every case shows Claude Code's menu or none, marker, input text and
cursor column; the rows differ only where sxh has commands of its own
(`/approvals`, `/unqueue`, `/remember`) or lacks Claude Code's
(`/login`, `/logout`). No path appears in the file. Code: `midAt`, `noteMid`, `midToken` and `midAtCaret` in
`internal/tui/composer/menu.go`; `ArgList.Own` for `/add-dir`, `/cd`
and `/resume` (`internal/tui/app/cmd_arg_complete.go`). Tests:
`internal/tui/composer/midslash_test.go`, `TestMidInputSlashMenu` in
`tests/tui/midslash_test.go`.
