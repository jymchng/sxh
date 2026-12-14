# /config: Claude Code 2.1.346, live (OWN-060)

Captured on 2026-12-14 with Claude Code 2.1.346 (linux-x64 binary) in tmux
on a private socket (`tmux -S`), at 120x40 and 60x24, under `env -i` with
HOME and CLAUDE_CONFIG_DIR set to a copy of the onboarded parity home, a
scratch git workspace trusted, `ANTHROPIC_BASE_URL` pointing at the local
parity stub and the dummy key. `*.txt` is `capture-pane -p`, `*.ansi` is
`capture-pane -e -p`. Fullscreen (the default renderer). The home path is
replaced by a placeholder of the same length. The diff with sxh is
[config-2.1.346.md](../../../config-2.1.346.md).

## Files

- `01-open-120x40`: the opening screen (search line focused).
- `02-list-first`, `03-list-down31`, `04-list-end`: the list after ↓, after
  31 more ↓ (`↑ 4 more`, the cursor on the last row shown), after 45 ↓
  (the list wraps to the first row).
- `05-bool-enter`, `06-bool-space`: Space on Auto-compact (selected name and
  value in colour 153).
- `07-acwindow-sub`, `08-acwindow-set`: the Auto-compact window picker and
  the row after picking 500k.
- `09-timeformat-sub`, `10-autoupdate-sub`, `11-theme-sub`, `11b-theme-back`,
  `12-outputstyle-sub`, `13-language-sub`, `13b-language-typed`,
  `14-model-sub`, `15-messaging-group`, `16-crosssession-sub`,
  `17-alwaysdeliver-sub`, `18-group-after`: the submenus and sub-dialogs.
- `19-search-proj`, `20-search-nomatch`, `21-search-editor`, `23-search-auto`:
  searches.
- `22-close-record`, `27-dismiss`: the record left in the transcript.
- `24-esc-clears`, `25-tab`, `26-esc-empty`: Esc and Tab in the search line.
- `30-open-60x24`: the narrow layout.

## Facts

- Rows, in order (this home, Opus 5.5, the AGENTS.md plugin on): Auto-compact,
  Auto-compact window, Idle compaction, Continue automatically at usage
  limit, Switch models when a message is flagged, Show tips, Reduce motion,
  Thinking mode (dim note `Thinking can't be turned off for Opus 5.5`),
  Prompt suggestions, Session recap, Rewind code (checkpoints), Dynamic
  workflows, Ultracode keyword trigger, Dynamic workflow size, Artifacts,
  Verbose output, Terminal progress bar, Show turn duration, Time format,
  Default permission mode, Worktree base ref, Use auto mode during plan,
  Respect .gitignore in file picker, Skip the /copy picker, Copy on select,
  Auto-scroll, Open agents view by default, ← opens agents, Auto-update
  channel, Theme, Local notifications, Output style, Language, Editor mode,
  Question auto-continue timeout, Show last response in external editor,
  Show PR status footer, Model, Auto-connect to IDE (external terminal),
  Claude in Chrome enabled by default, Dialog expiry, Messaging (2
  settings), Use custom API key: `<last 20 characters of the key>`, Project
  instructions · cc-plugin-agents-md. 45 rows.
- Values are in the text colour; the selected row's `❯`, name and value in
  153; `›` after a submenu value and `‹ ›` around a selected enum in 246.
- Name field: the longest name listed plus 2 cells, at most the width rule of
  the narrow captures (44 at 120 columns with the plugin row; 39 for the
  search "editor"; 35 in the Messaging group).
- Keys: ↑/↓ move (↓ wraps from the last row to the first; ↑ on the first row
  goes to the search line, ↑ again to the tab row). Space and Enter toggle a
  boolean; Space, Enter and → step an enum forward, ← back. Enter opens a
  submenu. Tab does nothing in the search line or the list; on the tab row it
  switches tabs. Esc: in the search line with text, clears it; on the empty
  search line, goes to the list (`esc to go back`); in the list, closes.
- Search: a row matches when the query (lower-cased) is in its id, name,
  search text (`autocompact context size` for Auto-compact window) or one of
  its option values (`vim` finds Editor mode, `auto` finds Time format and
  Local notifications), or starts its group (`messag`). Names starting with
  the query come first (`auto`: Auto-compact, Auto-compact window,
  Auto-scroll, Auto-update channel, Auto-connect to IDE, then Continue
  automatically …, Switch models …, Time format, Default permission mode,
  Use auto mode during plan, Local notifications, Question auto-continue
  timeout, Project instructions). A miss: `No settings match "acw"`, dim, at
  the list margin (2 cells).
- Submenus: a bold title, a dim description, `❯ ✔ value` (check 114, the
  selected value 153), `↑/↓ to navigate · enter to select · esc to go back`.
  Output style: the descriptions dim. Auto-compact window: the auto option is
  `auto (400k tokens)`, like the row. Language: title, blank, the
  description in the text colour, `> ` dim with the placeholder faint, the
  footnote dim right under it, `enter to save · esc to go back`. Auto-update
  channel (on latest): `Switch to stable channel`, two paragraphs in the
  text colour (`The stable channel may be older than the version you're
  running (2.1.346).`, `Which version do you want?`), `❯ 1. Use the stable
  version, even if older` / `2. Stay on 2.1.346 until stable catches up`
  (numbers dim, no check mark), `enter to confirm · esc to cancel`. Theme and
  Model open the /theme and /model dialogs.
- Picking the value in use in a submenu still counts: `Set Time format to
  24-hour` is recorded.
- Messaging: `Messaging  2 settings ›` after Dialog expiry; Enter shows the
  bold heading `Messaging`, `Messages from your other sessions` and `Always
  deliver in this session`; once Messages from your other sessions is set to
  anything but default, Always deliver in this session is no longer listed.
- Record: closing after changes adds `❯ /config` with one line per row
  changed, in the order first changed, the value bold (`Set Verbose output
  to **on**`); a row changed and changed back is listed with its final
  value; the Auto-compact window line comes last, worded `Auto-compact
  window for Opus 5.5 set to 500k tokens`. Closing without changes leaves
  nothing in the transcript (fullscreen).
- Files written: the user settings for autoCompactEnabled,
  modelSettings.<model>.autoCompactWindow, idleCompaction,
  autoContinueAtUsageLimit, spinnerTipsEnabled, prefersReducedMotion,
  promptSuggestionEnabled, awaySummaryEnabled, fileCheckpointingEnabled,
  enableWorkflows, workflowKeywordTriggerEnabled, enableArtifact, verbose,
  terminalProgressBarEnabled, showTurnDuration, timeFormat,
  permissions.defaultMode, worktree.baseRef, useAutoModeDuringPlan,
  autoScrollEnabled, theme, preferredNotifChannel, language, editorMode,
  askUserQuestionTimeout, dialogExpiry (removed at default),
  crossSessionInbound (removed at default); the global state file for
  workflowSizeGuideline, respectGitignore, copyFullResponse, copyOnSelect,
  defaultToAgentsView, leftArrowOpensAgents, externalEditorContext,
  prStatusFooterEnabled, autoConnectIde, claudeInChromeDefaultEnabled,
  customApiKeyResponses; the local settings for outputStyle (`"Concise"`).
- Bundle (2.1.337 code, 2.1.346 strings): the search filter and the
  label-prefix order; `Set ${label} to ${bold(value)}`; the model line first
  and the Auto-compact window lines (`… set to …`, `… unchanged`) last; the
  Always deliver row's id is `alwaysDeliverInSession` (2.1.346 strings);
  Prompt suggestions is listed behind the server flag
  `tengu_chomp_inflection`.

## sxh

`sxh-after/` is sxh after the OWN-060 fix, walked by
`TestConfig346Capture` (tests/tui, `SXH_CONFIG_CAPTURE=1`) at 120x40 with
the harness daemon (its managed settings lock three rows: `set in system
settings`). The run before the fix showed the differences listed in
[config-2.1.346.md](../../../config-2.1.346.md) (Esc on the empty search
line closed the dialog, a search matched names only, …).
