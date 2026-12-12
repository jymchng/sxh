# Study: making sxh configuration easier to manage

Owner request (2026-12-12): study how sxh can make configuration
management easier, for example with `sxh config set …`, good guides in
`docs/`, or `sxh config init` writing a detailed example of
`~/.sxh/settings.json`. This page records what is hard today, what sxh
already has, the options, and the decision (plan.md D22).

## 1. What a user faces today

sxh is configured as Claude Code is: strict JSON settings files merged
in a fixed order (managed > `--settings` > local > project > user, plus
`~/.sxh.json` and the daemon's own flag settings). About 350 keys are
known (`internal/settings/schema_table.go`, `keys_client.go`). The
references are good (`docs/config.md`, `docs/daemon-settings.md`,
`docs/configuration.md`, `docs/settings.example.jsonc`), but using them
is all by hand:

| Friction | Today |
|---|---|
| **First file.** A new user has no settings file and no example on disk. | `install.sh` installs the two binaries only. `examples/settings.json` and `docs/settings.example.jsonc` live in the repository. The docs say "copy `examples/settings.json`", but that file configures every key, with placeholder providers (`localhost:4000`, `qwen3-coder`), so a copy does not work as it stands. |
| **Finding the file.** Seven sources; `$SXH_CONFIG_DIR`, `SXH_SETTINGS_USER_FILE` and a different managed path on macOS move them. | Read from `docs/config.md`, or `sxh doctor` lists the files it read. |
| **Changing one key.** | Edit strict JSON by hand (no comments, no trailing comma), or open a session and use `/config`, which covers the interface keys only. The protocol's `settings.update` (set, unset, add, remove; validated, atomic, keeps unknown keys and the key order) has no command-line client. |
| **Lists.** Adding one permission rule means editing an array without breaking the JSON. | No `add`/`remove` from the shell. |
| **Knowing a key.** Its type, choices, default and whether sxh acts on it. | Search `docs/config.md`. The registry already holds the type, the choices, the description, the status and the source restrictions of every key, but nothing prints them. |
| **Checking an edit.** | `sxh doctor` (it replaced the former `sxh config validate`); a broken file is skipped whole, and a session that starts with one opens the Settings Error dialog. |
| **Daemon keys.** `providers`, `daemon`, `apiKeyHelper` and `customHeadersHelper` are read when sxh-daemon starts. | Only the docs say that `sxh daemon restart` is needed; nothing reminds the user after a change. |
| **Where a value comes from.** Once the files merge, which one set `model`? | Available over the protocol (`settings.get` gives each value with its scope and file), not from the shell. |

## 2. What sxh already has to build on

- `internal/settings.Store.Update(workspace, scope, key, op, value)`:
  set, unset, add and remove, with key addresses such as `env.NAME`,
  `permissions.allow` and `modelSettings.<model>.effortLevel`. It
  validates values with the same schema the loader uses, refuses
  source-restricted keys (`autoMode` in a project file, managed-only
  keys) and refused `env` names, refuses to overwrite a file it cannot
  parse, writes atomically with the key order kept, and adds a new
  `settings.local.json` to `.gitignore`.
- `Store.SnapshotFor`: the merged settings, each value with its scope
  and file, plus every file's diagnostics, all without the daemon.
- `settings.LookupKey`, `Keys()`: name, type text, choices,
  description, status (`applied` or `stored`) and origin (`claude-code`
  or `sxh`) of every key.
- The daemon watches the settings files: session keys written by
  another process apply at once, and daemon keys at the next start.
- `sxh auth` stores provider keys outside the settings files.

The engine therefore exists. What is missing is a command-line front end,
a way to get the first file onto disk, and a guide that starts with it.

## 3. Prior art

- **Claude Code** had `claude config get|set|add|remove|list` with
  `-g/--global`. It removed them, and 2.1.337 reads the word `config` as
  a prompt. sxh copied that removal (CONF-40..56, the `removedWords`
  notice in `cmd/sxh/root.go`).
- **git config**: `--global`/`--local`, `--show-origin`, `--edit`, and
  values taken as typed.
- **npm config**: `set`, `get`, `delete`, `list`, `edit`; the user file
  by default.
- **gh config**: `get`, `set`, `list`, `clear-cache`.

Every one of these tools lets a user change one key from the shell, and
most open the file in `$EDITOR`. None asks the user to copy a file out of
the source repository.

## 4. Options

1. **Docs only.** Better guides, and `install.sh` also installs the
   example. This does not help with changing one key, and `install.sh`
   is not the only way to install sxh (packages, `go install`).
2. **`/config` in the TUI for every key.** That breaks parity with Claude
   Code's `/config` panel, and it needs a terminal session for what is
   a one-line change.
3. **An sxh-only `sxh config` command** over `internal/settings`, which
   writes the files directly and needs no daemon, plus `sxh config init`
   with the example embedded in the binary, plus guides. The cost: the
   word `config` stops being a prompt (`sxh config list` at a terminal
   starts a session in Claude Code 2.1.339 today). This difference has
   to be recorded.

**Recommendation and decision: option 3** (the owner asked for this
command; recorded as plan.md D22, an sxh addition like `sxh profile`).

## 5. Design of `sxh config` (sxh only)

The command needs no running sxh-daemon, so it also works when a broken
setting keeps the daemon from starting. The daemon's file watcher picks
up the changes. It runs in the **`sxh-daemon` binary** (`sxh-daemon
config …`, package `internal/settings/configcli`), which the `sxh`
client execs, as it does for `sxh plugin` and `sxh mcp`: the settings
package is a daemon package, and the client links none (ARCH-01,
`pkg/client/boundary_test.go`). The first draft of this study had it
in the `sxh` process; the code decided otherwise (section 9).

### Scope selection

`--scope user|project|local` (or the shortcuts `--user`, `--project`,
`--local`; `-g`/`--global` is accepted for `--user`, as in Claude Code's
former `claude config -g`). For writes the default is **user**, so a
command never touches a checked-in file unless asked. `managed` can be
read but is never written (`ErrReadOnly`: "managed settings are set by
the machine's administrator"). `project` and `local` use the current
directory's workspace (`--cwd <dir>` overrides it).

### Verbs

| Command | Does |
|---|---|
| `sxh config` / `sxh config --help` | usage, with examples |
| `sxh config path [--scope S] [--all]` | the file of a scope (user by default); `--all` lists every source with its path and whether it exists and is valid (trust is the daemon's to know: section 9) |
| `sxh config init [--scope S] [--force] [--minimal] [--provider …]` | writes a starter file (section 6) |
| `sxh config get <key> [--scope S] [--json] [--show-origin]` | the effective value (merged, as a session of this directory sees it), or one file's value with `--scope`; `--show-origin` adds the scope and file. Exit status 1 when the key is unset. |
| `sxh config set <key> <value> [--scope S] [--json\|--string]` | writes one key through `Store.Update(OpSet)` (value parsing below) |
| `sxh config unset <key> [--scope S]` | `OpUnset` (alias `rm`) |
| `sxh config add <key> <value>… [--scope S]` | adds entries to a list of strings (`permissions.allow`, `availableModels`, …), each once |
| `sxh config remove <key> <value>… [--scope S]` | removes entries from such a list |
| `sxh config list [--scope S] [--json] [--show-origin]` | the effective settings (or one file's), as `key = value` lines sorted by key; `--json` prints the merged object |
| `sxh config keys [pattern] [--json]` | the known keys matching a glob or prefix: name, type, choices, whether sxh acts on it, where it may be set, the first line of its description |
| `sxh config describe <key>` | everything the registry knows about one key, and the doc page that covers it |
| `sxh config edit [--scope S]` | opens the file in `$VISUAL`/`$EDITOR` (created from the starter content when it does not exist), checks it after the editor exits, and when it is broken, prints the diagnostics and offers to reopen it (`Fix it now? [Y/n]`) |
| `sxh config validate [--scope S\|<file>…]` | the diagnostics of the files, as `sxh doctor` prints them (`- <file> › <key>: <message>`); exit status 1 on any error. It works offline, for CI and hooks. |

### Values

`set` reads its value as the key's type expects, so plain words work:

1. `--json` forces JSON, and `--string` forces a string.
2. Otherwise, when the argument parses as JSON and that value is valid
   for the key, it is used (`true`, `90`, `["a","b"]`,
   `{"enabled":true}`).
3. Otherwise, when the key accepts a string, the argument is that string
   (`sxh config set model gpt-6-luna`,
   `sxh config set permissions.defaultMode acceptEdits`).
4. Otherwise the key's error is printed, with its type and choices
   (`effortLevel: expected one of low, medium, high, xhigh, max`).

### After a write

- One line says what changed and where:
  `Set model = "gpt-6-luna" in ~/.sxh/settings.json (user)`. Nothing is
  written when the value is unchanged ("already set").
- **Daemon keys** (`providers`, `daemon`, `apiKeyHelper`,
  `customHeadersHelper`, `proxyAuthHelper`; not `model`, which sessions
  read while sxh runs: section 9): when a daemon is running, the command
  says "sxh-daemon reads <key> when it starts: run `sxh daemon restart`
  to apply it", or restarts it with `--restart`.
- **Shadowed values**: when a higher scope still sets the key, a note
  says so ("local settings (.sxh/settings.local.json) set model too and
  win").
- **Secrets**: a value under `env.*` whose name looks like a secret
  (`*_API_KEY`, `*_TOKEN`, `*SECRET*`, `*PASSWORD*`) is written, with a
  warning that settings files are plain text and a pointer to `sxh auth
  set` and `apiKeyEnv`. A project-scope secret is refused, because that
  file is checked in.
- **Source restrictions** are the loader's: `autoMode` and
  `providers`/`daemon` are refused in project and local files, and
  managed-only keys outside the managed files, with the loader's message.

## 6. `sxh config init`

Writes a working, commented starting point without copying anything
from the repository:

- **`~/.sxh/settings.json`** (or the project/local file with `--scope`):
  strict JSON that works as it stands, with only values that are safe to
  have:
  - `$schema`, for editor completion;
  - `providers`: the provider the environment shows
    (`ANTHROPIC_API_KEY` → `anthropic`; `OPENAI_API_KEY`, with
    `OPENAI_BASE_URL` when it is set → `openai`; `--provider`,
    `--provider-url`, `--api-key-env`, `--provider-type` and `--model`
    choose one), named by `apiKeyEnv`, never the key itself. Without either, there is no `providers` block,
    and init prints how to add one (`sxh config set providers.<name>…`,
    or `sxh auth set`);
  - `model` at the top level, when `--model` gave one. The provider
    entry itself always names a model or sets `discoverModels` (the
    loader refuses an entry with neither: section 9);
  - `permissions` with empty `allow`, `ask`, `additionalDirectories` and
    a `deny` list that protects secrets (`Read(./.env)`,
    `Read(./.env.*)`, `Read(~/.ssh/**)`). These only deny reading
    secrets; nothing is allowed that was not before;
  - `env: {}` and `hooks: {}`, the two blocks people add to first.

  No key is pinned to its current default (`permissions.defaultMode`,
  `cleanupPeriodDays`, …), so later defaults still apply. `--minimal`
  writes `$schema` and the provider only.
- **`~/.sxh/settings.example.jsonc`**: the annotated reference
  (`docs/settings.example.jsonc`, embedded in the binary), with every key
  and a comment on each. sxh never reads it. init rewrites it each run,
  so it tracks the installed version. It is written beside the user
  file only (a project directory is checked in: section 9).
- An existing settings file is never overwritten without `--force`.
  `--force` first keeps the old file as `settings.json.bak` (or
  `.bak.N`). With the file present and no `--force`, init still
  refreshes the example and says the settings file was left alone.
- The written file is checked with the loader and its path printed,
  followed by the next steps: `sxh config set model …`,
  `sxh config edit`, `sxh doctor`, and `sxh daemon restart` when a
  daemon runs.
- When a session starts with no provider configured, the message names
  `sxh config init` next to `sxh auth set`.

## 7. Guides

- `docs/configuration.md` starts with a **Quick start** built on `sxh
  config init`, `set`, `add`, `get --show-origin`, `edit` and
  `validate`, and a recipe section: pick a model, add an
  OpenAI-compatible endpoint, allow a command, deny a path, set an
  environment variable, share project settings with the team, keep
  personal overrides in `settings.local.json`.
- `docs/cli.md`: a `sxh config` section. `config` leaves "Words Claude
  Code removed".
- `docs/getting-started.md`: `sxh config init` is the first step after
  installing.
- `docs/differences-from-cc.md`, `docs/cc-parity/cli-flags.md` and
  `docs/cc-parity/configuration.md`: `sxh config` is an sxh addition
  (owner request, 2026-12-12). Claude Code 2.1.339 reads the word as a
  prompt.
- README: one line under configuration.

## 8. Requirements (traceability)

| ID | Requirement |
|---|---|
| CFG-18 | `sxh config path`, `get`, `list` (with `--show-origin`, `--json`, `--scope`) read the settings with the loader's merge, without sxh-daemon |
| CFG-19 | `sxh config set`, `unset`, `add`, `remove` write one key through `settings.Store.Update`: validated, atomic, key order and unknown keys kept; values read by the key's type; daemon-key restart note, shadowing note, secret warning |
| CFG-20 | `sxh config init` writes a working starter file and the annotated `settings.example.jsonc` from the binary; never overwrites without `--force` (backup kept) |
| CFG-21 | `sxh config keys` and `describe` print the registry's type, choices, status, sources and description |
| CFG-22 | `sxh config edit` opens the file in the editor and checks it afterwards; `sxh config validate` prints the diagnostics, exit status 1 on errors |
| CFG-23 | `config` is a command (no longer a prompt word); docs: configuration quick start and recipes, cli.md, getting-started, differences-from-cc |

## 9. Implementation notes (CONFIG-CLI, 2026-12-12)

What the implementation found against the code, and what was decided.
Where the code proved a sentence of sections 5 to 8 wrong, that
sentence was corrected above and the reason is here.

**Where the command runs.** `internal/settings` imports
`internal/permissions`, a daemon package, and
`pkg/client/boundary_test.go` (ARCH-01) forbids `cmd/sxh`,
`internal/cli` and `internal/tui` to link one. So the command lives in
`internal/settings/configcli` and runs in the `sxh-daemon` binary
(`sxh-daemon config …`, wired in `cmd/sxh-daemon/main.go`), as `sxh
plugin` (`internal/plugins/plugincli`), `sxh mcp`, `sxh doctor`'s
settings check and the updater settings already do.
`internal/cli/config.go` is the client side: a raw command that hands
every argument, `--help` included, to that binary with the terminal
attached, and returns its exit status. Consequences: `sxh config` needs
the `sxh-daemon` binary next to `sxh` (every install has both), no
daemon process; the help pages are generated in `configcli` (the usage
line still reads `sxh config …`); `--restart` runs `sxh daemon restart`
with the `sxh` that started the command (`SXH_CONFIG_SXH_BINARY`).

**Addresses below `providers`, `daemon`, `sandbox`, `hooks`.**
`Store.Update` knew `model`, `permissions.allow`, `env.NAME` and
`modelSettings.<model>.effortLevel`, and refused
`providers.<name>.baseUrl`: these four keys are objects the schema keeps
whole without naming their members. `resolveAddr` now takes the rest of
such an address as a path of object members, and `freeValue` validates
the whole object as the file would hold it after the write (for
`providers` and `daemon` that is the daemon's own loader, through
`daemonKeyCheck`). Objects with named members (`permissions`) still
take only those. A name that holds a dot cannot be addressed this way.
The protocol's `settings.update` gains the same addresses
(`docs/protocol/settings.md`).

**A new provider is created in one step.** The loader refuses a
provider without a type, and one without a model (`model`, `models` or
`discoverModels`). So `sxh config set providers.work.baseUrl …` on a
provider that does not exist yet is refused, with a line that shows the
one-step form (`sxh config set providers.work '{…}'`). Members of an
existing provider are set one at a time.

**The restart note: not `model`, not `sandbox`.** Section 5 listed
`model` among the daemon keys, and `docs/configuration.md` said the
daemon reads `providers`, the default `model`, `sandbox` and `daemon`
at its start. The code: a session reads `model` and `sandbox` from its
merged settings while the daemon runs
(`internal/application/settings.go` `settingsDefault`,
`internal/application/sandbox.go` `sandboxFromSettings`); the daemon
also takes both at its start as the base under a session's settings.
What it reads only at its start is `providers`, `daemon`,
`apiKeyHelper`, `customHeadersHelper` and `proxyAuthHelper`
(`internal/config/settingsfile.go` `applyDocument`). The note follows
the code (`settings.ReadAtDaemonStart`), and "What the daemon reads" in
`docs/configuration.md` says the same now.

**Trust.** Trust decisions are in the daemon's database, which the
command does not open. `get`, `list` and `path --all` read the project
and local files of the directory as `sxh doctor` does, without a trust
decision: the user typed the command in that directory, and nothing of
the files runs. So `path --all` has no "skipped (untrusted workspace)"
state, and the guide says that a session loads those two files once the
folder is trusted.

**Value reading.** `set` tries the argument as JSON when it parses,
then as a string, and takes the first reading the key's validation
accepts; `--json` and `--string` force one. When both are refused, the
message is the string reading's, unless that one only says that the key
takes no string, or the argument is an object or a list; then it is the
JSON reading's. A line with the key's type and choices follows.
A value that starts with a dash goes after `--`.

**init.**
- The provider entry always names a model or sets `discoverModels`: the
  options' `--model`; else `discoverModels: true` for an endpoint with a
  base URL; else the model the daemon's own detection uses for the
  official endpoint (`config.DefaultAnthropicModel`,
  `config.DefaultOpenAIModel`). The top-level `model` is written only
  with `--model`, so nothing else is pinned.
- `OPENAI_API_KEY` alone selects `openai`, as the daemon's detection
  does; `OPENAI_BASE_URL` adds the endpoint.
- `--provider <name>` names the entry (default: its type, the names
  `sxh auth set anthropic|openai` use). `--provider-url` must be an
  http(s) URL and `--api-key-env` a variable name: a pasted key is
  refused.
- `settings.example.jsonc` is written beside the **user** file only. A
  project's `.sxh` directory is checked in, and the example describes a
  user file.
- The three deny rules load without a remark
  (`TestInit` parses the written file with `settings.Parse`).
- `sxh config edit` on a file that does not exist starts from the same
  content.

**validate.** The exit status is 1 for a dropped permission rule too
(Claude Code's list holds both), not for sxh's notes (a key a file may
not set, a lenient key treated as unset). A file named on the command
line is checked with the rules of `--scope`, else of the scope its name
shows.

**Secrets.** Names ending in `API_KEY`, `APIKEY` or `TOKEN`, or holding
`SECRET`, `PASSWORD` or `PASSWD`.

**Messages when no provider is configured.** `sxh config init` is named
in the first-run notice of the TUI (two lines reworded, so the notice
keeps its height on an 80x24 screen), in `sxh auth status`, and in the
daemon's `UnconfiguredMessage`.

**The example file.** `docs/settings.example.jsonc` stays the canonical
text; `internal/settings/example/settings.example.jsonc` is its copy
for `go:embed` (which cannot reach outside its package), and
`TestEmbeddedCopyIsTheCanonicalFile` fails when they differ. Its header
now says that sxh never reads the file.
