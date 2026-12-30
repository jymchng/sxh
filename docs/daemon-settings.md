# Daemon settings reference

The keys of a settings file that configure the daemon itself: the
`daemon` section, `providers`, `model` and `sandbox`. How the files are
found, which one wins and how they merge is in the guide,
[configuration.md](configuration.md); the keys of a session (permission
rules, `env`, hooks, output style) are in [config.md](config.md).

The daemon reads these keys from three places only:

| Source | File |
|---|---|
| user | `~/.sxh/settings.json` (`$SXH_CONFIG_DIR/settings.json` when that is set; `$SXH_SETTINGS_USER_FILE`, an absolute path, replaces the file) |
| flag | `sxh-daemon --settings <file-or-json>`, `sxh daemon start --settings`, `sxh --daemon-settings`, or `$SXH_DAEMON_SETTINGS` |
| managed | `/etc/sxh/managed-settings.json` and `/etc/sxh/managed-settings.d/*.json` (macOS: `/Library/Application Support/sxh/managed-settings.json` and its `.d` folder) |

**Moving the managed folder.** `CLAUDE_CODE_MANAGED_SETTINGS_PATH` (or
`SXH_MANAGED_SETTINGS_PATH`) names a folder that replaces the machine's
policy folder: its `managed-settings.json`, `managed-settings.d/*.json`,
`managed-mcp.json`, `.claude/skills` and `.claude/agents` are read instead
of `/etc/sxh`'s, and Claude Code's `/etc/claude-code` file is not read. A
value that names a `.json` file is that managed file. A relative path is
ignored. Trust model: managed settings win over every other scope, so the
variable is read only from the process environment of `sxh-daemon` (and
of the `sxh` command, for what it reads itself), which only the user who
starts it controls. A settings file's `env` never sets it, a client's
launch environment refuses it, and no session setting consults it.
Whoever sets the daemon's environment can already change what the daemon
runs, so the variable adds no power; it keeps project files, the model and
other clients from moving the policy. A daemon already running keeps the
folder it started with: `sxh daemon restart` after changing it. Built
from a best guess ([differences-from-cc.md](differences-from-cc.md#10-built-from-a-best-guess-owner-decision-2026-12-09)).

**Policy helpers.** `policyHelper` and `policyHelpers` in the managed
settings name a program that computes the managed settings. sxh-daemon
runs it when it starts and every `refreshIntervalMs`; it must print one
JSON object, `{"managedSettings": {...}}`, within `timeoutMs` (default
30 s). Its `managedSettings` replace the managed files (or, with
`"outputBehavior": "merge"`, merge over them) for the daemon's keys and
for every session. A helper that fails falls back to the entry's
`defaultSettings` or the map's `default`; with neither, `"onFailure":
"refuse"` (the default) stops the daemon from starting, naming the
failure, and `"continue"` starts it on the managed files with a warning
in `/status`. A refresh that fails keeps the last good output. The
exchange is a best guess
([differences-from-cc.md](differences-from-cc.md#10-built-from-a-best-guess-owner-decision-2026-12-09)).

Precedence: **defaults < user < flag < managed < `SXH_*` environment <
command-line flags**. A project's `.sxh/settings.json` cannot set them:
one daemon serves every project, and a checked-in file must not move the
daemon's socket or name its providers (`sandbox` is the exception: a
session reads it from its project and local settings too). Check them with `sxh doctor`
(`sxh --daemon-settings <file-or-json> doctor` for a flag file).

**Changes while the daemon runs** (OWN-101). The daemon reads
`providers`, the `daemon` section, `apiKeyHelper`, `customHeadersHelper`
and `proxyAuthHelper` once, at its start, and restarts itself when one
of them changes in these three sources: it checks the files every
second, and once an edit has stayed the same for a second it hands over
to a new daemon (as `sxh daemon restart` does: sockets, sessions and
attached clients stay) as soon as no turn is running. A daemon running
without a provider also restarts when a first key appears (`sxh auth
set`, an `apiKeyHelper`, `ANTHROPIC_API_KEY` or `ANTHROPIC_AUTH_TOKEN`
in a settings file's `env`), and every daemon restarts onto its own
binary when an install or a build replaces it with one that is not
older. An edit that does not load is not applied: the daemon keeps its
configuration. Clients are told (`runtime.restarting`,
[transport](protocol/transport.md#automatic-restarts)).
`SXH_DAEMON_AUTO_RESTART=0` in the daemon's environment turns this off.
`model` and `sandbox` apply to sessions without a restart; the
`processWrapper` launcher and the `SXH_*` variables of the daemon's
environment still need `sxh daemon stop` and a new start.

Every section of this page except `providers`, `model` and `sandbox`
lives under the top-level `daemon` key: `{"daemon": {"network": {…}}}`.
A config.json section written at the top level (`network`, `web`, `mcp`,
`http`, `auth`, `log`, `tools`, `artifacts`, …) is refused with the
place it has now, and the daemon does not start.

A complete, commented example of a user settings file, daemon keys
included, is [settings.example.jsonc](settings.example.jsonc) (plain
JSON: [examples/settings.json](../examples/settings.json)).

Keys are camelCase, as Claude Code writes its settings (`baseUrl`,
`leaseTtl`); the snake_case spelling of the same key is accepted too. A
key the daemon does not know under `daemon`, `providers` or `sandbox` is
an error that names the file and the key, with the nearest known key.

The daemon reads the files and the environment once, at start. After a
change in the files it restarts itself (see "Changes while the daemon
runs" above); run `sxh daemon restart` when that is turned off, and
`sxh daemon stop` and a new start after a change of its environment.
When `sxh` starts the daemon
(autostart or `sxh daemon start`) it passes the flag settings and the
socket explicitly, so both sides agree.

Versions up to 0.1.27 used `~/.config/sxh`, `~/.local/state/sxh` and
`~/.local/share/sxh`. sxh no longer reads those directories and does not
move them: move the files by hand, once, with the commands in
[storage layout, section 7](cc-parity/claude-storage.md#7-moving-from-the-xdg-directories-by-hand).

`config.json`, the `--config` flag and `$SXH_CONFIG` of sxh up to 0.1.27
are gone: see
[Coming from config.json](configuration.md#coming-from-configjson).

## Runtime directory

The daemon's socket lives in a runtime directory, apart from persistent
data. `sxh-daemon` (`sxh-daemon`), `sxh` and the TUI resolve it the same way
(`internal/runtimedir`), so they agree on the default socket path without
configuration. The candidates, in order:

| # | Directory | Source name |
|---|---|---|
| 1 | `$SXH_RUNTIME_DIR/<id>` | `SXH_RUNTIME_DIR` |
| 2 | `$XDG_RUNTIME_DIR/sxh/<id>` | `XDG_RUNTIME_DIR` |
| 3 | `<temp dir>/sxh-<uid>/<id>` (`$TMPDIR`, else `/tmp`; on Termux `$PREFIX/tmp`) | `tmp` |
| 4 | `<data_dir>/run` | `daemon.dataDir` |

`<id>` is 8 hex digits of the SHA-256 of the data directory's path: two
daemons of one user on different data directories never share a socket.

**Termux** (Android), as Claude Code 2.1.337 and later: when both
`TERMUX_VERSION` and `PREFIX` are set (Termux sets them; they are read
under their own names, with no `SXH_` alias, as Claude Code reads them),
the temporary folder of candidate 3 is `$PREFIX/tmp` (Termux has no
`/tmp`), and the ancestor check below stops at the app's own folder, two
levels above `$PREFIX` (`/data/data/com.termux` for
`/data/data/com.termux/files/usr`): the folders above it belong to
Android and cannot be inspected by an app.

| Variable | Use | Meaning |
|---|---|---|
| `TERMUX_VERSION` | reads | set by Termux; with `PREFIX`, turns on the Termux rules above |
| `PREFIX` | reads | Termux's install prefix; `$PREFIX/tmp` is the temporary folder, and the ancestor check stops two levels above it |

A candidate is used only when it passes these checks. Missing
directories are created with mode `0700`.

- The directory is a real directory, not a symlink, and the current user
  owns it. A wider mode is tightened to `0700`.
- Every ancestor is a directory owned by the user or by root that other
  users cannot write, unless it has the sticky bit (as `/tmp`). A
  group-writable ancestor passes only when it is the user's own and its
  group is the user's private group.
- A symlink among the ancestors belongs to the user or root, and what it
  points to passes the same checks.
- The socket path fits a Unix socket address (103 bytes).

A candidate that fails is **never used**. The daemon logs a `WARN` line
that names the path, its owner and mode and the fix, then tries the next
candidate:

```
runtime directory refused: '/tmp/sxh-1000' is owned by another user (owner 0:0, mode 0700) — use a private directory (SXH_RUNTIME_DIR / XDG_RUNTIME_DIR), or pass --socket
```

When every candidate fails the daemon exits with all the reasons.
`runtime.capabilities` reports the directory in use and the refused ones
(`runtime`), and `sxh doctor` shows them.

An explicit socket path (`daemon.socket.path`, `SXH_SOCKET_PATH`, `--socket`)
bypasses the resolution. If it points into one of the candidate
directories, that directory is still verified and a failure is an error.

**Session sockets.** Beside `sxh.sock` the daemon serves one socket per
open session in `<runtime dir>/s/<short>.sock` (falling back to
`<temp dir>/sxh-<uid>/<id>/s` when that folder fails the same checks or
the path would pass 103 bytes), with a registry file and a token file per
session in `<data_dir>/sessions`. The TUI carries the attached session's
traffic on it. `daemon.socket.noSessionSockets: true` (or
`SXH_NO_SESSION_SOCKETS=1`) turns them off; protocol details in
[protocol/transport.md](protocol/transport.md#session-sockets).

A process in a user namespace without a uid mapping (its uid reads as the
kernel overflow uid) cannot verify ownership: every candidate is refused
(`uid_collapse`), as in Claude Code; start it with a uid map (`unshare -Ur`)
or pass `--socket`. A symlink whose target does not exist on the path is
refused too (`dangling_link`).

**Moved from `<data_dir>/sxh.sock`.** Earlier versions put the socket in
the data directory. Nothing needs to be migrated:

- a client that finds nothing listening at the new path connects to a
  daemon that still answers at `<data_dir>/sxh.sock`;
- a new daemon removes a dead socket file left at the old path;
- to keep the old location, set `daemon.socket.path` (or `SXH_SOCKET_PATH`) to
  it.

Scripts that hard-code the old socket path (`~/.local/share/sxh/sxh.sock`
with the data directory of that time) must read the path
from `runtime.capabilities` (`runtime.socket`), or set `SXH_SOCKET_PATH`
for the daemon and themselves.

**The pid file sits beside the socket**: `<socket>.pid`. `sxh daemon stop`
with the `--settings`/`--socket` the daemon was started with (before or after
`daemon stop`: `sxh --daemon-settings s.json daemon stop`) signals that daemon,
or asks it over the socket, and never another daemon that shares the data
directory.

**Daemon state is closed to tools.** The model's tools cannot write the
runtime directories, the pid file or the daemon's own files in the data directory
(the database and its lock, `http.token`, `daemon.log`, `.credentials.json`, `credentials.json` and `credentials-meta.json` (the keys of `sxh auth set`, which tools cannot read either: [permissions](permissions.md#stored-api-keys)),
`~/.sxh.json`, and the `shell`, `shell-snapshots`, `session-env`,
`file-history`, `procs`, `sessions` and `run` folders), in any permission mode: see
[permissions](permissions.md#daemon-state).

## Top level

| Key | Env | Default | Meaning |
|---|---|---|---|
| `daemon.dataDir` | `SXH_DATA_DIR` | `~/.sxh` (`$SXH_CONFIG_DIR` when that is set) | state directory (db, memory, artifacts); created and kept at mode `0700` |
| `daemon.shutdownTimeout` | `SXH_SHUTDOWN_TIMEOUT` | `20s` | graceful drain budget |
| `daemon.database.path` | `SXH_DB_PATH` | `<data>/sxh.db` | SQLite file (WAL), mode `0600` |
| `daemon.database.busyTimeout` | `SXH_DB_BUSY_TIMEOUT` | `5s` | per-connection busy pragma |
| `daemon.database.maxConns` | `SXH_DB_MAX_CONNS` | `8` | pool size |
| `daemon.socket.noSessionSockets` | `SXH_NO_SESSION_SOCKETS` | `false` | turn the per-session sockets off ([session sockets](#runtime-directory)) |
| `daemon.socket.path` | `SXH_SOCKET_PATH` | `<runtime dir>/sxh.sock` | Unix transport, mode `0600` ([file modes](protocol/transport.md#unix-socket)). Unset or empty: the socket goes in the [runtime directory](#runtime-directory) |
| — | `SXH_RUNTIME_DIR` | unset | first choice for the [runtime directory](#runtime-directory) |
| — | `XDG_RUNTIME_DIR` | set by the login session | second choice: `$XDG_RUNTIME_DIR/sxh` |
| `daemon.http.enabled` | `SXH_HTTP_ENABLED` | `false` | HTTP/WS transport (opt-in, see [http](#http)) |
| `daemon.http.listen` | `SXH_HTTP_LISTEN` | `127.0.0.1:7600` | bind address |
| `daemon.http.allowedHosts` | `SXH_HTTP_ALLOWED_HOSTS` | `[]` | extra accepted `Host` header values |
| `daemon.http.allowedOrigins` | `SXH_HTTP_ALLOWED_ORIGINS` | `[]` | browser origins allowed to call the transport |
| `daemon.http.insecureNoAuth` | `SXH_HTTP_INSECURE_NO_AUTH` | `false` | disable the bearer token (loopback only) |
| `daemon.log.level` | `SXH_LOG_LEVEL` | `info` | debug/info/warn/error |
| `daemon.log.format` | `SXH_LOG_FORMAT` | `json` | json/text |
| `daemon.artifacts.dir` | `SXH_ARTIFACTS_DIR` | `<data>/artifacts` | content store |
| `daemon.artifacts.maxBytes` | — | `64MiB` | per-artifact cap |

Secrets (API keys) are referenced by **environment variable name**
(`apiKeyEnv`) and never stored in config. Tokens in `daemon.auth.tokens` are
redacted in logs/errors.

## actor

| Key | Env | Default |
|---|---|---|
| `daemon.actor.mailboxCapacity` | `SXH_MAILBOX_CAPACITY` | `1024` |
| `daemon.actor.mailboxPolicy` | `SXH_MAILBOX_POLICY` | `block` (`fail`, `drop`) |
| `daemon.actor.supervision.maxRestarts` | `SXH_SUPERVISION_MAX_RESTARTS` | `3` |
| `daemon.actor.supervision.restartWindow` | — | `30s` |
| `daemon.actor.supervision.backoffInitial` | — | `50ms` |
| `daemon.actor.supervision.backoffMax` | — | `2s` |

## workers

| Key | Env | Default |
|---|---|---|
| `daemon.workers.embedded` | `SXH_WORKERS_EMBEDDED` | `4` (concurrency bound) |
| `daemon.workers.leaseTtl` | `SXH_LEASE_TTL` | `30s` |
| `daemon.workers.heartbeatInterval` | `SXH_HEARTBEAT_INTERVAL` | `10s` |
| `daemon.workers.approvalWaitTimeout` | `SXH_APPROVAL_WAIT_TIMEOUT` | `5m` |
| `daemon.workers.maxTurnIterations` | `SXH_MAX_TURN_ITERATIONS` | `0` (no limit) |
| `daemon.workers.respawnDelay` | `SXH_RESPAWN_DELAY` | `10s` |

`daemon.workers.respawnDelay` is how long a turn that sxh-daemon lost in a
crash waits after the next start before it goes on, as Claude Code 2.1.337
respawns a background worker that exited unexpectedly after 10 seconds; the
agents view reads `exit -1; respawning` meanwhile. `0` resumes at once. A
planned restart (`sxh respawn`, `sxh daemon restart`) resumes at once.

`daemon.workers.maxTurnIterations` caps the model calls of one turn (each tool
round is one call). `0`, the default, means no limit, as in Claude Code's
interactive mode; any value up to `18446744073709551615` (the largest
unsigned 64-bit integer) sets a cap, and a turn that reaches it fails with
`agent: iteration limit N reached`. `daemon.goals.maxIterations` is the same
kind of limit for `/goal` continuation turns: `0` (default) means a goal
keeps going until its condition holds, the user clears it, or a turn fails
or is interrupted.

## goals

| Key | Default | Meaning |
|---|---|---|
| `daemon.goals.maxIterations` | `0` (no limit) | continuation turns of one `/goal` |
| `daemon.goals.provider`, `daemon.goals.model` | the session's provider, with its small, fast model | the model that evaluates whether a goal is met |
| `daemon.goals.evalTimeout` | `60s` | limit of one evaluation |
| `daemon.goals.checkinInterval` | `30m` | first "Goal check-in" while the evaluation waits for background work; negative turns check-ins off |
| `daemon.goals.modelTools` | `false` | offer the model the `SetGoal`, `GetGoal` and `PauseGoal` tools (setting `modelProposedGoals`); off as in Claude Code 2.1.346, which keeps them behind a server flag. `/goal` works either way |

## providers

sxh talks to as many providers as you name, each with its own endpoint,
credentials and models. This is the one place where sxh's configuration
departs from Claude Code's on purpose
([differences-from-cc.md](differences-from-cc.md)). Worked examples are
in the guide: [configuration.md, Providers](configuration.md#providers).

```json
{
  "model": "claude/claude-opus-5-6",
  "providers": {
    "claude":  { "type": "anthropic", "apiKeyEnv": "ANTHROPIC_API_KEY", "discoverModels": true },
    "gateway": { "type": "openai",
                 "baseUrl": "https://llm.example.com/v1",
                 "apiKeyEnv": "GATEWAY_API_KEY",
                 "discoverModels": true,
                 "models": [{ "id": "your-model", "aliases": ["fast"] }] }
  }
}
```

`providers` is an object of providers by name (1 to 64 characters, no
spaces, no `/`). Keys of one provider:

| Key | Type | Default | Meaning |
|---|---|---|---|
| `type` | string | required | `anthropic`, `openai` (any OpenAI-compatible endpoint through `baseUrl`) or `fake` |
| `baseUrl` | string | the API of the type | endpoint; for `openai` it ends in `/v1` |
| `apiKeyEnv` | string | — | **name** of the environment variable that holds the API key |
| `apiKeyHelper` | string | — | shell command that prints the API key (see [API key helper](#api-key-helper)) |
| `apiKeyHelperTtl` | duration | `5m` | how long the helper's key is kept |
| `headers`, `headerEnv`, `customHeadersEnv` | | — | [custom request headers](#custom-request-headers) |
| `customHeadersHelper` | string | — | shell command that prints a JSON object of headers added to the provider's model requests (Claude Code's `customHeadersHelper`); kept for `CLAUDE_CODE_CUSTOM_HEADERS_HELPER_TTL_MS` (default 5 minutes). The top-level key of that name is the helper of the default provider when that provider names none |
| `model` | string | first entry of `models`, else the first model the endpoint lists | the provider's default model |
| `models` | list | `[]` | the models you name: ids, or objects with `id`, `aliases`, `display`, `contextWindow`, `maxOutput`, `supportsEffort`, `supportsThinking`, `thinkingMode` (`adaptive` or `budget`, Anthropic only), `rejectsDisabledThinking`, `effortCostIndex` (relative cost per effort level, for `/effort`), `pricing`, `cacheControl` |
| `discoverModels` | bool | `false` | list the models of the endpoint (`GET {baseUrl}/models`; Anthropic: `GET /v1/models`) |
| `discoveryTimeout` | duration | `3s` | limit of one listing request |
| `discoveryTtl` | duration | `10m` | age after which a listing is fetched again |
| `allowedModels` | list of strings | all | allow list for configured and discovered models: ids or patterns with `*` and `?` |
| `fallbackModel` | string | — | model (`model` or `provider/model`) used when the provider stays overloaded |
| `effortMap` | object | — | rewrites an effort level for this endpoint (`{"xhigh": "high"}`) |
| `cacheControl` | `"auto"`, `true`, `false` | `"auto"` | `openai` only: send Claude Code's `cache_control` breakpoints on the chat content parts; `"auto"` for model ids that contain `claude`. A `models` entry's own `cacheControl` overrides it ([prompt caching](configuration.md#prompt-caching-over-openai-compatible-providers)) |
| `promptCacheKey` | `"auto"`, `true`, `false` | `"auto"` | `openai` only: send OpenAI's `prompt_cache_key` (the session's id); `"auto"` on api.openai.com, Azure OpenAI, OpenRouter, xAI, Moonshot and Fireworks |
| `promptCacheRetention` | `"in_memory"`, `"24h"` | — | `openai` only: OpenAI's `prompt_cache_retention`, sent with the key |
| `maxTokensField` | `"auto"`, `"max_tokens"`, `"max_completion_tokens"` | `"auto"` | `openai` only: the request field of the output limit. `auto` sends `max_completion_tokens` to OpenAI's reasoning models (o-series, gpt-5 and later) on api.openai.com and Azure OpenAI, `max_tokens` elsewhere; a 400 refusing the field is sent again once with the other, which the provider keeps for that model |
| `timeout` | duration | `10m` | limit for the response headers of one request |

A provider authenticates with `apiKeyEnv`, `apiKeyHelper`, an
`Authorization` header (`x-api-key` for `anthropic`) or a key stored
with `sxh auth set <provider>`; none of them is required at start, so a
provider can rely on a key stored later. A request that finds no key
fails with the fix (`No API key for provider "gw": $GW_KEY is not set in
the shell that started the session, sxh-daemon's environment or the
session's settings env, and no key is stored. … sxh auth set gw, or
export GW_KEY there and start sxh (or resume the session) from that
shell`), not retried; a provider whose `apiKeyEnv` is unset is still
sent the request without a key (for keyless local endpoints), and a 401
or 403 then gets the same message. Keys are never written in a settings
file. The order of the sources, the stored keys and how a key reaches a
running daemon are in
[configuration.md, Authentication](configuration.md#authentication).

**The list of a provider's models** is its `models`, completed by the
endpoint's listing when `discoverModels` is on, then reduced to
`allowedModels` when that is set. When the list is complete (`models`
without discovery, a successful listing, or an allow list) a model name
outside it is refused; otherwise any name is passed to the endpoint. A
listing is kept in `<dataDir>/cache/models/<provider>.json`, so a
restarted daemon and an endpoint that is down still have it; `/model`
refreshes it on request (`model.list {refresh: true}`).

**The default** is the top-level `model`: `provider/model`, `provider/`
(that provider's own default), or a bare model id or alias, which
selects the first provider (in file order) that lists it. Without
`model` the first provider of the file is the default. The same forms
work everywhere a model is named: `--model`, `/model`,
`session.configure {model}` and the `model` of a project's settings.

Environment overrides target the default provider: `SXH_PROVIDER_TYPE`,
`SXH_PROVIDER_MODEL`, `SXH_PROVIDER_BASE_URL`, `SXH_PROVIDER_API_KEY_ENV`,
`SXH_PROVIDER_CUSTOM_HEADERS` (see below); `SXH_PROVIDER_DEFAULT` names
it.

### Output limit

Every model call sends an explicit output limit (`max_tokens`, or
`max_completion_tokens` per `maxTokensField`), as Claude Code 2.1.337
does: the model's default output limit, capped at its upper limit.

- Claude models: Claude Code's table (for example `claude-sonnet-5-6`
  128000, `claude-sonnet-5` 64000/128000, `claude-sonnet-4-5` 32000/64000,
  `claude-opus-4-1` 32000), also when served through a gateway.
- Other models: the limit the model catalog states (a model's
  `max_output` in the configuration, or discovery's `max_output_tokens` /
  `max_tokens`) becomes the upper limit and the default; with none,
  32000 (upper limit 128000).
- `SXH_MAX_OUTPUT_TOKENS` / `CLAUDE_CODE_MAX_OUTPUT_TOKENS` (the SXH_
  name wins; a project's settings `env` applies) replaces the default,
  capped at the upper limit.
- A provider that refuses the limit and states its own (Anthropic's
  "max_tokens: N > M", OpenAI's "supports at most M") gets the request
  again once with M, which later requests for the model keep.

A response that stops at the limit is not the turn's answer: what it
said is kept, its tool calls do not run, and the model is asked to go
on with Claude Code's continuation text, at most 3 times in a row.
Then the turn ends with "API Error: Claude's response exceeded the N
output token maximum. To configure this behavior, set the
CLAUDE_CODE_MAX_OUTPUT_TOKENS environment variable." A compaction
summary cut at the limit is continued the same way, or the compaction
fails; it is never kept cut.

### API key helper

`apiKeyHelper` is Claude Code's setting of that name, per provider: a
command run with `/bin/sh -c` that prints the key on its standard
output (only the key). It behaves as Claude Code's:

- It runs when the provider is first used. The key is kept in memory
  for `apiKeyHelperTtl`; without that key, for the milliseconds of
  `CLAUDE_CODE_API_KEY_HELPER_TTL_MS` (`SXH_API_KEY_HELPER_TTL_MS`);
  without either, 5 minutes.
- After that time the kept key is still used while the command runs
  once in the background to replace it; when that run fails the kept
  key stays for another period.
- When the endpoint answers 401 the command runs at once and the
  request is sent again with the new key.
- A run may take 10 minutes. A failure fails the request with
  `apiKeyHelper failed: ` and `exited <code>: <standard error>`,
  `timed out`, `did not return a value` or `returned output that cannot
  be used as an API key: ...`.
- A key in the provider's `apiKeyEnv` variable (the session's settings
  `env`, the shell that started the session, or the daemon's
  environment) wins over the helper, as `ANTHROPIC_API_KEY` wins over
  `apiKeyHelper` in Claude Code; the helper wins over a key stored with
  `sxh auth set`, as it wins over the key of Claude Code's `/login`.
  When the endpoint refuses the variable's key (401), the helper runs
  again and the request is sent once more with its key when that is
  another one.
- Every settings change (any settings file) drops the kept key, as
  Claude Code clears its credential caches on a settings change: the
  next request runs the command again. The same holds for
  `customHeadersHelper` and for the stored key's 10-second cache.
- The key is never written to disk or to the log.

The top-level `apiKeyHelper` key of a settings file (where Claude Code
has it) is the helper of the default provider when that provider names
none; with no provider configured and no key in the environment it
selects the Anthropic API. The daemon reads it from the user, daemon
flag and managed settings.

```json
"vault": { "type": "openai", "baseUrl": "https://llm.example.com/v1",
           "apiKeyHelper": "/usr/local/bin/print-llm-key", "apiKeyHelperTtl": "15m" }
```

The `openai` type speaks the OpenAI **Chat Completions** API
(`POST {base_url}/chat/completions`, streamed), so it works with any
compatible endpoint: OpenAI, LiteLLM and other gateways, OpenRouter,
DeepSeek, vLLM, Ollama. The `anthropic` type speaks the Messages API.

### Company sign-in (inferenceIdpOidc)

Claude Code 2.1.347's company sign-in through device management. The
managed settings (only them: user, project and flag files and a policy
helper's output are not read for it) set `inferenceIdpOidc`, the
identity provider, and `env.ANTHROPIC_BASE_URL`, the https address of
the gateway:

```json
{ "inferenceIdpOidc": { "clientId": "sxh", "issuer": "https://idp.example.com",
                        "scopes": ["email"], "bearerTokenType": "id_token" },
  "env": { "ANTHROPIC_BASE_URL": "https://llm-gateway.example.com" } }
```

The object takes Claude Desktop's fields: `clientId`, `issuer` (or
`authorizationUrl` and `tokenUrl`), and optional `scopes`,
`bearerTokenType` (`id_token`, the default, or `access_token`),
`appendOfflineAccess`, `resource`, `redirectHost` and `redirectPort`.
`sxh auth login` signs in there (OpenID Connect code flow with PKCE;
the identity provider must allow the redirect address
`http://127.0.0.1:<port>/gateway-sign-in/callback`, with a fixed port
when `redirectPort` is set) and stores the token like a key (`sxh auth
logout` removes it). Every `anthropic` provider whose base URL is that
gateway, or the default provider when none is configured, then sends
`Authorization: Bearer <token>` as its only credential (no API key,
auth token or apiKeyHelper), renewed with the refresh token when it
expires or the gateway answers 401 or 403. Errors use Claude Code's
texts: `inferenceIdpOidc needs clientId, and issuer or both
authorizationUrl and tokenUrl`, `inferenceIdpOidc needs
ANTHROPIC_BASE_URL beside it, in env, set to the https address of your
gateway`.

### Session id headers

Every model request carries the id of the conversation it belongs to
(the sxh session id; a subagent's or teammate's requests carry the main
conversation's), the same on every turn, after `--resume` and
`--continue`, and new for a new or forked session:

| Header | Sent to |
|---|---|
| `X-Claude-Code-Session-Id` | every endpoint except api.anthropic.com, as Claude Code sends it |
| `X-SXH-Session-Id` | every endpoint |
| `X-Session-Id` | every endpoint (the header OpenCode sends) |

LLM gateways key on these. Command Code's Provider API, for one, refuses
a request without a session id (`session_id_required`) and accepts
`X-Claude-Code-Session-Id` or `X-Session-Id` in place of its own
`CommandCode-Session-Id`, so a Command Code provider needs no extra
setting. A custom header of the same name (below) replaces sxh's value.

### Custom request headers

Some endpoints want extra headers, or the key in a header other than
`Authorization: Bearer <api_key_env>`. Three settings per provider add
headers to every model and model-list request, in this order (later wins):

| Key | Value | Use for |
|---|---|---|
| `headers` | `{"Name": "value"}` | values that are not secret (they live in the file) |
| `headerEnv` | `{"Name": "ENV_VAR"}` | secrets: the header's value is read from `ENV_VAR` when the daemon starts; an unset variable adds no header |
| `customHeadersEnv` | `"ENV_VAR"` | an environment variable holding `Name: Value` lines, Claude Code's `ANTHROPIC_CUSTOM_HEADERS` format (you can name that variable itself) |

`SXH_PROVIDER_CUSTOM_HEADERS`, in the same `Name: Value` format, gives the
default provider headers without editing the file.

- An `Authorization` header (for `anthropic`, also `x-api-key`) **replaces**
  the key header sxh builds from `apiKeyEnv`; it is sent once. With such
  a header, `apiKeyEnv` is optional.
- `Host`, `Content-Length`, `Content-Type`, `Transfer-Encoding` and
  `Connection` cannot be set. Names must be valid header names; values
  must not contain line breaks. Errors are reported at start-up and never
  repeat a value.
- Header values are never written to the database, the log or any
  protocol response.

Example: a gateway whose key variable already holds `Bearer …`:

```json
"gateway": {
  "type": "openai",
  "baseUrl": "https://llm.example.com/v1",
  "headerEnv": {"Authorization": "GATEWAY_AUTHORIZATION"},
  "models": ["your-model"],
  "timeout": "120s"
}
```

### When no provider is configured

If neither a settings file nor `SXH_PROVIDER_DEFAULT`/`SXH_PROVIDER_TYPE` names
a provider, the daemon detects one from its environment and the keys
stored with `sxh auth set`:

| Key found | Provider | Model | Base URL |
|---|---|---|---|
| `ANTHROPIC_API_KEY`, or a key stored for `anthropic` | `anthropic` | `claude-opus-5-6` | `ANTHROPIC_BASE_URL`, else the Anthropic API |
| `OPENAI_API_KEY`, or a key stored for `openai` (and no Anthropic key) | `openai` | `gpt-5` | `OPENAI_BASE_URL`, else the OpenAI API |

`SXH_PROVIDER_MODEL` selects another model. The key is referenced by the
variable's name (`apiKeyEnv`) and is never written anywhere.

With no key either, the daemon still starts, with the placeholder
provider `unconfigured` (type `unconfigured`) as its default. It serves
sessions and history, rejects `turn.submit` with an explanation, and
`sxh` shows a first-run notice naming the variables and the file. There
is no silent fallback to a canned model.

### The fake provider

`fake` is the deterministic, scripted provider the tests use
(`scriptPath`, `SXH_FAKE_SCRIPT`). It is not part of an installed
daemon's configuration: it exists only when a settings file defines an
entry of type `fake` or `SXH_PROVIDER_TYPE=fake` is set.
Programs that build a configuration with `config.Default()` or
`config.Load` (in-process test daemons) still get it as the default.

## network

Outbound connections: model providers, model discovery, remote MCP
servers and their OAuth endpoints, and the sandbox proxy's upstream all
use one transport (`internal/netx`). Claude Code's environment variables
work unchanged; the file keys are fallbacks for when no variable is set.
Comparison with Claude Code, row by row:
[cc-parity/networking.md](cc-parity/networking.md).

```json
{ "daemon": { "network": {
    "proxy": "http://proxy.corp:8080",
    "noProxy": "localhost,.corp.example,10.0.0.0/8",
    "extraCaCerts": "/etc/ssl/corp-root.pem",
    "clientCert": "/etc/sxh/client.crt",
    "clientKey": "/etc/sxh/client.key",
    "clientKeyPassphraseEnv": "CORP_KEY_PASS",
    "maxRetries": 10,
    "apiTimeout": "10m",
    "streamIdleTimeout": "5m"
} } }
```

| Key | Environment (first set wins) | Default | Meaning |
|---|---|---|---|
| `proxy` | `https_proxy`, `HTTPS_PROXY`, `http_proxy`, `HTTP_PROXY` | none | One `http://` or `https://` proxy for every request, credentials allowed (`http://user:pass@host:port`). A value without a scheme is read as `http://` (not with `CLAUDE_CODE_DISABLE_PROXY_SCHEME_REPAIR=1`). A SOCKS proxy in the environment is refused request by request, as in Claude Code: "The proxy setting (HTTPS_PROXY or ALL_PROXY) is not an http or https URL, so this request was not sent."; hosts in `NO_PROXY` still go direct. A SOCKS `network.proxy` is refused at start-up. `ALL_PROXY` is not read. |
| `noProxy` | `NO_PROXY`, `noProxy` (joined when both are set) | none | Hosts reached directly: `*`, `host`, `.domain` or `*.domain` (with subdomains), `host:port`, IP, CIDR; separated by commas or spaces. Loopback addresses are proxied unless listed here. |
| `extraCaCerts` | `SXH_EXTRA_CA_CERTS`, `NODE_EXTRA_CA_CERTS` | none | PEM file of CAs trusted besides the system store (`SSL_CERT_FILE`, `SSL_CERT_DIR` change the system store). |
| `certStore` | `SXH_CERT_STORE`, `CLAUDE_CODE_CERT_STORE` | system store | Accepted for compatibility; both sources mean the system store. |
| `clientCert`, `clientKey` | `SXH_CLIENT_CERT`/`SXH_CLIENT_KEY`, `CLAUDE_CODE_CLIENT_CERT`/`CLAUDE_CODE_CLIENT_KEY` | none | Mutual TLS. The files are re-read when they change. |
| `clientKeyPassphraseEnv` | `SXH_CLIENT_KEY_PASSPHRASE`, `CLAUDE_CODE_CLIENT_KEY_PASSPHRASE` | none | Name of a variable holding the key's passphrase (the passphrase itself never goes in the file). |
| — | `NODE_TLS_REJECT_UNAUTHORIZED=0`, `SXH_TLS_REJECT_UNAUTHORIZED=0` | verify | Turns certificate verification off (logged as a warning). |
| `maxRetries` | `SXH_MAX_RETRIES`, `CLAUDE_CODE_MAX_RETRIES` | `10` (at most 15) | Retries of a failed model request: 500 ms doubling to 32 s plus up to 25% jitter; `Retry-After`/`retry-after-ms` honoured, more than 60 s fails at once. `SXH_OVERLOADED_RETRY_BASE_DELAY_MS` / `_MAX_DELAY_MS` (or `CLAUDE_CODE_OVERLOADED_RETRY_BASE_DELAY_MS` / `_MAX_DELAY_MS`) tune 529 backoff. |
| `apiTimeout` | `SXH_API_TIMEOUT` (duration), `API_TIMEOUT_MS` | `10m` (`0` = none) | Wait for a model response's headers. A provider's own `timeout` wins over this key (not over the variables). |
| `streamIdleTimeout` | `SXH_STREAM_IDLE_TIMEOUT` (duration), `SXH_STREAM_IDLE_TIMEOUT_MS` or `CLAUDE_STREAM_IDLE_TIMEOUT_MS` (milliseconds, raised to 5 min) | `5m` (at most 30 min; `0` off) | Abort a response stream that sends nothing for this long. `API_FORCE_IDLE_TIMEOUT=0` disables it. |
| — | `SXH_DISABLE_RESPONSE_COMPRESSION`, `CLAUDE_CODE_DISABLE_RESPONSE_COMPRESSION` | off | Ask servers for uncompressed responses. |

Also read from the environment:

- `ANTHROPIC_BASE_URL`, `ANTHROPIC_API_KEY`, `ANTHROPIC_CUSTOM_HEADERS`
  (or `SXH_ANTHROPIC_BASE_URL`, `SXH_ANTHROPIC_API_KEY`,
  `SXH_ANTHROPIC_CUSTOM_HEADERS`) fill the unset `baseUrl`,
  `apiKeyEnv` and `customHeadersEnv` of every `anthropic` provider
  (configured values win).
- `MCP_TIMEOUT`, `MCP_TOOL_TIMEOUT`, `MCP_CONNECT_TIMEOUT_MS`
  (milliseconds), `MCP_CONNECTION_NONBLOCKING`,
  `MCP_SERVER_CONNECTION_BATCH_SIZE`,
  `MCP_REMOTE_SERVER_CONNECTION_BATCH_SIZE`, `MCP_PROTOCOL_NEGOTIATION`
  and `MCP_OAUTH_CALLBACK_PORT`: see [mcp](#mcp).
- `MAX_MCP_OUTPUT_TOKENS` (default 25000, 4 characters a token): the
  size limit of one MCP tool result, as Claude Code. A larger text
  result is saved in the session's tool-results directory and the model
  reads Claude Code's message naming the file; with
  `ENABLE_MCP_LARGE_OUTPUT_FILES=false` it is cut instead and ends with
  `[OUTPUT TRUNCATED - exceeded N token limit]`. A tool may raise its
  own limit with `_meta["anthropic/maxResultSizeChars"]` (at most
  500,000 characters). An error result over 11,024 characters keeps its
  first and last 5,000. A result within the token limit but over 50,000
  characters (or over the tool's own limit) is saved as
  `tool-results/<tool use id>.txt` and the model reads Claude Code's
  `<persisted-output>` block with its first 2 KB (Claude Code 2.1.346).
  A result estimated over 10,000 tokens carries
  `data.large_response_tokens` for the clients' "Large MCP response"
  line. One message of a server is at most 16 MiB.
- `MCP_SDK_GENERATION` (`v2`, the default, or `v1`; read by
  sxh-daemon): as in Claude Code 2.1.346, `v1` keeps the older
  handshake (`initialize` without the `server/discover` probe) and the
  relaxed sign-in checks: an OAuth redirect whose `iss` names another
  authorization server is only logged. With `v2` it ends the sign-in
  (`Issuer mismatch in authorization response (expected <a>, received
  <b>)`). Another value is ignored with a warning.
- `CLAUDE_CODE_RESUME_TOKEN_THRESHOLD` (default 100000) and
  `CLAUDE_CODE_RESUME_THRESHOLD_MINUTES`: read by the TUI, the size and
  the idle time from which resuming a conversation asks
  `Resume this conversation?` first.
- `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC` (`SXH_DISABLE_NONESSENTIAL_TRAFFIC`), `DISABLE_TELEMETRY`,
  `DO_NOT_TRACK`, `DISABLE_ERROR_REPORTING`, `DISABLE_AUTOUPDATER` are
  accepted. sxh sends no telemetry or error reports, so the telemetry
  and error-report variables change nothing. `DISABLE_AUTOUPDATER`
  (also `DISABLE_UPDATES`) and `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`
  turn off the terminal client's auto-updater, which otherwise checks
  for a newer release at start and every 30 minutes;
  `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC` also turns `/feedback` and
  `/bug` off (next item).
- `DISABLE_FEEDBACK_COMMAND`, `DISABLE_BUG_COMMAND` and
  `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC` (a true value):
  `/feedback` and `/bug` stay listed and answer `/feedback has been
  disabled via the DISABLE_FEEDBACK_COMMAND environment variable`,
  naming the first of the three that is set (Claude Code 2.1.351).
  The claude-code-guide agent's prompt then points to the issues page
  instead of `/feedback`.
  Read by the TUI from the user settings' `env`, then its own
  environment. `DISABLE_DOCTOR_COMMAND` removes `/doctor` from the
  session's commands (`Unknown command: /doctor`); read from the
  session's settings `env`, then the daemon's environment.
- `BASH_DEFAULT_TIMEOUT_MS` (default 120000) and `BASH_MAX_TIMEOUT_MS`
  (default 600000, never below the default): the timeouts of the Bash
  tool. `BASH_DEFAULT_BACKGROUND_TIMEOUT_MS` (default 1800000, only
  raised, never below the Bash default timeout): how long a background
  command may run in a session nobody watches (`-p`, the SDK) before it
  is stopped; at most 2 hours, or `BASH_MAX_TIMEOUT_MS` when that is
  longer. A single-prompt `-p` run uses 10 minutes and ignores the
  variable. `BASH_MAX_OUTPUT_LENGTH` (default 30000, at most 150000): the
  characters of a command's output the model reads; the
  `bashOutputMaxChars` setting replaces it. These, and the variables of
  the table below that tune tools, are read from the session's
  environment: the `env` of its settings files over the daemon's own.
- `FORCE_HYPERLINK`: `0` or `false` turns OSC 8 links off in the TUI,
  any other value on (after `SXH_TUI_HYPERLINKS`).

Before a project folder is trusted, its settings files are not read,
except the `env` variables of Claude Code's short list (220 names:
`ANTHROPIC_DEFAULT_*`, `ANTHROPIC_MODEL`, `BASH_*`, `MCP_*`, the
prompt-cache, compaction and timeout variables, …) and the switch
variables that only turn something off, set to a true value
(`DISABLE_TELEMETRY=1`, `CLAUDE_CODE_DISABLE_WEB_FETCH=1`, …). The other
names are listed in a note of `settings.get` (`Ignoring … in the env
block of .sxh/settings.json: this folder is not trusted …`).

Every model request carries an `X-Client-Request-Id` (UUID), quoted in
provider error messages, and the User-Agent `sxh/<version> (external,
daemon)`.

**Settings files.** The variables above (the list is
`netx.SettingsEnvKeys`; each Claude Code name is also accepted under its
`SXH_` name) may also be set in the `env` object of a settings file, as
Claude Code users do in `~/.claude/settings.json` or a project's
`.claude/settings.json`. At start the daemon applies, lowest first:
`~/.claude/settings.json` (or `$CLAUDE_CONFIG_DIR/settings.json`), sxh's
user file (`~/.sxh/settings.json`), Claude Code's managed file
(`/etc/claude-code/managed-settings.json`, macOS
`/Library/Application Support/ClaudeCode/managed-settings.json`), sxh's
managed file. A file's value wins over the launch environment, as in
Claude Code. Each applied name is logged (`network variable from settings
env`).

**Per project.** One daemon serves many workspaces, so a project's
settings never change the daemon's process environment. Instead every
request the daemon sends for a session (model calls, model discovery,
remote MCP servers and their OAuth endpoints) uses that session's
*effective environment*: the daemon's environment overlaid by these
layers, lowest first (Claude Code's order: user < project < local <
command line < managed; at each level sxh's file is above Claude Code's):

| Layer | File | Variables taken |
|---|---|---|
| claude-user | `~/.claude/settings.json` (`$CLAUDE_CONFIG_DIR`) | network variables |
| user | sxh's user file | all of `env` |
| claude-project | `<workspace>/.claude/settings.json` | network variables |
| project | `<workspace>/.sxh/settings.json` | all of `env` |
| claude-local | `<workspace>/.claude/settings.local.json` | network variables |
| local | `<workspace>/.sxh/settings.local.json` | all of `env` |
| profile, flag | the session's profile and `--settings` | all of `env` |
| claude-managed | Claude Code's managed file | network variables |
| managed | sxh's managed file | all of `env` |

Workspace files count only for a trusted workspace and when the
session's setting sources include them. From this environment come the
proxy and `NO_PROXY`, CA bundle and client certificate, `API_TIMEOUT_MS`
and the stream idle timeout, the retry variables, the provider's key
(`apiKeyEnv`), custom headers (`headerEnv`, `customHeadersEnv`,
`ANTHROPIC_CUSTOM_HEADERS`) and, for an `anthropic` provider without a
configured `baseUrl`, `ANTHROPIC_BASE_URL`. Sessions whose network
settings agree share one transport (and its connection pool); a changed
settings file takes effect from the session's next turn (remote MCP
servers: from their next connection). An unusable proxy in a project's
settings makes that project's requests fail (a SOCKS URL with Claude
Code's "not an http or https URL" text, any other with the variable's
name), and is logged; other workspaces are unaffected. The
same `env` still reaches the project's shell commands (sxh's files;
Claude Code's project files are read for the network variables only).

**Shell commands** inherit the proxy variables and get the derived ones
other tools read (Yarn, npm, global-agent, Electron, Docker, the Google
Cloud SDK, fsspec, the JVM); a variable the command already has is kept.
Sandboxed commands go through the sandbox proxy instead, which forwards
allowed connections through the corporate proxy (see [sandbox](#sandbox)).

The launch environment and the user and managed files are read once, at
start: run `sxh daemon stop` after a change there. A bad proxy value in
them stops the daemon with the variable's name. Project files are read
per session, as above.

### Stored keys

`sxh auth set <provider>` stores a key in the macOS Keychain (service
`sxh-api-key-<provider>`), the Linux secret service (through
`secret-tool`) or `<sxh dir>/credentials.json` (`0600` in a `0700`
directory); `sxh auth remove` deletes it. The daemon reads the key at
each request (kept 10 seconds). Details:
[configuration.md, Storing a key](configuration.md#storing-a-key-sxh-auth).

| Variable | Default | Meaning |
|---|---|---|
| `SXH_CREDENTIAL_STORE` | `keychain` on macOS; `secret-tool` on Linux when it is installed in a system directory (`/usr/bin`, `/bin`, `/usr/local/bin`, `/run/current-system/sw/bin`; never found through `PATH`) and a secret service answers; else `file` | the store of `sxh auth` and of the daemon's stored keys: `keychain`, `secret-tool` or `file`. Set it the same for `sxh` and sxh-daemon. With `keychain` or `secret-tool` a key the store refuses goes to the file; a key is read first from the store that took it (`credentials-meta.json`, which also keeps the salt of the key ids and the host each key is bound to) |

### Plugin options

A plugin's `userConfig` options and its MCPB servers' `user_config`
fields ([plugin.json](extensions.md#plugins)) are kept as Claude Code
2.1.351 keeps them:

| What | Where |
|---|---|
| plain values | user settings `pluginConfigs["<plugin id>"].options` (an MCPB server's: `pluginConfigs["<plugin id>"].mcpServers["<server>"]`), typed (numbers and booleans as JSON numbers and booleans) |
| sensitive values | the credential store of `SXH_CREDENTIAL_STORE`, one item for every plugin: Keychain service `sxh-plugin-secrets` (with the config folder's hash when `SXH_CONFIG_DIR` is set), secret service label `sxh plugin secrets`, or the `pluginSecrets` member of `<sxh dir>/credentials.json`; `{"<plugin id>": {key: value}, "<plugin id>/<server>": {…}}` |

The daemon reads the secrets when it loads the plugins (kept 10 seconds).
`sxh plugin uninstall` (of the last scope, without `--keep-data`) and
`sxh plugin marketplace remove` delete a plugin's options and secrets;
`Its saved options and secrets may not have been deleted.` says when
the store refused. A `--plugin-dir` or folder plugin's id is
`<name>@inline`.

## Environment variables shared with Claude Code

Every variable sxh reads or sets under a Claude Code name (`CLAUDE_CODE_*`,
`CLAUDE_*`, `ANTHROPIC_*`) has an `SXH_` equivalent with the same
behaviour: `CLAUDE_CODE_X` is `SXH_X`, `CLAUDE_X` is `SXH_X`, and
`ANTHROPIC_X` is `SXH_ANTHROPIC_X`. When both names are set in the same
place, the `SXH_` name wins (an empty value counts as unset when the
other name has one). In layered environments (a project's settings over
the daemon's environment, see [network](#network)) the pair is resolved
per layer: a project file that sets `CLAUDE_CODE_MAX_RETRIES` overrides
`SXH_MAX_RETRIES` from the launch environment. Both names are accepted
in a settings file's `env`. Variables sxh *sets* for the processes it
starts (hooks, MCP servers, monitors, shell commands) are set under both
names. The table is `internal/envx` (`envx.Aliases`); a test fails when
the source uses a Claude Code name that has no entry.

| SXH name | Claude Code name | Use | Meaning |
|---|---|---|---|
| `SXH_ANTHROPIC_API_KEY` | `ANTHROPIC_API_KEY` | reads | API key of the anthropic provider (discovered provider, or an anthropic provider without api_key_env) |
| `SXH_ANTHROPIC_BASE_URL` | `ANTHROPIC_BASE_URL` | reads | base URL of an anthropic provider that configures none |
| `SXH_ANTHROPIC_CUSTOM_HEADERS` | `ANTHROPIC_CUSTOM_HEADERS` | reads | extra request headers ("Name: Value" lines) of an anthropic provider that configures none |
| `SXH_MAX_OUTPUT_TOKENS` | `CLAUDE_CODE_MAX_OUTPUT_TOKENS` | reads | max_tokens of every model call on every provider (default: the model's default output limit; capped at the model's upper limit; see "Output limit") |
| `SXH_MAX_RETRIES` | `CLAUDE_CODE_MAX_RETRIES` | reads | retries of a failed model request (default 10, at most 15) |
| `SXH_DISABLE_NONSTREAMING_FALLBACK` | `CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK` | reads | a model response stream that fails is retried as a stream, not sent again without streaming (Anthropic providers) |
| `SXH_OVERLOADED_RETRY_BASE_DELAY_MS` | `CLAUDE_CODE_OVERLOADED_RETRY_BASE_DELAY_MS` | reads | base backoff of overloaded (529/503) retries, milliseconds |
| `SXH_OVERLOADED_RETRY_MAX_DELAY_MS` | `CLAUDE_CODE_OVERLOADED_RETRY_MAX_DELAY_MS` | reads | backoff cap of overloaded retries, milliseconds |
| `SXH_STREAM_IDLE_TIMEOUT_MS` | `CLAUDE_STREAM_IDLE_TIMEOUT_MS` | reads | stream idle timeout in milliseconds (raised to 5 min, no upper limit); SXH_STREAM_IDLE_TIMEOUT (a duration, taken as is) wins over both |
| `SXH_DISABLE_RESPONSE_COMPRESSION` | `CLAUDE_CODE_DISABLE_RESPONSE_COMPRESSION` | reads | ask servers for uncompressed responses |
| `SXH_DISABLE_FEATURE_FLAGS` | `CLAUDE_CODE_DISABLE_FEATURE_FLAGS` | reads | true: Claude Code's flag-gated features take their off state; in sxh it turns off the holdsTools early send (OWN-046) |
| `SXH_CUSTOM_OAUTH_URL` | `CLAUDE_CODE_CUSTOM_OAUTH_URL` | reads | any value turns off the holdsTools early send, as in Claude Code (sxh has no Anthropic account sign-in) |
| `SXH_USE_BEDROCK` | `CLAUDE_CODE_USE_BEDROCK` | reads | true turns off the holdsTools early send, as for a non-first-party provider in Claude Code (sxh picks providers in its config) |
| `SXH_USE_VERTEX` | `CLAUDE_CODE_USE_VERTEX` | reads | true turns off the holdsTools early send, as for a non-first-party provider in Claude Code |
| `SXH_USE_FOUNDRY` | `CLAUDE_CODE_USE_FOUNDRY` | reads | true turns off the holdsTools early send, as for a non-first-party provider in Claude Code |
| `SXH_USE_ANTHROPIC_AWS` | `CLAUDE_CODE_USE_ANTHROPIC_AWS` | reads | true turns off the holdsTools early send, as for a non-first-party provider in Claude Code |
| `SXH_USE_ANTHROPIC_GOOGLE_CLOUD` | `CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD` | reads | true turns off the holdsTools early send, as for a non-first-party provider in Claude Code |
| `SXH_USE_MANTLE` | `CLAUDE_CODE_USE_MANTLE` | reads | true turns off the holdsTools early send, as for a non-first-party provider in Claude Code |
| `SXH_DISABLE_NONESSENTIAL_TRAFFIC` | `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC` | reads | any value turns the auto-updater and the holdsTools early send off (sxh sends no telemetry); a true value turns `/feedback` and `/bug` off, as Claude Code 2.1.351; plugin installs leave the plugin's dependencies out, as Claude Code does |
| `SXH_PLUGIN_CACHE_DIR` | `CLAUDE_CODE_PLUGIN_CACHE_DIR` | reads | the user's plugins folder (installed_plugins.json, known_marketplaces.json, cache/, marketplaces/, data/) instead of &lt;user dir&gt;/plugins |
| `SXH_PLUGIN_MCPB_DIR` | `CLAUDE_CODE_PLUGIN_MCPB_DIR` | reads | the folder plugins' MCPB (.mcpb, .dxt) server bundles are unpacked in, instead of &lt;plugins folder&gt;/mcpb |
| `SXH_HTTPS_PROXY` | `CLAUDE_CODE_HTTPS_PROXY` | reads | last-resort HTTPS proxy of the proxy variables derived for shell commands (npm, Yarn, JVM, ...) |
| `SXH_HTTP_PROXY` | `CLAUDE_CODE_HTTP_PROXY` | reads | last-resort HTTP proxy of the proxy variables derived for shell commands |
| `SXH_CERT_STORE` | `CLAUDE_CODE_CERT_STORE` | reads | trust sources ("bundled", "system"); both mean the system store |
| `SXH_CLIENT_CERT` | `CLAUDE_CODE_CLIENT_CERT` | reads | client certificate (PEM) for mutual TLS |
| `SXH_CLIENT_KEY` | `CLAUDE_CODE_CLIENT_KEY` | reads | client key (PEM) for mutual TLS |
| `SXH_CLIENT_KEY_PASSPHRASE` | `CLAUDE_CODE_CLIENT_KEY_PASSPHRASE` | reads | passphrase of an encrypted client key |
| `SXH_STOP_HOOK_BLOCK_CAP` | `CLAUDE_CODE_STOP_HOOK_BLOCK_CAP` | reads | consecutive Stop-hook blocks honoured (default 8) |
| `SXH_SUBAGENT_EFFORT` | `CLAUDE_CODE_SUBAGENT_EFFORT` | reads | default effort of subagents (agents.subagent_effort) |
| `SXH_SUBAGENT_MODEL` | `CLAUDE_CODE_SUBAGENT_MODEL` | reads | default model of subagents (agents.subagent_model): an alias sonnet, opus, haiku or fable, a model id, or inherit |
| `SXH_SUBAGENT_NO_SMALL_MODELS` | `CLAUDE_CODE_SUBAGENT_NO_SMALL_MODELS` | reads | no subagent runs on a sonnet or haiku model: the provider's opus, else the parent's model, else the subagent is not started (agents.subagent_no_small_models; every provider in sxh) |
| `SXH_SUBAGENT_MODEL_FORCE` | `CLAUDE_CODE_SUBAGENT_MODEL_FORCE` | reads | the default subagent model wins over the Agent call's model and the agent definition's (agents.subagent_model_force) |
| `SXH_MAX_SUBAGENT_SPAWN_DEPTH` | `CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH` | reads | how many levels of subagents may nest below the main session (agents.max_depth, default 3; 1 disables nesting; digits only) |
| `SXH_MAX_CONCURRENT_SUBAGENTS` | `CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS` | reads | running subagents of one session tree (agents.max_parallel, default 64, 32 with 4 GB of memory or less; digits only) |
| `SXH_EXPERIMENTAL_AGENT_TEAMS` | `CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS` | reads | 1 turns agent teams on for interactive sessions (agents.agent_teams; also read from the session's settings env, and the client's --agent-teams): the Agent tool's name spawns a teammate, team files under ~/.sxh/teams and ~/.sxh/tasks; never in -p |
| `SXH_FORK_SUBAGENT` | `CLAUDE_CODE_FORK_SUBAGENT` | reads | 0 turns fork mode off: the model cannot start a fork and an interactive session offers run_in_background (agents.disable_fork); /subtask still forks |
| `SXH_DISABLE_CLAUDE_API_SKILL` | `CLAUDE_CODE_DISABLE_CLAUDE_API_SKILL` | reads | no built-in claude-api skill |
| `SXH_DISABLE_SUBAGENT_HANDBACK` | `CLAUDE_CODE_DISABLE_SUBAGENT_HANDBACK` | reads | subagents of interactive sessions report with their final text, not through SubagentHandback (agents.disable_subagent_handback) |
| `SXH_TMUX_SESSION` | `CLAUDE_CODE_TMUX_SESSION` | sets | the tmux session `sxh -w --tmux` opened this client in; the client shows `tmux session: <name> · detach with <prefix> d` at start |
| `SXH_TMUX_PREFIX` | `CLAUDE_CODE_TMUX_PREFIX` | sets | the tmux prefix key of that session (`C-b`), named in the start notice |
| `SXH_TMUX_PREFIX_CONFLICTS` | `CLAUDE_CODE_TMUX_PREFIX_CONFLICTS` | sets | 1 when the tmux prefix is a key the prompt uses too: the notice says to press the prefix twice |
| `SXH_DISABLE_BACKGROUND_TASKS` | `CLAUDE_CODE_DISABLE_BACKGROUND_TASKS` | reads | nothing runs in the background: subagents run in the foreground, Bash has no run_in_background, Ctrl+B (tool.background) answers "Background tasks are disabled in this session.", and no command or MCP call is moved (agents.disable_background_tasks; also read from the session's settings env) |
| `SXH_MAX_TOOL_USE_CONCURRENCY` | `CLAUDE_CODE_MAX_TOOL_USE_CONCURRENCY` | reads | how many tool calls of one turn run at the same time (1 to 10, default 10) |
| `SXH_MCP_AUTO_BACKGROUND_MS` | `CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS` | reads | milliseconds after which a running MCP tool call of the main conversation or a fork moves to the background (0 = never; default 120000; wins over mcp.auto_background) |
| `SXH_DISABLE_MCP_TASKS` | `CLAUDE_CODE_DISABLE_MCP_TASKS` | reads | 1 keeps every MCP tool call in the foreground: none moves to the background as an MCP task (also read from the session's settings env) |
| `SXH_AUTO_BACKGROUND_TASKS` | `CLAUDE_AUTO_BACKGROUND_TASKS` | reads | lets MCP tool calls move to the background in a session nobody watches (-p, the SDK), where they otherwise never do |
| `SXH_DISABLE_ATTACHMENTS` | `CLAUDE_CODE_DISABLE_ATTACHMENTS` | reads | any value turns attachments off, as bare mode does: an @ mention in a prompt is sent as the text typed, not read, and the SendMessage tool moves nothing a running background subagent is running; of the per-turn notices only the agent types, environment, model, output style and language are sent (no deferred tools, skill listing, MCP instructions, plan mode, task or token reminders) |
| `SXH_DISABLE_ENVIRONMENT_INFO` | `CLAUDE_CODE_DISABLE_ENVIRONMENT_INFO` | reads | 1 leaves the `# Environment` block (working directory, git, platform, shell, OS) and the model line out of what the model is sent (Claude Code 2.1.353) |
| `SXH_DISABLE_CURRENT_DATE` | `CLAUDE_CODE_DISABLE_CURRENT_DATE` | reads | 1 leaves the date ("Today's date is …", and the notice when the day changes) out of what the model is sent (Claude Code 2.1.353) |
| `SXH_DISABLE_CRON` | `CLAUDE_CODE_DISABLE_CRON` | reads | scheduled tasks are off: CronCreate is not offered, no schedule or wake-up of the session fires, CronList says so and CronDelete can still remove jobs |
| `SXH_NEW_INIT` | `CLAUDE_CODE_NEW_INIT` | reads | 1 makes /init Claude Code's interactive variant: it asks what to set up (AGENTS.md, CLAUDE.local.md, skills, hooks) and proposes before writing (read by sxh-daemon) |
| `SXH_DISABLE_EXPLORE_PLAN_AGENTS` | `CLAUDE_CODE_DISABLE_EXPLORE_PLAN_AGENTS` | reads | leave out the built-in Explore and Plan agents (agents.disable_explore_plan) |
| `SXH_AGENT_SDK_DISABLE_BUILTIN_AGENTS` | `CLAUDE_AGENT_SDK_DISABLE_BUILTIN_AGENTS` | reads | leave out every built-in agent in a non-interactive session (agents.disable_builtin) |
| `SXH_WEB_FETCH_AGENT` | `CLAUDE_CODE_WEB_FETCH_AGENT` | reads | add the built-in web-fetch agent (agents.web_fetch_agent); off with SXH_SIMPLE or SXH_DISABLE_WEB_FETCH |
| `SXH_REPORT_FINDINGS` | `CLAUDE_CODE_REPORT_FINDINGS` | reads | /code-review runs in the conversation and reports with the ReportFindings tool instead of a forked subagent's reply |
| `SXH_AUTO_COMPACT_WINDOW` | `CLAUDE_CODE_AUTO_COMPACT_WINDOW` | reads | auto-compact window in tokens ("400k", "1m"; at least 100000); wins over the autoCompactWindow settings |
| `SXH_DISABLE_COMPACT` | `DISABLE_COMPACT` | reads | turn automatic and manual compaction off (session.compact answers compact_disabled) |
| `SXH_DISABLE_AUTO_COMPACT` | `DISABLE_AUTO_COMPACT` | reads | turn automatic compaction off |
| `SXH_AUTOCOMPACT_PCT_OVERRIDE` | `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE` | reads | auto-compact threshold as a percent of the effective window (1-100; never above the effective window minus 13000) |
| `SXH_BLOCKING_LIMIT_OVERRIDE` | `CLAUDE_CODE_BLOCKING_LIMIT_OVERRIDE` | reads | context size at which a request is not sent, tokens (default: window minus the answer room minus 3000) |
| `SXH_DISABLE_UNKNOWN_MODEL_WINDOW_ENFORCEMENT` | `CLAUDE_CODE_DISABLE_UNKNOWN_MODEL_WINDOW_ENFORCEMENT` | reads | an unknown model's window waits for the provider's refusal instead of compacting at the threshold |
| `SXH_IDLE_COMPACT_MIN_TOKENS` | `CLAUDE_CODE_IDLE_COMPACT_MIN_TOKENS` | reads | smallest conversation idle compaction handles, tokens (default 200000, at least 100000) |
| `SXH_TOTAL_TOKENS_REMINDER` | `CLAUDE_CODE_TOTAL_TOKENS_REMINDER` | reads | mode of the <total_tokens> reminder (off, infinite, fixed, countdown, padded-countdown); wins over totalTokensReminder |
| `SXH_TOTAL_TOKENS_REMINDER_BUDGET` | `CLAUDE_CODE_TOTAL_TOKENS_REMINDER_BUDGET` | reads | starting budget of the padded-countdown reminder, tokens (default 15000000); wins over totalTokensReminderBudget |
| `SXH_TOTAL_TOKENS_REMINDER_AFTER_USER_TURN` | `CLAUDE_CODE_TOTAL_TOKENS_REMINDER_AFTER_USER_TURN` | reads | reminder after each user prompt and re-anchored padded countdown (default on); wins over totalTokensReminderAfterUserTurn |
| `SXH_DISABLE_REFUSAL_RETRY` | `CLAUDE_CODE_DISABLE_REFUSAL_RETRY` | reads | a turn ends at the first response the model's safeguards stop; by default the model is asked once to go on |
| `SXH_SKIP_PROMPT_HISTORY` | `CLAUDE_CODE_SKIP_PROMPT_HISTORY` | reads | 1: neither the prompts nor the new sessions of this sxh are saved, in the terminal and with -p |
| `SXH_DISABLE_FAST_MODE` | `CLAUDE_CODE_DISABLE_FAST_MODE` | reads | no fast mode: /fast is refused and requests never ask for fast output |
| `SXH_ENABLE_PROMPT_SUGGESTION` | `CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION` | reads | prompt suggestions in the terminal: true turns them on, false off, when promptSuggestionEnabled is not set (default off) |
| `SXH_EFFORT_LEVEL` | `CLAUDE_CODE_EFFORT_LEVEL` | reads | effort of every model call of the session, over the session's /effort and the settings (auto or unset: the model's default), clamped by maxEffortLevel; a per-turn effort (ultrathink) still wins; --effort does not set it |
| `SXH_MAX_THINKING_TOKENS` | `MAX_THINKING_TOKENS` | reads | thinking budget of models that take one (above 0 turns thinking on, 0 turns it off); --thinking and the session's Alt+T switch win, it wins over alwaysThinkingEnabled; --max-thinking-tokens sets it |
| `SXH_DISABLE_THINKING` | `CLAUDE_CODE_DISABLE_THINKING` | reads | no thinking in any model request, over every other thinking control |
| `SXH_DISABLE_ADAPTIVE_THINKING` | `CLAUDE_CODE_DISABLE_ADAPTIVE_THINKING` | reads | the 4.6 models (opus-4-6, sonnet-4-6) take a thinking budget instead of adaptive thinking |
| `SXH_FORWARD_SUBAGENT_TEXT` | `CLAUDE_CODE_FORWARD_SUBAGENT_TEXT` | reads | `sxh -p` with stream-json: every text and thinking block of the subagents, as `--forward-subagent-text` |
| `SXH_DISABLE_ULTRATHINK` | `CLAUDE_CODE_DISABLE_ULTRATHINK` | reads | the ultrathink keyword no longer raises a turn's effort (and is not coloured) |
| `SXH_DISABLE_BUNDLED_SKILLS` | `CLAUDE_CODE_DISABLE_BUNDLED_SKILLS` | reads | no bundled skills (but /doctor; /security-review stays typable but is hidden from the model) or built-in workflows (deep-research, the workflow-authoring skill), as the disableBundledSkills setting |
| `SXH_ENABLE_GIT_SKILLS` | none (server flag `tengu_cinder_relay`) | reads | `1` turns on the bundled `commit` and `pr` skills, which ship off |
| `SXH_ENABLE_EVAL_BUILDER` | none (server flag `tengu_melodic_tide`) | reads | `1` turns on the bundled `eval-builder` skill, which ships off; not under `CLAUDE_CODE_REMOTE` |
| `SXH_DISABLE_ARTIFACT` | `CLAUDE_CODE_DISABLE_ARTIFACT` | reads | turns the Artifact tool off |
| `SXH_DISABLE_NOTIFICATION_PRESENCE_CHECK` | `CLAUDE_CODE_DISABLE_NOTIFICATION_PRESENCE_CHECK` | reads | PushNotification skips the terminal focus and recent-keypress check |
| `SXH_AUTO_CONNECT_IDE` | `CLAUDE_CODE_AUTO_CONNECT_IDE` | reads | connect to the editor at startup (true) or never (false), over the global autoConnectIde |
| `SXH_SSE_PORT` | `CLAUDE_CODE_SSE_PORT` | reads | port of the editor's extension that launched sxh in its terminal: sxh connects to it at startup |
| `SXH_IDE_SKIP_VALID_CHECK` | `CLAUDE_CODE_IDE_SKIP_VALID_CHECK` | reads | every running editor counts as valid for /ide, whatever its workspace |
| `SXH_IDE_SKIP_AUTO_INSTALL` | `CLAUDE_CODE_IDE_SKIP_AUTO_INSTALL` | reads | /ide never installs the editor extension (as autoInstallIdeExtension false) |
| `SXH_DISABLE_UNCHECKED_ACTIONS_ERROR` | `CLAUDE_CODE_DISABLE_UNCHECKED_ACTIONS_ERROR` | reads | -p: calls auto mode could not check do not make the result an error (exit 0) |
| `SXH_ANTHROPIC_UNIX_SOCKET` | `ANTHROPIC_UNIX_SOCKET` | read | sxh self-hosted-runner: refused together with --nested-model-access, as in Claude Code (sxh sends no model calls through it) |
| `SXH_DISABLE_WORKFLOWS` | `CLAUDE_CODE_DISABLE_WORKFLOWS` | reads | remove the Workflow tool and /workflows (settings.disableWorkflows) |
| `SXH_WORKFLOWS` | `CLAUDE_CODE_WORKFLOWS` | reads | 0 or false turns dynamic workflows off |
| `SXH_WORKFLOW_MAX_CONCURRENT_AGENTS` | `CLAUDE_CODE_WORKFLOW_MAX_CONCURRENT_AGENTS` | reads | agents a workflow runs at once (1 to 256; default min(16, max(2, CPUs-2))) |
| `SXH_WORKFLOW_PREFIX_STAGGER_MS` | `CLAUDE_CODE_WORKFLOW_PREFIX_STAGGER_MS` | reads | how long a workflow's agents wait at most for the first response of the agent that shares their prompt prefix, in milliseconds (default 5000; 0: they do not wait) |
| `SXH_WORKFLOW_SUBAGENT_MODEL` | `CLAUDE_CODE_WORKFLOW_SUBAGENT_MODEL` | reads | model of workflow agents that name none |
| `SXH_WORKFLOW_SIZE_WARNING_AGENTS` | `CLAUDE_CODE_WORKFLOW_SIZE_WARNING_AGENTS` | reads | agents a workflow may schedule before the TUI warns `Large workflow · /workflows to stop` (default: the size guideline's 5, 10 or 50, else 25) |
| `SXH_WORKFLOW_SIZE_WARNING_TOKENS` | `CLAUDE_CODE_WORKFLOW_SIZE_WARNING_TOKENS` | reads | tokens, spent or projected, before the TUI warns about a large workflow (default 1500000) |
| `SXH_REMOTE` | `CLAUDE_CODE_REMOTE` | reads | the session is remote: the MCP sign-in tool asks the user to paste the redirect URL (as over SSH), and GitHub marketplaces (owner/repo) are cloned over HTTPS only |
| `SXH_DISABLE_AGENT_PROGRESS_SUMMARIES` | `CLAUDE_CODE_DISABLE_AGENT_PROGRESS_SUMMARIES` | reads | no progress labels for background subagents (the 3-5 word label asked of a running child every 30 s) |
| `SXH_SCROLL_SPEED` | `CLAUDE_CODE_SCROLL_SPEED` | reads | lines one mouse-wheel notch scrolls (above 0, at most 20; /scroll-speed saves it in the env of the user settings) |
| `SXH_DISABLE_WEB_FETCH` | `CLAUDE_CODE_DISABLE_WEB_FETCH` | reads | remove the WebFetch tool |
| `SXH_WEBFETCH_CACHE_TTL_MS` | `CLAUDE_CODE_WEBFETCH_CACHE_TTL_MS` | reads | how long WebFetch reuses a fetched page, milliseconds (default 900000) |
| `SXH_WEBFETCH_DEADLINE_MS` | `CLAUDE_CODE_WEBFETCH_DEADLINE_MS` | reads | deadline of one WebFetch download, redirects included, milliseconds (default 300000) |
| `SXH_MAX_WEB_SEARCHES_PER_SESSION` | `CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION` | reads | WebSearch calls a session may make (default 200) |
| `SXH_WEB_SEARCH_REFILLS_PER_HOUR` | `CLAUDE_CODE_WEB_SEARCH_REFILLS_PER_HOUR` | reads | WebSearch calls that come back each hour (default 100 in an interactive session, 0 otherwise; 0 turns refilling off) |
| `SXH_ANTHROPIC_DEFAULT_HAIKU_MODEL` | `ANTHROPIC_DEFAULT_HAIKU_MODEL` | reads | the model of Claude Code's haiku alias on an anthropic provider (haiku, haiku[1m]; default claude-haiku-5-5); Claude Code's small, fast model there too (session titles, plan names, WebFetch reading, used when ANTHROPIC_SMALL_FAST_MODEL is unset; default claude-haiku-5-5 on api.anthropic.com and behind ANTHROPIC_BASE_URL alike); the haiku model DISABLE_PROMPT_CACHING_HAIKU names |
| `SXH_ANTHROPIC_SMALL_FAST_MODEL` | `ANTHROPIC_SMALL_FAST_MODEL` | reads | small, fast model of the helper requests on an anthropic provider (session titles, plan names, WebFetch reading); wins over ANTHROPIC_DEFAULT_HAIKU_MODEL |
| `SXH_PROMPT_CACHE_TTL` | `CLAUDE_CODE_PROMPT_CACHE_TTL` | reads | prompt cache lifetime (5m or 1h) of the main conversation's requests on an anthropic provider; wins over the promptCacheTtl setting |
| `SXH_SUBAGENT_PROMPT_CACHE_TTL` | `CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL` | reads | prompt cache lifetime (5m or 1h) of subagents' requests; wins over subagentPromptCacheTtl and the agent's experimental.cacheTtl |
| `SXH_MESSAGES_PROMPT_CACHE_TTL` | `CLAUDE_CODE_MESSAGES_PROMPT_CACHE_TTL` | reads | 5m keeps the message cache breakpoints at five minutes under a one-hour lifetime |
| `SXH_DISABLE_EXPERIMENTAL_BETAS` | `CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS` | reads | only the claude-code, interleaved-thinking and effort betas are sent: no extended-cache-ttl, prompt-caching-scope or cache-diagnosis beta header (the 1h lifetime is still written), no thinking.display, no context management, no global-scope system breakpoint, one message cache breakpoint instead of two and none on a trailing system message |
| `SXH_THINKING_DISPLAY_UPDATES` | `CLAUDE_CODE_THINKING_DISPLAY_UPDATES` | reads | false: an anthropic provider never asks for thinking.display "updates" (and sends no thinking-display-updates beta) |
| `SXH_INLINE_TOOLS` | `CLAUDE_CODE_INLINE_TOOLS` | reads | false: an anthropic provider sends no inline-tools beta |
| `SXH_GLOB_TIMEOUT_SECONDS` | `CLAUDE_CODE_GLOB_TIMEOUT_SECONDS` | reads | Grep's and Glob's time limit in seconds (default 20, 60 under WSL; at most 600) |
| `SXH_DISABLE_CLAUDE_MDS` | `CLAUDE_CODE_DISABLE_CLAUDE_MDS` | reads | load no instruction file (AGENTS.md, CLAUDE.md, rules) for the session |
| `SXH_DISABLE_AUTO_MEMORY` | `CLAUDE_CODE_DISABLE_AUTO_MEMORY` | reads | 1 turns auto memory off; 0 forces it on, over --bare and the autoMemoryEnabled setting |
| `SXH_ASSUME_FIRST_PARTY_BASE_URL` | `_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL` | reads | treat the anthropic base URL as first party: global-scope cache breakpoint on the static system prompt, prompt-caching-scope and cache-diagnosis betas |
| `SXH_FORCE_MID_CONVERSATION_SYSTEM` | `CLAUDE_CODE_FORCE_MID_CONVERSATION_SYSTEM` | reads | send the environment, model, deferred-tool, skill and date notices as mid-conversation system messages to every anthropic model, also those before claude-opus-4-8 (which otherwise get them as <system-reminder> text) |
| `SXH_ENABLE_TODO_TOOLS` | `CLAUDE_CODE_ENABLE_TODO_TOOLS` | reads | offer the task list tools (TaskCreate, TaskGet, TaskList, TaskUpdate) to every model; by default only to Claude models before claude-opus-4-8, background sessions and sessions whose tools.opt_in names one of them |
| `SXH_ENABLE_TASKS` | `CLAUDE_CODE_ENABLE_TASKS` | reads | false offers TodoWrite in place of the task list tools (when they are offered) |
| `SXH_TASK_LIST_ID` | `CLAUDE_CODE_TASK_LIST_ID` | reads | the task list a session works on (the directory under ~/.sxh/tasks/); by default the id of its main session, shared with its subagents |
| `SXH_TODO_REMINDER_MODE` | `CLAUDE_CODE_TODO_REMINDER_MODE` | reads | off stops the reminder to use the task tools (or TodoWrite) after 10 assistant messages without them |
| `SXH_ANTHROPIC_DEFAULT_SONNET_MODEL` | `ANTHROPIC_DEFAULT_SONNET_MODEL` | reads | the model of Claude Code's sonnet alias on an anthropic provider (sonnet, sonnet[1m], opusplan outside plan mode, haiku in plan mode; default claude-sonnet-5-6); the sonnet model DISABLE_PROMPT_CACHING_SONNET names |
| `SXH_ANTHROPIC_DEFAULT_OPUS_MODEL` | `ANTHROPIC_DEFAULT_OPUS_MODEL` | reads | the model of Claude Code's opus alias on an anthropic provider (opus, opus[1m], best, default, opusplan in plan mode; default claude-opus-5-6), also the default model of the provider sxh sets up from the environment; the opus model DISABLE_PROMPT_CACHING_OPUS names |
| `SXH_ANTHROPIC_DEFAULT_FABLE_MODEL` | `ANTHROPIC_DEFAULT_FABLE_MODEL` | reads | the model of Claude Code's fable alias on an anthropic provider (fable, fable[1m]; default claude-fable-5-2); the fable model DISABLE_PROMPT_CACHING_FABLE names (any claude-fable- model counts too) |
| `SXH_IS_SANDBOX` | `IS_SANDBOX` | reads | 1 says the machine is a sandbox: the superuser may use --dangerously-skip-permissions |
| `SXH_SESSIONEND_HOOKS_TIMEOUT_MS` | `CLAUDE_CODE_SESSIONEND_HOOKS_TIMEOUT_MS` | reads | time budget of SessionEnd hooks in milliseconds (default 1.5 s, or the largest hook timeout up to 60 s; at most an hour) |
| `SXH_BUBBLEWRAP` | `CLAUDE_CODE_BUBBLEWRAP` | reads | set (any value) inside a bubblewrap sandbox: the superuser may use --dangerously-skip-permissions |
| `SXH_DISABLE_DANGEROUS_RM_TIMEOUT` | `CLAUDE_CODE_DISABLE_DANGEROUS_RM_TIMEOUT` | reads | the confirmation of a critical removal waits for an answer in auto and bypass mode, instead of blocking the request after 2 minutes |
| `SXH_AUTOMOUNT_ROOTS` | `CLAUDE_CODE_AUTOMOUNT_ROOTS` | reads | folders separated as PATH (absolute ones only) that are automount map roots: the search for project folders (skills, commands, agents, output styles) going up from the working directory never reads them, as in Claude Code |
| `SXH_CUSTOM_HEADERS_HELPER_TTL_MS` | `CLAUDE_CODE_CUSTOM_HEADERS_HELPER_TTL_MS` | reads | how long the headers printed by customHeadersHelper are kept, milliseconds (default 300000) |
| `SXH_DISABLE_ACCOUNT_DIALOG` | `CLAUDE_CODE_DISABLE_ACCOUNT_DIALOG` | reads | 1 lets -p --resume go on with a session that began with another API key (as --allow-account-switch) |
| `SXH_API_KEY_HELPER_TTL_MS` | `CLAUDE_CODE_API_KEY_HELPER_TTL_MS` | reads | how long a key printed by apiKeyHelper is kept, milliseconds (default 300000); a provider's apiKeyHelperTtl wins |
| `SXH_RESUME_TOKEN_THRESHOLD` | `CLAUDE_CODE_RESUME_TOKEN_THRESHOLD` | reads | conversation size in tokens from which resuming an idle session asks first (default 100000) |
| `SXH_RESUME_THRESHOLD_MINUTES` | `CLAUDE_CODE_RESUME_THRESHOLD_MINUTES` | reads | idle minutes before the resume size notice applies, when longer than the prompt cache lifetime |
| `SXH_BASH_EDIT_DIFF` | `CLAUDE_CODE_BASH_EDIT_DIFF` | reads | diff the files a shell command changes for PostToolUse hooks (wins over the bashEditDiffEnabled setting) |
| `SXH_GOAL_CHECKIN_MINUTES` | `CLAUDE_CODE_GOAL_CHECKIN_MINUTES` | reads | minutes before the first Goal check-in while a goal's evaluation waits for background work (0-10080; 0 turns check-ins off); read from the session's environment, wins over daemon.goals.checkinInterval |
| `SXH_ASYNC_AGENT_STALL_TIMEOUT_MS` | `CLAUDE_ASYNC_AGENT_STALL_TIMEOUT_MS` | reads | milliseconds without progress after which a background agent is stopped and its run fails as stalled (1-2147483647; default the stream idle time, at least 300000, plus 300000) |
| `SXH_PROJECT_DIR_NAME` | `CLAUDE_CODE_PROJECT_DIR_NAME` | reads | folder name of the session's project under projects/ (transcripts, side files, memory) in place of the name made from its path; 1-64 letters, digits, _ or -; read from the session's environment, and only when SXH_CONFIG_DIR or CLAUDE_CONFIG_DIR is set there, as Claude Code |
| `SXH_MCP_SERVER_NAME` | `CLAUDE_CODE_MCP_SERVER_NAME` | sets | name of the MCP server a headersHelper command runs for |
| `SXH_MCP_SERVER_URL` | `CLAUDE_CODE_MCP_SERVER_URL` | sets | URL of the MCP server a headersHelper command runs for |
| `SXH_TMUX_TRUECOLOR` | `CLAUDE_CODE_TMUX_TRUECOLOR` | reads | keep 24-bit colour in sxh mcp output inside tmux or screen |
| `SXH_EXTRA_METADATA` | `CLAUDE_CODE_EXTRA_METADATA` | reads | a JSON object that becomes the "metadata" of every request of an anthropic provider (anything else is ignored with a warning; best guess) |
| `SXH_STREAM_FIRST_BYTE_TIMEOUT_MS` | `CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS` | reads | milliseconds a model request waits for its response headers when shorter than API_TIMEOUT_MS; the attempt then fails as a timeout and is retried (best guess) |
| `SXH_SLOW_FIRST_BYTE_MS` | `CLAUDE_SLOW_FIRST_BYTE_MS` | reads | milliseconds without response headers after which the daemon logs that the model response is slow (best guess) |
| `SXH_ENABLE_STREAM_WATCHDOG` | `CLAUDE_ENABLE_STREAM_WATCHDOG` | reads | 1 or true: a streamed model response must deliver an event other than a ping within the stream idle timeout (best guess; off by default) |
| `SXH_ENABLE_BYTE_WATCHDOG` | `CLAUDE_ENABLE_BYTE_WATCHDOG` | reads | 0 or false turns the byte idle timeout of model responses off (best guess; on by default) |
| `SXH_EXPERIMENTAL_CODE_MODE` | `CLAUDE_CODE_EXPERIMENTAL_CODE_MODE` | reads | 1 turns on Code Mode (experimental): the model's one tool is REPL, whose JavaScript calls the other tools; 0 anywhere (shell, user, --settings or managed settings) keeps it off; project and local settings can't set it |
| `SXH_AUTO_MODE_MODEL` | `CLAUDE_CODE_AUTO_MODE_MODEL` | reads | model of the auto mode classifier (an alias, a model id or provider/model), over auto_mode.model |
| `SXH_HOOK_HEARTBEAT_INTERVAL_MS` | `CLAUDE_CODE_HOOK_HEARTBEAT_INTERVAL_MS` | reads | milliseconds between hook.progress heartbeats (heartbeat, elapsed_ms) while an event's hooks run; unset: none (best guess) |
| `SXH_ENABLE_PROXY_AUTH_HELPER` | `CLAUDE_CODE_ENABLE_PROXY_AUTH_HELPER` | reads | run the proxyAuthHelper of the user, flag or managed settings: its output is the Proxy-Authorization of requests through the proxy (best guess) |
| `SXH_PROXY_AUTH_HELPER_TTL_MS` | `CLAUDE_CODE_PROXY_AUTH_HELPER_TTL_MS` | reads | how long a value printed by proxyAuthHelper is kept, milliseconds (default 300000) |
| `SXH_ANTHROPIC_DEFAULT_OPUS_MODEL_SUPPORTED_CAPABILITIES` | `ANTHROPIC_DEFAULT_OPUS_MODEL_SUPPORTED_CAPABILITIES` | reads | comma-separated capabilities (effort, xhigh_effort, max_effort, thinking, adaptive_thinking, interleaved_thinking) of the model ANTHROPIC_DEFAULT_OPUS_MODEL pins on an anthropic provider, in place of sxh's guess (best guess) |
| `SXH_ANTHROPIC_DEFAULT_SONNET_MODEL_SUPPORTED_CAPABILITIES` | `ANTHROPIC_DEFAULT_SONNET_MODEL_SUPPORTED_CAPABILITIES` | reads | comma-separated capabilities (effort, xhigh_effort, max_effort, thinking, adaptive_thinking, interleaved_thinking) of the model ANTHROPIC_DEFAULT_SONNET_MODEL pins on an anthropic provider, in place of sxh's guess (best guess) |
| `SXH_ANTHROPIC_DEFAULT_HAIKU_MODEL_SUPPORTED_CAPABILITIES` | `ANTHROPIC_DEFAULT_HAIKU_MODEL_SUPPORTED_CAPABILITIES` | reads | comma-separated capabilities (effort, xhigh_effort, max_effort, thinking, adaptive_thinking, interleaved_thinking) of the model ANTHROPIC_DEFAULT_HAIKU_MODEL pins on an anthropic provider, in place of sxh's guess (best guess) |
| `SXH_ANTHROPIC_DEFAULT_FABLE_MODEL_SUPPORTED_CAPABILITIES` | `ANTHROPIC_DEFAULT_FABLE_MODEL_SUPPORTED_CAPABILITIES` | reads | comma-separated capabilities (effort, xhigh_effort, max_effort, thinking, adaptive_thinking, interleaved_thinking) of the model ANTHROPIC_DEFAULT_FABLE_MODEL pins on an anthropic provider, in place of sxh's guess (best guess) |
| `SXH_ANTHROPIC_CUSTOM_MODEL_OPTION` | `ANTHROPIC_CUSTOM_MODEL_OPTION` | reads | a model id; read only for ANTHROPIC_CUSTOM_MODEL_OPTION_SUPPORTED_CAPABILITIES (sxh's model picker lists the provider's models) |
| `SXH_ANTHROPIC_CUSTOM_MODEL_OPTION_SUPPORTED_CAPABILITIES` | `ANTHROPIC_CUSTOM_MODEL_OPTION_SUPPORTED_CAPABILITIES` | reads | the same for the model ANTHROPIC_CUSTOM_MODEL_OPTION names |
| `SXH_MANAGED_SETTINGS_PATH` | `CLAUDE_CODE_MANAGED_SETTINGS_PATH` | reads | folder of the managed settings (managed-settings.json, managed-settings.d, managed-mcp.json, .claude/skills, .claude/agents) in place of the machine's policy folder, or a managed .json file; read only from the environment of sxh-daemon and of the sxh command, never from settings files or a client's launch environment (best guess, docs/differences-from-cc.md) |
| `SXH_AFK_TIMEOUT_MS` | `CLAUDE_AFK_TIMEOUT_MS` | reads | idle time, milliseconds, before a question in the terminal continues with the answers selected so far; wins over the askUserQuestionTimeout setting |
| `SXH_AFK_COUNTDOWN_MS` | `CLAUDE_AFK_COUNTDOWN_MS` | reads | how long before that the countdown line shows, milliseconds (default 20000, at most the timeout) |
| `SXH_CONFIG_DIR` | `CLAUDE_CONFIG_DIR` | counterpart | not an alias: `SXH_CONFIG_DIR` is sxh's own directory (default `~/.sxh`, with `~/.sxh.json` beside it), laid out as Claude Code's `~/.claude`; `CLAUDE_CONFIG_DIR` stays Claude Code's directory, which sxh reads only for its settings.json env |
| `SXHCODE` | `CLAUDECODE` | counterpart | 1 in shell command, hook, stdio MCP server and statusLine environments; `sxh mcp add` reads either one (or `SXH_SESSION_ID`) to tell that it runs inside a session |
| `SXH_SKILL_SESSION_ID` | `CLAUDE_SESSION_ID` | counterpart | not an alias: the session id in ${...} substitution of a skill's or command's text (SXH_SESSION_ID is taken: it is the alias of CLAUDE_CODE_SESSION_ID, the session id in child process environments) |
| `SXH_SIMPLE` | `CLAUDE_CODE_SIMPLE` | reads | bare mode for the sessions sxh starts, as --bare: no hooks, auto memory, background commands, installed plugins or instruction files (unless --instruction-dirs names directories, which then load alone); only the MCP servers of --mcp-config; tools Bash, Edit and Read; Claude Code's bare system prompt (the identity line, CWD and Date) and no per-turn notices |
| `SXH_SAFE_MODE` | `CLAUDE_CODE_SAFE_MODE` | reads | safe mode for the sessions sxh starts, as --safe-mode: every customization off (instruction files, skills, plugins, hooks, MCP servers, custom commands, agents, output styles, themes, keybindings, status line, auto memory) |
| `SXH_RESTRICTED` | `CLAUDE_CODE_RESTRICTED` | reads | restricted mode for the sessions sxh starts, as --restricted: no code-running tools or WebFetch, no user, project or local settings, file tools confined to the working directories, no bypassPermissions |
| `SXH_FILE_READ_MAX_OUTPUT_TOKENS` | `CLAUDE_CODE_FILE_READ_MAX_OUTPUT_TOKENS` | reads | most tokens a Read call returns without allow_large (default 25000) |
| `SXH_BASH_MAINTAIN_PROJECT_WORKING_DIR` | `CLAUDE_BASH_MAINTAIN_PROJECT_WORKING_DIR` | reads | put the working directory back to the project after every Bash command |
| `SXH_DISABLE_AGENT_VIEW` | `CLAUDE_CODE_DISABLE_AGENT_VIEW` | reads | turn the agent view off (sxh agents, --bg, /hub), as the disableAgentView setting |
| `SXH_AX_SCREEN_READER` | `CLAUDE_AX_SCREEN_READER` | reads | screen-reader output (the linear mode), over the axScreenReader setting; SXH_TUI_SCREEN_READER does the same |
| `SXH_ACCESSIBILITY` | `CLAUDE_CODE_ACCESSIBILITY` | reads | screen-reader output (the linear mode) |
| `SXH_WEB_SEARCH_MODEL` | `CLAUDE_CODE_WEB_SEARCH_MODEL` | reads | the model that runs web searches; the daemon's web.search.model wins |
| `SXH_RESTORE_CONFIG_FROM_BACKUP` | `CLAUDE_CODE_RESTORE_CONFIG_FROM_BACKUP` | reads | sxh -p restores a damaged ~/.sxh.json from its newest good backup |
| `SXH_SYNTAX_HIGHLIGHT` | `CLAUDE_CODE_SYNTAX_HIGHLIGHT` | reads | 0, false, no or off turns code highlighting off; the theme picker then reads Syntax highlighting disabled (via NAME=value) and Ctrl+T does nothing |
| `SXH_IGNORE_PERSISTED_TRUST` | `CLAUDE_CODE_IGNORE_PERSISTED_TRUST` | reads | ignore the stored workspace trust, as --ignore-persisted-trust |
| `SXH_DISABLE_TERMINAL_TITLE` | `CLAUDE_CODE_DISABLE_TERMINAL_TITLE` | reads | leave the terminal title alone and make no title request |
| `SXH_SUBPROCESS_ENV_SCRUB` | `CLAUDE_CODE_SUBPROCESS_ENV_SCRUB` | reads | strip the model and cloud provider credentials (and the providers api_key_env variables) from the environment of shell commands, hooks and MCP servers |
| `SXH_SHELL` | `CLAUDE_CODE_SHELL` | reads | the shell of Bash commands; CLAUDE_CODE_SHELL takes only bash or zsh, SXH_SHELL any shell |
| `SXH_TMPDIR` | `CLAUDE_CODE_TMPDIR` | reads | temporary directory of sxh and of the processes it starts (becomes TMPDIR) |
| `SXH_DISABLE_REPLAYED_THINKING_PROBE` | `CLAUDE_CODE_DISABLE_REPLAYED_THINKING_PROBE` | reads | truthy: an endpoint other than Anthropic's API that refuses a request sending earlier thinking back with an unexplained 400 or 422 is not sent it again and then without the thinking; only a refusal that names a thinking block strips it |
| `SXH_DISABLE_STRUCTURED_OUTPUTS` | `CLAUDE_CODE_DISABLE_STRUCTURED_OUTPUTS` | reads | any value: no structured outputs: a request with an output schema (session title and name, memory recall, prompt hooks) goes out without output_config.format and its beta, for a gateway that refuses them; CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS does the same |
| `SXH_DISABLE_LEGACY_MODEL_REMAP` | `CLAUDE_CODE_DISABLE_LEGACY_MODEL_REMAP` | reads | truthy: claude-opus-4-0, claude-opus-4-<date> and claude-opus-4-1 are sent as asked; otherwise a provider that speaks the Anthropic API runs them as the latest Opus, and -p says so on stderr |
| `SXH_RETRY_GROUP_HEADER` | `CLAUDE_CODE_RETRY_GROUP_HEADER` | reads | truthy: requests of a provider that speaks the Anthropic API carry the header anthropic-retry-group-id, a UUID that the retries of one request share; off by default |
| `SXH_ENABLE_CHAPTERS` | `CLAUDE_CODE_ENABLE_CHAPTERS` | reads | truthy: the main conversation is offered the MarkChapter tool; off by default |
| `SXH_ARGS_FROM_ENV` | `CLAUDE_CODE_ARGS_FROM_ENV` | reads | a JSON list of strings: the command-line arguments of sxh when its first argument is `--args-from-env` (for a program that starts sxh); the arguments after the flag follow the list |
| `SXH_SANDBOX_TMPDIR` | `CLAUDE_TMPDIR` | reads | folder for the private temporary folders of sandboxed commands when CLAUDE_CODE_TMPDIR is not set (an absolute path); a sandboxed command gets CLAUDE_TMPDIR set to its own temporary folder |
| `SXH_DEBUG_LOGS_DIR` | `CLAUDE_CODE_DEBUG_LOGS_DIR` | reads | path of the --debug log file, despite the name; a folder that exists gets the log inside it (default <config dir>/debug/<time>-<pid>.txt) |
| `SXH_PLUGIN_PREFER_HTTPS` | `CLAUDE_CODE_PLUGIN_PREFER_HTTPS` | reads | clone GitHub marketplaces (owner/repo) over HTTPS without trying SSH first |
| `SXH_PLUGIN_DIRS` | `CLAUDE_CODE_PLUGIN_DIRS` | reads | more plugin folders for the session, as --plugin-dir (PATH-style list) |
| `SXH_RESTRICT_PERSONAL_CONFIG` | `CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG` | reads | 1, true, yes or on: the person's own files may not widen a session's permissions: the allowed-tools of the user's own commands and skills are ignored, the user's own agents cannot widen their permission mode or define MCP servers, cloud agents are refused, plugin folders of the user's skills directory load as skills only, and CLAUDE_CODE_PLUGIN_DIRS and processWrapper of the user settings are not read; from the daemon's or the launching shell's environment or a settings env, and never turned off by another of them |
| `SXH_PERSONAL_CONFIG_FIX` | `CLAUDE_CODE_PERSONAL_CONFIG_FIX` | reads | with RESTRICT_PERSONAL_CONFIG: what the program that started the session tells the person to do about their own settings and hooks (at most 300 characters); ends the messages of the load check of the user settings |
| `SXH_PERSONAL_HOOKS_OFF` | `CLAUDE_CODE_PERSONAL_HOOKS_OFF` | reads | with RESTRICT_PERSONAL_CONFIG: retry, fix, launch or another word: the program that started the session kept the person's own hooks out, and why; the session says so once |
| `SXH_PROCESS_WRAPPER` | `CLAUDE_CODE_PROCESS_WRAPPER` | reads | corporate launcher: an argv prefix (words, or a JSON array) for the processes sxh starts of itself (sxh-daemon, its restart, the pull-request watcher, teammate panes); wins over the processWrapper setting |
| `SXH_PLUGIN_DIR_WATCH` | `CLAUDE_CODE_PLUGIN_DIR_WATCH` | reads | 1: a long-lived headless session watches its --plugin-dir folders and reloads their hooks modules |
| `SXH_HOOKS_SAME_THREAD` | `CLAUDE_CODE_HOOKS_SAME_THREAD` | reads | accepted for parity: hooks modules always run on their own goroutine (Claude Code's hooks worker) |
| `SXH_DISABLE_FILE_CHECKPOINTING` | `CLAUDE_CODE_DISABLE_FILE_CHECKPOINTING` | reads | no file pre-images, so rewind cannot restore files |
| `SXH_ANTHROPIC_MODEL` | `ANTHROPIC_MODEL` | reads | model of sessions that name none, over the model setting (an alias, a model id or provider/model) |
| `SXH_ANTHROPIC_DEFAULT_MODEL` | `ANTHROPIC_DEFAULT_MODEL` | reads | model of sessions that name none, below the model setting |
| `SXH_MAX_CONTEXT_TOKENS` | `CLAUDE_CODE_MAX_CONTEXT_TOKENS` | reads | context window of the session model in tokens, over the catalog (for a model sxh does not know) |
| `SXH_DISABLE_1M_CONTEXT` | `CLAUDE_CODE_DISABLE_1M_CONTEXT` | reads | hold a context window above 200000 tokens to 200000 |
| `SXH_PRINT_BG_WAIT_CEILING_MS` | `CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS` | reads | `sxh -p`: milliseconds the run waits, idle, for its background work after the last turn (default 600000; 0: no limit) |
| `SXH_EXIT_AFTER_STOP_DELAY` | `CLAUDE_CODE_EXIT_AFTER_STOP_DELAY` | reads | `-p --input-format stream-json`: milliseconds without a new message after a finished turn before the run ends |
| `SXH_ALT_SCREEN_FULL_REPAINT` | `CLAUDE_CODE_ALT_SCREEN_FULL_REPAINT` | reads | TUI: draw the whole screen again after every key and every new output (for terminals that lose lines) |
| `SXH_HORIZONTAL_SCROLL` | `CLAUDE_CODE_HORIZONTAL_SCROLL` | reads | TUI: 0 wraps wide tables and code blocks instead of scrolling them sideways with the mouse (sessions on api.anthropic.com) |
| `SXH_IMAGE_THUMBNAILS` | `CLAUDE_CODE_IMAGE_THUMBNAILS` | reads | TUI: 0 draws no image thumbnails in iTerm2, 1 draws them with every provider |
| `SXH_EXTRA_BODY` | `CLAUDE_CODE_EXTRA_BODY` | reads | A JSON object whose members are added to the body of every model request (over the members sxh writes) |
| `SXH_ANTHROPIC_DEFAULT_OPUS_MODEL_NAME` | `ANTHROPIC_DEFAULT_OPUS_MODEL_NAME` | reads | name of the model ANTHROPIC_DEFAULT_OPUS_MODEL pins, in the model picker |
| `SXH_ANTHROPIC_DEFAULT_OPUS_MODEL_DESCRIPTION` | `ANTHROPIC_DEFAULT_OPUS_MODEL_DESCRIPTION` | reads | description of the model ANTHROPIC_DEFAULT_OPUS_MODEL pins, in the model picker |
| `SXH_ANTHROPIC_DEFAULT_SONNET_MODEL_NAME` | `ANTHROPIC_DEFAULT_SONNET_MODEL_NAME` | reads | name of the model ANTHROPIC_DEFAULT_SONNET_MODEL pins, in the model picker |
| `SXH_ANTHROPIC_DEFAULT_SONNET_MODEL_DESCRIPTION` | `ANTHROPIC_DEFAULT_SONNET_MODEL_DESCRIPTION` | reads | description of the model ANTHROPIC_DEFAULT_SONNET_MODEL pins, in the model picker |
| `SXH_ANTHROPIC_DEFAULT_HAIKU_MODEL_NAME` | `ANTHROPIC_DEFAULT_HAIKU_MODEL_NAME` | reads | name of the model ANTHROPIC_DEFAULT_HAIKU_MODEL pins, in the model picker |
| `SXH_ANTHROPIC_DEFAULT_HAIKU_MODEL_DESCRIPTION` | `ANTHROPIC_DEFAULT_HAIKU_MODEL_DESCRIPTION` | reads | description of the model ANTHROPIC_DEFAULT_HAIKU_MODEL pins, in the model picker |
| `SXH_ANTHROPIC_DEFAULT_FABLE_MODEL_NAME` | `ANTHROPIC_DEFAULT_FABLE_MODEL_NAME` | reads | name of the model ANTHROPIC_DEFAULT_FABLE_MODEL pins, in the model picker |
| `SXH_ANTHROPIC_DEFAULT_FABLE_MODEL_DESCRIPTION` | `ANTHROPIC_DEFAULT_FABLE_MODEL_DESCRIPTION` | reads | description of the model ANTHROPIC_DEFAULT_FABLE_MODEL pins, in the model picker |
| `SXH_PROJECT_DIR` | `CLAUDE_PROJECT_DIR` | sets | workspace root, in hook, stdio MCP server, statusLine and monitor environments (not in shell commands) |
| `SXH_PLUGIN_ROOT` | `CLAUDE_PLUGIN_ROOT` | sets | plugin directory, in plugin hook and monitor environments and ${...} substitution |
| `SXH_PLUGIN_OPTION_<KEY>` | `CLAUDE_PLUGIN_OPTION_<KEY>` | sets | a plugin's saved userConfig option KEY (upper case), in its hooks' environment |
| `SXH_PLUGIN_DATA` | `CLAUDE_PLUGIN_DATA` | sets | a plugin's data directory (<user dir>/plugins/data/<id>), in ${...} substitution of its skills and commands |
| `SXH_SKILL_DIR` | `CLAUDE_SKILL_DIR` | sets | the directory of a skill, in ${...} substitution of its text |
| `SXH_ENV_FILE` | `CLAUDE_ENV_FILE` | sets | file a SessionStart hook writes export statements to; the session's later shell commands run with what it exports |
| `SXH_EFFORT` | `CLAUDE_EFFORT` | sets | the session's effective effort level, in shell command, statusLine and hook environments (hooks: when the event carries effort) |
| `SXH_SESSION_ID` | `CLAUDE_CODE_SESSION_ID` | sets | the session id, in shell command, hook, stdio MCP server and statusLine environments |
| `SXH_ENTRYPOINT` | `CLAUDE_CODE_ENTRYPOINT` | sets | how the session is driven: cli (interactive) or sdk-cli (-p, SDK), in shell command, hook, stdio MCP server and statusLine environments |
| `SXH_EXECPATH` | `CLAUDE_CODE_EXECPATH` | sets | the sxh binary (beside sxh-daemon, else sxh-daemon itself), in shell command environments |
| `SXH_LAUNCHED_BY_SESSION_IDS` | `CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS` | sets | the session that started a stdio MCP server (one process per session), in its environment |
| `SXH_CHILD_SESSION` | `CLAUDE_CODE_CHILD_SESSION` | sets | 1 in shell command, hook and statusLine environments: the process runs inside a session |
| `SXH_SCRATCHPAD_DIR` | `CLAUDE_CODE_SCRATCHPAD_DIR` | reads | the session's scratchpad directory (absolute): hook inputs carry it as `scratchpad_dir`; without it a session has no scratchpad and the key is absent |
| `SXH_SESSION_ATTENDED` | `CLAUDE_CODE_SESSION_ATTENDED` | sets | 1 when a person drives the session (interactive), 0 for print mode and background sessions, in shell command, hook and statusLine environments |
| `SXH_PID` | `CLAUDE_PID` | sets | the process id of sxh-daemon, in shell command, hook and statusLine environments |
| `SXH_SHELL_PREFIX` | `CLAUDE_CODE_SHELL_PREFIX` | reads | a command that wraps every command hook and the start of every stdio MCP server: it runs as <prefix> '<command>' |
| `SXH_MCP_ALLOWLIST_ENV` | `CLAUDE_CODE_MCP_ALLOWLIST_ENV` | reads | 1: a stdio MCP server starts with a baseline environment (HOME, LOGNAME, PATH, SHELL, TERM, USER) and its own env, not the daemon's whole environment |
| `SXH_MCP_TOOL_IDLE_TIMEOUT` | `CLAUDE_CODE_MCP_TOOL_IDLE_TIMEOUT` | reads | milliseconds an MCP tool call may stay without a response or a progress notification (0 disables; default 5 minutes for a remote server, 30 for a stdio one; a server's own timeout wins) |
| `SXH_MAX_MCP_DESCRIPTION_LENGTH` | `CLAUDE_CODE_MAX_MCP_DESCRIPTION_LENGTH` | reads | the longest MCP tool description sent to the model, in characters (default 4096 upfront and 16384 through tool search) |
| `SXH_MAX_EFFORT_REMINDER` | `CLAUDE_CODE_MAX_EFFORT_REMINDER` | reads | any value: while the effort is max the terminal UI keeps the notice "Max effort · May use excessive tokens … · /effort to change" on the notifications row |
| `SXH_ALWAYS_ENABLE_EFFORT` | `CLAUDE_CODE_ALWAYS_ENABLE_EFFORT` | reads | any value: effort is sent to a model the catalogue does not know to take it (a gateway's own model name); Claude models that take none (claude-3-*, Opus 4.0/4.1, Sonnet 4.0/4.5, Haiku 4.5) and models the configuration declares without effort are left alone |
| `SXH_IS_DEMO` | `IS_DEMO` | reads | demo mode (any value, 0 included): the launch asks for folder trust as usual and skips the start-up steps after it: the Bypass Permissions warning and the approval of a project's new MCP servers (they stay unapproved; /mcp approves them) |
| `SXH_API_KEY_FILE_DESCRIPTOR` | `CLAUDE_CODE_API_KEY_FILE_DESCRIPTOR` | reads | number of an open file descriptor to read the Anthropic API key from at start, when ANTHROPIC_API_KEY is not set |
| `SXH_ATTRIBUTION_HEADER` | `CLAUDE_CODE_ATTRIBUTION_HEADER` | reads | 0 leaves cc_entrypoint out of the metadata.user_id sent through an LLM gateway |
| `SXH_ANTHROPIC_BETAS` | `ANTHROPIC_BETAS` | reads | comma-separated beta names added to the anthropic-beta header of every request of an anthropic provider, after context-management |
| `SXH_ANTHROPIC_AUTH_TOKEN` | `ANTHROPIC_AUTH_TOKEN` | reads | a token sent as "Authorization: Bearer <token>" by an anthropic provider that uses the environment's key or none (beside x-api-key when ANTHROPIC_API_KEY is set too); alone it selects the anthropic provider when none is configured |
| `SXH_DISABLE_PROACTIVITY` | `CLAUDE_CODE_DISABLE_PROACTIVITY` | reads | 1: proactivity levels stay off: `--proactivity` sends no level to the model and chooses no permission mode (`--proactivity ask` then starts the session in manual mode) |
| `SXH_DISABLE_MTLS_RELOAD_ON_STALE_CONNECTION` | `CLAUDE_CODE_DISABLE_MTLS_RELOAD_ON_STALE_CONNECTION` | reads | 1: the client certificate and key (`CLAUDE_CODE_CLIENT_CERT`, `CLAUDE_CODE_CLIENT_KEY`) are read once and not again when the files change |
| `SXH_DISABLE_PROXY_SCHEME_REPAIR` | `CLAUDE_CODE_DISABLE_PROXY_SCHEME_REPAIR` | reads | 1: a proxy variable written as host:port is not read as http://host:port; requests that would go through it are refused, as for any proxy that is not an http or https URL |

Reconciled names: `SXH_MAX_RETRIES`, `SXH_CERT_STORE`, `SXH_CLIENT_CERT`,
`SXH_CLIENT_KEY`, `SXH_CLIENT_KEY_PASSPHRASE`,
`SXH_DISABLE_RESPONSE_COMPRESSION` and `SXH_STOP_HOOK_BLOCK_CAP` already
existed and are the aliases. `SXH_STREAM_IDLE_TIMEOUT` (a Go duration,
not raised to 5 minutes) stays distinct from `SXH_STREAM_IDLE_TIMEOUT_MS`
(the alias of `CLAUDE_STREAM_IDLE_TIMEOUT_MS`) and wins over both.
`SXH_PROVIDER_CUSTOM_HEADERS` (custom headers of the default provider,
any type) stays distinct from `SXH_ANTHROPIC_CUSTOM_HEADERS`.
`SXH_CONFIG_DIR` is sxh's own directory (`~/.sxh`), the counterpart of
Claude Code's `CLAUDE_CONFIG_DIR` and not its alias: setting
`CLAUDE_CONFIG_DIR` never moves sxh's files, and up to version 0.1.27
`SXH_CONFIG_DIR` was an alias that named Claude Code's directory. `SXH_EXTRA_CA_CERTS` and
`SXH_TLS_REJECT_UNAUTHORIZED` pair with Node's `NODE_EXTRA_CA_CERTS` and
`NODE_TLS_REJECT_UNAUTHORIZED` (not Claude Code names).

Child process environments (Claude Code 2.1.341, captured live): sxh sets
the session's variables in the model's shell commands, command hooks,
stdio MCP servers and the statusLine command where Claude Code does, each
Claude Code name with its `SXH_` alias or counterpart. Besides the table
above, every place gets `AI_AGENT` (`sxh_<version with dots as dashes>_agent`
in shell commands, `sxh_<version>_harness` in hooks, MCP servers and the
statusLine; Claude Code names itself `claude-code_...`), `SXH_VERSION`
(sxh's version, an sxh addition; Claude Code sets no version variable),
`COREPACK_ENABLE_AUTO_PIN=0` and `NoDefaultCurrentDirectoryInExePath=1`;
shell commands also get `GIT_EDITOR=true`. Each stdio MCP server runs once
per session (a subagent shares its main session's), so it gets its
session's id. The terminal UI asks the daemon for the statusLine's
variables (`session.child_env`, docs/protocol/shell.md).

`SXH_MEMORY_RECALL` has no Claude Code name. Claude Code turns its memory
recall on from its server (flag `tengu_moth_copse`, off by default); sxh
asks no server, so this variable is the switch. When it is true (in the
daemon's environment or the `env` of the settings), each prompt starts a
small request that picks up to five auto-memory files relevant to it, their
text is added to the conversation at the next tool round ("Recalled N
memories"), and the `MEMORY.md` index is no longer loaded, as in Claude
Code. Off by default.

## tools

| Key | Env | Default |
|---|---|---|
| `daemon.tools.shellTimeout` | `SXH_SHELL_TIMEOUT` | `2m` |
| `daemon.tools.shellMaxTimeout` | `SXH_SHELL_MAX_TIMEOUT` | `10m` |
| `daemon.tools.shell` | `SXH_SHELL` | the user's shell |
| `daemon.tools.shellSnapshot` | `SXH_SHELL_SNAPSHOT` | `true` |
| `daemon.tools.shellSnapshotTimeout` | `SXH_SHELL_SNAPSHOT_TIMEOUT` | `10s` |
| `daemon.tools.shellSnapshotTtl` | — | `24h` |
| `daemon.tools.shellOutputLimit` | — | `30000` |
| `daemon.tools.shellEnvAllow` | — | `[]` |
| `daemon.tools.maxOutputBytes` | `SXH_MAX_OUTPUT_BYTES` | `1MiB` |
| `daemon.tools.deferBuiltins` | `SXH_DEFER_BUILTINS` | `true` (rarely used built-ins load through `ToolSearch`, [protocol/extensions.md](protocol/extensions.md#deferred-built-in-tools)) |
| `daemon.tools.optIn` | `SXH_TOOLS_OPT_IN` (comma-separated) | none: the tools Claude Code 2.1.337 offers only on request. `Glob` or `Grep` turns on both search tools; `TaskCreate`, `TaskGet`, `TaskList`, `TaskUpdate` or `TodoWrite` the task list tools (`TodoWrite` with `CLAUDE_CODE_ENABLE_TASKS=false`) ([tools](tools.md#built-in-tools)) |
| `daemon.tools.askUserQuestion.extended` | — | `false` (Claude Code's extended questions: text and number questions, a title, skipping; [protocol/interactions.md](protocol/interactions.md)) |
| `daemon.tools.askUserQuestion.previewFormat` | — | `markdown` (`html`: option previews are HTML fragments) |

## worktree

| Key | Default | Meaning |
|---|---|---|
| `daemon.worktree.baseRef` | `fresh` | Where `EnterWorktree` branches from, as Claude Code's `worktree.baseRef`: `fresh` = `origin/<default branch>` (fetched, 5 s limit, when older than a day; HEAD when there is no origin or the fetch fails), `head` = the local HEAD. |

## remotes

The remote sxh daemons that run the agents the Agent tool launches with
`isolation: "remote"` (Claude Code: a cloud session). Protocol and flow:
[protocol/agents.md §2.5](protocol/agents.md#25-remote-agents-isolation-remote);
setup: [configuration.md, Remote agents](configuration.md#remote-agents).

```json
{ "daemon": { "remotes": {
    "default": "build",
    "registry": {
      "build": {
        "url": "ws://127.0.0.1:7601/ws",
        "tokenEnv": "SXH_BUILD_TOKEN",
        "workspace": "/home/me/src/project",
        "gitRemote": "origin"
      }
    }
} } }
```

| Key | Default | Meaning |
|---|---|---|
| `daemon.remotes.default` | — | The remote `isolation: "remote"` uses. Without it, the only configured remote; with several and no default the call is refused. |
| `daemon.remotes.registry.<name>.url` | required | The remote daemon's WebSocket endpoint (`ws://host:port/ws`, `wss://…`), or its HTTP base (`http(s)://host:port`, `/ws` is used). `ws://`/`http://` only to a loopback host (an SSH tunnel) unless `insecureTransport`; no credentials in the URL. |
| `daemon.remotes.registry.<name>.tokenEnv` | — | Name of the local daemon's environment variable holding a bearer token of the remote daemon (one of its `daemon.auth.tokens`, role `approver` or `admin`, so the local session can answer the agent's permission prompts; `controller` runs the agent but leaves its prompts to the remote daemon). |
| `daemon.remotes.registry.<name>.tokenHelper` | — | Shell command printing the token (a password manager, a secret store); run at each connection, 30 s limit. Set this or `tokenEnv`, never a token in a file. |
| `daemon.remotes.registry.<name>.workspace` | required | Absolute path, on the remote machine, of a checkout of the same repository. It must be trusted on the remote daemon. |
| `daemon.remotes.registry.<name>.gitRemote` | `origin` | The git remote both checkouts reach (same name on both). The base branch is pushed to it and the agent's branch comes back through it. |
| `daemon.remotes.registry.<name>.insecureTransport` | `false` | Allow `ws://` to a host that is not loopback (a trusted private network): the token travels in clear text. |
| `daemon.remotes.blockedAfter` | `2m` | How long the remote agent may wait on an approval or a question nobody here can answer (not relayed to the local session, or relayed and unanswered for 10 minutes) before its task is reported blocked. |
| `daemon.remotes.lostAfter` | `30m` | How long the remote daemon may stay unreachable before the task fails. |

Securing the link: the remote daemon's transport is plain HTTP/WebSocket
with bearer tokens ([http](#http), [auth](#auth)). Keep its `listen` on
loopback and reach it through an SSH tunnel
(`ssh -N -L 7601:127.0.0.1:7600 build-host`, then `url:
"ws://127.0.0.1:7601/ws"`), or put a TLS reverse proxy in front of it and
use `wss://`. Give the local daemon a dedicated token of role
`approver` on the remote one.

## web

The `WebFetch` and `WebSearch` tools, as in Claude Code
([cc-parity/web-tools.md](cc-parity/web-tools.md)).

```json
{
  "daemon": {
    "web": {
      "fetch":  { "provider": "", "model": "", "cacheTtl": "15m", "disabled": false,
                  "skipPreflight": false },
      "search": { "backend": "auto", "provider": "", "model": "",
                  "url": "", "apiKeyEnv": "", "count": 10, "maxPerSession": 200,
                  "refillsPerHour": null, "timeout": "30s",
                  "http": null, "command": "", "mcp": null }
    }
  }
}
```

| Key | Env | Default |
|---|---|---|
| `daemon.web.fetch.disabled` | `SXH_DISABLE_WEB_FETCH` | `false` (removes `WebFetch`) |
| `daemon.web.fetch.provider`, `daemon.web.fetch.model` | `SXH_ANTHROPIC_DEFAULT_HAIKU_MODEL`, `SXH_ANTHROPIC_SMALL_FAST_MODEL` (anthropic only, when `model` is empty) | the session's provider and model |
| `daemon.web.fetch.cacheTtl` | `SXH_WEBFETCH_CACHE_TTL_MS` | `15m` |
| — | `SXH_WEBFETCH_DEADLINE_MS` | `300000` (one fetch, redirects included) |
| `daemon.web.fetch.skipPreflight` | `SXH_SKIP_WEBFETCH_PREFLIGHT` | `false` (the domain safety check runs) |
| `daemon.web.fetch.preflightUrl` | — | `https://api.anthropic.com/api/web/domain_info?domain=` |
| `daemon.web.search.backend` | — | `auto` |
| `daemon.web.search.provider`, `daemon.web.search.model` | — | the session's provider and model |
| `daemon.web.search.url` | `SXH_SEARXNG_URL` (searxng) | the API's public endpoint; `{url}` in an `http` template |
| `daemon.web.search.apiKeyEnv` | `BRAVE_API_KEY`, `TAVILY_API_KEY`, `SXH_SEARXNG_API_KEY` | per backend; `{api_key}` in an `http` template |
| `daemon.web.search.count` | — | `10` (results asked for and kept, 1 to 100; Brave asks for at most 20) |
| `daemon.web.search.maxPerSession` | `SXH_MAX_WEB_SEARCHES_PER_SESSION` | `200` |
| `daemon.web.search.refillsPerHour` | `SXH_WEB_SEARCH_REFILLS_PER_HOUR` | `100` in an interactive session, `0` in another (`-p`, SDK); a subagent follows its main session |
| `daemon.web.search.timeout` | — | `30s` (one search of the `http`, `command` and `mcp` backends) |
| `daemon.web.search.http` | — | the `http` backend, or fields that override a preset (below) |
| `daemon.web.search.command` | — | the `command` backend's program (below) |
| `daemon.web.search.mcp` | — | the `mcp` backend's server and tool (below) |

**Reading a page.** `WebFetch` gives the page to a small, fast model
with the call's prompt. The model is `daemon.web.fetch.provider`/`model` when
set; otherwise the session's provider with Claude Code's small, fast model:
on an anthropic provider `ANTHROPIC_SMALL_FAST_MODEL`, then
`ANTHROPIC_DEFAULT_HAIKU_MODEL`, then `claude-haiku-5-5` (also behind a base
URL, as Claude Code 2.1.339); on another provider type the session's model. Session
titles, plan names (docs/protocol/agents.md §3.8) use the same model. Pages are fetched through
the session's network settings (proxy, CA, the session's environment;
see `daemon.network`).

**Domain safety check.** Before a page is fetched, `WebFetch` asks
Anthropic's domain service (`preflightUrl` followed by the host) whether
the host may be fetched, as Claude Code does. An allowed host is
remembered for 5 minutes; a blocked one is refused with `sxh is unable to
fetch from <host>`; when the service gives no verdict (network, timeout,
HTTP error) the fetch is refused with `Unable to verify if domain <host>
is safe to fetch. …` (a rate-limit text for HTTP 429). Where the service
cannot be reached (restricted networks, offline use), set
`daemon.web.fetch.skipPreflight` (Claude Code's `skipWebFetchPreflight`) or
`SXH_SKIP_WEBFETCH_PREFLIGHT=1`.

**Search backends** (`daemon.web.search.backend`):

| Value | Searches with |
|---|---|
| `auto` | the session's provider when it is `anthropic` (the server-side `web_search_20250305` tool, as Claude Code); else the first search API whose key or URL is set (`BRAVE_API_KEY`, `TAVILY_API_KEY`, `SXH_SEARXNG_URL`); else **no `WebSearch` tool** (Claude Code leaves WebSearch out where it cannot search) |
| `provider` | the provider's own search: `anthropic` (server tool) or `openai` (chat completions `web_search_options`, for OpenAI search models and gateways that map it, e.g. LiteLLM) |
| `brave`, `tavily`, `searxng` | that search API: presets of `http`, so `http` fields override theirs |
| `http` | any JSON search API, described in `http` |
| `command` | a helper program, JSON in and JSON out |
| `mcp` | a tool of an MCP server the session sees |
| `off` | no `WebSearch` tool |

Every backend but Anthropic's server search is an sxh addition: a
deliberate difference from Claude Code, whose WebSearch has no setting
for a search engine of your own (owner decision 2026-12-19,
[differences-from-cc.md](differences-from-cc.md)). Whichever backend
searches, the tool keeps Claude Code's name, input, result text
(`Links:` carries titles and URLs), permission rules and budget. Its
description leaves out Anthropic's `US-only.` when another backend
searches.

**The budget.** A session may have `maxPerSession` searches in use.
As in Claude Code 2.1.290+, an interactive session gets about
`refillsPerHour` (100) of them back each hour, one every
`3600 / refillsPerHour` seconds, so searching becomes possible again
later in the session. A search refused by the budget tells the model
so, with the refill rate when there is one.

**`http`: any JSON search API.** Describe the request and where the hits
are:

```json
{ "daemon": { "web": { "search": {
  "backend": "http",
  "url": "https://search.example",
  "http": {
    "method": "GET",
    "url": "{url}/api/search?q={query}&limit={count}",
    "headers": { "Authorization": "Bearer ${EXAMPLE_SEARCH_KEY}" },
    "results": "data.items",
    "fields": { "title": "name", "url": "link", "snippet": "summary" },
    "siteFilter": "site:{domain}"
  }
} } } }
```

| Field | Meaning |
|---|---|
| `method` | `GET` (default) or `POST` |
| `url` | the request URL template: `{query}` (URL-encoded), `{count}`, `{url}` (`search.url` without a trailing `/`), `{api_key}` (the value of `apiKeyEnv`), `${NAME}` (a variable, URL-encoded) |
| `headers` | sent with every request; values take `${NAME}` and `{api_key}`. A header whose `{api_key}` is empty is left out. Name variables here, never write a key: settings files are plain text |
| `body` | for `POST`: a JSON object whose string leaves are templates (`"{query}"`; `"{count}"` becomes a number; `"{allowed_domains}"` and `"{blocked_domains}"` become arrays, the key left out when empty), or a JSON string sent as text. `Content-Type: application/json` is added for an object |
| `results` | the dotted path of the array of hits: `results`, `web.results`, `data.items[0].hits` (required for `http`) |
| `fields` | the paths of a hit's `title` (default `title`), `url` (default `url`) and `snippet`; a hit without a URL is skipped |
| `siteFilter` | adds `allowed_domains` to the query, each as this template, joined with ` OR ` |

`allowed_domains` and `blocked_domains` are applied to the hits in every
case, with Claude Code's `N results left out …` note. A `${NAME}` that
is not set, an HTTP status outside 2xx, an answer that is not JSON and a
results path that is missing each give the model an error naming the
backend (`http search API returned HTTP 401: …`, `results path
"data.items" not found in the answer`); `"results": null` or `[]` is no
results. The variables named by `${NAME}` and `apiKeyEnv` are search
keys: `SXH_SUBPROCESS_ENV_SCRUB` strips them from shell commands, hooks
and MCP servers as it strips provider keys, and `sxh daemon restart`
carries them.

The presets are `http` descriptions:

| Preset | Request | Hits |
|---|---|---|
| `brave` | `GET {url}?q={query}&count={count}`, `X-Subscription-Token: {api_key}` (required), `{url}` default `https://api.search.brave.com/res/v1/web/search` | `web.results`, snippet `description` |
| `tavily` | `POST {url}` with `{"query","max_results","include_domains","exclude_domains"}`, `Authorization: Bearer {api_key}` (required), default `https://api.tavily.com/search` | `results`, snippet `content` |
| `searxng` | `GET {url}/search?q={query}&format=json`, `Authorization: Bearer {api_key}` when `SXH_SEARXNG_API_KEY` (or `apiKeyEnv`) is set; `{url}` required | `results`, snippet `content` |

A SearXNG instance serves JSON only when `json` is listed under
`search.formats` in its `settings.yml` (the default is `html` only:
`format=json` then answers 403). A preset field is overridden by the
same field of `http`, for example `"http": {"results": "payload.hits"}`.

**`command`: a helper program.** For an engine with no JSON API
(scraping, a sign-in flow, a local index):

```json
{ "daemon": { "web": { "search": {
  "backend": "command",
  "command": "~/bin/my-search --json",
  "timeout": "30s"
} } } }
```

The command runs with `/bin/sh -c`, in the daemon's environment
(without the credentials `SXH_SUBPROCESS_ENV_SCRUB` strips). It reads
`{"query": "…", "allowed_domains": […], "blocked_domains": […], "count":
10}` on stdin and prints `{"results": [{"title": "…", "url": "…",
"snippet": "…"}]}`, or `{"error": "…"}` for a search that failed. A
non-zero exit (with its stderr), output that is not that JSON, output
over 8 MB and a timeout are errors. `web.search` is a `daemon` key, set
only in the user, managed or flag settings, never by a project's files,
so a checked-in file cannot name the program (as `apiKeyHelper`).

**`mcp`: an MCP server's search tool.** Claude Code's way to a search
engine of your own is an MCP tool; this backend puts one behind
`WebSearch`, with its budget, permission rules and result text:

```json
{ "daemon": { "web": { "search": {
  "backend": "mcp",
  "mcp": { "server": "searxng", "tool": "search",
           "arguments": { "query": "{query}", "limit": "{count}" } }
} } } }
```

The server is one the session sees (any MCP scope). `arguments` is
templated as an `http` body (default `{"query": "{query}"}`). The hits
are read from the tool's structured content, or its text when that is
JSON, at `results` (default `results`) with `fields` (defaults `title`,
`url`, `content`); otherwise the links in its text are taken (Markdown
links, then bare URLs with the rest of their line as the title). A tool
that reports an error gives the model that error.

An OpenAI-compatible endpoint that ignores `web_search_options` answers
from the model's memory, so `auto` does not pick it: set `provider`
explicitly for a gateway known to search.

## mcp

User-scope MCP servers (every workspace) and the MCP client's limits. How
to add a server, the server fields and the other scopes (`.mcp.json`,
`mcp-local.json`, plugins) are in
[extensions.md, Adding a server](extensions.md#adding-a-server). Read at
daemon start, like the rest of the `daemon` section: the daemon restarts
itself after a change of these keys (see "Changes while the daemon
runs"), and needs `sxh daemon stop` and a new start after a change of
the environment variables.

| Key | Env | Default |
|---|---|---|
| `daemon.mcp.servers` | — | `{}` (map of server name to definition) |
| `daemon.mcp.startupTimeout` | `SXH_MCP_STARTUP_TIMEOUT`, `MCP_TIMEOUT` (ms) | `30s` (connect, handshake and listing) |
| `daemon.mcp.callTimeout` | `SXH_MCP_CALL_TIMEOUT`, `MCP_TOOL_TIMEOUT` (ms, at least 1 s) | `100000000ms`, about 27.8 hours, as Claude Code (one tool call, prompt or resource read; a server's `timeout` of at least 1000 ms wins; a silent call ends at the idle limit, `CLAUDE_CODE_MCP_TOOL_IDLE_TIMEOUT`) |
| — | `MCP_CONNECT_TIMEOUT_MS` (ms) | `5000`, as Claude Code (how long a turn waits for servers still connecting before it goes on; the model gets `WaitForMcpServers`) |
| — | `MCP_CONNECTION_NONBLOCKING` | on, as Claude Code (`0`, `false`, `no` or `off`: a turn waits for every server up to the start-up timeout) |
| — | `MCP_SERVER_CONNECTION_BATCH_SIZE` | `3` (stdio servers connecting at once) |
| — | `MCP_REMOTE_SERVER_CONNECTION_BATCH_SIZE` | `20` (remote servers connecting at once) |
| — | `MCP_PROTOCOL_NEGOTIATION` | `auto` (`legacy`: no `server/discover` probe, always `initialize`) |
| — | `MCP_SDK_GENERATION` | `v2` (`v1`: the older handshake and relaxed sign-in checks) |
| `daemon.mcp.toolSearch` | `ENABLE_TOOL_SEARCH` (wins); `CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS` turns it off unless `force` | `true`, as Claude Code (`auto`, `auto:N`, `false`) |
| `daemon.mcp.autoBackground` | `SXH_MCP_AUTO_BACKGROUND_MS`, `CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS` (win) | `2m` (`off` disables) |
| `daemon.mcp.backgroundTimeout` | — | `30m` |
| `daemon.mcp.channels` | — | `[]` (servers whose channel messages are delivered) |
| `daemon.mcp.channelPermissionRelay` | — | `false` (`true`: permission prompts are also sent to the channel servers that declare `claude/channel/permission`, which may allow or deny them; an sxh setting in place of Claude Code's server flag, see [protocol/extensions.md](protocol/extensions.md#channel-permission-relay)) |

The OAuth redirect listener of remote servers binds `127.0.0.1` on a
random port, or on `SXH_MCP_OAUTH_CALLBACK_PORT` / `MCP_OAUTH_CALLBACK_PORT`
(register that redirect URI with the authorization server). Credentials
are sent only to `https` or loopback token endpoints. Remote servers use
the [network](#network) settings.

The user's own servers are usually the `mcpServers` of `~/.sxh.json`
(`sxh mcp add --scope user`); `daemon.mcp.servers` adds servers from the
settings file:

```json
{"daemon": {"mcp": {"servers": {"github": {"command": "github-mcp-server", "args": ["stdio"], "env": {"GITHUB_TOKEN": "${GITHUB_TOKEN}"}}}}}}
```

## processes and monitors

Background processes and monitors (all keys and their meaning:
[protocol/processes.md](protocol/processes.md#configuration)). Keys
added for background-task parity:

| Key | Default | Meaning |
|---|---|---|
| `daemon.processes.idleReapAfter` | `0s` (off) | Stop a background process that wrote no output for this long. Off by default: sxh never stops a background process on its own. Monitored processes are exempt. A reap is logged at INFO, recorded in the process detail (`reaped: idle for <d> …`) and held as a notice for the agent's next user turn. |
| `daemon.processes.quietCheckin` | `0s` (off) | Report a background command to the agent as still running after this long without output (at least `10s`; the interval doubles after each report). Off by default, as Claude Code's flag without its server. |
| `daemon.processes.moveForAgentReport` | `false` | Move a foreground command that has run for a minute to the background when a subagent's message or report waits behind it. Off by default, as Claude Code's flag without its server. |
| `daemon.processes.moveSleepingForMessage` | `true` | Move a foreground command that waits by sleeping (`sleep` of 20 s or more, or a loop that sleeps) to the background when a person's message waits behind it. On by default, as Claude Code since 2.1.349. |
| `daemon.processes.logCapBytes` | `0` | `0` is Claude Code's limit: the log keeps everything up to 5 GB and a command that writes more is killed. A positive value makes the log a ring of that many bytes: older output is dropped and the record says `log_truncated`. |
| `daemon.monitors.wsAllowPrivate` | `false` | Let `Monitor` `ws` sources connect to private, loopback and link-local addresses (refused by default). |


More keys of [protocol/processes.md](protocol/processes.md#configuration):
`daemon.processes.stopGrace` (`5s`, SIGTERM to SIGKILL),
`shutdown` (`stop` or `leave` at daemon exit), `keepOrphans`,
`maxRunning` (`64`), `maxPerSession` (`16`), `autoBackgroundAfter`
(`0`: Claude Code's rule); `daemon.monitors.defaultDeadline` (`5m`),
`maxDeadline` (`30m`), `batchWindow` (`200ms`), `maxLines` (`200`),
`maxPerSession` (`16`); `daemon.schedules.tick` (`1s`), `minInterval`
(`10s`), `defaultExpiry` (`720h`), `maxWakeup` (`24h`).

## processWrapper (corporate launcher)

`processWrapper` (a top-level key, Claude Code's) and the environment
variable `CLAUDE_CODE_PROCESS_WRAPPER` / `SXH_PROCESS_WRAPPER` name an
argv prefix under which sxh starts its own long-lived processes, as
Claude Code 2.1.337 does (owner decision OWN-040; feature
`process_wrapper`):

- sxh-daemon, when the `sxh` client starts it;
- sxh-daemon's successor, when it restarts on a new binary;
- the pull-request watcher of `/autofix-pr`;
- the `sxh attach` of a teammate's tmux or iTerm2 pane.

Shell commands, hooks, MCP servers and helpers are not prefixed, and
neither is the `sxh` you start yourself.

- **Precedence**: the variable when set; else the setting from managed
  settings, then `--settings`, then user settings (an empty value is
  passed over). Project and local settings are ignored. The client and
  sxh-daemon read it when they start and put it in their environment.
- **Value**: an argv list, not a shell command. Either words separated
  by white space (double quotes group; `\"` and `\\` inside them), or a
  JSON array of strings. An unquoted `; | & $ ( ) \` < >` is an error.
- **Launcher**: the first word, an absolute path to an executable
  regular file that is not sxh itself. It must `exec` the command it is
  given and keep the environment and the open file descriptors.
- **A value that cannot be used never means "unwrapped"**: the process
  is not started, and the error names the variable, for example
  ``CLAUDE_CODE_PROCESS_WRAPPER: launcher `/opt/corp/launch` was deleted
  or is not executable — restore it (or fix the setting); background
  sessions are not started unwrapped``. sxh-daemon logs
  `CLAUDE_CODE_PROCESS_WRAPPER is set but can't be used — …` at start.
- On Windows the value is ignored.

## agents, history and the other areas

| Key | Default | Meaning |
|---|---|---|
| `daemon.agents.maxDepth` | `3` | nesting of subagents |
| `daemon.agents.maxParallel` | `64` (`32` on a machine with 4 GB of memory or less) | subagents running at once in one session tree (at most 256) |
| `daemon.agents.subagentModel`, `subagentEffort` | — | model and effort of subagents that name none; `subagentModelForce` applies the model to every subagent, `subagentNoSmallModels` keeps them off the small, fast model |
| `daemon.agents.disableBackgroundTasks`, `disableExplorePlan`, `disableBuiltin`, `disableFork`, `webFetchAgent`, `disableSubagentHandback` | `false` | switches of the Agent tool: foreground subagents, no Explore/Plan types, no built-in types, no `fork`, WebFetch through a subagent, no SubagentHandback |
| `daemon.agents.agentTeams` | `false` | agent teams for interactive sessions, as `CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=1` ([protocol/agents.md §7](protocol/agents.md#7-agent-teams)); a session also has them when its settings `env` sets the variable or its client asks (`--agent-teams`) |
| `daemon.agents.trustProjectDefinitions` | `false` | load a project's agent definitions without asking |
| `daemon.agents.userDir` | `~/.sxh/agents` | the user's agent definitions |
| `daemon.agents.messageQueueCap`, `messageHopLimit`, `messageMaxBytes`, `messageBurst`, `messageDedupeSeconds`, `messageTtlSeconds` | `50`, `20`, `64 KiB`, `20`, `30`, 7 days | limits of messages between sessions |
| `daemon.agents.idleNoticeTtlSeconds`, `stallAfterSeconds` | 12 h, `120` | idle notices; a running turn without progress for this long is reported as stalled (negative: off) |
| `daemon.agents.autoName` | `true` | name sessions after their first prompt |
| `daemon.agents.jobStateDetail` | `true` | the small, fast model writes the detail of a background session's `state.json`; `false` keeps the heuristic detail and makes no request |
| `daemon.history.autoCompact` | `true` | compact when the context fills up |
| `daemon.history.autoCompactRatio` | `0.9` | share of the window that triggers it |
| `daemon.history.defaultContextWindow` | `1000000` | window of a model whose size is unknown |
| `daemon.history.summaryMaxTokens` | provider default | output limit of a compaction summary |
| `daemon.history.snapshotRetention` | `100` | checkpoints (prompts with file states) kept per session for `/rewind` |
| `daemon.history.snapshotMaxFileBytes` | 8 MiB | largest file pre-image kept |
| `daemon.history.tailBytes`, `tailCalls` | 64 KiB, `256` | live tool output kept in memory |
| `daemon.instructions.disabled` | `false` | load no instruction files (`AGENTS.md`, `CLAUDE.md`, …) |
| `daemon.instructions.readClaudeUser`, `claudeUserDir` | `false`, `~/.claude` | also read the user's Claude Code `CLAUDE.md` |
| `daemon.instructions.userDir`, `managedFile` | `~/.sxh`, `/etc/sxh/instructions.md` | user and managed instruction files |
| `daemon.instructions.maxFileBytes`, `maxTotalBytes`, `exclude` | `0` (whole files, up to 4 MiB each), `0` (no cap), — | limits and excluded files |
| `daemon.memory.disabled` | `false` | turn the memory off |
| `daemon.extensions.userDir`, `disabled` | `~/.sxh` (`SXH_EXTENSIONS_USER_DIR`), `false` | the user's commands, skills, agents and plugins; all extensions off |
| `daemon.autoMode.provider`, `model`, `timeout` | the session's, `60s` | the auto mode classifier's model (the rules are the top-level `autoMode`) |

## sandbox

```json
{ "sandbox": {
    "enabled": true,
    "autoAllowBashIfSandboxed": true,
    "excludedCommands": ["docker *"],
    "network": { "allowedDomains": ["github.com", "*.npmjs.org"], "deniedDomains": [] },
    "filesystem": { "allowWrite": ["~/.cache/go-build"] }
} }
```

Confines the model's `Bash` commands at the operating-system level
(bubblewrap on Linux; `sandbox-exec` on macOS, untested). Off by default.
Semantics, backends and the `sandbox.status` method:
[protocol/sandbox.md](protocol/sandbox.md).

The key names are Claude Code's, and every key of its sandbox schema
is applied ([protocol/sandbox.md](protocol/sandbox.md#configuration)
lists them and says which settings files may set which), except
`windows`, `ripgrep` and `socatPath` (a platform and programs sxh's
sandbox does not use; accepted and not applied) and credential masking:
`network.tlsTerminate` is accepted without effect and a `mask` entry of
`credentials` hides the credential as a `deny` entry does. The values read here
are the daemon's defaults; as in Claude Code, each session also reads
the `sandbox` keys of its project and local settings (and its
`--settings`), merged with Claude Code's precedence
([protocol/sandbox.md](protocol/sandbox.md#configuration)); `/sandbox`
writes the project's `.sxh/settings.local.json`.

| Key | Env | Default | Meaning |
|---|---|---|---|
| `sandbox.enabled` | `SXH_SANDBOX` | `false` | Run `Bash` commands in the sandbox: writes only below the session's roots, its private `$TMPDIR` and `filesystem.allowWrite`; network through the daemon's proxy, which allows `network.allowedDomains` and asks about other hosts. |
| `sandbox.autoAllowBashIfSandboxed` | — | `false` | Sandboxed commands run without a permission prompt (Claude Code's `autoAllowBashIfSandboxed`). Deny rules, plan mode, `dontAsk`, ask rules that name a command and protected or critical paths still apply. |
| `sandbox.allowUnsandboxedCommands` | — | `true` | Offer the model `dangerously_disable_sandbox`; such a call always asks. `false` ignores the parameter. |
| `sandbox.failIfUnavailable` | — | `false` | When enabled but the sandbox cannot start (no `bwrap`, user namespaces off, unsupported platform), refuse shell commands instead of running them unsandboxed. |
| `sandbox.excludedCommands` | — | `[]` | Command patterns (shell permission-rule syntax, `docker *`) that run outside the sandbox, through the normal permission flow. |
| `sandbox.network.allowedDomains` | — | `[]` | Hosts sandboxed commands reach through the daemon's proxy: `host`, `*.domain` (subdomains only), IP or `localhost`, optional `:port`. A host off the list is asked about ("Network request outside of sandbox"; "don't ask again" saves `WebFetch(domain:<host>)` in the project's local settings); bypass mode allows it, `dontAsk` refuses it, auto mode's classifier reviews it. |
| `sandbox.network.strictAllowlist` | — | `false` | Refuse every host off the list instead of asking (user, flag and managed settings only). |
| `sandbox.network.deniedDomains` | — | `[]` | Always refused, even when an allowed entry matches; a bare `*` is accepted. |
| `sandbox.network.deny` | — | `[]` | As `deniedDomains`: a domain, or `{domain, reason}` with one domain or a list, from any settings file. An entry on some requests (`path`, `access: "write"`, `when`, `unless`) counts on macOS only and closes the whole domain there. An entry that cannot be read closes its domain, or every host when it names none. |
| `sandbox.network.ask` | — | `[]` | macOS only: domains asked about although `allowedDomains` has them. |
| `sandbox.filesystem.allowWrite` | — | `[]` | Extra writable directories and files (absolute or `~/`), for example build caches. |
| `sandbox.filesystem.allow` | — | `[]` | As `allowWrite`: a path, or `{path}` with one path or a list ([sandbox](protocol/sandbox.md#paths-closed-for-good-and-opened-for-writing)). |
| `sandbox.filesystem.deny` | — | `[]` | Paths sandboxed commands can neither read nor write: a path, or `{path, access: "write"}`, which leaves reads alone. |
| `sandbox.filesystem.ask` | — | `[]` | Paths sandboxed commands cannot open until the user allows them on a prompt: a path, or `{path, access, reason, yesLasts}` ([sandbox](protocol/sandbox.md#paths-closed-until-allowed-feature-sandbox_path_card)). |
| `sandbox.bwrapPath` | — | the system's `bwrap` (`/usr/bin`, `/bin`, `/usr/sbin`, `/sbin`, `/usr/local/bin`; `PATH` only when none has it) | The bubblewrap binary (absolute). Read from the managed settings and the daemon configuration only. |

Invalid domain patterns, empty excluded patterns and relative
`allowWrite` entries are rejected at startup.

## permissions

| Key | Env | Default |
|---|---|---|
| `daemon.permissions.defaultEffect` | `SXH_DEFAULT_EFFECT` | `allow` |
| `daemon.permissions.rules` | — | `Bash` → ask, tools with effect `write` → ask, tools with effect `network` → ask |
| `daemon.permissions.defaultMode` | — | unset: `auto` for a session an interactive client creates when auto mode is available, else `default` |
| `daemon.permissions.disableAutoMode` | — | `false` (true: no session selects auto mode) |
| `daemon.permissions.allowBypass` | — | `false` (true: a controller may select `bypassPermissions`; otherwise only an admin attachment) |
| `daemon.permissions.interactionTimeout` | — | `0` (a question, plan approval or elicitation waits until answered) |

These are the daemon's own tool rules, below the settings files'
`permissions.allow`/`ask`/`deny` rules ([permissions.md](permissions.md)).
A rule selects tools by name (`tools`, globs such as `["Bash"]`), by
effect (`effects`: `read`, `write`, `shell`, `network`, `agent`), or
both, optionally narrowed by `resources` (file path or command
patterns), and gives an `effect`: `allow`, `deny` or `ask`. The first
matching rule wins; unmatched tools take `defaultEffect`.

```json
{ "daemon": { "permissions": {
    "defaultEffect": "allow",
    "rules": [
      { "tools": ["Bash"], "effect": "ask" },
      { "effects": ["write"], "effect": "ask" },
      { "effects": ["network"], "effect": "ask" }
    ]
} } }
```

## workspace

| Key | Env | Default |
|---|---|---|
| `daemon.workspace.requireTrust` | `SXH_REQUIRE_TRUST` | `true` |

With `requireTrust` (the default, as Claude Code always behaves),
`session.create` refuses a workspace nobody has trusted, and `sxh` asks its
"Is this a project you created or one you trust?" question first. `false`
creates sessions anywhere; project-scope configuration (hooks, MCP servers,
project commands, skills, permission rules) still loads only in a trusted
workspace. A non-interactive run (`sxh -p`, or stdout not a terminal) shows
no dialog, as in Claude Code: it works in the folder while the folder stays
untrusted. The home folder cannot be trusted permanently: its Yes lasts for
one run of `sxh`. See
[workspace trust](protocol/permissions.md#workspace-trust).

## auth

```json
{ "daemon": { "auth": { "tokens": { "<secret>": "admin", "<other>": "approver" } } } }
```

Empty (default) = local trust on the Unix socket: its connections are
admin. With tokens set, anonymous Unix-socket connections are observers
and upgrade via `runtime.auth`; `SXH_AUTH_TOKEN` env adds an admin
token. `sxh` (the terminal client, `-p` and every subcommand) presents
the `SXH_AUTH_TOKEN` of its own environment on the socket.

HTTP and WebSocket requests always need a bearer token: one of
`daemon.auth.tokens` (with its role), or, when `daemon.auth.tokens` is empty, the
token the daemon generates in `<data_dir>/http.token` (admin). There is
no anonymous HTTP/WS connection.

## http

```json
{ "daemon": { "http": {
    "enabled": true,
    "listen": "127.0.0.1:7600",
    "allowedHosts": ["sxh.internal"],
    "allowedOrigins": ["https://app.example"],
    "insecureNoAuth": false
} } }
```

Off by default; the Unix socket is the local transport. Details and
rationale: [protocol/transport.md](protocol/transport.md).

| Key | Meaning |
|---|---|
| `enabled` | Serve `POST /rpc`, `GET /ws`, `/healthz` and `/metrics`, and the Artifact tool's pages at `/artifact/<id>/` (no bearer token: the page's random id is the key; the Host check applies; [configuration.md](configuration.md#artifacts)). |
| `listen` | `host:port`. A non-loopback address (`0.0.0.0:7600`, `:7600`, a LAN address) requires `daemon.auth.tokens`; otherwise the daemon refuses to start. |
| `allowedHosts` | `Host` header values accepted besides loopback names (`localhost`, `127.0.0.0/8`, `::1`) and the host of `listen`. An entry is `name` (any port) or `name:port`. Needed when clients reach the daemon under another name, for example behind a reverse proxy or on a wildcard listen address. Other hosts get `403`. Env: comma-separated. |
| `allowedOrigins` | Exact `Origin` values (`scheme://host[:port]`, no path, no wildcard) of web applications allowed to call the daemon. Every other request that carries an `Origin` header gets `403`, including WebSocket upgrades. Env: comma-separated. |
| `insecureNoAuth` | `true` removes the bearer-token requirement: every local user and process is admin. Logged as a `WARN` at startup; refused (the daemon does not start) on a non-loopback `listen`. The Host, Origin and content-type checks stay on. |

The generated token file: `<data_dir>/http.token`, mode `0600`, written
atomically, reused across restarts, removed when `daemon.auth.tokens` or
`insecureNoAuth` make it unused. Delete it while the daemon is stopped
to rotate the token. `pkg/client` reads it for loopback URLs when no
token is given.

The transport is plain HTTP. For remote access put TLS in front of it (a
reverse proxy or an SSH tunnel) and use `daemon.auth.tokens`.
