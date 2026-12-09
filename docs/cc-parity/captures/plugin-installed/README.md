# /plugin Installed tab, Claude Code 2.1.339 (captured 2026-12-09)

Captured live in tmux (120x45) with an isolated `CLAUDE_CONFIG_DIR` and
`HOME`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, `ANTHROPIC_BASE_URL`
at a local stand-in and `HTTPS_PROXY` at a dead port; no login. Setup: a
local marketplace `localmkt` with plugin `hello` (a command `hi`, a skill
`wave`, an MCP server `echoer` that never answers), a user MCP server
`srvone` (two tools), user skills `greet` (run once) and `unused`.

## The list

```
  Plugins  Discover   Installed   Built-in   Marketplaces   Errors

  ⌕ Search installed items…

    Needs attention
    ✘ echoer             MCP     failed · from hello

    User
  ❯ ✔ hello              Plugin  localmkt
    ✔ srvone             MCP

    Skills
    ✔ greet              Skill   user · ~14 tok · 1× today
    ✔ unused             Skill   user · ~29 tok · never used

    All 10 built-in plugins →

  ↑/↓ to navigate · ←/→ to switch · Space to toggle · f to favorite · / to search · Enter to select · Esc to close
```

Colors: ✘ 211, ✔ 114, the kind word ("MCP", "Plugin", "Skill") and the
skill's meta dim (246), "· from hello" dim, "failed" plain. A plugin's
skills (`wave`) and the bundled skills are not listed. `~N tok` is
`round(len("<name> <description>")/4)` (`greet`: 56 characters → 14;
`unused`: 117 → 29).

## Space

- On a skill: on → name-only (`●`) → user-invocable-only (`◯`, "user-only")
  → off (`◯`, "off") → on, each written at once to
  `.claude/settings.local.json` `skillOverrides`. The row reads
  `● greet  Skill  name-only · user · ~14 tok · 1× today`.
- On an MCP server: written to the project's `disabledMcpServers`; the
  server leaves its group and the list ends with `❯ Show disabled (1)`;
  Enter there shows `Hide disabled (1)` then `User` / `◯ srvone  MCP  off`.
- On a plugin: `→ hello  Plugin  will turn off · localmkt` and
  "Changes apply when you close this menu" (sxh enables and disables
  plugins at once, through its trust prompt).

## Enter

A failed plugin server:

```
  plugin:hello:echoer
  MCP server

  Status:  ✘ failed
  Issue:   MCP server "plugin:hello:echoer" connection timed out after 30000ms
  Log:     ~/.cache/claude-cli-nodejs/…/mcp-logs-plugin-hello-echoer/2026-12-09T16-54-56-604Z.jsonl
  Plugin:  hello

  ❯ Reconnect
    Disable in this project
    Back

  ↑/↓ to navigate · ←/→ to switch · Enter to select · Esc to go back
```

Reconnect shows `✽ Reconnecting plugin:hello:echoer…`, then the view
again with `✘ Couldn't reconnect to plugin:hello:echoer`.

A connected server:

```
  srvone
  MCP server

  Status:           ✔ connected
  Command:          python3 -I …/mcpsrv.py
  Config location:  …/cfg/.claude.json
  Capabilities:     2 tools

  ❯ View tools
    Reconnect
    Disable in this project
    Back
```

View tools: `Tools for srvone` / `2 tools` / `❯ ping` `add`
("Enter to view · Esc to go back"); a tool: `ping` / `srvone` /
`Full name:  mcp__srvone__ping` / `Description` / `Parameters` /
`● msg: string · text`.

A disabled server: `Status: ◯ disabled`, Command, Config location,
`❯ Enable` / `Back`; Enable returns to the list with the server back in
its group.

A skill:

```
  greet

  Greet the user warmly by name when they say hello.

  Source:  user · ~14 tokens
  Usage:   1× · last used today
  Path:    …/cfg/skills/greet

  State:
  ❯ ✔ on
      name-only
      user-invocable-only
      off
```

Choosing name-only writes it at once and the list becomes
`❯ ✔ name-only` / `on` / `user-invocable-only` / `off`.

A plugin: `hello` / `Status: on · last used today` / Marketplace / Scope /
Version / description / `Installed components:` `● Commands: hi`
`● Skills: wave` `● MCP servers: echoer` / Disable plugin, Add to
favorites, Mark for update, Update now, Uninstall, Back to plugin list
(sxh keeps its own plugin view and trust prompt).

## Favorites ("f")

`f` on a plugin, server or skill row writes Claude Code's global state
file (`~/.claude.json`) key `favoritePlugins`: `"hello@localmkt"`,
`"mcp:plugin:hello:echoer"`, `"skill:userSettings:greet"`; `f` again
takes it out. The tab then starts with "Favorites" (after "Needs
attention", which wins for a failed server):

```
    Favorites
    ✔ hello              Plugin  localmkt
  ❯ … └ echoer           MCP     connecting…
```

A plugin's server is nested (`└ echoer`, no "from") when it is in its
plugin's group; in another group it reads `echoer  MCP  connecting… ·
from hello`. The plugin view offers "Add to favorites". The hint shows
"f to favorite" on an item row only.

## Not used recently

`~/.claude.json` keeps `pluginUsage`:
`{"hello@localmkt": {"usageCount": 0, "lastUsedAt": <ms>,
"lastUsedNumStartups": 1}}`, seeded on install/enable. Measured by
editing it and restarting (numStartups becomes 101 at start): with
`lastUsedNumStartups` 1, 13.9 days ago is not listed and 14 days is; 60
days ago with `lastUsedNumStartups` 91 (10 starts) is listed and 92 (9
starts) is not. So an enabled plugin is "Not used recently" when last
used at least 14 days and 10 starts ago:

```
    Not used recently
  ❯ ✔ hello              Plugin  localmkt · not used in 60 days

    User
    … echoer             MCP     connecting… · from hello
```

## Search

The query lists every kind flat, without the group headings; a
plugin's servers follow it as `└ echoer`:

```
  ⌕ e

  ❯ ✔ hello              Plugin  localmkt
    ✘ └ echoer           MCP     failed
    ✔ srvone             MCP
    ● greet              Skill   name-only · user · ~14 tok · 1× today
    ✔ unused             Skill   user · ~29 tok · never used
```

No match: `No installed items match "/zzz"`, hint `Esc to clear`.
