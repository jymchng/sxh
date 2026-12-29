# Slash commands: Claude Code 2.1.337 vs sxh

Audit of every slash command (owner request, 2026-12-08: "their
description and all aspects of it must align"). Work in progress: the
per-command tables are filled as the research groups report.

Note (2026-12-24): every section below is a dated record of one round
(2.1.337 on 2026-12-08, 2.1.339 on 2026-12-09, 2.1.341 on 2026-12-11,
2.1.352/353 on 2026-12-21). "sxh:" and "sxh before" lines describe sxh
before that round's fix, so the files and line numbers they cite
(`cmd_vim.go`, `cmd_init.go`, `cmd_loop.go:49-53`, …) may be gone; the
"Fixed:" and "Now" lines give the state after it. Later changes are in
the diff-2.1.*.md studies and [knowledge/14-tui.md](knowledge/14-tui.md);
the code is the truth (`internal/tui/commands`,
`internal/tui/app/cmd_*.go`). Statements that later work made wrong
carry a "2026-12-24" correction where they stand.

Sources: the 2.1.337 bundle (command table `nfd()`, command objects,
typeahead `JG`/`RRe`, matcher `e1r`/`K`/`D`, list `Qkt`/`Fe`), and a live
capture of Claude Code 2.1.337 in tmux (isolated `CLAUDE_CONFIG_DIR`,
gateway model `gpt-6-luna`, third-party shape, fullscreen renderer, 120×50).

## 1. The "/" menu (fullscreen renderer)

| Aspect | Claude Code 2.1.337 | sxh before | Fix |
|---|---|---|---|
| Placement | overlay right above the composer (`position:absolute, bottom:100%`), `paddingTop:1`, `paddingX:2`; footer stays | below the footer, replacing it | overlay above the composer (`composer/slashview.go`, `app/view.go`) |
| Rows | at most 5 (`Xt=5`), no `↓ N more` | half the height, `↓ N more` | 5 rows, window keeps up to 2 rows above the selection |
| Name column | longest visible command name + 6 (`Eo`), over all commands, capped at 40% of the width (+2) | 30% of the width, 18..35 | same as Claude Code |
| Descriptions | every row may wrap once at a word; second line under the description column, cut with `…` | only the selected row wraps | same as Claude Code |
| Colours | selected row colour `suggestion`, others dim; query letters bold (fuzzy in the name, contiguous in the description) | selected suggestion, others plain | same as Claude Code |
| Order, nothing typed | local commands by name, then user, project, managed prompt commands, then other prompt commands (bundled skills, `/init`, `/statusline`, plugin, MCP), each by name | all by name | `composer/cmdmatch.go` `unfilteredOrder` |
| Order, query | bitap index (threshold 0.3; name ×3, display name ×2, name parts ×2, aliases ×2), description words; rank exact name, exact alias, shortest name the query starts, shortest alias, score bucket, description hits; ties in the command table order | prefix, substring, subsequence, each alphabetical | ported (`rankSlash`, `bitap`), table order `commands/order.go` |
| Alias match | row `/exit (quit)`, completes `/quit ` | `/exit`, completes `/exit ` | same as Claude Code |
| Selection | none selected when the query does not start the top row's name, an alias or a tail of its parts | first row always selected | same as Claude Code |
| Disabled commands | not listed | listed dimmed with the reason | not listed (still explained when typed) |
| No match | `No commands match "/x"` | same text, below the footer | in the overlay |

## 2. Descriptions, hints and aliases

Applied in commit 26b0d316: every built-in command's description,
argument hint and aliases are Claude Code 2.1.337's (third-party shape,
captured live). Substitutions: "Claude" (the assistant) → "the model"
(`/btw`, `/goal`), "Claude sessions" → "sxh sessions" (`/list-agents`),
"Claude Code plugins" → "sxh plugins" (`/plugin`), CLAUDE.md → AGENTS.md
for `/init` (sxh writes AGENTS.md). Dynamic: `/model` reads
`Switch model (currently <model>)`, `/effort`'s hint lists the model's
levels `[low|…|auto]`.

## 3. Behaviour, group 3 (research findings, bundle evidence)

#### /list-agents (/peers)
CC: a `local` command that returns text, kept as a user record. Code: `_na(...)`, chunk-sws44mk3.
- The text starts with `This session: <name [ref]> (the name other sessions use to message it)`, then a blank line.
- Then up to three sections, each with a count. Rows are joined with two spaces either side of `·`:
  - `Subagents (N):` rows look like `  [status]  ·  name  ·  agentType  ·  started 5m ago`.
  - `Teammates (N):`
  - `Other Claude sessions (N):` rows look like `  [status]  ·  name  ·  cwd  ·  started X ago`. Missing values show as `(unknown directory)` or `(unnamed session)`.
- When nothing is listed: `No subagents, teammates or other Claude sessions.`. With a self line it is `<self>\n\nNo subagents, teammates or other Claude sessions — no other session is running on this machine right now; peer messaging itself is available.`
- Failure notes, for example `(the session list on this machine could not be read just now — … try /list-agents again shortly)`.
sxh: `cmd_loop.go:49-53` opens a pane (`dialogs/peers.go:163`) titled "Sessions you can message", with groups Parent / Subagents / Same tree / Other sessions and the hint "Esc to close". Nothing is recorded.
Differences to fix:
1. Replace the pane with a text output kept as a user record, in exactly the format above (self line, section headers with counts, row format, empty-list texts).

Fixed: 1ab28254 (worktree-agent-cmd-a). The listing is a user record in this format; "Claude" reads "sxh" ("Other sxh sessions (N):", "No subagents, teammates or other sxh sessions…"). Subagents are the session's children, every other session (parent, tree, rest of the daemon) is under "Other sxh sessions"; sxh has no teams, so no "Teammates" section. `session.peers` gained `created_at` and `subagent_type` (feature `peers_started`) for `started 5m ago` and the agent type.

Since 2026-12-24 (OWN-118) the `Teammates (N):` section exists; "sxh has no teams" above was true when it was written ([protocol/agents.md §7](../protocol/agents.md)). Claude Code 2.1.337 `Pe` prints the section between Subagents and the other sessions; a row is `  [<idle | task status | backend>]  ·  <name or (unnamed)>  ·  <agentType, if any>  ·  started|joined <age> ago`, at most 100 rows, then `  (… N more not shown)` (`q2s`); the caller is left out, and team members are not under Subagents. sxh: matching for teammates the daemon runs (`session.peers` `teammate`/`teammate_name`, feature `peers_teammate`; internal/tui/dialogs/peers.go ListAgentsText; `TestListAgentsTextTeammates`, `TestSessionPeersMarksTeammates`). The ListAgents tool (`ye`) prints `  <name>  ·  <type>  ·  <status>  ·  started <age> ago` (internal/application/listagents.go; `TestListAgentsTeammates`). Since 2026-12-25 (OWN-120) a teammate's own listing ends the section with its lead as the team file's row, `  [roster]  ·  team-lead  ·  team-lead  ·  joined 5m ago` (`Q`: team file members outside `teamContext.teammates`, backend `roster`, `since: joinedAt`; ListAgents: `  team-lead  ·  team-lead  ·  roster  ·  joined 5m ago`), and no longer under the other sessions (`session.peers` `team_lead`, `joined_at`, feature `peers_team_lead`).

#### /mcp
CC (`xu`, module ~64210313):
- No arguments, or arguments it does not recognise: opens the panel. Closing it records `MCP dialog dismissed` as a system record.
- `reconnect <name>`: `Reconnected to <name>` (no full stop), `Couldn't reconnect to <name>`, `MCP server "<name>" not found`, `<name> needs sign-in`.
- `reconnect all`: `No MCP servers need reconnecting`, or `Reconnected N of M MCP servers` with ` (K still not connected · run /mcp to check)`.
- `enable|disable <name>`: `Turned on MCP server "x"` / `Turned off MCP server "x"`, `MCP server "x" is already on|off`, `MCP server "x" not found`.
- `enable|disable all`: `Turned on N MCP servers`, with ` (K couldn't be changed · run /mcp to check)` when some fail; or `All MCP servers are already on|off`.
- These outcomes are user records.
- Panel groups: `Project MCPs`, `User MCPs`, `Local MCPs` (each with its config path), `Enterprise MCPs`, `Managed MCPs` (`provided by your organization`), `Active agent MCPs` (`agent frontmatter`).
- Server detail rows: Status, Command, Config location, Capabilities, Protocol, Plugin, Issue, Log.
- Server detail actions: View tools, View skills, Authenticate, Re-authenticate, Clear authentication, Reconnect, `Disable in this project` / Enable, Back.
sxh (`cmd_mcp.go:93-160, 296-315`, `dialogs/mcp`): closing the panel records nothing (the comment at :96 is stale). Unknown arguments print a usage line. `all` is passed to the daemon as if it were a server name. Reconnect prints `Reconnected to X.` and `Couldn't reconnect to X · <detail>`. Groups are Local/Project/User/Plugin/Other. Actions are "Restart (reconnect now)", "Disable", "Back to the server list", and tools are listed inline.
Differences to fix:
1. On close, record `MCP dialog dismissed` as a system record (`extOpen`, cmd_mcp.go:97).
2. Unknown or incomplete arguments should open the panel, not print the usage text (:128-140).
3. Implement the `all` target with the texts above.
4. Add `MCP server "x" is already on|off` and `MCP server "x" not found`.
5. Remove the trailing `.` from `Reconnected to X`. `Couldn't reconnect to X` has no ` · detail` suffix (`mcpArgOutcome`).
6. Match the panel's group labels and paths, the detail rows and the action labels to the lists above.
Fixed: a4b260e8, c914ae3e (worktree-agent-cmd-c). Item 1 follows the owner decision: sxh is fullscreen-only, so `MCP dialog dismissed` is not kept.

#### /memory
CC (`es`/`Cn`, module ~64281993):
- A dialog titled `Memory`. A row group of toggles comes first (`Auto-memory` on/off, plus auto-dream and session rows).
- File rows:
  - `User instructions`, described `Saved in ~/.claude/CLAUDE.md`.
  - `Project instructions`, described `Checked in at ./CLAUDE.md` (in a git repo) or `Saved in ./CLAUDE.md`.
  - Other files by path; imports as `L <file>`, described `@-imported`.
  - `Open auto-memory folder`, `Open <agent> agent memory` (`<scope> scope`).
  - A docs link at the bottom.
- Enter opens the file in the editor straight away and closes the dialog, with a system record: `Opened <./path>\n\n> Using $EDITOR="vi". To change editor, set $EDITOR or $VISUAL environment variable.` (or `> To use a different editor, set the $EDITOR or $VISUAL environment variable.`).
- Failures: `Couldn't open <p> in an editor. If no editor is configured, set $EDITOR or $VISUAL, then run /memory again.` and `Couldn't open <p>: <err>`.
- Esc: `Closed memory` (system).
sxh (`cmd_memory.go:85-92, 240-256`, `dialogs/memory/memory.go:131-147, 487-489`): two tabs (Instructions / Memories), a details view, `e` to edit, and the pane stays open. Several "Opened X" lines are joined on close. There is no editor-hint line and no Auto-memory toggle row.
Differences to fix:
1. Use one list in Claude Code's layout: toggle rows, then files with the labels and descriptions above (`User instructions`/`Project instructions`/`L file`/`Open auto-memory folder`).
2. Enter opens the editor and closes the dialog. The record becomes `Opened <p>` plus the `> Using $EDITOR=…` hint paragraph.
3. Use Claude Code's error texts above.
Fixed: 5be31580 (worktree-agent-cmd-c).

#### /model
CC (`Pr`, module 63851714; `Aoa`):
- `/model help|-h|--help` → `Run /model to pick a model, or /model [modelName] to set one.` (system).
- `/model list|show|display|current|view|get|check|describe|print|version|about|status|?` → user record, either:
  - `Current model: \`X\` (effort: high)`, or
  - `Current model: \`X\` (this session only)…\nBase model: \`Y\``.
- `/model default` resets to the default model.
- Picker:
  - Title `Select model` with `Your pick is the default for new sessions. For other models, use --model.`
  - When a session-only model is active it adds `Using X for this session only (base model: Y). Picking a model here replaces both.`
  - Search `Search models…`, `No models match "q"`.
  - `Effort not supported for X` when the model has no effort levels.
  - `More models` folding row (expand/collapse).
  - ` · Ultracode on (/effort)`.
- Esc: `Kept model as \`X\`` (system).
- Failures are system records: `Couldn't switch model: <err>`, and `Model 'x' is not available. Your organization restricts model selection.`. Only `Set model to …` is a user record.
sxh (`cmd_model.go:78-90, 375-420`; `modelpick.go:536-612`): every argument is treated as a model name (so `help`, `list` and `default` are wrong). Refusals and failures are `recUser`. Failure text is `… · model not changed`. The picker lacks the session-only line, `Effort not supported…`, search and More models.
Differences to fix:
1. Handle the help words and the list/show/current/… words with Claude Code's texts (switchModelArgs).
2. Handle `default` as a reset.
3. Record refusals and failures as `recSystem`, with the text `Couldn't switch model: <err>` (:381, :419).
4. Add the picker's `Using X for this session only (base model: Y). Picking a model here replaces both.` line and `Effort not supported for X`.
5. Check the footer: Claude Code's hint list has no `↑/↓ to navigate` (modelpick.go:608).

Fixed: 62f16b0d. All five points. Help/list words, `default` reset, system refusals and failures (`Couldn't switch model: <err>`), the session-only line and `Effort not supported for X`, no `↑/↓ to navigate`. The session-only state is tracked by the client.

#### /notifications
CC (2.1.358, only with the server flag `tengu_eager_garden`; without it "Unknown command: /notifications"):
- "Show this session's notifications". Opens a panel: `Notifications` (bold), `No notifications`, `s to open settings · esc to close`. Arguments are ignored; nothing is recorded.
- `s` opens Settings on the Config tab with the Local notifications row alone; Esc closes; Enter, arrows and letters do nothing; Ctrl+C shows `ctrl+c again to close`.
- What it lists when there are notifications was not captured (captures/cc-2.1.358/flags/notifications.txt).

sxh: built behind `SXH_HEADER_EFFORT=1` (cmd_notifications.go, TestNotificationsPanel); it lists none, and Ctrl+C does nothing (as on every sxh panel; Claude Code closes on the second press).

#### /output-style
CC (chunk at 39683019):
- No arguments, or any of the help/list words (same sets as /model): `Output style: X\n\nAvailable styles:\n- name (current): desc\n…\n\nUsage: /output-style <style>`.
- Unknown name: `Unknown output style "x". Available styles: a, b`.
- `Output style is already X`.
- `Output style set to X`.
- Save failure: `Couldn't save output style: <msg>`.
- All of these are user records.
sxh (`cmd_output_style.go:30-75`): matches, except for the points below.
Differences to fix:
1. `help`/`-h`/`--help`/`list`/`show`/`current`/… must print the listing; today they give "Unknown output style".
2. The failure text must be `Couldn't save output style: <msg>`; today it is `errText(err)` (:72).

Fixed: 62f16b0d. Help/list words print the listing; `Couldn't save output style: <msg>`.

#### /permissions (/allowed-tools)
CC (module 63976502):
- Tabs: Recently blocked, Allow, Ask, Deny, Auto mode, Workspace. In Claude Code, Workspace is the additional working directories: `No additional working directories`, `Add directory…`, `Started in`, `Remove directory from workspace?`.
- Tab intros:
  - `Claude Code won't ask before using allowed tools.`
  - `Claude Code will always ask for confirmation before using these tools.`
  - `Claude Code will always reject requests to use denied tools.`
  - Auto mode allow: `Claude Code won't ask for these. Rules off in auto mode aren't listed.`
- Empty Recently blocked tab: `No recent blocks. Commands auto mode blocks will appear here.`
- Adding a rule opens `Add <allow> permission rule`, then `Where should this rule be saved?` with the choices Project settings (local) / Project settings / User settings (`Saved in …` / `Checked in at …`).
- Deleting a rule: `Delete <allow> rule?` / `Claude Code stops applying this rule.` / `Yes, delete`.
- On close, the changes are kept as ONE user record joined by newlines, for example:
  - `Added allow rule **X**` (with ` for this session only, not saved to settings` for session rules)
  - `Deleted allow rule X`
  - `Added directory X to workspace`
  - `⚠ Warning: X is blocked` plus `  reason` / `  Fix: …`
- With no changes: `Permissions dialog dismissed` (system).
sxh (`dialogs/permissions_rules.go:184-189, 642-647, 671, 718-760`; `cmd_permissions.go:100-105`; `cmd_automode_rules.go:41`): Workspace is a rule scope. The Ask/Deny intros are worded differently. Rules are added inline with a ←/→ scope. Changes are toasted (`Rule added`/`Rule removed`) or recorded one per change. There is no close record.
Differences to fix:
1. Ask intro: `sxh will always ask for confirmation before using these tools.`
2. Deny intro: `sxh will always reject requests to use denied tools.`
3. Empty Recently blocked text: `No recent blocks. Commands auto mode blocks will appear here.`
4. Workspace tab → additional directories (list, Add directory…, remove confirmation).
5. Use the add dialog and the "Where should this rule be saved?" picker, and the delete confirmation.
6. On close, record the joined change lines (user), or `Permissions dialog dismissed` (system). Drop the per-change toasts and records.
Fixed: 377e2e9d, 1648f152 (worktree-agent-cmd-c). `Permissions dialog dismissed` is not kept (owner decision: fullscreen-only).

#### /plan
CC (`_e`, module 64088432):
- Entering plan mode records `Turned on plan mode` (user).
- `/plan <desc>`: `Turned on plan mode` with `shouldQuery:true`. The command and its arguments are sent to the model as that turn; no separate prompt is sent.
- Already in plan mode:
  - with a description: `Already in plan mode.` (query).
  - without a plan: `Already in plan mode. No plan written yet.`
  - with a plan: a static panel `Current plan` (plan path as subtitle) with the plan text and `"/plan open" to edit this plan in <editor>`, kept as the record.
- `/plan open`: `Opened plan in editor: <path>`, or the error.
sxh (`cmd_plan.go:14-35`): enters the mode via `setMode`, with no record. The text is sent as a separate prompt. Already in plan mode, it toasts "Already in plan mode". It has no plan view and no `open`.
Differences to fix:
1. Record `Turned on plan mode`, `Already in plan mode.` and `Already in plan mode. No plan written yet.`
2. Send the description as the command's own query turn.
3. Add the `Current plan` view and `/plan open` (this needs a way to read the plan from the daemon).
Fixed: ba3242e3 (plan.get/plan.update read and save the plan file; the query turn is a command turn whose prompt is the `<local-command-stdout>` output). Notes: the `{shouldQuery}` turn is shown as `❯ /plan <desc>` with `⎿  Turned on plan mode` under it; the editor name in the panel is sxh's editor's display name.

#### /plugin (/plugins, /marketplace)
CC (module 62838484):
- A tab dialog titled `Plugins`, tabs Discover, Installed, Built-in, Marketplaces, Stats, `Errors (N)`.
- Subcommands: help, list [--enabled|--disabled], install/i, manage, stats, directory/search, enable, disable, configure, uninstall, validate [path], tag, and marketplace add/remove/update/list. Anything else opens Discover.
- `/plugin help` prints the help text: sections `Installation:`, `Management:`, `Marketplaces:`, `Validation:`, `Other:`, with lines like ` /plugin list [--enabled|--disabled] - List installed plugins`.
- `list` prints `Installed plugins:` with `✓ on`/`○ off`/`⚠ not loaded`, or `No plugins installed yet. Add one with /plugin install.`
- `validate` prints `✓ Validation passed` / `✗ Validation failed`.
- Error rows end with `No plugin errors`.
sxh (`cmd_plugin.go:80-150`, `dialogs/plugins`): one list ("Plugins · N plugins") with a digest review. Only validate/enable/disable exist; anything else gets the usage string `Usage: /plugin [validate <path>|enable <name>|disable <name>]`. There is no marketplace.
Differences to fix:
1. Add `help` with Claude Code's text (keeping only lines for the subcommands sxh supports, unless the owner decides otherwise).
2. Add `list [--enabled|--disabled]` output, and `uninstall`/`configure`/`manage`.
3. Show the tab structure (at least Installed / Errors (N)).
4. Use the validate texts `✓ Validation passed` / `✗ Validation failed`.
5. Unknown arguments should open the dialog, not print usage.
Fixed: 01e51a0b (plugin.uninstall), a4fe3084 (worktree-agent-cmd-c). Discover, Marketplaces and Stats wait for the owner's decision on a marketplace backend.
Discover, Marketplaces and Stats depend on a marketplace backend that sxh lacks. Flag this to the owner as a decision.

Corrected 2026-12-24: sxh has the marketplace since then (internal/plugins/market, `sxh plugin marketplace …`), and the dialog's tabs are `Discover`, `Installed`, `Built-in`, `Marketplaces`, `Errors` (internal/tui/dialogs/plugins/plugins.go).

#### /release-notes
CC (module 63749272):
- A `Release notes` picker: the first row is `All versions` (meta `N versions`), then `Version X` rows (meta `N items`). Enter = "view", Esc = "close".
- Choosing a version adds a notice message to the transcript, `Version X:\n· item\n· item`. `All versions` adds all of them, oldest first, separated by blank lines.
- Esc adds nothing (`display:"skip"`).
- With no notes: notice `See the full changelog at: <url>`.
sxh (`cmd_release_notes.go:30-47`): a TextPane showing the 3 newest CHANGELOG sections, with nothing added to the transcript.
Differences to fix:
1. Replace it with the version picker and the notice output, formatted `Version X:` / `· item`, and the fallback `See the full changelog at: <sxh changelog url>`.
Fixed: c8a2a8f7. Substitution: the fallback URL is sxh's CHANGELOG.md on GitHub. The parser also reads sxh's `## vX.Y.Z — date` headings and joins wrapped bullet lines.

#### /reload-plugins
CC (`xoa`):
- User record: `Reloaded: N plugins · N skills · N agents · N hooks · N plugin MCP servers · N plugin LSP servers`. Skills = commands + skills, and the counts are pluralised.
- Extra lines may follow:
  - `\nN errors during load. Run /plugin for details.`
  - `Plugin MCP server changes take effect in your next session.`
- Without `--force`, a reload that would change MCP tools gives the warning: `This reload changes MCP tools (x) — your next message will re-read the whole conversation instead of using the cache. Run /reload-plugins --force to apply.`
sxh (`cmd_plugin.go:36-55`, `cmd_skills.go:139-160`): a Notice that is not recorded. It counts plugins/skills/commands/agents/hooks/"MCP server"/output styles/themes, plus "N problems" and a trust or `--bare` line.
Differences to fix:
1. Keep the output as a user record.
2. Use Claude Code's list and wording (`plugin MCP server`, `plugin LSP server`, skills = skills + commands, no output style/theme counts) and `N errors during load. Run /plugin for details.`
3. Implement the `--force` cache-warning gate (or ask the owner).
Fixed: 39101860 (worktree-agent-cmd-c). Item 3: `--force` is accepted and no cache-warning gate is shown, as sxh-daemon applies plugin MCP server changes at once (owner question).

#### /reload-skills
CC: a user record `Reloaded skills: N skills available (A added, B removed).` or `… (none added or removed).`; in safe mode it adds `; custom skills are disabled in safe mode`.
sxh (`cmd_skills.go:62-75`): a Notice `Reloaded: N skills · M commands`, not recorded.
Differences to fix:
1. Record Claude Code's sentence, with added/removed computed by comparing the skill list before and after the reload.
Fixed: 39101860 (worktree-agent-cmd-c).

#### /rename (/name)
CC (`u4s`/`jxc`, chunk-8zzbpstf): every outcome is a system record.
- `Session renamed to: <name>`.
- With no argument it generates a name from the conversation (no input dialog). With no conversation yet: `Couldn't generate a name: no conversation yet. Usage: /rename <name>`.
- A name that is only invisible characters: `That name is empty once invisible characters are removed. Usage: /rename <name>`.
- A name another live session holds: `Session renamed to: X ("Y" is held by another live session on this machine)`.
- The model gets a meta message: `The user named this session "X". This may indicate the session's focus or intent.`
sxh (`cmd_resume.go:34-50, 170-197`): with no argument it opens an input dialog `Rename session`. Success is a Notice that is not recorded. Failure is a toast `rename failed: …`. No meta message.
Differences to fix:
1. Record `Session renamed to: <name>` as a system record, and send the meta message to the model.
2. With no argument, generate the name (or record the "Couldn't generate a name…" text) instead of the input dialog.
3. Use Claude Code's empty-name and collision texts.
Fixed: 0e3f8049 (daemon `session.generate_name` and `session.record_local_command {meta}`), 3369d6d1 (daemon `session.update {unique}`), ee12ab17 (TUI). Notes: a live session is a non-archived session with a connected client (Claude Code: a live process on this machine); the suffix is `-<adjective>-<noun>` from Claude Code's word lists. Claude Code's transcript/registry write-failure texts are n/a (the daemon renames atomically). A daemon without `session_generate_name` still gets a `New session name:` field for `/rename` without a name. Teammate sessions: n/a.

## 4. Commands Claude Code has and sxh lacked (research findings)

#### /autocompact [auto|<tokens>]
- **With an argument**, the result goes through `Ect` and shows as a plain ⎿ line.
  - If `CLAUDE_CODE_AUTO_COMPACT_WINDOW` is the active source: "CLAUDE_CODE_AUTO_COMPACT_WINDOW is set and takes precedence. Unset it to change this setting."
  - `reset`, `unset` or `default` mean `auto`.
  - Parsing: `200k`, `1m`, a bare number, or 100–1000 read as thousands (`bareThousands`). The value must be at least 100000. Otherwise: `Couldn't parse '<arg>'. Expected 'auto' or at least 100k tokens (e.g. 500k, 200000, or 200 as shorthand)`
  - Writes userSettings `modelSettings["<canonical model>"].autoCompactWindow = "auto"|<n>`. On a write error: `Couldn't save setting: <msg>`
  - Replies when the value is auto:
    - `Auto-compact window for <Model> set to auto` with ` (<ir> tokens)` appended when there is a tuned window.
    - `… set to auto in settings, but a higher-priority override is active (<ir> tokens)`
  - Replies when the value is a number:
    - `Auto-compact window for <Model> set to <ir(n)> tokens`
    - Suffix `, but a higher-priority override is active (<auto|N tokens>)`, or ` (capped to model limit of <ir>)`
  - Special arguments `auto all`, `auto model`, `keep all` and `not now` answer the "lower auto" offer. Their texts are in `autocompact.js` (`W4s`), for example "No setting changed · /autocompact to set a size".
- **With no argument**, a dialog opens.
  - Title "Auto-compact window", subtitle `Current setting for <Model>: <state>`. State is `auto`, `auto (<ir> tokens)`, or `<ir> tokens (from settings|from CLAUDE_CODE_AUTO_COMPACT_WINDOW|default for this model|default for an unrecognized model)`, plus ` · capped to X by model` or ` · raised to X in this conversation`.
  - Body text:
    - "Auto-compact runs as the context nears this size, or your model's maximum context window if that is smaller."
    - "The auto setting picks a window tuned for your model and is **strongly recommended** for the best cost and performance. You can override it below."
  - Warnings:
    - "Auto-compact is off (see /config)"
    - "Overriding auto may result in high token usage, especially when resuming long sessions." (only when overriding above the auto window)
    - The env-variable warning, for example `CLAUDE_CODE_AUTO_COMPACT_WINDOW="x" isn't a usable size, so Claude Code ignores it. Set it to a size of at least 100k, such as 200k or 200000, or unset it.`
  - Slider labelled "Window". Stops run from 0 (auto) up in 100k steps to the model maximum. The reading shows `N tokens` or `auto (X tokens)`. Keys: ←/→ adjust, Enter apply.
  - Esc, or Enter with nothing changed, gives `Auto-compact window for <Model> unchanged: <state>`. Enter after a change applies through `Ect` and shows its text.

- **Fixed: eb23ebe5.** Arguments, every reply and the dialog as above (shared slider `internal/tui/dialogs/ccdlg`). Substitution: `Claude Code` → `sxh` in the env-variable warning.

#### /background (alias bg) [prompt]
Immediate when there are no arguments. It forks the session into a background process (sxh's `--bg` machinery). Checks run in this order:
1. Already a background session: it leaves the agent view.
2. Session not saved: "Can't move to the background. This session isn't being saved, so there's nothing to resume."
3. Piped text: "Piped text can't start a new session. Pipe it to claude without /bg or /fork."
4. A slash command from a link or suggestion: "A command from a link or suggestion can't start a new session. To run it, type it in a new terminal."
5. No messages: "Nothing to background yet. Send a message first."

If tasks would be stopped or workflow agents are running, a confirm dialog appears:
- Title "Background this session?"
- Body joins `<summary> will be stopped.` and `N task(s) will carry over to the background session.`
- Yes: `Background anyway (N task(s) will be stopped)`. No: "Stay" (it just closes).

Then the spinner shows "Moving to the background…". On success the TUI exits and prints the `backgrounded · <short>` block (agents / attach / logs / stop rows, padded to 26), with ` (worktree handed off)` appended when that applies. On failure it shows "Couldn't start a background session: <why>." or the spawn error. The `[prompt]` argument becomes the first prompt of the forked session.

- **Fixed: 655364f6.** Every sxh session already lives in sxh-daemon, so /bg marks the session a background one (`session.configure background`, metadata `background: "1"`, as `sxh --bg`), submits the prompt, and exits with the `backgrounded · <short>` block (`sxh agents` / `sxh attach` / `sxh logs` / `sxh stop`). Texts kept: "Nothing to background yet. Send a message first.", "Moving to the background…", "Couldn't start a background session: <why>.". n/a: "Background this session?" (nothing is stopped: shells, monitors and agents stay in the daemon), unsaved sessions (every sxh session is saved), piped text and link-launched commands (sxh has neither), the worktree hand-off suffix.

#### /recap (local)
- Generates the same one-line recap as the away summary, on demand, and returns it as ⎿ text. It skips the 3-minute and focus rules.
- Results:
  - No turn yet: "Nothing to recap yet — send a message first."
  - Esc: "Recap cancelled."
  - Failure: "Couldn't generate a recap. Run with --debug for details."
  - API error: the error text.
- Message relayed from elsewhere: "/recap only runs when you ask for it yourself in this session: from the terminal, the Claude app or claude.ai/code, or over Remote Control. A message relayed from Slack, Teams or a project thread, or sent by a scheduled task or another program, can't request it."
- Reuse `suggest.go` generation. The output is plain, not the `※ recap:` item.

- **Fixed: 46375c64.** Texts as above. n/a: the relayed-message refusal (sxh has no Slack, Teams or project-thread relays).

#### /tui [classic|fullscreen] (sxh is always fullscreen)
- The argument is lowercased; `classic` maps to `default`. All replies are system lines.
- No argument: `Current renderer: fullscreen. Usage: /tui <classic|fullscreen>`
- Anything else: `Unknown renderer "<arg>". Usage: /tui <classic|fullscreen>`
- `fullscreen`: writes userSettings `tui:"fullscreen"`, then `Already using the fullscreen renderer.` On a write error: `Couldn't save this setting: <msg>`
- In a background session (any valid argument): saves, then `Saved. Background sessions always use the fullscreen renderer while attached; the <x> renderer will apply to sessions started directly with \`claude\`.`
- `classic` in Claude Code saves `tui:"default"` and restarts into classic. Because sxh has no classic renderer, this needs an owner decision. The nearest Claude Code text is `Couldn't switch renderers… The setting was saved; restart Claude Code to apply it.`

- **Fixed: 46375c64.** Texts as above; `classic` records `sxh only has the fullscreen renderer.` (owner decision pending; sxh is fullscreen-only). Substitution: `claude` → `sxh`.

#### /sandbox [exclude "pattern"]
- **Dynamic description:** `<icon> <state> (⏎ to configure)`.
  - Icon: ⚠ if dependencies fail, ✓ if enabled, ◯ otherwise.
  - State: "sandbox disabled", "sandbox enabled", or "sandbox enabled (auto-allow)", plus ", fallback allowed" and " (managed)".
  - Hidden when the platform is unsupported. Not immediate when the argument is `install`.
- **Errors**, each a ⎿ line in theme colour:
  - Unsupported platform: "Sandboxing only works on macOS, Linux, and WSL2." (WSL1: "Sandboxing needs WSL2. WSL1 isn't supported.")
  - Turned off by `enabledPlatforms`: `Sandboxing is turned off on this platform (<p>) by the enabledPlatforms setting.`
  - Locked by policy: "Sandbox settings can't be changed here. Higher-priority settings override them."
- **`exclude`:**
  - Without a pattern: `Nothing excluded. Add a pattern, like /sandbox exclude "npm run test:*"`
  - With one: quotes are stripped, the pattern is added to `sandbox.excludedCommands` in localSettings, and the reply is `Added "<p>" to excluded commands in .claude/settings.local.json`
  - Any other word: `Unknown subcommand "<x>". Available: exclude`
- **Dialog** with title "Sandbox" and tabs Mode / Overrides / Config, plus Dependencies when deps have problems; with dependency errors only Dependencies shows.
- **Mode tab** options:
  - "Sandbox commands, with auto-allow"
  - "Sandbox commands, with regular permissions"
  - "No sandbox"
  - Body: "Auto-allow mode: Commands will try to run in the sandbox automatically, and attempts to run outside of the sandbox fallback to regular permissions. Explicit ask/deny rules are always respected." followed by the docs link.
  - Results: "✓ Sandbox enabled with auto-allow for bash commands", "✓ Sandbox enabled with regular bash permissions", "○ Sandbox disabled"
  - Writes `sandbox.enabled` and `autoAllowBashIfSandboxed` to localSettings.
- **Overrides tab** options "Allow unsandboxed fallback" and "Strict sandbox mode", each with its explanation.
  - Results: "✓ Unsandboxed fallback allowed - commands can run outside sandbox when necessary" and "✓ Strict sandbox mode - all commands must run in sandbox or be excluded via the `excludedCommands` option"
  - Writes `allowUnsandboxedCommands`.
  - When disabled: "Sandbox is not enabled", hint "Turn the sandbox on in the Mode tab to set overrides".
- **Config tab** rows: Excluded commands, Reads denied, Writes allowed, Hosts allowed, and others; "none" when empty. When disabled: "Sandbox is not enabled".
- **Dependencies tab** rows: "ripgrep (rg)", "bubblewrap (bwrap)", "socat", "seccomp filter", each with installed / not found / `apt install …`.
- Esc closes with no output. The exact strings are in `sandbox_body.txt`.
- **Seen live in 2.1.351 (2026-12-20, captures/cc-2.1.351/sandbox/tui/sandbox-*.txt):** the enabled icon is the heavy `✔`; the option in force carries a green `✔` and the cursor; the link line reads `Learn more: <url>` (dim); the focus starts on the tab row (`↓ to navigate · ←/→ to switch · esc to close`, Enter does nothing) and Down enters the list (`↑/↓ to navigate · ←/→ to switch · enter to select · esc to close`); the Overrides text says "Claude can retry with dangerouslyDisableSandbox"; the Config labels end in a colon and include `Reads allowed anyway:`; its footer is `←/→ to switch · esc to close`. sxh matches since the sandbox branch of 2026-12-20 (internal/tui/dialogs/sandbox/sandbox.go; internal/tui/app TestSandboxCommand).

- **Fixed: b191ca10 (daemon `sandbox.update`, feature `sandbox_update`, docs/protocol/sandbox.md), ad66e4cf (TUI).** Dialog, tabs, results, errors and the live description as above. Owner decision 2026-12-09: as Claude Code, the Mode/Overrides choices and `exclude` write `.sxh/settings.local.json` (an exclusion under the strict sandbox: the user settings), and each session reads its sandbox from its merged settings, project and local files included, with Claude Code's precedence. Substitutions: "Claude" → "the model" (dangerouslyDisableSandbox text). n/a: `enabledPlatforms`, Windows install, WSL1 detection.

#### /scroll-speed
- Enabled only in fullscreen and not in JetBrains terminals.
- Dialog title "Scroll speed".
  - Slider "Speed" with stops 0.25, 0.5, 0.75, 1–10. When the decay curve is on, only stops ≥ 1 are offered.
  - Reading `N line(s) per notch`, note `auto is X` or `auto`.
  - "Terminal" row, for example `Ghostty · Linux`.
  - Footer "Scroll to feel it".
  - Keys: r "reset to auto", Enter "save". The speed applies live while you scroll.
- Esc: "Scroll speed unchanged"
- Save writes userSettings `env.CLAUDE_CODE_SCROLL_SPEED`:
  - `Scroll speed set to N line(s) per notch · saved to \`~/.claude/settings.json\``
  - After a reset: `Scroll speed reset to auto (X lines per notch) · removed from \`…\``
  - On error: `Couldn't save scroll speed: <msg>`
- Auto value: 3 for xterm.js or Windows Terminal, otherwise 1. The value is capped at 20.

- **Fixed: 5f1fe4c6.** Dialog, live speed, replies, auto values (JetBrains 2, xterm.js/Windows Terminal 3, else 1; cap 20) as above; `SXH_SCROLL_SPEED` is an alias of `CLAUDE_CODE_SCROLL_SPEED`. Substitution: `~/.claude/settings.json` → `~/.sxh/settings.json`.

#### /subtask <task>
- Claude Code description: "Send a subagent off with your full context; its result comes back here". Disabled in coordinator sessions.
- Forks a background subagent carrying the full context. Its result comes back as a task notification.
- Replies (system lines):
  - No task: "Usage: /subtask <task>"
  - No messages yet: "Can't start a subtask yet. Send a message first."
  - Coordinator session: "Subtasks are not available in coordinator sessions. Use /branch instead."
  - Denied: `<deniedBy> declined the subtask: <reason>`
  - Started: `⑂ forked <name> (<last 4 chars of agentId>)`
- sxh's stub needs a daemon method to start a forked subagent.

- **Fixed: 8d792d32.** Daemon `agent.fork {session_id, task}` (feature `agent_fork`, docs/protocol/agents.md §3.2b) starts a background fork with the whole conversation; name and description as Claude Code (`ne`, `K`, `-2` suffixes). Replies as above (system lines); a daemon refusal (subagent limits) is shown as is. n/a: coordinator sessions (sxh has none); `<deniedBy> declined the subtask` (no hook can veto it in sxh; a limit refusal takes its place).

#### /radio and /stickers
- The built-in stub (`Evt`) is hidden in interactive mode but still runs, and prints `oEa(name)`.
- With no plugin providing them (sxh's case): `/radio comes from Extras, which isn't running in this session.` The same text applies to /stickers.
- If the "Extras" plugin (cc-plugin-promos) is disabled: `/radio comes from Extras, which is turned off. Turn it on in /plugin.` If the organization turned it off: `… which your organization turned off.`
- With the plugin running:
  - /stickers prints "Claude Code sticker pack" and then a dim "All claimed for now. Thanks for the love."
  - /radio opens https://clau.de/radio and prints "Opening Claude FM in your browser…" or "Couldn't open the browser. Listen at: https://clau.de/radio".

- **Fixed: 46375c64.** Hidden, run, and record `/radio comes from Extras, which isn't running in this session.` (same for /stickers). n/a: the Extras plugin itself.

#### /ide [open]
- Picker titled "Connect to an IDE" listing the valid IDEs plus "None". The current one carries a ✓, and the workspace shows when a name is duplicated.
- Empty state: "No available IDEs detected", detail "Make sure your IDE has the Claude Code extension or plugin installed and is running."
- Notes:
  - "Only one Claude Code session can connect to VS Code at a time" (info)
  - "To connect automatically, use /config or the --ide flag"
  - `Found N other running IDE(s) not open in the current directory.` followed by a list of up to 4.
- Esc gives the system line "Kept IDE selection".
- Selecting an IDE shows "Connecting to X…" and adds the dynamic MCP server `ide`. Results: `Connected to X.`, `Couldn't connect to X.`, or after 35 s `Connection to X timed out.`
- Selecting None: `Disconnected from X.` or "No IDE selected."
- First connect, when `autoConnectIde` is unset and the dialog was never shown: "Connect to your IDE automatically?" with "Yes, connect at startup" / "No, connect with /ide". Writes global `autoConnectIde` and `hasIdeAutoConnectDialogBeenShown`.
- Choosing None while auto-connect is on: "Stop connecting to your IDE automatically?" with "Yes, stop connecting" / "No, keep connecting" and "You can also change this in /config".
- `open`: a list titled "Open the project in an IDE". Replies: `Opened project in X`, `Couldn't open in X. Open it yourself: <path>`, "No IDEs with the Claude Code extension found.", or Esc "Exited without opening IDE".
- Extension install flow: "Set up Claude Code in an IDE" (texts in `ide.js`).
- sxh needs a mid-session dynamic MCP add.

- **Fixed: abfb8510.** Editors are found from their lock files (`internal/ide`, `~/.sxh/ide` and Claude Code's `ide/`); connecting sets the session's dynamic MCP server `ide` (`session.configure mcp_config`, feature `mcp_dynamic_config`) and connects it with `mcp.restart` (35 s timeout). Picker, notes, empty state, the two auto-connect questions (global `autoConnectIde`, `hasIdeAutoConnectDialogBeenShown`), `open` and every reply as above; the global `autoConnectIde` connects at attach when exactly one editor is valid; `CLAUDE_CODE_AUTO_CONNECT_IDE`, `CLAUDE_CODE_SSE_PORT` and an editor terminal connect at launch. Substitutions: "Claude Code extension/session" → "sxh extension/session". n/a: the extension install flow ("Set up Claude Code in an IDE": it installs Anthropic's extension).

#### /powerup
- Dialog title "Power-ups", subtitle `N/10 done`. Text: "Each power-up teaches one thing Claude Code can do that most people miss. Open one, read it, try it, mark it done."
- When all are done: "Now go build something.", with a shimmering "All powered up. Now go build something." and confetti on completion.
- Ten lessons, each with a title, a tagline and a ○/✓ icon:
  - at-mentions: "Talk to your codebase"
  - modes: "Steer with modes"
  - undo: "Undo anything"
  - background: "Run in the background"
  - memory: "Teach Claude your rules"
  - mcp: "Extend with tools"
  - automate: "Automate your workflow"
  - subagents: "Multiply yourself"
  - cross-device: "Code from anywhere"
  - model-dial: "Dial the model"
- Lesson view: the lesson title, subtitle "done" if completed, keys Esc "go back" and Enter "mark done". The bodies are in `powerup_lessons.js`.
- Marking a lesson done saves its id in the global `powerupsUnlocked`. Closing gives the system line "Power-ups closed".

- **Fixed: a46f3f76.** List, lessons, demos, confetti and `powerupsUnlocked` as above. Substitutions: "Claude Code" → "sxh", "Claude" → "the model", CLAUDE.md → AGENTS.md, `.claude/skills` → `.sxh/skills`, `claude` → `sxh`. Owner question: lessons naming Claude Code-only features (/remote-control, /teleport, /install-github-app, `sxh mcp add`).

#### /auto-mode-setup
- Only enabled when the server feature flag `envOnboarding` is on, so it is effectively n/a (Anthropic service flag).
- If built anyway, it is an LLM wizard:
  - Consent dialog "Teach auto mode about your environment?" with the scan choices "Also scan shell history (default)", "Also scan your other repos", "Neither — just this project and sessions".
  - Spinner "Scanning your repo and recent sessions…" then "drafting a proposal".
  - A proposal review, then a write to `autoMode.environment`, with the choices "Add to them (keeps your existing entries)" or "Start fresh (replaces the environment section)".
- Errors include "/auto-mode-setup doesn't take arguments — run it on its own to open the setup dialog…" and "Discarded — nothing was saved. Re-run /auto-mode-setup anytime." All strings are in `ams_full.js`.

- **Built in 3H (owner decision 2026-12-09)**; see §9, "/auto-mode-setup". 2.1.339 runs it without the flag.

#### /insights (prompt)
- Runs locally; it does not need an Anthropic service.
- It scans session transcripts, uses the model to extract facets per session, and caches them in `~/.claude/usage-data/{facets,session-meta}/<id>.json`. It writes `usage-data/report-<ts>.html` and `report.html`.
- The prompt then makes the model reply exactly: "Your shareable insights report is ready:\n<file URL>\n\nWant to dig into any section or try one of the suggestions?"
- With nothing to analyse: "There's nothing to report yet (N sessions found).\n/insights needs a session with at least two of your messages, lasting about a minute or more."
- Progress message: "analyzing your sessions". Policy gate `allow_insights`. All prompts and the HTML template are in `insights.js` (122 KB).

- **Fixed: 131544f6, 3a70a78c, bae0ae3b, 297d01f8, 1155ef39 (`internal/insights`, `commands.builtin_prompt` name `insights`), 04bcc175 (progress row, no RPC timeout, Esc cancels).** Reports are written to the daemon's home `usage-data/`. Substitutions: `~/.claude` → `~/.sxh`, "Claude Code" → "sxh". n/a: `allow_insights` policy, remote storage, organization checks, telemetry, the Feedback section, the /auto-mode-setup recommendation. CLAUDE.md is kept in the report texts (owner question).

#### /security-review (prompt)
- Description "Complete a security review of the pending changes on the current branch", progress "analyzing code changes for security risks".
- Prompt text: bundle offset 14321935–14332646, 10,706 chars. Copied to `g5/security_review_prompt.md`.
  - It is a JS template: unescape the `\``, and replace `${Wgs}` with `Bash(git diff *), PowerShell(git diff *)` and the same pair for `git status *`, `git log *`, `git show *` and `git remote show *`.
  - Its frontmatter sets `allowed-tools` (those plus Read, Glob, Grep, LS, Task). The prompt runs the `!\`git …\`` substitutions.
- Append "Your final reply must contain the markdown report and nothing else."
- Outside a git repository: "Tell the user: /security-review needs to run inside a git repository, but the current working directory (`<cwd>`) is not one.…"

- **Fixed: a2cb5021 (`commands.builtin_prompt`), 04bcc175 (progress row).** Prompt, allowed tools and texts as above.
- Merge with v0.1.48: one implementation, main's run-built bundled skill (`internal/codereview/security.go`); see section 8, "Merge with main v0.1.48".

#### /team-onboarding (prompt)
- Progress "scanning usage data", effort low, policy gate `allow_team_onboarding`, allowedTools `Bash(ls *)` and `Edit(ONBOARDING.md)`.
- Saves the global `teamOnboardingLastUsedAt`.
- Scans 30 days of transcripts for slash-command counts and MCP-server call counts, plus `.mcp.json` origins, `git config user.name` and the origin remote. It fills `{{WINDOW_DAYS}}`, `{{USAGE_DATA}}` and `{{GUIDE_TEMPLATE}}` in the prompt (4,977 chars) and the guide template, then appends the "ONBOARDING.md refused" note.
- Sources are in `team_onboarding_src.js`. Sharing through the `ShareOnboardingGuide` tool is n/a (Anthropic service).

- **Fixed: a2cb5021, 04bcc175.** Prompt, usage scan, `teamOnboardingLastUsedAt` as above. n/a: the ShareOnboardingGuide tool and `allow_team_onboarding` policy (Anthropic services).

#### /version (hidden)
- Both variants have `isEnabled:()=>!1`, so in 2.1.337 `/version` is disabled and falls to "Unknown command: /version".
- If sxh wants it anyway, the Claude Code text would be `<VERSION> (built <BUILD_TIME>)`, for example "2.1.337 (built 2026-12-04T04:46:11Z)". To match Claude Code, leave it unregistered.

- **Left unregistered**, as Claude Code 2.1.337 (disabled).

**Needs an Anthropic service:** /auto-mode-setup (feature flag) and the share step of /team-onboarding are n/a. /radio and /stickers depend on a Claude Code built-in plugin, so print the "isn't running" text. Everything else can be built locally.

## 5. Behaviour, group 1 (research findings)

**One gap affects several commands:** Claude Code prints paths in bold in these messages (`Fe.bold`). sxh records show plain text (add-dir, cd, color, config).

Corrected 2026-12-24: closed. Records are styled per command (internal/tui/app `styleRecords` for add-dir, branch, cd and model; cmd_add_dir.go `addDirBold`), and /config's record has its value in bold ([config-2.1.346.md](config-2.1.346.md), "Record and files").

#### /add-dir
CC (module @65611702; dialog @63975430; messages `dQe` @18796720):
- Success: `${g} ${Fe.dim("· /permissions to manage")}`, so `Added X as a working directory for this session · /permissions to manage`. The remember case reads `Added X as a working directory and saved to local settings · /permissions to manage`.
- Dialog help text: `Claude Code will be able to read files in this directory and make edits when auto-accept edits is on.`
- The input label is `Directory path`, the placeholder is `../other-project`, the Enter action is "add", and the up/down/tab hints show only when there are suggestions. The confirm dialog title takes the `permission` colour.
- In the no-path dialog, Enter on a valid path adds it for this session at once (no Yes/No step). An empty field shows the in-field error `Give a directory path.`
- An `alreadyInWorkingDirectory` result that is not an exact match closes the dialog with an `e2o` text only when it is inside the original working directory, e.g. `X is inside the current working directory W; loading its skills, commands, and agents for this session.` or `…; its … are already included for this session.` Otherwise `dQe` is shown as an in-field error.
- `notADirectory` reads `<typed path> is not a directory. Did you mean to add the parent directory <parent>?`, using the path as typed.
- An untrusted folder (`Koo`→`C5s`) gets a workspace-trust prompt (`EJt`) first; declining gives `Did not add X as a working directory.`
- DirectoryAdded hooks queue `DirectoryAdded hook: <msg>` and `N DirectoryAdded hook(s) failed; output is in the debug log, not shown here`.

sxh: cmd_add_dir.go:180 uses the suffix `· /remove-dir to remove it`; :147 and :246 say `accept edits`; :159–164 close and record any non-exact "already accessible"; :283/:285 lack the `/permissions` suffix.

Differences to fix:
1. Success text: replace `· /remove-dir to remove it` (cmd_add_dir.go:180) with dim `· /permissions to manage`, and append it to both "saved to local settings" texts (:283, :285).
2. Help text: write `…make edits when auto-accept edits is on.` (:147, :246).
3. Dialog submit (:159): an empty path shows the in-field error `Give a directory path.` A non-exact match inside an additional directory stays in the dialog as an error. A non-exact match inside the original cwd closes with the e2o "is inside the current working directory W; loading its skills, commands, and agents for this session." text.
4. The same e2o text for `/add-dir <path>` (addDirAsk :224), instead of `is already accessible within the current working directory`.
5. Trust prompt before adding an untrusted folder.
6. DirectoryAdded hook notices (needs daemon support).
7. Input label `Directory path` (no `: `); confirm title in the permission colour.
8. `/remove-dir` does not exist in CC 2.1.337 (sxh-only; owner decision).

Fixed: 732f59f4 (worktree-agent-cmd-a). 1 dim ` · /permissions to manage` on every success text; 2 help text; 3 `Give a directory path.`, covered-by-additional stays in the field, subdirectory of the original directory closes; 4 the same for `/add-dir <path>`: sxh loads skills, commands and agents only from the primary directory, so the text is Claude Code's "…; skills, commands, and agents from additional directories are disabled in this session, so nothing was loaded."; 5 "Adding a new directory:" trust prompt (with the repository line and the settings disclosures, feature `trust_disclosures`), declining records `Did not add <path> as a working directory.`; 6 DirectoryAdded hooks: run by the daemon on `workspace.roots_changed` (v0.1.49, `hook_events_cc35`); as in Claude Code their messages and the failure count reach the model as a meta notification (the branch's own `hooks.run_directory_added` was dropped at the merge); 7 label `Directory path` above the field, the path in the permission colour (theme Suggestion, the same colour); paths in bold. 8 owner decision.

#### /branch
CC (module @33605297, `uGo`):
- `u=h?` "${A}"`:""`: the name is quoted only when the user passed one.
- `U=y?` ("${y}")`:""` adds the original session's title after its id.
- Full text: `Branched session${u}. You're now in the new one (${m}). Back to the original: /resume ${o}${U}, or \`claude -r ${o}\` in a new terminal.` It is recorded with `display:"system"`.
- Failure: `Couldn't branch the session: ${msg}`. An empty conversation gives `No messages to branch`; a vetoed branch gives `Not branched · <reason>`.
- Default title: `<first prompt> (Branch)`, then `(Branch 2)`, `(Branch 3)`, …

sxh: cmd_branch.go:89 always quotes the label and has no original title and no backticks; :65/:68 record `branch failed: …` as stderr. The daemon names the fork `<name> (fork)` (internal/history/rewind.go ~L501).

Differences to fix:
1. Quote the name only when `/branch <name>` was given; otherwise `Branched session. You're now…`.
2. Add ` ("<original title>")` after the original id when it has a title.
3. Write `` `sxh -r <id>` `` with backticks.
4. Failure text `Couldn't branch the session: <msg>` (plain record, not `branch failed:`).
5. Daemon default fork name `<first prompt> (Branch)` / `(Branch N)` instead of `(fork)`.

Fixed: 2b8c010f (worktree-agent-cmd-a), all five.

#### /btw
CC (module @65410967):
- Bare `/btw` with no history records `Usage: /btw <your question>` as `display:"system"`.
- `f` (fork) outside coordinator mode spawns a forked subagent (`spawnForkFromDirective(question, {extraMessages:[question, answer], forkOrigin:"btw"})`). It reports system lines: `⑂ forked <name> (<last4 of agentId>)`, `Nothing to fork yet. Send a message first.`, `<who> declined the fork: <reason>`, `Couldn't fork: <err>`.
- In coordinator mode it branches instead, titled `btw: <q>` (cut to 80) with the Q and A appended; a failure gives `Couldn't branch the session: …`.
- The retry line shows ` · retrying in Ns` and ` · attempt N/M`.

sxh: cmd_btw.go:165 shows the toast `Usage: /btw <question> · answers from…`; :217 forks a background session and re-submits the question as a prompt, with notices `session running · …` / `The fork works in the background…`.

Differences to fix:
1. Usage becomes the system record `Usage: /btw <your question>` (:165).
2. `f` forks with the Q and A as context (not a new prompt) and reports `⑂ forked <name> (<id4>)` and the failure texts above (:217, forkBackground).
3. Retry countdown in the panel (already noted as a gap in KNOWLEDGE).

Fixed: 1 and 2 in 2b8c010f and 3e93a4c1 (daemon `agent.fork`, feature `agent_fork_directive`); 3 in d4bceeda (daemon side-query retries, ephemeral `side_query.retrying`, feature `side_query_retry`; the panel shows `API overloaded · retrying in 3s · attempt 1/10`).
2.1.351 signed in (captures/cc-2.1.351/signedin/29-btw-fork-request.txt; follow351, OWN-094): the fork's request carries the parent's tools, no SubagentHandback and no hand-back reminder, and one new user message, the fork directive of `The user wants this question from a side chat followed up here:` with the question and the answer quoted. sxh before: 9 tools, SubagentHandback and its reminder, the question and answer as extra messages and a `Pick up from the /btw answer above` reminder (the offline 2.1.353 form). Fixed in follow351 (internal/application/agents.go BtwForkDirective, ForkOfMainConversation; TestClientForkDirective, TestL3BtwForkAsksOnce).

#### /cd
CC (module @56361139, `rCc`, `zXn`):
- `Usage: /cd <path>` / `Couldn't find a directory at X.` / `X isn't a directory. Did you mean P?` / `Already in X.` are records under a dim `❯ /cd <args>` row.
- Blocked by a rule: `PUs(...)`. Settings it cannot check: `Couldn't move to X: its settings can't be checked from here. Run claude there to review them.`
- Trust prompt `Moving to a new directory:`: bold path; when the git root differs from the directory, `This directory is part of the repository at <root>. Trusting it trusts that whole repository, including its other worktrees and subdirectories.`; `This session hasn't worked here before. Is this a directory you created or one you trust?` and `Claude Code'll be able to read, edit, and execute files here.`
- After that come the disclosures of pre-approved permission rules, ending `These will apply to this session as soon as you move. Only proceed if you trust this configuration.`, the settings files, and a dim `Security guide` link.
- The Select has `hideIndexes`, cancel first and focused; the hint is `Enter to confirm · Esc to cancel`. Cancel records `Staying in X`.
- Success is a system record, `Moved to X`, plus optional lines `Permission to edit the previous directory's .claude files ended with the move` and `MCP servers here that aren't approved yet stayed off · run claude here without bypass permissions to approve them`. It carries `metaMessages:[modelMessage]` to the model.
- Pending project MCP servers then get an approval dialog. A gated project gets the backstop prompt `Now in a new directory:` with `Yes, trust it and apply them` / `No, keep them off`.

sxh: cmd_cd.go:138–149 has the prompt without the repository line, disclosures or `Security guide`, and with indexes (:145 `NewSelect` without HideIndexes).

Differences to fix:
1. Set `HideIndexes` on the trust Select (:145).
2. Add the "part of the repository at …" line, the settings disclosures and the dim `Security guide` line (:139–144).
3. Add the extra `Moved to` lines and the model meta message (verify the daemon tells the model).
4. Add the project-MCP approval after the move and the backstop `Now in a new directory:` prompt.
5. Add the `can't be checked from here` refusal.

Fixed: 732f59f4 (worktree-agent-cmd-a). 1 no option numbers; 2 repository line, disclosures, `Trusting it loads …`, dim `Security guide` (daemon `workspace.trust.get` `repo_root` and `disclosures`, feature `trust_disclosures`); 3 the model is told the move (`session.record_local_command {meta}`, feature `local_command_meta`; sxh rebuilds the environment block and reads instruction files at every call, so the stale-block and CLAUDE.md parts are left out); the MCP line shows in bypass mode with project servers awaiting approval; the ".claude files" line is n/a (sxh has no such edit grant); 4 project MCP servers of the new directory get the existing approval pane (daemon `mcp.server_approval_required`); the backstop "Now in a new directory:" is n/a: sxh applies project settings under inherited trust, so nothing is gated; 5 `Couldn't move to X: its settings can't be checked from here. Run sxh there to review them.` when trust or the settings can't be read. Paths in bold.

#### /clear (aliases reset, new)
CC (module @39944868):
- `/clear [name]` names the new session (`clearedSessionTitle`); loops carry over.
- Output is empty: nothing is recorded and there is no toast.
- When vetoed: `Not cleared · <reason>`.

sxh: cmd_clear.go:14–16 ignores the argument; host.go:274 shows the toast `New session · the previous one stays in sxh-daemon`; a failure toast says `new session failed: …`.

Differences to fix:
1. Pass `[name]` to CreateSession (cmd_clear.go:14, host.go:215).
2. Drop the toast after `/clear` (host.go:274; keep it only where other callers need it).
3. Carry `/loop` loops into the new session (verify; the description promises it).

Fixed: 14895386 (worktree-agent-cmd-a), all three (loops are re-created in the new session, paused ones stay paused).

#### /color
CC (`B4s` @39947027):
- Every result is a `display:"system"` record.
- No argument picks a random colour: `Session color set to: <c>`.
- `default`, `reset`, `none`, `gray`, `grey` give `Session color reset to default`.
- Unknown: `"<x>" isn't an available color. Options: red, blue, green, yellow, purple, orange, pink, cyan, default`.

sxh: cmd_color.go:59–67 and :92–98 use toasts; there is a usage toast when no argument is given; `gray`/`grey` are not accepted.

Differences to fix:
1. Results become system records, not toasts (:65, :67, :98).
2. No argument picks a random colour (:92).
3. Accept `gray`/`grey` as reset (:95).
4. Unknown-colour text and order exactly as above (:98).

Fixed: 14895386 (worktree-agent-cmd-a), all four.

#### /compact
CC (module @38311711):
- Success: dim `Compacted (ctrl+o to see full summary)`, followed by hook and summary display lines and a tip.
- Errors: `Not compacted · <reason>`; `Not enough messages to compact.`; `No messages to compact`; `Error during compaction: <msg>`; `Compaction failed · conversation could not be reduced below the context limit`; `Compaction failed · attached media exceeds size limits`; `Compaction blocked by PreCompact hook: <x>` (error level).
- The boundary row is italic dim `✻ Conversation compacted (ctrl+o for history)`, or `… (ctrl+o for the summary)`, with an optional `Earlier messages are saved in <file>`. An 8 s notice reads `Conversation compacted (ctrl+o for the summary)`.

sxh: cmd_compact.go:151 `Nothing to compact yet`; :154 `Compaction failed: X`; :163–182 boundary `Conversation compacted · A → B tokens · …` plus `ctrl+o to see the summary`.

Differences to fix:
1. Error texts as above (:151, :154).
2. Boundary row `Conversation compacted (ctrl+o for history|for the summary)` with no token counts (:163–182), plus the 8 s notice.
3. The success record is dim.

Fixed: 371fa6d6 (worktree-agent-cmd-a). The boundary row reads `(ctrl+o for the summary)` (sxh keeps the history visible, so there is no "for history" case).

#### /config (settings)
CC (jsx call @65093831; shorthand `qno` @~33792000; dialog @62240658):
- `/config help|-h|--help` gives `Run /config to open settings, or /config key=value to set one directly.\n<key list>` (system).
- Parsing (`FGo`): with a single `=` the whole rest is the value (spaces allowed). With several pairs, every token needs `=`, or the whole input gets one `Expected key=value, got "<all>". Run /config to open settings.`
- Keys match case-insensitively; ambiguity gives `<k> matches A and B; type one exactly.`
- All key=value results are recorded with `display:"system"`.
- Closing the dialog with no change records `Config dialog dismissed` (system); changes record `Set <label> to <bold v>` lines.

sxh: cmd_config.go:622 splits on whitespace per token; :665–667 uses recUser when anything was set; the close recorder at :704 records nothing when unchanged.

Differences to fix:
1. Help words give the help text and key list.
2. The parsing rules above (:622).
3. Always a system record (:665).
4. Case-insensitive key match with the ambiguity message (findRow :363).
5. Record `Config dialog dismissed` on an unchanged close outside fullscreen (:704).

Fixed: 68bccdff. Points 1-4 (help text and sorted key list, FGo parsing, one system record, case-insensitive keys with the ambiguity message). Point 5: owner decision (fullscreen-only), "Config dialog dismissed" is dropped like every " dismissed" text. The Settings dialog gained a suggestion line (`Notice`, for /vim) and tabs that load when shown (`Activator`, for Usage and Stats).

#### /context
CC (module @65139596, `vn`):
- The output is not a dialog. It renders to text and is recorded inline as `display:"displayOnly"`, with a meta message for the model (`Ujr`).
- Layout: `Context usage` title; the grid; a right column with the model display name and dim model id, dim `X/Y tokens (P%)`, blank, dim `Estimated tokens by category`; then `⛁ Name: N (P%)` rows, `⛶ Free space`, and `⛝ Autocompact buffer` (name dimmed).
- An `Auto-compact window` row shows when the window is not auto.
- Sections: `MCP tools` (/mcp), `Custom agents` (.claude/agents/, grouped Project/User/…), `Memory files` (/memory), `Skills` (/skills).
- A `Suggestions` box: `Context is N% full`, `Read results using …`, `Memory files using …`, `Auto-compact is off`.
- In fullscreen the details collapse to `N MCP tools · N agents …` and `/context all to expand`.

sxh: cmd_context.go:47 pushes a TextPane; usageview.go:130 says `Estimated usage by category`; it has extra lines (:175, :178, :184) and different categories (Tools, Compaction summary).

Differences to fix:
1. Record inline (displayOnly) plus a model meta message instead of a pane (cmd_context.go:47).
2. Label `Estimated tokens by category`, and the header as model name plus dim id plus `X/Y tokens (P%)`.
3. CC category set and order; drop `Last request…`, `Estimates…4 bytes per token`, `Auto-compacts at…`.
4. The sections, Suggestions, and the fullscreen collapse with `/context all to expand`.

Fixed: 526d8bc6. Recorded inline with the new `display: "displayOnly"` + `meta` of session.record_local_command (feature `local_command_display_only`, docs/protocol/workspace.md): the transcript shows the coloured output (SGR kept), the model reads Claude Code's `## Context Usage` markdown. Title `Context usage`; header model name, dim id when it differs, dim `X/Y tokens (P%)`, `Estimated tokens by category`; Claude Code's categories from the breakdown: System prompt, System tools, Memory files (sxh's instruction files and memory: Claude Code's CLAUDE.md and auto memory), Messages (compaction summary included), Free space, Autocompact buffer (Compact buffer 3k with auto-compact off); grid 10×10 (5×5 under 80 columns, 20×10 for 1M windows) with ⛀ partial squares; S_n percentages. `Auto-compact window` row for a non-auto window; collapsed `N memory files` + `/context all to expand` (sxh is fullscreen), the Memory files tree with `/context all`; Suggestions (`Context is N% full`, `Memory files using …`, `Auto-compact is off`). The extra lines are gone. A daemon without the feature shows the lines in a pane. Data limit: session.context has no MCP tool, custom agent, skill or per-tool breakdown, so those sections and tool suggestions have nothing to show.

#### /copy
CC (module @65185061):
- `No assistant message to copy`; `Usage: /copy [N] where N is 1 (latest), 2, 3, … Got: X`; `Only N assistant message(s) available to copy` (latest 20 only).
- Result record: `<Copied to clipboard|Copied to tmux buffer|Sent to your terminal's clipboard|Not copied to clipboard> (N characters, L lines)\n<Also written to|Paste with prefix + ], or use|If paste fails, use|Written to> <tmp>/response.md` (`copy.md` for a quote, `copy.<lang>` for a block).
- Picker:
  - title `Copy response`, Enter action `copy`;
  - rows: `Full response` (meta `N chars`, `L lines`), one row per code block or blockquote labelled with its first line (cut at 120 chars, `(code block)` if empty; meta lang or `quote`, plus `N lines`), and `Always copy full response` with the description `Skip this picker in the future (revert via /config)`;
  - `w` writes to a file (`Written to <path>` / `Couldn't write the file: …`).
- Esc records `Copy cancelled` (system). Choosing Always adds `\n/copy now skips this picker. Change it in /config`. Tables are normalised.

sxh: cmd_export.go:406/:413/:417 are toasts with different texts; :438 heading `Copy to clipboard` with `Code block N` rows; :69 toast `Reply copied to clipboard`.

Differences to fix:
1. All outcomes become records with the CC texts above (:406–417, :69).
2. Write the file to the temp dir and add the second line.
3. Picker title, rows, meta and `w` action as CC, including blockquotes (:426–450).
4. Esc records `Copy cancelled`.

Fixed: 266e514a (worktree-agent-cmd-a), all four.

#### /diff
CC (diff plugin module @44441380):
- Title `Uncommitted changes` plus dim subtitle `(git diff HEAD)`. Other titles: `Staged and new files (no commits yet)`, `Branch changes (vs <base>)`, `Turn N "<preview>"`.
- Stats line: bold `N files changed` plus `+A -R` (add ` · N read-denied` / ` · N not shown` when applicable). A source Select: `Current`, `T1`…
- Rows: `❯`/space, path, and an italic dim note `untracked` / `Binary file`; scroll rows ` ↑ N more files`.
- Footer `↑/↓ to select · Enter to view · Esc to close`; detail view `↑/↓ to scroll · Esc to back`.
- Empty states: `No uncommitted changes`, `No commits yet` + `Nothing to diff against until the repo's first commit`, `No file changes in this turn`, `Diff unavailable` + `Couldn't read the git diff — it will retry on the next change`.
- Outside a repository: `The diff panel shows git changes — the current directory isn't in a git repository`.
- Detail-view texts: `New file not yet staged.` + ``Run `git add :/<path>` to see line counts.``; `Binary file - cannot display diff`; `Large file - diff exceeds 1 MB limit`; `No diff content`; `… diff truncated (exceeded 400 line limit)`.
- Closing records `Diff dialog dismissed`. In fullscreen it toggles `Diff panel shown` / `Diff panel hidden`; under 110 columns: `Resize your terminal to at least 110 columns to show the diff panel`.
- Untracked files are listed, so the KNOWLEDGE note saying they are hidden is outdated: sxh already matches here.

sxh: diffview.go:253–267 footer `Enter to view · Tab to change source · a to attach · Esc to close`; :354 `No changes`; :405/:407/:411 other texts; cmd_diff.go:98–104 title in one string / `Not a git repository`; cmd_diff.go:134 `Changes made in turn N`; no dismissed record.

Differences to fix:
1. Footer texts (:256–267).
2. Title plus dim subtitle; turn sources titled `Turn N` with a quoted preview (cmd_diff.go:98, :134).
3. Empty and error texts as above (:354, :405–411, cmd_diff.go:101–104).
4. Record `Diff dialog dismissed` on close.
5. Untracked rows: note `untracked` and the `New file not yet staged.` detail.
6. The fullscreen panel toggle texts.
Fixed: 6094daf6. Notes: owner decision (fullscreen only): `/diff` toggles the panel and records `Diff panel shown` / `Diff panel hidden` / the 110-column and not-a-repository refusals as system records; `Diff dialog dismissed` is dropped. sxh keeps Tab (source) and `a` (attach to the prompt) without footer hints. Large-file (1 MB) and 400-line texts: n/a (the daemon reports truncation; shown as `… diff truncated`). Read-denied counts: n/a (the daemon does not withhold files).

## 6. Behaviour, group 4 (research findings)

#### /resume (alias /continue)
CC (chunk @63292993, picker kLo @63277193):
- With no argument it opens the picker, titled "Resume session". While loading it shows "Loading sessions…", and after a choice "Resuming session…".
- Esc records `Resume cancelled` (display system). If loading fails: "Couldn't load sessions. Run /resume to try again". If the resume fails: "Couldn't resume the session. Run /resume to pick another" or "…to try again", or `Failed to resume: <err>`. A skipped resume gives `Not resumed · <reason>` (system).
- A session from another directory gives a user record with these lines: "", "This session is from a different directory.", "", "To resume, run:", "  <cmd>", "", "(Command copied to clipboard)", "".
- A session that is live in the background gives `Opening <title>, running in the background (<id>)` (system).
- With an argument, it matches a session ID or an exact title. No match: `Session **<arg>** was not found.` Several matches: `Found N sessions matching <arg>. Run /resume to pick one.` Both are shown under a dim `❯ /resume <args>` line.
- Picker hints: ctrl+a "show all projects"/"only show current repo"; ctrl+b "only show current branch"/"show all branches"; ctrl+w "show all worktrees"/"only show current worktree"; space "preview"; ctrl+r "rename"; ctrl+e "archive"/"unarchive"; ctrl+s "show archived"/"hide archived"; ←/→ "expand"/"collapse"; esc "close".
- Picker empty states: `No sessions match "<q>".` / "Searching older sessions…" / "Archived sessions are hidden." / "No sessions in this project yet" (with ctrl+a: "No sessions yet"). The rename field is labelled "New session name", and an error reads "Couldn't rename the session. Try again."

sxh:
- cmd_resume.go:131-140 matches on an ID prefix as well as the ID and name; on several matches it opens the picker filtered.
- cmd_resume.go:148 records "Already in this session"; :164 shows a toast "Resumed … · the previous session stays in sxh-daemon".
- resume.go:420-431 has the hints "Ctrl+A to show all workspaces / this workspace", "Ctrl+W for worktrees", "Type to search", "Enter to resume".
- resume.go:475 says "No sessions in this workspace yet"; :478 has no trailing period; :505 shows "Rename: ".

Differences to fix:
1. Several matches must record `Found N sessions matching <arg>. Run /resume to pick one.` and not open a filtered picker. Matching must be on an exact ID or exact title, not an ID prefix (cmd_resume.go:131-157).
2. Empty state: "No sessions in this project yet". No-match text: `No sessions match "<q>".` with the period (resume.go:475-482).
3. Hint wording and set, as listed above: "show all projects"/"only show current repo", plus archive (ctrl+e) and show archived (ctrl+s), and expand/collapse for forks (resume.go:415-441).
4. The rename label is "New session name" (resume.go:505).
5. Add the loading states "Loading sessions…" and "Resuming session…", and the load error "Couldn't load sessions. Run /resume to try again" (today it goes through m.failed).
6. "Already in this session" has no CC equivalent: CC resumes or does nothing. Remove it (cmd_resume.go:148, resume.go:224).
Fixed: ee12ab17. Notes: "This session is from a different directory" is n/a (sxh resumes any workspace's session through the daemon); `Not resumed · <reason>` and the live-background text are n/a (sessions keep running in sxh-daemon; the toast says so). Ctrl+E archives (session.archive is final in sxh, so `unarchive` is n/a); Ctrl+S shows archived sessions; forks are grouped under the session they came from (→ expand, ← collapse). (2026-12-29: no longer; 2.1.358 lists each fork as a row of its own, §17.) Ctrl+W keeps sxh's worktree filter with Claude Code's hint words. "Searching older sessions…" is n/a (the list is loaded whole).
2.1.351, live side by side (follow351, 2026-12-20; captures/cc-2.1.351/follow351/NOTES.md): a session's rows are its title (the first prompt when nobody named it) and `<age> · [bg ·] <branch> · <size>`, a blank row between two sessions; sessions without a prompt and print runs' sessions are not listed; the whole hint shows at every size, wrapped four columns short of the width; ctrl+a drops the heading and ends every row with ` · <cwd>`; a stopped `--bg` session comes back in auto mode with its prompt as a plain `❯` row. sxh before: no `bg`, no size, empty and `-p` sessions listed, titles `<folder>-<MMDD-HHMM>`, no blank row, a short hint in small panes, heading `All workspaces`, manual mode and a `› from <client>` row after the resume. Fixed in follow351 (resume.go, `session.list {facts}`, cmd/sxh/tui.go, routes_core.go; TestResumePickerRowsAsClaudeCode, TestSessionListFacts, tests/tui TestResumePickerAsClaudeCode). Kept: `ctrl+e to archive` in the hint.

#### /rewind (aliases /checkpoint, /undo)
CC (MessageSelector gve @~34430000, strings at @34435043..34450155):
- The dialog title is "Rewind". Its subtitle is "Restore the code and/or conversation to the point before…", or "Restore the conversation to the point before…" when there is no file history.
- Rows carry "(current)" / "(no prompt)" / "(empty message)" and "No code changes" / "N files changed" / "Code changes unknown". The only hint is esc "go back" (or "cancel"). Empty: "Nothing to rewind to yet.". Cancel records nothing (onClose only).
- The action list shows the 3 code options only when code can be restored; otherwise only "Restore conversation" (`fs?[both,conversation,code]:[conversation]`). Then "Summarize from here" and "Summarize up to here", each an inline input with placeholder "add context (optional)". Then "Never mind".
- The confirm text is "Restore [the conversation ]to the point before you sent this message:", followed by the quoted message and "(<age>)".
- Per-option descriptions: "The conversation goes back to before this message.", "The code will be unchanged.", "The code has not changed (nothing will be restored).", "The code will be restored +A -R in <f> and N other files.", "Messages after this point will be summarized.", "Earlier messages will be summarized. This message and later ones stay as they are.", "The conversation will be unchanged.".
- Warning text: "Restored files go back whole, losing later changes by anyone. Bash changes to other files are not undone." (gCl @152409), or "Files that changed while commands ran can't be restored.".
- Errors: "Failed to restore the code:\n…", "Failed to restore the conversation:\n…", "Failed to restore the conversation and code:\n…\n…", "Message not found.", and `Restored the code, but skipped N files: <reason>. Skipped files were left untouched — run with --debug for the paths.`. While summarizing it shows "Summarizing…".
- On restore it cancels a running turn (onPreRestore → turn.cancel).

sxh:
- cmd_rewind.go:61-63 refuses while busy, with a toast.
- :105-109 shows the code options disabled with the detail "no code changes since".
- :113-117 shows "Files changed since:" and "Not undone by a code restore:".
- :125/:133 record "Rewind cancelled".
- rewind.go:135 hint "Enter to choose · Esc to cancel"; :174 "Nothing to rewind yet: no prompts or file changes in this session.".

Differences to fix:
1. Hide the code options when there are no code changes; do not show them disabled (cmd_rewind.go:97-110).
2. Add the confirm block and the per-option description texts above, and the gCl warning text (in place of :113-117).
3. Give the summarize options the input "add context (optional)" (label shown as `label: value`).
4. Esc and "Never mind" record nothing; drop "Rewind cancelled" (:125, :133).
5. The empty text is "Nothing to rewind to yet." (rewind.go:174). The hint is "esc to go back" (rewind.go:135).
6. While a turn runs, CC interrupts it and restores; sxh refuses (:61-63).
7. Use the error texts above (doRewind :217-258).
Fixed: 0cc408e4. Notes: the code description lists the files (`The code will be restored in a and N other files.`) without the `+A -R` counts (session.checkpoints has no line counts). The list's hint is `Esc to cancel` and the action stage's `Esc to go back` (Esc returns to the list there). A running turn is cancelled (turn.cancel) and the rewind runs once it ended. Skipped files keep Claude Code's sentence and list the paths (no --debug log in sxh). `Summarizing…` is the compaction's progress toast.

#### /skills
CC (skills.js; call `nn`):
- Title "Skills"; subtitle "N skills" or "M of N skills", plus " · sorted by tokens".
- Hints: "/ search", "<esc> close", and when rows exist "<key> sort" (settings:sortByTokens) and "space change". Search field "Search skills…".
- Each row is the name, a status icon, and meta [`locked by <source>` | "reserved name", "name-only"/"user-only", source, `~N tokens` or `< 20 tokens`].
- Space cycles on → name-only → user-invocable-only → off. On close the overrides are written to localSettings `skillOverrides`, and it records `Updated N skills in this project`, "No changes", or `Couldn't save skill settings: <msg>` (all system). While saving, "Saving…".
- Notes: "Skills from MCP servers are in beta", "Plugin skills are managed via /plugin", and the reserved-name note "Settings can't store an entry named …".
- Empty: "No skills yet" with the hint "Create skills in .claude/skills/ or ~/.claude/skills/"; closing then records "Skills dialog dismissed" (system).

sxh:
- dialogs/skills/skills.go:105 has tabs "Skills"/"Commands" with groups and a detail page. :135 summary "N skills · ~X tokens if all were loaded (estimate)".
- No toggling. cmd_skills.go:57-61 always records "No changes".

Differences to fix:
1. Replace the browser with CC's flat searchable list: subtitle, hints, "Search skills…", the meta columns, `~N tokens` / `< 20 tokens`.
2. Add the space cycle (4 states), sort by tokens, and saving `skillOverrides` to the local settings with the records above.
3. Add the empty state "No skills yet" / "Create skills in .sxh/skills/ or ~/.sxh/skills/" → "Skills dialog dismissed".
4. Add the footer notes (MCP beta, plugin, reserved names).
5. Drop the Commands tab, the detail page and the summary line (not in CC).
Fixed: 415b7b49 (worktree-agent-cmd-c). `Skills dialog dismissed` is not kept (owner decision: fullscreen-only).

#### /status
CC: the Settings dialog (xlt @62328839), title "Settings", tabs Status · Config · Usage · Stats, height max(15,min(rows*0.8,30)). Esc records "Settings dialog dismissed" (system).
- Status rows (VNs/qNs @62187237, helpers @29845000-29862000): Version "2.1.337" (version only), Session name (dim "/rename to add a name"), Session ID, Session kind ("interactive"), [tmux session], [Peer address], cwd, then auth rows: "Auth token", "API key" (with " · not in use"), "Anthropic base URL"/"API provider".
- After a gap: Model (with " · <m> in plan mode" when set), IDE, MCP servers as `N connected, N need auth, N pending, N disabled, N failed · /mcp` (comma-separated, coloured), "Setting sources" (names such as "User settings", "Project local settings", "Enterprise managed settings (file)"), "Auto mode server" ("Enabled"/"Disabled"). Then diagnostic warnings, e.g. "Instruction files will impact performance: …".

sxh:
- host.go:75 Version "sxh X (daemon Y)"; :86-89 "Provider"; :95-96 "Permission mode"; :105-106 "Features"; :108-113 "Daemon", "Attached as", "Client ID", "Capabilities".
- cmd_status.go:159-195 MCP "N server(s) · N connected · … · /mcp", "Instruction files N loaded of M", "Memory files N · /memory".
- cmd_status_tabs.go has no Stats tab. cmd_config.go:704-708 records nothing on close.

Differences to fix:
1. The Version value is the version only (host.go:75).
2. Add a "Session kind: interactive" row after Session ID.
3. Remove the Permission mode, Instruction files, Memory files, Daemon, Attached as, Client ID and Capabilities rows. Use CC's diagnostics list format for warnings (e.g. "Instruction files will impact performance: N files, X chars in total > …").
4. MCP value: `N connected, N need auth, N pending, N disabled, N failed · /mcp`. Drop the "N server(s)" lead-in and use commas (cmd_status.go:163-180).
5. Add "Auto mode server: Enabled|Disabled". Show the base URL row ("Anthropic base URL") when it is known.
6. Add the Stats tab (see /usage).
7. Closing /status, /usage or /stats records "Settings dialog dismissed" as a system record, treated like the other system dismissals sxh keeps.

Fixed: 526d8bc6. Version only; Session kind `interactive`; base URL row named after the provider (`Anthropic base URL` for an Anthropic provider, `OpenAI base URL` for an OpenAI-compatible one; vendor default URLs hidden, as Claude Code shows it only when set); MCP `N connected, N need auth, N pending, N disabled, N failed · /mcp`; `Auto mode server: Enabled|Disabled`; the Provider, Permission mode, Instruction/Memory files, Features, Daemon, Attached as, Client ID and Capabilities rows removed; `System diagnostics` with Claude Code's instruction-file warnings (and sxh's missing-profile line); Stats tab added. Point 7: owner decision, "Settings dialog dismissed" dropped in fullscreen.

#### /statusline
CC: a prompt command (@nfd i8n): progressMessage "setting up statusLine"; allowedTools Agent, Read(~/**), Edit(~/.claude/settings.json); disableModelInvocation. The prompt sent is `Create an Agent with subagent_type "statusline-setup" and the prompt "<args or 'Configure my statusLine from my shell PS1 configuration'>"`. In safe mode the prompt is "Tell the user: /statusline is unavailable in safe mode. … To set up a status line, <unset CLAUDE_CODE_SAFE_MODE|restart without --safe-mode>, then run /statusline again.\n\nDo not run the statusline-setup agent and do not edit any settings files. Simply inform the user."
sxh: cmd_statusline.go:56-73 is a local command `[command|off]`: a "Status line" info pane, and records "Status line command saved to …" / "…removed from …". sxh already has the statusline-setup agent (internal/application/agents_builtin.go).
Differences to fix:
1. Make /statusline a prompt command that sends the prompt above (Agent tool, subagent_type statusline-setup), with the same allowed tools (Edit(~/.sxh/settings.json)), the progress message, and the safe-mode text. Remove the pane and the `<command>|off` handling.
Fixed: 48b57c76. Substitutions: `Edit(~/.sxh/settings.json)`; safe mode says "restart without --safe-mode". The allowed tools ride on turn.submit `{command: {allowed_tools}}` (daemon feature `command_allowed_tools`, turn-scoped allow rules inherited by the turn's subagents). The progress message is not shown (sxh shows `❯ /statusline` like other prompt commands).

#### /terminal-setup
CC: local-jsx; onDone(text) prints the result under the command (sCc @26930350; module termmod.js).
- iTerm2 (macOS): turns on clipboard access (`Turned on "Applications in terminal may access clipboard" in iTerm2` or "iTerm2 clipboard access is already on"), then "Shift+Enter is natively supported in iTerm2.\n\n<h>".
- Native terminals (ghostty, kitty, iTerm2, WezTerm, Warp, Windows Terminal): "Shift+Enter is natively supported in <T>.\n\n<h>". <h> is "No configuration needed. Just use Shift+Enter to add newlines." Inside tmux, <h> is instead the extended-keys block "Inside tmux, Shift+Enter also needs these lines in ~/.tmux.conf:\n  set -s extended-keys on\n  set -as terminal-features 'xterm*:extkeys'\nThen run tmux source-file ~/.tmux.conf, detach and reattach, and restart Claude Code."
- Old Windows Terminal: "Shift+Enter needs Windows Terminal 1.25 or later…".
- Unsupported terminals: "Terminal setup can't run from <T>.\n\nThis command sets up Shift+Enter for multi-line prompts.\nYou can already use backslash (\\) + return to add newlines.\n\nTo set up the shortcut (optional):\n1. Exit tmux/screen temporarily\n2. Run /terminal-setup directly in one of these terminals:\n   • IDE: VSCode, Cursor, Devin Desktop, Zed\n   • Other: Alacritty\n3. Return to tmux/screen - settings will persist\n\niTerm2, WezTerm, Ghostty, Kitty, Warp, and Windows Terminal support Shift+Enter natively." followed by the tmux block.
- It installs settings in VSCode/Cursor/Devin keybindings.json (with a .bak backup: "Installed <IDE> terminal Shift+Enter key binding", "…already configured", "See <path>"), plus scroll sensitivity 3 and gpuAcceleration off. Also Alacritty (`[[keyboard.bindings]]`), Zed keymap, and Apple Terminal (Option as Meta, bell off). Results go to `shiftEnterKeyBindingInstalled`.

sxh: cmd_terminal_setup.go:24-80 is an info pane ("Terminal setup"), with its own texts and "sxh does not change terminal or tmux settings itself."
Differences to fix:
1. Replace the pane with CC's onDone text flow and exact texts (above; "Claude Code" → "sxh").
2. Implement the installers (VSCode/Cursor/Devin keybindings, scroll sensitivity and GPU settings, Alacritty, Zed, Apple Terminal, iTerm2 clipboard) with their messages and backups.
Fixed: ccf84b34. Substitution: "Claude Code" → "sxh" (tmux block). The description is a getter (`Describe`), as Claude Code's. Results are kept in ~/.sxh.json (`shiftEnterKeyBindingInstalled`, `optionAsMetaKeyInstalled`). Zed: a new keymap block is appended (Claude Code edits the Terminal block in place when present).

#### /theme
CC (picker y$t @56613544, call @62582512; arguments are ignored):
- Title "Theme", subtitle "Choose the text style that looks best with your terminal".
- Options: Auto (match terminal) / Dark mode / Light mode / Dark mode (colorblind-friendly) / Light mode (colorblind-friendly) / Dark mode (ANSI colors only) [value dark-ansi] / Light mode (ANSI colors only), then custom themes (meta "custom" or "from <plugin>"), then "New custom theme…". The current theme is marked with a success icon.
- Preview diff: demo.js, "Hello, World!" → "Hello, Claude!".
- Syntax line: `Syntax theme: <name>[ (from <src>)] (ctrl+t to disable)`, or "Syntax highlighting disabled (ctrl+t to enable)", or "Syntax highlighting enabled". ctrl+e "edit" on a custom theme.
- Records: `Theme set to <value>`, `Using custom theme "<name>"`, or `Couldn't save Theme: <reason>` (system). Esc with nothing saved records "Theme picker dismissed" (system).
- "New custom theme…" opens an in-app editor (name step "New custom theme" or "Fork <name> to your themes", then a colours step), which ends with `Saved custom theme "<n>", not in use` or `Using custom theme "<n>"`.

sxh:
- cmd_theme.go:33-44 accepts `[name]`; :144 "Unknown theme …".
- :131 Esc records "Theme set to <current>".
- themepick.go:47 uses the value "ansi16"; :318-320 "Syntax highlighting on (ctrl+t to disable)".
- cmd_theme.go:193-204 "New custom theme" writes a template file: "Created …".
- No ctrl+e.

Differences to fix:
1. Esc must record "Theme picker dismissed" as a system record (cmd_theme.go:128-131).
2. The ANSI value is "dark-ansi", so the record reads "Theme set to dark-ansi" (themepick.go:47).
3. Custom theme choice records `Using custom theme "<name>"`; save failure records `Couldn't save Theme: <reason>`.
4. Syntax line `Syntax theme: <name> (ctrl+t to disable)` (themepick.go:316-320).
5. Ignore arguments (drop ArgHint and "Unknown theme").
6. ctrl+e edits a custom theme. Replace the template file with CC's in-app editor and its records.

Fixed: 2df82ee0. Points 2-6. Point 1: owner decision, "Theme picker dismissed" dropped in fullscreen. Preview text keeps "Hello, sxh!" (substitution); a custom theme's setting value is its file slug.

#### /usage (aliases /cost, /stats)
CC (call @62372281):
- Opens the Settings dialog: /usage and /cost on the Usage tab (/cost with openedForCost), /stats on the Stats tab.
- The Usage tab has a "Session" section. It is a dim text block (But @15971508): "Estimated cost:        $X", optionally "Mods' model calls: …", "Total duration (API):  …", "Total duration (wall): …", "Total code changes:    N lines added, N lines removed", then "Usage by model:" with lines `<model>:` padded to 21 + `  N input, N output, N cache read, N cache write ($x)` (or "Usage:                 0 input, …"), then "Prompt cache (main):   …".
- Then plan usage (n/a, Anthropic service), or "Spend limit · Shown once your gateway reports one". Hints ←/→ tabs, esc close.
- The Stats tab: "Loading your Claude Code stats…" / "Couldn't load stats"; Esc records "Stats dialog dismissed" (system).

sxh:
- cmd_usage.go:50-62 is a separate "Usage" pane with tabs Session / All sessions.
- usageview.go:332 "Total cost"; a table layout.
- The Settings Usage tab (cmd_status_tabs.go:30-35) is a short summary ("Cost", "Input tokens", …, "/usage shows the full report").
- No Stats tab; /stats opens the same pane.

Differences to fix:
1. /usage, /cost and /stats open the Settings dialog on Usage / Usage / Stats.
2. The Usage tab shows CC's "Session" block with the exact labels and padding: "Estimated cost:" (not "Total cost"), "Usage by model:", "Prompt cache (main):"; and "Spend limit · Shown once your gateway reports one".
3. Add the Stats tab with its loading and error texts, and the "Stats dialog dismissed" record.
4. Remove the separate pane, the "All sessions" tab, and the summary lines from cmd_status_tabs.go.

Fixed: 526d8bc6. /usage and /cost open Settings on Usage, /stats on Stats. Usage: bold `Session` over the dim block with Claude Code's labels and padding (`Estimated cost:` with W6 format and "costs may be inaccurate due to usage of unknown models" / "at your organization's configured rates", `Usage by model:` padded to 21, `Usage:  0 input…` when empty, `Prompt cache (main):` with requests and cache share, or "no prompt caching reported by the API"), then `Spend limit · Shown once your gateway reports one`. Stats (runtime.usage {stats: true}): heatmap, `All time · Last 7 days · Last 30 days` cycled with r, Favorite model / Total tokens, Sessions / Longest session, Active days / Longest streak, Most active day / Current streak, token line, fun fact, then Models (Tokens per day chart and per-model shares) in the same scrolling page; `Loading your sxh stats…`, `Couldn't load stats`, `No stats yet`. Separate pane, All sessions tab and summary removed. "Stats dialog dismissed": owner decision (fullscreen). Plan usage: n/a (Anthropic). Data limit: the daemon keeps no per-request cache misses or TTL, so the prompt cache line stops at requests and hit share; ctrl+s screenshot copy (PNG) is n/a.

#### /vim
CC:
- The only /vim is the stub F2n("vim","Editor mode"), enabled only when gate tengu_maple_sundial is on (default false, `S("tengu_maple_sundial",!1)` @14261721).
- Gate on: it opens the Settings dialog on Config with the suggestion line `/vim moved → Editor mode in /config` above it. On close it records that same text (call @63953241).
- Gate off: no command, so the generic `Unknown command: /vim` (@33557916).
- Editor mode lives in /config: "Editor mode", options normal/vim.

sxh: cmd_vim.go:16-29 toggles vim and shows a toast "Editor mode set to vim · Esc for NORMAL, i for INSERT", saving editorMode.
Differences to fix:
1. Replace the toggle with CC's behaviour: the redirect `/vim moved → Editor mode in /config` and open /config on Config (gate on), or unknown command (gate off). Pick one; the default-gate build gives "Unknown command: /vim". This needs an owner decision on which gate state to mirror.

Fixed: 9c912557. Owner decision 2026-12-09: keep the gate-on stub, hidden, description `Editor mode moved to /config`, Settings on Config under the suggestion line `/vim moved → Editor mode in /config`, recorded on close. Editor mode stays the Config row `editor`.

#### /agents
CC (@14663599): local, hidden. It prints a text result (`⎿` under `❯ /agents`, kept as local-command-stdout):
"The /agents wizard has been removed.\n\nAsk Claude to create or update subagents for you (e.g. \"create a code-reviewer subagent that ...\"),\nor edit the files directly:\n  • .claude/agents/       (this project)\n  • ~/.claude/agents/     (all projects)\n\nDocs: https://code.claude.com/docs/en/sub-agents"
sxh: cmd_agents.go:52-56 opens an Agents dialog (session tree and definitions), with its own description.
Differences to fix:
1. Make /agents hidden and print that text, with "Claude" → "sxh"/"the model", `.sxh/agents/` and `~/.sxh/agents/`, and the docs line adapted or dropped. The Agents dialog has no CC equivalent.
Fixed: 9f30e8e0. Substitutions: "Ask Claude" → "Ask the model", `.sxh/agents/`, `~/.sxh/agents/`; the docs line is dropped (no sxh page). The Agents dialog was removed (no other command used it; the hub has its own views).

#### /exit (alias /quit)
CC (call @65051589):
- In a background session it detaches.
- Otherwise, an active worktree shows the "Exiting worktree session" dialog. Background work shows "Background work is running" / "The following will stop when you exit:" with Exit and stop tasks / Move to background and exit / Stay. Unsent feedback drafts show a nudge.
- Then it records a random goodbye from ["Goodbye!","See ya!","Bye!","Catch you later!"] as `⎿  <msg>` and exits.
- After exit, stderr shows a dim block: "", "Resume this session with:", "claude --resume <id>", "" (the hint and the command on separate lines).

sxh:
- cmd_exit.go:14-16 / host.go:36 quit at once, with no goodbye line (the detach design is the owner's STANCE-02).
- cmd/sxh/tui.go:620 prints one line, `Resume this session with: sxh --resume <id>` plus " (still running)", and a "keeps running" line.

Differences to fix:
1. Record the random goodbye (`⎿  Goodbye!` etc.) under `❯ /exit` before quitting (cmd_exit.go:14).
2. Resume hint format: dim, a blank line, "Resume this session with:" and the command on its own line, then a blank line (cmd/sxh/tui.go:613-627). The " (still running)" and "keeps running" lines are sxh additions under the detach design; keep them only if the owner confirms.
3. The guard dialogs (worktree, background work) are not applicable while sxh detaches (owner decision STANCE-02).

Fixed: 266e514a (worktree-agent-cmd-a): 2, the resume hint as Claude Code's dim block. 1 is not a difference: Claude Code records the goodbye with display "skip" (group 2 below), so nothing is recorded. The " (still running)" suffix and the "keeps running" line stay (owner decision 2026-12-09: an approved deviation, docs/differences-from-cc.md §9). 3 owner decision.

## 7. Behaviour, group 2 (research findings)

#### /effort
CC:
- Typed `/effort <level>` calls LJe and records "user": ``Set effort level to ${l}${suffix}: ${desc}``.
  - Typed levels are saved as the default, so the suffix is ` (saved as your default for new sessions)`. ` (this session only)` and the organisation variant also exist.
  - desc comes from $9a: low "Quick, straightforward implementation with minimal overhead"; medium "Balanced approach with standard implementation and testing"; high "Comprehensive implementation with extensive testing and documentation"; xhigh "Deeper reasoning than high, just below maximum (on supported models)"; max "Maximum capability with deepest reasoning. May use excessive tokens resulting in long response times or overthinking. Use sparingly for the hardest tasks."
- `auto` (or `unset`): `Effort level set to auto`. `med` is an alias of medium.
- An unknown argument gives `Unknown option: X. Options: low, medium, high, xhigh, max, auto`.
- `current` / `status` gives `Current effort level: high (<desc>)`, `Effort level: auto (currently high)` or `Effort level: auto`.
- `help`, `-h`, `--help` print the rUr text: `Usage: /effort [low|medium|high|xhigh|max|auto]\n\nEffort levels:\n- low: Quick, straightforward implementation\n- medium: Balanced approach with standard testing\n- high: Comprehensive implementation with extensive testing\n- xhigh: Extended reasoning with thorough analysis (on supported models)\n- max: Maximum capability with deepest reasoning (on supported models)\n- auto: Use the default effort level for your model`.
- Errors: `Couldn't set effort level: …`; `Not applied: CLAUDE_CODE_EFFORT_LEVEL=…`; `Effort is fixed on <model>`.
- No argument opens the slider (vo). Title `Effort`. A header row `Faster … Smarter`, a 42-column `─` track with a bold `▲` under the chosen level, then the labels `low medium high xhigh max`.
  - The chosen label is bold in its colour (low warning, medium success, high permission, xhigh shimmer, max rainbow); the others are dim.
  - With max selected, the dim max warning shows below.
  - Bindings: Enter `save` (or `use this session only` when the level is unchanged), ←/→ `adjust`, `s` `use this session only`.
  - The slider has no "Default" cell; it opens on the current level, else the model default.
  - Enter always applies and records the Set… message. Esc records "user" `Cancelled`. `Kept effort level as X` only appears when the cache-warning confirm is cancelled.

sxh:
- Typed level calls session.configure and shows a toast `Set effort to X · applies from the next turn`. It is not saved as a default and not recorded (`cmd_model.go:96-111`, `:560`). It also accepts `default`.
- The dialog (`modelpick.go:676-755`) has a "Default" cell, a subtitle "How hard the model thinks…", a `◉ X effort ←/→ to adjust` line and the hint `Enter to apply · Esc to cancel`. Esc and Enter-on-same give the toast `Kept effort as x`.
- It also shows its own toasts: "…does not support effort levels" and "sxh-daemon reports no effort levels".

Differences to fix:
1. Typed level: record "user" ``Set effort level to <l> (saved as your default for new sessions): <$9a desc>`` and persist `effortLevel`. Drop the toast (`cmd_model.go:111,560`).
2. `auto` / `unset` → `Effort level set to auto` (saved). `med` is an alias. Drop the `default` alias.
3. Unknown argument → `Unknown option: X. Options: low, medium, high, xhigh, max, auto`.
4. Add `current`/`status` and `help`/`-h`/`--help` with the exact texts above.
5. Replace `modelpick.Effort` with CC's slider: Faster/Smarter header, ─ track with ▲, coloured labels, max warning, no Default cell, bindings `Enter to save` (or `use this session only`) · `←/→ to adjust` · `s to use this session only`.
6. Slider Esc records "user" `Cancelled` (not the toast `Kept effort as …`). Enter on an unchanged level applies and records like any other.

Fixed: 62f16b0d. All six points. Effort is saved per model (modelSettings.<id>.effortLevel); max is never saved (session only), as in Claude Code.

#### /exit (alias /quit)
CC:
- Calls `onDone(<random "Goodbye!"|"See ya!"|"Bye!"|"Catch you later!">, {display: ITa()?"user":"skip"})`. Normally that is "skip", so nothing is recorded.
- With background tasks or a worktree it first shows a dialog: "Background work is running" / "The following will stop when you exit:" with options "Exit and stop tasks" / "Move to background and exit" / "Stay". A worktree dialog and a session-drafts dialog also exist.
- In a background session it detaches without text, and the description becomes "Detach from this background session (it keeps running)".

sxh: `cmd_exit.go:14` just exits (detach). The session keeps running in sxh-daemon, which is the same as CC's background-session detach.

Differences to fix: matches. The tasks, worktree and drafts dialogs do not apply, because sxh's daemon keeps tasks running.

Confirmed (worktree-agent-cmd-a): no goodbye record; the resume hint is in 266e514a.

#### /export
CC:
- The menu is titled `Export conversation`, with `Copy to clipboard` ("Copy the conversation to your system clipboard") and `Save to file` ("Save the conversation to a file in the current directory").
- The file-name input is labelled `File name`; Esc goes back. Overwrite: `Overwrite this file?` (warning colour), "A file with this name is already there." plus the dim path, `No, change the name` focused first, `Yes, overwrite`.
- Results are "user": `Conversation exported to <path>`; `Couldn't export conversation: …`; Esc `Export cancelled`.
- Clipboard results are ``Conversation ${how}${hint}`` with: native "copied to clipboard"; tmux "copied to tmux buffer · paste with prefix + ]"; osc52 "sent to your terminal's clipboard · if paste fails, /export to a file"; none "not copied to clipboard · /export to a file instead".
- The content is always the plain-text render (JXt), whatever the file extension.

sxh: `cmd_export.go` matches the texts and the flow.

Differences to fix:
1. `exportFormat` (`cmd_export.go:97`) writes markdown or jsonl for `.md` / `.jsonl`. CC always writes the plain text.
2. `exportClipboardText` (`:252`) lacks the "none" case `Conversation not copied to clipboard · /export to a file instead`.

Fixed: 266e514a (worktree-agent-cmd-a), both.

#### /fast
CC:
- The panel is titled `↯ Fast mode`, with the subtitle `High-speed mode for <model>. Billed at a higher rate. Separate rate limits apply.`
- The row reads bold `Fast mode`, then `ON ` / `OFF`, then dim `2x <model> standard price` (A6s), followed by the docs link.
- Esc records "sys" `↯ Kept Fast mode ON` / `Kept Fast mode OFF`. Apply records "user" ``↯ Fast mode ON[ · model set to `X`] · 2x … standard price[ (this session only)]`` or `Fast mode OFF`.
- While working it shows dim `Applying fast mode…`. Typed `on`/`off` first shows `Turning fast mode on…` / `Turning fast mode off…`; cancelling gives `Fast mode unchanged (cancelled)` ("sys").
- Errors are "sys": `Couldn't change fast mode. Try again.`

sxh: `cmd_fast.go` matches the texts.

Differences to fix:
1. The Esc record (`cmd_fast.go:183`) must be recSystem, not recUser.
2. The panel row (`:141-147`) lacks the dim `2x <model> standard price` after ON/OFF.
3. There is no `Applying fast mode…` / `Turning fast mode on|off…` progress, and no `Fast mode unchanged (cancelled)`.
4. A failed session.fast_mode becomes a toast (`:100`). CC records "sys" `Couldn't change fast mode. Try again.`

Fixed: 37358869. All four points.

#### /feedback and /bug (share)
CC:
- /feedback: ZUe picks a mode. With a gateway, no Anthropic credentials or a third-party provider (sxh's case) it uses **bundle** mode, which writes a local archive.
- The dialog is titled `Submit feedback / bug report`.
  1. Multiline input `Describe the issue`. Empty input gives "Describe the issue first."
  2. Scope: `How much session history should we include?` with "This session only" / "This session + the last 24 hours" / "This session + the last 7 days".
  3. Consent: `An archive will be saved to disk containing:` listing the description, `- Environment info: <platform>, <terminal>, v<ver>`, git metadata, `- Session transcript: …`, and `- Recent error messages: up to the last 100 since you launched Claude Code (may include file paths)`. Footer "Nothing leaves this machine until you send the bundle file. Secrets (API keys, tokens, credentials) are redacted before writing." Options `No, edit the report` / `Yes, save it`.
  4. `Saving bundle…`, then `✓ Feedback bundle saved`, `Bundle: <path>`, `Reference ID: <id>`, "Send this file to your Anthropic account representative or attach it to your support request.", and a Close option.
- Records "sys" ``Feedback bundle saved to `<path>` ``. Esc records "sys" `Feedback cancelled`.
- /bug (alias /share, "Report a bug or share your session") is a separate command: a queue of drafted reports (Anthropic service), otherwise the same report flow.

sxh: `cmd_feedback.go:52-87` is its own "Feedback" menu (issues URL, "Write a diagnostics bundle" with no conversation content, Close). /bug is an alias. Closing records "(no content)" as a user record (`:49`).

Differences to fix (owner decision: CC's bundle includes the transcript):
1. Adopt CC's bundle-mode flow and texts above, with "Anthropic account representative" adapted.
2. Esc should record "sys" `Feedback cancelled`, not an empty user record.
3. Success should record "sys" ``Feedback bundle saved to `<path>` ``.
4. /bug: the drafts queue and share upload are n/a (Anthropic service).
Fixed: 2ee0157f. Substitutions: ~/.claude → ~/.sxh (`~/.sxh/feedback-bundles/`), "Claude Code" → "sxh" (recent errors line, and the `sxh-` bundle prefix for Claude Code's `cc-`); "Send this file to your Anthropic account representative or attach it to your support request." becomes "Attach this file to your issue at https://github.com/jymchng/sxh/issues." The archive is a zip with feedback.json `{"content": "<report JSON>"}`: description, platform, terminal, versions, git metadata, this session's conversation (and the project's other sessions of the last 24 h / 7 days), and recent turn errors, secrets redacted. /bug's drafts queue and /share's upload: n/a (Anthropic services); /bug (alias /share) runs the same report.

#### /focus
CC (fullscreen branch): toggles `briefTranscript` and records "sys" `Focus view enabled` / `Focus view disabled` (confirmed in capture: `⎿ Focus view enabled`).

sxh: `cmd_focus.go:53` shows a toast only.

Differences to fix:
1. Replace the toast with `m.record("focus", "", "Focus view enabled|disabled", recSystem, toastFallback(...))`.

Fixed: 14895386 (worktree-agent-cmd-a).

#### /fork
CC (fleet variant A9n, "Copy this conversation into a new background session…", `[prompt]`):
- Shows dim `Forking…`, then records one "sys" line ``hNs: [state, name, short-id, chips].join(" · ")``.
  - state: `session running` (with a prompt) or `session waiting for a prompt`.
  - short-id: 8 hex characters.
  - chips: `edits this checkout` / `runs in the origin tree`.
- Errors: `Nothing to fork yet. Send a message first.`; ``Couldn't fork: ${err}. This session is unaffected; try again.``
- The non-fleet variant C9n (`<directive>`) records "sys" `Usage: /fork <directive>` or ``${tP} forked <name> (<id4>)``.

sxh: `cmd_branch.go:94-150` pushes a two-line notice (`session idle · fork · <12 chars>` plus `Forked this conversation. Continue it with /resume <id>.`, or `session <status> · …` plus `The fork works in the background…`). It records nothing; errors are toasts or notices.

Differences to fix:
1. Record a single "sys" line `session waiting for a prompt · <name> · <8-char id>` or `session running · <name> · <8-char id>`. Drop the second line and "session idle".
2. Show dim `Forking…` while working.
3. With an empty conversation, record `Nothing to fork yet. Send a message first.`
4. Failures record ``Couldn't fork: <err>. This session is unaffected; try again.``

Fixed: 2b8c010f (worktree-agent-cmd-a), all four; with messaging the model is told how to reach the copy (Claude Code's metaMessages, ListAgents and SendMessage), in this branch's last commit.

#### /goal
CC:
- No argument opens a panel; closing it is "skip".
  - Active goal: title `Goal active` or `Goal paused`. Subtitle `running <largest unit only> · N turns · X tokens`; turns and tokens appear only when greater than 0.
  - Rows `Goal: <cond>`, `Claude's reason: …` (when paused) and `Last check: …`. Footer dim `/goal clear to stop this goal early`, or when paused `Your next message continues the goal, and /goal clear ends it.`
  - After an achieved goal: title `Goal`, the stats subtitle, `✔ Goal achieved` with the condition, then `/goal <condition> to set another goal`.
  - Otherwise: `No goal set` with the hint `/goal <condition> to set one`.
- `clear|stop|off|reset|none|cancel` records "sys" `Goal cleared: <cond>` or `No goal set`.
- More than 4000 characters records "sys" `Goal condition is limited to 4000 characters (got N)`. Hook or trust gate errors are "sys". Set gives `Goal set: X` and starts a query.

sxh: `cmd_loop.go:138-180` and `dialogs/goal.go:57-115`.

Differences to fix:
1. Panel title `Goal active`/`Goal paused`, subtitle starting `running <largest unit only>`, rows `Goal:` / `Claude's reason:` / `Last check:`, CC's footers. Drop `○ Working toward the goal` and `/goal clear to stop · /goal <condition> to replace it`.
2. Show no cleared or failed last-goal state (only achieved). The empty hint is `/goal <condition> to set one`.
3. Elapsed time shows its largest unit only (not `1m 20s`).
4. Accept all six clear words. Record "sys" `No goal set` instead of the toast `No goal is set`.
5. Length and other set errors are "sys" records with CC's text, not `/goal failed:` toasts.

Fixed: a48d7a07 (worktree-agent-cmd-a), all five; "Claude's reason" reads "The model's reason".

#### /help
CC:
- `/help <cmd>` records displayOnly: `/name <argHint>`, the description, `Also: /alias`, `Docs: https://code.claude.com/docs/en/commands`.
- Tabs General / Commands / Custom commands.
- General: "Claude understands your codebase, makes edits with your permission, and runs commands — right from your terminal.", then (when there are at least 44 rows) dim `New here? Run /powerup to learn the features most people miss.`, then bold `Shortcuts`.
- Commands: a search field focused on open, items `/name` with the description (no argument hint), sorted, `No commands match "<q>"`.
- Custom, when empty: `No custom commands yet` with the hint `Add a command as a SKILL.md file in .claude/skills/<name>/`.
- Footer `For more help: https://code.claude.com/docs/en/overview`, and with at least 44 rows dim `Something else? Use /feedback to report bugs or request features.` Esc reads `Esc to close` (`Esc to clear` while searching). The close text is dropped in fullscreen.

sxh: `cmd_help.go:17` ignores the argument. `dialogs/help.go:21,103-145` has its own intro, no search, `name argHint` plus the description on two lines, and the empty text "No custom commands or skills in this workspace".

Differences to fix:
1. Implement `/help <cmd>` usage output (displayOnly record).
2. General text → "sxh understands your codebase, …". Add the `/powerup` line only if sxh has /powerup.
3. Commands tab: search-first list, `/name` with the description, `No commands match "<q>"`.
4. Custom empty text: `No custom commands yet` + `Add a command as a SKILL.md file in .sxh/skills/<name>/`.
5. Add the `Something else? Use /feedback…` line when there are at least 44 rows. HelpDocs is an allowed substitution.
Fixed: 86283a3b (worktree-agent-cmd-c).

#### /hooks
CC:
- List: title `Hooks`, subtitle `N hooks on M events` (or `no hooks yet`). Dim `This menu is read-only. To add or change a hook, edit settings.json or ask Claude. Learn more` (link to the hooks docs).
- Event headings: bold event plus dim lowercased summary.
- Rows `[User]` (or `[Project]`, `[Local]`, `[Plugin]`, `[Session]`, …) with the command and meta of plugin name, matcher (omitted when empty) and type.
- A last item `All events` opens `Hook events`: `N events · K with hooks`, rows `N hooks` with the description.
- Detail: title `Command hook` (or Prompt / Agent / HTTP / MCP tool / Script hook), subtitle ``${event} · ${matcher|"matches everything"}``, rows `Source: User settings (~/.claude/settings.json)`, `Plugin`, `Status message`. Then a dim `Command` label with the command, and dim `To change or remove this hook, edit ~/.claude/settings.json or ask Claude.` (plugin, session and policy variants exist).
- Esc gives `Hooks dialog dismissed` (dropped in fullscreen).
- With `disableAllHooks`: subtitle `off · N hooks not running`, plus "While hooks are off, no hook command runs, the status line isn't shown, and tools run without hook checks." and `To turn hooks back on, remove "disableAllHooks" from settings.json or ask Claude.`

sxh: `dialogs/hooks/hooks.go` (golden files `hooks-list_120x40`, `hooks-detail_120x40`).

Differences to fix:
1. List: add the read-only line with `Learn more`, the dim event summary, the `All events` screen and the `[Local]`/`[Session]` labels. Drop the `(all)` meta for an empty matcher.
2. Detail: title `<Type> hook`, subtitle `<event> · <matcher|matches everything>`, `Source:` row with CC's description, `Command` section, CC's "To change or remove this hook, edit ~/.sxh/settings.json or ask the model." Remove Scope / Type / Timeout and the "Back to the hook list" option.
3. Add the disableAllHooks state.
Fixed: 2efa0498, 0d7c6490 (worktree-agent-cmd-c).

#### /init
CC: a prompt command (progress "analyzing your codebase"). The prompt is Zps: "Please analyze this codebase and create a CLAUDE.md file, which will be given to future instances of Claude Code to operate in this repository. What to add: 1. Commands… 2. High-level code architecture… Usage notes: …". It ends by requiring the prefix ``` # CLAUDE.md\n\nThis file provides guidance to Claude Code (claude.ai/code) when working with code in this repository. ```. There are no toasts.

sxh: `cmd_init.go:41-48` shows toasts `Asking the model to write <target>` / `<target> exists: …`. The daemon prompt (`internal/instructions/init_prompt.go`) is its own wording, targets AGENTS.md and has no fixed prefix.

Differences to fix:
1. Remove the two toasts.
2. The prompt text should be CC's Zps with the substitutions (file name as the owner decides, "Claude Code" → "sxh"), including the required file prefix.
Fixed: 9f30e8e0. Substitutions: owner decision AGENTS.md ("a CLAUDE.md" → "an AGENTS.md"), "Claude Code" → "sxh"; the required prefix is "# AGENTS.md\n\nThis file provides guidance to sxh when working with code in this repository." (the `(claude.ai/code)` aside is dropped). The progress message is not shown.

#### /keybindings
CC (local):
- Creates `~/.claude/keybindings.json` if absent, as plain JSON `{"$schema": "https://www.schemastore.org/claude-code-keybindings.json", "$docs": "https://code.claude.com/docs/en/keybindings", "bindings": [<defaults>]}`, and opens the editor.
- Records `Created <path> with template. Opened in your editor.` or `Opened <path> in your editor.`. With an editor error: `Created <path>. <err>` / `Your keybindings are in <path>. <err>`.
- When disabled: `Custom keybindings are turned off in this environment.`
- It has no problems pane; warnings go to the debug log.

sxh: `keybindings.go:131-160` shows a problems pane first (an extra), writes a commented JSONC template with `"version": 1` (`keymap/template.go:100`), records nothing, and reports errors as toasts.

Differences to fix:
1. Record the CC result lines.
2. Template as CC's JSON with `$schema`, `$docs` and the full default `bindings` (owner decision if comments are kept).
3. Open the file directly. The problems pane is not in CC.

## 8. Bundled skills (group F)

Fixed on branch `worktree-agent-cmd-f`. Claude Code 2.1.337's bundled
skills ship in sxh-daemon (`internal/bundledskills`, wired in
`internal/extensions/module/bundled.go`): `commands.list` lists them with
`kind: "skill"`, `scope: "bundled"`, the menu text and aliases;
`skills.list` gives the model's description and when-to-use; the model's
skill listing and the `Skill` tool have those without
disable-model-invocation, in Claude Code's registration order after the
user's skills. Prompts were captured from Claude Code 2.1.337 itself
(print mode, no arguments and with arguments) and are golden-tested
(`internal/bundledskills/testdata/cc`). Substitutions: "Claude Code" →
"sxh", `~/.claude` → `~/.sxh`, `.claude/` → `.sxh/`, "Claude" the
assistant → "the model", the `claude` command → `sxh`. Kept as written
(names of Anthropic products and files, not the assistant): claude.ai,
Claude in Chrome, Claude desktop app, `.claude-plugin/`,
`@anthropic-ai/claude-code`, `claude-code-guide` (sxh has that agent),
`claude-api` (/doctor's prompt-audit hands off to it).

| Skill | Menu text | Hint | Aliases | Model may invoke | Notes |
|---|---|---|---|---|---|
| /dataviz | Chart and dashboard design guidance | | | yes | files (references, scripts) extracted per daemon run |
| /update-config | Change settings: hooks, permissions, environment variables | | | yes | allowed tools Read; `[hooks-only]` variant; full settings JSON schema inline, as Claude Code sends it |
| /verify | Try your change and report if it works | | | no | files (examples) |
| /debug | Turn on debug logging and investigate problems | [issue description] | | no | turns on `~/.sxh/debug/<session>.txt` (daemon log records of the session); daemon section names sxh-daemon's lock and `daemon.log` |
| /simplify | as Claude Code | [<target>] | | yes | Agent-tool variant, or the single-pass one when the session's model has no Agent tool |
| /batch | as Claude Code | <instruction> | | no | usage text without arguments; non-git text outside a repository |
| /fewer-permission-prompts | Pre-approve safe read-only commands based on your usage | | | yes | `.sxh/settings.json` |
| /doctor | as Claude Code | [prompt-audit [<path>]] | checkup | no | survives the kill switch; notice `/status checks your setup if the model can't be reached`; replaces the TUI's local /doctor pane and turn (`cmd_doctor.go`, `dialogs/doctor` removed); the local health checks are `sxh doctor`'s, which the prompt has the model replicate from local data |
| /loop | Repeat a prompt or command on an interval (e.g. /loop 5m /foo) | [interval] [prompt] | proactive | yes | replaces the TUI's local /loop (`schedule.create`) and its loops pane, both removed (owner decision 2026-12-09: Claude Code has no loops pane); the model schedules with CronCreate / ScheduleWakeup; `<<autonomous-loop>>` and `<<loop.md>>` sentinels expanded when they fire; loop.md from `.sxh/loop.md`, then `~/.sxh/loop.md` |
| /run | as Claude Code | | | yes | files (examples) |
| /run-skill-generator | as Claude Code | | | no | files (template, examples) |

Kill switch: `disableBundledSkills` / `CLAUDE_CODE_DISABLE_BUNDLED_SKILLS`
(`SXH_DISABLE_BUNDLED_SKILLS`) removes all but /doctor, as Claude Code's.
A bundled skill shadows a user or project skill of the same name (reported
in `problems`).

/keybindings-help, /claude-api, /plugin-authoring and /init ship too
(2026-12-10, captured from Claude Code 2.1.339; differences in
[differences-from-cc.md](../differences-from-cc.md)).

n/a (Anthropic services): /schedule (cloud scheduled tasks),
/claude-in-chrome, the Claude Design skills. /workflow-authoring,
/deep-research and /code-review belong to other work areas.

Merge with main v0.1.48 (task tools, /code-review, /simplify,
/security-review), 2026-12-08:

- **/simplify**: both sides had it, with the same text (main's
  `internal/codereview` prompt and this branch's capture are
  byte-identical, both variants). One skill remains, the
  `internal/bundledskills` entry (registration order, kill switch,
  golden `testdata/cc/simplify_*.txt`); its prompt and texts now come
  from `codereview.SimplifyPrompt` and its constants, which share
  /code-review's review angles, so both goldens test one
  implementation. main's registry entry for it is removed. The
  Agent-tool variant follows the session's tools (`CodeReviewEnv`).
- **/security-review**: main's run-built bundled skill is kept
  (`internal/codereview/security.go`, golden template, git commands run
  with the command's allowed tools as grants, offered to the model, hidden
  from it by the kill switch, as Claude Code's built-in prompt command);
  group E's `commands.builtin_prompt` entry (TUI registration,
  `security_review.md`) is removed, so the `/` menu shows the command
  once, with Claude Code's description "Complete a security review of the
  pending changes on the current branch". Its `allowed_tools` now reach
  the command turn (`command_allowed_tools`), as for every rendered
  command. Not kept from group E: the "analyzing code changes for
  security risks…" progress row while the prompt renders.
- **Notices**: main's mechanism (the notice travels with the command turn
  and shows under the command line) replaces this branch's separate
  system record before the turn (/doctor's notice).
- **Aliases**: typing an alias runs the command under its own name
  (`/review` → `❯ /code-review`, `/checkup` → `❯ /doctor`), as Claude
  Code's command message uses the command's name.
Fixed: bbf7e85b. Notes: the template keeps Claude Code's `$schema`/`$docs` URLs (sxh reads Claude Code's keybindings format). The file is ~/.sxh/keybindings.json. A file that fails to load still shows the warning row; the problems pane is gone.

## 9. Re-measured against Claude Code 2.1.339 (wave 3H, 2026-12-09)

Method: the 2.1.337 bundle for the logic (2.1.339 ships string tables
only), the 2.1.339 strings, and the 2.1.339 binary driven in tmux
(isolated `HOME` and `CLAUDE_CONFIG_DIR`, gateway model `gpt-6-luna`,
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, no other network).

### The "/" menu

The 2.1.339 menu lists 80 commands in this shape. Against sxh's:

| Command | Claude Code 2.1.339 | sxh before | Now |
|---|---|---|---|
| `/tasks` | "View and manage this session's background work" | "Show background tasks" | Claude Code's text |
| `/workflows` | "Browse running and completed workflows" | "View dynamic workflow runs" | Claude Code's text |
| `/effort` hint | `[low|medium|high|xhigh|max|auto|ultracode [on|off]]` when the model takes ultracode | without the ultracode part | Claude Code's hint |
| `/scroll-speed` | not enabled in a JetBrains terminal | ran and answered "unknown" itself | `Enabled` predicate: not listed, unknown when typed |
| `/feedback` | "Send feedback to Anthropic or report a bug" | "Submit feedback about sxh" | kept (owner decision: the report goes to a GitHub issue, nothing to Anthropic) |
| `/bug` | "Report a bug or share your session", alias `share` | the same | — |
| `/artifacts` | "Browse your published and shared artifacts"; needs a Claude subscription, so not listed here | sxh's own command and text | kept: sxh lists what the session published, it has no shared artifacts |
| `/login`, `/logout`, `/mobile`, `/passes`, `/setup-bedrock`, `/fast` "(Opus 5.5)" | listed | not offered, or sxh's provider-neutral text | kept (owner decision: account, login and telemetry stay unwired) |
| `/radio`, `/stickers` | listed; the Extras plugin opens `https://clau.de/radio` in the browser and asks Anthropic for the sticker stock | hidden; `/<name> comes from Extras, which isn't running in this session.` (2.1.337's stub text) | kept: both are Anthropic promotions that contact Anthropic (owner rule: nothing is sent to Anthropic) |
| `/auto-mode-setup` | listed: "Teach auto mode about your environment" (in 2.1.337 it was behind the `envOnboarding` flag) | built (CMD-74) | owner decision 2026-12-09: built as Claude Code, below |

### Unknown and unavailable commands (CMD-49)

2.1.339 answers with a notice row that stays in the conversation (the
glyph in the warning colour, the text in dim italics):

```
∷ Unknown command: /foobar
∷ Unknown command: /stop. Did you mean /loop?
∷ /skill-doctor isn't available while CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC is set.
∷ /upgrade needs a Claude subscription. This session uses ANTHROPIC_API_KEY instead.
∷ /install-github-app isn't available while ANTHROPIC_BASE_URL is set.
```

The reasons come from one table (bundle 2.1.337, next to `I6l`): each
command needs Anthropic's API, a Claude subscription, or Anthropic's
feature flags; `I6l` words the reason by what is missing: the provider
(`/x isn't available with <provider>. See
https://code.claude.com/docs/en/feature-availability`), a variable, or
the sign-in.

- **Fixed (3H).** An unknown command is the `∷` row
  (`transcript.NoticeRowGlyph`, `app/cmd_unknown.go`); it was a `●` line
  above the prompt. The commands of that table that sxh does not
  implement (`/advisor`, `/import`, `/upgrade`,
  `/desktop`, `/chrome`, `/voice`, `/schedule`, `/remote-control`,
  `/teleport`, `/ultrareview`, `/usage-credits`, `/privacy-settings`,
  `/install-github-app`, `/install-slack-app`,
  `/remote-env`, `/web-setup`, `/logout`, `/rate-limit-options`,
  `/design*`, `/slides`) answer with the provider form (`/skill-doctor`
  has its own answer, Claude Code's `isn't available while
  CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC is set`, from wave 3B). Substitution: sxh
  has no Anthropic sign-in and no such variables, so the sign-in and
  variable forms cannot occur; `<provider>` is the session's provider
  name.

### Argument completion (CMD-53, review C item 14)

Claude Code's typeahead (`JRe`) completes arguments three ways:

- `/add-dir`, `/cd`: the folders of the typed path (not those starting
  with a dot), ten at most, `name/` with the description `directory`, the
  first row selected; Tab writes the path with a slash and lists the next
  level; nothing is listed until a path is typed.
- `/resume <text>`: up to ten sessions whose title contains the text; the
  row is the title with `<age> · <branch> · <size>`; Tab writes the
  session id.
- `getArgumentCompletions` of a command (`Ust`): up to twelve rows, each a
  value with a description; no row is selected, Tab takes the first, Enter
  runs what was typed unless a row was arrowed. Providers: `/color`,
  `/tui`, `/effort` (levels with their descriptions, `auto`,
  `ultracode`), `/model`, `/config` (`key=` with its values, then
  `key=value`), `/mcp` (`reconnect`, `enable`, `disable`, then the
  servers the verb applies to and `all`), `/plugin`, `/advisor`.

- **Fixed (3H).** `commands.Command.Complete` and `Enabled`
  (`commands/commands.go`), the argument rows of the composer
  (`composer/argmenu.go`), and the providers (`app/cmd_arg_complete.go`).
  `/plugin`'s provider belongs to its command (group 3B); `/advisor` does
  not exist in sxh.

### /cd and Cd rules (CMD-41)

Claude Code checks a move against the `Cd` permission rules (`D7l`):
a deny rule `Cd` turns `/cd` off, `Cd(pattern)` excludes directories,
and any allow rule makes an allowlist; `*` is one path segment, `**`
any number. Its refusals:

- `Can't move to <dir> — /cd is turned off by the Cd rule in <source>. Update the rule in /permissions to move between directories again.`
- `Can't move to <dir> — it's excluded by the Cd(<p>) rule in <source>. Pick a directory outside that rule, or update it in /permissions.`
- `Can't move to <dir> — /cd is limited to directories matching <p>, <p>. Pick a matching directory, or add a Cd rule in /permissions.`

- **Fixed (3H).** `permissions.CheckCd`, `session.move` (feature
  `cd_rules`), the refusals recorded as `/cd`'s output with the directory
  and the rule in bold. A `/x` pattern is rooted as in Claude Code (`Kyo`):
  the project root for project and local settings, the settings file's
  folder for user, managed and flag settings.

### /heapdump (CMD-43)

Hidden in Claude Code. Live 2.1.339:

```
❯ /heapdump
  ⎿  <home>/<session>.heapsnapshot
     <home>/<session>-diagnostics.json
     RSS 0.12 GB (peak 0.12 GB) — most memory is native (NOT in the .heapsnapshot)
       JS heap           0.01 GB  in snapshot
       …
     Open the .heapsnapshot in Chrome DevTools → Memory → Load to inspect retainers.
```

The files go to the Desktop, or the home directory on Linux without a
Desktop folder. A failure is `Couldn't create heap dump: <why>`.

- **Fixed (3H).** `/heapdump` (hidden) with the same record shape.
  Substitution: sxh is two Go processes, so the dumps are pprof heap
  profiles (`<session>.heap.pprof` of the client,
  `<session>-sxh-daemon.heap.pprof` of the daemon through
  `runtime.heapdump`), the split is Go heap / goroutine stacks / outside
  the heap, and the last line names `go tool pprof`.

### /background (CMD-18) and /scroll-speed (CMD-42)

Both measured live on 2.1.339 and equal to sxh after the commands merge:
`Nothing to background yet. Send a message first.`, `Moving to the
background…`, the `backgrounded · <id>` block; the `Scroll speed` dialog
and its three records. No change needed, except `/scroll-speed`'s
JetBrains predicate above.

### /auto-mode-setup (built; owner decision 2026-12-09)

2.1.339 lists `/auto-mode-setup` and runs it without any Anthropic
service flag (2.1.337's `isEnabled` needed `envOnboarding`). The owner
decided to build it as Claude Code does: the proposal comes from the
session's own model, so nothing goes to Anthropic. Measured live on
2.1.339 (tmux, a local stand-in API serving a canned proposal) and built
as measured:

- **Consent** under a `▔` rule in the permission colour: `Teach auto mode
  about your environment?`, the paragraph (`sxh reads this project, your
  recent sxh sessions, … The model analyzes …`), rows `How you use sxh
  here  Mixed` (←/→ cycles Work, Open source, Hobby, Mixed, shown `‹ Work
  ›` while focused), `Also scan shell history  on`, `Also scan your other
  repos  off`, `Continue`; the focus starts on the shell-history row; the
  hint `↑/↓ to navigate · Space to toggle · Esc to cancel` (`←/→ to
  adjust` on the posture row, `Enter to continue` on Continue) loses its
  navigate part when it does not fit (52 columns and less). Esc records
  nothing.
- **Existing entries**: `You already have auto-mode entries — add to them,
  or start fresh?` (bold, uncoloured), `1. Add to them (keeps your
  existing entries)`, `2. Start fresh (replaces the environment section)`,
  `3. Cancel`.
- **Scan**: `⎿ Gathering data and drafting your auto-mode setup; back
  soon`; a background task (`auto-mode scan` pill, `scanning for auto-mode
  setup  running` row after a blank row in the tasks list, `2 background
  tasks` with a shell); its detail `Auto mode setup scan`, `Ns`, `Status:
  running`, `Scanning your repo and recent sessions, then drafting an auto
  mode proposal. The review opens when it’s ready.`, `← to go back · x to
  stop · Enter/Space to close · Esc to close`. Stopping says nothing.
  `/auto-mode-setup` again: `An auto-mode setup is already in progress — …`.
- **The model call**: Claude Code's system prompt and recon sections
  (`## Pre-gathered recon …`, names only), the JSON schema of six string
  arrays, thinking off, 4096 tokens; the checks of the answer with
  Claude Code's failure texts (`Auto-mode setup scan failed:
  autoMode.environment must not contain "$defaults". …`, `The proposal
  offered to remove a permissions.allow rule the scan of your settings
  didn’t flag, …`).
- **Review** under a `─` rule: `Review proposed auto-mode setup`, bold
  sections `Environment`, `Allow carve-outs`, `Extra soft blocks`, `Extra
  hard blocks`, `Notes` (dim), entries `    · entry` wrapping back to the
  margin, `$defaults` hidden, ` none suggested`; `❯ Looks good — save it`,
  `Discard and exit`. Esc or Discard: `∷ Auto-mode proposal discarded —
  nothing was saved. Re-run /auto-mode-setup anytime.`
- **Write** to `autoMode` of the user settings, in the chosen mode, every
  other member kept; `∷ Saved to <path> (environment, allow, hard_deny;
  kept N existing environment entries; removed 1 permissions.allow entry).
  Run `sxh auto-mode config` to see the effective result.`
- **Rules that skip checks**: `Review rules that skip checks`, the dim
  paragraph, `   · Bash(*)`, the restore note, `Remove them all` / `Pick
  which to remove` / `Leave them`, `Esc to skip`; the pick list `[ ]`,
  `[✔]` in green, a bold `Remove selected` right under the rules.
- **The offer** after five blocks in auto mode, from the fifth start, when
  no scope sets `autoMode.environment` (`autoModeEnvSetup` in the global
  state; `Not now` waits seven days): `Auto mode works better when it knows
  your environment. Takes about a minute.` with Yes / Not now / Don't show
  again. Not reproduced live (it needs real classifier blocks); built from
  the bundle's texts and state keys.

Daemon methods `permission.auto_mode.setup.status|propose|cancel|write`
(feature `auto_mode_setup`, docs/protocol/permissions.md); the engine is
`internal/automodesetup`, the TUI `internal/tui/app/cmd_auto_mode_setup.go`
and `internal/tui/dialogs/automode_setup.go`. `/insights` recommends the
command as Claude Code does. Requirement CMD-74.

## 10. Every command of Claude Code 2.1.339 against sxh (wave 3H, 2026-12-09)

Owner request 2026-12-09: list every slash command Claude Code 2.1.339
registers, hidden ones included, diff it against sxh's registry, and give
each missing one a treatment: built as Claude Code, Claude Code's
`isn't available` line when it needs Anthropic's services, or a hidden
stub.

Sources:

- **Live `/` menu** of 2.1.339 (tmux, 160×50, isolated config, API key
  with a local gateway, so the third-party shape sxh has): every row,
  scrolled to the end (80 rows: 59 built-in commands and 21 skills).
- **Registry**: 2.1.339 ships its command modules as bytecode, so the
  command objects (name, type, `isEnabled`, `isHidden`, `availability`,
  `userInvocable`) were read from 2.1.337's JavaScript (the table `nfd()`
  and the bundled-skill registrations) and each name checked in 2.1.339's
  string table. The only name new in 2.1.339 is `/limit-reset`
  (`/limit-reset to reset your 5-hour limit now`); `/wellbeing`,
  `/design-consent` and `/design-revoke` are gone from it.
- **Live check of every missing name** in that session: typed and run,
  to see whether Claude Code runs it or answers `Unknown command`
  (`isEnabled` false, a feature flag, or `availability: ["claude-ai"]`).
- **sxh**: `commands.All()` of the TUI (80 entries with aliases) and the
  daemon's `commands.list` (bundled skills, workflows).

Treatments: "isn't available" is `∷ /<name> isn't available with
<provider>. See https://code.claude.com/docs/en/feature-availability`
(`ccServiceCommands`, CMD-49/CMD-76); "unknown in both" needs no change,
Claude Code itself calls the command unknown in a session like sxh's.
No missing command is buildable locally beyond `/autofix-pr` (CMD-75)
and the `/workflow-launch-exec` stub: the rest need Anthropic's account,
cloud, apps or models.

| Command | Claude Code 2.1.339 | sxh before this item | Treatment |
|---|---|---|---|
| /add-dir | in the `/` menu | command | present |
| /cloud-plugins | registered; hidden or gated in this session | missing | unknown in both: Claude Code answers `Unknown command` in a session with another provider (live), sxh too |
| /advisor | registered; hidden or gated in this session | isn't available | isn't available (CMD-49) |
| /agents | registered; hidden or gated in this session | command | present |
| /auto-mode-setup | in the `/` menu | command | present |
| /autocompact | in the `/` menu | command | present |
| /fork | in the `/` menu | command | present |
| /subtask | in the `/` menu | command | present |
| /branch | in the `/` menu | command | present |
| /btw | in the `/` menu | command | present |
| /cd | in the `/` menu | command | present |
| /chrome | registered; hidden or gated in this session | isn't available | isn't available (CMD-49) |
| /clear | in the `/` menu | command | present |
| /color | in the `/` menu | command | present |
| /compact | in the `/` menu | command | present |
| /config | in the `/` menu | command | present |
| /vim | registered; hidden or gated in this session | command | present |
| /output-style | in the `/` menu | command | present |
| /copy | in the `/` menu | command | present |
| /desktop | registered; hidden or gated in this session | isn't available | isn't available (CMD-49) |
| /context | in the `/` menu | command | present |
| /diff | in the `/` menu | command | present |
| /background | in the `/` menu | command | present |
| /stop | registered; hidden or gated in this session | alias of /interrupt | kept (HUB-14) |
| /effort | in the `/` menu | command | present |
| /wellbeing | registered; hidden or gated in this session | missing | unknown in both: Claude Code answers `Unknown command` in a session with another provider (live), sxh too (`isEnabled` false) |
| /exit | in the `/` menu | command | present |
| /fast | in the `/` menu | command | present |
| /focus | in the `/` menu | command | present |
| /heapdump | registered; hidden or gated in this session | command | present |
| /help | in the `/` menu | command | present |
| /ide | in the `/` menu | command | present |
| /init | in the `/` menu | bundled skill | present (bundled skill: AGENTS.md prompt; replaces the TUI's built-in) |
| /keybindings | in the `/` menu | command | present |
| /install-github-app | registered; hidden or gated in this session | isn't available | isn't available (CMD-49) |
| /install-slack-app | registered; hidden or gated in this session | isn't available | isn't available (CMD-49) |
| /mcp | in the `/` menu | command | present |
| /memory | in the `/` menu | command | present |
| /import | registered; hidden or gated in this session | isn't available | isn't available (CMD-49) |
| /mobile | in the `/` menu | missing | isn't available (Claude mobile app QR code; aliases ios, android) |
| /pause-memory | registered; hidden or gated in this session | missing | unknown in both: Claude Code answers `Unknown command` in a session with another provider (live), sxh too (`isEnabled` false) |
| /model | in the `/` menu | command | present |
| /remote-env | registered; hidden or gated in this session | isn't available | isn't available (CMD-49) |
| /use-case | registered; hidden or gated in this session | missing | unknown in both: Claude Code answers `Unknown command` in a session with another provider (live), sxh too |
| /access | registered; hidden or gated in this session | missing | unknown in both: Claude Code answers `Unknown command` in a session with another provider (live), sxh too |
| /plugin | in the `/` menu | command | present |
| /project | registered; hidden or gated in this session | missing | unknown in both: Claude Code answers `Unknown command` in a session with another provider (live), sxh too |
| /release-notes | in the `/` menu | command | present |
| /reload-plugins | in the `/` menu | command | present |
| /reload-skills | in the `/` menu | command | present |
| /rename | in the `/` menu | command | present |
| /resume | in the `/` menu | command | present |
| /setup-bedrock | registered; hidden or gated in this session | missing | isn't available (Bedrock set-up of Anthropic's models) |
| /setup-vertex | registered; hidden or gated in this session | missing | isn't available (Vertex set-up of Anthropic's models) |
| /session | registered; hidden or gated in this session | missing | unknown in both: Claude Code answers `Unknown command` in a session with another provider (live), sxh too (alias remote too) |
| /skills | in the `/` menu | command | present |
| /status | in the `/` menu | command | present |
| /statusline | in the `/` menu | command | present |
| /stickers | in the `/` menu | command | hidden stub (owner decision) |
| /theme | in the `/` menu | command | present |
| /tui | in the `/` menu | command | present |
| /feedback | in the `/` menu | command | present |
| /bug | in the `/` menu | command | present |
| /ultrareview | registered; hidden or gated in this session | isn't available | isn't available (CMD-49) |
| /ultraplan | registered; hidden or gated in this session | missing | unknown in both: Claude Code answers `Unknown command` in a session with another provider (live), sxh too |
| /rewind | in the `/` menu | command | present |
| /security-review | in the `/` menu | bundled skill | present |
| /terminal-setup | in the `/` menu | command | present |
| /scroll-speed | in the `/` menu | command | present |
| /restart | registered; hidden or gated in this session | missing | unknown in both: Claude Code answers `Unknown command` in a session with another provider (live), sxh too |
| /upgrade | registered; hidden or gated in this session | isn't available | isn't available (CMD-49) |
| /usage-credits | registered; hidden or gated in this session | isn't available | isn't available (CMD-49) |
| /usage | in the `/` menu | command | present |
| /insights | in the `/` menu | command | present |
| /list-agents | in the `/` menu | command | present |
| /recap | in the `/` menu | command | present |
| /workflows | in the `/` menu | command | present |
| /remote-control | registered; hidden or gated in this session | isn't available | isn't available (CMD-49) |
| /daemon | registered; hidden or gated in this session | missing | unknown in both: Claude Code answers `Unknown command` in a session with another provider (live), sxh too |
| /voice | registered; hidden or gated in this session | isn't available | isn't available (CMD-49) |
| /skill-doctor | registered; hidden or gated in this session | command | present |
| /permissions | in the `/` menu | command | present |
| /plan | in the `/` menu | command | present |
| /powerup | in the `/` menu | command | present |
| /privacy-settings | registered; hidden or gated in this session | isn't available | isn't available (CMD-49) |
| /goal | in the `/` menu | command | present |
| /hooks | in the `/` menu | command | present |
| /export | in the `/` menu | command | present |
| /sandbox | in the `/` menu | command | present |
| /login | in the `/` menu | missing | isn't available (Anthropic sign-in) |
| /logout | in the `/` menu | isn't available | isn't available (CMD-49) |
| /passes | registered; hidden or gated in this session | missing | isn't available (guest passes) |
| /tasks | in the `/` menu | command | present |
| /autofix-pr | registered; hidden or gated in this session | command | built (CMD-75) |
| /teleport | registered; hidden or gated in this session | isn't available | isn't available (CMD-49) |
| /artifacts | registered; hidden or gated in this session | command | present |
| /team-onboarding | in the `/` menu | command | present |
| /radio | in the `/` menu | command | hidden stub (owner decision) |
| /brief | registered; hidden or gated in this session | missing | unknown in both: Claude Code answers `Unknown command` in a session with another provider (live), sxh too (feature flag) |
| /design-consent | registered; hidden or gated in this session | missing | unknown in both: Claude Code answers `Unknown command` in a session with another provider (live), sxh too |
| /design-login | registered; hidden or gated in this session | isn't available | isn't available (CMD-49); 2026-12-24: since 2026-12-17 (ba3ac78dc, D349-54: Claude Code 2.1.349 dropped the command) the name is not in `ccServiceCommands` and sxh answers `Unknown command` |
| /design-revoke | registered; hidden or gated in this session | missing | unknown in both: Claude Code answers `Unknown command` in a session with another provider (live), sxh too |
| /extra-usage | registered; hidden or gated in this session | missing | unknown in both: Claude Code answers `Unknown command` in a session with another provider (live), sxh too |
| /install | registered; hidden or gated in this session | missing | unknown in both: Claude Code answers `Unknown command` in a session with another provider (live), sxh too (`sxh install` is the CLI's) |
| /pro-trial-expired | registered; hidden or gated in this session | missing | isn't available (plan trial options) |
| /rate-limit-options | registered; hidden or gated in this session | isn't available | isn't available (CMD-49) |
| /version | registered; hidden or gated in this session | missing | unknown in both: Claude Code answers `Unknown command` in a session with another provider (live), sxh too (`isEnabled` false; `sxh --version`) |
| /web-setup | registered; hidden or gated in this session | isn't available | isn't available (CMD-49) |
| /workflow-launch-exec | registered; hidden or gated in this session | missing | hidden stub with Claude Code's no-hand-off answer (claude.ai hand-off) |
| /dataviz | in the `/` menu (bundled skill) | bundled skill | present |
| /update-config | in the `/` menu (bundled skill) | bundled skill | present |
| /keybindings-help | registered; hidden or gated in this session (bundled skill) | bundled skill (model only) | present: not a slash command (`userInvocable: false`), the model's skill; tables from sxh's keymap |
| /code-review | in the `/` menu (bundled skill) | bundled skill | present |
| /verify | in the `/` menu (bundled skill) | bundled skill | present |
| /debug | in the `/` menu (bundled skill) | bundled skill | present |
| /simplify | in the `/` menu (bundled skill) | bundled skill | present |
| /batch | in the `/` menu (bundled skill) | bundled skill | present |
| /fewer-permission-prompts | in the `/` menu (bundled skill) | bundled skill | present |
| /doctor | in the `/` menu (bundled skill) | bundled skill | present |
| /loop | in the `/` menu (bundled skill) | bundled skill | present |
| /claude-api | in the `/` menu (bundled skill) | bundled skill | present: files (Claude API reference) extracted per daemon run; `CLAUDE_CODE_DISABLE_CLAUDE_API_SKILL` |
| /workflow-authoring | in the `/` menu (bundled skill) | daemon command | present (workflows area, bundled skill, daemon `commands.list`) |
| /run | in the `/` menu (bundled skill) | bundled skill | present |
| /plugin-authoring | in the `/` menu (bundled skill) | bundled skill | present: Claude Code's text and files; ~~sxh has no mod engine~~ corrected 2026-12-24: sxh-daemon's mod engine (internal/mods) runs what the skill describes (differences-from-cc.md, "Bundled skills") |
| /run-skill-generator | in the `/` menu (bundled skill) | bundled skill | present |
| /claude-in-chrome | registered; hidden or gated in this session (bundled skill) | isn't available | isn't available (CMD-49) |
| /deep-research | in the `/` menu | daemon command | present (workflows area, built-in workflow `/deep-research`) |
| /limit-reset | registered; hidden or gated in this session | missing | unknown in both: Claude Code answers `Unknown command` in a session with another provider (live), sxh too (new in 2.1.339; subscription limit reset) |

sxh's own commands, which Claude Code does not have: `/approvals`,
`/back`, `/hub`, `/interrupt` (alias `/stop`, HUB-14), `/msg`,
`/profile`, `/remember`, `/remove-dir`, `/steer`, `/stop-agents`,
`/todos`, `/unqueue`, and the hidden test commands `/midturn-async` and
`/midturn-probe`.

## 11. Claude Code 2.1.341 against sxh (2026-12-11, worktree-agent-slashmid)

Owner request (2026-12-11): every slash command Claude Code 2.1.341 has
that sxh lacks, other than account, login and telemetry, listed and not
built.

Sources:

- **Live `/` menu** of 2.1.341: tmux 160×60, isolated HOME and config,
  parity stub, dummy key, Anthropic's hosts unreachable. Walked row by
  row with Down, 82 rows in all. Of these, 2 are the test project's own
  (`/hello` command, `/myskill` skill), 62 are built-in commands and 18
  are bundled skills or workflows. Capture:
  [captures/cc-2.1.341/slash-menu.txt](captures/cc-2.1.341/slash-menu.txt).
- **Registry**: §10 (2.1.339) plus
  [diff-2.1.339-2.1.341.md](diff-2.1.339-2.1.341.md). The `-p` command
  list (`system/init.slash_commands`) is identical between the two
  versions. The only new command is `/buddy`.
- **sxh**: `commands.All()` (80 entries with aliases) and the bundled
  skills in internal/bundledskills, internal/codereview and
  internal/workflow.

### The visible menu

Every row of the 2.1.341 menu exists in sxh, except three that sxh
answers with Claude Code's `∷ /<name> isn't available with <provider>.`
line (`ccServiceCommands`, CMD-49/CMD-76):

- `/login` and `/logout`: the Anthropic account;
- `/mobile` (aliases `ios`, `android`): the QR code for the Claude
  mobile app.

The bundled skills and workflows in the menu are all present in sxh:

- /batch, /claude-api, /dataviz, /doctor, /fewer-permission-prompts,
  /init, /loop, /plugin-authoring, /run, /run-skill-generator,
  /update-config and /verify (internal/bundledskills);
- /code-review, /simplify and /security-review (internal/codereview);
- /debug (bundledskills/debug.go);
- /workflow-authoring and /deep-research (internal/workflow).

### Hidden or gated commands sxh does not build

| Command | Why it is missing or unavailable | sxh |
|---|---|---|
| /buddy | New in 2.1.341: a pet beside the prompt (built-in mod). Gated: it is not in the `-p` list and did not appear in the isolated session. | Unknown command. Owner decision 2026-12-10: left out ([differences-from-cc.md](../differences-from-cc.md), CMD-83). |
| /advisor | Uses an Anthropic advisor model. | isn't available |
| /chrome, /claude-in-chrome | Need the Claude in Chrome extension. | isn't available |
| /desktop | Needs the Claude desktop app. | isn't available |
| /install-github-app, /install-slack-app | Install Anthropic's apps. | isn't available |
| /import | Imports into an Anthropic account. | isn't available |
| /remote-env, /remote-control, /teleport, /web-setup | Need Anthropic's cloud sessions. | isn't available |
| /ultrareview | Runs in Anthropic's cloud. | isn't available |
| /voice | Uses Anthropic's voice service. | isn't available |
| /setup-bedrock, /setup-vertex | Set up Anthropic's models on Bedrock or Vertex. | isn't available |
| /ultraplan, /restart, /daemon, /session (alias remote), /project, /access, /use-case, /brief, /install, /version, /cloud-plugins, /wellbeing, /pause-memory, /design-consent, /design-revoke | Gated, `isEnabled` false, or claude.ai only. Claude Code itself answers `Unknown command` in a session like sxh's (live, §10). | Unknown command, as Claude Code |
| /stickers, /radio | Built-in novelties. | Hidden stubs (owner decision) |
| /upgrade, /usage-credits, /passes, /pro-trial-expired, /rate-limit-options, /extra-usage, /limit-reset, /design-login, /privacy-settings | Account, plan or privacy settings of an Anthropic account. | Out of scope (account); isn't available or unknown, as in §10 |

Every command typed mid-turn is placed in a mid-turn class in
[knowledge/14-tui.md](knowledge/14-tui.md), "Slash commands typed
mid-turn". This includes the 11 extra commands checked live on
2026-12-11, all queued (b).

## 12. Commands a–l against Claude Code 2.1.341, live side by side (2026-12-11)

Both programs ran in tmux at 120×45 in fresh directories: Claude Code
2.1.341 under `env -i` with an isolated home and config directory, a
local stub provider on 127.0.0.1, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`,
a dead proxy and a dummy API key, never logged in; sxh from this branch
with its own daemon. Model `claude-opus-5-5` in both. Each command was
typed with and without arguments, its dialog opened, walked and closed,
and the colours read from `capture-pane -e`. Captures, extracted per
command, and how they were made:
[captures/cc-2.1.341/slash-a-l/](captures/cc-2.1.341/slash-a-l/)
(`notes.txt`, `cc-outputs.txt`, `cc-dialogs.txt`, `sxh-before-outputs.txt`,
the raw batches `b1.txt`…`b11.txt`, `menu-*.u`, `hints.txt`,
`cfghelp-*.txt`, `full*-*.txt`). Requirements CMD-84 to CMD-90. Wording
rule: "sxh" where Claude Code names the product, "the model" where it
names the assistant; account features stay unwired (owner decisions).

Every entry: what Claude Code 2.1.341 does (menu line, hint, aliases,
texts, dialog, keys, defaults, errors, record, quirks), what sxh did
before, what changed, and the test. "Same" means sxh already matched
and was checked live.

### /add-dir
- Menu: `/add-dir  Add a working directory`; hint `<path>` in the menu
  (typed: none is shown, the menu completes `//add-dir`).
- No argument: dialog `Add directory to workspace` (bold), `Claude Code
  will be able to read files in this directory and make edits when
  auto-accept edits is on.`, caption `Directory path`, a bare `> ` field
  with the dim placeholder `../other-project`, hint `enter to add · esc
  to cancel`. Esc records `Did not add a working directory.`
- `/add-dir /nonexistent/x` → `Path /nonexistent/x was not found.`
- An untrusted directory asks (indent 3): `Adding a new directory:`, the
  path, `This session hasn't worked here before. Is this a directory you
  created or one you trust?`, the paragraph naming skills, commands,
  agents and git settings, `Security guide` (link), `❯ No, leave it out`
  / `Yes, add it`, `enter to confirm · esc to cancel`. No → `Did not add
  <path> as a working directory.`
- sxh before: title in a colour, a boxed field, the trust question
  indented 2. Now: as Claude Code (kit.Input Prompt, bold titles).
  Tests: `TestAddDirAsksFirst`, `TestAddDirAsksForTrust`,
  `TestAddDirDialogRecords`.
- Skills, commands and agents of added folders (2026-12-11, capture
  `add-dir-skills.txt`; bundle 2.1.337 `e2o`, `NGr`, `er`, `Hd`):
  - A folder inside the original working directory gets no trust prompt
    and no `DirectoryAdded` hook; Claude Code names it as typed: `sub is
    inside the current working directory <cwd>; loading its skills,
    commands, and agents for this session.`, then `…; its skills,
    commands, and agents are already included for this session.` (paths
    compared absolute, not through links). What loads: skills with
    their commands unless safe mode; agents unless safe or bare mode;
    neither without the `project` setting source or what the managed
    `strictPluginOnlyCustomization` names (bare: `loading its skills and
    commands`; nothing: `…; skills, commands, and agents from additional
    directories are disabled in this session, so nothing was loaded.`).
    The connector-downloads text needs claude.ai connectors (owner
    decision); the "leads outside the working directory" texts are not
    reachable from a typed path (a link outside is an outside folder).
  - An outside folder (after the trust prompt) loads its skills,
    commands and agents too.
  - The "/" menu lists them at once (`/sub-cmd`, `/sub-skill`,
    `(project)`); the model's next request lists only what joined:
    `# Environment update\n - Additional working directories added:\n
    - <dir>` (not the whole environment), `New agent types are now
    available for the Agent tool:` with `(Tools: All tools)` for a
    file's agent without tools, and `The following skills are available
    for use with the Skill tool:` with the new skills and commands
    alone (commands are listed with skills from the start, before the
    bundled ones). Under the prompt: `⎿  1 agent type available`,
    `⎿  2 skills available`.
  - sxh before: always the "disabled" text and nothing loaded from a
    subfolder, the full path instead of the typed one, an outside
    folder's skills only, the "/" menu not refreshed, the whole listing
    and environment sent again, `(Tools: *)` for a file's agent, no
    commands in the model's listing, no agent-types line. Now: as Claude
    Code, daemon included (session config `extension_dirs`, feature
    `add_dir_extensions`). CMD-114 to CMD-117. Tests:
    `TestAddDirInsideLoadsSkillsCommandsAgents`, `TestAddDirInsideTexts`,
    `TestAgentTypesAvailableRow`, `TestRootsChangedRefreshesTheMenu`,
    `TestEnvironmentRootsDelta`, `TestTypesNotice`.

### /agents
- Menu (hidden in the `/` menu of a session without agents support;
  typed it opens): the agents list with Claude Code's line `Docs:
  https://code.claude.com/docs/en/sub-agents`.
- sxh before: no Docs line. Now: `Docs:` with sxh's docs URL.

### /artifacts
- Claude Code 2.1.341 needs a claude.ai subscription: `∷ /artifacts
  needs a Claude subscription. This session uses ANTHROPIC_API_KEY
  instead.` (account: sxh keeps its own artifacts, owner decision). Its
  empty text in the bundle is `Ask Claude to make one.`
- sxh before: `No artifacts yet. Ask Claude to publish a page.` Now:
  `… Ask the model to make one.` (wording rule).

### /autocompact
- Menu: `/autocompact  Set how full the context gets before
  auto-summarizing`, hint `[auto|<tokens>]`.
- Dialog: `Auto-compact window` (bold), `Current setting for Opus 5.5:
  auto (400k tokens)`, two paragraphs (`Auto-compact runs as the context
  nears this size, or your model's maximum context window if that is
  smaller.` / `The auto setting picks a window tuned for your model and
  is strongly recommended for the best cost and performance. You can
  override it below.`), `Window: auto (400k tokens)`, a slider `auto
  100k … 1m` with `▲`, `←/→ to adjust · enter to apply · esc to cancel`.
- Records: Esc → `Auto-compact window for Opus 5.5 unchanged: auto (400k
  tokens)`; `auto` → `… set to auto (400k tokens)`; `1m` → `… set to 1m
  tokens`; `50000` and `foo` → `Couldn't parse '50000'. Expected 'auto'
  or at least 100k tokens (e.g. 500k, 200000, or 200 as shorthand)`.
- Quirk: `auto` stands for a tuned 400k window on the 1M models (4.7+,
  5.x); Sonnet 4.6 and Opus 4.6 read `200k tokens (default for this
  model)`; an unknown model `1m tokens (default for an unrecognized
  model)`. The model is named by its display name.
- sxh before: `claude-opus-5-5`, `1m tokens (default for an unrecognized
  model)`, `set to auto`. Now: as Claude Code (CMD-84). Tests:
  `TestAutocompactClaudeAutoWindow`, `TestAutocompactArgs`,
  `TestAutocompactDialog`, internal/claudemodel `TestClaudeContextWindows`.

### /auto-mode-setup
- Menu: `Teach auto mode about your environment`. Dialog `Teach auto
  mode about your environment?`, paragraph, rows `How you use Claude
  here  Mixed`, `Also scan shell history  on`, `Also scan your other
  repos  off`, `Continue`; `↑/↓ to navigate · space to toggle · esc to
  cancel`. Same in sxh (section 9, owner decision 2026-12-09, wording
  rule).

### /background (alias /bg)
- Menu: `Send this session to the background and free the terminal`,
  hint `[prompt]` (also on `/bg`).
- With nothing sent yet: `Nothing to background yet. Send a message
  first.` Otherwise the command is recorded with no output and the
  agents view opens over the session with `Your session moved to the
  background · enter to open · esc to return · ctrl+c twice to exit and
  keep it running`; Esc returns to the session. Quirk: after it, the
  session is held by Claude Code's background service, and `ctrl+z to
  suspend` leaves the `?` panel and `/help`.
- sxh before: exited the terminal with the backgrounded block (Claude
  Code 2.1.337), the alias showed no hint. Now: records and opens the
  agents view with the 2.1.341 notice (exits as before when the agents
  view is turned off); `/bg [prompt]`. Tests: `TestBackgroundCommand`,
  internal/tui/hub `TestHubCurrentSession`, tests/tui hub_jobs scenarios.
- The notice's three endings, live (agents-hub-*.txt,
  agents-hint-timing.txt): ` and end it` for a session that never got a
  prompt (← at once in a fresh session), ` and keep it running` for one
  at work or idle after a turn (Claude Code lists the idle one under
  Needs input, `1 awaiting input`, `✻ hi  OK.`), nothing for one that
  stopped before its first response (Completed, `∙ current session
  stopped`). sxh before: ` and end it` was a guess (now confirmed), and
  the session idle after a turn was listed under Completed with no
  ending. Now: under Needs input with ` and keep it running` (CMD-91).
  Tests: internal/tui/hub `TestHubCurrentSession` (all variants),
  `TestMovedSessionIdleAwaits`.

### /branch
- Menu: `Create a branch of the current conversation at this point`,
  hint `[name]`.
- `/branch` → `Branched session. You're now in the new one (<id>). Back
  to the original: /resume <old id>, or claude -r <old id> in a new
  terminal.`; `/branch mybranch` → `Branched session "mybranch". … Back
  to the original: /resume <old id> ("hello there (Branch)"), or claude
  -r <old id> …`. The old session's title is named only when it was
  given by the user (a branch's `<first prompt> (Branch)` counts); the
  `claude -r <id>` span is drawn in the suggestion colour without
  backticks. The prompt rule shows the branch's name.
- sxh before: named a generated title (`("ws-1211-0241")`), literal
  backticks. Now: as Claude Code (CMD-85). Tests:
  `TestGoldenBranchResult`, `TestBranchSwitchesToFork`,
  `TestForkAndBranchRecords`.

### Agents view header, and /model, /effort, /fast in the agents view
- Claude Code 2.1.341, live (`hub-header.txt`): from 70 columns the logo
  beside three dim lines after the bold product: `Claude Code v2.1.341`,
  `New sessions: Opus 5.5 · medium effort · <cwd>`, `1 awaiting input`.
  The cwd takes its own row when it does not fit (80x24: four lines);
  below 70 columns no logo; with few rows (100x16) only the counts
  (bundle 2.1.337 `Zs`: rows − 12 − live rows − (2 per section − 1) < 3).
  The line shortens to `Opus 5.5 · medium effort`, then `Opus 5.5`
  (`Uf`). The effort is the new sessions' (`/effort` in the view, else
  the saved one, else the model's default; none for a model without
  effort), ` · ultracode` when new sessions start in it.
- sxh showed `sxh agents · sxh v… · sxh-daemon v…`, `new: claude-opus-5-5
  · default effort · auto · <ws> · new worktree` and `1 awaiting input ·
  live`. Now Claude Code's: logo, bold `sxh` with the dim versions,
  `New sessions: Opus 5.5 · medium effort · <ws>`, the counts (only
  `refreshing every 2s` or `sxh-daemon unreachable` while sxh-daemon's
  feed is down).
- In the view, `/effort <level>` → `Effort set to low for new sessions
  from this window (not saved)`; `/effort default` (or `auto`) → `Effort
  for new sessions reset to medium`; a bad level → `Unknown effort 'x'.
  Use low, medium, high, xhigh, max, or default` (the text stays);
  `/model sonnet` → `Model set to sonnet for new sessions from this
  window (not saved)` and `New sessions: Sonnet 5.5 · medium effort`;
  `/model default` → `Model for new sessions reset to Opus 5.5`; a bad
  name → `Unknown model 'x'. Type /model  to see options` (two spaces).
  Without an argument `/model`, `/effort` and `/fast` open a rounded
  picker in place of the input and footer: bold title, dim `for new
  sessions from this window · not saved`, the rows (cursor on the
  current one, in the suggestion colour), `default · Reset to configured
  default`, a blank row, dim `↑/↓ to navigate · enter to select · esc to
  close`; Esc closes it silently. sxh's said `new sessions use … ·
  /model <name> changes it`, `next sessions: …` and `/effort low | … |
  auto`, and had no `/fast`; now Claude Code's, and a dispatched session
  gets the chosen fast mode (`session.fast_mode`). The `/model` picker
  lists the provider's models (owner decision, differences §9).
- Shift+Tab in the view changes nothing in Claude Code; sxh neither.
- Requirements HUB-10, HUB-16. Tests: `TestHubHeaderAsClaudeCode`,
  `TestHubModelEffortCommands`, `TestHubPickers` (internal/tui/hub),
  `TestHubModelAliasHeader`, `TestHubNamesListedModelBeforeATurn`
  (internal/tui/app).

### /btw
- Menu: `Ask a side question without interrupting Claude`, hint
  `[question]`. No argument: `Usage: /btw <your question>`.
- The pane: `/btw ` bold in the terminal colour, the question dim, the
  answer indented 4, `c to copy · f to fork · esc to close` (plus `tab to
  browse`, `x to clear history`, `↑/↓ to scroll` when they apply). ←
  from the pane opens the agents view.
- The agents hint in the pane (agents-btw-bg.txt, 2.1.337 bundle
  `Re&&" · "`, `!We&&!Y&&Re&&e(ZGi,{})`): once the background service
  holds the session (the agents view opened once, or /background), the
  footer ends ` · ← for agents`, or `← N agents` / `← N done` (the
  footer's gW with `restingHintExpired:!1`: it never expires; idle 15,
  25 and 60 s live). A session that never left the terminal shows none.
  One solo ← in that pane closes it and opens the agents view (the ←
  gesture: `fire` runs the close, then the agents view); before the
  agents view ever opened, ← there does nothing (left-gesture.txt).
  Forking… or a footer notice replace the hint.
- sxh before: no agents hint in the pane, ← did nothing. Now: the hint
  after the key hints once the agents view opened in this client, and
  one solo ← there closes the pane and opens the agents view (CMD-92,
  HUB-01). Tests: internal/tui/dialogs/btw `TestAgentsHint`,
  internal/tui/app `TestBtwAgentsHint`.
- sxh before: `/btw ` in colour 231. Now bold. Pane behaviour: CMD-81.
  Tests: internal/tui/app `TestBtwHistoryBrowseClearAndReopen`,
  `TestBtwForkAndGates`.
- 2.1.353, live side by side 2026-12-20 (OWN-092, CMD-130; captures and
  method in captures/cc-2.1.353/btw/NOTES.md; the per-row table is in
  knowledge/14-tui.md, "The /btw pane (2.1.353 …)"). Unchanged from
  2.1.351 to 2.1.353 except one text: a reply that is a tool call
  answers `(The model tried to call <tool> instead of answering
  directly. …)` in 2.1.351 and `(Side questions can't run tools. Claude
  tried to call <tool> instead of answering directly. Try rephrasing or
  ask in the main conversation.)` from 2.1.352. What sxh did differently
  and now does as Claude Code:
  - the answer is drawn with the transcript's Markdown (bold, italic,
    highlighted code, boxed tables), not the panes' subset;
  - `Answering…` (glyph in the text colour, label in the terminal's)
    stays until the whole answer is there; no partial text;
  - a failed request answers `(API error: 400 <message>)` and a tool
    call the text above: plain, `c to copy`, no `f to fork`, not kept in
    the history (sxh showed `Side question failed: …` in red and `No
    response received`);
  - an empty reply is `✘ No response received` in the error colour;
  - the `▔` rule of a pane sits right under the conversation's last row
    (sxh left a blank row when idle);
  - `f`: the fork is named `what-is-the` (three words, 24 characters,
    `-2` for a second one), the record is `/btw <question>` with `⑂
    forked <name> (<id4>)`, and a question asked while a turn ran
    reports on the notifications row only;
  - the request: Claude Code's instruction block to the letter, the
    question as typed, and the conversation's thinking, effort, context
    management, metadata, safeguards and betas (`fallback-credit`, no
    `afk-mode`);
  - a read-only attachment: `Side questions aren't available when
    viewing a session read-only`.
  Tests: internal/history `TestL3SideQueryRequestAsClaudeCode353`,
  `TestL3SideQueryToolCallAnswer`, `TestL3SideQueryErrorAnswer`;
  internal/providers/anthropic `TestSideQuestionBetas`; internal/agents
  `TestClientForkDirective`; internal/tui/dialogs/btw
  `TestWaitingEmptyAndSynthetic353`; internal/tui/app
  `TestBtwStreamsAndCancelsOnEsc`, `TestBtwForkAndGates`,
  `TestBtwForkAskedMidTurnIsANotice`, `TestBtwSyntheticAndEmptyAnswers`,
  `TestBtwAnswerIsFullMarkdown`, `TestPaneRuleFollowsLastRow`, goldens
  `btw-*`; tests/tui `TestBtwPanelScrolls`, `TestBtwPaneIdleAndMidTurn`,
  `TestBtwMarkdownToolCallAndFork`.
  Also: a session that holds only a local command's record can fork a
  side question (sxh said `Nothing to fork yet. Send a message first.`).
  Left as they are: the menu row says "the model" (product name); the
  fork's own request (tools, hand-back) belongs to the agents' area.

### /bug and /feedback
- Menu: `/feedback  Send feedback to Anthropic or report a bug`, hint
  `[report]`; alias `/bug`. With nonessential traffic off: `/bug has been
  disabled via the CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC environment
  variable` (`/feedback …` likewise).
- 2.1.351 (live, 2026-12-20, captures/cc-2.1.351/close351/feedback-*.txt):
  three switches turn both commands off, and the answer names the first
  that is set, in this order: `DISABLE_FEEDBACK_COMMAND`,
  `DISABLE_BUG_COMMAND`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`
  (`/bug has been disabled via the DISABLE_FEEDBACK_COMMAND environment
  variable` with all three set). `/bug` is listed as `Report a bug or
  share your session`. With none set /feedback opens `Submit feedback /
  bug report` / `Describe the issue`. sxh before close351: the traffic
  variable did not turn them off; now it does (cmd_feedback.go
  `feedbackOffVars`; test `TestFeedbackOffWithoutNonessentialTraffic`).
  The claude-code-guide agent's last guideline follows the same
  switches (knowledge/06-agents-and-background.md).
- sxh: writes a local bundle (owner decision: telemetry); cancelling
  records `Feedback cancelled`.

### /cd
- Menu: `Move this session to a new working directory`, hint `<path>`.
  No argument: `Usage: /cd <path>`; missing: `Couldn't find a directory
  at /nonexistent.`; untrusted: `Moving to a new directory:`, path,
  question, `Claude Code'll be able to read, edit, and execute files
  here.`, `Security guide`, `❯ No, stay put` / `Yes, move here`,
  `enter to confirm · esc to cancel`; No → `Staying in <cwd>`.
- sxh before: trust question indented 2. Now 3, as Claude Code. Tests:
  `TestCdMovesSession`, `TestCdPromptDisclosesAndTellsTheModel`.

### /clear (aliases /reset, /new)
- Menu: `Start a new session with empty context; loops carry over, and
  the old one stays in /resume`, hint `[name]` (also on both aliases).
- No output; the new session keeps a title the user gave the old one
  and its transcript starts with `❯ /clear`.
- sxh before: dropped the title, no `/clear` row, aliases without hint.
  Now: as Claude Code (CMD-86). Test:
  `TestClearNamesTheNewSessionSilently`.
- Side by side after a turn with a Bash tool call (2026-12-11, owner:
  "sxh /clear clears the transcript and makes a new session, whereas
  Claude Code /clear only clears the conversation"; captures
  `clear-side-by-side.txt`, `sxh-after-clear.txt`). Claude Code also
  starts a new session id and transcript file (the new `.jsonl` starts
  with `custom-title` and `agent-name`, then the `/clear` command, and
  has no `agent-color`): the difference was never the id but what sxh
  showed and dropped around it.
  - Same in both: the screen right after (header kept, conversation
    gone, `❯ /clear`, nothing else), the rule keeps a /rename title, the
    colour is dropped, the permission mode kept, `/status` shows the new
    id and the title, `/resume` lists only the old session (the new one
    is empty), `--continue` after `/exit` opens the new one, the window
    title is unchanged, loops carry over (CMD-86).
  - Agents view (←): Claude Code keeps one row, `✻ current session  ws`,
    `1 awaiting input`, notice `… and end it`. sxh listed the old session
    as a second row under Completed (`demo-one  There is a.txt.`,
    `1 awaiting input · 1 completed`) and the new one by its title. Now:
    the old session is `cleared` (overview) and not listed while it runs
    nothing newer and no client is attached; the counts and `sxh agents`
    leave it out; the new row reads `current session` until it runs
    something, then its title (Claude Code, k6: `demo-six  OK.`). Claude
    Code's quirk, followed too (second follow-up): when the agents view
    was opened before `/clear` (the session is then a background job),
    its row keeps the old conversation (`✻ demo-three  There is a.txt.`,
    `1 awaiting input`, `… and keep it running`, k3) until the new
    session runs something; sxh remembers that the view had opened in
    this client (`hub.Options.ClearedHeld`). Test:
    `TestHubClearAfterHubKeepsOldRow`.
  - Background shell: Claude Code keeps it (`1 shell · ↓ to manage`
    stays; `/tasks` lists it); sxh left it with the old session (footer
    lost it, its exit would have notified the old session). Now the
    daemon moves the running processes and monitors to the new session.
  - Effort: sxh showed `◐ medium · /effort` again and its slider went to
    medium after `/effort high`; Claude Code shows no notice and keeps
    high. Now the session's configuration carries over (effort, model,
    permission rules, added directories, launch flags; not the API key
    fingerprint, not the shell's working directory), no notice is shown
    before the new session's model list is known, and the saved effort
    (`modelSettings.<model>.effortLevel`) counts as the default: the rule
    shows no label after `/effort high (saved as your default …)`, as in
    Claude Code.
  - Added directories: Claude Code keeps them (the next request lists
    `Additional working directories`); sxh dropped them. Now kept.
  - What the daemon keeps for the old session: it stays idle and
    resumable; its mods end (`session.end` `clear`, MOD-130), its loops,
    background processes and monitors move; nothing else runs for it.
  - Bash working directory: Claude Code goes back to the start
    directory after `/clear` (`cd sub && pwd` → `…/ws/sub`, then `pwd`
    → `…/ws`; allow rule for Bash, `clear-cwd.txt`); sxh does the same
    (`shell.cwd` is not carried).
  - Seen on the way, aligned too: a background Bash call folds like any
    shell call (`Ran 1 shell command`, CMD-112; the done row's
    `· 1 shell still running` stays until a user record such as a
    prompt or `/effort` follows, not after `/color`), and the prompt's
    `❯` is the terminal's default colour while idle, 246 while a turn
    runs (CMD-113). Captures `bg-shell-group.txt`, `prompt-glyph.txt`.
  - Agents view header after `/clear`: Claude Code names the model
    (`New sessions: Opus 5.5`); sxh showed `default model` until a turn
    named one, since the cleared session's config has none yet. It now
    names the model model.list reported (`sxh-clear-followups.txt`).
  - End to end: `TestClearKeepsShellAndOneAgentsRow` (tests/tui).
  - Requirement CMD-110. Tests: `TestClearCarriesProcessesConfigAndOneRow`
    (internal/server), `TestHubClearKeepsOneRow`,
    `TestHubClearAfterHubKeepsOldRow` (internal/tui/hub),
    `TestClearShowsNoEffortNotice` (fails without the fix with
    `● high · /effort`: the model list arrives after a few frames),
    `TestHubNamesListedModelBeforeATurn` (internal/tui/app).

### /color
- Hint `[red|blue|green|yellow|purple|orange|pink|cyan|default]`.
  `/color` → a random colour `Session color set to: cyan`; `/color foo` →
  `"foo" isn't an available color. Options: red, blue, green, yellow,
  purple, orange, pink, cyan, default`; `default` → `Session color reset
  to default`. Same. Test: `TestColorRecordsAsClaudeCode`.

### /compact
- Hint `<optional custom summarization instructions>`. While it runs:
  `Compacting conversation… (Ns)` spinner; then `Compacted (ctrl+o to
  see full summary)`. No notice on the notifications row.
- sxh before: also showed `Conversation compacted (ctrl+o for the
  summary)` for 8 s. Now: the record only. Test: `TestCompactRecords`.

### /config (alias /settings)
- Menu: `Open settings`, hint `[key=value]` (also on `/settings`).
- `/config foo=bar` → `foo isn't a /config setting. Run /config to see
  what's available.`; `/config theme=light` → `Set Theme to light`;
  `/config help` lists `key=value|…` (capture `cfghelp-cw.txt`), with
  `model=default|sonnet|opus|haiku|fable|best|sonnet[1m]|opus[1m]|fable[1m]|opusplan`
  and `language=<value>`.
- The dialog: tabs `Settings  Status  Config  Usage  Stats`; the selected
  tab is bold on the suggestion colour while the tab row has the focus,
  bold reverse while the search line or the list has it; `⌕ Search
  settings…` focused on open; rows in Claude Code's order. Rows sxh was
  missing: `Always deliver in this session` (off / from your sessions on
  this computer / from anyone; `Set Always deliver in this session to
  from anyone`), `Project instructions · cc-plugin-agents-md`
  (claude-md, claude-md-or-agents-md default, claude-md-and-agents-md,
  managed-only; bad value `Project instructions takes one of: …`), a dim
  note `Thinking can't be turned off for Opus 5.5` under Thinking mode.
  Rows Claude Code hides until set: Prompt suggestions, the push rows,
  remote delivery notices. `Auto-update channel` reads `disabled (set by
  env: CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC)`.
- Kept out (owner decisions): `Continue automatically at usage limit`,
  `Switch models when a message is flagged` (`switchModelsOnFlag`),
  `Claude in Chrome enabled by default`.
- Now: as Claude Code (CMD-88). Tests:
  `TestConfigRowsAndKeysAsClaudeCode`, `TestConfigMessagingGroup`,
  `TestGoldenConfig`, `TestGoldenConfigSearch`.

### /context
- Hint `[all]`. `Context usage`, the 10×10 grid (20 columns wide on a
  wide terminal), three columns, then the legend: `Opus 5.5`,
  `claude-opus-5-5`, `22.5k/400k tokens (6%)` (the denominator is the
  auto window while none is set; `1m` once `/autocompact 1m`),
  `Estimated tokens by category`, `⛁ System prompt …`, `⛶ Free space …`,
  `⛝ Autocompact buffer: 33k (8%)`; then `Auto-compact window:  auto
  (400k tokens)` (two spaces), `13 skills`, `/context all to expand`.
- sxh before: model id only, `/1m`, two columns, one space. Now as
  Claude Code (CMD-84). Tests: `TestGoldenScreens` (context-grid),
  usageview tests.

### /copy
- `/copy` → `Sent to your terminal's clipboard (3 characters, 1 line)` /
  `If paste fails, use /tmp/claude-<uid>/response.md`; `/copy 2` with
  one reply → `Only 1 assistant message available to copy`; `/copy foo`
  → `Usage: /copy [N] where N is 1 (latest), 2, 3, … Got: foo`. Same
  (sxh's file is under `/tmp/sxh-<uid>/`). Tests: `TestCopyLastAndNthReply`,
  `TestCopyCodeBlockPicker`.

### /diff
- `Toggle the diff panel showing uncommitted changes`; records `Diff
  panel shown` / `Diff panel hidden`. Same. Tests: tests/tui diffdock scenarios.

### /effort
- Hint `[low|medium|high|xhigh|max|auto|ultracode [on|off]]`. Slider:
  `Effort` (bold), `Faster … Smarter`, the track dim with a bold `▲`,
  bold `Ultracode` and a dim `off`, the levels dim except the chosen one
  (bold, in its colour: medium 114), `tab to toggle`; `←/→ to adjust · s
  to use this session only · enter to save · esc to cancel`. Esc →
  `Cancelled`; `low` → `Set effort level to low (saved as your default
  for new sessions): Quick, straightforward implementation with minimal
  overhead`; `foo` → `Unknown option: foo. Options: low, medium, high,
  xhigh, max, auto, ultracode [on|off]`; `auto` → `Effort level set to
  auto`.
- sxh before: `▲` and `Ultracode` in colour 231, the level not bold.
  Now bold (CMD-89). Test: `TestEffortSliderBold`, `TestEffortCommand`.

### /exit (alias /quit)
- `Exit the CLI`, no hint. Not re-run in this pass (it ends the
  captured session); the exit line and the exit guard are recorded in
  knowledge/14-tui.md (`Resume this session with: …`) and match sxh's.

### /export
- Hint `[filename]`. Menu `Export conversation`, `❯ Copy to clipboard
  Copy the conversation to your system clipboard` / `Save to file  Save
  the conversation to a file in the current directory`, `↑/↓ to navigate
  · enter to select · esc to cancel`; Esc → `Export cancelled`.
- Save to file: caption `File name`, a bare `> <date>-<time>-<slug>.txt`
  field with a reverse caret, `enter to save · esc to go back`; empty →
  `✘ File name is required` (error colour); Esc → back to the menu. An
  existing file: `Overwrite this file?` (bold, warning colour), `A file
  with this name is already there.`, the path dim, `❯ No, change the
  name` / `Yes, overwrite` (no numbers), `enter to confirm · esc to go
  back`. Done: `Conversation exported to <path>`; Ctrl+U in the field
  shows `ctrl+y to paste deleted text` on the rule.
- sxh before: a boxed `File name:` field, numbered options, `enter to
  select`. Now as Claude Code (CMD-89). Tests:
  `TestExportMenuClipboardAndFile`, `TestGoldenExportMenu`.
- Default file name (2.1.337 `kxr`): `YYYY-MM-DD-HHMMSS-<slug>.txt`, the
  slug made from the first user message (cut to 49 characters plus `…`
  when longer than 50, lower case, only `a-z0-9`, space and `-` kept,
  spaces to `-`); with no usable message `conversation-YYYY-MM-DD-HHMMSS.txt`.
  sxh matches (`internal/tui/app/cmd_export.go` `defaultExportName`).
  Source: [knowledge/salvaged-worktrees.md](knowledge/salvaged-worktrees.md#agent-ccgaps).

### /fast
- Menu `Toggle fast mode (Opus 5.5)`, hint `[on|off]`. Without a
  reachable account: `↯ Fast mode`, `High-speed mode for Opus 5.5. Draws
  from usage credits at a higher rate. Separate rate limits apply.`, `✘
  Fast mode is currently unavailable`, `Learn more:
  https://code.claude.com/docs/en/fast-mode`, `esc to cancel`; Esc →
  `Fast mode OFF`; `/fast on` → `Fast mode unavailable: Fast mode is
  currently unavailable`.
- sxh: the menu line now uses the display name (was the model id); the
  panel stays provider-neutral (owner decision: account check).

### /focus
- `Toggle focus view: just your prompt, summary, and response`; `Focus
  view enabled` / `Focus view disabled`. Same. Test:
  `TestFocusRecordsAsClaudeCode`.

### /fork
- Hint `[prompt]`. Output `session waiting for a prompt · <name> ·
  <id8>`; `· edits this checkout` is added only when the fork works in
  the source's checkout; a fork of a session in the main checkout
  carries a briefing note to its model.
- sxh before: the chip on every fork. Now as Claude Code (CMD-85).
  Tests: `TestForkEditsIn`, `TestForkTellsTheModelHowToReachTheCopy`,
  `TestForkInBackgroundWithPrompt`.

### /goal
- Hint `[<condition> | clear]`. `/goal foo bar` → `Goal set: foo bar`;
  `/goal clear` → `Goal cleared: foo bar`; no argument and no goal: pane
  `Goal`, `No goal set` (dim), `/goal <condition> to set one`, `esc to
  close`. sxh before: `No goal set` not dim. Now dim. Tests:
  tests/tui `TestGoalIndicator`, `TestGoalStatusRows`.

### /heapdump
- Two paths (`.heapsnapshot`, `-diagnostics.json`), RSS lines, warnings,
  `Open the .heapsnapshot in Chrome DevTools → Memory → Load to inspect
  retainers.` sxh writes a Go `.pprof` with Go's memory lines (runtime
  difference, differences-from-cc.md).

### /help
- Hint `[command]`. `/help clear` → `/clear [name]`, the description,
  `Also: /reset, /new`, `Docs: https://code.claude.com/docs/en/commands`.
- The dialog: `Help  General   Commands   Custom commands`; General:
  intro, a blank line, `New here? Run /powerup to learn the features
  most people miss.` (44+ rows), `Shortcuts` in three columns (the `?`
  panel's), `For more help: …`; footer `←/→ to switch · esc to close`.
  Commands tab: focus on the tab row (`↓ to navigate · ←/→ to switch ·
  esc to close`), ↓ to `⌕ type to search` (`esc to go back`, `esc to
  clear` with a query), ↓ into the list (`↑/↓ to navigate`), ↑ on its
  first row back; the selected tab dims while search or list has the
  focus; the cursor row's `❯` is dim until the list has it; `↓ N more`.
- sxh before: search focused on open, `⌕ Search…`, two columns of
  shortcuts with `· needs …` notes. Now as Claude Code (CMD-87). Tests:
  internal/tui/dialogs `TestHelpAndShortcuts`, internal/tui/app
  `TestHelpCommandsTabSearch`, `TestHelpTallLines`, goldens.

### /hooks
- `Hooks`, `no hooks yet`, `This menu is read-only. To add or change a
  hook, edit settings.json or ask Claude. Learn more` (link on the same
  line), `❯ All events`, `enter to view · esc to close`. sxh before: the
  URL on its own line, its own footer. Now as Claude Code. Tests:
  `TestGoldenHooksList`, `TestGoldenHooksDetail`.

### /ide
- Hint `[open]`. In a terminal without an IDE, Claude Code tries to
  install its extension (`Couldn't install the Claude Code extension in
  Cursor: Command failed with ENOENT: cursor --force --install-extension
  anthropic.claude-code` …, and `couldn't install IDE extension ·
  /status for details` on the notifications row); `/ide open` → `No IDEs
  with the Claude Code extension found.` sxh has no extension to install:
  `Connect to an IDE`, `No available IDEs detected` (differences-from-cc.md).
  Corrected 2026-12-24: sxh still has no extension of its own, but since
  OWN-037 `/ide` installs Anthropic's extension into a running editor of
  VS Code's family as Claude Code does (internal/ide/install.go,
  internal/tui/app/cmd_ide.go); `/ide open` with none found answers
  `No IDEs with the sxh extension found.`

### /init, /insights
- Prompt commands: no local output; the prompt goes to the model. Same
  (`/init` writes AGENTS.md, owner decision).

### /keybindings
- `Open your keyboard shortcuts file`. First run: `Created <home>/.claude/keybindings.json
  with template. Opened in your editor.`; later `Opened <path> in your
  editor.` Same, with `~/.sxh/keybindings.json` and sxh's action names.
  Reloading the file shows no notice in Claude Code; sxh showed
  `keybindings reloaded` (removed). Test:
  `TestKeybindingsWarningReloadAndCommand`.

### /list-agents (alias /peers)
- `List subagents, teammates, and other Claude sessions you can message`.
  `This session: <name> [<id6>] (the name other sessions use to message
  it)`, `Other Claude sessions (1):`, `[idle]  ·  mybranch ⑂  ·  <cwd>  ·
  started 14m ago` (finished turns read `idle`; forks get `⑂`).
- sxh before: `completed`/`failed` states, no fork mark. Now as Claude
  Code; sxh lists every daemon session (D13). Tests: internal/tui/dialogs `TestListAgentsText`, internal/tui/app
  `TestListAgentsIsARecord`, `TestTUI5GoldenPeers`.
- 2026-12-24 (OWN-118): teammates of an agent team are listed under
  `Teammates (N):`, as in Claude Code; see the note in §3.

### /login, /logout
- `/login`: `Login` dialog with the three sign-in methods; Esc → `Login
  interrupted`. Account: not wired (owner decision; sxh's `isn't
  available` text).

### Skills in a–l (`/batch`, `/claude-api`, `/code-review`, `/dataviz`, `/debug`, `/deep-research`, `/doctor`, `/fewer-permission-prompts`, `/loop`, `/keybindings-help`)
- Prompt skills: no local output. `/keybindings-help` is model-only: it
  stays out of the `/` menu and typed it answers `This skill can only be
  invoked by Claude, not directly by users. Ask Claude to use the
  "keybindings-help" skill for you.` (sxh: "the model"). `/debug`'s
  menu notice names its log file (`Logging to ~/…/debug/<session>.txt`).
  `/deep-research` reads `[dynamic workflow] Deep research harness — …`
  without sxh's `(user)` suffix. sxh before: listed the model-only
  skill, `(user)`, no log file. Now as Claude Code. Tests:
  `TestModelOnlySkillAnswer`, bundledskills tests.

### Footer: `← for agents`
- Claude Code 2.1.341 (agents-hint-timing.txt; 2.1.337 bundle ize(),
  `k0n=1e4`, gW): `⏵⏵ auto mode on (shift+tab to cycle) · ← for agents`
  for 10 s from the moment the session's screen mounts: at start (seen
  2 s to ~10 s), and again after each return from the agents view
  (shown 0.8 s after Esc, gone 11.5 s after it, however long the agents
  view stayed open), and when a session is restarted from it. A prompt
  does not hide it. It needs an empty prompt (`isInputEmpty`), the ←
  gesture available and vim not holding ←. The same slot shows `← N
  agents` (count warning/success for 2.5 s after a change, then dim)
  while other sessions wait for the user, and `← N done` (success) when
  some just finished; those do not expire.
- sxh before: the 10 s ran only from start. Now: backFromHub restarts
  it on every return from the agents view (Esc, Enter on the session,
  one of its subagents, another session) (CMD-91). Tests: internal/tui/app
  `TestAgentsHintBackFromHub`, `TestFooterForAgentsInAFreshSession`.
- The ← gesture (HUB-01; live 2.1.341, left-gesture.txt): one ← on an
  empty prompt opens the agents view at once: during a turn, with
  queued messages, in shell mode with `!` alone. It must be a solo
  keypress (2.1.337 input loop: `soloKeypress = F(O,Ca)===1`, the only
  key of its terminal read): `send-keys Left Left` in one write opens
  nothing. Text in the prompt: the cursor moves, no message (cursor at
  the end or the start). Shift, Ctrl, Alt and Super+← are editing keys.
  2.1.341 has neither 2.1.337's absorb (a ← within 150 ms of the last
  press or 1 s of the last fire, BFs=150, er=1000) nor its attach arm
  (`Ambiguous ←, press again to detach`, os=150, $Fs=3000; compiled out
  in 2.1.337 already, `$$o` returns false): those strings are gone from
  its bundle, and live ←, Esc, ← within 0.7 s opens the view again.
  2.1.341's `Cannot open agents — you have unsent text…` and `… a task
  is running in the foreground.` did not show for ← in any case tried.
- sxh before: two ← within 3 s, the first showing `press ← again for the
  agent list` (HUB-01 "adapted"). Now: one solo ← (cmd_footer.go
  leftGesture: a ← waits soloGap, 8 ms, for another key of the same
  read, and one within 8 ms after another key is not solo; noteKey
  numbers the keys), the composer's empty test counts `!` alone as
  empty, and the /btw pane uses the same gesture. Tests: internal/tui/app
  `TestLeftSoloGesture`, `TestTUI5HubOpenLeftAndLeave`,
  `TestBtwAgentsHint`, `TestLeftArrowOpensAgentsOff`,
  `TestL2TUI5TasksAndHub`; tests/tui `TestLeftArrowOpensAgentsSetting`
  (default, burst, off).

### Agents view: footer, `?` grid, "/" menu, Ctrl+X on the attached session
- Claude Code 2.1.341 (hub-footer-menu.txt): the footer starts with the
  window's permission mode in its colour without `on` and the cycle hint
  (`⏵⏵ auto mode`, 220; plan 73, accept edits 147, bypass and don't ask
  211; nothing in the default mode). Rows: `⏵⏵ auto mode · enter to
  return|open · space to reply · ctrl+x to remove · ? for shortcuts`
  (the session the view came from included); typed task `… · enter to
  create · esc twice to clear · ctrl+f to find`; one Esc `esc again to
  clear` for about 800 ms; header `… · enter to collapse · ctrl+x to
  remove all · ? for shortcuts`; find `… · enter to open · esc to clear`;
  shell `… · ! for shell mode`; `ctrl+x to confirm`, peek and rename
  without the mode. Shift+Tab does not change it. `?` grid: rename, find,
  jump groups, switch views, `ctrl+j to add a line`, `@ to mention`, pin,
  `alt+1-N to open`, `ctrl+x to stop|remove`, `esc to quit` (also when
  Esc returns), `? to close`; Shift+↓ still reorders but is not listed.
  Rules dim (SGR 2), group names bold in the default colour.
- "/" menu: 80 entries, every session command, `/name` in a 33-cell
  column then `<kind> · <description>` (`command`, `skill`, `workflow`,
  `model` for /model), above the input in place of the footer, the
  user's and project's first then all by name, height/2−1 rows then
  `↓ N more`; a long name keeps its end (`…long-skill-name-for-width-test`).
  Enter: /model, /effort, /fast open the "for new sessions from this
  window · not saved" pickers, /resume its picker, /exit leaves printing
  nothing; skills, workflows, /diff, /output-style are completed and the
  next Enter starts a session that runs them; every other command:
  `/<name> isn't available in agent view. Open a session and run it
  there`, the text stays; an unknown name is a task; /login opens the
  login dialog, /logout leaves (owner decision: refused in sxh).
- Ctrl+X on the session the view came from: first `stopped · ctrl+x
  again to remove` and `ctrl+x to confirm`, second removes the row; Esc
  then prints `Your session moved to the background. Resume it with:
  claude --resume <job id>` (that id does not resume, the transcript is
  kept). Ctrl+C twice or /exit from the view print nothing.
- sxh before: the model name first; `esc×2 to clear`; `esc again to
  clear` until the next key; no `ctrl+x to remove` on the attached
  session, which Ctrl+X refused; reorder and F1 in the grid, `ctrl+j for
  newline`, `esc to return`; rules in 244, group names in 231; the "/"
  menu listed only sxh's seven defaults commands below the input and
  answered `is not a hub command` for others; the resume hint on every
  way out. Now as Claude Code (HUB-10, HUB-11, HUB-12): the removed
  attached session is kept and hidden (`session.update merge_metadata
  {hub_removed_at}`, feature `overview_removed`), the exit line names an
  id that resumes. Rows by height (HUB-16): the first row empty, the
  header block cut from the top while a short list fits, one session
  inside the explained sections (the session's row no longer goes at
  17 rows). Tests: internal/tui/hub `TestHubLayoutByHeight`,
  `TestHubLoneRowKeepsSections`, `TestFooterModeAndEsc`,
  `TestHubSlashMenuWrapsAtSpaces`, composer `SlashByName` (names
  holding the query, those it starts first; descriptions wrap when
  every match fits; an empty row under the menu, the footer row empty),
  `TestHubSlashMenu`, `TestStopOnCameFromSessionRemovesIt`,
  `TestLeaveFromViewIsSilent`; internal/tui/app
  `TestHubRemoveAttachedSession`; cmd/sxh `TestPrintExitLine`;
  internal/server `TestOverviewRemovedSessionStaysResumable`.

### `?` panel
- `ctrl+z to suspend` is listed while the session runs in the terminal;
  after `/background` the session belongs to Claude Code's background
  service and the entry leaves the `?` panel and `/help`. sxh's client
  can always be suspended: the entry stays.

Claude Code has no non-account a–l command that sxh lacks. Not wired,
owner decisions (account, login, telemetry, claude.ai): `/login`,
`/logout`, `/feedback` (`/bug`) sending to Anthropic, `/extra-usage`,
`/install-github-app`, `/install-slack-app`, `/desktop`, `/chrome`,
`/advisor`, `/import`, `/design-*`, `/limit-reset`, `/cloud-plugins`,
`/access`, `/daemon`, `/brief`, `/install`.

## 13. Commands m–z, live against Claude Code 2.1.341 (2026-12-11)

Every slash command whose name starts with m–z (sxh's and Claude Code
2.1.341's, aliases included) was run side by side in an idle session:
Claude Code 2.1.341 and sxh, both isolated (fresh home, `env -i`, the
parity stub as the API, a blocking proxy, nothing sent to Anthropic).
Captures: `captures/cc-2.1.341/slash-mz/` (`cc-*` Claude Code, `sx-*`
sxh before the fixes). Branch `worktree-agent-slashmz`; requirements
CMD-93 to CMD-105.

| Command | Difference found (sxh before) | Fixed |
|---|---|---|
| all records | Local-command output was plain text: backticks, `**`, `> ` shown raw (e.g. the `/memory` quote, `/mcp`'s empty text) | Drawn through the Markdown of Claude Code's records: code spans in the suggestion colour, bold, italic, `▎` quotes, layout kept; stderr plain (CMD-93) |
| all dialogs | Titles in the accent colour; the selected tab white on blue | Bold default-colour titles; the selected tab bold black on the suggestion colour, bold reverse once the focus is below the header (CMD-95) |
| aliases | No argument hint after an alias | The hint shows for aliases too (CMD-94) |
| `/memory` | Old browser: focus on the toggle, imports as `  L`, folder opened in the editor, no `Loading memory files` row | Claude Code's labelled list and focus model, `· L` imports, last opened file focused, the folder through the system opener (dialog stays open), the loading row (CMD-96) |
| `/model` | Plain numbers, no colour for the current model, hint without `↑/↓ to navigate`, no ✔ for an ANTHROPIC_MODEL session model, `/model default` said `claude-opus-5-5 (default)`, no environment note | As 2.1.341 (CMD-97): dim numbers, success-coloured current row, Custom model row, `Opus 5.5 (default)`, `ANTHROPIC_MODEL is set to …` line |
| `/permissions` | `Mode: auto` line, a boxed `Search…` field, the list focused at once, `No rules match`, `Type to filter · enter to keep · esc to clear` | No mode line, `⌕ type to search`, header focus first, ↓/↑ between header and list, type-to-search, `esc to clear`, `No rules match "x"` (CMD-98) |
| `/plan` | `Planning: ~/.sxh/plans/<file>.md` row above the composer | Gone, as in 2.1.341 (CMD-105; PLAN-02 updated) |
| `/powerup` | ` ❯ ○ Title · tagline`, `Esc-Esc`, hint `enter to view · esc to close` | `❯ ◯ Title` with an aligned dim tagline column, `/rewind, esc twice`, `↑/↓ to navigate · enter to view · esc to close` (CMD-104) |
| `/resume` | Boxed search, the full workspace path, the current session listed (`· current`), `created` status word, 2.1.337 hint order, ctrl+w always offered | One-row search, the folder name, current session left out, no `created`, `space to preview · enter to resume · ctrl+a … · ctrl+b … · ctrl+r to rename · esc to close`, ctrl+w only with worktree sessions (CMD-99) |
| `/scroll-speed` | `Terminal  ghostty` | `Terminal:  ghostty` (CMD-104) |
| `/skills` | Listed the 18 bundled skills | Bundled skills are not listed (`No skills yet` when only those exist) (CMD-100) |
| `/stats` | Overview and Models stacked on one page, months spread evenly, model ids, hint `r to cycle dates · ←/→ to switch · ↑/↓ to scroll · esc to close` | Overview and Models sub-tabs with Claude Code's focus model and hints, month names over the week each starts in, `Sonnet 5.5`-style names, `● name (N%)`, ctrl+s copies (CMD-103) |
| `/status` | Labels plain, value column at the longest label + 1, `↑/↓ to scroll` always | Bold labels, values two cells after the longest `Label:`, the scroll hint only on overflow (CMD-102) |
| `/theme` | Subtitle not dim, plain ✔, the preview diff with an extra column and no highlighting, a colour-sample row, hint `enter to select and save · esc to cancel` | As 2.1.341 (CMD-101) |
| `/usage`, `/cost` | Dim lines with a 23-column label pad, `Total code changes: not reported`, wall time 0s before the first turn | Bold labels, values at the longest label + 2, `0 lines added, 0 lines removed`, wall time at least the time since this client attached (CMD-102) |
| `/vim` | A hidden redirect stub opening Config | Unknown command, as 2.1.341 (CMD-105) |
| `/workflow-authoring` | `/` menu line was the model-facing description, listed as `(user)` | `Load the reference for writing Workflow tool scripts`, in the bundled group (CMD-100) |
| `/workflows` | `Ask Claude to run a workflow…`; `Dynamic workflows dialog dismissed` toast on every close | `Ask the model …`; the dismissal shows only when closed while a turn runs (CMD-104) |
| `/output-style` | Style descriptions differed | Claude Code's descriptions with `The model` (CMD-100) |
| `/resume` (empty project) | Fell back to `All workspaces` / `No sessions yet` when this project had no other session; ctrl+b hidden outside git; no branch word on rows outside git | Stays on the project (`No sessions in this project yet`), ctrl+b always offered, `HEAD` as the branch outside git (CMD-99) |
| `/permissions` Allow intro | `sxh won't ask before using allowed tools.` unless the mode was auto | `sxh won't ask for these. Rules off in auto mode aren't listed.` whenever the Auto mode tab exists (CMD-98) |
| `/status` rows | No `Auth token`, `API key`, `Proxy` rows; the automatic session name shown as the name | `Auth token:  none` / `API key:  ANTHROPIC_API_KEY` from runtime.keys, `Proxy:` from HTTPS_PROXY/HTTP_PROXY, `/rename to add a name` for the automatic `<folder>-MMDD-HHMM` name (CMD-102) |
| `/stats` empty | `↓ to navigate` offered with nothing below; r and ctrl+s live | `←/→ to switch · esc to close`, then `↑ to navigate · ←/→ to switch · esc to close`; r and ctrl+s off (CMD-103) |
| `/skills` close | `No changes` record when closed unchanged | No record (`Skills dialog dismissed` only while a turn runs) (CMD-100) |
| `/model` default row | `(currently claude-opus-5-5)` | `(currently Opus 5.5)` (CMD-97) |
| `/mcp` with servers | Details in a column (`demo           5 tools`), `retrying` after a failed server, plain group headings and labels, values one cell after the longest label, `tools · prompts · resources`, plain `Learn more:` | CC's layout: detail three cells after each name, nothing after a failed server, bold headings and labels, values two cells after the longest, `tools · resources · prompts` with dim dots, dim `Learn more:` (CMD-106) |
| MCP invalid `tools/list` | Took any list | Claude Code's MCP SDK check: one invalid tool (`"required": null`, a missing `name`, `type` not `"object"`, `properties` not an object, …) refuses the whole list; retried after 250, 500 and 1000 ms, then `Failed to fetch tools: Invalid result for tools/list: tools.2.inputSchema.required: Invalid input: expected array, received null` in the log; connected with no tools: `⚠ demo   couldn't load tools · connected`, Status `⚠ connected · couldn't load tools`, the text as Issue (CMD-107) |
| MCP tool left out | Took any schema | Claude Code's JSON Schema check (draft 2020-12 meta-schema, ajv's first error): the tool is left out, the others stay: `✔ demo   4 tools · 1 tool left out`, `Issue:  The model wasn't given 1 tool because the API would reject its input schema. Once the server is fixed, choose Reconnect.` and `“fail”: “schema/properties/x must be object,boolean”`, a `Skipping tool` log line, the `# Unavailable MCP Tools` notice to the model (CMD-108) |
| `/release-notes` | `All versions · 53 versions` rows, every version at once, `enter to view · esc to close`, a plain dim notice | Counts in a dim column three cells after the longest label, the list windowed with `↓ N more`, `↑/↓ to navigate · enter to view · esc to close`, the `∷ Version X:` notice row with its `· item` lines in dim italics (CMD-109) |

Compared and found matching: the `/` menu descriptions and argument
hints of every other m–z command; `/mcp` (empty and with arguments);
`/output-style` listing, set and unknown-style texts; `/rename <name>`;
`/reload-skills`; `/sandbox exclude` and unknown subcommands;
`/tasks` (`/bashes`); `/terminal-setup`; `/tui` (classic keeps the owner
decision's text); `/subtask`; `/recap`; `/skill-doctor`; `/plugin help`
(sxh lists only the subcommands it supports).

Kept by decision or by design (each recorded with its reason in
docs/differences-from-cc.md §9, owner decision 2026-12-11):

- `/model`: the provider's models with `r to refresh` (provider-neutral;
  Claude Code lists Anthropic's aliases).
- `/status`: no `Features` (names the variable that turns off Anthropic
  traffic, which sxh never sends), `Peer address` (Claude Code's own
  socket), `Managed settings (remote)`, `Organization policy` (account).
- `ctrl+z to suspend` stays in `?` and `/help` after `/background`
  (Claude Code's background service then holds the session; sxh's client
  can always be suspended).
- `/tui classic`: "sxh only has the fullscreen renderer."
- `/release-notes`: sxh's embedded CHANGELOG.md, never fetched; a
  wrapped item's lines joined (Claude Code keeps the first line of each
  item, its changelog having one line per item).
- Account, subscription and claude.ai commands (`/mobile`,
  `/privacy-settings`, `/upgrade`, `/voice`, `/passes`, `/radio`,
  `/stickers`, `/remote-control`, `/teleport`, `/schedule`,
  `/usage-credits`, `/web-setup`): owner decision, sxh's
  provider-neutral text.
- `/stop` stays an alias of `/interrupt` (HUB-14); Claude Code 2.1.341
  answers `Unknown command: /stop. Did you mean /loop?`.
- sxh's own commands: `/msg`, `/profile`, `/remember`, `/remove-dir`,
  `/steer`, `/stop-agents`, `/todos`, `/unqueue`.
- `/plugin`: sxh's marketplace (owner decision); Claude Code without
  network shows `Couldn't load marketplace 'anthropic-plugin-directory'`.
- `/sandbox`: Claude Code opens on Dependencies because its Linux
  sandbox needs socat; sxh's sandbox does not use socat, so it opens on
  Mode when its own dependencies are there.
- `/rewind`: Claude Code lists every slash command typed as a restore
  point, because its local commands are user messages of the
  conversation; sxh's local commands are not part of the conversation,
  so its rewind points are the prompts.
- `/stats` ctrl+s: Claude Code copies a picture of the stats; a terminal
  clipboard carries text, so sxh copies the text.
- `/usage`: the `Spend limit · Shown once your gateway reports one` row
  stays (sxh always talks to a gateway; Claude Code shows the row in its
  gateway mode).
- `/stats` `Longest session`: sxh-daemon measures a session from its first
  to its last model request, Claude Code from its first to its last
  transcript message.

### 13.1 Per-command record (Claude Code 2.1.341, live 2026-12-11)

Each entry: what Claude Code 2.1.341 does (the `/` menu line, the
argument hint, aliases, texts, dialog, keys, defaults, errors, what it
records), then sxh before, what changed and the test. "Record" is what
stays in the transcript: `❯ /cmd args` and its `⎿` reply; "nothing"
means the command leaves no row at all. Captures are in
`captures/cc-2.1.341/slash-mz/` (how each was made: `notes.txt` there).
Menu lines and hints: `menu.txt`, `cc-hints*.txt`.

**/mcp**
- CC: menu `Manage MCP servers`; hint `[reconnect|enable|disable (<server>|all)]`; no alias. With no server, no dialog: the record `No MCP servers loaded. If you just added one, restart Claude Code. If you declined a project's server, run claude mcp reset-project-choices first. claude doctor finds config problems. To add one, run claude mcp --help or see https://code.claude.com/docs/en/mcp`, the commands as code spans (`cc-arg1`, `cc-mcp`).
- CC with servers (`cc-mcp-srv2`, `cc-mcp-two`; the repo's test server at user scope): bold `MCP servers`, dim `1 server`, the group heading `    User MCPs` bold with its path dim, rows `❯ ✔ demo   5 tools` (glyph in its status colour, the focused name in the suggestion colour, the dim detail three cells after the name: no column), `✘ broken-server` with no detail, `◯ demo` when turned off; `Learn more: https://code.claude.com/docs/en/mcp` dim; hint `enter to view · esc to close` (`↑/↓ to navigate · ` first with two servers or more). Enter: bold `demo`, dim `MCP server`, bold labels two cells after the longest (`Status:           ✔ connected`, `Command:`, `Config location:`, `Capabilities:     5 tools · 1 resource · 1 prompt` with dim dots; a failed server has `Issue:` and `Log:` after Status), actions `View tools`, `Reconnect`, `Disable in this project`, `Back`, hint `↑/↓ to navigate · enter to select · esc to go back`. View tools: bold `Tools for demo`, dim `5 tools`, the names, `↑/↓ to navigate · enter to view · esc to go back`. A tool: bold `echo`, dim `demo`, `Full name:  mcp__demo__echo`, bold `Description` and `Parameters`, `● text (required): string`, `esc to go back`. Closing leaves nothing. Arguments record `Reconnected to demo`, `Turned off MCP server "demo"`, `Turned on MCP server "demo"`, `MCP server "nope" not found`, `All MCP servers are already on`, `Turned off 1 MCP server`; `/mcp foo` opens the dialog.
- Quirk, now copied (owner decision 2026-12-11: as Claude Code). Two checks, probed live with the test server's `MCPTEST_BAD_SCHEMA` modes (`cc-bad-<mode>-list`, `-detail`, `-log.jsonl`):
  - The MCP SDK's schema refuses the whole `tools/list` over one tool: `inputSchema` absent, `null` or not an object (`expected object, received undefined|null|string`), `type` not `"object"` (`expected "object"`), `properties` not an object (`expected record, received null|array`), `required` not an array of strings (`expected array, received null|string`, `required.0: … expected string, received number`), `name` not a string. `null` is not "absent". Issues come in schema order, joined with `, ` (`two_errors`, `two_tools`). Not checked: `outputSchema`, a top-level `anyOf`. The log has `tools/list failed (Invalid result for tools/list: tools.2.inputSchema.required: Invalid input: expected array, received null); retrying in 250ms` (then 500ms, 1000ms) and the error `Failed to fetch tools: …`; the server stays connected with its prompts and resources: list `⚠ demo   couldn't load tools · connected` (⚠ in the warning colour), detail `Status:  ⚠ connected · couldn't load tools`, `Issue:` the whole text (wrapped under the value, two columns short of the edge), no `Log:`, no `View tools`.
  - A tool that passes is then checked against the JSON Schema meta-schema, ajv's first error: `schema/properties/x must be object,boolean`, `schema/properties/x/type must be equal to one of the allowed values`, `schema/properties/x/required must be array`, `schema/properties/x/items must be object,boolean`. That tool is left out, the others stay: list `✔ demo   4 tools · 1 tool left out`; detail, under Capabilities, bold `Issue:`, two spaces, dim `Claude wasn't given 1 tool because the Anthropic API would reject its input schema. Once the server is fixed, choose Reconnect.` and a dim `“fail”: “schema/properties/x must be object,boolean”` line; log error `Skipping tool "fail": its input schema would be rejected by the Anthropic API (…). Other tools from this server remain available.`; the model gets `# Unavailable MCP Tools` (the tool, its server and the reason, then the ambient-context sentence) after the agents list and before the skills.
  - sxh before: took any list and any schema. Now (CMD-107, CMD-108) the same, "the model" and "the API" for "Claude" and "the Anthropic API"; `mcp.list` carries `tools_error` and `tools_left_out` (feature `mcp_tools_error`). Tests: `internal/mcp` `TestToolsIssuesAsClaudeCode`, `TestAPISchemaIssueAsClaudeCode`, `TestPoolInvalidToolsListAsClaudeCode`, `TestPoolLeavesOutBadSchemaToolAsClaudeCode`; `internal/tui/dialogs/mcp` `TestToolsErrorAsClaudeCode`, `TestLeftOutToolAsClaudeCode`; `internal/ccprompt` `TestUnavailableMCPTools`.
- sxh before: the empty-list text with raw backticks; with servers, details in a column, `retrying` after a failed server, plain headings and labels, values one cell after the longest label, `tools · prompts · resources`, plain `Learn more:`. Now: the Markdown record (CMD-93) and CC's layout (CMD-106); the argument texts already matched. Tests: `TestRecordOutputInlineMarkdown`; `internal/tui/dialogs/mcp` `TestListAndDetailAsClaudeCode`; app `TestMCPListGroupsServersByScope`, `TestMCPDetailShowsToolsAndRestarts`, goldens `mcp-list`, `mcp-detail`, `mcp-approval`.

**/memory**
- CC: menu `Edit CLAUDE.md files and memory settings`; no hint, no alias. Dialog: bold `Memory` title; rows `Auto-memory  on` (toggle; `❯` drawn beside it as its glyph), the files as a labelled list (`User instructions   Saved in ~/.claude/CLAUDE.md`, `Project instructions   Saved in ./CLAUDE.md`, label column = longest label + 3, notes of up to 30 cells beside the label, longer under it, imports `· L <file>`), `Open auto-memory folder`, then `Learn more: https://code.claude.com/docs/en/memory`; hint `↑/↓ to navigate · enter to select · esc to close`. Focus starts on the last file opened, else the first file; ↑ from the first file reaches the toggle, space toggles there. Enter on a file opens it in $EDITOR and records `Opened ~/.claude/CLAUDE.md` with the quote `▎ To use a different editor, set the $EDITOR or $VISUAL environment variable.`; the folder row opens the folder in the system opener and keeps the dialog open; Esc records `Closed memory` (`cc-memory*`).
- sxh before: old browser (focus on the toggle, `  L` imports, folder opened in the editor). Now: Claude Code's layout and focus (CMD-96), with `AGENTS.md` and sxh's docs link. Tests: `internal/tui/dialogs/memory` `TestLayoutAsClaudeCode`, `TestIntents`; app `TestMemoryInstructionsTab`, `TestMemoryEditOpensEditorAndRereads`, `TestMemoryAutoMemoryToggle`.

**/model** (CC hint `[model]`; menu `Switch model (currently gpt-6-luna)`)
- CC picker (`cc-model-picker`): bold `Select model`, `Your pick is the default for new sessions. For other models, use --model.`; rows `1. Default (recommended)  Use the default model (currently Opus 5.5) · $4/$20 per Mtok`, Claude's aliases (Opus, Fable, Sonnet, Haiku with name, blurb and price), the ANTHROPIC_MODEL session model as `6. gpt-6-luna ✔  Custom model`; `● High effort (default) ←/→ to adjust`; hint `↑/↓ to navigate · s to use this session only · enter to save · esc to cancel`. Numbers dim, the focused label in the suggestion colour, the current row and ✔ in the success colour. Esc records `Kept model as gpt-6-luna`. Arguments: `/model xyz-unknown` records `Set model to xyz-unknown and saved as your default for new sessions`, the indented `ANTHROPIC_MODEL is set to `gpt-6-luna` — new sessions use that while it is set` (dim) and the unknown-window note; `/model default` records `Set model to Opus 5.5 (default) and saved as your default for new sessions` plus the same ANTHROPIC_MODEL line; `/model list` records `Current model: gpt-6-luna`.
- sxh before: plain numbers, no ✔ for an ANTHROPIC_MODEL model, `claude-opus-5-5 (default)`, no environment line, `(currently claude-opus-5-5)`. Now (CMD-97): colours, ✔ and Custom model row, display names, the ANTHROPIC_MODEL line (not dimmed: a record has one style). Kept: the rows are the provider's models (sxh lists what the gateway serves, not Claude's aliases), and `r to refresh` (sxh's `model_refresh`, re-reading a gateway's list) stays in the hint. Tests: `TestModelPickerSwitchesModelAndEffort`, `TestModelCommandWords`, `TestModelEnvNote`, golden `model-picker`.

**/msg** — sxh's own (`<session> <text>`, send to another session); Claude Code has none.

**/output-style** (hint `[style]`; menu `List output styles or switch to one`)
- CC: no argument records `Output style: default`, `Available styles:`, `- default (current)` (no description), `- Proactive: Claude executes immediately, minimizes interruptions, and prefers action over planning`, `- Concise: Claude responds tersely, leading with results and skipping preamble and narration`, `- Explanatory: Claude explains its implementation choices and codebase patterns`, `- Learning: Claude pauses and asks you to write small pieces of code for hands-on practice`, `Usage: /output-style <style>`. `/output-style Concise` records `Output style set to Concise`; `/output-style nope` records `Unknown output style "nope". Available styles: default, Proactive, Concise, Explanatory, Learning`.
- sxh before: its own descriptions (and one for default). Now: Claude Code's, with `The model` (CMD-100). Test: `internal/outputstyles` `TestBuiltins`; captures `sx-after` via `sx-os`.

**/permissions** (alias `/allowed-tools`; no hint; menu `Manage allow and deny tool permission rules`)
- CC: Settings-style header `Permissions  Recently blocked   Allow   Ask   Deny   Auto mode   Workspace`, opening on Allow; intro `Claude Code won't ask for these. Rules off in auto mode aren't listed.` (any mode once auto mode is available); `⌕ type to search` (dim); `❯ Add a new rule…`. The header has the focus first: the pointer dim, hint `↓ to navigate · ←/→ to switch · / to search · esc to close`; ↓ moves into the list (`←/→ to switch · / to search · enter to select · esc to close`), ↑ on the first row returns. Typing searches (`esc to clear`; `No rules match "x"`; the add row hidden while filtering). Esc leaves nothing when no turn runs (`Permissions dialog dismissed` while one runs). Arguments are ignored.
- sxh before: `Mode: auto` line, boxed `Search…`, list focused at once, the other intro. Now (CMD-98). Tests: `internal/tui/dialogs` `TestPermissionsFocusAsClaudeCode`, `TestPermissionsAllowIntroWithAutoMode`, `TestPermissionsDialog`; app `TestPermissionsCommand`, `TestPermissionsChangesAreOneRecord`.

**/plan** (hint `[open|<description>]`; menu `Turn on plan mode or view the plan`)
- CC: records `Turned on plan mode`; the footer reads `⏸ plan mode on (shift+tab to cycle)`; no row above the prompt.
- sxh before: a `Planning: ~/.sxh/plans/<file>.md` row above the prompt. Now: gone (CMD-105, PLAN-02 updated). Test: `TestPlanCommand`.

**/plugin** (aliases `/plugins`, `/marketplace`; menu `Manage Claude Code plugins`)
- CC: tabs `Plugins  Discover   Installed   Built-in   Marketplaces   Errors`; without network `⚠ Couldn't load marketplace 'anthropic-plugin-directory': Anthropic Directory is unavailable: it could not be reached; check your network connection.` and `No plugins to show until the Anthropic Directory loads.`; hint `←/→ to switch · esc to close`; Esc leaves only `❯ /plugin`.
- sxh: its own marketplace (owner decision, kept), same tabs and record. `/plugin help` lists the subcommands sxh supports.

**/plugin-authoring**, **/run**, **/run-skill-generator**, **/security-review**, **/simplify**, **/statusline**, **/team-onboarding**, **/update-config**, **/verify**, **/workflow-authoring** — bundled skills. Menu lines as Claude Code's with `sxh` for the product (`menu.txt`/`sxmenu.txt`); `/workflow-authoring` read the model-facing description and is now `Load the reference for writing Workflow tool scripts` in the bundled group (CMD-100, test `internal/extensions/module` `TestBundledSkills`). Their bodies are §8's.

**/powerup** (menu `Learn Claude Code features in short lessons`)
- CC: bold `Power-ups`, `0/10 done`, `Each power-up teaches one thing Claude Code can do that most people miss. Open one, read it, try it, mark it done.`, rows `❯ ◯ Talk to your codebase     @ files, line refs` … with taglines in a dim column three cells after the longest title (`/rewind, esc twice`, `CLAUDE.md, /memory`, `/model, /effort`), hint `↑/↓ to navigate · enter to view · esc to close`; Esc records `Power-ups closed`; `/powerup foo` opens the same (arguments ignored).
- sxh before: ` ❯ ○ Title · tagline`, `Esc-Esc`. Now (CMD-104) with `AGENTS.md` and `Teach the model your rules`. Test: `TestPowerup`.

**/profile** — sxh's own (settings profiles).

**/radio**, **/stickers**, **/mobile**, **/passes**, **/privacy-settings**, **/upgrade**, **/voice**, **/usage-credits**, **/remote-control** (`/rc`), **/teleport**, **/web-setup**
- CC with an API key: `/radio` `Couldn't open the browser. Listen at: https://clau.de/radio`; `/stickers` `Claude Code sticker pack` / `All claimed for now. Thanks for the love.`; `/passes` a `Guest passes` dialog (`No guest passes available right now`); `/privacy-settings`, `/upgrade`, `/voice`: `∷ /<cmd> needs a Claude subscription. This session uses ANTHROPIC_API_KEY instead.`
- sxh: owner decision (account, subscription, claude.ai): not offered; `∷ /<cmd> isn't available with <provider>. See https://code.claude.com/docs/en/feature-availability`, and `/radio`, `/stickers` `comes from Extras, which isn't running in this session.` (`sx-b_*`). Kept.

**/recap** (menu `Generate a one-line session recap now`)
- CC: before any message records `Nothing to recap yet — send a message first.` Matching (`cc-b_reload_skills_` shows the reply).

**/release-notes** (menu `View release notes`, no argument hint, no alias)
- CC: the changelog is fetched from GitHub into `~/.claude/cache/changelog.md` and read at start; offline with no cache, the only answer is the notice `∷ See the full changelog at: https://github.com/anthropics/claude-code/blob/main/CHANGELOG.md` (`cc-rn-offline`). With a cache (`cc-rn-cached`): bold `Release notes`, rows `❯ All versions      3 versions`, `Version 2.1.341   2 items` (no indexes, the counts in a dim column three cells after the longest label), hint `↑/↓ to navigate · enter to view · esc to close`; a long list fills the pane and ends with `↓ 17 more` (`cc-rn-long`, 37 rows at 45 lines, 22 at 30). Enter on a version adds the notice row `∷ Version 2.1.337:` with `  · Gamma item` under it, dim italics; `All versions` adds every version oldest first, a blank line between; Esc adds nothing; an argument is ignored (the picker opens). Items are the `- ` lines, first line only (a continuation line and `* ` bullets are dropped); Markdown stays raw. `lastReleaseNotesSeen` is kept in `.claude.json`.
- sxh before: `All versions · 53 versions` rows, every version at once, hint `enter to view · esc to close`, a plain dim notice. Now (CMD-109): the column, `↓ N more`, the hint and the `∷` notice row, from sxh's CHANGELOG.md embedded at build time (nothing fetched); a wrapped item's lines are joined (kept). Tests: `TestReleaseNotes`, `TestReleaseNotesLongListScrolls`, `TestReleaseNotesParseTheRepositoryChangelog`, golden `release-notes`.
- 2026-12-24: superseded. Since the 2.1.346 work (D345-34, 2026-12-13) the command is `/changelog`, Claude Code 2.1.346's dialog with a search field, and `/release-notes` is its alias (internal/tui/app/cmd_release_notes.go). The first two tests and the golden are now `TestChangelog`, `TestChangelogLongListScrolls` and `TestGoldenChangelog` (goldens `changelog_*`); `TestReleaseNotesParseTheRepositoryChangelog` is unchanged.

**/reload-plugins** (hint `[--force]`), **/reload-skills**
- CC: `/reload-skills` records `Reloaded skills: 13 skills available (none added or removed).` sxh: the same sentence with its count. Matching.

**/remember**, **/remove-dir** — sxh's own.

**/rename** (alias `/name`, hint `[name]`; menu `Rename the current conversation`)
- CC: `/rename my-name` records `Session renamed to: my-name` and the prompt's top rule ends `─ my-name ─`; no argument and no conversation: `Couldn't generate a name: no conversation yet. Usage: /rename <name>`. `/name` shows the same hint. Matching; the alias hint was missing (CMD-94, test `internal/tui/composer` `TestArgHintOnAlias`).

**/resume** (alias `/continue`, hint `[session ID or search term]`; menu `Resume a previous session`)
- CC: bold `Resume session`, `⌕ type to search`, the project's folder name (`ccws`, `ccws · HEAD` with the branch filter), the current session not listed; rows `❯ hello` / `11 seconds ago · HEAD · 243.5KB` (outside git the branch is `HEAD`); hints `space to preview · enter to resume · ctrl+a to show all projects · ctrl+b to only show current branch · ctrl+r to rename · esc to close` (ctrl+w only with worktree sessions). A project with no other session stays on the project with `No sessions in this project yet` even when other projects have sessions (`cc-resume-otherproj`). Esc records `Resume cancelled`; `/resume foo` records `Session foo was not found.`
- sxh before: boxed search, full path, current session listed, `created`, fell back to all workspaces, ctrl+b only in git. Now (CMD-99). Tests: `TestResumePickerListsWorkspaceAndAttaches`, `TestResumeAsClaudeCode`, `TestResumeEmptyProjectAsClaudeCode`, `TestStandalonePickerChooses`, goldens `resume-picker`, `resume-preview`.

**/rewind** (aliases `/checkpoint`, `/undo`; menu `Restore earlier code, conversation, or both`)
- CC: a list of restore points: every user message, local slash commands included (`/plugin`, `/output-style`, `/plan` with `No code changes`), then `❯ (current)`; hint `↑/↓ to navigate · enter to continue · esc to cancel`.
- sxh: bold `Rewind`, `Restore the code and/or conversation to the point before…`; its points are the prompts, because sxh's local commands are not conversation messages, so a session with only slash commands shows `Nothing to rewind to yet.` / `esc to cancel` (kept by design).

**/sandbox** (hint `exclude "command pattern"`; menu `◯ sandbox disabled (⏎ to configure)`)
- CC on Linux without socat: `Sandbox  Dependencies` with `ripgrep (rg): ✔ found`, `bubblewrap (bwrap): ✔ installed`, `socat: ✘ not installed` / `apt install socat`, `seccomp filter: ✔ installed`. `/sandbox exclude` alone: `Nothing excluded. Add a pattern, like /sandbox exclude "npm run test:*"`; `/sandbox status`, `/sandbox foo`: `Unknown subcommand "<x>". Available: exclude`.
- sxh: the texts match; its sandbox does not use socat, so it opens on Mode (kept by design).

**/scroll-speed** (menu `Adjust mouse wheel scroll speed`)
- CC: bold `Scroll speed`, `Speed: 1 line per notch (auto)`, the slider and scale `0.25 … 10`, `Terminal:  terminal · Linux`, `Scroll to feel it`, hint `←/→ to adjust · r to reset to auto · enter to save · esc to cancel`; Esc records `Scroll speed unchanged`.
- sxh before: `Terminal  ghostty` (no colon). Now `Terminal:` / `Editor:` (CMD-104). Test: `TestScrollSpeedDialog`.

**/skill-doctor** — CC with CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC: `∷ /skill-doctor isn't available while CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC is set.` sxh always answers that (owner decision 2026-12-09). Matching.

**/skills** (menu `List available skills`)
- CC: bold `Skills`, with only bundled skills `No skills yet` / `Create skills in .claude/skills/ or ~/.claude/skills/`, `esc to close`; closed unchanged it leaves nothing (no `❯ /skills` row); `Skills dialog dismissed` is its mid-turn text.
- sxh before: listed the 18 bundled skills; recorded `No changes`. Now (CMD-100): bundled skills not listed, nothing recorded. Tests: `internal/tui/dialogs/skills` `TestBundledSkillsAreNotListed`; app `TestSkillsAndMemoryRecords`.

**/stats**, **/status**, **/usage** (aliases `/cost`; sxh also takes `/stats` as an alias of `/usage` opening the Stats tab), the Settings dialog
- CC header `Settings  Status   Config   Usage   Stats`; hint `←/→ to switch · esc to close`; Esc leaves nothing when no turn runs.
- Status (`cc-status`): bold labels, values two cells after the longest: `Version: 2.1.341`, `Session name: /rename to add a name`, `Session ID`, `Session kind: interactive`, `Peer address`, `cwd`, `Auth token: none`, `API key: ANTHROPIC_API_KEY`, `Anthropic base URL`, `Proxy: http://127.0.0.1:9`, `Model`, `Setting sources: User settings`, `Managed settings (remote): not fetched — not available with a custom ANTHROPIC_BASE_URL`, `Organization policy: not fetched with a custom ANTHROPIC_BASE_URL`, `Auto mode server: Enabled`, `Features: some aren't available while CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC is set, such as /advisor, … /skill-doctor: https://code.claude.com/docs/en/env-vars`.
- sxh now (CMD-102): the same rows through Auto mode server, `Auth token`/`API key` from runtime.keys (`API key: <variable>`, `apiKeyHelper`, `stored (sxh auth set)`, `<variable> · not in use` under header credentials), `Proxy` from HTTPS_PROXY/HTTP_PROXY, `/rename to add a name` for the automatic `<folder>-MMDD-HHMM` name. Kept: `Peer address` (Claude Code's own socket), `Managed settings (remote)`, `Organization policy` (Anthropic account), `Features` (names the variable that turns off Anthropic traffic, which sxh never sends). Tests: `TestStatusExpanded`, `TestStatusProxyRow`, `TestStatusKeyRows`, `internal/tui/daemonlink` `TestIsDefaultSessionName`.
- Usage (`cc-usage`, `cc-cost`): `Session`, `Estimated cost: $0.0000`, `Total duration (API): 0s`, `Total duration (wall): 14m 40s` (from launch), `Total code changes: 0 lines added, 0 lines removed`, `Usage: 0 input, 0 output, 0 cache read, 0 cache write`. sxh before: dim lines padded to 23, `not reported`, wall 0 s before a turn. Now (CMD-102). Kept: `Spend limit · Shown once your gateway reports one`. Tests: `TestUsageTabsAndAliases`, `TestUsageOmitsAbsentLines`, `TestStatusUsageTab`.
- Stats (`cc-stats2`, `cc-stats-empty*`): sub-tabs ` Overview   Models` under the header; the heatmap with month names over the week each month starts in (`Jan Feb Mar  Apr …`), `Less ░ ▒ ▓ █ More`, `All time · Last 7 days · Last 30 days`, two columns (`Favorite model: Sonnet 5.5`, `Total tokens`, `Sessions`, `Longest session`, `Active days`, `Longest streak`, `Most active day`, `Current streak`), the token line, a fun fact (`Your longest session is ~5x longer than a TED talk`). Hints `↓ to navigate · ←/→ to switch · esc to close` (header) and `↑ to navigate · ←/→ to switch · r to cycle dates · ctrl+s to copy · esc to close` (sub-tabs); ctrl+s copies a picture (`Screenshot copied to clipboard`). Empty (fresh home): `No stats yet` / `Stats appear after your first conversation`, hint `←/→ to switch · esc to close`, after ↓ `↑ to navigate · ←/→ to switch · esc to close`. sxh now (CMD-103); ctrl+s copies text (kept: a terminal clipboard carries text); `Longest session` counted from the daemon's requests (kept). Test: `TestStatsTab`.

**/steer**, **/stop-agents**, **/todos**, **/unqueue** — sxh's own.

**/stop** — CC: `∷ Unknown command: /stop. Did you mean /loop?`. sxh keeps `/stop` as an alias of `/interrupt` (HUB-14, kept).

**/subtask** (hint `<task>`) — CC without a task: `Usage: /subtask <task>`. Matching.

**/tasks** (alias `/bashes`; menu `View and manage this session's background work`)
- CC: `Background`, `No tasks currently running`, `❯ Earlier in this session (0)`, `esc to close`; closed, it leaves nothing. Matching (`cc-tasks`, `sx-tasks`).

**/terminal-setup** (menu `Set up Shift+Enter for newlines`)
- CC in tmux/xterm: `Terminal setup can't run from xterm-256color.` / `This command sets up Shift+Enter for multi-line prompts.` and the numbered steps ending `iTerm2, WezTerm, Ghostty, Kitty, Warp, and Windows Terminal support Shift+Enter natively.` Matching.

**/theme** (menu `Change the theme`)
- CC: bold `Theme`, dim `Choose the text style that looks best with your terminal`, `Auto (match terminal)`, `❯ ✔ Dark mode` (✔ in the success colour), the other themes, `New custom theme…`, a `╌` rule, the diff preview ` 1  function greet() {`, ` 2 -  console.log("Hello, World!");`, ` 2 +  console.log("Hello, Claude!");` (highlighted, the changed word emphasised), ` 3  }`, rule, `   Syntax theme: Monokai Extended (ctrl+t to disable)`, hint `↑/↓ to navigate · enter to select · esc to cancel`; Esc leaves nothing.
- sxh before: subtitle not dim, plain ✔, an extra column, a colour-sample row, `enter to select and save`. Now (CMD-101, `Hello, sxh!`). Tests: `internal/tui/dialogs/themepick` `TestViewShowsThePreviewInTheHighlightedTheme`; golden `theme`.

**/tui** (hint `[classic|fullscreen]`)
- CC: no argument `Current renderer: fullscreen. Usage: /tui <classic|fullscreen>`; `/tui foo` `Unknown renderer "foo". Usage: /tui <classic|fullscreen>`; `/tui fullscreen` `Already using the fullscreen renderer.` sxh matches; `/tui classic` says `sxh only has the fullscreen renderer.` (owner decision, kept).

**/vim** — CC: `∷ Unknown command: /vim` (the editor mode is in /config). sxh before: a hidden stub that opened Config. Now unknown (CMD-105). Test: `TestVimIsUnknown`.

**/version**, **/session** — CC: `∷ Unknown command: /version`, `∷ Unknown command: /session`. sxh: the same.

**/workflows** (menu `Browse running and completed workflows`)
- CC: bold `Dynamic workflows`, `No dynamic workflows yet`, `Ask Claude to run a workflow and it shows here`, `esc to close`; Esc leaves nothing (`Dynamic workflows dialog dismissed` only while a turn runs).
- sxh before: the toast on every close. Now (CMD-104, `Ask the model`). Test: `tests/tui` `TestWorkflowsDialog`.

Claude Code commands m–z that sxh lacks and that are not account,
login or telemetry: none. `/ultrareview`, `/schedule`, `/remote-env`,
`/setup-bedrock`, `/setup-vertex`, `/pro-trial-expired` and
`/rate-limit-options` are claude.ai, cloud or account commands (Claude
Code with an API key: `∷ /schedule needs a Claude subscription. This
session uses ANTHROPIC_API_KEY instead.`), answered by sxh with its
provider-neutral notice (`∷ /schedule isn't available with <provider>.
See …/feature-availability`, owner decision). `/ultraplan` and
`/use-case` are unknown commands in both (`∷ Unknown command:
/ultraplan`; `cc-cloudcmds.txt`). `/quit` belongs to the a–l list as an
alias of `/exit`.

### 13.2 Workspace trust prompt (Claude Code 2.1.341, live 2026-12-11)

Each program was started in a fresh, untrusted folder of each kind below
(`cc-trust-<kind>`, `sx-before-trust-<kind>`, `sx-after-trust-<kind>`
under [captures/cc-2.1.341/slash-mz/](captures/cc-2.1.341/slash-mz/); how
they were made is in its `notes.txt`). Kinds: `plain`, `git`, `gitsub` (a
folder inside a repository), `home`, `mcp` (`.mcp.json`), `mcpall`
(with `enableAllProjectMcpServers`), `hooks`, `local` (hooks in
`settings.local.json`), `status` (`statusLine` command), `perms`,
`perms2` (two rules and an added directory), `localperm`, `helper`
(`apiKeyHelper`), `otel` (`otelHeadersHelper`), `envset` (`env`),
`hookenv`, `twofiles`, `automem`, `plainset` (a settings file with
neither), `instr` (`CLAUDE.md`), `skills`, `commands`, `all`.

| What | Claude Code 2.1.341 | sxh before | sxh now (CMD-111) |
|---|---|---|---|
| Options, default, keys | `❯ No, exit` / `Yes, I trust this folder`, No focused, no numbers (`2` does nothing), `enter to confirm · esc to cancel` | same | same |
| Esc, or Enter on No | exits 0 after writing `` `\n`Claude Code didn't start because this folder isn't trusted.`\n`Run claude again and choose Yes, or run it in another folder. `` to stderr (`cc-trustkey-esc`, `-enter`) | exited 0 silently | the same two lines with sxh's name (also after the linear interface's No) |
| First run, plain folder | heading, path, check paragraph, `… execute files here.`, blank, `Security guide`, blank, options | same | same |
| Repository folders, home folder | the repository paragraph and `Yes, I trust this folder and its repository`; the home sentence | same | same |
| Tool permissions | `⚠ This folder pre-approves N tool permission(s) in <files>:`, then `   <rules joined with "and">`; then `These will apply without asking. Only proceed if you trust this configuration.` (dim) | `⚠ This folder pre-approves tool permissions in <file> (N allow rule)`, no rules, no sentence, after the hooks | as Claude Code, permissions first |
| Added directories | `⚠ This folder adds N director(y/ies) to the workspace in <files>:` + `   <dirs>`, before the sentence | not shown | as Claude Code |
| Hooks | `⚠ This folder configures hooks that can run commands without asking, declared in <files>`; a `statusLine` command counts | the same with `(N hook event)`; status line not counted | as Claude Code |
| `.mcp.json` | no warning | `⚠ This folder declares MCP servers in .mcp.json (N server); each needs its own approval` | no warning |
| Warning style | `⚠ ` + text bold in the warning colour, wrapped to the one-cell margin (`cc-trust-hooks-60`) | `⚠ ` + text, colour on the first line, hanging indent | as Claude Code |
| Loads line | `Trusting this folder loads <file> (runs commands \| sets environment variables \| runs commands and sets environment variables), … and .mcp.json here or above (MCP servers).` (`a and b`, `a, b, and c`); settings files only (no CLAUDE.md, skills, commands); none in the home folder; the guide right under it, after one blank line from the warnings | every loaded file joined with `, `, no suffixes, home settings listed, a blank line before the guide | as Claude Code |
| Helper commands, env, autoMemoryDirectory | no warning; `(runs commands)` / `(sets environment variables)` / nothing | a hooks-style warning for helpers | as Claude Code (`env_sources` added to `disclosures`) |
| After Yes in an `.mcp.json` folder | `New MCP server found in this project: <name>` (rule and title bold in the warning colour), blank, `MCP servers may execute code or access system resources. All tool calls require approval. Learn more in the MCP documentation.` (`MCP documentation` a link to /docs/en/mcp), blank, `Use this MCP server` / `Use this and all future MCP servers in this project` / `❯ Continue without using this MCP server`, no numbers (`1` does nothing, `cc-trust-mcp-yes-digit`), `enter to confirm · esc to reject` (`cc-trust-mcp-yes`) | the server's command on its own line, no docs sentence, numbered `1.`–`3.` (digits chose), title and rule not in the warning colour | as Claude Code (`sx-after-trust-mcp-yes`) |

Every kind was compared line by line after the change: all match
except the folder name, and lines that wrap at a different place
because Claude Code's own name and `.claude/` are longer than `sxh` and
`.sxh/`.

Tests: `internal/tui/dialogs` `TestTrustDialog`,
`TestTrustTextAsClaudeCode` (2026-12-24: it replaced
`TestTrustDialogPlainAsClaudeCode`, removed on 2026-12-21 with the 2.1.353
trust dialog), `TestTrustDialogRepository`,
`TestMCPApprovalDialog`; `internal/tui/app` `TestTrustGoldens` (golden
`trust_*`), `TestLiveWorkspaceTrust`, `TestMCPApprovalFlow`;
`internal/trust` `TestDiscloseStatusLineAndHomeAsClaudeCode`; `cmd/sxh`
`TestLinearTrustQuestion`.

### 13.3 `/cd` and `/add-dir` trust prompts (Claude Code 2.1.341, live 2026-12-11)

Each program ran one session in its trusted workspace and was given
`/cd <folder>` or `/add-dir <folder>` for each folder kind of §13.2 (plus
`subperms` and `subhooks`, folders with permission rules or hooks inside
the trusted workspace); the prompt was captured, then Esc, Enter, `2` or
Down Enter was pressed and the result captured (`cc-cd-<kind>`,
`cc-add-dir-<kind>`, `-after`, `cc-cd-yes-*`, `cc-cd-enter-*`,
`cc-cd-digit-*`, `cc-add-dir-yes-*`, `cc-start-subperms`; sxh before:
`sx-cd-<kind>`, `sx-add-dir-<kind>`; after: `sx-cd-new-<kind>`,
`sx-add-dir-new-<kind>`).

| What | Claude Code 2.1.341 | sxh before | sxh now |
|---|---|---|---|
| Options, keys | `❯ No, stay put` / `Yes, move here`; `❯ No, leave it out` / `Yes, add it`; no numbers, `2` does nothing; `enter to confirm · esc to cancel` | same, but a digit chose | a digit does nothing (CMD-120) |
| Esc / Enter on No | `/cd`: `Staying in <cwd>`; `/add-dir`: `Did not add <path> as a working directory.` | same | same |
| Yes | `/cd`: trusts and moves, `Moved to <path>`; `/add-dir`: trusts, then `Add directory to workspace` with `1. Yes, for this session` / `2. Yes, and remember this directory` / `3. No`, then `Added <path> as a working directory for this session · /permissions to manage` | same | same |
| Frame | rule and heading in the warning colour; heading, blank, bold full path, blank | rule in the default colour; no blank line under the heading; the home folder as `~` | as Claude Code (CMD-120) |
| Body | `This session hasn't worked here before. Is this a directory you created or one you trust?` + `Claude Code'll be able to read, edit, and execute files here.` (`/add-dir`: + skills, git settings, how long the answer holds); the repository paragraph before it for a folder in a repository | same | same |
| `/cd` warnings | blank, `⚠ This directory pre-approves N tool permission(s) in <files>: <rules>`, `⚠ This directory grants access to N additional director(y/ies) in <files>: <dirs>`, `⚠ This directory configures hooks that run commands, declared in <files>` (status line too), `⚠ This directory runs commands on the session's behalf (auth / header helpers), declared in <files>`, dim `These will apply to this session as soon as you move. Only proceed if you trust this configuration.`, `Trusting it loads <files>.` and the guide with no blank lines between | the same lines with a blank line before `Trusting it loads` | as Claude Code (CMD-120) |
| `/add-dir` warnings | none: no warning, no note, no loads line, for every kind | the `/cd` warnings and loads line | none (CMD-120) |
| Security guide | a link to /docs/en/security | dim text | the link |
| A folder inside a trusted one, with its own allow rules or added directories | the rules stay off until the folder itself is trusted. `/cd` moves, then `Now in a new directory:`, the path, `Its settings declare project permission rules and/or additional directories. They apply only if you trust this directory explicitly (it is trusted through a parent directory so far).`, the grants, dim `These apply to this session only if you trust it. Only proceed if you trust this configuration.`, the guide, `❯ No, keep them off` / `Yes, trust it and apply them`; either answer records `Moved to <path>`. At start: the startup prompt with the grants and `❯ No, continue without these permissions` / `Yes, I trust this folder`, no loads line. With hooks only: no question | rules applied through the parent's trust; no question | as Claude Code (CMD-121, feature `inherited_trust_rules`) |
| `/add-dir` of a folder inside the working directory | `<path> is inside the current working directory <cwd>; loading its skills, commands, and agents for this session.` | `…; skills, commands, and agents from additional directories are disabled in this session, so nothing was loaded.` | unchanged (cmd_add_dir.go, owned by the a–l work; reported to the integration owner) |

Tests: `internal/tui/app` `TestCdMovesSession`,
`TestCdPromptDisclosesAndTellsTheModel`, `TestAddDirAsksForTrust`,
`TestCdInheritedTrustAsksAfterTheMove`; `internal/tui/dialogs`
`TestTrustDialogInheritedRules`; `internal/settings`
`TestInheritedTrustDropsProjectRules`.

## 14. Small terminals against Claude Code 2.1.341 (TERM-11, live 2026-12-11)

The owner decided on 2026-12-11 to follow Claude Code for small
terminals. Each program ran its sessions in tmux, and one probe resized
them through the same sizes: heights 14 to 1 and widths 100 down to 13
in the main view; the agents view; a Bash permission prompt; /model;
/export; /config. The rows are in
`docs/cc-parity/captures/cc-2.1.341/small/`, with NOTES.md
(`cc-*` for Claude Code, `sx-*` for sxh after the change).

| What | Claude Code 2.1.341 | sxh before | sxh now |
|---|---|---|---|
| Minimum size | none; only local messages (trust at startup, "too short to choose Yes", "too small to show the whole request") | "Terminal too small: W×H / sxh needs at least 40×12" under 40x12 | none (layout.TooSmall only at 0) |
| Composer block under 12 rows | min(natural, H/2−1) rows, cut from the end (footer, lower rule, input, upper rule) | shed panels, kept 3 conversation rows | same as Claude Code |
| A message cut to its last line at the top | that row drawn empty (prompt, answer, notice) | the line | empty row |
| Header | empty row above the logo; under 43 columns one part per line, hard wrap, logo centred; none under 14; path elided 4 cells before the edge | no empty row; one line per pair, cut with "…" | same as Claude Code (own logo and wording) |
| Footer at 12–13 columns | "⏵⏵ auto" (mode cut at a word) | "⏵⏵ auto mo…" | "⏵⏵ auto" |
| Permission prompt, short screen | full height; options H−8 (≥1) with ↑/↓ marks; rest scrolled to its end; "↑ N more lines" above the key row; 2 rows: key row, then the count | compact layout: one row per option, no dashed rules | same as Claude Code |
| Option and key rows, narrow | options wrap hard with "· detail" within the row less one cell; key rows wrap within both margins and drop "↑/↓ to navigate" when they do not fit | options cut with "…"; key rows cut | same as Claude Code |
| Pickers, short screen | two conversation rows kept (/resume three); list shrinks ("↓ N more", or arrow marks); rest cut at the bottom | full screen; key row kept, list cut | same as Claude Code |
| Detail columns, narrow | wrap hard in their column, two cells from the edge; labels cut at half the row | cut with "…" | same as Claude Code |
| Trust dialog at startup, short screen | its end shown; empty rows between blocks gone (not the one above the options); options H−8; an empty row under the key row; no "too small" error down to 24x6 | the explanation cut from the middle, options and key row kept | same as Claude Code |
| Agents view | first row empty; bottom rows cut from their end; a tall list scrolls to the selection; one session: the sections under it give way before the header | "Terminal too small" under 40x12; the header gave way first | same as Claude Code (its result depends on earlier resizes; sxh's is deterministic) |

Tests: `internal/tui/layout` `TestTooSmall`; `internal/tui/app`
`TestSmallTerminalKeepsDrawing`, `TestTooSmallNotice` (small_36x9
golden); `internal/tui/transcript` `TestHeaderLines`, `TestGolden`;
`internal/tui/statusline` `TestFooterModeCutAtWord`; `internal/tui/dialogs`
`TestPermissionShortScreen`, `TestTrustDialogShortScreen`;
`internal/tui/hub` `TestHubLayoutByHeight`; E2E `TestSmallTerminal`,
`TestResizeMidStream`.

## 15. Changed in Claude Code 2.1.352 and 2.1.353 (OWN-094, 2026-12-21)

Rows: [diff-2.1.351-2.1.353.md](diff-2.1.351-2.1.353.md); captures under
[captures/cc-2.1.353/](captures/cc-2.1.353/).

| Command | Claude Code 2.1.352 / 2.1.353 | sxh |
|---|---|---|
| `/code-review` | 2.1.352: `--stack` reviews the checked-out branch and the branches it is stacked on in one run, findings grouped by branch; with `--comment` each finding goes to its own branch's pull or merge request. Under `-p`, on Opus 5.5 and later and Fable below max effort, a second look and the nit/pre-existing filter. 2.1.353: listing text, argument hint and flag list (D352-01, D352-54, S352-04) | done (internal/codereview; TestPromptsCC353, TestDetectLayers, TestReviewResultCC353, TestSecondLookCC351); the ReportFindings row names a finding's branch in its file heading, the composer suggests the flags |
| `/doctor` | 2.1.352: a `## Machine checks` section before the checks (shell start without startup files; on macOS the memory of fseventsd), step 3 starts with them (D352-08, S352-11) | done (internal/bundledskills machine.go; `sxh doctor` "This machine", internal/cli/doctor_machine.go) |
| `/context` | 2.1.353 counts the deferred tool names and agent types of an empty conversation with one more `count_tokens` request | matching (internal/history/context_count.go) |
| `/sandbox exclude "<pattern>"` | 2.1.352: under `--settings` that turn the sandbox on, the pattern is saved to `.claude/settings.local.json`; refused with `Nothing excluded. This session can't exclude a command for just this project.` when no local settings are loaded, and with `Nothing excluded. --settings sets allowUnsandboxedCommands to false, so project exclusions are ignored.` (D352-45) | done (internal/application/sandbox_update.go; TestSandboxExcludeUnderFlagSettings) |
| `/reload-plugins` | 2.1.352: applies managed `pluginRedirects` and starts failed plugin stdio MCP servers again (D352-03, D352-44) | done (internal/extensions/module/ops.go `ReloadWith`; TestPluginRedirectAtReload, TestReloadRestartsFailedPluginServer) |
| `/diff` | 2.1.352: one tab per repository of the session (`/add-dir` ones too), `Pick another repository`, opens in a folder that holds several repositories; 2.1.353 wraps long tab names and counts no extra blank line for a created file (D352-04, D353-75) | done (internal/workspace/repos.go, TUI diff dialog) |
| `/mcp` | 2.1.352: a project's `.mcp.json` servers that are pending approval or were rejected are listed under their own headings with what to do, not counted and not selectable (D352-51) | done |
| `/permissions` | 2.1.352: the Allow tab's intro names the hidden rules | done |
| `/cd`, `/add-dir` | 2.1.353: the trust prompt's `Learn more: …/permissions` link | done |
| `/goal` | 2.1.352: the evaluator is told the turns worked since the goal was set (`Turns worked since the goal was …`) (D352-33) | done (internal/goals `TestEvaluatorToldTurnsWorked`; see 12-compaction/06-agents knowledge) |
| `/background` | 2.1.353: asks first when a running sandboxed command would lose its network access (D353-102) | adapted: an sxh session and its sandbox proxy live in sxh-daemon; `/background` moves nothing and the command keeps its access |
| `/claude-api`, `/update-config`, `/debug`, `/run-skill-generator` | 2.1.352/2.1.353 skill texts and files (Rust, guides, auto mode section, `Server stderr:` hint, repeat step 0 in a monorepo unit) (S352-06, S352-07, S352-12, S353-01, S353-06, S353-07) | done (internal/bundledskills, 2.1.353 texts) |
| `/plugin` | 2.1.353: an Enter that comes less than about 0.7 s after the previous Enter (the one that ran `/plugin` included) is ignored, each ignored Enter restarts the wait, any other key ends it (D353-48); `/plugin validate` in a session prints the CLI report with `•` rows (D353-50) | done (TUI plugin panes, 680 ms; captures plugin-held-enter; plugin.validate `text`) |
| `/mcp` sign-in | 2.1.353: a sign-in started from the authenticate tool is confirmed in a permission card after the browser step (D353-98); 2.1.354: no longer, the browser finishes it (D354-127) | done as 2.1.354 (internal/extensions/module/mcp_authtool.go) |

## 16. Checked against Claude Code 2.1.358, live side by side (OWN-122, 2026-12-28)

Captures: [captures/cc-2.1.358/slash-dialogs/](captures/cc-2.1.358/slash-dialogs/NOTES.md). The facts, with their tests: knowledge/14-tui.md, "Changed in / checked on 2.1.358 (OWN-122): slash commands and dialogs".

| Command | Claude Code 2.1.358 | sxh |
|---|---|---|
| `/effort` | on Opus 5.6 the slider starts on medium; `/effort current` is `Effort level: auto (currently medium)` | done |
| `/mcp` | `No MCP servers loaded. If you just added one, restart Claude Code. If you declined a project's server, run claude mcp reset-project-choices, then restart. For config problems, run claude doctor. …` | done |
| `/clear` | no `❯ /clear` row | done |
| `/model <unknown>` | the record says the model is not recognized and names the docs; no footer warning | done |
| `/model ` completion | `opus  Opus 5.6 · For complex work and everyday tasks · $4/$20 per Mtok` | done, without the price (owner decision) |
| `/add-dir`, `/cd` | trust question under a `▔` rule in the warning colour | done |
| `/context all` | skills largest first | done |
| `/usage` | model label at the margin, values in a column, long values continue in it | done |
| `/status` | Model row `Default (claude-opus-5-6)`, `sonnet (claude-sonnet-5-6)`, or the id | done |
| `/help`, `?` | three shortcut columns at every width seen (40 to 120) | done |
| `/scroll-speed foo` | the record keeps `foo` | done |
| `/export <bad path>` | `EACCES: permission denied, mkdir '<dir>'` | done |
| `/output-style <name>` | writes `outputStyle` to `.claude/settings.local.json` | done |
| `/autocompact <n>` | writes under the model id an alias stands for | done |
| unknown command | the `∷ Unknown command` row keeps its place | done |
| `/permissions` | focus kept across tabs; header focus on Auto mode and Workspace; Workspace sentence and `Started in:`; empty Recently blocked hint | done |
| `/fast` | subtitle `Draws from usage credits at a higher rate`; `✘ Fast mode is currently unavailable` with an API key | subtitle done; the panel is an owner decision |
| `/reload-plugins`, `/reload-skills` | `6 agents`, `13 skills available` | done (98d68a5c0: the session's agent types; the skills the model can invoke and the custom commands) |
| `/ide` | with no `code` binary: `Couldn't install the Claude Code extension in VS Code: Command failed with ENOENT: …`, a footer notice and an `IDE:` row in `/status` | done (98d68a5c0: the failure text, the footer notice and the `IDE:` row) |
| the others | `/config`, `/hooks`, `/skills`, `/theme`, `/memory`, `/agents`, `/output-style`, `/color`, `/copy`, `/diff`, `/tasks`, `/terminal-setup`, `/workflows`, `/focus`, `/goal`, `/auto-mode-setup`, `/tui`, `/recap`, `/rename`, `/powerup`, `/context`, bad arguments, Esc | matching (apart from docs/differences-from-cc.md) |

Second round (terminal, OWN-122, 2026-12-28). Captures: [captures/cc-2.1.358/terminal-2/](captures/cc-2.1.358/terminal-2/NOTES.md). The facts, with their tests: knowledge/14-tui.md, "Second round, terminal (OWN-122)".

| Command | Claude Code 2.1.358 | sxh |
|---|---|---|
| every dialog | Ctrl+C or Ctrl+D shows `ctrl+c again to close` (`cancel`, `go back`: the word of the key row) and a second press within 800 ms closes it | done, in the shared dialog code |
| `/context` | after a response the total is that response's input usage and `Messages` the rest of it; `System tools` counts the loaded tools' definitions; the terminal view lists no deferred rows; MCP tools in name order | done |
| `/mcp` | a server of `--mcp-config`: `Config location:  Dynamically configured`, no `Command` row; the other views match | done |
| `/permissions`, Auto mode tab | Environment entries read `None configured` | done |
| `/help`, `?` | `shift+enter to add a line` in Ghostty, Kitty, iTerm2, WezTerm and Warp | done |

Third round (terminal, OWN-122, 2026-12-28). Captures: [captures/cc-2.1.358/terminal-3/](captures/cc-2.1.358/terminal-3/NOTES.md). The facts, with their tests: knowledge/14-tui.md (`/context`, `/mcp`, auto mode; "Third round, terminal").

| Command | Claude Code 2.1.358 | sxh |
|---|---|---|
| `/context` | an MCP tool the conversation called is under `Loaded` with its tokens and counted in `MCP tools`; the MCP tools are counted in one request and each gets its share; `MCP server instructions` is a count of the servers' `## <server>` blocks; count requests are sent for the first `/context` of a session only, and `Messages` grows by what came after the last response | done (internal/history; the figure of an MCP tool is a few tokens larger: sxh's definition begins `[MCP server <name>] `) |
| `/status` | `Setting sources:` stays, empty, when no settings file is loaded | done. `Peer address`, `Features`, `Managed settings (remote)` and `Organization policy` stay out (owner decision); `Auto mode server` reads `Enabled` where Claude Code reads `Disabled` against the stub: not changed |

Fourth round (terminal, OWN-122, 2026-12-28). Captures: [captures/cc-2.1.358/terminal-4/](captures/cc-2.1.358/terminal-4/NOTES.md). The facts, with their tests: knowledge/14-tui.md, "Fourth round, terminal (OWN-122)".

| Command | Claude Code 2.1.358 | sxh |
|---|---|---|
| `/status` | `Auto mode server` is `Enabled` only while the session is in auto mode | done |
| `/config` | every value in the secondary grey, under the cursor too | done. The name column narrows from 44 to 34 cells when a value does not fit beside it: not changed |
| the command menu | matched letters bold in the text colour, in the suggestion colour on the row under the cursor | done |
| `/status`, `/config`, every tabbed dialog | the selected tab's label in the theme's inverse text (palette black or white in the ANSI themes, RGB at 24 bits) | done |

## 17. Checked against Claude Code 2.1.358, live side by side, fifth round (OWN-122, 2026-12-29)

The commands whose last live check was older than 2.1.358, without `/plugin`, `/mcp`, the skill commands, the agents view and the account commands. Captures: [captures/cc-2.1.358/slash-5/](captures/cc-2.1.358/slash-5/NOTES.md). The facts, with their tests: knowledge/14-tui.md, "Fifth round, slash commands".

| Command | Claude Code 2.1.358 | sxh |
|---|---|---|
| `/background` | in a session that never opened the agents view the terminal is freed: `backgrounded · <id8>` and the four command rows. After ← opened the agents view once, the view opens with `Your session moved to the background · …` | **fixed** (sxh opened the agents view in both cases). TestBackgroundCommand |
| `/branch`, `/branch <name>` | `Branched session. You're now in the new one (<id>). Back to the original: /resume <id>, or claude -r <id> in a new terminal.`; with a name `Branched session "side". … /resume <id> ("say hi (Branch)"), …`; the title in the rule above the prompt | equal |
| `/btw <question>` | pane with the question, the answer, `c to copy · f to fork · esc to close` | equal |
| `/bug`, `/feedback` | `/bug has been disabled via the CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC environment variable` (the lab sets it); the form was not seen | equal |
| `/changelog` | `❯ 2.1.353   14 features · 90 fixes · 33 other changes` rows, `Some versions may be missing. See …` | equal in layout; sxh lists its own versions (differences-from-cc.md) |
| `/compact` | `⎿  Compacted (ctrl+o to see full summary)`, then `⎿  Skills restored (statusline)` after a skill command ran in the session | the second row is missing: not changed (skills are the extensions area; sxh restores the skills' text for the model, internal/extensions/module/skills.go invokedSkillsNotice, and says nothing in the terminal) |
| `/exit` | `Resume this session with:` and `claude --permission-mode default --resume <id>`: the launch's flags are repeated as written and in order (`--model`, `--effort`, `--verbose`, `--debug`, `--permission-mode`, `--allowedTools Read Write`, `--settings <file>` and the others listed in knowledge/14-tui.md, sixth round); `--name`, `--session-id`, `--fork-session`, `-c`, `-w` never; a flag whose value a shell would not read as itself (a space, `,`, quotes, braces, …) is left out whole | fixed (sessions, sixth round): `sxh <flags> --resume <id>` by the same rule; `--system-prompt` and `--append-system-prompt` are never repeated (differences-from-cc.md §9). Tests: TestExitLineRepeatsLaunchFlags, TestUsesAsWritten |
| `/fork` | `⎿  session waiting for a prompt · side · <id8>` | equal |
| `/keybindings` | `Created <path>/keybindings.json with template. Opened in your editor.` | equal; the template's names are sxh's (differences-from-cc.md) |
| `/list-agents` | `This session: side [f99acd] (the name other sessions use to message it)`, `No subagents, teammates or other Claude Code sessions — no other session is running on this machine right now; peer messaging itself is available.` | equal; sxh lists the daemon's other sessions (differences-from-cc.md, D13) |
| `/plan` | `Turned on plan mode`; again `Already in plan mode. No plan written yet.`; `/plan open` the same with no plan; `/plan <description>`: `⎿  Already in plan mode.` right under the command's line, then the model's answer | with `sxhTui.planSidebar` off: equal, and the empty row above the output of `/plan <description>` is **fixed** (TestPlanCommandAsClaudeCode). With the setting on (the default) `/plan` writes a plan for review (owner decision OWN-044) |
| shift+tab from plan mode | auto, manual, accept edits, plan | equal; sxh tries bypass permissions first and says the daemon refuses it (owner decision, 2026-12-08) |
| `/resume` | lists `say hi (Branch)` and `say hi` from a session branched twice; hint `space to preview · enter to resume · ctrl+a to show all projects · ctrl+b to only show current branch · ctrl+r to rename · esc to close` | fixed (sessions, sixth round): each fork is a row of its own, no `· fork`, no `→ to expand`; `ctrl+e to archive` stays (differences-from-cc.md §9). Tests: TestResumePickerListsForksFlat, TestResumeAsClaudeCode |
| `/rewind` | `Rewind`, `Restore the code and/or conversation to the point before…`, a row per prompt and command with `No code changes` | equal |
| `/sandbox exclude "npm run"`, `/sandbox bogus` | `Added "npm run" to excluded commands in .claude/settings.local.json`; `Unknown subcommand "bogus". Available: exclude` | equal |
| `/subtask`, `/subtask <task>` | `Usage: /subtask <task>`; `⎿  ⑂ forked count-the-lines (8906)`, then `● Agent "count the lines" finished · 0s` and the answer | equal |
| `/statusline` | a prompt for the model: `❯ /statusline` and the answer | equal |

