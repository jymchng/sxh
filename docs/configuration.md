# Configuration reference

JSON file (see `sxh.json.example`), `SXH_*` environment variables and
flags; precedence **defaults < file < environment < flags**. Validate
with `sxh config validate --config <file>`. The file is named by
`--config`/`-config`, or by `SXH_CONFIG` when no flag is given; `sxhd`,
`sxh` and `sxh-tui` all honour it, so a daemon started by a client reads
the client's file (same socket and data directory).

This file configures the daemon itself. Session behaviour (permission
rules per user, project and workspace, default mode and model,
environment, hooks) is configured in the layered settings files:
see [config.md](config.md). The `permissions` section below keeps
working as the lowest ("system") layer under those files.

## Top level

| Key | Env | Default | Meaning |
|---|---|---|---|
| `data_dir` | `SXH_DATA_DIR` | `~/.local/share/sxh` | state directory (db, socket, pid); created and kept at mode `0700` |
| `shutdown_timeout` | `SXH_SHUTDOWN_TIMEOUT` | `20s` | graceful drain budget |
| `database.path` | `SXH_DB_PATH` | `<data>/sxh.db` | SQLite file (WAL), mode `0600` |
| `database.busy_timeout` | `SXH_DB_BUSY_TIMEOUT` | `5s` | per-connection busy pragma |
| `database.max_conns` | `SXH_DB_MAX_CONNS` | `8` | pool size |
| `socket.path` | `SXH_SOCKET_PATH` | `<data>/sxh.sock` | Unix transport, mode `0600` ([file modes](protocol/transport.md#unix-socket)) |
| `http.enabled` | `SXH_HTTP_ENABLED` | `false` | HTTP/WS transport (opt-in, see [http](#http)) |
| `http.listen` | `SXH_HTTP_LISTEN` | `127.0.0.1:7600` | bind address |
| `http.allowed_hosts` | `SXH_HTTP_ALLOWED_HOSTS` | `[]` | extra accepted `Host` header values |
| `http.allowed_origins` | `SXH_HTTP_ALLOWED_ORIGINS` | `[]` | browser origins allowed to call the transport |
| `http.insecure_no_auth` | `SXH_HTTP_INSECURE_NO_AUTH` | `false` | disable the bearer token (loopback only) |
| `log.level` | `SXH_LOG_LEVEL` | `info` | debug/info/warn/error |
| `log.format` | `SXH_LOG_FORMAT` | `json` | json/text |
| `artifacts.dir` | `SXH_ARTIFACTS_DIR` | `<data>/artifacts` | content store |
| `artifacts.max_bytes` | — | `64MiB` | per-artifact cap |

Secrets (API keys) are referenced by **environment variable name**
(`api_key_env`) and never stored in config. Tokens in `auth.tokens` are
redacted in logs/errors.

## actor

| Key | Env | Default |
|---|---|---|
| `actor.mailbox_capacity` | `SXH_MAILBOX_CAPACITY` | `1024` |
| `actor.mailbox_policy` | `SXH_MAILBOX_POLICY` | `block` (`fail`, `drop`) |
| `actor.supervision.max_restarts` | `SXH_SUPERVISION_MAX_RESTARTS` | `3` |
| `actor.supervision.restart_window` | — | `30s` |
| `actor.supervision.backoff_initial` | — | `50ms` |
| `actor.supervision.backoff_max` | — | `2s` |

## workers

| Key | Env | Default |
|---|---|---|
| `workers.embedded` | `SXH_WORKERS_EMBEDDED` | `4` (concurrency bound) |
| `workers.lease_ttl` | `SXH_LEASE_TTL` | `30s` |
| `workers.heartbeat_interval` | `SXH_HEARTBEAT_INTERVAL` | `10s` |
| `workers.approval_wait_timeout` | `SXH_APPROVAL_WAIT_TIMEOUT` | `5m` |
| `workers.max_turn_iterations` | `SXH_MAX_TURN_ITERATIONS` | `25` |

## providers

```json
{
  "providers": {
    "default": "fake",
    "registry": {
      "fake":       { "type": "fake", "model": "sxh-fake-1" },
      "gpt":        { "type": "openai", "model": "gpt-4o-mini",
                      "base_url": "https://api.openai.com/v1",
                      "api_key_env": "OPENAI_API_KEY", "timeout": "60s" },
      "claude":     { "type": "anthropic", "model": "claude-sonnet-4-20250514",
                      "base_url": "https://api.anthropic.com",
                      "api_key_env": "ANTHROPIC_API_KEY", "timeout": "60s" }
    }
  }
}
```

Env overrides target the default provider: `SXH_PROVIDER_TYPE`,
`SXH_PROVIDER_MODEL`, `SXH_PROVIDER_BASE_URL`, `SXH_PROVIDER_API_KEY_ENV`.
The `fake` provider must remain configured (offline operation + tests).
Per-session selection: `session.config.provider` / `session.config.model`.

## tools

| Key | Env | Default |
|---|---|---|
| `tools.shell_timeout` | `SXH_SHELL_TIMEOUT` | `2m` |
| `tools.shell_max_timeout` | `SXH_SHELL_MAX_TIMEOUT` | `10m` |
| `tools.shell` | `SXH_SHELL` | the user's shell |
| `tools.shell_snapshot` | `SXH_SHELL_SNAPSHOT` | `true` |
| `tools.shell_snapshot_timeout` | `SXH_SHELL_SNAPSHOT_TIMEOUT` | `10s` |
| `tools.shell_snapshot_ttl` | — | `24h` |
| `tools.shell_output_limit` | — | `30000` |
| `tools.shell_env_allow` | — | `[]` |
| `tools.max_output_bytes` | `SXH_MAX_OUTPUT_BYTES` | `1MiB` |

## sandbox

```json
{ "sandbox": {
    "enabled": true,
    "auto_allow": true,
    "excluded_commands": ["docker *"],
    "network": { "allowed_domains": ["github.com", "*.npmjs.org"], "denied_domains": [] },
    "filesystem": { "allow_write": ["~/.cache/go-build"] }
} }
```

Confines the model's `execute_shell` commands at the operating-system level
(bubblewrap on Linux; `sandbox-exec` on macOS, untested). Off by default.
Semantics, backends and the `sandbox.status` method:
[protocol/sandbox.md](protocol/sandbox.md).

| Key | Env | Default | Meaning |
|---|---|---|---|
| `sandbox.enabled` | `SXH_SANDBOX` | `false` | Run `execute_shell` commands in the sandbox: writes only below the session's roots, its private `$TMPDIR` and `filesystem.allow_write`; no network except `network.allowed_domains`. |
| `sandbox.auto_allow` | — | `false` | Sandboxed commands run without a permission prompt (Claude Code's `autoAllowBashIfSandboxed`). Deny rules, plan mode, `dontAsk`, ask rules that name a command and protected or critical paths still apply. |
| `sandbox.allow_unsandboxed_commands` | — | `true` | Offer the model `dangerously_disable_sandbox`; such a call always asks. `false` ignores the parameter. |
| `sandbox.fail_if_unavailable` | — | `false` | When enabled but the sandbox cannot start (no `bwrap`, user namespaces off, unsupported platform), refuse shell commands instead of running them unsandboxed. |
| `sandbox.excluded_commands` | — | `[]` | Command patterns (shell permission-rule syntax, `docker *`) that run outside the sandbox, through the normal permission flow. |
| `sandbox.network.allowed_domains` | — | `[]` | Hosts sandboxed commands reach through the daemon's proxy: `host`, `*.domain` (subdomains only), IP or `localhost`, optional `:port`. Empty means no network. |
| `sandbox.network.denied_domains` | — | `[]` | Always refused, even when an allowed entry matches; a bare `*` is accepted. |
| `sandbox.filesystem.allow_write` | — | `[]` | Extra writable directories (absolute or `~/`), for example build caches. |
| `sandbox.bwrap_path` | — | `bwrap` on `PATH` | The bubblewrap binary (absolute). |

Invalid domain patterns, empty excluded patterns and relative
`allow_write` entries are rejected at startup.

## permissions

| Key | Env | Default |
|---|---|---|
| `permissions.default_effect` | `SXH_DEFAULT_EFFECT` | `allow` |
| `permissions.rules[].tools` | — | tool-name globs, e.g. `["execute_shell"]` |
| `permissions.rules[].effect` | — | `allow` / `deny` / `ask` |

First matching rule wins; unmatched tools take the default effect.
Suggested production baseline: allow read-only tools, `ask` for
`write_file`, `edit_file`, `execute_shell`, `git_commit`, worktrees;
`deny` for anything unlisted.

## auth

```json
{ "auth": { "tokens": { "<secret>": "admin", "<other>": "approver" } } }
```

Empty (default) = local trust on the Unix socket: its connections are
admin. With tokens set, anonymous Unix-socket connections are observers
and upgrade via `runtime.auth`; `SXH_AUTH_TOKEN` env adds an admin
token.

HTTP and WebSocket requests always need a bearer token: one of
`auth.tokens` (with its role), or, when `auth.tokens` is empty, the
token the daemon generates in `<data_dir>/http.token` (admin). There is
no anonymous HTTP/WS connection.

## http

```json
{ "http": {
    "enabled": true,
    "listen": "127.0.0.1:7600",
    "allowed_hosts": ["sxh.internal"],
    "allowed_origins": ["https://app.example"],
    "insecure_no_auth": false
} }
```

Off by default; the Unix socket is the local transport. Details and
rationale: [protocol/transport.md](protocol/transport.md).

| Key | Meaning |
|---|---|
| `enabled` | Serve `POST /rpc`, `GET /ws`, `/healthz` and `/metrics`. |
| `listen` | `host:port`. A non-loopback address (`0.0.0.0:7600`, `:7600`, a LAN address) requires `auth.tokens`; otherwise the daemon refuses to start. |
| `allowed_hosts` | `Host` header values accepted besides loopback names (`localhost`, `127.0.0.0/8`, `::1`) and the host of `listen`. An entry is `name` (any port) or `name:port`. Needed when clients reach the daemon under another name, for example behind a reverse proxy or on a wildcard listen address. Other hosts get `403`. Env: comma-separated. |
| `allowed_origins` | Exact `Origin` values (`scheme://host[:port]`, no path, no wildcard) of web applications allowed to call the daemon. Every other request that carries an `Origin` header gets `403`, including WebSocket upgrades. Env: comma-separated. |
| `insecure_no_auth` | `true` removes the bearer-token requirement: every local user and process is admin. Logged as a `WARN` at startup; refused (the daemon does not start) on a non-loopback `listen`. The Host, Origin and content-type checks stay on. |

The generated token file: `<data_dir>/http.token`, mode `0600`, written
atomically, reused across restarts, removed when `auth.tokens` or
`insecure_no_auth` make it unused. Delete it while the daemon is stopped
to rotate the token. `pkg/client` reads it for loopback URLs when no
token is given.

The transport is plain HTTP. For remote access put TLS in front of it (a
reverse proxy or an SSH tunnel) and use `auth.tokens`.
