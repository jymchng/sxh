<!-- Area 4 owns this page; this branch adds only the area 2 section
below. On merge, keep area 4's text above it. -->

## Area 2: tools, commands, config and classic hooks

Most of area 2 needs no protocol: a session's hooks modules hear the
engine where it acts (`tool.call`, `tool.check`, `tool.run`, `tool.list`,
`tool.describe`, `tool.offer`, `tool.judge`, `skill.prompt`, `vcs.isolate`,
`vcs.release`, `classic.*`), and what they change reaches clients through
the events clients already read. Three places need the client.

### Typed commands (`mods_command_run`)

`command.run` fires for every slash command the person types.

- `commands.list` answers `command_run_hooked: true` when a hooks module
  of the session hooks `command.run`.
- A command a mod registered (`$.command.register`) is listed by
  `commands.list` (`source: "plugin:<mod>"`, `plugin`), after
  `command.describe`. `commands.render` of it runs the mod's hook and
  answers `{ mod: true, output }`; the output row, `"<plugin>: <text>"`,
  is already recorded as a local command of the session. The client
  submits nothing.
- A custom command or skill: `commands.render` raises `command.run`
  first. When a hook answers in its place, the answer is
  `{ mod: true, output }` as above; otherwise the render is as before,
  with the arguments as the hooks passed them on.
- A built-in command the client runs itself: while `command_run_hooked`,
  the client first calls `commands.render { session_id, name, arguments,
  builtin: true }`. `{ builtin: true, arguments }` says to run it with
  those arguments; `{ mod: true, output }` says a hook answered in its
  place (row recorded).

### `/config` rows (`mods_config`)

The `/config` rows are the client's. It sends them so `config.describe`,
`config.set`, `$.config.list` and `$.config.set` can see them.

- `config.rows { session_id, rows: [ConfigRow] }` →
  `{ rows: [{ key, label, description?, hidden? }], set_hooked? }`.
  A row is `{ key, label, description?, kind: "boolean" | "choice" |
  "text" | "number", options?, value, is_locked?, scope?, setting? }`;
  `scope` (`user` or `local`) and `setting` name the settings key the
  daemon writes for a plugin's `$.config.set` (absent: the client writes
  the row, and a plugin's set is refused). The answer is the rows after
  `config.describe`: a hidden row is left out of the menu, a relabelled
  one shows the new label. The client sends the rows when the session
  starts and when the menu opens.
- `config.check { session_id, key, value }` → `{ value }` or
  `{ deny }`: `config.set` for a change made in the menu, called while
  `set_hooked`. The client writes the value answered, or shows the
  refusal and writes nothing.

### Mod tools in `mcp.list`

The tools a mod registers are served as an in-process MCP server named
after the mod: `mcp.list` lists it with `scope: "plugin"`,
`transport: "sdk"`, `status: "connected"` and its tools
(`tool_name: "mcp__<mod>__<tool>"`), and `/plugin` shows it as
"<mod> MCP".
