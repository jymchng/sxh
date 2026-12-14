# /config: sxh against Claude Code 2.1.346 (OWN-060)

Owner request (OWN-060, 2026-12-14): "I think /config of sxh deviates from
claude code. fix it." Claude Code 2.1.346 was walked live on 2026-12-14
([captures/cc-2.1.346/config/](captures/cc-2.1.346/config/NOTES.md)) and
sxh the same way, with the e2e harness (`TestConfig346Capture`,
`SXH_CONFIG_CAPTURE=1`; before the fix and after). This page is the row by
row and action by action diff, with what was fixed.

Status: **fixed** (changed in this round), **matching** (already the
same), **decision** (a recorded owner decision or sxh-only reason, kept),
**n.a.** (the feature does not exist in sxh).

## Rows

| # | Claude Code 2.1.346 row (value here) | sxh before | Status |
|---|---|---|---|
| 1 | Auto-compact (on) | same | matching |
| 2 | Auto-compact window (`auto (400k tokens) ›`) | `auto ›` once set to auto; picker option `auto` | fixed: `auto (400k tokens)` in the row (set or not) and in the picker |
| 3 | Idle compaction | same | matching |
| 4 | Continue automatically at usage limit | absent | decision (account row) |
| 5 | Switch models when a message is flagged | absent | decision (account row) |
| 6-8 | Show tips, Reduce motion, Thinking mode (+ dim note for Opus 5.5) | same | matching |
| 9 | Prompt suggestions (shown behind the server flag `tengu_chomp_inflection`) | shown when `CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION` is set or the key is written | decision (no server flags; knowledge 14 "hidden unless set") |
| 10-14 | Session recap, Rewind code, Dynamic workflows, Ultracode keyword trigger, Dynamic workflow size | same | matching |
| 15 | Artifacts | shown when the daemon serves pages | matching (feature gate) |
| 16-34 | Verbose output … Editor mode, Question auto-continue timeout | same labels, values, kinds, files | matching |
| 31 | Local notifications (`Auto`) | `Disabled` | decision (D14) |
| 35-38 | Show last response in external editor, Show PR status footer, Model, Auto-connect to IDE | same | matching |
| 39 | Claude in Chrome enabled by default | absent | decision (no Chrome) |
| 40 | Dialog expiry | same | matching |
| 41 | `Messaging  2 settings ›` = Messages from your other sessions + Always deliver in this session | Always deliver in this session a top-level row before Dialog expiry (id `alwaysDeliver`); the group held Messages + Delivery notices (shown only when written), so the list showed `Messages from your other sessions` alone | fixed: Always deliver (id `alwaysDeliverInSession`) is in the Messaging group, after Messages from your other sessions. Kept: it stays listed once that row is set (Claude Code drops it), because unset delivers every message in sxh (D13) and the row only acts with `hold`: **owner question** |
| 42 | Use custom API key: `<key tail>` | absent | n.a. (no custom-key approval: providers name their key, differences-from-cc.md §1) |
| 43 | Project instructions · cc-plugin-agents-md | same | matching |
| - | (none) | Push rows, Teammate mode, Auto-install IDE extension, Delivery notices: hidden unless their feature is in use | matching (Claude Code hides them the same way) |
| - | (none) | the five `sxhTui` rows (Motion, Spinner verbs, Mouse, Terminal title, Footer status) after Claude Code's rows | decision (§4b) |
| - | (none) | Plans for review (2.1.346's /plan sidebar setting, OWN-044) after the sxhTui rows | matching (Claude Code did not list it here: its feature is off) |

## Layout and colours

| Item | Claude Code 2.1.346 | sxh before | Status |
|---|---|---|---|
| Name field | longest name listed + 2, at most the width rule (44 at 120 columns with the plugin row, 39 for a search listing "Show last response in external editor", 35 in the Messaging group) | fixed field of modal-34 (34..44) | fixed |
| Values | text colour; selected `❯`, name, value in 153; `›`, `‹ ›` 246 | same | matching |
| Narrow layout (stacked below 54 columns, wrapped names) | as captures config-narrow | same | matching |
| Scrolling (`↑ N more`, `↓ N more`, wrap from last to first) | as captured | same | matching |
| Search miss | `No settings match "acw"`, dim, 2-cell margin, straight quotes | `No settings match “acw”`, 4-cell margin | fixed |
| Output style picker descriptions | dim (246) | text colour | fixed |
| Language input | title, blank, description (text colour), `> ` dim, placeholder faint, footnote right under it | description dim before a blank row, `>` in 153, placeholder dim, blank row before the footnote | fixed |
| Switch to stable channel | two paragraphs in the text colour, `❯ 1. …` / `2. …` with dim numbers, no check mark, `enter to confirm · esc to cancel` | one dim paragraph, `✔` list, `↑/↓ to navigate · enter to select · esc to go back` | fixed |
| Auto-compact window note | `Auto-compact is off, so the window has no effect. ` before `Applies to …` while auto-compact is off | missing | fixed |
| Search line cursor | the terminal cursor | sxh draws its own (reverse cell) | matching (sxh draws every cursor) |

## Keys

| Key | Claude Code 2.1.346 | sxh before | Status |
|---|---|---|---|
| Esc on the empty search line | to the list | closed the dialog | fixed |
| Esc on a search with text | clears it | same | matching |
| Esc in the list / in a group / in a submenu | closes / back to the list / back | same | matching |
| Tab, Shift+Tab in the search line or the list | nothing | switched tabs | fixed |
| Tab on the tab row | switches tabs | same | matching |
| Space, Enter on a boolean | toggles | same | matching |
| Space, Enter, →, ← on an enum | step forward (← back) | same | matching |
| Enter on a submenu row; Enter in it | opens; sets the value picked, also the value in use (recorded) | the value in use was not sent (no record line) | fixed |
| Typing | goes to the search line | same | matching |

## Search

| Item | Claude Code 2.1.346 | sxh before | Status |
|---|---|---|---|
| What matches | id, name, search text, option values, start of the group name | every word of the query in the name | fixed |
| Order | names starting with the query first (consent-gated rows and plugin options excepted), then the rest, each in list order | list order | fixed |
| Groups | rows shown in place | same | matching |

## Record and files

| Item | Claude Code 2.1.346 | sxh before | Status |
|---|---|---|---|
| Line per row | `Set <name> to **<value>**` (value bold) | value plain | fixed (also Theme, Model and mod rows) |
| Model line | `Set model to **<model>**`, first | in change order, plain | fixed |
| Auto-compact window | `Auto-compact window for <model> set to 500k tokens`, last; `… unchanged` when the value in use is picked | `Set Auto-compact window to 500k tokens` in change order | fixed |
| Order | first-change order, final value, changed-back rows kept | same | matching |
| Closing without changes | nothing kept (fullscreen) | same | matching |
| `/config key=value` | plain `Set <name> to <value>` | same | matching |
| Files | user / global / local as listed in the capture notes | same (internal/tui/prefs) | matching |

## Owner question

- **Always deliver in this session with Messages from your other sessions
  set.** Claude Code 2.1.346 lists the row only while that setting is
  default. In sxh an unset setting delivers every message (D13), so the
  row only does something with `hold`. Options: (a) keep it listed
  whatever the setting (current); (b) Claude Code's rule (the row is then
  listed only where it has no effect in sxh); (c) list it only with
  `hold`.

## Not probed live

- A row locked by managed settings (Claude Code reads
  `/etc/claude-code/managed-settings.json`, not writable here): sxh keeps
  its `set in <source> settings` suffix.

## Tests

internal/tui/dialogs/config: `TestSearchAsClaudeCode346`,
`TestEscAndTabAsClaudeCode346`, `TestSubmenusAsClaudeCode346`, the updated
`TestSettingsNarrowWindows`, `TestSettingsChangeIntents`,
`TestSettingsFocusAndHintsAsClaudeCode`. internal/tui/app:
`TestConfig346MessagingGroup`, `TestConfig346Search`,
`TestConfig346EscAndTab`, `TestConfig346Record`, `TestConfig346Submenus`,
`TestConfigRowsAndKeysAsClaudeCode` (row order), `TestGoldenConfigSearch`
(regenerated). tests/tui: `TestConfig346Keys`.
