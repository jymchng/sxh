# Mod-related lines in the Claude Code changelog

Extracted 2026-12-10 from https://code.claude.com/docs/en/changelog (generated from CHANGELOG.md in github.com/anthropics/claude-code) by a keyword filter (mod, hooks module, $., ui.render, plugin test/validate, sec-default, AbovePrompt, pane, ...). Lines that mention panes unrelated to mods are kept for completeness; lines about mods that use none of the keywords may be missing.

## 2.1.353
- Mods: Added an `{ asApp: true }` option to `$.mcp.call`, to call MCP tools marked app-only (`_meta.ui.visibility: ["app"]`), which stay hidden from the model
- Fixed `claude plugin validate --strict` passing a `commands`, `outputStyles` or `workflows` file in `plugin.json` that never loads because of its extension (anthropics/claude-code#114158)
- Mods: Fixed a theme set with `$.config.set` not applying until restart, and not showing in the next `$.config.list()` (anthropics/claude-code#102379)
- Mods: Fixed `$.mcp.call` losing `structuredContent`, `_meta` and long results when no hook may redact them (anthropics/claude-code#115958)
## 2.1.352
- No mod entry. (Entries of 2.1.342 to 2.1.351 are not extracted here; see `docs/cc-parity/changelog/`.)
- \[Remote Control] Added "Compare against" to a session's Changes pane at claude.ai/code, to compare its pushed commits with another GitHub branch
## 2.1.339
- Mods: Added messages, tools and a `from` option to `$.model.complete` and `$.model.stream`; `from` continues a conversation from its cached prefix
- Mods: Changed a mod's own code to run without a JIT, so heavy computation takes longer
## 2.1.337
- Added `overflowY="scroll"` for a mod's pane, unbound chords in `ui.key`, a spinner for a running `Progress`, and clickable file paths in a mod's Markdown
- Added picture cards for mods: in the terminal, a `Button` can hold `Box` and `Image` elements as one control
- Improved mod panes: tabs keep their scroll place, tabs that don't fit are counted (`+5 more`), and PgUp and PgDn scroll while a text field has focus
- Fixed a press, typed text or pick on a mod's button, link, field or list being lost when a hook was still running and the mod redrew
## 2.1.336
- Added for mods: `$.process.open` to hold a long-lived child process, and `view.isScrolledBack` to tell when the fullscreen transcript is scrolled away from the bottom
- Added a `claude plugin validate` warning for a plugin with files in its `bin/` folder, which claude.ai refuses; `--strict` now fails on such a plugin
- Fixed most cases of cloud sessions being stopped mid-turn while a mod's tool made many short tool calls in a row
- Fixed your own mods from a marketplace URL with a query not loading in untrusted VS Code folders
- Fixed fullscreen mode sometimes needing a second click on buttons and on links that mods draw
- \[Claude Code on the web] Fixed a cloud session's Changes pane showing only Claude's edits, or an error, when the branch name contains #; it now shows the changes pushed to the branch
## 2.1.335
- Added support for cloud sessions loading the plugins and mods in a repository's `.claude/skills`; a hook that reaches out of its plugin's folder with `../` fails there and can block shell commands
- Added support for mods calling `on()` inside their `session.start` hook, so hooks can be registered based on a fetch or MCP call
- Added `source` and `via` to the `session.stop` mod event, saying who sent the Stop and how it arrived
- Fixed messages in IDE extensions and the Desktop app waiting up to a minute behind a plugin's unanswered question or a pane waiting for an answer
- Mods: Fixed a toast pushing a warning off the notification line outside fullscreen, a `placement: "full"` pane docking after a long wait, and ctrl+x ctrl+a saying "plugin panel hidden" with no panel
## 2.1.334
- Added `placement: "full"` and `Client` `autoFocus` so a mod's pane can fill the terminal in fullscreen mode until you press Esc, with its `Client` taking keys from the start
- \[VSCode] Improved how fast long conversations finish loading in remote windows (SSH, WSL, containers) on Pro and Max plans with no mods installed
- \[Claude Code on the web] Improved cloud sessions with several repositories: the Changes pane names the repository and can switch it, and diff comments now usually tell Claude which one
- \[Claude Code on the web] Improved opening files in a cloud session that isn't running: file links in the chat and Open file in the Changes pane can now start the session, then open the file
- Fixed a plugin's SessionStart hook being skipped in terminal and background sessions when the plugin finished loading after the session started; a mod on that event can now hear it twice
- Fixed `/export` never finishing after a subagent ran when a mod draws assistant messages
- Fixed Code Mode drawing tool calls as empty rows, hiding a script's error, and calling a finished script lost after a resume, when a mod adds to or rewrites tool results
- Fixed agent team messages showing "\[invalid id]" as the pane ID under cmux (anthropics/claude-code#112605)
- Fixed macOS's dialog for installing the developer tools opening when a mod runs git on a Mac that doesn't have them
- \[Claude Code on the web] Fixed the Files pane saying "No matching files" when a running cloud session didn't answer the search in time; it now says the search failed and offers Try again
- \[Claude Code on the web] Fixed images, very large diffs and files only renamed sometimes missing from a cloud session's Changes pane; they are now listed without a diff
- \[Remote Control] Fixed some files in a session's Changes pane failing to open, or opening the wrong file, when Claude Code was started in a subfolder; requires Claude Code v2.1.292 or later
## 2.1.333
- Added a `Runs` list to `claude plugin validate` for the commands and servers that a plugin's or marketplace's own files name
- Added the ability for any mod to send its own records to your OpenTelemetry collector, as `claude_code.plugin_event`
- Added the names a mod registers to `claude plugin validate --json`, with a mark on calls that may register other names
- Added `consent` to `$.prompt.submit` and `next.origin.isByPerson` for mods: a prompt sent in answer to your press, typed command or answer counts as a turn you started
- Added `wait: false` to `$.prompt.submit` for mods: the prompt enters the running turn at its next step instead of waiting for the turn to end
- Added `CommandRow` so mods can draw a command's slash menu label
- Added `session.end` for mods when Claude Code restarts itself (as on /tui) and, with the new reason `unload`, when the mod's plugin is turned off or uninstalled
- Added `lasts: "transcript"` to `$.state.set`, so a mod's value comes back on resume and fork, follows a rewind and survives compaction
- Added drawing for the rows a mod names: the terminal raises `ui.render` at the row's name and shows one dim line of its text where no mod draws it
- Added `name` and `data` to the rows a mod appends with `$.session.append`, read back with `$.session.messages({ name })`; a named row may have no content
- Added `$.ui.render` so a mod can draw a component that other mods wrap, restyle or replace
- Added `terminal` and `sandbox` options to `$.process` for mods
- Added `$.http.stream` for mods to read a response body as it arrives, `{ base64 }` request bodies on `$.http.fetch`, and `timeoutMs` (up to ten minutes) and `redirect: "manual"` on `$.http.fetch`
- Added `dispose()` to what a mod's `$.command.register`, `$.tool.register` and `$.agent.register` calls return
- Added reading another saved session of the project with `$.session.messages({ id })`, for mods in terminal sessions
- Added `$.session.messages({ id })` for mods to read the running session's rows since its last compaction, each with a handle
- Added an `Ask` render site so a mod can explain a tool's permission prompt by drawing above it, and `tool_use_id` in the `AskUserQuestion` render props
- Added `$.session.load` for mods to resume, clear, branch or rewind the conversation between turns
- Added a `session.load` event for `/resume`, `/clear`, `/branch` and `/rewind` that a mod can veto; hooks on `*` or `session.*` now hear it
- Added a `session.state` event for mods (busy, waiting, idle), with `state` on `$.session.info()`; existing `*` and `session.*` hooks start hearing it
- Added punctuation characters such as "/" or "?" as a mod Button's hotkey
- Added the `ui.key` mod event: in the terminal, a hook that names it can pass on or take a key pressed at the prompt, in a pane or above the prompt, or swap it for an editing or moving action
- Added compare-and-set for files in mods: `$.fs.stat` returns a `version`, and `$.fs.write` and `$.fs.remove` accept `ifVersion`
- Added `$.fs.remove`, `$.fs.rename`, `$.fs.copy` and byte writes on `$.fs.write` for mods
- Added compare-and-set to a mod's `$.store`: read a key with its version, then `set` or `delete` with `ifVersion` to act only while the key stands at that version
- Added traits for tools a mod registers with `$.tool.register`: read-only, concurrency-safe, destructive, runs code, a search hint, a when-to-use line and a display title
- Added `content` and `isEnd` to a mod's `tool.run` answer, to give Claude text and image blocks for a tool call and to end the turn after it
- Added a `Placeholder` render site so a mod can set the empty prompt's dim example line, and an "Example prompts" switch in `/plugin` to turn the "Try …" examples off
- Added `promptCache` to a mod's `$.session.usage()` and `session.measure`: whether the prompt cache is warm, when it expires and why it last missed
- Added `$.model.stream` for mods: a model completion read piece by piece as it is written
- Added `schema` and `thinking` to a mod's `$.model.complete` call, for JSON replies and extended thinking; results now name the model that answered
- Added `$.session.waitUntil` for mods, so `claude -p` and SDK runs wait up to 30 seconds at exit for work a mod registers
- Added `pluginId`, and `isOfficial` where it applies, to `next.origin` on a mod's own `$` calls; mod tests that compare that origin exactly need the new fields
- Added read-only `$.state` values for mods under `plugin: "engine"`: the permission mode and rules, MCP servers and terminal focus
- Added a read-only `$.state` value for mods under `plugin: "engine"`: the loaded plugins
- Added `place`, `key` and `priority` options to `$.ui.toast`, so a mod can keep, replace and remove one line on the notification bar
- Added `wait` to `$.ui.open` for mods: the call resolves when the pane closes, with the `value` passed to `$.ui.close`
- Added streaming methods to the nouns mods provide: write one as `async function*`; a second parameter with no default is handed `{ signal }`
- Added `agentId` and `tool_use_id` to `next.origin` on a mod noun's events, so a hook can tell which subagent or tool call asked
- Added a `Used by` row to `/plugin`, listing the mods that call a noun a mod provides
- Changed what `/compact` prints to reach `session.append` by door `compaction`; this breaks mods that match `/compact`'s output on door `command`
- Changed `prompt.attachment` hooks so a resume reuses a hook's rewrite or leave-out of an attachment without asking again, unless a new mod hooks it or `$.ui.invalidate('prompt.attachment')` is called
- Changed the spinner and turn-end words into a built-in mod you can turn off in `/plugin`
- Changed the built-in verbs mod to also run in `-p`, the SDK, Desktop and IDE extensions; turning it off now applies to conversations exported from VS Code
- Improved memory use in terminal sessions, in sessions that load a mod, and in `/usage` on machines with many recent sessions
- Improved `claude plugin validate` to list the names a mod spells at its `$.command.register`, `$.tool.register` and `$.agent.register` calls
- Improved speed with mods loaded: a hook whose matcher doesn't match no longer slows down the calls, rows and requests it doesn't apply to
- Improved typing speed with mods loaded: a `prompt.edit` or `prompt.autocomplete` hook whose matcher doesn't match no longer slows down the keys it doesn't apply to
- Improved how quickly mods load at start-up and in `claude plugin validate`
- Improved type-check speed for mods with many `tool.call` matchers, in `claude plugin validate` and in editors
- Improved `claude plugin validate`: it now lists mods whose `ui.key` hook may take Enter in the prompt box
- Improved `$.session.authorize()` in mods: a handle for a saved claude.ai sign-in now keeps working after the sign-in refreshes
- Improved `ui.offer`: a mod can now also decline the "Your issue has been closed" notice
- Fixed high CPU use when a `--plugin-dir` mod's folder held many build files that aren't code or JSON
- Fixed the spinner staying on "Running SessionStart hooks…" until the turn ended after a mod's `session.compact` hook replaced an auto-compaction (anthropics/claude-code#106462)
- Fixed a crash or freeze when a mod drew a `Code` block in a row beside long text or another `Code` block
- Fixed flashes when a mod draws and answers in time (100 ms; 16 ms for prompt text): blank rows, spinner or turn summary, a finished tool row shown as running, and prompt text shown without its colors
- Fixed a mod's `CodeBlock` drawing being lost to scrollback, or a sent prompt staying hidden, when a reply has more blocks after the code fence
- Fixed `cwd` on a mod's `$.agent.spawn` being ignored: the subagent now runs in that folder, or the spawn is refused with a reason
- \[VSCode] Fixed plugin panes and pop-ups: status lines changing places at each update, a new pane opening behind one whose pressed control went away, and tall pop-ups opening past their title
## 2.1.332
- Changed the `hint` a mod's `PromptHint` hook receives to leave out the hint for selected text when the fullscreen footer has a label on its right
- Fixed interrupting a turn while a mod's `turn.step` hook was waiting showing "user-cancel" as an error instead of "Interrupted"
- \[VSCode] Fixed right-to-left text from mods showing its punctuation on the wrong side, and a mod's band or pane filling only part of its width when the panel font has no box-drawing characters
- \[VSCode] Fixed an empty, locked editor pane staying beside the next file or Claude tab after the last Claude tab was closed
## 2.1.330
- Added easel, a built-in mod that draws charts when asked and under MCP metrics results, on Pro, Max and, where available, Team and Enterprise on macOS and Linux; turn automatic charts off in `/config`
- Fixed Code Mode in auto mode dropping earlier thinking and rewriting the prompt cache when a mod added a note after a script loaded a skill
- Fixed `claude plugin validate` wrongly warning that a mod's `AbovePrompt` or `AbovePromptList` hook never runs in VS Code
## 2.1.329
- Changed some teammate panes to start through /bin/sh, so they may not read shell start-up files
- Fixed mods that list only some tools silently turning Code Mode off; such a mod no longer keeps it off, so use managed settings for that
## 2.1.328
- Added support for apps that embed Claude Code to switch on the policy plugin's `allowManagedModsOnly` option; an admin's managed settings still win
- Fixed `/diff`, the Changes pane of Remote Control sessions and the diff beside an edit leaving out committed work after a command moved into another repository
- Fixed a mod saved just after a turn began sometimes reloading mid-turn instead of at the turn's end
## 2.1.327
- Changed Code Mode to no longer refuse to start when an installed mod hooks tool calls; an administrator can still keep Code Mode off in managed settings
- Fixed a turn hanging when a mod's `$.model.complete` or `$.model.classify` call met a usage limit: the call now gets the API's error at once; mods should handle that error
- Fixed Claude getting a long managed PostToolUse hook output twice when a mod added context to the tool call
## 2.1.326
- Added `overflowX="scroll"` on a mod's `Box`, and `maxLines` and `wrap="clip"` on its `Text`
- Changed edits in a session's mods folder to ask more often, and sandboxed commands to write to fewer folders; if every edit asks, remove any link there to an unreadable or network path
- Fixed mods being unable to use Bash, Read and other tools through `$.tool.call` and `$.tool.check` in Code Mode
- Fixed a mod's `Text` with `wrap="truncate-end"` losing rows on the terminal when it holds a line feed
- Fixed typing and spinners redrawing the whole pane in tmux 3.7
## 2.1.325
- Changed plugins of a remote marketplace that managed settings declare, enable and list in `prependPlugins` or `appendPlugins` to count as the organization's; `pluginDigests` is deprecated and ignored
- Changed plugin loading to skip, and `claude plugin validate` to report, some unsafe paths and links in a plugin's folder
- Changed `/cost`, `$.session.usage()`, `--max-budget-usd` and the cost and token metrics to count a mod's `$.model.complete` and `$.model.classify` calls
## 2.1.323
- Added type checking of a plugin's TypeScript hooks module to `claude plugin validate`; each finding is a warning, and `--strict` fails on it
- Added to `claude plugin validate` the `$` nouns a mod's `engine.create` hook adds, withholds or replaces
- Added `isPromptCovered` to the props a mod's pane is drawn with, telling it when a dialog or a field above the prompt covers the prompt
- Changed mods: a `*`, namespace or negated hook on `engine.create` now only observes. To add or withhold a `$` noun, hook `engine.create` by name
- Changed `claude plugin validate` to fail a mod whose `engine.create` hook isn't written in the one accepted form; installed mods keep loading
- Changed split-pane agent teammates to check that requests come from their team lead: one that outlives its lead has its asks refused, and plan approvals must be re-sent after `/clear` or `/resume`
- Changed browser tool calls (Claude in Chrome, the desktop browser pane) to refuse some escaped or JSON-text inputs and tell Claude how to respell them
- Deprecated a plugin's `agent` setting: it still applies, and now warns at startup, in `claude plugin list` and in `claude plugin validate`
- Improved the "Not now" choice when Claude Code asks to turn on the mods it writes in a session: it now says when they load
- Fixed a permission prompt from a mod's `tool.check` hook naming every plugin hooked on the tool instead of the one that asked
- Fixed mods being able to reword Claude Code's own confirmation questions
- Fixed a mod's hot reload sometimes ignoring a file created just after a failed reload
- Fixed text-output `claude -p` runs printing nothing to stderr when a `--plugin-dir` mod's hook hangs or crashes the hooks worker
## 2.1.321
- Changed mods Claude writes to turn on without asking in auto and bypass modes, even with managed `allowUnsandboxedCommands: false` or `allowManagedDomainsOnly`, and not to load in `dontAsk` mode
- Changed mods' own tool calls (`$.tool.call`, `$.mcp.call`) to raise no permission prompt, even under your own ask rules or in `dontAsk` and `-p` runs; deny rules and organization policy still apply
- Changed headless sessions to reload mods in `.claude/skills` when their files change; set `CLAUDE_CODE_PLUGIN_DIR_WATCH=0` to turn this off
## 2.1.319
- Fixed the `/diff` pane opening blank in sessions where 64 or more turns edited files
- Fixed a mod's hot reload in `.claude/skills` missing a file that was deleted just after it appeared, and missing its return
- Fixed mod hot-reloading turning off for the session when you typed three messages instead of answering its question in a cloud session
## 2.1.318
- Added a record of your answer when Claude Code asks to turn on the mods it writes in a session
- Added an `effort` option to a mod's `$.model.fork`, so a quick side job can run at `low` whatever effort the session uses; the result reports the effort sent
- Changed what a mod attaches at `prompt.submit` to stay in the user's turn rather than go out as a system message
- Fixed `claude plugin validate` passing a custom-named marketplace file that `claude plugin marketplace add` rejects
- Fixed `claude -p` and Agent SDK sessions reporting success when an API error cut off a reply while a mod hooked `turn.step`
- Fixed a mod's `turn.step` hook making a stopped reply finish as a success in headless runs
## 2.1.317
- Changed the built-in `plugin-authoring` skill to offer once, after a mod you built works, to help share the mod
- Fixed Remote Control and SDK hosts offering "don't ask again" on a mod's tool calls
- Fixed agent team teammates in tmux or iTerm2 panes starting in auto mode when the lead session was in manual mode
## 2.1.316
- \[Cloud sessions] Improved the Changes pane for cloud sessions: the note about what the list leaves out is now a badge beside the branch name, not a row above the diff
- \[Cloud sessions] Fixed file search in a cloud session's Files pane showing folders as ../.. paths after Claude changed directory; results now show their path from the project's root
## 2.1.311
- Changed `DISABLE_COMPACT` in settings files and in a mod's `$.env.set` so they can only turn compaction off, not back on
- Fixed the diff pane opening by itself after an edit in wide fullscreen terminals when it had nothing to show
## 2.1.310
- Improved a mod's `Image` to draw inside tmux with `allow-passthrough` and `focus-events` on, in kitty, Ghostty, and iTerm2 3.5+ with fullscreen rendering, where it showed only its `alt` text
## 2.1.309
- Improved the error when a hooks module is nested too deep to load: it now names the file instead of showing a bare stack-overflow message
- \[Cloud sessions] Improved a cloud session's Changes pane, which now says when it lists only pushed commits or only Claude's edits
- Fixed split-pane agent teammates not inheriting the tool deny and `--tools` rules given on the leader's command line
- Fixed a mod's `turn.step` hook that names a model by alias, such as `haiku`, failing every request with a model error: the alias now resolves to its model
- \[VSCode] Fixed a mod's "From the … plugin" label above the prompt being drawn over the slash command and @-mention menus (anthropics/claude-code#102981)
## 2.1.305
- Changed a mod's docked pane to stay within 45% of the terminal's width, including a width kept from a wider terminal
- Improved a mod's `Image` to draw its picture in iTerm2 3.5 and later with fullscreen rendering, where it showed only its `alt` text
## 2.1.304
- Added a transcript line when a plugin that runs first skips one of your mod's hooks, naming the event and the plugin
- Added `decider: "person"` to a mod's `tool.check` answer: only the permission dialog or a host's callback can approve the ask, and it is refused with the mod's reason where nobody can be asked
- Added `e.isReadOnly` to a mod's `tool.check` event, set when the tool call is read-only
- \[VSCode] Added mod drawing in the chat panel for sessions on Amazon Bedrock, Google Vertex AI and Microsoft Foundry, behind an LLM gateway, or with telemetry turned off
- Changed mods' `settings.read` hooks to receive each settings layer and rewrite the merged settings, so a managed mod can make an organization's setting a ceiling, including the `cleanupPeriodDays` the retention sweep uses
- Changed the question that turns on the mods Claude writes in a session to plain text with no link or session id; it stays up when a new turn starts, and Claude tells you what loaded when you turn them on
- Removed the notes from `claude plugin validate` that predicted where a mod's hooks would run
- Improved the lines shown when a mod written in the session loads, reloads or fails to load
- Fixed a failed mod reload removing the tools and commands of the version that stays loaded, and its messages being wrong or silent about whether the previous version is still loaded
- Fixed a click on a mod's button being lost when buttons with the same label and no `key` were redrawn unchanged
- Fixed mod sharing in the built-in `plugin-authoring` skill stopping at the secret scan on machines with managed settings and on Team and Enterprise plans
- \[VSCode] Fixed a mod's drawings disappearing from a long-open panel until the next turn on machines that also run an older Claude Code
## 2.1.302
- \[Remote Control] Fixed a subagent's pane spinning forever in a Remote Control session after your computer goes offline; it now says Remote Control is disconnected
## 2.1.301
- Added `rows` to a mod's `Input`: a text field of several lines in the terminal, where Enter submits and Shift+Enter or a backslash before Enter starts a new line
- Changed a mod hook's `.catch` handler to run only when the hook throws or times out; events raised beneath the hook's own calls now skip that hook without asking its `.catch`
- Changed a mod's `$.env.set` to resolve with `{}` once the variable is set or unset, or with `{ deny }` saying why when the write is not made
- Improved artifacts: pages Claude writes now paint the band above a sticky header, so scrolled text no longer shows there in the mobile apps
- Improved mods: in VS Code and the desktop and mobile apps, a tree drawn above the question dialog can now hold Markdown and up to 48 rows; the terminal keeps 12 plain rows
- Fixed a mod's `$.model.fork` returning `nothing-to-fork` when called before the first response of a new Claude Code process had finished, as in `claude -p` runs and cloud sessions
## 2.1.300
- Added `virtualText` to a mod's prompt decorations: text drawn in the prompt box that never enters the draft or the submitted prompt
- Added `$.ui.view({ agentId })` for mods: shows an agent's transcript in the main view when you ask, and `$.ui.view({})` goes back
- Added a `dir` prop on a mod's `Text` for right-to-left text: on Windows and in VS Code's terminal its rows read in that direction and sit flush right
- Added support for rewriting a workflow agent's `prompt` and `model` in the `agent.spawn` mod hook, which could only refuse workflow agents before
- Added the `prompt.change` mod hook, raised when the prompt box's text changes without a typed edit: a recalled history entry, a clear, an undo, or a plugin's fill
- Improved mod sharing in the built-in `plugin-authoring` skill: Claude scans a mod's files for keys before opening them, and asks before scanning a folder outside the project
- Fixed a prompt that a mod's `prompt.submit` hook rewrote or dropped still being recorded as typed in the OpenTelemetry `user_prompt` event and interaction span, and in session title requests
- Fixed a note meant for Claude about mod hot-reloading appearing in the transcript as if you had typed it
- Fixed a mod's `prompt.edit` hook not being raised for a newline entered with the `chat:newline` keybinding (Ctrl+J, or a rebound Enter)
## 2.1.299
- Added `$.prompt.media` so a `prompt.submit` hook of a mod installed by managed settings can read the bytes of an image or document attached to the prompt
- Added `$.session.identity()` for mods installed by managed settings: how the session is signed in, and its organization and email when managed `forceLoginOrgUUID` lists that organization
- Added `size`, `weight`, `mono` and `tabular` to a mod's `Text` and named spacing steps (`xs` to `xl`) to its `Box`; `bold` is deprecated in favor of `weight`
- Added the skill's frontmatter, source, plugin name and file path to what a mod's `skill.prompt` hook receives
- Added a `queue` door to the `session.append` mod hook, so a mod can make the transcript's queue records differ from the prompt as sent
- Added a note in `/plugin` and `claude plugin validate` naming a mod's hooks that are skipped where an organization manages Claude Code
- Changed `ui.render` trees in `claude plugin test`: each mod's Box or Text root now carries `part: { plugin }` naming the mod, so exact-tree assertions must include it
- Changed `claude plugin test` to fail a call to a mod's served `$` method that has not answered within ten seconds, as a session does
- Changed the `turn.start` mod hook to also hear subagents' and teammates' turns, not only the main loop's; tell them apart by `e.agentId` (absent on the main loop)
- Improved enforcement of managed permission rules, managed hooks and organization MCP tool names against user-installed mods
- Improved the plugin-authoring skill's steps for sharing a mod: Claude asks public or private and checks the files before creating a GitHub repository
- Fixed a mod that submits a prompt at the end of every turn keeping a headless run going past `--max-turns`, `--max-budget-usd`, an interrupt, or the end of the host's conversation
- Fixed the Write and Edit tools creating a mod in a session's mods folder without asking in accept-edits mode when the config directory's path has no `.claude` in it
- Fixed installed mods that kept running in an open session after being turned off remotely; they now unload between turns
- Fixed Edit and Retry in Cowork and claude.ai cloud sessions failing on a message stopped while its `UserPromptSubmit` or mod `prompt.submit` hooks were still running (regression in 2.1.296)
- Fixed a mod's `prompt.submit` rewrite being silently dropped, sending the prompt as typed, for some prompts with a pasted image or an image that can't be read
- Fixed a mod hook, with or without a `.catch`, being run again without end when it waits on another mod's noun that does its work outside the call
- Fixed a mod's `tool.describe` or `prompt.section` answer that changed after `$.ui.invalidate` never reaching Claude; the new answer is now sent on the next turn
- Fixed `claude plugin test` pausing a hook's time budget while a served `$` method it had called kept making `$` calls after answering
- Fixed a value a mod's hook passes to `next()`, returns, or sends to a `$` method being refused whole when one of its getters throws a `RangeError`; now only that key is refused
- Fixed the `plugin_loaded` telemetry event reporting `has_hooks` as false for plugins whose hooks are a hooks module, built-in plugins included
- Fixed a mod's hot reload ignoring a fix saved right after a failed reload; saving a mod file without changing it no longer reloads the mod
- Fixed mods loaded from source files being refused when a hook hands `$` to a function declaration imported from another file of the mod
- Fixed mods' hooks being handed values with `__proto__` keys silently removed, which could skip a `tool.check` guard on a tool call another mod made
- Fixed `$.http.fetch` in mods refusing a `304`, `204` or `205` response that declares a `Content-Length` over the 4 MiB body limit
- Fixed `$.ui.open` reporting a mod's pane as placed in sessions where no surface draws it, such as Claude Code for VS Code and `claude -p`
- Fixed the `agent.spawn` mod hook not running when a finished subagent or a killed teammate is resumed: the hook's event now carries `resume`, and a mod can refuse it
- Fixed `claude plugin validate` rejecting a mod's `$.state` references when `plugin.json` has no `types` key and the contract is at `./types/index.d.ts`
- Fixed a mod's `dimColor` text looking the same as plain text under the dark ANSI theme and on 16-color terminals
- Fixed plan mode running a write (an MCP tool's, a file's, a shell command's) that a `PreToolUse` hook or a mod's `tool.check` hook allowed
- Fixed a user-installed mod's `$.env.set` changing the environment or shell prefix that command hooks from managed settings start with
## 2.1.296
- Fixed Esc or an interrupt during a `UserPromptSubmit` hook or a mod's `prompt.submit` hook ending headless sessions, clearing the typed prompt, or letting the unchecked prompt through
- Fixed `$.agent.register` succeeding from a mod's hook that was still running after the mod was reloaded or removed; the call is now refused
- Fixed `$.http.fetch` in mods refusing a `HEAD` request when the response declares a `Content-Length` over the 4 MiB body limit
## 2.1.295
- Added advice to `claude plugin validate` when a plugin's README has no install line: it prints the line to paste and never changes the exit code, even with `--strict`
- Added `$.ui.notify` for mods: raises a native notification through your own notification setting and says which channel sent it
- Added children to a mod's `Button`: strings and `Text`, so a row of a list is one pressable with a chip or a dim detail inside
- Changed what Claude and you read when a mod denies a tool call after the tool ran: it now says the tool ran and a plugin withheld its result
- Changed toasts from your organization's mods to show ahead of other mods' toasts instead of waiting behind them
- Improved the built-in `plugin-authoring` skill: it no longer tells a session with no terminal to run terminal commands, and explains sharing a mod only when asked
- Improved `claude plugin validate` and plugin loading: when a hooks module is refused over a rebound top-level `var`, the error now names the line that rebinds it, the cause, and a fix
- Fixed a mod's hook being handed a deeply nested tool input cut short with no error, so a guard could pass content it never saw
- Fixed calls a mod makes while it reloads during a plugin hooks worker restart getting past another mod's guard hook that has a `.catch`; such calls are now refused
- Fixed plugins whose hooks module nests code thousands of levels deep failing to load or validate with a bare stack-overflow message
- Fixed `claude plugin test` passing a `session.append` hook that removes tool call, tool result or thinking blocks that a real session keeps
- Fixed a mod's hot reload missing a save made while `/reload-plugins` or session start was reading the mod's files
- Fixed the mod hot-reloading question being asked again every turn for the whole session when it is approved without picking an answer
- Fixed a mod's hot reload missing a save made within a few milliseconds of its last reload, which left the mod on its old version until the next save
- Fixed generated type files being written into a `--plugin-dir` plugin's folder in `-p` and SDK sessions; they are now written only where a mod is being developed
- Fixed mod hot-reloading turning off for the whole session when an SDK host closed its enable question before anyone answered; the question is now asked up to three times
- Fixed a prompt that a mod's `prompt.submit` hook rewrote or dropped still being saved as typed to prompt history and to the transcript's queued-prompt records
- Fixed cloud sessions hanging when a mod's `session.receive` hook asked for permission before passing a message on
## 2.1.293
- Added `isDeferred` to `$.tool.register` for mods: `false` lists the tool's schema in the prompt from the start instead of behind tool search
- Fixed a mod's hooks on `classic.*` events being skipped while the plugin hooks worker restarts, which left settings hooks to answer without them
- Fixed `claude plugin test` failing for mods that call `$.session.append`; tests can read the appended rows back with the new `mock.session`
## 2.1.292
- Added `prompt.autocomplete`, an event a mod hooks to add its own rows to the prompt box's autocomplete list
- Added prompt caching to `$.model.complete` for mods: `prompt` and `system` take blocks of text, and `cache: true` on a block caches the request up to it
- Added workflow agents to the `agent.spawn` mod hook, with their run and index, so a mod can refuse them
- Changed `claude plugin test`: a failed `expect` inside a hook the test registered, or a stub answer the engine refuses, now fails the test instead of passing silently
- Fixed Remote Control viewers seeing an empty subagent pane for background subagents in sessions hosted by the desktop app or an IDE
- Fixed Write, Edit, NotebookEdit and LSP rows, and single Read, Grep and Glob rows, hiding why a mod denied the call: the row now shows the reason
- Fixed plugins whose hooks module makes many `$.state` calls through one const taking minutes to load or validate
- Fixed `claude plugin validate` listing a matcher or state value for a hooks module that the engine reads from elsewhere
- Fixed `claude plugin validate` listing a `$.state` value read through a top-level `var` that was declared again or reassigned; such a module is now refused
- Fixed a mod's `config.set`, `state.set`, `env.set` or `agent.spawn` hook that denies after calling `next(e)` being answered as a refusal: the hook is now reported as failed, by name
- Fixed a mod's start-up prompt, command or subagent being queued a second time when the hooks worker was replaced
- Fixed a mod's hook that called `next(e)` and then failed while the turn was interrupted letting the call through; the call is now rejected
- Fixed an organization's plugin being unloaded on its own reload, or after another plugin crashed, when it returned a `$` name that a user-installed mod had added; the mod is now unloaded instead
- Fixed a mod's guard hook with a `.catch` being skipped silently for calls another mod's hook makes beneath the guard's own `$` call; its `.catch` is now asked
## 2.1.290
- Added `serverToolUses` to the result of a mod's `turn.step` hook: the tool calls the API ran itself (the advisor), each with its id, name, input, start and end
- Added `ceiling` to the question and verdict a mod's `tool.check` hook reads, naming the approval an organization requires for a tool
- Added `ThemeKey` and `Color` types to the plugin hooks typings, so an editor lists the theme colors a mod's drawing can name
- Added to `claude plugin validate`: each hook a mod registers at a gating site is listed with whether it has a `.catch` (`gatingHooks` under `--json`)
- Changed what a mod's `$.process.spawn` rejects with when another mod denies it after the child ran: it now says the call ran and a plugin withheld its result
- Improved the built-in `plugin-authoring` skill: Claude now gives the one command another person runs to install a mod you made, and writes it in a README's install section
- Fixed a mod's `turn.step` result listing a tool call that a mid-response model fallback had discarded
- Fixed `claude plugin validate` and plugin loading refusing a hooks module that destructures an option named like one of its top-level functions
- Fixed a mod being unloaded without a message when a refresh followed its failed reload; its failure line now says the version loaded before is unloaded
- Fixed a mod's `prompt.submit` hook that drops a prompt after calling `next(e)` being ignored silently: the hook is now reported as failed, by name
- Fixed a mod's pane or band being redrawn without end when it followed its end over a tree that changed height at every drawing
- Fixed a case where a user-installed mod could get an organization's plugin unloaded; the mod is now the one unloaded
- Fixed a mod's inline pane being redrawn without end when its tree changed height at every drawing
- Fixed a case where a user-installed mod could make an organization's guard skip its check; such a mod is now unloaded
- Fixed plugin hooks stalling each redraw when a mod draws a long multi-line text holding non-Latin characters
- Fixed mods staying off for people who reach Claude through a gateway (`ANTHROPIC_BASE_URL` with `ANTHROPIC_AUTH_TOKEN`) and have no Anthropic account
- Fixed `claude plugin test` refusing to run after an upgrade because of an out-of-date saved setting
## 2.1.289
- Added `agent.spawn` for teammates, one agent id across plugin hook events, and idle and waiting states in `$.agent.list()`
- Improved how quickly large files open in a plugin code pane by laying the highlighted view out once at its final width
- Improved the line a mod's author sees when its band or pane fails to draw: it names the mod and says nothing was drawn
- Fixed a deny or ask rule on a nested part of a compound shell command not holding over a user-installed mod's approval on managed machines
- Fixed installed mods not loading in the first session after an upgrade
- Fixed plugin panes drawing nothing when a link used a localhost address, an `@` in its path, an uppercase host or a `file:` path
- Fixed `claude plugin validate` skipping the plugin when the folder also holds a marketplace manifest
- Fixed sessions ending with "unrecoverable interface error" when a value a mod's `ui.render` hook wrote made a row throw while drawn; the engine now draws its own row instead
- Fixed right-aligned content in a mod's pane or band drawing under the close mark or `[-]`, which now also keep one column in from the terminal's edge
- Fixed a mod's `Client` that fails while drawn taking down everything the mod drew around it; it now fails alone and raises `ui.fault`
- Fixed `claude plugin validate` failing an Anthropic marketplace's own plugin and listing a clean `plugin.json` in `--json`
- Fixed a mod's band that fails to draw briefly telling the cards under it to step aside
- Fixed a mod's Client region staying failed for the whole session after the terminal threw while drawing it
## 2.1.288
- Added `$.ui.selection()` for mods: returns the text you last selected in fullscreen mode and, when the selection lies within one transcript row, that row
- Fixed a mod's button sometimes running a different button's action when pressed on a view drawn before Claude Code restarted
- Fixed a plugin's pane showing nothing when one `Code` element held a diff that does not parse; it now draws as plain code
- Fixed fullscreen sessions exiting with "unrecoverable interface error" when opening the background tasks dialog while a plugin or mod showed rows above the prompt
- Fixed `claude plugin test` reporting mods as turned off remotely when it had only read an out-of-date saved setting
## 2.1.287
- Added Claude Mods: plugins may now modify deeper behavior
- Added You should know, a built-in mod where a side agent watches your back and flags things you or Claude might miss. Turn it on with `/plugin enable cc-plugin-you-should-know@builtin` (for first-party sessions with telemetry on)
## 2.1.286
- \[Cloud sessions] Fixed routine runs whose cloud session never started showing as Succeeded in the Runs pane, the routine's page and the sidebar; they now show as Failed
## 2.1.283
- Fixed `claude plugin validate` saying Claude Code accepts a plugin or marketplace name it cannot install; such names in `marketplace.json` now fail validation
- Fixed `claude plugin validate` passing plugins whose `outputStyles`, `themes`, `monitors`, or `lspServers` paths are missing or point outside the plugin directory
## 2.1.281
- Added MCP server checks to `claude plugin validate`: it reports `.mcp.json` entries that would be silently dropped at load, undeclared `${user_config.*}` references, and insecure URLs
- Improved plugin hook-failure errors to name the offending plugin, and added a `claude plugin validate` warning when a shell-form hook leaves `${CLAUDE_PLUGIN_ROOT}` unquoted (it breaks on plugin paths with spaces)
- Fixed `claude plugin validate` reporting `privacyPolicyUrl`, `supportUrl` and other listing metadata keys in plugin.json as unknown fields
- Fixed the mouse wheel over the `/plugin` Installed list scrolling the pane behind it instead of the list
## 2.1.280
- Improved `/plugin`'s Add Marketplace form in fullscreen: it no longer draws a box inside the pane, and its text and key hints line up with the rest of `/plugin`
- Improved the `/workflows` detail view in fullscreen: it no longer draws a second horizontal rule under the pane's divider
## 2.1.268
- Fixed `claude plugin validate` rejecting plugin paths whose directory name begins with two dots, which the plugin loader accepts
## 2.1.259
- Added `--json` to `claude plugin validate` for a machine-readable validation report
## 2.1.257
- Fixed agent-team teammates in tmux/iTerm2 panes sometimes staying open after acknowledging a shutdown request
## 2.1.251
- Fixed the one-time "make auto mode your default" offer appearing in unattended sessions (e.g. agent-team teammate panes), where a stray keypress could accept it unread
## 2.1.236
- Fixed a blank band that could remain above the prompt after clearing a multi-line prompt, and panes not repainting after resizing the terminal away and back, in fullscreen mode
## 2.1.233
- Improved `claude plugin validate` to check a bare `.claude/skills` directory, reporting SKILL.md files whose frontmatter fails to parse
## 2.1.221
- Added warnings to `claude plugin validate` when a marketplace or plugin name would be rejected by Claude Desktop's managed marketplace sync
## 2.1.205
- Reserved the "Claude Browser" MCP server name (alongside "Claude Preview") ahead of the Claude Desktop pane rename; user-configured MCP servers can no longer register under either name
## 2.1.196
- Fixed `claude plugin validate` skipping local plugins whose source is "." and stopping after the first error class
## 2.1.186
- Fixed agent teams: teammates spawned via tmux/pane backends now inherit the leader's `--effort` level
## 2.1.183
- Fixed tmux teammate panes failing to launch when the shell has slow rc-file initialization, and keystrokes typed during agent spawn leaking into the new tmux pane instead of the leader prompt
## 2.1.145
- Fixed voice push-to-talk not working in the agent view's reply pane
- Fixed `claude plugin validate` not flagging `skills:` entries that point at a file instead of a directory — the error now suggests the parent directory
## 2.1.144
- The `/plugin` browse and discover panes now show when a plugin was last updated
- Fixed garbled terminal output after a missed window-resize event (e.g. dragging a VS Code split-pane divider) — now self-heals on the next frame instead of requiring Ctrl+L
- Fixed ghost characters at the left edge when switching panes in Agent View on Windows Terminal with CJK content
## 2.1.143
- Added projected context cost (per-turn and per-invocation token estimates) to the `/plugin` marketplace browse pane
## 2.1.142
- The `/plugin` details pane and `claude plugin details` now show LSP servers a plugin provides
- Fixed `/plugin` browse pane showing "0 installs" for newly published plugins
## 2.1.141
- Fixed plugin details pane showing 0 MCP servers for plugins that declare them via `.mcp.json`
## 2.1.129
- Plugin manifests: `themes` and `monitors` should now be declared under `"experimental": { ... }`. Top-level declarations still work but `claude plugin validate` will warn
## 2.1.120
- `claude plugin validate` now accepts `$schema`, `version`, and `description` at the top level of `marketplace.json` and `$schema` in `plugin.json`
## 2.1.92
- Fixed subagent spawning permanently failing with "Could not determine pane count" after tmux windows are killed or renumbered during a long-running session
## 2.1.77
- Improved `claude plugin validate` to check skill, agent, and command frontmatter plus `hooks/hooks.json`, catching YAML parse errors and schema violations
- Fixed teammate panes not closing when the leader exits
- Fixed iTerm2 auto mode not detecting iTerm2 for native split-pane teammates
## 2.1.47
- Fixed non-interactive subcommands like `claude doctor` and `claude plugin validate` being blocked inside nested Claude sessions (anthropics/claude-code#25803)
## 2.0.12
- `/plugin validate` command for validating plugin structure and configuration
