# Claude Code mods: the API surface, by implementation area (2.1.339)

Generated from `claude-code.d.ts` (the plugin-authoring skill's copy,
`internal/bundledskills/skills/plugin-authoring/files/types/`), then
annotated. The first sentence of each member's doc comment is quoted; the
`d.ts` column is the line to read for the full contract, input and result
types and examples. The `d.ts` is the authority; implementers read the
member's full doc there before coding it.

The shipped `d.ts` is now 2.1.346's (2026-12-13): the `$` surface is the
same, but its lines moved by up to about 50, so read the `d.ts` column as
"near this line" and search the member's name. sxh registers all 117
members.

The shipped `d.ts` is 2.1.353's since 2026-12-21. Against 2.1.351's it
changes these members (2.1.352's `d.ts` differs from 2.1.351's in its
version line only); sxh's side of each is in `internal/mods`:

- `$.mcp.call(server, tool, args, { asApp })`: with `asApp: true` it also
  reaches a tool that its server keeps from the model for an app
  (`_meta.ui.visibility: ["app"]`). Such a tool is not in the model's tool
  list, `$.tool.list` and `$.tool.call` do not have it, and `$.tool.check`
  says `deny`. The `mcp.call` op's argument carries `asApp` when it is true.
  sxh: `internal/mods/nouns/mcp.go`, `internal/extensions/module/mcp.go`
  (the model's list), `mcp_modcall.go` (the call), `internal/mods/engine/tool.go`
  (`CheckTool`).
- `McpToolResult`: when no hook may redact the result it is the server's,
  whole: `structuredContent`, `serverContent` (the server's blocks without
  their bytes, beside a structured result, whose JSON is then the last
  `content` block in place of the server's text blocks) and `_meta` less the
  keys addressed to the engine (`anthropic/`, `claude/`, ...). A long result
  comes whole unless it has media. Where a hook may redact it (a hook on
  `mcp.call`, on `session.append`, on the tool's call, or a PostToolUse hook
  that selects the tool), for an error and while mods load, it is the
  model's copy: `content` and `isError` only, a long one saved to a file.
  An optional field over a million characters is left out.
- `$.ui.toast(text, { position })`: `'top'` or `'bottom'` moves the toast
  stack of the desktop app and the web. The terminal ignores it; sxh checks
  the value and hands it to `ui.toast` hooks.
- `SessionInfo.draftsDir`: absent in sxh, which has no drafts folder
  (as `scratchpadDir`).
- Text only: `AgentLimits.concurrent`, `vcs.diff`, `vcs.isolate`,
  `vcs.release`, `tool.check` and `vcs.detect` examples, `ThemeColors`.

"Raised as": `op` means the call crosses to the host as an op event that
every other mod can hook by name (`fs.read`, `ui.toast`), `engine` means it
is the same dispatch as the engine event of that name (`$.prompt.submit`
raises `prompt.submit`), `-` means no event of its own.

"sxh terminal": `T` the member matters for sxh's terminal and must be
implemented; `P` partial or optional; `stub` answers its documented
"nothing drawn" or refusal result; `N/A` has no sxh counterpart and
answers its documented refusal.

## Areas

| Area | Content | Terminal-relevant |
|---|---|---|
| A. Core runtime and loader | module loading, transpiling, `on`/`next`/`.catch`, tiers, budgets, matchers, globs, `plugin.register`, `engine.create` (nouns added or withheld), `register(on, options)`, `userConfig`, reload, failure lines, the `claude-code` helpers (`atom`, `derive`, `read`, `update`, `memberOf`), `claude-code/testing`, `$.plugin`, `$.telemetry`, `$.wasm`, `classic.*` bridging | yes, all |
| B. UI surfaces | `$.ui.*`, `$.audio.*`, `ui.*` events, render sites, elements, `Client` surface modules, toasts, status line, panes, band, keys | yes, terminal sites and elements only |
| C. Session, turn and prompt | `$.session.*`, `$.turn.*`, `$.prompt.*`, `session.*`, `turn.*`, `prompt.*` events, `attribution.text` | yes |
| D. Tools, commands and config | `$.tool.*`, `$.command.*`, `$.config.*`, `tool.*`, `command.*`, `config.*`, `skill.prompt` | yes |
| E. Model, MCP and agents | `$.model.*`, `$.mcp.*`, `$.agent.*`, `agent.*` events | yes |
| F. Host services | `$.fs`, `$.http`, `$.process`, `$.store`, `$.state`, `$.clock`, `$.vcs`, `$.settings`, `$.env`, `vcs.*` events | yes |
| G. Themes | `$.theme.*`, `look.md`, `make-colors.js` | terminal draws no theme: `isDrawn: false` (see below) |

Out of scope for sxh, with reasons:

- **Desktop, mobile and VS Code surfaces.** sxh has one drawing surface,
  its terminal TUI (`internal/tui`), plus headless clients. A mod sees
  `e.surface === 'terminal'` always (and `$.session.surfaces()` lists only
  `terminal`, or nothing in a headless session). The elements only those
  surfaces have (`Svg`, `Shader`), the sites only they draw
  (`ContextMenu`, `Backdrop`, the `widget` pane placement,
  `ui.pointer` on the backdrop) and `$.theme.set`'s drawing are therefore
  never exercised; the calls answer as Claude Code's terminal answers
  them (`$.theme.set` → `{ isDrawn: false, reason }`; a `ContextMenu` or
  `Backdrop` hook is never asked). Implementing those surfaces would mean
  building a desktop or mobile app, which sxh does not have.
- **Anthropic-account features**: `$.session.authorize` (a handle on the
  Anthropic credential), the `anthropic` telemetry stream
  (`$.telemetry.mark`, `telemetry.log` with `to: 'anthropic'`), upsell
  offers (`ui.offer` kinds), Remote Control specifics. They answer their
  documented refusal or no-op.
- **Auto mode's classifier** (`tool.judge`, `agent.report`'s review
  verdicts): written when sxh had no auto mode (plan.md D5). sxh now has
  one ([../protocol/permissions.md](../protocol/permissions.md)), and
  `tool.judge` fires where its classifier runs (sxh-plan §6.1 decision
  7; `internal/mods/engine/tool.go` `registerJudge`). `agent.report`'s
  `review` is `none` where the parent is in auto mode, else `off`
  (`internal/application/mods_session.go` `reportReview`); its other
  verdicts need a classifier of reports, which sxh does not have.

## Totals

- `$`: 24 nouns, 117 distinct members (overloads counted once).
- Engine events: 64. Op events: 86. Classic events: 36. Render sites: 30.
  Elements: 12 on the terminal, 16 across surfaces.

## `$` members

### A. Core runtime and loader: `$` methods (5)

| Member | What it does (d.ts first sentence) | Raised as | sxh terminal | d.ts |
|---|---|---|---|---|
| `$.plugin.name` | From plugin.json; debug-log and `$.ui.log` lines carry it. | - | T | 3178 |
| `$.plugin.root` | The plugin's directory (the one holding `.claude-plugin/plugin.json`), absolute. | - | T | 3187 |
| `$.telemetry.log` | Logs one record to the destination `entry.to` names, the event `telemetry.log`; `e.to` is pinned, and `anthropic` when left out. | engine | done: checked and raised, sent nowhere (sxh has no anthropic stream and no collector) | 4478 |
| `$.telemetry.mark` | Marks one use of a feature as the CLI's own feature events do, the event `telemetry.mark`; it takes no `to` and always means `anthropic`. | engine | done: raised, sent nowhere | 4493 |
| `$.wasm.compile` | Compiles a WebAssembly binary and resolves with its `WebAssembly.Module`, to instantiate with the standard API or hand to emscripten's or wasm-bindgen's glue. | op | done (wazero; function imports only) | 5427 |

### B. UI surfaces: `$` methods (22)

| Member | What it does (d.ts first sentence) | Raised as | sxh terminal | d.ts |
|---|---|---|---|---|
| `$.ui.notice` | Shows `text` as one line with the dialog open for `tool_use_id`, or removes the line when `text` is undefined. | op | T | 3207 |
| `$.ui.invalidate` | Re-runs an event whose results the engine caches: | op | T | 3231 |
| `$.ui.blit` | Repaints a mounted `Raster` this plugin's own render hook drew with new cells, or swaps a keyed `Image` it drew to a new source; no redraw. | op | T (Raster/Image) | 3255 |
| `$.ui.resolve` | The elements of the surface `e` is drawn on (Elements[e.surface]): | engine | T | 3271 |
| `$.ui.log` | Appends one line to the transcript, drawn like a system notice (dim; not sent to the model), or with `{ to: | op | T | 3292 |
| `$.ui.ask` | Asks the user `question` in the engine's own AskUserQuestion dialog and resolves to the label they chose, or the text typed under "Other". | - | T | 3308 |
| `$.ui.toast` | Shows `text` for a few seconds under the plugin's name: | op | T | 3333 |
| `$.ui.notify` | Raises a native notification of `text` through the person's own notification channel, the one their `preferredNotifChannel` names. | op | T | 3356 |
| `$.ui.cancelNotify` | Takes back one of this plugin's own notifications by its `key`: | op | T | 3366 |
| `$.ui.status` | Pins `text` as this plugin's status line under the prompt, beside the engine's own pinned notices, until the next call replaces it. | op | T | 3380 |
| `$.ui.open` | Opens a pane, a framed region the surface places and this plugin draws by hooking `ui.render` for `{ component: | op | T | 3411 |
| `$.ui.close` | Closes one of the open panes; an id that is not open is left alone, and a pane another plugin holds is refused. | op | T | 3426 |
| `$.ui.panes` | Lists this plugin's own open panes (UiPane): | op | T | 3439 |
| `$.ui.place` | Places one row at the transcript's end, which scrolls with the conversation and draws what `ui.render` answers for `Placed`. | op | T | 3451 |
| `$.ui.render` | Draws a plugin's component (PluginComponents) inside the drawing a `ui.render` hook is making, and answers the tree to place in its own. | engine | T | 3471 |
| `$.ui.scroll` | Scrolls something into view as the DOM's `scrollIntoView` would: | engine | T | 3486 |
| `$.ui.focus` | Moves the focus ring of one of this plugin's sites onto an element it drew there, as the DOM's `element.focus()`, while it holds the keys. | engine | T | 3502 |
| `$.ui.copy` | Puts `text` on the clipboard of a surface the session draws on, as the DOM's `navigator.clipboard.writeText`, and says whether it took. | op | T (OSC 52 / clipboard tool) | 3516 |
| `$.ui.selection` | Returns what the person last selected with the mouse: | op | T (fullscreen mouse selection) | 3530 |
| `$.ui.view` | Puts an agent's transcript in the main view, as the person's own switch from the tasks list does; `{}` goes back to the main one. | op | T | 3548 |
| `$.audio.play` | Plays one audio clip, starting now; clips are not queued, so two calls play together (a bed under speech). | op | P (host player; optional) | 3734 |
| `$.audio.speak` | Speaks `text` with the platform's own synthesizer (`say` on macOS). | op | P (say/espeak; optional) | 3750 |

### C. Session, turn and prompt: `$` methods (29)

| Member | What it does (d.ts first sentence) | Raised as | sxh terminal | d.ts |
|---|---|---|---|---|
| `$.session.messages` | Returns the transcript so far, one SessionMessage per user or assistant message; progress rows, `$.ui.log` lines and notices are not messages. | op | T | 3854 |
| `$.session.cwd` | Returns the directory the session runs in, absolute. | op | T | 3861 |
| `$.session.root` | Returns the session's project root, absolute: | op | T | 3869 |
| `$.session.model` | Returns the main loop's model, as `/model` shows it. | op | T | 3873 |
| `$.session.turns` | Returns how many prompts the user has sent this session (user turns in the transcript). | op | T | 3878 |
| `$.session.id` | Returns the session's id (the transcript file's name). | op | T | 3882 |
| `$.session.repo` | Returns the repository the session runs in; null when the directory is not inside one. | op | T | 3892 |
| `$.session.surfaces` | Returns every surface the session draws on, each once: | op | T | 3904 |
| `$.session.surface` | Returns the first of `$.session.surfaces()`, or null where nothing draws. | op | T | 3912 |
| `$.session.usage` | Returns when the session began, and the context window's fill, the rate-limit windows and the cost as the status line has them, itemized. | op | T | 3936 |
| `$.session.version` | Returns the version of the engine the session runs on, the release it is built from, and when it was built. | op | T | 3953 |
| `$.session.info` | Returns the session's transcript file, scratchpad, prompt id, agent type, config root, platform, hosting, screen reader mode, whether the workspace is remote and data rules (SessionInfo), as they sta | op | T | 3976 |
| `$.session.machine` | Returns the machine the engine runs on: | op | T | 3995 |
| `$.session.redact` | Returns the text with the credentials found in it masked (keys, tokens, passwords), by the rules the engine masks its own logs with: | op | T | 4013 |
| `$.session.waitUntil` | Has a headless run (`claude -p`, an SDK run whose input has ended) wait at its exit until `work` settles: | op | T | 4045 |
| `$.session.compact` | Compacts the conversation: | engine | T | 4059 |
| `$.session.load` | Swaps the conversation between turns: | engine | T | 4077 |
| `$.session.send` | Sends a plain-text message to another agent or session: | engine | T | 4091 |
| `$.session.append` | Appends a row to a conversation of the session: | engine | T | 4108 |
| `$.session.authorize` | Holds the session's Anthropic credential on the host and answers an opaque handle and its kind; the secret never reaches the plugin. | op | N/A (Anthropic credential handle; sxh has providers) | 4126 |
| `$.session.identity` | Returns how the session is signed in, the signed-in account's id and creation date, and its organization, plan and email where managed `forceLoginOrgUUID` lists it. | op | P (no claude.ai account) | 4140 |
| `$.turn.abort` | Cancels the main loop's running model turn (the id its `turn.start` handed this plugin), its running tools stopped, no interruption marker. | op | T | 4161 |
| `$.prompt.submit` | Submits a prompt: | engine | T | 4180 |
| `$.prompt.read` | Returns the prompt box as it stands, the draft typed so far and the cursor's offset into it, so a `fill` can keep what the person typed. | op | T | 4191 |
| `$.prompt.media` | Returns one image or document of the prompt being submitted, by the `id` `e.attachments` lists it under: | - | T | 4203 |
| `$.prompt.fill` | Puts `input.text` in the prompt box as the draft, by `mode`: | engine | T | 4217 |
| `$.prompt.paint` | Sets this plugin's own decorations over the draft and nothing else. | op | T | 4228 |
| `$.prompt.suggest` | Proposes `input.text` as the prompt box's dim suggestion, Tab to take: | engine | T | 4240 |
| `$.prompt.compose` | Returns the system prompt's sections for `facts`: | engine | T | 4252 |

### D. Tools, commands and config: `$` methods (9)

| Member | What it does (d.ts first sentence) | Raised as | sxh terminal | d.ts |
|---|---|---|---|---|
| `$.tool.list` | Returns the tools the model can call now, built-in and MCP alike, in the order the model sees them, through the `tool.list` hooks. | op | T | 4270 |
| `$.tool.call` | Calls a tool: | engine | T | 4315 |
| `$.tool.check` | Asks the engine's permission decision for a tool call now: | engine | T | 4327 |
| `$.tool.register` | Declares a tool the model can call from the next prompt on: | op | T | 4362 |
| `$.command.list` | Returns the slash commands the person can run now, built-in, plugin and MCP alike, in the order the typeahead lists them. | op | T | 4378 |
| `$.command.run` | Runs a slash command as if the person typed `/command args`: | engine | T | 4392 |
| `$.command.register` | Declares the slash command `/<name>` for this session, listed in the typeahead from the next keystroke on. | op | T | 4411 |
| `$.config.list` | Returns the rows the `/config` menu would draw now, in its order, each with its current value, its kind, its owner and its lock. | op | T | 4431 |
| `$.config.set` | Changes one row as if the person did in the menu: | engine | T | 4445 |

### E. Model, MCP and agents: `$` methods (11)

| Member | What it does (d.ts first sentence) | Raised as | sxh terminal | d.ts |
|---|---|---|---|---|
| `$.model.complete` | Runs one text completion through the session's own API client and resolves a result: | op | T | 3632 |
| `$.model.stream` | Runs `complete`'s completion as a stream: | - | T | 3657 |
| `$.model.fork` | Runs one tool-less completion over the session's OWN transcript as the main thread last sent it, so the API serves that prefix from its cache. | op | T | 3686 |
| `$.model.classify` | Picks one of `labels` for `text` with one completion over `$.model.complete` and a fixed classifier prompt. | op | T | 3708 |
| `$.mcp.call` | Calls `tool` on one of the engine's connected MCP servers with the engine's own connection and credentials. | op | T | 3778 |
| `$.mcp.connect` | Connects an MCP server if the session has not already: | op | T | 3804 |
| `$.agent.spawn` | Spawns a subagent: | engine | T | 4532 |
| `$.agent.call` | Runs a tool as an agent's own call: | op | T | 4573 |
| `$.agent.list` | Returns the session's agents so far, subagents and teammates: | op | T | 4582 |
| `$.agent.limits` | Returns how many agents may run at once, how deep they may nest and whether they can run in the background (AgentLimits), read at each call. | op | T | 4592 |
| `$.agent.register` | Defines an agent type the Agent tool dispatches from the next turn on, named `<plugin>:<name>`: | op | T | 4628 |

### F. Host services: fs, http, process, store, state, clock, vcs, settings, env: `$` methods (39)

| Member | What it does (d.ts first sentence) | Raised as | sxh terminal | d.ts |
|---|---|---|---|---|
| `$.fs.read` | Reads a file and returns its text, or with `{ as: | op | T | 4679 |
| `$.fs.write` | Writes a file, creating it and its directories as needed. | op | T | 4711 |
| `$.fs.remove` | Removes one name: | op | T | 4731 |
| `$.fs.rename` | Moves one regular file, in one step, replacing a regular file at `to` and creating its directories as needed. | op | T | 4743 |
| `$.fs.copy` | Copies one regular file of any size, keeping its modification time; `to` is written as `write` writes it, so a new file is its owner's alone. | op | T | 4752 |
| `$.fs.list` | Lists a directory by name: | op | T | 4766 |
| `$.fs.exists` | Whether it exists; rejects when refused, and a network location, which the implementation beneath the hooks never touches. | op | T | 4771 |
| `$.fs.stat` | Returns `{ kind, size, mtimeMs, isLink, version }` of the path: | op | T | 4827 |
| `$.fs.ancestors` | Reads the named instruction files in every directory above the session's original working directory, the way the engine reads CLAUDE.md. | op | T | 4848 |
| `$.store.get` | Returns the value under `key`, or `undefined` when unset; with `{ isVersioned: | op | T | 4870 |
| `$.store.set` | Sets `key` to `value`, which must be JSON data. | op | T | 4885 |
| `$.store.delete` | Removes `key` from the store; with `{ ifVersion }`, only while it stands at that version, answering `{ isDeleted, version }`. | op | T | 4893 |
| `$.store.keys` | Returns every key set, in insertion order. | op | T | 4897 |
| `$.state.get` | Resolves the value under `ref` and the version it stands at; a value never written is `undefined` at version 0. | op | T | 4925 |
| `$.state.set` | Writes `value` under `ref`, which must be this plugin's own; the sites that read it while drawing are drawn again, at the redraw rate. | op | T | 4943 |
| `$.clock.now` | Resolves milliseconds since the epoch, now. | op | T | 4961 |
| `$.clock.sleep` | Resolves after `ms` milliseconds; rejects at once when `signal` aborts. | op | T | 4975 |
| `$.clock.after` | Calls `fn` once after `ms` milliseconds; `cancel()` before then stops it. | op | T | 4982 |
| `$.clock.every` | Calls `fn` every `ms` milliseconds (at least 1) until `cancel()`. | op | T | 4992 |
| `$.http.fetch` | Fetches `url` through the host (never the plugin's own network) and resolves `{ status, ok, headers, text }` once the body is read. | op | T | 5042 |
| `$.http.stream` | Runs `fetch`'s request as a stream: | - | T | 5068 |
| `$.process.run` | Runs a command on the host by its argument vector (no shell) and resolves `{ exitCode, stdout, stderr }` once it exits, any exit code. | op | T | 5093 |
| `$.process.spawn` | Starts a command on the host by its argument vector (no shell) and streams what it writes, piece by piece, then how it ended. | op | T | 5131 |
| `$.process.hookEnv` | Returns the variables that name the session and this plugin, as its command hook gets them, to pass as a child's `env`; `run` and `spawn` set none of them. | op | T | 5146 |
| `$.process.open` | Starts a child as `$.process.spawn` does and holds it open on both its pipes, under the hooks on `process.open` and, for its whole life, those on `process.spawn`. | op | T | 5162 |
| `$.process.send` | Writes up to 4 MiB to a held child's input and resolves once the pipe took them. | op | T | 5172 |
| `$.process.end` | Closes a held child's input, behind what was sent before. | op | T | 5176 |
| `$.process.read` | The next piece of a held child's output, as the hooks on `process.spawn` left it, in the order asked. | op | T | 5186 |
| `$.process.signal` | Signals a held child, or the group it leads, which its exit ends; rejects after. | op | T | 5192 |
| `$.process.close` | Ends the token, and the child's tree with it. | op | T | 5196 |
| `$.settings.read` | Resolves with the settings merged over every source, with one source's settings as loaded (`{ source }`), or with the value of one top-level key (`{ key }`), undefined when the settings hold none. | op | T | 5246 |
| `$.env.get` | Resolves with the variable's value, or `undefined` when it is unset. | op | T | 5267 |
| `$.env.set` | Sets the variable for this process and everything it starts after, or unsets it when `value` is `undefined`. | op | T | 5280 |
| `$.vcs.detect` | Returns the working copy a folder is in, the event `vcs.detect`; null when it is in none. | engine | T | 5298 |
| `$.vcs.diff` | Returns what changed in a working copy, the event `vcs.diff`; `unknown` where neither a hook nor core can say. | engine | T | 5308 |
| `$.vcs.isolate` | Asks the hooks to isolate a folder: | engine | T | 5326 |
| `$.vcs.list` | Lists the working copies of the repository holding `path`: | engine | T | 5341 |
| `$.vcs.status` | Asks what a working copy holds: | engine | T | 5359 |
| `$.vcs.release` | Asks the hooks to take a working copy away: | engine | T | 5374 |

### G. Themes: `$` methods (2)

| Member | What it does (d.ts first sentence) | Raised as | sxh terminal | d.ts |
|---|---|---|---|---|
| `$.theme.set` | Sets the session's theme from one object of named top-level attributes, the whole theme: | op | stub: terminal answers isDrawn:false | 3581 |
| `$.theme.clear` | Clears the session's theme, back to the app's own look. | op | stub | 3594 |

## Events

`on(pattern, matcher?, hook)`. Patterns: a name, `noun.*`, `*`, `!pattern`.
`tool.run` and `ui.key` are heard only by name. Every op event (a `$`
call) is hookable too; its `e` is the call's argument and its result is
`{ value }` or `{ deny }`.

### Engine events (64)

#### Area A events

| Event | `e` type | When (d.ts) | sxh |
|---|---|---|---|
| `telemetry.log` | `TelemetryLogInput` | Fires when a record is about to be logged to the destination `e.to` names: a plugin's `$.telemetry.log`, or the engine's own events. | T |
| `telemetry.mark` | `TelemetryMarkInput` | Fires when one use of a feature is marked (`$.telemetry.mark`), as the CLI's own feature events mark one; always for `anthropic`, no `to`. | no-op |
| `plugin.register` | `PluginRegisterInput` | Fires once per hooks module about to join the chain, at load (the set folded and built, nothing swapped in) and at reload; core allows. | T |
| `engine.create` | `EngineCreateInput` | Runs while `$` is being built, once per load or reload of this plugin and before any other hook of it; `next(e)` resolves to `$` built so far. | T |

#### Area B events

| Event | `e` type | When (d.ts) | sxh |
|---|---|---|---|
| `ui.render` | `RenderInput` | Fires when the engine is about to draw a component: once per input value (props, viewport width), plugin load or `$.ui.invalidate("ui.render")`. | T |
| `ui.resolve` | `ResolveInput` | Fires when the plugins load (not per draw), once per surface, component and plugin: `e` names the surface and component, never the props. | T |
| `ui.press` | `UiPressArgument` | Fires when a `Button` a render hook drew is pressed on a surface; `e` is `{ plugin, element, component, surface }`, `element` the button's `key`. | T |
| `ui.input` | `UiInputArgument` | Fires when an `Input` a render hook drew changes or is submitted; `e` is `{ plugin, element, component, surface, kind, value }`. | T |
| `ui.select` | `UiSelectArgument` | Fires when a `Select` a render hook drew is picked from; `e` is `{ plugin, element, component, surface, value }`. | T |
| `ui.message` | `UiMessageArgument` | Fires when a `Client` THIS plugin drew posts from its surface module (`surface.post(data)`); only this plugin's hooks see it. | T (Client modules) |
| `ui.fault` | `UiFaultInput` | Fires when a `Client` THIS plugin drew failed on a surface: its module did not load, its drawing failed, or its code failed after it had drawn. | T (Client modules) |
| `ui.pointer` | `UiPointerInput` | Fires when the person clicks or taps the backdrop where no part of the app covers it. | desktop/mobile backdrop: N/A |
| `ui.scroll` | `UiScrollInput` | Fires before a site's window moves: the person's wheel or scroll keys on a `Pane` body or the `AbovePrompt` band, at its edges too; `$.ui.scroll`. | T |
| `ui.focus` | `UiFocusInput` | Fires before a site's focus ring moves: the person's Tab, arrows or click in a `Pane` or the band; an `autoFocus` element taking it; `$.ui.focus`. | T |
| `ui.key` | `UiKeyInput` | Fires in the terminal for a key pressed at the prompt, in a `Pane` or in the band, before anything on screen handles it. | T (terminal only) |
| `ui.tip` | `UiTipInput` | Fires in the terminal when the spinner's next tip is due, once a submission has settled; `next(e)` resolves to `{ id }`, null for no tip. | T |
| `ui.offer` | `UiOfferInput` | Fires in the terminal before one of Claude Code's own upsell or hint toasts shows, and (2.1.348) before a prompt suggestion is generated; `next(e)` resolves to `{ isShown: true }`. | T: raised before a prompt suggestion (`{kind: 'suggestion', place: 'prompt', id: 'prompt-suggestion'}`, the kind as `UiOfferInput` names it; `isShown: false` declines it; D348-65). sxh has no upsell toasts, so none is raised with `place: 'toast'` |

#### Area C events

| Event | `e` type | When (d.ts) | sxh |
|---|---|---|---|
| `prompt.submit` | `PromptSubmitInput` | Fires when a prompt is submitted, before the turn starts. | T |
| `prompt.fill` | `PromptFillInput` | Fires when a text is about to be put in the prompt box as the person's draft (a plugin's `$.prompt.fill`); `next(e)` writes it by `e.mode`. | T |
| `prompt.suggest` | `PromptSuggestInput` | Fires when a text is proposed as the prompt box's dim suggestion, Tab to take: the engine's guess after a turn, or a plugin's `$.prompt.suggest`. | T |
| `prompt.edit` | `PromptEditInput` | Fires when the person edits the main prompt box: a key the editor took as an edit, or a paste; `next(e)` resolves the box the editor shows. | T |
| `prompt.change` | `PromptChangeInput` | Fires after the main prompt box's text changed and no `prompt.edit` carried it: a recalled history entry, a clear, a plugin's fill. | T |
| `prompt.autocomplete` | `PromptAutocompleteInput` | Fires as the person types in the main prompt box, for the token at the cursor; `next(e)` resolves to `{ suggestions }`, rows for the typeahead. | T |
| `prompt.section` | `PromptSectionInput` | Fires once per named section of the system prompt, when the engine assembles it; `next(e)` resolves to `{ text }` as core computed it. | T |
| `prompt.context` | `PromptContextInput` | Fires once per conversation, when the engine computes the context blocks its first user message carries; `next(e)` resolves to `{ blocks }`. | T |
| `prompt.compose` | `PromptComposeInput` | Fires when the engine renders a system prompt; `next(e)` resolves to `{ sections }`, each `{ id, text, scope }`, in the order they are sent. | T |
| `prompt.attachment` | `PromptAttachmentInput` | Fires once per message the engine injects for the model on its own (a reminder, a mode transition, a mentioned file), before its row is stored. | T |
| `prompt.mention` | `PromptMentionInput` | Fires once per path a prompt names after an `@`, a directory aside, before the engine reads it; `next(e)` reads it and resolves `{ type }`. | T |
| `attribution.text` | `AttributionTextInput` | Fires when the engine composes a git text the model is to write (`kind`: `commit`, `pr`, `exemption`, `remedy`); `next(e)` resolves to `{ text }`. | T |
| `session.start` | `SessionStartInput` | Fires once per process for each loaded plugin, before the first prompt, then once per fresh load of one (never `/clear`); `next(e)` is `{ cwd }`. | T |
| `session.receive` | `SessionReceiveInput` | Fires when a delivery reaches the session, before it is queued: a relay's event, a peer's message, a Remote Control prompt; `{ text }`. | T (peer messages) |
| `session.append` | `SessionAppendInput` | Fires once per row a conversation of this session keeps (a prompt, a response block, a tool result, a notice), before it is stored. | T |
| `session.send` | `SessionSendInput` | Fires when a plain-text message is about to leave this conversation for another agent or session (the SendMessage tool, or `$.session.send`). | T |
| `session.compact` | `SessionCompactInput` | Fires when the conversation is about to be compacted (`/compact`, the threshold, a plugin, or ahead of time); `next(e)` resolves `{ messages }`. | T |
| `session.load` | `SessionLoadInput` | Fires when the conversation is about to be swapped: a resume, a clear, a branch or a rewind, the person's or a plugin's `$.session.load`. | T |
| `session.attach` | `SessionAttachInput` | Fires when a remote client joins the session's roster of attached surfaces: it said so (ui_attach), or it first asked to draw. | T (sxh clients attach) |
| `session.detach` | `SessionDetachInput` | Fires when a client leaves the roster: it detached, or the session ended with it attached (`e.reason`). | T |
| `session.measure` | `SessionMeasureInput` | Fires when the engine measures the session and a unit moved: after each main-thread turn, and when a rate-limit window moves a whole point. | T |
| `session.stop` | `SessionStopInput` | Fires when the person presses Stop: Esc or Ctrl+C on a turn, a client's Stop, Ctrl+C at an idle prompt where it stops running scripts. | T |
| `session.state` | `SessionState` | Fires when what the session is doing changes: `busy`, `waiting` on the person (`e.waitingFor` says on what) or `idle`. | T |
| `session.end` | `SessionEndInput` | Fires once when the session ends (exit, /clear, resume, logout, signal, a `-p` run done), after its SessionEnd settings hooks; `e.reason` says which. | T |
| `turn.start` | `TurnStartInput` | Fires when a model turn begins, main's or a subagent's (`e.agentId`), before its first model call; `next(e)` resolves to `{ turnId }`. | T |
| `turn.step` | `TurnStepInput` | Fires when the engine is about to send a model request of a turn, main's or a subagent's (`e.agentId`); `next(e)` resolves to the whole response. | T |
| `turn.complete` | `TurnCompleteInput` | Fires when a model turn has ended, at the point its duration is reported; `next(e)` resolves to `{ text }`, the answer. | T |

#### Area D events

| Event | `e` type | When (d.ts) | sxh |
|---|---|---|---|
| `tool.call` | `ToolCallInput` | Fires when the engine is about to run a tool. | T |
| `tool.check` | `ToolCheckInput` | Fires when the engine decides whether a tool call may run, after the `tool.call` and PreToolUse hooks and before the mode settles an ask. | T |
| `tool.judge` | `ToolJudgeInput` | Fires when auto mode is about to ask its classifier about a call, after every rule, hook and check that only a person may answer. | T: raised where sxh's auto mode classifier runs (`internal/mods/engine/tool.go` `registerJudge`) |
| `tool.run` | `ToolCallInput` | Fires when a call has been allowed and is about to run: after `tool.call`, PreToolUse, `tool.check` and whoever settled an ask; never for a refusal. | T |
| `tool.describe` | `ToolDescribeInput` | Fires when the engine first renders the tool's schema in a session; `next(e)` resolves to `{ description, isDeferred? }`. | T |
| `tool.offer` | `ToolOfferInput` | Fires once per tool before a loop's first request, and again when its model calls the tool; `next(e)` resolves to `{ isOffered: true }`. | T |
| `command.run` | `CommandRunInput` | Fires when a slash command is about to run (`/name args` typed, or a plugin's `$.command.run`); `next(e)` resolves to `{ text }`, its output. | T |
| `command.describe` | `CommandDescribeInput` | Fires once per command, when the engine lists it for the typeahead and `/help`; `next(e)` resolves to `{ description, argumentHint, isHidden }`. | T |
| `config.set` | `ConfigSetInput` | Fires when a `/config` row is about to change, from the menu or a plugin's `$.config.set`; `next(e)` resolves to `{ value }` once written. | T |
| `config.describe` | `ConfigDescribeInput` | Fires once per `/config` row, when the menu lists it and for `$.config.list`; `next(e)` resolves to `{ label, description, isHidden }`. | T |
| `skill.prompt` | `SkillPromptInput` | Fires when the engine expands a skill's prompt for the model (`/name`, the Skill tool, a preload); `next(e)` resolves to `{ text }` as computed. | T |

#### Area E events

| Event | `e` type | When (d.ts) | sxh |
|---|---|---|---|
| `agent.offer` | `AgentOfferInput` | Fires when the engine offers an agent type to the model, in the agent listing and again at dispatch; `next(e)` resolves to `{ isOffered: true }`. | T |
| `agent.spawn` | `AgentSpawnInput` | Fires when the Agent tool, or a workflow script's `agent()` (`e.workflow`), is about to start an agent, its model not yet resolved. | T |
| `agent.report` | `AgentReportInput` | Fires before an agent's report reaches its parent, for each run that ends or is stopped. | T |

#### Area F events

| Event | `e` type | When (d.ts) | sxh |
|---|---|---|---|
| `vcs.detect` | `VcsDetectInput` | Fires when the engine asks which version control system a folder uses; `next(e)` resolves to the working copy (VcsWorkingCopy) or null. | T |
| `vcs.diff` | `VcsDiffInput` | Fires when a mod asks what changed in a working copy, as `/diff` does of any but the Git repository the session started in (2.1.353; before: where `vcs.detect` names a system other than Git); match it on `vcs`. | T: `/diff` raises it under the system `vcs.detect` names, and not for the session's own Git repository. Core's reasons under the sandbox, in a linked worktree, for settings that could run a program and for filter drivers are not in sxh |
| `vcs.isolate` | `VcsIsolateInput` | Fires when a working copy is needed, before anything is made: for a subagent run with `isolation: "worktree"` (the Agent tool, a workflow's `agent()`), or for a session: | T. 2.1.353: an answer's `branch` (one token of 1 to 100 ASCII letters, digits and `._/@#:+-`) is told to the agent in the folder the mod made, as a text block after its prompt: `Note: the worktree you were started in was already given <vcs> branch or label "<branch>".`; not to one isolated in place |
| `vcs.list` | `VcsListInput` | Fires when the working copies of the repository holding `path` are asked for: EnterWorktree is to enter one by its path, a mod calls `$.vcs.list`, or a session recorded | T |
| `vcs.status` | `VcsStatusInput` | Fires when the engine asks what changed in a working copy and what removing it would lose: the subagent or the Remote Control session that worked there ended, ExitWorktr | T |
| `vcs.release` | `VcsReleaseInput` | Fires when the engine would take a working copy away: it read clean with nothing unpublished, or what it holds is to be discarded (`isDiscard`). | T |

### Op events (86)

Every `$` method marked `op` above. A hook on one sees the call as `e`,
`next.origin` names the caller, the calling hook itself is skipped
(re-entry rule), and it may pass, rewrite, `{ deny }` or `{ value }`.
An organization's mods (prepend/append) hear a person's mods' calls; a
person's hooks do not hear an organization mod's calls. This is the
policy and audit mechanism that replaces capability grants.

### Classic events (36)

`classic.<HookEvent>` for each settings hook event; `e` is the JSON the
command hook reads on stdin (base fields included) and the result is the
classic hook's JSON output (`ClassicResult`, `d.ts:1910`): ConfigChange,
CwdChanged, DirectoryAdded, Elicitation, ElicitationResult, FileChanged,
InstructionsLoaded, Interrupt, MessageDisplay, Notification,
PermissionDenied, PermissionRequest, PostCompact, PostModelSwitch,
PostToolBatch, PostToolUse, PostToolUseFailure, PreCompact,
PreModelSwitch, PreSkillShellCommand, PreToolUse, SessionEnd,
SessionStart, Setup, Stop, StopFailure, SubagentStart, SubagentStop,
TaskCompleted, TaskCreated, TeammateIdle, UserPromptExpansion,
UserPromptSubmit, WorktreeCreate, WorktreeRemove. sxh runs every one of
these already as command hooks (`docs/protocol/extensions.md` "Where hooks
run"); a mod hooking `classic.X` stands in the same chain as the
settings hooks of X ("the settings hooks below fold into one of these").

### Streaming events

`turn.step` (a model request; chunks are the response stream),
`process.spawn` (a child's output pieces), and any noun method a mod
declares as `async *name(e, { signal })`. Hooks are async generators;
`yield* next(e)` forwards. `$.model.stream` and `$.http.stream` are heard
once as `model.complete` / `http.fetch`.

## Render sites (`ui.render`, `e.component`)

| Site | What it is | sxh terminal |
|---|---|---|
| `AskUserQuestion` | the question dialog; a hook's tree draws above it (12 rows on the terminal) | T |
| `Ask` | a tool's permission prompt; a hook explains it above, ending in `next(e)` | T |
| `UserMessage` | every user-role row: prompt, task notification, message from another agent (`origin.kind`) | T |
| `AssistantMessage` | an assistant text row | T |
| `CodeBlock` | a fenced block in a reply, terminal only; asked at open and close | T |
| `ToolUse` | a tool call's row; `await next(e)` keeps the row | T |
| `ToolResult` | a tool result's row | T |
| `ToolGroup` | a run of calls folded into one count line (`Read 3 files`) | T |
| `ToolProgress` | a row of the live progress region under a running call (today the run-in-background pill) | T |
| `CommandOutput` | a slash command's output row | T |
| `Spinner` | the line that animates while a turn runs | T |
| `TurnDuration` | the line closing a turn (`Baked for 3s`), terminal only | T |
| `InfoNotice` | a dim status line under the logo, with a trailing `/command` | T |
| `Welcome` | the terminal's welcome logo | T |
| `SessionMode` | the dim mode labels at the right of the prompt footer, joined by ` & ` | T |
| `PromptHint` | the dim hint line under the prompt (`? for shortcuts`) | T |
| `StatusLine` | the status line under the prompt; `e.props.text` is the `statusLine` command output | T |
| `Placeholder` | the dim `Try "..."` example in an empty box; text only | T |
| `AbovePrompt` | the band: one row per plugin | T (props `maxRows`, `bodyColumns`, `isWorking`, `hasSurvey`, `isCollapsed`, `isFocused`: true while the band has the keyboard) |
| `AbovePromptList` | hide/order the band's rows | T |
| `BesidePrompt` | a cell right of the prompt (fullscreen) | T |
| `BesidePromptList` | hide/order those cells | T |
| `AgentRow` | an agent's row (read `d.ts` `AgentRow` props) | T |
| `CommandRow` | a command's row in the slash menu | T |
| `ContextMenu` | desktop right-click menu | N/A (desktop) |
| `Pane` | a plugin's pane (`$.ui.open`): dock, inline, full | T |
| `Placed` | a row placed at the transcript's end (`$.ui.place`) | T |
| `Backdrop` | a theme's backdrop | N/A (desktop/mobile) |
| `Underlay` | an ambient layer in blank cells (fullscreen terminal) | T |
| `UnderlayList` | hide/order underlay layers | T |

Plus plugin components (`interface PluginComponents`, drawn with
`$.ui.render({ plugin, component, props })`) and named session rows
(`$.session.append` with `name: "<plugin>.<row>"`).

## Elements (terminal table)

| Element | Notes |
|---|---|
| `Box` | flex layout (Ink-like props: `flexDirection`, padding, margin, `borderStyle` of `single double round bold singleDouble doubleSingle classic arrow dashed quote`, `overflowY="scroll"`, `position: "absolute"` with cell offsets, `hover`, `backgroundColor`, `key`) |
| `Text` | styled text (`color`, `dimColor`, `bold`, `italic`, `maxLines`, ...) |
| `Button` | `[ label ]`, `plain`, `hotkey`, `variant`, `role="dismiss"`, `action` (a keybinding action), `onPress` → `ui.press` |
| `Input` | text field, `onInput`/`onSubmit` → `ui.input` |
| `Select` | options, `onSelect` → `ui.select` |
| `Link` | OSC 8 hyperlink (2,048-char href) |
| `Code` | highlighted source, `format: 'diff'` for unified diffs |
| `Markdown` | drawn like a reply; `onLinkPress` |
| `Progress` | bar with `label`/`value`/`max`; no `value` = spinner |
| `Client` | a surface module (`module: "./x.tsx"`) running on the drawing side: own state, keys, pointer, frame clock, `post` → `ui.message` |
| `Raster` | packed cell grid (sparklines, heat maps), `$.ui.blit` repaints |
| `Image` | kitty / iTerm2 inline image, `alt` fallback, tmux passthrough rules |

Prop types: `BoxProps d.ts:1317`, `ButtonProps 1582`, `CodeProps 2323`,
`ClientProps 2139`, and the rest under `<Element>Props`.

## Themes (area G)

`$.theme.set({ colors, backdrop, overrideColorScheme, sound, style })`
and `$.theme.clear()`. `look.md`: "The terminal and editors draw no look,
and `isDrawn: false` with its `reason` says why nothing draws." So on
sxh: accept and validate the call, keep it as the session's theme (so a
future surface could draw it), answer `{ isDrawn: false, reason }`. On
the terminal a mod colors what it draws through `ui.render` (theme keys
are valid `Color`s). sxh already has terminal themes (`themes/*.json` in
plugins, `/theme`); mapping a mod's `colors` onto sxh's terminal palette
is an sxh extension, not parity, and needs an owner decision.
