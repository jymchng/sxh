# Configuration reference

JSON file (see `sxh.json.example`), `SXH_*` environment variables and
flags; precedence **defaults < file < environment < flags**. Validate
with `sxh config validate --config <file>`.

## Top level

| Key | Env | Default | Meaning |
|---|---|---|---|
| `data_dir` | `SXH_DATA_DIR` | `~/.local/share/sxh` | state directory (db, socket, pid) |
| `shutdown_timeout` | `SXH_SHUTDOWN_TIMEOUT` | `20s` | graceful drain budget |
| `database.path` | `SXH_DB_PATH` | `<data>/sxh.db` | SQLite file (WAL) |
| `database.busy_timeout` | `SXH_DB_BUSY_TIMEOUT` | `5s` | per-connection busy pragma |
| `database.max_conns` | `SXH_DB_MAX_CONNS` | `8` | pool size |
| `socket.path` | `SXH_SOCKET_PATH` | `<data>/sxh.sock` | Unix transport |
| `http.enabled` | `SXH_HTTP_ENABLED` | `true` | HTTP/WS transport |
| `http.listen` | `SXH_HTTP_LISTEN` | `127.0.0.1:7600` | bind address |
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

Empty (default) = local unix-socket trust, anonymous connections are
admin. With tokens set, anonymous HTTP/WS connections are observers and
upgrade via `runtime.auth`; `SXH_AUTH_TOKEN` env adds an admin token.
TLS/reverse-proxy is out of scope for the local daemon; do not expose
the HTTP listener unauthenticated.
