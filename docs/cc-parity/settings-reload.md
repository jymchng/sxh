# Changing settings and API keys while sxh runs (OWN-099)

Owner question, 2026-12-21: "Does Claude Code watch its settings.json?
Also, currently when api keys change or settings.json globally or locally
changes, what steps exactly must the users follow? Document them down and
advise if there are ways to make it easier, for example, self-updating
daemon etc."

Sources: Claude Code facts in
[knowledge/09-settings-and-configuration.md](knowledge/09-settings-and-configuration.md#settings-and-credential-changes-while-running-21353)
(code read in bundle 2.1.337, every string checked in 2.1.353; no live
probe). sxh facts from the code at `dev` 3524064f8, with the files named
below.

## 1. Does Claude Code watch its settings files?

Yes. One watcher (chokidar on the folders, native events, polling every
2 s as a fallback) covers user `~/.claude/settings.json`, project
`.claude/settings.json`, `.claude/settings.local.json`,
`managed-settings.json` and `managed-settings.d/*.json`. `--settings`
files are not watched. A change counts once the file has been stable for
1 s; its own writes of the last 5 s are ignored; a deletion counts after
1.7 s. Every change runs the `ConfigChange` hook first (matchers
`user_settings`, `project_settings`, `local_settings`,
`policy_settings`); a blocking hook keeps the old settings, except for
policy settings, which cannot be blocked.

What applies live: permission rules (next tool call), the `env` block,
`outputStyle`, sandbox config, plugin hooks, command and agent filters,
MCP server lists, skill overrides; `model` very likely (inferred from the
code). Every settings change also clears the credential caches
(apiKeyHelper, AWS, GCP). Plain settings edits never ask for a restart.

Also watched: `~/.claude/keybindings.json` (reloads live) and
`~/.claude.json` (polled every second). Not watched: `.mcp.json` and
CLAUDE.md (read at session start and at the usual later points).

Credentials in Claude Code:

- `ANTHROPIC_API_KEY` exported in the shell is fixed for the life of the
  process: a new key needs a new `claude`. Since each `claude` is a new
  process started from a shell, a user simply starts it again.
- `apiKeyHelper`: cached for `CLAUDE_CODE_API_KEY_HELPER_TTL_MS`
  (default 5 min), refreshed in the background, run again on a 401.
- OAuth (`/login`): on a 401 the token cache is cleared and the keychain
  or `.credentials.json` read again; a `/login` or `/logout` in another
  session is adopted. Tokens refresh 5 min before they expire.
- Auto-updater: checks at start and every 30 min, installs in the
  background, and the running process keeps its version until restarted
  (`Update installed · Restart to update`).

## 2. What sxh does today

sxh splits Claude Code's single process in two: the `sxh` client and a
long-lived `sxh-daemon` that serves every session. Session settings
behave like Claude Code's. The daemon's own configuration and its
process environment are fixed when it starts, and the daemon outlives
the shell that started it.

- **Session settings files** (`~/.sxh/settings.json`,
  `.sxh/settings.json`, `.sxh/settings.local.json`, managed, and Claude
  Code's `.claude/settings*.json` network variables) are polled every
  second (internal/application/settings.go `SettingsPollInterval`),
  pass the `ConfigChange` hook, and publish `settings.changed`. Rules
  and modes apply at the next tool call, `model` and effort at the next
  model call, `env` and directories at the next turn, and the provider's
  base URL and key from a settings `env` at the next request
  (internal/application/netenv.go). An invalid file keeps its last valid
  version.
- **MCP config** (`~/.sxh.json`, `.mcp.json`, managed) is polled every
  2 s and reloads live (`extensions.reloaded`, reason `mcp_config`).
  Skills, commands and agents are watched with fsnotify.
- **Daemon-level settings** (`providers`, `daemon.*`, top-level
  `apiKeyHelper`, `customHeadersHelper`, `proxyAuthHelper`,
  `headerEnv`, `SXH_*` variables, `processWrapper`) are read once at
  daemon start (cmd/sxh-daemon/main.go `config.LoadRuntime`). Before
  OWN-101 nothing reported a later edit, except that `sxh config set`
  printed a reminder (or restarted with `--restart`). Since OWN-101 the
  daemon restarts itself when the settings keys among them change (see
  §6).
- **Keys**, in order: the provider's `apiKeyEnv` looked up in the
  session's environment (the daemon's process environment, then the
  key variables of the shell that started or resumed the session, then
  the settings `env` layers, re-read per request); `apiKeyHelper`; the
  key stored by `sxh auth set` (keychain, secret service or
  `~/.sxh/credentials.json`, 10 s cache). Since OWN-100 (below, §5 row
  2) the client sends its shell's provider key variables per session
  (`session.keys.set`, internal/application/sessionkeys.go), with the
  shell's base-URL variable (`ANTHROPIC_BASE_URL`); an endpoint the
  shell names gets no credential the shell did not send. A planned
  restart hands them to the next daemon; after a crash a session waits
  for them at most 10 s. Before, only a toolchain/locale allow-list was
  sent (internal/shellenv/env.go).
- **On a 401:** a helper or stored key is fetched again and the request
  retried once if it changed (internal/providers/keyfunc.go). Since
  OWN-101 row 6 a key from an environment variable does the same
  (helper and store asked again, one retry with a different key) before
  failing with `Invalid API key · Fix external API key`.
- **Settings change:** since OWN-101 row 5 every published
  `settings.changed` clears the apiKeyHelper, customHeadersHelper and
  stored-key caches (internal/application/keys.go
  `clearCredentialCaches`).
- **Shell key vs daemon key:** before OWN-100, at each interactive start
  the TUI compared salted hashes of its key variables with the daemon's
  and offered "Use this terminal's API keys?" (a daemon restart with
  them). The offer is gone: the session uses the shell's keys.
- **Daemon restart is a hand-over:** `sxh daemon restart` (or SIGHUP)
  re-executes the binary and passes on the sockets; clients stay
  attached, running turns get up to 30 s, then are suspended and resumed
  by the new daemon; background shells are adopted.
- **Versions:** before OWN-101, an interactive `sxh` restarted a daemon
  whose version was strictly older (cmd/sxh/tui.go `Upgrade`); a rebuilt
  binary with the same version, a newer daemon and `sxh daemon start`
  did not restart it, and there was no auto-updater: `sxh install`/`sxh
  update` replaced the binaries and said to run `sxh daemon restart`.
  Since OWN-101 see §6.

## 3. What a user must do today

| Change | What to do |
|---|---|
| permissions, mode, hooks, `model`, effort, `outputStyle`, directories, sandbox in user, project, local or managed settings | nothing: applies within about a second (next tool call, model call or turn) |
| `env` block in any settings file, including a provider key variable or base URL | nothing: next request or turn |
| MCP servers (`.mcp.json`, `~/.sxh.json`, managed) | nothing (about 2 s) |
| skills, commands, agents | nothing; `/reload-skills` only if a hook blocked the reload |
| key stored with `sxh auth set` / removed with `sxh auth remove` | nothing (within 10 s, at once after any settings change) |
| key rotated behind `apiKeyHelper` | nothing (after its TTL, at once on a 401 or after any settings change) |
| key exported in the shell (`ANTHROPIC_API_KEY`, `OPENAI_API_KEY`, a provider's `apiKeyEnv`) | start `sxh` (or resume the session) **from that shell**, as with a new `claude`: the session uses that shell's keys (OWN-100). Sessions without a terminal of yours (schedules) use the daemon's: `sxh daemon restart` from that shell |
| first key with no provider configured (provider auto-detected from the key: `sxh auth set`, an `apiKeyHelper`, `ANTHROPIC_API_KEY`/`ANTHROPIC_AUTH_TOKEN` in a settings `env`) | nothing: sxh-daemon looks every 10 s and restarts itself once no turn runs (`Provider key found · sxh-daemon restarting to apply`) |
| `providers.*` (`headerEnv` names included), `daemon.*`, top-level `apiKeyHelper`/`customHeadersHelper`/`proxyAuthHelper` in the user, flag or managed settings | nothing: sxh-daemon restarts itself about 2 s after the edit, once no turn runs; sessions and clients stay (`sxh-daemon settings changed (providers) · restarting to apply`). An edit that does not load is not applied. `sxh config set … --restart` restarts at once |
| the values of the variables `headerEnv` names, `SXH_*` variables, `processWrapper` | `sxh daemon restart` from a shell that has them (`processWrapper`: `sxh daemon stop`, then start). The variable a provider's `apiKeyEnv` names is a key: see "key exported in the shell" |
| new sxh binary installed (`sxh update`, `sxh install`, the auto-updater, a rebuild) | nothing for the daemon: it restarts onto the new binary once no turn runs (a rebuild with the same version too, never an older version), and every `sxh`, `sxh -p` and `sxh daemon start` restarts a daemon whose binary was replaced. The running `sxh` keeps its version: start it again (`Update installed · Restart to update`) |

`/clear`, `/resume` or a new session are never needed for any of these.
The simplest way to keep keys out of this table is `sxh auth set
<provider>` (or an `apiKeyHelper`): both change without a restart.

## 4. Ways to make it easier (recommendations)

In order of value for effort:

1. **Restart the daemon by itself when its own configuration changes.**
   The settings poll already sees every edit; when one touches
   `providers`, `daemon.*`, the top-level helpers or `headerEnv`, run
   the existing hand-over restart once no turn is running, and show a
   notice (`Daemon settings changed · restarted`). Low effort and low
   risk: the hand-over already keeps sessions and clients. (Later, the
   provider registry could be swapped in place without a restart; that
   is more work because turns run concurrently.)
2. **Self-updating daemon.** Report a build id (version plus binary
   hash or mtime) in `runtime.health`, and have every client path
   (`sxh`, `sxh -p`, `sxh daemon start`) restart a daemon built from a
   different binary than the installed one, not only an older version.
   The daemon can also watch its own executable and hand over to the new
   one when idle. This is Claude Code's "install in the background,
   restart to apply", done automatically. Low to medium effort; never
   downgrade a newer daemon from an older client.
3. **Re-read the key on a 401 for environment keys too.** Before
   failing, check the session's settings `env`, the stored key and the
   helper; if the TUI's shell has a different key, offer "Use this
   terminal's API keys?" there and then, not only at start. Low effort.
4. **Per-session keys from the launching shell.** Send the client's
   provider key variables as a session-scoped layer, so a key exported in
   the shell applies to sessions started from it, which is what a
   Claude Code user gets by starting `claude` again. Medium effort, and a
   security decision: the key must stay bound to that session and its
   provider origin. This removes the main trap ("I changed my key and
   nothing happened") without any restart.
5. Doc fixes made with this study: docs/config.md said Claude Code reads
   its settings once at start (it watches them); docs/configuration.md
   said a settings `env` key is read by each new session (it is read for
   every request).

Done for OWN-101 rows 2, 5 and 6 (branch `worktree-agent-keys`): 3
and 4 above as described in §2 and §3, plus the settings-change reset.

Owner decision, 2026-12-21 (OWN-100), on 4: **yes, per session**. A new
session takes the provider key variables of the shell that started it;
they apply to that session's requests to that provider only, never to
other sessions or to the model's shell commands.

Recommended next step: 1 and 2 together (one agent: daemon self-restart
on daemon-level settings change and on binary change), then 3; 4 after an
owner decision on its security model.

## 5. Differences from Claude Code and the owner's decision (OWN-101)

Compared 2026-12-21 (Claude Code code read in 2.1.337, strings checked
in 2.1.353; sxh at `dev` 20185d561):

| # | Area | Claude Code | sxh before OWN-101 |
|---|---|---|---|
| 1 | Settings that configure the program (`providers`, top-level `apiKeyHelper` and the other helpers, `headerEnv`, `daemon.*`) | one process: every setting applies live | read once at daemon start; an edit needs `sxh daemon restart`, silently |
| 2 | Key exported in the shell | each `claude` is a new process and reads its shell | the daemon outlives the shell: `sxh daemon restart` from it, or Yes to "Use this terminal's API keys?" at start |
| 3 | First key with no provider configured | picked up by the next `claude` | `sxh daemon restart` |
| 4 | Updates | check at start and every 30 min, install in the background, footer `Update installed · Restart to update` | no update check; `sxh update` replaces binaries; only an interactive `sxh` restarts a strictly older daemon |
| 5 | Credentials after a settings edit | every settings change clears the credential caches (apiKeyHelper, AWS, GCP) | no reset found; caches expire by TTL or on a 401 |
| 6 | A shell key refused with 401 | `Invalid API key · Fix external API key` (or `· Please run /login`) | a plain authentication error; stored key and helper not checked again |
| 7 | How edits are noticed | file events (chokidar), 1 s stable, own writes of the last 5 s ignored, 2 s poll fallback | 1 s poll; same visible result |

Matching already: permissions, mode, hooks, `model`, effort, output
style, sandbox and `env` blocks apply live; `ConfigChange` runs first
and can block; `apiKeyHelper` TTL, background refresh and 401 re-run;
`keybindings.json` reloads live. sxh does more: `.mcp.json` edits reload
while running, and an invalid file keeps its last valid version.

Owner decision, 2026-12-21: **align rows 1 to 6** ("Daemon settings
live, Per-session shell keys, Updates as Claude Code, Credentials and
errors, Record everything down"). Row 7 has no visible effect and stays.
Work split (no file owned twice):

- `worktree-agent-reload` (rows 1, 3, 4): the daemon restarts itself
  (existing hand-over) once no turn runs when a daemon-level setting or
  a first provider key changes, with a notice; Claude Code's updater
  (check at start and every 30 min, background install, `Update
  installed · Restart to update`, `DISABLE_AUTOUPDATER`,
  `autoUpdatesChannel`); a daemon running another binary than the
  installed one is restarted from every client path, never downgraded.
- `worktree-agent-keys` (rows 2, 5, 6): a new session takes the
  provider key variables of the shell that started it (OWN-100), for that
  session and provider only, never other sessions or the model's shell
  commands; every settings change clears the credential caches; a 401
  on a shell key checks the stored key and helper again and shows
  Claude Code's `Invalid API key · Fix external API key`.

## 6. Rows 1, 3 and 4 as built (OWN-101, `worktree-agent-reload`)

- **Row 1, daemon settings live.** sxh-daemon checks the files it reads
  its own keys from (user, flag settings file, managed and
  `managed-settings.d`) every second (cmd/sxh-daemon/autorestart.go).
  An edit counts once the files stayed the same for one check (Claude
  Code waits for 1 s of stability). The values of `providers`,
  `daemon`, `apiKeyHelper`, `customHeadersHelper` and
  `proxyAuthHelper` are compared as canonical JSON, so formatting and
  session keys never restart it. The configuration is loaded as the
  next daemon would (`config.LoadRuntime`): an edit that does not load
  is not applied (Claude Code keeps a file's last valid settings) and
  clients see `sxh-daemon settings have an error and didn't load · run
  sxh doctor`. Otherwise the daemon runs its hand-over restart once no
  turn runs and tells the clients first (`runtime.restarting`, shown on
  the TUI's notifications row). In-place reload was not chosen: the
  provider registry, the helpers and the `daemon` sections are captured
  by many services at start, while the hand-over already keeps sockets,
  sessions, turns and background shells, in about 0.2 s. No loop: the
  successor is told which change it was started for and never restarts
  for it again, and a failed hand-over is not retried for the same
  change. `SXH_DAEMON_AUTO_RESTART=0` turns it off. ConfigChange hooks
  are per session and do not gate the daemon's own restart.
- **Row 3, first provider key.** A daemon running the `unconfigured`
  placeholder also looks every 10 s, and on a file change, for a key the
  next daemon would detect (a key stored with `sxh auth set`, an
  `apiKeyHelper`, `ANTHROPIC_API_KEY` or `ANTHROPIC_AUTH_TOKEN` in a
  settings file's `env`), and restarts onto it.
- **Row 4, updates.** The interactive `sxh` of a release build runs
  Claude Code's auto-updater (internal/cli/autoupdate.go,
  internal/tui/app/autoupdate.go): at start and every 30 minutes, at
  most one check per 5 minutes per process, under a lock
  (`~/.sxh/update.lock`), installing both binaries; the footer reads
  `✔ Update installed · Restart to update` or `✘ Auto-update failed ·
  Run sxh doctor`, and `Checking for updates…` during a later check; a
  later successful check clears the failure line (Claude Code 2.1.353's
  fix). Off with `DISABLE_AUTOUPDATER`, `DISABLE_UPDATES` (also refuses
  `sxh update`), `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`,
  `autoUpdates: false` for a non-native install, and for any build
  without the release workflow's commit stamp (so no test or source
  build ever reaches the release site). `runtime.health` reports
  `build_id` and `executable`; every client path restarts a daemon whose
  binary file is another build, never onto an older version; and the
  daemon itself restarts onto a replaced binary once no turn runs.

