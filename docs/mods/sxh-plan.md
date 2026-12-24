# Mods in sxh: proposed architecture and implementation plan

Status: proposal from the code-research track, 2026-12-10, kept as the
record of the design and its decisions (§6.1). The work has landed; where
the code went another way, the code, [interfaces.md](interfaces.md) and
[../protocol/mods.md](../protocol/mods.md) are right (for example
`mods.hot_reload_answer` takes a `question_id`, and `mods.list` also
answers `statuses`, `panes`, `placed`, `bar` and `theme`). Inputs:
[spec-from-code.md](spec-from-code.md), [api-surface.md](api-surface.md),
`docs/architecture.md`, `docs/protocol.md`, `docs/extensions.md`,
`docs/protocol/extensions.md`, `internal/workflow` (the existing goja
runtime). Merge with the live-exploration and online-docs tracks before
it becomes `docs/tui/plan.md` material.

## 1. Where mods run

### 1.1 What each API needs

| API part | Needs | Side |
|---|---|---|
| `tool.*`, `turn.*`, `session.append`, `prompt.submit/compose/section/context/attachment/mention`, `command.run`, `skill.prompt`, `agent.*`, `model.*`, `mcp.*`, `classic.*`, `vcs.*`, `config.set` | the agent loop, permissions, history, providers, extensions: all in the daemon | daemon |
| `$.fs`, `$.process`, `$.http`, `$.env`, `$.settings`, `$.store`, `$.state`, `$.clock` | host services in the session's workspace, shared by every attached client, alive with no client (headless `-p`, scheduled turns, SDK) | daemon |
| `ui.render` of engine sites, band, panes, status line, toasts, `ui.press/input/select/focus/scroll` | the drawing; the handlers live in the mod and are the same for every attached client | tree built in the daemon, drawn by the TUI |
| `ui.key`, `prompt.edit`, `prompt.change`, `prompt.autocomplete`, `$.prompt.read/fill/paint/suggest`, `$.ui.copy`, `$.ui.selection`, `$.ui.scroll`, `$.ui.focus`, `$.ui.view`, `$.ui.notify` | the composer, the screen, the clipboard, the terminal: in the TUI | hook in the daemon, effect or input in the TUI, over the protocol |
| `Client` surface modules (`module: "./x.tsx"`) | per-key and per-frame code with no `$`, local state, a frame clock: latency-bound | TUI |

### 1.2 Proposal: hooks in the daemon, drawing and Client modules in the TUI

- **The hooks module runs in the daemon**, one mod host per root session
  (a session and its subagent child sessions share it, as Claude Code's one
  process does; events of a child carry `agentId` = the child session).
  Reasons: almost every event and noun is daemon-side; mods must work
  headless and with several clients attached; sxh's rule is that state
  lives in the daemon and clients are views (ARCH-01).
- **The TUI draws** the trees the daemon answers (`RenderElement` is
  plain JSON-able data by design: handlers stay in the mod and come back
  as `ui.press`/`ui.input`/`ui.select` events), and sends UI input back.
- **`Client` surface modules run in the TUI**, in a small JS engine there,
  because they handle keys, pointer and a frame clock and have no `$`
  (`d.ts:2204`: "No `$` here ... `post` is the way to reach it"). The
  daemon transpiles and bundles them and ships plain JS to the TUI, so the
  TUI links only the interpreter, not the transpiler.
- **Latency control**: the daemon publishes which render sites, keys
  and prompt events are hooked (with their matchers). The TUI raises only
  those: an unhooked site is drawn by the TUI alone with no round trip; a
  matched key waits at most 50 ms (Claude Code's own bound); a site whose
  answer is not in yet draws the engine's own, as Claude Code does for
  `Placeholder` and `ContextMenu`. Answers are cached per
  `(site, requestId, props digest, state versions)` and invalidated by
  `mods.invalidate` events.

### 1.3 Process model

Claude Code runs mods in one Bun Worker (a thread with its own heap), one
`node:vm` context per module, and respawns the worker if it dies. The sxh
equivalent: **one goja runtime per mod, each on its own goroutine with
its own event loop**, inside the daemon process, supervised (a panic or a
runaway is caught, the mod is unloaded or reloaded, the session goes on).
goja's `Interrupt` stops a runaway loop; it cannot cap memory, so the host
also checks heap growth per mod at each dispatch. An out-of-process mod
host (`sxh-daemon mod-host` child per session) is the stronger
alternative; it is listed as an owner decision (section 6).

## 2. JavaScript engine

### 2.1 Options

| Option | Fidelity | Cost | Fit |
|---|---|---|---|
| **goja** (`github.com/dop251/goja`, already in `go.mod`, used by `internal/workflow`) | ES2020-ish: async/await, Promise, generators, `for await`, Proxy, Reflect, WeakMap, typed arrays, BigInt. **No async generators**: `compiler_expr.go:1755` throws "Async generators are not supported yet". No ES modules (no `import`/`export` loader). No web APIs. No `WebAssembly`. No JIT. | pure Go, no new dependency, a runtime starts in about a millisecond; interpreted, several times slower than V8/JSC | good; gaps are closed by esbuild and Go-side globals |
| **sobek** (`github.com/grafana/sobek`, k6's goja fork) | goja plus ES module records (`import`/`export`) and a few newer built-ins | new dependency, same speed | buys native modules, which bundling makes unnecessary; two forks of one engine in the binary |
| **external node or bun** | full (V8/JSC, `node:vm`, ESM, async generators, web APIs, wasm, JIT) | a runtime the user must install; a process per session (50-150 ms start, tens of MB); an IPC protocol | breaks sxh's single static binary; acceptable only as an opt-in backend |

Transpiling, needed by any Go-hosted engine: **esbuild's Go API**
(`github.com/evanw/esbuild/pkg/api`), pure Go, MIT, the same transpiler
family Bun's mirrors:

- `api.Build` with `Bundle: true`, the module as entry point, a plugin
  that resolves `claude-code` (and `claude-code/testing`) to a host global
  and refuses any path outside the plugin folder, `Format: IIFE`
  (or CJS with a host `require` shim for exactly one module id),
  `JSX: transform`, `JSXFactory: "h"`, `JSXFragment: "Fragment"`,
  loaders for `.ts .tsx .jsx .js .mjs .cjs .mts .cts`, `Sourcemap: inline`
  (for error lines), `Metafile: true` (the import graph, and
  `dynamic-import` kinds to refuse `import()` as Claude Code does).
- `Target` / `Supported` set to what goja runs, so esbuild **lowers async
  generators** (needed: `turn.step`, `process.spawn` and noun streams are
  async-generator hooks) and anything else goja lacks. To verify in the
  phase-0 spike: esbuild's lowering of `async function*` with goja's
  generators and `for await`.
- Cost: one `api.Build` per module load or reload, a few milliseconds per
  module; cache by content digest.

The static scan (spec-from-code §2.9: `$` written out, `on`/`next`/
`.catch` forms, literal names, the `engine.create` form, imports) must
run on the **source**, before bundling rewrites it, and must read TS and
TSX. esbuild's AST is not public, so: transform each file alone with
esbuild (`api.Transform`, TS/JSX stripped, no minify, `KeepNames`,
syntax kept at ESNext so nothing is lowered yet), parse that output with
goja's parser (`github.com/dop251/goja/parser`, ESTree-like AST with
positions; source maps translate lines back), run the scan, then bundle
and lower for execution. The import graph and `import()` refusal come
from esbuild's metafile.

### 2.2 Reuse of `internal/workflow`

`internal/workflow/runtime.go` already has the pieces a mod host needs:
a goja runtime on one goroutine, a job channel as event loop
(mods, like workflow scripts, get no `setTimeout`: timers are `$.clock`
calls the host serves), a
`guard` that `Interrupt`s after a sync timeout, Promise polling, error
text, JSON bridging. It also has what mods must not have: the
`dateShim` that makes `Date.now()` and `Math.random()` throw (replay
from `journal.jsonl`); mods need a real clock and randomness (`$.clock`
is the hookable clock, but `Date` is an ordinary global in a mod).

Recommendation: **factor the engine-neutral part into a new package**
(`internal/jsrt`: runtime construction, event loop, interrupt guard
with a pausable "own time" clock, Promise settle, error text, JSON
bridge, `AbortController`/`TextEncoder`/`URL`/`crypto` globals) used by
the mod host from the start; `internal/workflow` can move onto it later
by its owner, with its deterministic prelude kept as a workflow-only
option. Do not add sobek: one engine, one fork.

`internal/jsrt` and the esbuild wrapper (`internal/modjs`) import no
daemon package, so the TUI may use `internal/jsrt` for `Client` modules
without breaking `TestClientsDoNotLinkDaemonInternals`; the daemon-side
mod host (`internal/mods`) is added to that test's forbidden list.

### 2.3 Recommendation

**goja + esbuild Go API**, in process, one runtime per mod. Reasons:
single static binary kept; goja is already a dependency and proven in
sxh; esbuild closes the language gaps (TS, TSX, modules, async
generators) at load time; the hook budget model (own time, interrupt on
overrun) maps onto goja's `Interrupt`. Fidelity costs: no JIT (use
Claude Code's own no-JIT budgets: 40 s per hook, 15 s grace, which the
`d.ts` defines for exactly this case and which `next.budget.ms` will
report; 2.1.339 itself runs hooks without a JIT, so these are the
parity values), no `WebAssembly` of goja's own (`$.wasm.compile` and the
reduced `WebAssembly` global run on wazero since 2026-12-13,
`internal/mods/host/wasm.go`; a module imports functions only), error
stacks through source maps.

### 2.4 Measured (phase 0, area 1, 2026-12-10)

Go benchmarks in `internal/mods/host/bench_test.go` and the timings of
`internal/modjs`, on the shared 8-core build machine (Broadwell) under a
load average of 13 to 19, so the figures are upper bounds:

| What | Cost |
|---|---|
| esbuild bundle of `examples/tool-call.ts`, first build | 100 to 200 ms (then cached by file digest: 50 to 80 µs) |
| static scan of the module (esbuild transform per file + goja parse + walk) | 3 to 10 ms |
| a mod's runtime: goja VM, web globals, `mod.js`, preludes (compiled once per process) | 0.6 to 12 ms (480 ms before the compile cache) |
| whole load of `tool-call.ts` (build cached, scan, runtime, `register`, `plugin.register`, `engine.create`) | 12 ms |
| `Hooked(event)` with no hook (the cost every event pays when no mod hooks it) | 80 to 130 ns, no allocation |
| one hook that answers without `next` | 0.24 to 0.4 ms, 21 KB, 334 allocations |
| one hook that calls `next` (core in Go) | 0.4 to 0.7 ms |
| `tool-call.ts`'s `Bash` hook (`await next`, then `$.ui.status`) | 0.45 to 0.65 ms |
| ten async hooks in a row, each `await next(e)` | 3.9 to 5.9 ms |

Most of a hook's cost is the goroutine hand-off (the dispatching
goroutine posts to the mod's loop and waits) and building the frozen
`e` and `next`; CPU per answered hook is about 0.1 ms. An event no mod hooks costs
nothing measurable, so areas 2 to 5 can test `Hooked` at every event
before building `e`.

## 3. Protocol

New area page `docs/protocol/mods.md`; capability strings `mods`
(hooks modules load), `mods_render` (the TUI may ask for render sites),
`mods_client` (Client modules), advertised in `runtime.capabilities`.

Methods (client → daemon):

| Method | Purpose |
|---|---|
| `mods.list {session_id}` | loaded mods: name, tier, provenance, state (`loaded`, `failed`, `unloaded`), errors, what each hooks; plus `sites` (hooked render components with matchers), `keys` (hooked `ui.key` matchers), `prompt_events` (hooked prompt-box events) |
| `mods.reload {session_id, name?}` | reload one or all (also run by `/reload-plugins`) |
| `mods.render {session_id, surface, component, request_id, plugin?, props, viewport}` | run the `ui.render` chain for one site; → `{tree}` or `{engine: true}` (draw your own) and refusal lines |
| `mods.ui_event {session_id, kind, plugin, component, request_id, element, value?, key?}` | `ui.press`, `ui.input`, `ui.select`, `ui.focus`, `ui.scroll`, `ui.key`, `ui.message`, `ui.fault`; → the event's result (`ui.key`: taken, passed or an action) |
| `mods.prompt_event {session_id, kind, ...}` | `prompt.edit`, `prompt.change`, `prompt.autocomplete` for hooked prompt events only |
| `mods.reply {session_id, call_id, value \| error}` | the client's answer to a `mods.client_call` |
| `mods.hot_reload_answer {session_id, answer}` | "Turn on the mods Claude writes in this session?" (or model this as an interaction kind `mod_hot_reload` in `interaction.answer`) |
| `mods.test {path}` / CLI `sxh plugin test <dir>` | run a mod's tests through the daemon's host |

Events (daemon → client):

| Event | Durable | Purpose |
|---|---|---|
| `mods.changed {session_id, mods, sites, keys, prompt_events}` | no | the hooked set changed (load, reload, unload) |
| `mods.invalidate {session_id, plugin, component?, request_id?}` | no | a cached render is stale (`$.state.set`, `$.ui.invalidate`, reload) |
| `mods.notice {session_id, plugin, text}` | yes | the dim transcript line for a skipped hook or a load failure |
| `mods.log {session_id, plugin, text}` | yes | `$.ui.log` |
| `mods.toast {session_id, plugin, text, place?, key?, priority?, timeout_ms?}` | no | `$.ui.toast` |
| `mods.status {session_id, plugin, text?}` | no | `$.ui.status` |
| `mods.pane {session_id, plugin, op: open\|close, id, title, placement, focus, ...}` | no | `$.ui.open`/`$.ui.close` |
| `mods.placed {session_id, plugin, request_id}` | yes | `$.ui.place` |
| `mods.client_call {session_id, call_id, kind, args}` | no | the daemon asks a client: `prompt.fill`, `prompt.read`, `prompt.paint`, `prompt.suggest`, `ui.copy`, `ui.selection`, `ui.scroll`, `ui.focus`, `ui.view`, `ui.notify`, `ui.blit`; the first attached controller answers through `mods.reply`; none attached → the documented `no-surface` answer |
| `mods.client_module {session_id, plugin, module, code_digest, code}` | no | the bundled JS of a `Client` module |
| `mods.hot_reload_question {session_id}` | yes | ask whether to turn on dev mods |

`$.ui.ask` reuses the existing `question` interaction (AskUserQuestion
dialog). `$.session.append` rows are ordinary history items. The trees in
`mods.render` answers are JSON (`{type, props, children}`), props
validated in the daemon against the terminal element table before they
leave it.

## 4. Phasing

| Phase | Content | Done when |
|---|---|---|
| 0. Spike (1 implementer, short) | `internal/jsrt` + `internal/modjs`: esbuild bundle of the skill's `examples/*.tsx` (with `make-colors.js`) and of the public built-in mods' sources, async-generator lowering on goja, goja parser over esbuild's per-file transform for the scan, own-time budget with `Interrupt`, startup and per-dispatch cost measured | the examples load and `register` runs |
| 1. Core and headless | loader (manifest `modules`, discovery in every plugin source, dev-mods folder), chain with tiers, matchers, globs, `.catch`, budgets, `next.*`; `plugin.register`, `engine.create`; `session.start/end`; `$.state`, `$.store`, `$.clock`, `$.fs`, `$.process`, `$.http`, `$.env`, `$.settings`; `tool.call/check/run`, `tool.list/describe/offer`, `$.tool.*`; `command.run/describe`, `$.command.*`; `prompt.submit`; `turn.start/complete`; `classic.*`; `$.ui.toast/status/log` as events; failure lines; the static scan (§2.9 grammar, refusal texts verbatim) at load and in `sxh plugin validate` (its report lines per spec-from-docs §2.2); `sxh plugin test` with `claude-code/testing` (no `ui.mount` yet) printing bun's reporter format (`(pass) name [ms]`, `Ran N tests across M files.`) | `examples/tool-call.ts` works in `sxh -p` and in the TUI (toast, status) |
| 2. Drawing | `mods.render` and the TUI tree renderer for the terminal elements (`Box Text Button Input Select Link Code Markdown Progress`); sites `AbovePrompt(List)`, `Pane`, `StatusLine`, `ToolUse`, `UserMessage`, `AssistantMessage`, `CommandOutput`, `Placeholder`, `Welcome`, `Spinner`, `PromptHint`, `SessionMode`, `CommandRow`, `Ask`, `AskUserQuestion`; `ui.press/input/select/focus/scroll/key`; panes (dock, inline, full); `$.ui.open/close/panes/place/render/invalidate/notice`; `ui.mount` in the test kit | `examples/band.tsx`, `pane.tsx` and their tests pass on `terminal` |
| 3. Conversation and model | `session.append` (all doors), `prompt.compose/section/context/attachment/mention`, `skill.prompt`, `attribution.text`, `turn.step` (streaming), `session.compact/load/send/receive/measure/state/stop`, `$.model.*`, `$.mcp.*`, `$.agent.*`, `agent.offer/spawn/report`, `vcs.*`, `config.*`, prompt box events and `$.prompt.*` | the full list in api-surface.md areas C, D, E, F |
| 4. Rest | `Client` modules in the TUI, `Raster`, `Image`, `$.ui.blit`, `Underlay(List)`, `BesidePrompt(List)`, `CodeBlock`, `ToolGroup/ToolResult/ToolProgress/TurnDuration/InfoNotice/AgentRow`, `$.ui.copy/selection/view/notify`, `$.audio`, `$.wasm` (wazero), `ui.tip`, hot-reload question and dev-mods watch, plugin-authoring skill text for sxh | api-surface.md all `T` rows |

## 5. Work split (at most 5 parallel areas, no shared files)

Phase 0 and the core interfaces land first (area 1), then areas 2 to 5
start in parallel against those interfaces.

| # | Area | Owns (files) | Builds |
|---|---|---|---|
| 1 | Core runtime and loader | `internal/jsrt/**`, `internal/modjs/**`, `internal/mods/host/**` (mod host, chain, tiers, budgets, matchers, `next`, `.catch`, `engine.create`, `plugin.register`, reload, failure lines, `claude-code` helpers, `$.state`, `$.store`, `$.clock`), `internal/mods/testkit/**`, `internal/plugins/modules.go` + `validate_modules.go` (new files), `go.mod`/`go.sum` (esbuild), `pkg/client/boundary_test.go` (add `internal/mods`) | sections 2, 1.3; the `Noun` and `Dispatcher` interfaces the other areas implement against |
| 2 | Tools, commands, config, classic hooks and host services | `internal/mods/nouns/{tool,command,config,fs,http,process,env,settings,vcs}.go`, `internal/mods/events/{tool,command,config,skill,vcs,classic}.go`, seam files `internal/tools/mods_seam.go`, `internal/hooks/mods_seam.go`, `internal/extensions/mods_seam.go` | areas D and F of api-surface.md |
| 3 | Session, turn, prompt, model, agents, MCP | `internal/mods/nouns/{session,turn,prompt,model,agent,mcp}.go`, `internal/mods/events/{session,turn,prompt,agent,attribution}.go`, seam files `internal/runtime/agent/mods_seam.go`, `internal/application/mods_*.go` | areas C and E |
| 4 | Protocol and daemon UI side | `internal/mods/nouns/{ui,theme,audio}.go`, `internal/mods/render/**` (tree validation against the terminal element table, limits, caching, invalidation), `internal/server/routes_mods.go`, `internal/protocol/*_mods.go`, `pkg/client/mods.go`, `docs/protocol/mods.md`, capability strings | section 3; areas B (daemon half) and G |
| 5 | TUI | `internal/tui/mods/**` (element renderer, panes, band, status line, toasts, key routing, Client module host on `internal/jsrt`, client calls), the site hook-up files `internal/tui/app/mods_*.go`, `internal/tui/daemonlink/mods.go` | area B (terminal half) |

Seam files are new files in the owner packages, each owned by one area;
the one-line registrations into existing hot files (agent loop, tool
runner, turn lifecycle, `internal/modules/all/all.go`) are made by the
area that owns the seam and listed in its branch for the integration
owner. `docs/tui/traceability.json` gains a `MOD-*` requirement range per
area.

## 6. Owner decisions

1. **New dependency**: `github.com/evanw/esbuild` (pure Go, MIT, adds a
   few MB to `sxh-daemon` only). Alternative: require node/bun on PATH.
2. **Process isolation**: mods in-process (goroutine per mod, as Claude
   Code's worker thread) or a separate `mod-host` child process per
   session (protects the daemon from a mod's memory growth; costs IPC and
   startup).
3. **Built-in mods**: Claude Code ships built-ins as mods
   (`cc-plugin-diff`, `agents-md`, `sec-default`, ...; spec-from-docs
   §1.3) run in a native host. sxh already implements several natively
   (`/diff`, AGENTS.md). Decide: keep them native in Go and expose them
   to mods only through the events they raise, or port the public
   sources as bundled mods.
4. **Folders and names**: dev-mods root `~/.sxh/dev-mods/<session-id>/`
   (sxh's config home) with `~/.claude/dev-mods/` also read, or only one; CLI
   names `sxh plugin test` / `sxh plugin validate` (already sxh's) for
   `claude plugin test` / `validate`; the env names: Claude Code has no
   `CLAUDE_CODE_MOD*` variable, so sxh needs only `CLAUDE_CODE_PLUGIN_DIRS`,
   `CLAUDE_CODE_PLUGIN_DIR_WATCH`, `CLAUDE_CODE_HOOKS_SAME_THREAD` (and
   `SXH_` twins, as elsewhere); `CLAUDE_CODE_ENABLE_FUNCTION_HOOKS` is
   ignored, as in Claude Code since 2.1.287.
5. **Themes on the terminal**: parity (`$.theme.set` answers
   `isDrawn: false` on the terminal) or an sxh extension that maps a mod's
   theme onto sxh's terminal themes.
6. **Organization tiers**: `prepend`/`append` need managed settings
   (`prependPlugins`, `appendPlugins`, `allowManagedModsOnly`,
   `forceHotReloadPrompt`); sxh has `internal/plugins/policy.go`. Confirm
   these keys join sxh's managed settings.
7. **Anthropic-only parts** answered as refusals/no-ops:
   `$.session.authorize`, `anthropic` telemetry, upsell `ui.offer` kinds.
   `tool.judge` and `agent.report`'s review fire only where sxh's own
   `auto` mode classifies (protocol/permissions.md); confirm they should
   be wired to it.
8. **Desktop, mobile, VS Code surfaces**: out of scope (no such sxh
   clients); `ContextMenu`, `Backdrop`, `Svg`, `Shader`, `widget`
   placement never asked.
9. **Subagents**: one mod host per root session that hears child
   sessions' events with `agentId` (Claude Code's model) versus a host
   per session.
10. **`$.wasm`**: add `github.com/tetratelabs/wazero` in phase 4, or
    leave `$.wasm.compile` rejecting.

### 6.1 Decided (integration owner, 2026-12-10, by the owner's standing rule "follow Claude Code exactly")

1. esbuild is added (pure Go; sxh stays one static binary per program). No node or bun requirement.
2. In-process, as Claude Code's worker thread: one goja runtime per mod on its own goroutine, supervised. A panic or a runaway unloads or reloads the mod; the session continues. **Owner confirmed 2026-12-10**, with the host unloading a mod whose memory runs away.
3. Built-ins already native in sxh stay native (shipped, harmless). They raise the same events a mod can hook. **Owner, 2026-12-10:** they are listed in `/plugin`'s Built-in tab as Claude Code's `cc-plugin-*@builtin` entries and can each be switched off (`enabledPlugins`); Privacy (Anthropic-only) is left out.
4. Folders and names follow sxh's existing plugin conventions (read `internal/plugins` for the config home and the `.claude` fallbacks). The variables `CLAUDE_CODE_PLUGIN_DIRS`, `CLAUDE_CODE_PLUGIN_DIR_WATCH` and `CLAUDE_CODE_HOOKS_SAME_THREAD` get `SXH_` twins through envx. `CLAUDE_CODE_ENABLE_FUNCTION_HOOKS` is ignored. The commands are `sxh plugin test` and `sxh plugin validate`.
5. Themes: parity. `$.theme.set` answers `isDrawn: false` on the terminal.
6. `prependPlugins`, `appendPlugins`, `allowManagedModsOnly` and `forceHotReloadPrompt` join sxh's managed settings.
7. Anthropic-only parts are refusals or no-ops. `tool.judge` and `agent.report`'s review fire where sxh's own auto-mode classifier runs, matching where Claude Code's runs.
8. Desktop, mobile and VS Code surfaces are out of scope.
9. One mod host per root session; child sessions' events carry `agentId` (Claude Code's model).
10. `$.wasm`: wazero is added in phase 4. **Done 2026-12-13** (wazero v1.12.0, `internal/mods/host/wasm.go`).

## 7. To confirm with the other tracks

- Hook order between two `user`-tier mods (load order, alphabetical?).
- ~~The terminal look of panes, the band, toasts, status entries and the
  dim failure line~~: answered by [live-captures.md](live-captures.md) §1.4 and §2.
- ~~`/plugin` UI for mods~~: answered by [live-captures.md](live-captures.md) §1.5.
- The rest is tracked as O1–O10 in [README.md](README.md#open-questions).
