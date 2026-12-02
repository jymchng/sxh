# Permission policy guide

The permission system answers one question per tool execution: **allow**,
**deny**, or **ask** a human. Policy evaluation is deterministic and
ordered; approvals are durable, single-decision and auditable.

## Policy engine

```go
Engine.Evaluate(tool, resource string) Decision{Effect, Reason}
```

- Rules are tool-name globs (`execute_shell`, `write_*`, `git_*`) with an
  effect; **first match wins**; unmatched tools take
  `permissions.default_effect`.
- Defaults: `allow`, with `execute_shell → ask`.
- Resource paths are available for rule extension (v0.1 matches on tool
  name only; resource-aware rules are a planned extension).

Recommended baseline for unattended-but-supervised operation:

```json
{
  "default_effect": "deny",
  "rules": [
    { "tools": ["read_file", "list_directory", "search_files", "search_text",
                "git_status", "git_diff"], "effect": "allow" },
    { "tools": ["write_file", "edit_file", "create_worktree"], "effect": "ask" },
    { "tools": ["execute_shell", "git_commit", "remove_worktree"], "effect": "ask" }
  ]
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
