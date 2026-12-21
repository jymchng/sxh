# /mcp lists a project's rejected `.mcp.json` servers, 2.1.351 and 2.1.352 (D352-73)

Made 2026-12-20, offline, tmux 120x45, `env -i`, scratch HOME, trusted
project `~/proj` with a `.mcp.json` of two stdio servers (`alpha`, `beta`)
and `.claude/settings.local.json` `{"disabledMcpjsonServers":["beta"]}`;
dummy API key, tests/parity's stub, dead proxy. At the start both versions
ask `New MCP server found in this project: alpha` (options `Use this MCP
server`, `Use this and all future MCP servers in this project`, `Continue
without using this MCP server`; `enter to confirm · esc to reject`); Esc
was pressed, which rejects `alpha`. Then `/mcp`.

- 2.1.351 (`01-…`): no dialog; the record `No MCP servers loaded. If you just added one, restart Claude Code. If you declined a project's server, run claude mcp reset-project-choices first. claude doctor finds config problems. To add one, run claude mcp --help or see https://code.claude.com/docs/en/mcp`.
- 2.1.352 (`02-…`): the dialog opens: `MCP servers`, `0 servers`, a group heading ``Rejected (run `claude mcp reset-project-choices`, restart, and approve)`` with the rows `alpha · ◯ from this project's .mcp.json` and `beta · ◯ from this project's .mcp.json`, then `Learn more: https://code.claude.com/docs/en/mcp` and `esc to close`.

A server still waiting for its approval question was not produced here
(the start dialog always answers it); the bundle's heading for that group
is next to the Rejected one (see the D352-73 row).

## Pending approval, and with a loaded server, 2.1.353 (implementer d1, 2026-12-21): `d1-*.ansi`

Same set-up. A server waiting for its approval question was made by adding
`gamma` to `.mcp.json` after the start (the start dialog had asked about
`alpha` only, and Esc rejected it); then `/mcp`.

- `d1-mp353`: `0 servers`, then ``Pending approval (restart Claude Code and
  approve when asked)`` with `gamma · ◯ from this project's .mcp.json`, a
  blank row, then the Rejected group with `alpha`. The key row is `esc to
  close`; Down and Enter do nothing (the rows cannot be opened).
- `d1-mq353`: the same with a user server `usrv` in `~/.claude.json`:
  `1 server`, `User MCPs (<path>)` with `❯ ✘ usrv`, then the two groups.
  They come after the scope groups and are not counted; the cursor never
  reaches them (`enter to view · esc to close`).
