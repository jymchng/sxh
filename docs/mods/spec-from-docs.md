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

