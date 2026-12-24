# Claude Code mods: the studies

This folder records what Claude Code 2.1.339 does with **mods**, and how sxh
does the same. A mod is a plugin with a hooks module: code that changes
how Claude Code looks and behaves through its `$` API. The owner asked for
this on 2026-12-10: "Study the new Claude Code Mod API from tmux explorer,
official online docs and unbundled codes: implement the same in sxh."

Start here. This page says:
- what each document is and how it was made;
- which source wins for which kind of fact;
- where the sources disagree, and how each disagreement is settled;
- what is still open;
- how to redo the studies.

The summary facts, with sxh's status, are also in the knowledge base:
[../cc-parity/knowledge/22-mods.md](../cc-parity/knowledge/22-mods.md),
area 22 of [../cc-parity/KNOWLEDGE.md](../cc-parity/KNOWLEDGE.md).

## The studies

All were made on 2026-12-10 against Claude Code **2.1.339**. Each source was studied by a separate agent, independently, and the results were then compared.

| Document | Source | Method | Cites facts as |
|---|---|---|---|
| [spec-from-docs.md](spec-from-docs.md) (1,453 lines) | The official documentation at code.claude.com: the 10 mods pages (overview, create, reference, interface, gallery, events, api, test, troubleshoot, admin), plus mod content in the plugin, settings, permissions, hooks and keybindings pages | Every page read in full; [§14](spec-from-docs.md#14-pages-read) lists the URLs | `[page#anchor]` after each fact |
| [changelog-mods.md](changelog-mods.md) | The public Claude Code changelog | Every mod entry from 2.1.287 ("Added Claude Mods") to 2.1.339 | version numbers |
| [spec-from-code.md](spec-from-code.md) (555 lines) | The unbundled 2.1.339 code (`.cc-bundles/bundle-2.1.339.js`, not committed) and the type definitions sxh ships in the `plugin-authoring` skill (`claude-code.d.ts`, 31,893 lines) | Read the strings and the types; [§2.9](spec-from-code.md#29-the-static-scan-load-and-plugin-validate) has the full static-scan grammar | `d.ts:<line>`, `bundle@<byte offset>` |
| [api-surface.md](api-surface.md) | The type definitions | Generated: every `$` member (24 namespaces, 117 members), the 64 engine events, the 86 op events, the 36 `classic.*` events, the 30 render sites and the elements, each marked by implementation area and terminal relevance | `d.ts` line per row |
| [event-shapes.md](event-shapes.md) | The type definitions | The input and result type of every engine event | `d.ts:<line>` |
| [live-captures.md](live-captures.md) (712 lines), [captures/](captures/) (55 screens as `.txt` and `.ansi`, plus CLI outputs, the debug log and the laid types), [samples/](samples/) (12 mods) | Claude Code 2.1.339 itself, run in tmux at 120x40 and 80x24, in the fullscreen and classic renderers | Sample mods written and loaded, and each surface exercised. Screens captured with their colours, and the model requests read in the parity stub's log | capture name per fact, e.g. `capture 04-probe-toast` |
| [sxh-plan.md](sxh-plan.md) | The three studies, read against sxh's architecture | The proposed design for sxh, with the decisions settled in [§6.1](sxh-plan.md#61-decided-integration-owner-2026-12-10-by-the-owners-standing-rule-follow-claude-code-exactly) | links to the studies |

**Reading order for an implementer:**
1. spec-from-docs §1–§3: what a mod is, and how hooks chain.
2. live-captures §1–§2: what the person sees.
3. spec-from-code §2: the runtime, limits and scan.
4. api-surface and event-shapes for your area.
5. sxh-plan for where your area lives in sxh.

## Which source wins

- **Exact screen text, layout and colours:** live-captures. Neither the docs nor the code can show a rendered screen.
- **What reaches the model:** live-captures, from the parity stub's request log.
- **Names, signatures and field shapes:** the type definitions (api-surface, event-shapes). The docs name nothing the types lack, and the types hold about 30 events and several namespaces the docs never mention ([spec-from-docs §12](spec-from-docs.md#12-the-docs-compared-with-the-shipped-types-and-referencemd)).
- **Intended behaviour, order, limits, messages and the security model:** the docs, checked against the code. When they disagree, the code and the live run win over the docs, as in [../cc-parity/KNOWLEDGE.md](../cc-parity/KNOWLEDGE.md#how-to-read-the-facts).
- **Mechanisms the docs leave out:** the code. This covers the Bun worker, `node:vm` contexts, the scan grammar, the environment variables and the test reporter.

## Where the sources agree

The three studies were compared fact by fact. These facts agree in all three, or in every source that covers them:

- **What a mod is:** a plugin whose `hooks/hooks.json` lists one module (`"modules": ["./register.js"]`, written in JS or TS, `.tsx` included) that exports `register(on, options)`. Hooks are `($, e, next)` chains.
- **When mods are on:** by default from 2.1.287. `CLAUDE_CODE_ENABLE_FUNCTION_HOOKS` is still in the binary but ignored, and **no `CLAUDE_CODE_MOD*` variable exists**.
- **Where code runs:** in a shared hooks worker thread, with no Node, no timers and no sandbox. Mods run with the person's own permissions; `$.fs`, `$.http` and `$.process` never ask, as seen live.
- **Hook budget:** 40 s of a hook's own time in 2.1.339, which runs mod code without a JIT; 10 s in a JIT build. A `.catch` gets a 15 s grace.
- **`$.theme.set` on the terminal:** it answers `isDrawn: false`. Only the Desktop and mobile apps draw themes.
- **Tests:** `claude plugin test` runs `*.test.ts(x)` with Bun's test runner (`(pass) name [ms]`, ending in `Ran N tests across M files.`) and exits 1 on a failure.
- **`--bare` and `--safe-mode`:** they load no installed plugin code, but built-in mods still load. This also settles item 40 of the knowledge base, "`--bare` and installed mods: two documentation pages disagree".

## Where the sources disagree, and the answer

| # | Topic | What each source says | Answer |
|---|---|---|---|
| M1 | What stops a hook that never returns | Docs and code: a 40 s budget per hook. Live: an infinite loop in a `command.run` hook was still running at 21 s and had been killed by 61 s, with `∷ probe: probe was unloaded: it crashed the hooks worker`. The mod stayed unloaded until its next file save ([live §3](live-captures.md#3-runtime)). | Both are right, about different mechanisms. The budget skips the hook. A loop that never yields blocks the worker, so the worker's watchdog unloads the mod. The code names a "runaway plugin in the hooks worker" (`bundle@68401744`). The exact watchdog time is still open (O2). |
| M2 | The result of a mod's own tool | The skill's `reference.md` example answers `tool.run` with an object `result` holding `content`. Live, that answer is refused (`invalid_union … expected string … expected array`) and the refusal reaches the model as the tool result ([live §2.7](live-captures.md#27-tool-registered-by-a-mod-toolregister)). | Follow the live run: a mod tool's `result` must be a string, a content-block array, or absent. The skill's example is wrong for a mod's own tool. |
| M3 | How many built-in mods there are | `claude plugin list` shows 4 built-in mods; `/plugin` shows 10 (`cc-plugin-*@builtin`) ([live §1.2](live-captures.md#12-built-in-mods)). The docs list the built-ins without a count ([docs §1.3](spec-from-docs.md#13-built-in-mods-overviewmods-built-into-claude-code)). | Both are true: the CLI list leaves some built-ins out. sxh reproduces each screen as captured. |
| M4 | A throwing hook in a mod Claude wrote | The docs and the skill say a failed hook of a mod the model wrote "comes back to you as a notice at your next turn". Live, under `--plugin-dir`, a throwing `command.run` hook drew `∷ … hook skipped: threw Error: …`. In the dev-mods session the same throw drew no row and sent no notice to the model ([live §3](live-captures.md#3-runtime)). | Unresolved; see O1. Until it is settled, sxh draws the row in both cases, as the documented behaviour and the `--plugin-dir` capture do. |
| M5 | Where `on` may be called | Docs: only in `register`. `reference.md` and the 2.1.335 changelog also allow it inside the mod's own `session.start` hook ([docs §12.2](spec-from-docs.md#122-where-the-docs-differ-in-detail)). | Allow both. The later source and the types allow it. |
| M6 | A `Button`'s hotkey | Docs: one digit or one lowercase letter. The 2.1.333 changelog also allows punctuation ([docs §12.2](spec-from-docs.md#122-where-the-docs-differ-in-detail)). | Allow punctuation, as the later source does. |
| M7 | A `<Box>` holding a bare string | The types say strings belong in `<Text>`. Live, Claude Code drew the bare string in the terminal instead of refusing it (sample `bad-render`, [live §3](live-captures.md#3-runtime)). | Follow the live run: draw it. |

## Open questions

Each row names who can settle it.

| # | Question | Raised in | How to settle |
|---|---|---|---|
| O1 | Why the dev-mods session showed no "hook skipped" row and sent no notice for a throwing hook (M4) | live §5.1 | Live, with `--debug-file`, in a dev-mods session |
| O2 | The exact watchdog time for a hook that never yields, and whether it differs by event (M1) | live §5.2 | Live, a timed loop per event |
| O3 | What the band's `[-]` mark does (probably collapses the band: `e.props.isCollapsed`) | live §5.3 | Settled: folds the band (mouse only), capture 57 |
| O4 | What the first `ctrl+x tab` focuses when no band is drawn | live §5.4 | Settled: nothing, capture 58 |
| O5 | The stray `settings.json to update hooks` line under a plugin's PreToolUse ask | live §5.5 | Live and bundle |
| O6 | `claude plugin enable probe@inline` also writes `"probe@synced": false` | live §5.6 | Bundle |
| O7 | The order of two `user`-tier mods on the same event: plugin load order, or alphabetical? | code §1.5, plan §7 | Live, two mods hooking one event |
| O8 | "Not now" in the enabling dialog, and `dontAsk` mode, were not exercised | live report | Live |
| O9 | Which transpiler strips a mod at load: Bun's, or the TypeScript compiler in the binary. The output contract is the same either way. | code §2.2 | Not needed for sxh |
| O10 | The changelog already has 2.1.340 and 2.1.341, which the history table leaves out | docs §13 | Settled 2026-12-10: neither entry has a mod item (see 2.1.341 below) |

## Redoing the studies

- **The docs:** fetch the pages listed in [spec-from-docs §14](spec-from-docs.md#14-pages-read), starting from `https://code.claude.com/docs/llms.txt`. Send plain GETs only, with nothing identifying.
- **The code:** see [../cc-parity/KNOWLEDGE.md, How to research Claude Code](../cc-parity/KNOWLEDGE.md#how-to-research-claude-code). The bundle extract lives in `.cc-bundles/` and is never committed. Find code by its strings: minified names change with every build.
- **Live:**
  1. Run `/root/.local/share/claude/versions/2.1.339` under `env -i` with:
     - `HOME` and `CLAUDE_CONFIG_DIR` set to fresh folders;
     - `ANTHROPIC_API_KEY=sk-ant-dummy`;
     - `ANTHROPIC_BASE_URL` set to the parity stub (`tests/parity/cmd/parity-stub`) on 127.0.0.1;
     - `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`;
     - `HTTPS_PROXY=http://127.0.0.1:9` and `NO_PROXY=127.0.0.1,localhost`.
  2. Pre-seed `.claude.json` with onboarding done, the dummy key approved and the workspace trusted. Never log in.
  3. Drive it with `tmux -S <socket>`, because `tmux -L` fails on this machine.
  4. Load the sample mods from [samples/](samples/) with `--plugin-dir`, or through the dev-mods folder after `/plugin-authoring` loads.

  The full setup is at the top of [live-captures.md](live-captures.md). Nothing in these studies reached Anthropic's network.
- **Privacy:** the captures show the scratch folder as `/home/sxh-user1/.cache/modlive`. That is a placeholder of the same length as the real home path, so column widths stay exact. Before committing new captures, scan them for the home path, hostname, keys and email.

## 2.1.341

The parity target moved to Claude Code 2.1.341 on 2026-12-10. The studies
above were made on 2.1.339; what changed for mods was measured by loading
the sample mod `samples/hello` in both versions and diffing the type
declarations each writes beside the mod
([../cc-parity/captures/cc-2.1.341/](../cc-parity/captures/cc-2.1.341/),
full list in [../cc-parity/diff-2.1.339-2.1.341.md](../cc-parity/diff-2.1.339-2.1.341.md#mods-api-surface)):

- **Same surface.** No `$` member, engine event, op event, `classic.*`
  event, render site or element was added or removed, so
  [api-surface.md](api-surface.md) and [event-shapes.md](event-shapes.md)
  still hold. `claude plugin validate` prints the same report, and the hook
  budget, worker and scan grammar did not change.
- **`attribution.text`** is raised only for `commit` and `pr`; `exemption`
  and `remedy` are gone (area 3).
- **`$.settings` policy read** also holds `managedTiers` and
  `administratorPolicy` when several managed tiers exist (area 2).
- **Layout:** the Boxes around a fill element ignore `height`, `minHeight`,
  `position`, `flexWrap` and percentage heights (area 5).
- **Model frame:** effort is absent when it is fixed by `lockedEffortLevel`
  (area 3). `$.http` "compresses" request bodies instead of "gzips" (doc).
- **Tool inputs and results** (`claude-code-tools`): `backgroundTimeoutCutToMs`
  on Bash, `pinned`, `assets_undeclared`, `dates_notice`, `updated_at`,
  `hidden_parts` (area 2).
- **The shipped declarations** (`internal/bundledskills/skills/plugin-authoring/files/types/claude-code.d.ts`)
  should be regenerated from 2.1.341; the first line becomes
  `// Written by Claude Code 2.1.341.` (area 1). (Done, and redone for
  later versions: the shipped file now starts
  `// Written by Claude Code 2.1.354.`)
- **A new built-in mod, `buddy`** ("A pet beside the prompt, and /buddy to
  hatch and pick one"), is in the binary but gated and not in the
  changelog; following it is an owner question.
- The changelog entries 2.1.340 and 2.1.341 have no mod item, which closes
  O10 for those two versions.

## Status in sxh

- **Implementation** follows [sxh-plan.md](sxh-plan.md): mods run in the daemon on goja, with esbuild compiling TypeScript and TSX, and the TUI draws what they render. The work was split into five areas.
- **All five areas have landed.** The daemon advertises `mods`, `mods_render`, `mods_client`, `mods_guard`, `mods_command_run` and `mods_config`; the code is in `internal/mods`, `internal/modjs`, `internal/jsrt`, `internal/application/mods_*.go` and `internal/tui/mods`. The interfaces between the areas are in [interfaces.md](interfaces.md), the protocol in [../protocol/mods.md](../protocol/mods.md).
- **Per-fact status** lives in [../cc-parity/knowledge/22-mods.md](../cc-parity/knowledge/22-mods.md). Update it with every change.
