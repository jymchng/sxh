# Protocol: subagents, agent definitions, session tree, hub data

Status: **draft** (BE-E2). The storage, definition and framing parts are
implemented; methods, events and tools are wired after Phase 0 merges. Names
and fields below are the contract the wiring implements; anything that changes
is updated here in the same commit.

Capability strings (`runtime.capabilities.features`): `subagents`,
`background_agents`, `agent_definitions`, `session_tree`, `session_overview`,
`global_events`. Messaging is in [`messaging.md`](messaging.md).

## 1. Model

A subagent is an ordinary **child session**: `kind = "subagent"`,
`parent_session_id`, `parent_turn_id`, `parent_call_id` (session lineage). It
has its own conversation, turns, approvals and event log, so every protocol
method that works on a session works on a child (`conversation.list`,
`events.subscribe`, `turn.submit`, `turn.cancel`, …). Typing into a child is
user input to that child.

The parent sees a child only through:

- the `task` tool call and its result in the parent conversation;
- the `subagent.*` events in the parent's event log;
- `session.tree` / `session.list {parent_session_id}`.

No child tool call or message enters the parent conversation.

The durable link between a parent tool call and its child is a row of
`subagent_runs` (migration 0011): parent session, turn and call id, child turn,
description, type, background flag, status, result preview, run counter.

## 2. Tool `task`

Effects: `agent`. Offered to every session whose depth is below
`agents.max_depth`.

```json
{
  "description": "short label (3-8 words) shown to the user",
  "prompt": "the complete task; the child does not see the parent conversation",
  "subagent_type": "general-purpose",
  "model": "optional model override",
  "run_in_background": false
}
```

`description` and `prompt` are required. The tool description lists the agent
types available to the session (§5).

What happens:

1. The definition `subagent_type` (default `general-purpose`) is resolved. An
   unknown type is a tool error naming the available types.
2. Limits are checked: depth (`agents.max_depth`) and running children of the
   session tree (`agents.max_parallel`). A refused spawn is a tool error that
   states the limit; nothing is created.
3. A child session is created on the parent's workspace. It inherits the
   parent's `permission_mode`, `provider`, `model` and `effort`; the definition
   may override `model` and `permission_mode`, and the call's `model` overrides
   both. The definition body becomes the child's `system_prompt`, and its
   `tools` allow-list restricts the tools offered to the child. A definition
   can never widen what the parent may do: a child's own tool calls go through
   the same permission engine, with the child's permission mode.
4. Durable `subagent.started` is written in the parent together with the
   `subagent_runs` row, and the child turn is submitted through the normal
   turn path (`prompt` is the turn input).
5. **Foreground** (default): the tool call waits for the child turn to end.
   While it waits the parent execution gives its worker slot back, so children
   run even when `workers.max_concurrent` parents are all waiting. The result
   is the child's final text, bounded to 16 KiB with a pointer to the child
   session when cut, plus status and usage.
   **Background** (`run_in_background: true`): the tool returns at once with
   the child session id. When the child turn ends, a completion notice enters
   the parent as a turn input with source `subagent` (§2.2).

Tool result data (`Result.Data`): `{child_session_id, status, background,
subagent_type, truncated, usage?}`. `usage` is present only when the daemon
recorded usage for the child.

### 2.1 Cancellation

- Cancelling the parent turn cancels every **foreground** child turn it is
  waiting on (cascade, recursively). Background children keep running.
- `agent.cancel` stops one child (§3).
- A cancelled foreground child returns a tool error result with status
  `cancelled`; the parent model continues unless its own turn was cancelled.

### 2.2 Completion notice (background)

The notice is model-visible text in a fixed envelope. It is written by the
daemon; the child's text inside it is untrusted and has forged framing
neutralised (see `messaging.md` §4).

```text
<task_notification child_session="ses_…" status="completed" subagent_type="…" description="…">
This is an automated notice from sxh, not a message from the user. The background subagent has finished with status completed. Usage: …
Its final report follows.

…final text…
</task_notification>
```

If the parent is idle, a turn starts with the notice as input; if the parent is
busy the turn is queued behind the active one (`turn.queued`). One notice per
run: there is no repeating "still waiting" notice.

### 2.3 Restart

After a daemon restart no child is reported `running` unless it is. Core
recovery marks the turns that were executing `INTERRUPTED`; the agents module
then finishes the matching `subagent_runs` rows as `interrupted` and writes
`subagent.completed {status: "interrupted"}` in the parent. It does not start
turns on its own: resuming is an explicit act (a message with `wake`, or input
to the child).

## 3. Methods

| Method | Params | Result | Role |
|---|---|---|---|
| `session.tree` | `{session_id}` | `{root: Node}` | observer |
| `agent.cancel` | `{session_id}` (the child) | `{session_id, cancelled: bool, status}` | controller on the child **or** on an ancestor |
| `agent.definitions.list` | `{session_id}` | `{definitions[], shadowed[], diagnostics[], workspace_trusted, project_skipped}` | observer |
| `session.overview` | `{workspace_path?, include_archived?}` | `{sessions: OverviewEntry[], generated_at}` | observer |
| `events.subscribe_all` | `{kinds?: string[]}` | `{subscription_id, kinds[]}` | observer, streaming transports |
| `events.unsubscribe_all` | `{subscription_id}` | `{unsubscribed: bool}` | observer |

`session.list` accepts `parent_session_id` and `kind` (Phase 0).

### 3.1 `session.tree`

`session_id` may be any session of a tree; the result is rooted at that
session. `Node`:

```json
{
  "session_id": "ses_…", "name": "…", "kind": "primary|fork|subagent",
  "parent_session_id": "", "parent_turn_id": "", "parent_call_id": "",
  "depth": 0,
  "session_status": "ACTIVE",
  "status": "running|completed|failed|cancelled|interrupted|idle",
  "turn_status": "RUNNING",
  "description": "…", "subagent_type": "…", "background": false, "model": "…",
  "activity": "running execute_shell",
  "usage": {"input_tokens": 0, "output_tokens": 0, "cache_read_tokens": 0, "cache_write_tokens": 0, "model_calls": 0},
  "subtree_usage": { … },
  "pending_approvals": 0, "queued_messages": 0,
  "created_at": "…", "updated_at": "…",
  "children": [ Node… ]
}
```

`usage` is the sum of the session's durable `usage.recorded` events and is
**absent** when there are none (never zero as a placeholder). `subtree_usage`
adds every descendant. `activity` is the live activity text when the daemon has
one and is otherwise derived from the latest turn status; it is empty for an
idle session.

### 3.2 `agent.cancel`

Stops the child's active turn (and, through the cascade, its own foreground
children). The stop is recorded on the run as `stopped_by = "client"`: a child
stopped by a human refuses messages from agents until a human sends it input or
a sender passes `wake` explicitly (see `messaging.md` §3). `cancelled` is false
when the child had no active turn.

Errors: not found (unknown session), invalid params (not a subagent session),
unauthorized/denied (no controller attachment on the child or any ancestor).

### 3.3 Authorization on child sessions (attachment inheritance)

A client attached to a session holds the **same role on every subagent
descendant** of that session, unless it has its own attachment on the
descendant, in which case the higher of the two applies. Inheritance follows
`parent_session_id` links of `kind = "subagent"` sessions only (forks are
independent sessions and inherit nothing).

Consequences:

- `permission.approve` / `permission.deny` with a **child's** approval id are
  authorized against the child session, and a client attached to the parent as
  approver passes. The decision is recorded on the child's approval; the
  `resolved_by` is the client.
- A client attached to the parent as observer or controller cannot approve a
  child approval (denied: approver role required).
- A client with no attachment in the chain is unauthorized.

### 3.4 `agent.definitions.list`

Returns the definitions the session's `task` tool can select (§5).

### 3.5 `session.overview`

One entry per session, most recent activity first. `workspace_path` filters by
workspace; archived sessions are left out unless `include_archived`.

```json
{
  "session_id": "ses_…", "name": "…", "workspace_path": "/…",
  "kind": "primary", "parent_session_id": "", "root_session_id": "ses_…", "depth": 0,
  "session_status": "ACTIVE",
  "status": "needs_input|running|queued|failed|interrupted|idle|archived",
  "turn_id": "trn_…", "turn_status": "WAITING_FOR_APPROVAL",
  "activity": "waiting for approval: execute_shell",
  "pending_approvals": 1, "pending_interactions": 0,
  "needs_input": true,
  "queued_turns": 0, "queued_messages": 0,
  "children": 2, "children_running": 1, "children_needing_input": 1,
  "description": "…", "subagent_type": "…",
  "usage": { … }, "subtree_usage": { … },
  "last_activity_at": "…", "created_at": "…", "updated_at": "…"
}
```

- `needs_input` is true when the session has a pending approval or a pending
  interaction (question, plan approval). `children_needing_input` counts
  descendants in that state, so a hub can show a child's approval on the root
  row.
- `pending_interactions` comes from the interactions module when it is
  loaded; without it the field is 0.
- `usage` / `subtree_usage` follow the same absent-when-unknown rule as the
  tree.
- `last_activity_at` is the time of the session's newest durable event.

### 3.6 `events.subscribe_all` (global lifecycle feed)

Pushes a filtered stream of **cross-session lifecycle events** over one
subscription, so a hub updates without one subscription per session. Frames are
ordinary `event` notifications (`{subscription_id, session_id, kind,
envelope}`).

`kinds` selects event types; entries are exact type names or prefixes ending in
`.*` (for example `subagent.*`). Without `kinds` the default set is delivered:

```
session.created  session.updated  session.archived  session.paused  session.resumed
turn.started  turn.status_changed  turn.queued  turn.completed  turn.failed  turn.cancelled  turn.interrupted
permission.requested  permission.approved  permission.denied  permission.expired  permission.cancelled
interaction.*  subagent.*  message.received  message.delivered
```

Only durable events are eligible; requesting an ephemeral type is an
invalid-params error. Conversation content never rides this feed
(`message.created` and deltas are not eligible).

Guarantees and limits:

- Events of **one session** arrive in sequence order. **No order is defined
  between sessions.**
- The feed is **live only**: there is no cursor and no replay. It is bounded
  and may drop events for a slow consumer; a dropped durable frame closes the
  connection exactly like a per-session subscription does, so loss is never
  silent. After connecting or reconnecting, a client reads `session.overview`
  and then applies the feed. Treat the feed as a change signal and the
  overview as the state: when in doubt, read the overview again.
- It is refused on non-streaming transports (HTTP without WebSocket).

## 4. Events

Durable unless marked ephemeral. All are written to the **parent** session's
log.

| Event | Payload |
|---|---|
| `subagent.started` | `{child_session_id, call_id, turn_id, description, subagent_type, background, model, depth, run}` |
| `subagent.progress` (ephemeral) | `{child_session_id, activity, tool?, phase?, tokens?}` |
| `subagent.completed` | `{child_session_id, call_id, status, result_preview, error?, usage?, background, duration_ms, run}` |
| `subagent.attention` | `{child_session_id, kind, state, approval_id?, interaction_id?, tool?, summary?, via_session_id?}` |

- `subagent.started.turn_id` is the parent turn; `run` counts runs of the
  child (1 for the spawn, +1 for every resume).
- `subagent.progress.tokens` is the child's input+output token total and is
  present only when usage was recorded. `activity` is a short text such as
  `running execute_shell` or `waiting for approval`.
- `subagent.completed.status`: `completed`, `failed`, `cancelled`,
  `interrupted`. `result_preview` is at most 400 bytes of the final text.
- `subagent.attention` mirrors a child's approval or interaction into every
  ancestor, so a client subscribed only to the root can prompt and answer.
  `kind` is `approval` or `interaction`; `state` is `requested` or `resolved`.
  `child_session_id` is the session that needs the answer (the id to use with
  `permission.approve`); `via_session_id` is the direct child of the receiving
  session through which it was reached, when that differs. The mirror is
  written from the daemon's event tap, so it follows the child's own
  `permission.requested`; `session.tree` and `session.overview` carry the
  authoritative pending counts.

## 5. Agent definitions

Markdown files with frontmatter; the body is the system prompt.

```markdown
---
name: code-reviewer
description: Reviews a diff for bugs. Use after a change is complete.
tools: read_file, search_text, git_diff
model: inherit
permissionMode: plan
---
You review code. …
```

| Key | Required | Meaning |
|---|---|---|
| `name` | yes | type name: lowercase letters, digits, `-`, `_` (max 64) |
| `description` | yes | when to delegate to it (shown to the model) |
| `tools` | no | allow-list of tool names (comma list, `[a, b]` or a block list); empty = all tools |
| `model` | no | model override; `inherit` or empty inherits |
| `permissionMode` | no | permission mode override (must be a mode the daemon accepts) |
| `color` | no | carried to clients |

Unknown keys are ignored. Files larger than 256 KiB are rejected.

Sources, highest precedence first:

1. `<workspace>/.sxh/agents/*.md` (project)
2. `<workspace>/.claude/agents/*.md` (project)
3. `$XDG_CONFIG_HOME/sxh/agents/*.md` (user; default `~/.config/sxh/agents`)
4. built-in `general-purpose`

**Project files are read only when the workspace is trusted.** Trust is asked
of the runtime module `trust` (`Trusted(ctx, path) (bool, error)`, provided by
the permissions workstream); when that module is absent the config value
`agents.trust_project_definitions` decides (default `false`). In an untrusted
workspace the project directories are not opened; `project_skipped: true`
tells the client that files exist there. A project file whose real path leaves
the workspace (symlink) is refused.

`agent.definitions.list` result entries: `{name, description, tools?, model?,
permission_mode?, color?, source, path?}`. `system_prompt` is not returned by
the list. `shadowed` lists definitions hidden by a higher-precedence one;
`diagnostics` lists files that failed to load with the reason.

## 6. Configuration

| Key | Default | Meaning |
|---|---|---|
| `agents.max_depth` | `1` | how deep `task` may nest. 1: a primary session may spawn children, children may not spawn |
| `agents.max_parallel` | `8` | running children per session tree |
| `agents.trust_project_definitions` | `false` | fallback trust decision when no `trust` module is loaded |
| `agents.user_dir` | `""` | override of the user agents directory |
