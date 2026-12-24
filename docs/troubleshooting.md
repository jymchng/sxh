# Troubleshooting sxh

Start with `sxh --help` for the available commands. If the terminal client
opens, enter `/doctor` to have the model health-check the setup and propose
fixes (the bundled skill, as in Claude Code). `sxh doctor` prints the local
checks: binaries, daemon connection and version, runtime directory,
providers, settings files and keybindings. For daemon
startup problems, look at `<data_dir>/daemon.log` (normally
`~/.sxh/daemon.log`). Versions up to 0.1.27 kept their files in the XDG
directories, which sxh no longer reads: if settings or sessions seem to
be gone after an upgrade, move them by hand
([commands](cc-parity/claude-storage.md#7-moving-from-the-xdg-directories-by-hand)).

## The command or daemon cannot be found

- Run `sxh version`. If the shell cannot find `sxh`, check that the install
  directory is on `PATH`; see [Installation](installation.md).
- The terminal client looks for `sxh-daemon` beside its own executable and
  then on `PATH`. If you built from source, keep both files in `bin/`, or put
  both on `PATH`.
- Run `sxh daemon status` and check the daemon log for startup errors. If you
  use a custom config or socket, use the same settings for the client and
  daemon. See [runtime directory and socket configuration](daemon-settings.md#runtime-directory).

If the log reports a refused runtime directory, it includes the path and
reason. sxh tries other candidates; if all fail, check their ownership,
permissions and path lengths as described in the runtime directory reference.
`sxh doctor` also reports runtime directory refusals when the daemon is running.

## A key works in my shell but sxh says it is missing

A session uses the provider key variables of the shell that started (or
resumed) it, as a new Claude Code reads its shell, then sxh-daemon's own
environment, then `apiKeyHelper` and the key stored with
`sxh auth set`. So after exporting a new key, start `sxh` again from
that shell (or `/resume` the session there): no daemon restart. Check
with `/status` (the key the current session uses) or `sxh auth status`
(where each provider's key comes from, and whether your shell's value
is the daemon's). When it is still missing:

- the provider's key variable may not be the one you exported:
  `sxh daemon env` lists the variables the configuration names;
- the shell key is not sent from inside an sxh session (a command the
  model runs, or a shell with `SXH_SESSION_ID`, `SXHCODE` or
  `CLAUDECODE` set), from a detached `sxh -p` (it warns `this shell's
  API keys are not used for the session`) or with `--no-shell-env`;
- the session's settings `env` may set the variable (it wins over the
  shell), or point the provider at another endpoint (the shell key is
  then withheld);
- your shell may set `ANTHROPIC_BASE_URL` to another endpoint than the
  daemon's: the session then goes there, and sends only the credentials
  your shell has (the daemon's key and a key stored for another endpoint
  are not sent there). Export the key too, or unset the base URL;
- for sessions without a terminal of yours (schedules, a remote
  client), run `sxh daemon restart` in the shell that has the key: it
  carries the provider key variables of that shell (and only those) to
  the daemon's own environment; sessions stay open;
- or store the key once with `sxh auth set <provider>` (Keychain,
  secret service or `~/.sxh/credentials.json`): the daemon reads it at
  the next request, no restart needed. A variable from the shell or the
  daemon's environment still wins over the stored key.

When the endpoint refuses a key from a variable (`Invalid API key · Fix
external API key`), sxh first asks `apiKeyHelper` and the store again
and retries once with a different key; fix or unset the variable.
A message such as `Invalid API key · Fix external API key · Invalid
X-Api-Key header value from GATEWAY_API_KEY: it contains a line break
at character 41 (…)` means the value itself cannot be sent (a line
break, a NUL, a typographic quote or another character pasted with it):
the request was not sent; export the value again without it.
See [API keys and the daemon](configuration.md#api-keys-and-the-daemon).

## The agent cannot answer a prompt

If no provider is configured, sxh starts but cannot answer. Describe a provider in
`~/.sxh/settings.json` ([guide](configuration.md#providers)) or export `ANTHROPIC_API_KEY` or `OPENAI_API_KEY`
in the shell that starts the daemon. A configured provider takes precedence
over those automatic choices. Or store a key with `sxh auth set anthropic` (or `openai`). Run
`sxh doctor` to check the settings files and keys. After an edit of the
providers, or a key stored with `sxh auth set`, sxh-daemon restarts
itself once no turn runs (a key exported in a shell needs `sxh daemon
restart` from that shell). Sessions are kept.

A configured provider's key is read from the shell that starts the
session: `GATEWAY_API_KEY=... sxh` uses that key for that session, as
Claude Code would. Choosing the provider itself (a provider detected
from `ANTHROPIC_API_KEY` or `OPENAI_API_KEY` when none is configured)
happens when the daemon starts: `ANTHROPIC_API_KEY=... sxh daemon
restart` gives the daemon the key and the provider.
See
[Getting started](getting-started.md#configure-a-compatible-endpoint) and
[Providers](providers.md) for endpoint and model settings.

## A prompt is waiting for approval

Interactive sessions show permission requests in the terminal client. Review
the requested action and respond there. In headless mode, exit status 11 means
an approval is pending; it does not mean the requested action succeeded. See
[Permissions](permissions.md) for policy and approval details.

## Agent teams: no teammate starts, or no pane opens

- The lead starts plain subagents instead of teammates: agent teams
  are off. Start `sxh --agent-teams`, or set
  `CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=1`
  ([Agent teams](getting-started.md#agent-teams)). `sxh -p` has no
  teams.
- A teammate shows in the lead's session and not in a pane of its own:
  `teammateMode` is `in-process` (the default), or the pane could not be
  opened. `tmux` needs sxh to run inside tmux; `iterm2` needs iTerm2,
  its Python API turned on and the `it2` command. The notice in the
  lead's session says which. The teammate runs either way.
- A teammate pane was closed by hand: the teammate still runs in
  sxh-daemon. Select its row in the agent panel (`↓`, then Enter), or run
  `sxh attach <teammate session id>`.

## A session seems missing

Run `sxh session list` to see sessions, or use `sxh -c` from the project
directory to continue the most recent session there. Use `sxh --resume <id>`
to reattach to a specific session. Sessions belong to the daemon, not the
terminal window; check that the client is connecting to the intended daemon
and data directory if the expected session is absent.

## A skill does not appear

Check its directory and `SKILL.md` filename, workspace trust, whether
extensions are enabled, and whether another skill shadows its name. Run
`/reload-skills` in the session after editing it. The
[skill discovery checklist](adding-skills.md#check-discovery) explains the
visibility flags and how to inspect discovery problems.

## Attach a profile to a lag report

When sxh feels slow (a slow start, a lagging screen, a busy daemon), a
profile of the slow run shows where the time goes. The switches below
are for this only: unset, sxh behaves as usual. They are removed from
the environment of the processes sxh starts, so each file is written by
the one process it was given to.

- **The terminal client or a `-p` run.** Run it with a CPU profile and,
  for stalls, an execution trace; both files are written when it exits:

  ```sh
  SXH_CPUPROFILE=/tmp/sxh-cpu.prof SXH_TRACE=/tmp/sxh-trace.out sxh
  ```

- **The daemon, from its start.** Stop it, then start it by hand with
  the same variables; the files are written when it stops
  (`sxh daemon stop`):

  ```sh
  sxh daemon stop
  SXH_CPUPROFILE=/tmp/sxhd-cpu.prof sxh-daemon &
  ```

- **The daemon, while it runs** (off by default). Start it with
  `SXH_PPROF_SOCKET` set to an absolute path: it then serves its profiles
  on that Unix socket, which only your user can open (no TCP port).
  Take a 30-second CPU profile while the lag happens, or a goroutine
  dump:

  ```sh
  SXH_PPROF_SOCKET=/tmp/sxhd-pprof.sock sxh-daemon &
  curl --unix-socket /tmp/sxhd-pprof.sock -o /tmp/sxhd-cpu.prof 'http://sxh/debug/pprof/profile?seconds=30'
  curl --unix-socket /tmp/sxhd-pprof.sock -o /tmp/sxhd-goroutines.txt 'http://sxh/debug/pprof/goroutine?debug=2'
  ```

  `trace?seconds=N`, `heap`, `allocs`, `block` and `mutex` work the
  same way. A process runs one CPU profile at a time: on a daemon
  started with `SXH_CPUPROFILE` too, `profile` answers "cpu profiling
  already in use".

Look at a profile with `go tool pprof -top /tmp/sxh-cpu.prof` (or `-http
:8080` for a browser view) and at a trace with `go tool trace`. Attach
the files to the report with the sxh version (`sxh --version`), what
you did, and roughly when the lag happened. Profiles hold function
names and timings, not your prompts or files; a goroutine dump
(`debug=2`) can show paths and arguments, so look through it before
sharing it.

## Collect useful details

When reporting a problem, include the sxh version, operating system, the
command or action, the observed error, and the relevant `sxh doctor` output or
daemon log excerpt. Review the excerpt before sharing it and remove API keys,
tokens, private paths or other sensitive information.
