# Claude Code mods: specification from the code (2.1.339)

Status: research output, 2026-12-10. Source: the code side only. Two
other research tracks cover live tmux exploration and the online docs;
where this file says "confirm live", the tmux track should settle it.

Sources, all treated as data:

- `internal/bundledskills/skills/plugin-authoring/files/types/claude-code.d.ts`
  (31,893 lines, header `// Written by Claude Code 2.1.339.`), cited as
  `d.ts:<line>`.
- The skill's `prompt.md`, `files/reference.md`, `files/look.md` and
  `files/examples/*` (cited as `reference.md`, `look.md`, `examples/...`).
- `.cc-bundles/bundle-2.1.339.js` (strings extracted from the native
  binary), cited as `bundle@<byte offset>`. It holds strings and
  minified fragments, not readable module source, so it confirms names,
  messages and paths rather than control flow.

Companion files:

- [api-surface.md](api-surface.md): every `$` noun and method, every
  event, every render site and element, grouped into implementation
  areas, with sxh relevance.
- [sxh-plan.md](sxh-plan.md): where mods run in sxh, the JS engine
  choice, the protocol, the phasing and the work split.

Terminology used in Claude Code's own text: a **mod** is a plugin whose
behaviour lives in a **hooks module** of **function hooks** (as opposed to
the classic command hooks of `settings.json`). The internal source path is
`src/plugins/functionHooks/` (`bundle@68401787`:
`/$bunfs/root/src/plugins/functionHooks/hooks-worker/hooks-worker.js`).

## 1. What a mod is

### 1.1 Files

A mod is an ordinary plugin folder with three files (`prompt.md`):

```
<mod>/
  .claude-plugin/plugin.json   {"name","version","description", "types"?, "dependencies"?, "engines"?, "userConfig"?, "network"?}
  hooks/hooks.json             {"modules": ["./register.tsx"]}   one path, relative to hooks.json
  hooks/register.tsx           export const register: Register = (on, options) => { ... }
  types/index.d.ts             optional: the mod's contract ($.state values, nouns it adds, components it offers)
```

- `hooks.json` keeps its classic role (command hooks) and gains a
  `modules` key; exactly one module path.
- The module and everything it imports from the plugin must be named
  `.ts .tsx .jsx .js .mjs .cjs .mts .cts`; any other file is not loaded.
  Every file is an **ES module whatever its suffix**: no `require`. A
  module that contains `import()` does not load (`d.ts:20-28`).
- `import type ... from 'claude-code'` is types only: at run time the
  import is empty, except for the value helpers `atom`, `derive`, `read`,
  `update`, `memberOf` exported from `'claude-code'` (`examples/band.tsx`,
  `reference.md` "Drawing"). So the loader must supply a real
  `claude-code` module with those helpers, and `claude-code/testing` for
  tests, and `claude-code/shader` (desktop only).
- `export const register` (or `export function register`) receives
  `(on, options)`; its return is dropped, a promise is awaited
  (`d.ts:14495`).
- Manifest keys the mod system reads, beyond the classic ones:
  - `types`: path of the contract `.d.ts` (`d.ts:97-105`).
  - `dependencies`: plugins whose contracts are laid into
    `.claude-plugin/types/<plugin>/index.d.ts`, and whose nouns the mod
    calls; a provider's `session.start` finishes before a dependant's
    (`reference.md` line 142).
  - `engines["claude-code"]`: semver range, honoured from 2.1.323
    (`d.ts:10082`).
  - `userConfig`: fields whose values arrive as `options`; stored in
    settings `pluginConfigs[<plugin>].options`, sensitive ones in secure
    storage; validated before load; a required field without a value
    fails the load (`d.ts:11520`).
  - `network.hosts`: declared hosts, informational (`d.ts:11488`).
- The engine writes, at every load from a folder it hot-reloads,
  `.claude-plugin/types/` (`claude-code/index.d.ts`,
  `claude-code-tools/index.d.ts`, `claude-code-mcp/index.d.ts`, one per
  dependency, `tsconfig.json`, and a `.gitignore` for the folder), and a
  top-level `tsconfig.json` that extends it if the mod has none
  (`d.ts:85-96`, `reference.md` line 93).

### 1.2 Where mods live, discovery, enable/disable

There is no new `mods` location: a mod is loaded wherever a plugin is.

| Source | How | Hot reload |
|---|---|---|
| Installed plugin (marketplace, user/project/local scope) | as any plugin; enabled per scope | no; `/reload-plugins` re-reads. A plugin whose marketplace is a local folder with a relative `source` is read in place (`reference.md` line 183) |
| `--plugin-dir <folder>` (repeatable) | session only, `<name>@inline` provenance | interactive: watched. Headless `-p`: loaded fresh. Long-lived headless (SDK, desktop): watched with `CLAUDE_CODE_PLUGIN_DIR_WATCH=1` |
| `CLAUDE_CODE_PLUGIN_DIRS` | path-list (`~` allowed) from the process env or `env` of `~/.claude/settings.json` (never project settings); each as `--plugin-dir` | as above |
| Skills-folder plugin `~/.claude/skills/<name>`, `<project>/.claude/skills/<name>` | auto-loaded | watched, headless too (unless the switch is 0; idle poll up to 30 s) |
| **Dev-mods folder**, the folder the plugin-authoring skill writes into (`{{MODS}}` in `prompt.md`) | `~/.claude/dev-mods/...`: the regex `\.claude\/+dev-mods(?![\w.-])` (`bundle@73111373`), "the dev-mods root is not a plain directory under the config home" (`bundle@69436982`). Each session has its own folder under that root, recorded in the transcript ("dev mods: dropped a restored dev-mods folder not this session's", `bundle@67742127`; `saveDevModsFolder`). Exact per-session path: confirm live | watched once the person turns mods on (1.4) |

Enable/disable: an installed mod is enabled/disabled like any plugin
(`/plugin`, `claude plugin enable|disable`, `enabledPlugins`). An
organization can restrict mods: `allowManagedModsOnly` ("mods are limited
to your organization's by policy (allowManagedModsOnly)",
`bundle@67565400`) and `forceHotReloadPrompt` (ask before a dev-mods mod
loads, in every mode, `reference.md` line 104). `--safe-mode` / `--bare`
(and `CLAUDE_CODE_SAFE_MODE`) load no plugin code.

`CLAUDE_CODE_ENABLE_FUNCTION_HOOKS` exists (`bundle@65756801`) as the
feature switch for function hooks; its default could not be read from
the strings. The skill ships in 2.1.339 and examples load "on this build",
so treat it as on by default. Confirm live.

### 1.3 Environment variables

There is **no `CLAUDE_CODE_MOD*` variable** in 2.1.339: an exhaustive scan
of `CLAUDE_CODE_*` names in the bundle finds none starting `MOD` except
`MODEL_*`. The variables that govern mods:

| Variable | Effect |
|---|---|
| `CLAUDE_CODE_ENABLE_FUNCTION_HOOKS` | feature switch for hooks modules |
| `CLAUDE_CODE_PLUGIN_DIRS` | extra plugin folders, as `--plugin-dir` |
| `CLAUDE_CODE_PLUGIN_DIR_WATCH=1` | watch `--plugin-dir` folders in long-lived headless sessions |
| `CLAUDE_CODE_HOOKS_SAME_THREAD` | run hooks modules on the main thread instead of the hooks worker ("same-thread", `bundle@68401744`) |
| `CLAUDE_CODE_HOOK_HEARTBEAT_INTERVAL_MS` | worker heartbeat |
| `CLAUDE_CODE_SAFE_MODE` | no plugin code |
| `CLAUDE_CODE_PLUGIN_CACHE_DIR`, `..._SEED_DIR`, `..._GIT_TIMEOUT_MS` | classic plugin install (sxh already has them) |
| `CLAUDE_DEV_MODS_DIR` | template placeholder in the hot-reload dialog text (`bundle@67457032`), not an env var |
| `CLAUDE_MOD_MADE` | marker for a worktree a mod made (`vcs.isolate`), `bundle@66969772` |

### 1.4 Hot reload and the "turn on mods" question

From `prompt.md` and `reference.md` ("Developing one"):

- Loading the plugin-authoring skill starts a watch on the session's
  dev-mods folder. The first write there, depending on permission mode:
  - auto (classifier running) and bypass: mods turn on unasked unless the
    person declined earlier; dontAsk: neither asks nor loads;
  - any other mode: one dialog, once: title "Turn on the mods Claude
    writes in this session?", options `How does this work?`, `Turn them
    on`, `Not now` (`bundle@67457032`: "They'll load when this turn
    ends.", "In this permission mode the mods Claude writes turn on
    without asking.", "Not turned on."). No rule or hook answers it.
  - The answer reaches the model as a notice next turn: enabled (with
    what the load came to), declined, still open (asked again), or off
    with a reason (nobody could be asked; "the question got no pick three
    times"; policy; untrusted workspace).
- Once on: the folder joins the session's plugin folders; the mod loads
  **when the turn ends**; later edits made during a turn reload once at
  turn end, or sooner when a tool or command the plugin registered is
  about to run. Edits from elsewhere reload after the folder is quiet
  (lone save: 250 ms; a run of saves: once the run stops). A save that
  leaves the loaded text unchanged reloads nothing.
- A reload runs `register` and `session.start` again in a fresh
  environment. `$.state` (session) and `$.store` (across sessions)
  survive; module variables do not. `$.clock.every` timers stop at the
  reload; `after`/`sleep` waits end once in-flight hooks settle.
- `session.end` with `reason: 'unload'` is heard only by a plugin being
  turned off or uninstalled; a reload or update raises nothing.
- If a reload fails, **the previous version stays loaded**
  (`reference.md` line 151).

### 1.5 Load order

- Five tiers, outermost first: `prepend`, `user`, `append`, `builtin`,
  `core` (`d.ts:20667`). `core` is the engine. Organization-managed mods
  sit in `prepend`/`append`; a person's mods in `user`; bundled ones in
  `builtin`. User settings `prependPlugins` / `appendPlugins` seat a
  person's own mods there when there is no managed policy
  (`reference.md` line 160).
- Within a tier, a plugin's registrations nest in order, first
  outermost; same-event hooks of several plugins nest by tier only
  (order within a tier: plugin load order; confirm live).
- Load pipeline per module: `plugin.register` (any mod may refuse or
  narrow another plugin's parts) → `engine.create` fold (each mod may add
  or withhold nouns on `$`; no budget; failure fails the load) →
  `register(on, options)` → `session.start` (awaited before the first
  prompt; dependants wait for providers).
- A module that names an unknown event or a glob selecting none is
  refused whole; a call on `$` the build lacks loads and throws a
  TypeError where made (`d.ts:10080`).

### 1.6 Failure and the error UI

- A hook that throws, returns a wrong shape, returns a tree the surface
  refuses, or overruns its budget is **skipped alone**; its `.catch`
  handler, if any, answers in its place; else the chain continues as if
  the hook called `next(e)`.
- In a session that hot-reloads the folder, the transcript shows one dim
  line per load, plugin and reason, for example
  `<plugin>: ui.render hook skipped: returned the wrong shape (a tree <Component> refuses: <reason>)`,
  `<plugin>: ui.render (<Component>) refused: <reason>; the engine drew its own`,
  `<plugin>: ui.render (<Component>) threw while drawn: <reason>; the engine drew its own`.
  Elsewhere the line goes to the debug log only, as `<plugin>: <line>`.
  `claude -p` prints a `--plugin-dir` module load failure once on stderr.
  A headless session sends reload lines as `ui_log` messages.
- A failed hook of a mod the model wrote comes back to the model as a
  notice at its next turn.
- A module that fails to load, throws in `register`, or whose
  `engine.create` breaks the rules, is unloaded: none of its hooks run,
  but its `commands/` and `skills/` still load.
- Debug log lines: `<plugin>: <event> bypassed by <plugin> (tier <tier>); beneath runs`,
  and a line for every refused result.

## 2. The runtime

### 2.1 Process model and isolation

- Hooks modules run in a **Bun Worker** ("the hooks worker"), separate
  from the main thread: `hooks worker spawned (one for every plugin)`,
  `the hooks worker was replaced; the plugin stays loaded for its .catch`,
  `abandoned: the hooks worker died during it`,
  `the respawn reloads the declared set` (`bundle@66435307`,
  `bundle@67562610`, `bundle@68401744`). `CLAUDE_CODE_HOOKS_SAME_THREAD`
  runs them on the main thread instead.
- Inside the worker each module runs in a **`node:vm` context**
  (`options.microtaskMode`, `afterEvaluate`, `contextifiedObject`
  strings at `bundle@68401809`) with a hardening prelude taken "before
  any plugin runs" (`Reflect.isExtensible`, `Reflect.getOwnPropertyDescriptor`,
  `bundle@67565400`).
- The environment: **no DOM, no Node** (`d.ts:20-23`). Globals: `h`,
  `Fragment`, the JSX namespace, and web APIs (`URL`, `TextEncoder`,
  `AbortController`, `crypto.subtle`, ...). `WebAssembly` only in a
  module that calls `$.wasm.compile`.
- Everything outside goes through `$`. Every `$` call is an **op event**
  raised through the chain of every other mod's hooks, so other mods can
  observe, rewrite, refuse (`{ deny }`) or answer (`{ value }`) it
  (`d.ts:10144`). This is the policy mechanism: there are no capability
  grants in the manifest; instead organization mods in outer tiers
  guard `fs.*`, `process.*`, `http.fetch`, etc. A person's hooks do not
  hear an organization mod's calls.
- Not a security boundary against the person's own mods: they run with
  the user's rights through `$.fs`/`$.process`. `{ sandbox: true }` on
  process calls uses the session sandbox.
- If the worker is lost, the engine respawns it and re-runs a
  `session.start` hook; `$.prompt.submit`, `$.command.run`,
  `$.agent.spawn` made with the same input are deduplicated.

### 2.2 Module format and transpiling

- TS/TSX/JSX are transpiled by Bun's runtime transpiler; JSX with
  `jsxFactory: h`, `jsxFragmentFactory: Fragment`, `jsx: react`
  (classic runtime) (`d.ts:72-82`).
- ES module semantics, static imports only between the plugin's own
  files, `'claude-code'` resolved to the engine's helper module. Target
  per the recommended tsconfig: ES2023.
- The loader also does a **static scan** of the source (what `plugin
  validate` reports and what the engine enforces): literal names at
  `$.command.register`/`$.tool.register`/`$.agent.register`, literal
  `module` paths of `Client`, literal `.wasm` paths, literal `$.state`
  refs, the one allowed `engine.create` spelling. sxh should implement
  the parts the engine enforces at load; the validate report is a
  separate deliverable.

### 2.3 The hook model

```ts
on(pattern, hook)                // pattern: 'tool.call' | 'classic.*' | '*' | '!tool.*'
on(pattern, matcher, hook)       // matcher: deep partial of e; strings, string lists, RegExp
  .catch(($, e, next) => ...)    // same statement, once; not on engine.create
hook = ($, e, next) => result | Promise<result>
streaming hook = async function* ($, e, next) { yield* next(e) }   // turn.step, process.spawn, nouns' streams
```

- `e` is plain frozen data. `next(e)` runs the hooks beneath and then
  core, resolving to the event's result; not calling `next` answers for
  the hook; `next({ ...e, x })` rewrites within what the event allows.
- `next` members: `to(e, tier)`, `signal`, `is(pattern, e)`, `event`,
  `origin` (who called: plugin, `agentId`, `tool_use_id`...), `trace`,
  `budget` (`{ ms, remainingMs }`), `called`, `error` (in `.catch`).
- `on` is callable in `register`, or during the plugin's own
  `session.start` hook; any later call throws. A repeat registration
  throws.
- Globs do not hear `tool.run` and `ui.key`; name them.

### 2.4 Lifecycle

| Stage | Event / call |
|---|---|
| admission | `plugin.register` (each mod judges each plugin) |
| build `$` | `engine.create` (add or withhold nouns, one form) |
| module start | `register(on, options)` |
| session ready | `session.start` `{ cwd, surface, isInteractive }`, awaited before the first prompt; the place for `$.command.register`, `$.tool.register`, `$.theme.set`, timers |
| running | events; `$.clock.every/after` timers |
| end | `session.end` `{ reason, sessionId, resume }` with reasons `clear`, `resume`, `logout`, `prompt_input_exit`, `other`, `unload`; one short wall-clock bound (1.5 s default, `d.ts:17278`) |
| disposal | registrations return `dispose()`; reload or unload tears down timers, panes, toasts with `place: 'bar'`, children opened by `$.process.open` |

There is no separate `activate`/`deactivate` export; `register` and
`session.start`/`session.end` are the lifecycle.

### 2.5 Limits and timeouts (`HookBudget`, `d.ts:7838-7906`)

| Limit | Value |
|---|---|
| hook budget per dispatch, own time only (waits on `next` and `$` are free, `$.clock.sleep` counts) | **10 s; 40 s in a build with no JIT** |
| `.catch` grace | 1 s; 15 s with no JIT |
| linger after `next.signal` aborted | 5 s |
| `$` calls inside `ui.render` / `tool.list` hooks | 30 s in all |
| `$` calls inside `plugin.register` | 10 s (`$.ui.ask` aside) |
| `tool.call`, `tool.check`, `tool.judge`, `tool.run`, `classic.PreToolUse` | 20 min; no limit for a plugin's own tool's `tool.run` |
| `engine.create` | no budget |
| `session.end` | 1.5 s wall clock for all |
| `$.session.waitUntil` | headless exit waits 30 s at most |
| `ui.key` matched key | 50 ms then the key goes on |
| `prompt.compose`/`turn.start` in a subagent | 3 s |
| a turn waits on a raise | 10 s (`d.ts:21302`) |
| `$.http.fetch` | timeout 30 s default, 10 min max |
| `$.process.run` | timeout 30 s default, 10 min max |
| render text | first 100,000 characters drawn; `Link` href 2,048; ids 10,000; `Svg` 131,072 |
| `$.ui.toast/status/log` | 2,000 chars terminal, 10,000 remote |
| toasts | 50 per plugin queued |
| registration texts | descriptions/titles 4,096 |
| `$.session.append` `data` | 100,000 chars, 20,000 values, 32 levels |
| `Client` props | 100,000 chars |
| "runaway" | a plugin that floods the worker is reported as "a runaway plugin in the hooks worker" (`bundle@68401744`) |

The no-JIT budget matters for sxh: a pure-Go interpreter is the no-JIT
case, so sxh should use the 40 s / 15 s values (see sxh-plan.md).

### 2.6 UI model (JSX)

- JSX compiles to `h(type, props, ...children)`. Elements are **not
  globals**: `const { Box, Text, Button } = $.ui.resolve(e)` gives the
  surface's constructors. The tree is plain data (`RenderElement`),
  validated against the surface's element table, then drawn by the host.
  This is not React: no components with hooks, no reconciliation in the
  mod; the mod returns a fresh tree each render and state lives in
  `$.state` (reads subscribe; writes redraw readers).
- Surfaces: `terminal`, `desktop`, `mobile`, `vscode`. Terminal elements:
  `Box Text Button Input Select Link Code Markdown Progress Client Raster
  Image` (no `Svg`, no `Shader`). Handlers (`onPress`, `onInput`,
  `onSubmit`, `onSelect`) stay in the plugin and arrive as `ui.press`,
  `ui.input`, `ui.select` events.
- A `Client` element is a **surface module**: a separate file
  (`module: "./board.tsx"`) that runs on the drawing side with its own
  state, keys, pointer, frame clock and `post` channel to the hooks
  module (`ui.message`), and **no `$`** (`d.ts:2139-2215`).
- Render sites (`ui.render` `e.component`): `AskUserQuestion Ask
  UserMessage AssistantMessage CodeBlock ToolUse ToolResult ToolGroup
  ToolProgress CommandOutput Spinner TurnDuration InfoNotice Welcome
  SessionMode PromptHint StatusLine Placeholder AbovePrompt
  AbovePromptList BesidePrompt BesidePromptList AgentRow CommandRow
  ContextMenu Pane Placed Backdrop Underlay UnderlayList` (30,
  `d.ts:14577`), plus plugin-declared components and named session rows.

### 2.7 State

- `$.state`: named, versioned values held by the host for the session,
  declared in the contract (`interface PluginState`), read while drawing
  (subscribes), written from handlers or other events (`ifVersion`
  optimistic writes; `update` retries). Only the owner writes; others
  hook `state.set`. `lasts: 'transcript'` persists with the conversation.
  Read-only engine values under `{ plugin: 'engine', key }`: `mode`,
  `rules`, `servers`, `focus`, `plugins`.
- `$.store`: key/value across sessions, versioned (`ifVersion: 0` to
  claim).
- Helpers from `'claude-code'`: `atom(ref, initial, { shape })`,
  `derive`, `read`, `update`, `memberOf`.

### 2.8 Tests

`claude plugin test <folder>` runs the plugin's `*.test.ts(x)` in an
environment like the hooks' (no fs, network or process), the plugin
loaded by the engine's host. API from `'claude-code/testing'`: `test`,
`describe`, `expect`, `mock` (clock, store, env, session), `tier`.
`test(name, async ($, on) => ...)` where `$` is the engine's and hooks
registered with `on` sit **beneath** the plugin and stand in for core
(answering `{ value }` for `$` calls). `$.ui.mount({ plugin, surface,
component, requestId?, props })` returns a drawing with `find`, `press`,
`input`, `select`, `key`, `unmount` and, for `Client`s, `post` and a
frame clock (`examples/pane.test.tsx`, `examples/menu.test.tsx`).
`$.classic.<Event>(...)` raises classic events; `$.tool.call` raises
`classic.PreToolUse` as a session does.

## 3. The API

The member-by-member list is [api-surface.md](api-surface.md). Totals
from `d.ts`:

- `$` (CoreEngineInterface, `d.ts:3170-5433`): 24 nouns, 117
  distinct members (`plugin` 2 fields; `ui` 21; `theme` 2; `model` 4; `audio` 2;
  `mcp` 2; `session` 24; `turn` 1; `prompt` 7; `tool` 4; `command` 3;
  `config` 2; `telemetry` 2; `agent` 5; `fs` 10; `store` 4; `state` 2;
  `clock` 4; `http` 2; `process` 10; `settings` 1; `env` 2; `vcs` 6;
  `wasm` 1).
- Engine events (`EngineEventOf`, `d.ts:5809`): 64.
- Op events (`$` calls raised as events, `OpEventOf`, `d.ts:10162`): 86.
- Classic events (`classic.<HookEvent>`): 36, the settings hooks' events.
- Render sites: 30. Elements: 12 on the terminal (16 distinct overall).

Stability: the `d.ts` carries no `@experimental` tags on the public
API; a few fields are `@internal` (host-only). The whole surface sits
behind `CLAUDE_CODE_ENABLE_FUNCTION_HOOKS` and the plugin system.
Surface-specific parts are gated by surface (`desktop`/`mobile` only:
`Svg`, `Shader`, `theme.set` drawing, `ContextMenu`; terminal only:
`Raster`, `CodeBlock`, `Welcome`, `StatusLine`, `Underlay`, `ui.key`).

## 4. Mapping onto sxh

See [sxh-plan.md](sxh-plan.md).

## 5. Open questions for the owner

See sxh-plan.md, section "Owner decisions".
