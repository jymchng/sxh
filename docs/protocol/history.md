# Protocol: history — compaction, context, fork, rewind, export, side questions, snapshot

Status: **implemented** (BE-B). Area package `internal/history` (module
`history`), routes `internal/server/routes_{history,snapshot}.go`,
storage migrations `0006_history.sql` and `0007_inputs.sql`. SDK helpers:
`pkg/client/history.go`.

Capability strings (`runtime.capabilities.features`):

| Feature | Methods / behaviour |
|---|---|
| `compaction` | `session.compact`, `session.compacted`, `compaction` items |
| `auto_compaction` | automatic compaction at a ratio of the context window |
| `context_accounting` | `session.context` |
| `context_categories` | `session.context` splits its breakdown into Claude Code's `/context` categories and lists MCP tools, custom agents and skills |
| `context_count_tokens` | `session.context {count: true}` counts each part with the provider's count_tokens (Claude Code 2.1.351's `/context`); the result says `counted` |
| `context_messages` | `session.context` splits the conversation by kind (`message_breakdown`) and reports the listing of the commands the model can run (`slash_commands`): Claude Code 2.1.351's get_context_usage `messageBreakdown` and `slashCommands` |
| `session_fork` | `session.fork` (also `--fork-session`) |
| `fork_at_item` | `session.fork {at_item_id}` |
| `session_fork_untitled` | `session.fork {untitled: true}`: without `name`, the fork keeps the source's name and name source instead of taking a `<first prompt> (Branch)` title (`--fork-session`, as Claude Code, which writes no custom title there). The fork never copies the source's `cli_session_id` and `hub_commands` metadata |
| `session_fork_briefing` | `session.fork {briefing}`: a note the fork's model reads after the copy |
| `fork_subagents` | `session.fork` copies the finished subagents of the copied turns under the fork (session metadata `forked_from_agent`); `SendMessage` from the fork to an earlier agent's id reaches the fork's copy |
| `context_auto_window` | `session.context` reports `auto_compact_auto_window` and `context_window_model_default` |
| `context_load_raise` | `session.context` reports `load_raise {from_window, to_window}` while the auto-compact window is raised for load |
| `checkpoint_permission_mode` | `session.checkpoints` rows carry `permission_mode` |
| `session_rewind` | `session.rewind`, `session.unrewind`, `session.checkpoints`, `conversation.list {include_rewound}` |
| `file_snapshots` | pre-image snapshots of write tools; `mode: code\|both` rewinds |
| `session_changes` | `session.changes` (per-turn change sources for `/diff`) |
| `session_export` | `session.export` |
| `side_query` | `session.side_query`, `session.side_query.cancel` |
| `side_query_purpose` | `session.side_query` accepts `purpose` (`prompt_suggestion`, `away_summary`) |
| `side_query_retry` | a side query retries retryable failures; ephemeral `side_query.retrying` |
| `compacting_error_code` | `session.compacting {phase: "failed"}` of a compaction at the threshold carries `error_code`, Claude Code's word for the failure; a request not sent at the blocking limit fails its turn with `error_api: "blocking_limit"` (§1, "Threshold compaction") |
| `compaction_memories` | `session.compacted` and the compaction record carry `memories_changed` |
| `compaction_replaced` | a `compaction` item a mod's `session.compact` hook answered carries `replaced` and `messages` (the transcript the range becomes) |
| `side_query_synthetic` | a side question whose request failed, or whose reply was a tool call, answers with Claude Code's bracketed text and `synthetic: true` instead of an error |
| `side_query_usage` | a side query's model usage is a durable `usage.recorded` with `purpose: "side_question"` (or the query's purpose) and `query_id` |
| `session_snapshot` | `session.snapshot` |
| `session_snapshot_tail` | `session.snapshot {tail_items}`: the newest items with their turns and approvals, `items_total`, `has_more`, `first_seq` (§7) |
| `conversation_list_before` | `conversation.list {before_seq}` pages older items with their turns and approvals ([protocol.md](../protocol.md#conversation)) |

Error conventions: conflicts use -32002 with a stable snake_case
`message` and structured `data` (`session_busy {turn_id}`,
`nothing_to_compact`, `rewind_conflict {files}`, `history_diverged`).

## 1. Compaction

### `session.compact`

Params: `{session_id, instructions?, idempotency_key?, from_turn_id? | up_to_turn_id?}`
Role: **controller**. Result: the compaction `Turn` (metadata
`kind: "compaction"`).

The compaction runs as a turn of kind `compaction` through the worker:
it occupies the session like any turn (`turn.started`, then
`turn.completed`/`turn.failed`), writes **no** `user_message` and runs no
turn-start (prompt) hooks. The session model summarises the selected
range (one tool-less call; usage is recorded as `usage.recorded` with
`purpose: "compaction"`). The result is a `compaction` item and durable
`session.compacted`, in one transaction. Nothing is deleted: the model
context is built from the latest compaction on, and rewind still works.

When the request can read the conversation as the model sees it, the
call forks the conversation as Claude Code's `/compact` does: the next
request's system prompt, tools and messages, then a user message that
opens with `CRITICAL: Respond with TEXT ONLY. Do NOT call any tools.`; it
places one prompt cache breakpoint, on the message before that prompt, so
it reads the conversation's cache
([cc-parity/prompt-caching.md](../cc-parity/prompt-caching.md)). This is
the case for scopes `all` and `up_to` (the request holds the replaced
part) and for `from` (the request holds the whole conversation, as
Claude Code's partial compaction). Otherwise it sends the transcript to
summarise, with no cache breakpoint.

The prompt depends on the scope, as in Claude Code 2.1.337: `all` uses
the full compaction prompt; `from` the partial prompt that summarises
only the RECENT portion (the earlier messages are kept); `up_to` the
partial prompt whose summary is placed before the newer messages. The
`instructions` follow as `Additional Instructions:` (`User context: …`).

Scope `all` keeps the last round verbatim (Claude Code's cut point): a
round starts at each model response and holds its tool calls, their
results and what followed; every round but the last is summarised, and
a conversation of one round has nothing to compact.

After a compaction the next request attaches the files the session had
read, as Claude Code does: the 5 most recently modified, each whole when
it holds at most 5000 tokens (else the note `Note: <path> was read
before the last conversation was summarized, but the contents are too
large to include. Use Read tool if you need to access it.`), at most
50000 tokens in all, as `Called the Read tool with the following input:
{"file_path":"<path>"}` and `Result of calling the Read tool:` with the
numbered lines (notice kind `post_compact_files`; feature
`post_compact_files`). A file whose Read
call the compaction kept, an instructions file (`CLAUDE.md`,
`CLAUDE.local.md`, `AGENTS.md`, memory) and the plan file are left out.
An attached file counts as read again (Edit and Write need no new read);
the others must be read first. The skills given again after a compaction
(`invoked_skills`) are the most recent first, each cut to 5000 tokens
(marked `[... skill content truncated for compaction; use Read on the
skill path if you need the full text]`), 25000 tokens in all.

The summary reaches the model as Claude Code 2.1.337's summary message
(PROMPT-22): the preamble, the tools used before the summary, `Summary:`
and the summary, then, when the home store keeps the session's transcript
(`~/.sxh/projects/<project>/<session-id>.jsonl`, the compaction item's
`transcript_path`), `If you need specific details from before compaction
(like exact code snippets, error messages, or content you generated), read
the full transcript at: <path>`, for an item with `truncated: true` (the
summary request left the starting prompt out) a note that this part is not
covered, the instruction to resume, and the note on
the messages kept after it. The next call announces everything again
(announcements kept from before the compaction do not count), in Claude
Code's post-compaction order: the plan file, the invoked skills, the
unloaded and deferred tools, the agent types, the skills, the MCP
instructions, the environment, the model, the SessionStart hook's context,
the prompt hooks' context and the date.

Range:

| Params | Scope | Replaced items |
|---|---|---|
| neither | `all` | everything visible so far |
| `from_turn_id` | `from` | from that turn's prompt to the end ("summarize from here") |
| `up_to_turn_id` | `up_to` | everything before that turn's prompt ("summarize up to here") |

Errors: -32602 both turn params, unknown turn of the session;
-32002 `session_busy {turn_id}` while a turn is active or queued
(compaction never queues); -32002 `nothing_to_compact` when the range is
empty; -32002 `compact_disabled` when `DISABLE_COMPACT` is set (Claude
Code turns `/compact` off with it). A failed model call ends the turn `FAILED` and stores nothing.

### `compaction` item

```json
{"summary": "…", "from_seq": 1, "through_seq": 42,
 "tokens_before": 91000, "tokens_after": 2100, "tokens_estimated": true,
 "automatic": false, "scope": "all|from|up_to", "anchor_turn_id": "trn_…",
 "instructions": "…", "provider": "…", "model": "…",
 "precomputed": true, "trigger": "idle", "notice": "…"}
```

`precomputed`, `trigger` and `notice` are present only for a compaction
that used a background summary or ran while the session was idle (see
below).

A compaction a mod's `session.compact` hook answered with its own
`messages` (Claude Code's `SessionCompacted`, D347-47) carries
`"replaced": true` and `"messages": [...]`, the transcript the range
becomes, oldest first: `{"summary": true}` (core's summary, where the hook
kept it), `{"items": ["itm_…", …]}` (a message the hook kept by its
`handle`: those items as they were) or a built message
`{"role", "text", "tool_uses": [{"id", "name", "input"}], "tool_results":
[{"tool_use_id", "text", "is_error"}]}`. `summary` is empty when the hook
dropped core's summary. The range's other items stay out of the model
context, also after a resume.

The summary replaces the items with `from_seq <= seq <= through_seq` in
the model context (a later compaction covering an earlier one replaces
it too). `tokens_estimated` is false when `tokens_before` is the
provider-reported input of the last model call; `tokens_after` is always
an estimate (Claude Code 2.1.353's rule by kind of text, `history.EstimateText`) of the messages after the compaction (the
summary and what is announced again after it, without the system prompt
and the tools: Claude Code 2.1.351's `postTokens`).

### Automatic compaction

Before every model call of an ordinary turn the daemon compares the
context size with the session's threshold, computed as Claude Code
2.1.337 computes it (feature `auto_compact_window`):

- the window is the model's context window (see below), lowered to the
  auto-compact window when one is configured: the environment variable
  `CLAUDE_CODE_AUTO_COMPACT_WINDOW` / `SXH_AUTO_COMPACT_WINDOW` (`"400k"`,
  `"1m"` or a number; below 100000 counts as 100000), else the settings
  `modelSettings.<model>.autoCompactWindow` and `autoCompactWindow`
  (merged as Claude Code merges them: within a file the per-model value
  wins; a file that sets the top-level value replaces the per-model
  values of the files below it; `"auto"` configures nothing);
- the effective window is that window minus the room kept for the
  answer: the model's maximum output tokens (catalog), at most 20000;
- the threshold is the effective window minus 13000. The session key
  `auto_compact_ratio` or `history.auto_compact_ratio`, when set, lowers
  it to that share of the effective window if that is lower (like Claude
  Code's `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE`). For a window too small for
  these reserves (below about 33000 tokens; no Claude model has one) the
  threshold is the ratio's share of the window (default 0.9).

Environment variables (the daemon's or the session's settings `env`), as
in Claude Code: `DISABLE_COMPACT` turns automatic and manual compaction
off; `DISABLE_AUTO_COMPACT` turns automatic compaction off;
`CLAUDE_AUTOCOMPACT_PCT_OVERRIDE` (1-100) lowers the threshold to that
percent of the effective window (never above the effective window minus
13000); `CLAUDE_CODE_BLOCKING_LIMIT_OVERRIDE` sets the blocking limit.

Automatic compaction is on unless switched off: `DISABLE_COMPACT` and
`DISABLE_AUTO_COMPACT` win, then the session key `auto_compact`
(`session.configure {auto_compact: "false"}`), then the settings key
`autoCompactEnabled`, then the daemon's `history.auto_compact`. Manual
compaction (`session.compact`) works either way, except under
`DISABLE_COMPACT`. `session.context` reports the threshold, the switch,
the ratio when one is set, the auto-compact window in force and its
source, the effective window, and the level of the context.

The context size is the provider-reported input of the session's
previous model call (input + cache read + cache write) plus the growth
of the estimated request since that call, else the estimate. The
calibration is kept in memory (it starts empty after a daemon restart
and is cleared by every compaction).

**Enforced or reactive.** Claude Code 2.1.337 compacts at the threshold
only when the window was configured or is not known; Claude Code 2.1.351
also compacts at the threshold with default windows (`effectiveWindow=380000`,
`thresholdSource=experiment` for a 1M model), and sxh follows it (owner
decision, 2026-12-20). The threshold is *enforced* when the auto-compact
window comes from the environment or settings (`threshold_source` `env`,
`settings`), when a ratio is set (`ratio`), when the model has a tuned
auto-compact window (`experiment`: 400000 for the 1M Claude models) or a
model default (`model-default`), or when the model's window is the default
(`history.default_context_window`: `unknown-model`;
`CLAUDE_CODE_DISABLE_UNKNOWN_MODEL_WINDOW_ENFORCEMENT` turns that case
off). Otherwise (a window from the provider, catalog or configured models
with no tuned value) it is not, and `session.context` reports
`enforced: false`, `threshold_source: "auto"`: the provider's refusal
compacts.

**Threshold compaction** (enforced). When the size reaches the
threshold before a model call of an ordinary turn, the daemon compacts
inline, inside the running turn, at most once per model call:

- the range of the background summary when one is ready (below),
  otherwise every round but the last (the summary request reads the
  conversation as sent, the last round included; the last round stays
  verbatim);
- ephemeral `session.compacting {session_id, turn_id, automatic: true, phase: "started"}`,
  then the `compaction` item and `session.compacted {automatic: true}`;
- the turn's next model call is built from the compacted history;
- on failure `session.compacting {phase: "failed", error, error_code}`
  and the turn continues uncompacted: the request is sent as it is.
  `error_code` is Claude Code's word for the failure (feature
  `compacting_error_code`): `too_few_groups` (one round only: nothing
  is asked of the model), `summarization produced empty
  response`, `exhausted` (the summary request was refused as too
  long), or the API error's message. Three failures in a row stop the
  attempts of the turn;
- at the blocking limit (`session.context` `blocking_limit`) a failed
  compaction ends the turn instead: `turn.failed` with `error_message`
  `Prompt is too long · automatic compaction failed: <error_code>`,
  `error_class` `invalid_request` and `error_api` `blocking_limit`
  (`Prompt is too long` alone when automatic compaction is off). The
  limit is measured as Claude Code measures it: what the last response's
  usage said plus one token for four bytes of the messages after it. With
  one round only at the limit, everything is summarized, the round
  included.

The size the threshold is compared with is the last response's usage
plus the estimate of what came after it; a usage below the daemon's own
estimate of the request is trusted.

When the provider refuses a request as too long (reactive compaction,
Claude Code 2.1.353, capture `cc-2.1.353/long-message`):

- with one prompt and no answer yet, the turn fails with `Prompt is too
  long · the request is ~N tokens (limit L) …`: "and this conversation's
  own content is most of it" when the conversation is at least half the
  request, else "but this conversation is only ~C tokens — the rest is
  system prompt, tool definitions, and attachment content";
- with two prompts and no complete round to summarize,
  `session.compacting {phase: "failed", reactive: true, error_code:
  "too_few_groups"}`; when the summary request itself is refused as too
  long, `error_code: "exhausted"`;
- each such refusal counts `too_long_refusals` on the longest user
  prompt (more than 4000 UTF-16 units, not a command, at least half the
  conversation's estimate); at the second, the item gets `long_cut:
  true`. From then on the model gets Claude Code's reminder ("A message
  from the user stood here. Requests that held its text (N characters)
  were too long …") and the message's first and last 2000 characters
  around `[N characters left out, which may hold instructions or
  limits]`. The item keeps its whole text; clients show it as written.

Breakers, as Claude Code's: after 3 failed automatic compactions in a
row a turn stops trying; when the context reaches the threshold again
within 3 model calls of a compaction 3 times in a row, the daemon stops
compacting (at the blocking limit the call fails with `Autocompact is
thrashing: …`).

**Reactive compaction** (feature `reactive_compaction`). When the
provider refuses a model call as too long (Anthropic `prompt is too
long: N tokens > M maximum`, an OpenAI-compatible `maximum context
length`, `context_length_exceeded`, HTTP 413), the daemon compacts the
oldest rounds and sends the call again, once per call. It keeps the
newest rounds whose size (scaled to the provider's count) covers the
excess, at most all but one (half when that would keep nearly all), and
summarises the rest from a fork of the conversation; a summary request
itself too long reads fewer rounds (up to 3 requests). It uses the
background summary when that covers no more. `session.compacted`
carries `trigger: "reactive"`. A failure always has an `error_code`; when
it is not `exhausted` the turn fails with `Prompt is too long · automatic
compaction failed: <error_code>`. When automatic compaction is off, or the
compaction fails, the turn fails with the provider's error. This is the
client-side equivalent of Claude Code's path for every provider.

**Blocking limit.** The blocking limit is the model's window minus the
room for the answer minus 3000 (or `CLAUDE_CODE_BLOCKING_LIMIT_OVERRIDE`).
When automatic compaction is off, or it is enforced and could not make
room, a call at that limit is not sent and the turn fails with `Prompt
is too long` (`Prompt is too long · automatic compaction failed: <error>`
after a failed compaction); the TUI shows Claude Code's `Context limit
reached · /compact or /clear to continue`.

#### Background summary

With `precomputeCompactionEnabled` true (not set: none, as Claude Code
2.1.358 starts none when no feature flag service answers; only while automatic
compaction is on; feature `precomputed_compaction`), once the context
reaches 80% of the effective window (or the threshold, when that is
lower) the daemon writes the summary of the conversation so far in the
background, while the turn goes on. A configured auto-compact window
below 200000 tokens compacts without one. When the context then crosses
the threshold, the compaction uses that summary (awaiting it if it is
still being written): it replaces the range the summary covers, what
came after stays verbatim, and `session.compacted` carries
`precomputed: true`. A summary whose range changed since (another
compaction, a rewind) or that failed is dropped (its usage is still
recorded, `purpose: "compaction"`) and the compaction summarises as
usual. PreCompact hooks run when the summary is used.

#### Idle compaction

With `idleCompaction` (default true, only while automatic compaction is
on; feature `idle_compaction`) the daemon compacts a long conversation
while its session is idle, shortly before its prompt cache expires, so
that the next message does not write the whole conversation into the
cache again. When a turn of an interactive main session
(`session.create {interactive: true}`) ends, a timer is armed at 90% of
the cache lifetime after the session's last model request. It applies
only to a conversation whose cache lives one hour (`promptCacheTtl`
`"1h"`, `CLAUDE_CODE_PROMPT_CACHE_TTL=1h` or `ENABLE_PROMPT_CACHING_1H`,
on a provider that sends cache breakpoints) and whose last request held
at least max(100000, `CLAUDE_CODE_IDLE_COMPACT_MIN_TOKENS` or 200000)
tokens. When it fires, if no request was made since, the session has no
turn running or queued and the timer is not more than a minute late,
the daemon starts a compaction turn (input `/compact`); its
`session.compacted` carries `trigger: "idle"` and `notice`, Claude
Code's line `Compacted while idle, before the prompt cache expired
· turn off with "idleCompaction": false in settings.json` (the space
after `·` is a no-break space). Claude
Code's other idle path, the offer to resume a stale session from a
summary, depends on a claude.ai subscription's usage limits and does not
apply to sxh's API-key providers.

The context window comes from, in order: a registered window source
(`history.RegisterWindowSource`; `context_window_source: "provider"`),
the model catalog of the usage area (`model.list`: configured models
give `"config"`, provider discovery gives `"catalog"`), the provider's
configured models read directly when the usage area is not linked
(`"config"`), else `history.default_context_window` (default 1000000, Claude Code's window for an unknown model;
`"default"`).

### Events

Durable `session.compacted {session_id, turn_id, item_id, from_seq, through_seq, tokens_before, tokens_after, tokens_estimated, automatic, scope, anchor_turn_id?, precomputed?, trigger?, notice?, memories_changed?}`
(`trigger`: `"idle"` or `"reactive"`; `memories_changed`: the memory
files the compacted part wrote with Write or Edit, `"saved <path>"` or
`"updated <path>"`, also kept in the compaction item).
Ephemeral `session.compacting {session_id, turn_id, automatic, phase: started|failed, error?, reactive?, error_code?, after_call_id?}`
(`error_code`: `too_few_groups` or `exhausted` after a too long request; of a compaction at the threshold, see "Threshold compaction").

## 2. Context accounting

### `session.context`

Params: `{session_id}` — role observer (read).

```json
{"session_id": "ses_…", "provider": "fake", "model": "fake-1",
 "context_window": 200000, "context_window_source": "provider|catalog|config|model|default",
 "estimated_tokens": 12345, "estimated": true,
 "last_input_tokens": 11800, "last_input_turn_id": "trn_…",
 "threshold": 167000, "auto_compact": true, "auto_compact_ratio": 0,
 "auto_compact_window": 200000, "auto_compact_window_source": "settings",
 "auto_compact_auto_window": 400000, "context_window_model_default": false,
 "effective_window": 180000,
 "level": "ok|warn|compact|blocked", "percent_left": 42,
 "warn_at": 147000, "blocking_limit": 177000, "context_tokens": 96000,
 "enforced": true, "threshold_source": "env|settings|ratio|experiment|model-default|unknown-model|auto",
 "compact_disabled": false,
 "breakdown": {"system": 900, "instructions": 300, "memory": 0,
               "tools": 2400, "messages": 8600, "compaction_summary": 145,
               "mcp_tools": 700, "mcp_instructions": 120, "custom_agents": 60,
               "skills": 410, "mcp_tools_deferred": 5200, "system_tools_deferred": 0},
 "items": 57, "compactions": 1,
 "tool_search": true,
 "mcp_tools": [{"name": "mcp__github__search", "server": "github", "tokens": 700, "loaded": true}],
 "agents": [{"name": "db-migrator", "source": "project", "tokens": 60}],
 "skills": [{"name": "deploy", "source": "user", "tokens": 48}],
 "message_breakdown": {"tool_call_tokens": 120, "tool_result_tokens": 900,
   "attachment_tokens": 2300, "assistant_message_tokens": 400,
   "user_message_tokens": 50, "redirected_context_tokens": 0,
   "unattributed_tokens": 0,
   "tool_calls_by_type": [{"name": "Bash", "call_tokens": 120, "result_tokens": 900}],
   "attachments_by_type": [{"name": "skill_listing", "tokens": 1700}]},
 "slash_commands": {"total_commands": 13, "included_commands": 13, "tokens": 410}}
```

`level` (feature `context_level`) is Claude Code's context level for `context_tokens` (the
calibrated size of the next request): `warn` from `warn_at` (20000 below
the threshold, or below the effective window when automatic compaction
is off), `compact` from the threshold (automatic compaction on),
`blocked` from `blocking_limit`. `percent_left` is the share of the
threshold left (of the effective window when automatic compaction is
off). `enforced` and `threshold_source` say whether the threshold
compacts or the provider's refusal does (see Automatic compaction);
`compact_disabled` reports `DISABLE_COMPACT`. The TUI shows Claude
Code's warning from them: `N% until auto-compact` (`auto-compact next`
at 0), `N% context used` when not enforced, `Context low (N% remaining)
· /compact to free up space` when automatic compaction is off.

`context_window_source` `model` is Claude Code 2.1.341's own window of a
Claude model (1M for the 4.7+ and 5.x families, 200K for the older ones;
`[1m]` gives 1M). Feature `context_auto_window`: `auto_compact_auto_window`
is the window `auto` stands for when Claude Code tunes one below the
model's (400K for its 1M models: compaction and the TUI's `/context`
and `/autocompact` measure against it while no window is configured);
`context_window_model_default` is set for a model whose window Claude
Code words as "default for this model" (Sonnet 4.6, Opus 4.6).

Live events are not ordered against stored ones. A live
`session.compacting` that follows a tool result of its turn carries
`after_call_id`, the call id of the last one: a client that writes lines
in order waits for that result (`sxh -p`, `followsCall`). A failed
automatic compaction is also stored, at its place among the turn's
items: `session.compaction_failed` with the payload of
`session.compacting {phase: "failed"}` (feature
`compaction_failed_event`); the live event then has `stored: true`.
Both carry `failures`, the number of failed automatic compactions in a
row including this one: at the third, compaction is given up, and the
terminal client writes its row then (`∷ Could not compact · <error_code>`,
after the group of calls it happened in; Claude Code 2.1.358, live: one
or two failures show nothing). A failure made for a refused request
(`reactive: true`) has no count. With a daemon that stores a failure
that is not reactive without `failures`, the terminal client counts the
turn's stored failures since its last compaction itself. It reads
`session.compaction_failed` and `session.context_window_raised` back on
every attach (`events.replay` with `types`) and writes the row of a
raise where the event stands
(`∷ Raised this conversation's auto-compact window from … to … tokens · /context to see why`).

Feature `compacted_coarse_tokens` (OWN-122; Claude Code 2.1.358, live):
`session.compacted` of an automatic compaction made for a model call,
and its compaction item, carry `pre_tokens` and `post_tokens`, Claude
Code's own figures of `compact_boundary`: the last response's usage plus
a token for four characters (UTF-16 units) of each text, call and result after it (each
rounded on its own, a notice counted with its `<system-reminder>` tags),
and the same count of what is left: the summary, the kept messages and
the notices told again (not the date, not the tokens left).
`tokens_before` and `tokens_after` stay sxh's estimates. Print mode
writes them, adds up `cumulative_dropped_tokens` over the run, and names
the kept messages by the uuid of their lines (`preserved_segment`,
`preserved_messages`), which it reads off the items between
`through_seq` and the compaction item.

Feature `context_window_raised` (OWN-122; Claude Code 2.1.358, live):
the stored event `session.context_window_raised {session_id, turn_id,
from_window, to_window}` is sent before the first model call that would
have been compacted without the raise for load (below), once for each
new value until the next compaction. Print mode writes Claude Code's line for it:
`{"type":"system","subtype":"informational","level":"notice","tag":"auto_compact_window","content":"Raised this conversation's auto-compact window from 400k to 631.9k tokens · /context to see why"}`.

Feature `context_load_raise` (OWN-051, Claude Code 2.1.337 `zXs`,
`IAt`; the conditions are 2.1.358's, live): the window Claude Code tunes
for a 1M model when nobody configured one (400000 tokens: at least
300000 and under the model's window, at most 1000000) is raised when
what loads with every request (system prompt, tools, instruction files,
notices, the compaction summary: the smallest reported prompt since the
last compaction minus its conversation messages) exceeds half of the
threshold: the window becomes twice that load plus 13000 and the
answer's room, capped at the model's window. Automatic compaction runs
at the raised window's threshold; `auto_compact_window` is the raised
window and `load_raise` gives `from_window` (the window before) and
`to_window`. In any session, print mode and the terminal alike. Not with
`CLAUDE_CODE_REMOTE`, with auto-compact off, with `auto_compact_ratio`,
or with a configured window (`CLAUDE_CODE_AUTO_COMPACT_WINDOW`,
`autoCompactWindow`, an agent's). The setting `autoCompactRaisedForLoad`,
which up to 2.1.354 turned the raise on for a window of the user
settings in print mode, changes nothing.

`estimated_tokens` and every `breakdown` figure are estimates of the next
request (the same estimate) and are labelled so (`estimated: true`).
`last_input_tokens` is real: the input + cache read + cache write tokens
the provider reported for the session's last model call (absent when
none was reported). It describes that call: after a later compaction or
rewind it is history, and `estimated_tokens` is the figure for the next
request. `instructions` and `memory` count the system-prompt sections
registered with those kinds; everything else in the system prompt is
`system`. `items` is the number of items in the model context and
`compactions` the compaction summaries among them.

With feature `context_categories` the breakdown follows Claude Code's
`/context` categories: `tools` counts the built-in tools and `mcp_tools`
the loaded MCP tools (names `mcp__<server>__<tool>`); `skills`,
`custom_agents` and `mcp_instructions` are the skills listing, the lines
of the agent types listing that name a definition which is not built in,
and the MCP server instructions, which sxh sends as notices in the
conversation: they are taken out of `messages`. `mcp_tools_deferred` and
`system_tools_deferred` estimate the definitions tool search left
unloaded in the session's last request; they are not part of
`estimated_tokens`. `mcp_tools` lists the MCP tools (loaded first),
`agents` the custom agent types with their source, `skills` the listed
skills, in the listing's order, with their scope (`project`, `user`,
`bundled`); `tool_search` says that definitions load on demand.
`message_breakdown` (feature `context_messages`) splits the
conversation of the next request as Claude Code 2.1.351's
get_context_usage `messageBreakdown` does: tool calls and results (by
tool, largest first), the notices as attachments by Claude Code's type
name (`skill_listing`, `agent_listing_delta`, `deferred_tools_delta`,
`mcp_instructions_delta`, `environment`, `model`, `date`, … largest
first), the assistant's and the user's messages; every figure is an
estimate. Once the conversation began, the attachments also name the
two records Claude Code keeps in its transcript: `session_context` (an
empty record) and, when the session records its system prompt (feature
`system_prompt_snapshot`), `prompt_snapshot` with the system prompt's
estimate. `slash_commands` counts the commands the model can run (the
skills listing) and the listing's tokens. Before
the first listing reaches the conversation, `skills` (category and list)
is the listing the next request would send, as Claude Code's `/context`
counts it.

With feature `context_count_tokens`, `session.context {session_id,
count: true}` counts the context with the provider's
`/v1/messages/count_tokens` (Anthropic providers), as Claude Code
2.1.351's `/context` does: a baseline (`"foo"`, no tools), the loaded
built-in tools together, each piece of the system prompt (the static
part and each section, the `# Memory` section included), the Skill tool
alone, the conversation (`"foo"` while empty; otherwise its texts, tool
calls and results as one text), and each deferred built-in tool alone.
`system` is the sum of the pieces (`memory` 0), `tools` the loaded
tools' count less `skills`, `system_tools_deferred` the deferred tools'
counts less 500 each, `messages` the conversation's count less the
notices taken out of it; MCP tools, instruction files and the other
categories keep their estimates. The result says `counted: true` and
`estimated: false`. A provider that cannot count, or any failed count,
gives the estimated report.


### Total tokens reminder

`totalTokensReminder` (feature `total_tokens_reminder`) tells the model
how many tokens it has left, in Claude Code 2.1.337's words:
`<total_tokens>N tokens left</total_tokens>`. In every mode but `off`
the line ends the system prompt, and the same line inside a
`<system-reminder>` block follows each batch of tool results. With
`totalTokensReminderAfterUserTurn` (default true), each regular user
prompt (an ordinary turn whose input comes from the user) gets the line
in the turn's mid-conversation system message, after the skills and
before the date, as Claude Code 2.1.339 folds it (an `api_system` item
of kind `total_tokens_reminder`). The reminders after tool results are
stored as `context` items with source `total_tokens_reminder`, so later
requests keep them where they were sent. N is:

| Mode | System prompt | Reminders |
|---|---|---|
| `infinite` | `Infinite` | `Infinite` |
| `fixed` | `5000000` | `5000000` |
| `countdown` | the context window | the context window minus the context of the last model call (input, cache and output tokens) |
| `padded-countdown` | `totalTokensReminderBudget` (default 15000000) | the budget minus the context used since the countdown was anchored: at each regular user prompt when `totalTokensReminderAfterUserTurn` is on, else at the start of the session; the context a compaction removed still counts, and the figure never goes up between anchors |

Unset, the mode is `padded-countdown` for a model with the
`total_tokens_reminder` capability of Claude Code 2.1.337's catalog (the
server-side default of the feature is `padded-countdown`) and `off` for
any other model. The newest models of each family (`claude-sonnet-5-5` and `-5-6`,
`claude-opus-5-5` and `-5-6`, `claude-fable-5-2`, `claude-mythos-5-2`) lack the
capability, and so does any model outside the catalog. `CLAUDE_CODE_TOTAL_TOKENS_REMINDER`, `_BUDGET` and
`_AFTER_USER_TURN` (or their `SXH_` names) win over the settings; an
invalid value is ignored.

## 3. Fork

### `session.fork`

Params: `{session_id, at_turn_id? | at_item_id?, position?: "after"|"before", name?, briefing?, untitled?}`
Role: **controller** on the source (and a controller-level connection).
Result: the new `Session` (`kind: "fork"`, `parent_session_id`,
`forked_from_turn_id`).

Copies the source's visible items (rewound items are left out) through
the end of `at_turn_id` (`position: "after"`, default) or up to its
prompt (`"before"`), or everything when `at_turn_id` is absent (the
TUI's `--fork-session`). `at_item_id` (feature `fork_at_item`) anchors
the copy at one message instead, as `session.rewind`'s `to_item_id`:
`after` keeps it, `before` leaves it out, a tool call never parts from
its result; items of the running turn up to it are copied too (a
plugin's `$.session.load` branches as a turn ends). Items and their turns get new ids; sequence
numbers are kept, so compaction ranges stay valid. Configuration and
workspace are copied. File snapshots are not: a code rewind in the fork
covers the fork's own changes. Durable `session.forked` is appended to
**both** sessions in the same transaction as the copy. The fork's
metadata gets `name_source: "user"`: its name (given, or Claude Code's
`<first prompt> (Branch)`) is its own title, shown on the prompt rule and
never replaced by a generated one. `briefing` (feature
`session_fork_briefing`, at most 16 KiB) is appended after the copy as
an `api_system` item (`kind: "fork_briefing"`): model context only, as
Claude Code's note to a `/fork` of a session in the main checkout ("This
conversation was forked from a session that is still working in this
checkout (…)").

The subagents the source started in the copied turns and that have
finished are copied too (feature `fork_subagents`, Claude Code 2.1.348's
`/branch`, D348-32): each copy is a `kind: "subagent"` session of the
fork with the original's name, configuration, conversation and run
record, and its metadata `forked_from_agent` names the agent it stands
for (the first original, through forks of forks). A `SendMessage` from
the fork to that agent's id (the one in the copied conversation)
reaches the copy, so the agent resumes in the fork, its answer comes
back to the fork, and the original agent and session stay as they were.
A subagent still running is not copied: it goes on in the source. A
copy that cannot be made is skipped.

`session.forked {session_id, parent_session_id, fork_session_id, at_turn_id, position, through_seq, items_copied, turns_copied, name}`.

Errors: -32602 unknown turn; -32002 `session_busy` when `at_turn_id` is
the active turn.

## 4. Rewind

Rewind is in place with retained history (plan D8): items after the
boundary are soft-hidden (`rewound_at`), excluded from the model context,
`conversation.list/history` and export, and recoverable with
`session.unrewind`.

### `session.rewind`

Params: `{session_id, to_turn_id | to_item_id, mode?: "both"|"conversation"|"code", position?: "before"|"after", force?: false, dry_run?: false}`
Role: **controller**; rejected while a turn is active (`session_busy`).

- `position: "before"` (default) restores the state from before the
  turn's prompt and returns the prompt text (`prompt`) so the composer can
  show it again. `"after"` keeps the turn and hides what followed.
- `to_item_id` (feature `rewind_to_item`, instead of `to_turn_id`)
  anchors the rewind at one conversation item, a message: `"after"`
  keeps it and hides what follows, `"before"` hides it too. A tool call
  is never separated from its result: the boundary moves past the
  result (`after`) or before the call (`before`). `to_turn_id` in the
  result is the item's turn. Claude Code's `--resume-session-at`.
  With feature `rewind_to_command` the item may be a local command's
  record (`session.record_local_command`, which belongs to no turn):
  `to_turn_id` and `prompt` in the result are empty then. Clients list
  such records in the rewind picker as Claude Code 2.1.358 does.
- `mode: "conversation"` hides items; `"code"` restores files only;
  `"both"` (default) does both.
- Code: every path a write tool (effect `write`) touched after the
  boundary returns to its earliest pre-image after the boundary (a file
  that did not exist is deleted). A path whose current content differs
  from what the agent left (edited since) is a **conflict**: without
  `force` the whole rewind is refused with -32002 `rewind_conflict
  {files: [{path, action: "conflict", reason}]}` and nothing changes;
  with `force` it is overwritten. Writes go through `os.Root`, so no path
  (or symlink) leaves the workspace. Paths without a kept pre-image
  (too large, not a regular file) are reported `skipped`.
- Shell commands (effect `shell`) and other side effects cannot be
  undone; they are listed in `not_restorable`.
- `dry_run` reports what would happen and changes nothing.
- A conversation rewind stops the running subagents that the removed
  messages' tool calls started (Claude Code 2.1.347); their ids are in
  `agents_stopped` (left out when none).

Result:

```json
{"rewind_id": "rwd_…", "session_id": "ses_…", "to_turn_id": "trn_…",
 "position": "before", "mode": "both", "boundary_seq": 41,
 "items_hidden": 12, "prompt": "fix the parser",
 "files": [{"path": "a.go", "action": "restored|deleted|unchanged|conflict|skipped|failed", "reason": "…"}],
 "not_restorable": [{"turn_id": "trn_…", "call_id": "c3", "tool": "Bash", "summary": "go test ./...", "reason": "…"}],
 "agents_stopped": ["ses_…"],
 "forced": false, "dry_run": false}
```

Durable `session.rewound` (same fields, plus `by`). The daemon also
records it, with `reason: "cancelled_before_output"`, when `turn.cancel
{restore_prompt: true}` takes a user's turn that produced nothing out of
the conversation ([turns](turns.md#9-cancel-before-output)).

### `session.unrewind`

Params: `{session_id, rewind_id}` — controller, no active turn. Makes the
items hidden by that rewind visible again (files are not touched).
Refused with -32002 `history_diverged` when visible items were added
after the rewind. Result `{rewind_id, items_restored}`; durable
`session.unrewound {session_id, rewind_id, items_restored, by}`.

### `session.checkpoints`

Params: `{session_id}` — observer. The rewind picker: turns with a user
prompt or file changes, oldest first (no slash-command or compaction
rows):

```json
{"checkpoints": [{"turn_id": "trn_…", "input": "…", "input_preview": "…",
  "source": "user", "status": "COMPLETED", "has_prompt": true,
  "first_seq": 3, "last_seq": 9, "files_changed": ["a.go"],
  "unrestorable": [], "created_at": "…", "permission_mode": "plan",
  "restore": {"files": ["a.go"], "added": 13, "removed": 2,
              "unrestorable": 0, "unknown": false}}]}
```

`permission_mode` (feature `checkpoint_permission_mode`) is the mode the
turn started in; it is absent for turns from before the feature. A
client that restores the conversation can go back to it, as the TUI's
`/rewind` does (Claude Code 2.1.354): the mode of a prompt sent since the
client attached to the session is set again; for an older prompt only
plan mode is turned on, or off again when the client turned it on.

`restore` says what restoring the code to that checkpoint would change
now (Claude Code's rewind counts, `N files changed +A -R`): `files` are
the paths whose content differs from their first pre-image taken at or
after the checkpoint's turn, `added` and `removed` the lines added and
removed since in those files, `unrestorable` the changed paths that
have no pre-image, and `unknown` is true when a file or a pre-image
could not be read, so the counts are not complete.

### `session.changes`

Params: `{session_id, turn_id?, diff?: false, context_lines?: 3}` —
observer. Per-turn file changes recorded by the snapshots (for `/diff`):

```json
{"turns": [{"turn_id": "trn_…", "files": [{"path": "a.go",
  "status": "added|modified|deleted|unknown", "before_existed": true,
  "before_sha256": "…", "before_size": 120, "after_state": "file|absent|",
  "after_sha256": "…",
  "calls": 2, "restorable": true, "skipped": "", "rewound": false,
  "diff": "--- a/a.go\n+++ b/a.go\n…", "diff_unavailable": "reason"}]}]}
```

`after_state` is empty when the tool never reported back (crash,
cancel). `diff` is a unified diff of the turn's net change when both
sides are available (the "after" side comes from a later pre-image or the current
file when it still matches); otherwise `diff_unavailable` says why.

### `conversation.list` / `conversation.history`

Gain `include_rewound?: false`. With it, rewound items are returned too
and carry `rewound: true`.

## 5. Rename and export

`session.update {session_id, name?}` renames; the durable
`session.updated` payload of a rename carries `{session_id, status, name, metadata}`,
and every other `session.updated` (status changes) carries
`{session_id, status, name}`, so a client never keeps a stale name.

### `session.export`

Params: `{session_id, format: "markdown"|"text"|"jsonl", include_tools?: true, max_tool_output?: 4000}`
— observer. Result `{format, content, items}`. Exports the visible
conversation: rewound items are left out; items a compaction replaced
are included as stored, and compaction summaries appear as notes. `jsonl` writes one item
per line (`{id, session_id, turn_id, seq, type, created_at, content}`)
and is never shortened.

## 6. Side question (`/btw`)

### `session.side_query`

Params: `{session_id, question, query_id?}` — role **controller**.
Result:

```json
{"query_id": "sq_…", "answer": "…", "provider": "fake", "model": "fake-1",
 "usage": {"input_tokens": 1200, "output_tokens": 40}}
```

Answers from the session's current context (the request the next model
call would send, without tools being run) with the session model. It is
**not** stored in the conversation; its only durable event is the
request's `usage.recorded` (`purpose` the side query's, `query_id`,
`turn_id` empty), so the session's totals and cost count it as Claude
Code's do. The answer streams as ephemeral `side_query.delta {session_id, query_id, client_id, delta}`
(other clients can ignore deltas of other `client_id`s). It works while
a turn runs (unfinished tool calls are left out of the context). The
request is the next request's system prompt, tools and messages, then a
user message of two blocks: Claude Code 2.1.353's instruction block
(`<system-reminder>This is a side question from the user. You must answer
this question directly in a single response. … Simply answer the question
with the information you have.</system-reminder>` and a blank line) and
the question as typed. It carries what the conversation's own requests
carry (thinking, effort, context management, the betas, `metadata` and, in
auto mode, the safeguards; on the Anthropic adapter with the
`fallback-credit` beta and without `afk-mode`, as Claude Code sends it).
As in Claude Code, it places one prompt cache breakpoint, on the message
before the question
([cc-parity/prompt-caching.md](../cc-parity/prompt-caching.md)). The
method runs concurrently on its connection (see turns.md §4).

A side question (no `purpose`, or `side_question`) whose request fails
after the retries does not fail the method (feature
`side_query_synthetic`): the result's `answer` is Claude Code's text,
`(API error: <status> <message>)`, and `synthetic` is `true`. So is a
reply that is a tool call with no text: the call is not run and the
answer is `(Side questions can't run tools. Claude tried to call <tool>
instead of answering directly. Try rephrasing or ask in the main
conversation.)`. A client shows a synthetic answer but offers no fork
from it and keeps it out of its side-question history. The helper
purposes still fail with the provider's error.

A retryable provider failure before any text streamed is sent again on the
provider's retry schedule (feature `side_query_retry`, the turn's default:
10 retries, exponential backoff). Each retry is announced first with the
ephemeral `side_query.retrying {session_id, query_id, client_id, attempt,
max_retries, retry_delay_ms, error_status?, kind, error}` (`attempt` counts
retries from 1); the /btw panel shows Claude Code's `API overloaded ·
retrying in 3s · attempt 1/10`.

`purpose` (feature `side_query_purpose`) runs one of the client helpers of
Claude Code 2.1.337 on the same fork of the context, with the daemon's own
prompt and no `question`:

| `purpose` | Prompt | `answer` |
|---|---|---|
| `side_question` (default) | the `question` (`/btw`) | the answer |
| `prompt_suggestion` | predict the user's next prompt (`promptSuggestionEnabled`) | 2–12 words, or `""` when Claude Code's filters drop it (Claude-voice, evaluative, several sentences, …) |
| `away_summary` | recap for a user coming back (`awaySummaryEnabled`) | at most 400 characters |

An unknown `purpose` is -32602.

Cancel with `session.side_query.cancel {session_id, query_id}` →
`{cancelled}` (controller; pass your own `query_id` to be able to
cancel), or by closing the connection. A cancelled query answers -32002
`cancelled`.

## 7. Resume snapshot

### `session.snapshot`

Params: `{session_id, tail_items?}` — observer. Everything a reattaching client needs
to paint before subscribing from `cursor`:

```json
{"session": Session, "cursor": 1234,
 "active_turn": Turn, "queued_turns": [Turn],
 "pending_approvals": [Approval], "pending_steers": [{"input_id", "turn_id", "input", "created_at"}],
 "tool_tails": [{"call_id", "turn_id", "tool", "data", "offset", "total", "done", "streams"}],
 "last_seq": 57, "latest_compaction": {"item_id", "from_seq", "through_seq", "automatic"},
 "...": "module fields"}
```

`cursor` is the session's durable event sequence, read **before** the
rest of the snapshot: subscribe with `events.subscribe {cursor}` to
continue without a gap. Events after the cursor may repeat state the
snapshot already shows (apply them idempotently, e.g. by id); none is
missed. `last_seq` is the sequence number of the last visible
conversation item; read the conversation with `conversation.list`
(paged). `queued_turns` and `pending_approvals` are always present
(possibly empty). Other absent data is omitted, never fabricated:
`active_turn` only while a turn is active, `tool_tails` only for that
turn's calls with live output (see turns.md), `pending_steers` only when
steering input is waiting.

**Tail** (feature `session_snapshot_tail`, PERF-WIRE-16, PERF-HIST-01).
With `tail_items` the snapshot is the one attach call:

Params: `{session_id, tail_items}`. `tail_items` > 0: the newest
`tail_items` visible items (clients ask for at least two screens; the
SDK's default is 200); `tail_items` < 0: every visible item; 0 or
absent: no history fields (the answer of older daemons). The answer adds:

```json
{"items": [Item], "items_total": 5000, "has_more": true, "first_seq": 4801,
 "turns": [Turn], "approvals": [Approval]}
```

- `items` as `conversation.list` lists them, oldest first;
  `items_total` the number of visible items of the session; `has_more`
  whether older items exist before `first_seq` (the first item's seq):
  page them with `conversation.list {before_seq: first_seq}`.
- `turns` (in `turn.list`'s form and order, newest first): the turns
  the items name, every turn created since the first item, and, when
  `has_more` is false, every turn of the session.
- `approvals` (in `permission.list`'s form and order): the approvals of
  those turns, the pending ones and those of no turn; every approval
  when `has_more` is false.
- `session` is in `session.get`'s form (with `socket_path`).

With `tail_items: -1` the answer holds exactly what `session.get`,
`conversation.history`, `turn.list` and `permission.list` answer, with
the cursor read before them: one request in place of five. The tail
costs the page, not the history (the items are read backwards through
the `(session_id, seq)` index; the latest compaction through the
`(session_id, type, seq)` index).

Module fields come from areas whose module implements
`application.SessionSnapshotter`
(`SessionSnapshot(ctx, sessionID) (map[string]any, error)`). Today the
agents module is the only one: it adds `queued_messages`, `children` and
`subagent_run` ([agents.md §3.7](agents.md#37-sessionsnapshot-fields)). A
module's field never replaces one of the fields above.

### Clients: the tail and older pages (PERF-HIST-04, -05, -06, -08)

This section is client behaviour, not protocol: it adds no method.

- **One attach per launch.** The TUI attaches once with
  `session.snapshot {tail_items: 200}` (`daemonlink.AttachTail`); the
  configuration steps of a launch (flags, profile, resume-at, fleet
  flags) only need the attachment and reuse it (`AttachOnly`: a
  `session.attach` with no snapshot, none at all when the session is
  already attached with that role).
- **Older pages.** With `has_more` the client holds the tail and knows
  that items before `first_seq` exist. It reads them with
  `conversation.list {before_seq, limit}` (feature
  `conversation_list_before`), newest page first, one request at a time:
  when the view comes within a screen of the first loaded row (scrolling
  up, a jump to the top), and in pages of 1,000 for a feature that reads
  the whole session (transcript search, `/export`, `/copy` beyond the
  loaded replies, the prompt history and Ctrl+R picker, image numbers,
  `/feedback`, the rewind and print views). A page is put in front of
  the loaded items without moving what is on screen; it adds the turns
  and approvals it names and is history (nothing rings for it). A page
  answered after a rewind, a reload or a session switch is dropped. A
  live event about an item older than `first_seq` waits for that item's
  page.
- **Old daemons (PERF-HIST-08).** A daemon without
  `session_snapshot_tail` gets today's full attach (the five reads, or
  `session.snapshot {tail_items: -1}`). The two features came in the
  same daemon release; the client still checks that a page holds only
  items before `before_seq`, and an answer that ignored it stops the
  paging with what is loaded.
- **Linear mode** (`sxh --linear`, Claude Code's classic renderer)
  resumes with the same tail and prints from the last compaction, as
  Claude Code's classic renderer drops the messages before the last
  compact boundary and keeps the newest 200.

## 8. Configuration

```json
"history": {
  "auto_compact": true,
  "auto_compact_ratio": 0,
  "default_context_window": 1000000,
  "summary_max_tokens": 0,
  "snapshot_max_file_bytes": 8388608,
  "snapshot_retention": 100,
  "tail_bytes": 65536,
  "tail_calls": 256
}
```

Zero values select the defaults shown; `auto_compact_ratio` 0 (unset)
leaves the threshold to Claude Code's rule (see Automatic compaction), a
value in (0, 1] lowers it to that share of the effective window.
`snapshot_retention` is the number of
checkpoints kept per session, Claude Code's 100: the file pre-images of
the newest 100 turns are kept, those of older turns are dropped and
their files can no longer be restored (the conversation still can). Session keys `auto_compact` (`"true"`/`"false"`,
`""` = daemon default) and `auto_compact_ratio` (a number in (0, 1], `""`
= daemon default) are accepted by `session.configure`.
