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
  command, `/ag`), `sx-before.txt` (sxh v0.1.85, the same main cases,
  before the fix).
- The workspace path is scrubbed to a placeholder of the same length
  (`/home/sxh-user1/xxx…`). There are no keys, e-mail addresses or host
  names in these files.

## What Claude Code 2.1.341 does

1. **Trigger.** The whole input ends with `/<word>`, where the `/` is at
   the start of a line or after whitespace and `<word>` has no
   whitespace. The bundle's string table has the pattern
   `(?:^|\s)\/(\S*)$` (bundle-2.1.341.js, offset 73404991). The caret
   position does not matter: `x /us` with the caret at Home still shows
   the menu, and `x /us more` with the caret right after `/us` does not.
   `a/us` (no space before the `/`) and `x /us ` (a trailing space) show
   nothing.
2. **Also after a leading command.** `/goal finish the task /us` and
   `/goal /us` show the menu, exactly as plain text does
   (`please check /us`). A token on a later line (`line one⏎/us`) does
   too.
3. **Matches.** A case-insensitive prefix of a command or skill name
   (`/USa` → `/usage`; `/sim` → `/simplify`; `/co` → `/copy`, `/color`,
   `/config`, `/compact`, `/context`; `/c` → `/cd`, `/copy`, `/clear`,
   `/color`, …). Aliases are not matched (`x /qui` shows nothing, while
   a leading `/qui` offers `/exit (quit)`). A bare `/` shows nothing. A
   word that already is a full name (`x /usage`) shows nothing. No match
   shows nothing (no "No commands match" row). The order is the leading
   menu's order for the same prefix.
4. **No row selected.** The menu opens with no `❯` marker. Down selects
   the first row and Up the last.
5. **Keys.** With no row selected, Enter sends the prompt as typed
   (`fix it /us` was sent). Tab completes the first row, or the selected
   one, replacing the word and adding a space (`fix /us` → `fix /usage `,
   `/goal x /us` → `/goal x /usage `). Down then Enter completes the
   same way and does not send. Esc closes the menu; typing reopens it.
6. **No ghost text.** Nothing dim follows the caret: the input row reads
   `❯ please check /us` with the reverse-video caret cell after it
   (`capture-pane -e`: `❯ please check /us~[7m ~[0m`).

## What sxh v0.1.85 did (sx-before.txt)

| Case | Claude Code | sxh before |
|---|---|---|
| `/goal finish the task /us` | menu with `/usage` | no menu (sxh skipped every input that starts with `/`) |
| `please check /us` | menu, no row selected | menu with `❯ /usage` selected, and the dim ghost text `age` after the caret |
| `fix it /us` + Enter | the prompt is sent | completed to `fix it /usage ` (the preselected row), nothing sent |
| `x /us more`, caret after `/us` | no menu | menu (sxh used the word ending at the caret) |
| `x /us`, caret at Home | menu | no menu |
| `fix it /co`, `x /c`, `x /sim`, Tab, the second line | same rows | same rows, but the first row selected and ghost text shown |

The fix aligns sxh with every point in the Claude Code list above
(COMP-15 in `docs/tui/research/requirements.md`, knowledge fact in
`docs/cc-parity/knowledge/14-tui.md`).
