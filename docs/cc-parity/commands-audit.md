# Slash commands: Claude Code 2.1.337 vs sxh

Audit of every slash command (owner request, 2026-12-08: "their
description and all aspects of it must align"). Work in progress: the
per-command tables are filled as the research groups report.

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
Discover, Marketplaces and Stats depend on a marketplace backend that sxh lacks. Flag this to the owner as a decision.

#### /release-notes
CC (module 63749272):
- A `Release notes` picker: the first row is `All versions` (meta `N versions`), then `Version X` rows (meta `N items`). Enter = "view", Esc = "close".
- Choosing a version adds a notice message to the transcript, `Version X:\n· item\n· item`. `All versions` adds all of them, oldest first, separated by blank lines.
- Esc adds nothing (`display:"skip"`).
- With no notes: notice `See the full changelog at: <url>`.
sxh (`cmd_release_notes.go:30-47`): a TextPane showing the 3 newest CHANGELOG sections, with nothing added to the transcript.
Differences to fix:
1. Replace it with the version picker and the notice output, formatted `Version X:` / `· item`, and the fallback `See the full changelog at: <sxh changelog url>`.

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

#### /reload-skills
CC: a user record `Reloaded skills: N skills available (A added, B removed).` or `… (none added or removed).`; in safe mode it adds `; custom skills are disabled in safe mode`.
sxh (`cmd_skills.go:62-75`): a Notice `Reloaded: N skills · M commands`, not recorded.
Differences to fix:
1. Record Claude Code's sentence, with added/removed computed by comparing the skill list before and after the reload.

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

#### /recap (local)
- Generates the same one-line recap as the away summary, on demand, and returns it as ⎿ text. It skips the 3-minute and focus rules.
- Results:
  - No turn yet: "Nothing to recap yet — send a message first."
  - Esc: "Recap cancelled."
  - Failure: "Couldn't generate a recap. Run with --debug for details."
  - API error: the error text.
- Message relayed from elsewhere: "/recap only runs when you ask for it yourself in this session: from the terminal, the Claude app or claude.ai/code, or over Remote Control. A message relayed from Slack, Teams or a project thread, or sent by a scheduled task or another program, can't request it."
- Reuse `suggest.go` generation. The output is plain, not the `※ recap:` item.

#### /tui [classic|fullscreen] (sxh is always fullscreen)
- The argument is lowercased; `classic` maps to `default`. All replies are system lines.
- No argument: `Current renderer: fullscreen. Usage: /tui <classic|fullscreen>`
- Anything else: `Unknown renderer "<arg>". Usage: /tui <classic|fullscreen>`
- `fullscreen`: writes userSettings `tui:"fullscreen"`, then `Already using the fullscreen renderer.` On a write error: `Couldn't save this setting: <msg>`
- In a background session (any valid argument): saves, then `Saved. Background sessions always use the fullscreen renderer while attached; the <x> renderer will apply to sessions started directly with \`claude\`.`
- `classic` in Claude Code saves `tui:"default"` and restarts into classic. Because sxh has no classic renderer, this needs an owner decision. The nearest Claude Code text is `Couldn't switch renderers… The setting was saved; restart Claude Code to apply it.`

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

#### /radio and /stickers
- The built-in stub (`Evt`) is hidden in interactive mode but still runs, and prints `oEa(name)`.
- With no plugin providing them (sxh's case): `/radio comes from Extras, which isn't running in this session.` The same text applies to /stickers.
- If the "Extras" plugin (cc-plugin-promos) is disabled: `/radio comes from Extras, which is turned off. Turn it on in /plugin.` If the organization turned it off: `… which your organization turned off.`
- With the plugin running:
  - /stickers prints "Claude Code sticker pack" and then a dim "All claimed for now. Thanks for the love."
  - /radio opens https://clau.de/radio and prints "Opening Claude FM in your browser…" or "Couldn't open the browser. Listen at: https://clau.de/radio".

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

#### /auto-mode-setup
- Only enabled when the server feature flag `envOnboarding` is on, so it is effectively n/a (Anthropic service flag).
- If built anyway, it is an LLM wizard:
  - Consent dialog "Teach auto mode about your environment?" with the scan choices "Also scan shell history (default)", "Also scan your other repos", "Neither — just this project and sessions".
  - Spinner "Scanning your repo and recent sessions…" then "drafting a proposal".
  - A proposal review, then a write to `autoMode.environment`, with the choices "Add to them (keeps your existing entries)" or "Start fresh (replaces the environment section)".
- Errors include "/auto-mode-setup doesn't take arguments — run it on its own to open the setup dialog…" and "Discarded — nothing was saved. Re-run /auto-mode-setup anytime." All strings are in `ams_full.js`.

#### /insights (prompt)
- Runs locally; it does not need an Anthropic service.
- It scans session transcripts, uses the model to extract facets per session, and caches them in `~/.claude/usage-data/{facets,session-meta}/<id>.json`. It writes `usage-data/report-<ts>.html` and `report.html`.
- The prompt then makes the model reply exactly: "Your shareable insights report is ready:\n<file URL>\n\nWant to dig into any section or try one of the suggestions?"
- With nothing to analyse: "There's nothing to report yet (N sessions found).\n/insights needs a session with at least two of your messages, lasting about a minute or more."
- Progress message: "analyzing your sessions". Policy gate `allow_insights`. All prompts and the HTML template are in `insights.js` (122 KB).

#### /security-review (prompt)
- Description "Complete a security review of the pending changes on the current branch", progress "analyzing code changes for security risks".
- Prompt text: bundle offset 14321935–14332646, 10,706 chars. Copied to `g5/security_review_prompt.md`.
  - It is a JS template: unescape the `\``, and replace `${Wgs}` with `Bash(git diff *), PowerShell(git diff *)` and the same pair for `git status *`, `git log *`, `git show *` and `git remote show *`.
  - Its frontmatter sets `allowed-tools` (those plus Read, Glob, Grep, LS, Task). The prompt runs the `!\`git …\`` substitutions.
- Append "Your final reply must contain the markdown report and nothing else."
- Outside a git repository: "Tell the user: /security-review needs to run inside a git repository, but the current working directory (`<cwd>`) is not one.…"

#### /team-onboarding (prompt)
- Progress "scanning usage data", effort low, policy gate `allow_team_onboarding`, allowedTools `Bash(ls *)` and `Edit(ONBOARDING.md)`.
- Saves the global `teamOnboardingLastUsedAt`.
- Scans 30 days of transcripts for slash-command counts and MCP-server call counts, plus `.mcp.json` origins, `git config user.name` and the origin remote. It fills `{{WINDOW_DAYS}}`, `{{USAGE_DATA}}` and `{{GUIDE_TEMPLATE}}` in the prompt (4,977 chars) and the guide template, then appends the "ONBOARDING.md refused" note.
- Sources are in `team_onboarding_src.js`. Sharing through the `ShareOnboardingGuide` tool is n/a (Anthropic service).

#### /version (hidden)
- Both variants have `isEnabled:()=>!1`, so in 2.1.337 `/version` is disabled and falls to "Unknown command: /version".
- If sxh wants it anyway, the Claude Code text would be `<VERSION> (built <BUILD_TIME>)`, for example "2.1.337 (built 2026-12-04T04:46:11Z)". To match Claude Code, leave it unregistered.

**Needs an Anthropic service:** /auto-mode-setup (feature flag) and the share step of /team-onboarding are n/a. /radio and /stickers depend on a Claude Code built-in plugin, so print the "isn't running" text. Everything else can be built locally.
