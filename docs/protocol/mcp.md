# Protocol: MCP server configuration (scopes, dynamic servers, `sxh mcp`)

The MCP methods (`mcp.list`, `mcp.approve`, …) are in
[extensions.md](extensions.md#mcp). This page describes where the daemon
finds the servers, the session keys of the dynamic scope, and
`mcp.reset_project_choices`. The scopes, file shapes and precedence are
Claude Code 2.1.337's (`claude mcp`), with `~/.claude.json` named
`~/.sxh.json` and `.claude` named `.sxh`.

## Capability strings (`runtime.capabilities`)

| Feature | Meaning |
|---|---|
| `mcp_scopes` | the scopes below; `scope` in `MCPServerInfo` can be `local`, `project`, `user`, `managed`, `enterprise`, `dynamic` or `plugin` |
| `mcp_dynamic_config` | the session keys `mcp_config`, `strict_mcp_config` and `mcp_non_interactive` |
| `mcp_reset_choices` | `mcp.reset_project_choices` |
| `mcp_ws` | servers with `type: "ws"` (WebSocket transport, subprotocol `mcp`); `transport` `ws` in `MCPServerInfo` |
| `mcp_local` | local-scope servers (`projects["<project>"].mcpServers` of `~/.sxh.json`) |

## Scopes

| Scope | Read from | Approval |
|---|---|---|
| `local` | `~/.sxh.json` `projects["<project>"].mcpServers` | none |
| `project` | `<workspace>/.mcp.json` `mcpServers`, only in a trusted workspace | per server (below) |
| `user` | `~/.sxh.json` top-level `mcpServers` | none |
| `managed` | the `managedMcpServers` key of the managed settings | none |
| `enterprise` | `managed-mcp.json` in the directory of the managed settings file (`/etc/sxh` on Linux, `/Library/Application Support/sxh` on macOS) | none |
| `dynamic` | the session key `mcp_config` | none |
| `plugin` | enabled plugins | enabling the plugin |

- `<project>` is the canonical git root of the workspace (the main checkout
  for a linked worktree), else the workspace.
- `~/.sxh.json` is `$SXH_CONFIG_DIR/.sxh.json` when that is set.
- Every file is read at every load and watched (2 s): a change reloads the
  workspace's servers without a restart (`extensions.reloaded` reason
  `mcp_config`).
- **Precedence** (Claude Code's object-spread merge): plugin < user <
  project (approved) < local < managed < dynamic. A name keeps the place of
  its first definition and the value of the strongest scope; the weaker one
  is a problem ("is replaced by a server of the same name in a stronger
  scope"). A pending or rejected project server does not hide a weaker one.
- **Enterprise**: when `managed-mcp.json` exists, only its servers and the
  managed ones are used; dynamic servers are ignored with a problem.
- **Policy**: settings `allowedMcpServers` / `deniedMcpServers` (entries
  `{serverName}`, `{serverCommand: [...]}`, `{serverUrl: "<pattern>"}`;
  the deny list wins; an absent allow list allows everything) and
  `allowManagedMcpServersOnly`. A blocked server is left out with a problem.
- **Approval of project servers**: by name, from the merged settings keys
  `enabledMcpjsonServers`, `disabledMcpjsonServers` and
  `enableAllProjectMcpServers`; `mcp.approve` writes them to the project's
  local settings file (`.sxh/settings.local.json`). Without settings files,
  the decision goes to `~/.sxh.json` `projects["<project>"]` (the same keys
  there, as Claude Code's older versions).
- **headersHelper** of a `local` or `project` server runs only when the
  workspace is trusted; otherwise the server fails with "headersHelper not
  run: this workspace has no persisted trust, so add the server at user
  scope or in a managed MCP config instead".

### Entry schema

Claude Code's (zod) schema; unknown keys (`cwd`, `disabled`, …) are
dropped, and `sxh mcp add-json` stores the parsed shape in this order.

| `type` | Fields |
|---|---|
| absent or `stdio` | `command` (non-empty), `args` (default `[]`), `env`, `timeout` (int > 0, ms), `alwaysLoad` |
| `sse`, `http` (`streamable-http` is stored as `http`) | `url`, `headers`, `headersHelper`, `oauth` `{clientId, callbackPort (int > 0), authServerMetadataUrl (https, ≤ 4096), scopes}`, `timeout`, `alwaysLoad`; `request_timeout_ms` is folded into `timeout` (at least 300000) |
| `ws` | `url`, `headers`, `headersHelper`, `timeout`, `alwaysLoad` |

`${VAR}` and `${VAR:-default}` are expanded in `command`, `args`, `env`,
`url` and `headers`; an unset variable without a default stays as written
and is reported as a problem. `timeout` below 1000 ms is ignored.
`alwaysLoad: true` keeps the server's tools out of `ToolSearch` deferral.

## Session configuration (dynamic scope)

`session.configure {session_id, …}` (controller role) accepts these keys;
they are stored in the session's `config` and inherited by its subagents.

| Key | Value | Meaning |
|---|---|---|
| `mcp_config` | JSON text `{"mcpServers": {name: entry}}` (≤ 1 MiB; `""` = none) | `--mcp-config`: the session's dynamic servers. An invalid document is `invalid params`. |
| `strict_mcp_config` | `"true"` or `""` | `--strict-mcp-config`: only the dynamic servers are used. Any other value is `invalid params`. |
| `mcp_non_interactive` | `"true"` or `""` (approver role) | a session nobody watches (`sxh -p`), as Claude Code's print mode: the project's `.mcp.json` is read even in an untrusted folder (print mode skips the trust dialog; a local or project `headersHelper` runs too), and pending project servers are used without asking. Rejected ones (`disabledMcpjsonServers`) stay off. |

Pending project servers are also used without asking in a
`bypassPermissions` session when the user or managed settings set
`skipDangerousModePermissionPrompt`. Neither applies when the session's
`setting_sources` leaves out `project`.

A client reads every `--mcp-config` argument (a file or JSON text), merges
their `mcpServers` and sends the result as `mcp_config`.

## `mcp.reset_project_choices {session_id}`

Approver. Removes the approvals and rejections of the project's
`.mcp.json` servers: the keys `enabledMcpjsonServers`,
`disabledMcpjsonServers` and `enableAllProjectMcpServers` of the local
settings file and of `~/.sxh.json` `projects["<project>"]`. The servers
are pending again (approval announced again) unless another settings file
approves them. Result: `{workspace, pending}` (the number of servers now
pending).

## `sxh mcp`

`sxh mcp add|add-json|add-from-claude-desktop|get|list|login|logout|remove|reset-project-choices|serve`
is Claude Code's `claude mcp` with the same arguments, outputs, errors and
exit codes. It runs in the `sxh-daemon` binary (`sxh-daemon mcp …`) and
needs no running daemon: it edits `~/.sxh.json` and `.mcp.json`, reads the
settings files, and checks a server's health by connecting to it.
`sxh mcp login` stores the OAuth grant where the daemon reads it
(`<data dir>/mcp-oauth.json`). Not implemented: `--web` and `--xaa`
(claude.ai connectors and cross-app access). `sxh mcp serve` offers sxh's
built-in tools over stdio (MCP, newline-delimited JSON-RPC).
