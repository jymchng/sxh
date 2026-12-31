# Differences from Claude Code

sxh follows Claude Code 2.1.346, the parity target since 2026-12-12 (most parts were checked on 2.1.341, some on 2.1.339 or 2.1.337), in its command line, its configuration
files and its interface. This page lists the places where sxh departs
from it **on purpose**. Anything not listed here that behaves
differently is a defect: report it.

The study behind the alignment is
[cc-parity/configuration.md](cc-parity/configuration.md) (what Claude
Code does, and the sxh counterpart of every flag and setting).

## 1. Providers and models (owner decision)

Claude Code talks to one API, chosen by environment variables
(`ANTHROPIC_BASE_URL`, `CLAUDE_CODE_USE_BEDROCK`, ...). sxh manages
**any number of providers, each with several models**, in the settings
key `providers`, which Claude Code does not have.

| | Claude Code | sxh |
|---|---|---|
| Where | environment variables | `providers.<name>` in a settings file ([guide](configuration.md#providers), [reference](daemon-settings.md#providers)) |
| How many | one endpoint per process | any number, by name |
| Models of a provider | a built-in list, plus `ANTHROPIC_CUSTOM_MODEL_OPTION` | the endpoint's `GET /v1/models` (`discoverModels`), a list you write (`models`, with aliases), or both; `allowedModels` restricts them |
| Listing | fixed | kept in memory for `discoveryTtl`, kept on disk, fetched again on request (`/model`, `model.list {refresh: true}`) |
| Naming a model | alias or id (`opus`, `claude-opus-5-5`) | the same, and `provider/model`, `provider/`; an alias or id is looked up across providers |
| Default | built in | top-level `model` (a reference), else the first provider of the file |
| Credentials | `ANTHROPIC_API_KEY`, `apiKeyHelper`, the key `/login` stores in the Keychain (or `~/.claude/.credentials.json`) | per provider: `apiKeyEnv` (a variable's name), `apiKeyHelper` (a command, as Claude Code's setting), `headerEnv`/`customHeadersEnv`, and a key stored by `sxh auth set <provider>` in the Keychain, the Linux secret service or `~/.sxh/credentials.json`; never a key in a settings file. Claude Code's order: the variable, then the helper, then the stored key. Claude Code's top-level `apiKeyHelper` serves the default provider |
| Whose environment | the `claude` process's | sxh-daemon's, fixed at its start: `sxh daemon restart` carries the provider key variables of the calling shell, and `sxh` offers that restart when its terminal's key differs (compared by salted hash); a stored key needs no restart ([guide](configuration.md#api-keys-and-the-daemon)) |
| `/model` | one list | the same picker, rows grouped by provider, with each provider's endpoint and listing state |

What stays Claude Code's: `model` as the settings key, `--model`,
`/model`, `ANTHROPIC_MODEL`, the precedence between them,
`availableModels`, `fallbackModel`, `modelSettings`, the aliases a
provider defines for its own models. Claude Code's own aliases
(`sonnet`, `opus`, `haiku`, `fable`, `best`, the `[1m]` forms,
`opusplan`, `default`) resolve on an anthropic provider as Claude Code
2.1.351 resolves them, with `ANTHROPIC_DEFAULT_<FAMILY>_MODEL`, and
`/model` shows Claude Code's family rows there (owner decision
2026-12-18, [protocol/models.md](protocol/models.md#claude-codes-model-aliases));
other providers keep their own model names.

A setup with only `ANTHROPIC_API_KEY` or `OPENAI_API_KEY` in the
environment and no `providers` key works as one provider, as before.

`/model` shows a model's price label whenever sxh knows its price list,
also on a third-party provider, where Claude Code shows none (an
addition of sxh's own, under the rule of 2026-12-09:
`internal/tui/dialogs/modelpick/modelpick.go` priceText).

The Agent tool's `model` is Claude Code's enum (`sonnet`, `opus`,
`haiku`, `fable`) with its precedence (the call, the agent definition,
the default subagent model, the parent). sxh maps the alias onto the
session's provider: a model of the provider that declares the alias in
`models[].aliases`; on an `anthropic` provider, else
`ANTHROPIC_DEFAULT_<ALIAS>_MODEL` or Claude Code's own table; on another
provider without that alias, the parent's model
([protocol/agents.md §2](protocol/agents.md#2-tool-agent)).
`CLAUDE_CODE_SUBAGENT_NO_SMALL_MODELS` (keep subagents off sonnet and
haiku models) works on every provider; Claude Code honours it only when
a host such as Claude Desktop manages the provider (owner decision
2026-12-08).

## 2. The daemon

Claude Code is one process per session. sxh has a daemon
(`sxh-daemon`) that owns sessions, and clients that attach to it. What
follows from that:

| | Claude Code | sxh |
|---|---|---|
| Settings of the process | none | the `daemon` section of a settings file (socket, HTTP transport, tokens, limits, network, storage): [daemon-settings.md](daemon-settings.md). Keys are camelCase like every settings key |
| Which files may set them | | only the user file, the managed files and the daemon's own flag settings (`sxh-daemon --settings`, `sxh --daemon-settings`, `$SXH_DAEMON_SETTINGS`); never a project's files, because one daemon serves every project |
| When they are read | at process start | at daemon start (`sxh daemon restart` applies a change); session settings are re-read while the daemon runs, as before |
| Unknown key | tolerated | under `daemon`, `providers` and `sandbox`: an error at daemon start that names the file, the key and the nearest known key, because a misspelt key here would silently leave a transport or a limit at its default. Elsewhere unknown keys are tolerated, as in Claude Code |
| Commands | | `sxh daemon`, `session`, `turn`, `events`, `worker`, `permission`, `message`, `peers`, `memory`, `instructions` exist beside Claude Code's commands; flags `--socket`, `--daemon-settings`, `--no-autostart`, `--workspace`, `--role` |
| Environment | `CLAUDE_*`, `ANTHROPIC_*` | the same names where sxh has the function, also under `SXH_`; `SXH_*` variables for the `daemon` keys |
| State the tools may not write | `~/.claude/.credentials.json` only, in every mode; the rest of `~/.claude` is a protected path (asks, `bypassPermissions` writes it) | the same for the sign-in tokens, the stored API keys and their equivalents (`file-history`, `sessions`, `~/.sxh.json` ask like Claude Code's, owner decision 2026-12-15); refused in every mode beyond that: the daemon's socket and runtime directory, its pid files, `daemon.log`, `http.token`, the database, the shell snapshots, `session-env` and `procs`. These are the daemon's own and have no Claude Code counterpart: whoever replaces the socket or the pid impersonates or kills the daemon, and the snapshot and `session-env` are sourced before every command ([permissions.md](permissions.md#daemon-state)) |
| API keys from the shell (owner decisions OWN-100 and OWN-101, 2026-12-21) | the process reads `ANTHROPIC_API_KEY` from the shell that started it, for its whole life | a session takes the provider key variables of the shell that starts or resumes it (`session.keys.set`), kept in the daemon's memory for that session and its subagents only, bound to the providers' endpoints; below the settings `env`, above the daemon's own environment, which stays the fallback (sessions started from a shell without the variable, schedules). The shell's base-URL variable (`ANTHROPIC_BASE_URL`) is taken too; an endpoint the shell names gets no credential the shell did not send (the daemon's key and header variables, a stored key not stored for it). Not sent from inside a session's environment, nor with `--no-shell-env`. A planned restart hands them to the next daemon; after a crash a session's requests wait for its client to send them again, at most 10 seconds after the start. There is no "Detected a custom API key in your environment" approval (sxh has no `/login` to fall back to) |
| A header value that cannot be sent (OWN-101) | checked before the send with the runtime's `Headers`: `Invalid API key · Fix external API key · Invalid X-Api-Key header value from ANTHROPIC_API_KEY: …` and the like | the same messages and check; sxh names its own sources (` from GATEWAY_API_KEY` for a provider's `apiKeyEnv`, ` from the key stored with sxh auth set` for Claude Code's ` from the saved /login API key`, `Invalid <customHeadersEnv> · Fix the environment variable` for a provider's custom headers variable). Go refuses every control character but tab where Bun refuses only line breaks and NUL: those values fail with Claude Code's own fallback, `it contains a character the HTTP runtime does not accept (N characters)` |
| A refused key from a variable (OWN-101 row 6) | 401: the request ends with `Invalid API key · Fix external API key` (the variable is read again and is the same) | before failing, `apiKeyHelper` and the stored key are asked again and the request is retried once with a different key. A refused stored key also reads `Invalid API key · Fix external API key` (Claude Code: `Not logged in · Please run /login` for its `/login` key; sxh has no `/login`) |
| A session open in several places (daemon design, 2026-12-28, OWN-122) | one process owns a conversation: `claude --continue` in a folder whose latest conversation runs in the background prints `Your most recent conversation is running in the background (session <uuid>). Use \`claude agents\` to find and attach to it, or \`claude --resume\` to pick another session.` and exits 1 (2.1.358, live) | the daemon owns the session and any number of clients may open it at once: `sxh --continue` and `--resume` open a session that runs in the background or is open in another terminal, and nothing is refused |
| A session whose client has gone (daemon design, 2026-12-28, OWN-122) | the session ends with its process: the other sessions no longer list it, and a `SendMessage` to its name answers `No agent named '<name>' is reachable.` (2.1.358, live) | the session stays in the daemon until it is archived: it is still listed and a message to it is accepted. Of several sessions of one name, the one a client has open is the one addressed |
| Protected-path check when `.sxh` is missing | | the sandbox mounts an empty read-only `.sxh` (and `.claude`) folder over a working directory that has none, so a sandboxed command cannot create settings or agents there; Claude Code protects only the files that exist |

## 3. Names and places

| Claude Code | sxh |
|---|---|
| `~/.claude/`, `CLAUDE_CONFIG_DIR` | `~/.sxh/`, `SXH_CONFIG_DIR` |
| `~/.claude.json` | `~/.sxh.json` |
| `<project>/.claude/` | `<project>/.sxh/` |
| `/etc/claude-code/` (macOS `/Library/Application Support/ClaudeCode/`) | `/etc/sxh/` (macOS `/Library/Application Support/sxh/`) |
| `CLAUDE.md` | `CLAUDE.md` and `AGENTS.md` are both read |
| `managed-mcp.json` beside the managed settings | the same file name beside sxh's managed settings |
| texts that name the program ("Fix with Claude", "claude mcp add") | the same texts with "sxh" |
| `claude-cli://` deep links; the handler `claude-code-url-handler.desktop` (macOS `Claude Code URL Handler.app`) | `sxh-cli://`; `sxh-url-handler.desktop` (macOS `sxh URL Handler.app`). `sxh --handle-uri` also reads a `claude-cli://` link, but sxh never registers that scheme. No Windows registration ([cli.md, Deep links](cli.md#deep-links)) |

sxh does not read Claude Code's own directories, with one exception
kept from earlier versions: the network variables of the `env` block of
Claude Code's settings files (proxy, CA bundle) are honoured so that a
machine set up for Claude Code reaches the network
([daemon-settings.md, network](daemon-settings.md#network)).

## 4. Profiles

sxh has named sets of settings ("profiles", `--profile`, `/profile`,
`sxh profile`), which Claude Code does not have. A profile is one more
settings layer between `--settings` and the local file; with no profile
selected the precedence is exactly Claude Code's.
[config.md, Profiles](config.md#profiles).

## 4b. Interface preferences of sxh's own

Preferences Claude Code has no key for (motion, mouse, terminal title,
footer status, spinner verbs, hyperlinks, ...) are members of one object,
`sxhTui`, of the user settings, with five `/config` rows of their own
after Claude Code's rows ([configuration.md](configuration.md#interface-preferences)).
Notifications are off until you turn them on (owner decision).

## 4c. Command-line additions of sxh's own (2026-12-10)

sxh's command line is Claude Code 2.1.339's
([cc-parity/cli-flags.md](cc-parity/cli-flags.md) lists every option and
command with its status). These are sxh's own; none duplicates a Claude
Code option or command:

- options: `--daemon-settings`, `--include-sxh-events`, `--linear`,
  `--motion`, `--no-autostart`, `--no-shell-env`, `--profile`,
  `--reduced-motion`, `--role`, `--socket`, `--theme`, `--workspace`;
  hidden `--agent-teams` (turns agent teams on), `--trust-workspace`
  (trusts the workspace for the run), `--screen-reader` (former name of
  `--linear`) and `--config` (answers with the new settings place).
  Claude Code 2.1.339 refuses those four as unknown options;
- commands: `config` ([4d](#4d-sxh-config-owner-decision-2026-12-12):
  the one that takes a word Claude Code reads as a prompt), `daemon`,
  `events`, `instructions`, `memory`, `message`, `peers`, `permission`,
  `profile`, `session`, `turn`, `version`, `worker`;
- `sxh plugin eval --mock-server` (hidden): `plugin eval` runs the sxh
  binary as a suite's mock MCP server.
- `sxh auth set` and `sxh auth remove` (store and remove a provider's
  API key), and `sxh respawn --all` declared as an option (Claude
  Code's usage reads `--all` as a word).

## 4d. `sxh config` (owner decision, 2026-12-12)

Claude Code has no config command. It removed `claude config
get|set|add|remove|list` (2.1.337 and later), and reads the word
`config` as a prompt: `claude config list` at a terminal starts a
session with that prompt, and when the output is not a terminal it
prints its "isn't a Claude Code command" notice and exits with
status 0.

sxh has `sxh config`: `path`, `init`, `get`, `set`, `unset`, `add`,
`remove`, `list`, `keys`, `describe`, `edit` and `validate`
([cli.md](cli.md#sxh-config-sxh-only),
[configuration.md, Quick start](configuration.md#quick-start)). It is
an sxh addition by owner request (2026-12-12, plan.md D22; study
[tui/research/config-management.md](tui/research/config-management.md)),
marked "(sxh only)" in `sxh --help` and `sxh config --help`.

What this changes for a user:

| | Claude Code 2.1.339 | sxh |
|---|---|---|
| `config list` at a terminal | starts a session with the prompt "config list" | runs the command: prints the settings in effect |
| `config list > out` (no terminal, no `-p`) | the notice `"config" isn't a Claude Code command, so this would have started a session. …`, exit status 0 | runs the command; the "isn't an sxh command" notice no longer applies to `config` (it still does to `login`, `logout`, `status`, `help`, `migrate-installer` and `code`) |
| the word as a prompt | `claude config …` | `sxh -p "config …"`, or one quoted argument after `--`: `sxh -- "config …"` |
| changing a setting from the shell | edit the JSON file, or `/config` in a session | `sxh config set <key> <value>`, validated as the loader validates the file |

Nothing else of Claude Code's command line changes. The parity test of
the command line (`cmd/sxh`, `TestOptionsMatchClaudeCode`) lists
`config` among sxh's own commands, and `TestRemovedWords` checks that
the word is no longer one of the removed words.

## 5. No migration before 1.0 (owner decision)

sxh is not at 1.0. When a file moves or a key is renamed, sxh enforces
the new place and does not read the old one. A leftover of the old
arrangement gets one warning or one error that names the new place, and
the user guide has a "coming from" section:
[Coming from config.json](configuration.md#coming-from-configjson),
[moving from the XDG directories](cc-parity/claude-storage.md#7-moving-from-the-xdg-directories-by-hand).

## 6. Services sxh has no counterpart for

Flags and commands of Claude Code that need a service operated by
Anthropic are accepted by name and answer with one line that says so
(exit code 1). The list, with what to use instead, is in
[cli.md](cli.md). For MCP this means `sxh mcp add --web`
(claude.ai connectors) is not offered, and
`sxh mcp serve` serves sxh's own tools under sxh's names.

### Self-hosted backends for claude.ai tools (owner decision, 2026-12-08)

`PushNotification`, `Artifact` and `DesignSync` keep Claude Code
2.1.337's names, descriptions, schemas and result texts, edited only
where the service differs; nothing goes to Anthropic.

- **PushNotification** pushes to an ntfy topic or a webhook
  (`pushNotifications`), not through Remote Control; it is offered when
  that setting exists. "Mobile push requested." and "Mobile push not
  sent (...)" replace Claude Code's Remote Control outcomes. The desktop
  notification is the attached terminal's.
- **Artifact** is gated as Claude Code gates it: Claude Code offers it
  once the feature is available (a claude.ai login on a surface that has
  it, its rollout flag, the organization's policy) and then defaults it
  on (`enableArtifact` unset = on). sxh's "feature available" is "sxh can
  serve a page" (the daemon's HTTP server is on, or
  `artifacts.publishDir` is set), so it is on by default wherever that
  holds; `enableArtifact: false` in any scope, `disableArtifact: true`
  and `CLAUDE_CODE_DISABLE_ARTIFACT` turn it off, as in Claude Code.
  It publishes to sxh's page store: the daemon's HTTP server
  (`/artifact/<id>/`) or a static folder (`artifacts.publishDir`,
  `baseUrl`). Links hold an unguessable id; there is one user, so
  sharing levels, "shared with me", artifact types, watches, live
  comment replies, endpoints, uploads and pins are not offered (the
  tool answers with Claude Code's "not available" texts). The page's
  database is reached at its relative `_db/` path instead of a runtime
  capability; comments come from `_comments` or `page.comment.add`.
  `/artifacts` lists pages and has `open [n]` / `copy [n]` in place of
  the picker's o and c keys; ctrl+] (`app:openArtifact`) reopens the
  session's most recent artifact. The /config Artifacts row
  shows only when sxh can serve the session's pages, as Claude Code's
  shows only once the feature is available.
- **DesignSync** reads and writes design-system projects in a local
  folder (`designSync.dir`, default `<data_dir>/design`) instead of
  claude.ai/design: no login, consent or moved-project notices.
  `get_project` also returns the project's folder (`dir`), which stands
  in for the claude.ai/design project URL.
- **Bundled skills**: sxh ships Claude Code's `artifact-design`,
  `artifact-diagramming` (offered with Artifact) and `/design-sync`
  (offered with DesignSync, user-invoked only, with its converter
  scripts), copied from Claude Code 2.1.337 (design-sync's converter
  scripts from 2.1.351, its texts from 2.1.348, the last version that
  synced to claude.ai/design: from 2.1.349 Claude Code publishes to a
  Design System artifact on claude.ai, which sxh does not have) and
  edited only where the backend differs: the page database replaces the `artifact-capabilities`
  skill (a claude.ai capability roster sxh cannot serve, not shipped),
  and the local design store replaces claude.ai/design (no sign-in, no
  moved-project section, the project folder instead of its URL).
  `disableBundledSkills` and `CLAUDE_CODE_DISABLE_BUNDLED_SKILLS` remove
  them. Stored DesignSync names are not Unicode-normalized: Claude Code
  only makes the name well-formed UTF-16, which Go's UTF-8 strings
  already are.
- **Bundled skills Claude Code ships switched off** (owner decision
  OWN-033, 2026-12-13): `commit`, `pr`, `explain-usage`, `setup-claude`
  and `eval-builder` are in sxh too, with Claude Code's texts ("Claude"
  reads "sxh"), and off as there. Claude Code turns `commit`, `pr` and
  `eval-builder` on with server flags (`tengu_cinder_relay`,
  `tengu_melodic_tide`); sxh has no flag service, so the switches are
  `SXH_ENABLE_GIT_SKILLS=1` and `SXH_ENABLE_EVAL_BUILDER=1` (the latter
  not under `CLAUDE_CODE_REMOTE`), in the environment or the settings
  `env` block. `explain-usage` and `setup-claude` come on with
  `CLAUDE_CODE_ENTRYPOINT=remote_cowork`, the variable Claude Code
  reads.

- **Behaviours Claude Code turns on with server flags** (OWN-122,
  2026-12-28; same rule as the skills above). Claude Code 2.1.358 has
  them off in its binary and on for accounts whose flags say so; sxh
  has them off, with a switch in the environment of the program that
  reads it (`sxh` for the first two, `sxh-daemon` or the session's settings
  `env` for the others):
  `SXH_HEADER_EFFORT=1` (the header names the effort in use, and the
  start shows no effort notice: `tengu_eager_garden`),
  `SXH_HELP_EFFORT_KEYS=1` (`/help` lists "shift+↑/↓ to change effort":
  `tengu_velvety_kay`), `SXH_MEMORY_CONNECTOR_RULE=1` or `2` (the
  memory section's rule about what connectors return:
  `tengu_sunny_dewdrop`, with `tengu_scalable_wren` for `2`) `SXH_CACHE_PIN_PREVIOUS=1` (a second message cache breakpoint, in
  both provider adapters: `tengu_basalt_spur`),
  `SXH_END_CONVERSATION=1` (the `EndConversation` tool, in terminal
  sessions: `tengu_umber_kestrel`), `SXH_REPLAY_INPUT_AS_SENT=1` (an
  Edit call is kept in the history without an added
  `"replace_all": false`: `tengu_humble_hammock`) and
  `SXH_MCP_TASK_CHECK_PRINT=1` (`McpTaskCheck` under `-p`:
  `tengu_glowing_lark`). `SXH_HEADER_EFFORT=1` also brings the
  `/notifications` command, whose panel lists nothing in sxh: Claude
  Code's entries could not be captured. The measured effects of the other flags are in
  [cc-parity/diff-2.1.355-2.1.358.md](cc-parity/diff-2.1.355-2.1.358.md).

### Remote agents run on a remote sxh daemon (owner decision)

Claude Code's Agent tool with `isolation: "remote"` runs the agent in
Anthropic's cloud (a cloud session on claude.ai, a GitHub app on the
repository). sxh runs it on another sxh daemon the user configures in
`daemon.remotes` ([daemon-settings.md](daemon-settings.md#remotes)): the
parent's state (uncommitted files included) is pushed to a new branch
`worktree-agent-<hex>` of a git remote both machines reach, the remote
daemon runs the agent in a worktree of its checkout on that branch, then
commits what the agent left and pushes the branch, which the local
daemon fetches. Without a configured remote the call is refused.
Differences in what the model sees: the launch result says "Remote agent
launched" and names the remote session and the branch in place of a
claude.ai URL; the completion notice adds the agent's `<result>`, the
branch (`<worktree><worktreeBranch>`) and a `<note>` on fetching it; a
stopped task's summary reads "was stopped"
([protocol/agents.md §2.5](protocol/agents.md#25-remote-agents-isolation-remote)).

### Resume size notice without a subscription quota (2026-12-09)

Claude Code shows "Resume this conversation?" when resuming would use a
large share of the subscription's 5-hour limit. sxh has no login and no
quota (privacy decision), so the same dialog appears when the
conversation holds at least 100,000 tokens
(`CLAUDE_CODE_RESUME_TOKEN_THRESHOLD`), has been idle past the prompt
cache lifetime, and the cache is not warm. The 5-hour sentence becomes
"Resuming it will cost about $X." when the model is priced.

## 7. Releases

`sxh install` and `sxh update` take sxh's releases on GitHub. sxh
publishes one release line, so the `stable` and `latest` channels of
`autoUpdatesChannel` name the same release, and `downloadsMirrorUrl`
accepts any `https` URL (Claude Code accepts only Anthropic's own
mirror).

**The daemon restarts itself** (owner decision OWN-101, 2026-12-21:
"Daemon settings live", "Updates as Claude Code"). Claude Code is one
process that applies every setting while it runs and keeps its version
until it is started again. sxh-daemon outlives the `sxh` that started
it, so it restarts itself (the hand-over of `sxh daemon restart`, once
no turn runs) when a daemon-level setting changes, when a first
provider key appears while no provider is configured, and when its
binary is replaced by a build that is not older; clients restart a
daemon whose binary was replaced, never onto an older version. The
interactive `sxh` keeps its version as Claude Code does (`Update
installed · Restart to update`). A build without the release workflow's
commit stamp counts as a development build and never updates itself
([installation](installation.md#upgrade-or-uninstall),
[transport](protocol/transport.md#automatic-restarts)).

## 8. Small behaviours

- **Dynamic workflows** (the `Workflow` tool, `/workflows`;
  [protocol/workflows.md](protocol/workflows.md)) follow Claude Code
  2.1.337. They differ in the following ways:
  - **Script engine.** Scripts run in goja, a pure-Go ECMAScript engine,
    not in a separate Node or Bun realm. The script API and its error
    texts are Claude Code's.
  - **Saved workflows.** They are read from `.sxh/workflows/` as well as
    `.claude/workflows/`, and from `~/.sxh/workflows/`. `/workflows`
    saves to `.sxh/workflows/`.
  - **`isolation: "remote"`.** The agent is refused. Claude Code also
    refuses it outside its cloud sessions.
  - **Auto mode.** Claude Code shows a one-time usage warning before
    the first workflow (`skipWorkflowUsageWarning`). sxh has no such
    warning: the auto-mode classifier decides as for other writes.
  - **The agent card in `/workflows`.** Its Activity section shows the
    agent's last tool call. Claude Code reads the agent's transcript and
    lists its recent tool calls, which Enter expands.
- `sxh mcp add-from-claude-desktop` with no terminal on standard input
  imports the servers whose names are free; Claude Code waits for an
  answer that cannot come.
- **Shift+Tab always offers bypass permissions** (owner decision,
  2026-12-08). Claude Code puts `bypassPermissions` in the Shift+Tab
  cycle only when it was started with `--dangerously-skip-permissions`,
  `--allow-dangerously-skip-permissions` or `--permission-mode
  bypassPermissions`. sxh always does: default → accept edits → plan →
  bypass permissions → auto → default. sxh-daemon still has the last
  word: bypass is refused, and Shift+Tab moves past it, unless
  `daemon.permissions.allowBypass` is on and no settings file sets
  `permissions.disableBypassPermissionsMode: "disable"`.
- **A compaction summary without a `<summary>` block is kept** (owner
  decision, 2026-12-08). Like Claude Code 2.1.337, sxh asks once more,
  with Claude Code's paragraph ("For this reply only: write what the
  instructions above ask for, with the summary inside <summary></summary>
  tags. ..."). When the second reply has no block either, Claude Code
  fails the compaction ("Failed to generate conversation summary - the
  model's reply has no <summary> block"); sxh keeps that reply as the
  summary, since OpenAI-compatible models often leave the tags out.
- **Restrictions of a malformed frontmatter stay** (safety). A skill or
  command whose frontmatter is not YAML is read as having none, as in
  Claude Code 2.1.358, but sxh keeps `disable-model-invocation: true`
  and `disallowed-tools` as far as they can be read: a typing error on
  another line does not lift them (`restrictionsOf`). The same holds
  for the other keys that narrow and for the other files with a
  frontmatter (2026-12-29):
  - a skill keeps `user-invocable: false`, `paths` and `context: fork`
    with its `agent`; a `disallowed-tools` list left open
    (`[Bash, Write`) still names its tools; a skill's hooks are read
    from their own lines. A skill of an MCP server whose frontmatter
    is not YAML is refused (its name no longer matches the server's);
  - a plugin's agent whose frontmatter does not parse is loaded as in
    Claude Code (the file's name, the text as its prompt) but keeps
    `tools`, `disallowedTools`, `permissionMode`, `isolation`,
    `maxTurns` and its hooks, read from their own lines
    (`brokenRestrictions` in internal/agents/definition.go); when
    those lines cannot be read either, the agent is refused. A user's
    or a project's agent with such a frontmatter is not loaded at
    all. A list left open and a quote left open around
    `permissionMode` still say what they said;
  - an instruction rule keeps its `paths` beside a malformed line,
    with a list item written without its space (`-src/**`) and in a
    frontmatter that is never closed: it does not come to apply
    everywhere (`ruleFile` in internal/instructions);
  - an output style's frontmatter holds nothing that narrows (name,
    description, `keep-coding-instructions`).
- **Root and bypass permissions** (owner decision, 2026-12-08). As in
  Claude Code 2.1.337, `--dangerously-skip-permissions` (or the
  bypassPermissions mode) run as root exits with code 1 and Claude
  Code's text, unless `IS_SANDBOX=1` or `CLAUDE_CODE_BUBBLEWRAP` is set
  (`SXH_IS_SANDBOX` and `SXH_BUBBLEWRAP` too). sxh also lifts the
  refusal when the daemon allows bypass (`daemon.permissions.allowBypass`).
  Claude Code has no such setting and refuses there. The owner confirmed
  on 2026-12-29 that sxh starting in bypass mode as root is an approved
  difference: it is not to be reported or "fixed" again.
- **Auto-dream is off by default** (owner decision, 2026-12-08). Claude
  Code turns it on from a server-side flag (`tengu_onyx_plover`); sxh
  runs it only when the setting `autoDreamEnabled` is `true`. The
  dream prompt carries Claude Code's team memory section when the memory
  directory has a `team/` folder (where Claude Code mounts a team memory
  store; sxh has no memory stores) and its connector note when the
  session has MCP servers (Claude Code: flag `tengu_sunny_dewdrop`, off
  by default); the note on shared memory tools is left out (sxh has no
  `memory_list`/`memory_read`/`memory_write` tools). Claude Code's
  organization sign-in check of the transcripts (it skips the dream when
  they show a hybrid or retention-bound organization sign-in) is left
  out (owner decision, 2026-12-08): sxh has no Anthropic account sign-in.
- **Deferred tools on a gateway that refuses them** (owner decision,
  2026-12-08). sxh sends Claude Code's deferred-loading shape
  (`DeferredToolPlaceholder`, `tool_reference` results, `defer_loading`)
  to Anthropic endpoints. When a gateway refuses it (HTTP 400 naming one
  of them), sxh retries once in its own shape (loaded tools inline) and
  keeps that shape for the provider.
- **Glob and Grep are off by default on every provider** (owner
  decision, 2026-12-08), as in Claude Code 2.1.337 (its embedded search
  replaces them); `--tools` or `--allowedTools` naming them turns them on.
- **WebSearch backends: any search engine** (owner decision,
  2026-12-19: "a disparity from Claude Code due to sxh being more
  flexible than Claude Code"; OWN-087). Claude Code searches only
  through Anthropic's `web_search_20250305` server tool (or a search its
  host supplies) and has no setting for a search engine of your own; its
  route for one is an MCP tool with `WebSearch` denied. sxh's
  `daemon.web.search.backend` also takes `provider` (an
  OpenAI-compatible endpoint's `web_search_options`), `http` (any JSON
  search API described in settings: URL or body template, `${ENV}`
  headers, result paths), `command` (a helper program, JSON in and out),
  `mcp` (an MCP server's search tool behind `WebSearch`), and the
  presets `brave`, `tavily` and `searxng`. On an anthropic provider
  `auto` keeps Claude Code's way. The tool keeps Claude Code's name,
  input, result text, permission rules and budget whichever backend
  runs; its description leaves out Anthropic's `US-only.` for the other
  backends ([daemon-settings.md](daemon-settings.md#web),
  [cc-parity/web-search-searxng.md](cc-parity/web-search-searxng.md)).
- **The task list's in-progress mark is amber** (owner decision,
  2026-12-08: a deliberate deviation). Claude Code draws the `◼` of the
  task in progress in its orange; sxh uses its accent colour (plan A1),
  as its spinner does.
- **sxh's user memory shows as auto-memory** (owner decision,
  2026-12-08). Besides Claude Code's places (`~/.sxh/CLAUDE.md`, the
  project's `MEMORY.md`), sxh keeps a user-wide memory directory
  (`~/.sxh/memory/user/`, `sxh memory`). Its `MEMORY.md` index is shown
  to the model like the project's, labelled as Claude Code labels
  auto-memory ("user's auto-memory, persists across conversations"),
  before the project's index.
- **The exit line says what keeps running** (owner decision,
  2026-12-08). Leaving the TUI (`/exit`, `/quit`, Ctrl+C or Ctrl+D
  twice) detaches: the session keeps running in sxh-daemon. sxh prints
  Claude Code's `Resume this session with: sxh --resume <id>` and adds
  ` (still running)` when a turn is active, then a line counting the
  background processes, monitors and agents that keep running
  (`cmd/sxh/tui.go` printExitLine). Claude Code prints only the resume
  hint, since its exit stops the session.
- **No update notice beside the agent panel** (owner decision,
  2026-12-07). Claude Code draws `√ Update installed · /restart to
  apply` in the footer row beside the agent panel; sxh does not
  ([cc-parity/agent-panel.md](cc-parity/agent-panel.md)).

- **API keys live with the daemon.** Claude Code reads
  `ANTHROPIC_API_KEY` from its own process; sxh-daemon outlives the
  terminal, so a key exported later must reach it. sxh adds
  `sxh auth set|remove <provider>` (Claude Code stores a key only
  through `/login`, under service `Claude Code`; sxh's items are
  `sxh-api-key-<provider>`, one per provider), `sxh daemon env`, the
  key variables carried by `sxh daemon restart`, and a one-time offer
  in the TUI to restart the daemon with the terminal's keys (owner
  decision, 2026-12-10). `sxh auth status` keeps Claude Code's JSON
  (`loggedIn`, `authMethod`: `api_key`, `api_key_helper`,
  `stored_api_key`, `headers`) and adds `providers`.
- **Stored keys are guarded more than Claude Code's** (security review
  2026-12-11): `sxh auth set|remove` and the key carrying of `sxh daemon
  restart` refuse to work from inside a session (Claude Code's `/login`
  key has no such path); a stored key is bound to the origin (scheme, host, port) of the
  provider's base URL; the key ids are salted with a private per-install
  salt where Claude Code shows the key's last characters; the key files
  are closed to the model's tools and commands that could read them or
  the Keychain items always ask; `secret-tool` is run from system
  directories only.
- **Stopping an agent whose worktree holds work** asks "Stop this agent?"
  first (sxh addition, kept under the 2026-12-09 rule for shipped,
  harmless additions); Claude Code stops it without asking.
- **`sxh -w --tmux` session name.** Launch worktrees are on branch
  `sxh/<name>`, so the tmux session is `<repo>_sxh_<name>` where Claude
  Code's is `<repo>_worktree-<name>`; the rule that derives the name is
  Claude Code's.
- **Session-only cron jobs** (CronCreate without `durable`) end when
  sxh-daemon restarts, where Claude Code's end with the `claude` process:
  the daemon holds the session. A durable job is kept by the daemon, not
  in `.claude/scheduled_tasks.json`. The result texts say so
  (`Session-only (not kept across a restart, dies when sxh-daemon
  exits)`, `Persisted by sxh-daemon (survives restarts)`).
- **ExitWorktree and another session.** Claude Code refuses `remove`
  while another live `claude` process is in the worktree. sxh sessions
  outlive their clients, so the other session counts while a client is
  attached to it or it has a turn running or queued; the refusal names
  the session id where Claude Code names the process.
- **Memory recall** is switched by `SXH_MEMORY_RECALL` (off by default);
  Claude Code switches it from its server (off by default).
- **Features Claude Code switches on from its server** and that are off
  without it are not built: the output-limit hint `Lower the effort
  level to leave room for a reply.` and the PDF text mode of Read.
  (/code-review's filter of nits and pre-existing bugs, with its second
  look and its `--include-nits` and `--include-pre-existing` flags, is
  built as in Claude Code 2.1.353: in a terminal session and under
  `-p`, on Fable and Opus 5.5 or later, below max.)

- **Permission prompts** follow Claude Code 2.1.339
  ([cc-parity/permission-prompts.md](cc-parity/permission-prompts.md)).
  Protected-path prompts are Claude Code 2.1.346's (OWN-066): no
  "High risk" line, focus on `Yes`, no reason line, and its answers (the
  `.sxh` folder answer, the switch to accept edits, the directory
  answers outside the working directories). They differ in the
  following ways:
  - **High-risk commands** (`sudo`, `rm -rf`, `git push --force`, a
    download piped into a shell) and the removal of a critical path
    carry a "High risk" line, focus `No` and can only be approved once;
    Claude Code shows such commands as ordinary prompts.
    A removal that cannot be checked (`rm -rf $(…)`, a command that ends
    inside `$(`) has the same prompt: Claude Code shows its warning alone
    with the focus on Yes (kept by the integration owner, 2026-12-29).
  - **Loops and tests that run without asking** (2.1.358; kept by the
    integration owner, 2026-12-31, not a decision of the project owner):
    sxh asks where Claude Code does not for a loop with a `cd` in it, for
    a `[[ … ]]` whose words may hold arithmetic or a subscript, and for
    any `if`, loop or quoted substitution in an SDK session.
  - **`~user` paths** (same note): the prompt offers no rule; Claude
    Code's names a folder `~user` below the project, which the shell does
    not use.
  - **A limit on refusals in a row** (kept by the integration owner,
    2026-12-29, not a decision of the project owner). Where nobody is
    asked (`sxh -p`, or `permissions.denyInsteadOfPrompting`), sxh ends
    the turn after 20 calls in a row were refused without a prompt
    (`permissions.MaxRefusedStreak`; print mode ends with
    `error_during_execution`); a call that went through starts the
    count again. Claude Code 2.1.358 reached no limit: it went on
    through 130 refusals in a row under `-p`, 260 in SDK mode and 45 in
    a terminal session with the setting on. The limit is sxh's guard
    against an endless run of refused calls
    ([knowledge 04](cc-parity/knowledge/04-permissions-and-modes.md),
    "Eighth round of the requests area").
  - **Plan mode after bypass.** As in Claude Code 2.1.339, plan mode
    does not ask while bypass mode is available in the session, and asks
    again once the model entered plan mode itself (`EnterPlanMode`).
    Claude Code's bypass is available only when the session was launched
    with it; sxh offers bypass in every session's mode cycle (owner
    decision 2026-12-08), so "available" means the session was launched
    with `--dangerously-skip-permissions` or
    `--allow-dangerously-skip-permissions`, or entered bypass mode once.
    Plan mode still denies writes there.
  - **A command plan mode cannot read as harmless** is refused with plan
    mode's own sentence. Claude Code 2.1.358 hands it to auto mode's
    check, which may let it run (kept by the integration owner,
    2026-12-29; harness `b-plan-mode-gateway`).
- **The command sandbox** applies the keys of Claude Code's sandbox
  settings ([protocol/sandbox.md](protocol/sandbox.md#configuration)).
  It differs in the following ways:
  - **No credential masking.** A `credentials` entry of mode `mask` hides
    the file or unsets the variable, as `deny` does (Claude Code does the
    same on macOS and Windows), and `network.tlsTerminate` has no effect:
    sxh's proxy does not terminate TLS or put credentials into requests.
    Owner decision (2026-12-09): kept fail-closed.
  - **`filesystem.disabled`** keeps the daemon's own state hidden.
  - **The question about a host off the allow list** is an approval of
    the session (any attached approver can answer it, and auto mode's
    classifier reviews it), with Claude Code's title, texts and answers.
    "Yes, and don't ask again for <host>" writes `WebFetch(domain:<host>)`
    to the project's local settings, as Claude Code does.
  - **Refused file writes** are observed on Linux through a seccomp user
    notification, as in Claude Code, and judged by the mount the path lies
    on. The macOS monitor reads the system log as Claude Code's does and
    is untested, like the macOS backend. The violation list of transcript
    mode is not drawn on Linux (Claude Code draws it on macOS only).
  - **`windows`, `ripgrep`, `socatPath`** are accepted and not applied.

### Headless, configuration and launch (wave 3C, 2026-12-09)

- **Print mode output** carries the sxh version in `claude_code_version`
  (and `sxh_version`), leaves `total_cost_usd` out for a model without a
  price list, and has two flags of its own: `--include-sxh-events`
  (sxh-daemon's events between Claude Code's messages) and
  `--permission-prompts host`.
- **`opusplan`** is resolved per provider: on an anthropic provider
  whose models declare no family alias it is Claude Code's (`opus[1m]`
  in plan mode, `sonnet` otherwise, with `ANTHROPIC_DEFAULT_OPUS_MODEL`
  and `_SONNET_MODEL`; owner decision 2026-12-18); on another provider
  the plan model is the provider's model with the alias `opus`, the
  execution model the one with the alias `sonnet` (`models[].aliases`).
  A provider without both refuses the name.
- **Interrupted turns resume by themselves.** sxh-daemon continues a
  turn that was running when it stopped, so
  `CLAUDE_CODE_RESUME_INTERRUPTED_TURN`, its `_MAX_AGE_MS` and
  `CLAUDE_CODE_RESUME_SHOWS_CUT_OFF_CALLS` have nothing to switch.
- **`CLAUDE_CODE_SUBPROCESS_ENV_SCRUB`** strips the credentials from the
  environment of shell commands, hooks and MCP servers. Claude Code also
  forces the default permission mode and isolates the processes with
  bubblewrap; sxh does neither.
- **`TASK_MAX_OUTPUT_LENGTH`** is not read: its tool is gone from
  Claude Code. The other variables of Claude Code that wave 3C found
  unread are now read, several of them from a best guess (section 10).
- **Sessions that are not saved**: `CLAUDE_CODE_SKIP_PROMPT_HISTORY`
  (read since OWN-106, 2026-12-22; before, only this list implied it) and
  `--no-session-persistence` keep a new session out of the lists, write
  no transcript and delete it at the end. A session opened with
  `--continue` or `--resume` stays saved, and the variable has no effect
  on `--bg`. sxh-daemon's database holds the session while it runs.
- **The end of the background wait of `-p`**: Claude Code stops what
  still runs at the ceiling or at Ctrl+C. sxh leaves it running in
  sxh-daemon and says so on standard error.
- **`crossSessionInbound`**: `refuse` and `hold` are applied. Left
  unset, sxh delivers every message (owner decision D13); Claude Code
  compares the permission modes of the two sessions first. A held
  message is queued without waking the model; there is no review dialog.
  /config's "Always deliver in this session" (session key
  `always_deliver`) lets held messages through for the session.
- **`modelPricing`** (managed settings): an `overrides` row replaces the
  provider's price of that model; `multiplier` scales the models without
  a row; a `longPrompt` row prices the calls whose prompt is above its
  `abovePromptTokens`.
- **Project settings of ancestor folders** are not read. Checked live
  with Claude Code 2.1.339 (a repository with `.claude/settings.json` at
  the root, started from a subfolder): it does not read them either.
- **The hub's `/new` form** has two fields of sxh's own design, Title
  and Run (background or foreground). Removing a session that has a git
  worktree asks whether the worktree goes too.

### Storage and sessions (wave 3G, 2026-12-09)

- **The transcript file is a mirror.** The database stays the source of
  a session; `~/.sxh/projects/<slug>/<session>.jsonl` is written after
  the fact in Claude Code 2.1.339's row shapes
  (docs/protocol/storage.md). Three consequences:
  - `cost-state` follows a turn that added to the figures. Claude Code
    writes it when it exits; a session of sxh lives in the daemon and
    does not exit.
  - The request records (`api-request-shape`, `api-request-blob`,
    `api-request`) are written as the calls are made. A file that was
    removed is written again from the database without them, and after
    a daemon restart a session's next request is recorded in full.
  - The session's facts are written again after a turn that leaves the
    session idle. Claude Code re-appends them at moments of its own
    choosing; the rows and their order are the same.
- **`continued-in` and `atis-latch` rows are not written.** The first is
  the mark of Claude Code handing a session over to a background
  process, which a daemon session never needs; the second is opaque
  (`{"atis": ""}` in every capture).
- **`nested_memory` attachments** have no `rawContent` or
  `contentDiffersFromDisk`: sxh records the file as it is on disk.
- **The system prompt snapshot** keeps the sections that follow the
  session's state (auto mode, the brief tool, the agents list, the
  token budget) live: they are part of sxh's system prompt, while
  Claude Code sends that state as reminders in the conversation.
- **A prompt sent by another client** of the session is marked
  `› from <client>`. Claude Code has one client per session.
- **`~/.sxh.json`** has no `changelogLastFetched`,
  `closedIssuesLastChecked` (both come from Anthropic's network) or
  `pluginUsage` of Claude Code's built-in plugins.

### Agents and background work (wave 3F, 2026-12-09)

- **`sxh agents --json`** reports `waitingFor` as `permission prompt`,
  `sandbox request`, `input needed` or `worker request`. Claude Code's
  `goal proposal` and `dialog open` describe dialogs of its one terminal
  process; the daemon does not know which dialog a client has open.
- **Monitor lines while an event waits** (kept by the integration
  owner, 2026-12-29, not a decision of the project owner; BG-10). While
  an earlier event of a monitor still waits for the model, Claude Code
  2.1.358 queues each later batch of lines as an event of
  its own. sxh holds the later lines back and gives them with the next
  event or with the notice that the monitor ended. The model reads the
  same lines, grouped differently.
- **A Setup hook that exits 2 stops a print run** (kept by the
  integration owner, 2026-12-29, not a decision of the project owner).
  Claude Code 2.1.358 `-p --init` ignores the exit code and answers the
  prompt; sxh prints "Setup hook blocked:" with the hook's reason and
  exits 1, as it does without `-p`. The hook's author said stop, and
  nobody watches a print run.
- **The mark of a session from the agents view** (owner decision,
  2026-12-29). Claude Code 2.1.358 writes `@claude · <folder>` in the
  header of a session its agents view started; sxh writes
  `@sxh · <folder>` (session metadata `started_from: "agents_view"`).
  The same name stands where Claude Code writes `claude` at the right
  end of the prompt's rule until the session has a name, and for a
  session started with `--agent claude`. Any other agent is named as in
  Claude Code (`@rev · <folder>`, `──── rev ─`).
- **A session moved to the agents view keeps its agent** (a difference
  kept by the integration owner, 2026-12-29, OWN-129; not an owner
  decision). In Claude Code 2.1.358 a session started with
  `--agent rev` and moved to the view with ← becomes a job that is
  started again without `--agent`: opened again or resumed, its header
  has no `@rev` (live,
  `docs/cc-parity/captures/cc-2.1.358/session-marks/resume-agent-session.txt`;
  its job file has `template: bg` and no `--agent` among its flags;
  whether its requests still carry the agent's prompt was not
  measured). In sxh the session
  lives in the daemon and is the same one before and after the move: it
  keeps its agent, its header's `@rev` and the agent's name at the right
  of the prompt's rule, also under `sxh --resume`.
- **A task for an agent typed in the agents view** (OWN-129,
  2026-12-29). `@rev task` starts the session as the agent rev, as in
  Claude Code, with three limits Claude Code's view does not have: the
  session gets what `sxh --agent rev` gets and nothing else (the
  launcher's own code sends the one setting; nothing the view's sxh was
  started with is passed on); in a folder sxh would ask about first
  (workspace trust) the task is sent with its mention as text, and so
  it is when the folder has no agent of that name or the view is not an
  approver; and the `permissionMode` of the agent's file is not taken,
  as under `--agent`. The view's `@` menu lists the agents as the
  prompt's does (`* rev`, inserted as `@agent-rev`); `@rev` typed by
  hand works the same.
- **Empty sessions in the agents view** (OWN-129, 2026-12-29). Claude
  Code's view lists jobs, and a session of a terminal that was left
  without a prompt is none. sxh keeps every session in the daemon and
  lists such a one no more, unless something would be lost from sight:
  a client is attached to it, the person named it, this client keeps a
  draft for it, a message, a command or a child waits in it, or it is a
  background job that waits for its first prompt. The session is not
  removed: `sxh --resume` finds it.
- **Background-work switches that Claude Code decides on its servers**
  are settings, off by default as in the bundle: the quiet check-in of a
  background command (`daemon.processes.quietCheckin`), the move of a command
  for an agent's report (`daemon.processes.moveForAgentReport`) and the
  `web-fetch` agent (`daemon.agents.webFetchAgent`). The move of a sleeping
  command for a person's message (`daemon.processes.moveSleepingForMessage`)
  is on by default since Claude Code 2.1.349 turned it on.
- **Cron jitter** applies to the jobs of the cron tools, `/loop`'s
  included (the skill makes its job with `CronCreate`), also after
  `/clear`, which moves a loop with its id (`schedule.move`). A schedule
  a client makes with `schedule.create`, which Claude Code does not
  have, runs at its exact times.
- **Durable cron jobs** live in the daemon's store; there is no
  `.claude/scheduled_tasks.json` copy.
- **Teammate panes** (tmux, and iTerm2 since owner decision OWN-035,
  2026-12-13) show a teammate with `sxh attach`; sxh-daemon runs it
  either way. So a pane that cannot be opened never fails the spawn: the
  teammate shows in the lead's session with Claude Code's notice, also
  for an explicit `teammateMode`. sxh creates no tmux session of its own
  outside tmux; Claude Code's it2 setup dialog and `preferTmuxOverIterm2`
  belong to that mode and do not exist (docs/protocol/agents.md §7.3).
- **The corporate launcher** (`processWrapper`,
  `CLAUDE_CODE_PROCESS_WRAPPER`; owner decision OWN-040, 2026-12-13)
  prefixes sxh's own long-lived processes: sxh-daemon, its successor on
  restart, the `/autofix-pr` watcher and a teammate pane's `sxh attach`.
  Claude Code's workers, pty hosts and spare sessions do not exist in
  sxh (sessions run inside sxh-daemon). The value is read when the
  client or sxh-daemon starts, not on a later settings change
  (docs/daemon-settings.md "processWrapper").
- **`jobs/<short>/state.json`** (owner decision OWN-036, 2026-12-13) has
  Claude Code's states, tempo, needs and model-written `detail`, with
  Claude Code's classifier request for a background session. It has no
  `spare` key: sxh keeps no pre-warmed sessions. Every sxh session has
  the file, where Claude Code writes it for background sessions only; a
  session that is not a background session asks no model
  (docs/protocol/storage.md).
- **`CLAUDE_CODE_PROJECT_DIR_NAME`** (owner decision OWN-039,
  2026-12-13) is read from each session's own environment, because one
  sxh-daemon serves every project: the daemon's environment and the
  `env` of the session's user, profile, flag and managed settings. A
  project's own settings files cannot set it, as a settings file cannot
  in Claude Code. As in Claude Code it counts only when `SXH_CONFIG_DIR`
  or `CLAUDE_CONFIG_DIR` is set there (docs/daemon-settings.md).
- **The budget limit of a headless tree** (`max_budget_usd`) is applied by
  the daemon, which stops the background agents; Claude Code does it in
  the print loop.
- **`--max-budget-usd` needs a configured price** (owner decision,
  2026-12-28, OWN-122). Claude Code prices its models from a built-in
  list; sxh ships no prices, so a model without
  `providers.<name>.models[].pricing` (or the managed `modelPricing`)
  costs $0 to the limit. A `-p` run then says once on stderr
  `Warning: --max-budget-usd cannot be enforced: no price is configured
  for <model>, …`; stdout is unchanged.
- **A `--settings` value that did not load is still reported with json
  output when it guarded something** (coordinator's instruction,
  2026-12-28, OWN-122). Claude Code 2.1.358 prints "These settings did
  not load, …" on stderr with text output only; with
  `--output-format json` or `stream-json` it says nothing. sxh does the
  same, except when the lost value holds `sandbox` settings or
  `permissions.deny` / `permissions.ask` rules: then the lines are
  printed whatever the output format, because the run is less
  restricted than its caller asked for (cmd/sxh/profile.go
  `guardsSomething`).
- **A `--disallowedTools` rule that is not applied is told with json
  output too** (2026-12-28, OWN-122). Claude Code 2.1.358 prints its
  warnings about `--allowedTools` and `--disallowedTools` under `-p`
  with text output only. sxh takes a `--disallowedTools` rule it cannot
  read (`Edit(`) out of the list and does not apply it, so it prints
  `--disallowedTools: "Edit(" doesn't look like a complete rule, so a
  tool you meant to block may still run. …` on stderr with json and
  stream-json output as well. The hints about unknown tool names and
  the `--allowedTools` line stay for text output (cmd/sxh/profile.go
  `warnCLIRules`).
- **A deny or ask rule that was skipped is told with json output too**
  (2026-12-28, OWN-122). A malformed permission rule in a settings file
  (`Bash(`, `read`) is skipped by both programs. Claude Code 2.1.358
  prints `These settings entries were skipped; the rest of each source
  is in effect: …` under `-p` with text output and nothing with json or
  stream-json output. sxh prints the same block with text output, and
  with json and stream-json output it still prints it for the skipped
  `permissions.deny` and `permissions.ask` rules, from every settings
  source (user, project, local, managed, `--settings`): each is a guard
  the user asked for and does not have (cmd/sxh/profile.go
  `warnSkippedRules`). The last line names sxh, not Claude Code.
- **A user settings file that is not JSON stops the start** (2026-12-28,
  OWN-122). Claude Code 2.1.358 skips a user `settings.json` that is cut
  off or whose top level is a list and runs with the other files. sxh
  does not start (`config: parse <file>: …`, status 1): the same file
  holds the sandbox settings and the deny rules, and a run that drops
  them silently is less safe than no run.
- **The agents view's notification title** is "sxh".
- **`/plan` writes a plan for review in the terminal** (owner decision
  OWN-044). Claude Code 2.1.346 opens such plans in a sidebar of its
  desktop and IDE hosts; its terminal `/plan` enters plan mode. sxh's
  `/plan [description]` asks for the plan in the session's plan file and
  shows a `Start the plan` prompt: `[ Start ]` starts it, `Comment on
  the plan` sends a comment (`On the plan: …`, with Claude Code's
  sidebar instructions) and shows the edited plan again, Esc closes. The
  sidebar comments on one line of the plan; sxh's comment is on the
  whole plan. The switch is `sxhTui.planSidebar` (default on; `false`
  gives plan mode), the /config row `Plans for review`, with Claude
  Code's description: Claude Code's own setting name is not known.
- **`/tasks` agent detail: a `Status` row while the agent waits for the
  person** (`Status: waiting for approval` or `waiting for an answer`).
  Claude Code 2.1.346's detail view of a running agent has no `Status`
  row (live, `docs/cc-parity/captures/cc-2.1.346/agent-detail`); an agent
  waiting for a permission answer was not probed. sxh keeps the row for
  that one state, because the daemon lets a background agent ask.

## 9. Slash commands

The audit of every command, Claude Code 2.1.337 against sxh, is
[cc-parity/commands-audit.md](cc-parity/commands-audit.md). Wording
substitutions allowed there: "Claude Code" → "sxh", `~/.claude` →
`~/.sxh`, "Claude" (the assistant) → "the model", "Claude sessions" →
"sxh sessions", and `/init` writes AGENTS.md (owner decision).

Commands sxh has and Claude Code does not (kept, owner to review):
`/approvals`, `/hub`, `/back`, `/interrupt` (alias `/stop`), `/steer`,
`/unqueue`, `/msg`, `/stop-agents`, `/todos`, `/profile`, `/remember`,
`/remove-dir`. The `/` menu lists them among the local commands, by
name; with a query they rank after Claude Code's commands on ties.

Owner decisions on the command audit (2026-12-09):

- **Loops pane removed.** Claude Code has none; sxh's pane of `/loop`
  schedules and its code are gone. `/loop` is the bundled skill, and the
  model lists or cancels schedules with its cron tools.
- **`/exit` keeps sxh's detach wording** (owner-approved deviation). The
  resume hint has Claude Code's form, plus the " (still running)" suffix
  and the line saying the session keeps running in sxh-daemon, because an
  sxh session outlives the terminal.
- **`/exit` never repeats a prompt text** (2026-12-29). Claude Code
  2.1.358 repeats the launch flags in the resume line
  (`claude --permission-mode default --resume <id>`), and sxh does the
  same, by the same rule: a flag whose value a shell would not read as
  itself is left out whole, so inline JSON (`--settings`, `--mcp-config`,
  `--agents`) is never printed. Claude Code still repeats
  `--system-prompt` and `--append-system-prompt` when the text is one
  plain word; sxh never repeats these two, since a prompt may hold a
  secret and the line stays in the terminal's scrollback. sxh's own
  launch flags (`--socket`, `--daemon-settings`, …) are repeated by the
  same rule.
- **`/resume` offers `ctrl+e to archive`** (2026-12-29). Claude Code
  2.1.358's hint is `space to preview · enter to resume · ctrl+a to show
  all projects · ctrl+b to only show current branch · ctrl+r to rename ·
  esc to close`. sxh adds `ctrl+e to archive` (and `ctrl+s to show
  archived` once a session is archived): archiving a session is the
  daemon's way to put it away, and the picker is where one does it. The
  `→ to expand` of sxh's fork groups is gone: Claude Code lists each
  fork as a row of its own, and so does sxh.
- **Skill and command names follow Claude Code's precedence**, one rule
  for every source. A user skill beats a project skill, any skill beats a
  legacy command file, and your own skill or command beats a bundled skill
  (sxh's bundled skills and the artifact companions alike) or a built-in
  command of the same name. The built-in's aliases still reach it. Only a
  name closed to repositories (the artifact companions) is kept from a
  project skill.
- **`/sandbox` writes `.sxh/settings.local.json`**, as Claude Code writes
  `.claude/settings.local.json`. A session reads its sandbox from its
  merged settings: project and local files included, with Claude Code's
  precedence.
- **`/buddy` is left out** (owner decision, 2026-12-10). In Claude Code
  2.1.341 it is the built-in mod `cc-plugin-buddy`, "A pet beside the
  prompt, and /buddy to hatch and pick one", gated by a claude.ai login
  and a server flag, and the pet's speech comes from Anthropic's
  BuddyService (`anthropic.claudeai.buddy.v1.BuddyService/React`), which
  sxh never calls. Its host code and species art cannot be read out of
  the binary either. sxh answers as Claude Code does with the gate off:
  `/buddy` is an unknown command (`∷ Unknown command: /buddy`, and
  `∷ Args from unknown skill: play` for `/buddy play`), and `/plugin`'s
  Built-in tab does not list it. Study and captures:
  [cc-parity/knowledge/14-tui.md](cc-parity/knowledge/14-tui.md) "`/buddy`",
  [cc-parity/captures/cc-2.1.341/buddy/](cc-parity/captures/cc-2.1.341/buddy/).

Re-measure against Claude Code 2.1.339 (wave 3H, 2026-12-09), following
the owner's rule "as Claude Code, except that nothing is sent to
Anthropic and account, login and telemetry stay unwired":

- **`/heapdump` writes Go heap profiles.** Claude Code dumps its
  JavaScript heap (`.heapsnapshot`, opened in Chrome DevTools). sxh is
  two Go processes: it writes a pprof profile of the client and one of
  sxh-daemon, with the same file placement and the same form of answer.
- **Commands that need Anthropic's services** (`/skill-doctor`,
  `/upgrade`, `/desktop`, `/voice`, `/remote-control` and the others of
  Claude Code's availability table) answer `/<name> isn't available with
  <provider>. See https://code.claude.com/docs/en/feature-availability`.
  Claude Code has three wordings (provider, environment variable,
  sign-in); only the provider one can apply to sxh.
- **`/radio` and `/stickers` stay hidden stubs**: in 2.1.339 they open
  Anthropic's radio page and ask Anthropic for the sticker stock.
- **`/auto-mode-setup` asks the session's own model** for its proposal
  (Claude Code asks its default model through Anthropic's API); the
  wizard, the scan and the write are Claude Code's.
- **`/autofix-pr` runs a background agent in your own daemon** (owner
  decision 2026-12-09), on the session's model, instead of Claude Code's
  cloud session: its name, description, first-use notice, progress pane,
  checks and their texts are Claude Code's; its watcher polls the PR with
  `gh` every 60 s (CI results of the head commit, reviews, comments,
  inline review comments, merge conflicts) where Claude Code is woken by
  GitHub. Left out because they exist only in Anthropic's cloud: the
  Claude GitHub app webhook (the "install the Claude GitHub app" notes),
  the PR Steward labels and their messages, the claude.ai session link
  (sxh names the agent, listed in `/tasks`), and "archive" (an agent is
  stopped with `/tasks` instead). The command is not limited to a Claude
  subscription. The agent pushes fixes to the PR branch and never merges.

Defaults kept after the audit (each owner question answered "keep"):

- **`/vim`**: hidden, and redirects to Editor mode in `/config` (Claude
  Code's gate-on stub). Claude Code's default build has no `/vim`.
- **`/tui classic`** records "sxh only has the fullscreen renderer."
- **`/plugin`**: the Discover, Installed, Marketplaces and Errors tabs are
  Claude Code's, and so is the Built-in tab, which lists sxh's built-in
  plugins (`internal/plugins/builtins.go`, decision of 2026-12-10). The
  Anthropic directory is left out: sxh fetches marketplaces only from the
  sources you add and nothing from Anthropic. Enabling a plugin outside a marketplace keeps sxh's
  trust prompt, and uninstall always asks. The Installed tab lists
  plugins, MCP servers and skills as Claude Code's does; a plugin is
  turned on or off at once, through the trust prompt (owner decision).
  Its last row, `All 9 built-in plugins →`, counts sxh's own built-in
  plugins (Claude Code 2.1.358 says 12: sxh has no Privacy, Plugin
  feature flags and Steady feature flags, see "init" below), and its
  name column is as wide as sxh's longest built-in name (17 cells;
  20 in Claude Code, for "Plugin feature flags"). With the directory
  left out, the Marketplaces tab has no `⚠ Anthropic Directory   not
  loaded` / `Built in` row (and so no `d to turn off` footer), and
  neither it nor Discover shows `Couldn't load marketplace
  'anthropic-plugin-directory'` when the network is away (2026-12-29,
  captures cc-2.1.358/extensions-tui).
- **MCP server logs** are under
  `~/.sxh/cache/<workspace slug>/mcp-logs-<server>/` in place of
  `~/.cache/claude-cli-nodejs/<cwd slug>/mcp-logs-<server>/`, and their
  lines carry no `sessionId`: sxh's daemon shares one connection to a
  server among every session of the workspace, so a line belongs to no
  one session (owner decision 2026-12-09).
- **`/skill-doctor`** always answers `/skill-doctor isn't available while
  CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC is set.`, Claude Code's answer
  when it sends nothing to Anthropic.
- **`/feedback`** says to attach the report to a GitHub issue.
- **Keybindings**: the `$schema` and `$docs` URLs stay Claude Code's.
- **`/diff`**: the panel's "this session" mode shows the uncommitted
  changes (sxh has no per-turn selector in the panel).
- **Prompt texts that name things sxh lacks** stay as Claude Code wrote
  them:
  - `/powerup` lessons mention `/remote-control`, `/teleport` and
    `sxh mcp add`;
  - `/insights` keeps "CLAUDE.md";
  - `/doctor` keeps Claude Code's installer checks;
  - `/loop` names TaskList.

Commands a–l against Claude Code 2.1.341, checked live side by side
(2026-12-11, commands-audit.md §12). What still differs, and why:

- **`/fast`** shows sxh's panel where Claude Code, with no account to
  ask, says `✘ Fast mode is currently unavailable` (owner decision:
  account checks stay unwired).
- **IDE extension install** (`autoInstallIdeExtension`, OWN-037): sxh
  installs Claude Code's extension as Claude Code does, but only when it
  is missing. Claude Code also reinstalls it when the installed version
  is older than Claude Code itself; sxh has no extension version of its
  own to compare with (owner decision OWN-052, 2026-12-13).
- **`/keybindings`** opens sxh's own template: its action names are
  sxh's (Claude Code's file is `~/.claude/keybindings.json`).
- **`/config`** leaves out the account rows `Continue automatically at
  usage limit` and `Switch models when a message is flagged` (and the
  `switchModelsOnFlag` key) and `Claude in Chrome enabled by default`
  (owner decisions: account; no Chrome). Local notifications default to
  Disabled (D14). `Use custom API key: …` is not listed: sxh has no
  custom-key approval (§1). `Prompt suggestions` is listed when the key
  is written or `CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION` is set (Claude
  Code: a server flag). `Always deliver in this session` is listed, as
  in Claude Code 2.1.346, only while `Messages from your other sessions`
  is at its default, where it has no effect in sxh (unset delivers every
  message, D13; owner decision OWN-062). The rest of the dialog matches
  2.1.346 ([cc-parity/config-2.1.346.md](cc-parity/config-2.1.346.md)).
- **`/list-agents`** lists every session of the daemon (D13).
- **`/heapdump`** writes a Go heap profile (`.pprof`) with Go's memory
  lines where Claude Code writes a V8 `.heapsnapshot`.
- **← into the agents view** is Claude Code 2.1.341's gesture (one solo
  ←, HUB-01), but sxh tells a solo ← from a burst by timing: bubbletea
  hands it one key at a time, so a ← waits 8 ms for another key of the
  same terminal read (Claude Code sees the read itself).
- **The agents view header** is Claude Code 2.1.341's (HUB-16), with
  sxh-daemon's version after sxh's, and `refreshing every 2s` or
  `sxh-daemon unreachable: …` on the counts line while the daemon's
  feed is down (Claude Code has no daemon). `/mode` and `/isolate` in the
  view are sxh's (their choice shows in the notice, not the header),
  typed only: the "/" menu lists Claude Code's commands. In the view,
  `/login` and `/logout` are refused like other session commands
  (account commands are not wired, §6); Claude Code opens its login
  dialog or signs out.
- **Ctrl+X twice on the session the agents view came from** removes it
  from the view as Claude Code 2.1.341 does, and Esc then prints `Your
  session moved to the background. Resume it with: sxh --resume <id>`
  with the session's own id, which resumes it (Claude Code prints its
  background job's id, which `--resume` does not find).
- **Small terminals** are drawn as Claude Code 2.1.341 draws them
  (TERM-11, owner decision 2026-12-11; captures cc-2.1.341/small).
  sxh's result is deterministic in two places where Claude Code's own
  rows depend on the order of the resizes before. These are the agents
  view with one session (Claude Code sometimes keeps the header a row
  longer, at 24 and 16 rows among others) and any screen of 2 rows or
  fewer. sxh draws the rows Claude Code draws on a first shrink from 30
  rows.
- **`/add-dir`** loads the skills, commands and agents of the folder it
  adds as Claude Code 2.1.341 does (CMD-114 to CMD-117); the `.sxh`
  folders (`.sxh/skills`, `.sxh/commands`, `.sxh/agents`) load beside
  the `.claude` ones. Claude Code's "connector-downloads folder" text is
  not shown: sxh downloads nothing from claude.ai connectors (§6).

Commands m–z against Claude Code 2.1.341, checked live side by side
(2026-12-11, commands-audit.md §13). What still differs, and why (owner
decision 2026-12-11: these stay, recorded with their reasons):

- **`/model`** lists the provider's models (from its endpoint or your
  list) with `r to refresh`, where Claude Code lists Anthropic's
  aliases: sxh is provider-neutral (§1).
- **`/status`** leaves out `Features` (it names the variable that turns
  off Anthropic traffic, which sxh never sends), `Peer address` (Claude
  Code's own socket), and the account rows `Managed settings (remote)`
  and `Organization policy` (an Anthropic account; account checks stay
  unwired).
- **`ctrl+z to suspend` stays** in the `?` panel and `/help` after
  `/background`: Claude Code drops it because its background service
  then holds the session, while sxh's client can always be suspended
  (the session runs in sxh-daemon either way).
- **A write to a path the sandbox closes fails** (`filesystem.ask` and
  `denyRead`, Linux): Claude Code 2.1.354 puts a writable empty folder over
  a closed path that lies in a writable one, so `echo x > <path>/f` ends
  with exit code 0 and the file is lost when the command ends (live,
  captures/cc-2.1.354/sandbox-ask, `p1`, `p8`). In sxh the write ends in
  `Read-only file system`, as it does in both elsewhere.
- **A project's file opens nothing the user's settings close** in the
  sandbox (OWN-112): in Claude Code 2.1.354 a project's `allowRead` opens a
  path of the user's own `filesystem.deny` unless managed settings or
  `--settings` set a policy (live, captures/cc-2.1.354/sandbox-allow-deny,
  `pr1`). In sxh it is ignored, as for `denyRead`.
- **Deny and ask rules on one file edit tool cover them all** (OWN-112):
  in Claude Code 2.1.354 a deny or ask rule `Edit` is for Edit alone, and
  `Write(path)` or `NotebookEdit(path)` match nothing (live,
  captures/cc-2.1.354/edit-write-rules). In sxh `Edit` and `NotebookEdit`
  there cover every tool that edits files, and `Write(path)` covers Write:
  a rule that refuses is never read as narrower than it looks. Allow rules
  follow Claude Code. In the same way a deny or ask rule `Bash(a * b:*)`
  reads its first `*` as a wildcard.
- **An unreadable `filesystem.deny` keeps the file's `denyRead`**
  (OWN-112): Claude Code 2.1.354 drops it with the allow lists (live,
  captures/cc-2.1.354/sandbox-allow-deny, `in3`).
- **A `CLAUDE.md` that is a link to a file outside the project** counts as
  an external import (OWN-112): it loads after the user allowed those.
  Claude Code 2.1.354 loads it unasked (live,
  captures/cc-2.1.354/external-imports).
- **`/sandbox` opens on Mode**: Claude Code opens on Dependencies because
  its Linux sandbox needs socat; sxh's sandbox does not use socat.
- **`/rewind`'s restore points are the prompts**: Claude Code lists
  every slash command typed, because its local commands are messages of
  the conversation; sxh's local commands are not, so a session with only
  commands says `Nothing to rewind to yet.`
- **`/stats` ctrl+s copies the text**: Claude Code copies a picture; a
  terminal clipboard carries text.
- **`/stats` `Longest session`** is measured by sxh-daemon from a
  session's first to its last model request; Claude Code measures from
  its first to its last transcript message.
- **`/plugin`** uses sxh's marketplace (owner decision): Claude Code
  without network shows `Couldn't load marketplace
  'anthropic-plugin-directory'`.
- **`/stop` is an alias of `/interrupt`** (HUB-14); Claude Code 2.1.341
  answers `Unknown command: /stop. Did you mean /loop?`.
- **`/tui classic`** records "sxh only has the fullscreen renderer."
  (Claude Code switches renderer).
- **`/release-notes`** shows sxh's CHANGELOG.md, embedded at build time;
  nothing is fetched (Claude Code fetches its changelog from GitHub into
  `~/.claude/cache/changelog.md`). Claude Code keeps only the first line
  of each `- ` item, its changelog having one line per item; sxh's items
  wrap over several lines, so a wrapped item's lines are joined. The
  picker gets the pane sxh gives every dialog, a few rows shorter than
  Claude Code's on the same screen.
- **MCP tools left out** for an invalid input schema: the texts say "the
  model" and "the API" where Claude Code says "Claude" and "the
  Anthropic API".

## 10. Built from a best guess (owner decision, 2026-12-09)

These Claude Code features cannot be checked offline: the bundle holds
their names and a few strings, not their behaviour, and Claude Code's
documentation does not describe them. sxh builds each one from the most
plausible reading of that evidence. Each entry says what was guessed and
what the guess rests on, so it can be corrected when evidence appears.
Nothing here sends anything to Anthropic.

- **`CLAUDE_CODE_MANAGED_SETTINGS_PATH`** names the managed policy
  folder (`managed-settings.json`, `managed-settings.d`,
  `managed-mcp.json`, `.claude/skills`, `.claude/agents`) in place of the
  machine's; a value ending in `.json` names the file itself. Rests on
  the 2.1.339 string "this machine's policy folder (or the one
  CLAUDE_CODE_MANAGED_SETTINGS_PATH names) is not read" (bundle offset
  38577137) and the variable's name. Trust model (sxh's own): read only
  from the process environment of sxh-daemon and of the sxh command;
  settings files' `env` and clients' launch environments cannot set it
  ([daemon-settings.md](daemon-settings.md)).
- **`policyHelper` / `policyHelpers`**: sxh-daemon runs the helper the
  managed settings name when it starts (and every `refreshIntervalMs`).
  The configuration follows Claude Code's schema and validation texts:
  per-OS entries (`macos`, `linux`, `windows`, `wsl` then `linux`) with
  a `path` or an inline `script` for `sh`, `timeoutMs`, `retries` (at
  most 5, backoff from 250 ms doubling to 4 s), `onFailure` (`refuse` by
  default: the daemon does not start; `continue`), `outputBehavior`
  (`replace` by default, or `merge`), a static `defaultSettings` per
  entry and a map-wide `default` payload; the singular `policyHelper`
  (path only, always replace and refuse, run once). Guessed, because the
  bundle does not show it: the exchange. The helper gets no arguments
  and no input (a script is its own stdin), runs in `/` with the daemon's
  environment less the loader and shell-startup variables and
  `PATH=/usr/bin:/bin:/usr/sbin:/sbin`, and prints one JSON object whose
  `managedSettings` object is the settings (at most 1 MiB); the default
  `timeoutMs` is 30 s. Rests on the 2.1.339 strings "a static payload
  is the managedSettings SUBTREE, not the helper's stdout envelope;
  paste the object your helper emits UNDER \"managedSettings\"" (offset
  111024792), "invalid envelope: stdout is not a JSON object",
  "policyHelper stdout: subprocess stdout exceeded" (38212700), the fixed
  `PATH` and the stripped-variable pattern beside the helper's
  PowerShell wrapper (35398389), and the `policyHelpers`, `onFailure`,
  `retries` and `outputBehavior` descriptions (112031790, 112035071).
  Remote managed settings, MDM and the managed-settings approval dialog
  are not part of sxh, so only the managed files are read; the Windows
  `pwsh` interpreter is not supported.
- **`CLAUDE_CODE_EXTRA_METADATA`**: a JSON object that becomes the
  `metadata` of every request of an anthropic provider (merged over a
  `metadata` the body has; sxh writes none of its own). Rests on the
  error "CLAUDE_CODE_EXTRA_METADATA env var must be a JSON object, but
  was given" (2.1.339 offset 37232793) and the API's `metadata` field.
- **Stream watchdogs**: `CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS` bounds the
  wait for response headers when it is shorter than `API_TIMEOUT_MS`
  (the attempt fails as a timeout and is retried like any timeout);
  `CLAUDE_SLOW_FIRST_BYTE_MS` logs `Waiting for API response` after that
  long without headers; `CLAUDE_ENABLE_BYTE_WATCHDOG` (on unless 0 or
  false) is sxh's existing byte idle timeout; `CLAUDE_ENABLE_STREAM_WATCHDOG`
  (off unless 1 or true) also requires an event other than a ping within
  the idle timeout. Rests on the texts "raise API_TIMEOUT_MS or
  CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS to wait longer" (39971959), "A
  proxy or gateway that buffers streaming responses can cause this · set
  CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS to change the first wait"
  (41318941), the SDK note on the first-byte window (43165410) and the
  names. Claude Code gives the first-byte retry a cap of its own
  ("normally one retry"); sxh's usual retry policy applies.
- **`CLAUDE_CODE_HOOK_HEARTBEAT_INTERVAL_MS`**: while an event's hooks
  run, `hook.progress` is sent again every interval with `heartbeat:
  true` and `elapsed_ms` (feature `hook_heartbeat`); unset, none. Rests
  on the name and the bundle's `heartbeat_hook_progress` (35689011).
- **`ANTHROPIC_DEFAULT_<FAMILY>_MODEL_SUPPORTED_CAPABILITIES`** (and
  `ANTHROPIC_CUSTOM_MODEL_OPTION_SUPPORTED_CAPABILITIES`): for the model
  the matching variable pins on an anthropic provider, a comma-separated
  list (`effort`, `xhigh_effort`, `max_effort`, `thinking`,
  `adaptive_thinking`, `interleaved_thinking`) replaces sxh's guess of
  whether it takes effort and how it thinks; a model configured in the
  provider's `models` keeps its configuration. Rests on the names and
  the capability names of Claude Code's model configuration documents.
- **The proxy auth helper pair**: with `CLAUDE_CODE_ENABLE_PROXY_AUTH_HELPER`,
  the `proxyAuthHelper` command of the user, flag or managed settings
  runs with `sh -c` (30 s at most); its trimmed output (one line, at most
  16 KiB) is the `Proxy-Authorization` of every CONNECT to the proxy and
  of every plain-HTTP request through it, kept
  `CLAUDE_CODE_PROXY_AUTH_HELPER_TTL_MS` (default 5 minutes, as
  apiKeyHelper's). A proxy written `host:port` gets no credential. Rests
  on the setting's description ("Shell command that outputs a
  Proxy-Authorization header value"), the failure texts
  ("proxyAuthHelper could not be run", "proxyAuthHelper did not finish
  within", "proxyAuthHelper was not run: HTTPS_PROXY ... was set as
  host:port", 36428398, 38160159, 38869847) and the validation texts of
  the value (40174939).
- **`CLAUDE_CODE_AUTO_MODE_MODEL`** pins the auto mode classifier's model
  (an alias, an id or provider/model) over `daemon.autoMode.model`. Rests on
  "Auto mode classifier: ignoring CLAUDE_CODE_AUTO_MODE_MODEL=" (37441176);
  sxh has no server-configured classifier model to prefer.
- **MCP revision 2026-07-28, MCP-served skills, WaitForMcpServers and the connection switches** (internal/mcp/modern.go, internal/mcp/skills.go, internal/extensions/module/mcp_modern.go). Guessed: the order of the probe verdicts, the probe timeouts (stdio min(3000, MCP_TIMEOUT/3), HTTP min(5000, MCP_TIMEOUT/3)), the envelope keys, the `input_required` round, the skills-listing rules and limits, the SKILL.md checks and failure texts, WaitForMcpServers' prompt, schema, 5 s / 50 ms wait and result lines, and the defaults MCP_CONNECT_TIMEOUT_MS 5000, MCP_SERVER_CONNECTION_BATCH_SIZE 3, MCP_REMOTE_SERVER_CONNECTION_BATCH_SIZE 20, nonblocking unless MCP_CONNECTION_NONBLOCKING is false. These rest on the 2.1.337 bundle's readable code (SDK schemas near byte 199716843 and 199770165; negotiation verdicts near 200003490 and 200011852; MCP_PROTOCOL_NEGOTIATION near 200495649; skills listing near 200089864 and loading near 181509532; skill-entry validator near 141002455; WaitForMcpServers source near 146808775 and prompt near 140862880) and the 2.1.339 strings ("server/discover" at 64072936 and 67662067, "2026-07-28" at 66398668 and 67689425, the MCP env-var list at 63987465, "WaitForMcpServers" at 66285068 and 70119471). How MCP_CONNECT_TIMEOUT_MS and nonblocking connections fit into a turn is a guess from where Claude Code reads them (wait for a pending server when its tool is used, headless wait at start). Differences: sxh probes a stdio server on the connection itself (Claude Code uses a disposable sibling process) and restarts it after a legacy verdict; legacy verdicts are kept in memory for the daemon's lifetime; an MCP skill whose name is already taken is dropped (Claude Code may qualify it); MCP skills never run shell expansions and their allowed-tools, model and hooks are ignored; WaitForMcpServers has no "Cached" or "Not configured" lines (sxh has no cached-on-first-call or URL-less servers).
- **Plugin dependencies.** `plugin.json` `dependencies` (a name, `name@marketplace` or `{name, version, marketplace}`, node-semver ranges) are installed and enabled with the plugin, at the same scope; `disable` refuses a plugin an enabled plugin needs; `prune` and `uninstall --prune` remove auto-installed plugins nothing needs; a plugin whose dependency is missing, off or out of range does not load. Rests on the docs pages plugins/dependencies.md, plugins/install.md ("Plugins with dependencies") and plugins/troubleshooting.md ("Dependency errors"); the bundle's error types `dependency-unsatisfied` / `dependency-version-unsatisfied` (2.1.339 offsets 64159233, 208171665, 213251005); the fragments " is still required by " (71437772), " has conflicting version requirements (no version satisfies all of: ", " has an invalid version requirement among: ", " has no git tag satisfying ", " still unresolved: " and "Add the dependency's marketplace, then re-run install." (around 69250875), " It is now marked as manually installed." (71425388) and the uninstall `--prune` / `-y` help (66980394, 66973818). Guessed: the `autoInstalled` field of `installed_plugins.json`; the wording of the install success line, the enable and disable refusals and the prune lines; uninstall does not refuse a plugin others need; the status name `unsatisfied`.
- **`sxh plugin eval` and `eval init`.** Rests on the docs page plugin-evals.md and the bundle: the command description (212926391), the flag help texts (66974412 to 66980394, "Override LLM-grader model (default: haiku)"), the trust text (66974492), the init interview error (66933750), "Re-run with --keep-temp…" and the summary fragments " case(s) · mean Δ " and " · ⚠ partial (" (212736086). Guessed: how a run is isolated (an `sxh -p` child with `--setting-sources ""`, `dontAsk`, `--tools`, an empty temporary folder, an environment allowlist, `EVAL_*` through `--settings env`); the judge prompt and PASS/FAIL parsing; the agent-mock prompt and `abort_when` as an "ABORT" reply; `history_file` prepended to the prompt; the mock server's tools/list schema; the HTML report layout; the single-arm summary line; result fields beyond the documented ones; the trust record `plugins/eval-trusted.json`. The authoring interview is an interactive sxh session with sxh's own prompt, and `--publish-report` answers "--publish-report isn't available: sxh does not publish eval reports." (nothing is sent to Anthropic).
- **`CLAUDE_CODE_PLUGIN_CACHE_DIR`** moves the user's plugins folder. Rests on the variable table (33333192), "left in place, because it is in the plugins folder that CLAUDE_CODE_PLUGIN_CACHE_DIR names" (around 41371014) and "(the plugins cache — CLAUDE_CODE_PLUGIN_CACHE_DIR — or the temporary directory — TMPDIR …)" (110971810). Guessed: it replaces the whole plugins folder, not only `cache/`; `~` is expanded; a relative path is resolved from the working folder.
- **The "Request too large" text (413)** is Claude Code 2.1.337's:
  "Request too large (max 32MB). Accumulated images and attachments in
  the conversation pushed the request over the limit. Run /compact, or
  double press esc to go back and remove attachments." 2.1.339 changes
  the ending to "Run /compact, or go back and remove attachments · …",
  whose rest could not be recovered from the binary (owner decision
  2026-12-09: keep 2.1.337's text). Rests on BOe/Xfn in the 2.1.337
  bundle.
- **Pull request worktrees** (`--worktree "#N"`): the fetch of the pull
  request runs with the user's git environment (git config, credential
  helper, SSH agent) taken from the daemon's own environment, the only
  git command of the daemon that does; Claude Code runs it in the user's
  shell. Not a guess about Claude Code's behaviour, but about where the
  user's environment comes from: a daemon started from another terminal
  has that terminal's SSH agent.



## Requests to api.anthropic.com: no Claude Code identity (owner decision, 2026-12-10)

Claude Code 2.1.339, with a plain API key, sends api.anthropic.com the `claude-code-20250219` beta together with its billing attribution:
- a first system block `x-anthropic-billing-header: cc_version=…; cc_entrypoint=sdk-cli`;
- `x-app: cli`, `x-claude-code-session-id` and the request-class headers (`x-claude-code-session-id` is sent to other hosts since OWN-078, below);
- `metadata.user_id`.

The parity harness recorded these (docs/cc-parity/harness-report.md). **sxh sends none of them to api.anthropic.com.** sxh identifies as sxh, and its requests are billed as plain API use. History: v0.1.57–v0.1.66 sent the beta alone, and Anthropic refused API keys with "Your credit balance is too low" (owner's report, 2026-12-09). The harness classes `b-claude-code-beta-api`, `a-identity-headers` and `b-billing` are this deviation.

**The cyber verification beta is sent** (owner decision 2026-12-17). Claude Code 2.1.351 sends `cyber-verification-status-2026-10-26` to api.anthropic.com only (not to a gateway, not to a base URL taken as first party with `_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL`), after `advanced-tool-use` and `mid-conversation-system-clear-at`; sxh sends it the same way, in the same place of the list, unless `CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS` is set, and drops it for the rest of the process when the endpoint refuses it. It is the only one of Claude Code's api.anthropic.com-only betas sxh adopts: `claude-code-20250219` stays off there, as above. sxh also follows 2.1.351's order on that host: `mid-conversation-system-clear-at` after `advanced-tool-use`, `cache-diagnosis` last (`TestAnthropicHostBetaOrder`).

**The session id headers** (owner instructions 2026-12-19, OWN-078): sxh sends `x-claude-code-session-id` as Claude Code does (the conversation's id on every request) to every host except api.anthropic.com, which keeps the rule above. It also sends the same id as `X-SXH-Session-Id` and `X-Session-Id` (OpenCode's header) to every host, which Claude Code does not. The id is sxh's session id (`ses_…`), not a UUID. Harness class `b-sxh-session-id`.

**Through an LLM gateway** (an anthropic provider whose host is not api.anthropic.com) sxh sends `metadata.user_id` as Claude Code 2.1.346 writes it (owner decision 2026-12-13, OWN-031, D346-03): a JSON string with `device_id` (the installation id of `~/.sxh.json`, made on first use), `account_uuid` (empty: sxh has no account), `session_id` (sxh's session id) and `cc_entrypoint` (`cli`, or `sdk-cli` under `-p`), after the members of `CLAUDE_CODE_EXTRA_METADATA`. `CLAUDE_CODE_ATTRIBUTION_HEADER=0` (`SXH_ATTRIBUTION_HEADER`) leaves `cc_entrypoint` out, as in Claude Code. The rule above is unchanged: api.anthropic.com gets no `metadata.user_id` of sxh's own (only what the user puts in `CLAUDE_CODE_EXTRA_METADATA`), and the billing header block and the `diagnostics` field are sent to no host. Harness class `b-metadata`.

**Auto mode** (owner decision 2026-12-13, OWN-030): a main conversation call in auto mode carries the `afk-mode-2026-01-31` beta and the `safeguards` field, as Claude Code sends them to any host: `[{"type":"dangerous_tool_use","classifier_context":{…}}]` with the permission mode, the platform, the working and home folders, the trusted folders, the permission rules, the auto-mode rules, the git state (branch, default branch, remotes) and the user's name (`GITHUB_ACTOR`, `USER`, `USERNAME`, else the name part of git's `user.email`). Not in subagents, not with `CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS`, and dropped for the rest of the process when the endpoint refuses the beta or the field. sxh's own classifier still decides the calls. The former harness classes `b-afk-mode` and `b-safeguards` now cover only what differs inside the field.

## Prompt adaptations (owner decisions)

The prompts are Claude Code 2.1.351's word for word, with these exceptions (harness classes `b-attribution`, `b-attribution-bash`, `b-attribution-shift`, `b-attribution-shift-records` and `b-product-adaptation`, each taking only the lines named here):
- **No attribution** (ANSWERS.md 2026-12-08). Claude Code sends the first prompt with an attribution reminder ("Attribution for git commits and pull requests …", with its own Co-Authored-By line). Its Bash description ends with "- End git commit messages and PR bodies with the attribution lines given in the conversation's system-reminder, when one is present." sxh sends the prompt as plain text and leaves out the Bash line.
- **The product line** is " - sxh is available as a CLI in the terminal." Claude Code's line also names the desktop app, the web app and the IDE extensions, which sxh does not have (§6).
- **The identity** stays "a CLI for Claude", for example "You are an agent for sxh, a CLI for Claude." Claude Code says "Anthropic's official CLI for Claude".
- **The claude-code-guide agent's prompt** names sxh's places: "(CLAUDE.md, .sxh/ directory)", the issues page https://github.com/jymchng/sxh/issues in its last guideline while /feedback is off (Claude Code: its own issues page), and the doctor skill's `sxh doctor`. Harness `b-guide-setup`.
- **The older prompt** (Claude models without mid-conversation system messages, such as claude-sonnet-4-6): "/help: Get help with using sxh" and the feedback address https://github.com/jymchng/sxh/issues replace Claude Code's; its older Bash text loses its two attribution sentences ("Create the commit with a message." and the PR step without "End the body with the attribution lines …"); the older Read text says "sxh" where it says "Claude Code". The first message has no attribution reminder, so the prompt is one block earlier (harness `b-attribution-legacy`).

## Bundled skills: keybindings-help, claude-api, plugin-authoring, init (2026-12-10)

sxh ships these four of Claude Code 2.1.339's bundled skills, in its listing order. The differences:

- **keybindings-help** keeps Claude Code's text and layout, but its tables are sxh's: the contexts (sxh's names, such as `composer` for Claude Code's `Chat`, with each context's parent), the actions with their default keys and a description column, sxh's six reserved keys, sxh's diagnostics (shown in the warning row, as a toast and under `/status`; Claude Code writes them to the debug log) and the file `~/.sxh/keybindings.json`. The terminal and macOS shortcuts Claude Code reports are listed for the model to warn about; sxh does not check them. The `$schema` and `$docs` links stay Claude Code's: the file has its shape. As in Claude Code it is the model's skill: `/keybindings-help` is not listed in the `/` menu (Claude Code 2.1.341), and typing it answers, as a local command record, `This skill can only be invoked by the model, not directly by users. Ask the model to use the "keybindings-help" skill for you.` (Claude Code: "…invoked by Claude…"; commands.list `model_only`).
- **claude-api** is Claude Code's text with its reference files (the Claude API and SDK documentation, about 3 MB) unchanged; only "at the Claude Code prompt" reads "at the sxh prompt", and the onboarding section says "sxh parsed the request". The detected language and the subcommand sections follow Claude Code's. A web page named to `managed-agents-onboard` is always taken as third-party: Claude Code's first-party tiers (Anthropic's own pages) are not ported, so such a page gets the stricter tier. `CLAUDE_CODE_DISABLE_CLAUDE_API_SKILL` turns it off, as in Claude Code. `/doctor prompt-audit` hands off to it.
- **plugin-authoring** is Claude Code's text and files (about 1.5 MB), with `sxh plugin validate`, `sxh --debug` and `sxh -p`, and the mods folder `~/.sxh/dev-mods/<session>/`. sxh-daemon's mod engine (`internal/mods`) runs what the skill describes: hooks modules, `$.ui`, hot reloading of the dev-mods folder and `sxh plugin test`. Claude Code words one paragraph by the session's surface; sxh always uses its print-mode wording.
- **init** is listed as "Initialize a new AGENTS.md file with codebase documentation" and its prompt writes AGENTS.md (owner decision). With `CLAUDE_CODE_NEW_INIT` (`SXH_NEW_INIT`) it is Claude Code's interactive variant, "Initialize new AGENTS.md file(s) and optional skills/hooks with codebase documentation", whose prompt (captured from 2.1.339) names AGENTS.md, CLAUDE.local.md and `.sxh/`. The TUI has no /init of its own: the skill is the command.

## SubagentHandback is on in interactive sessions (owner decision, 2026-12-18)

Claude Code 2.1.354 offers a subagent SubagentHandback in auto mode, in
the terminal and under `-p`, and in no other mode (live, 2026-12-22:
docs/cc-parity/captures/cc-2.1.354/told, zfe and zfh). sxh offers it to the
subagents of an interactive session in every permission mode: the owner
decided on 2026-12-18 that it stays on (parity harness entries
`b-handback`, `b-handback-notice`). It is off with
`CLAUDE_CODE_DISABLE_SUBAGENT_HANDBACK`, `SXH_DISABLE_SUBAGENT_HANDBACK`
or `daemon.agents.disableSubagentHandback`. As in Claude Code, teammates,
workflow and remote agents, forks and forked skills have none, its texts
and its place in the tools are the same, and an agent whose own background
work still runs is not reminded of it.

## Environment of the processes a session starts (owner decision, 2026-12-10)

sxh sets the variables Claude Code 2.1.341 sets in its Bash commands, hooks,
stdio MCP servers and statusLine command (docs/protocol/shell.md
`session.child_env`), each under the Claude Code name and its `SXH_` name,
with these differences:

- `AI_AGENT` names sxh: `sxh_<version with dots as dashes>_agent` in shell
  commands and `sxh_<version>_harness` in hooks, MCP servers and the
  statusLine, where Claude Code sets `claude-code_<version>_agent` and
  `..._harness`.
- `SXH_VERSION=<version>` is an sxh addition, set wherever `AI_AGENT` is.
  Claude Code sets no version variable (its version is only inside
  `AI_AGENT` and the statusLine's input).
- `CLAUDE_PID` (`SXH_PID`) is sxh-daemon's pid, the process that starts the
  commands; `CLAUDE_CODE_EXECPATH` (`SXH_EXECPATH`) is the `sxh` binary
  beside sxh-daemon (else sxh-daemon itself).
- One stdio MCP server process per session, as Claude Code; a subagent uses
  its main session's, as Claude Code runs it in the same process. As
  Claude Code's servers end with its process, a session's stop when its
  last client detaches (or its connection drops: a crash or a killed
  terminal, after a 2 s grace for a reconnect), or when a turn ends with
  no client attached, and no turn runs; they start again on the next use. A use of
  a workspace's servers with no session behind it starts a process of its
  own without session variables.

## Streaming text (owner decision, 2026-12-10)

sxh follows Claude Code 2.1.339: the model's text appears a whole line at a time, with no caret. The word-by-word stream with a `▍` caret (REND-05, an earlier sxh addition) is dropped.

## Read token count on OpenAI-compatible providers (2026-12-11)

Claude Code 2.1.341 sizes a text Read whose estimate is over a quarter of
the cap (25000 tokens) with the API's `POST /v1/messages/count_tokens`,
and falls back to its estimate (UTF-16 length / 4, / 2 for JSON) when the
count fails. sxh does the same on an Anthropic provider. An
OpenAI-compatible provider has no token-counting endpoint, and Claude
Code only talks to Anthropic-style endpoints, so the closest behaviour is
the one Claude Code shows when the count fails: sxh uses the estimate,
and the first page of a large file is cut where Claude Code would cut it
with a failed count (live: 7001 lines, estimate 39973 tokens, lines 1-3721;
with a count of 42743 tokens, lines 1-3480). TOOL-20,
[read-glob-notebook.md](cc-parity/read-glob-notebook.md#text-tool-20).

## LSP code intelligence (owner decision, 2026-12-12)

Claude Code has an `LSP` tool backed by language servers that plugins
declare (`lspServers` in a plugin manifest; `ENABLE_LSP_TOOL`), and
`--bare` skips starting them. sxh has no LSP client and no `LSP` tool,
and will not build them (EXT-23 is not applicable). A plugin's
`lspServers` is accepted and ignored with a warning from
`plugin.validate`, and `/reload-plugins` always reports 0 plugin LSP
servers.

## bashEditDiff on very large repositories (owner decision, 2026-12-13)

**Claude Code:** terminal Claude Code draws a Bash command's file changes in any repository. Only a desktop host (`hostDrawsBashEditDiff`) skips repositories that track more than 300000 files.

**sxh:** skips them in the terminal too. No snapshot is taken, and the result says `unavailable`, so the TUI shows `(file diff unavailable for this command)`.

**Why:** every diffed command takes two `git add -A` snapshots. On a tree that size that is slow, and one daemon serves many sessions.

Recorded in `docs/cc-parity/knowledge/03-tools.md` (bashEditDiff facts) and REQUIREMENTS.md OWN-023.

## A setting for the MCP channel permission relay (owner decision OWN-042, 2026-12-13)

**Claude Code:** the relay of permission prompts to channel servers (`claude/channel/permission`) runs only when the server flag `tengu_harbor_permissions` is on. The flag is off by default. No setting and no environment variable is tied to it (2.1.337 `function SKl(){return S("tengu_harbor_permissions",!1)}`; the 2.1.346 string table has the same flag and no setting for it).

**sxh:** has no server flags, so a daemon setting takes the flag's place: `daemon.mcp.channelPermissionRelay`, a boolean that is `false` by default. With `false` no server is sent a permission request and an answer from a server is dropped. With `true` the relay works as Claude Code's does with its flag on.

**Why:** the owner wants the relay available but not on without a decision by whoever runs the daemon: a server that can answer permission prompts can approve tool calls.

Recorded in `docs/cc-parity/knowledge/08-mcp.md` (channel permission relay), [daemon-settings.md](daemon-settings.md#mcp) and [protocol/extensions.md](protocol/extensions.md#channel-permission-relay).

## MCP events (owner decision OWN-043, 2026-12-13)

**Claude Code 2.1.346:** the deferred tool `McpEvents` subscribes to MCP server events (SEP-3415) and `ReadNotifications` reads them. It offers them only on Anthropic's own API and with some models ("Event subscriptions have been turned off in Claude Code, are not available with this model or off Anthropic's API, or the organization's policy does not allow them or could not be checked just now"), and on the Team and Enterprise plans only once an administrator sets the managed `disableMcpEvents` to `false`. Its bundle holds the texts but not the code that joins them.

**sxh:** builds the tool, the approval, the notices, the read and `disableMcpEvents` with Claude Code's texts ("Claude" reads "sxh"). The differences:

- Events are offered with every provider and model, and are on unless the managed settings set `disableMcpEvents` to `true` (sxh has no plans).
- The clause "are not available with this model or off Anthropic's API" is left out of the refusal, and the "[Subscription stopped: the session has signed out, or in to another account.]" notice never fires: sxh has no account sign-in.
- The bounds that are not in Claude Code's string table are sxh's: 100,000 bytes or 500 unread events per session, 20 running subscriptions per session, a 400-character approval line, a poll floor of 1 s and a default poll interval of 5 s, a 30 s heartbeat asked of push streams, and the cursor file's caps (4 KiB a cursor, 256 KiB the file). The cursor file `mcp-event-cursors.json` sits in `~/.sxh`, as Claude Code's files sit in `~/.claude`; its place in Claude Code is not in its string table.
- Where Claude Code's texts are joined (the description's paragraphs, the "[Subscription ended: …]" reasons, the notice that events wait), the joins are a best guess.

**Why:** the owner asked for the tool now (OWN-043) and kept it on for every provider (OWN-049); the provider and plan gates protect Anthropic's own service and accounts, which sxh does not have.

Recorded in `docs/cc-parity/knowledge/08-mcp.md` and [protocol/extensions.md](protocol/extensions.md#mcp-events).

## Oversized MCP tool definitions are cut before the request (S346-05, 2026-12-13)

**Claude Code 2.1.346:** when the Anthropic API refuses a request because the MCP tool definitions are over the model's context limit, it sends the request again with the largest definition cut down (its retry `tool-schema-too-large`), and tells the person: `"<tool>": the MCP tool definitions in this request are over the context limit of N tokens, and this one is among the largest, at about M tokens. Claude can still call the tool …`.

**sxh:** estimates the definitions before each model call (4 bytes a token) and cuts the largest ones down while they are over the context window, with the same result and text (event `mcp.tool_schema_reduced`). The description keeps the first 2,000 bytes of the schema (Claude Code's bound is not in its string table).

**Why:** sxh serves providers that send no such refusal, so it cannot wait for one.

Recorded in `docs/cc-parity/knowledge/08-mcp.md` and [protocol/extensions.md](protocol/extensions.md#oversized-mcp-tool-definitions).

## Screen-reader mode is linear mode (plan decision A5; owner decision OWN-034, 2026-12-13)

Claude Code's screen-reader mode (`--ax-screen-reader`, `axScreenReader`)
draws its whole interface as flat text with its classic renderer. sxh has
no classic renderer: the same switches select linear mode, an
append-only line mode (`internal/tui/linear`, `cmd/sxh/linear.go`).

Linear mode follows the screen-reader mode where a line mode can
(OWN-034): numbered menus for approvals, questions, plans, MCP input
forms and `/diff`; what was chosen is read back (`Selected: …`); a wrong
number and Enter alone are refused in Claude Code's words; Ctrl+C clears
the typed line and a second Ctrl+C exits; a finished turn rings the bell.

What differs, because lines are typed whole:

- There is no suggestion list for `/` and `@`, so Claude Code's rules for
  Up, Down and Enter in that list do not apply, and no tab rows.
- The prompt line reads `Type 1-N and Enter`; Claude Code's reads
  `Select with numbers [1-N] or up / down arrow keys. Then Enter to
  submit, or Escape to cancel`. `0` declines where Claude Code uses
  Escape.
- A running turn is stopped with `/interrupt`. Ctrl+C never stops it.
- Every slash command works (OWN-048, the list with each command's
  form: [tui/linear-commands.md](tui/linear-commands.md)). Linear mode
  runs the terminal UI's own commands without a terminal, so records,
  turns, skills, plugin commands and MCP prompts are the same; a
  command's dialog is the terminal UI's dialog drawn flat, printed
  whole when it opens and then only the rows that change (Claude Code
  redraws the whole flat dialog), and the typed line is its keys: a
  digit chooses, text and Enter types, Enter alone is Enter, Escape then
  Enter goes back, arrow keys typed at the line move. `/`, `/help`,
  `/diff`, `/interrupt` and `/exit` are linear mode's own; `/` lists the
  commands as plain text instead of a suggestion list.
- `/tui` and `/focus` answer in Claude Code's screen-reader words, and
  `/scroll-speed` is an unknown command, as in Claude Code's
  screen-reader mode. `/hub`, `/back` and `/radio` (fullscreen views)
  answer `/<name> isn't available in linear mode`. A command that opens
  an editor (`/keybindings`, a file from `/memory`) runs it on the
  terminal while linear mode stops reading (OWN-053). In a dialog, a
  digit chooses options 1 to 9 and arrow keys typed at the line reach
  the rest (OWN-054).

## Code Mode (experimental; owner decisions OWN-067 O1-O7, confirmed by the owner 2026-12-15)

sxh copies Claude Code 2.1.346's Code Mode (`REPL`;
[protocol](protocol/code-mode.md), [study](cc-parity/code-mode-2.1.346.md)).
These parts differ:

- **Any model, any provider (O1).** Claude Code offers Code Mode only on
  Opus 5.5, Sonnet 5.5, Haiku 5.5 and Fable 5.2. sxh has no model-family
  gate.
- **Account and gateway gates dropped (O2).** sxh does not refuse:
  - through a gateway or proxy;
  - without a server flag;
  - under HIPAA or ZDR;
  - without the native build;
  - without the organization's policy.

  It keeps the reasons that apply to it: the tool options leave `REPL`
  out, a deny rule, a `0` somewhere, the opt-in declined or not
  accepted, project settings ignored, background jobs. It also runs its
  own check of the goja engine, which refuses with Claude Code's
  engine-check text adapted to sxh.
- **No restart (O3).** Claude Code restarts its process after the
  opt-in ("will be on after you quit and start Claude Code again the
  same way"). sxh's daemon decides per session when the client calls
  `session.code_mode`, so the session that answered the opt-in runs in
  Code Mode at once.
- **Engine (O5).** Scripts run in goja, not Bun or JavaScriptCore.
  Top-level await, top-level declarations kept across calls, and the
  last expression as result come from rewriting the script into an async
  function. Where goja leaves room, sxh is more lenient:
  - a `const` may be declared again by a later script (no lock on the
    globals);
  - only the built-in constructors are frozen, not their prototypes;
  - the memory limit (2 GB) is approximated by sampling the Go heap
    while a job runs.
- **Desktop, SDK and OpenTelemetry parts (O6) are not applicable:**
  - the desktop-host contract (D21) fields;
  - the SDK-only init field;
  - OpenTelemetry spans and `repl_` ids;
  - the Remote Control, Chrome and computer-use exclusions.

  Inner calls still get synthetic ids (`toolu_cc_<parent>_<n>`).
- **Model-facing prompt (O7).** The 2.1.346 string table has the REPL
  prompt only in fragments. sxh's prompt section uses those fragments,
  the captured declarations (`repl-globals.bash.d.ts`, "sxh" for
  "Claude Code") and its own words for the rest. Dialogs, start-up
  lines, refusal reasons, the `<repl-output>` format and the error
  labels are Claude Code's texts.
- **Rendering not captured.** No live Code Mode run of Claude Code
  could be captured, so these follow sxh's existing styles:
  - the glyphs and spacing of the ctrl+o "Code" row;
  - the opt-in dialog's layout;
  - the REPL prompt's title, which is the script's description.
- **Dispatch wait.** The background lane dispatches a script still
  running after 20 s. Claude Code's value was not found.
- **Subagent "what they were answering" block: layout inferred
  (OWN-068).** The 2.1.346 bundle has the block's header text only in its
  string table, not the code that builds it. sxh's best guess: when the
  user's request passed on to a Code Mode subagent answered a message of
  Claude's, the header and the end of that message (the last 1,000
  characters, from a line break in their first half when there is one,
  after `…`) follow the "what the user asked" block, before the task.

## The spinner row tells a silence by colour only (owner decision, 2026-12-17)

sxh's own rule A11Y-04 says colour is never the only carrier of state.
Claude Code 2.1.351 shows a stalled reply as `✢ Forming… (43s)` with the
glyph and verb in the stall colour and no words for the silence; sxh
used to add `no response for Ns`. The owner chose Claude Code's row: sxh
dropped the words, an accepted exception to A11Y-04 (the row still shows
the running time).

## Process and gateway best guesses of the 2.1.351 round (2026-12-17)

These rows of docs/cc-parity/diff-2.1.346-2.1.351.md rest on Claude
Code's changelog or on a few strings: the rule itself is bytecode.

- **pgrep, pidwait and pkill shadows (D348-53, D349-39).** As Claude
  Code's, they add `--ignore-ancestors` when procps offers it. sxh's
  `pgrep` also leaves sxh's own processes out, and its `pkill` skips
  them with Claude Code's message ("pkill: skipped PID N to keep sxh
  running."): the command's shell runs under sxh-daemon, not under the
  `sxh -p` client, so ancestors alone would not cover the daemon.
- **gh calls (D348-21).** A stopped caller stops waiting and the `gh`
  process finishes, so a token renewal is never cut. A `gh` still
  running 5 minutes later gets SIGTERM, never SIGKILL (sxh's grace).
- **Slow commit or push (D348-17).** A message to a running subagent or
  a subagent's report never moves a running `git commit` or `git push`
  to the background; other commands move as before.
- **First-response wait (D347-66).** Off api.anthropic.com, with no
  `API_TIMEOUT_MS` or provider timeout, the wait for response headers is
  the stream idle timeout (5 minutes; `CLAUDE_STREAM_IDLE_TIMEOUT_MS`
  raises it).
- **Company sign-in (D347-05).** Built from Claude Code's setting text
  and messages; not checked against a real identity provider. Claude
  Code's device sign-in flow (`inferenceIdpAuthFlow`) is not built.

## Worktree and cross-session tool texts (W-20, adapted)

EnterWorktree, ExitWorktree and SendMessage are Claude Code 2.1.354's, with
these differences in what the model is told:

- worktrees are in `.sxh-worktrees/` of the repository (setting
  `worktree.baseRef`), and leaving sxh in one asks nothing, so "On session
  exit, … the user will be prompted to keep or remove it" is left out;
- SendMessage reaches the agents and sessions of this daemon (`ses_…` ids,
  `<agent_message from_session="…">`), not Claude Code's other machines,
  Remote Control and cloud sessions or their delivery notices; idle
  notices match since 2026-12-28, a request without a message included
  (parity harness entry `b-w20-worktree-sendmessage`);
- the older parameter names and the ids `sxh` prints are accepted beside
  Claude Code's;
- a session without a name is `<folder>-<MMDD-HHMM>` in ListAgents, Claude
  Code's `<folder>-<two hex digits>`;
- Cron's texts say that a session-only job "dies when sxh-daemon exits".

## stream-json init of sxh -p (observed 2026-12-18)

Observed in two runs of the owner's signed-in Claude Code 2.1.351
(docs/cc-parity/captures/cc-2.1.351/races).

- **capabilities lists 14 of 30 (5 on 2026-12-18).** Claude Code 2.1.351 lists the same 30
  capabilities signed in and offline; each names a behaviour of its SDK
  control protocol (`control_request` on stream-json input). Since
  2026-12-18 `sxh -p` answers that protocol
  ([protocol/sdk-control.md](protocol/sdk-control.md)) and lists the
  capabilities it honours: `interrupt_receipt_v1`,
  `interrupt_cancel_queued_v1`, `msg_lifecycle_v1`,
  `reload_plugins_refuse_if_busy_v1` and `get_usage_detached_v1` (the last
  two also in the `initialize` answer); since then also the others
  listed in [protocol/sdk-control.md](protocol/sdk-control.md#capabilities)
  (14 of the 30 since 2026-12-20, with `interrupt_requeue_taken_v1`). The rest name claude.ai host
  features sxh does not have or behaviours not built; the table in
  docs/cc-parity/knowledge/15-headless-and-sdk.md gives each (harness
  entry `b-sdk-capabilities`).
- **Built-in plugins.** Signed in, Claude Code lists `cc-plugin-agents-md`,
  `cc-plugin-telemetry`, `cc-plugin-privacy`,
  `cc-plugin-plugin-authoring`, `cc-plugin-flag-gate`, `cc-plugin-flag`,
  `cc-plugin-verbs` and sometimes `cc-plugin-easel`. sxh lists the ones
  it has (`cc-plugin-agents-md`, `cc-plugin-plugin-authoring`,
  `cc-plugin-verbs`, each `{name, path: "builtin", source:
  "<id>@builtin"}`, unless `enabledPlugins` turns one off). It leaves out
  telemetry (sxh sends none), privacy (owner decision 2026-12-10,
  docs/mods/sxh-plan.md), the feature-flag plugins flag-gate ("Limits
  flags to official plugins") and flag ("Keeps a flag the same all
  session"), which govern Claude Code's remote feature flags sxh does not
  fetch, and easel (Claude Code's chart tool, not built) (harness entry
  `b-flag-plugins`).
- **analytics_disabled and product_feedback_disabled** stay true against
  Anthropic's API: signed-in Claude Code says false because it sends
  analytics; sxh sends none.
- **messaging_socket_path** names the daemon's socket (Claude Code: its
  own process's, `/tmp/cc-socks-<uid>/<pid>.sock`); class c in the
  harness (`c-messaging-socket`).

## Auto mode's after-turn card (captured signed in, 2026-12-18 and 2026-12-20)

The card, its answers and the texts the model reads are Claude Code
2.1.351's, captured in the owner's signed-in Claude Code
(docs/cc-parity/captures/cc-2.1.351/signedin). What is not a copy:

- **sxh names itself** in the notice row (`∷ Told sxh it may retry …`)
  and in the denial (`… the sxh auto mode classifier`, `when your turn
  ends, sxh shows them the last call you made`), as everywhere.
- **The folder cases are inferred.** Claude Code's string table has texts
  for an answer given while the shell is not in the folder of the block
  (`The shell is back where the call was blocked.`, `, where it was
  blocked. The shell is now in `, `The call that auto mode blocked was not
  run: …`). No run reached them. sxh joins them as their words suggest:
  a one-run answer moves the shell back, a lasting one names both
  folders, a folder that is gone or outside the session's roots ends the
  answer with Claude Code's sentence, shown as a notification.
- **The network card stays inferred** (D349-43): the sandbox does not
  start on the probe machine (no `socat`), signed in or not.
- **A subagent's blocked command reaches the card through an event that
  is not kept** (`subagent.blocked`): a terminal that attaches after the
  block shows no card for it; the block stays in the subagent's
  `/permissions` list. Claude Code's card lives in its one process.
- **Not observable, so unchanged:** the sign-in prompt at an MCP tool call
  (D349-03: signed in as offline, the call fails without a prompt), the
  `[Tool call refused by user]` marker, and the wording of `-p`'s warning
  about a managed hook (D348-04: a managed hook needs root or an
  organization's settings).

## Read deny rules on files a shell command names (2026-12-22)

Path-based `Read` deny rules bind shell commands as in Claude Code
2.1.354. Where Claude Code misses a denied file that the command names in
plain text, sxh still refuses: `{ cat f; }`, `while … done < f`,
`cat 2>/dev/null f`, `cat {f,g}`, `<(cat f)`, `cat $(echo f)`,
`cat f; echo $X` (captures/cc-2.1.354/paths/deny-rules.txt).

## A hook's `model` alias is resolved (2026-12-22)

Claude Code 2.1.354 sends a prompt or agent hook's `model: opus`,
`sonnet` or `haiku` to the API as written
(captures/cc-2.1.354/prompt-hook-models: `fpa`, `ha`, `hh`). sxh resolves
the alias like any other model name.

## The `/goal` panel says "The model's reason" (2026-12-22)

For a goal the model paused, Claude Code names Claude as the one that
gave the reason; sxh runs other models too and says `The model's reason`.

## Managed policy and personal configuration (OWN-120, 2026-12-25)

- **`--plugin-dir` plugins under `allowManagedPermissionRulesOnly`.**
  Claude Code trusts every inline plugin except in its desktop hosts
  (entrypoints `claude-desktop`, `claude-desktop-3p`, `local-agent`)
  whose policy sets the setting, and except the one named
  `anthropic-skills`. It can do so because the process that reads
  `--plugin-dir` is the one that applies the rule. sxh's daemon applies
  the rule for clients it does not start, so it trusts such a plugin
  only when the directory came from the command line of an `sxh` that a
  person runs at a terminal: an admin caller on the control socket with
  a controlling terminal, not a process of a session. Directories of
  `CLAUDE_CODE_PLUGIN_DIRS`, of a settings env, of a client without a
  terminal (a pipe, a service, CI), of an SDK host (stream-json input,
  `--permission-prompt-tool stdio`) and of a remote client are not
  trusted, where Claude Code's CLI and SDK entrypoints would trust
  them. This is a best guess on the strict side: when in doubt sxh
  grants nothing.
- **`CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG`** is read as Claude Code
  reads it for the user's own commands, skills, agents and hooks, cloud
  agents, the user settings' plugin directories and processWrapper,
  skills-directory plugins and the load check of the user settings.
  Where the switch comes from is sxh's own: the daemon's environment,
  the environment `sxh` starts in (kept by the session, session key
  `restrict_personal_config`; `personal_config_fix` and
  `personal_hooks_off` carry the two variables that go with it) or a
  settings env, and none of them turns it off for another. Differences:
  - A failed personal hook's message does not say where the hook is in
    the settings file. Its command, URL and stderr are redacted on the
    strict side of Claude Code's rules: a URL loses credentials, query
    and fragment, and whatever sxh cannot read as a URL with a host, or
    a word with ":" before an "@", becomes "[redacted URL]"; tokens and
    keys are masked by sxh's own scanner, not Claude Code's rule table.
  - The load check works from sxh's settings loader, which keeps the
    rest of a file when one key has an error: "your user settings file
    has errors" is said for a file that cannot be read or parsed; an
    error under `hooks`, `permissions.deny` or `permissions.ask` is the
    second stop. Not built: the check of a project `disableAllHooks`
    while managed settings cannot be read, and the cowork settings
    file.
  - A hookSpecificOutput without `hookEventName` is read by sxh; from a
    personal hook it is held like the event's own.
  - A plugin whose install the person typed in a restricted session
    (`/plugin install <id>`) is the person's own, as in Claude Code.
    Only the administrator's settings lift that, by enabling the plugin
    and declaring its marketplace; Claude Code also takes the
    `--settings` layer and marketplaces of sources it trusts. The agents
    of such a plugin are not restricted yet.
  - Hooks modules (mods): a restricted session holds the module of such
    a plugin, of a `--plugin-dir` plugin named `anthropic-skills`, and
    the session's dev-mods folder (Claude Code holds a module that has
    no plugin record; sxh reads the dev-mods folder as that, a guess on
    the strict side). Claude Code lets a held plugin through when the
    account's organization installed it; sxh has no such record, so
    nothing lifts the hold.
  - The texts keep Claude Code's name, as written there.
- **`disabledBuiltinTools`, `builtinToolPolicy`** are Claude Desktop
  settings, not Claude Code's: sxh has no such keys. Managed
  `permissions.deny` and `permissions.ask` with the bare tool name do
  what the Desktop host makes of them.

## The editor's diff and diagnostics run in the daemon (2026-12-25, OWN-120)

Claude Code holds the editor's connection in the terminal's process.
In sxh the daemon holds it (the session's MCP server `ide`), so:

- the terminal asks the daemon to show a pending edit in the editor
  (`ide.diff.open`), because `diffTool` is the person's preference and
  the terminal knows the editor's name; the editor's answer decides the
  approval as decider `ide`;
- text saved in the editor that differs from the proposal goes through
  `updated_input`, and the permission rules check it before it is
  written. Text saved exactly as proposed sends no updated input (the
  model's own Edit runs; Claude Code sends a whole-file replacement that
  writes the same);
- when the editor fails, hangs up or answers something unknown, the
  prompt shows its own diff again (`ide.diff_closed`, outcome `failed`).
  Claude Code keeps the "Opened changes in" title with no diff;
- `ide_connected` carries the daemon's pid, not the terminal's;
- `closeAllDiffTabs` at the start of a prompt is left out while the
  daemon shows a diff of any session: a closed tab accepts its edit, and
  sessions share an editor, so one session's prompt would approve the
  edit another one waits with (`TestIDEDiffOtherSessionPrompt`);
- a session with no terminal attached still gets the editor's new
  diagnostics after an edit.

## Skills, MCP servers and output styles in a session (2026-12-28, OWN-122)

Seen against Claude Code 2.1.358 (captures
`docs/cc-parity/captures/cc-2.1.358/extensions-runtime`) and left as they
are:

- a skill whose folder name has capital letters runs when the user types
  it in lower case (`/has_upper` for `Has_Upper`); Claude Code answers
  that the command is unknown;
- the list of commands after an unknown one names each command once, and
  names a skill whose frontmatter name has a space; Claude Code lists a
  shadowed name twice and leaves that skill out;
- a print run gives the MCP servers of the configuration files up to
  `MCP_CONNECT_TIMEOUT_MS` (5 s) to connect before its first request,
  then goes on without those still `pending`. Claude Code has no such
  wait: a server is there when it connected while the program started
  (about 1 s, measured). sxh's daemon is already running and has no
  start-up time to give, so the wait stands in for it; a server that
  needs between 1 and 5 s is there for sxh's first request and not for
  Claude Code's (2026-12-29; knowledge/08);
- `default.md` in an output-styles folder does not replace the default
  style (the name is reserved and the file is reported), and a style
  file without text is refused; Claude Code sends the first one's text
  and an empty `# Output Style: <name>` for the second;
- the line of a hooks module that did not load is printed where the
  daemon reports it, which is before the answer as in Claude Code, but
  only for a plugin from `--plugin-dir` or the dev-mods folder.
- skill rules and a skill's two names (folder and frontmatter `name`):
  an ask rule on either name covers a Skill call by either name, and a
  `skillOverrides` entry under the frontmatter name applies as one under
  the folder's name does. Claude Code 2.1.358 runs the skill under an
  ask rule in `-p` and reads `skillOverrides` by the folder's name only.
  sxh keeps the stricter reading, so rules and overrides written before
  the folder named the skill keep their hold. Deny and allow rules are
  read as Claude Code reads them (knowledge/07, "A skill's two names").
- the end of a streamable-HTTP MCP session: sxh sends one `DELETE`
  with the session id when it closes the client, the protocol's own
  way to end a session; Claude Code 2.1.358 sends none (live, case
  mc11; knowledge/08, "SSE and WebSocket servers on localhost"; kept,
  2026-12-29);
- `mcp add-json "" '{…}'` is refused by sxh's name rule; Claude Code
  2.1.358 adds a server with an empty name (live, mcp2), which no
  command can then show or remove by name (kept, 2026-12-29);
- `plugin enable` of a plugin whose dependency is turned off at another
  scope is refused in both directions (Claude Code was seen refusing
  when the project's settings hold the "off" and the call writes the
  user's; sxh also refuses when the user's settings hold it and the
  call writes the project's): an "off" somebody wrote is not written
  over from elsewhere (knowledge/07, `plugin` on the command line);
- a skill whose frontmatter `name` holds a tab or another control
  character, a hidden format character (a bidi mark, a zero-width
  space) or an angle bracket is refused with a line that names it.
  Claude Code 2.1.358 keeps the skill under its folder's name (live,
  case sk16; knowledge/07, "Fourth round"). sxh keeps the refusal: a
  name that reads as another one is not to be passed over in silence.

- **Links in an answer are hyperlinks only to http, https, mailto and
  file addresses** (OWN-139, 2026-12-31). Claude Code 2.1.358 makes one
  for any target the model writes, `javascript:` and relative paths
  included. sxh draws those labels in the same style without a hyperlink:
  a click must not start something the text does not show.
