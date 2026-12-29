# Protocol: the local shell

Area SHELL-1. sxh runs the model's shell commands on the user's machine: the
daemon runs there, and `Bash` runs each command in the session's
workspace. This page describes how a command runs (the shell, its snapshot,
the working directory, the environment, timeouts and long output) and the
methods and events around it.

Related pages: [turns](turns.md) for `tool.output`, [processes](processes.md)
for background commands and `tool.background`, [workspace](workspace.md) for
roots and the user `!` shell, [permissions](permissions.md) for approvals,
[sandbox](sandbox.md) for the command sandbox.

Feature strings (`runtime.capabilities.features`):

| Feature | Meaning |
|---|---|
| `bash_edit_diff` | `Bash` results carry `bashEditDiff` (setting `bashEditDiffEnabled`) |
| `shell_user` | commands run in the user's shell (bash or zsh), not `/bin/sh` |
| `shell_snapshot` | the shell snapshot, `shell.status`, `shell.snapshot.refresh` |
| `shell_cwd` | the working directory carries over between commands; `session.cwd.set`, `shell.cwd_changed` |
| `shell_call_timeout` | `Bash` accepts `timeout` (ms) |
| `shell_description` | `Bash` accepts `description`; it is in approvals, `tool.output` and exit notices |
| `shell_launch_env` | `session.create` accepts `env`; `session.env.set`, `shell.env_changed` |
| `shell_output_file` | output above the limit is saved to a file the model is told about |
| `session_move` | `session.move` (the whole session moves; `/cd`) |
| `shell_one_stream` | stdout and stderr of a command share one pipe: one stream in the order written ("Result text", "`tool.output` metadata") |
| `session_child_env` | `session.child_env` |
| `cd_rules` | `session.move` obeys the `Cd` permission rules ([permissions](permissions.md#cd-rules)) |

## The `Bash` tool

```
{
  command: string,              // required
  timeout?: integer,            // milliseconds; default tools.shell_timeout, at most tools.shell_max_timeout
  description?: string,         // short active-voice summary, shown to the user (at most 200 bytes are kept)
  run_in_background?: boolean,  // see processes.md
  dangerously_disable_sandbox?: boolean  // only while the sandbox is active; see sandbox.md
}
```

Result data (in the tool result's `data`, and `exit_code` on the durable
`tool.execution.*` events):

| Field | Meaning |
|---|---|
| `exit_code`, `timed_out` | as before; a command ended by a signal reports 128+signal (143 for SIGTERM); a command stopped at its timeout reports 143 |
| `return_code_interpretation` | what an exit code that is no failure means (`No matches found`); see "Result text" |
| `timeout_ms` | the timeout that applied |
| `timeout_clamped` | `true` when the requested timeout was above the maximum (for clients: the model is not told, as in Claude Code) |
| `description` | the call's description, when given |
| `cwd` | the working directory after the command (where the next one starts) |
| `cwd_reset` | `true` when the directory was reset to the primary root |
| `truncated`, `output_bytes`, `output_file` | set when the output was longer than the limit |
| `sandboxed`, `sandbox_blocked_hosts`, `sandbox_note` | the command sandbox ([sandbox](sandbox.md)); `sandbox_note` (why a command ran outside the sandbox) is for clients only |

### Result text

The model-facing text of a result is Claude Code 2.1.337's Bash result
(`tools.CommandText`).

- The output is one stream: stdout and stderr share one pipe, so they read
  in the order the command wrote them (Claude Code's Bash tool writes both
  to one file). There is no `--- stderr ---` marker. Feature
  `shell_one_stream`.
- A command that succeeds: its output without its leading blank lines and
  trailing white space (the indentation of the first line is kept), then
  `Shell cwd was reset to <dir>` when the working directory was reset (see
  "Working directory"), then the sandbox's refusals as Claude Code's block:
  ```
  <sandbox_violations>
  deny network-outbound example.com:443 (host is not on the allow list)
  </sandbox_violations>
  ```
  (`host is on the deny list` for a host a denied entry matches).
- A command that fails (`is_error`): `Exit code <N>` on the first line,
  `Command timed out after <timeout>` on the next when it was stopped at its
  timeout (`300ms`, `45s`, `1m 30s`, `2m 0s`), then the output as written
  and the `<sandbox_violations>` block, without trailing white space. A
  failure has no `Shell cwd was reset` line (Claude Code leaves it out). A
  command that failed without output is `Exit code <N>` alone: an error
  result is never empty. A command that kills its own shell (`pkill -f` with words of
  its own command line) ends with exit code 143 and no output; it is not a
  timeout.
- Exit code 1 of `grep`, `rg`, `egrep`, `fgrep`, `find`, `diff`, `test`, `[`,
  `git grep` and `git diff` is no failure, when that command is the last of
  the line (after `;`, `|`, `||`, `&&`, `&` or a newline outside quotes): the
  result is not an error, its text is the output, and
  `return_code_interpretation` says what the code means (`No matches found`,
  `Some directories were inaccessible`, `Files differ`, `Condition is
  false`).
- Nothing else is added, as in Claude Code: a command that ran outside the
  sandbox (excluded, `dangerously_disable_sandbox`, sandbox not available)
  and a timeout reduced to the maximum are told to clients only
  (`sandbox_note`, `timeout_clamped`). Daemons before TOOL-87 ended the text
  with bracketed notes (`[cwd reset to …]`, `[sandbox: …]`, `[not sandboxed:
  …]`, `[the requested timeout was reduced …]`).
- With `sandbox.fail_if_unavailable` and no sandbox, a command is refused
  with Claude Code's text: `Sandbox is required
  (sandbox.fail_if_unavailable) and stopped being available in this session:
  <reason>. The command was refused, and so is a request to run it outside
  the sandbox (dangerously_disable_sandbox): do not retry it that way. Only
  commands the user runs themselves with the ``!`` prefix, and commands their
  settings exclude from the sandbox, still run.` Commands that
  `sandbox.excluded_commands` matches still run.

A result without any text is not sent to a model as it is, whatever the tool:
the agent loop gives a failed call the text `Command failed with no output`,
and the provider adapters send that text for an empty error result of a
stored history and `(<tool> completed with no output)` for an empty success
(Claude Code's texts). The Anthropic API rejects an empty `tool_result` with
`is_error`. The text of a stored command result without one is rebuilt from
its `exit_code`, `timed_out` and `timeout_ms`.

### Shell

The shell is `tools.shell` when configured (`SXH_SHELL`, or Claude Code's
`CLAUDE_CODE_SHELL` when it names bash or zsh). Otherwise it is `$SHELL` of the
daemon when that is bash or zsh, else bash, else `/bin/sh`. With bash or zsh,
bash syntax such as `[[ ]]`, arrays, `source` and `set -o pipefail` works; it
does not under `/bin/sh` where that is dash.

Each command runs as `<shell> -c <script>`, in its own process group, with no
stdin. The script sources the snapshot, exports the session's environment,
and passes the command to `eval`. The command's exit status is the shell's.

### Shell snapshot

At start the daemon runs the user's shell once as a login, interactive shell
with no terminal and no stdin, and captures into
`<data_dir>/shell-snapshots/snapshot-<shell>-<uid>.sh` (mode 0600):

- the shell functions, except completion helpers whose name starts with one
  underscore and the hook for a missing command
  (`command_not_found_handle`, zsh's `command_not_found_handler`): the
  shell reports a missing command itself
  (`/bin/bash: line 1: x: command not found`);
- the aliases;
- the shell options (`shopt` in bash, `setopt` in zsh);
- the environment variables the rc files set or changed, `PATH` included.

Every command sources this file first, so `nvm`, `pyenv`, `conda` and the
user's aliases and functions work as they do in a terminal.

- **Bounded.** One start of the shell is limited by
  `tools.shell_snapshot_timeout` (default 10 s); at the limit its whole
  process group is killed. A tool call never runs the user's rc files itself.
  While the first capture is still running, a command waits for it for at
  most that timeout and then runs without a snapshot.
- **Fallback.** If the interactive shell fails or times out, the daemon tries
  a login shell that is not interactive. If that fails too, commands run
  without a snapshot (`state: "failed"`, with the reason in `error`). A
  captured file is sourced once as a check before it is used.
- **Refresh.** The snapshot is captured again when it is older than
  `tools.shell_snapshot_ttl` (default 24 h), when an rc file (`~/.bashrc`,
  `~/.bash_profile`, `~/.profile`, `~/.zshrc`, …) is newer than it, or on
  `shell.snapshot.refresh`. The old file keeps being used while the new one
  is captured. A snapshot left by an earlier daemon run is reused.
- **Off.** `tools.shell_snapshot: false` (or `SXH_SHELL_SNAPSHOT=0`) switches
  it off. There is no snapshot for a shell that is neither bash nor zsh
  (`state: "unsupported"`).

zsh support is implemented and not tested: the test machine has no zsh.

### Working directory

A session has one working directory for its shell commands. It starts at the
primary workspace root.

- A `cd` in a foreground `Bash` call carries over to the next call,
  when the command ends inside the session's roots (the primary root, the
  roots added with `session.add_dir`, and configured additional directories).
  Symbolic links are resolved first, so a link cannot lead out of the roots.
- When the command ends outside the roots, the directory is reset to the
  primary root and the result of a successful command ends with
  `Shell cwd was reset to <root>` (Claude Code's text; a failed command's
  result does not say it, as in Claude Code). `cwd_reset` is set either way.
- When the stored directory no longer exists, or is outside the roots since a
  root was removed, the next command starts in the primary root and its
  result says so the same way.
- Environment variables, shell options and functions defined by a command do
  **not** carry over.
- A command that is killed (timeout, cancellation), that replaces the shell
  with `exec`, or that moved to the background leaves the directory as it
  was. `run_in_background` commands start in the current directory and never
  move it.
- The user `!` shell (`session.shell`) shares the directory: `!cd pkg` moves
  it for the model's commands too.
- With `CLAUDE_BASH_MAINTAIN_PROJECT_WORKING_DIR` true in the session's
  environment the directory goes back to the primary root after every
  command (`cwd_reset`), as in Claude Code.

The directory is stored in the session configuration as `shell.cwd` (absent
at the primary root), so it survives a daemon restart, and `session.get`
shows it under `config`. `session.configure` cannot set it.

### Environment

A command's environment is built from these layers. A later layer wins:

1. the daemon's environment;
2. what the shell snapshot exports;
3. the session's **launch environment** (below);
4. entries from registered providers (`Services.RegisterShellEnvProvider`),
   among them the session's variables Claude Code 2.1.341 sets for its Bash
   commands (ENV-02), each under its Claude Code name and its `SXH_` name:
   `CLAUDE_CODE_SESSION_ID` (the main session's id for a subagent),
   `CLAUDECODE`/`SXHCODE=1`, `CLAUDE_CODE_ENTRYPOINT` (`cli`, or `sdk-cli`
   for -p and SDK sessions), `AI_AGENT=sxh_<version, dots as
   dashes>_agent`, `SXH_VERSION`, `CLAUDE_CODE_CHILD_SESSION=1`,
   `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_PID` (sxh-daemon's pid),
   `CLAUDE_EFFORT`, the session's effective effort level when one applies
   (AGENT-19), `CLAUDE_CODE_EXECPATH` (the sxh binary), `GIT_EDITOR=true`,
   `COREPACK_ENABLE_AUTO_PIN=0` and `NoDefaultCurrentDirectoryInExePath=1`;
   and the exports of a SessionStart hook's `CLAUDE_ENV_FILE`;
5. the settings `env` map (`ShellConfig.ExtraEnv`), for `Bash`.

Layers 3 to 5 are exported again after the snapshot is sourced, so the rc
files cannot override them.

### Launch environment

In a terminal, a command sees the environment of the shell that started the
program: inside an activated virtualenv, `python` is that virtualenv's. The
sxh daemon may have been started elsewhere, so a client can pass its launch
environment for a session:

- `session.create` accepts `env: {NAME: value, …}`;
- `session.env.set` replaces it later (for example when a client resumes a
  session from another terminal).

Rules:

- **Role.** Setting an environment needs the **approver** role: the transport
  role for `session.create`, the attachment role for `session.env.set`. A
  `PATH` chosen by a weaker client would change what the commands an approver
  allows actually run. A request from a weaker client fails with `-32004`.
- **Allow-list.** Only allow-listed names are stored: `PATH`, `VIRTUAL_ENV`,
  `CONDA_PREFIX`, `CONDA_DEFAULT_ENV`, `NVM_DIR`, `NVM_BIN`, `PYENV_ROOT`,
  `PYENV_VERSION`, `GOPATH`, `GOROOT`, `JAVA_HOME`, `CARGO_HOME`,
  `RUSTUP_HOME`, `LANG`, `LC_*`, `TZ`, `TERM`, `SSH_AUTH_SOCK`, `DISPLAY`,
  `AWS_PROFILE`, `KUBECONFIG` and similar selectors, and `MCP_TIMEOUT`,
  `MCP_TOOL_TIMEOUT` and `ENABLE_TOOL_SEARCH`, which also set the session's
  MCP limits and tool search in place of the daemon's. `shell.status` returns
  the full list as `env_allow`; `tools.shell_env_allow` extends it. Other
  names are dropped and reported (`ignored` of `session.env.set`).
- **Refused.** Names that change what a program loads or what a shell runs at
  start fail the whole request with `-32602`: `LD_*`, `DYLD_*`, `BASH_ENV`,
  `ENV`, `PROMPT_COMMAND`, `BASH_FUNC_*`, `SHELLOPTS`, `BASHOPTS`, `IFS`,
  `PS4`, `CDPATH`, `ZDOTDIR`, `HOME`, `SHELL`, `NODE_OPTIONS`,
  `PYTHONSTARTUP`, `PERL5OPT`, `RUBYOPT`, `JAVA_TOOL_OPTIONS`, `GIT_SSH*`,
  `GIT_CONFIG_*`, `EDITOR`, `PAGER`, `GOFLAGS`, `SXH_*` and similar. The
  configuration cannot allow them.
- **PATH.** Empty and relative `PATH` entries are removed.
- **Limits.** At most 64 variables, 16 KiB per value, 64 KiB in total.
- **Storage.** The environment is stored in the session configuration as
  `shell.env` (a JSON object).
- **Redaction.** Wherever a `Session` is returned (`session.get`,
  `session.list`, the result of `session.create`, …), `config["shell.env"]`
  has every value replaced by `"<redacted>"`, names kept, for every caller.
  `shell.status` gives the values only to a caller with the approver role on
  the connection and on its attachment to the session, and names with
  `"<redacted>"` to everyone else. `shell.env_changed` carries names only. `session.configure`
  cannot set it. A subagent or fork without its own uses its parent's.

The SDK's `client.LaunchEnv(os.Environ())` picks the allow-listed variables,
so a launcher sends nothing else.

#### The `sxh` launcher

`sxh` (TUI, `--linear` and `-p`) passes its own environment to the session it
runs, as Claude Code's Bash tool inherits the shell that started it
(`cmd/sxh/launchenv.go`):

- **When.** After the session is chosen: a new session, `-c`, `-r`,
  `--fork-session` and `-w` alike, before the run attaches. A resumed
  session takes the environment of the shell that resumes it (an
  identical environment changes nothing and emits no event).
- **What.** The variables of `os.Environ()` on the daemon's allow-list as
  `shell.status` reports it (`env_allow`, so `tools.shell_env_allow` names
  are included; the built-in list when `shell.status` fails), with empty
  values, refused names and relative `PATH` entries dropped, and cut to the
  limits above (`PATH` first, then by name), so the request cannot fail
  on size (`shellenv.LaunchEnvFor`).
- **How.** `session.attach` as approver with the run's client id, then
  `session.env.set`. The run's own attach replaces that attachment with
  its `--role`.
- **Who.** Only with `--role approver` (the default): a controller or
  observer cannot set a session's environment, and sends nothing.
- **Opt out.** `--no-shell-env` sends nothing; the session keeps the
  environment it had (or none: the daemon's).
- **Older daemons** without `shell_launch_env` get nothing and no warning.
  Any other failure is a warning on stderr
  (`sxh: warning: the session's commands do not get this shell's environment: …`);
  the session still starts.

The values are not echoed anywhere by the launcher. The redaction rules
above apply unchanged: session records show `<redacted>`, `shell.status`
gives values only to approvers.

Sessions created inside a running TUI get the same environment: a task
dispatched from the hub and the session `/clear` starts both receive the
launcher's environment (`daemonlink.ApplyLaunchEnv`, the same allow-list,
limits and approver rule) before their first turn, unless the run passed
`--no-shell-env` or attached below approver. A failure is a toast; the
session still runs with the daemon's environment. The `sxh session create`
CLI subcommand sends none.

### Timeout

`tools.shell_timeout` (default 2 minutes) is the default for one command.
The model can pass `timeout` in milliseconds, up to `tools.shell_max_timeout`
(default 10 minutes). A larger value is reduced to the maximum without a
word to the model, as in Claude Code (`timeout_clamped` tells clients).
`BASH_DEFAULT_TIMEOUT_MS` and `BASH_MAX_TIMEOUT_MS` in the session's
environment (the `env` of its settings files, then the daemon's own)
replace the two, as in Claude Code; the maximum is never below the
default.

At the timeout the command is stopped as Claude Code 2.1.337 stops it: its
process group gets SIGTERM, then SIGKILL after 1.5 seconds for what is left
of it. The result reports exit code 143 whatever the command did with the
SIGTERM, and says so under the exit code, in Claude Code's words:
`Exit code 143`, `Command timed out after 1m 30s`, then the output written
before the stop (what the command writes once it got SIGTERM, a trap's
output say, is not part of the result: Claude Code makes the result when
the stop begins). Output the command wrote before the stop is kept even when
sxh had not read it from the pipe yet: the stop drains the pipes, then cuts. A cancelled command (the turn interrupted) is stopped the
same way. By default (Claude Code's rule) the command is moved to the background at
its timeout instead, unless its first word is `sleep`; this follows the
call's own timeout, and a negative `processes.auto_background_after` turns
it off (see [processes](processes.md)).

### Description

`description` is stored with the call (the `tool_call` item's `arguments`).
It appears:

- in approval requests, inside `input` (`permission.requested`,
  `permission.list`); `resource` and `summary` stay the command;
- in every `tool.output` event of the call;
- as the `name` of the process record when the command runs in the
  background, and in the exit notice the model receives:
  `Background command "<description>" completed (exit code N).`

### Long output

`tools.shell_output_limit` (default 30000) is the number of bytes of output
the model sees. The session's `bashOutputMaxChars` setting (kept between
4000 and 128000) replaces it, else `BASH_MAX_OUTPUT_LENGTH` in the
session's environment (at most 150000). Past it:

- all output (stdout and stderr, one stream) is written to
  `<data_dir>/projects/<slug>/<session_id>/tool-results/<call_id>.log`
  (mode 0600; `<slug>` is the workspace path with every character that is
  not a letter or a digit replaced by `-`);
- the model gets Claude Code 2.1.339's `<persisted-output>` block:
  `Output too large (<size>). Full output saved to: <path>`, a blank
  line, `Preview (first 2KB):`, the first 2000 characters cut at a line
  end, and `...` (angle brackets in the preview are escaped with a
  backslash, and a note says so). When the file
  could not be written whole (over 256 MiB, or a write error), the model
  gets the first two thirds of the limit, a note and the last third, as
  before (TOOL-30);
- the result data carries `truncated: true`, `output_bytes` and
  `output_file`.

The model reads more of the file with `Read` (a session's own saved
output is readable without a prompt) or shell commands (`grep`, `sed -n`,
`tail`). The files of a session are removed when it is archived; files older
than 7 days are removed at daemon start. One file holds at most 256 MiB.

## `tool.output` metadata

Every `tool.output` event of an `Bash` call also carries:

| Field | Meaning |
|---|---|
| `cwd` | the directory the command started in |
| `timeout_ms` | the timeout that applies |
| `description` | the call's description, when given |
| `sandboxed` | `true` when the command runs inside the sandbox |

`stream` is always `"stdout"` for the model's commands (feature
`shell_one_stream`): stdout and stderr share one pipe and arrive in the order
written. Daemons without the feature send stderr chunks with
`stream: "stderr"`.

These events have an empty `chunk`:

- the first, with `started: true` and `command`, sent before any output;
- with feature `tool_output_process_id`, one with `process_id` once the
  command runs: the id of its process, which it keeps if it moves to the
  background (`process.started` then names the same id). `sxh -p
  --output-format stream-json` names by it the task of a command that runs
  in the foreground for three seconds (`system/task_started` with
  `is_backgrounded: false`, as Claude Code 2.1.358);
- the last, with `done: true`, the final `cwd` and `exit_code` (or
  `backgrounded: true` and `process_id`).

Complete lines that arrive together share one event of at most 4 KiB.

## Client rendering of shell calls

What a client (the TUI tool row, stream PART-R in `internal/tui/transcript`)
has to show an `Bash` call. Every field below is set by the daemon
today.

From the call's arguments (the `tool_call` item and `permission.requested`
`input`):

| Field | Render |
|---|---|
| `command` | the row's subject, as now |
| `description` | the call's one-line intent: in the approval prompt above the command (PERM-01, Claude Code's intent line), and as the row's label when set; background task rows and the exit notice already use it |
| `timeout` | the requested timeout (ms). Show it only when the call asked for one; prefer the effective `timeout_ms` below |
| `run_in_background` | the row says the command runs in the background |
| `dangerously_disable_sandbox` (or `dangerouslyDisableSandbox`) | the approval prompt says the command runs **outside the sandbox** |

From `tool.output` events of the call (first event: `started: true`,
`command`; last event: `done: true`):

| Field | Render |
|---|---|
| `cwd` | the directory the command started in. Show it when it is not the session's primary root (the TUI knows the root from the session), e.g. a dim `in <path>` after the command |
| `timeout_ms` | the timeout that applies, while the command runs, e.g. `timeout 2m` beside the running spinner |
| `description` | as above |
| `sandboxed` | `true`: a small sandbox marker on the row |
| last event `cwd`, `exit_code` | the final directory and exit code; `backgrounded: true` with `process_id` when it moved to the background |

From the tool result `data` (`tool.execution.completed`, the result item):

| Field | Render |
|---|---|
| `exit_code`, `timed_out` | a failed command's text starts with `Exit code <N>` (then `Command timed out after …`); a client shows the text and adds neither. For results of older daemons, whose text has no such lines: `Exit code <N>` from `exit_code` and `Timed out after <timeout_ms>` from `timed_out` |
| `return_code_interpretation` | shown in place of `(No output)` for a command without output |
| `timeout_clamped` | a note: the requested timeout was reduced to the maximum |
| `cwd`, `cwd_reset` | with `cwd_reset`, a line `Shell cwd was reset to <cwd>` (Claude Code's wording) under the result; the same last line of a successful command's text is hidden |
| `truncated`, `output_bytes`, `output_file` | `… <N> bytes, full output in <output_file>` |
| `sandboxed`, `sandbox_blocked_hosts`, `sandbox_note` | blocked hosts as a note (`network access to <hosts> blocked by the sandbox`); `sandbox_note` as `not sandboxed: <note>` |

The model-visible text of a successful command ends with Claude Code's notes
(`Shell cwd was reset to …`, the `<sandbox_violations>` block); older
daemons ended it with bracketed notes (`[cwd reset to …]`, `[sandbox: …]`,
`[command timed out]`). A client that renders the fields above may hide
those trailing lines; the TUI does.

### Changed files (`bashEditDiff`)

With the settings key `bashEditDiffEnabled` (Claude Code 2.1.337) on, a
foreground `Bash` call in a git repository
records the working-tree changes the command made. The daemon writes the
working tree (tracked and untracked files, ignored files left out) as a tree
object through a temporary index before and after the command, so the
repository's own index is not touched, and compares the two. When anything
changed, the result data and the `tool_result` item carry:

```json
"bashEditDiff": {
  "files": [{"filePath": "/abs/a.txt", "hunks": [{"oldStart": 1, "oldLines": 1, "newStart": 1, "newLines": 2, "lines": ["-x", "+one", "+two"]}], "created": true, "deleted": true}],
  "moreFiles": 0,
  "changedFiles": ["/abs/a.txt"],
  "changedLines": [{"added": 2, "removed": 1}],
  "createdFiles": [], "deletedFiles": [],
  "unavailable": true,
  "shared": true,
  "skipped": true
}
```

`changedFiles` lists every changed file (absolute paths, at most 200) and
`changedLines` its line counts at the same index (`null` for a binary file);
`files` holds the diffs of at most 5 of them within 400 lines and 64000
characters, `moreFiles` the count of changed files not shown. `unavailable`
says the tree could not be snapshotted (no `files` then); a repository
tracking more than 300000 files is not diffed. The diff is for clients and
for PostToolUse hooks (`tool_response.bashEditDiff`); the model does not see
it.

Three cases follow Claude Code 2.1.337:

- `skipped`: the whole command is one plain git command that moves the
  working tree (`git`, optionally after `sudo`, then `checkout`, `switch`,
  `stash`, `pull`, `merge`, `rebase`, `reset`, `restore`, `clean`,
  `cherry-pick` or `revert`, then at most 16 arguments that start with a
  letter, a digit or one of `._/@~^`). No snapshot is taken and the result
  carries `{"files": [], "moreFiles": 0, "skipped": true}`; a failed one
  carries no `bashEditDiff`. A git step inside a longer command, or one
  with an option (`git checkout -b x`), is diffed as any command.
- `shared`: another diffed foreground `Bash` call ran in the same
  repository while this one did, so a change made by either may be in
  either diff. Both results carry `"shared": true`, with their diff or,
  when the call saw no change, as `{"files": [], "moreFiles": 0,
  "shared": true}`. A skipped command counts as running but is never
  marked itself.
- A command moved to the background, and one that was interrupted, carry
  no `bashEditDiff`.

Enablement, as Claude Code's: the environment variable
`CLAUDE_CODE_BASH_EDIT_DIFF` (true or false) wins; a `false` in any settings
scope turns it off; a `true` from the user, flag (`--settings`), profile or
managed settings turns it on; otherwise it is on only in the `auto` and
`bypassPermissions` permission modes. A `true` in project or local settings
alone does not turn it on.

## Methods

| Method | Transport role | Attachment role |
|---|---|---|
| `shell.status` | — | — (read) |
| `shell.snapshot.refresh` | controller | — |
| `session.env.set` | — | approver (`session_id`) |
| `session.cwd.set` | — | controller (`session_id`) |
| `session.move` | — | approver (`session_id`) |
| `session.child_env` | — | — (read) |
| `session.create` with `env` | approver | — |

### `shell.status`

Params: `{session_id?}`.

Result:

```
{
  shell: {path, kind: "bash" | "zsh" | "sh"},
  snapshot: {
    state: "disabled" | "unsupported" | "pending" | "capturing" | "ready" | "failed",
    path?, mode?: "interactive" | "login", captured_at?, duration_ms?,
    functions, aliases, exports,
    error?,          // why the latest capture failed
    refreshing?      // a newer capture is running
  },
  default_timeout_ms, max_timeout_ms, output_limit,
  env_allow: [string],
  key_env: [string],   // feature session_keys: the names session.keys.set takes (key, header and base-URL variables)
  // with session_id:
  session_id, cwd, primary, env: {NAME: value}
}
```

`env` is the launch environment that applies to the session (its own, or its
nearest ancestor's). Below the approver role each value is `"<redacted>"`.

### `shell.snapshot.refresh`

Params: none. Captures the snapshot again, waits for the outcome (bounded by
the snapshot timeout) and returns the `shell.status` result without the
session fields. When the capture fails and an older snapshot exists, the
older one stays in use and `snapshot.error` says why.

### `session.env.set`

Params: `{session_id, env: {NAME: value}}`. Replaces the session's launch
environment; an empty `env` clears it. Result:
`{session_id, env, ignored: [string]}`. Errors: `-32602` for a refused or
malformed variable, `-32004` without the approver role, `-32002` for an
archived session.

### `session.cwd.set`

Params: `{session_id, path}`. Moves the working directory (the `/cd`
command). `path` is absolute or relative to the current directory and must be
an existing directory inside the session's roots, else `-32602`. Result:
`{session_id, cwd, primary, changed}`. As in Claude Code 2.1.346, the
`CLAUDE.md` and `AGENTS.md` of the new directory, and of the directories
between the workspace root and it, are loaded for the next request, as
when a file inside it is touched (`InstructionsLoaded` fires for them).

A shell command whose working directory was deleted while the session
ran is refused, and the session goes on, with Claude Code's text:
`Working directory "<dir>" no longer exists, so shell commands cannot
run until it is restored. File tools with absolute paths still work;
recreate the directory (writing a file inside it recreates it), or start
a new session from an existing directory.`

### `session.move`

Role: approver. Feature `session_move`. Params: `{session_id, path, check?}`.
Moves the whole session to a directory, as Claude Code's `/cd`: the primary
workspace root and the working directory become `path` (instructions,
settings and the system prompt follow from the next turn); additional roots
stay. `path` is absolute or relative to the working directory. Refusals
(`-32602`) use Claude Code's texts: `Couldn't find a directory at x.`,
`x isn't a directory. Did you mean y?`. Commits `workspace.moved` (`action:
"cd"`) and `shell.cwd_changed`. Result: `{session_id, primary, previous,
cwd, changed}`; `changed: false` when the session is already there. `check:
true` runs the checks and moves nothing (the TUI then asks for trust when
`workspace.trust.get` says the directory is not trusted).

With feature `cd_rules` the move is checked against the session's `Cd`
rules ([permissions](permissions.md#cd-rules)) after the "already there"
case, with or without `check`. A refused move is `-32602` with Claude
Code's text and moves nothing:

- `Can't move to x — /cd is turned off by the Cd rule in <source>. Update the rule in /permissions to move between directories again.`
- `Can't move to x — it's excluded by the Cd(p) rule in <source>. Pick a directory outside that rule, or update it in /permissions.`
- `Can't move to x — /cd is limited to directories matching p1, p2. Pick a matching directory, or add a Cd rule in /permissions.`

`x` is the resolved directory, with the daemon user's home written `~`;
`<source>` names the rule's settings file as a prompt does (`user
settings`, `shared project settings`, `project local settings`,
`enterprise managed settings`, `command line arguments`), or `daemon
configuration`, `workspace rules`, `current session`.

### `session.child_env`

Feature `session_child_env`. Params: `{session_id, place}`, `place` one of
`bash`, `hook`, `mcp`, `statusline`. Returns the variables the session gives
the child processes it starts at that place, as Claude Code 2.1.341 sets
them there (ENV-01 to ENV-04): `{session_id, place, env: {NAME: value}}`.
Only these variables: the daemon's own environment is not included.

| Variable (and its `SXH_` name) | bash | hook | mcp | statusline |
|---|---|---|---|---|
| `CLAUDE_CODE_SESSION_ID` (`SXH_SESSION_ID`) | x | x | x | x |
| `CLAUDECODE` (`SXHCODE`) | x | x | x | x |
| `CLAUDE_CODE_ENTRYPOINT` (`SXH_ENTRYPOINT`) | x | x | x | x |
| `AI_AGENT`, `SXH_VERSION` | `_agent` | `_harness` | `_harness` | `_harness` |
| `CLAUDE_CODE_CHILD_SESSION`, `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_PID` | x | x | | x |
| `CLAUDE_EFFORT` (`SXH_EFFORT`) | x | | | x |
| `CLAUDE_PROJECT_DIR` (`SXH_PROJECT_DIR`) | | x | x | x |
| `CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS` | | | x | |
| `CLAUDE_CODE_EXECPATH`, `GIT_EDITOR=true` | x | | | |
| `COREPACK_ENABLE_AUTO_PIN=0`, `NoDefaultCurrentDirectoryInExePath=1` | x | x | x | x |

A hook gets `CLAUDE_EFFORT` only when its event carries an effort, so the
`hook` place leaves it out. The terminal UI asks for `statusline` before
each run of the statusLine command and adds the result to the command's
environment. Errors: `-32602` for an unknown place or a missing
`session_id`, `-32001` for an unknown session.

## Events

Both are durable.

| Event | Payload |
|---|---|
| `shell.cwd_changed` | `{session_id, cwd, previous, by, reset?, turn_id?, call_id?}`. `by` is `agent` for a tool call, else the client id. `reset: true` when the directory went back to the primary root because the command left the roots or the stored directory was unusable |
| `shell.env_changed` | `{session_id, keys: [string], by}`. The variable names, never their values |

## Configuration

| Key | Environment | Default | Meaning |
|---|---|---|---|
| `tools.shell` | `SXH_SHELL` | the user's shell | program commands run in |
| `tools.shell_timeout` | `SXH_SHELL_TIMEOUT` | `2m` | default timeout of one command |
| `tools.shell_max_timeout` | `SXH_SHELL_MAX_TIMEOUT` | `10m` | longest `timeout` a call may ask for |
| `tools.shell_snapshot` | `SXH_SHELL_SNAPSHOT` | `true` | capture and source the shell snapshot |
| `tools.shell_snapshot_timeout` | `SXH_SHELL_SNAPSHOT_TIMEOUT` | `10s` | limit of one start of the user's shell |
| `tools.shell_snapshot_ttl` | — | `24h` | age after which the snapshot is captured again |
| `tools.shell_output_limit` | — | `30000` | bytes of output the model sees |
| `tools.shell_env_allow` | — | `[]` | extra names clients may pass in a launch environment |

## Not covered

- Shell permission rules match command text and are not a security boundary.
  The OS-level boundary is the command sandbox (`sandbox.enabled`, off by
  default; [sandbox](sandbox.md)).
- Monitor commands and `process.start` run in the user's shell with the
  snapshot and the session's environment, but start in the directory the
  caller gives (the primary root by default), not in the session's working
  directory.
