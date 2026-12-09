# sxh

[![CI](https://github.com/jymchng/sxh/actions/workflows/ci.yml/badge.svg)](https://github.com/jymchng/sxh/actions/workflows/ci.yml)
[![Go 1.27.4](https://img.shields.io/badge/go-1.27.4-00ADD8?logo=go&logoColor=white)](go.mod)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

> [!WARNING]
> **Known bug in v0.1.57 – v0.1.66: Anthropic API keys are refused.** With an
> Anthropic API key, every request fails with *"Your credit balance is too low
> to access the Anthropic API"*, even when the account has credits. sxh sent a
> request header that makes Anthropic refuse such keys. **Upgrade to v0.1.67 or
> later** (`sxh update`, or download the release). After upgrading, run
> `sxh daemon stop` and start sxh again, so the daemon runs the new version.

**sxh** is a lightweight, production-quality, event-driven coding-agent
platform in Go: a headless daemon that runs durable, multi-client
autonomous coding sessions. Clients observe, control and approve sessions
through a JSON-RPC 2.0 protocol (Unix socket, HTTP, WebSocket) — they
never own session state.

```
CLIENTS (TUI / CLI / SDK)
   │  JSON-RPC 2.0
TRANSPORTS  unix socket · http · websocket
   │
CONTROL PLANE  session actors · agent actors · worker supervisor ·
   │           permission actors · connection actors
EVENT SYSTEM  durable event store (SQLite) · transactional outbox ·
   │          dispatcher · ephemeral pub/sub · replay-to-live
EXECUTION PLANE  agent runtime · providers · tools · process supervision
   │
STORAGE  SQLite (WAL) + filesystem artifacts
```

## Status (v0.1.0)

Implemented per the PRD: actor runtime (bounded mailboxes, Ask/Tell,
one-for-one supervision with restart budget/backoff), domain state
machines, SQLite persistence with versioned migrations, durable events
with per-session monotonic sequences, transactional outbox + dispatcher,
ephemeral bus, race-free replay-to-live, multi-client attachments with
roles, durable approvals (survive restarts), worker leases with fencing
tokens, agent loop with streaming + tool calls + checkpoints,
fake/OpenAI/Anthropic providers, 12 built-in tools, JSON-RPC over
unix/http/ws, Go SDK, CLI, terminal UI, graceful shutdown, recovery.

**Known gap:** union statement coverage is **84.7%** (strict per-package
73.9%); the PRD gate is >90%. The gate (`make check-coverage`,
`scripts/check-coverage.sh`, CI `COVERAGE_THRESHOLD`) is armed; CI runs
with `COVERAGE_THRESHOLD=80` until the remaining error-branch tests land
(see docs/development.md "Closing the coverage gap"). The threshold
default in the Makefile stays at 90 per the PRD.

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/jymchng/sxh/main/install.sh | sh
```

The script detects your OS and CPU (Linux or macOS, amd64 or arm64),
downloads the latest release archive, verifies its SHA-256 checksum and
installs two binaries into `~/.local/bin`, without sudo:

| Binary | What it is |
|---|---|
| `sxh` | the terminal UI (the default action) and the command-line client (`sxh daemon …`, `sxh session …`) |
| `sxh-daemon` | the daemon; `sxh` starts it on demand |

If `~/.local/bin` is not on your `PATH`, the script prints the line to
add. Options are environment variables:

| Variable | Meaning |
|---|---|
| `SXH_VERSION` | install this release (`v0.2.0` or `0.2.0`) instead of the latest |
| `SXH_INSTALL_DIR` | install here instead of `~/.local/bin` |
| `SXH_DOWNLOAD_BASE` | release base URL, for a mirror (default `https://github.com/jymchng/sxh/releases`) |

```sh
curl -fsSL https://raw.githubusercontent.com/jymchng/sxh/main/install.sh | SXH_VERSION=v0.2.0 sh
```

**Upgrade:** run the same command again; it replaces both binaries. A
daemon that is already running keeps the old version until you stop it:
`sxh daemon stop` (the next `sxh` starts the new one; sessions are kept).

**Uninstall:** `sxh daemon stop; rm ~/.local/bin/sxh ~/.local/bin/sxh-daemon`.
Sessions, logs and settings live in `~/.sxh`, with the state file
`~/.sxh.json`; remove them to erase everything.

**From source** (Go 1.22+, tested on 1.27; git for the git tools):

```sh
git clone https://github.com/jymchng/sxh && cd sxh
make build          # ./bin/sxh and ./bin/sxh-daemon
```

No CGO, no external services: one daemon and one SQLite file. There is
no Windows build (use WSL) and no Homebrew formula yet.

## Quick start

```sh
export ANTHROPIC_API_KEY=...      # or OPENAI_API_KEY=...
cd your/project
sxh                               # opens the terminal UI
sxh "explain this repository"     # ...with a first prompt
sxh -c                            # continue the latest session here
sxh -p "list the TODOs"           # headless: print the answer and exit
```

`sxh` starts `sxh-daemon` in the background when it is not running.
Sessions belong to the daemon: quitting the UI never stops them, and
`sxh --resume <id>` reattaches. See [docs/tui/README.md](docs/tui/README.md).

### Model provider

sxh needs a model provider. The daemon picks one in this order:

1. the provider configured in the configuration file (below);
2. `ANTHROPIC_API_KEY` in its environment: Anthropic, model `claude-opus-5-5`;
3. `OPENAI_API_KEY`: OpenAI, model `gpt-5` (`OPENAI_BASE_URL` and
   `ANTHROPIC_BASE_URL` are honoured; `SXH_PROVIDER_MODEL` picks another model).

With none of these, `sxh` still starts and tells you what to set; it does
not answer prompts and never falls back to a fake model. API keys are
only ever referenced by the name of their environment variable
(`apiKeyEnv`) or printed by a helper command (`apiKeyHelper`); sxh does
not write them to disk.

sxh is configured like Claude Code: `~/.sxh/settings.json` for you,
`<project>/.sxh/settings.json` and `settings.local.json` for a project
([how to write them](docs/configuration.md)). A minimal user file for an
OpenAI-compatible endpoint (a gateway, a local server):

```json
{
  "model": "main/your-model",
  "providers": {
    "main": {
      "type": "openai",
      "baseUrl": "http://localhost:4000/v1",
      "apiKeyEnv": "OPENAI_API_KEY"
    }
  }
}
```

`type` is `anthropic` or `openai`. You can name any number of providers,
each with models from its `/models` endpoint (`"discoverModels": true`),
from a list you write (`"models"`), or both; `/model` and
`--model provider/model` pick among them
([providers](docs/configuration.md#providers)). The daemon reads the
providers and the environment when it starts: after changing either, run
`sxh daemon restart`. `sxh doctor` checks the files.

### Commands

```sh
sxh daemon start|stop|status
sxh session create --name demo --workspace /tmp/project
sxh session list
sxh session attach --id ses_... --role controller
sxh turn submit --session ses_... --input "list the files and summarise"
sxh events replay --session ses_...
sxh permission list
sxh message send alpha "the build is green"
sxh peers
sxh memory list
sxh doctor
sxh version
```

The first argument selects a command; anything else is the terminal UI.
To send a prompt that is also a command name, put `--` first:
`sxh -- session`. `sxh --help` lists the commands and the UI flags.

### Migrating from 0.1

| Before | Now |
|---|---|
| `sxh-tui` | `sxh` |
| `sxhd` | `sxh-daemon` |
| `sxh daemon …`, `sxh session …` and the other CLI commands | unchanged: they are subcommands of the same `sxh` |

Environment variables (`SXH_*`) are unchanged, except `SXH_CONFIG_DIR`,
which now names sxh's own directory (it was an alias of
`CLAUDE_CONFIG_DIR`). Settings, state and the
daemon's data moved from the XDG directories (`~/.config/sxh`,
`~/.local/state/sxh`, `~/.local/share/sxh`) into `~/.sxh`: sxh does not
read the old directories, so move the files by hand once
([old and new paths, commands](docs/cc-parity/claude-storage.md#7-moving-from-the-xdg-directories-by-hand)).
Sessions without activity for 30 days are now deleted unless
`cleanupPeriodDays` in `~/.sxh/settings.json` says otherwise. The
default socket is now `sxh.sock` in a private
[runtime directory](docs/daemon-settings.md#runtime-directory); an explicit
`socket.path`, `SXH_SOCKET_PATH` or `--socket` works as before. Two more
things behave differently: `config.json`, `--config` and `$SXH_CONFIG`
are gone (the daemon reads the settings files:
[coming from config.json](docs/configuration.md#coming-from-configjson)),
and the deterministic `fake` provider is no longer the built-in default.
It is used only when a settings file defines a provider of type `fake`,
as the tests do.

## Transports and security

The Unix socket (`sxh.sock` in a private [runtime directory](docs/daemon-settings.md#runtime-directory),
for example `$XDG_RUNTIME_DIR/sxh/<id>/`) is the local transport;
`sxh` (the terminal UI and its subcommands) and the SDK use it without configuration. The
HTTP/WebSocket transport is **off by default** (`http.enabled`). When
enabled it requires a bearer token on every request, also on loopback:
a token from `auth.tokens`, or the one the daemon generates in
`~/.sxh/http.token` (mode 0600). It also checks the `Host`
header and refuses browser origins that are not in
`http.allowed_origins`. See
[docs/protocol/transport.md](docs/protocol/transport.md).

```sh
SXH_HTTP_ENABLED=true ./bin/sxh-daemon
curl -H "Authorization: Bearer $(cat ~/.sxh/http.token)" \
     -H 'Content-Type: application/json' \
     -d '{"jsonrpc":"2.0","id":1,"method":"runtime.health","params":{}}' \
     http://127.0.0.1:7600/rpc
```

## Configuration

Settings files as in Claude Code, highest first: managed
(`/etc/sxh/managed-settings.json`) > `--settings` > `.sxh/settings.local.json`
> `.sxh/settings.json` > `~/.sxh/settings.json`; lists add up, objects
merge, single values come from the highest file. The daemon's own keys
(`providers`, `daemon`, `sandbox`) are read from the user and managed
files and from `sxh-daemon --settings`; `SXH_*` environment variables and
flags win over the files.

- [docs/configuration.md](docs/configuration.md): how to write the files,
  with worked examples (several providers, models from `/models`, a
  whitelist with aliases, key helpers);
- [docs/config.md](docs/config.md): every settings key;
- [docs/daemon-settings.md](docs/daemon-settings.md): every daemon key
  and environment variable;
- [docs/differences-from-cc.md](docs/differences-from-cc.md): where sxh
  departs from Claude Code.

## Development

```sh
make fmt vet build     # hygiene
make test              # all packages
make race              # race detector
make coverage          # union coverage report (coverage.merged.out)
make check-coverage    # gate (COVERAGE_THRESHOLD=90 by default)
make check             # fmt + vet + lint + test + race
```

See [docs/development.md](docs/development.md) for the layout, testing
strategy and coverage methodology (multi-binary union merge).

## Documentation

- [Getting started](docs/getting-started.md) — first session and provider setup
- [Installation](docs/installation.md) — releases, source builds and upgrades
- [Adding skills](docs/adding-skills.md) — create and use reusable instructions
- [Troubleshooting](docs/troubleshooting.md) — diagnose common setup and session problems
- [Go SDK](docs/sdk.md) — connect a Go application to the daemon
- [docs/architecture.md](docs/architecture.md) — actors, events,
  durability, recovery, delivery semantics, guarantees and limits
- [docs/protocol.md](docs/protocol.md) — methods, DTOs, error codes,
  subscription and replay semantics
- [docs/protocol/transport.md](docs/protocol/transport.md) — transport
  security: HTTP/WS opt-in, token file, Host and Origin checks
- [docs/configuration.md](docs/configuration.md) — how to write the
  settings files (guide); [docs/config.md](docs/config.md) and
  [docs/daemon-settings.md](docs/daemon-settings.md) — every key + env var
- [docs/cli.md](docs/cli.md) — command-line flags and commands
- [docs/differences-from-cc.md](docs/differences-from-cc.md) — where sxh
  departs from Claude Code
- [docs/providers.md](docs/providers.md) — adapter guide + error model
- [docs/tools.md](docs/tools.md) — tool interface + built-ins
- [docs/permissions.md](docs/permissions.md) — policy engine + approvals
- [docs/development.md](docs/development.md) — testing, coverage, CI

## License

MIT — see [LICENSE](LICENSE).
