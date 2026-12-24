# Protocol: the command sandbox

Area SHELL-1 (requirements PERM-17, CMD-40). With `sandbox.enabled` the
daemon runs the model's `Bash` commands, foreground and
`run_in_background`, inside an operating-system sandbox. A sandboxed command
reads the whole file system, except the daemon's own state, but writes only
below the session's workspace roots, its private `$TMPDIR` and the
directories in `sandbox.filesystem.allow_write`. Its network goes through a filtering proxy in the daemon: the hosts in
`sandbox.network.allowed_domains` pass, others are asked about, and with
`sandbox.network.strict_allowlist` (Claude Code's `strictAllowlist`) they
are refused.

Shell permission rules match command text and are not a security boundary
(see [shell](shell.md)); the sandbox is. It follows Claude Code's sandbox
(the Bash tool's `dangerouslyDisableSandbox`, the settings
`sandbox.autoAllowBashIfSandboxed`, `excludedCommands`,
`allowUnsandboxedCommands`, `failIfUnavailable`,
`network.allowedDomains` and `network.deniedDomains`), with snake_case keys
in the daemon configuration.

Related pages: [shell](shell.md) for `Bash`,
[permissions](permissions.md) for approvals and rules.

Feature string (`runtime.capabilities.features`): `sandbox` — the
`sandbox.status` method, the `sandbox` entry of `runtime.capabilities`, the
`dangerously_disable_sandbox` parameter and the result fields below.

## Backends

| Platform | Backend | State |
|---|---|---|
| Linux | bubblewrap (`bwrap`) | tested (unit tests in `internal/sandbox`, daemon tests in `internal/server`) |
| macOS | `sandbox-exec` with a generated Seatbelt profile | **untested**: it compiles (`GOOS=darwin`; the macOS job of `ci` builds and vets it) but has never run: no test starts `sandbox-exec` |
| other | none | `sandbox.status` reports it as unavailable |

### Linux

`bwrap` with:

- a read-only bind of `/`, a fresh `/dev` and `/proc`, private PID, IPC and
  network namespaces, `--die-with-parent`; with bubblewrap 0.8.0 or later
  (not setuid) also `--unshare-user --disable-userns`, so the command cannot
  create a user namespace and remount from there (`sandbox.status` warns
  when this is missing);
- writable binds of the session's primary and added roots, the session's
  private `$TMPDIR` and `sandbox.filesystem.allow_write`;
- read-only binds, inside each root, of Claude Code 2.1.346's mandatory
  write protections when they exist (OWN-066 R10): the settings files
  `.sxh/settings.json` and `.sxh/settings.local.json`, `.sxh/commands`,
  `.sxh/agents` (and the same in `.claude`), `.mcp.json`, `.git/hooks`,
  `.git/config`, `.gitmodules`, `.gitconfig`, `.vscode`, `.idea`, `.bashrc`,
  `.bash_profile`, `.zshrc`, `.zprofile`, `.profile` and `.ripgreprc`;
- an empty read-only directory over `.sxh`, `.claude` and (in a git
  repository) `.git/hooks` when they do not exist, so a command cannot
  create settings, hooks or agents there. bubblewrap leaves the empty
  directory on the host while the command runs; the daemon removes it when
  the last command using it ends (a command moved to the background keeps
  it until the daemon stops);
- a seccomp filter (amd64 and arm64), installed by the daemon binary
  re-executed inside the sandbox right before the command: `socket(AF_UNIX,
  ...)` fails with `EPERM`, as in Claude Code's Linux sandbox. A network
  namespace does not isolate Unix sockets in the file system, and through
  one a command could leave the sandbox (the Docker socket, the user's
  systemd or D-Bus session bus, an SSH agent). The filter also refuses
  `ptrace`, `process_vm_writev` and `io_uring_setup`, and every system call
  of another ABI (x32, i386); `socketpair` stays allowed. Without it
  (another architecture) `sandbox.status` warns;
- empty mounts over the daemon's data directory, artifacts directory,
  database, control socket and its private sandbox directory: a sandboxed
  command cannot read the daemon's state or connect to its socket to
  approve itself. The shell snapshot and the command's working-directory
  report are bound back in, one file each. When the data directory is
  the default `~/.sxh`, which also holds what the user configures and
  installs, every entry of it is hidden one by one except those:
  `config.json`, `settings.json`, `tui.json`, `keybindings.json`,
  `agents/`, `commands/`, `skills/`, `plugins/`, `output-styles/`,
  `rules/`, `themes/`, `profiles/` and `AGENTS.md` stay readable (a
  skill's scripts run in the sandbox), and `~/.sxh.json` is hidden too.
  The stored credentials `credentials.json`, `credentials-meta.json` and
  `.credentials.json` stay readable (read-only), as Claude Code's
  sandbox leaves `~/.claude/.credentials.json` readable unless
  `sandbox.credentials.files` names it (owner decision 2026-12-15,
  OWN-066 R9);

Mounts are applied from the shallowest path to the deepest, so a workspace
inside the data directory stays usable and a hidden directory inside a
workspace stays hidden.

Network: with `strictAllowlist` and no allowed domain the command has no
network at all (only its own loopback). Otherwise (allowed domains, or
hosts to ask about) the daemon serves an HTTP proxy on a Unix
socket; a small bridge (the daemon binary, re-executed inside the sandbox)
listens on `127.0.0.1:3128` in the sandbox and forwards to it, and the
command gets `HTTP_PROXY`, `HTTPS_PROXY`, `http_proxy` and `https_proxy`
pointing there (and an empty `NO_PROXY`). sxh does not need `socat`, which
Claude Code uses for this bridge; `sandbox.status` lists it for information.

### macOS (untested)

`/usr/bin/sandbox-exec -p <profile>`: `(allow default)`, `(deny file-write*)`,
then per path, shallowest first: hidden paths deny read and write, writable
directories allow both, protected paths and guards deny writes, the snapshot
allows reads; `(deny network*)` except the proxy's loopback port when domains
are allowed (the proxy listens on `127.0.0.1:<port>`, there is no bridge).

## The proxy

Every request is checked on its own (no pooled upstream connections):
plain `http://` requests and `CONNECT` tunnels (HTTPS and anything else
tunnelled). A host passes when it matches an allowed entry and no denied
entry. A host a denied entry matches is refused. A host that no entry
matches is **asked about** (feature `sandbox_ask`, below), unless
`sandbox.network.strict_allowlist` is set: then it is refused. A refused
request gets `403` with the body `Connection blocked by network allowlist`
(Claude Code 2.1.351's proxy, for every reason alike; the reason is in the
violation line), the host is recorded for `sandbox.status`, and the `Bash`
result names it. A destination that cannot be reached gets `502` with the
body `Bad Gateway`.

In auto mode a `Bash` call may name hosts for its own command
(`allowed_domains`, below): the proxy lets that command reach them, and no
other command. They are ignored under `sandbox.network.strict_allowlist`
and where only managed domains count. A host name that resolves to a loopback, link-local or
unspecified address is refused unless the allowed entry names that host
literally (`localhost`, `127.0.0.1`), so an allowed wildcard cannot reach the
machine's own services or a cloud metadata endpoint.

Entry syntax (Claude Code's): a host (`github.com`), a wildcard for its
subdomains (`*.npmjs.org`, which does not match `npmjs.org`), an IP address
or `localhost`, each with an optional `:port`. A bare `*` is accepted in
`denied_domains` (deny everything) but not in `allowed_domains`.

### A host off the allow list (feature `sandbox_ask`)

As Claude Code 2.1.337's sandbox proxy, the daemon holds the connection
and puts the host to the session's permission service as a request of
the synthetic tool `SandboxNetworkAccess` (operation `connect`, resource
and `input.host` the host, `input.port` the port, effect `network`,
`requested_by: "sandbox"`, the `call_id` of the `Bash` call that runs).
It is decided as any request:

| Session | Answer |
|---|---|
| `bypassPermissions`, or plan mode with bypass available (`permission_bypass_started`) | allowed |
| `dontAsk`, or nobody can answer | refused |
| `auto` | the classifier reviews `SandboxNetworkAccess {host, port}` |
| otherwise, a person would be asked (feature `sandbox_network_card`) | refused at once, and the ephemeral event `sandbox.network_blocked {host, port, turn_id, call_id}` (a subagent's: in the main session, both ids empty; an answer there counts for its subagents too): the clients offer a card after the turn (below) |
| otherwise, before `sandbox_network_card` (2.1.337 to 2.1.348) | an approval: title `Network request outside of sandbox`, grant options `once` ("Yes") and `local` ("Yes, and don't ask again for <host>": the rule `WebFetch(domain:<host>)` goes to the project's local settings; not offered for a host that is not a plain name or address) |

**The card after the turn** (feature `sandbox_network_card`, Claude Code
2.1.349): a command to a site nobody allowed fails at once instead of
waiting for an answer mid-command; the violation line is `deny
network-outbound <host>:<port> (host is not on the allow list)`. When the
turn ends, the TUI shows a card above the prompt (`Allow network
request`, `Host: <host>`, `Do you want to allow this connection?`,
`ctrl+x o allow for this session · ctrl+x y always allow in this
project`), answered with `sandbox.network.allow`; Claude is then told
`The network filter now allows <host> for the rest of this session (in
this project), so commands can reach this site. You may retry what it
blocked. Part of a command may have run already.` and goes on. The
card's layout and the joining of that sentence are inferred from Claude
Code 2.1.351's string table, not captured.

Permission rules for `SandboxNetworkAccess` do not exist in settings
files; `WebFetch(domain:…)` rules are the allow and deny lists. An approval
allows the host for the rest of the session (`network.session_hosts` in
`sandbox.status`) and the held connection goes on; a host the user allowed
may be a loopback address. Several connections to one host wait for one
question. With `sandbox.network.allow_managed_domains_only` nothing is
asked: the host is refused with `the organization's managed allowlist does
not include this host, and only managed settings can add it`.

The approval is not the `Bash` call's own: a client draws the call as
running while the question is open. Denying it (`permission.deny`)
refuses that connection only; the command goes on with the connection
refused, and so does the turn. The TUI's "No" and Esc deny without
cancelling the turn and take no comment, as Claude Code's prompt.

Because unlisted hosts are asked about, a sandbox without allowed domains
still has a network (`network.mode: "proxy"`); with `strict_allowlist` and
no allowed domains it has none.

### Paths closed for good, and opened for writing

`sandbox.filesystem.deny` lists paths sandboxed commands may neither read
nor write, `sandbox.filesystem.allow` paths they may write (Claude Code
2.1.354). An entry is a path or an object:

```
deny:  {path: string | [string], access?: "write"}
allow: {path: string | [string]}
```

- A deny works as `denyRead` and `denyWrite` together, `access: "write"`
  as `denyWrite` alone. It closes every way there (links, `..`), as `ask`
  does below; nobody is asked, no yes, rule or `ask` opens it, and there is
  no note. A path that does not exist yet cannot be made.
- `allow` works as `allowWrite`. Inside a deny neither opens anything; only
  `allowRead` does, for reading. A session's own directory inside a deny
  stays readable, and is not writable.
- A relative path is taken from the project in a project's file, from
  `~/.sxh` in the user's.
- A project's file may close more and may allow paths outside the
  workspace, as with `allowWrite`; it opens nothing the user's, managed or
  `--settings` file closes (its `allowRead` included), and its `allow` and
  `allowWrite` are ignored in the strict sandbox
  (`allowUnsandboxedCommands: false` there) and with
  `allowManagedDomainsOnly`.
- A deny entry that cannot be read closes the path it names, for reading
  too; one that names no path makes the file's `allow`, `allowRead` and
  `allowWrite` open nothing. An allow entry that cannot be read opens
  nothing. `sxh doctor` reports them.
- `sandbox.status` lists them in `allow_write`, `deny_write` and
  `deny_read`.

### Paths closed until allowed (feature `sandbox_path_card`)

`sandbox.filesystem.ask` lists paths sandboxed commands cannot open until
the user allows them on a prompt (Claude Code 2.1.354). An entry is a path,
written as in `denyRead`, or an object:

```
{path: string | [string], access?: "write", reason?: string, yesLasts?: "session"}
```

`access: "write"` closes writing only. `reason` is shown in the prompt and
told to the model (not from a project's file). With `yesLasts: "session"`
a yes is never saved. An entry that cannot be read closes the path it
names with no prompt; one that names no path also makes the file's
`allowRead` and `allowWrite` lists open nothing. Both are reported by
`sxh doctor`.

- The path is closed to every way there: links and `..` are followed before
  the sandbox is built, and a folder above it that the command may write in
  can be neither moved nor removed. A link that a command points elsewhere
  does not open the place it led to before.
- A deny beats an ask: under `denyRead`, a `Read(…)` or
  `SandboxNetworkAccess(file:…)` deny rule, or a credential file, the path
  stays closed and nobody is asked. An ask beats an allow: `allowWrite` and
  `Edit(…)` rules open nothing in it. The user's own `allowRead` at or below
  the path keeps that part readable; a project's is ignored.
- A command that was about a closed path (an error in its output names it,
  or else its words do) gets a note below its output: `The sandbox keeps
  <path> closed until it's allowed. The user is asked once your turn ends,
  …`. For a background command the note is the `<note>` of its notice.
- The daemon then sends the ephemeral event `sandbox.path_blocked {path,
  turn_id, call_id, always, write, reason?}`: `always`, a yes may be saved;
  `write`, a yes opens the path for writing too. For a subagent's command
  it goes to the main session, with empty `turn_id` and `call_id`. The
  client asks after the turn and answers with `sandbox.path.allow`; for a
  no it sends nothing.
- Where nobody can be asked (print mode, `dontAsk`,
  `permissions.denyInsteadOfPrompting`) there is no event, the note ends
  `…, and no one allowed it. Tell the user, and don't look for another
  way`, and `sandbox.path.allow` is refused. No permission mode opens a
  path by itself: `bypassPermissions` and `auto` ask too.
- A yes to an entry of the user's files opens that path for reading and
  writing, except what `denyRead`, `denyWrite` or the sandbox's protected
  paths close. A yes to a project's entry lasts for the session and gives
  what the sandbox gives without the entry.

### Violations (feature `sandbox_violations`)

A violation is one operation the sandbox refused, as a line in Claude
Code's form:

- `deny network-outbound <host>:<port> (<reason>)` from the proxy, with the
  reason `host is on the deny list`, `host is not on the allow list`,
  `user denied`, `permission prompt failed` or the managed-allowlist text
  above;
- `deny <syscall> <path>` for a file write the sandbox's mounts refused
  (Linux, kernel 5.5 or later): `deny openat /etc/hosts`. The sandboxed
  command runs below an observer (this binary) that receives the calls
  which create, change or remove a file through a seccomp user
  notification, lets each go on unchanged and reports those aimed at a
  read-only mount. Opening a file for reading is not reported. Where the
  filter cannot be installed the command runs unobserved;
- on macOS (untested), the refusals the system log shows for the
  command's Seatbelt profile: `sh(4242) deny(1) file-write-create /path`.

Each violation is kept for its session (the last 100, with the total;
`violations` and `violations_total` of `sandbox.status`), appended to the
command's result in the `<sandbox_violations>` block, and sent as the
ephemeral event `sandbox.violation`: `{line, at, total, command?}`.
`sandbox.ignore_violations` leaves matching lines out of all three.

On Linux the result's block holds the proxy's lines only: Claude Code
2.1.351 reports no file violation there (live: a refused write reads
`Exit code 1` and the shell's `Read-only file system`, no block), so the
observer's `deny openat` lines go to `sandbox.status` only: not to the
model, and no `sandbox.violation` event.

A client shows a blocked site under the command that tried it. For a
command that ran in the background the notice of its end gives their
number, as Claude Code 2.1.354 does: `Background command "…" completed
(exit code 0); the sandbox blocked 2 sites` (`process.exited`:
`sandbox_blocked_sites`; feature `sandbox_blocked_sites`).

## Which commands are sandboxed

For each `Bash` call, in this order:

| Case | Runs | Permission |
|---|---|---|
| `sandbox.enabled` is false | unsandboxed | normal rules |
| the sandbox cannot start here | unsandboxed, `sandbox_note` says why (for clients); with `sandbox.fail_if_unavailable` the call is refused with Claude Code's text (`Sandbox is required (sandbox.fail_if_unavailable) and stopped being available in this session: …`), except for commands `sandbox.excluded_commands` matches | normal rules |
| the command matches `sandbox.excluded_commands` | unsandboxed (`sandbox_note`) | normal rules |
| `dangerously_disable_sandbox: true` and `sandbox.allow_unsandboxed_commands` (default true) | unsandboxed (`sandbox_note`) | **asks** (see below) |
| otherwise | sandboxed (`sandboxed: true`) | with `sandbox.auto_allow`, allowed without a prompt (see below) |

`excluded_commands` uses shell permission-rule syntax (`docker *`,
`npm run build`). As for allow rules, every simple command of a pipe or
chain must match, and a command that cannot be read in full stays sandboxed:
one with `cd`, a command substitution, a `${…}` expansion, a here-document
or a redirect to a file. A plain variable reference (`$HOME`, `$?`) does
not keep it sandboxed (Claude Code 2.1.351, live).

With `allow_unsandboxed_commands: false` the parameter is ignored (it
stays in the tool's schema, as in Claude Code 2.1.351, and the sandbox
section tells the model it has no effect); every non-excluded command
runs sandboxed.

The model's `Monitor` command runs as a Bash command does: the same
shell, environment and working directory, and the sandbox under the rules
above (no `dangerously_disable_sandbox` parameter), so `sandbox.auto_allow`
starts a sandboxed monitor without a question and its result data carries
`sandboxed: true` (Claude Code 2.1.349, D349-30). A monitor of an existing
process or a WebSocket runs no command.

User `!` commands (`session.shell`), monitors started over the protocol or
by a plugin, and `process.start` are not sandboxed: the user or the plugin
starts them, as in Claude Code ("Background watch scripts the host arms as
persistent Monitor tasks (unsandboxed, same trust tier as hooks)").

## Permissions

The sandbox changes permission evaluation in one place:
`permissions.Service.evaluate` (`internal/permissions/check.go`) passes the
verdict of `Evaluate` through `Service.applySandbox`
(`internal/permissions/sandbox.go`, function `adjustForSandbox`). The shell
area installs the classifier with `permissions.Service.SetSandbox`
(`internal/application/sandbox.go`, `shellModule.sandboxCall`); the same
classification decides how `PrepareShell` runs the command, so a command is
auto-allowed only when it really runs sandboxed.

- **Auto-allow** (`sandbox.auto_allow`, Claude Code's
  `autoAllowBashIfSandboxed`): a sandboxed call whose verdict is *ask* becomes
  *allow* (source `sandbox`, reason "runs inside the sandbox"). It does not
  apply when the ask comes from a protected or critical path (the verdict's
  floor) or from an ask rule that names a command (a rule with a resource
  pattern); the blanket "`Bash` asks" rule and the default policy
  are what it replaces. A *deny* is never changed: deny rules and plan mode
  win. `dontAsk` refuses what would ask, and an auto-allowed call does not
  ask, so it runs there too. A read-only command that runs sandboxed is
  auto-allow's as well. The result data of an auto-allowed call carries
  `allowed_by: "sandbox"` (print mode's `permission_decision.reason_type`
  `"other"`). A Monitor command is the same (its own check reports the
  sandbox's allowance).
- **Escape** (`dangerously_disable_sandbox`): the call asks even when a rule
  allows it, with the reason `Run outside of the sandbox` and the title
  `Bash command · unsandboxed`; `dontAsk` denies it. When the command
  names a path it would create, change or remove, the approval's `reason`
  has a second line that says so (`Run outside of the sandbox\ntouch in
  '<path>' needs approval. The path is inside the working directories for
  this session ('<dir>'), and sxh asks before a shell command creates,
  changes or removes files there.`); clients show that line under the
  command, behind a bar, and not the first. The approval offers "once"
  only: no rule and no directory. Its risk is at least `medium`. A deny still denies. In `bypassPermissions` mode it runs. In
  auto mode the classifier answers it (`classify`), as any other question.
  Print mode, which can ask nobody, refuses it with that reason as the
  result and the `permission_denied` message
  (`decision_reason_type: "sandboxOverride"`).

## Tool parameter and result

`Bash` accepts `dangerously_disable_sandbox: boolean` (Claude Code's
`dangerouslyDisableSandbox` is accepted too); the parameter is always in
the schema. While the sandbox is active the schema also has
`allowed_domains: string[]` (at most 100 entries of at most 260
characters; Claude Code 2.1.351's parameter and description): hosts this
one command needs, honoured in auto mode only.

The tool description says nothing about the sandbox. The model reads
Claude Code 2.1.351's `## Bash command sandbox` section instead: the first
part of the system message that follows the first user message, before
`# Environment` (notice kind `sandbox`, sent once per conversation while
the sandbox is active). It lists the session's paths (`Filesystem:
{"read":{"denyOnly":[…],"allowWithinDeny":[…]},"write":{"allowOnly":[…],"denyWithinAllow":[…]}}`,
each list cut at 50 entries), the denied hosts, the ignored violations and
the hidden credential stores, and its bullets follow
`allow_unsandboxed_commands`, `network.strict_allowlist`,
`credentials.preset` and `filesystem.disabled`
(`internal/ccprompt/sandbox.go`).

Result `data` fields:

| Field | Meaning |
|---|---|
| `sandboxed` | `true` when the command ran inside the sandbox (also on `tool.output` events) |
| `sandbox_blocked_hosts` | `["host:port"]` the proxy refused while the command ran |
| `sandbox_note` | why a command ran unsandboxed although the sandbox is enabled |

As in Claude Code 2.1.337, the model-visible text gets the command's
violations (the proxy's refusals and the refused file writes) as a block
after the output (TOOL-87):

```
<sandbox_violations>
deny network-outbound example.com:443 (host is not on the allow list)
</sandbox_violations>
```

(`host is on the deny list` for a host a denied entry matches, `user
denied` for one the user refused; on macOS also the refused file
operations). A command
that ran unsandboxed is not marked in the text; `sandbox_note` tells
clients. Daemons before TOOL-87 wrote `[sandbox: network access to … was
blocked; …]` and `[not sandboxed: …]`.

Sandboxed commands get `TMPDIR`, `TMP` and `TEMP` set to the session's
private directory (kept for the daemon's lifetime, removed when the session
is archived) and `SXH_SANDBOX=1`.

## Methods

| Method | Transport role | Attachment role |
|---|---|---|
| `sandbox.status` | — | — (read) |
| `sandbox.update` | — | approver |
| `sandbox.network.allow` | — | approver |
| `sandbox.path.allow` | — | approver |

### `sandbox.status`

Params: `{session_id?}`. Probes the machine on first use (it starts `bwrap`
once). Result:

```
{
  platform: "linux" | "darwin" | ...,
  backend: "bubblewrap" | "sandbox-exec" | "",
  available: bool,            // the sandbox starts on this machine
  tested: bool,               // false for the macOS backend
  dependencies: [{name, path?, found, required, version?, purpose, install?}],
  missing: [string],          // required dependencies not found ("bwrap")
  errors: [string],           // why it cannot start
  warnings: [string],         // weaker guarantees
  enabled: bool,              // sandbox.enabled
  active: bool,               // enabled and available
  auto_allow, allow_unsandboxed_commands, fail_if_unavailable: bool,
  excluded_commands: [string],
  managed: bool,              // the managed settings set the sandbox
  network: {
    mode: "none" | "proxy" | "own_proxy",          // own_proxy: the user's own proxy carries the traffic
    allowed_domains: [string], denied_domains: [string],
    proxy?: "unix:<path>" | "127.0.0.1:<port>",   // once started
    blocked: [{host, port, reason, at, count}],    // most recent first, at most 50
    asks: bool,                                    // unlisted hosts are asked about (false with strict_allowlist)
    session_hosts?: [string],                      // with session_id: hosts the user allowed for the session
    http_proxy_port?, socks_proxy_port?: int,      // the user's own proxies
    allow_all_unix_sockets?: bool, allow_unix_sockets?: [string],
    allow_local_binding?: bool, allow_mach_lookup?: [string]
  },
  filesystem: {
    allow_write: [string],
    deny_write?: [string], deny_read?: [string], allow_read?: [string],   // as written in the settings; filesystem.allow and deny are in them too
    disabled?: bool,          // no file-system isolation
    ask?: [{path, write_only?, reason?, session_only?, never?, project?}],   // filesystem.ask; never: closed with no question
    session_paths?: [string],        // with session_id: the ones the user allowed for the session
    protected: [string],      // read-only inside each root
    hidden: [string],         // the daemon's paths commands cannot see
    credential_stores?: [string],    // the credential stores hidden by credentials.preset "standard"
    credential_readable?: [string]   // the files inside them that stay readable (~/.ssh/known_hosts, ...)
  },
  credential_files?: [string],  // hidden from sandboxed commands
  credential_env?: [string],    // unset for sandboxed commands
  weaker?: [string],            // the settings that loosen the sandbox, e.g. "filesystem.disabled"
  // with session_id:
  session_id, writable_dirs: [string], tmpdir?,
  violations: [{line, command?, at}],   // the session's last 100, oldest first
  violations_total: int
}
```

Dependencies on Linux: `bwrap` (required, with an install hint) and `socat`
(not required by sxh). On macOS: `sandbox-exec`.

### `sandbox.update`

Feature `sandbox_update`. The TUI's `/sandbox` (Claude Code 2.1.337's
Mode and Overrides tabs and `/sandbox exclude`). Params: `{session_id,
enabled?, auto_allow?, allow_unsandboxed_commands?, exclude?}`; an absent
field is left as it is. As in Claude Code, each given value is written to
the session workspace's **local** settings file
(`.sxh/settings.local.json`: `sandbox.enabled`,
`sandbox.autoAllowBashIfSandboxed`, `sandbox.allowUnsandboxedCommands`,
`sandbox.excludedCommands`, `exclude` added once) through
`settings.update` (ConfigChange hooks, the `settings.changed` event); the
workspace must be trusted. Under the strict sandbox
(`allowUnsandboxedCommands: false` in the managed or `--settings` scope)
an exclusion goes to the user settings instead, the only file whose
exclusions then count; with user settings turned off by the setting
sources it is refused with Claude Code's text. The session's next command
uses the new values (the `## Bash command sandbox` section is sent once
per conversation: a conversation that already had it keeps the one it
got).

Result: `{path, changed, status}` (`status` as `sandbox.status` for the
session). Errors: `denied` with `Sandbox settings can't be changed here.
Higher-priority settings override them.` (`data.reason: "managed"`) when
the managed settings have a `sandbox` key (`sandbox.status` reports it as
`managed: true`) or the managed or `--settings` scope sets the mode or the
overrides (Claude Code's areSandboxSettingsLockedByPolicy); the errors of
`settings.update` otherwise.

### `sandbox.network.allow`

Feature `sandbox_network_card`. Params `{session_id, host, scope,
retry?}`: `host` a plain host name or address (no wildcard, port or
path; lower-cased, a trailing dot dropped), `scope` `session` (the
host joins `network.session_hosts` at once) or `local` (also the rule
`WebFetch(domain:<host>)` in the project's local settings; a trusted
folder only, `untrusted_workspace` otherwise). With `retry` a system
turn tells Claude it may retry (trigger `sandbox_network_allow`; queued
behind a running turn). Result `{host, scope, turn_id?}`.

### `sandbox.path.allow`

Feature `sandbox_path_card`; approver. Params `{session_id, path, scope,
retry?}`: `path` as `sandbox.path_blocked` named it, `scope` `session` or
`user` (the rule `SandboxNetworkAccess(file:<path>)` in
`permissions.allow` of the user settings; it counts in every session until
it is deleted, and only from the user's, `--settings` and managed files).
A path the sandbox does not ask about, `user` for one whose yes is not
saved, and a session where nobody can be asked are refused
(`invalid_params`). With `retry` a system turn tells Claude `The sandbox no
longer keeps "<path>" closed. You may retry what it blocked. Part of a
command may have run already.` (trigger `sandbox_path_allow`). Result
`{path, scope, turn_id?}`.

### `runtime.capabilities`

Features: `sandbox` (this area), `sandbox_update`, `sandbox_ask`,
`sandbox_violations`, `sandbox_network_card`, `sandbox_path_card`, `sandbox_section` (the
model reads Claude Code 2.1.351's `## Bash command sandbox` section, the
Bash description says nothing of the sandbox, escapes are titled
`Bash command · unsandboxed` and auto-allowed calls carry `allowed_by:
"sandbox"`) and `sandbox_allowed_domains` (the Bash parameter).

Carries `sandbox: {enabled, available, probed, platform, backend, tested,
missing, errors}`. When the sandbox is enabled (or `sandbox.status` already
ran) it reflects the probe; otherwise only the dependencies are looked up
(`probed: false`), and `available` then means the required programs are
installed.

## Configuration

See [configuration](../daemon-settings.md#sandbox).

| Key | Default | Claude Code | Meaning |
|---|---|---|---|
| `sandbox.enabled` (env `SXH_SANDBOX`) | `false` | `sandbox.enabled` | run `Bash` commands in the sandbox |
| `sandbox.auto_allow` | `false` | `autoAllowBashIfSandboxed` | sandboxed commands need no approval |
| `sandbox.allow_unsandboxed_commands` | `true` | `allowUnsandboxedCommands` | honour `dangerously_disable_sandbox` |
| `sandbox.fail_if_unavailable` | `false` | `failIfUnavailable` | refuse commands when enabled but unavailable |
| `sandbox.excluded_commands` | `[]` | `excludedCommands` | command patterns that run unsandboxed |
| `sandbox.network.allowed_domains` | `[]` | `network.allowedDomains` | hosts reachable through the proxy; empty: every host is asked about, or with `strict_allowlist` no network |
| `sandbox.network.denied_domains` | `[]` | `network.deniedDomains` | hosts always refused; `network.deny` (Claude Code 2.1.354) adds its domains here |
| `sandbox.filesystem.allow_write` | `[]` | `filesystem.allowWrite` | extra writable directories and files (absolute or `~/`); `deny_write` beats it |
| `sandbox.bwrap_path` | the system's `bwrap` | `bwrapPath` (managed settings only) | the bubblewrap binary. Without it the daemon starts the `bwrap` of a system directory (`/usr/bin`, `/bin`, `/usr/sbin`, `/sbin`, `/usr/local/bin`) whatever `PATH` says (Claude Code 2.1.346); a `bwrap` found only on `PATH` is used with a warning in `sandbox.status` |
| — (settings files only) | `false` | `allowNewRepositories` | accepted and stored (Claude Code 2.1.346, macOS); no effect: sxh's sandbox already lets commands create repositories in the project |
| `sandbox.filesystem.deny_write` | `[]` | `filesystem.denyWrite` | paths commands cannot write, also inside a writable directory; one that does not exist yet cannot be created |
| `sandbox.filesystem.deny_read` | `[]` | `filesystem.denyRead` | paths commands cannot read (a directory reads as empty, a file as empty); a glob names every match |
| `sandbox.filesystem.allow_read` | `[]` | `filesystem.allowRead` | paths inside a denied one that stay readable |
| `sandbox.filesystem.allow` | `[]` | `filesystem.allow` | paths commands may write, as `allow_write` (above) |
| `sandbox.filesystem.deny` | `[]` | `filesystem.deny` | paths commands can neither read nor write; `access: "write"` leaves reads (above) |
| `sandbox.filesystem.ask` | `[]` | `filesystem.ask` | paths closed until the user allows them on a prompt (above) |
| `sandbox.filesystem.allow_managed_read_paths_only` | `false` | `filesystem.allowManagedReadPathsOnly` | only the managed settings' `allowRead` counts |
| `sandbox.filesystem.disabled` | `false` | `filesystem.disabled` | no file-system isolation; network and Unix sockets stay confined, the daemon's state stays hidden |
| `sandbox.network.strict_allowlist` | `false` | `network.strictAllowlist` | a host off the allow list is refused without a question, and the project's allowed domains and `WebFetch(domain:…)` allow rules are left out |
| `sandbox.network.allow_managed_domains_only` | `false` | `network.allowManagedDomainsOnly` | only the managed settings' allowed domains and `WebFetch(domain:…)` allow rules count |
| `sandbox.network.allow_all_unix_sockets` | `false` | `network.allowAllUnixSockets` | Unix sockets are usable (Linux: no seccomp filter is installed) |
| `sandbox.network.allow_unix_sockets` | `[]` | `network.allowUnixSockets` | macOS: socket paths commands may use; ignored on Linux, as in Claude Code |
| `sandbox.network.allow_local_binding` | `false` | `network.allowLocalBinding` | macOS: commands may bind and reach localhost ports |
| `sandbox.network.allow_mach_lookup` | `[]` | `network.allowMachLookup` | macOS: more Mach services (`com.example.*` matches a prefix) |
| `sandbox.network.http_proxy_port`, `socks_proxy_port` | none | `network.httpProxyPort`, `socksProxyPort` | the user's own proxy on 127.0.0.1, used instead of the daemon's for that kind of traffic |
| `sandbox.network.tls_terminate` | none | `network.tlsTerminate` | accepted; no effect (see "Not covered") |
| `sandbox.ignore_violations` | `{}` | `ignoreViolations` | violations left out of a command's `<sandbox_violations>` block: command pattern (`*` for all) to the texts of the violations |
| `sandbox.enable_weaker_nested_sandbox` | `false` | `enableWeakerNestedSandbox` | Linux: bind the host's `/proc` instead of mounting a fresh one, and do not disable user namespaces |
| `sandbox.allow_nested_user_namespaces` | `false` | `allowNestedUserNamespaces` | Linux: commands may create user namespaces |
| `sandbox.enable_weaker_network_isolation` | `false` | `enableWeakerNetworkIsolation` | macOS: allow `com.apple.trustd.agent` |
| `sandbox.allow_apple_events` | `false` | `allowAppleEvents` | macOS: allow Apple Events and `open` |
| `sandbox.allow_managed_excluded_commands_only` | `false` | `allowManagedExcludedCommandsOnly` | only the managed settings' excluded commands count; `sandbox.update` refuses an exclusion |
| — (settings files only) | none | `credentials.files`, `credentials.envVars` | credential files are hidden and credential variables unset for sandboxed commands (`deny` and `mask` alike, see "Not covered") |

A session's sandbox is read, as Claude Code reads it, from its merged
settings (managed, `--settings`, local, project, user: a scalar of the
highest scope that sets it wins, lists add up) over the daemon
configuration (`config.json` and the user settings it started with).
Sessions whose network settings differ get their own proxy.
`sandbox.status` with a `session_id` reports that session's values;
without one, the daemon's. `bwrap_path` is daemon-wide, and among the
settings files only the managed ones set it (`sandbox.bwrapPath`, as
`sandbox.socatPath`): a project or user file cannot choose the program
that builds the sandbox.

sxh's own programs (the running `sxh-daemon`, the `sxh` and `sxh-daemon`
beside it and the ones on `PATH`, links resolved) are read-only for
sandboxed commands also when they lie in a writable directory (Claude
Code 2.1.346). An `allowRead` path that is a symbolic link, such as a
key in a linked `~/.ssh`, is readable at the link's place and at its
target.

An invalid value in the managed settings' `sandbox` object does not
skip the file (Claude Code 2.1.345): a switch takes its restrictive
value (`enabled` true, `allowUnsandboxedCommands` false,
`network.strictAllowlist` true, …), `failIfUnavailable` and invalid
lists, numbers and paths are ignored, a bad entry of a list is dropped
alone, `network.allowedDomains` is withheld while `deniedDomains` cannot
be read or lost an entry (`filesystem.allowWrite` and `allowRead`
likewise beside `denyWrite` and `denyRead`), and each repair is listed by `sxh doctor` and `/status` with
Claude Code's sentence. With `enabled` read as true and a valid
`failIfUnavailable`, a machine without a working sandbox refuses shell
commands.

Paths are absolute, start with `~/`, or are taken from the session's
workspace. The permission rules of the settings files join the lists, as
in Claude Code: `WebFetch(domain:…)` allow rules the allowed domains and
deny rules the denied ones, `Edit(…)` allow rules `allowWrite` and deny
rules `denyWrite`, `Read(…)` deny rules `denyRead` (a rule that names one
path or `dir/**`).

### Which settings files count

As the notes of Claude Code 2.1.337's settings schema. The project's
files are `.sxh/settings.json` and `.sxh/settings.local.json`; the
trusted ones are the managed settings, `--settings` and the user
settings.

| Keys | Rule |
|---|---|
| `allowManagedDomainsOnly`, `allowManagedReadPathsOnly`, `allowManagedExcludedCommandsOnly` | count only when the managed settings set them |
| `strictAllowlist`, `tlsTerminate`, `allowAppleEvents` | trusted files only |
| `allowNestedUserNamespaces` | `true` from the project's files is ignored |
| `filesystem.disabled` | trusted files only; the managed settings alone once they set any `sandbox.filesystem` key or deny a credential file |
| `excludedCommands`, `allowedDomains`, `allowUnixSockets`, `allowMachLookup`, `ignoreViolations` | under the strict sandbox (`allowUnsandboxedCommands: false` in the managed or `--settings` scope) or `allowManagedDomainsOnly`, the project's values are ignored |
| `allowAllUnixSockets`, `allowLocalBinding`, `enableWeakerNestedSandbox`, `enableWeakerNetworkIsolation` | under the same condition, `true` from the project's files is ignored |
| `allowedDomains` | with `strictAllowlist` the project's are left out; with `allowManagedDomainsOnly` only the managed ones count |
| `httpProxyPort`, `socksProxyPort` | the project's values are ignored under the strict sandbox, with `strictAllowlist`, or when the managed or `--settings` scope denies a domain; with `allowManagedDomainsOnly` only the managed settings set them |
| `ask` | every file; a yes to a project's entry is not saved and opens no more than would be open without it, and its `reason` is not shown |
| `allowRead`, `allowWrite` | a value of the project's files at or under a path the trusted files deny reading or ask about, or written as a glob while they deny one, is ignored |
| `deniedDomains`, `network.deny`, `denyRead`, `denyWrite` | every file counts |

## Not covered

- The macOS backend is untested (its profile text is tested on every
  platform).
- On Linux `allowUnixSockets` is ignored (the filter cannot see paths; so
  in Claude Code) and `allowLocalBinding` does not apply: local ports
  commands open live in their private network namespace. Debuggers
  (`strace`, `gdb`) do not work inside the sandbox (no `ptrace`) unless
  `allowAllUnixSockets` removes the filter.
- No credential masking: Claude Code's `mask` mode shows sandboxed
  commands a placeholder and its proxy puts the real value back on the
  way out, which needs TLS termination (`network.tlsTerminate`). In sxh a
  masked file is hidden and a masked variable unset, as a denied one is
  (Claude Code degrades the same way on macOS and Windows), and
  `tlsTerminate` has no effect. `credentials.awsPairs`, `sigv4` and
  `allowPlaintextInject` belong to masking and are stored.
- The Linux monitor of refused writes decides by the mount the path lies
  on (read-only or not), seen from inside the sandbox; Claude Code compares
  the path with its write lists. The lines are the same.
- A file that does not exist (`.mcp.json`, `.bashrc`) is not guarded: a
  sandboxed command can create it. `.mcp.json` servers still need workspace
  trust and approval.
