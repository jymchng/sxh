# Claude Code mods: what the official documentation says

Source: Claude Code's public documentation at <https://code.claude.com/docs/>,
fetched 2026-12-10 (the `.md` variants of each page). This file is a
condensed, cited account for implementing mods in sxh. Citations use the
short form `[page#section]`, where `page` is one of:

| Short name | URL |
| :- | :- |
| overview | https://code.claude.com/docs/en/plugins/mods/overview |
| create | https://code.claude.com/docs/en/plugins/mods/create |
| reference | https://code.claude.com/docs/en/plugins/mods/reference |
| interface | https://code.claude.com/docs/en/plugins/mods/interface |
| gallery | https://code.claude.com/docs/en/plugins/mods/gallery |
| events | https://code.claude.com/docs/en/plugins/mods/events |
| api | https://code.claude.com/docs/en/plugins/mods/api |
| test | https://code.claude.com/docs/en/plugins/mods/test |
| troubleshoot | https://code.claude.com/docs/en/plugins/mods/troubleshoot |
| admin | https://code.claude.com/docs/en/plugins/mods/admin |
| changelog | https://code.claude.com/docs/en/changelog |

The docs say the authoritative list of every event, method and prop is the
type declarations file `mods/types/claude-code.d.ts` in
github.com/anthropics/claude-code, and the copy Claude Code writes into a
mod's `.claude-plugin/types/` [reference#look-up]. The prose pages document
the common subset plus behaviour the types cannot express (ordering, limits,
trust, versions). No page labels any part of the API "stable", "preview" or
"experimental"; stability is expressed only as minimum versions ("requires
Claude Code v2.1.N or later"). The only early-access marker is the retired
`CLAUDE_CODE_ENABLE_FUNCTION_HOOKS` variable [overview#turn-mods-on-or-off].

## 1. What a mod is

- A mod is a **plugin** "that changes how Claude Code looks and behaves",
  made of JavaScript or TypeScript event handlers. Claude Code calls a handler
  when an event happens (tool call, submitted prompt, part of the interface
  being drawn); the handler can watch, change, or take over the event
  [overview, intro].
- Vocabulary: "hook" on the mod pages means a mod's handler; the settings-file
  kind (shell command / HTTP / prompt) is a "settings hook" [overview, NOTE].
- What only a mod can do [overview#what-a-mod-can-do]: draw an interactive
  interface (pane beside the transcript, band above the prompt, tabs, buttons,
  text fields); redraw Claude Code's own interface (a tool call's row, the
  spinner); step into a tool call or request (hold it while asking the user,
  answer it without running the tool, route one request to another model);
  run code on a `/command` with no Claude turn, even while Claude is working;
  share data between hooks through module variables.
- Every effect outside the module's own code (drawing, commands, model calls,
  files, processes, network) goes through the mods API `$`. "A hook has no
  other way to do those things, which is why Claude Code can list what a mod
  does before you install it" [overview#what-a-hook-can-do-with-an-event].
- The three things a hook can do: **observe** (return `next(e)`), **rewrite**
  (call `next` with a changed copy), **answer** (return a result without
  calling `next`) [overview#what-a-hook-can-do-with-an-event; events#how-a-hook-handles-an-event].
- Comparison table [overview#compare-mods-settings-hooks-skills-and-mcp-servers]:
  a mod is "functions in a plugin that Claude Code calls in its own process";
  it can change tool calls, prompts, commands, turns and what the interface
  draws; it is the only one of mod / settings hook / skill / MCP server that
  can draw. A plugin can ship a mod beside skills and MCP servers.

### 1.1 Where mods run [overview#where-mods-run]

Hooks run whatever provider serves the model (Bedrock, Agent Platform,
Foundry).

| Where | Hooks run | Drawing appears |
| :- | :- | :- |
| `claude` in a terminal (incl. editor terminals, JetBrains plugin) | yes | yes |
| Desktop app Code tab (not WSL/SSH) | yes | yes, except terminal-only elements |
| Desktop WSL session | no (no plugins in WSL) | no |
| Desktop SSH session, mod installed locally only | no | no |
| VS Code extension chat panel | yes | yes, extension >= 2.1.299 (>= 2.1.304 when feature flags are not fetched, e.g. Bedrock) |
| `claude -p` and the Agent SDK | yes | no |
| Remote Control | yes, on the local machine | in the local terminal |
| Cloud session | yes, if the plugin reaches it | not in every session |

"A mod that draws can check which app it's running in, and fall back to a
line in the transcript or a command's text reply where nothing draws."

### 1.2 Versions and turning mods on or off [overview#turn-mods-on-or-off]

- Mods are **on by default**. Terminal needs v2.1.287+; the Desktop app's
  bundled Claude Code needs v2.1.286+. `CLAUDE_CODE_ENABLE_FUNCTION_HOOKS`
  (early access) is ignored from v2.1.287, so `=0` no longer turns mods off.
- Off switches:
  - one mod: disable or uninstall its plugin in `/plugin` → Installed;
  - every installed mod for one session: `--safe-mode` (also disables other
    customizations); `--bare` also stops them [create#sessions-where-a-mod-claude-writes-cant-load];
  - every installed mod always: `"disableAllHooks": true` in
    `~/.claude/settings.json` (also stops settings hooks and the custom status
    line; organization-managed items keep running);
  - organizations: `allowManagedModsOnly` and more (section 10).
- `disableAllHooks` and `allowManagedModsOnly` stop the mod but leave the rest
  of its plugin (skills, commands, agents, MCP servers) loaded.
- `/plugin` shows a dim line under the tabs: `1 mod active · first-mod`
  (names of loaded mods; built-in mods omitted) [overview#see-which-mods-a-session-loaded].
- `disableAllHooks`, `--bare` and `--safe-mode` do **not** stop built-in mods
  [overview#mods-built-into-claude-code].

### 1.3 Built-in mods [overview#mods-built-into-claude-code]

Shown on the **Built-in** tab of `/plugin` (v2.1.333+; before that on
Installed). Listed:

| Name | What it does | Off switch |
| :- | :- | :- |
| `cc-plugin-agents-md` | loads `AGENTS.md` as project instructions (has a `userConfig` option) | disable in `/plugin`, or choose instruction files |
| `cc-plugin-diff` | takes over `/diff` and draws its pane (interactive terminal only); buttons bound to keyboard actions, scrolling handled by the mod | disable; built-in `/diff` answers instead |
| `cc-plugin-plugin-authoring` | gives Claude the `plugin-authoring` skill | disable |
| `cc-plugin-sec-default` | the built-in guard (section 10) | cannot; admins order it |
| `cc-plugin-telemetry` | sends analytics records some mods log; adds methods other mods call and ships their types | disable, or turn analytics off (`DISABLE_TELEMETRY`) |
| `cc-plugin-you-should-know` | side agent shows a note above the prompt | off until turned on |
| `cc-plugin-easel` | gives Claude a chart-drawing tool; auto-draws charts under MCP results in a time-series format (e.g. Prometheus range query) | disable; "Auto charts" in `/config` stops only auto charts. Needs claude.ai subscription, v2.1.321+ (Team/Enterprise v2.1.326+), macOS or Linux outside WSL |

Built-in mods' sources (diff, agents-md, sec-default, telemetry) are public in
the `mods/` directory of github.com/anthropics/claude-code, each with hooks
module and tests [overview#read-the-source-of-built-in-mods]. Sample mods
(`token-weather`, `blast-radius`, `replay-theater`) are in
github.com/anthropics/claude-code-playground under `claude-code/mods`
[overview#try-a-sample-mod].

## 2. Files, manifest and loading

### 2.1 Layout [reference#files; overview#how-a-mod-works]

```text
first-mod/
├── .claude-plugin/plugin.json   required; mods add no required fields
└── hooks/
    ├── hooks.json               required: { "modules": ["./register.js"] }
    └── register.js              the hooks module
```

| File | Required | Contents |
| :- | :- | :- |
| `.claude-plugin/plugin.json` | yes | plugin manifest; no mod-specific required fields |
| `hooks/hooks.json` | yes | `modules`: array with **one** path relative to this file. May also hold settings hooks under `hooks`. Having `modules` "is what makes the plugin a mod" [create step 3] |
| hooks module | yes | ES module exporting `register(on, options)`; extensions `.js .mjs .cjs .jsx .ts .mts .cts .tsx` |
| `types/index.d.ts` (or the manifest's `types` path) | when using `$.state` or adding a namespace to `$` | declares `PluginState` and added namespaces; omitting `types` in the manifest needs v2.1.299+ |
| `*.test.ts` / `*.test.tsx` | no | tests for `claude plugin test` |

- `register(on, options)`: `options` holds the values of the manifest's
  `userConfig` fields with defaults filled in [reference#files].
- No Node.js, bundler or build step needed: Claude Code loads `.js` and `.ts`
  directly [create, intro].
- Generated types: when a mod is loaded from `--plugin-dir` in an interactive
  session, or was written by Claude, Claude Code writes
  `.claude-plugin/types/` with `claude-code/index.d.ts` (all events, `$`
  namespaces, elements per surface), `claude-code-tools/index.d.ts` (built-in
  tool inputs/results so `e.tool === 'Bash'` narrows), `claude-code-mcp/index.d.ts`
  (session MCP tool inputs, refreshed on hot reload), one
  `<plugin>/index.d.ts` per plugin in `dependencies`, and `tsconfig.json`; it
  adds a root `tsconfig.json` extending it if the mod has none
  [create#get-type-definitions-for-your-version].
- The plugin `name` fails validation if it looks like Anthropic's own (e.g.
  starts with `claude-`) [create#share-your-mod].

### 2.2 Static analysis rules [create#check-what-claude-code-reads-from-your-mod]

`claude plugin validate <dir>` checks the manifest and runs the same static
analysis on the module source that loading does. Output lines:

```text
  ❯ ./register.js hooks: session.start, tool.call, command.run{command=tally}, ui.render{component=Spinner}
  ❯ ./register.js calls: $.command.register, $.ui.invalidate

✔ Validation passed
```

Also `env reads:` / `env writes:`, `state reads:` / `state writes:`, and one
line per gating hook, e.g. `gating hook without .catch: tool.call`. Rules,
with their error texts:

- Every `$` call written in full (`$.store.get('notes')`); no aliasing,
  destructuring or computed index of `$` or a namespace:
  `$.ui is used as a value`.
- Event name in `on` must be a string literal:
  `the event name passed to on() is not a string literal`.
- No second `on` binding inside `register`: `"on" is declared again (shadowed)`.
- Imports only by relative path inside the plugin directory; the one bare
  import allowed is `claude-code` (types and a few helpers).
- No dynamic `import()`:
  `a dynamic import(); a hooks module imports its own files with an import declaration`.
- ES modules only (`import`, not `require`).
- Unknown events: `"tool.calls" is not an event`; but a typo like `tol.call`
  passes validation and then the mod does not load.
- `$` may be passed to a top-level function in the hook's file (reported as
  `$.store.get (via loadNotes)`), to `$.state`'s `read`/`update` functions,
  and (v2.1.299+) to a `function`-keyword function exported from another of
  the mod's files. Passing `$` to a method or an inner function fails; an
  imported arrow function fails with
  `a name bound to a function expression, outside the hook's own file`
  [create#pass--to-your-functions].
- Registering the same event twice with no matcher fails load:
  `on("session.start") is registered twice without a matcher` [events#filter-which-events-a-hook-handles].
- Limit: 2,000 nested scopes in one file [reference#limits].

### 2.3 Loading, install, hot reload

- Install like any plugin: `/plugin install token-chart@your-org` or
  `claude plugin install token-chart@your-org`; after a shell install while a
  session is open, `/reload-plugins` [overview#install-or-update-a-mod].
- `claude --plugin-dir ./first-mod` loads a directory for one session
  [create step 5]; `claude -p "/tally" --plugin-dir ./first-mod` runs a mod
  command non-interactively.
- Hot reload: in an interactive `--plugin-dir` session, editing the module
  reloads it; a transcript line says `first-mod` reloaded and lists its hooks;
  `register` runs again so module variables reset; `session.start` runs again
  on each reload [create step 7, #how-the-example-mod-works].
- Develop against the directory with `--plugin-dir`, not an installed copy.
- A `--plugin-dir` directory and the dev-mods folder are **protected paths**:
  in `default`/`acceptEdits`, each edit by Claude needs approval
  [create#change-a-mod-with-claude].

### 2.4 Mods Claude writes (dev mods) [create#ask-claude-for-a-mod]

- Claude uses the built-in `plugin-authoring` skill (also `/plugin-authoring`).
- Files go to `~/.claude/dev-mods/<session-id>/<mod-name>/`.
- On the first file save Claude Code asks whether to **enable hot reloading**
  for the session: "Turn them on" (the session's mods load at turn end and
  reload at the end of each turn that changes their code; the answer lasts
  for the session, including resume) or "Not now" (files stay; they load the
  next time that session starts).
- No question, loads silently: `auto` and `bypassPermissions` modes; resumed
  sessions (interactive or `-p`) load the mods already in their folder.
- Never loads, no question: `dontAsk` mode; a `claude -p` run in
  `default`/`acceptEdits` that writes the mod; untrusted workspace; `--safe-mode`,
  `--bare`, `disableAllHooks`, or managed settings that block it.
- Check with `/plugin` → Installed. A transcript line starting with the mod's
  name says when a change did not load (see troubleshoot).
- The folder is deleted once older than `cleanupPeriodDays`; copy the mod out
  and use `--plugin-dir` to keep it [create#use-the-mod-in-other-sessions].

## 3. Hooks: the `on` function, `next`, matchers, order, failure

### 3.1 Signature and chain [events#how-a-hook-handles-an-event; create#how-the-example-mod-works]

- `on(eventName, handler)` or `on(eventName, matcher, handler)`; returns a
  registration with `.catch(handler)`.
- `handler($, e, next)`: `$` = mods API, `e` = the event input as plain data,
  `next` = the next handler. Hooks on one event form a **middleware chain**;
  the last `next` reaches Claude Code's own behaviour. `next(e)` resolves to
  the result.
- `next` also carries properties the docs name: `next.origin`
  (`{ plugin, tier }`; `{ plugin: 'engine', tier: 'core' }` for Claude Code's
  own actions), `next.called`, `next.error.kind` (`'throw'`, `'timeout'`, ...)
  in a `.catch`, `next.signal` (an `AbortSignal` aborted when the event is
  abandoned, e.g. the user interrupts), `next.event` (the event name, useful
  with wildcards), `next.to` (skip other mods' hooks; only for mods in the
  `prepend` or `append` tier) [events; api#stop-background-work; reference#skip-other-mods-hooks-with-nextto].
  The reference says "search `type Next<`" for the full list.
- Streaming events (e.g. `turn.step`) take an **async generator** hook:
  `const result = yield* next(e)` forwards streamed pieces and evaluates to
  the finished result [events#follow-a-turn].

### 3.2 Matchers [events#filter-which-events-a-hook-handles]

- An object whose fields are compared with the event's; all must match. A
  field value may be a literal, an array of allowed values, or a RegExp.
- Wildcard event names: `'classic.*'` (every settings hook event), `'ui.*'`,
  `'*'` (most events, not telemetry).
- Hooking **other mods'** drawings and controls needs `plugin` in the matcher
  (`{ plugin: 'other-mod' }` without marketplace, or `{ plugin: '*' }`).
  Without it, hooks on `ui.press`, `ui.input`, `ui.select`, `ui.focus` do not
  run for other mods' controls, and a `ui.render` hook skips other mods'
  panes and above-prompt rows. A wildcard with no matcher (`on('*')`,
  `on('ui.*')`) still runs for every mod; a wildcard with a matcher needs
  `plugin` too. `{ plugin: '*' }` needs v2.1.323+ (before: no-`plugin` ran
  for every mod; workaround `{ plugin: /./ }`).
- `tool.check` matcher may include `isReadOnly: true`; `isReadOnly: false`
  never matches (the field is absent rather than false) [events#filter-a-toolcheck-hook-by-whether-the-call-is-read-only].
- Same event twice without a matcher is a load error (2.2).

### 3.3 Order of mods [events#the-order-mods-run-in]

The first mod is outermost (sees the event first and the result last, and
decides whether the others run). Chain order:

1. built-in guard `sec-default@builtin` (when it loads), then mods in managed
   `prependPlugins`, then other mods that count as the organization's and are
   not in `appendPlugins`;
2. mods the user installs (a mod runs before the mods it lists in
   `dependencies`);
3. mods in `appendPlugins`;
4. other built-in mods.

Within one module, hooks run in `on` call order.

Settings `PreToolUse` hooks: managed ones run **before** the first mod's
`tool.call` hook (a managed block means no mod `tool.call` hook runs); all
other settings/plugin `PreToolUse` hooks run after the last mod calls `next`,
as part of Claude Code's own behaviour (a mod that answers without `next`
prevents them; a mod that calls `next` sees their decision in the result).
`tool.check` fires after `PreToolUse` hooks.

### 3.4 Failure [events#handle-a-hook-that-fails; reference#limits]

- A hook that throws, times out, or returns the wrong shape (with no
  `.catch`): if it failed **before** calling `next`, it is skipped and the next
  handler runs in its place; if **after** `next` resolved, that result stands.
  A `ui.render` hook whose tree does not validate counts as wrong shape.
- One line names mod, event and reason: `my-mod: tool.call hook skipped: threw Error: boom`.
- `.catch(handler)` receives the same event; `next.called` tells whether the
  hook had already called `next` (then `next(e)` returns that result without
  re-running); `next.error.kind`. Fail-closed refusals per event:
  `tool.call` → `{ deny }`, `prompt.submit` → `{ drop }`, `config.set` →
  `{ deny }`, `tool.check` → `{ decision: 'deny', reason }`,
  `plugin.register` → `{ refuse }` (the last two hold even after `next`
  resolved). If the `.catch` itself fails, the hook is skipped as if it had
  no handler.
- Time limits: hook own execution time 40 s (v2.1.339+; 10 s before), not
  counting time inside `next` or `$` calls other than `$.clock.sleep`;
  `prompt.edit` 50 ms; all `ui.key` hooks for one key press 50 ms combined;
  `.catch` 15 s (v2.1.339+; 1 s before). Time waiting inside `$.ui.ask` does
  not count; time awaiting your own promise does.

## 4. Events

The prose documents these events (the full list is in the `.d.ts`):

### 4.1 Lifecycle

| Event | Facts |
| :- | :- |
| `session.start` | Fires when the session starts, before the first prompt, and **again on each reload**. Claude Code waits for it before the first prompt, so register commands and tools here [api#add-a-command-or-a-tool; create]. |
| `session.end` | All `session.end` hooks together get the SessionEnd hook budget (1.5 s default), counted from when settings `SessionEnd` hooks finish [reference#limits]. |
| `plugin.register` | Fires when a mod registers (admin policy mods). Return `{ refuse: reason }`; on v2.1.326+ the other mod's whole plugin stays out. `$` calls in it wait at most 10 s, not counting `$.ui.ask` [events; reference#limits; admin]. |
| `engine.create` | Where a mod adds a namespace to `$` (see 5.13) [reference#namespaces-you-add]. |
| `agent.spawn` | A subagent or agent-team teammate is about to start; `next({ ...e, model })` picks its model. Also fires (v2.1.299+) when a finished/stopped subagent is resumed (e.g. by SendMessage): then `e.resume = { agentId }`; return `{ deny: reason }` to refuse (SendMessage result reads `a plugin declined the resume:` + reason); changes passed to `next` on a resume are ignored [reference#subagent-starts]. |
| `telemetry.log` | A telemetry record is about to be logged. Must be registered with `{ to: 'collector' }` or `claude plugin validate` fails; not matched by `'*'`. Under the guard, runs only for organization mods (v2.1.328+) [reference#telemetry]. |

### 4.2 Tool calls

- **`tool.call`** [events#guard-or-change-a-tool-call]: fires when Claude Code
  is about to run a tool, including subagent calls and MCP tools. `e.tool` is
  the name; the tool's arguments are fields of `e` (`e.command`,
  `e.file_path`). `next(e)` runs the permission check and then the tool.
  Returns: `next(e)` (pass), `next(changed)` (rewrite), `{ deny: reason }`
  without `next` (Claude reads it as the tool result; no permission prompt),
  `{ result }` without `next` (answer in the tool's place; for built-ins use
  the tool's own result shape), call `next` twice (retry), `{ deny }` after
  `await next(e)` (withhold the result; nothing undone; prefixed by a note
  like `Bash ran, and a plugin withheld its result:`). The result has
  `deny` or `isError` when refused/failed.
- **`tool.check`** [events#approve-or-refuse-a-tool-call-before-the-user-is-asked]:
  the permission decision. `e.input` holds the arguments. `await next(e)`
  gives Claude Code's decision `{ decision: 'allow'|'ask'|'deny', ... }` with
  no prompt shown while it runs. Return your own `{ decision, reason }`.
  Fires after `PreToolUse` hooks, before the permission prompt, the auto-mode
  classifier, or a `PermissionRequest` hook. In plan mode, for non-read-only
  calls, the hook can tighten but not loosen. `e.isReadOnly` (v2.1.304+) is
  `true` when the tool reports the call read-only (Read, Grep, Glob,
  WebSearch always; Bash when the built-in read-only check passes; MCP when
  `readOnlyHint` is true; WebFetch and Agent also report read-only), else
  absent.
- **`tool.describe`**, **`tool.offer`** [reference#send-a-changed-...]:
  change a tool's description / whether it is offered. After
  `$.ui.invalidate('tool.describe')` return `{ description, breakPromptCache: true }`;
  after `$.ui.invalidate('tool.offer')` return `{ isOffered, breakPromptCache: true }`
  (v2.1.331+). `breakPromptCache` needs v2.1.321+.
- Tool calls the API runs itself (server tools such as the advisor) fire no
  `tool.call`/`tool.check`; see `result.serverToolUses` on `turn.step`.

### 4.3 Prompts and what Claude reads

- **`prompt.submit`** [events#rewrite-or-add-to-a-prompt]: `e.text`;
  `next({ ...e, text })` rewrites (transcript and history show the new text);
  `next({ ...e, context: [...(e.context ?? []), extra] })` adds text only
  Claude reads, after the prompt; `{ drop: reason }` without `next` stops it
  (text returns to the input, user sees `Prompt dropped by a hook:` +
  reason). A drop after `next` was answered fails the hook
  (`a drop after its next() was answered`). Not fired for the `/command` of a
  skill with `context: fork`. `e.command` is set for slash commands
  (v2.1.299+); hooks rewriting `text` should skip those. Drop reason limit
  4,096 chars (cut, v2.1.292+).
- **`prompt.edit`**: exists, with a 50 ms hook limit [reference#limits]. No
  prose description.
- **`prompt.section`** (each system prompt section), **`prompt.context`**
  (context sent with the first message), **`skill.prompt`** (a skill's text;
  `e.pluginName`, `e.path` v2.1.299+) [events#change-system-prompt-context-or-skill-text].
  To change a section mid-conversation: `$.ui.invalidate('prompt.section')`
  and return `{ text, breakPromptCache: true }`; without the flag Claude keeps
  the saved text until a new conversation or compaction; the change reaches
  Claude next turn and the prompt cache restarts [reference#send-a-changed-system-prompt-section...].

### 4.4 Commands and configuration

- **`command.run`** [api#add-a-command]: `e.command`, `e.args` (text after the
  name, or `''`). Answer with `{ text }` (printed after the plugin's name and
  read by Claude), `{}` (print nothing), `{ text, isTextDisplayOnly: true }`
  (Claude does not read it; needs no `next` call, no `immediate`, v2.1.326+),
  `{ exitCode: 0..255 }` for `claude -p "/cmd"` (command must be the whole
  prompt; ignored with `--output-format stream-json`). Change args with
  `next({ ...e, args })`.
- **`config.set`**: guardable with `{ deny: reason }` (reason limit 4,096)
  [events#handle-a-hook-that-fails; reference#limits]. No prose description.
- **`settings.read`** [events#change-or-refuse-a-settings-read]: fires for a
  mod's `$.settings.read` and (v2.1.304+) for Claude Code's own merge (after
  the session's mods load, again when settings or plugins change). Fields:
  `e.layers` = `[{ source, settings }]` lowest precedence first among
  `plugin, user, project, local, flag, policy` (empty in `claude plugin test`);
  `e.source` when a mod asked for one source. `next(e)` → `{ value }` or
  `{ deny }`. Return `{ value }` (replaces each changed key's whole value if
  it fits the key's schema; build it from `next`'s value since omitted keys
  become unset; per-source keys such as `env` are unaffected) or
  `{ deny: reason }` (session keeps pre-hook merge; the mod's call rejects with
  `<calling mod>: $.settings.read: <reason>`). `next.origin` tells Claude
  Code's read (`engine`/`core`) from a mod's. Under the guard it may be
  skipped for user mods (debug log `settings.read bypassed by cc-plugin-sec-default`).

### 4.5 Turns [events#follow-a-turn]

| Event | When | Fields / returns |
| :- | :- | :- |
| `turn.start` | a turn begins | `e.turnId`; `e.agentId` for a subagent (v2.1.299+). Observe. |
| `turn.step` | about to send one model request (several per turn) | async generator; `yield* next({ ...e, model })` reroutes (aliases resolved from v2.1.309); can answer without calling the model. `result.usage` = `input_tokens`, `output_tokens`, `cache_read_input_tokens`, `cache_creation_input_tokens`, plus `model`; `result.serverToolUses` (v2.1.290+). `e.agentId` for subagents. |
| `turn.complete` | turn ended (incl. interrupted) | `e.isAborted`, `e.reason` in `answer|aborted|refusal|error`, `e.answer`, `e.durationMs`, `e.usage`, `e.agentId`. In the main conversation return `{ text }` to show a line under the answer. |

### 4.6 Messages between sessions [api#send-and-receive-messages-between-sessions]

| Event | When | Fields |
| :- | :- | :- |
| `session.receive` | a message arrives, before Claude reads it | `e.text`, `e.origin.kind` (`peer`, `peer-send-message`, `task-notification`, `scheduled-trigger`); return `{ consumed: reason }` to hide it from Claude |
| `session.send` | a message is about to leave (SendMessage tool or a mod) | `e.to`, `e.text`, `e.origin.kind` = `model` or `plugin` |

Messages refused by the session's inbound policy never reach the hook;
messages held for approval do. `next(e)` rejects when not delivered. The
sender's name is sender-supplied; do not trust it.

### 4.7 Settings hook events [events#handle-the-settings-hook-events]

Every settings hook event is available with the `classic.` prefix
(`classic.Stop`, `classic.PreToolUse`, `classic.Notification`, ...). On
`classic.PreToolUse`, `e` is the tool call (`e.tool` + argument fields);
elsewhere `e` has the fields the settings hook reads on stdin. Returning
`next(e)` lets settings hooks still run. Under the guard, these hooks in a
user-installed mod do not run.

### 4.8 Interface events

`ui.render`, `ui.press`, `ui.input`, `ui.select`, `ui.focus`, `ui.key`
(v2.1.333+), `ui.pointer`, `ui.resolve`, `ui.notify`, `ui.open` and others:
see section 6.

### 4.9 Mods API calls are events [reference#mods-api-calls; api#reach-files-processes-and-the-network]

Every `$` method is also an event named `namespace.method` (`fs.read`,
`model.complete`, `ui.open`, `http.fetch`, `process.spawn`, ...). A hook may
return `next(e)`, `{ deny: reason }` or `{ value }`. Some fire for Claude
Code's own actions too (check `next.origin.plugin === 'engine'`). This is how
an organization restricts what mods reach. `http.fetch` for Claude Code's own
requests (v2.1.321+): `next.origin = { plugin: 'engine', tier: 'core' }`,
`e.init.compress` (body compressed after the hook; set `undefined` to send
uncompressed), `value.isStreaming: true` with empty `value.text`; only
organization mods see these under the guard. Refusing `$.process.spawn` after
output rejects with `$.process.spawn started, and a plugin withheld its result:`
or `$.process.spawn ran, and a plugin withheld its result:` + reason.

## 5. The mods API (`$`)

Every hook gets `$` as its first argument, with methods in namespaces. The
module itself has **no Node.js APIs, no timer globals (`setTimeout`), no
network or file access**; standard JS and web APIs such as `URL`,
`TextEncoder`, `AbortController`, `crypto.subtle` are available
[api#reach-files-processes-and-the-network]. Each method is also an event
(4.9). Members the prose documents:

### 5.1 `$.command` [api#add-a-command]

- `register({ name, description, argumentHint?, immediate? })`: call in
  `session.start` (Claude Code waits for it). The command shows in the `/`
  list with its description; `argumentHint` shows after `/name `.
  `immediate: true` lets it run while Claude is working (otherwise a command
  typed during a turn waits for the turn to end) [interface#open-a-pane-at-the-right-time].
  Throws for a taken name: `"/focus" refused: it is the built-in /focus`; a
  throw skips the rest of the hook, so register last or wrap in try/catch.
- Handled through `command.run` (4.4). Output is prefixed by the plugin name:
  `first-mod: Claude has made 2 tool calls since this mod loaded`.
- `run(...)`: exists (refusals in 5.16; queue drop
  `the command was removed from the queue before it ran`). In tests:
  `$.command.run({ command, args })`.

### 5.2 `$.tool` [api#add-a-tool]

- `register({ name, description, inputSchema, isDeferred? })`. Claude sees
  it as `mcp__<plugin>__<name>`; handle it in `tool.call` filtered on the full
  name and answer `{ result }`. `isDeferred: false` (v2.1.293+) loads it
  upfront when MCP tool search would defer it.
- `call(...)`: a mod runs a tool. Refused after interruption for Bash
  `run_in_background`, Monitor, CronCreate (5.16).

### 5.3 `$.model` [api#call-a-model]

- `complete({ model, prompt, system?, maxTokens?, timeoutMs?, effort?, tools?, from? })`.
  Request = attribution block + `system`, one user message `prompt`, no
  project context, no tools. Result: `r.isAnswered`, `r.text`, `r.reason`
  (API failures resolve, not reject; `api-error` reason exists), `r.usage`
  with cache fields. Rejects for requests Claude Code will not send (e.g. an
  org-blocked model). `maxTokens` default 1024, max 64,000 or the model's
  limit.
- Prompt caching (v2.1.292+): `prompt` and `system` accept arrays of
  `{ text, cache? }`; `cache: true` sends `cache_control`. Earlier versions
  reject an array prompt with `... takes { model, prompt } (host check)`. TTL
  from user settings (`subagentPromptCacheTtl: '1h'`); up to four
  breakpoints. Recommend putting shared static content in `prompt` (gateways
  and cloud providers see the attribution block).
- `fork({ prompt })`: the current conversation + your prompt; session model,
  session system prompt, project context, Claude's tools (not callable);
  cache-friendly.
- Billing: the session's credentials.
- `model.complete` hooks see `e.prompt` (always a string; blocks joined),
  `e.system`, `e.promptBlocks`, `e.systemBlocks`. Append to keep breakpoints;
  a rewrite of the start makes Claude Code send without breakpoints.

### 5.4 `$.clock` [api#run-work-in-the-background]

`every(ms, fn)`, `after(ms, fn)` (each returns a timer with `cancel()`),
`now()` (awaitable, ms), `sleep` (time inside it counts toward the hook
limit). Callbacks run outside any event, between turns, never start a turn;
a throwing callback logs to the debug log and the timer keeps going. Timers
stop when the module reloads.

### 5.5 `$.ui` (non-drawing) [api#show-something-without-starting-a-turn]

| Call | Effect |
| :- | :- |
| `status(text)` | one persistent line under the prompt: `⚠ my-mod: checks: 3 passing`; one per mod |
| `toast(text, { timeoutMs }?)` | toast with the mod's name; 4 s default; top-right box in fullscreen, one line at the right under the prompt in the classic renderer (where a newer toast of a mod may replace its older one) |
| `log(text)` | dim transcript line `my-mod: text`; Claude does not read it |
| `notify(text, { title }?)` | terminal notification via `preferredNotifChannel`; resolves `{ isSent: true, channel }` or `{ isSent: false, reason }` with reason `disabled`, `no-channel`, `no-surface`, `refused`; rejects for non-string text, a `{ deny }` from a `ui.notify` hook, or a write failure. Triggers the user's `Notification` hooks with type `plugin_notification` (not for the calling hook). `terminal_bell` rings with no text. No rate limit. |
| `ask(question, options)` | holds the hook for the user's answer; resolves to the chosen label or typed text; rejects when dismissed or in `-p`. Time inside does not count toward the hook limit [events#hold-a-tool-call-until-the-user-decides] |

VS Code: status lines and toasts show above the prompt box; status cut at
200 chars or two rows, toast at 500 [interface#draw-in-the-vs-code-extension].

### 5.6 `$.ui` (drawing): `open`, `close`, `place`, `invalidate`, `resolve`, `blit`

See section 6.

### 5.7 `$.prompt` [api#start-a-turn-from-a-background-job]

- `submit({ text, asUser? })`: waits until the session is idle, starts a new
  turn, resolves when it starts (do not await it inside a hook that runs
  during a turn). Claude reads the text after a sentence naming the mod as
  sender unless `asUser: true`. Refused → `{ drop: reason }`.
- `suggest(...)`: sets the prompt's dim suggestion text; resolves with
  `isShown` (always `false` in VS Code) [interface#draw-in-the-vs-code-extension].

### 5.8 `$.session` [api]

- `messages()`: transcript as `[{ role, text, toolUses }]`, newest 4,096
  entries [reference#limits].
- `usage()`: context window use and plan limits.
- "Also the working directory, model, and more" (no list in prose).
- `send({ to, text })`: `to` = `{ sessionId }`, `{ agentId }` (from
  `$.agent.list()`), or a string sender address; same delivery as
  SendMessage; resolves `{ isDelivered: true }` or `{ isDelivered: false, reason }`.
- `redact(text)`: exists; text up to 100,000 chars [reference#limits].

### 5.9 `$.agent`

`spawn(...)` (refused → `{ deny }`), `list()` (ids for `$.session.send`)
[api#what-refused-calls-return; api#send-and-receive-messages-between-sessions].

### 5.10 Files, processes, network, environment [api#reach-files-processes-and-the-network; reference#limits]

| Namespace | Members and rules |
| :- | :- |
| `$.fs` | `read(path, { offset, length }?)` (parts v2.1.326+), `write(path, text)` (not atomic), `exists`, `stat`, `list` (one level; entries `{ name, kind, size, isLink, mtimeMs }`). 4 MiB per file. Relative paths resolve against the session's (or the subagent's) working directory. |
| `$.process` | `run(argv, opts?)`: no shell; resolves `{ exitCode, stdout, stderr, isStdoutTruncated?, isStderrTruncated? }` whatever the exit code; rejects if it can't start or times out (30 s default, 10 min max); 4 MiB per stream. `spawn` streams output. `open({ argv })` (v2.1.336+) resolves with `token`, used with `send`, `read`, `signal`, `end`, `close`. |
| `$.http` | `fetch(url, init)` over http/https → `{ status, ok, headers, text }`. ≤5 redirects; cross-origin redirect keeps only `accept`, `accept-language`, `content-type`, `user-agent`. 30 s per call; request body 4 MiB (chars); response 4 MiB (rejects with `... is over the 4194304-byte limit` when `Content-Length` declares more, except 204/205/304 and HEAD). |
| `$.store` | JSON key-value store per plugin, file under `~/.claude/plugins/store/`; `get(key)` → value or `undefined`; `set(key, value)`; `delete(key)`; 4 MiB total; shared by local sessions; get+set not atomic; kept until deleted or unused for `cleanupPeriodDays`; in Anthropic cloud sessions saved on the VM only [interface#keep-state]. |
| `$.env` | `get` / `set`; the name must be a string literal (validate reports `env reads:` / `env writes:`). |
| `$.settings` | `read()` merged; `read({ source })` one of `user`, `project`, `local`, `flag`, `policy` (`{}` if empty); `read({ key })` (v2.1.304+, top-level key only) |
| `$.mcp` | `call` a tool on a connected MCP server |
| `$.wasm` | `compile('./engine.wasm')` (string literal, relative to the calling file, ≤64 MiB) → module for `WebAssembly.instantiate` (v2.1.326+) |

### 5.11 `$.state` and the `claude-code` helpers [interface#keep-a-value-in-state]

- Session-long reactive state that survives a module reload; reset by
  `/clear`, `/resume`, `/branch` (which fire `classic.SessionStart` with
  `source` `clear`, `resume`, `fork`). A `ui.render` hook that reads a value
  subscribes to it; writing redraws. `ui.render` may read but not write.
- Declared in `types/index.d.ts` as
  `declare module 'claude-code' { interface PluginState { '<plugin>': { key: Type } } }`,
  manifest `"types": "./types/index.d.ts"`.
- `import { atom, read, update } from 'claude-code'`;
  `const count = atom({ plugin: 'hello-tabs', key: 'count' }, 0)` (must be a
  `const` with string literals: else `takes a source the scan can read`;
  undeclared: `hello-tabs.count is not declared`); `await read($, count)`;
  `update($, count, v => v + 1)`. Underlying `$.state.get` / `$.state.set`.

### 5.12 `$.theme` and `$.audio` [interface#put-a-backdrop-behind-the-conversation ff.]

- `$.theme.set({ backdrop?: { scene, ... }, overrideColorScheme?, colors?, style?, sound? })`
  (v2.1.319+; replaced `$.ui.backdrop`, removed in v2.1.319). One theme per
  session: each `set` replaces backdrop, colors, style and sound wholesale,
  whichever mod set them; `$.theme.clear()` removes all (resolves with a
  `reason`, e.g. `the theme is cleared`). `set` resolves `{ isDrawn, reason? }`
  for backdrops. Before v2.1.323 `scene` was `id` and `overrideColorScheme`
  was `backdrop.colorScheme`.
- The terminal draws **no** backdrop, colors, style or sound: all Desktop
  (and mobile for backdrops). Colors need v2.1.324+, style and sound v2.1.329+
  (older versions reject: `theme.set does not know the attribute "style"`).
- `colors`: a theme built by `makeColors({ label, light: { gray: { anchors: {...} } }, dark: ... })`
  from `make-colors.js`/`.d.ts` shipped in the plugin-authoring skill;
  returns `{ theme, problems }`; theme has `inputs.light` / `inputs.dark`
  for keys such as `bg-user-message`, `text-user-message`,
  `bg-assistant-message`, `text-assistant-message`. Anchors include
  `surface-0`, `text-primary`, `text-muted`.
- `style` (`ThemeStyle`): keys `Text`, `Heading`, `UserMessage`,
  `AssistantMessage`, `ToolUse`; text props `color, fontFamily ([one of sans|serif|mono|cursive|code]), fontSize (11..28 pt), fontWeight, italic, letterSpacing, lineHeight`;
  box props `backgroundColor, radius, borderColor, borderWidth, shadow {x,y,blur,color}, fill {gradient:{stops}}, padding*`;
  `rotate` −3..3; message keys may be a list of up to 4 variants. <3:1
  contrast falls back silently.
- `sound` (`ThemeSound`): `ambience.layers` and `cues.{send,tool,compact,done,ask,error,click}.layers`,
  layers like `{ wave: 'brown'|'bell'|..., drone?, scatter?, notes?, step?, gain 0..1 }`.
  The app plays cues itself; a mod cannot trigger them.
- `$.audio.play` plays a clip (mentioned only via troubleshoot
  "An audio clip doesn't play").

### 5.13 `$.plugin`, `engine.create` and added namespaces

- `$.plugin.name` is the mod's own plugin name [interface#place-a-row-in-the-transcript].
- A mod can add a namespace to `$` in an `engine.create` hook, declared in its
  `types/index.d.ts`; dependants get its types under
  `.claude-plugin/types/<plugin>/index.d.ts` [create; reference#files].
  When another mod's hook calls it, the method's own `$` calls run in the
  caller's hook context until all hooks on that event return (relative paths,
  `$.prompt.submit` rejection while the turn waits). Calls time out after at
  least 10 s (`did not answer within <n>ms`), except async generator methods
  [reference#namespaces-you-add; reference#limits]. `cc-plugin-telemetry`
  is the documented example.

### 5.14 Refusals after an interruption (v2.1.304+) [api#calls-and-background-work-after-the-user-interrupts-a-turn]

After the user stops a turn (Esc, Stop), calls that start new work are
refused until the next user input, with reason
`the session was stopped and nobody has sent input since`:

| Call | Result |
| :- | :- |
| `$.prompt.submit` | resolves `{ drop: reason }` |
| `$.command.run` | rejects, message ends with reason |
| `$.agent.spawn` | resolves `{ deny: reason }` |
| `$.session.send` to a finished subagent | `{ isDelivered: false, reason: 'Agent "<id>" was not resumed: <reason>.' }` |
| `$.session.send` to a teammate | `{ isDelivered: false, reason: 'Teammate "<name>" was not messaged: <reason>.' }` |
| `$.tool.call` of background Bash, Monitor, CronCreate | `{ deny: '<tool> was not run: it starts background work, a schedule or a goal, and <reason>' }` |

Queued work dropped: prompt → `{ drop: 'the prompt was removed from the queue before it ran' }`;
command → rejects with `the command was removed from the queue before it ran`.
A foreground Bash from `$.tool.call` hitting its timeout is ended (not
backgrounded) with output line
`Ended instead of moving to the background: plugins' input is held, by a Stop or by the host's limits.`
A toast `type a message to continue` may show. Retry from `turn.complete`.

### 5.15 Refusals in `-p` / SDK runs [api#calls-refused-in-claude--p-runs-and-agent-sdk-sessions]

Reasons: `the run reached its --max-turns limit` (mod prompts and spawned
subagents count; v2.1.299 / v2.1.304), `the run is past its --max-budget-usd limit`,
`the host has ended its input`, and the interruption reason. A mod that
submits a prompt every turn makes `claude -p` never exit without
`--max-turns` / `--max-budget-usd`.

## 6. Surfaces and drawing

### 6.1 Render cycle [interface]

- Each place a mod can draw is a **render site**. Claude Code fires
  `ui.render` when about to draw a site; the hook returns an element tree.
  `e.component` = site, `e.surface` = app (`terminal`, `desktop`, `vscode`,
  `mobile`), `e.props` = site data, `e.requestId` = pane id, `e.viewport` =
  `{ columns, rows, isFullscreen }` (absent until measured; `rows` = whole
  window) [interface#pick-where-to-draw; reference#render-sites].
- Elements come from `$.ui.resolve(e)`: `const { Box, Text, Button } = $.ui.resolve(e)`;
  each is a function of props with `children`. JSX allowed in `.tsx`/`.jsx`.
- A drawing is a snapshot. Claude Code re-runs the hook when the site's props
  or the terminal width change, and once after `ui.fault` hooks return; never
  on a timer and never on module variable changes. Mods call
  `$.ui.invalidate('ui.render')` (throttled to 10/s, or 30/s in the terminal
  for the visible pane, the expanded band and the hint line; coalesced), or
  use `$.state`. `$.ui.invalidate` also takes `'prompt.section'`,
  `'tool.describe'`, `'tool.offer'` [interface#redraw-a-site; reference].
- At Claude Code's own sites, `next(e)` returns `{ type: 'engine', ref }`
  (a reference to Claude Code's drawing) unless a later mod returned a tree;
  it may be returned as is or nested in a `Box`. Three patterns: change a
  detail (`next({ ...e, props: { ...e.props, suffix } })`), replace (return a
  tree without `next`), leave alone (`next(e)`) [interface#change-what-claude-code-already-draws].
- An invalid tree fails the hook:
  `my-mod: ui.render hook skipped: returned the wrong shape (a tree Pane refuses: Text prop "bogusProp" is not allowed)`.

### 6.2 Render sites [reference#render-sites; interface#change-what-claude-code-already-draws]

| Site | What | Apps |
| :- | :- | :- |
| `Pane` | mod pane (sidebar in wide fullscreen terminal, framed region above the prompt otherwise; tabs by title when several) | T, D, V |
| `AbovePrompt` | the band: one row per mod, stacked in chain order (before v2.1.323 one shared drawing) | T, D, V |
| `AbovePromptList` | the stack of `AbovePrompt` rows (v2.1.323+) | T, D, V |
| `BesidePrompt` | a cell right of the prompt (v2.1.331+) | T fullscreen, D |
| `Underlay` | layer visible only where the interface is blank (v2.1.331+) | T fullscreen |
| `BesidePromptList`, `UnderlayList` | their ordering (v2.1.331+) | as above |
| `Placed` | a row placed in the transcript | T |
| `Backdrop` | behind the conversation | `desktop`, `mobile` |
| `UserMessage`, `AssistantMessage` | messages | T, D, V |
| `ToolUse`, `ToolResult`, `ToolGroup` | tool row, result, collapsed group | T, D, V |
| `CommandOutput` | row a command printed | T, D, V (ext 2.1.333+) |
| `AskUserQuestion` | question dialog; cannot be replaced; a tree must hold the `ref` exactly once with mod elements above it (12 rows terminal / 48 Desktop/VS Code at 40 cols, else dropped) | T, D, V |
| `ToolProgress` | running tool's progress line | T |
| `Spinner` | the animated working line (props include `suffix`) | T, D, V |
| `TurnDuration` | the line that closes a turn | T |
| `InfoNotice` | status lines under the logo | T |
| `SessionMode` | mode labels in the footer | T, D |
| `PromptHint` | hint line under the prompt | T, D |
| `AgentRow` | subagent/teammate row in the agent panel (v2.1.326+) | T, VS Code Focus view |

Sizing props: draw to `e.props.bodyColumns` (pane or band width);
`e.props.placement` is `'dock'` (beside transcript; height
`e.props.scroll.bodyRows`) or `'inline'` (above the prompt; grows up to
`bodyRows`). A taller tree scrolls as a whole. Band: `e.props.isCollapsed`
(v2.1.321+). `Placed`/`Backdrop` props include `plugin`, `id`/`scene`.

### 6.3 Panes [interface#open-a-pane-at-the-right-time]

- `$.ui.open({ id, title?, focus?, closeOnEscape?, holdToasts?, rows?, columns? })`;
  `$.ui.close({ id })`. Opening only declares the pane; `ui.render` fills it.
  Same `id` open by another mod → rejects. `focus`, `closeOnEscape`,
  `holdToasts` accept only `true` (`false` throws
  `ui.open: focus is true or left out`). `rows` default a third of the space
  (inline); `columns` ≤ 45% of terminal width (dock); a user's resize
  persists across sessions. VS Code ignores rows/columns.
- Resolves `{ isPlaced: true }` or `{ isPlaced: false, reason }`. A pane the
  mod opens on its own (timer, `turn.start`) appears only at ≥144 columns
  (≥110 once the user has opened it themselves); user-initiated opens appear
  at any width; a waiting pane appears when the user opens it or widens the
  terminal.
- `holdToasts`: while that pane is showing, all toasts (other mods' and
  Claude Code's short notifications) wait.
- Close mark `✕` on the top border; layout example:
  `╭──…──✕─╮ │ Note: Type a note and press Enter ⏎ add │ ...`.
- Narrow terminal: pane sits above the prompt instead of beside the transcript.

### 6.4 Band above the prompt [interface#pick-where-to-draw; #when-the-user-collapses-the-band]

- `ui.render` on `{ component: 'AbovePrompt' }`; return `next(e)` to draw
  nothing. One row per mod.
- Terminal collapse: `[-]` mark at the right of the first row (clickable in
  fullscreen) or Ctrl+X Ctrl+A (works from prompt, band, or pane; action
  `abovePrompt:toggle` in keybindings). Collapsed row text:
  `▸ plugin panel hidden · ctrl+x ctrl+a or click to show` (keys as bound).
  Stays collapsed until expanded, even after `/clear`; expanded again at next
  start; mods cannot expand it; focus returns to the prompt and Ctrl+X Tab
  skips it.

### 6.5 Placed rows [interface#place-a-row-in-the-transcript]

`$.ui.place({ id })` (v2.1.314+, terminal): a row after the latest message
that stays in place; Claude does not see it. Draw at `Placed`, checking
`e.props.plugin === $.plugin.name && e.props.id === id`. Resolves
`{ isPlaced: true, requestId }` or `{ isPlaced: false, reason }` (e.g.
`no attached surface draws placed rows yet`,
`a plugin holds at most 500 placed rows`). Same `id` while present → no new
row, same `requestId`. Gone on conversation end, rewind past it, or (outside
fullscreen) compaction; `--resume` does not restore.

### 6.6 Backdrops and shaders (Desktop/mobile) [interface#put-a-backdrop-behind-the-conversation; #animate-a-backdrop-with-a-shader]

- `$.theme.set({ backdrop: { scene } })` + `ui.render` on `Backdrop`.
- `Shader({ module: './glow.ts', values: {...}, children: [Svg(...)] })`
  (v2.1.326+ in the Code tab): module written against `claude-code/shader`
  (`values`, `picture`, `shader({ passes })`, `pointers` with `at`, `age`,
  `down`, `gone`, `pixel.point`, `pixel.uv`, `time`, vector maths); a
  TypeScript subset with no `while`, recursion or cross-file imports; up to 8
  values. `claude plugin validate` reports `shader hooks/glow.ts: runs on any GPU`
  or `needs a fast GPU`.
- `ui.pointer` fires on clicks on uncovered backdrop (≤2/s), `e.x`, `e.y` in
  0..1 from top-left. Movement does not fire it.
- Mods under `~/.claude/skills/<name>/` (with plugin.json + hooks.json) load
  at session start [interface; plugins create#scaffold-a-plugin-that-loads-every-session].

### 6.7 Elements [interface#build-a-tree-from-elements; gallery; reference#elements]

| Element | Notes | Apps |
| :- | :- | :- |
| `Box` | flex container: `flexDirection`, `gap`, `columnGap`, `padding*`, `paddingX`, `width`, `overflowX` (v2.1.326+), `borderStyle`, `backgroundColor`, `position`/`top`/..., `alignSelf`, `borderDimColor`, `hover`; spacing steps `'xs'`..`'xl'` (v2.1.299+) | all |
| `Text` | `color` (theme key or name), `backgroundColor`, `bold`, `italic`, `underline`, `strikethrough`, `dimColor`, `inverse`, `wrap` (`wrap`, `truncate`, `truncate-start`, `truncate-middle`, `truncate-end`, `clip`), `maxLines` (v2.1.326+), `size`, `weight`, `mono`, `tabular` (v2.1.299+; terminal ignores size/mono/tabular) | all |
| `Button` | `key`, `label`, `onPress(e)`, `hotkey` (one digit or lowercase letter), `plain` (`1: One`, no brackets), `dimColor`, `autoFocus` (only `true`), `action` (keybinding action), `variant`, `role`, `children` (non-string children v2.1.295+); default draws `[ Add one ]`; focused draws inverse | all |
| `Link` | `href`, `label`; Desktop/VS Code require https or http://localhost, no `@`, canonical spelling; href ≤2,048 | all |
| `Code` | `source`, `language` or `path`, `startLine`, `format: 'diff'` (unified hunks; word-level shading), `wrap` | all (VS Code plain) |
| `Markdown` | content in `text`; `onLinkPress` needs a `key` | all |
| `Input` | `key`, `label`, `placeholder`, `value`, `submitLabel` (`⏎ add`), `onSubmit(value)`, `onInput(value)`, `rows` ≥2 multi-line (v2.1.301+; newline via `\`+Enter or Shift+Enter), `autoFocus` | T, D, V |
| `Select` | `key`, `label`, `value`, `options: [{ value, label }]` (≥1, unique), `onSelect(value)` | T, D, V |
| `Raster` | `key`, `columns`, `rows`, `cells` = base64 of uint32 triples (codepoint, fg 0xRRGGBB, bg; `0x01000000` = default); palette-rounded; ≤512×256, 262,144 cells per tree; `$.ui.blit({ requestId, key, columns, rows, cells })` repaints without re-render | T |
| `Image` | PNG or raw pixels: `source.png` / `source.rgba` (base64) / `source.file`; `alt`; kitty ≥0.28, Ghostty, iTerm2 ≥3.5 (v2.1.305+, fullscreen only); tmux rules (v2.1.310+, tmux ≥3.3, `allow-passthrough`, `focus-events`); `CLAUDE_CODE_FORCE_TERMINAL_IMAGES=1`; ≤255×255; 2 MiB per tree | T |
| `Svg` | `source`, `alt`, `width`, `height`, `isInteractive`; ≤131,072 chars; terminal draws nothing | D, V |
| `Shader` | see 6.6 | D |
| `Client` | region drawn by a second file (`module`) with no mods API; posts data that arrives as `ui.message`; failures raise `ui.fault` (v2.1.289+); terminal shows `my-mod: Client client/spinner.js: boom` in its place | T, D |

`Box` border styles: `single ┌──┐`, `double ╔══╗`, `round ╭──╮`,
`bold ┏━━┓`, `singleDouble ╓──╖`, `doubleSingle ╒══╕`, `classic +--+`,
`arrow ↘↓↓↙`, `dashed ╌╌`, `quote ▎` left bar; unknown names draw no border.

VS Code ignores: Box `position`/offsets, `alignSelf`, `borderDimColor`,
`hover`; Text `size`, `mono`, `tabular`, `hover`; Button `hotkey`, `plain`,
`autoFocus`, `action`, `hover`, `variant`, `role`; Code `language`, `path`,
`startLine`, `format`, `wrap`; Input/Select `autoFocus`, Input `rows`; Svg
`isInteractive`. Desktop draws a Button's children; VS Code its `label`.

### 6.8 Controls, keys and focus [interface#respond-to-presses-and-typing]

- Every `Input` and `Select` needs a `key`; a `Button` defaults its key to its
  `label` or single string child. Errors `needs a key`, `is drawn twice`.
- Before a callback runs, Claude Code fires `ui.press`, `ui.input` or
  `ui.select` with the control's key in `e.element`; another mod (with a
  `plugin` matcher) can change typed text or stop the callback. There is no
  API to press another mod's buttons.
- Focus: pane opened with `focus: true` from a command or press; Ctrl+X Tab;
  click (fullscreen terminal). Granted only while the prompt is empty and
  nothing else has focus.
- Keys while a pane/band has focus: Tab next control; Up/Down move or scroll
  (in multi-line Input, move rows); Enter press/submit/pick; hotkey presses
  (printables go to a focused Input); PgUp/PgDn/Home/End scroll; Ctrl+X +
  arrow resizes (Left/Up grow); Ctrl+X X closes; Ctrl+X Ctrl+A toggles the
  band; Esc returns focus to the prompt (and closes with `closeOnEscape`).
  Digit hotkeys on the band and `action` bindings work without focus.
- `ui.key` (v2.1.333+): all hooks for one key press share 50 ms.

### 6.9 Messages styling, colors (Desktop only)

See 5.12. The terminal "keeps its own colors" [interface#change-the-colors-of-the-desktop-app].

## 7. Testing mods [test]

- `claude plugin test` (run in the plugin directory) runs every `*.test.ts`
  / `*.test.tsx` file anywhere in the plugin; no session, sign-in or network.
  Exit status 1 on failure. If mods are turned off in that shell it prints a
  line starting `claude plugin test: hooks modules are turned off` with the
  reason and exits 1. A file with no `test()` fails with
  `declares no test(): nothing ran`. Test files may import the mod's files and
  sibling `.ts` helpers. Default test timeout 5,000 ms
  (`timed out after 5000 ms`).
- Output format:

  ```text
  tests/first-mod.test.ts:
  (pass) /tally reports the tool calls the mod has seen [22.87ms]

   1 pass
   0 fail
  Ran 1 test across 1 file. [0.19s]
  ```

- `import { expect, test, mock, tier } from 'claude-code/testing'`.
  `test(name, { timeoutMs?, options?, plugins? }?, async ($, on) => {...})`.
  `options` = `userConfig` values passed to `register(on, options)` with
  manifest defaults filled in.
- The test's `$` **acts as Claude Code**: each method fires the event of the
  same name through the mod's hooks and resolves to the result:
  `$.tool.call({ tool, ...args })`, `$.command.run({ command, args })`,
  `$.prompt.submit`, `$.session.start({ surface, isInteractive, cwd })`,
  `$.turn.start`, `$.turn.step(...)` (returns an async iterator),
  `$.turn.complete({ turnId, reason, answer, durationMs, isAborted })`,
  `$.session.receive({ origin, text })`, `$.classic.<Event>(...)`,
  `$.ui.mount(...)`. A test cannot fire a mods API call (e.g. `ui.close`)
  directly.
- `on(name, stub)` registers **stubs** that answer in Claude Code's place.
  All stubs must be registered before the first call on `$`
  (`on("ui.render") after the test first called $`). A stub for a mods API
  call returns `{ value }` or `{ deny }` (bare values fail:
  `returned neither { value } nor { deny }`; a stub that throws is skipped);
  a stub for an event returns that event's result. Missing stub:
  `no implementation for <name>` (the hook is skipped and the test may still
  pass; failures list engine errors under `the engine reported:`).
- `session.start` does not run by itself; each test starts with a freshly
  loaded module. `$.ui.invalidate`, `$.state`, `$.session.append` need no
  stub; `$.clock` needs `mock.clock(on)` (`no implementation for clock.now`).
- Stub table (call → stub): `command.register`/`tool.register`/`ui.toast`/
  `ui.log`/`ui.status`/`ui.close`/`store.set` → `{ value: undefined }`;
  `store.get` → `{ value }`; `fs.read` (`e.path` absolute); `ui.open` →
  `{ value: { isPlaced: true } }`; `$.ui.ask` → a `tool.call` stub for
  `AskUserQuestion` returning `{ result: { answers: { [question]: label } } }`;
  `model.complete` → `{ value: { isAnswered, text, usage } }`;
  `process.run` (`e.argv`, `e.init.cwd`, `e.init.timeoutMs`);
  `session.start` → `{ cwd }`; `turn.start` → `{ turnId }`; `tool.call` →
  `{ result }`; `turn.complete` → `{ text: '' }`; `prompt.submit` →
  `{ text }`; `prompt.fill` → `{ isFilled: true }`; `prompt.read` →
  `{ value: { text, cursor } }`; `ui.copy` → `{ value: { isCopied: true } }`;
  `ui.notify` → `{ value: { isSent, channel } }`; `session.messages`;
  `session.id` → `{ value: 'abc123' }`; `agent.list` → `{ value: [] }`;
  `session.send` → `{ isDelivered: true }` (`e.to` arrives as a string);
  `session.receive` → `{ text }`; `ui.render` →
  `{ type: 'Text', props: {}, children: [...] }` (band stub needs
  `{ plugin: 'my-mod' }` on v2.1.323+).
- `turn.step` stubs are async generators yielding pieces such as
  `{ kind: 'text', index: 0, text: 'ok' }` and returning
  `{ turnId, index, answer, toolUses, stopReason, usage }`; fire with
  `$.turn.step({ turnId, index, model, messageCount })`.
- Mocks: `mock.clock(on, { now }?)` → clock with `advance(ms)`, `set(t)`,
  `now()`, `settle()`, `sleep(ms)` (inside a stub); `mock.store(on, entries)`;
  `mock.env(on, vars)`; `mock.session(on)` → `appended()` lists rows added
  with `$.session.append` (v2.1.293+).
- `expect(x)` matchers (`toBe`, `toEqual`, `toHaveLength`, `toBeDefined`,
  `toMatch`, `toThrow`, ...; `.not`, `.resolves`, `.rejects`); full list
  under `type Matchers` in the types. An `expect` failing in a plain-function
  stub/hook fails the test (`in the test's store.set hook`).
- Drawing tests: `const ui = await $.ui.mount({ plugin, component, requestId, surface, viewport, props })`
  (pane props: `title`, `isFocused`, `bodyColumns`, `placement`,
  `scroll: { offset, bodyRows }`, `view`); handle methods `press({ key })`,
  `input({ key, text, kind?: 'change' })`, `select({ key, value })`,
  `keepsBeneath()` (v2.1.321+), `find({ key } | { type, text })`, `drawn()`,
  `unmount()`. Mounts share the loaded module.
- `/clear` test: fire `$.classic.SessionStart({ source: 'clear' })`; each test
  starts with `$.state` at defaults.
- Policy tests: `tier('prepend'|'append'|'builtin')` at file top (default
  `user`); `plugins: [{ name, register, tier? }]` inline mods. A refusal
  throws at the first `$` call with `runner: hooks module left out by acme-guard ...`
  (v2.1.326+; `refused by` earlier).

## 8. Diagnostics and messages [troubleshoot]

Where the "one line naming the mod" goes: a dim transcript line in sessions
that hot-reload a plugin directory (`--plugin-dir` interactive, or dev mods
with hot reload on); the debug log (`claude --debug` / `--debug-file <path>`)
for other interactive sessions; stderr for `claude -p --plugin-dir`
[troubleshoot#find-out-why-a-mod-does-nothing].

Runtime architecture hints: "Installed mods share one worker thread"
(the hooks worker); a crash traced to one mod unloads it
(`first-mod was unloaded: it crashed the hooks worker`); three untraced
crashes unload every non-built-in mod
(`hooks: mods that run in the hooks worker are off for this session: it crashed 3 times`;
`/reload-plugins` reloads). A fresh copy re-runs `session.start` but
`$.prompt.submit`, `$.command.run`, `$.agent.spawn` calls it had made return
their first result (v2.1.292+): `first-mod: its session.start ran again in a fresh copy; the $.prompt.submit call it had already made was not made again`.
Debug load line:
`hooks module first-mod@inline loaded (worker, environment 2, tier user); events: session.start,tool.call,command.run,ui.render`
(`@inline` = `--plugin-dir`). `$.ui.log(text, { to: 'debug' })` writes to the
debug log [troubleshoot#read-the-debug-log].

`claude plugin test` in a directory with no mod reports load state
[troubleshoot#check-whether-mods-can-load]: `no hooks module to load` (ok),
`hooks modules are turned off here` (`disableAllHooks` or policy),
`... in this process: the rollout switch served off` (Anthropic remote
switch), `... the rollout switch was saved off by an earlier session`.

Refusal messages, after `hooks module <name> not loaded:`
[troubleshoot#refusal-messages]:

- `hooks modules are turned off for installed plugins in this process: the rollout switch served off`
- `... the rollout switch was saved off by an earlier session`
- `hooks modules a person installed wait for the rollout switch in this process` (cloud)
- `disableAllHooks in managed settings`
- `only managed plugins and built-in plugins run` (`allowManagedHooksOnly`, or non-managed `disableAllHooks`)
- `installed plugins that are not managed load no hooks module in this mode (--bare)`
- `another plugin of that name loads first`

Guard messages [troubleshoot#messages-from-the-built-in-guard]:
`mods are limited to your organization's by policy (allowManagedModsOnly)`;
`(allowModsToOverrideDenyRules)` (a hook tried to loosen a decision);
`the rules and hooks in your settings could not be checked for this call, so it is refused`;
`is not for plugins outside policy to change` (`$.env.set`);
`would be named as a tool of one of the organization's servers` (`$.tool.register`).

Load errors (after `<mod>: hooks module did not load:`): syntax error with
file and line; `; the version loaded before is unloaded`;
`options do not fit plugin.json userConfig: ...`;
`code nested too deep to scan: more than 2000 scopes`;
`the engine ran out of stack linking the file and its imports`;
`code nested too deep to scan (the parser stopped: <message>)`;
`the engine ran out of stack loading the file (code nested too deep): <message>`.

Runtime messages: `<mod>: <event> hook skipped: <reason>` (once per event
and kind until reload; every occurrence in the debug log); `call refused` /
`result withheld` (`could not be given to a hook that checks it`,
`a hook that checks this result could not hand back its answer`,
`could not be given its argument`, `is not plain data: nesting deeper than 28000 levels`);
`first-mod registered /tally but no answer came back`;
dev-mod lines `This mod's change didn't load, so the earlier version is still running: <reason>.`
and `This mod didn't load, and the earlier version is no longer running: <reason>.`;
`reload failed, the previous version stays loaded: <reason>`,
`reload failed: <reason>`, `reloaded`;
`first-mod: $.agent.register refused: the hooks module that made the call is no longer loaded (it was reloaded or removed)`
(so `$.agent.register` exists);
auto mode: `a hook changed this call's input after the model wrote it`
(or `... after auto mode reviewed it`); toast
`stopped · type a message to continue`.

Drawing messages: `ui.render hook skipped: returned the wrong shape (a tree Pane refuses: Box prop "flexDirection" must be one of row, column, row-reverse, column-reverse)`;
debug `a hook returned a tree that does not validate`;
`ui.render (<site>) refused: <reason>` and
`ui.render (<site>): the chain settled on a tree that does not validate`
(size limits; `hooks:` prefix when several mods draw there);
`hooks: ui.render (AbovePrompt) refused: a row past the limits of the band; nothing was drawn`;
`<Input> needs a key`, `<Button> needs a key`,
`Input "size" is drawn twice; each takes its own key`, `key each once` (tests);
`first-mod: ui.render (ToolUse) threw while drawn: <error>; the engine drew its own`;
`my-mod: Client client/spinner.js: the module failed without a message`.
`$.ui.open` reasons start with `unasked below` or `no-surface`. Toast debug
lines `$.ui.toast (first-mod): build finished`,
`first-mod: $.ui.toast dropped: timeoutMs is a whole number of ms, 1 to 60000`,
`gave way, cut short`, `gave way, unseen`, `left the stack, never drawn`
(fullscreen draws at most three toasts at a time). Hotkey conflict between
two band rows: the key presses neither. Collapsed band blocks hotkeys.
`$.audio.play` (Desktop cloud sessions): PCM WAV ≤1 MiB
(`the app that shows this session can't play the clip`).

`settings.read` lines: `settings.read hook skipped`,
`settings.read bypassed by cc-plugin-sec-default`,
`settings.read: the answer for <key> is no value the key can hold; the settings' own value stands`,
`settings.read: the merge never settles for <key>`,
`answered settings.read without next()`,
`settings.read: refused to the engine (engine: $.settings.read: <reason>); the settings' own values stand`.
Permission rules and `env` returned on Claude Code's own read are not
applied.

Hot-reload question: if it ends three times without an answer (e.g.
`askUserQuestionTimeout`), hot reloading stays off; it uses the
AskUserQuestion dialog [troubleshoot#claude-code-stops-asking-to-enable-hot-reloading].

## 9. Security model

### 9.1 For users [overview#decide-whether-to-trust-a-mod]

"A mod is code that runs with your permissions" and "Mods aren't
sandboxed". Once loaded a mod can: act on the machine as the user (files,
programs, network); read secrets (env vars, settings files); see every
prompt and tool call; change the session (rewrite prompts and tool calls,
submit prompts as the user, message other sessions); approve tool calls
before the user is asked; spend usage. The Bash sandbox does not cover
processes a mod starts. Without the guard, a mod can approve tool calls that
`deny`/`ask` rules or `PreToolUse` hooks would stop. Review before install
with `claude plugin validate` (`hooks:` / `calls:` lines). Trust prompt
first: no mod loads in an untrusted directory [admin#know-which-controls-still-apply].

### 9.2 The built-in guard `sec-default@builtin` / `cc-plugin-sec-default` [admin#know-what-happens-by-default]

- Loaded ahead of every user mod, cannot be turned off by users, when the
  machine has managed settings or `managed-mcp.json`, or the session runs on
  `/login` credentials for a Team or Enterprise plan (not API keys,
  Bedrock/Vertex/Foundry without managed settings, or
  `CLAUDE_CODE_OAUTH_TOKEN`). Check in `/plugin` → Built-in: a
  **Security default** row with a check mark (v2.1.333+) [overview].
- It blocks a user's mod from rewriting: the system prompt; managed
  `CLAUDE.md` and managed instructions; the answer to a settings read; the
  tool list and descriptions of a connected managed MCP server. From
  v2.1.323 a user mod can keep a managed MCP server from connecting (`/mcp`
  shows it as held by that mod).
- When a user mod approves a call (guard loaded, defaults): `deny` rules
  still refuse, `ask` rules still prompt, blocking `PreToolUse` hooks still
  block. Message `(allowModsToOverrideDenyRules)`.
- A mod's own calls can skip checks: `$.fs`/`$.process` skip permission rules
  and `PreToolUse` hooks (e.g. `Read(.env)` denied but `$.fs.read` works);
  `$.tool.call` and `$.mcp.call` skip rules, prompts, a hook's `ask`, and the
  auto-mode classifier.
- Hooks of a **user** mod that never run under the guard (with a `/plugin`
  note, v2.1.299+, in plugin details and the Errors tab):
  `classic.<Event>`, `prompt.compose`, `prompt.section`, `prompt.context`,
  `prompt.attachment`, `skill.prompt`, `attribution.text`, `telemetry.log`
  (v2.1.328+), `session.compact`, `settings.read`,
  `session.append{door=attachment}`, `session.append{door=hook-context}`,
  `session.append{door=compaction}`; also `tool.describe` for the
  organization's tools (no note). Note text:
  `Its hooks on classic.Stop, prompt.section do not run here: where an organization manages Claude Code, these events pass over the plugins you install`
  / `Only a plugin that counts as your organization's own runs hooks on these events. An administrator sets that up in managed settings`.
- Guard options, only from managed settings under
  `pluginConfigs["cc-plugin-sec-default@builtin"].options`:
  `allowManagedModsOnly` (only org and built-in mods run hooks; refuses
  plugin-only-user-enabled mods, `--plugin-dir` mods, Claude-written mods,
  and claude.ai org-enabled plugins that do not count as the org's) and
  `allowModsToOverrideDenyRules`. The guard fails closed (cannot read
  managed settings → refuses every user mod; cannot check deny rules → refuses
  the call). `prependPlugins` accepts `sec-default@builtin`; `pluginConfigs`
  only `cc-plugin-sec-default@builtin`.

### 9.3 Other controls [admin#know-which-controls-still-apply; admin#choose-how-much-to-allow]

- Managed `PreToolUse` hooks run before mods and run again on a call a mod
  rewrote.
- `$.http.fetch`: refused when org policy disallows WebFetch; **not** stopped
  by `CLAUDE_CODE_DISABLE_WEB_FETCH` or a `WebFetch` deny rule;
  `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC` stops only built-in mods and
  fetches carrying the session's Anthropic credentials (v2.1.288+; before, it
  stopped every mod fetch). `$.process.run` is never covered.
- Plugin install controls (`strictKnownMarketplaces`, allowlists) apply.
- Org mods stay on in `--safe-mode` from v2.1.326.
- Settings: `allowManagedModsOnly` (guard option), `allowManagedHooksOnly`
  (only org and built-in mods load; also blocks users' settings hooks),
  `disableAllHooks` (in managed settings stops every installed plugin's mod
  and all settings hooks, status lines and `/goal`), `disableSideloadFlags`
  (rejects `--plugin-dir`, `--plugin-url`, `--agents`, `--mcp-config`; stops
  Claude-written mods; message
  `--plugin-dir is disabled by your organization's managed settings (disableSideloadFlags)`),
  `syncClaudeAiPlugins: false`, marketplace allowlist with or without
  `skills-dir` (Claude-written mods load only if `skills-dir` is allowed).
- Built-in mods ignore all of these.

### 9.4 Organization mods and ordering [admin#install-your-organizations-mods]

- A remote-marketplace mod counts as the org's (v2.1.324+) when managed
  settings enable it in `enabledPlugins`, declare the marketplace in
  `extraKnownMarketplaces`, and list it in `prependPlugins` or
  `appendPlugins` (keep `sec-default@builtin` when using `prependPlugins`).
- A directory mod counts when managed `enabledPlugins` enables it, managed
  settings name its marketplace as a local directory by absolute path, and
  the marketplace lists it by relative path (loaded in place). Otherwise
  debug log: `<id> is enabled by managed settings, but ...`; and
  `prependPlugins names acme-guard@acme-tools, which is not an enabled managed plugin with a hooks module; skipped`.
- `prependPlugins` replaces the default list (name the guard to keep it);
  ignored in repository settings; a user may set both lists in
  `~/.claude/settings.json` only with no managed settings and no Team/Enterprise
  login, and that neither adds nor removes the guard. Debug line shows
  `tier prepend` / `tier user`.
- Tiers: `prepend`, `user`, `append`, `builtin`.

### 9.5 Policy mods [admin#enforce-a-policy-with-a-mod-of-your-own]

- `plugin.register` fires each time another mod is about to load with the
  same data `claude plugin validate` prints: `e.tier`, `e.uses.calls`
  (`namespace.method`, no `$.`), `e.provides` (plugin parts by kind, e.g.
  `modules`; v2.1.326+). To drop only the hooks module:
  `next({ ...e, provides: { ...e.provides, modules: [] } })`
  (log `hooks module left out by acme-guard`); `{ refuse: reason }` drops
  the whole plugin on v2.1.326+ (log `refused by acme-guard: <reason>`).
- A prepend mod can hook any `$` method by name (`fs.write`) to audit or
  `{ deny }` it for every other mod; `next.origin.plugin` names the caller.
- Fail closed with `.catch`. A session can still run without the policy mod
  if the hooks worker crashes three times.

### 9.6 Review checklist (`claude plugin validate`) [admin#review-what-a-mod-can-do]

Output can include `(default matcher key: plugin)` after a hook. Long lists
continue on more lines with the same label (v2.1.323+). "Claude Code refuses
to load a mod that uses the mods API in a way this command can't read."
Calls to watch: `$.fs.read/write`, `$.process.run/spawn/open` (open also
lists spawn), `$.http.fetch`, `$.env.get`, `$.settings.read`, `$.env.set`,
`$.mcp.call`, `$.model.complete`, `$.prompt.submit`, `$.session.send`. Hooks
to watch: `tool.call`, `prompt.submit`, `tool.check`, `session.append`
(rewrites each stored conversation row), `skill.prompt`,
`ui.render{component=AskUserQuestion}`.

## 10. Mods in the rest of the documentation

- **Commands** [plugins/cli-reference]: `claude plugin test [directory]`
  (runs `*.test.ts`/`*.test.tsx`, exit 1 on failure, no session form);
  `claude plugin validate <path> [--strict] [--json]` (exit 0 pass, 1 fail,
  2 unexpected error `Unexpected error during validation: <reason>`).
  `--json` report fields relevant to mods: `contents[].gatingHooks`
  (`module`, `pattern`, `hook`, `hasCatch`; v2.1.290+), `contents[].modules`
  (per hooks module `hooks`, `uses`; v2.1.326+), `contents[].wasm`
  (v2.1.326+), `provides` (v2.1.326+), `hosts` (`named`, `unread`;
  v2.1.328+), `advice`. `/plugin validate <path>` prints the same inline.
  `/plugin enable|disable <id>` works on the Built-in tab (`@builtin` ids).
  `/reload-plugins [--force]` prints
  `Reloaded: N plugins · N skills · N agents · N hooks · N plugin MCP servers · N plugin LSP servers`.
- **Manifest** [plugins/manifest-reference]: `types` (path) "A `.d.ts` file
  that declares the `$.state` values and `$` nouns of a mod". Reserved names
  that are errors: `claude`, `anthropic`, `anthropics`, `claude-code`,
  `claude-mods`.
- **Components** [plugins/components]: "To write hooks as JavaScript
  functions that run inside Claude Code and can draw in its interface, list a
  module file under a `modules` key in the same `hooks/hooks.json`. A plugin
  with one is a mod."
- **Hooks page** [hooks]: function hooks of a mod are covered on the mods
  pages; settings hooks keep working alongside mods. `Notification` hook type
  `plugin_notification` for `$.ui.notify` (title = mod name unless set).
- **Loading** [plugins/loading]: `@inline` = `--plugin-dir`, `--plugin-url`,
  `CLAUDE_CODE_PLUGIN_DIRS`, or SDK `plugins`. Two enabled plugins with the
  same name: one per name loads a hooks module; `/plugin` → Errors note
  `Its hooks module does not load` (v2.1.296+).
- **Skills-directory plugins** [plugins/create#scaffold-a-plugin-that-loads-every-session]:
  a folder in `~/.claude/skills/` (or `<project>/.claude/skills/`) with
  `.claude-plugin/plugin.json` loads each session as `<name>@skills-dir`;
  the mods docs use this location for theme mods.
- **Permissions** [permissions#precedence-among-rules-hooks-and-mods]: a
  user mod's `tool.check` answers after `PreToolUse` hooks. With the guard:
  deny stays refused, ask still prompts, hook/`blockReadsOutsideWorkingDirectories`
  prompts still prompt, hook blocks stay, `--permission-prompt-tool` /
  `canUseTool` still asked. Without the guard a mod can approve past a
  `PreToolUse` block and some deny rules, skip ask prompts and the
  permission-prompt tool; in auto mode skip the classifier; in plan mode it
  cannot approve non-read-only calls; in `dontAsk` it can approve what only
  the mode denies. A `tool.check` approval never skips the prompt for tools
  that require user interaction (`AskUserQuestion`, MCP
  `requiresUserInteraction`; v2.1.292+). Permission rules do not stop a
  mod's own tool calls.
- **Settings** [settings-reference]: `prependPlugins`, `appendPlugins`
  (user or managed; an id in both is prepended); `disableAllHooks` (managed:
  stops every installed mod incl. the org's; elsewhere: user mods only);
  `allowManagedHooksOnly` (force-enabled managed plugins' mods load only if
  they count as the org's; built-in mods keep running);
  `preferredNotifChannel` is used by `$.ui.notify`; `pluginConfigs`.
- **Environment** [env-vars]: `CLAUDE_CODE_PLUGIN_DIRS` (v2.1.280+),
  `CLAUDE_CODE_PLUGIN_DIR_WATCH` (default: skills-directory mods reload in
  any multi-prompt session incl. non-interactive; `--plugin-dir` mods only in
  interactive terminal sessions; `1` = reload like skills-dir, `0` = never;
  v2.1.287+), `CLAUDE_CODE_FORCE_TERMINAL_IMAGES`,
  `CLAUDE_CODE_YOU_SHOULD_KNOW_DEBUG`.
- **Keybindings** [keybindings#above-prompt-actions; #pane-actions]:
  contexts `AbovePrompt`, `AbovePromptInput`, `AbovePromptSelect`, `Pane`,
  `PaneField`. Actions `abovePrompt:toggle` (Ctrl+X Ctrl+A),
  `abovePrompt:focus` (Ctrl+X Tab: band, then each open pane, then prompt),
  `abovePrompt:next` (Tab; also Right), `abovePrompt:previous` (Shift+Tab;
  also Left), `abovePrompt:press` (Enter; also Space in AbovePrompt),
  `abovePrompt:leave` (Escape), `abovePrompt:highlightNext` (Down),
  `abovePrompt:highlightPrevious` (Up); `pane:scrollUp` (Up),
  `pane:scrollDown` (Down), `pane:pageUp`, `pane:pageDown`, `pane:top`
  (Home), `pane:bottom` (End), `pane:grow` (Ctrl+X Left / Ctrl+X Up),
  `pane:shrink` (Ctrl+X Right / Ctrl+X Down), `pane:close` (Ctrl+X X; also
  in PaneField), `pane:next` / `pane:previous` (unbound, Global context with
  several panes).
- **Interactive mode** [interactive-mode]: `/diff` is drawn by
  `cc-plugin-diff`; "You should know" is `cc-plugin-you-should-know`
  (`/plugin enable cc-plugin-you-should-know@builtin`), v2.1.287+.

## 11. Version history from the changelog

The changelog [changelog] names mods first at **2.1.287**: "Added Claude
Mods: plugins may now modify deeper behavior" (and the built-in "You should
know" mod). The docs say mods are on by default from v2.1.287 (terminal) /
v2.1.286 (Desktop). Before that, mods were early access behind
`CLAUDE_CODE_ENABLE_FUNCTION_HOOKS`. The full list of mod-related changelog
lines up to 2.1.341 is in [changelog-mods.md](changelog-mods.md); the
milestones:

| Version | Mod-related change |
| :- | :- |
| 2.1.287 | Claude Mods launched; You should know built-in mod |
| 2.1.288 | `$.ui.selection()` |
| 2.1.289 | `agent.spawn` for teammates; `ui.fault`; Client failures isolated |
| 2.1.290 | `turn.step` `serverToolUses`; `tool.check` `ceiling`; `ThemeKey`/`Color` types; validate `gatingHooks` |
| 2.1.292 | `prompt.autocomplete`; prompt caching in `$.model.complete`; workflow agents in `agent.spawn`; stricter `claude plugin test` |
| 2.1.293 | `$.tool.register` `isDeferred`; `mock.session` |
| 2.1.295 | `$.ui.notify`; Button children; "a plugin withheld its result" |
| 2.1.299 | `$.prompt.media`, `$.session.identity()` (managed mods); Text `size/weight/mono/tabular`, Box spacing steps (`bold` deprecated for `weight`); `skill.prompt` frontmatter/source/plugin/path; `session.append` door `queue`; `turn.start` hears subagents; `agent.spawn` resume; test trees carry `part: { plugin }` |
| 2.1.300 | prompt decorations `virtualText`; `$.ui.view({ agentId })`; Text `dir`; `prompt.change` |
| 2.1.301 | Input `rows`; `.catch` only on throw/timeout; `$.env.set` resolves `{}`/`{ deny }`; 48-row question-dialog trees outside the terminal |
| 2.1.304 | `tool.check` `decider: "person"` and `e.isReadOnly`; `settings.read` layers and Claude Code's own read; VS Code drawing for Bedrock/Vertex/Foundry |
| 2.1.305 / 2.1.310 | Image in iTerm2 / inside tmux |
| 2.1.309 | `turn.step` model alias resolves |
| 2.1.318 | `$.model.fork` `effort`; `prompt.submit` attachments stay in the user turn |
| 2.1.319 | `$.theme.set`/`clear` replace `$.ui.backdrop` (docs) |
| 2.1.321 | Claude-written mods load without asking in auto/bypass, never in `dontAsk`; mods' own `$.tool.call`/`$.mcp.call` raise no permission prompt (deny rules and policy still apply); headless reload of `.claude/skills` mods |
| 2.1.323 | TypeScript type-checking in validate; `engine.create` nouns listed; `isPromptCovered` pane prop; only a by-name `engine.create` hook can add/withhold nouns; per-mod band rows (docs); `{ plugin: '*' }` |
| 2.1.325 | remote-marketplace org mods via `prependPlugins`/`appendPlugins`; `pluginDigests` deprecated; `$.model.*` counted in `/cost` |
| 2.1.326 | Box `overflowX="scroll"`, Text `maxLines`, `wrap="clip"`; `$.wasm`, `Shader`, `ui.pointer` (docs); `plugin.register` `provides` |
| 2.1.327 | `$.model.classify` mentioned |
| 2.1.328 | embedding apps can switch on `allowManagedModsOnly` |
| 2.1.330 | built-in easel mod |
| 2.1.333 | large API release: `ui.key`; `$.ui.render`; `Ask`, `Placeholder`, `CommandRow` render sites; `$.session.load` + `session.load` event; `session.state` event; `$.state.set` `lasts: "transcript"`; `$.session.append` `name`/`data`; `$.session.messages({ id })`; `$.process` `terminal`/`sandbox`; `$.http.stream`, base64 bodies, `timeoutMs`, `redirect: "manual"`; `dispose()` on registrations; `$.fs.remove/rename/copy`, byte writes, `ifVersion` compare-and-set (fs and store); tool traits; `tool.run` `content`/`isEnd`; `promptCache` in usage; `$.model.stream`; `schema`/`thinking` on `$.model.complete`; `$.session.waitUntil`; `next.origin.pluginId`/`isOfficial`/`isByPerson`; `$.prompt.submit` `consent` and `wait: false`; engine `$.state` values; `$.ui.toast` `place`/`key`/`priority`; `$.ui.open` `wait`; streaming noun methods; `session.end` reason `unload`; spinner and turn-end words became a built-in mod; `/plugin` Built-in tab |
| 2.1.334 | pane `placement: "full"`; `Client` `autoFocus` |
| 2.1.335 | `on()` inside `session.start`; `session.stop` `source`/`via`; cloud sessions load `.claude/skills` mods |
| 2.1.336 | `$.process.open`; `view.isScrolledBack` |
| 2.1.337 | pane `overflowY="scroll"`; unbound chords in `ui.key`; `Progress` spinner; Markdown file links; Button holding `Box`/`Image` (picture cards); pane tab overflow `+5 more` |
| 2.1.339 | `$.model.complete`/`stream` take messages, tools and `from`; mod code runs without a JIT (hook budget 40 s, `.catch` 15 s) |

## 12. The docs compared with the shipped types and reference.md

Compared with `internal/bundledskills/skills/plugin-authoring/files/types/claude-code.d.ts`
(31,893 lines; 64 events in its event map) and `files/reference.md` (489
lines). The docs themselves call the `.d.ts` "the type declarations that
list every mod event, method, and prop" [reference]; the prose is a subset.

### 12.1 Everything the docs name is in the shipped types

Every event, `$` namespace and member, render site, element, option and
result field named on the mods pages appears in the shipped `.d.ts`. Checked
by name: the events in section 4; namespaces `plugin, ui, theme, model,
audio, mcp, session, prompt, tool, command, telemetry, agent, fs, store,
state, clock, http, process, settings, env, wasm`; the members in section 5;
all 23 render sites of section 6.2; element props types (`ButtonProps`,
`InputProps`, `SelectProps`, `ShaderProps`, `SvgProps`, `ClientProps`,
`RasterProps`, `ImageProps`, `LinkProps`, `CodeProps`, `MarkdownProps`); and
fields such as `immediate`, `isTextDisplayOnly`, `exitCode`, `isDeferred`,
`breakPromptCache`, `holdToasts`, `asUser`, `isOffered`, `consumed`,
`provides`, `resume`, `isReadOnly`, `isCollapsed`, `bodyColumns`,
`serverToolUses`, `promptBlocks`, `scene`, `overrideColorScheme`,
`ThemeStyle`, `ThemeSound`, `isDrawn`, `atom`, `PluginState`,
`keepsBeneath`, `claude-code/shader`, `claude-code/testing`, `Matchers`.
`PaneOpenArgs.focus|closeOnEscape|holdToasts` are typed `true` only, which
matches the docs' "accept only `true`". No contradiction in names was found.

### 12.2 Where the docs differ in detail

- **Hook time budget.** Docs: 40 s "on v2.1.339 or later, 10 seconds on
  earlier versions"; `.catch` 15 s / 1 s [reference#limits]. Types
  (`HookBudget`): `ms: 10_000 | 40_000`, "40 seconds in a build with no JIT
  ... otherwise 10"; `catchMs: 1_000 | 15_000` likewise. The 2.1.339
  changelog says mod code now runs without a JIT, so both agree for
  2.1.339, but the types tie the value to the JIT, not the version.
- **Budgets the docs leave out.** Types: `$` calls on `tool.list` and
  `ui.render` hold a hook 30 s in all; on `tool.call`, `tool.check`,
  `tool.judge`, `tool.run`, `classic.PreToolUse` 20 minutes; no limit for a
  `tool.call`/`tool.run` hook on the plugin's own tool; `$.ui.open` with
  `wait` counts like `$.ui.ask`; `engine.create` has no budget; a hook may
  keep running briefly after `next.signal` aborts. Docs give only the
  `ui.render` 30 s and `plugin.register` 10 s.
- **Where `on` may be called.** Docs: "Claude Code calls this once when the
  mod loads" and register hooks in `register` [create]. reference.md and the
  2.1.335 changelog: `on` may also be called inside the mod's own
  `session.start` hook while it runs.
- **`session.end`.** Docs give only its time budget. reference.md: `/clear`
  raises `session.end` with `reason: 'clear'` and no `session.start` after
  it; a restart (`/tui`) is `other`; `unload` when the plugin is turned off
  or uninstalled (2.1.333). The docs' troubleshooting page agrees that
  `session.start` does not fire again after `/clear` and tells authors to use
  `classic.SessionStart` with `source: clear|resume|fork`.
- **Telemetry streams.** Docs: `telemetry.log` must use `{ to: 'collector' }`
  [reference#telemetry]. reference.md also documents `to: 'anthropic'`
  (Anthropic's analytics, used by built-in plugins), `telemetry.*`
  wildcards, `$.telemetry.log({ to: 'collector', event, attributes })`
  sending `claude_code.plugin_event`, and `telemetry.mark`.
- **`$.ui.open` options.** Docs list `id, title, focus, closeOnEscape,
  holdToasts, rows, columns`. Types add `backgroundColor` and
  `placement?: 'widget' | 'full'` (2.1.334), and the changelog adds `wait`
  (2.1.333: resolves when the pane closes with the value passed to
  `$.ui.close`).
- **`$.ui.toast`.** Docs: `$.ui.toast(text, { timeoutMs })`. Types:
  `toast(text | undefined, options?: ToastOptions)` (undefined removes; the
  changelog adds `place`, `key`, `priority`).
- **`$.ui.ask`.** Docs: `ask(question, labels)`. Types:
  `ask(question, options?: readonly string[] | AskOptions)`.
- **`$.model.complete`.** Docs describe a text `prompt` and say other options
  (`tools`, `from`, `effort`) are in the types. Types and reference.md:
  `ApiMessage` prompts, `tools` (`ModelTool`, tool calls returned in
  `content`, never run), `schema`, `thinking`, `from: { agentId?, upTo? }`,
  `$.model.stream`, `$.model.classify`.
- **Keys and hotkeys.** Docs: hotkey is "one digit or one lowercase letter".
  Changelog 2.1.333: punctuation such as `/` or `?` is allowed too.
- **`.catch` triggers.** Docs (events page): the fallback runs when the hook
  "throws, times out, or returns a result of the wrong shape" for hooks with
  no `.catch`, and the `.catch` runs "when `guard` throws or times out".
  Changelog 2.1.301: `.catch` runs only on a throw or a timeout. Consistent;
  noted because "wrong shape" does not reach `.catch`.
- **Placed-row id rules and names.** Docs: 1 to 64 letters, digits, `_`,
  `-` for command, tool, subagent type, pane names, placed ids, backdrop
  scenes. Not contradicted.
- **Broken anchors.** The prose links to reference anchors that no longer
  exist on the reference page (`#the-hook-function`, `#tools`, `#session`,
  `#interface`, `#other-mods`, `#commands-and-configuration`,
  `#prompts-and-what-claude-reads`, `#mods-api-methods`, `#turns`,
  `#box-spacing-steps`, `#text-typography`, `#button-children`). The
  content they named now lives only in the `.d.ts`.

### 12.3 In the shipped types but not in the docs

Events the docs never describe (all in the `.d.ts` event map):
`agent.offer`, `agent.report`, `attribution.text` (named only in the guard
table), `command.describe`, `config.describe`, `prompt.attachment`,
`prompt.compose` (guard table only), `prompt.autocomplete`, `prompt.change`,
`prompt.fill`, `prompt.mention`, `prompt.suggest`, `session.append` (guard
and review tables only), `session.attach`, `session.detach`,
`session.compact` (guard table only), `session.load`, `session.measure`,
`session.state`, `session.stop`, `telemetry.mark`, `tool.judge`,
`tool.run`, `ui.message` (named in the Client row), `ui.offer`,
`ui.scroll`, `ui.tip`, `vcs.detect`, `vcs.diff`, `vcs.isolate`, `vcs.list`,
`vcs.release`, `vcs.status`.

Namespaces and members the docs never describe: `$.turn.abort`;
`$.config.list/set`; `$.vcs.*`; `$.ui.notice`, `cancelNotify`, `panes`,
`render`, `scroll`, `focus`, `copy`, `selection`, `view`; `$.model.stream`,
`classify`; `$.audio.speak`; `$.mcp.connect`; `$.session.cwd`, `root`,
`model`, `turns`, `repo`, `surfaces`, `surface`, `version`, `info`,
`machine`, `waitUntil`, `compact`, `load`, `authorize`, `identity`
(`id`, `append` appear only in the test page); `$.prompt.read`, `media`,
`fill`, `paint`, `compose` (`read`/`fill` only as test stubs);
`$.tool.list`, `check`; `$.command.list`; `$.agent.call`, `limits`,
`register` (register named only in a troubleshooting message);
`$.fs.remove`, `rename`, `copy`, `ancestors`; `$.store.keys`;
`$.http.stream`; `$.process.hookEnv`; `$.plugin.root`. Render sites and
elements the docs omit: `Ask`, `Placeholder`, `CommandRow`, `CodeBlock`,
`Progress` (from the types and changelog). reference.md also covers
`engine.create`'s single accepted spelling and its validate lines
(`adds to $:`, `withholds from $:`, `replaces on $:`), `forceHotReloadPrompt`,
command spec fields `aliases`, `isHidden`, `isTerminalOnly`,
`isWorkspaceFree`, `$.state.set` `lasts`, compare-and-set `ifVersion`, and
`next.budget`.

### 12.4 In the docs but outside the types

Behaviour the types cannot carry, which sxh must implement from the docs:
the chain order by tier and the managed `prependPlugins`/`appendPlugins`
rules (9.4); the built-in guard, its load conditions, options, blocked
events and messages (9.2); `disableAllHooks`, `allowManagedHooksOnly`,
`allowManagedModsOnly`, `disableSideloadFlags`, `--safe-mode`, `--bare`
effects (1.2, 9.3); the dev-mods folder, hot-reload question and its
permission-mode rules (2.4); `CLAUDE_CODE_PLUGIN_DIR_WATCH` and
`CLAUDE_CODE_PLUGIN_DIRS`; `/plugin` Built-in tab, `mods active` line and
Errors-tab notes; keybinding actions and contexts (10); the per-app
render-site and element matrix (6.2, 6.7); exact diagnostic texts (8); the
debug-log line formats; terminal Image support rules; Desktop theme, style,
colors and sound behaviour (5.12).

## 13. Open questions

1. The docs promise that `claude plugin validate` "runs the same static
   analysis on the hooks module's source that Claude Code runs when it loads
   a mod", and that a mod using `$` in a way the scan cannot read is refused.
   The exact grammar of that scan (which aliasing, helpers and imports pass)
   is only partly documented (2.2); sxh needs the bundle or live behaviour.
2. Hooks modules are JS/TS run "without Node", in a "hooks worker" thread
   shared by installed mods, with no JIT from 2.1.339. sxh is Go: which JS
   engine (goja, QuickJS via wasm, v8go) and how TypeScript/JSX is stripped
   are open design questions the docs do not answer.
3. The full field lists of most events (`e` shapes, results) are documented
   only in the `.d.ts`; the docs link anchors that no longer exist.
4. Which `$` surfaces apply in sxh: Desktop-only features (theme colors,
   style, sound, backdrop, Shader, Svg) have no terminal rendering, so sxh
   can report `isDrawn: false` and still accept the calls.
5. The rollout switch ("the rollout switch served off") is an Anthropic
   remote flag; sxh has no such server and should treat mods as on.
6. Built-in mods (`cc-plugin-diff`, `agents-md`, `sec-default`, `telemetry`,
   `easel`, `you-should-know`, `plugin-authoring`, the spinner-words mod)
   have public sources in github.com/anthropics/claude-code `mods/`; whether
   sxh ships them as mods or as native Go features is a decision.
7. `claude plugin test`'s output format follows bun's test reporter
   (`(pass) name [ms]`, `Ran 1 test across 1 file.`); sxh should match it.
8. Versions after 2.1.339 (2.1.340, 2.1.341) exist in the live changelog;
   parity targets 2.1.339, so later entries were ignored.

## 14. Pages read

Mods pages (all read in full, `.md` variants):

- https://code.claude.com/docs/en/plugins/mods/overview
- https://code.claude.com/docs/en/plugins/mods/create
- https://code.claude.com/docs/en/plugins/mods/reference
- https://code.claude.com/docs/en/plugins/mods/interface
- https://code.claude.com/docs/en/plugins/mods/gallery
- https://code.claude.com/docs/en/plugins/mods/events
- https://code.claude.com/docs/en/plugins/mods/api
- https://code.claude.com/docs/en/plugins/mods/test
- https://code.claude.com/docs/en/plugins/mods/troubleshoot
- https://code.claude.com/docs/en/plugins/mods/admin

Other pages, searched for mod content:

- https://code.claude.com/docs/llms.txt (index)
- https://code.claude.com/docs/en/changelog
- https://code.claude.com/docs/en/plugins/overview
- https://code.claude.com/docs/en/plugins/security
- https://code.claude.com/docs/en/plugins/manifest-reference
- https://code.claude.com/docs/en/plugins/cli-reference
- https://code.claude.com/docs/en/plugins/loading
- https://code.claude.com/docs/en/plugins/components
- https://code.claude.com/docs/en/plugins/create
- https://code.claude.com/docs/en/permissions
- https://code.claude.com/docs/en/settings-reference
- https://code.claude.com/docs/en/keybindings
- https://code.claude.com/docs/en/env-vars
- https://code.claude.com/docs/en/hooks
- https://code.claude.com/docs/en/statusline (no mod content)
- https://code.claude.com/docs/en/cli-reference (no mod content)
- https://code.claude.com/docs/en/interactive-mode
- https://code.claude.com/docs/en/fullscreen (no mod content)
