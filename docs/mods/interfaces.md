# Mods in sxh: the interfaces areas 2 to 5 build on

Status: published by area 1 (branch `worktree-agent-mods1`), 2026-12-10.
The code is the authority: `internal/mods/host/api.go` (types),
`events.go` (event registry), `nouns.go` (noun registry), `chain.go`
(the dispatch rules), `core_nouns.go` (the nouns area 1 implements,
as worked examples). Read [sxh-plan.md](sxh-plan.md) §5 for who owns
what.

## 1. Packages

| Package | What | Imports daemon packages |
|---|---|---|
| `internal/jsrt` | goja event loop (`Loop`: `Post`, `Guard`, `Await`, `Run`), own-time clock (`Budget`), error text (`ErrorText`, `ErrorLine`), JSON bridge (`Export`, `ExportWith`, `Import`, `FromJSON`, `ToJSON`, `Clone`), web globals (`Install`: AbortController, TextEncoder/Decoder, URL, URLSearchParams, crypto, structuredClone, atob/btoa; optional `console`; eval and `Function` blocked) | no (the TUI may use it for `Client` modules) |
| `internal/modjs` | esbuild: `Build` bundles a hooks module (TS/TSX/JSX, classic JSX on `h`/`Fragment`, `claude-code` and `claude-code/testing` served by the host, async generators lowered, inline source maps); `Scan`/`ScanBundle` the static scan | no |
| `internal/mods/host` | the mod host: `Host` per root session, `Mod` per hooks module, the chain, `$`, nouns `plugin`, `state`, `store`, `clock` | it is daemon-side: `pkg/client` boundary test forbids it in clients |
| `internal/mods/testkit` | `sxh plugin test` and the `claude-code/testing` kit | (runs inside `sxh-daemon plugin test`) |
| `internal/plugins` (`modules.go`, `validate_modules.go`) | discovery of hooks modules in every plugin source, `ModSpec`s, the validate report lines | |

## 2. Plain data: `host.Value`

Everything that crosses between Go and a mod, or between two mods, is
plain data in jsrt's exported form:

| JavaScript | Go |
|---|---|
| `null` | `nil` |
| `undefined` | `jsrt.Undefined{}` |
| boolean, number, string | `bool`, `float64`, `string` |
| array | `[]any` |
| object | `*jsrt.Object` (`Keys` in order, `Values`); `jsrt.NewObject(k, v, ...)`, `.Get`, `.Set`, `.Delete`, `.Clone`; `jsrt.Field(v, k)`, `jsrt.StringField(v, k)` read either form |
| RegExp (in matchers only) | `*jsrt.RegExp` |
| a function argument of a `$` call | `*host.FuncRef` (`Invoke(ctx, args...)`, `Release()`) |

Inputs you hand the host may also be `map[string]any`, structs or
`json.RawMessage`; they are normalized through JSON. A mod always gets a
deep-frozen copy. `jsrt.ToJSON(v)` marshals in key order.

## 3. Raising an event: `host.Dispatcher`

```go
type Dispatcher interface {
    Dispatch(ctx context.Context, ev Event) (Value, error)
    DispatchStream(ctx context.Context, ev Event) (Stream, error)
    Hooked(event string) bool
}

type Event struct {
    Name        string                                         // "tool.call"
    Input       Value                                          // e
    Origin      Origin                                         // zero: engine/core
    Core        func(ctx context.Context, e Value) (Value, error)   // the engine's behaviour
    CoreStream  func(ctx context.Context, e Value) (Stream, error)  // for streaming events
    AgentID     string
    OnStateRead func(ref StateRef)                             // ui.render subscriptions
}
```

`*host.Host` implements `Dispatcher`. The daemon holds one per root
session (subagent sessions raise into the root's host, with `agentId` in
`e`). At each place an engine event happens, the owner of that place
wraps the existing behaviour as `Core` and calls `Dispatch`:

```go
if mh != nil && mh.Hooked("tool.call") {
    r, err := mh.Dispatch(ctx, host.Event{Name: "tool.call", Input: e,
        Core: func(ctx context.Context, e host.Value) (host.Value, error) {
            return runPermissionAndTool(ctx, e) // what sxh did before mods
        }})
    ...
}
```

- `Core` receives `e` as the hooks above passed it (rewritten fields
  included; pinned fields put back). It may be called several times
  (a hook that retries calls `next` twice) or never (a hook answered).
- `Hooked` is cheap; skip building `e` when it is false.
- A nil `Core` answers the spec's `Default`, else `e` itself for engine
  events, else `ErrNoImplementation` for op events.
- `Dispatch` returns an error only for `Core`'s own error or a cancelled
  context: hook failures never escape (they are skipped, as in Claude
  Code).
- Streaming events (`turn.step`, `process.spawn`, a noun's `async *`
  method) use `DispatchStream`; `Stream.Next` returns chunks, then the
  result with `done == true`. `host.ChanStream` and `host.DoneStream`
  adapt Go producers.

## 4. Describing an event: `host.EventSpec`

Every engine, op and classic event of 2.1.339 is registered with
defaults at init (`events.go`: budgets, `ByNameOnly` for `tool.run` and
`ui.key`, `Telemetry`, `DefaultPlugin` for `ui.press/input/select/focus/
render`, `Streaming` for `turn.step`/`process.spawn`, `CallCap` for
`ui.render`/`tool.list`/`plugin.register`, `WallClock` for
`session.end`). The area that owns an event refines it, in an `init` of
its own file:

```go
func init() {
    host.RegisterEvent(host.EventSpec{
        Name:     "tool.call",
        Budget:   host.ToolBudget,
        Pinned:   []string{"tool_use_id", "agentId"},
        Validate: validateToolCallResult, // error text = the reason in
                                          // "returned the wrong shape (<reason>)"
    })
}
```

`RegisterEvent` replaces the whole spec; copy the defaults you keep
(`host.Spec(name)` returns the current one). Op events keep the
`{ value } | { deny }` check unless you set your own.

## 5. Adding to `$`: `host.Noun`

```go
type Noun interface {
    Name() string     // "fs"
    Methods() []Method
}

type Method struct {
    Name    string
    Kind    MethodKind // Async (default: returns a Promise), Sync, StreamMethod, Property
    Event   string     // op event raised through the other mods' hooks; host.EventSame = "<noun>.<name>"; "" none
    Input   func(c *Call) (Value, error) // e from the arguments; nil: the first argument, or {}
    Call    func(c *Call) (Value, error) // core: the value the promise resolves to
    Stream  func(c *Call) (Stream, error)
    OwnTime bool   // the wait counts toward the caller's hook budget ($.clock.sleep)
    Wrap    string // JS `(call, $, plugin) => member`: adapt callbacks, add sync sugar
}

func init() { host.RegisterNoun(host.NounFunc{N: "fs", M: []host.Method{...}}) }
```

A call `$.fs.read(path, opts)` from a mod:
1. `Input` builds `e` (the op event's argument, shaped as `OpEventOf` in
   the `d.ts` says).
2. The op event `fs.read` runs through every other mod's hooks (not the
   calling hook itself; a person's hooks do not hear an organization
   mod's calls), with `next.origin` = the calling plugin.
3. Core is your `Call`, with `c.Input` = `e` as the hooks left it. Return
   the value; return `&host.Refusal{Reason}` to deny (the promise rejects
   with `<plugin>: $.fs.read: <reason>`); any other error rejects with
   `<plugin>: $.fs.read: <message>`.
4. A hook's `{ value }` answers in your place; `{ deny }` rejects.

`Call` carries `Ctx` (ends with the mod), `Mod` (`Name`, `Root`, `Tier`,
`Provenance`, `ID`), `Args` (plain data; functions are `*FuncRef`),
`Origin`, `Dispatch` (the event and `agentId`/`tool_use_id` of the hook
that made the call), `Session` (`ID`, `Cwd`, `Surface`,
`IsInteractive`, `ConfigDir`), and `Host()` for host state.

While a `$` call is in flight the calling hook's budget stands still
(unless `OwnTime`); on `ui.render` and `tool.list` the calls count
toward the 30 s `CallCap`.

`Sync` members run on the mod's loop and must not block (use them for
`$.ui.resolve`-like pure work). `Property` members are computed once
when `$` is built (`$.plugin.name`).

`host.RegisterPrelude(host.Prelude{Name, Source})` runs JavaScript in
every mod's environment before its module (`(host) => { ... }`, where
`host.call(event, e)` returns a promise of an op dispatch's value):
area 4 builds the element constructors behind `$.ui.resolve` there.
The host already defines `h` and `Fragment` (plain-data elements:
`{ type, props, children? }`; a function tag is called with
`props.children`), and the `claude-code` helpers `atom`, `derive`,
`memberOf`, `read`, `update`.

## 6. The host

```go
h := host.New(host.Config{Session: host.SessionInfo{...}, Sink: sink, Headless: isPrint,
    OnStateSet: invalidate, OnChange: publishModsChanged})
fails := h.Load(ctx, specs)     // []host.ModSpec from host.Collect(...), below
h.Start(ctx)                    // session.start for every mod; later loads get theirs
h.Reload(ctx, spec)             // a copy that fails leaves the previous one loaded
h.Unload(ctx, name)             // session.end {reason:"unload"} to that mod, then gone
h.End(ctx, reason)              // session.end, 1.5 s wall clock for the whole chain
h.SetEngineState("mode", v)     // read-only { plugin: "engine", key }
h.TranscriptState() / RestoreState(entries) / ResetState()
h.Mods()                        // loaded mods; m.Info(), m.EventsHooked()
```

Wiring a root session (area 3's session seam):

```go
specs, problems := host.Collect(host.Sources{
    Builtin: builtins, Installed: enabledPlugins, PluginDirs: append(flagDirs, plugins.EnvPluginDirs(userEnv)...),
    SkillsDirs: skillsPlugins, ConfigDir: cfgDir, SessionID: id, Interactive: !printMode,
    Prepend: managed.PrependPlugins, Append: managed.AppendPlugins,
    Options: settings.PluginConfigs, Safe: bare || safeMode,
})
h, fails := host.Sessions.Open(ctx, id, host.Config{...}, specs) // one host per root session
w, _ := h.Watch(hotSpecs, map[string]func() []host.ModSpec{devModsDir: rediscover}) // hot reload
w.Hold() at turn start, w.Flush() at turn end            // reloads wait for the turn
h.Start(ctx)                                             // session.start
h.ResetState()                                           // /clear
host.Sessions.Close(ctx, id, "exit")                     // session.end, then gone
```

A later source replaces an earlier plugin of the same name (a
`--plugin-dir` copy replaces the installed one; the dev-mods copy wins
over both). `Collect` reports a module whose `userConfig` values do not
fit (`options do not fit plugin.json userConfig: …`) as a problem and
leaves it out.

`sxh plugin test` builds `$` from `host.TestNouns()`: every method of
every registered noun with its `Call` removed, so a test's stubs answer
it; the `Input`, `Event` and `Wrap` of your methods still apply there.
Keep argument shaping in `Input`, not in `Call`.

`host.Sink` receives the lines Claude Code shows: `Notice(plugin, text)`
for the dim `∷ <plugin>: <text>` transcript rows (drawn only for mods
whose `ModSpec.HotReload` is set: `--plugin-dir` interactive and
dev-mods; for others the line goes to `Debug` only), `Debug(text)` for
the debug log (`[plugin] console.log: …`, `hook failed: …`, `hooks
module <id> loaded (worker, environment N, tier T); events: …`), and
`Stderr(text)` for a `-p` run's one-time load failure.

Rows the host words (verbatim from the live captures):

| Situation | `--plugin-dir` | dev-mods |
|---|---|---|
| hook failed | `<event> hook skipped: threw Error: …` (once per event and kind until reload) | same |
| reload ok | `reloaded (3 hooks: session.start, tool.run, command.run)` | `This mod reloaded after a change to its files.` |
| reload failed | `reload failed, the previous version stays loaded: <reason>` | `This mod's change didn't load, so the earlier version is still running: <reason>.` (`register threw.` for a throwing register) |
| first load failed | `hooks module did not load: <reason>` | same |
| full reload dropped it | `hooks module did not load: <reason>; the version loaded before is unloaded` | `This mod didn't load, and the earlier version is no longer running: <reason>.` |
| new folder | `loaded (new in w2/)` | `This mod is now loaded.` |
| runaway | `<name> was unloaded: it crashed the hooks worker` | same |

## 7. Chain rules the host enforces

- Tiers `prepend`, `user`, `append`, `builtin`, then core; within a tier
  mods in load order, within a mod in `on` order.
- Matchers: literal, array of alternatives, RegExp (ECMAScript), nested
  object, an array field matched when some element matches; `plugin:
  '*'`; depth 8. `DefaultPlugin` events need `plugin` in the matcher to
  hear another plugin's (a glob with no matcher hears all).
- Globs: `*`, `<prefix>.*`, `!` once; never `tool.run`/`ui.key`; `*`
  never telemetry.
- Failure: throw, timeout or wrong shape before `next` → skipped, the
  rest runs with the same `e`; after `next` resolved → that result
  stands; `.catch` answers in its place (15 s grace; its `next` replays
  an answered result); a failing `.catch` → as if none.
- Budgets: 40 s own time (20 min at tool events), paused during `next`
  and `$` calls; a job that never yields is interrupted by the watchdog
  (45 s, or 3 × `CLAUDE_CODE_HOOK_HEARTBEAT_INTERVAL_MS`) and the mod is
  unloaded.
- `next` members: `to(e, tier)`, `signal`, `is(pattern, e)`, `event`,
  `origin`, `trace`, `budget`, `called`, and `error` in `.catch`.

## 8. Protocol (coordinated with area 4)

Area 1 adds no protocol method of its own. The host's outputs map onto
area 4's events: `Sink.Notice` → `mods.notice`, `Config.OnChange` →
`mods.changed`, `Config.OnStateSet` → `mods.invalidate`. Capability
strings (`mods`, `mods_render`, `mods_client`) are advertised by area 4
in `runtime.capabilities` when its routes land.

### 8.1 Area 4's protocol (published 2026-12-10)

The methods, events and drawings are in
[../protocol/mods.md](../protocol/mods.md); the SDK types in
`pkg/client/mods.go`. The daemon side is `internal/mods/render`:

```go
ui := render.NewSession(sessionID, app.Events(), debugf, stderrf) // emitter: Durable + Ephemeral
h, fails := host.Sessions.Open(ctx, id, host.Config{
    Sink: ui.Sink(), OnStateSet: ui.OnStateSet, OnChange: ui.OnChange, ...}, specs)
ui.Bind(h)                      // the ui, theme and audio nouns find it from c.Host()
                                // (a change reported before Bind is told at Bind)
ui.Ask = func(ctx, e) (host.Value, error) { ... } // core of $.ui.ask's tool.call (area 2/3)
defer ui.Close()
```

**The hot-reload question** (area 3 asks, area 5 draws):

- `answer, err := ui.AskHotReload(ctx, dir, inTurn)` sends the durable
  event `mods.hot_reload_question {session_id, question_id, dir?,
  in_turn?}` and waits for the first `mods.hot_reload_answer
  {session_id, question_id, answer}`, `answer` = `on` or `not_now`
  (Esc is `not_now`). It then sends `mods.hot_reload_answered
  {session_id, question_id, answer}` and the durable row
  `∷ Mods: Turn on the mods Claude writes in this session? → Turn them on`
  (or `→ Not now`). `ctx` ending (session closed) answers `not_now`.
- The auto-mode row `∷ Mods: In this permission mode the mods Claude
  writes turn on without asking.` is `ui.Notice("Mods", text)`.

### 8.2 Area 4's changes to area 1's packages

- `host.EventSpec.ValidateWith func(e, result Value) error` (api.go,
  chain.go `validate`): a result check that sees the dispatch's `e`
  (ui.render needs the site to word "a tree Pane refuses: …").
- `internal/mods/host/exports_ui.go` (new): `Host.Hooks(event)
  []HookInfo` (each hook's plugin, pattern and matcher, for `mods.list`
  sites and keys), `FuncRef.Plugin()` (whose closure a drawn handler
  is), `RegisterTestHelper(name, fn)` (kit helpers served from Go).
- `testing.go` kit: `kit.helper(name, args)`; `testing.js`:
  `$.ui.mount` and its handle (`drawn`, `find`, `findAll`, `press`,
  `input`, `select`, `keepsBeneath`, `unmount`), and `$.ui.press`,
  `$.ui.input`, `$.ui.select`, served by `internal/mods/render`.
- `jsrt.ImportWith(vm, v, freeze, other)` and `Mod.importForeign`: a
  handler of another mod inside a tree `next(e)` answered is imported
  as a function that runs it in its own mod, and exported again as the
  same handle (so an outer hook wrapping an inner Button keeps it).
- `host.Method.InTests`: a method with no event of its own whose `Call`
  only raises events through the host keeps its `Call` under `sxh
  plugin test` (`$.ui.ask`, `$.ui.render`); `TestNouns` also keeps a
  `Sync` method with a `Wrap` and no event (`$.ui.resolve`).
- `host.Method.InOrder` (api.go; dollar.go `opCall`; mod.go
  `orderTail`): a mod's calls of `InOrder` methods run their op event
  and `Call` one after another in the order it made them, though not
  awaited (`$.ui.toast`, `$.ui.status`, `$.ui.log`: "in logging
  order"). It replaces the nouns' 250 ms ticket gate. Test:
  `TestInOrderCalls`.
- `host.Event.SkipPlugin` (api.go, chain.go `newDispatch`): skips every
  hook of one mod (ui.resolve: a plugin's own hooks do not resolve its
  own table).
- `host.Native` and `host.NativeTimeout` (api.go; mod.go
  `importNative`, `keepForeign`, `export`): a Go value a noun hands a
  mod that stands there as a JS value built in the mod's runtime, and
  exports back as itself; its `call` bridge runs `NativeCall`
  synchronously on the mod's loop. `$.ui.resolve`'s tables cross mods
  this way: the engine's constructors are built in each mod, and a
  `ui.resolve` hook's own constructor runs in its mod. `importForeign`
  also maps a mod's own handle back to its function.

### 8.3 Refusal texts

Taken from the 2.1.339 bundle where it has them (`render/elements.go`,
`render/surface.go`, `nouns/ui.go`): the Button checks (`Button "<key>"
hotkey must be one digit 0-9, …`, `plain is true or absent`, `role is
"dismiss" or absent`, `label holds a control character`), the missing
handler rows (`a Button without an onPress function; a render hook
draws one with <Button key label onPress>`, and Input, Select,
pressable Markdown), `<Tag> takes no children`, the `props must be`
rows of Code, Markdown, Link, Progress, Client, Raster, Image and
Select, `Code format is "source" or "diff"`, `Code startLine must be a
positive integer`, `Progress value and max must be numbers`, `Link href
longer than N characters as written`, `Select option "v" is listed
twice; values are unique`, `options are { value: string, label?:
string }`, `a drawing with a function where plain data goes; …`,
`ui.open: title is a string, when given`, `backdrop takes no image: …`,
the no-surface reason `no-surface: no surface is attached
($.session.surfaces() is empty)`, and the ui.resolve rows (`something
that is not a table of elements`, `an entry "X" that is not a
constructor`, `the element constructor did not build an element`,
`$.ui.resolve: <X> was withheld by a ui.resolve hook; it draws a
fragment`, `$.ui.resolve takes a ui.render argument (…)`).

sxh's own wording, where the bundle has no text or only pieces:

- **Pane reasons, from live captures** (live-captures §6, 2.1.339 and
  2.1.341 alike): too narrow `unasked below 144 columns (120 now): placed
  when the person opens it, or when the terminal is widened to 144
  columns`; for an id opened before `unasked below 110 columns (100 now,
  an id the person opened before): placed when the person opens it, or
  when the terminal is widened to 110 columns`; a pane another plugin
  holds, placed or waiting, `<plugin>: ui.open: pane "<id>" is held by
  <holder>: pick another id, or wait until <holder> closes it (host
  check)` (sxh words `$.ui.close` the same, with `ui.close:`). An open
  from a `prompt.submit` hook counts as asked. The record is
  `pluginPanes.asked`, a list of `{plugin, id}`, in `~/.sxh.json`.
- **sxh's own**: `ui.open: id is 1-64 of letters, digits, _ or -`; `ui.open:
  a focus pane opened from a hook holding a tool call, with no surface
  attached, has no one to answer it: ask with $.ui.ask there`; `a plugin
  holds at most 500 placed rows`; `theme.set takes { backdrop?,
  overrideColorScheme?, colors?, sound?, style? }`; `Text wrap "<w>" is
  not one of …`; `<Tag> props that are not an object`; `hover in a
  <site>, …: take it out`; `a child that is null or undefined is not an
  element`; `a tree nests deeper than <n>`; `Image <side> must be a whole
  number from 1 to <n>`; `Raster columns/rows must be a whole number from
  1 to <n>`; `Image alt must be a string` for an Image with no name.


### 8.4 Area 5 (the TUI) on the protocol (2026-12-10)

The TUI (`internal/tui/mods`, `internal/tui/app/mods_*.go`,
`internal/tui/daemonlink/mods.go`) speaks §8.1 as published, with these
uses and requests:

- **Built-in plugins.** /plugin's Built-in tab draws sxh's own catalog
  (live-captures §1.2 rows; Privacy left out) with area 3's ids
  (`cc-plugin-<x>@builtin`). Its on/off state is the client's
  `enabledPlugins` entry (on unless `false`); Space sends
  `plugin.disable` / `plugin.enable {name: <id>, scope: ""}`. It follows
  Claude Code 2.1.341 (capture 66): no part row under Plugin authoring
  (2.1.339's `└ plugin-authoring  MCP` was the mod's tool server), and
  lower-case key hints.
- **`mods.list`**: `builtins` is served (feature `mods_builtins`) and not read by the TUI (the settings answer); `bar`,
  `statuses`, `panes`, `placed` are read on attach.
- **Pane close by the person** (`ctrl+x x`, `✕`, Esc with
  `closeOnEscape`): the TUI sends `mods.ui_event` kind `close`
  (`request_id` the pane id) and keeps the pane while a hook keeps it
  (`deny`); seating is reported with kind `pane` (`is_placed`,
  `is_shown`, `is_focused`).
- **Panes**: the TUI keeps no `pluginPanes` record; it follows the
  daemon's `asked` and `is_placed` (the daemon keeps
  `pluginPanes.asked` in `~/.sxh.json`).
- **Hot-reload question**: the TUI writes no row of its own; the
  daemon's durable `mods.notice` row (`∷ Mods: … → Turn them on`)
  draws it. `mods.hot_reload_answered` closes the question on every
  client.

## 9. Area 3's session wiring (published 2026-12-10)

The daemon side lives in `internal/application/mods_*.go` (module
`mods`), with area 4's UI record injected through
`internal/mods/wire` (`application.RegisterModsUI`; the application
package cannot import `render`, which imports `protocol/dto`).

- One host per root session, opened on first use (the first prompt, the
  first turn, `Services.ModHost`). `session.start` runs before the first
  prompt is entered. A subagent's events go to its root's host with
  `agentId` = the child session's id (`Services.ModHost(ctx, childID)`
  returns the root's host and that id; put it in `e.agentId`).
- `session.end` runs when the session is archived (reason from
  `session.archive`: `clear`, `resume`, `logout`, `prompt_input_exit`,
  `other`) and with `other` when the daemon stops.
- `render.Session` gets the host's `Sink`, `OnStateSet`, `OnChange` and
  `Bind`; `Ask` runs the session's AskUserQuestion tool (the engine's
  question dialog); `ResetPlaced` runs on `session.rewound` and
  `session.compacted` (/clear makes a new session, so a new record).
- Watchers: `--plugin-dir` mods with `HotReload`, folders of plugins,
  and the dev-mods folder (`<config>/dev-mods/<session-id>`, recursive)
  are held while a turn runs in the session's tree and flushed when the
  last one ends.
- Dev-mods first write (`Services.ModsArmDevMods`, called when the
  plugin-authoring skill loads): auto and bypass modes turn mods on with
  `∷ Mods: In this permission mode the mods Claude writes turn on
  without asking.`; other modes ask through `ui.AskHotReload` (§8.1).
  `on` loads the folder (`∷ <name>: This mod is now loaded.`) and starts
  a turn whose input is a task notification (turn metadata `trigger:
  mods_hot_reload`); `not_now` keeps them off for the session
  (session metadata `mods_hot_reload`).
- `--bare`, `--safe-mode`, `extensions: off` and a disabled extensions
  config load built-ins only (`Sources.Safe`).
- Raising events from other areas: `h, agentID :=
  app.ModHost(ctx, sessionID)`; `nil` means mods are off for it. Check
  `h.Hooked(name)` before building `e`.

### 9.1 Built-in plugins (owner decision, 2026-12-10)

sxh's native features that Claude Code ships as built-in mods are
listed and switched as Claude Code's `cc-plugin-<x>@builtin` entries.
The catalog is `plugins.Builtins()` (`internal/plugins/builtins.go`),
in the order of `/plugin`'s Built-in tab; `Services.ModsBuiltins(ctx,
sessionID)` adds each one's switch:

```json
[{"id": "cc-plugin-example-prompts@builtin", "title": "Example prompts",
  "description": "The example in an empty prompt", "group": "Interface", "enabled": true},
 {"id": "cc-plugin-plugin-authoring@builtin", "title": "Plugin authoring",
  "description": "How to write and debug plugins", "group": "Skills and agents",
  "parts": [{"name": "plugin-authoring", "kind": "skill"}], "enabled": true}]
```

Groups in order: `Interface` (example prompts, spinner tips, spinner
verbs, tab title mark, terminal progress), `Commands` (diff, extras),
`What Claude sees` (AGENTS.md), `Skills and agents` (plugin authoring).
Privacy is left out.

- State: the `enabledPlugins` setting, key = the id, `false` turns one
  off (any scope; on when no entry). `plugin.enable` / `plugin.disable`
  and `sxh plugin enable|disable cc-plugin-<x>@builtin` (or the bare
  name) write it (user scope by default).
- Honoured: the daemon hides the plugin-authoring skill and stops
  loading AGENTS.md; the terminal drops spinner tips, uses plain verbs,
  drops the title's busy mark and the OSC 9;4 progress, and `/diff`
  says `/diff comes from Diff, which isn't running in this session.`
- For area 4: add `builtins` (this list) to `mods.list`; for area 5:
  draw the Built-in tab from it and switch with `plugin.enable` /
  `plugin.disable`. (Not done as of v0.1.120: `mods.list` has no
  `builtins` field and nothing calls `ModsBuiltins`; the TUI draws the
  tab from its own copy of the catalog,
  `internal/tui/dialogs/plugins/builtin.go`, and reads the switches from
  the settings, see §8.4.)

### 9.2 Area 3's change to area 1's host

- `Config.MemoryLimit` and `internal/mods/host/memguard.go`: every job
  a mod runs on its loop is watched (heap object bytes, read every 50 ms
  without stopping the world); growth past the limit (1 GiB by default,
  `<0` off) interrupts the job and unloads the mod with the watchdog's
  row `<name> was unloaded: it crashed the hooks worker` (mods stay in
  the daemon process, owner decision 2026-12-10).
