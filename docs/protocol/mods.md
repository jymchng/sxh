# Protocol: mods

Mods are plugins with a hooks module: code that changes how sxh looks and
behaves through Claude Code's `$` API (Claude Code 2.1.339's Mod API; the
studies are in [../mods/README.md](../mods/README.md)). Hooks modules run
in the daemon, one mod host per root session
([../mods/sxh-plan.md](../mods/sxh-plan.md) §1.2). A client draws what
they render and sends the person's input back over this protocol. The
SDK is `pkg/client/mods.go`.

Area 4 owns this page. Areas 2 and 3 append their own sections at the
end.

## Capability strings

`runtime.capabilities.features` contains:

- `mods`: hooks modules load (`mods.list`, `mods.reload`, `mods.test`,
  the `mods.notice`, `mods.log`, `mods.changed`, `mods.toast`,
  `mods.status`, `mods.pane`, `mods.placed` events);
- `mods_render`: `mods.render`, `mods.ui_event`, `mods.prompt_event`,
  `mods.invalidate`;
- `mods_client`: `mods.client_call` / `mods.reply`, and
  `mods.client_module` for `Client` surface modules;
- `mods_guard`: the organization's guard `cc-plugin-sec-default@builtin`
  is seated with managed settings and listed first in `mods.list`, and
  `extensions.reload` re-reads the session's installed mods. `mods.list`
  also lists a plugin whose hooks module is not running, with
  `state: "failed"` and the reason in `errors`, and gives a loaded mod's
  `note`: the events of its hooks that the guard passes over.

## Drawings

A drawing is a `RenderElement` tree, plain JSON:

```json
{"type": "Box", "props": {"flexDirection": "column"}, "children": [
  {"type": "Text", "props": {"dimColor": true}, "children": ["Last turn: 0s"]},
  {"type": "Button", "props": {"key": "hide", "label": "Hide"}, "plugin": "turn-band"},
  {"type": "engine", "ref": 1}
]}
```

- `children` hold elements and strings. A `Box` holding a bare string
  is drawn, as Claude Code draws it (live, sample `bad-render`).
- `{"type": "engine", "ref": n}` is where the engine (the client) draws
  its own drawing of the site. `refs[n]` in the `mods.render` answer
  holds the props a hook passed to `next(e)` when they differ from the
  site's own (`next({...e, props: {...e.props, suffix}})`).
- Handlers never cross. The elements a person acts on carry `plugin`
  (whose hook drew them) and a `key` (a `Button` without one is keyed by
  its `label` or its one string child). A press, a typed text or a pick
  comes back as `mods.ui_event`, and the daemon runs the handler in the
  mod.
- The daemon validates every hook's tree against the terminal element
  table before it leaves: the 12 elements `Box`, `Text`, `Button`,
  `Input`, `Select`, `Link`, `Code`, `Markdown`, `Progress`, `Client`,
  `Raster`, `Image`, each with its props (`BoxProps`, `TextProps`, ...
  in the types), and the sites' own rules (a `StatusLine` draws only
  `Box`, `Text` and `Link`; a `CommandRow` only `Box` and `Text`; an
  `Ask` only `Box`, `Text`, `Link`, `Code` and `Markdown`, with no press;
  an `Underlay` only `Box`, `Text`, `Raster` and `Client`; a
  `BesidePrompt` cell only `Box`, `Text` and `Client`). A tree that does
  not fit skips its hook, as Claude Code does:
  `∷ <plugin>: ui.render hook skipped: returned the wrong shape (a tree Pane refuses: Text prop "bogusProp" is not allowed)`.
- Limits: 32 levels deep, 2,000 elements, 100,000 characters serialized;
  `Raster` at most 512×256 cells and 262,144 cells per tree; `Link`
  `href` at most 2,048 characters; text drawn to its first 2,000
  characters by the terminal.

## Methods

Roles: `mods.list` is read; `mods.test` names no session and needs the
controller transport role; the rest need the controller role on the
session.

### `mods.list`

Params `{session_id}`. Result:

```json
{
  "session_id": "ses_…",
  "loaded": true,
  "mods": [{"name": "turn-band", "tier": "user", "provenance": "turn-band@inline",
            "root": "/work/mods/turn-band", "state": "loaded",
            "events": ["turn.complete", "ui.render"]}],
  "sites": [{"component": "AbovePrompt", "plugin": "turn-band", "hook": "turn-band",
             "matcher": "{component=AbovePrompt}"}],
  "keys": [{"hook": "vim-keys", "keys": ["ctrl+x c"], "matcher": "{key=ctrl+x c}"}],
  "prompt_events": ["prompt.change"],
  "statuses": [{"plugin": "probe", "text": "probe status line"}],
  "panes": [{"plugin": "tool-calls", "id": "tool-calls", "title": "Tool calls",
             "asked": true, "is_placed": true, "is_shown": true, "is_focused": false}],
  "placed": [{"plugin": "build", "id": "build", "request_id": "build:build"}],
  "bar": [{"plugin": "ci", "text": "3 checks failed", "place": "bar", "key": "checks",
           "priority": "medium", "timeout_ms": 4000}],
  "theme": null
}
```

- `mods.list` runs on the read lane: it may run beside a later request
  of the same connection, such as the `turn.submit` that loads the
  session's mods and runs `session.start`, so its answer can be older
  than live `mods.changed`, `mods.status`, `mods.pane` or `mods.toast`
  events the client received while it was on its way. The answer
  replaces the client's statuses, panes and bar lines, so a client
  drops such an answer and asks again (the TUI's `modsList`).
- The mods' events are ephemeral: a subscription does not replay them.
  `session.attach {load_mods}` loads the mods and runs `session.start`
  (which may open a pane) in the background, before the client's
  `events.subscribe` in most cases, so a client reads `mods.list` once
  its subscription is live (and again after a lost one comes back),
  never from an answer read before it, such as a `session.open` read.
- When the organization's guard is seated (managed settings, a managed
  MCP server file, or `allowManagedModsOnly`), `mods` starts with
  `{"name": "cc-plugin-sec-default", "tier": "prepend", "provenance":
  "cc-plugin-sec-default@builtin", "state": "loaded", "events": []}`. It
  is native: it has no root and cannot be reloaded or switched off. A
  client lists it as locked and leaves it out of its count of active
  mods. Its options are read from managed
  `pluginConfigs["cc-plugin-sec-default@builtin"].options`:
  `allowManagedModsOnly` (no mod of the user's loads) and
  `allowModsToOverrideDenyRules` (a user mod's `allow` stands over a
  deny or ask from rules and hooks).
- A plugin whose hooks module is not running (it did not load, or the
  guard left it out) is listed after the loaded mods as `{"name": "gp",
  "tier": "user", "provenance": "gp@inline", "state": "failed",
  "errors": ["hooks module left out by cc-plugin-sec-default"],
  "events": []}`, until it loads or is unloaded. A loaded mod has `note`
  when the guard passes over some of its hooks: `Its hooks on <events>
  do not run here: …`.
- `extensions.reload` also re-reads the session's installed plugins for
  the open mod host: the mod of a plugin switched off or uninstalled is
  unloaded, one switched on or installed is loaded, and `mods.changed`
  follows.
- `loaded` is false when the session has no mod host (mods are off, or
  the session was made before they were wired); every list is then
  empty.
- `sites` lists each `ui.render` hook: the component it names (`*` when
  its matcher names none, or names it by a pattern), and whose
  instances it hears (`plugin`: the hook's own plugin unless the
  matcher names another, `*` for every plugin's). A client asks
  `mods.render` only for a site some entry covers; any other site it
  draws alone, with no round trip.
- `keys` lists each `ui.key` hook and the keys its matcher names (`*`:
  any). A client raises `mods.ui_event` `key` only for those, and waits
  at most 50 ms for the answer (Claude Code's bound); past that the key
  goes on.
- `prompt_events` lists which of `prompt.edit`, `prompt.change` and
  `prompt.autocomplete` are hooked.
- A `panes` entry (also the `pane` of `mods.pane`) is `{plugin, id,
  title?, focus?, close_on_escape?, hold_toasts?, background_color?,
  rows?, columns?, placement?, asked?, is_placed, is_shown,
  is_focused}`: what the mod asked for when it opened the pane, then
  what the drawing client seated. A `mods` entry may also carry
  `version`, and a `keys` entry `plugin`.

### `mods.reload`

Params `{session_id, name?}`. Reloads the named mod from its files, or
every mod. A copy that does not load leaves the previous one loaded and
draws the row (`reload failed, the previous version stays loaded: …`).
Result: as `mods.list`.

### `mods.render`

Params:

```json
{"session_id": "ses_…", "component": "Pane", "surface": "terminal",
 "request_id": "tool-calls", "plugin": "tool-calls",
 "props": {"title": "Tool calls", "isFocused": false, "bodyColumns": 49,
           "placement": "dock", "scroll": {"offset": 0, "bodyRows": 34}, "view": {}},
 "viewport": {"columns": 120, "rows": 40, "isFullscreen": true},
 "fresh": false}
```

Runs the `ui.render` chain with `e = {surface, component, requestId,
plugin?, props, viewport?}`. `surface` defaults to `terminal`. Result:
`{engine: true, version}` (draw your own: nothing drew, or every hook
handed the engine's node back unchanged) or `{tree, refs?, version,
cached?}`.

- Engine sites (`ToolUse`, `Spinner`, `PromptHint`, …): `next(e)`
  answers `{type: "engine", ref}`.
- A plugin's own sites (`Pane`, `AbovePrompt`, `Placed`, `BesidePrompt`,
  `Underlay`, a plugin component) carry `plugin`. With no hook drawing,
  `AbovePrompt` and `Placed` draw nothing (`{engine: true}`), a pane an
  empty body.
- Answers are cached per (component, plugin, request id, props,
  viewport) and dropped by `mods.invalidate`: a `$.state` value the
  drawing read changed, `$.ui.invalidate("ui.render")`, a reload, or a
  mod loading or unloading. `fresh: true` skips the cache.
- A hook drawing past its 30 s of `$` calls is skipped.

### `mods.ui_event`

Params `{session_id, kind, surface?, plugin?, component, request_id?, …}`.

| kind | event | more params | e |
|---|---|---|---|
| `press` | `ui.press` | `plugin`, `element` (the key), `link?` | `{plugin, element, component, requestId, surface, link?}` |
| `input` | `ui.input` | `plugin`, `element`, `input_kind` (`change`, `submit`), `value` | `{plugin, element, component, requestId, surface, kind, value}` |
| `select` | `ui.select` | `plugin`, `element`, `value` | `{plugin, element, component, requestId, surface, value}` |
| `focus` | `ui.focus` | `plugin?`, `element?`, `origin` (`person`, `plugin`, `autoFocus`) | `{component, requestId, plugin?, element?, origin}` |
| `scroll` | `ui.scroll` | `offset`, `by`, `body_rows`, `content_rows`, `origin`, `pointer?` | `{component, requestId, offset, by, bodyRows, contentRows, origin, pointer?}` |
| `key` | `ui.key` | `key`, `plugin?`, `action?`, `event?` (more `ClientKeyEvent` fields) | `{key, …, component, requestId, plugin?, action?}` |
| `message` | `ui.message` | `element`, `event: {module, data}` | `{surface, component, requestId, element, module, data}` |
| `fault` | `ui.fault` | `element`, `event: {module, phase, reason}` | `{surface, component, requestId, element, module, phase, reason}` |
| `tip` | `ui.tip` | `event: {candidates}` | `{candidates}`; result `{id, text?, label?}` or `null` (the engine's own pick: the first candidate) |
| `offer` | `ui.offer` | `event: {kind, place, id}` | `{kind, place, id}`; result `{isShown}` (`true` when no hook declined; a hook that fails passes the offer). A client raises it before an offer toast (`place: "toast"`) and, as Claude Code 2.1.348 does, before it asks for a prompt suggestion (`{kind: "hint", place: "prompt", id: "prompt-suggestion"}`), only when a loaded mod's `events` (`mods.list`) name `ui.offer`; `isShown: false` declines it |
| `close` | `ui.close` | `request_id` (the pane id) | `{id, origin: "person"}`: the person closed the pane (its `✕`, `ctrl+x x`, Esc with `closeOnEscape`); a hook answering without `next` keeps it |
| `pane` | none | `request_id`, `is_placed?`, `is_shown?`, `is_focused?` | what the client seated; `$.ui.panes()` and `mods.list` report it, and `mods.pane` `op: "state"` tells the other clients |

Beneath the hooks, the element's own handler runs (`onPress`,
`onInput` for `change`, `onSubmit` for `submit`, `onSelect`,
`onLinkPress`) in the mod that drew it, with `e`. Result:
`{result, deny?, taken?, action?}`:

- `press`, `input`, `select`: `result` is what the chain settled on
  (`{element}`, `{element, value}`). An element that is not drawn (a
  drawing the client has not asked for since a redraw) is `-32602`.
- `focus`, `scroll`: `deny` when a hook refused; the ring or window then
  stays.
- `key`: `taken: true` when a hook answered without `next` (the key is
  the mod's; do not handle it), `action` when a hook rewrote `e.action`.

### `mods.prompt_event`

Params `{session_id, kind, event}`; `kind` is `edit`, `change` or
`autocomplete`, `event` the event's `e` (`PromptEditInput`,
`PromptChangeInput`, `PromptAutocompleteInput`). Result `{result}`:
the chain's result, or the engine's own (`{decorations: []}`,
`{text}`, `{suggestions: []}`) when nothing answered.

### `mods.reply`

Params `{session_id, call_id, value? | error?}`: a controller's answer to
`mods.client_call`. An unknown or answered `call_id` is `-32602`.

### `mods.hot_reload_answer`

Params `{session_id, question_id, answer}`; `answer` is `on` ("Turn them
on") or `not_now` ("Not now", also Esc). The first answer wins; the
daemon then sends `mods.hot_reload_answered` and the durable row
`∷ Mods: Turn on the mods Claude writes in this session? → Turn them on`
(or `→ Not now`). A later answer is `-32602`.

### `mods.test`

Params `{path}` (a plugin folder, absolute). Runs its `*.test.ts(x)`
files through the daemon's host, as `sxh plugin test` does. Result
`{exit_code, output}`; `output` is the bun-format report.

## Events

| Event | Durable | Payload |
|---|---|---|
| `mods.changed` | no | as `mods.list` |
| `mods.invalidate` | no | `{session_id, plugin?, component?, request_id?}`: ask again for the drawings it covers (none named: all) |
| `mods.notice` | yes | `{session_id, plugin, text}`: a dim `∷ <plugin>: <text>` row (load, reload, failure, hook skipped, runaway, a `$.theme`/`$.ui` refusal the person must see) |
| `mods.log` | yes | `{session_id, plugin, text}`: `$.ui.log` (dim row; the model never reads it) |
| `mods.toast` | no | `{session_id, plugin, text?, remove?, place?, key?, priority?, timeout_ms}` |
| `mods.status` | no | `{session_id, plugin, text?, remove?}`: the plugin's `⚠ <plugin>: text` row; `remove` clears it |
| `mods.pane` | no | `{session_id, op: "open" \| "close" \| "state", pane}` |
| `mods.placed` | yes | `{session_id, plugin, id, request_id}` |
| `mods.client_call` | no | `{session_id, call_id, plugin, kind, args}` |
| `mods.client_module` | no | `{session_id, plugin, module, code_digest, code}` |
| `mods.hot_reload_question` | yes | `{session_id, question_id, dir?, in_turn?}` |
| `mods.hot_reload_answered` | yes | `{session_id, question_id, answer}` |

### Rows

`mods.notice` and `mods.log` are transcript rows: `∷` in colour 246, a
space, then `<plugin>: <text>` in italic 246; continuation lines
indented two spaces. The host words them as Claude Code does (the table
in [../mods/interfaces.md](../mods/interfaces.md) §6). The terminal
draws a `$.ui.log` text's first 2,000 characters.

### Toasts and status rows

- `mods.toast` with no `place`: a rounded dim box at the top right of
  the transcript, the plugin's name (246) over the text, for
  `timeout_ms` (default 4000). In the classic renderer one
  right-aligned line `<plugin>: <text>`.
- `place: "bar"`: one right-aligned 246 line on the row above the
  prompt, no name; `key` (1 to 64 of letters, digits, `_`, `-`)
  replaces that key's line; `remove` takes it down; `priority` `low`
  or `medium` (default) is its rank.
- `mods.status`: one row per plugin under the prompt, colour 220,
  `⚠ <plugin>: <text>`, in load order; a row past the width ends in
  `…`. It stays across `/clear` and goes when the mod unloads.

### Panes

`mods.pane` `open` declares a pane; the client seats it (docked beside
the transcript from 110 columns, inline above the prompt below that)
and asks `mods.render` `{component: "Pane", plugin, request_id: id}`
for its body. An unasked pane (`asked` false) seats from 144 columns,
from 110 once the person has asked for one of that plugin's panes. The
drawing client reports what it seated (`mods.ui_event` kind `pane`);
`$.ui.panes()` answers from the daemon's record, and `mods.pane` `state`
tells the clients. A `state` event updates a pane the client holds and
never opens one: a report and the person's close run concurrently (the
TUI reports the focus that ctrl+x x moves while the close is in
flight), and the daemon publishes each pane change with its event in
order, so `state` never follows the `close` of its pane.

### Client modules

A `Client` element (`module: "./client/x.tsx"`) runs on the drawing
side with no `$`. The daemon bundles the module (TypeScript stripped,
imports inlined) and sends it once per content digest as
`mods.client_module {plugin, module, code_digest, code}`; the element in
the tree carries `"code_digest"`, or `"fault"` (the build's reason) when
it does not build. `mods.render` with `fresh: true` sends the modules
again (a client that attached later).

### Order of display calls

`$.ui.toast`, `$.ui.status` and `$.ui.log` take effect in the order the
mod made them, though each runs its own op event.

### Client calls

`mods.client_call` asks the first attached controller to act for a
`$` call that needs a client: `prompt.fill`, `prompt.read`,
`prompt.paint`, `prompt.suggest`, `session.load` (`/clear` for `{messages: []}`, `/resume` for `{id}`; `{skip}` under a turn or a dialog; from rows, once no turn runs: `{branch, from}` switches to the fork the daemon made, `{session_id, rewind_item, position}` runs `session.rewind {to_item_id, mode: "conversation"}`), `ui.copy`, `ui.selection`,
`ui.scroll`, `ui.focus`, `ui.view`, `ui.notify`, `ui.blit`. The client
answers with `mods.reply` within 10 s; with no controller attached, or
no answer, the call gets its documented "no surface" answer
(`{isCopied: false, reason: "no-surface"}`, `{deny: "no surface draws
this session"}`, …).

## The hot-reload question

When a dev-mods folder first gets a mod and the permission mode asks
(Claude Code's manual mode), the daemon sends
`mods.hot_reload_question` and holds the load. A client draws, in the
prompt's place:

```
  Ask · Mods
  │ Turn on the mods Claude writes in this session?
  │ They'll load now, and they'll reload whenever they change.
  ❯ 1. How does this work?
    2. Turn them on
    3. Not now
       New and changed mods load without asking the next time this session starts.
  ↑/↓ to navigate · Enter to select · Esc to cancel
```

(`in_turn`: "They'll load when this turn ends.") and answers with
`mods.hot_reload_answer`. "How does this work?" is the client's own
page and sends nothing.

## Area 2: tools, commands, config and classic hooks

Most of area 2 needs no protocol: a session's hooks modules hear the
engine where it acts (`tool.call`, `tool.check`, `tool.run`, `tool.list`,
`tool.describe`, `tool.offer`, `tool.judge`, `skill.prompt`, `vcs.isolate`,
`vcs.release`, `classic.*`), and what they change reaches clients through
the events clients already read. Three places need the client.

### Typed commands (`mods_command_run`)

`command.run` fires for every slash command the person types.

- `commands.list` answers `command_run_hooked: true` when a hooks module
  of the session hooks `command.run`.
- A command a mod registered (`$.command.register`) is listed by
  `commands.list` (`source: "plugin:<mod>"`, `plugin`), after
  `command.describe`. `commands.render` of it runs the mod's hook and
  answers `{ mod: true, output }`; the output row, `"<plugin>: <text>"`,
  is already recorded as a local command of the session. The client
  submits nothing.
- A custom command or skill: `commands.render` raises `command.run`
  first. When a hook answers in its place, the answer is
  `{ mod: true, output }` as above; otherwise the render is as before,
  with the arguments as the hooks passed them on.
- A built-in command the client runs itself: while `command_run_hooked`,
  the client first calls `commands.render { session_id, name, arguments,
  builtin: true }`. `{ builtin: true, arguments }` says to run it with
  those arguments; `{ mod: true, output }` says a hook answered in its
  place (row recorded).

### `/config` rows (`mods_config`)

The `/config` rows are the client's. It sends them so `config.describe`,
`config.set`, `$.config.list` and `$.config.set` can see them.

- `config.rows { session_id, rows: [ConfigRow] }` →
  `{ rows: [{ key, label, description?, hidden? }], set_hooked? }`.
  A row is `{ key, label, description?, kind: "boolean" | "choice" |
  "text" | "number", options?, value, is_locked?, scope?, setting? }`;
  `scope` (`user` or `local`) and `setting` name the settings key the
  daemon writes for a plugin's `$.config.set` (absent: the client writes
  the row, and a plugin's set is refused). The answer is the rows after
  `config.describe`: a hidden row is left out of the menu, a relabelled
  one shows the new label. The client sends the rows when the session
  starts and when the menu opens.
- `config.check { session_id, key, value }` → `{ value }` or
  `{ deny }`: `config.set` for a change made in the menu, called while
  `set_hooked`. The client writes the value answered, or shows the
  refusal and writes nothing.

### Calls the client runs (`mods.client_call`)

Two more `mods.client_call` kinds ask the attached controller to act for
a plugin, answered with `mods.reply` like the others:

- `command.run`, args `{ command, args }`: a plugin's `$.command.run` of
  a built-in command. The client runs it as if typed and answers `{}`
  (or `error`: no such command, or not available). With no controller
  attached the call is refused: "/<name> is a built-in the terminal
  runs, and no terminal is attached".
- `config.set`, args `{ key, value }`: a plugin's `$.config.set` of a
  row the client writes (one without `scope`/`setting`). The client sets
  the row as if the person changed it in `/config` and answers
  `{ value }`, or `{ deny }` (a locked row, a value the row does not
  take). With no controller attached the set is refused.

### sxh's git views

`workspace.git_diff` raises `vcs.detect` then `vcs.diff`, and
`workspace.git_status` raises `vcs.status`, when a hooks module hooks
them: the diff dock, `/diff` and the status read go through the mods as
Claude Code's built-in Diff goes through `$.vcs`. The result shapes are
unchanged; a hook's `VcsDiffResult` or `VcsStatusResult` replaces Git's
files, patch or changes (`{ unknown }` reads as not a repository).

### Mod tools in `mcp.list`

The tools a mod registers are served as an in-process MCP server named
after the mod: `mcp.list` lists it with `scope: "plugin"`,
`transport: "sdk"`, `status: "connected"` and its tools
(`tool_name: "mcp__<mod>__<tool>"`), and `/plugin` shows it as
"<mod> MCP".

## Session wiring and built-in plugins (area 3)

Area 3 adds no protocol method or event of its own; what it does shows
through the methods and events above and the session's own ones.

- A root session's mods load on its first prompt; `session.start` runs
  before that prompt enters. A `prompt.submit` rewrite is what the
  transcript's `user_message` item and the model request carry; a drop
  rejects `turn.submit` with a conflict whose message is
  `Prompt dropped by a hook: <reason>`. Context blocks a hook attached
  reach the model beside the prompt, not the transcript.
- A `turn.complete` text other than the answer is a durable `system`
  item (`subtype: "mod_turn_note"`, `by` when the hook gave one).
- The dev-mods question is `mods.hot_reload_question` (above). Mods
  turned on start a turn whose input is a task notification (turn
  metadata `trigger: "mods_hot_reload"`).
- Built-in plugins: the `cc-plugin-<x>@builtin` ids switch with
  `plugin.enable` / `plugin.disable` (`name` = the id or the bare
  name), which write `enabledPlugins`. The list with groups,
  descriptions and switches is `Services.ModsBuiltins`
  ([../mods/interfaces.md §9.1](../mods/interfaces.md)), meant for
  `mods.list` as `builtins` (feature `mods_builtins`).
- `/clear`: `session.create {cleared_from: <old id>}` moves the old
  root's mods to the new session as Claude Code keeps them loaded: they
  hear `session.end` (`reason: "clear"`, the old `sessionId`), `$.state`
  is reset, no `session.start` follows, and `$.session.id` is the new
  id. `plugin_dirs` and `plugin_dirs_no_mcp` carry over.
- A `-p` run's mod load failure is a `system` item with
  `subtype: "mod_notice"` and `stderr: true`.
- Loading: `session.attach {load_mods: true}` (feature
  `session_attach_load_mods`; any role but observer), which the terminal
  that runs the session sends, loads the session's mods in the
  background, as Claude Code loads them at startup;
  `session.start` still runs before the first prompt, which waits for the
  load. `session.detach {reason}` ends them (see docs/protocol.md).
- `prompt.mention`, `prompt.attachment` (each engine notice, by Claude
  Code's attachment type; `text: null` leaves it out) and `agent.offer`
  (the agent listing and dispatch) are raised.
- plugin-authoring's `mcp__plugin-authoring__scan_secrets` is offered from
  the turn after the plugin-authoring skill loads, and asks with the
  dialog `Secret scan` before it reads a folder.

## The organization's question (`forceHotReloadPrompt`)

With `forceHotReloadPrompt` in the managed
`pluginConfigs["cc-plugin-sec-default@builtin"].options` (on for any value
but `false`), a mod Claude writes loads only after a person agreed, in any
permission mode. The session asks once, in a question dialog headed
`Organization`: `Your organization asks you to confirm before mods Claude
writes turn on. Turn them on in this session?`, with `Turn them on` and
`Not now`. `Turn them on` is kept with the session; `Not now` holds while
the session runs; no answer, or nobody to ask (`-p`), refuses this load and
asks again at the next one.
