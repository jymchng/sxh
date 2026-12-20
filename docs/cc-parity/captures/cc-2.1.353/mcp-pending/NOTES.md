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
