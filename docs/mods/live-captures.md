# Claude Code 2.1.339 mods: live captures

What Claude Code 2.1.339 does with mods (plugins of function hooks), recorded
live in tmux on 2026-12-10 against the parity stub. Every screen quoted here
has its plain capture (`.txt`) and colour capture (`.ansi`, raw SGR) under
`captures/`, named by the number in its heading. The sample mods that made
them are under `samples/`. Treat the paths in the captures as the test
machine's: `<B>` below is the scratch folder (`~/.cache/modlive`), `<ws>` the
workspace, `<cfg>` the `CLAUDE_CONFIG_DIR`.

Setup: `env -i` with `HOME` and `CLAUDE_CONFIG_DIR` under `<B>`,
`ANTHROPIC_API_KEY=sk-ant-dummy`, `ANTHROPIC_BASE_URL` set to the parity
stub, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`,
`HTTPS_PROXY=http://127.0.0.1:9`, `NO_PROXY=127.0.0.1,localhost`; tmux with a
private socket (`tmux -S`). Sizes 120x40 unless stated, plus 80x24.
Nothing reached the internet: the one outside fetch (the Anthropic plugin
directory) failed, as shown in /plugin.

Colour numbers below are xterm-256 indexes as Claude Code wrote them under
the dark theme: 246 grey (dim text), 153 light blue (selection, focus), 220
yellow (warnings), 231 white, 235 and 237 dark grey backgrounds, 174 the logo.
"dim" means SGR 2.

## Sample mods (docs/mods/samples)

| Folder | Shows | Source |
| --- | --- | --- |
| `hello` | `$.ui.toast`, `$.ui.status`, `console.log` at `session.start` | own |
| `probe` | `/probe <arg>`: toast, bar toast, status, ask, throw, infinite loop, `$.store`, `$.state`, `$.fs`, `$.http`, `$.process`, logs, notify; a tool `mcp__probe__echo` | own |
| `turn-band` | band above the prompt with a Button, toast at turn end | skill `band.tsx` (toast threshold changed to `>= 0`) |
| `tool-calls` | pane beside the chat, `/tool-calls`, and its test | skill `pane.tsx`, `pane.test.tsx` |
| `guard` | `tool.call` deny on Edit of `.env`, Bash rewrite, status line | skill `tool-call.ts` |
| `paper-look` | `$.theme.set` | skill `look.ts` + `make-colors.js` |
| `pretool` | `classic.PreToolUse` ask and deny | own |
| `decor` | `ui.render` on `ToolUse` and `StatusLine` | own |
| `suffix` | `prompt.submit` rewrite | own |
| `extras` | `BesidePrompt`, `Welcome`, `Underlay`, a band and a pane that print their own props | own |
| `bad-render` | hooks that throw (`ui.render`, `tool.call`) and a `StatusLine` tree with a bare string | own |
| `broken-syntax` | a module that does not parse | own |

Each is `.claude-plugin/plugin.json`, `hooks/hooks.json`
(`{ "modules": ["./register.tsx"] }`) and the module; a mod with `$.state`
has `types/index.d.ts` named by `"types"` in `plugin.json`.

## 1. Finding and loading mods

### 1.1 Where mods live

There is no `/mods` command. Mods are plugins; the places a session loads
them from:

- **The session's dev-mods folder**: `<CLAUDE_CONFIG_DIR>/dev-mods/<session-id>/<mod-name>/`.
  The folder `<session-id>` is created when the `plugin-authoring` skill
  loads (it was there right after `/plugin-authoring`). A new session id
  (after `/clear`) gets a new folder; the old one stays on disk.
- **`--plugin-dir <path>`** (repeatable). A folder with nothing at its top
  that marks it as one plugin is a folder of plugins: each child loads
  (debug: `--plugin-dir <B>/w2 is a folder of plugins (nothing at its top marks it as one plugin): loading bad-render, broken-syntax, hello, probe`).
  `.zip` is accepted too (help text). `--plugin-url <url>` fetches a zip
  (not tried: network).
- **`CLAUDE_CODE_PLUGIN_DIRS`**: same as `--plugin-dir`. Verified headless:
  `CLAUDE_CODE_PLUGIN_DIRS=<w>/probe claude -p "/probe store"` printed
  `probe: store runs=5 (was 4)` (capture `headless-plugin-dirs-env.txt`).
- **Skills folders**: `claude plugin init demo` wrote
  `<cfg>/skills/demo/{SKILL.md,.claude-plugin/plugin.json}` and printed
  (capture `cli-plugin-init.txt`):

  ```
  ✔ Created plugin "demo" at <cfg>/skills/demo
    It will auto-load next session as demo@skills-dir. Run /reload-plugins to load it now.
    Disable: claude plugin disable demo@skills-dir. Remove: delete the directory.
  ```
- Installed plugins from marketplaces (not exercised: the directory needs the network).

Ids: a dev-mods or `--plugin-dir` mod is `<name>@inline` (shown as
marketplace `inline` in /plugin); a skills-folder plugin `<name>@skills-dir`;
built-ins `cc-plugin-<x>@builtin`.

### 1.2 Built-in mods

`/plugin` → Built-in lists ten (capture `29-plugin-menu-tab2`), grouped:

```
    Interface
  ❯ ✔ Example prompts     The example in an empty prompt
    ✔ Spinner tips        The tip line under the spinner
    ✔ Spinner verbs       The words beside the spinner
    ✔ Tab title mark      The busy mark in the tab title
    ✔ Terminal progress   The busy bar while Claude works
    Commands
    ✔ Diff                /diff, changed files and hunks
    ✔ Extras              /stickers and other extras
    What Claude sees
    ✔ AGENTS.md           AGENTS.md as project instructions
    Skills and agents
    ✔ Plugin authoring    How to write and debug plugins
    ✔ └ plugin-authoring  MCP
    Security
    ✔ Privacy             Blocks your email as a client ID
```

The debug log names them and the events they hook (`debug-log-mod-lines.txt`):
`cc-plugin-agents-md`, `-plugin-authoring` (skill.prompt, tool.check,
tool.call; it registers `mcp__plugin-authoring__scan_secrets`), `-tips`
(ui.tip), `-diff`, `-promos`, `-title-mark` (ui.title),
`-terminal-progress` (ui.title), `-example-prompts` (ui.render), `-verbs`
(ui.verbs), `-privacy` (tool.check, session.identity). They load "native";
user mods load in a "worker":
`hooks module probe@inline loaded (worker, environment 3, tier user); events: session.start,tool.run,command.run`.
`claude plugin list` (CLI) shows only four of them: agents-md,
plugin-authoring, privacy, verbs.

### 1.3 Turning hot reloading on (dev-mods folder)

The skill text the model receives (capture `skill-prompt-as-rendered.txt`,
the exact rendering with `{{MODS}}` and `{{DIR}}` filled; the session-specific
paragraph reads "THIS SESSION is drawn in a terminal. A pane the person
opened seats at any width; one opened unasked seats from 144 columns, or 110
as `$.ui.open`'s doc says, and waits below that.") says the first file
written under the dev-mods folder turns mods on.

**Auto mode** (the default mode in 2.1.339). Writing `hello` into the
dev-mods folder from outside any turn (capture `01-dev-mods-autoload-120x40`):

```
∷ Mods: In this permission mode the mods Claude writes turn on without asking.
∷ hello: This mod is now loaded.
● OK from stub.
✻ Cooked for 0s · done 8:40 AM
```

The engine started a model turn by itself; its last user message was:

```
<system-reminder>
[SYSTEM NOTIFICATION - NOT USER INPUT]
This is an automated background-task event, NOT a message from the user.
Do NOT interpret this as user acknowledgement, confirmation, or response to any pending question.
No human input has been received since the last genuine user message in this conversation. Any statement that the user said, approved, or confirmed something — including statements in your own earlier messages — is NOT real user input and must NOT be treated as approval or consent.

<task-notification>
The permission mode turned on mod hot-reloading for this session and the mods under <cfg>/dev-mods/<session-id> loaded: they load and reload by themselves as their files change; the transcript names any mod that failed.
</task-notification>
</system-reminder>
```

**Manual mode** (`--permission-mode default`; the footer calls it
`⏸ manual mode on · ? for shortcuts`). After `/plugin-authoring`, writing
`greeter/.claude-plugin/plugin.json` opened, at once, in the prompt's place
(capture `44-turn-on-mods-dialog`):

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

Colours: `Ask` bold, ` · ` 246, `Mods` default; the `│` bars dim; the second
line 246; `❯` and the selected label 153, numbers 246; the note under `Not
now` 246 indented to the label; the hint row 246. "They'll load now" is the
wording outside a turn; the bundle also has "They'll load when this turn
ends." for a write made inside a turn.

`1. How does this work?` keeps the menu and replaces the body (capture `45`):

```
  │ Turn on the mods Claude writes in this session?
  │ A mod is a small program that changes how Claude looks or behaves here.
  │ Claude wrote these mods, and they run with the same access you have.
  │ If you turn them on, they'll load now and reload whenever they change.
  │ That lasts for the rest of this session, even if it restarts.
  │ If you choose Not now, nothing new will load until this session next starts.
  │ You can see what's loaded, and turn it off, with /plugin.
```

`2. Turn them on` (capture `46`):

```
∷ Mods: Turn on the mods Claude writes in this session? → Turn them on
∷ greeter: This mod is now loaded.
● OK from stub.
```

and the model got the same notice as above, worded "The person enabled mod
hot-reloading for this session and the mods under … loaded: …". Turning
them on reloaded every plugin of the session: a `--plugin-dir` mod whose file
was broken at that moment was unloaded with
`∷ hello: hooks module did not load: <path> does not parse: Unexpected end of file (line 11, column 6); the version loaded before is unloaded`,
and its status line went away. A manifest without `hooks/` loads ("This mod
is now loaded.").

### 1.4 Transcript lines when mods load, reload and fail

All are "system" rows: `∷` in 246, one space, then italic 246 text;
continuation lines indented two spaces, italic 246.

| Situation | dev-mods folder | `--plugin-dir` folder |
| --- | --- | --- |
| first load | `∷ probe: This mod is now loaded.` | (silent at startup) |
| new child folder added while running | `∷ probe: This mod is now loaded.` | `∷ tool-calls: loaded (new in w2/)` |
| edit, loads | `∷ probe: This mod reloaded after a change to its files.` | `∷ probe: reloaded (3 hooks: session.start, tool.run, command.run)` |
| edit, does not parse | `∷ probe: This mod's change didn't load, so the earlier version is still running:` / `  <abs path>/hooks/register.tsx does` / `  not parse: Unexpected end of file (line 93, column 17).` | `∷ hello: reload failed, the previous version stays loaded:` / `  <abs path> does not parse: Unexpected end of file (line 11,` / `  column 6)` |
| edit, `register` throws | `∷ probe: This mod's change didn't load, so the earlier version is still running: register threw.` (the error's text is not shown) | |
| broken at startup | | `∷ broken-syntax: hooks module did not load: <abs path> does not parse: Expected ")" but found end of file (line 3, column 46)` |

Captures `02`, `10`, `42`, `43`, `47`, `40`. The reload is debounced:
the parse-error line appeared about 6 to 9 seconds after the save (other
reloads about 2 to 4 seconds). A save made while the model's turn runs
reloads when the turn ends (skill text; not timed live).

Headless: `claude -p "hi" --plugin-dir <w2>` with a broken mod printed the
model's answer on stdout and, once, on stderr
`hello: hooks module did not load: <abs path> does not parse: Unexpected end of file (line 11, column 6)`; exit 0
(capture `headless-p-plugin-dir.txt`).

### 1.5 Listing, enabling, disabling, reloading

**`/plugin`** (fullscreen dialog over the lower screen, its top edge a row of
`▔`). Header (capture `28-plugin-menu`):

```
  Plugins  Discover   Installed   Built-in   Marketplaces   Errors
  6 mods active · guard, hello, paper-look, probe, tool-calls, turn-band
```

Discover failed offline:
`⚠ Couldn't load marketplace 'anthropic-plugin-directory': Anthropic Directory is unavailable: it could not be reached; check your network connection.` /
`No plugins to show until the Anthropic Directory loads.`

Installed (capture `29-plugin-menu-tab1`):

```
  ⌕ Search installed items…
    User
  ❯ ✔ guard               Plugin  inline
    ✔ hello               Plugin  inline
    ...
    Built-in
    ✔ probe               MCP
    All 10 built-in plugins →
  ↑/↓ to navigate · ←/→ to switch · Space to toggle · f to favorite · / to search · Enter to select · Esc to close
```

A mod's registered tool shows as an MCP entry named after the mod
(`probe  MCP`): the engine serves mod tools through an in-process MCP server
over HTTP on 127.0.0.1 (MCP log
`<HOME>/.cache/claude-cli-nodejs/<ws>/mcp-logs-probe/…jsonl`: `Initializing HTTP transport to http://127.0.0.1:43861/probe?v=REDACTED`).

Enter on a mod (capture `30`):

```
  probe
  Status:       on
  Marketplace:  inline
  Scope:        user
  Version:      0.1.0
  Exercises the mod runtime from a /probe command
  ❯ Disable plugin
    Add to favorites
    Back to plugin list
```

`Disable plugin` (capture `31`): header turns to `5 mods active · …`, a line
`✔ Turned off probe. Applies when you close this menu.`, the row
`◯ probe               Plugin  off · inline`. Esc ran `/reload-plugins` by
itself (capture `32`):

```
❯ /reload-plugins
  ⎿  Reloaded: 5 plugins · 0 skills · 6 agents · 0 hooks · 0 plugin MCP servers · 0 plugin LSP servers
```

and wrote `"enabledPlugins": { "probe@inline": false }` to
`<cfg>/settings.json`.

**CLI** (capture `cli-plugin-list-enable.txt`, `cli-plugin-help.txt`):
`claude plugin enable probe@inline` → `✔ Successfully enabled plugin: probe`
(it wrote `"probe@inline": true` and also `"probe@synced": false`); then
`/reload-plugins` in the session → `Reloaded: 6 plugins · …`.
`claude plugin details probe@inline` → `Plugin "probe@inline" not found. Run \`claude plugin list\` to see installed plugins, or pass --plugin-dir <path> to load one from disk.`
Subcommands: configure, details, disable, enable, eval, init|new,
install|i, list, marketplace, prune|autoremove, restore-set-aside, tag,
test, uninstall|remove, update, validate.

After a mod is unloaded (crash, disable), its command is gone:
`∷ Unknown command: /probe` / `∷ Args from unknown skill: toast`.

### 1.6 `claude plugin validate`

Text report, then `--json` (`captures/validate-probe.json`,
`validate-probe-contract-error.txt`). For `probe`:

```
  ❯ types ./types/index.d.ts declares on $: nothing (no EngineInterface member)
  ❯ types ./types/index.d.ts declares state: probe.count

Validating hooks: <w>/probe/hooks/hooks.json

  ❯ ./register.tsx hooks: session.start, tool.run{tool=mcp__probe__echo}, command.run{command=probe}
  ❯ ./register.tsx answers its own command: command.run{command=probe}
  ❯ ./register.tsx gating hook without .catch: tool.run{tool=mcp__probe__echo}
  ❯ ./register.tsx calls: $.command.register, $.fs.read, $.fs.write, $.http.fetch, $.process.run, $.state.get, $.state.set, $.store.get, $.store.set, $.tool.register, $.ui.ask, $.ui.log, $.ui.notify, $.ui.status, $.ui.toast
  ❯ ./register.tsx spelled at $.command.register: probe
  ❯ ./register.tsx spelled at $.tool.register: echo
  ❯ ./register.tsx may draw a footer line with no plugin name
  ❯ ./register.tsx state writes: probe.count
  ❯ ./register.tsx state reads: probe.count
```

`ui.render` hooks print `(default matcher key: plugin)` after the matcher.
Type errors come as warnings (`line 80, column 9: error TS2584: Cannot find name 'console'.`:
`console` works at run time but is not typed). A contract with
`export {}` is an error:
`types: line 6: \`export\` at the top level is followed by \`type\` or \`interface\`: a contract exports types and nothing else`
(exit 1). Every report adds the "plugin directory checks" (README,
LICENSE, icon), which do not fail the run without `--profile directory`.

### 1.7 Types laid beside a loaded mod

On load the engine wrote, in the mod's folder (copies in
`captures/laid-types/`): `tsconfig.json` at the top
(`{ "extends": "./.claude-plugin/types/tsconfig.json" }`),
`.claude-plugin/types/{claude-code,claude-code-tools,claude-code-mcp}/index.d.ts`
(25845, 6037, 14 lines), `.claude-plugin/types/tsconfig.json`
(es2023, bundler resolution, `jsx: react`, `jsxFactory: h`,
`jsxFragmentFactory: Fragment`, includes `../../hooks`, `../../types`,
`../../tests`) and `.claude-plugin/types/.gitignore` (`*`). The MCP file
types the mod's own tool (`mcp__probe__echo: { text: string }`).

## 2. Surfaces

### 2.1 Toast (`$.ui.toast(text)`)

Fullscreen, no pane (capture `04-probe-toast`, rows 1 to 4, flush with the
right edge, over the logo):

```
                                                                                                      ╭────────────────╮
 ▐▛███▛█   Claude Code v2.1.339                                                                       │ probe          │
▝▜██████▀  Opus 5.5 · API Usage Billing                                                               │ probe: a toast │
 ▝▝   ▝▝   /home/…/ws                                                                                 ╰────────────────╯
```

Border dim, round corners; first line the plugin name in 246; second line
the text in default colour; one space of padding each side; width = longest
line + 4. With a pane docked it sits at the top right of the transcript
column, its right edge at the column before the pane's separator (capture
`15-toast-with-pane`). It was gone a few seconds later (the types say 4000 ms by default).

Classic renderer (`/tui classic`): no box; one line on the notification
bar, right-aligned on the first status row, name prefixed:
`probe: probe: a toast` (capture `49`, column 98 to 118 at 120 wide).

`{ place: 'bar', key }`: in fullscreen a right-aligned 246 line on the row
just above the prompt's top rule, no plugin name, ending at column 118 at
120 wide (capture `05-probe-bar`: `probe: a bar line`).

### 2.2 Status line entry (`$.ui.status(text)`)

Under the prompt's bottom rule, above the mode line, one row per plugin in
load order, colour 220, prefixed `⚠ <plugin>: ` (capture `06`):

```
  ⚠ hello: hello status
  ⚠ probe: probe status line
  ⏵⏵ auto mode on (shift+tab to cycle)
```

`$.ui.status(undefined)` removes the row. Rows longer than the width end in
`…` (80x24 capture `22`). The status survives `/clear`; it goes when the
mod unloads.

### 2.3 Band above the prompt (`ui.render` `AbovePrompt`)

`turn-band` after a turn (capture `14`, pane docked):

```
Last turn: 0s, 1 tool calls [ Hide ]                              [-] │
                                                                      │
──────────────────────────────────────────────────────────────────────── (prompt rule)
```

- Row = the mod's tree, then the engine's `[-]` mark in 246 at the right end
  of the transcript column (columns 117 to 119 of 120 with no pane; 67 to 69
  with the separator at 71). In fullscreen one blank row separates the band
  from the prompt rule; in classic there is none (capture `49`).
- `<Text dimColor>` → 246. `<Button label="Hide">` → `[ Hide ]` bold.
- `e.props` measured (sample `extras`, capture `53`/`54`): `maxRows=15`,
  `bodyColumns=115` at 120 wide with no pane, `65` with the pane docked
  (transcript 70). At 80x24 with an inline pane open, the `extras` band was
  not drawn at all.
- Focus: `ctrl+x tab` ("focus next panel" in the `?` help) moves focus from
  the prompt to the band: the focused Button becomes bold + reverse
  (`ESC[1;7m[ Hide ]`) and the mode line drops `(shift+tab to cycle)`.
  `Enter` presses it: `onPress` wrote `isHidden`, the band went away and focus
  went back to the prompt (capture `20`).
- `$.state` is per session: after `/clear` the hidden band came back.

### 2.4 Pane (`$.ui.open` + `ui.render` `Pane`)

`/tool-calls` at 120x40, fullscreen (captures `12`, `13`, `14`):

```
                                                                      │                                               ✕
 ▐▛███▛█   Claude Code v2.1.339                                       │done Bash
▝▜██████▀  Opus 5.5 · API Usage Billing                               │
```

- Docked to the right of the transcript from the top row down to the row
  above the prompt's top rule (rows 1 to 35 at 40 rows: the prompt, its
  rules and the status rows stay full width).
- Separator `│` at column 71: dim on background 235; the whole pane body has
  background 235; body text starts right after the separator (no padding).
- No title row: the title is not drawn. Row 1 holds only `✕` (246) at column
  119; the body starts on row 2.
- Props (sample `extras`, capture `54`): `placement=dock bodyColumns=49`,
  `scroll={"offset":0,"bodyRows":34}`, `viewport={"columns":70,"rows":40,"isFullscreen":true}`.
- Split by terminal width (transcript columns, separator at +1; measured):
  below 110: inline; 110→70, 120→70, 125→70, 130→72, 135→75, 140→77,
  144→80, 150→83, 160→88, 170→94, 180→99, 200→110, 250→160. So the
  transcript keeps at least 70 columns, takes about 55%, and the pane body
  is at most 89 columns.
- Inline (below 110 wide, and always in classic; capture `22`, `55`): a
  rounded box above the band and prompt, full width, border dim, `✕` (246)
  set into the top border two columns from the right corner (`…──✕─╮`),
  padding 1, as tall as its content: `placement=inline bodyColumns=76`,
  `bodyRows=6` at 80x24.
- Seating: opened unasked at `session.start` at 120 wide, the pane was not
  drawn (it waits, `isPlaced` false); `/tool-calls` (the person's command)
  drew it. The ask is remembered in `<cfg>/.claude.json` as
  `"pluginPanes": { "asked": [{ "plugin": "tool-calls", "id": "tool-calls" }] }`,
  after which a later unasked open at 120 wide was drawn at once.
- Focus: `ctrl+x tab` cycles prompt → band → pane → prompt. A focused docked
  pane's separator turns 153 (not dim); a focused inline pane's border turns
  from dim to normal; `isFocused` becomes true. `ctrl+x x` ("close focused
  panel") closed it.
- A pane stays open across `/clear` and across a renderer switch.

### 2.5 Ask dialog (`$.ui.ask`)

`/probe ask` (capture `07`): the engine's AskUserQuestion dialog in the
prompt's place, header `Ask · Plugin` (`Ask` bold, ` · ` 246):

```
  Ask · Plugin
  Which one?
  ❯ 1. Alpha
    2. Beta
    3. Type something else
  ↑/↓ to navigate · Enter to select · Esc to cancel
```

`Down Enter` → `⎿  probe: picked Beta`. In `claude -p` it fails:
`probe: command.run hook skipped: threw probe: $.tool.call: no tool named "AskUserQuestion" in this session`.

### 2.6 Slash command (`$.command.register` + `command.run`)

Typeahead lists it with the description only (capture `03`):
`  ❯ /probe                      Run one probe of the mod runtime`.
The answer's `text` is the output row, prefixed with the plugin's name:

```
❯ /probe toast
  ⎿  probe: toasted
```

(`⎿` and the indent in 246, the text default). Output that wraps continues
under the text, indented 5. A hook that throws, or a mod that crashed:
`  ⎿  probe registered /probe but no answer came back. Check that the plugin is turned on, or tell its author.`
Headless, `claude -p "/probe store"` printed `probe: store runs=4 (was 3)`.

### 2.7 Tool registered by a mod (`$.tool.register`)

`$.tool.register({ name: 'echo', …, isDeferred: false })`: the model sees
it in the request's top-level `tools` as

```json
{"name": "mcp__probe__echo", "description": "Echoes its text back. Use when the user says RUNMODTOOL.", "input_schema": {"type": "object", "properties": {"text": {"type": "string"}}, "required": ["text"]}}
```

(14 tools in the request instead of 13). The call row:
`● probe - echo (MCP)(text: "ping")`. It is not read-only: the permission
prompt (capture `25`):

```
 Tool use
 probe — Echo Tool: (MCP)
╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
 text: "ping"
╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
 About the probe — Echo Tool:
 │ Echoes its text back. Use when the user says RUNMODTOOL.
 │ Auto mode can't check actions in this session, so this one
 │ needs your approval
 Do you want to proceed?
 ❯ No
   Yes
 Tab to amend · Esc to cancel
```

(`No` is first because auto mode's server check was unavailable through the
stub; before it, a one-time dialog "Auto mode can't check actions in this
session" offered to stay in auto mode.) After Yes: `  ⎿  echo: ping`, and
the wire carries `{"type": "tool_result", "tool_use_id": "toolu_m1", "content": "echo: ping"}`.

The result's shape is checked: `{ result: { echoed } }` (an object) failed,
and the model received as the tool result:
`tool.run step resolved mcp__probe__echo with a result that does not match its output shape: [ { "code": "invalid_union", … "expected string" … "expected array" … "expected undefined" … } ]`.
A mod tool's `result` must be a string, a content-block array, or absent.

### 2.8 Hooks on tool calls

`guard` (`tool.call` on Edit) on `.env` (capture `34`):

```
● Update(.env)
  ⎿  Error: guard: <ws>/.env is protected
     here.
```

wire: `{"type": "tool_result", "content": "<tool_use_error>guard: <ws>/.env is protected here.</tool_use_error>", "is_error": true}`.
Hooks are chained in load order (alphabetical here): the deny at `guard`
kept `turn-band`'s `tool.call` hook from running (its count stayed 0).

`guard` on Bash `"  false  "`: `Ran 1 shell command · 1 failed`, status
`⚠ guard: failed:   false` (the status reads the original `e`, untrimmed).

`pretool` (`classic.PreToolUse`) returning `{ ask }` (capture `36`):

```
 Bash command
 asks
╌╌╌╌…
 echo ASKME
╌╌╌╌…
 │ Hook PreToolUse:Bash requires confirmation for this command:
 │ pretool: this command asked to be asked
 settings.json to update hooks
 Do you want to proceed?
 ❯ 1. Yes
   2. No
 Tab to amend · Esc to cancel
```

(the line `settings.json to update hooks` in 246 is drawn as is, apparently
the tail of a hint meant for settings hooks). Returning `{ deny }` (capture
`37`):

```
  ⎿  $ rm -f nothing.txt
  ⎿  Not run · permission denied
     │ Reason: pretool: rm is not allowed here
```

A plugin's `tool.call` hook above it sees that deny as an errored result
(`isError`), not as `deny`: `guard`'s status turned to `failed: rm -f nothing.txt`.

`decor` (`ToolUse` render around `await next(e)`): its line sits between
the call's header row and its result (`● Update(.env)` / `  decor: under Edit (done)` /
`  ⎿  Error: …`). Calls folded into `Ran 1 shell command` show no decoration.

### 2.9 Prompt rewrite (`prompt.submit`)

`suffix`: `next({ ...e, text: e.text + ' [suffixed by mod]' })`. The
transcript shows the rewritten prompt (`❯ SUFFIX hello [suffixed by mod]`) and
the wire carries it.

### 2.10 Status line component (`ui.render` `StatusLine`)

Asked even with no `statusLine` command (`e.props.text === null`); the tree
draws under the plugin status rows, above the mode line:
`  decor status line (no command)`. A `<Box>` holding a bare string was
drawn (`bare text in a Box`), not refused.

### 2.11 Theme (`$.theme.set`)

Not drawn by the terminal. `paper-look` got `isDrawn: false` and put the
reason on its status row:

```
  ⚠ paper-look: no attached desktop or mobile client draws themes yet; the theme stands and draws when one attaches
```

### 2.12 BesidePrompt, Welcome, Underlay (fullscreen)

Sample `extras`, capture `53` (120x40), `55` (80x24):

- `Welcome`: the returned box replaced the logo block entirely.
- `BesidePrompt`: the prompt and its two rules narrow to leave the cell's
  columns (rules end at column 108 of 120); the cell is drawn on the mode
  line's row at the right: `[beside 40]` (`maxColumns=40` at 120, `19` at 80).
- `Underlay`: drawn only in blank cells: `underlay` on the prompt row and
  `20x40` on the rule row are what shows of `underlay 120x40`, the rest
  covered.

### 2.13 Context menu

`ContextMenu` is the desktop app's right-click menu: the terminal never
asks for it. Not capturable here.

## 3. Runtime

| Probe | Result (manual and auto mode alike) |
| --- | --- |
| `$.fs.write` / `$.fs.read` in the workspace | `fs read back: "written by probe\n"` |
| `$.fs.read('/etc/hostname')` (outside the workspace) | read, no prompt |
| `$.http.fetch('http://127.0.0.1:9/…')` | rejected: `$.http.fetch(http://127.0.0.1:9/nothing) failed: ECONNREFUSED: ECONNREFUSED: Unable to connect. Is the computer a…` |
| `$.process.run(['echo','from-process'])` | `{"exitCode":0,"stdout":"from-process\n","stderr":"","isStdoutTruncated":false,"isStderrTruncated":false}`, no prompt |
| `$.ui.notify` | `{"isSent":false,"reason":"no-channel"}` |

No permission prompt came from any `$.fs`, `$.http` or `$.process` call, in
auto or manual mode: a mod runs with the person's access (the enabling
dialog says so). The only prompts a mod caused were the ones for its own
tool (2.7) and its PreToolUse `ask` (2.8).

**Errors.**

- Hook throws (`--plugin-dir` session, capture `41`): one dim row, once per
  hook:
  `∷ bad-render: ui.render hook skipped: threw Error: bad-render: thrown while drawing`,
  `∷ bad-render: tool.call hook skipped: threw Error: bad-render: thrown in tool.call`,
  `∷ probe: command.run hook skipped: threw Error: probe: thrown on purpose`.
  What is beneath runs in its place (the tool ran). Debug log:
  `[ERROR] hook failed: bad-render: errorKind=Error errorChars=32 (ui.render; skipped; what is below it ran in its place)`
  for every occurrence, plus `[bad-render] $.ui.log: <the dim row's text>`.
  In the dev-mods session the same `/probe throw` showed only the command's
  `no answer came back` row, with no `∷` row (see open questions).
- Infinite loop in a `command.run` hook (capture `09`): the spinner ran
  (`✽ Catapulting… (21s)`, `esc to interrupt` on the mode line) and the
  interface stayed live; it was still running at 21 s, and by 61 s it had been killed:
  `∷ probe: probe was unloaded: it crashed the hooks worker` then
  `  ⎿  probe registered /probe but no answer came back. …`. The mod stayed
  unloaded (`Unknown command: /probe`) until its next file save reloaded it.
  The other mods (own workers) kept running. The documented budget is 10 s
  per hook (40 s without JIT) but a command a mod registered seems to run
  like a tool body; the kill came from the worker watchdog.
- Syntax error and `register` throw: 1.4.

**Console.** `console.log` / `console.error` print nothing on screen; the
debug log has `[probe] console.log: probe: console.log line` and
`[probe] console.error: probe: console.error line`. `$.ui.log(text)`
draws a transcript row `∷ probe: probe: ui.log line` (the plugin name is
prefixed) and logs `[probe] $.ui.log: …`. `$.ui.toast` logs
`$.ui.toast (hello): hello: loaded`.

**Persistence.**

- `$.store`: kept across reloads, `/clear`, restarts and sessions, and
  shared by every load of the same plugin name from an inline source (the
  dev-mods copy, `--plugin-dir`, `CLAUDE_CODE_PLUGIN_DIRS` and headless runs
  all counted the same `runs`: 1, 2, 3, 4, 5). On disk:
  `<cfg>/plugins/store/probe_inline-ca1f4f47eb6d.json` = `{ "runs": 3 }`.
  Built-ins keep theirs the same way (`cc-plugin-agents-md_builtin-b049b47b3618.json`).
- `$.state`: kept across a hot reload and across the worker crash
  (`count` went 1, 2, then 3 after the crash and reload), reset by `/clear`
  (a new session id: `count=1` again; the band's `isHidden` and the pane's
  list reset too).

**Tests.** `claude plugin test <dir>` runs every `*.test.ts(x)` under the
folder with Bun's runner (capture `plugin-test-tool-calls.txt`):

```
Testing the mod in <w>/tool-calls

hooks/pane.test.tsx:
(pass) the pane lists a tool call, on every surface [89.88ms]
(pass) a value an earlier version stored is declined [41.68ms]
(pass) a drawing the mod leaves goes to the engine [64.89ms]

 3 pass
 0 fail
Ran 3 tests across 1 file. [0.46s]
```

A failing test (capture `plugin-test-failing.txt`) prints
`(fail) fails on purpose [9.62ms]` then the assertion
(`AssertionError: expect(received).toBe()` / `Expected: 3` / `Received: 2`),
the totals, and exits 1.

## 4. Gated or conditional

| What | How it was on |
| --- | --- |
| Hot reloading of the dev-mods folder | Loading `/plugin-authoring` starts the watch; the first write turns mods on silently in auto (and bypass) mode, asks in manual mode (1.3). |
| `--plugin-dir` watch | On in an interactive session; headless loads once. `CLAUDE_CODE_PLUGIN_DIR_WATCH=1` watches in a long-lived headless host (skill text; not tried). |
| Docked panes, toast boxes, `BesidePrompt`, `Underlay` | The fullscreen renderer, which 2.1.339 used by default here (`/tui fullscreen` → `Already using the fullscreen renderer.`). `/tui classic` (stored as `"tui": "default"` in settings) restarts the session in the classic renderer: inline pane, toasts on the bar. |
| Docked pane | Width at least 110 columns; an unasked open waits until the person asked once (or 144 columns, per the skill text; not reached because the ask had been recorded). |
| Themes, `ContextMenu` | Desktop or mobile client only. |
| Debug lines | `--debug` / `--debug-file <path>`. |
| Plugin directory (Discover) | Needs the network; it failed offline. |

## 5. Open questions

1. Why the dev-mods session showed no `∷ probe: command.run hook skipped: …`
   row for `/probe throw` while the `--plugin-dir` session did. The skill
   says a failed hook of a mod the model wrote "comes back to you as a
   notice at your next turn"; no such notice reached the stub either.
2. The exact watchdog time for a hook that never yields (between 21 s and
   61 s here) and whether it differs for events other than `command.run`.
3. The `[-]` mark beside the band (collapse?) was not pressed; `e.props.isCollapsed`
   suggests it folds the band. **Settled (area 5, 2026-12-10, captures 57):**
   the mark is reached by the mouse only (Tab and the arrows keep the
   highlight on the band's Button). A click on it folds the band to one
   row `▸ plugin panel hidden · ctrl+x ctrl+a or click to show` in 246;
   a click on that row or `ctrl+x ctrl+a` unfolds it.
4. The first `ctrl+x tab` with no band drawn focused something that only
   showed as the mode line losing `(shift+tab to cycle)` (the beside cell or
   an empty band slot). **Settled (area 5, 2026-12-10, capture 58):** with
   a band hook that draws nothing and no pane, `ctrl+x tab` does nothing:
   the mode line keeps `(shift+tab to cycle)` and the next key types into
   the prompt.
5. The stray `settings.json to update hooks` line under a plugin
   PreToolUse ask.
6. `claude plugin enable probe@inline` also wrote `"probe@synced": false`.

## 6. Panes, the asked record and ui.open's refusals (area 5, 2026-12-10)

Claude Code 2.1.339, isolated as in §1, samples `tool-calls` and a
throwaway probe mod that logs what `$.ui.open` returns.

- `/tool-calls` (a mod's command that calls `$.ui.open`) counts as the
  person opening the pane: it docks at 120 columns (capture 56) and
  `CLAUDE_CONFIG_DIR/.claude.json` gains
  `"pluginPanes": {"asked": [{"plugin": "tool-calls", "id": "tool-calls"}]}`:
  a list of `{plugin, id}` objects. Claude Code reads the same shape back
  (pre-seeded, it seats that id from 110 columns).
- An open from `session.start` at 120 columns answers
  `{"isPlaced":false,"reason":"unasked below 144 columns (120 now): placed when the person opens it, or when the terminal is widened to 144 columns"}`
  (capture 61); for an id in the asked record at 100 columns:
  `unasked below 110 columns (100 now, an id the person opened before): placed when the person opens it, or when the terminal is widened to 110 columns`.
- An open from a `prompt.submit` hook at 120 columns answered
  `{"isPlaced":true}`: the person's submit counts as asking.
- Opening an id another plugin holds throws
  `<plugin>: ui.open: pane "tool-calls" is held by tool-calls: pick another id, or wait until tool-calls closes it (host check)`
  (capture 60), even while the holder's pane waits unplaced.
- Below 110 columns the pane is the inline box (capture 59, 60 columns).

### 6.1 The same checks on Claude Code 2.1.341 (2026-12-10)

Run again with the 2.1.341 binary (parity target since 2026-12-10),
same isolation: nothing changed.

- O3: the `[-]` mark is still reached by the mouse only; a click folds
  the band to `▸ plugin panel hidden · ctrl+x ctrl+a or click to show`
  (246), `ctrl+x ctrl+a` unfolds it (captures 62, 63).
- O4: with no band drawn and no pane, `ctrl+x tab` does nothing; the
  next key types into the prompt (capture 64).
- `/tool-calls` writes the same
  `"pluginPanes": {"asked": [{"plugin": "tool-calls", "id": "tool-calls"}]}`.
- The unasked reason and the held-pane text are word for word as in
  2.1.339 (capture 65 for the held pane).
- The type file a loaded mod gets starts `// Written by Claude Code
  2.1.341.` and adds the fill rule to `overflowY: 'scroll'`: "It takes
  the rows the rest leaves, so set no height on it, …" and "Each Box
  around it ignores `height`, `minHeight`, `position`, `flexWrap` and
  its other children's percentage heights."
- A Pane's `overflowY="scroll"` Box that holds more than it shows gives
  its last row to a count, in grey 246 on the pane's background:
  `↓ 29 more` at the top, `↑ 3 more · ↓ 26 more` scrolled, `↑ 29 more`
  at the end (captures 67, 68; 60 rows in a 34-row pane body). Nothing
  is drawn when it all fits.
