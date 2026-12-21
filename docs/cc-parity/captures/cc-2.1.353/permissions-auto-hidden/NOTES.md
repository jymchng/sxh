# /permissions in auto mode hides the rules that are off (S352-09)

Made 2026-12-20 by implementer d1: offline, `env -i`, scratch HOME, dummy
API key, local stand-in for the API, dead proxy, tmux 120 columns, Claude
Code 2.1.353. `~/.claude/settings.json` allows `Bash(*)`, `Bash(python:*)`,
`Bash(ls:*)`, `Agent`, `Read`, `Bash(node *)`,
`WebFetch(domain:example.org)`, `PowerShell(*)` and `Bash`. Then
`/permissions`.

- `d1-permauto.ansi` (auto mode): the Allow tab's intro reads `Claude Code
  won't ask to use these tools. Rules off in auto mode are hidden.` and
  lists only `Bash(ls:*)`, `Read` and `WebFetch(domain:example.org)`: the
  rules auto mode sets aside (a whole shell, an interpreter, agents) are
  not shown.
The same list in manual mode was not kept (that run stopped at the "Make
auto mode your default permission mode?" question).
