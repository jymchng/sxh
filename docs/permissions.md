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

| Path | Why |
|---|---|
| the runtime directory in use and `<data_dir>/run` | they hold the daemon's socket |
| the socket path, and the previous default `<data_dir>/sxh.sock` | whoever replaces the socket impersonates the daemon |
| `<socket>.pid` (beside the socket), the legacy `<data_dir>/sxh.pid`, `<data_dir>/daemon.log` | `sxh daemon stop` signals the pid in `<socket>.pid` when that process is a live sxh-daemon; otherwise it asks the daemon on the socket (`runtime.shutdown`) |
| `database.path` and its `-wal`, `-shm`, `-journal` and `.lock` files | every conversation, grant and rule |
| `<data_dir>/http.token` | the HTTP bearer token |
| `<data_dir>/shell-snapshots`, and `<data_dir>/shell` except `shell/output` | the shell snapshot is sourced before every command |
| `<data_dir>/session-env` | what a `SessionStart` hook exported for the session's later commands |
| `<data_dir>/file-history` | the file versions a rewind restores |
| `<data_dir>/sessions` | the registry of session sockets |
| `<data_dir>/.credentials.json` | sign-in tokens (stored, unwired: [storage](cc-parity/claude-storage.md)) |
| `<data_dir>/credentials.json` (and `~/.sxh/credentials.json`) | API keys stored by `sxh auth set` without a Keychain or secret service |
| `~/.sxh.json` and its `.lock` | the global state file (trust mirror, account keys) |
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
