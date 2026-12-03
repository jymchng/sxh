# sxh

[![CI](https://github.com/jymchng/sxh/actions/workflows/ci.yml/badge.svg)](https://github.com/jymchng/sxh/actions/workflows/ci.yml)
[![Go 1.27.4](https://img.shields.io/badge/go-1.27.4-00ADD8?logo=go&logoColor=white)](go.mod)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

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
unix/http/ws, Go SDK, CLI, graceful shutdown, recovery.

**Known gap:** union statement coverage is **84.7%** (strict per-package
73.9%); the PRD gate is >90%. The gate (`make check-coverage`,
`scripts/check-coverage.sh`, CI `COVERAGE_THRESHOLD`) is armed; CI runs
with `COVERAGE_THRESHOLD=80` until the remaining error-branch tests land
(see docs/development.md "Closing the coverage gap"). The threshold
default in the Makefile stays at 90 per the PRD.

## Install

Requirements: Go 1.22+ (tested on 1.27), git (for the git tools).

```sh
git clone <this repo> sxh && cd sxh
make build          # ./bin/sxh and ./bin/sxhd
```

No CGO, no external services: one daemon + one SQLite file.

## Quick start

```sh
# terminal 1
./bin/sxhd --log-level info

# terminal 2
./bin/sxh daemon status
./bin/sxh session create --name demo --workspace /tmp/project
./bin/sxh session attach --id ses_... --role controller
# in another shell:
./bin/sxh turn submit --session ses_... --input "list the files and summarise"
./bin/sxh events replay --session ses_...
```

The default provider is the deterministic `fake` provider (scripted),
so the daemon is fully functional offline. Configure OpenAI/Anthropic in
the config file (`providers.registry`, keys via `api_key_env`, never in
the file itself).

## Transports and security

The Unix socket (`sxh.sock` in a private [runtime directory](docs/configuration.md#runtime-directory),
for example `$XDG_RUNTIME_DIR/sxh/<id>/`) is the local transport;
`sxh`, `sxh-tui` and the SDK use it without configuration. The
HTTP/WebSocket transport is **off by default** (`http.enabled`). When
enabled it requires a bearer token on every request, also on loopback:
a token from `auth.tokens`, or the one the daemon generates in
`~/.local/share/sxh/http.token` (mode 0600). It also checks the `Host`
header and refuses browser origins that are not in
`http.allowed_origins`. See
[docs/protocol/transport.md](docs/protocol/transport.md).

```sh
SXH_HTTP_ENABLED=true ./bin/sxhd
curl -H "Authorization: Bearer $(cat ~/.local/share/sxh/http.token)" \
     -H 'Content-Type: application/json' \
     -d '{"jsonrpc":"2.0","id":1,"method":"runtime.health","params":{}}' \
     http://127.0.0.1:7600/rpc
```

## Configuration

Precedence: defaults < JSON file (`--config`) < environment (`SXH_*`) <
flags. Full reference: [docs/configuration.md](docs/configuration.md).
Validate with `sxh config validate --config sxh.json`.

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

- [docs/architecture.md](docs/architecture.md) — actors, events,
  durability, recovery, delivery semantics, guarantees and limits
- [docs/protocol.md](docs/protocol.md) — methods, DTOs, error codes,
  subscription and replay semantics
- [docs/protocol/transport.md](docs/protocol/transport.md) — transport
  security: HTTP/WS opt-in, token file, Host and Origin checks
- [docs/configuration.md](docs/configuration.md) — every key + env var
- [docs/providers.md](docs/providers.md) — adapter guide + error model
- [docs/tools.md](docs/tools.md) — tool interface + built-ins
- [docs/permissions.md](docs/permissions.md) — policy engine + approvals
- [docs/development.md](docs/development.md) — testing, coverage, CI

## License

MIT — see [LICENSE](LICENSE).
