# Protocol: turn control and streaming

Status: **implemented** (BE-B). Area of `internal/application/steer.go`,
`internal/runtime/agent` (loop), `internal/history` (tails) and
`internal/server/routes_turns.go`. SDK helpers: `pkg/client/turns.go`.

Capability strings (`runtime.capabilities.features`):

| Feature | Meaning |
|---|---|
| `turn_steer` | `turn.steer`, `turn.steered`, leftovers become a queued turn |
| `tool_output_stream` | ephemeral `tool.started` / `tool.output`, `tool.output_tail` |
| `artifacts_read` | `artifact.get` |
| `edit_hunks` | ephemeral `tool.preview`; `edit` in `Edit` results (§2, "Edit hunks") |
| `write_hunks` | `edit` in the `tool.preview` and the result of a `Write` that replaces a file (§2, "Edit hunks") |
| `usage_estimates` | ephemeral `usage.estimated` while a response streams |
| `tool_allowed_by` | a tool result's `allowed_by`: why the policy let the call run without a rule |
| `tool_allowed_by_rule` | `allowed_by: "rule"` on the result of a call an allow rule let run |
| `tool_input_issues` | `input_issues` on the result of a call whose input the tool's schema refused: the validator's list of issues |
| `tool_allowed_rule` | `allowed_by: "rule_parts"` and `"hook"`, and `allowed_rule`, the allow rule that let a call run |
| `tool_use_result` | a tool result's `tool_use_result`: its fields as an object, where `output` is their text; more fields of `read` and `notebook` (§2, "Results as objects") |
| `tool_input_changed` | `input_changed: true` on the result of a call that ran with an input a PreToolUse hook changed |
| `message_started` | ephemeral `message.started` when a response starts streaming |
| `item_start_usage` | an assistant item's `start_usage`: the usage its response's first event reported |
| `provider_retry_events` | ephemeral `provider.retrying` before each retry of a model call |
| `turn_error_messages` | a turn a provider failure ended carries Claude Code's text of it: `error_message` in `turn.failed` and `Turn`, `error_*` metadata (§5.1) |
| `queue_mid_turn` | queued user prompts are delivered to the running turn at its next tool-round boundary (`turn.queued_delivered`); `turn.submit {delivery}` |
| `notice_mid_turn` | queued task notifications (process exit, monitor event/end, subagent completion) are taken at the next tool round too, unwrapped, with `source` on the item; queued ones start together as one turn (BG-29) |
| `turn_send_now` | `turn.send_now`: the queued prompts go to the running turn at once (running shells and subagents move to the background, else the turn is interrupted); ephemeral `turn.send_now` |
| `queue_batch_start` | queued user prompts still waiting when a turn starts join it as one turn (`delivered: "turn_start"`), as Claude Code's queue processor runs them |
| `goal_mid_turn` | a goal set while a turn runs: its `Goal set: <condition>` (`source: system`, `trigger: goal_start`) is taken by the running turn at its next tool round as a message from the user, and the goal is checked when that turn stops |
| `send_now_held` | `turn.send_now {held: true}`: the client holds slash commands queued behind the turn, and send now pushes the turn to its end so that they run; a command turn submitted with `delivery: "mid_turn"` (a custom command or skill sent now) is delivered into the running turn and raised by send now |
| `send_now_cut` | a turn that `turn.send_now` interrupted ends with `metadata.interrupted_by = "send_now"` and `interrupted_by` in `turn.cancelled` |
| `cancel_drops_prompt` | `turn.cancel {restore_prompt: true}`: a user's turn cancelled before any output leaves the conversation; `session.rewound {reason: "cancelled_before_output"}` follows `turn.cancelled` (§9) |
| `queue_joined_named` | `turn.started {joined}` names the queued turns whose prompts start the turn with it; in a print session (`mcp_non_interactive`) those prompts reach the model as one text, a line each (item field `joined: "line"`) |
| `cancel_put_back` | `turn.cancel {put_back: <queued turn id>}`: a prompt the cancelled turn took mid-turn goes back to the queue when the model has not answered it; `turn.queued` and `turn.queued_put_back` precede `turn.cancelled` (§9.3) |
| `model_requesting` | ephemeral `model.requesting` right before each model request of a turn (§2), sent only to subscriptions that accept it (`events.subscribe {accept: ["model.requesting"]}`) |
| `model_requesting_took` | `model.requesting` carries `took`: the ids of the queued prompts the running turn took at the boundary before this request (their `turn.queued_delivered` is a stored event, not ordered against this one) |
| `turn_max_turns` | `turn.submit {max_turns: <number>}` (print mode's `--max-turns`, kept as `metadata.max_turns`): a model request whose number in the turn (2 or more) is above it is not made (`1`, `1.5` and a negative number end after the first response, `2` after the second): the calls of the response before ran, their results are recorded, and the daemon ends the turn in place of that request. The turn ends as `turn.cancelled` with `error: "max_turns"`; no `context {source: "interrupt"}` is recorded, so the next prompt follows the calls' results. A turn whose last allowed response calls no tool completes as usual |
| `key_helper_failed` | ephemeral `provider.key_helper_failed` when the provider's `apiKeyHelper` failed while a model request of the turn was made (§2); the request goes on with the key of the environment when there is one, and its `Authorization` header is then `Bearer` alone |
| `stop_records` | a user's stop (`turn.cancel`, `agent.cancel`) keeps the reply so far as an `assistant_message` and records `context {source: "interrupt"}`; a tool running then gets the refusal result (§9.1) |
| `approval_notes` | the note given with a "Yes" to a tool call (`permission.approve {note}`) is a `context` item of source `approval_note` after the call's result; the model gets it after the result, clients show it as the user's prompt (§9.2) |
| `tool_result_media` | `tool_result` items may carry `parts` (text, image and document blocks the model received), `read` (a `Read` summary) and `notebook` (a `NotebookEdit` summary) (§2, "Media and read summaries") |
| `tool_result_mcp` | a `tool_result` item of an MCP tool's call may carry `mcp_error_source`, `structured_content`, `resource_links` and `mcp_meta` (§2, "Results of MCP tools") |
| `mention_attachments` | the files, folders, MCP resources and agents a prompt names with `@` are read into the turn; `user_message` items carry `attachments`, `mention_images`, `mention_notes` and `mentions` (§8.2) |
| `image_input` | `turn.submit {input}` takes `{type: "image"}` blocks, inline or sent before with `input.image.upload`; the model gets them as image blocks of the user message (§8.1) |
| `image_errors` | an image that cannot be sent (damaged, unreadable) no longer refuses the prompt: `input.image.upload` answers with `error`, the `user_message` item's image has `error` instead of `data`, and the model gets `[Image could not be processed: <error>]` in its place (§8.1) |
| `image_files` | the images of a prompt are saved to files the model is told about (`[Image: source: <path>]`, or a system message for a mid-turn prompt), and the `user_message` item's images carry their `path` (§8.1) |
| `input_blocks` | `turn.submit {input}` takes an array of text blocks; the turn's user message reaches the model as one text block each (§8) |
| `turn_resume` | a turn whose execution a planned restart or a crash cut off is resumed by the next daemon: durable `turn.suspended` and `turn.resumed`; a crash loop ends with `turn.interrupted {interrupted_by: "daemon_crash"}` (§6) |

The turn queue itself (`turn.submit {queue:true}`, `turn.queue.list`,
`turn.queue.remove`, `turn.queued`) is core (feature `turn_queue`, see
[protocol.md](../protocol.md#turn)).

## 1. Steering ("send now")

### `turn.steer`

Params: `{session_id?, turn_id, input, idempotency_key?}`
Role: **controller** on the session of `turn_id` (a `session_id` that does
not own the turn is rejected with -32001).

Result:

```json
{"input_id": "inp_…", "session_id": "ses_…", "turn_id": "trn_…",
 "outcome": "pending" | "queued", "queued_turn_id": "trn_…"}
```

- `outcome: "pending"`: the turn is active (`PENDING`, `RUNNING`,
  `WAITING_FOR_APPROVAL`); the input is stored and injected at the turn's
  next tool-round boundary (below). Durable `turn.steer_accepted`.
- `outcome: "queued"`: the turn already ended (or is `QUEUED` /
  `INTERRUPTED`); the input became a queued turn at once
  (`queued_turn_id`, durable `turn.queued`; it starts immediately when the
  session is free). Input is never lost to the race between "the turn is
  running" on the client and the turn ending in the daemon.
- A repeated `idempotency_key` (per turn) returns the first result.

Errors: -32602 empty `input` or missing `turn_id`; -32001 unknown turn;
-32002 session paused or terminal; -32000/-32004 not attached / observer.

### Delivery (tool-round boundary)

Before **every** model call of the turn (iteration 1 included), once every
tool result of the previous iteration is stored, the daemon drains the
turn's pending inputs in arrival order. Each becomes a `user_message` item

```json
{"text": "…", "steered": true, "input_id": "inp_…"}
```

with durable `message.created` and `turn.steered`, in one transaction per
input. Steered input therefore never lands between a `tool_call` and its
`tool_result`. It is delivered before inter-session messages of the same
boundary (`AtToolRoundBoundary` order: steering, then messages).

### Leftovers

When the turn ends (`COMPLETED`, `FAILED`, `CANCELLED`, `INTERRUPTED`)
with undelivered inputs, they are joined (blank line between them) into
**one QUEUED turn** (source `user`, metadata `steered_from=<turn id>`,
`input_ids`), durable `turn.queued`. A daemon restart converts the
leftovers of interrupted turns the same way before queued turns drain.
The queued turn can be taken back into the composer with
`turn.queue.remove`.

### Taking a queued turn back

`turn.queue.remove {turn_id}` → `Turn` (controller). The returned
`Turn.input` is the text to put back into the composer; the turn ends
`CANCELLED` with `error: "dequeued"` and never enters the conversation.

### Mid-turn delivery

Feature `queue_mid_turn` (Claude Code parity: COMP-31,
`docs/cc-parity/research/composer-keys.md` §9). A prompt queued with
`turn.submit {queue: true}` while a turn runs does not wait for the turn
to end: the running turn takes it at its next tool-round boundary.

- **When.** Before every model call of an agent turn **after the first**
  (iteration ≥ 2), once the previous round's tool results are stored and
  after the steering inputs of the same boundary. A response without tool
  calls ends the turn first; the queue then drains as before.
- **What is taken.** Every `QUEUED` turn of the session, oldest first,
  that is a plain agent turn (no `kind`), whose `source` is `user`, that
  is not a command turn (`turn.submit {command}`,
  [extensions](extensions.md#running-a-command-command-turns)) unless
  it was submitted with `delivery: "mid_turn"` (a command sent now,
  feature `send_now_held`, "Send now" below), and
  that was not submitted with `delivery: "turn_end"`, **and** every
  queued task notification (feature `notice_mid_turn`: a process exit, a
  monitor event or end, a subagent completion notice; see
  [processes](processes.md) "Delivery to the agent"; their item and
  `turn.queued_delivered` carry `source`, and the model gets their text
  unwrapped). Other inputs the daemon queued itself (`message`,
  `schedule`, other `system` inputs such as a goal continuation) and
  turns of another kind wait for the turn's end, except a goal's first
  prompt (feature `goal_mid_turn`, below). Send now
  (`turn.send_now`) raises the user's prompts only. Nothing is taken
  while the turn is being cancelled, the session is paused or the daemon
  shuts down: those prompts stay queued.
- **Hooks.** UserPromptSubmit hooks run for each prompt first (as at a
  turn start). A block ends the queued turn `CANCELLED` with
  `error: "blocked: <reason>"`; additional context becomes a `context`
  item after the prompt.
- **Durable result**, one transaction per boundary on the session actor:
  the queued turn ends `CANCELLED` with `error: "delivered_mid_turn"` and
  `metadata.delivered_to = <running turn id>`; a `user_message` item of
  the **running** turn

  ```json
  {"text": "…", "delivered": "mid_turn", "queued_turn_id": "trn_…"}
  ```

  and the events `message.created`, `turn.cancelled` (the queued turn) and

  ```json
  turn.queued_delivered {"session_id": "ses_…", "turn_id": "<running>",
    "queued_turn_id": "trn_…", "item_id": "itm_…", "input": "…",
    "iteration": 2, "delivered": "mid_turn"}
  ```

  Clients drop the prompt from their queue view on the turn's terminal
  status and show the item where it lands, between the tool results and
  the next response.
- **What the model sees.** A user message after the tool results:

  ```
  <system-reminder>
  The user sent a new message while you were working:
  <text>

  This is how sxh surfaces messages the user sends mid-turn — within the running turn, often alongside the next tool result, rather than as a separate conversation turn. Address the message above as you continue this turn.
  </system-reminder>
  ```

  As in Claude Code 2.1.351: a model that takes mid-conversation system
  messages (Claude models from `claude-opus-4-8` on) gets the text
  without the `<system-reminder>` tags, as its own block after the tool
  results; an older Claude model gets it in the tags, added to the last
  tool result after a blank line. Images sent with the prompt follow the
  text, and a mid-conversation system message after it gives the files
  they were saved to (see [§8.1](#81-image-blocks)).

  History rebuilt from storage (later turns, compaction, restart) wraps
  the item the same way.
- **`delivery`** on `turn.submit`: `"mid_turn"` (default, also `""`) or
  `"turn_end"` (stored as turn metadata `delivery`; the TUI uses it for
  the prompts its slash commands produce, which Claude Code runs only at
  the end of the turn). Other values: -32602.
- **Goal set mid-turn** (feature `goal_mid_turn`; Claude Code 2.1.336,
  observed: `/goal` typed while a turn runs sets the goal at once, a
  queued `Goal set: <condition>` prompt reaches the running turn at its
  next tool round, and the goal is checked when that turn stops). The
  goal's first turn (`source: system`, metadata `trigger: goal_start`) is
  taken like a user prompt; its item carries `"source": "system",
  "trigger": "goal_start"` and the text `Goal set: <condition>`, which
  the model gets wrapped as a message the user sent while it worked
  (Claude Code 2.1.351; without the Stop hook note of a goal that starts
  its own turn). Items of older sessions hold the older first prompt,
  which the model gets unwrapped. The goal
  is then evaluated at the end of the running turn (the queued turn ended
  `CANCELLED`, so the goal service no longer waits for it). Clients show
  the item as the prompt `Goal set: <condition>`.
- **Turn start** (feature `queue_batch_start`; Claude Code's queue
  processor runs every queued prompt together as one turn). When a queued
  user prompt starts as a turn (the previous turn ended with no tool round
  left to take them, or Esc cancelled it), the other queued prompts that
  could be delivered mid-turn join it: each ends `CANCELLED`
  `delivered_mid_turn` with `metadata.delivered_to`, and the starting turn
  gets a `user_message` item `{"text", "delivered": "turn_start",
  "queued_turn_id"}` (and `turn.queued_delivered` with `delivered:
  "turn_start"`). The starting turn's `turn.started` names them in
  `joined` (the queued turn ids, in order; feature
  `queue_joined_named`), so a client knows the turn's prompts from its
  first event. The model gets the text unwrapped, as consecutive user
  messages (Claude Code's terminal UI). In a print session
  (`mcp_non_interactive`: `sxh -p`) a joined plain prompt continues the
  prompt before it on a new line of the same text block, as Claude
  Code's print mode sends its queued prompts (`"two\nthree"`); its item
  says `"joined": "line"`. Queued task notifications start together the same way
  (BG-29); prompts with `delivery: "turn_end"` and the daemon's own other
  inputs never join.
- A `turn.queue.remove` racing a delivery is decided by the session actor:
  a delivered turn is no longer `QUEUED` (-32002). The per-turn `effort`
  of a prompt delivered mid-turn is not applied.

### Send now (`turn.send_now`)

Feature `turn_send_now` (Claude Code parity: COMP-30,
`docs/cc-parity/research/composer-keys.md` §9.7; Claude Code's
Ctrl+X Ctrl+S, `sendQueuedNow`). Clients call it for their send-now key
after queueing the draft with `turn.submit {queue: true}`.

Params: `{session_id, interrupt?, held?}`. Role: **controller** (`session_id`).
Result: `{session_id, turn_id?, outcome, queued_turn_ids?}`:

| `outcome` | Meaning |
|---|---|
| `nothing_to_send` | No running agent turn, or no queued prompt it can take (the mid-turn rules above: user prompts, not `delivery: "turn_end"`; command turns submitted with `delivery: "mid_turn"`) and no `held`. Nothing changes. |
| `delivering` | The prompts in `queued_turn_ids` are raised; the daemon works until they are delivered or the turn ends (below). |
| `interrupted` | `interrupt: true`: the turn was cancelled at once (`turn.cancel`); the queue runs next. Claude Code's empty-Enter path. |

Raised prompts are re-checked at once and then every 200 ms:

1. The turn waits for an approval or a question: wait.
2. A tool call runs. An `Bash` call is promoted to a managed
   background process (as `tool.background`; durable `process.started`
   with `promoted`), a foreground `Agent` child is moved to the background
   (as `agent.background`; durable `subagent.backgrounded`, `by_client:
   "send_now"`). Neither is stopped. The call returns at once, the tool
   round ends and the prompts are delivered at its boundary, inside the
   running turn (mid-turn delivery above; durable
   `turn.queued_delivered`). A moved call that has not returned yet is
   waited for (at most 8 checks). A running MCP tool call (`mcp__…`)
   moves too, as an MCP task (durable `mcp.task_started`; its result is
   `MCP tool "<server>/<tool>" was moved to the background as task <id>
   so that a message that arrived while it was running can reach you;
   …`, result data `for_message: true`), unless background tasks are off
   or it waits for an elicitation. The calls of the same response that
   have not started when a call is moved do not run: each gets the error
   result `The user doesn't want to take this action right now. STOP
   what you are doing and wait for the user to tell you how to proceed.`
   (`skipped: true`), no interruption is recorded, and the turn goes on
   with the prompts (Claude Code 2.1.353, live).
3. A tool call that cannot move: wait two checks (an `Bash` or
   `Agent` call that has not started its process or child yet: up to 5 s),
   then interrupt.
4. A model call is in flight: interrupt (as Claude Code, which aborts the
   request so the raised prompt runs at once).
5. Otherwise (between steps): wait.

Interrupting is `turn.cancel`: the turn ends `CANCELLED` and the queued
prompts start as the next turn, together (`queue_batch_start`). The
conversation records it as a user's stop (§9.1: the refusal with its
correction for the call that ran, the refusal for the later calls, the
interrupt `context` item), but without `stop: true`, so no stop reminder
follows the prompts (Claude Code 2.1.353, live). The cut
turn carries `metadata.interrupted_by = "send_now"`, and its
`turn.cancelled` event `"interrupted_by": "send_now"` (feature
`send_now_cut`): Claude Code marks such an interrupt `isBySendNow` and
draws it without its "What should Claude do instead?" question (a tool
call shows `⎿ Interrupted` alone, a cut response no row at all). When the turn ends by
itself first, the queue runs next as usual.

**Held slash commands** (feature `send_now_held`; Claude Code 2.1.341,
live, `docs/cc-parity/captures/cc-2.1.341/sendnow-commands/`). A client
that holds slash commands queued behind the turn (they run on the client
when the turn ends) passes `held: true`. With no prompt raised, the same
checks run (a running `Bash` or `Agent` call moves to the background, an
unmovable one or a model call in flight interrupts the turn), and at the
next tool-round boundary the turn ends without another model call:
cancelled, `interrupted_by: "send_now"`, event outcome
`stopped_for_commands`. A queued prompt or command due for delivery at
that boundary keeps the turn going instead. With prompts raised too, the
prompts are delivered and the turn goes on; the held commands wait for
its end, as in Claude Code. `{interrupt: true, held: true}` cancels at
once with nothing queued (Claude Code with only `!` input queued).

**Commands sent now.** A command turn (`turn.submit {command}`) submitted
with `delivery: "mid_turn"` is taken by the running turn at a tool-round
boundary like a prompt: its `user_message` `{text: "/name args",
slash_command, delivered: "mid_turn", queued_turn_id}`, its prompt (and
stacked commands) as context items, and one user message of the command
tags and the prompt, without the "sent while you were working" frame; its
`allowed_tools` rules join the running turn's. It never joins a turn
started from another queued prompt; without `mid_turn` a command turn
still waits for the turn's end.

Progress is the ephemeral event `turn.send_now`
`{session_id, turn_id, outcome, queued_turn_ids?, moved?, call_ids?,
tool?, reason?, via?}` with `outcome`: `raised`, `moved` (`moved` calls,
`call_ids`), `fell_back_to_cancel` (`reason`: `sampling` or `unmovable`;
`via: "interrupt"` for `{interrupt: true}`), `stopped_for_commands`
(`iteration`), `delivered_early`,
`turn_ended` or `withdrawn` (the prompts left the queue another way). The
TUI shows nothing on `moved`: Claude Code 2.1.336 moves the call without a
notice (the moved shell shows as a background task in the footer).
A command that Send now moved to the background stays tied to its turn:
`turn.cancel` (Stop, Esc) of that turn ends it, as in Claude Code
2.1.345. Once the turn has ended, the command is an ordinary background
task.

`turn.steer` stays: it injects new text at the next boundary without
moving anything (clients of daemons without `turn_send_now`, and SDK
callers that steer with text that is not queued).

## 2. Streaming

### Ephemeral events

| Type | Payload |
|---|---|
| `message.delta` | `{turn_id, iteration, item_id, kind: "text", index, attempt, delta}` — `item_id` is the id the persisted `assistant_message` will have |
| `agent.thinking` | same shape with `kind: "thinking"` (reasoning text) |
| `tool.started` | `{turn_id, iteration, item_id, call_id, name, index, attempt, streamed}` — a tool call of the response `item_id`, announced before it is persisted or run. `streamed: true`: sent while the response streams, as soon as the provider reports the call (OpenAI and Anthropic adapters); `streamed: false`: sent when the response completed, for calls the provider did not announce. Exactly one per call and attempt; a retried attempt (`attempt` > 1) may announce the same `call_id` again |
| `tool.output` | `{turn_id, call_id, tool, stream: stdout\|stderr, chunk, offset}` — live output (shell), line-oriented chunks of at most 4 KiB; `offset` is the chunk's byte offset **within its stream**. Live output stops at 2 MiB per call with one event `{chunk: "", truncated: true}` (the tool result is unaffected) |

| `tool.preview` | `{turn_id, call_id, tool, preview}` — what the call would do, sent **before** its permission check so a prompt can show it. `Edit`: `preview = {edit}` ("Edit hunks" below), computed from the file as it is then; absent when `old_string` does not occur |
| `usage.estimated` | `{turn_id, iteration, item_id, attempt, output_tokens, approximate: true}` — the output of the model call that is streaming now, estimated as streamed characters ÷ 4 (text and reasoning deltas; tool-call input is added when the response completes). At most one every 250 ms per call, and only when the figure changed. `usage.recorded` for the same call replaces it: a client shows the turn's recorded output tokens plus the estimate of the call in flight, and drops the estimate when `usage.recorded` arrives or a later `attempt`/`iteration` starts |
| `message.started` | `{turn_id, iteration, item_id, attempt, message_id?, usage?: {input_tokens, output_tokens, cache_read_input_tokens, cache_creation_input_tokens}}` — a model response's first event (Anthropic `message_start`): the provider's message id and the usage it reported then (output tokens so far, usually 1). Sent before the response's first `message.delta`. `sxh -p --include-partial-messages` writes them as Claude Code's `message_start` (`message.id`, `message.usage`), `api_message_id` and the result's `begun_message_ids` |
| `provider.retrying` | `{turn_id, iteration, attempt, max_attempts, delay_ms, kind, error}` — a model call failed with a retryable error (`kind`: `rate_limit`, `overloaded`, `timeout`, `server`, `network`, …) and attempt `attempt` of `max_attempts` starts after `delay_ms`. Not sent for the first attempt. The turn's own failure, when the retries run out, is the durable `turn.failed` |
| `provider.key_helper_failed` | `{turn_id, iteration, message}` — the provider's `apiKeyHelper` failed (`message`: `exited 3: <its stderr>`, `did not return a value`, `timed out`, `returned output that cannot be used as an API key: …`; never its standard output). `sxh -p` prints `apiKeyHelper failed: <message>` on stderr once a run (feature `key_helper_failed`) |
| `turn.send_now` | progress of `turn.send_now` (§1, "Send now") |
| `model.requesting` | `{session_id, turn_id, iteration, took?}` — the turn is about to send model request `iteration` (after the tool-round boundary's deliveries and the request's hooks; feature `model_requesting`; optional: only subscriptions that accept `model.requesting` receive it, as `context.changed`). `sxh -p --include-partial-messages` writes Claude Code's `system/status` `requesting` for each, with `user_message_uuids` when the SDK host's messages carry a uuid |

Ephemeral events are not ordered against durable ones. A durable
`message.created` (the `assistant_message` or `tool_call` of one model call)
can arrive after the next call's `message.delta`, because durable events
wait for their records. A client that replaces streamed text with the
durable item clears only the text of the same call: an `assistant_message`
whose id is the deltas' `item_id`, or a `tool_call` whose `tool.started`
carried that `item_id`. A client of a daemon that sends no `item_id` can
only clear on any such item.

### Durable tool events

`tool.execution.started {turn_id, tool, call_id, resource}`,
`tool.execution.completed {turn_id, tool, call_id, resource, duration_ms, is_error: false, exit_code?}`,
`tool.execution.failed {turn_id, tool, call_id, reason, is_error: true, exit_code?}`.
`exit_code` is present for tools that report one (shell).

### `tool_result` items

```json
{"call_id": "c1", "output": "model-visible text", "is_error": false,
 "exit_code": 0, "truncated": true, "full_size": 123456, "interrupted": false,
 "artifact": {"id": "art_…", "sha256": "…", "size": 123456, "content_type": "text/plain"}}
```

`interrupted: true` marks the error result of a call that was cut short
or never ran because its turn was cancelled or interrupted: clients show
the call as interrupted, not as failed. The `output` is Claude Code
2.1.353's text for who ended the turn:

| who ended the turn | call that was running | call of the response that had not started |
|---|---|---|
| the user (`turn.cancel`), also send now's interrupt | the refusal + ` Correction to the text above: this call was stopped while running, not refused before it ran. …` | the refusal (`interrupted: true`) |
| the user's "No" to one call | (the refused call: the refusal, `interrupted: true`) | `[Tool call skipped: your task was stopped before this call ran. Run it only if a later message tells you to continue.] [Only the user can tell you that: a message from another session or agent does not count.]` (`interrupted: true`, `skipped: true`) |
| the user's stop of a subagent (`agent.cancel`) | the refusal | the refusal |
| the parent's `TaskStop` of a subagent | `[Tool call not completed: your task was stopped. The call may have run in part or in full. Run it again only if a later message tells you to continue.]` | `[Tool call skipped: your task was stopped before this call ran. Run it only if a later message tells you to continue.]` (`skipped: true`) |
| the daemon or a module | `[Tool call stopped while running: the turn was ended by the system, not by the user. …]`; an open approval request: `[Tool call not completed: the turn was ended by the system, not by the user, while an approval request was open, …]` | `[Tool call skipped: the turn was ended by the system, not by the user, before this call ran. …]` (no `interrupted`) |
| a daemon restart or crash (§6) | `[Tool call interrupted: the session ended before this call's result was recorded, so its outcome is unknown. Check whether it took effect before relying on it or running it again.]` | the same |

"The refusal" is `The user doesn't want to proceed with this tool use.
The tool use was rejected (eg. if it was a file edit, the new_string was
NOT written to the file). STOP what you are doing and wait for the user
to tell you how to proceed.` An approval request that expired gives
`[Tool call not completed: an approval request expired with no answer,
…]`.

`skipped: true` (Claude Code 2.1.345) marks the error result of a call
that did not run because of an earlier call of the same model response
(the rows above, a call moved by send now, §1), or because that call
paused the turn for the user: the calls before an `AskUserQuestion` run,
the calls after it get the output `[Tool call skipped: the turn paused
before this call ran. Nothing refused it and it had no effects; re-run
it if still needed.]`, and the model decides again with the answer.

An `Bash` result also carries the fields of its result data that
a client renders (`docs/protocol/shell.md`, "Client rendering of shell
calls"), when the tool reported them: `cwd`, `cwd_reset`, `timed_out`,
`timeout_ms`, `timeout_clamped`, `sandboxed`, `sandbox_blocked_hosts`,
`sandbox_note`, `output_bytes`, `output_file`. They are part of the
`shell_description` / `edit_hunks` era of the item and need no feature of
their own: a client reads them when present.

The result of an `Agent` call whose subagent finished in the foreground
carries the run's totals when the tool reported them: `total_tokens`,
`total_tool_use_count`, `total_duration_ms`, `resolved_model`,
`tools_used` (tool names, sorted), `models_used` and `tool_stats`
`{readCount, searchCount, bashCount, editFileCount, linesAdded,
linesRemoved, otherToolCount}` (Claude Code's `toolStats`). They need no
feature of their own: a client reads them when present (`sxh -p
--output-format stream-json` prints them in the call's
`tool_use_result`).

With the feature `team_plan_approval`, the result of a teammate's
`ExitPlanMode` whose plan went to its team lead carries
`plan_submitted: {"request_id": "plan_approval-…", "plan_path": "…"}`
([agents.md](agents.md), "Teammate plan approval"): clients show `Plan
submitted for team lead approval` instead of the model-facing text.

With the feature `auto_mode`, the result of a call the auto mode
classifier decided carries `auto_mode`: `{"decision": "allowed"}`, or
`{"decision": "blocked", "reason": "…"}` on the error result of a call
it blocked, or `{"decision": "unavailable"}` on the error result of a
call that did not run because the classifier gave no usable answer
([permissions.md](permissions.md#auto-mode)). A call a rule, a mode's
fast path or a person decided has no `auto_mode`.

With the feature `tool_allowed_by`, the result of a call the policy let
run without a rule says why: `allowed_by: "read_only"` for a read-only
shell command (outside auto mode). `sxh -p --output-format stream-json`
writes such a call's `permission_decision.reason_type` as Claude Code's
`subcommandResults`. With the feature `tool_allowed_by_rule`, a call an
allow rule let run has `allowed_by: "rule"`; print mode writes
`reason_type: "rule"` for a read-only tool's call so allowed (a Read
outside the working directory that `--allowedTools Read` names), where a
read the mode lets run has `"mode"`.

**Results as objects.** With the feature `tool_use_result`, a result
whose tool has more to say than its text carries `tool_use_result`, the
same facts as an object. `sxh -p --output-format stream-json` writes it
as the line's `tool_use_result`, as Claude Code does:

- `Read` of a notebook: `{type: "notebook", file: {filePath, cells: [{cellType, source, execution_count, cell_id, language, outputs?}]}}`;
- `ToolSearch`: `{matches: [names], query, total_deferred_tools}`;
- `AskUserQuestion`: `{questions, answers: {question: answer}, annotations?}` (`annotations` marks every question `unanswered: "skipped"` when the call was allowed with nobody to ask).

With the same feature, `read` of a text read has `not_text` (why the
file is no plain UTF-8 text: `not_utf8`, `nul`, `utf16be`, ...), `text`
(the text read with its NUL bytes, when it has some: the model reads
them as spaces) and `partial: true` (a whole-file read the token limit
cut to its first page); the error result of a file over the size limit
has `read: {file_bytes}`; and `notebook` has `original_file` and
`updated_file`, the notebook's text before and after the edit. Print
mode writes these as Claude Code's `file.notText`, `file.content`,
`file.truncatedByTokenCap`, `tool_result_meta.file_refusal {reason:
"too_large", bytes}` and NotebookEdit's `original_file` and
`updated_file`.

**Results of MCP tools.** Feature `tool_result_mcp`. The `tool_result`
item of an MCP tool's call carries what the server's answer held beside
the text:

- `parts`: the blocks the model reads (feature `tool_result_media`),
  one text block for each of the server's, an image as an image block
  followed by the file it was saved to. A text block that is empty or
  white space alone is left out. Audio and a resource's binary content
  are saved to the session's `tool-results` folder, and their block is
  the text `[Audio from <server>] Binary content (<type>, <n> bytes)
  saved to <path>` or `[Resource from <server> at <uri>] Binary content
  (…) saved to <path>`; a resource that is a picture is the text
  `[Resource from <server> at <uri>] ` and the image.
- `structured_content`: the result's `structuredContent`, which is then
  what the model reads (its JSON without spaces), whatever blocks came
  with it. One that is not an object makes the call fail with Claude
  Code's text (`MCP server "<name>" returned a malformed result that
  failed schema validation: …`).
- `resource_links`: the result's links to resources, `[{uri, name,
  title?, description?, mimeType?}]`.
- `mcp_meta`: the result's `_meta`.
- `mcp_error_source`, on a failed call: `downstream_error` (the tool
  answered with `isError`, or the server with a JSON-RPC error),
  `downstream_unreachable` (a time limit, a connection that closed or
  was not there: the call may have run), `user_auth` (the server wants a
  sign-in) or `other`.

A failure with pictures keeps them: `parts` holds its text, then the
images. The Anthropic adapter sends such a result without `is_error`,
after a text block `This tool call failed.`, as Claude Code does.

`sxh -p --output-format stream-json` writes these as Claude Code does:
the message's content is the list of blocks (a structured content: its
text; a result that says nothing: `(<tool> completed with no output)`),
`tool_use_result` is the same list, or `{content, structuredContent}`,
or `{content, resourceLinks?, _meta?}` when the result has links or a
`_meta`, and `tool_result_meta.mcp_error_source` names the source of a
failure.

With the feature `tool_allowed_rule`, `allowed_by` is also `"rule_parts"` (a shell
line of several commands, each allowed by a rule of its own) and
`"hook"` (a PreToolUse hook allowed the call; it comes before an allow
rule that would let the call run too), and a result with `allowed_by:
"rule"` or `"rule_parts"` names the rule as written in `allowed_rule`
(`"Bash(echo *)"`). Print mode writes `reason_type: "subcommandResults"`
for `rule_parts` and for a line of several commands that a rule on a
command let run, and `source: "hook", reason_type: "hook"` for `hook`.
With the feature `tool_input_changed`, the result of a call that ran
with an input a PreToolUse hook changed has `input_changed: true`
(print mode: `tool_result_meta.input_changed`).

With the feature `tool_input_issues`, the error result of a call whose
input the tool's schema refused carries `input_issues`: the validator's
own message, `InputValidationError: ` and its list of issues as indented
JSON (`invalid_type` with `expected` and `path`, `unrecognized_keys` with
`keys`, and the value issues), parameters in the schema's order and the
unknown keys last. The model reads sentences (`output`); print mode's
stream-json writes `input_issues` as the result's `tool_use_result`, as
Claude Code does. A result whose `output` is already that list, and an
input that is no object, have no `input_issues`.

A `usage.recorded` event with `purpose: "auto_mode"` (and `iteration: 0`)
is a request of the auto mode classifier, not of the turn's model: its
tokens and cost are part of the session's totals, and it says nothing
about the size of the context window.

#### Media and read summaries

Feature `tool_result_media`. A tool result whose content for the model is
more than text (Claude Code's tool_result content blocks: `Read` on
an image, a PDF or a notebook with image outputs) carries it in `parts`,
in order; `output` is then the text of those parts, for clients and logs:

```json
{"call_id": "c1", "output": "Read image (3KB)",
 "parts": [{"type": "image", "media_type": "image/png", "data": "<base64>"},
           {"type": "text", "text": "[Image: original 4000x3000, displayed at 2000x1500. …]"}],
 "read": {"type": "image", "media_type": "image/png", "size": 3072}}
```

`parts[].type` is `text`, `image` (`media_type` `image/png`, `image/jpeg`,
`image/gif` or `image/webp`) or `document` (`application/pdf`); `data` is
base64. The Anthropic adapter sends the parts as the tool_result's content
blocks; the OpenAI-compatible adapter, whose tool messages hold text only,
sends the text and then, after all the results of the round, one user
message with the images and documents of each result (`Content of the
tool result <call_id>:`, `image_url` and `file` parts).

`read` summarises a `Read` call as Claude Code's Read row shows it:
`{type: "text", lines, start_line, total_lines}` ("Read 23 lines"),
`{type: "image", media_type, size}` ("Read image (3KB)"), `{type: "pdf",
size}` ("Read PDF (1.2MB)"), `{type: "pdf_pages", pages, first_page,
size}` ("Read 3 pages (1.2MB)"), `{type: "notebook", cells, ...}` ("Read
4 cells"). `notebook` summarises a `NotebookEdit` call: `{edit_mode,
cell_id, cell_type, language, new_source, old_source?, old_cell_type?}`
("Updated cell <cell_id>:" and the new source). `skill_tools` is the
number of tools a loaded skill allows ("Loaded skill · 1 tool allowed");
`skill_command: true` says the Skill call loaded a custom command (a
file of a commands folder), shown as `Skill(/name)`.
`size_guideline` and
`size_default` are on a `Workflow` call's result: the size guideline the run started under
(`small`, `medium`, `large`, `unrestricted`) and whether no setting chose it
("Running in background · /workflows to monitor and save · medium size (/config)"). `data` is on
the result of a `CronCreate` call (`{id, human_schedule, recurring, durable, next_run_at}`:
"Scheduled <id> (<schedule>, next run 2:07 AM)") and of a `CronList` call (`{jobs: [{id,
human_schedule, recurring, durable, prompt, enabled, next_run_at}]}`). The tools themselves are
described in [docs/cc-parity/read-glob-notebook.md](../cc-parity/read-glob-notebook.md).

`refused` (feature `tool_result_refused`) marks a call that was refused
before it ran: `"permission"` by the permission check (a deny rule, a
permission mode, `permissions.denyInsteadOfPrompting`, print mode, the
person's "No" at the prompt) or `"hook"` by a PreToolUse hook. A call
the auto mode classifier refused carries `auto_mode` instead. `is_error` is true and `output` is what the model was
told. A client draws such a call as one that did not run ("Did not run 1
call", "1 action not run · permission denied"), not as a failed one.

`search` (feature `tool_result_search`) is what a `Grep` or `Glob` call
counted: for Grep `{mode, count}` with `num_files` and `total_files`
(`files_with_matches`), `num_lines` and `total_lines` (`content`), or
`num_matches` and `num_files` (`count`); for Glob `{count, total,
truncated, duration_ms}`. `file_change` (feature `tool_result_file_change`)
is what an `Edit` or `Write` found: `unseen` (the session had not seen
the file's text) with `nearby`, the lines the result lists for the model
(absent when it lists none), and for a Write over a file `old_newline`,
whether the file ended in a newline before. `original` is the file's
text before the change (`"\r\n"` read as `"\n"`, U+FEFF first for a file
with a byte-order mark, `""` for a file an `Edit` makes), and
`new_newline` whether the text after it ends with a newline; both are
absent for a text over 256 KiB or one that is not UTF-8, and for a
`Write` that makes a file. The print client writes Claude Code's
`tool_use_result` from them (`originalFile`, `structuredPatch`).

#### Edit hunks

An `Edit` result that applied, the result of a **denied** `Edit`
call, and `tool.preview` carry `edit`:

```json
{"edit": {"path": "calc.py", "replacements": 1, "hunks": [
  {"old_start": 10, "new_start": 10,
   "old_lines": ["ctx", "ctx", "ctx", "old text", "ctx", "ctx", "ctx"],
   "new_lines": ["ctx", "ctx", "ctx", "new text", "more", "ctx", "ctx", "ctx"]}]}}
```

A hunk is a region of whole lines around one or more replacements with up
to 3 unchanged lines on each side; `old_lines` is the region before the
edit and `new_lines` after it, `old_start`/`new_start` their 1-based line
numbers in the file before and after. Replacements closer than the context
share a hunk. A client diffs `old_lines` against `new_lines` to draw the
edit with file line numbers. `edit` is omitted when the hunks would
exceed 256 KiB; clients then fall back to the call's `old_string` and
`new_string`.

A `Write` that replaces an existing file with different text carries
`edit` too, in its `tool.preview` (the prompt then shows the diff and
asks "Do you want to overwrite <file>?") and in its result: one hunk from line 1 holding the file's lines before
and after. A client draws it as the edit it amounts to ("Added 2 lines,
removed 1 line" and the diff), as Claude Code does. A `Write` that
created the file, left it unchanged, or whose old and new text exceed
256 KiB together has no `edit`.

#### Web tool summaries

Feature `web_tools`: a `WebFetch` or `WebSearch` result carries `web`,
the summary a client draws (Claude Code's `Received 12.3KB (200 OK)` and
`Did 2 searches in 4s`; docs/cc-parity/web-tools.md):

```json
{"web": {"kind": "fetch", "url": "https://go.dev/doc/", "bytes": 12595,
         "code": 200, "code_text": "OK", "duration_ms": 1830}}
{"web": {"kind": "search", "query": "go 1.25", "search_count": 1,
         "duration_seconds": 4.2, "backend": "anthropic",
         "results": [{"tool_use_id": "srvtoolu_1",
                      "content": [{"title": "Go 1.25 is released", "url": "https://go.dev/blog/go1.25"}]},
                     "The side model's summary text"]}}
```

`bytes` is the size of the response body (0 for an HTTP error, the text's
size for an unfollowed redirect); `code` is the HTTP status (`code_text`
its reason phrase). A search's `results` are hit sets and texts in the
order the search produced them; `search_count` is the number of searches
run (0 when the session's search budget was used up). `backend` names
what searched: `anthropic`, `openai`, `brave`, `tavily`, `searxng`,
`http`, `command` or `mcp` (`daemon.web.search.backend`). A hit from a
search API, a helper program or an MCP tool may carry `snippet`, the
engine's summary of the page; the model's `Links:` line holds title and
URL only, as Claude Code's.

`output` is a JSON **string**. Rows written before this change hold
`{"output": "<text>", "is_error": bool}` in that field; readers accept
both. When the output exceeded the model-visible cap, `truncated` is set
and `artifact` references the full output (`artifact.get`).

### `tool.output_tail`

Params: `{session_id, call_id}` — role observer (read).
Result:

```json
{"call_id": "c1", "turn_id": "trn_…", "tool": "Bash",
 "data": "…newest output…", "offset": 0, "total": 5120, "done": false,
 "streams": {"stdout": 5000, "stderr": 120}}
```

The daemon keeps the newest output of recent calls in memory (64 KiB per
call, 256 calls; config `history.tail_bytes`, `history.tail_calls`), so a
client attaching mid-call paints what already streamed. `data` holds both
streams interleaved in arrival order; `offset` is the position of its
first byte in that combined output and `total` the bytes seen so far
(`offset > 0` means the beginning was dropped). To continue live, skip
every `tool.output` event of stream `s` whose `offset` is below
`streams[s]` (the stream offset just past the last chunk in the tail).
`done` is true once the call finished; finished tails stay until newer
calls push them out. Not found (-32001) when the call is unknown or the
daemon restarted (the tail is a cache; the durable record is the
`tool_result` item). `session.snapshot` includes the tails of the active
turn's calls as `tool_tails`.

## 3. Artifacts

### `artifact.get`

Params: `{artifact_id, offset?: 0, max_bytes?: 262144}` — role observer
(read); `max_bytes` is capped at 4 MiB.

Result:

```json
{"artifact_id": "art_…", "session_id": "ses_…", "content_type": "text/plain",
 "size": 123456, "sha256": "…", "offset": 0, "length": 65536,
 "encoding": "text" | "base64", "data": "…", "eof": false}
```

`encoding` is `text` when the content type is textual and the slice is
valid UTF-8 (the slice end is moved back to a rune boundary), `base64`
otherwise. Page with `offset += length` until `eof`. Errors: -32602 bad
offset; -32001 unknown artifact.

## 4. Concurrency of requests

A connection runs the mutating requests of one session in order
(feature `concurrent_requests`; the rules are in
[protocol.md](../protocol.md#framing)). Methods marked concurrent (long
calls such as `session.side_query`) run on their own goroutine (at most
4 per connection; further ones wait for a slot) and answer when done, so
a slow model call never stalls approvals or other requests on the same
connection. Read-only methods run beside the others too (at most 8 per
connection). Their answers may arrive after those of requests sent
later: match answers by `id`.

## 5. Failed turns: error code and retryable flag

A turn that ends `FAILED` carries a classification (feature
`turn_error_codes`, HUB-07):

- `turn.failed {turn_id, session_id, status, error, error_code, retryable, error_message?, error_class?, error_api?, error_status?, error_type?, error_request_id?, error_refusal?}` (§5.1);
- `Turn` (`turn.get`, `turn.list`, snapshots): `error_code` and
  `retryable` (also kept in `metadata` as `error_code` /
  `error_retryable`);
- `session.overview`: a session whose `status` is `failed` has `error`,
  `error_code` and `retryable` (agents.md §3.5).

`retryable` says whether submitting the same prompt again may succeed;
the loop has already spent its own retries (`RetryAttempts`) before the
turn fails. Codes:

| `error_code` | Cause | `retryable` |
|---|---|---|
| `rate_limit` | provider rate limit (HTTP 429) | provider's flag (true) |
| `overloaded` | provider overloaded or unavailable (503/529) | true |
| `timeout` | provider request or deadline timed out | true |
| `network` | transport failure | true |
| `server` | provider 5xx | provider's flag |
| `auth` | credentials refused (401/403) | false |
| `bad_request` | request refused (400, context too long) | false |
| `provider` | other provider failure | provider's flag |
| `iteration_limit` | the turn reached the loop's iteration limit | false |
| `hook` | a turn-start hook failed | false |
| `internal` | anything else (storage, start failure) | false |

Turns that failed before the daemon recorded codes have neither field.
`CANCELLED` and `INTERRUPTED` turns carry no code.

### 5.0 A prompt a hook stopped or blocked

A turn whose UserPromptSubmit hook refused the prompt ends `CANCELLED`
with `prompt_hook` in `turn.cancelled` and in the turn's `metadata`
(feature `turn_prompt_hook`): `"stopped"` (`continue: false`; the prompt
stays in the conversation) or `"blocked"` (`decision: "block"`, exit 2;
it does not, and a client puts it back into its composer). The notice is
a `system` item of `kind` `prompt_hook` with `text` and `prompt_hook
{kind, reason, reason_at, reason_end, prompt_at, kept}`, the positions in
UTF-16 units of `text`.

### 5.1 Claude Code's text of a provider failure

A response the model's safeguards stopped (stop reason `refusal`) is
such a failure too (feature `turn_error_refusal`): `error_refusal` is the
JSON object `{model, category, explanation, message_id, structured,
replied}`. Before it, the turn asked once more: a `system` item of `kind`
`refusal_retry`. When the next prompt takes the refused one out of the
conversation, a `system` item of `kind` `blocked_prompt_withdrawn` says
so.

A turn that a provider failure ended also carries the text Claude Code
shows for it (feature `turn_error_messages`): its API error message, as
Claude Code 2.1.339 words it for every provider
(`providers.DescribeAPIError`).

- `turn.failed {…, error_message, error_class?, error_api?, error_status?, error_type?, error_request_id?}` (the last five as in the turn's metadata; `error_class` with feature `turn_error_class`; `error_request_id`, the failed response's request id, with feature `turn_error_request_id`: `sxh -p` writes it as the API error message's `request_id`, as Claude Code 2.1.351 does);
- `Turn` (`turn.get`, `turn.list`, snapshots): `error_message`;
- `metadata` of the turn: `error_message`, `error_class` (Claude Code's
  `error`: `rate_limit`, `server_error`, `invalid_request`,
  `authentication_failed`, `billing_error`, `model_not_found`,
  `unknown`), `error_api` (Claude Code's `apiError`:
  `prompt_too_long`, `request_too_large`, `request_timeout`,
  `no_response`, `usage_limit_reached` (then `error_resets_at` is the
  time the plan's limit resets, Unix seconds), `network_edge_blocked`, `connection_failed`, `conversation_ended`
  (the model ended the conversation with `EndConversation`, offered
  under `SXH_END_CONVERSATION=1`: no model call is made for this turn
  or any later one of the session, whose metadata `ended_by_model`
  holds the time; `error_code` is `conversation_ended` too; `/clear`
  starts a session without the mark), …),
  `error_status` (the HTTP status), `error_request_id` (the server's
  request id), `error_details` (the raw error, where Claude Code
  keeps it as `errorDetails`: a prompt too long, a request too large)
  and `error_type` (the response body's `error.type` when it is an
  identifier: Claude Code's `api_error_type`).

**A picture or document the API refuses** (Claude Code's
`retry:media-strip`) does not fail the turn. A 400, 413 or 422 that
names a block (`messages.N.content.M.image.source…`) removes that block;
one without a location removes every block of its kind (image or
document). The block is replaced, in place, by the text `[Image removed:
the API could not process this image (<reason>). Do not retry reading
it. If you need to inspect it, use a shell command instead.]` (`[Document
removed: … this document …]`), and the request is sent again, at most a
few times per model call. The turn gets one system item `{text, level:
"glyph_notice", kind: "api_error", error: "invalid_request", api_error:
"media_removed", api_error_params: {media_reason, media?}, media_removed:
[{kind, sha256, reason}]}` whose text is `API Error: an image in the
conversation could not be processed and was removed. Double press esc to
edit your message, or re-read the file if you still need it.` (headless:
`… Re-read the file with a different approach if you still need it.`; a
document: `a document`). The removal is durable: later requests leave
the listed blocks out.

A 400 whose whole message is `<model> does not support image input.` (or
`… images.`) means that the model takes no images (Claude Code 2.1.354,
D354-63). The request is made again without any; each is replaced by
`[Image removed: this model does not accept images, …]`. The notice is
then `{text: "API Error: This model can’t read images. Switch models to
use them.", …, api_error_params: {media: "image", media_reason:
"unsupported_by_model"}, images_refused_by: "<model>"}`, and later
requests to that model leave images out without asking it, until the
conversation is compacted. An `assistant_message` item answered without
the images has `images_left_out_for: "<model>"`. A compaction leaves them
out in the same way.

**Still too long after a compaction** (Claude Code 2.1.346):
`error_message` is `Prompt is too long · compacted, but the request is
still about <N>k tokens, over the <M>k context limit`.

`error` keeps the raw error (with the request id); a client shows
`error_message` when it is there, as Claude Code does, and never prints
the request id. Examples:

| Failure | `error_message` |
|---|---|
| credit balance too low (400) | `Credit balance is too low` (Claude Code's TUI draws `Credit balance too low · Add funds: https://platform.claude.com/spending/billing`) |
| prompt too long | `Prompt is too long` (drawn `Context limit reached · /compact or /clear to continue`) |
| `x-api-key` refused (401) | `Invalid API key · Fix external API key` |
| other 401/403 | `Fix external API key · API Error: 401 <message>` |
| 429 | `API Error: Request rejected (429) · <message>` |
| 529 three times in a row (Opus, Fable, Mythos without a fallback) | `API Error: Repeated 529 Overloaded errors. The API is at capacity — this is usually temporary. Try again in a moment. If it persists, check https://status.claude.com.` |
| 5xx | `API Error: 500 <message>. This is a server-side issue, usually temporary — try again in a moment. If it persists, check https://status.claude.com.` (a gateway: `check your inference gateway (<host>)`) |
| 413 | `Request too large (max 32MB). Accumulated images and attachments …` |
| 404 | `There's an issue with the selected model (<model>). It may not exist or you may not have access to it. Run /model to pick a different model.` |
| other HTTP refusal | `API Error: <status> <message>` (`API Error: 400 Output blocked by content filtering policy`, `API Error: 422 Request rejected as unprocessable …`) |
| timeout | `Request timed out` (with Claude Code's advice on `API_TIMEOUT_MS` or `CLAUDE_STREAM_IDLE_TIMEOUT_MS` when one of those timeouts fired) |
| no connection | `API Error: Connection refused — a firewall or proxy may be blocking it (ECONNREFUSED)`, `API Error: Can't reach the API server — check your internet or DNS (ENOTFOUND)`, … |

## 6. Turns across daemon restarts

Feature `turn_resume` (ARCH-18). A turn runs inside the daemon process;
what it committed survives the process: its conversation items
(assistant messages, tool calls, tool results) are its checkpoint, and
the turn keeps status `RUNNING` (with its session `ACTIVE`) for the next
daemon to continue it. Clients see the continued turn through the
ordinary event stream (they resume by sequence).

- **Planned restart** (`sxh daemon restart`, `runtime.restart`, SIGHUP,
  autostart upgrade): the daemon waits up to the drain (`-drain`,
  `drain_ms`, default 30 s) for running turns. When it expires, every
  running agent turn is cancelled and **suspended**: a tool call it cut
  off gets the result `Interrupted: sxh-daemon restarted while this
  tool call was running. …` (`interrupted: true`), calls that had not
  started get `tool call not executed: sxh-daemon restarted`, and the
  turn stays `RUNNING` with metadata `suspended: "restart"` and the
  durable event `turn.suspended`. Turns of other kinds (compaction) are
  interrupted as at a stop.
- **Crash** (kill -9, OOM, power loss): the turn is still `RUNNING` (or
  `WAITING_FOR_APPROVAL`) in the database.
- **Resume** (every start, after recovery): the daemon reads the turn's
  progress from its items. A tool call without a result **may have run**
  (fully or partly): it is not run again but given the error result
  `Interrupted: sxh-daemon stopped unexpectedly while this tool call
  was running. It may have completed, partly completed or not run at
  all, and its output is lost. Check the current state before running
  it again.` (`interrupted: true`), so the model decides — except a
  read-only tool (only the `read` effect), and a call whose approval was
  still pending (it never started; the approval itself is cancelled
  with `reason: "daemon restart"` and asked again), which run again.
  Then the agent loop continues from the transcript: the next model
  call sees everything the turn committed. A turn whose last item is
  the model's final answer completes with it without a model call.
- A **crash** resume follows Claude Code 2.1.351's respawn of a
  background worker that exited unexpectedly (feature `overview_respawn`):
  it waits `daemon.workers.respawnDelay` (default 10 s) after the start
  (a planned restart's resume does not wait); a turn that had made
  progress (tool calls) gets Claude Code's resume prompt after its tool
  results, a context item of source `resume` only the model reads
  ("Continue from where you left off. Note: this session was
  automatically restarted after its process exited unexpectedly; the
  user has not sent a new message since the restart. Re-verify anything
  time-sensitive (branch state, running processes, prior partial work)
  before continuing."); one that had made none runs its prompt again.
  Metadata `resumed_at` is the time of the last crash resume.
- A **crash** resume counts (`metadata.resume_count`); a planned
  restart does not. A turn started 20 times (Claude Code's 20 attempts:
  `19` crash resumes) does not resume again, nor one lost within 5 s of
  its start (or last resume) 3 times in a row (`metadata.fast_crashes`);
  a turn that ran 5 minutes or more before a crash counts from 1 again.
  It ends `INTERRUPTED` with `metadata.interrupted_by = "daemon_crash"`
  and the error `Interrupted · sxh-daemon stopped unexpectedly 20 times
  while this turn ran; it was resumed 19 times and is not resumed again`
  (or `Interrupted · sxh-daemon stopped unexpectedly within 5s of
  resuming this turn, 3 times in a row; it is not resumed again`)
  (`turn.interrupted {error, interrupted_by}`), so a crash loop ends.
- A stop (SIGTERM, `runtime.shutdown`, `sxh daemon stop`) still
  interrupts running turns (`turn.interrupted`, error `daemon
  shutdown`); `session.overview` reads such a session `stopped`, as
  Claude Code's `claude daemon stop` stops its background sessions.

| Event | Kind | Payload |
|---|---|---|
| `turn.suspended` | durable | `{turn_id, session_id, reason: "restart"}` — the old daemon handed the running turn over |
| `turn.resumed` | durable | `{turn_id, session_id, reason: "restart" \| "crash", resume_count, max_resumes, completed_calls: [call_id], interrupted_calls: [call_id], rerun_calls: [call_id]}` — the new daemon continues the turn; `agent.started` follows with `resumed: true` |
| `turn.status_changed` | durable | `{from: "WAITING_FOR_APPROVAL", to: "RUNNING", reason: "daemon restart"}` when the turn was waiting for an approval |

Queued turns of a session whose turn is resumed stay queued (automatic
inputs included) and start after it. Background shells survive too
([processes](processes.md#background-shells-outlive-the-daemon-feature-shell_adopt-arch-19)).

## 7. Pasted text in a prompt

As Claude Code 2.1.337 sends it (PROMPT-26; bundle `FQ`, `NQ`, `Z0e`), the
terminal UI puts each paste of a prompt between `<pasted_content>` tags in the
`turn.submit` input, and every main system prompt's `# Harness` section ends
with Claude Code's bullet on those tags (`Text inside <pasted_content> tags was
pasted into the message by the user from somewhere else …`):

```text
review

<pasted_content id="3f9a">
…the pasted text…
</pasted_content id="3f9a">
```

- The id is the first 4 hex digits of the SHA-256 of the session id, the same
  on both tags.
- A collapsed paste (`[Pasted text #N +L lines]`) is tagged, and so is a paste
  left in the prompt as text when it is at least 20 characters long (trimmed).
- A block is `\n\n<open>text\n<close>`, followed by a line break when the next
  typed text does not start with one. Paste tags inside a paste or typed in the
  prompt are neutralised as Claude Code does it (`<\pasted_content`,
  `<\/pasted_content`).
- Slash commands and `!` commands are sent as typed.

With a replaced system prompt (`system_prompt_replace`) that lacks the bullet,
the first prompt holding a tagged paste brings Claude Code's note once as a
reminder (notice `pasted_content_note`, bundle `qS`).

The daemon stores and replays the input as sent; clients show a user message
or a turn's input without the tags (the TUI's `Item.Text`).

## 8. Input blocks

`turn.submit {input}` takes a string or an array of text blocks (feature
`input_blocks`). An element is a string or `{"type": "text", "text": "…"}`;
other block types are refused (-32602), and so is an array with `command`.

```json
{"session_id": "ses_…", "input": ["first block", {"type": "text", "text": "second block"}]}
```

- Empty blocks are dropped; an array of one block is a plain string input.
- The turn's `input` is the blocks joined by a blank line; its metadata
  `input_blocks` holds the blocks (a JSON array of strings).
- The `user_message` item is `{"text": "<joined>", "blocks": ["…", "…"]}`;
  the model gets one user message whose content is one text block per
  element, as Claude Code sends multi-block user messages.
- Workflow agents use it: their first message is the relayed user request
  and the computed task, two blocks (docs/protocol/workflows.md).

### 8.1 Image blocks

With feature `image_input` the array also takes images, Claude Code's
pasted images:

```json
{"session_id": "ses_…", "input": [
  {"type": "text", "text": "[Image #1] what is wrong in this screenshot?"},
  {"type": "image", "media_type": "image/png", "data": "<base64>"},
  {"type": "image", "image_id": "img_…"}
]}
```

- An image is PNG, JPEG, GIF or WebP (found from its bytes; `media_type`
  is advisory). The daemon fits it as Read fits an image file: within
  2000x2000 pixels and 5 MiB of base64, scaled down and re-encoded as
  JPEG when it is larger. Anything else is -32602. At most 100 images in
  one prompt.
- With feature `image_errors` an image of one of those types that cannot
  be sent (a damaged PNG, no readable header, too large and undecodable)
  is kept with the prompt as `{"media_type", "error", "path"}`; the model
  gets `[Image could not be processed: <error>]` and `[Image: source:
  <path>]` for it, and the other images as usual. The last
  `input.image.upload` call of such an image answers with `error` beside
  `image_id`.
- An inbound message is at most 32 MiB (Claude Code's request ceiling;
  it was 1 MiB before 2026-12-17, when a prompt of a megabyte closed the
  connection). A large image may still be sent first,
  in chunks: `input.image.upload {session_id, data, image_id?, last?}` →
  `{image_id, complete, received?, media_type?, size?}` (controller).
  The first call omits `image_id`; each call appends the base64 `data`;
  `last: true` checks and fits the image. An image is at most 32 MiB, a
  session holds at most 32 uploads, an upload waits one hour, and the
  `turn.submit` that names it takes it (an id works once). Uploads live
  in the daemon's memory only.
- The images work with a string-like input (one text block), with
  `queue`, with mid-turn delivery and with `command`. Images alone are a
  prompt: its `input` is then `[Image #1] [Image #2] …`.
- The `user_message` item is `{"text": "…", "images": [{"media_type",
  "data", "path"}]}`; the model gets the text block(s), then one image block per
  image, in the same user message (Anthropic `image` blocks with a base64
  source; OpenAI-compatible `image_url` parts with a data URL). The
  public `Turn` never carries the images.
- The text keeps the client's `[Image #N]` markers; the daemon reads
  them only to number the saved files (below).
- Saved files (feature `image_files`; Claude Code 2.1.347, D347-24: images sent while the model
  works can be read by subagents and tools). The daemon writes each image
  of a prompt to a file, so the model and its subagents can open it by
  path:
  - a prompt that starts a turn: `<tmp>/sxh-<uid>/<project folder>/<session>/images/<N>.<ext>`
    (`<N>` from the prompt's `[Image #N]` markers in order, else 1, 2, …;
    `<ext>` `png`, `jpg`, `gif` or `webp`). The user message gets one text
    block per image after the images: `[Image: source: <path>]`;
  - a prompt delivered mid-turn: `<session tool-results dir>/image-<sha256 of the bytes>.<ext>`.
    After the user message comes a mid-conversation system message:
    `The attached image is also saved at "<path>". …` (one image) or
    `The 2 attached images, in display order, are also saved at "<p1>" "<p2>". …`,
    Claude Code's texts (for a model that takes no mid-conversation
    system message, a `<system-reminder>` block as for any such message).
  - Each image of the `user_message` item keeps its file as `path`
    (`{"media_type", "data", "path"}`), so the history rebuilt later says
    the same; an image whose file cannot be written has no `path`, is
    logged, and gets no line.

### 8.2 `@` mentions

Feature `mention_attachments`. As in Claude Code 2.1.339, when a prompt
the user typed starts a turn the daemon reads what its `@` mentions
name: `@path`, `@"path with spaces"`, `@path#L10-20` (lines 10 to 20),
`@server:uri` (an MCP resource), `@agent-<name>` and `@"<name> (agent)"`
(an agent). Paths are relative to the session's working directory; `~/`
is the home directory. At most 50 mentions are read, each once.
As in Claude Code, `@` counts after the start of the text, white space
or one of `。、？！`; a plain mention runs to the next white space and
is cut back to its last ASCII letter, digit or `_`, so `@notes.md.`
names `notes.md`, `@café` names `caf` and `@日本語` names nothing: a
client inserts such names quoted (`@"café"`), as Claude Code 2.1.346's
`@` list does. An @-mentioned PDF of more than ten pages is not read:
the model gets Claude Code's `pdf_reference` note (`PDF file: <path> (N
pages, <size>). This PDF is too large to read all at once. You MUST use
the Read tool with the pages parameter …`) and the row is `too_large`.
Nothing is read, and the mention stays the text the user typed, when
the session's environment has `CLAUDE_CODE_DISABLE_ATTACHMENTS` (any
value; alias `SXH_DISABLE_ATTACHMENTS`) or bare mode
(`CLAUDE_CODE_SIMPLE`, `--bare`), as in Claude Code.

### Files changed on disk (`api_system` kind `changed_files`)

Before every model call, a file the session wrote with Write or Edit, or
showed with a lone `cat <file>` command, that changed on disk since and
whose text differs is read again and told in the mid-conversation
system message (an `api_system` item of kind `changed_files`; mods see
it as `prompt.attachment` type `edited_text_file`), as Claude Code
2.1.346 does (captures `docs/cc-parity/captures/cc-2.1.346/changed-files`):

```
Note: /ws/f.txt changed on disk since you last read it. That's usually deliberate, so take it as the current state rather than reverting it; if the change looks wrong, say so rather than undoing it yourself — otherwise no need to call it out. Here are the relevant changes (shown with line numbers):
1	one
2	two
3	three
4	FOUR by user
5	five
```

The changes are the new side of a line diff with 8 lines of context,
hunks joined by `...`, cut at 8192 characters; a file that was over
4096 bytes when it was written ends with "The changes are not shown
here; use Read if you need the current content." instead. Several files
are a blank line apart. A file read with Read (or an `@` mention, or the
note's own re-read) is not watched, and a Read deny rule keeps a file
out. An `@file#L2-3` mention of some lines of a watched file keeps it
watched, so a change the user made before the prompt is still told
(D346-11). Feature string (`runtime.capabilities.features`):
`changed_files_notice`.

### Notices under `CLAUDE_CODE_DISABLE_ATTACHMENTS` and in bare mode

The same two switches cut the notices (the mid-conversation system
messages, `api_system` items) of every model call, as Claude Code
2.1.341 cuts its per-turn attachments (captures
`docs/cc-parity/captures/cc-2.1.341/disable-attachments`):

| | `CLAUDE_CODE_DISABLE_ATTACHMENTS` (any value) | bare mode (`CLAUDE_CODE_SIMPLE` true, `--bare`) |
|---|---|---|
| queued, steered and inter-session messages, task notifications | sent | sent |
| agent types, environment, model, output style, language | sent, the agent types first | not sent |
| date | sent | not sent (the system prompt has it) |
| hook context, pasted-content note, a compaction's restored files, plan file, invoked skills and unloaded tools | sent | sent |
| deferred tools, MCP instructions, unavailable MCP tools | only in the re-announcement after a compaction | only in the re-announcement after a compaction |
| skill listing, nested memory, changed files, plan mode, task reminder, output style reminder, total tokens reminder, async hook responses, `@` mentions | not sent | not sent |
| system prompt | unchanged | the identity line, `CWD: <dir>\nDate: <YYYY-MM-DD>`, then the appended text |
| git status in the first user message | sent | not sent |

A notice that is not sent is not built and not stored. `CLAUDE_CODE_SIMPLE`
set to a false value (`0`, `false`, `no`, `off`) is not bare mode.

The model gets, before the prompt's text, in Claude Code's words and
message layout: the first block as a user message of its own, then a
user message with the other blocks (each ending in a newline), the
mentioned images, and the prompt:

```
<system-reminder>
Called the Read tool with the following input: {"file_path":"/ws/a.txt"}
</system-reminder>
```
```
<system-reminder>
Result of calling the Read tool:
<the Read tool's result>
</system-reminder>
<the prompt>
```

- A file is read by the Read tool itself (same result text, limits and
  read state, so an Edit of it may follow; a range adds `"offset"` and
  `"limit"` to the input). Only a deny rule keeps it out: an ask rule,
  dontAsk mode and a file outside the working directories do not. A missing file is left as the
  text the user typed. A file the session has read whole and that has
  not changed since is not attached again. An image file is the Read
  call and the image block.
- A file too large for one Read is not attached: a system note follows
  the prompt, `The user @-mentioned <path> (<size>). Its contents were
  not attached because the file is too large to read all at once. ...`.
- A folder: `Called the Bash tool with the following input:
  {"command":"ls <path>","description":"Lists files in <path>"}` and
  `Result of calling the Bash tool:` with its entries in directory
  order, hidden ones included.
- An MCP resource the connected server lists, unless a deny rule names
  the whole `ReadMcpResourceTool` (then the note is `<mcp-resource
  server="..." uri="...">(Not read: this session's permissions do not
  allow it)</mcp-resource>`; an ask rule, a rule with content or rules
  on the server's tools do not stop it): a system note after the
  prompt, `Full contents of resource:\n<text>\n\nDo NOT read this
  resource again unless you think it may have changed, since you
  already have the full contents.`; binary content is `[Binary content:
  <mime type>]`; an empty resource is `<mcp-resource server="..."
  uri="...">(No content)</mcp-resource>`.
- An agent the session's Agent tool can run: a system note after the
  prompt, `The user has expressed a desire to invoke the agent "<name>".
  Please invoke the agent appropriately, passing in the required context
  to it. ` (with its trailing space).

The system notes of a prompt are one system message after it, joined by
a blank line: too-large files, then resources, then agents.

The `user_message` item keeps what was read: `attachments` (the
reminder blocks), `mention_images` (the mentioned images),
`mention_notes` (the system notes) and `mentions`, the rows a client
shows under the prompt, in order (files and folders as mentioned, then
resources):

| `type` | Fields | Claude Code's row |
|---|---|---|
| `file` | `path`, `detail` (the whole file's `"5 lines"`, `"1 line"`, a range included; `"73 bytes"` for an image or PDF) | `Read <path> (<detail>)` |
| `directory` | `path` (with a trailing `/`) | `Listed directory <path>` |
| `too_large` | `path`, `detail` (the size) | `Referenced <path> (not read: too large, <detail>)` |
| `mcp_resource` | `server`, `name`, `detail` (`"denied"` when unread) | `Read MCP resource <name> from <server>`; denied: `Did not read MCP resource <name> from <server> (blocked by permission settings)` |

Paths are relative to the working directory. `text` stays the prompt as
typed. A queued prompt that joins a turn (at its start or at a tool
round) is read the same way when it is delivered; its blocks and notes
then all go in its one user message (the notes as reminders). Command
turns carry no attachments.

## 9. Cancel before output

Feature `cancel_drops_prompt`. Claude Code rewinds the conversation when
the user interrupts a turn whose prompt got no answer yet, and puts the
prompt back into its input (`auto_restore_cancel`). It does so only when
its input is empty, which the daemon cannot see, so the client says it:

```
turn.cancel {session_id, turn_id, restore_prompt: true}
```

`restore_prompt` is the client's statement that it puts the turn's
prompt back into its input. When the turn then ends `CANCELLED` and

- it is an agent turn the user started (source `user`; not a notice, a
  wake-up or a message),
- its visible conversation items are only its `user_message` and what
  came with it (`context`, `system`, `api_system`, `reasoning` items):
  no assistant text, no tool call, no plan, no question,
- no item of the session is newer, and no steering input waits behind
  the turn,

the daemon hides those items in the transaction of the CANCELLED
transition and commits, right after `turn.cancelled`:

```
session.rewound {session_id, rewind_id, to_turn_id, position: "before",
  mode: "conversation", boundary_seq, items_hidden, files: [],
  not_restorable: [], forced: false, by: "<client id>",
  reason: "cancelled_before_output"}
```

The next model request does not carry the prompt, and
`conversation.list` leaves it out, as any rewound item. `session.unrewind
{rewind_id}` brings it back while nothing newer was added (else
`history_diverged`). The turn record stays (status `CANCELLED`). Clients
remove the items with `seq > boundary_seq` from their view on any
`session.rewound` whose `mode` is not `code`.

Without `restore_prompt`, or when one of the conditions fails, the
cancelled turn keeps its items, as before. A client that does not put
the prompt back (its input is not empty, or it has none: `-p`, the SDK)
must not send the parameter: the prompt would be lost to the user.

### 9.1 What a user's stop leaves (feature `stop_records`)

A user's stop is `turn.cancel` (or `agent.cancel`) of a running turn.
As in Claude Code 2.1.351 (captures cc-2.1.351/r3-tui), the turn's
conversation keeps a record of it, which the next model request carries:

- stopped while the model wrote its reply: what it wrote so far is
  committed as an `assistant_message` (the id of the streamed item), then
  `context {text: "[Request interrupted by user]\n", source: "interrupt"}`;
- stopped while waiting for the model (after tool results, or before any
  output): the same `context` item (dropped with the prompt under §9);
- stopped while a tool ran, or before a call of the response ran: the
  call's `tool_result` is Claude Code's refusal ("The user doesn't want to
  proceed with this tool use. … STOP what you are doing and wait for the
  user to tell you how to proceed.", `is_error`, `interrupted: true`; the
  call that was running adds Claude Code 2.1.352's " Correction to the
  text above: this call was stopped while running, …"), the later calls
  of the response get the refusal too, then
  `context {text: "[Request interrupted by user for tool use]\n", source:
  "interrupt", stop: true}`.

`stop: true` on the interrupt `context` item says that the user stopped
the turn. It is absent when a "No" to a tool call ended the turn, and
when send now cut it (§1).

The next prompt joins the interrupt record in one user message. Turns the
daemon cancels for its own reasons (a stopped parent, shutdown) record
no interrupt item; their cut calls say who ended the turn (§2,
"`tool_result` items").

**Stop reminders** (Claude Code 2.1.353, live:
`docs/cc-parity/captures/cc-2.1.353/stop-reminders`). The first turn that
starts after a user's stop (the newest interrupt item with `stop: true`,
with no prompt written after it) tells the model so. Its last
`user_message` item carries `stop_reminder`:

| `stop_reminder` | the turn | block the model gets after the message |
|---|---|---|
| `queued` | a prompt written before the stop, which waited in the queue | `<system-reminder>` "The user sent their latest message while you were working, before they stopped you, and it waited until now. People press Stop both to end the work and to get a waiting message read at once, so let the message decide. …" |
| `no_user` | not started by the user (a background task's report, a wake-up, a goal) | "You were stopped before you had finished, and the user has not written since. Do not start or go on with the stopped work in this turn; offer to, once. …" |
| `no_reply` | the same, when the stopped turn had not answered at all | "The user's last message was stopped before you replied, and they have not written since. …" |

The message's text reaches the model with a newline added, the block
follows in the same user message, and both stay in later requests. The
field is for the record: clients show nothing for it, and there is no
feature flag (nothing changes for a client).

**A reply of thinking only** (Claude Code 2.1.353, parity probe
r3think). When a response has thinking and no text or tool call, it is
left out and the model is asked again, once per turn: a `context` item
(`source: "reminder"`) holding `<system-reminder>\n[Your previous
response had no visible output. Please continue and produce a
user-visible response.]\n</system-reminder>`, sent in the prompt's user
message after its text (which gets a newline).

### 9.3 Put back on interrupt (feature `cancel_put_back`)

Claude Code 2.1.351 (`interrupt_requeue_taken_v1`, live:
docs/cc-parity/captures/cc-2.1.351/sdkctl `sdk3-rq3`) puts a prompt back
in its queue when the user's interrupt crosses with a running turn taking
that prompt in: the sender still believed the prompt was waiting. The row
the stopped turn wrote for the prompt leaves the conversation, so the
model sees the prompt once, and the prompt runs next, in a turn of its
own.

The daemon cannot see what the sender believed. A client says so:

```
turn.cancel {session_id, turn_id, put_back: "<queued turn id>"}
```

`put_back` names the queued turn the running turn `turn_id` took
(`turn.queued_delivered {queued_turn_id}`). The cancel is the user's
interrupt as without the parameter (§9.1). When it ends the turn
`CANCELLED`, the prompt goes back if all of these hold:

- the named turn was delivered into `turn_id` mid-turn (`delivered:
  "mid_turn"`), is a user's plain prompt, and was not put back before (a
  prompt is put back at most once);
- its `user_message` item is still in the conversation;
- every item after it belongs to `turn_id` and is a `context`, `system`
  or `api_system` item: the model has not answered it (no reasoning,
  text or tool call, the reply so far of §9.1 included) and no later
  prompt followed it. Of several prompts taken at one boundary only the
  last can go back.

Then the transaction that ends the turn also hides that `user_message`
item (alone: what a hook added with it and the interrupt record stay)
and inserts a new `QUEUED` turn with the prompt's input and metadata
(`put_back_from: <the delivered turn>`; the delivered turn gets
`put_back_to`), created at the delivered turn's time, so it is ahead of
the prompts queued since. The events, in the same commit and right
before `turn.cancelled` (a client that follows the turn knows of the
prompt put back when it sees the turn end):

```
turn.queued          {turn_id: <new>, session_id, position: 1, source, put_back_from}
turn.queued_put_back {session_id, turn_id: <cancelled>, from_turn_id: <delivered>,
                      queued_turn_id: <new>, item_id, input}
```

A client drops `item_id` from its transcript on `turn.queued_put_back`.
The queue then drains as after any turn, with one difference: a turn
that carries a prompt put back starts alone (the prompts queued behind
it do not join it at its start; they may be taken mid-turn). Its model
request joins the interrupt record and the prompt in one user message,
as after any stop.

When a condition fails (the model had begun to answer, the turn ended
another way), nothing is put back: the cancel is a plain interrupt and
no `turn.queued_put_back` follows.

### 9.2 Notes given with a "Yes" (feature `approval_notes`)

`permission.approve {approval_id, note}` (the terminal UI's Tab on
"Yes") runs the call, then commits `context {text: <note>, source:
"approval_note"}` after its result. The model gets the note as a text
block after the `tool_result`, in the same user message (Claude Code
2.1.351: `[tool_result, {type: "text", text: "<note>"}]`); clients draw it
as the user's prompt (`❯ <note>`; linear mode `you: <note>`).
