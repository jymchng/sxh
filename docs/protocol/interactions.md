# Protocol: questions and plan approval

An **interaction** is a durable request from the model to the humans attached
to a session. There are two kinds:

- `question`: the model called `ask_user_question`.
- `plan`: the model called `exit_plan_mode` and waits for its plan to be
  approved.

The tool call blocks until an authorised client answers through
`interaction.answer`. Nothing else produces an answer: not a timeout, not a
daemon restart, not a message from another agent. The first answer wins.

Permission modes, including plan mode enforcement, are in
[permissions.md](permissions.md).

## Capability strings

| String | Meaning |
|---|---|
| `questions` | The `ask_user_question` tool and the `interaction.*` methods exist. |
| `plan_mode` | Plan mode is enforced by the daemon and `exit_plan_mode` exists. |
| `plan_files` | `plan.get` and `plan.update` exist. |

## Lifecycle

1. The tool validates its input and the daemon commits, in one transaction:
   the interaction (`PENDING`), a conversation item of type `question` or
   `plan`, `message.created` for that item, and `interaction.requested`.
2. The turn moves to `WAITING_FOR_APPROVAL` with `turn.status_changed {from:
   "RUNNING", to: "WAITING_FOR_APPROVAL", reason: "question" | "plan"}`.
3. A client answers (`interaction.answer`) or declines
   (`interaction.cancel`). The daemon commits the new state, the updated item
   (`message.updated`) and `interaction.answered` or `interaction.cancelled`.
   The turn goes back to `RUNNING` (`turn.status_changed`, same `reason`) and
   the tool returns its result to the model.

Other endings:

| Cause | Interaction | Turn |
|---|---|---|
| `turn.cancel` | `CANCELLED`, reason `requesting execution cancelled` | `CANCELLED` |
| Daemon restart | `CANCELLED`, reason `daemon restart` | `INTERRUPTED` |
| `permissions.interaction_timeout` elapsed | `EXPIRED`, reason `timeout` | continues; the tool tells the model nobody answered |

After a restart nothing waits any more: answering the cancelled interaction is
a conflict, and the session accepts new turns. `session.delete` removes the
session's interactions (its plan file stays under `<data_dir>/plans`).

## Tools

### `ask_user_question`

```json
{
  "questions": [
    {
      "question": "Which database should the service use?",
      "header": "Database",
      "options": [
        {"label": "SQLite", "description": "Embedded, no server"},
        {"label": "Postgres", "description": "Needs a server"}
      ],
      "multi_select": false
    }
  ]
}
```

1 to 4 questions; each has 2 to 6 options with distinct labels; question texts
are distinct; `header` is a short chip label (at most 40 bytes). The client
adds its own free-text choice (the `{other}` answer). The tool result lists
each question with its answer. When the user declines, or the interaction
expires, the result says so and is an error result; the turn continues.
Invalid input is an error result without an interaction.

### `exit_plan_mode`

```json
{"plan": "# Plan\n1. …"}
```

Only offered to the model while the session is in plan mode, and only valid
then (otherwise an error result). In a session whose plan mode is inherited
from its parent session it is an error result too (the child reports its plan
to the parent). The daemon writes the plan to the session's plan file, then
raises a `plan` interaction. On approval the session leaves plan mode (the
answer's `next_mode`) and the tool result contains the plan **as it stands in
the plan file at that moment** (the user may have edited it), saying whether it
was edited. On rejection the session stays in plan mode and the (error) result
carries the feedback.

Both tools declare the `agent` effect and never need a permission approval of
their own (only an explicit deny rule blocks them). They are not subject to the
tool timeout (`tools.shell_timeout`): they wait until answered, cancelled,
expired (`permissions.interaction_timeout`) or the turn is cancelled.

While the session is in plan mode, every model call's system prompt carries a
plan-mode section: explore read-only, ask with `ask_user_question` when
unclear, present the plan with `exit_plan_mode`, implement only after
approval.

## Objects

### Interaction

| Field | Type | Meaning |
|---|---|---|
| `id` | string | `int_…` |
| `session_id`, `turn_id`, `call_id` | string | Where it comes from. |
| `kind` | `question`\|`plan` | |
| `payload` | object | Question: `{questions: [...]}` as in the tool input. Plan: `{plan, plan_path}`. |
| `state` | `PENDING`\|`ANSWERED`\|`CANCELLED`\|`EXPIRED` | |
| `answer` | object | Present when `ANSWERED`. |
| `answered_by` | string | Client id that answered or cancelled (`system` for the daemon). |
| `note` | string | Reason of a cancellation or expiry. |
| `item_id` | string | The conversation item. |
| `required_role` | `controller`\|`approver` | Role needed to answer. |
| `created_at`, `resolved_at`, `expires_at` | RFC 3339 | `expires_at` only with a timeout. |

### Conversation items

Items of type `question` and `plan` hold the payload fields plus
`interaction_id`, `call_id`, `kind`, `state`, and after resolution `answer`,
`answered_by` and `note`. A transcript therefore renders from
`conversation.history` alone. A decided plan item holds the plan as it stood
when it was decided. These items are not sent to the model; the model sees the
tool call and its result.

## Methods

### `interaction.list`

Role: read. Params `{session_id?, state?}` (`state` is one of the four states;
anything else is `-32602`). Result `{interactions: [...]}`, newest first.

### `interaction.get`

Role: read. Params `{interaction_id}`. Result: the interaction. Error `-32001`
when unknown.

### `interaction.answer`

Params `{interaction_id, answer, idempotency_key?}`. Result: the interaction.

Role: **controller** for a question, **approver** for a plan, on the
interaction's session.

Question answer:

```json
{"answers": {
  "Which database should the service use?": "SQLite",
  "Which features?": ["auth", "export"],
  "Anything else?": {"other": "keep it small"}
}}
```

Keys are the question texts. Every question must be answered. A value is one
option label, a list of labels (only for `multi_select`), or `{"other":
"<free text>"}`.

Plan answer:

```json
{"approved": true, "next_mode": "acceptEdits", "feedback": "optional"}
```

`next_mode` is `acceptEdits` or `default` (the default) and only valid with
`approved: true`. Approving switches the session's `permission_mode` in the
same transaction as the answer and emits `session.config_changed`. With
`approved: false` the session stays in plan mode and `feedback` goes to the
model.

Errors: `-32602` malformed answer; `-32002` the interaction is already
resolved, including after a restart cancelled it (a retry with the
`idempotency_key` of the winning answer returns the stored interaction
instead); `-32001` unknown interaction; `-32000` not attached; `-32004`
insufficient role (an observer, or a controller deciding a plan); `-32005` the
interactions module is not running.

### `interaction.cancel`

Params `{interaction_id, reason?}`. Same role as answering. Declines the
interaction (Esc in the dialog): it becomes `CANCELLED`, the tool tells the
model the user declined, and the turn continues. To stop the turn instead, use
`turn.cancel`.

### `plan.get`

Role: read. Params `{session_id}`. Result `{session_id, path, content, exists,
updated_at?}`. The plan file is `<data_dir>/plans/<session-id>.md`.

### `plan.update`

Role: **controller**. Params `{session_id, content}` (at most 1 MiB). Replaces
the plan file atomically and emits `plan.updated`. A client uses it to save the
plan after editing it in `$EDITOR`. Result: the plan. Errors: `-32602` missing
`content` or too large; `-32001` unknown session.

## Events

All durable.

| Event | Payload |
|---|---|
| `interaction.requested` | `{interaction_id, session_id, turn_id, call_id, kind, item_id, state: "PENDING", payload, required_role, created_at, expires_at?}` |
| `interaction.answered` | `{interaction_id, session_id, turn_id, call_id, kind, item_id, state: "ANSWERED", answer, answered_by, resolved_at}` |
| `interaction.cancelled` | `{interaction_id, session_id, turn_id, call_id, kind, item_id, state: "CANCELLED" \| "EXPIRED", reason, cancelled_by, resolved_at}` |
| `plan.updated` | `{session_id, by, bytes, path}` |
| `turn.status_changed` | `reason` is `question` or `plan` while an interaction holds the turn |
| `session.config_changed` | emitted with a plan approval: `changed: {permission_mode}` |

Timestamps in event payloads are Unix nanoseconds.

## Authorization summary

| Method | Attachment on the session |
|---|---|
| `interaction.list`, `interaction.get`, `plan.get` | — (reads) |
| `interaction.answer`, `interaction.cancel` | controller for a question, approver for a plan (session of `interaction_id`) |
| `plan.update` | controller (`session_id`) |

## Example: a question round trip

```
→ turn.submit {session_id, input: "set up the database"}
← event interaction.requested {interaction_id: "int_1", kind: "question", payload: {questions: [...]}, required_role: "controller"}
← event turn.status_changed {from: "RUNNING", to: "WAITING_FOR_APPROVAL", reason: "question"}
→ interaction.answer {interaction_id: "int_1", answer: {answers: {"Which database?": "SQLite"}}}
← {id: "int_1", state: "ANSWERED", answer: {...}, answered_by: "tui-1", ...}
← event interaction.answered, message.updated, turn.status_changed {to: "RUNNING", reason: "question"}
```
