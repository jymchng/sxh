# Configuration reference

JSON file, `SXH_*` environment variables and
flags; precedence **defaults < file < environment < flags**. Validate
with `sxh config validate [--config <file>]`.

## Which file is read

`sxh-daemon`, the `sxh` subcommands and the terminal UI resolve the same
file, in this order:

1. the `-config` flag (`sxh-daemon -config`, `sxh --config`, `sxh daemon start --config`);
2. `$SXH_CONFIG`;
3. `$XDG_CONFIG_HOME/sxh/config.json` (normally `~/.config/sxh/config.json`), when it exists.

With none of them the built-in defaults and the environment apply. A file
named by the flag or by `SXH_CONFIG` must exist. When `sxh` starts the
daemon (autostart or `sxh daemon start`) it passes the resolved file and
socket explicitly, so both sides agree. The daemon reads the file and the
environment once, at start: run `sxh daemon stop` after changing them.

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
    "default": "claude",
    "registry": {
      "claude":     { "type": "anthropic", "model": "claude-opus-5-5",
                      "base_url": "https://api.anthropic.com",
                      "api_key_env": "ANTHROPIC_API_KEY", "timeout": "10m" },
      "gateway":    { "type": "openai", "model": "your-model",
                      "base_url": "http://localhost:4000/v1",
                      "api_key_env": "OPENAI_API_KEY", "timeout": "60s" }
    }
  }
}
```

`type` is `anthropic`, `openai` (any OpenAI-compatible endpoint through
`base_url`) or `fake`. `default` may be omitted when the registry has one
entry. Env overrides target the default provider: `SXH_PROVIDER_TYPE`,
`SXH_PROVIDER_MODEL`, `SXH_PROVIDER_BASE_URL`, `SXH_PROVIDER_API_KEY_ENV`;
`SXH_PROVIDER_DEFAULT` names it. Per-session selection:
`session.config.provider` / `session.config.model`.

### When no provider is configured

If neither the file nor `SXH_PROVIDER_DEFAULT`/`SXH_PROVIDER_TYPE` names
a provider, the daemon detects one from its environment:

| Variable set | Provider | Model | Base URL |
|---|---|---|---|
| `ANTHROPIC_API_KEY` | `anthropic` | `claude-opus-5-5` | `ANTHROPIC_BASE_URL`, else the Anthropic API |
| `OPENAI_API_KEY` (and no Anthropic key) | `openai` | `gpt-5` | `OPENAI_BASE_URL`, else the OpenAI API |

`SXH_PROVIDER_MODEL` selects another model. The key is referenced by the
variable's name (`api_key_env`) and is never written anywhere.

With no key either, the daemon still starts, with the placeholder
provider `unconfigured` (type `unconfigured`) as its default. It serves
sessions and history, rejects `turn.submit` with an explanation, and
`sxh` shows a first-run notice naming the variables and the file. There
is no silent fallback to a canned model.

### The fake provider

`fake` is the deterministic, scripted provider the tests use
(`script_path`, `SXH_FAKE_SCRIPT`). It is not part of an installed
daemon's configuration: it exists only when the file defines an entry of
type `fake`, or names `"default": "fake"` (the built-in entry
`sxh-fake-1` is then supplied), or `SXH_PROVIDER_TYPE=fake` is set.
Programs that build a configuration with `config.Default()` or
`config.Load` (in-process test daemons) still get it as the default.

## tools

| Key | Env | Default |
|---|---|---|
| `tools.shell_timeout` | `SXH_SHELL_TIMEOUT` | `60s` |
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
