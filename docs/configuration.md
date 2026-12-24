# Writing sxh configuration

sxh is configured the way Claude Code is: JSON settings files in a few
fixed places, merged in a fixed order. If you know Claude Code's
`settings.json`, you know this page: replace `.claude` by `.sxh`. The main
thing sxh adds is [providers](#providers): any number of model
providers, each with its own models. Its other own keys are the
[`daemon` section](#the-daemon-section), `sxhTui`, `pushNotifications`,
`artifacts` and `designSync`, all described below.

This page is the practical guide. The references are:

| Reference | Covers |
|---|---|
| [config.md](config.md) | every settings key of a session, permission rule syntax, profiles |
| [daemon-settings.md](daemon-settings.md) | every key of the `daemon` section, `providers`, `sandbox`, the network settings |
| [cli.md](cli.md) | command-line flags and commands |
| [differences-from-cc.md](differences-from-cc.md) | where sxh departs from Claude Code, and why |

## Quick start

`sxh config` reads and changes the settings files from the shell, with
the checks sxh applies when it loads them. It is sxh's own command
(Claude Code has none, see
[differences-from-cc.md](differences-from-cc.md#4d-sxh-config-owner-decision-2026-12-12)),
and it needs no running daemon.

```sh
sxh config init                                    # a starter ~/.sxh/settings.json
sxh config set model gpt-6-luna                    # one key, in your user file
sxh config add permissions.allow 'Bash(git status)' 'Bash(git diff:*)'
sxh config get model --show-origin                 # which file sets it
sxh config list                                    # the settings in effect here
sxh config edit                                    # the file in $EDITOR, checked afterwards
sxh config validate                                # exit status 1 when a file has errors
```

`sxh config init` writes two files:

- **`~/.sxh/settings.json`**: strict JSON that works as it stands. It
  holds `$schema` (editor completion), the model provider your
  environment shows (`ANTHROPIC_API_KEY`, else `OPENAI_API_KEY`, with
  `OPENAI_BASE_URL` when it is set), three `permissions.deny` rules that keep secrets
  from being read (`Read(./.env)`, `Read(./.env.*)`, `Read(~/.ssh/**)`),
  and empty `permissions`, `env` and `hooks` blocks to fill in. The API
  key is never written: the provider names its variable (`apiKeyEnv`).
  The provider takes its models from the endpoint (`discoverModels`)
  when a base URL is set; otherwise it names the default model of its
  API. No other default is pinned, so later defaults still apply.
  `--minimal` writes `$schema` and the provider only.
- **`~/.sxh/settings.example.jsonc`**: every key with a comment. sxh
  never reads this file; it is a reference to copy from, and init
  rewrites it at each run so that it matches the installed version.

An existing `settings.json` is left alone. `sxh config init --force`
replaces it and keeps the old file as `settings.json.bak` (then
`.bak.1`, `.bak.2`, …). To name the provider yourself:

```sh
sxh config init --provider-type openai --provider-url http://localhost:4000/v1 \
    --api-key-env LLM_KEY --model gpt-6-luna
```

`sxh config init --project` writes a team file (`.sxh/settings.json`:
rules, `env`, `hooks`; no providers, which belong to your user file),
and `--local` a personal one (`.sxh/settings.local.json`).

### Scopes

Every `sxh config` command that reads or writes a file takes
`--scope user|project|local|managed` (or
`--user`, `--project`, `--local`; `-g`/`--global` is `--user`):

| Scope | File | A change goes there when |
|---|---|---|
| `user` | `~/.sxh/settings.json` | no scope is given: a command never touches a checked-in file unless asked |
| `project` | `<project>/.sxh/settings.json` | `--project`: for the team, checked in |
| `local` | `<project>/.sxh/settings.local.json` | `--local`: yours in this project; git ignores it |
| `managed` | `/etc/sxh/managed-settings.json` | never: it is the administrator's, and read-only here |

The project is the current directory (`--cwd <dir>` names another).
Without a scope, `get` and `list` show the merged settings of that
directory, as a session there reads them once you have trusted the
folder; with one, the content of that file.

### Values

`sxh config set <key> <value>` reads the value as the key's type
expects, so plain words work:

```sh
sxh config set model gpt-6-luna                    # a string
sxh config set cleanupPeriodDays 90                # a number
sxh config set alwaysThinkingEnabled true          # a boolean
sxh config set permissions.defaultMode acceptEdits # one of the key's choices
sxh config set statusLine '{"type":"command","command":"~/.sxh/statusline.sh"}'
sxh config set env.GOFLAGS -- -mod=mod             # a value that starts with a dash
```

The argument is JSON when it parses as JSON and that value is valid for
the key; otherwise it is a string. `--json` and `--string` force one
reading. A value the key refuses is not written, and the message names
the key's type and choices (`sxh config describe <key>` shows them
beforehand, `sxh config keys [pattern]` lists the keys). The other keys
of the file, their order, and keys sxh does not know are kept.

After a change the command says what it wrote and where, and adds what
you need to know:

- `sxh-daemon reads providers when it starts: it restarts itself to
  apply it once no turn is running`, when a daemon is running and the
  key is one it reads at its start
  ([What the daemon reads](#what-the-daemon-reads)); `--restart`
  restarts it at once;
- `the local settings (.sxh/settings.local.json) set model too … and
  win`, when a higher file sets the same single value;
- a warning when an `env` name looks like a secret (`*_API_KEY`,
  `*_TOKEN`, `*SECRET*`, `*PASSWORD*`): settings files are plain text.
  In the project file, which is checked in, such a value is refused.

## Recipes

**Pick a model.** For everything, for one project, or for you in one
project:

```sh
sxh config set model work/gpt-6-luna
sxh config set model sonnet --project
sxh config set model opus --local
sxh config get model --show-origin      # every file that sets it, highest first
```

**Add an OpenAI-compatible endpoint.** A provider needs its type and a
model (or `"discoverModels": true`) from the start, so create it in one
step; afterwards change one member at a time:

```sh
sxh config set providers.work '{"type":"openai","baseUrl":"https://llm.example.com/v1","apiKeyEnv":"WORK_LLM_KEY","model":"gpt-6-luna"}'
sxh config set providers.work.baseUrl https://llm2.example.com/v1
sxh config set model work/gpt-6-luna
# sxh-daemon restarts itself to apply providers once no turn is running
```

Store the key with `sxh auth set work`, or export `WORK_LLM_KEY` before
the daemon starts ([API keys and the daemon](#api-keys-and-the-daemon)).

**Allow a command without asking.**

```sh
sxh config add permissions.allow 'Bash(npm test:*)'
sxh config add permissions.allow 'Bash(make:*)' --project     # for the team
sxh config remove permissions.allow 'Bash(npm test:*)'
```

**Deny a path.**

```sh
sxh config add permissions.deny 'Read(./secrets/**)' 'Edit(./vendor/**)' --project
```

**Set an environment variable** for the commands a session runs:

```sh
sxh config set env.GOFLAGS -- -mod=mod
sxh config unset env.GOFLAGS
```

**Share project settings with the team.**

```sh
cd /path/to/project
sxh config init --project
sxh config add permissions.allow 'Bash(npm test:*)' --project
sxh config validate --project && git add .sxh/settings.json
```

A project file cannot set `providers`, `daemon` or `autoMode`, and
`sxh config` refuses a secret-looking `env` value there. In CI,
`sxh config validate .sxh/settings.json` checks the file without a
daemon and exits with status 1 when it has errors.

**Keep personal overrides out of the repository.** `--local` writes
`.sxh/settings.local.json` and, in a git repository, adds it to
`.git/info/exclude`:

```sh
sxh config set model opus --local
sxh config add permissions.allow 'Bash(docker compose:*)' --local
```

**See what is in effect, and why.**

```sh
sxh config list --show-origin
sxh config path --all                   # every file: found or not, valid or not
sxh config describe permissions.defaultMode
```

## The files

| File | Scope | Who writes it | Read by |
|---|---|---|---|
| `/etc/sxh/managed-settings.json` and `/etc/sxh/managed-settings.d/*.json` (macOS: `/Library/Application Support/sxh/`) | managed | the machine's administrator | sessions and the daemon |
| `--settings <file-or-json>` on the command line | flag | you, for one session | that session |
| `<project>/.sxh/settings.local.json` | local | you, for one project; not checked in | sessions in that project, once you trust it |
| `<project>/.sxh/settings.json` | project | the team; checked in | sessions in that project, once you trust it |
| `~/.sxh/settings.json` | user | you, for everything | sessions and the daemon |
| `~/.sxh.json` | global state | sxh (`sxh mcp add`, `/config`, trust answers) | sxh |
| `<project>/.mcp.json` | project MCP servers | the team; checked in | sessions in that project, after approval |

`$SXH_CONFIG_DIR` replaces `~/.sxh` (and `~/.sxh.json` becomes
`$SXH_CONFIG_DIR/.sxh.json`), as `CLAUDE_CONFIG_DIR` does for Claude
Code. There is no `config.json` and no `tui.json`
(see [Coming from config.json](#coming-from-configjson)).

Three more sources exist, each described in its reference:

- a **profile**, a named settings file (`~/.sxh/profiles/<name>.json`
  or `<project>/.sxh/profiles/<name>.json`) that a session loads with
  `--profile` ([config.md, Profiles](config.md#profiles));
- **Claude Code's own settings files** (`~/.claude/settings.json`, a
  project's `.claude/settings.json` and `.claude/settings.local.json`,
  Claude Code's managed file): sxh reads only the network variables
  (proxy, CA certificates, timeouts) of their `env`
  ([daemon-settings.md, network](daemon-settings.md#network));
- `CLAUDE_CODE_MANAGED_SETTINGS_PATH` (or `SXH_MANAGED_SETTINGS_PATH`)
  in the environment names another folder for the managed files, and
  the managed `policyHelper` computes managed settings
  ([daemon-settings.md](daemon-settings.md)).

`~/.sxh.json` is sxh's `~/.claude.json`. sxh writes it; you rarely edit
it by hand. It holds your MCP servers of the user and local scopes,
the projects you trusted and a few interface preferences.

## Which file wins

Highest first:

**managed > `--settings` > local > project > user**

A session's profile sits just below its `--settings`. Below the user
file come the session keys of the daemon's own flag settings
(`sxh-daemon --settings`), then the `env` of `~/.sxh.json`.

- A **single value** (`model`, `permissions.defaultMode`) comes from the
  highest file that sets it.
- **Lists** (`permissions.allow`, `permissions.deny`, the hooks of an
  event) are joined: every file adds its entries, duplicates are dropped.
- **Objects** (`env`, `permissions`, `providers`, `daemon`) are merged
  key by key; for the same key the higher file wins.

So a project can add permission rules and hooks to yours, and you can
override the project's `model` in `settings.local.json`.

The managed file is followed by the drop-ins
`managed-settings.d/*.json`, merged in name order (later files win);
each is checked on its own, so a broken drop-in does not hide the
others. A few keys follow their own rule, as in Claude Code:
`fallbackModel` and `modelPicker` are replaced whole, not merged;
`maxEffortLevel` takes the lowest value; the managed values of
`availableModels`, `enforceAvailableModels`, `modelPicker` and
`deniedModels` cannot be widened by any other file.

What you pass on the command line or pick in the interface for one
session (`--model`, `--permission-mode`, `/model` with `s`) is above all
files except the managed restrictions.

`--setting-sources user,project,local` chooses which of the three files
a session loads (an empty value loads none); the managed settings and
`--settings` always load.

### What the daemon reads

One daemon (`sxh-daemon`) serves all your projects. The keys that
configure it (`providers`, the `daemon` section, `apiKeyHelper`,
`customHeadersHelper`, `proxyAuthHelper`) are read at its start from:

**managed > daemon flag settings > user**

and never from a project's files: a checked-in file must not point the
daemon at another endpoint. The daemon flag settings are
`sxh-daemon --settings <file-or-json>`, `sxh daemon start --settings`,
`sxh --daemon-settings` or `$SXH_DAEMON_SETTINGS`; most people only use
`~/.sxh/settings.json`. Everything else is picked up while sxh runs.

**The daemon restarts itself when these keys change** (OWN-101). It
checks the user file, the flag settings file and the managed file with
its `managed-settings.d` drop-ins every second; once an edit has stayed
the same for a second and changes one of these keys (formatting and
other keys do not count), it restarts with the hand-over of
`sxh daemon restart` as soon as no turn is running: sessions stay open,
attached clients stay connected, and they show
`sxh-daemon settings changed (providers) · restarting to apply` (or
`… · restarts when no turn is running` while a turn runs). An edit that
does not load (invalid JSON, a wrong type) changes nothing: the daemon
keeps its configuration and clients show `sxh-daemon settings have an
error and didn't load · run sxh doctor`. A change is restarted for once:
a restart that failed is not retried for the same change (`sxh daemon
restart` retries it). `sxh config set … --restart` restarts at once
instead of waiting. `SXH_DAEMON_AUTO_RESTART=0` in the daemon's
environment turns these restarts off; then run `sxh daemon restart`
yourself.

`model` and `sandbox` are session keys: a session reads them from its
merged settings (project and local files included), so a change applies
without a restart. The daemon also takes them from these three sources
at its start, as what applies when no file of a session sets them: the
default provider that a `model` such as `work/fast` selects, and the
sandbox configuration that a session's settings are laid over.

## Checking a file

```sh
sxh config validate
```

lists every settings file sxh reads in this directory and every
problem, with the file, the key and what is wrong, as Claude Code's
`Invalid settings` lines (`- <file> › <key>: <message>`, then a
suggested fix where there is one). Its exit status is 1 when a file has
an error, and it needs no daemon, so it fits a CI job or a git hook;
`sxh config validate --project` checks one scope and
`sxh config validate <file>…` the files named. `sxh doctor` shows the
same list with the rest of the installation (binaries, daemon,
providers, API keys). `sxh config edit` opens a file in `$VISUAL` or
`$EDITOR` and checks it when the editor exits.

The rules are Claude Code's:

- A file that is not valid JSON, or that has a value of the wrong type
  or outside its choices, is **skipped whole**. If it loaded before in
  this daemon, its last good version stays in effect until you fix it.
- Two exceptions. A few keys are lenient (`effortLevel`,
  `maxEffortLevel`, `modelSettings`, `theme`, ...; marked in
  [config.md](config.md#keys)): an invalid value is treated as unset
  and the file loads. A managed file is never skipped for a wrong
  value: it is read value by value, and a switch that can only restrict
  takes its restrictive value.
- A malformed permission rule drops only that rule.
- A key sxh does not know is ignored without a message.
- A key that a file may not set is ignored with a note: `autoMode` in a
  project file, the managed-only keys outside the managed files,
  `providers` and `daemon` in a project file.

An interactive `sxh` that starts with such a problem opens Claude
Code's **Settings Error** dialog (a file was skipped: fix it with sxh,
exit and fix it by hand, or continue without it) or **Settings
Warning** (only rules were dropped). `sxh -p` says nothing and runs.

## A first user file

`sxh config init` writes one ([Quick start](#quick-start)). Written by
hand, `~/.sxh/settings.json` looks like this:

```json
{
  "model": "work/fast",
  "providers": {
    "work": {
      "type": "openai",
      "baseUrl": "https://llm.example.com/v1",
      "apiKeyEnv": "EXAMPLE_API_KEY",
      "models": [{ "id": "example-model-large", "aliases": ["fast"] }]
    }
  },
  "permissions": {
    "defaultMode": "acceptEdits",
    "allow": ["Bash(git status)", "Bash(git diff:*)"],
    "deny": ["Read(.env)", "Read(~/.ssh/**)"]
  },
  "env": { "EDITOR": "vim" }
}
```

The API key is not in the file: `apiKeyEnv` names the environment
variable that holds it.

## Keys

The keys are Claude Code's. The ones you will use most:

| Key | Type | Default | Example |
|---|---|---|---|
| `model` | string | the first provider's default model | `"work/fast"`, `"claude-opus-5-6"` |
| `effortLevel` | `low`, `medium`, `high`, `xhigh` (`max` only with `--effort` or `/effort`, and in `maxEffortLevel`) | the model's default | `"high"` |
| `permissions.allow` | list of rules | `[]` | `["Bash(npm test:*)"]` |
| `permissions.ask` | list of rules | `[]` | `["Bash(git push:*)"]` |
| `permissions.deny` | list of rules | `[]` | `["Read(.env)"]` |
| `permissions.defaultMode` | `default` (also `manual`), `acceptEdits`, `plan`, `auto`, `dontAsk`, `bypassPermissions` | `auto` for an interactive session when auto mode is available, else `default` | `"acceptEdits"` |
| `permissions.additionalDirectories` | list of directories | `[]` | `["~/notes", "../shared"]` |
| `env` | object of strings | `{}` | `{"GOFLAGS": "-mod=mod"}` |
| `hooks` | object: event → list | `{}` | [Hooks](#hooks) |
| `outputStyle` | string | `default` | `"Explanatory"` |
| `statusLine` | object | none | `{"type": "command", "command": "~/.sxh/statusline.sh"}` |
| `cleanupPeriodDays` | number | `30` | `90` |
| `apiKeyHelper` | string | none | `"/usr/local/bin/print-llm-key"` |
| `providers` | object of providers by name | detected from `ANTHROPIC_API_KEY` or `OPENAI_API_KEY` | [Providers](#providers) |
| `sandbox` | object | off | `{"enabled": true}` |
| `autoMode` | object: `environment`, `allow`, `soft_deny`, `hard_deny`, `classifyAllShell` | the built-in rules | written by `/auto-mode-setup`; user, `--settings` and managed files only |
| `daemon` | object | see the reference | `{"http": {"enabled": true}}` |

Every key, with its type and whether sxh acts on it, is in
[config.md](config.md), and `sxh config keys [pattern]` and
`sxh config describe <key>` print it. A complete user file with a
comment on every key is [settings.example.jsonc](settings.example.jsonc)
(`sxh config init` writes it as `~/.sxh/settings.example.jsonc`); its
plain JSON copy is [examples/settings.json](../examples/settings.json). `providers`, `sandbox` and `daemon` are in
[daemon-settings.md](daemon-settings.md).

### The `daemon` section

Everything about the daemon process that Claude Code, which has no
daemon, has no key for. Keys are camelCase. The sections:

| Key | Holds | Example |
|---|---|---|
| `daemon.dataDir` | where state is kept (default `~/.sxh`) | `"/var/lib/sxh"` |
| `daemon.http` | the HTTP and WebSocket transport (off by default) | `{"enabled": true, "listen": "127.0.0.1:7600"}` |
| `daemon.auth` | bearer tokens of the HTTP transport and their roles | [daemon-settings.md, auth](daemon-settings.md#auth) |
| `daemon.socket` | the Unix socket path | `{"path": "/run/user/1000/sxh.sock"}` |
| `daemon.log` | log level and format | `{"level": "debug"}` |
| `daemon.permissions` | the machine-level permission policy under every settings file, and `allowBypass` | `{"allowBypass": true}` |
| `daemon.workspace` | the trust gate | `{"requireTrust": true}` |
| `daemon.mcp` | limits of the MCP client | `{"startupTimeout": "30s", "callTimeout": "2m"}` |
| `daemon.network` | proxy, CA certificates, client certificate, retries | `{"proxy": "http://proxy.example.com:3128"}` |
| `daemon.web` | `WebFetch` and `WebSearch`: the search backend (Anthropic's server search, a provider's, `brave`, `tavily`, `searxng`, any JSON API as `http`, a helper `command`, an `mcp` tool), the budget and its hourly refill ([daemon-settings.md](daemon-settings.md#web)) | `{"search": {"backend": "searxng", "url": "https://searx.example"}}` |
| `daemon.remotes` | the remote sxh daemons of the Agent tool's `isolation: "remote"` | [Remote agents](#remote-agents) |
| `daemon.workers`, `daemon.actor`, `daemon.tools`, `daemon.processes`, `daemon.monitors`, `daemon.goals`, `daemon.schedules`, `daemon.memory`, `daemon.history`, `daemon.agents`, `daemon.worktree`, `daemon.extensions`, `daemon.instructions`, `daemon.artifacts`, `daemon.database`, `daemon.autoMode` | limits and switches of those areas (`daemon.autoMode`: the classifier's provider, model and timeout) | [daemon-settings.md](daemon-settings.md) |

A misspelt key under `daemon`, `providers` or `sandbox` stops the daemon
at start with the file, the key and the nearest known key:

```text
/home/you/.sxh/settings.json: daemon.http.lisen: unknown key (did you mean "listen"?)
```

Most `daemon` keys also have an `SXH_*` environment variable, which wins
over the files (listed in the reference).

### Remote agents

The Agent tool's `isolation: "remote"` (Claude Code: an agent in a cloud
session, always in the background) runs the agent on another sxh daemon,
in a worktree of a checkout of the same repository. The work goes there
and comes back through a git remote both machines reach. Setup:

1. On the remote machine: clone the repository (both clones must reach
   the same git remote, under the same name, `origin` by default), trust
   the folder (start `sxh` there once), and run a daemon with the HTTP
   transport on loopback and a token for the local daemon:

   ```json
   { "daemon": {
       "http": { "enabled": true, "listen": "127.0.0.1:7600" },
       "auth": { "tokens": { "<long random token>": "approver" } }
   } }
   ```

   With `auth.tokens` set, sxh on the remote machine itself needs a token
   too: export `SXH_AUTH_TOKEN` with an `admin` token of that map before
   starting `sxh` there (without it, it may only watch: `unauthorized`).
   Or leave `auth` out and give the local machine the token the daemon
   generates in `~/.sxh/http.token` (role `admin`).

   The remote daemon pushes the agent's branch: its user needs push
   access to the git remote.
2. On the local machine: open a tunnel (`ssh -N -L 7601:127.0.0.1:7600
   build-host`, or a TLS proxy and `wss://`), put the token in the
   environment the local daemon starts with (`SXH_BUILD_TOKEN`), and
   declare the remote:

   ```json
   { "daemon": { "remotes": { "registry": { "build": {
       "url": "ws://127.0.0.1:7601/ws",
       "tokenEnv": "SXH_BUILD_TOKEN",
       "workspace": "/home/me/src/project"
   } } } } }
   ```

Each remote agent pushes a branch `worktree-agent-<hex>` (the parent's
HEAD, plus its uncommitted files as one extra commit), runs there, and
when it ends the branch holds its work; the local daemon fetches it as
`origin/worktree-agent-<hex>` and the notice to the model names it.
Without a configured remote, `isolation: "remote"` is refused. All keys:
[daemon-settings.md, remotes](daemon-settings.md#remotes).

## The `env` block

```json
{ "env": { "GOFLAGS": "-mod=mod", "HTTPS_PROXY": "http://proxy.example.com:3128" } }
```

`env` sets environment variables for the commands a session runs, and
for the session's own network requests (proxy, CA bundle, timeouts,
the key variables your providers name). As in Claude Code, a value here
overrides the variable sxh was started with, and a project's value
overrides yours. Each variable is merged on its own, so a project adds
to your `env` and does not replace it. The `env` of `~/.sxh.json` is the
lowest of all, as Claude Code reads the one of `~/.claude.json`. A project may not set the variables that would move
sxh's own files or credentials (the list is in
[config.md](config.md)).

The variables are those of Claude Code where sxh has the function
(`API_TIMEOUT_MS`, `HTTPS_PROXY`, `NO_PROXY`, `NODE_EXTRA_CA_CERTS`,
`ANTHROPIC_MODEL`, `MCP_TIMEOUT`, ...), also accepted with the `SXH_`
prefix. Do not put secrets in a checked-in file: put them in
`settings.local.json`, in your user file, or better in your shell's
environment.

## Permission rules

```json
{
  "permissions": {
    "allow": ["Bash(npm run test:*)", "Edit(/docs/**)", "WebFetch(domain:example.com)"],
    "ask":   ["Bash(git push:*)"],
    "deny":  ["Read(.env)", "Read(~/.ssh/**)", "Bash(curl:*)"],
    "defaultMode": "acceptEdits",
    "additionalDirectories": ["../shared-lib"]
  }
}
```

- A rule is `Tool` or `Tool(specifier)`: `Bash(git diff:*)` (a command
  prefix), `Read(~/notes/**)` (a path pattern), `mcp__server__tool`.
- `deny` beats `ask`, which beats `allow`, whatever file each comes from.
- Rules of all files add up. A project cannot remove your `deny`.
- `defaultMode: "bypassPermissions"` is honoured from your user file and
  the managed file, not from a project.

Rule syntax in full: [config.md, Permission rules](config.md#permission-rules).
The interface writes these lists for you when you answer "don't ask
again" (`/permissions` shows and edits them).

## Hooks

```json
{
  "hooks": {
    "PostToolUse": [
      { "matcher": "Edit|Write",
        "hooks": [{ "type": "command", "command": "gofmt -l .", "timeout": 30 }] }
    ],
    "SessionStart": [
      { "hooks": [{ "type": "command", "command": "git status --short" }] }
    ]
  }
}
```

The shape and the events are Claude Code's
([extensions.md](extensions.md) lists the events and what each hook
receives and may answer). Hooks of every file run: a project adds
hooks to yours. Project hooks run only in a project you trusted.

## MCP servers

Add servers with the command, as in Claude Code:

```sh
sxh mcp add files -- npx -y @modelcontextprotocol/server-filesystem ~/notes
sxh mcp add --transport http --scope user issues https://mcp.example.com/mcp
sxh mcp add --scope project db -e DB_URL='${DB_URL}' -- db-mcp-server
sxh mcp list
sxh mcp remove files
```

| Scope | Stored in | Visible |
|---|---|---|
| `local` (default) | `~/.sxh.json`, under `projects["<project root>"].mcpServers` | to you, in this project |
| `user` | `~/.sxh.json`, top-level `mcpServers` | to you, in every project |
| `project` | `<project>/.mcp.json` | to everyone on the project, after each person approves it |
| `managed` | the `managedMcpServers` settings key | set by the administrator; read-only |
| `enterprise` | `managed-mcp.json` beside the managed settings (`/etc/sxh/managed-mcp.json`) | when present, the only servers, with the `managed` ones; read-only |
| `dynamic` | `--mcp-config` | that session only |

When two scopes define the same name, the higher one wins: user <
approved project < local < managed < `--mcp-config` (plugin servers are
the lowest). `allowedMcpServers` and `deniedMcpServers` in the settings
restrict which servers may run at all. `sxh mcp get <name>` shows where
a server comes from; `sxh mcp reset-project-choices` forgets your
approvals of `.mcp.json` servers.

An entry looks the same in all three:

```json
{
  "mcpServers": {
    "files":  { "type": "stdio", "command": "npx", "args": ["-y", "@modelcontextprotocol/server-filesystem", "/home/you/notes"], "env": {} },
    "issues": { "type": "http", "url": "https://mcp.example.com/mcp", "headers": { "Authorization": "Bearer ${ISSUES_TOKEN}" } }
  }
}
```

`${VAR}` is replaced from the environment, so tokens stay out of the
file. Settings keys decide which project servers load without asking
(`enableAllProjectMcpServers`, `enabledMcpjsonServers`,
`disabledMcpjsonServers`); `--mcp-config <file-or-json>` adds servers to
one session and `--strict-mcp-config` uses only those. Timeouts are
under `daemon.mcp`. More: [extensions.md](extensions.md).

## Interface preferences

`/config` and `/model` write where Claude Code writes, and you can edit
the same keys by hand:

| Where | Keys |
|---|---|
| `~/.sxh/settings.json` | Claude Code's: `theme`, `editorMode`, `verbose`, `statusLine`, `preferredNotifChannel`, `askUserQuestionTimeout`, `model`, `modelSettings.<model>.effortLevel`, ... |
| `~/.sxh.json` | the global ones: `copyOnSelect`, `copyFullResponse`, `autoConnectIde`, `respectGitignore`, `defaultToAgentsView`, ... |
| `<project>/.sxh/settings.local.json` | `outputStyle` |
| `sxhTui` in `~/.sxh/settings.json` | sxh's own: `motion`, `mouse`, `title`, `footerStatus`, `planSidebar`, `spinnerVerbs`, `screenReader`, `autostart`, `approvalNotify`, `approvalTitleBadge`, `focusView`, `highContrast`, `hyperlinks`, `synchronizedOutput` |

The agents view reads three of the global ones, as Claude Code does:
`defaultToAgentsView` (true: a plain `sxh` at a terminal, with no
argument, opens the agents view; `disableAgentView` still wins),
`leftArrowOpensAgents` (false: `←` on an empty prompt does not lead to the
agents view and the footer shows no `← …` hint; `/hub` and `sxh agents`
still open it) and `fleetViewGroupMode` (`state` or `directory`: the
view's grouping, written by its switch-views key).

```json
{ "theme": "dark", "editorMode": "vim", "sxhTui": { "motion": "off", "mouse": false } }
```

`/model` with Enter saves `model` (Default removes it); `s` applies the
pick to the current session only; `r` fetches the providers' model
lists again. The daemon socket is chosen by `--socket` or
`daemon.socket`, never by an interface preference.

## Push notifications

Claude Code's `PushNotification` tool and its "Push when actions
required" pushes, on channels you configure. Off until the
`pushNotifications` setting exists (user, flag or managed settings):

```json
{ "pushNotifications": {
    "ntfy":    { "url": "https://ntfy.sh", "topic": "my-sxh-7f3a", "tokenEnv": "NTFY_TOKEN" },
    "webhook": { "url": "https://hooks.example/sxh", "headerName": "Authorization", "headerEnv": "SXH_PUSH_AUTH" }
} }
```

- `ntfy`: POST to `<url>/<topic>` (plain-text body, `Title` and `Tags`
  headers); `tokenEnv` names the variable holding a bearer token.
- `webhook`: POST of a JSON message (`title`, `message`, `kind`,
  `session_id`, `session_name`, `workspace`, `sent_at`); the header
  `headerName` (default `Authorization`) gets the value of the variable
  `headerEnv` names. Secrets never go in the file.
- With `{}` (no channel) the tool only raises a desktop notification
  through the attached terminal (OSC 9/777, per `preferredNotifChannel`).

`/config` has Claude Code's two rows: "Push when Claude decides"
(`agentPushNotifEnabled`, the tool) and "Push when actions required"
(`inputNeededNotifEnabled`: a permission prompt or question left 1.5 s
without an answer). Nothing is pushed while you are at the terminal
(focus, or a key in the last 60 s;
`CLAUDE_CODE_DISABLE_NOTIFICATION_PRESENCE_CHECK=1` skips the check).
No traffic leaves the machine unless a channel is set.

## Artifacts

Claude Code's `Artifact` tool publishes pages to sxh's own store,
`<data_dir>/pages`, not to claude.ai. A page's link holds a random
UUID: it is private to whoever has the link. Two ways to serve them:

- the daemon's HTTP server (`daemon.http.enabled`), at
  `http://<listen>/artifact/<id>/`, loopback unless you configure
  otherwise. The protocol's token is not needed to open a page; the
  Host check still applies.
- a static host: `artifacts.publishDir` receives a copy of each page at
  `<publishDir>/<id>/`, linked as `<baseUrl>/<id>/` (or `file://` when
  `baseUrl` is unset).

```json
{ "artifacts": { "publishDir": "~/public_html/pages", "baseUrl": "https://me.example/pages" } }
```

`artifacts` is read from the user, `--settings` and managed files only.
(Up to v0.1.70 the daemon took a top-level `artifacts` key for the
`artifacts` section of the former config.json and did not start; fixed
in v0.1.71.)

The tool is offered when one of the two can serve a page. `/config`
"Artifacts" (`enableArtifact`), `disableArtifact: true` and
`CLAUDE_CODE_DISABLE_ARTIFACT=1` turn it off. Pages get Claude Code's
document skeleton and sandboxing CSP; a page keeps data with its
relative `_db/` endpoints and takes comments at `_comments`. Publishing
asks nothing (pages start private); a database write, edits written
back to the source file and saves outside the session's artifact folder
ask as writes do. With the tool come Claude Code's `artifact-design`
and `artifact-diagramming` skills, and ctrl+] opens the session's most
recent artifact, as in Claude Code (while the keyboard cursor is shown,
ctrl+] opens the link under it). Protocol: [protocol/cloudtools.md](protocol/cloudtools.md).

## DesignSync

Claude Code's `DesignSync` tool (used by a `/design-sync` skill) syncs
a component library with a design-system project. sxh keeps the
projects in a local folder instead of claude.ai/design: the same
methods, plans, reserved paths and limits, without a login. Off until
the `designSync` setting exists:

```json
{ "designSync": { "dir": "~/design-systems" } }
```

`dir` defaults to `<data_dir>/design`; point it at a shared or
git-tracked folder to share projects. `finalize_plan` and
`create_project` ask; writes and deletes within an approved plan do
not. Uploads read only from the plan's `localDir`, inside the session's
working directories. `/design-sync`, Claude Code's skill with its
converter scripts (Node.js), comes with the tool.

## Providers

Claude Code talks to one API. sxh talks to as many providers as you
name under `providers`, each with its own endpoint, credentials and
models. A provider is `anthropic` (the Messages API) or `openai` (any
OpenAI-compatible endpoint: OpenAI, LiteLLM and other gateways,
OpenRouter, vLLM, Ollama).

A provider's models come from either or both of:

- **the endpoint's own list**: `"discoverModels": true` asks
  `GET <baseUrl>/models` (Anthropic: `GET /v1/models`);
- **a whitelist**: `models`, the models you name, with aliases.

and `allowedModels` restricts both to the names or patterns it lists.

### No file at all

With `ANTHROPIC_API_KEY` or `OPENAI_API_KEY` set and no `providers`,
sxh uses that API (`ANTHROPIC_BASE_URL` / `OPENAI_BASE_URL` when set).
That is all a single-provider setup needs.

### One provider, models from the endpoint

```json
{
  "providers": {
    "gateway": {
      "type": "openai",
      "baseUrl": "https://llm.example.com/v1",
      "apiKeyEnv": "EXAMPLE_API_KEY",
      "discoverModels": true
    }
  }
}
```

Every model the endpoint lists can be picked. With no `model` anywhere,
the first one the endpoint lists is used; name the one you want:

```json
{ "model": "gateway/example-model-large" }
```

### A whitelist with aliases

```json
{
  "model": "work/fast",
  "providers": {
    "work": {
      "type": "openai",
      "baseUrl": "https://llm.example.com/v1",
      "apiKeyEnv": "EXAMPLE_API_KEY",
      "models": [
        { "id": "example-model-small", "aliases": ["fast"] },
        { "id": "example-model-large", "aliases": ["deep"], "contextWindow": 400000 },
        "example-model-preview"
      ]
    }
  }
}
```

Only these three models exist for `work`; any other name is refused. An
entry is an id, or an object with `id` and optional `aliases`,
`display`, `contextWindow`, `maxOutput`, `supportsEffort`,
`supportsThinking`, `pricing`. The first entry is the provider's default
unless the provider sets `"model"`.

### Both: the endpoint's list, completed and restricted

```json
{
  "providers": {
    "gateway": {
      "type": "openai",
      "baseUrl": "https://llm.example.com/v1",
      "apiKeyEnv": "EXAMPLE_API_KEY",
      "discoverModels": true,
      "allowedModels": ["example-model-*", "team/*"],
      "models": [
        { "id": "example-model-large", "aliases": ["deep"],
          "pricing": { "inputPerMtok": 2, "outputPerMtok": 8 } }
      ]
    }
  }
}
```

- The endpoint lists its models; your `models` entries add aliases,
  prices and limits to the ones you describe (and exist even when the
  endpoint is down).
- `allowedModels` keeps only the ids that match: here the embedding and
  image models of the gateway never show up. `*` matches any run of
  characters, `?` one character.

The endpoint's list is kept for `discoveryTtl` (10 minutes when not
set) and on disk, so sxh starts with the last list even when the
endpoint is slow; **r** in `/model` fetches it again.

### Several providers

```json
{
  "model": "claude/claude-opus-5-6",
  "providers": {
    "claude": {
      "type": "anthropic",
      "apiKeyEnv": "ANTHROPIC_API_KEY",
      "discoverModels": true
    },
    "gateway": {
      "type": "openai",
      "baseUrl": "https://llm.example.com/v1",
      "apiKeyEnv": "EXAMPLE_API_KEY",
      "discoverModels": true,
      "allowedModels": ["example-model-*"]
    },
    "local": {
      "type": "openai",
      "baseUrl": "http://localhost:11434/v1",
      "headers": { "Authorization": "Bearer unused" },
      "models": [{ "id": "example-local-model", "aliases": ["offline"] }],
      "timeout": "20m"
    }
  }
}
```

There is no limit on the number of providers. Names are yours (no
spaces, no `/`).

### Prompt caching over OpenAI-compatible providers

An `anthropic` provider caches as Claude Code does, with nothing to set.
Two cases on an `openai` provider need sxh to send more:

- **Claude through a gateway** (LiteLLM, OpenRouter) caches only what
  the request marks with `cache_control`. With `cacheControl` at its
  default `"auto"`, sxh sends Claude Code's breakpoints for every model
  whose id contains `claude` (`anthropic/claude-…`,
  `bedrock/…anthropic.claude…`, `vertex_ai/claude-…`). Other models get
  the plain request. Set `"cacheControl": true` on a model whose id hides
  a Claude model, and `false` to turn the marks off.
- **OpenAI** keeps a conversation on the same prompt cache when the
  request carries `prompt_cache_key`. sxh sends the session's id, shared
  by its subagents. With `promptCacheKey` at its default `"auto"`, the key
  goes to api.openai.com, Azure OpenAI, OpenRouter, xAI, Moonshot and
  Fireworks. `promptCacheRetention` (`"in_memory"` or `"24h"`) is sent
  with it.

```json
{
  "model": "litellm/anthropic/claude-sonnet-4-6",
  "providers": {
    "litellm": {
      "type": "openai",
      "baseUrl": "http://localhost:4000/v1",
      "apiKeyEnv": "LITELLM_API_KEY",
      "models": [
        "anthropic/claude-sonnet-4-6",
        { "id": "team-model", "cacheControl": true },
        { "id": "gemini-2.5-pro", "cacheControl": false }
      ]
    },
    "openrouter": {
      "type": "openai",
      "baseUrl": "https://openrouter.ai/api/v1",
      "apiKeyEnv": "OPENROUTER_API_KEY",
      "models": ["anthropic/claude-opus-5-6"]
    },
    "openai": {
      "type": "openai",
      "apiKeyEnv": "OPENAI_API_KEY",
      "models": ["gpt-6-luna"],
      "promptCacheRetention": "24h"
    }
  }
}
```

`team-model` is an alias the gateway maps to a Claude model. Without the
id saying so, it needs `"cacheControl": true`. The breakpoints follow
`DISABLE_PROMPT_CACHING`, `promptCacheTtl` and the other cache settings.
`/cost` counts the gateway's cache reads and writes. Unset cache prices
of such a Claude model are Anthropic's (a read 0.1, a write 1.25, a
one-hour write 2 times the input price). Details and sources:
[cc-parity/prompt-caching.md](cc-parity/prompt-caching.md#beyond-claude-code).

### Output limit

sxh sends every model call with an explicit output limit: the model's
default, as Claude Code does (its table for Claude models, else the
`max_output` the model catalog knows, else 32000). Set
`SXH_MAX_OUTPUT_TOKENS` (or Claude Code's `CLAUDE_CODE_MAX_OUTPUT_TOKENS`)
in the daemon's environment or a settings file's `env` to choose another
limit; it is capped at the model's maximum. On an OpenAI-compatible
provider, `maxTokensField` picks the request field:

```json
{
  "providers": {
    "openai": {"type": "openai", "apiKeyEnv": "OPENAI_API_KEY", "model": "gpt-5.1", "maxTokensField": "max_completion_tokens"}
  }
}
```

The default, `auto`, needs no setting: OpenAI's reasoning models on
api.openai.com and Azure get `max_completion_tokens`, other endpoints
`max_tokens`, and an endpoint that refuses the field gets the other one.
See [daemon-settings.md](daemon-settings.md#output-limit).

### Authentication

Never write a key in a settings file. A provider gets its credentials
in one of these ways:

| Key | Use |
|---|---|
| `apiKeyEnv` | the **name** of an environment variable that holds the key |
| `apiKeyHelper` | a command that prints the key: for keys that expire or live in a secret store. Run when the provider is first used, again after `apiKeyHelperTtl` (5 minutes when not set) and when the endpoint answers 401 |
| `headerEnv` | `{"Header-Name": "ENV_VAR"}` for endpoints that want the key in another header |
| `customHeadersEnv` | the name of a variable holding `Name: Value` lines (Claude Code's `ANTHROPIC_CUSTOM_HEADERS` format) |
| `sxh auth set <provider>` | not a setting: stores the key in the macOS Keychain, the Linux secret service or `~/.sxh/credentials.json` ([below](#storing-a-key-sxh-auth)) |

`apiKeyEnv`, `headerEnv` and `customHeadersEnv` are provider keys. They
go in a provider block under `providers`, in any file the daemon reads
providers from:

- your user file, `~/.sxh/settings.json`:

  ```json
  {
    "providers": {
      "gateway": {
        "type": "openai",
        "baseUrl": "https://llm.example.com/v1",
        "apiKeyEnv": "GATEWAY_API_KEY",
        "discoverModels": true
      }
    }
  }
  ```

- the daemon's flag settings, a file given to `sxh daemon start
  --settings <file>` (also `sxh-daemon --settings`, `sxh
  --daemon-settings` or `$SXH_DAEMON_SETTINGS`), for a daemon of its
  own:

  ```json
  {
    "providers": {
      "edge": {
        "type": "openai",
        "baseUrl": "https://edge.example.com/v1",
        "headerEnv": { "X-Api-Key": "EDGE_API_KEY" },
        "models": ["example-model-small"]
      }
    }
  }
  ```

- the managed settings, `/etc/sxh/managed-settings.json` (macOS:
  `/Library/Application Support/sxh/managed-settings.json`), for a
  machine whose administrator sets the providers:

  ```json
  {
    "providers": {
      "corp": {
        "type": "anthropic",
        "baseUrl": "https://llm-proxy.corp.example.com",
        "customHeadersEnv": "CORP_LLM_HEADERS"
      }
    }
  }
  ```

  where `CORP_LLM_HEADERS` holds lines such as
  `Authorization: Bearer …` and `X-Team: platform`.

A project's `.sxh/settings.json` cannot define providers.

Each of these names a **variable**, not a key. The variable must exist
in one of:

1. the session's settings `env` (see [The `env` block](#the-env-block));
2. sxh-daemon's environment (see [API keys and the daemon](#api-keys-and-the-daemon));

or, for a key (not a header), the key can instead be stored with
`sxh auth set <provider>`. A provider may name no variable at all and
rely on a stored key.

A helper in the same file:

```json
{
  "providers": {
    "vault": {
      "type": "openai",
      "baseUrl": "https://llm.example.com/v1",
      "apiKeyHelper": "/usr/local/bin/print-llm-key",
      "apiKeyHelperTtl": "15m",
      "discoverModels": true
    }
  }
}
```

The top-level `apiKeyHelper` of Claude Code is honoured too: it serves
the default provider when that provider names no helper of its own.

**Which key a request uses** (first found wins):

1. An authorization header (`Authorization`, or `x-api-key` for
   `anthropic`) from `headerEnv` or `customHeadersEnv` replaces the key
   header, whatever the other sources hold.
2. The `apiKeyEnv` variable in the session's settings `env`.
3. The `apiKeyEnv` variable of the shell that started or resumed the
   session ([API keys and the daemon](#api-keys-and-the-daemon)).
4. The `apiKeyEnv` variable in sxh-daemon's environment.
5. `apiKeyHelper`.
6. The key stored with `sxh auth set`.

This is Claude Code's order: `ANTHROPIC_API_KEY` wins over
`apiKeyHelper`, which wins over the key its `/login` stores, and the
settings `env` is copied over the environment Claude Code was started
with. A stored key is the fallback you set once; a variable you export
wins over it wherever it is set, as it does in Claude Code. A provider
with none of these fails its first request with the fix, and `/model`,
`sxh doctor` and the welcome screen say so beforehand.

**When the endpoint refuses a key** (401): a key from a helper or the
store is fetched again and the request retried once when it changed. A
key from a variable (2 to 4) is refused as Claude Code refuses it, but
first sxh asks the helper and the store again and retries once when one
of them gives another key. Otherwise the answer is Claude Code's
`Invalid API key · Fix external API key` (for an Anthropic endpoint's
`invalid x-api-key`; another endpoint's 401 reads `Fix external API key
· API Error: 401 …`).

**A header value that cannot be sent** (a line break or NUL inside a
key, a typographic quote pasted into it, a control character) fails
before the request leaves, with Claude Code's message: the advice, then
which header, where its value came from and what is wrong, never the
value. For example `Invalid API key · Fix external API key · Invalid
X-Api-Key header value from ANTHROPIC_API_KEY: it contains a line break
at character 41 (52 characters on 2 lines).`, `Invalid auth token · Fix
external auth token · Invalid Authorization header value from
ANTHROPIC_AUTH_TOKEN: …`, `Invalid ANTHROPIC_CUSTOM_HEADERS · Fix the
environment variable · Invalid value for distinct header 2 of 3 parsed
from ANTHROPIC_CUSTOM_HEADERS: …` (sxh names the provider's
`customHeadersEnv`), `Invalid request header from the environment · Fix
the environment variable · Invalid X-Team header value from GW_TEAM: …`.
Spaces, tabs and line breaks around a value are dropped first, as in
Claude Code. It is not retried.

**After a settings change** (any settings file, as Claude Code clears its
credential caches on every settings change), the next request runs
`apiKeyHelper` and `customHeadersHelper` again and reads the stored key
again, instead of waiting for their caches to expire.

### Storing a key: `sxh auth`

```sh
sxh auth set gateway          # asks for the key (shows * per character)
pass show llm/gateway | sxh auth set gateway    # or from standard input
sxh auth status               # where each provider's key comes from
sxh auth remove gateway
```

`sxh auth set` stores the key where Claude Code stores the key of its
`/login`:

| System | Where |
|---|---|
| macOS | the login Keychain, through `/usr/bin/security`: service `sxh-api-key-<provider>`, account your user name (with `-<8 hex digits>` after the service when `SXH_CONFIG_DIR` moves sxh's directory, as Claude Code adds a hash of `CLAUDE_CONFIG_DIR`) |
| Linux with a secret service (GNOME Keyring, KWallet, KeePassXC) and `secret-tool` | the secret service, attributes `service sxh-api-key-<provider>`, `account <user>`, label "sxh API key (<provider>)" |
| otherwise, or when the store above refuses | `~/.sxh/credentials.json`, mode `0600` in a `0700` directory, as Claude Code's `.credentials.json` |

`SXH_CREDENTIAL_STORE` (`keychain`, `secret-tool` or `file`), in the
environment of both `sxh` and sxh-daemon, picks the store. The key is
read from the store at each request, kept 10 seconds, so `sxh auth set`
and `sxh auth remove` need no restart. The key never appears on a
command line (it is written to `security -i` and `secret-tool store`
on their standard input) or in the log.

The daemon reads the store as your user. On macOS the Keychain may ask
once whether `security` may read the item when sxh-daemon first uses
it: choose **Always Allow**. A daemon started by launchd before you log
in cannot read a locked Keychain: until it is unlocked the daemon finds
only a key in `~/.sxh/credentials.json`, if any. On Linux the secret service must be unlocked (it
is after a desktop login); over SSH without one, sxh uses the file.

With no provider configured, `sxh auth set anthropic` (or `openai`)
stores a key the daemon then detects, as it detects `ANTHROPIC_API_KEY`:
a daemon running without a provider looks for one every 10 seconds (a
stored key, an `apiKeyHelper`, `ANTHROPIC_API_KEY` or
`ANTHROPIC_AUTH_TOKEN` in a settings file's `env`) and restarts itself
onto it once no turn is running (`Provider key found · sxh-daemon
restarting to apply`).

**Safeguards** (security review 2026-12-11):

- **Only from your own terminal.** `sxh auth set` and `sxh auth remove`
  refuse to run inside an sxh session (a command the model runs, or a
  shell that a session started: `SXH_SESSION_ID`, `SXHCODE` or
  `CLAUDECODE` is set). Run them in a terminal of your own.
- **Bound to the endpoint.** A stored key is sent only to the origin
  (scheme, host and port) of the provider's base URL when it was stored;
  `sxh auth set` prints it. Each request is checked where it actually
  goes: a session whose settings `env` points the provider elsewhere
  (`ANTHROPIC_BASE_URL`, the provider's `baseUrlEnv`), a move from
  `https` to `http`, another port, a base URL that cannot be parsed,
  and model discovery to another origin all go without the key and fail
  with an explanation; `sxh auth status` and `sxh doctor` warn. Run
  `sxh auth set <provider>` again if the new endpoint is right.
  `sxh auth set` refuses to store a key when the settings do not load
  or the provider's base URL cannot be parsed: there would be no
  endpoint to bind it to. A
  request that carries a key never follows a redirect to another
  origin. Keys stored before endpoints were recorded have none: they
  are sent wherever the provider points, and `sxh auth status` and
  `sxh doctor` warn until they are stored again. The bindings live in
  `~/.sxh/credentials-meta.json`: deleting that file unbinds every key
  (and changes the key ids).
- **Key ids reveal nothing.** The 8 hex digits `sxh auth status` shows
  are a hash of the key salted with a random value kept in
  `~/.sxh/credentials-meta.json` (mode `0600`), so they cannot be used
  to check a guess of the key.
- **Closed to the model.** The model's tools never read
  `credentials.json` or `credentials-meta.json`, the sandbox hides them,
  and commands that could read them or ask the Keychain or the secret
  service for sxh's items always ask
  ([permissions](permissions.md#stored-api-keys); the command check is
  best effort, the sandbox is the control).
- **Fixed programs.** sxh runs `/usr/bin/security` on macOS and
  `secret-tool` only from a system directory (`/usr/bin`, `/bin`,
  `/usr/local/bin`, `/run/current-system/sw/bin`), owned by root and
  writable by no one else, never through `PATH`.
- **Long keys.** On macOS a key of more than about 1,900 characters does
  not fit the command line `security -i` reads; it is kept in
  `~/.sxh/credentials.json` instead, with a warning. A key is read
  first from the store that took it.

### API keys and the daemon

Keys are used by `sxh-daemon`, the long-running process that serves
every session. Claude Code is one process per terminal and reads
`ANTHROPIC_API_KEY` from the shell that started it; sxh gives each
session the same: **a session uses the key variables of the shell that
started it** (owner decision OWN-100, 2026-12-21).

- **A new session takes your shell's keys.** When `sxh` (the terminal
  UI or `sxh -p`) starts or resumes a session, it sends sxh-daemon the
  provider key variables of its shell, and only those: each provider's
  `apiKeyEnv`, `headerEnv` values and `customHeadersEnv`,
  `ANTHROPIC_API_KEY` and `ANTHROPIC_AUTH_TOKEN` for an Anthropic
  provider, and the `SXH_` alias of each (`sxh daemon env` lists them).
  So after `export GATEWAY_API_KEY=...`, the next `sxh` from that shell
  uses the new key, with no restart; sessions started from other
  terminals keep theirs. Resuming a session (`sxh --resume`, `sxh -c`,
  `/resume`) gives it the keys of the shell that resumes it; a shell
  without the variable takes it away again.
- **For that session only.** The values go over the daemon's control
  socket (owner only) and stay in its memory: never on disk, in the
  session's database, an event or a log. They apply to that session's
  model requests and model discovery, and its subagents'. They never
  reach other sessions, the commands the model runs, hooks or MCP
  servers.
- **The shell's endpoint too.** As Claude Code reads
  `ANTHROPIC_BASE_URL` from the shell it starts in, `sxh` also sends the
  base-URL variable of each provider that reads one
  (`ANTHROPIC_BASE_URL` for an Anthropic provider without a configured
  `baseUrl`, and its `SXH_` alias). A value that is not an `http(s)` URL
  is ignored.
- **Bound to the endpoint.** A shell key is sent only to the origins the
  provider pointed to (with the shell's base URL) when the session took
  it. A settings `env` that later points the provider elsewhere gets
  the daemon's key or the stored key instead, as for a stored key. The
  other way round, when the shell points a provider at another endpoint
  than the daemon's, no credential the shell did not send goes there:
  sxh-daemon's own key and header variables are withheld from that
  session's requests to it, and a stored key is sent only to the
  endpoint it was stored for (one stored before endpoints were recorded
  is withheld too). `apiKeyHelper` still runs: it is your
  configuration, as in Claude Code.
- **Below the settings `env`, above the daemon's.** A key in the
  session's settings `env` wins over the shell's, as Claude Code copies
  its settings' `env` over its environment; the shell's wins over
  sxh-daemon's own environment, which is the fallback for sessions
  started from a shell without the variable (and for a client older
  than this feature).
- **Not from inside a session.** An `sxh` started inside an sxh session
  (a command the model runs, or a shell a session started:
  `SXH_SESSION_ID`, `SXHCODE` or `CLAUDECODE` is set) sends no keys,
  and sxh-daemon refuses keys from a client it cannot place outside its
  sessions (the same check as `sxh daemon restart` below): a session's
  environment may hold a project's key from its settings `env`. A
  detached `sxh -p` (no terminal, under `nohup`, `setsid` or a reaper)
  is refused too: it warns `this shell's API keys are not used for the
  session` and the session uses the daemon's keys.
  `--no-shell-env` sends neither the launch environment nor the keys.
- **Across a daemon restart** the keys are handed to the new daemon
  with its sockets (a pipe between the two, never a file), and each
  connected `sxh` sends its keys again when it reconnects. After a
  crash the new daemon has no values, only the names of the variables
  each session held (`sxh.sock.keys` next to the socket, names only):
  a request of such a session, a resumed turn for one, waits for its
  client to send the keys again, at most 10 seconds after the daemon
  started, and only then falls back to the daemon's keys.

**The daemon's own environment** is the fallback, fixed when it starts:
the environment of `sxh daemon start`, or of the first `sxh` that found
no daemon and started one. It changes only this way:

- **`sxh daemon restart` takes the keys of your shell.** It sends the
  new daemon the provider key variables of the shell that runs it, and
  only those: each provider's `apiKeyEnv`, `headerEnv` values and
  `customHeadersEnv`, the web-search key variable, `ANTHROPIC_API_KEY`
  and `OPENAI_API_KEY` when the provider is detected from them, and the
  `SXH_` alias of each (`SXH_ANTHROPIC_API_KEY`, ...). Everything else
  is kept from the old daemon. A variable your shell does not set keeps
  the old daemon's value: restarting from a shell without the key does
  not remove it. The values go over the daemon's control socket (owner
  only), never on a command line or into a file. You need it for the
  key of a provider detected from `ANTHROPIC_API_KEY` or
  `OPENAI_API_KEY` when no provider is configured, for sessions that
  run without a terminal of yours (schedules, a remote client), and
  for the web-search key.

  Inside an sxh session (a command the model runs, or a shell a
  session started) the restart takes no key: a session's environment
  may hold a project's key from its settings `env`, which must not
  reach every session. sxh-daemon takes keys only over its control
  socket, never over HTTP or WebSocket, and only from a client it can
  place outside its sessions when the client connects: it refuses one
  that descends from the daemon, carries a session's markers, has been
  detached (no controlling terminal, and its parent, or the shell that
  runs it, is pid 1 or a reaper such as `systemd`; a terminal under
  WSL's `/init`, a container's pid 1, `tini` or `docker exec` is
  fine), has exited, or that it cannot read. When it refuses, the restart goes ahead without the
  keys and says why.

  This is accident prevention, not a security boundary: code running as
  your user can start a process outside the daemon's tree (`setsid`,
  `systemd-run --user`, `tmux new -d`, `at`) and clear its environment.
  The [sandbox](daemon-settings.md#sandbox) is the boundary for what the model's
  commands can do.

  ```sh
  export GATEWAY_API_KEY=...
  sxh daemon restart
  # Provider key variables taken from this shell: GATEWAY_API_KEY
  ```

  Sessions stay open across the restart and a running turn resumes.
  A restart by `SIGHUP` (no shell) keeps the old environment.
- **A stored key** (`sxh auth set`) is read at each request: no restart.
- **A session's settings `env`** is read again for every request: no restart.

The terminal UI no longer asks "Use this terminal's API keys?" at start:
the session it starts uses this terminal's keys anyway.

**Checking.**

| Command | Tells |
|---|---|
| `sxh auth status` | each provider, where its key comes from (stored, environment variable, helper, headers) and whether it is present, with a short hash of the key in use; whether your shell's value is the daemon's (sessions started from your shell use your shell's) |
| `/status` | the key the current session uses: the variable's name (also when it came from the shell that started the session), `apiKeyHelper` or the stored key |
| `sxh daemon env` | the key variables the daemon has, by name, and whether each came with its start or a restart; never values |
| `sxh doctor` | the same per provider, with a warning and the command that fixes each problem |
| `/model` | a line under a provider whose models cannot be listed for lack of a key, or whose listing was refused (401/403) |

**Other ways to give the daemon a key:**

| Way | Survives restart | A new key without stopping | Note |
|---|---|---|---|
| `sxh auth set <provider>` | yes | yes: read within 10 seconds | the simplest; the Keychain or secret service when there is one |
| Export the variable in the shell you start `sxh` from | for the sessions started from it | yes: start `sxh` (or resume the session) from a shell with the new value | as Claude Code; the daemon's own copy changes only with `sxh daemon restart` |
| `apiKeyHelper` printing the key from a secret store (`pass`, `secret-tool lookup`, macOS `security find-generic-password -w`, a vault CLI) | yes | yes: re-run after `apiKeyHelperTtl` and on a 401 | for keys that rotate |
| `env` in `~/.sxh/settings.json` | yes | yes: read again for every request | the key is then in a file in plain text: keep it private (`chmod 600`) and out of any repository |
| A service manager (systemd `Environment=`/`EnvironmentFile=`, launchd `EnvironmentVariables`) | yes | no: restart the service | for a daemon started at login |

When a model answers with an authentication error, or `/model` lists no
models from a provider with `discoverModels`, run `sxh auth status`.

### The default provider and model

The top-level `model` names the default. It takes:

| Form | Means |
|---|---|
| `"provider/model"` | that provider, that model (id or alias) |
| `"provider/"` | that provider, its own default model |
| `"alias"` or `"model-id"` | the provider that lists that name (the first in file order when several do) |

Without `model`, the first provider in the file is the default, with its
own default model (`"model"` inside the provider, else the first of its
`models`, else the first the endpoint lists).

A project can set `model` in its `.sxh/settings.json` with the same
forms: it selects among the providers **you** defined; a project cannot
define providers.

### Picking a model

```sh
sxh --model gateway/example-model-large     # provider/model
sxh --model deep                            # an alias, whichever provider has it
sxh --model claude/                         # a provider's default
sxh -p --model offline "summarise README"   # the same in print mode
```

In the interface, `/model` lists the models grouped by provider, with
each provider's endpoint and the state of its list. **Enter** saves the
pick as your default (`model` in `~/.sxh/settings.json`), **s** uses it
for this session only, **r** fetches the lists again. `/model
gateway/example-model-large` and `/model deep` pick without the list.

Order of precedence for a session, as in Claude Code: `--model` or a
pick in `/model`, then `ANTHROPIC_MODEL`, then `model` from the settings
files (highest file first), then the daemon's default.

Restricting what can be picked: `allowedModels` per provider (above),
and Claude Code's `availableModels` for all sessions (a list of
references; usually set in the managed file).

## Coming from config.json

sxh up to 0.1.27 read `~/.config/sxh/config.json` (later
`~/.sxh/config.json`), `--config` and `$SXH_CONFIG`. sxh no longer reads
them and does not convert them: move the keys by hand, once. When a key
of the old file turns up in a settings file, sxh stops and names the new
key.

| config.json | Settings file |
|---|---|
| `--config <file>`, `$SXH_CONFIG` | `sxh-daemon --settings <file-or-json>`, `sxh --daemon-settings`, `$SXH_DAEMON_SETTINGS`; or put the keys in `~/.sxh/settings.json` |
| `providers.registry.<name>` | `providers.<name>` |
| `providers.default` + `providers.registry.<name>.model` | `model: "<name>/<model>"` |
| `base_url`, `api_key_env`, `header_env`, `custom_headers_env`, `discover_models`, `discovery_timeout`, `fallback_model`, `effort_map` (in a provider) | `baseUrl`, `apiKeyEnv`, `headerEnv`, `customHeadersEnv`, `discoverModels`, `discoveryTimeout`, `fallbackModel`, `effortMap` |
| `models[].context_window`, `max_output`, `supports_effort`, `supports_thinking`, `thinking_mode`, `pricing.input_per_mtok` ... | `contextWindow`, `maxOutput`, `supportsEffort`, `supportsThinking`, `thinkingMode`, `pricing.inputPerMtok` ... |
| `mcp.servers.<name>` | `mcpServers.<name>` in `~/.sxh.json` (`sxh mcp add --scope user ...`) |
| `mcp-local.json` `projects["<path>"].mcpServers` | `~/.sxh.json` `projects["<project root>"].mcpServers` (`sxh mcp add ...`, the default scope) |
| `auto_mode.allow`, `soft_deny`, `hard_deny`, `environment` | top-level `autoMode.allow`, `soft_deny`, `hard_deny`, `environment` (Claude Code's key; user, `--settings` or managed file; `/auto-mode-setup` writes it) |
| `auto_mode.provider`, `model`, `timeout` | `daemon.autoMode.provider`, `model`, `timeout` |
| `permissions.disable_auto_mode` | `permissions.disableAutoMode: "disable"` |
| `mcp.startup_timeout`, `mcp.call_timeout`, other `mcp.*` | `daemon.mcp.startupTimeout`, `daemon.mcp.callTimeout`, `daemon.mcp.*` |
| `hooks` | `hooks` (top level, same content) |
| `sandbox.*` | `sandbox.*` with Claude Code's names (`auto_allow` → `autoAllowBashIfSandboxed`, `fail_if_unavailable` → `failIfUnavailable`, `allow_unsandboxed_commands` → `allowUnsandboxedCommands`, `excluded_commands` → `excludedCommands`) |
| `permissions.default_mode` | `permissions.defaultMode` |
| `permissions.allow_bypass`, `default_effect`, `rules`, `interaction_timeout` | `daemon.permissions.allowBypass`, `defaultEffect`, `rules`, `interactionTimeout` |
| `data_dir`, `shutdown_timeout` | `daemon.dataDir`, `daemon.shutdownTimeout` |
| every other section (`http`, `auth`, `socket`, `database`, `log`, `workspace`, `network`, `web`, `workers`, `tools`, `agents`, `memory`, ...) | the same section under `daemon`, keys in camelCase (`require_trust` → `requireTrust`, `allowed_hosts` → `allowedHosts`) |
| `~/.sxh/tui.json` (`~/.config/sxh/tui.json`) | not read; `/config` writes the preferences to `~/.sxh/settings.json`, `~/.sxh.json` and `sxhTui` ([Interface preferences](#interface-preferences)); its `socket` is `--socket` or `daemon.socket` |

Before, `config.json`:

```json
{
  "http": { "enabled": true, "listen": "127.0.0.1:7600" },
  "permissions": { "allow_bypass": true },
  "workspace": { "require_trust": false },
  "providers": {
    "default": "gateway",
    "registry": {
      "gateway": {
        "type": "openai",
        "model": "example-model-large",
        "base_url": "https://llm.example.com/v1",
        "api_key_env": "EXAMPLE_API_KEY",
        "timeout": "10m",
        "models": [{ "id": "example-model-large", "aliases": ["deep"] }]
      },
      "edge": {
        "type": "openai",
        "model": "example-model-small",
        "base_url": "https://edge.example.com/v1",
        "header_env": { "Authorization": "EDGE_AUTHORIZATION" }
      }
    }
  },
  "mcp": {
    "startup_timeout": "45s",
    "servers": { "issues": { "type": "http", "url": "https://mcp.example.com/mcp" } }
  }
}
```

After, `~/.sxh/settings.json`:

```json
{
  "model": "gateway/example-model-large",
  "providers": {
    "gateway": {
      "type": "openai",
      "baseUrl": "https://llm.example.com/v1",
      "apiKeyEnv": "EXAMPLE_API_KEY",
      "timeout": "10m",
      "models": [{ "id": "example-model-large", "aliases": ["deep"] }]
    },
    "edge": {
      "type": "openai",
      "baseUrl": "https://edge.example.com/v1",
      "headerEnv": { "Authorization": "EDGE_AUTHORIZATION" },
      "models": ["example-model-small"]
    }
  },
  "daemon": {
    "http": { "enabled": true, "listen": "127.0.0.1:7600" },
    "permissions": { "allowBypass": true },
    "workspace": { "requireTrust": false },
    "mcp": { "startupTimeout": "45s" }
  }
}
```

and the MCP server, once:

```sh
sxh mcp add --transport http --scope user issues https://mcp.example.com/mcp
```

Then `sxh daemon restart`, `sxh doctor`, and delete the old file.
