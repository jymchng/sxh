# Permission policy guide

The permission system answers one question per tool execution: **allow**,
**deny**, or **ask** a human. Policy evaluation is deterministic and
ordered; approvals are durable, single-decision and auditable.

## Policy engine

Settings rules come first: `permissions.allow`, `ask` and `deny` of the
settings files, the permission mode, and the auto mode classifier
([config.md, Permission rules](config.md#permission-rules)). Below them
the daemon has its own rule list, for tool calls no settings rule
decides:

```go
Engine.Evaluate(tool, resource string) Decision{Effect, Reason}
```

- A rule selects tools by name glob (`tools`), by declared effect
  (`effects`: `read`, `write`, `shell`, `network`, `agent`), or both,
  optionally narrowed by `resources` (file path or command patterns),
  and gives an `effect`; **first match wins**; unmatched tools take
  `daemon.permissions.defaultEffect`.
- Defaults: `allow`, with `Bash` → ask, every tool with effect `write`
  → ask and every tool with effect `network` → ask (Claude Code's
  defaults).

A stricter baseline for unattended-but-supervised operation, in
`~/.sxh/settings.json`:

```json
{
  "daemon": {
    "permissions": {
      "defaultEffect": "deny",
      "rules": [
        { "effects": ["read"], "effect": "allow" },
        { "effects": ["write"], "effect": "ask" },
        { "tools": ["Bash"], "effect": "ask" },
        { "effects": ["network"], "effect": "ask" }
      ]
    }
  }
}
```

## Approval workflow (normative behaviour)

1. Policy says `ask` → a `permission.Request` row is created (`PENDING`,
   with `expires_at`) **in the same transaction** as the
   `permission.requested` event, then the dispatcher publishes it live.
2. The owning turn transitions to `WAITING_FOR_APPROVAL` through the
   session actor (serialized with all other turn commands).
3. Attached **approvers** (role `approver` or `admin`) decide via
   `permission.approve` / `permission.deny`. The decision, resolver and
   note are persisted with `permission.approved` / `permission.denied`
   events atomically. **Duplicate decisions fail.**
4. The waiting execution resumes (turn back to `RUNNING`) on approval,
   or receives a denial result the model can react to.
5. On expiry the approval becomes `EXPIRED` (`permission.expired`) and
   late decisions are rejected — the expiry race is closed.

## Daemon state

Tools never write the daemon's own state. The request is **denied**, not
asked, in every permission mode (`bypassPermissions` included), and no
allow rule or grant lifts it. The decision's source is `protected`.

Claude Code 2.1.346 refuses in every mode only the write of its sign-in
tokens (`~/.claude/.credentials.json`); the rest of its own state
(`file-history`, `sessions`, `~/.claude.json`) is a protected path that
asks and that `bypassPermissions` writes. sxh does the same for its
equivalents (owner decision 2026-12-15, OWN-066 R8): `file-history`,
`sessions` and `~/.sxh.json` follow [the protected paths](protocol/permissions.md#protected-and-critical-paths).
The table below is what sxh refuses beyond Claude Code: the daemon's
socket, pid, log, database and the files it sources or restarts from,
which Claude Code, having no daemon, does not have
([differences](differences-from-cc.md)).

| Path | Why |
|---|---|
| the runtime directory in use and `<data_dir>/run` | they hold the daemon's socket |
| the socket path, and the previous default `<data_dir>/sxh.sock` | whoever replaces the socket impersonates the daemon |
| `<socket>.pid` (beside the socket), the legacy `<data_dir>/sxh.pid`, `<data_dir>/daemon.log` | `sxh daemon stop` signals the pid in `<socket>.pid` when that process is a live sxh-daemon; otherwise it asks the daemon on the socket (`runtime.shutdown`) |
| `database.path` and its `-wal`, `-shm`, `-journal` and `.lock` files | every conversation, grant and rule |
| `<data_dir>/http.token` | the HTTP bearer token |
| `<data_dir>/shell-snapshots`, and `<data_dir>/shell` except `shell/output` | the shell snapshot is sourced before every command |
| `<data_dir>/session-env` | what a `SessionStart` hook exported for the session's later commands |
| `<data_dir>/.credentials.json` | sign-in tokens (stored, unwired: [storage](cc-parity/claude-storage.md)); Claude Code's own rule |
| `<data_dir>/credentials.json`, `credentials-meta.json` (and the ones of `~/.sxh`) | API keys stored by `sxh auth set` without a Keychain or secret service, and the salt of their ids: written like Claude Code's sign-in tokens ([Stored API keys](#stored-api-keys)) |
| `<data_dir>/procs` | records of background processes the daemon restarts and stops |

Command output saved for the model stays writable:
`<data_dir>/projects/<slug>/<session>/tool-results`, and
`<data_dir>/shell/output` for a session without a workspace. The rest of the
data directory (memory, plans, worktrees, artifacts) follows the ordinary
rules.

What counts as a write:

- a file-edit tool whose path is one of these paths or lies below one of
  the folders;
- a shell command with an output redirection to such a path, or one of
  `rm`, `rmdir`, `mv`, `cp`, `mkdir`, `touch`, `tee`, `ln`, `chmod`,
  `chown`, `truncate`, `install`, `dd` or `sed -i` naming it;
- a path that **leads into** them: relative paths are taken from the
  workspace, `~/` from the home directory, and symlinks are resolved
  (also below a link, for files that do not exist yet).

The denial explains itself, for example:

```
this path is in, or leads into, the sxh daemon's folder /run/user/1000/sxh/3f9a1c2e.
The daemon acts on the files there (its socket, shell snapshots and process records),
so tools cannot write them. A person can check the daemon with `sxh daemon status`.
```

Reading these paths is not affected. A shell command that hides its
target (a variable, a script, `python -c`) is not recognised: the check
stops mistakes and plain attempts, and the `0700` modes remain the
boundary against other users.

## Stored API keys

The keys `sxh auth set` stores without a Keychain or secret service,
`~/.sxh/credentials.json`, `~/.sxh/credentials-meta.json` (the salt of
the key ids `sxh auth status` shows, and the store and endpoint of each
key) and the HTTP transport's generated `http.token` are handled as
Claude Code 2.1.346 handles its `~/.claude/.credentials.json` (owner
decision 2026-12-15, "Match Claude Code fully"; OWN-066 R9, superseding
the AUTH-08 guard of the security review 2026-12-11):

- **A write is refused** in every mode, `bypassPermissions` included,
  with the reason `sxh keeps the API keys `sxh auth set` stored here;
  tools cannot write them` (`sxh keeps its sign-in tokens here; tools
  cannot write them` for `.credentials.json`). The decision's source is
  `protected`.
- **A read is an ordinary read** outside the working directories: it
  asks in `default`, `acceptEdits` and `plan`, the classifier decides in
  `auto`, `dontAsk` refuses it and `bypassPermissions` runs it. A shell
  command is not inspected for a possible key read (`cat
  ~/.sxh/credentials.json`, `security find-generic-password`,
  `secret-tool lookup`): it gets the ordinary Bash handling.
- **The sandbox leaves them readable** (read-only), as Claude Code's
  sandbox leaves its credentials file readable unless
  `sandbox.credentials.files` names it; name them there to hide them
  ([sandbox](protocol/sandbox.md)).

So ordinary skill and plugin use is never asked about as a key read: a
skill's bundled script (`SK=~/.sxh/skills/x && node
$SK/scripts/start.mjs`) gets Claude Code's ordinary Bash prompt, with no
"High risk" line, in every mode (OWN-066; live captures in
`docs/cc-parity/captures/permission-modes/`).

## Authorization boundaries

- A **client connection is never an authorization boundary**. Approval
  authority comes from the session attachment role (`approver`+), checked
  by the protocol layer against the approval's session. **(PRD)**
- Observers attempting to approve receive `-32004 denied`.
- Attachments are independent of transport connections: re-attach and
  the role is restored; disconnecting never resolves approvals.

## Restarts

Approvals are persisted before publication. Daemon shutdown leaves
waiting approvals `PENDING` (the interrupted execution simply stops
waiting); startup re-publishes them to newly attached approvers and
expires lapsed ones. A decision made after the restart is still recorded
and audited.

## Audit

`permission.requested/approved/denied/expired` are durable events with
the request id, tool, operation, resource and resolution metadata —
replayable from the event log like any other fact.
