# Mods

Part of the [Claude Code knowledge base](../KNOWLEDGE.md). Facts are about Claude Code **2.1.339**, studied on 2026-12-10. Each fact gives its source and sxh's status:
- **[docs]**: code.claude.com;
- **[code]**: the 2.1.339 bundle or the shipped `claude-code.d.ts`;
- **[live]**: a capture of Claude Code in tmux.

The studies, the reading order, and the settled disagreements (M1–M7) and open questions (O1–O10) are in [../../mods/README.md](../../mods/README.md). Every fact below is `gap` until the mods work (see [../../mods/sxh-plan.md](../../mods/sxh-plan.md)) lands; the area that will make it `matching` is named.

## What a mod is, and where mods come from

- A mod is a plugin whose `hooks/hooks.json` has `"modules": ["./register.js"]`. That file is an ES module, written in `.js`, `.mjs`, `.cjs`, `.jsx`, `.ts`, `.mts`, `.cts` or `.tsx`, that exports `register(on, options)`; `options` holds the manifest's `userConfig` values<br>source: [docs] [spec-from-docs.md#2.1](../../mods/spec-from-docs.md#21-layout-referencefiles-overviewhow-a-mod-works)<br>sxh: matching (internal/plugins/modules.go HooksModule and ModuleOptions, internal/modjs/bundle.go, internal/mods/host/mod.go; TestHooksModuleRefusals, TestModuleOptions, TestExamplesBundle, TestRegisterOptions)
- Mods are on by default from 2.1.287. `CLAUDE_CODE_ENABLE_FUNCTION_HOOKS` is ignored, and no `CLAUDE_CODE_MOD*` variable exists. The variables that matter are `CLAUDE_CODE_PLUGIN_DIRS`, `CLAUDE_CODE_PLUGIN_DIR_WATCH`, `CLAUDE_CODE_HOOKS_SAME_THREAD` and `CLAUDE_CODE_HOOK_HEARTBEAT_INTERVAL_MS`<br>source: [docs] [spec-from-docs.md#1.2](../../mods/spec-from-docs.md#12-versions-and-turning-mods-on-or-off-overviewturn-mods-on-or-off); [code] [spec-from-code.md#1.3](../../mods/spec-from-code.md#13-environment-variables)<br>sxh: matching (internal/envx: SXH_PLUGIN_DIRS, SXH_PLUGIN_DIR_WATCH, SXH_HOOKS_SAME_THREAD twins, SXH_HOOK_HEARTBEAT_INTERVAL_MS sets the watchdog; nothing reads CLAUDE_CODE_ENABLE_FUNCTION_HOOKS; TestAliasTable, TestDocumented, TestBudgetAndWatchdog)
- Mods load from:
  - the session's dev-mods folder, `<CLAUDE_CONFIG_DIR>/dev-mods/<session-id>/<mod>/`;
  - `--plugin-dir`: a folder with no manifest at its top is a folder of plugins;
  - `CLAUDE_CODE_PLUGIN_DIRS`;
  - installed plugins and skills folders.

  Ids look like `<name>@inline`; built-ins are `cc-plugin-<x>@builtin`<br>source: [live] [live-captures.md#1.1](../../mods/live-captures.md#11-where-mods-live)<br>sxh: matching (internal/plugins/modules.go, internal/mods/host/registry.go Collect; TestModulesInFolderOfPlugins, TestCollectAndRegistry). The daemon calls Collect and Sessions.Open from area 3's session seam (internal/application/mods_host.go open; TestModsPromptSubmitRewriteAndContext)
- `--bare` and `--safe-mode` load no installed plugin code; built-in mods still load. This settles knowledge-base item 40<br>source: [docs] [spec-from-docs.md#1.2](../../mods/spec-from-docs.md#12-versions-and-turning-mods-on-or-off-overviewturn-mods-on-or-off); [code] [spec-from-code.md#1.2](../../mods/spec-from-code.md#12-where-mods-live-discovery-enabledisable)<br>sxh: matching in Collect (Sources.Safe loads only Sources.Builtin; TestCollectAndRegistry); the session seam passes --bare, --safe-mode and `extensions: off` as Sources.Safe (internal/application/mods_host.go open)
- Ten built-in mods show in `/plugin`; `claude plugin list` shows four of them<br>source: [live] [live-captures.md#1.2](../../mods/live-captures.md#12-built-in-mods)<br>sxh: matching for nine of them, kept native in Go but listed and switched as `cc-plugin-<x>@builtin` (owner decision 2026-12-10; Privacy left out): internal/plugins/builtins.go Builtins, market SetEnabled, extensions bundled.go (plugin-authoring), tui/app/builtins.go; TestBuiltinEnableDisable, TestBuiltinPluginsSwitch. `claude plugin list`'s four is a gap (sxh plugin list shows none)
- There is no `/mods` command. `/plugin` opens with a header `N mods active · names`; disabling a mod there writes `enabledPlugins` and runs `/reload-plugins` when the menu closes. On the CLI, `claude plugin enable|disable|validate|test` work<br>source: [live] [live-captures.md#1.5](../../mods/live-captures.md#15-listing-enabling-disabling-reloading)<br>sxh: the `/plugin` header is matching (internal/tui/dialogs/plugins/builtin.go modsSummary, internal/tui/app/mods_plugin.go; TestBuiltinTabMatchesCapture, TestModsPluginHeader); the rest gap (area 1)
- Load, reload and failure rows are dim italic `∷` rows, worded differently for the dev-mods folder ("This mod is now loaded.", "This mod reloaded after a change to its files.", "This mod's change didn't load, so the earlier version is still running: …") and for `--plugin-dir` ("reloaded (3 hooks: …)", "reload failed, the previous version stays loaded:", "loaded (new in w2/)"). Headless `-p` prints a module that failed to load once on stderr<br>source: [live] [live-captures.md#1.4](../../mods/live-captures.md#14-transcript-lines-when-mods-load-reload-and-fail)<br>sxh: matching (internal/mods/host/host.go loaded, reloaded, reloadFailed, Drop, loadFailed; specs.go Watcher; TestReloadFailureKeepsPrevious, TestWatcherReloads); the rows reach the transcript as durable `mods.notice` events (internal/mods/render/session.go Sink; TestValidation, TestModsRoutes)
- Hot reload of the dev-mods folder starts when `/plugin-authoring` loads:
  - In auto mode, the first write turns mods on silently and starts a model turn with a notice.
  - In `default` mode it asks "Turn on the mods Claude writes in this session?", with "How does this work?", "Turn them on" and "Not now".

  source: [live] [live-captures.md#1.3](../../mods/live-captures.md#13-turning-hot-reloading-on-dev-mods-folder)<br>sxh: matching in the daemon (internal/application/mods_devmods.go devChanged, turnOn, applyOn; the skill arms the watch in extensions bundled.go renderBundled; dontAsk neither asks nor loads; TestModsDevModsAutoMode, TestModsDevModsAskInDefaultMode); the question dialog is matching (internal/tui/app/mods_dialog.go; TestModsHotReloadQuestion)
- `claude plugin validate` runs the static scan; the full grammar and its refusal texts are in the code study. A module the scan cannot read is refused<br>source: [code] [spec-from-code.md#2.9](../../mods/spec-from-code.md#29-the-static-scan-load-and-plugin-validate); [live] [live-captures.md#1.6](../../mods/live-captures.md#16-claude-plugin-validate)<br>sxh: matching (internal/modjs/scan.go, internal/plugins/validate_modules.go; TestScanRefusals, TestScanProbeSample, TestValidateModuleLines)

## The runtime

- Hooks modules run in one Bun Worker, the hooks worker; `CLAUDE_CODE_HOOKS_SAME_THREAD` runs them on the main thread instead.
  - Each module is a `node:vm` `SourceTextModule` in a hardened context, and `claude-code` is a synthetic module.
  - Values cross by clone and freeze.
  - Built-in mods run in a native host.
  - A lost worker is respawned.

  source: [code] [spec-from-code.md#2.1](../../mods/spec-from-code.md#21-process-model-and-isolation)<br>sxh: deviation proposed (one goja runtime per mod on its own goroutine in the daemon, supervised; [sxh-plan.md §1.3](../../mods/sxh-plan.md#13-process-model))
- Mods have no Node and no timers; everything outside the module goes through `$`. There is no sandbox: mods run with the person's permissions, and `$.fs`, `$.http` and `$.process` never ask, even for a read outside the workspace<br>source: [docs] [spec-from-docs.md#1.1](../../mods/spec-from-docs.md#11-where-mods-run-overviewwhere-mods-run); [live] [live-captures.md#3](../../mods/live-captures.md#3-runtime)<br>sxh: gap (areas 1 and 2)
- A hook gets 40 s of its own time in 2.1.339, which runs mod code without a JIT (10 s in a JIT build). A `.catch` gets a 15 s grace. Waiting on `next` or on `$` calls is free<br>source: [docs] [spec-from-docs.md#3.4](../../mods/spec-from-docs.md#34-failure-eventshandle-a-hook-that-fails-referencelimits); [code] [spec-from-code.md#2.5](../../mods/spec-from-code.md#25-limits-and-timeouts-hookbudget-dts7838-7906)<br>sxh: matching (internal/mods/host/chain.go invoke with jsrt.Budget, paused during next and $ calls; CatchGrace; TestBudgetAndWatchdog, TestCatchFailClosedAndAfterNext)
- A hook that throws is skipped, with one dim "… hook skipped: threw Error: …" row, and what is beneath it runs. A loop that never yields crashes the worker, and the mod is unloaded ("probe was unloaded: it crashed the hooks worker", between 21 s and 61 s) until its next file save<br>source: [live] [live-captures.md#3](../../mods/live-captures.md#3-runtime); see M1 and M4 in [../../mods/README.md](../../mods/README.md)<br>sxh: matching (internal/mods/host/chain.go callHook, host.go hookFailed and crashed, mod.go jobFailed with the 45 s watchdog; TestThrowSkipsAndBeneathRuns, TestBudgetAndWatchdog). Mods run in the daemon's process (owner decision 2026-12-10): a job whose heap growth passes Config.MemoryLimit is unloaded with the same row (internal/mods/host/memguard.go; TestMemoryGuardUnloadsRunawayMod)
- `console.log` and `console.error` go only to the debug log, as `[plugin] console.log: …`; `$.ui.log` draws a `∷` row<br>source: [live] [live-captures.md#3](../../mods/live-captures.md#3-runtime)<br>sxh: matching (internal/mods/host/mod.go start: console to the debug log as `[plugin] console.log: …`); `$.ui.log` draws a durable `mods.log` row (internal/mods/nouns/ui.go, internal/mods/render/surface.go Log; TestSurfaceCalls)
- `$.store` lives in `<CLAUDE_CONFIG_DIR>/plugins/store/<name>_inline-<hash>.json`. It outlasts sessions and is shared across every way of loading the same mod name. `$.state` survives a reload and a crash; `/clear` resets it<br>source: [live] [live-captures.md#3](../../mods/live-captures.md#3-runtime)<br>sxh: matching (internal/mods/host/core_nouns.go: StoreFile, state store kept across Reload and crash, Host.ResetState for /clear; TestStateHelpersAndStore). In sxh `/clear` makes a new session, whose host starts with an empty `$.state` (internal/application/mods_host.go)
- `claude plugin test` runs `*.test.ts(x)` with `claude-code/testing` (`test`, `expect`, `mock`, `tier`). Output is in Bun's reporter format, `(pass) name [ms]` and `Ran N tests across M files.`, and it exits 1 on a failure<br>source: [docs] [spec-from-docs.md#7](../../mods/spec-from-docs.md#7-testing-mods-test); [code] [spec-from-code.md#2.8](../../mods/spec-from-code.md#28-tests); [live] [captures/plugin-test-tool-calls.txt](../../mods/captures/plugin-test-tool-calls.txt)<br>sxh: matching (internal/mods/host/testing.go, testing.js, internal/mods/testkit; TestPluginTest; `$.ui.mount` and its handle: internal/mods/render/mount.go, TestMountInPluginTest, TestAskInputSelectAudio)

## Hooks and events

- Each hook is `($, e, next)` and forms a middleware chain: it observes (`next(e)`), rewrites (`next(copy)`) or answers (returns without calling `next`).
  - Matchers take a value, an array, a RegExp or `{plugin}`, and globs such as `classic.*`, `ui.*` or `*`.
  - `next` has the properties `origin`, `called`, `error`, `signal`, `event` and `to`.

  source: [docs] [spec-from-docs.md#3](../../mods/spec-from-docs.md#3-hooks-the-on-function-next-matchers-order-failure)<br>sxh: matching (internal/mods/host/matcher.go, events.go ParsePattern, chain.go nextJS; TestTiersMatchersAndGlobs, TestCatchFailClosedAndAfterNext, TestToolCallExample)
- Five tiers, outermost first: `prepend`, `user`, `append`, `builtin`, `core`. Order within a tier is open (O7)<br>source: [code] [spec-from-code.md#1.5](../../mods/spec-from-code.md#15-load-order); [docs] [spec-from-docs.md#3.3](../../mods/spec-from-docs.md#33-order-of-mods-eventsthe-order-mods-run-in)<br>sxh: matching (internal/mods/host/host.go chain sorts by tier, then load order, then on order; TestTiersMatchersAndGlobs)
- There are 64 engine events, 86 op events (every `$` call can be hooked by its own name) and 36 `classic.*` events<br>source: [code] [api-surface.md](../../mods/api-surface.md), [event-shapes.md](../../mods/event-shapes.md)<br>sxh: gap (areas 1 to 4)
- `$` has 24 namespaces with 117 members; the docs describe only part of them<br>source: [code] [api-surface.md](../../mods/api-surface.md); [docs] [spec-from-docs.md#12.3](../../mods/spec-from-docs.md#123-in-the-shipped-types-but-not-in-the-docs)<br>sxh: gap (areas 1 to 4)

## Surfaces on the terminal

- **Element tables:** `ui.resolve` runs at load, once per surface, component and plugin; a hook restyles an element (or leaves one out, drawn as a fragment) for every other plugin, never its own, and `$.ui.resolve(e)` hands out the result<br>source: [code] d.ts `ui.resolve`, `$.ui.resolve`; bundle<br>sxh: matching on the terminal (internal/mods/render/resolve.go; TestResolveHooks)
- **Toast:** in fullscreen, a rounded dim box at the top right of the transcript, with the plugin name in grey. In classic, or with `place: 'bar'`, it is a right-aligned grey line<br>source: [live] [live-captures.md#2.1](../../mods/live-captures.md#21-toast-uitoasttext), captures `04-probe-toast`, `05-probe-bar`<br>sxh: matching in fullscreen (internal/tui/mods/surfaces.go ToastBox, internal/tui/app/mods_view.go modsOverlay, mods_state.go modsBar; TestModsToastBoxTopRight, TestModsBarToast; sxh has no classic renderer); the daemon side (`$.ui.toast` with `place`, `key`, `priority`, `undefined`, as `mods.toast`) is matching (internal/mods/nouns/ui.go; TestSurfaceCalls)
- **Status entry:** one yellow `⚠ <plugin>: text` row per plugin under the prompt<br>source: [live] [live-captures.md#2.2](../../mods/live-captures.md#22-status-line-entry-uistatustext)<br>sxh: matching (internal/tui/mods/surfaces.go StatusRow, internal/tui/app/mods_view.go modsUnderPrompt; TestModsStatusRows); the daemon side (`mods.status`, one per plugin, gone on unload) is matching (internal/mods/render/surface.go Status, session.go OnChange; TestSurfaceCalls)
- **Band above the prompt:** a row with a `[-]` mark at the right end, and one blank row before the prompt in fullscreen. A focused Button is bold and reversed<br>source: [live] [live-captures.md#2.3](../../mods/live-captures.md#23-band-above-the-prompt-uirender-aboveprompt)<br>sxh: matching (internal/tui/mods/surfaces.go BandRows, draw.go; internal/tui/app/mods_view.go modsBandRows, mods_keys.go; TestModsBand, TestDrawBandRow)
- **Pane:**
  - From 110 columns up it is docked on the right. The transcript keeps at least 70 columns and takes about 55%, and the pane body is at most 89.
  - The title is not drawn; there is only a `✕` on the first row, over dark grey, and a separator that turns light blue when focused.
  - Below 110 columns, and always in classic, it is an inline rounded box with the `✕` in the top border.
  - `ctrl+x tab` cycles prompt → band → pane, and `ctrl+x x` closes the focused pane.

  source: [live] [live-captures.md#2.4](../../mods/live-captures.md#24-pane-uiopen--uirender-pane)<br>sxh: matching in fullscreen (internal/tui/mods/surfaces.go DockSplit, DockRows, InlinePane; internal/tui/app/mods_view.go, mods_keys.go; TestModsDockedPane, TestModsInlinePane, TestModsUnaskedPaneWaits); the daemon side (seating at 144 columns unasked, 110 for an id the person opened before, kept across sessions in `pluginPanes.asked` until closed by hand) is matching (internal/mods/render/surface.go Open, panememory.go; TestPanesAndPlaced, TestPaneAskedAcrossSessions)
- **A mod's command:** its output row is prefixed `<plugin>: `<br>source: [live] [live-captures.md#2.6](../../mods/live-captures.md#26-slash-command-commandregister--commandrun)<br>sxh: gap (area 2)
- **A mod's tool:**
  - The model sees it as `mcp__<mod>__<tool>` in the top-level tools list, served by an in-process MCP server on 127.0.0.1, and `/plugin` lists that server as "<mod> MCP".
  - Each call asks for permission, titled "<mod> — <Tool> (MCP)".
  - Its `result` must be a string, a content-block array or absent; anything else is refused, and the refusal goes to the model (M2).

  source: [live] [live-captures.md#2.7](../../mods/live-captures.md#27-tool-registered-by-a-mod-toolregister)<br>sxh: gap (area 2)
- **Tool-call hooks:**
  - A `tool.call` deny shows `Error: …` and goes to the model as a `tool_use_error`.
  - A `classic.PreToolUse` ask opens "Hook PreToolUse:Bash requires confirmation".
  - A PreToolUse deny shows "Not run · permission denied / Reason: …".

  source: [live] [live-captures.md#2.8](../../mods/live-captures.md#28-hooks-on-tool-calls)<br>sxh: gap (area 2)
- **`prompt.submit`:** a rewrite shows in the transcript and on the wire<br>source: [live] [live-captures.md#2.9](../../mods/live-captures.md#29-prompt-rewrite-promptsubmit)<br>sxh: matching (internal/application/mods_prompt.go modsPromptSubmit, turns.go TurnSubmitWith; TestModsPromptSubmitRewriteAndContext)
- **`$.theme.set` on the terminal:** it answers `isDrawn: false` ("no attached desktop or mobile client draws themes yet"). The context menu, `Svg`, `Shader` and `Backdrop` are for the Desktop and mobile apps only<br>source: [live] [live-captures.md#2.11](../../mods/live-captures.md#211-theme-themeset); [docs] [spec-from-docs.md#6.6](../../mods/spec-from-docs.md#66-backdrops-and-shaders-desktopmobile-interfaceput-a-backdrop-behind-the-conversation-animate-a-backdrop-with-a-shader)<br>sxh: not applicable (no Desktop or mobile client); `isDrawn: false` with Claude Code's reason is matching (internal/mods/nouns/theme.go, internal/mods/render/surface.go SetTheme; TestSurfaceCalls)

## Security

- The built-in guard `sec-default@builtin` loads when there are managed settings, a `managed-mcp.json`, or a Team/Enterprise login. Its options are `allowManagedModsOnly` and `allowModsToOverrideDenyRules`. Organizations add mods with `prependPlugins` and `appendPlugins`; policy mods use `plugin.register`<br>source: [docs] [spec-from-docs.md#9](../../mods/spec-from-docs.md#9-security-model)<br>sxh: gap (area 1; the managed keys join sxh's managed settings, [sxh-plan.md §6.1](../../mods/sxh-plan.md))

## Changed in 2.1.340 and 2.1.341 (checked 2026-12-10)

From [diff-2.1.339-2.1.341.md](../diff-2.1.339-2.1.341.md) and the side-by-side captures in [captures/cc-2.1.341/](../captures/cc-2.1.341/).

- 2.1.341: same API surface (no `$` member, engine event, op event, `classic.*` event, render site or element added or removed). The written type file says `// Written by Claude Code 2.1.341.`<br>source: [dts-claude-code.diff](../captures/cc-2.1.341/dts-claude-code.diff)<br>sxh: the shipped copy is 2.1.339's
- 2.1.341: `attribution.text` raises only `commit` and `pr` (`exemption` and `remedy` are no longer raised)<br>source: dts diff<br>sxh: gap
- 2.1.341: the `policy` settings read also holds `managedTiers` (highest first) and `administratorPolicy`; a fill element's surrounding Boxes ignore `height`, `minHeight`, `position`, `flexWrap` and percentage heights; effort on the model frame is absent when fixed; `$.http` "compresses" request bodies<br>source: dts diff<br>sxh: gap
