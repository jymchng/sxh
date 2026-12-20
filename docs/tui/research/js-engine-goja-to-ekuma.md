# Switching sxh's JavaScript engine from goja to ekuma

Study for owner instruction OWN-092 ("study the switch of javascript engine
from goja to https://github.com/hajimehoshi/ekuma"). Written 2026-12-20 on
branch `worktree-agent-ekuma`, from `origin/dev` at `0b3435a13`.

- ekuma was studied at tag `v0.6.0` (commit
  `f1a8b4b8873e17caba8e8cf27f3c1f7623800505`, 2026-12-20). The repository
  HEAD that day was `68ba46ecaddcf03095a798b28f7fce5e17bfa4e2`.
- goja is the version in sxh's `go.mod`:
  `github.com/dop251/goja v0.0.0-20261203221755-2444fb574d84`.
- The spike is `internal/jsrt/ekumaspike`. It is built only with
  `-tags ekuma`, so the default build and `ci` do not see it. `go.mod`
  gains `github.com/hajimehoshi/ekuma v0.6.0` as an indirect requirement.
  No default-build code imports it.

## 0. Owner decisions (2026-12-20, OWN-093)

- **Wait for ekuma 1.0.** No engine layer and no ekuma backend for now; the
  study and the `-tags ekuma` prototype stay as they are. Revisit when ekuma
  ships 1.0 (a stable Go API).
- **Block the switch until ekuma can reuse a VM after a stop (G1).** No part
  of sxh moves to ekuma while a timeout or memory stop leaves the VM unusable,
  because the Code Mode REPL must keep what the script defined, as Claude Code
  does.
- **No upstream requests for now** (VM reuse after a stop, memory and stack
  limits, source maps).
- **No `ekuma/intl`** (+8.7 MiB) when the switch happens.

Questions 4 to 6 of section 7 (parser, CI on both engines, version policy)
wait for the revisit.

## 1. Verdict: go, with conditions

ekuma is far ahead of goja on the language and on speed:

- It passes 99.98 % of test262.
- It implements nearly all of ES2026, plus Temporal, `using`,
  decorators and ES modules.
- It ran sxh-shaped workloads 2.4 to 15 times faster than goja.
- Its embedding model fits sxh well. Cancellation goes through a
  `context.Context`, continuation data replaces goja's
  `AsyncContextTracker`, and parsed scripts can be shared between VMs.
  It starts no goroutines and is pure Go under the 0BSD license.
- sxh's own `internal/jsrt/globals.js` and a real workflow script
  (`internal/workflow/testdata/count-readme-lines.js`) ran on it
  unchanged.

It is not ready to become the default engine today:

1. **It is five weeks old.** The first commit was 2026-11-14. It has had
   15 tags in 25 days, about 64 commits a day and one maintainer, and its
   README says "The Go API is unstable".
2. **A stopped VM is dead.** When a context stops a run, the VM panics
   on every later call. goja's `Interrupt` and `ClearInterrupt` leave the
   VM usable. Code Mode's REPL depends on that: after a synchronous
   timeout or a memory stop, "What this script defined is kept"
   (`internal/codemode/texts.go` `SyncTooLong`, Claude Code's text).
3. **It does not apply source maps.** sxh appends an inline
   `sourceMappingURL` to mod bundles (`internal/modjs/bundle.go`), and
   goja maps mod stack traces back to the TypeScript sources. ekuma
   would show bundle positions.
4. **Its Go API is thinner than goja's.** It has no reflection binding
   of Go functions or structs (no `FieldNameMapper`). It has no API to
   list keys, define properties or set a prototype. It has no `Export`,
   no call-stack capture and no public parser or AST. Each of these has
   a workaround (section 4), but together they make the port larger.

**Recommendation.** Do the switch in stages:

1. Build the engine abstraction in `internal/jsrt` now, on goja. It has
   value on its own.
2. Add an ekuma backend behind `-tags ekuma`.
3. Close gaps G1 to G3 (section 4).
4. Make ekuma the default only when all of these hold:
   - every jsrt, workflow, mods and Code Mode test passes on both
     engines;
   - the owner has decided the REPL stop question (section 7, Q2);
   - ekuma is pinned to a tag that has stayed stable for a few weeks.

Keep goja as the fallback for at least one release.

## 2. ekuma at a glance

| Item | Finding | Source |
| --- | --- | --- |
| License | 0BSD (permissive, no attribution needed). Distributions must include the Unicode notice. | `LICENSE`, README "License", `internal/unicode/LICENSE` |
| Author | Hajime Hoshi (author of Ebitengine). 2,321 of 2,362 commits are his; 4 are by "Claude". `AGENTS.md` shows AI-assisted development. | `git shortlog` |
| Age and activity | First commit 2026-11-14. 2,362 commits to 2026-12-20, 15 to 142 a day. | `git log` |
| Releases | v0.1.0 (11-26), v0.2.0 (11-28), v0.3.0 (12-01), v0.4.0/v0.4.1 (12-05), v0.5.0 (12-08), v0.5.1 (12-10), v0.5.2 (12-11), v0.6.0 (12-20), v0.7.0-alpha (12-20) | `git tag` |
| API stability | "The Go API is unstable" until v1 | README first paragraph |
| Go version | `go 1.27` (sxh is on 1.27.4, so no change) | `go.mod` |
| Pure Go or cgo | Pure Go. Its only dependency is `github.com/ebitengine/purego`, used only by the optional `intl` package to read the system locale on darwin and android. | `go.mod`, `intl/intl.go`, `internal/intl/locale/system_darwin.go` |
| Code size | About 197k lines of non-test Go and 117k of tests | `find … \| wc -l` |
| Design | Register-based bytecode interpreter, no JIT, hidden classes, inline caches, proper tail calls | README, `docs/architecture.md` |
| ECMAScript level | "Nearly all of ES2026" plus Annex B, Temporal, explicit resource management, decorators, ShadowRealm, `import defer`, Error stack accessor | README "Implemented" |
| Modules | Yes: `ParseModule`, a synchronous `SetModuleLoader`, synthetic and JSON modules, `import()`, `import.meta` | `module.go`, package doc |
| Intl | Optional `import _ "github.com/hajimehoshi/ekuma/intl"`. Without it, `Intl` is undefined. | README "Intl", spike `TestFeatureProbes` |
| Regexp | Own backtracking engine with flags `d`, `v` and `(?i:)` modifiers. Runaway backtracking throws a RangeError. | README, `docs/behavior.md`, spike probes |
| test262 | 53,782 of 53,795 pass (99.98 %). The 13 failures are listed with reasons (spec readings, tzdata). | README "Status", `internal/jstest/testdata/test262-failures.txt` |
| Goroutines | Starts none. One VM is used by one goroutine at a time. VMs on other goroutines are independent. | README "Host API", `AGENTS.md` "Core invariants" |
| Cancellation | Every call that runs JavaScript takes a `context.Context`. A stop arms `context.AfterFunc` and raises an engine interrupt; the call returns `context.Cause(ctx)`. **A stop leaves the VM permanently unusable.** | package doc, `vm.go` `(*VM).run` |
| Limits | No API for stack depth or memory. The internal stack limit is `DefaultMaxStackSlots = 1<<25` on 64-bit. JSON depth is 10,000. `ValueOf` depth is 3,000. | README "Missing", `internal/limits/limits*.go` |
| Source maps | None (no `sourceMappingURL` handling) | grep of the tree |
| WebAssembly | None (the same as goja) | grep of the tree |
| Published speed | V8 suite v7: goja is 8.78 times slower than ekuma. QuickJS microbench: goja is 10.8 times slower. Measured on an Apple M3 Pro. | README "Performance" |

## 3. What sxh uses goja for

There are 20 non-test files in 7 packages, with 473 lines that use
`goja.`. Two test files import goja. There are no `goja_nodejs` or other
companion packages; sxh writes its own web globals (`globals.js`) and its
own event loop (`jsrt.Loop`).

| File | Purpose | goja features used |
| --- | --- | --- |
| `internal/jsrt/{errors,globals,json,loop,programs}.go` | Shared runtime | `New`, `Compile`/`Program`/`RunProgram` cache, `Exception`, `InterruptedError`, `CompilerSyntaxError`, `Interrupt`/`ClearInterrupt`, `NewPromise`/`Promise.State`, `NewArrayBuffer`/`ArrayBuffer.Bytes`, `ToValue` of typed Go funcs, `Keys`, `ClassName`, `Export`/`ExportType`, `Symbol`, `New` (constructors) |
| `internal/workflow/runtime.go` | Workflow scripts: `agent()`, `parallel()`, `pipeline()`, child workflows, `setTimeout` | `SetAsyncContextTracker`, `SetMaxCallStackSize(10000)`, `RunString`, `Compile(…, strict)`, `NewPromise`, `ExportTo`, `ExportType`, `NewTypeError`, `FunctionCall` |
| `internal/workflow/syntax.go` | Static checks and reading `meta` | `goja/parser`, `goja/ast`, `goja/token` |
| `internal/modjs/scan.go` | The static scan Claude Code runs on hooks modules | `goja/parser` (with `IgnoreRegExpErrors`), `goja/ast`, `goja/file` |
| `internal/codemode/repl/{realm,rewrite}.go` | Code Mode REPL (state kept across scripts) | `TagFieldNameMapper("json")`, `Interrupt`/`ClearInterrupt` **with the realm kept**, `GlobalObject`, `ExportTo`, `goja/parser` and `goja/ast` (rewriting top-level declarations), `goja.Callable` |
| `internal/mods/host/{api,chain,dollar,mod,stream,testing,wasm}.go` | Daemon-side mods: hooks, `$` calls, streams, WebAssembly on wazero | `UncapFieldNameMapper`, `SetAsyncContextTracker`, `RunScript` of the bundle (with an inline source map), `CaptureCallStack`, `StackOverflowError`, `DefineDataProperty`, `DefineAccessorProperty`, `SetPrototype`, object identity (`map[*goja.Object]…`), `Interrupt` (watchdog, memory guard, unload) |
| `internal/tui/mods/client.go` | Client-side mod components in the TUI | `UncapFieldNameMapper`, `DefineAccessorProperty` (`state`, `columns`, `rows`…), `Interrupt("took longer than 1s")` and `ClearInterrupt`, `ClassName` |

The scripts need these JavaScript features:

- Workflow scripts use top-level `await` and `return` (the body is
  wrapped in an async arrow, `internal/workflow/prelude.go` `wrapBody`).
  They also use `const` objects, optional chaining and `??`.
- The workflow date and random shims use `Reflect.construct` and
  `new.target`.
- Hooks modules are TypeScript, TSX, JSX or ES modules. esbuild bundles
  them to ESNext with **async generators lowered** for goja
  (`internal/modjs/bundle.go` `Supported`). `wrap()` then turns the ESM
  bundle into a script.
- `globals.js` uses classes, `WeakMap`, `Map`, spread, accessors and
  `Object.defineProperty`.
- Everywhere, sxh relies on Promises and microtasks, JSON, `ArrayBuffer`
  and typed arrays.

## 4. API mapping and gaps

✓ = direct equivalent, ⚠ = workaround needed, ✗ = missing (a gap below).

| goja | ekuma v0.6.0 | |
| --- | --- | --- |
| `goja.New()` | `new(ekuma.VM)` (the zero value works; never copy it) | ✓ |
| `RunString`, `RunScript(name, src)` | `vm.ParseScript(ctx, name, src)` then `Script.Evaluate(ctx)` | ✓ |
| `goja.Compile` + `RunProgram` (`jsrt.Program` cache) | `ParseUnboundScript` + `vm.BindScript`. Immutable and safe to bind from many goroutines. | ✓ |
| `*CompilerSyntaxError` | `*ekuma.SyntaxError{File, Line, Column, Message}` | ✓ |
| `*Exception` / `.Value()` | `*ekuma.ScriptError{Value}`. `Error()` gives the stack without running JavaScript. `Unwrap()` returns the Go error a Func threw. | ✓ |
| `Interrupt(v)` / `*InterruptedError` | Cancel the call's context (`context.WithTimeoutCause`, `WithCancelCause`); the call returns the cause | ⚠ G1 |
| `ClearInterrupt()` (the VM goes on) | None: "A VM becomes permanently unusable if a context stops an operation" | ✗ G1 |
| `SetMaxCallStackSize(10000)` | None. The fixed limit gave a catchable `RangeError: maximum call stack size exceeded` at depth 9,998 (spike `TestDeepRecursion`). | ⚠ G9 |
| `*StackOverflowError` (Go error) | A JavaScript RangeError, catchable by the script | ⚠ G9 |
| `SetAsyncContextTracker` (`Grab`/`Resumed`/`Exited`) | `vm.WithContinuationData(data, f)` and `vm.ContinuationData()`. A job runs with the data current when `then`/`await` registered it. Verified with three interleaved hook runs (spike `TestModHook`). | ✓ |
| `ToValue(func(string) string)` and other reflected Go funcs | `vm.FuncOf(name, func(ctx, this, args []Value) (any, error))` only | ✗ G3 |
| `SetFieldNameMapper` + `ToValue(struct)` (live wrappers) | None. `ValueOf` takes only `Value`, `Func`, nil, bool, numbers, `*big.Int`, string, `[]any` and `map[string]any`, and copies. | ✗ G3 |
| `FunctionCall.Argument(i)`, `.Arguments`, `.This` | `args []Value` (the slice is valid only during the call), `this Value` | ✓ |
| `AssertFunction` / `Callable` | `v.Type() == ekuma.TypeFunction`, `v.Invoke(ctx, …)`, `InvokeWithThis` | ✓ |
| `vm.New(ctor, args…)` | `ctor.New(ctx, args…)` | ✓ |
| `NewObject`, `NewArray(items…)` | `vm.ValueOf(map[string]any{})`, `vm.ValueOf([]any{…})` | ✓ |
| `NewArrayBuffer(b)` | `vm.NewArrayBuffer(b)`. Zero-copy, and JavaScript cannot detach it. | ✓ |
| `Export()` of an `ArrayBuffer` / `.Bytes()` | `CopyBytesToGo` takes only a `Uint8Array`, so wrap it in one first (spike `Engine.Bytes`) | ⚠ |
| `NewPromise()` → `(p, resolve, reject)` | `vm.NewPromise()` → `(Value, *PromiseResolver)`. `Resolve`/`Reject` take a ctx and run jobs unless called from a host callback. | ✓ |
| `Promise.State()` / `.Result()` | `v.PromiseState()` → `(state, result)` | ✓ |
| `NewTypeError(msg)`, `jsrt.Throw` | Return `&ekuma.ScriptError{Value: TypeError.New(ctx, msg)}` from the Func (spike `Engine.Throw`) | ✓ |
| `Object.Get/Set/Delete` | `Value.Get/Set/Delete(ctx, …)`, which return errors | ✓ |
| `Object.Keys()` | None ("listing the keys of an object" is listed as missing). Call `Object.keys` from Go (spike `Engine.Keys`). | ⚠ G4 |
| `DefineDataProperty`, `DefineAccessorProperty` | None. Call `Object.defineProperty`, with getters made by `FuncOf`. | ⚠ G4 |
| `SetPrototype` | None. Call `Object.setPrototypeOf`. | ⚠ G4 |
| `ClassName()` | None. Use `Array.isArray`, `instanceof` or `Object.prototype.toString`. | ⚠ G4 |
| `Export`, `ExportTo`, `ExportType` | None. Switch on `Type()`; `jsrt.Export` is already sxh's own walker. | ⚠ G3 |
| `Value.String()` (any value) | `Value.String()` converts **only strings** ("<object>" otherwise) and runs no JavaScript. Call `String(v)` (spike `Engine.ToString`). | ⚠ |
| `ToInteger`, `ToFloat`, `ToBoolean`, `ToObject` | `Int()` and `Float()` (numbers only, else they panic), `Truthy()`; nothing for `ToObject` | ⚠ |
| `Undefined`, `Null`, `IsUndefined`, `IsNull` | Same names | ✓ |
| `*goja.Symbol` check | `Type() == TypeSymbol` | ✓ |
| `GlobalObject()`, `vm.Get/Set` | `vm.Global()` then `Get`/`Set` | ✓ |
| `CaptureCallStack(n)` | None. Parse `new Error().stack`, which has the format `at f (file:line:col)`. | ⚠ |
| `*goja.Object` as a map key | `Value` "cannot be compared with ==", only `Equal`. Use `SetHostData`/`HostData` for host-made objects and a JavaScript `WeakMap` for script objects. | ⚠ G14 |
| `goja/parser`, `goja/ast`, `goja/file`, `goja/token` | None: ekuma's parser and AST are `internal/` | ✗ G5 |
| Inline `//# sourceMappingURL` applied to stacks | None | ✗ G2 |
| Memory limit | None (goja has none either; sxh samples the Go heap) | = |
| — (goja has no modules) | `ParseModule`, `SetModuleLoader`, `NewSyntheticModule`, `Module.Namespace` | new |
| — | `NewRealm` (a REPL could use realms), `SetClock`, `SetRandomSource`, `SetTimeZone`, `SetUnhandledRejection` | new |

### Gaps and their impact on sxh

| ID | Gap | Affects | Impact | Way out |
| --- | --- | --- | --- | --- |
| G1 | A stop (context cancelled or past its deadline) poisons the VM: every later call panics "ekuma: VM is unusable" (spike `TestInterruptTimeout`) | **Code Mode REPL**: the sync-timeout and memory stops keep the realm today (Claude Code's text "What this script defined is kept"). Mods: none, since a watchdog stop unloads the mod anyway. Workflows: none, since the run fails. TUI client mods: the instance faults. | High for Code Mode | Ask upstream for a recoverable stop (like V8's `TerminateExecution` + `CancelTerminateExecution`). Otherwise rebuild the REPL VM after a stop and lose its state (a new difference from Claude Code), or keep the REPL on goja. Owner question Q2. |
| G2 | No source maps | Mod error rows and `stack` show bundle lines, not the TS source | Medium | sxh remaps stack text in `jsrt.ErrorText` with `github.com/go-sourcemap/sourcemap`, which is already in `go.sum` as goja's dependency. The bundle's map is in hand (`internal/modjs/bundle.go`). |
| G3 | No reflection binding: typed Go funcs, `FieldNameMapper`, struct wrappers, `Export`/`ExportTo` | About 107 `ToValue` sites. Mods host and REPL objects built from Go structs. | Medium (mechanical) | A `jsrt` adapter. Go funcs become `Func`s with explicit argument conversion; structs go through `encoding/json` into `map[string]any` (copies, not live views). Check the few places that need live views (TUI client `state`, which already uses accessors). |
| G4 | No keys, property-descriptor or prototype API | `jsrt.Export`, `wasm.go`, `tui/mods/client.go` accessors | Low | JavaScript helpers bound once per VM. They cost one call each. |
| G5 | No public parser or AST | `workflow/syntax.go`, `modjs/scan.go`, `codemode/repl/rewrite.go` | Medium | Keep `github.com/dop251/goja/parser` for the static passes; goja stays a dependency. Its parser rejects `using` and decorators, which ekuma runs (spike `TestGojaParserFrontEnd`); everything else probed parses. Later: ask upstream to export the parser, or move to another parser. |
| G6 | Slower start | One VM per mod, per workflow run and per REPL | Low | 0.37 ms against 0.11 ms for a bare VM. With `globals.js`: ~11 ms against ~3.5 ms (noisy, section 5). Retained heap is 248 KiB against 138 KiB per VM. A hook does not pay this. |
| G7 | A stop lands later | Watchdogs (1 s client budget, 45 s mod watchdog, workflow sync timeout) | Low | Overshoot past a 20 ms deadline was 54 to 62 ms against goja's 2 to 6 ms (spike `TestStopLatency`, loaded machine) |
| G8 | Engine error texts differ | Errors shown to the model and user, and goldens that contain engine text | Low | ekuma uses V8-like lowercase texts ("cannot read properties of undefined (reading 'x')"). goja has its own ("Cannot read property 'x' of undefined"). Claude Code runs on Bun (JavaScriptCore), so neither matches. Update the goldens. |
| G9 | No stack-size setting; overflow is a JavaScript RangeError, not a Go `StackOverflowError` | `mods/host/mod.go` `loadErr` branch | Low | Match on the RangeError instead |
| G10 | Maturity and API churn | Everything | High (risk) | Pin a tag. Keep every engine call inside `internal/jsrt` so that an API change touches one package. Keep the goja backend for rollback. |
| G11 | Intl only with the extra package (+8.7 MiB) | — (sxh has no Intl today) | — | Owner question Q3 |
| G12 | No WebAssembly | `mods/host/wasm.go` | Low | The wazero bridge stays and is ported to the new API |
| G13 | Depth limits: JSON 10,000, `ValueOf` 3,000 | `jsrt.MaxDepth = 28000` | Low | Build deep values incrementally, as `jsrt.Import` already does |
| G14 | No object identity key | `jsrt` exporter cycle check, `mods/host` `foreign` and `funcs` maps | Low | `HostData` on host objects, and a `WeakMap` for script objects |

### What sxh gains

- Native async generators. `modjs` can drop the `async-generator`
  lowering, and workflow scripts can use `for await` over async
  generators.
- Modern syntax: `using`, decorators, regexp `v`/`d` flags, `WeakRef`,
  `Atomics`, `Array.fromAsync` and Temporal. goja fails each of these
  probes (spike `TestFeatureProbes`).
- Native ES modules with a Go module loader. The "claude-code" host
  modules can be synthetic modules, and `wrap()`'s export rewriting can
  go. esbuild is still needed for TS and JSX.
- Cancellation through contexts fits the daemon's context tree.
  Continuation data maps one-to-one onto the `tracker` types in
  `workflow/runtime.go` and `mods/host/mod.go`.
- 2.4 to 15 times faster execution. That matters for hooks: Claude Code
  gives a hook 40 s "without a JIT"
  (`docs/cc-parity/knowledge/22-mods.md`).
- Spec-level conformance: test262 at 99.98 %, against goja's "ES5.1 and
  much of ES2015 and later".

## 5. Performance

- **Machine:** 8 vCPU "Intel Core Processor (Broadwell, no TSX, IBRS)"
  under KVM, running Linux 7.0 and go1.27.4, linux/amd64. The machine
  is shared: load average was ~30 during the run, so absolute times are
  noisy and the ratios matter more.
- **Command:** `go test -tags ekuma -run '^$' -bench . -benchmem -count=3
  ./internal/jsrt/ekumaspike/`
- **Source:** `internal/jsrt/ekumaspike/bench_test.go`. Medians of three
  runs.

| Benchmark (one op) | goja | ekuma | ekuma speed-up | allocs/op goja → ekuma |
| --- | --- | --- | --- | --- |
| `Startup`: new VM + `1 + 1` | 109 µs | 371 µs | 0.29× (slower) | 50 → 77 |
| `StartupGlobals`: new VM + install `internal/jsrt/globals.js` (precompiled) | 3.5 ms | 10.8 ms (6.1 to 10.8) | ~0.3 to 0.6× (slower) | 2,150 → 3,383 |
| `Loop`: 1e6 iterations of `s += i % 7` | 961 ms | 83 ms | 11.6× | 2.0 M → 3 |
| `Mixed`: 20k class instances, Map, sort, filter, map, reduce | 645 ms | 119 ms | 5.4× | 479 k → 20 k |
| `Await`: 1,000 sequential `await`s | 14.9 ms | 1.02 ms | 14.6× | 32.8 k → 6 |
| `HostCall`: 10,000 JavaScript → Go calls | 20.2 ms | 8.5 ms | 2.4× | 39.2 k → 9.7 k |
| `JSONRoundTrip`: Go string → `JSON.parse` → `JSON.stringify` → Go string, ~25 KB | 10.2 ms | 2.6 ms | 3.9× | 18.1 k → 810 |

Other measurements:

- **Retained heap** per live VM with `globals.js` installed: ekuma
  248 KiB, goja 138 KiB (spike `TestRetainedHeapPerVM`, 50 VMs each).
- **Stop latency:** overshoot past a 20 ms deadline on a spinning loop
  was 54 to 62 ms for ekuma and 2 to 6 ms for goja. One outlier of
  260 ms or 395 ms each came from load (spike `TestStopLatency`).
- **Binary size** of a hello-world (linux/amd64, default flags):
  goja 14.9 MiB, ekuma 13.1 MiB, ekuma + `intl` 21.8 MiB. In sxh, goja's
  parser would stay (G5), so the net change is ekuma's engine minus
  goja's runtime.
- **Build time:** a cold build of the ekuma hello-world took ~121 s,
  against ~56 s for goja, on the loaded machine. The ekuma figure
  includes compiling the standard library, which the goja build then
  reused, so it overstates the difference. A warm rebuild takes 1.9 s.
  The first `go test -tags ekuma` of the spike took about 3 minutes.

## 6. Migration plan

### 6.1 Abstraction layer in `internal/jsrt`

Today seven packages call goja directly. Move every engine call behind
a small, sxh-shaped API in `internal/jsrt`, sized to what section 3
lists and no more:

- `jsrt.Runtime` covers:
  - running scripts: `Run(name, src)` and `RunProgram(p)`, with
    programs cached and shared between VMs;
  - making values: `Global`, `NewObject`, `NewArray`,
    `NewArrayBuffer`, `Func(name, fn)`;
  - promises: `NewPromise` (returning a resolver) and `PromiseState`;
  - errors: `Throw(name, msg)`;
  - the async context: `WithFrame(data, f)` and `Frame()`;
  - stopping: `Guard(d, f)` and `Stop(cause)`;
  - `Alive()`, which reports whether the VM is still usable.
- `jsrt.Value` is a small struct or interface with `Type`, `Get`, `Set`,
  `Delete`, `Call`, `Invoke`, `New`, `ToString`, `ToNumber`, `Truthy`,
  `Keys`, `DefineAccessor`, `DefineData`, `SetPrototype`, `Bytes`,
  `Identity`, `IsArray`. The runtime holds the context of the current
  guard (the spike's `Engine.cur`), so call sites need no ctx.
- Errors:
  - `jsrt.Exception{Value, Text}`, whose text has the source-mapped
    stack (G2);
  - `jsrt.Stopped{Cause}`;
  - `jsrt.SyntaxError{File, Line, Column, Message}`;
  - `jsrt.StackOverflow` (matched from the goja error or the ekuma
    RangeError).
- `jsrt.Loop` keeps its shape, with jobs as `func() error` on the VM
  goroutine. The spike's `Engine.Post`, `Await` and `Guard` show the
  ekuma side.
- The static passes stay on `goja/parser` behind `jsrt/syntax` (G5).

### 6.2 Steps

1. **The facade on goja.** Port `jsrt`, then `workflow`, `mods/host`,
   `tui/mods`, `codemode/repl` and `modjs` (only its test needs the
   runtime), one package per merge. Behaviour does not change and `ci`
   stays the gate. This step is worth doing even if the switch never
   happens.
2. **The ekuma backend behind `-tags ekuma`.** Add a `ci` job that runs
   the unit tests of those six packages with `-tags ekuma`. This needs
   an owner decision, because it lengthens `ci` (Q5).
3. **Close the gaps:**
   - G2: remap stacks;
   - G3: the reflection adapter, or explicit Funcs;
   - G1: the owner's choice for the REPL;
   - G4, G9 and G14: helpers;
   - update the goldens with engine texts (G8).
4. **Use the gains:**
   - drop esbuild's async-generator lowering under ekuma;
   - optionally load mod bundles as ES modules with synthetic
     "claude-code" modules;
   - record the change in `docs/differences-from-cc.md` §8 (the
     "Script engine" and "Engine (O5)" entries).
5. **Switch the default:**
   - flip the tag (`-tags goja` selects the old engine for one release);
   - run the full `ci` and the terminal end-to-end scenarios for mods,
     workflows and Code Mode;
   - release.
6. **Remove the goja runtime backend.** Keep `goja/parser` until G5 is
   solved.

### 6.3 Tests

- Run the existing package tests on both engines: jsrt, workflow,
  mods/host, tui/mods, codemode/repl and modjs.
- Keep the spike tests, moved into the backend's tests:
  - workflow with `agent()`/`parallel()`;
  - a mod hook with continuation data;
  - exceptions with stacks and Go error chains;
  - timeout and stops from other goroutines;
  - deep recursion;
  - `globals.js`;
  - feature probes.
- New tests:
  - a source-mapped stack for a TS mod;
  - the REPL after a stop, with the behaviour the owner chooses;
  - `jsrt.Export`/`Import` round trips with cycles and depth.
- Benchmarks in `internal/jsrt` for start-up, a hook call and a JSON
  round trip, to watch regressions on both engines.

### 6.4 Risks

| Risk | Mitigation |
| --- | --- |
| ekuma API churn (v0.x, releases every few days) | Pin a tag. Every call goes through `internal/jsrt`. Upgrade on purpose, with the both-engines `ci` job. |
| One maintainer, young code base (~197k lines) | 0BSD allows a fork. The goja backend stays until ekuma has proven itself in a release. |
| VM poisoning surprises: any stop, internal error or host panic kills the VM | `jsrt.Runtime.Alive()`. Every owner (mod, workflow, REPL, client mod) re-creates or unloads on a dead VM, and tests cover each. |
| Behaviour differences in edge cases (error texts, `Date` time zone, regexp backtracking limit) | Goldens and end-to-end scenarios on both engines before the flip |
| Slower start with many mods | Measure with the real mod set. `ParseUnboundScript` shares parsing across VMs. Start VMs lazily. |

### 6.5 Rollback

Until step 6, the goja backend is one build tag away. Rolling back means
releasing with the tag flipped back, with no code change. After step 6,
rollback is a revert of the removal commit.

## 7. Open questions for the owner

1. **Timing.** Should we start now with the facade (step 1, useful on
   its own) and add the ekuma backend behind a tag? Or wait for ekuma v1
   or a slower release pace before any work?
2. **Code Mode REPL after a stop (G1).** ekuma cannot keep a VM after a
   timeout or memory stop. Choose one:
   - (a) accept that the REPL loses its definitions after such a stop
     (a new difference from Claude Code);
   - (b) keep the REPL on goja while everything else moves;
   - (c) block the switch until ekuma offers a recoverable stop.

   Should we ask the ekuma author upstream for one?
3. **Intl.** Import `github.com/hajimehoshi/ekuma/intl` (+~8.7 MiB
   binary) to give scripts `Intl` as Claude Code (Bun) has it?
4. **Parser (G5).** Keep goja's parser for the static passes (goja stays
   a dependency, and `using` and decorators stay rejected there), or
   look for a replacement?
5. **`ci` cost.** During the transition, may `ci` run the engine-facing
   packages a second time with `-tags ekuma`?
6. **Version policy.** Should ekuma upgrades follow every tag, or only
   on purpose (for example monthly) given its release pace?

## 8. Sources

- ekuma repository: <https://github.com/hajimehoshi/ekuma>, tag `v0.6.0`
  (`f1a8b4b8873e17caba8e8cf27f3c1f7623800505`). Files read:
  - `README.md`: Host API, Execution limits, Status, Missing,
    Performance;
  - `LICENSE`, `go.mod`, `AGENTS.md`;
  - `docs/behavior.md`, `docs/architecture.md`;
  - `internal/limits/limits.go`, `internal/limits/limits_notwasm.go`;
  - `internal/poll/poll.go`;
  - `vm.go` (`(*VM).run`), `ekuma.go` (`pollContext`), `value.go`;
  - `internal/jstest/testdata/test262-failures.txt`;
  - `go doc -all github.com/hajimehoshi/ekuma` (the whole exported API);
  - `git log`, `git tag`, `git shortlog`.
- Package docs: <https://pkg.go.dev/github.com/hajimehoshi/ekuma>
- goja: <https://github.com/dop251/goja>, at the version in sxh's
  `go.mod`.
- sxh files: those listed in section 3, plus:
  - `internal/codemode/texts.go` (`SyncTooLong`);
  - `internal/mods/host/memguard.go`;
  - `internal/jsrt/budget.go`;
  - `docs/differences-from-cc.md` §8;
  - `docs/cc-parity/knowledge/22-mods.md`;
  - `docs/cc-parity/knowledge/23-code-mode.md`.
- Spike: `internal/jsrt/ekumaspike/{engine.go,spike_test.go,bench_test.go}`.
  Run with `go test -tags ekuma -v ./internal/jsrt/ekumaspike/`.

This study found nothing new about Claude Code itself. The Claude Code
facts it relies on are already in `docs/cc-parity/knowledge/22-mods.md`
and `23-code-mode.md`.
