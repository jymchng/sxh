# Can moejs replace goja in sxh?

Study for owner instruction OWN-115 ("study if
https://github.com/MoeForge/moejs can replace goja in sxh"). Written
2026-12-23 on `dev`. It follows the ekuma study
([js-engine-goja-to-ekuma.md](js-engine-goja-to-ekuma.md), OWN-092), which
lists what sxh uses goja for (section 3 there), and asks the same questions
with the same programs.

- moejs: tag `v0.2.0-alpha.6` (commit `ec0de6b`, 2026-12-22), Apache-2.0.
- goja: the version in sxh's `go.mod`,
  `v0.0.0-20261203221755-2444fb574d84`.
- Spike: `internal/jsrt/moejsspike`, a Go module of its own, so sxh's
  `go.mod`, build and `ci` do not see moejs. Run it from that directory with
  `go test -v .` and `go test -run '^$' -bench . -benchmem .`.

## 1. Verdict: yes, it can, but not yet

moejs can do the job, and it fits sxh better than ekuma does. It is not a
drop-in replacement: sxh would need one change inside the engine and a port
of about 475 lines that name goja, in six packages.

**It clears the condition that blocked ekuma** (OWN-093). After a timeout
and after a memory stop, the runtime goes on and keeps what the script
defined (`TestRealmSurvivesAStop`), which the Code Mode REPL needs.

Three things stand in the way today:

1. **No async context.** The workflow runtime and the mod host must know
   which `agent()` or hook call the code after an `await` belongs to. goja
   reports it (`SetAsyncContextTracker`); moejs does not, and the frame is
   lost at the first `await` (`TestAsyncContextIsMissing`). It cannot be
   added from outside the engine. A patch of about 35 lines adds it
   (section 4); it must be accepted upstream or carried in a fork.
2. **No source maps.** Errors of TypeScript mods would point into the bundle
   instead of the source file (`TestSourceMaps`). sxh can map the stack text
   itself.
3. **It is an alpha, three months old.** The first commit is from September
   2026. The repository shows no test workflow, so its test262 figure is its
   own claim, not something this study confirmed.

**Recommendation.** Stay on goja now. Make moejs the first candidate instead
of ekuma. Move when the async context is in a moejs release and moejs has a
stable (non-alpha) release that has held for a few weeks.

## 2. moejs, ekuma and goja side by side

ekuma's column is from its study (v0.6.0, 2026-12-20), not measured again.

| | goja (today) | moejs v0.2.0-alpha.6 | ekuma v0.6.0 |
| --- | --- | --- | --- |
| Usable after a stop | yes | **yes** | no (blocks the switch) |
| Async context for the host | yes | **no** (35-line patch) | yes |
| Source maps | yes | no | no |
| Public parser and AST | yes | **yes** (`syntax`, byte positions) | no |
| Memory limit per runtime | no | **yes** (`Options.MemoryLimit`) | no |
| Accessors, prototypes, keys, class name, object identity from Go | yes | yes (`engine.Object`) | mostly through JavaScript helpers |
| Go functions and structs by reflection | yes | no (`NativeFunc`; structs are copied) | no |
| ES modules | no | yes | yes |
| TypeScript without esbuild | no | yes (types only; no enums, no TSX) | no |
| Intl | no | part of it, built in | separate package, +8.7 MiB |
| License | MIT | Apache-2.0 | 0BSD |
| Age | years | first commit 2026-09-26 | first commit 2026-11-14 |
| People | many | 9 author names, about 60 % of commits by one or two | one |

## 3. What was measured

### Speed

Shared machine (8 vCPU, linux/amd64, go1.27.4, load average 2 to 5), median
of three runs. Read the ratios, not the times. moejs ran as its default
interpreter with its own mutable builtins, which `globals.js` needs.

| Program | goja | moejs | moejs is |
| --- | --- | --- | --- |
| Loop, 1e6 iterations | 794 ms | 157 ms | 5.0× faster |
| Mixed: classes, Map, sort, map, reduce | 472 ms | 109 ms | 4.3× faster |
| 1,000 awaits of plain values | 16.9 ms | 0.14 ms | about 120× faster |
| 10,000 JavaScript → Go calls | 10.1 ms | 1.40 ms | 7.2× faster |
| JSON in and out, ~25 KB | 9.75 ms | 2.00 ms | 4.9× faster |
| New runtime with `globals.js` | 1.39 ms | 1.77 ms | 1.3× slower |
| New bare runtime, mutable builtins | 0.03 ms | 0.51 ms | 15× slower |
| New bare runtime, shared frozen builtins | 0.03 ms | 0.04 ms | about equal |

- The await figure flatters moejs: it skips the queue when nothing else is
  waiting. Awaits on real host promises gain less.
- In sxh most of a script's time is spent waiting for agents and tools, so
  a user would notice little of this. Hooks that compute gain most.
- Memory per runtime with `globals.js`: moejs 222 KiB, goja 137 KiB.
- Binary, hello world: plain Go 2.2 MiB, goja 14.9 MiB, moejs 11.9 MiB.
- The optional JIT was not usefully measured (the machine was busy). It is
  experimental, writes machine code at run time and is not wanted in sxh.

### Stopping a script

| | goja | moejs |
| --- | --- | --- |
| Overshoot past 20 ms, 10 runs | 0.3 to 39 ms | 0.5 to 58 ms |
| Repeated `replaceAll` on 2 MB, stop at 100 ms | stopped at 3.2 s | stopped at 0.3 s |
| Long sort, stop at 100 ms | 105 ms | 101 ms |

### Language

`TestFeatureProbes`; both engines pass the probes not listed.

| Feature | goja | moejs |
| --- | --- | --- |
| Async generators, `for await` over them | no | yes |
| Regexp flags `v` and `d` | no | yes |
| `WeakRef`, `Atomics`, `Array.fromAsync`, `Error.captureStackTrace` | no | yes |
| `Intl.NumberFormat`, grouped `toLocaleString` | no | yes |
| **Iterator helpers (`map.values().map(…)`)** | yes | **no** |
| **`JSON.rawJSON`, `RegExp.escape`** | yes | **no** |
| `FinalizationRegistry`, `Temporal`, `using`, decorators, `Intl.Collator` | no | no |

Iterator helpers are the one step back that matters: scripts that use them run
today and would fail. A small prelude in JavaScript can add all three.

Of 99 scripts in the repository, both engines accept the same ones, except
one of the dataviz skill's files, which only moejs accepts and which Node
runs anyway (`TestSxhScriptsCompile`). `globals.js` works unchanged with
mutable builtins and fails with the shared ones, because moejs already has a
`TextEncoder` it does not let scripts redefine.

Error texts follow V8 ("Cannot read properties of undefined (reading 'x')"),
which models know better than goja's. Tests that hold engine texts change.

### Limits

| | sxh with goja | moejs |
| --- | --- | --- |
| Call depth | 10,000 (set by sxh) | 4,096, fixed |
| Nesting of data | 28,000 (Claude Code's text) | 10,000 for JSON and `ToGo` |
| Variables and temporaries of one function | no small limit | 256 registers |

sxh's own exporter walks values itself, so 28,000 can probably be kept; this
was not tried. A workflow script is one large function, so the register limit
could refuse a very long one. None of sxh's scripts comes near it.

## 4. The async context patch

`internal/jsrt/moejsspike/async-context.patch` applies to
`v0.2.0-alpha.6`: 34 lines added and 1 replaced in two files. It adds
`Realm.SetAsyncContext` and `Realm.AsyncContext`; each promise reaction and
microtask remembers the context it was registered in and runs with it.

Its test (`async-context-test.go.txt`, to be placed in moejs's `tests`
directory) interleaves three calls over awaits of pending promises, plain
values and thenables, rejections, `queueMicrotask`, async generators and
`Promise.all`. Each call keeps its own context.

moejs's own tests, with the patch and without it, give the same result for
promises, async functions, generators, modules, interrupts and memory: 157
pass, and the same two timing tests of `Intl` fail on both on this busy
machine. The `eventloop` package passes with the patch. The complete `engine`
and `tests` packages ran into Go's 10-minute limit (`tests` without the patch
too), so moejs's whole suite was not confirmed here.

## 5. Other risks

- **Private Go runtime functions.** moejs's own default build uses none, but
  its dependency moego links to `runtime.mallocgc` and `procPin` on amd64
  and arm64. A new Go release can break that. Building with `-tags purego`
  removes it, and the spike passes that way. sxh would build with that tag.
- **Much `unsafe`.** About 100 non-test files import it. goja is plainer. The
  spike passes under the race detector, and `go vet` passes for darwin and
  linux/arm64, but nothing was run on macOS.
- **Code from outside.** 197,000 lines of new code from a young organization
  would run mods and model-written scripts inside the daemon.
- **API changes.** The module path has changed once already, and releases
  come every few days.

## 6. What a switch would take

1. **Engine:** the async context in a moejs release (or a fork).
2. **`internal/jsrt`:** put every engine call behind sxh's own small API, on
   goja first. This is step 1 of the ekuma study's plan and serves any engine.
3. **Port the six packages.** Lines that name goja: `mods/host` 256, `jsrt`
   79, `tui/mods` 51, `workflow` 47, `codemode/repl` 31, `modjs` 11.
   - About 100 `ToValue` calls become explicit: Go functions become
     `NativeFunc`, and live struct views become accessors.
   - Go code that throws with `panic` returns an error instead.
4. **Static passes:** `workflow/syntax.go`, `modjs/scan.go` (1,857 lines) and
   `repl/rewrite.go` move to moejs's `syntax` package. It has what they need
   (`TestParserFrontEnd`). Only then can goja leave `go.mod`.
5. **Around it:** map stack text through the bundle's source map; add iterator
   helpers, `JSON.rawJSON` and `RegExp.escape` in a prelude; use
   `MemoryLimit` in place of the guard that watches the whole daemon's heap.
6. **Release** with goja one build tag away, then remove it.

The largest part is step 3 with `mods/host`, where the WebAssembly bridge
(`wasm.go`) relies on prototypes, accessors and object identity. The spike
shows moejs has all of them (`TestHostObjects`).

## 7. Decisions for the owner

1. Wait, as with ekuma, with moejs as the first candidate? **Yes: stay on
   goja** (owner, 2026-12-23). Look again at a stable moejs release that
   has the async context.
2. May the async context be proposed to moejs upstream? **No** (owner,
   2026-12-23). Nothing was sent. The patch stays in the spike.

This study found nothing new about Claude Code itself.
