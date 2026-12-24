<div align="center">

# sxh

**A Go reimplementation of Claude Code that runs on a daemon, serves many clients at once, and talks to any model provider.**

[![CI](https://github.com/jymchng/sxh/actions/workflows/ci.yml/badge.svg)](https://github.com/jymchng/sxh/actions/workflows/ci.yml)
[![Go 1.27.4](https://img.shields.io/badge/go-1.27.4-00ADD8?logo=go&logoColor=white)](go.mod)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

[Quick start](#quick-start) ·
[Usage](#usage) ·
[Configuration](#configuration) ·
[Architecture](#architecture) ·
[Documentation](#documentation) ·
[Development](#development)

</div>

> [!WARNING]
> **Known bug in v0.1.57 – v0.1.66: Anthropic API keys are refused.** With an
> Anthropic API key, every request fails with *"Your credit balance is too low
> to access the Anthropic API"*, even when the account has credits. sxh sent a
> request header that makes Anthropic refuse such keys. **Upgrade to v0.1.67 or
> later** (`sxh update`, or download the release). After upgrading, run
> `sxh daemon stop` and start sxh again, so the daemon runs the new version.

## What is sxh?

sxh is a coding agent for the terminal. It aims at parity with
[Claude Code](https://code.claude.com): the same screen, slash commands,
tools, permission modes, settings files, hooks, skills, subagents, MCP
servers and plugins, and the same flags for `-p` print mode. The
differences are listed, one by one, in
[docs/differences-from-cc.md](docs/differences-from-cc.md).

It is built differently:

- **Daemon-based.** Sessions belong to `sxh-daemon`, not to the terminal.
  Quit the UI and the session keeps running; attach to it again from
  another terminal. Sessions, approvals and events are stored in SQLite
  and survive a daemon restart.
- **Multi-client.** Several clients can watch and drive one session at
  once over JSON-RPC 2.0: the terminal UI, the CLI, the
  [Go SDK](docs/sdk.md), or your own program over the Unix socket,
  HTTP or WebSocket.
- **Any provider.** Anthropic, OpenAI, or any OpenAI-compatible endpoint
  (LiteLLM, OpenRouter, vLLM, Ollama, ...), several at once, chosen per
  session with `/model`.
- **Nothing sent to Anthropic** unless your provider is Anthropic: sxh
  has no account sign-in, no telemetry and no cloud services. Claude
  Code commands that need Anthropic's services say so instead of running.
  The one exception is Claude Code's own: before `WebFetch` opens a page
  it asks Anthropic's domain safety service about the host;
  `"skipWebFetchPreflight": true` turns that off.

## Features

| | |
|---|---|
| **Terminal UI** | Claude Code's screen: prompt, transcript, spinner, permission panes, `/` commands with completion, `@` file mentions, vim mode, themes, status line |
| **Tools** | Bash (with background commands), Read, Edit, Write, Glob, Grep, WebFetch, WebSearch, NotebookEdit, task lists, plan mode, worktrees, monitors and scheduled wake-ups |
| **Permissions** | Allow, ask and deny rules; the modes `default`, `acceptEdits`, `plan`, `auto` (a classifier reviews risky actions), `dontAsk` and `bypassPermissions`; durable approvals |
| **Sandbox** | Bash commands confined with bubblewrap on Linux: writes limited to the project, network limited to allowed hosts |
| **Extensibility** | Hooks, skills, custom slash commands, subagents, output styles, MCP servers, plugins and marketplaces |
| **Background work** | `sxh --bg`, `sxh agents`, `sxh attach`; background subagents; `/autofix-pr` watches a pull request and pushes fixes |
| **Agent teams** | Claude Code's experimental teams, off by default: a lead session with named teammates that message each other and share a task list, shown in the agent panel or in tmux or iTerm2 panes ([guide](docs/getting-started.md#agent-teams)) |
| **Sessions** | Resume, fork, rewind (`/rewind`), compaction, transcripts in Claude Code's format under `~/.sxh/projects` |
| **Headless** | `sxh -p` with `text`, `json` and `stream-json` output, for scripts and CI |

## Quick start

### 1. Install

```sh
curl -fsSL https://raw.githubusercontent.com/jymchng/sxh/main/install.sh | sh
```

The script picks the release archive for your machine, verifies its
SHA-256 checksum, and installs two binaries into `~/.local/bin` without
sudo. Releases are built for:

| | amd64 | arm64 |
|---|:---:|:---:|
| **Linux** | ✅ | ✅ |
| **macOS** | ✅ | ✅ |

There is no Windows build (use WSL). If `~/.local/bin` is not on your
`PATH`, the script prints the line to add.

| Binary | What it is |
|---|---|
| `sxh` | the terminal UI (the default) and the command-line client (`sxh daemon …`, `sxh agents`, `sxh mcp …`) |
| `sxh-daemon` | the daemon; `sxh` starts it when it is not running |

<details>
<summary>Installer options, manual download, building from source, uninstalling</summary>

The installer reads these environment variables:

| Variable | Meaning |
|---|---|
| `SXH_VERSION` | install this release (`v0.1.68` or `0.1.68`) instead of the latest |
| `SXH_INSTALL_DIR` | install here instead of `~/.local/bin` |
| `SXH_DOWNLOAD_BASE` | release base URL, for a mirror (default `https://github.com/jymchng/sxh/releases`) |

```sh
curl -fsSL https://raw.githubusercontent.com/jymchng/sxh/main/install.sh | SXH_VERSION=v0.1.68 sh
```

**Manual download.** Each [release](https://github.com/jymchng/sxh/releases)
has `sxh_<version>_<os>_<arch>.tar.gz` (os `linux` or `darwin`, arch
`amd64` or `arm64`) and `checksums.txt`. Unpack it and put `sxh` and
`sxh-daemon` in the same directory on your `PATH`.

**From source** (Go 1.27.4, see `go.mod`; no CGO):

```sh
git clone https://github.com/jymchng/sxh && cd sxh
make build          # ./bin/sxh and ./bin/sxh-daemon
```

**Uninstall:**

```sh
sxh daemon stop
rm ~/.local/bin/sxh ~/.local/bin/sxh-daemon
rm -rf ~/.sxh ~/.sxh.json      # sessions, settings, logs: only to erase everything
```

</details>

### 2. Update

```sh
sxh update
sxh daemon restart        # optional: the daemon moves to the new version by itself once no turn runs
```

`sxh update` downloads the latest release and replaces both binaries
side by side. Running the install script again does the same.
Sessions are kept across a daemon restart.

### 3. Pick a provider

sxh needs a model provider. The quickest way is an environment variable
in the shell that starts sxh:

```sh
export ANTHROPIC_API_KEY=sk-ant-...     # Anthropic, model claude-opus-5-6
# or
export OPENAI_API_KEY=sk-...            # OpenAI, model gpt-5
```

`ANTHROPIC_BASE_URL` and `OPENAI_BASE_URL` move the endpoint, and
`SXH_PROVIDER_MODEL` picks another model. For anything more, name your
providers in `~/.sxh/settings.json`. For example, any OpenAI-compatible
gateway or local server:

```json
{
  "model": "gateway/your-model",
  "providers": {
    "gateway": {
      "type": "openai",
      "baseUrl": "http://localhost:4000/v1",
      "apiKeyEnv": "GATEWAY_API_KEY",
      "discoverModels": true
    }
  }
}
```

`type` is `anthropic` or `openai`. API keys never go in the file:
`apiKeyEnv` names the environment variable that holds the key, or
`apiKeyHelper` names a command that prints it. You can name several
providers and switch with `/model` or `--model provider/model`
([Providers](docs/configuration.md#providers)).

> [!IMPORTANT]
> The daemon reads the providers and its environment when it starts. After an
> edit of `providers` in a settings file it restarts itself once no turn is
> running (sessions are kept). A session uses the API key variables of the shell
> that starts it; for a provider detected from `ANTHROPIC_API_KEY` or
> `OPENAI_API_KEY` alone, run `sxh daemon restart` in the shell that has the
> key. `sxh doctor` checks the settings files and the keys.

Without any provider, `sxh` still starts and tells you what to set; it
never falls back to a fake model.

### 4. First run

```sh
cd your/project
sxh
```

sxh asks whether you trust the folder, starts `sxh-daemon` in the
background, and opens the terminal UI. Type a request, or `/` for the
commands. `/help` lists them and `/model` switches models.

## Usage

### Terminal UI

```sh
sxh                               # a new session in this folder
sxh "explain this repository"     # ...with a first prompt
sxh -c                            # continue the latest session here
sxh --resume                      # pick a session to resume
sxh --model gateway/your-model    # choose the model
sxh --permission-mode plan        # start in plan mode
```

Quitting the UI does not stop the session: it belongs to the daemon.
More in [docs/tui/README.md](docs/tui/README.md).

### Print mode

```sh
sxh -p "list the TODOs in this repository"
git diff | sxh -p "review this diff"
sxh -p --output-format json "summarise README.md" | jq -r .result
sxh -p --output-format stream-json --verbose "fix the failing test"
```

`-p` runs one request without the UI and prints the answer, as
`claude -p` does. The folder's trust dialog is skipped.

### Background sessions

```sh
sxh --bg "upgrade the dependencies and run the tests"   # prints the session id
sxh agents                 # list background sessions
sxh attach <id|name>       # open one in this terminal (← returns to the list)
sxh logs <id|name>         # print its recent output
sxh stop <id>              # stop it; the conversation is kept
```

Inside the UI, `/tasks` shows the session's background work and
`/autofix-pr` starts an agent that watches the branch's pull request and
pushes fixes.

<details>
<summary>All commands</summary>

`sxh --help` lists every flag and command; the reference is
[docs/cli.md](docs/cli.md).

| Command | What it does |
|---|---|
| `sxh daemon start\|stop\|status\|restart` | manage the local daemon |
| `sxh doctor` | check the installation, the settings files and the daemon |
| `sxh config …` | read and change the settings files: `init`, `set`, `add`, `get`, `list`, `edit`, `validate` (sxh only) |
| `sxh update` | install the latest release (`sxh install <version>` for another) |
| `sxh agents`, `attach`, `logs`, `stop`, `rm`, `respawn` | background sessions |
| `sxh mcp …` | configure MCP servers |
| `sxh plugin …` | install and manage plugins and marketplaces |
| `sxh profile …` | settings profiles |
| `sxh auto-mode …` | inspect or reset auto mode's configuration |
| `sxh purge [path]` | delete a project's sxh data from this computer |
| `sxh session …`, `turn …`, `events …`, `permission …` | drive the daemon from scripts (JSON output) |
| `sxh memory …`, `message …`, `peers`, `instructions`, `worker` | memory store, messages between sessions, diagnostics |
| `sxh version` | print the version |

The first argument selects a command; anything else starts the UI. To
send a prompt that is also a command name, put `--` first:
`sxh -- session`.

</details>

## Configuration

sxh reads settings files as Claude Code does, with `.sxh` in place of
`.claude`:

| Scope | File | Shared |
|---|---|---|
| Managed | `/etc/sxh/managed-settings.json` (macOS: `/Library/Application Support/sxh/`) | by an administrator |
| Command line | `sxh --settings <file-or-json>` | this run |
| Local | `<project>/.sxh/settings.local.json` | no (git-ignored) |
| Project | `<project>/.sxh/settings.json` | with the team (checked in) |
| User | `~/.sxh/settings.json` | all your projects |

Higher scopes win; lists such as permission rules add up and objects
merge. The daemon-level keys (`providers`, `daemon`, `apiKeyHelper`)
are read from the user, command-line and managed files only, and
`SXH_*` environment variables override them.

`sxh config init` writes a working `~/.sxh/settings.json`, and
`sxh config set <key> <value>`, `add`, `get`, `list`, `edit` and
`validate` manage it from the shell
([Quick start](docs/configuration.md#quick-start)).

📄 **[A complete, commented settings file](docs/settings.example.jsonc)** covers
every key you can set, with safe example values; `sxh config init` also
writes it as `~/.sxh/settings.example.jsonc`, and the plain version is
[`examples/settings.json`](examples/settings.json).
Settings files are strict JSON: comments are not allowed in them.

```json
{
  "model": "anthropic/claude-opus-5-6",
  "providers": {
    "anthropic": { "type": "anthropic", "apiKeyEnv": "ANTHROPIC_API_KEY", "discoverModels": true }
  },
  "permissions": {
    "allow": ["Bash(go test *)", "Bash(git diff *)"],
    "deny": ["Read(./.env)", "Read(~/.ssh/**)"],
    "defaultMode": "acceptEdits"
  },
  "env": { "EDITOR": "vim" },
  "theme": "dark"
}
```

| Where | What |
|---|---|
| `~/.sxh/` | settings, sessions database, transcripts (`projects/`), skills, agents, plugins, logs |
| `~/.sxh.json` | state: trusted folders, user MCP servers, UI choices |
| `<project>/.sxh/` | project settings, skills, agents, commands |
| `<project>/.mcp.json` | project MCP servers |
| `SXH.md`, `CLAUDE.md` (`AGENTS.md` where a project has no `CLAUDE.md`) | instructions loaded into every session |

`SXH_CONFIG_DIR` moves `~/.sxh`. Sessions without activity for 30 days
are deleted; `cleanupPeriodDays` changes that.

<details>
<summary>Exposing the daemon over HTTP or WebSocket</summary>

The Unix socket (`sxh.sock` in a private
[runtime directory](docs/daemon-settings.md#runtime-directory)) is the
local transport, and needs no configuration. The HTTP/WebSocket transport
is **off by default**. When enabled it requires a bearer token on every
request, also on loopback: one from `daemon.auth.tokens`, or the one the
daemon generates in `~/.sxh/http.token` (mode 0600). It checks the
`Host` header and refuses browser origins that are not in
`daemon.http.allowedOrigins`
([transport security](docs/protocol/transport.md)).

```sh
SXH_HTTP_ENABLED=true sxh daemon restart
curl -H "Authorization: Bearer $(cat ~/.sxh/http.token)" \
     -H 'Content-Type: application/json' \
     -d '{"jsonrpc":"2.0","id":1,"method":"runtime.health","params":{}}' \
     http://127.0.0.1:7600/rpc
```

</details>

<details>
<summary>Upgrading from sxh 0.1.27 or older</summary>

| Before | Now |
|---|---|
| `sxh-tui` | `sxh` |
| `sxhd` | `sxh-daemon` |
| `config.json`, `--config`, `$SXH_CONFIG` | the settings files ([coming from config.json](docs/configuration.md#coming-from-configjson)) |
| `~/.config/sxh`, `~/.local/state/sxh`, `~/.local/share/sxh` | `~/.sxh` (move the files by hand once: [old and new paths](docs/cc-parity/claude-storage.md#7-moving-from-the-xdg-directories-by-hand)) |
| socket in the data directory | `sxh.sock` in a private [runtime directory](docs/daemon-settings.md#runtime-directory); `--socket`, `SXH_SOCKET_PATH` and `daemon.socket.path` still work |
| the `fake` provider as the default | used only when a settings file defines a provider of type `fake` |

`SXH_CONFIG_DIR` now names sxh's own directory (it was an alias of
`CLAUDE_CONFIG_DIR`).

</details>

## Architecture

```
 CLIENTS          terminal UI · sxh CLI · Go SDK · your program
                       │  JSON-RPC 2.0
 TRANSPORTS       Unix socket · HTTP · WebSocket
                       │
 CONTROL PLANE    session, agent, permission and connection actors
                  worker supervisor
                       │
 EVENT SYSTEM     durable event store · transactional outbox · dispatcher
                  ephemeral pub/sub · replay-to-live
                       │
 EXECUTION PLANE  agent runtime · providers · tools · sandbox · processes
                       │
 STORAGE          SQLite (WAL) · transcripts and artifacts on disk
```

Clients never own session state: they observe, control and approve
sessions that live in the daemon. Every change is a durable event with a
per-session sequence number, so a client that reconnects replays what
it missed and then follows live. Details:
[docs/architecture.md](docs/architecture.md) and
[docs/protocol.md](docs/protocol.md).

## Documentation

| Guide | |
|---|---|
| [Getting started](docs/getting-started.md) | first session, provider setup, [agent teams](docs/getting-started.md#agent-teams) |
| [Installation](docs/installation.md) | releases, source builds, upgrades |
| [Configuration guide](docs/configuration.md) | how to write the settings files, providers, worked examples |
| [Settings example](docs/settings.example.jsonc) | every key, commented |
| [Settings reference](docs/config.md) | every session key, with what sxh does with it |
| [Daemon settings](docs/daemon-settings.md) | every `daemon` and `providers` key and `SXH_*` variable |
| [Command line](docs/cli.md) | flags and commands |
| [Permissions](docs/permissions.md) | rules, modes, approvals |
| [Extensions](docs/extensions.md) · [Adding skills](docs/adding-skills.md) | skills, commands, agents, hooks, MCP, plugins |
| [Tools](docs/tools.md) | the built-in tools |
| [Differences from Claude Code](docs/differences-from-cc.md) | where sxh departs, and why |
| [Troubleshooting](docs/troubleshooting.md) | common setup and session problems |

| Reference | |
|---|---|
| [Architecture](docs/architecture.md) | actors, events, durability, recovery, guarantees |
| [Protocol](docs/protocol.md) · [by area](docs/protocol/) | JSON-RPC methods, events, errors, capabilities |
| [Transport security](docs/protocol/transport.md) | socket modes, HTTP tokens, Host and Origin checks |
| [Go SDK](docs/sdk.md) | connect a Go program to the daemon |
| [Providers](docs/providers.md) | writing a provider adapter |
| [Development](docs/development.md) | layout, tests, coverage, CI |

## Development

```sh
make build          # ./bin/sxh and ./bin/sxh-daemon
make fmt vet        # gofmt and go vet
make test           # all packages
make race           # with the race detector
make check          # fmt + vet + lint + test + race
make tui-e2e-tmux   # terminal end-to-end scenarios in tmux
```

> [!NOTE]
> **CI is the production gate.** The full suite (all tests in shards, race
> detector, coverage gate, terminal end-to-end tests on two backends, a
> macOS portability job) runs in [GitHub Actions](.github/workflows/ci.yml)
> on `main`, and a release is published only for a commit whose ci run on
> `main` passed. A green CI run is what "ready to ship" means; locally, run the packages you changed
> ([development guide](docs/development.md#ci-is-the-production-gate)).

See [docs/development.md](docs/development.md) for the layout, the
testing strategy and the coverage method, and [CHANGELOG.md](CHANGELOG.md)
for what changed in each release.

## License

MIT. See [LICENSE](LICENSE).

sxh is an independent project. It is not affiliated with or endorsed by
Anthropic; "Claude" and "Claude Code" are Anthropic's trademarks.
