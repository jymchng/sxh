# Development guide

## Repository layout

The main directories (`ls internal` lists every package):

```
cmd/sxh            the sxh binary: terminal UI, print mode (-p), launch flags, CLI commands
cmd/sxh-daemon     the daemon binary (and its hidden plugin, mcp and settings-check commands)
install.sh         release installer (tests/install)
internal/
  actor/           runtime: engine, mailbox, lifecycle, registry, supervisor
  application/     daemon assembly: sessions, turns, agents, permissions, recovery
  cli/             the sxh subcommands, install and update
  config/          the daemon configuration from the settings files and SXH_* variables
  settings/        the settings files: schema, scopes, merge, validation, writes
  sxhhome/         ~/.sxh and ~/.sxh.json
  domain/          aggregates and state machines (session, turn, permission, worker, …)
  events/          envelope, store contract, bus, outbox, dispatcher, replay-to-live
  storage/         SQLite schema, migrations (embedded), repositories
  server/          protocol core, hub, auth, unix/http/ws transports, session sockets
  protocol/        JSON-RPC, DTOs, the method registry
  providers/       neutral interface, SSE, the anthropic, openai and fake adapters
  runtime/agent/   agent loop, context assembly, checkpoints
  tools/           registry, executor and the built-in tools
  permissions/     rule syntax, policy engine, durable approvals
  sandbox/         the bubblewrap / sandbox-exec shell sandbox
  extensions/      commands, skills, hooks, MCP and plugin loading (module/)
  hooks/ mcp/ plugins/   hook runner, MCP client, plugins and marketplaces
  procs/ scheduler/ goals/ workflow/   background processes, monitors, cron, goals, workflows
  agents/ teams/ messaging/            subagents, agent teams (files and texts), messages between sessions
  memory/ instructions/ history/       memory, instruction files, compaction and rewind
  tui/             the terminal client
  …                trust, runtimedir, web, push, usage, autofixpr, automodesetup, heapdump, …
pkg/client         Go SDK
tests/e2e          full-workflow end-to-end suites
tests/resilience   crash/restart suites
tests/tui          terminal-driven scenarios (pty + vt, and tmux)
tests/parity       scenarios run against Claude Code and sxh, and compared
tests/install      install.sh
```

Packages may not reach around boundaries: only `internal/storage`
touches SQL; only `internal/protocol` knows wire shapes; domain packages
import nothing infrastructural.

## Build, test, verify

```sh
make build          # bin/sxh, bin/sxh-daemon
make test           # go test ./...
make test-short     # go test -short ./... (skips terminal and subprocess tests)
make race           # go test -race ./...
make e2e            # tests/e2e and tests/resilience
make tui-e2e        # terminal scenarios on the pty + vt backend (no tmux needed)
make tui-e2e-tmux   # the same scenarios in tmux (they skip without tmux >= 3.0)
make tui-e2e-race   # the scenarios with the race detector
make tui-e2e-cover  # coverage of the binaries while the scenarios drive them
make coverage       # union coverage -> coverage.merged.out
make check-coverage # gate (threshold via COVERAGE_THRESHOLD, default 90)
make fmt vet lint   # gofmt -w, go vet, golangci-lint (if installed)
make check          # fmt + vet + lint + test + race
make bench          # actor benchmarks
```

The terminal scenarios are described in [testing-tui.md](testing-tui.md).

## CI is the production gate

The full suite runs in [GitHub Actions](../.github/workflows/ci.yml) on
every push to `main`, on pull requests and on demand; a green run is what "ready to
release" means. Locally, run the packages you changed (`go test
./internal/<pkg>/...`), `gofmt -l .`, `go vet ./...` and `go build
./...`, and leave the rest to CI. The jobs:

| Job | What it runs |
|---|---|
| format, vet, build, docs | `gofmt -l`, `go vet`, `make build`, the traceability matrix is up to date |
| unit and integration tests | the whole suite in 4 shards (`scripts/ci-shard.sh`), and the TUI golden files |
| race detector | `-race` over the concurrent packages (actor, events, server, workers, application, runtime, pkg, tests/e2e, tests/resilience, internal/tui) |
| race detector (daemon packages) | `-race` over internal/extensions, internal/agents, internal/mods, internal/hooks and cmd |
| coverage gate | the union coverage, threshold 80 in CI |
| TUI end-to-end (pty + vt), (tmux), without tmux | the terminal scenarios on both backends, and the skip path when tmux is missing |
| portability | build, vet and the TUI unit tests on macOS (Intel) |

A tag `v<version>` triggers [release.yml](../.github/workflows/release.yml):
it first checks that ci passed on `main` for the tagged commit
(`scripts/release-gate.sh`; a version is tagged only after that), then builds `sxh` and `sxh-daemon` for
Linux and macOS on amd64 and arm64 (`CGO_ENABLED=0`, `-trimpath`) and
publishes `sxh_<version>_<os>_<arch>.tar.gz`, `checksums.txt` and
`install.sh` on the GitHub release.

Coverage methodology: `make coverage` runs `go test -coverpkg=./internal/...,./pkg/...`
over `./internal/...`, `./pkg/...` and `./tests/...` (not `./cmd/...`)
and emits one profile per test binary; shared-package blocks appear once
per binary, so `scripts/merge-coverage.py` merges duplicates by **max
count** and `go tool cover -func` reports the true union. `make
check-coverage` enforces the total on the merged profile. The strict
per-package number (no cross-package attribution) is printed alongside
for comparison.

## Testing strategy

- **Unit** — every package: actor runtime (ordering, saturation, Ask
  cancellation, supervision, restart races, goroutine hygiene),
  state machines (valid/invalid/terminal), storage (migrations, FKs,
  optimistic versions, concurrent sequence allocation, outbox
  claim/retry/dead), permissions (matrix, expiry, duplicate decisions,
  restart), providers (httptest fixtures), tools (escapes, timeouts).
- **Integration** — daemon assembly through the protocol (all methods),
  multi-client subscriptions, replay, approval end-to-end.
- **Resilience** — crash-state seeding + restart recovery, approval
  survival, outbox redelivery, stale worker cleanup.
- **E2E** — real daemon + transports + SDK: complete coding-agent
  workflow, approval flow, cancellation — fake provider only, no keys.
- **Race** — `make race` over all suites locally, the concurrent packages in CI (actor restart generation
  guard, bus publish/unsubscribe, client cursor atomics were all found
  and fixed by these runs).

## The coverage gate

The PRD gate is >90% union statement coverage. The Makefile default
stays at 90 (`COVERAGE_THRESHOLD`); CI runs the gate at 80 until the
remaining error-branch tests land (storage-layer fault injection for the
`return nil, err` branches, transport negative paths).

## Conventions

- gofmt-clean, `go vet`-clean; no panics outside startup config parsing.
- Context first parameter; constructors return concrete types; interfaces
  live with their consumers.
- Errors: sentinel + `fmt.Errorf("%w")`; storage maps driver errors to
  `ErrNotFound` / `ErrConflict` / busy retries.
- Identifiers are prefixed (`ses_`, `trn_`, `evt_`, …) and validated at
  protocol boundaries.
- Timestamps are UTC; SQLite stores unix nanos.
