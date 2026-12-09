# Differences from Claude Code

sxh follows Claude Code 2.1.339 (2.1.337 where a part was not revisited) in its command line, its configuration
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
| Credentials | `ANTHROPIC_API_KEY`, `apiKeyHelper`, OAuth | per provider: `apiKeyEnv` (a variable's name), `apiKeyHelper` (a command, as Claude Code's setting), `headerEnv`; never a key in a file. Claude Code's top-level `apiKeyHelper` serves the default provider |
| `/model` | one list | the same picker, rows grouped by provider, with each provider's endpoint and listing state |

What stays Claude Code's: `model` as the settings key, `--model`,
`/model`, `ANTHROPIC_MODEL`, the precedence between them,
`availableModels`, `fallbackModel`, `modelSettings`, the aliases a
provider defines for its own models.

A setup with only `ANTHROPIC_API_KEY` or `OPENAI_API_KEY` in the
environment and no `providers` key works as one provider, as before.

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
[cli.md](cli.md). For MCP this means `sxh mcp add --web` and `--xaa`
(claude.ai connectors and cross-app access) are not offered, and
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
  session's most recent artifact, as in Claude Code. The /config Artifacts row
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
  scripts), copied from Claude Code 2.1.337 and edited only where the
  backend differs: the page database replaces the `artifact-capabilities`
  skill (a claude.ai capability roster sxh cannot serve, not shipped),
  and the local design store replaces claude.ai/design (no sign-in, no
  moved-project section, the project folder instead of its URL).
  `disableBundledSkills` and `CLAUDE_CODE_DISABLE_BUNDLED_SKILLS` remove
  them. Stored DesignSync names are not Unicode-normalized: Claude Code
  only makes the name well-formed UTF-16, which Go's UTF-8 strings
  already are.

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
- **Root and bypass permissions** (owner decision, 2026-12-08). As in
  Claude Code 2.1.337, `--dangerously-skip-permissions` (or the
  bypassPermissions mode) run as root exits with code 1 and Claude
  Code's text, unless `IS_SANDBOX=1` or `CLAUDE_CODE_BUBBLEWRAP` is set
  (`SXH_IS_SANDBOX` and `SXH_BUBBLEWRAP` too). sxh also lifts the
  refusal when the daemon allows bypass (`daemon.permissions.allowBypass`).
- **TeammateIdle hooks** are accepted and listed but never run: sxh has
  no agent teams.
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
  level to leave room for a reply.`, the PDF text mode of Read, and
  2.1.339's /code-review filter of nits and pre-existing bugs with its
  second look (its `--include-nits` and `--include-pre-existing` flags
  are read and change nothing).

- **Permission prompts** follow Claude Code 2.1.339
  ([cc-parity/permission-prompts.md](cc-parity/permission-prompts.md)).
  They differ in the following ways:
  - **Protected paths and high-risk commands** can only be approved
    once: the prompt offers `Yes` and `No`, no "don't ask again" answer
    and no mode switch. One exception, as in Claude Code: an edit in the
    project's `.sxh` folder or in `~/.sxh` offers `Yes, and allow sxh to
    edit files in this project's .sxh folder for this session` (Claude
    Code's answer for its `.claude` folders).
  - **Plan mode after bypass.** As in Claude Code 2.1.339, plan mode
    does not ask while bypass mode is available in the session, and asks
    again once the model entered plan mode itself (`EnterPlanMode`).
    Claude Code's bypass is available only when the session was launched
    with it; sxh offers bypass in every session's mode cycle (owner
    decision 2026-12-08), so "available" means the session was launched
    with `--dangerously-skip-permissions` or
    `--allow-dangerously-skip-permissions`, or entered bypass mode once.
    Plan mode still denies writes there.
  - **`/diff`** is a panel above the composer, which stays usable (typed
    text goes to the composer, Esc returns to the panel). Claude Code
    2.1.339 draws the diff beside the conversation.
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
- **An unknown model** is reported as `Model "X" isn't recognized ·
  context window unknown · /model lists the models` (or `· did you mean
  "Y"?`), where Claude Code assumes a window (`context assumed to be 1m
  tokens`). Print mode prints `sxh doesn't recognize the model "X", so
  its context window is unknown. …` on stderr. sxh does not guess a
  window.
- **`opusplan`** is provider-neutral: the plan model is the provider's
  model with the alias `opus`, the execution model the one with the
  alias `sonnet` (`models[].aliases`). A provider without both refuses
  the name.
- **Interrupted turns resume by themselves.** sxh-daemon continues a
  turn that was running when it stopped, so
  `CLAUDE_CODE_RESUME_INTERRUPTED_TURN`, its `_MAX_AGE_MS` and
  `CLAUDE_CODE_RESUME_SHOWS_CUT_OFF_CALLS` have nothing to switch.
- **`CLAUDE_CODE_SUBPROCESS_ENV_SCRUB`** strips the credentials from the
  environment of shell commands, hooks and MCP servers. Claude Code also
  forces the default permission mode and isolates the processes with
  bubblewrap; sxh does neither.
- **Variables of Claude Code that sxh does not read**, because the
  bundle gives their names and not what they do, or because sxh has no
  such part: `CLAUDE_CODE_EXTRA_METADATA`,
  `CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS`, `CLAUDE_SLOW_FIRST_BYTE_MS`,
  `CLAUDE_ENABLE_STREAM_WATCHDOG`, `CLAUDE_ENABLE_BYTE_WATCHDOG`,
  `TASK_MAX_OUTPUT_LENGTH` (its
  tool is gone from Claude Code), `MCP_CONNECT_TIMEOUT_MS`,
  `MCP_REMOTE_SERVER_CONNECTION_BATCH_SIZE`,
  `MCP_CONNECTION_NONBLOCKING`,
  `ANTHROPIC_DEFAULT_<FAMILY>_MODEL_SUPPORTED_CAPABILITIES`,
  `CLAUDE_CODE_AUTO_MODE_MODEL`,
  `CLAUDE_CODE_HOOK_HEARTBEAT_INTERVAL_MS`,
  `CLAUDE_CODE_PLUGIN_CACHE_DIR`, `CLAUDE_CODE_MANAGED_SETTINGS_PATH`,
  and the proxy auth helper pair.
- **`crossSessionInbound`**: `refuse` and `hold` are applied. Left
  unset, sxh delivers every message (owner decision D13); Claude Code
  compares the permission modes of the two sessions first. A held
  message is queued without waking the model; there is no review dialog.
- **`modelPricing`** (managed settings): an `overrides` row replaces the
  provider's price of that model; `multiplier` scales the models without
  a row; a `longPrompt` row prices the calls whose prompt is above its
  `abovePromptTokens`.
- **`policyHelper` / `policyHelpers`** are stored and not run: the
  helper's exchange with Claude Code is not documented.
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
- **Background-work switches that Claude Code decides on its servers**
  are settings, off by default as in the bundle: the quiet check-in of a
  background command (`processes.quiet_checkin`), the move of a command
  for an agent's report (`processes.move_for_agent_report`) and of a
  sleeping command for a message (`processes.move_sleeping_for_message`),
  and the `web-fetch` agent (`agents.web_fetch_agent`).
- **Cron jitter** applies to the jobs of the cron tools, `/loop`'s
  included (the skill makes its job with `CronCreate`), also after
  `/clear`, which moves a loop with its id (`schedule.move`). A schedule
  a client makes with `schedule.create`, which Claude Code does not
  have, runs at its exact times.
- **Durable cron jobs** live in the daemon's store; there is no
  `.claude/scheduled_tasks.json` copy.
- **The budget limit of a headless tree** (`max_budget_usd`) is applied by
  the daemon, which stops the background agents; Claude Code does it in
  the print loop.
- **The agents view's notification title** is "sxh".
- **A subagent gets no list of its siblings at start**: Claude Code
  2.1.337 has no such text outside agent teams, which sxh does not have.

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
  Claude Code's. The Built-in tab and the Anthropic directory are left
  out: sxh fetches marketplaces only from the sources you add and nothing
  from Anthropic. Enabling a plugin outside a marketplace keeps sxh's
  trust prompt, and uninstall always asks. The Installed tab lists
  plugins; Claude Code's also lists MCP servers and skills with their
  usage.
- **Plugins**: dependencies between plugins are not resolved, and there
  is no `sxh plugin eval` (owner decision 2026-12-09).
- **`/skill-doctor`** always answers `/skill-doctor isn't available while
  CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC is set.`, Claude Code's answer
  when it sends nothing to Anthropic.
- **MCP**: sxh speaks the revision 2025-11-25. The revision 2026-07-28
  (`server/discover`) and skills served by an MCP server are not
  supported; there is no `WaitForMcpServers` tool.
- **`/feedback`** says to attach the report to a GitHub issue.
- **Keybindings**: the `$schema` and `$docs` URLs stay Claude Code's.
- **`/diff`** keeps sxh's Tab and `a` keys, without footer hints.
- **Prompt texts that name things sxh lacks** stay as Claude Code wrote
  them:
  - `/powerup` lessons mention `/remote-control`, `/teleport` and
    `sxh mcp add`;
  - `/insights` keeps "CLAUDE.md";
  - `/doctor` keeps Claude Code's installer checks;
  - `/loop` names TaskList.
- **`/cd`** leaves out Claude Code's "Now in a new directory:" backstop
  prompt.
