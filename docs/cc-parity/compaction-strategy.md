# Compaction strategy: Claude Code 2.1.337 and sxh

Study of how Claude Code 2.1.337 decides when, what and how the
conversation context is reduced, and what sxh does for each mechanism.
The prompt texts (the compaction prompt, the summary message) are
studied elsewhere (`docs/cc-parity/prompt-caching.md`, the PROMPT
requirements); this document is about the strategy. Requirement rows:
`COMPACT-01` to `COMPACT-24` in `docs/tui/traceability.json`.

Method.

- The bundle of the 2.1.337 binary, read function by function (names
  below are the minified names of that build: they change from build to
  build and serve to find the code again in the same build).
- Live captures (December 2026): Claude Code headless (`claude -p`, then
  `claude -p -c`) in an empty `CLAUDE_CONFIG_DIR`, with
  `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, against a recording
  front for the local gateway (`ANTHROPIC_BASE_URL`) that can rewrite
  the model, add tokens to the usage the response reports, and answer
  a request with the API's prompt-too-long error. Experiments:
  1. a recognized 200k model (`claude-haiku-4-5`) with a reported
     context of ~198k tokens: no compaction, no `autocompact:` debug
     line, the request is sent;
  2. an unrecognized model (`gpt-6-luna`): warning that Claude Code
     assumes a 1M window, `autocompact: tokens=… level=ok
     effectiveWindow=980000`;
  3. `gpt-6-luna` with `CLAUDE_CODE_AUTO_COMPACT_WINDOW=200000` and a
     reported context of 180k: `level=compact effectiveWindow=180000`,
     `routing through reactive (thresholdSource=env)`, a summary request
     (`source=compact`, fork `reactive-compact`) in the middle of a turn
     (before its second model call), the last round kept; at the next
     turn start a second compaction keeping the last assistant answer
     and the new prompt;
  4. the recognized model again, its first request answered
     `400 prompt is too long: 215000 tokens > 200000 maximum`: a
     reactive compaction summarizing only the oldest round, the later
     rounds kept, the request sent again;
  5. `/compact focus on the shell commands`: the whole conversation but
     the last answer summarized ("Additional Instructions:" appended),
     the last answer kept.

Constants in the tables are the bundle's; "flag" means a server-side
experiment flag (GrowthBook), whose default applies when Claude Code
cannot reach the flag service (third-party endpoints, gateways,
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`).

## 1. Overview

What Claude Code 2.1.337 does by default (flags at their defaults):

| Mechanism | Default behaviour |
|---|---|
| Threshold auto-compact | Before every model request of the main loop (mid-turn included): when the context reaches `threshold = effective − 13000` (`effective = window − min(maxOutput, 20000)`) **and the threshold is enforced** |
| Enforcement | Enforced when the window's source is not `auto`: an unrecognized model, a configured auto-compact window, a model default. A recognized model with no configured window is **not** enforced: Claude Code sends the request and compacts when the API answers prompt-too-long |
| Cut point | Rounds: a new round starts at every assistant response. The last round is kept verbatim; everything before it is summarized |
| Reactive compact | On the API's prompt-too-long: summarize the oldest rounds, keeping as many recent rounds as the token gap and the summary prompt require, then send the request again |
| Manual `/compact [instructions]` | Same machinery (`reactive-compact` fork); keeps the last round |
| Partial compact | "Summarize from here" keeps the prefix; "summarize up to here" keeps the suffix |
| Tool result clearing (microcompact) | None by default: every path (`context_hint`, idle `clear_tool_uses`, client-side cut after idle) is behind a flag that is off |
| API context management | Beta `context-management-2025-06-27` and `context_management: {edits: [{type: "clear_thinking_20251015", keep: "all"}]}` when thinking is on: it keeps every thinking block; nothing is cleared |
| Precompute | A background summary starts at 80% of the effective window and is used when the compaction comes |
| Idle compaction | Before a one-hour prompt cache expires, while idle |
| After compaction | Up to 5 recently read files (5000 tokens each, 50000 in all), invoked skills, plan, task statuses, tool/agent/skill listings; PostCompact and SessionStart(`compact`) hooks |
| Breakers | 3 consecutive failed auto-compactions stop the attempts for the turn; 3 consecutive refills within a few turns trip the thrash breaker |
| Blocking limit | When auto-compact is off (or enforced and it failed): a request whose context reaches `window − min(maxOutput, 20000) − 3000` is not sent ("Prompt is too long") |

## 2. The auto-compact policy (COMPACT-01 to COMPACT-06)

### 2.1 Window, effective window, threshold

| Item | Claude Code 2.1.337 | sxh |
|---|---|---|
| Model window | `wb(e)` (`Xoo`: the model's context window, 1M models with the 1M window when enabled) | `contextWindowFor`: provider, catalog, config, `history.default_context_window` (default 1000000: Claude Code's window for an unknown model) |
| Auto-compact window | `Ag(e,o)`: `CLAUDE_CODE_AUTO_COMPACT_WINDOW` (source `env`), else `autoCompactWindow` / per-model settings (`settings`), else `oon(e)`: client data, experiment, model default (`model-default`), `unknown-model` (unrecognized model, unless `CLAUDE_CODE_DISABLE_UNKNOWN_MODEL_WINDOW_ENFORCEMENT`), else `auto`. `window = min(modelWindow, configured)` | `policyFor`: `CLAUDE_CODE_AUTO_COMPACT_WINDOW`, then the settings; same min |
| Output reserve | `F4r = 20000`: `min(maxOutputTokens, 20000)` | same (`outputReserveCap`) |
| Effective window | `xme = window − reserve` | same |
| Threshold | `sH(eff, cfg) = min(eff − xKe(13000), compactAtMost)`; with `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE` (`MSe`: `0 < p ≤ 100`) `min(floor(eff × p / 100), eff − 13000)` | same buffer; reads `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE` (before: only sxh's `auto_compact_ratio`, which stays as sxh's own share setting) |
| For a 200k model | `200000 − 20000 − 13000 = 167000` | same |
| Warning level | `gDt`: `warn` at `E − gUs(20000)` where `E` is the threshold when auto-compact is on, the effective window when off | sxh: `warn_at` in `session.context` |
| Blocking level | `blocked` at `CLAUDE_CODE_BLOCKING_LIMIT_OVERRIDE` or `OAt(e) − N4r(3000)` where `OAt = modelWindow − reserve` (the model's whole window, not the auto-compact window) | sxh: `blocking_limit` |
| Percent left | `round((E − tokens) / E × 100)` | sxh: `percent_left` |

The `compact` level is `tokens ≥ threshold` when auto-compact is on.
`$5` also folds two hosted-only experiments into the threshold
(`tengu_peppy_gosling`, `xDt`), both for remote sessions only.

### 2.2 On and off

| Gate | Claude Code | sxh |
|---|---|---|
| `autoCompactEnabled` setting (default true) | `Cg()` | `autoCompactOn`: session key `auto_compact`, settings `autoCompactEnabled`, `history.auto_compact` |
| `DISABLE_AUTO_COMPACT` | `mr()`: auto-compact off | sxh: same |
| `DISABLE_COMPACT` | `mr()`: auto-compact off **and** manual `/compact` refused; the hints drop "/compact" | sxh: same (`session.compact` answers `-32002 compact_disabled`) |
| Reactive compaction | `pba`: `!DISABLE_COMPACT && Cg()` | sxh: same |

### 2.3 Enforcement: compacting before the API refuses (COMPACT-02)

`G4o` (should auto-compact) returns false early when
`kU() && !f1e(model, window)`: `kU()` is true outside Claude Code's
remote sessions and `f1e` is "the window's source is not `auto`". The
`autocompact_state` frame states it: *"enforced: whether
threshold-triggered compaction will actually fire at threshold. False
when the worker defers to the API's prompt-too-long (reactive mode)"*,
computed as `!(kU() && !f1e(e,t))`. The status line then shows "N%
context used" instead of "N% until auto-compact".

So with a recognized model and no configured window, 2.1.337 never
compacts at 167k: it compacts when the API refuses the request
(experiment 1: a context of 198k sent without compaction; experiment 4:
compaction on the 400). With an unrecognized model or a configured
window it compacts at the threshold (experiments 2 and 3).

sxh: the same rule, the window source mapped as follows.

| sxh window source | Claude Code source | Enforced |
|---|---|---|
| `CLAUDE_CODE_AUTO_COMPACT_WINDOW` | `env` | yes |
| settings `autoCompactWindow` | `settings` | yes |
| sxh's `auto_compact_ratio` set (session or daemon) | (sxh only: the user asked for a threshold) | yes |
| `default` (the model is unknown: `history.default_context_window`, 1000000 by default as Claude Code's 1M for an unknown model) | `unknown-model` | yes, unless `CLAUDE_CODE_DISABLE_UNKNOWN_MODEL_WINDOW_ENFORCEMENT` |
| `provider`, `catalog`, `config` (the window is known) | `auto` | no: reactive |

The reactive path needs the provider's prompt-too-long error to be
recognized (section 5); sxh recognizes Anthropic's ("prompt is too
long", `request_too_large`) and the OpenAI-compatible ones
(`context_length_exceeded`, "maximum context length", "exceeds the
context window").

### 2.4 Token count (COMPACT-07)

`lp(messages)` (`sTt`): the usage of the last assistant response
(`input + cache_creation + cache_read + output`, `P$`) plus the estimate
of the messages after it; a compact boundary resets it to 0. The
estimate is 4 bytes per token (`_m`). Requests of the precompute and of
compaction itself are not counted.

sxh: the provider-reported size of the last request (input + cache
read + cache write) plus the estimated growth since. This branch adds
the response's output tokens to the base, as Claude Code's anchor
counts them (the estimated growth then starts after the response).

## 3. The cut point: rounds (COMPACT-08, COMPACT-09)

`zne(messages)` groups the conversation into rounds: a new round starts
at every assistant message whose `message.id` differs from the previous
assistant's (one API response, its tool calls included); user messages
and tool results join the round before them. The opening user messages
are round 0.

`W4o` (the compaction of the `reactive-compact` fork, used for the
threshold, reactive and manual compactions):

- fewer than 2 rounds: nothing to compact (`too_few_groups`);
- the last round is kept (`Wt = 1`; an experiment keeps one more small
  round, `bgd()`, off by default); the rounds before it are summarized;
- tool calls and their results never split: a round holds the response
  and the results of its calls; thinking blocks stay in their response;
- the summary request forks the conversation (same system prompt,
  tools and message prefix, `skipCacheWrite`, `maxTurns: 1`, the
  compaction prompt as the last user message).

What the summary request sees, from the captures:

| Trigger | Summary request | Kept after the summary |
|---|---|---|
| Threshold, mid-turn (experiment 3) | the whole conversation as sent, through the last tool results | the last round (the assistant's tool calls and their results) |
| Threshold, turn start (experiment 3) | the whole conversation through the last answer | the last answer and the new prompt |
| Reactive (experiment 4) | the summarized rounds only | the later rounds |
| Manual `/compact` (experiment 5) | the summarized rounds only | the last answer |

Then the summary message ("This session is being continued…") with the
note that "the messages after this summary are the most recent messages
from before compaction, kept verbatim".

sxh before sxh: everything before the running turn was
summarized and the running turn kept (or, with nothing before it, the
whole turn once it had a tool round). sxh now: the
rounds of Claude Code, over the conversation items (an assistant
message item and the tool calls of the same `response_id` are one
response); the summary request as in the table.

## 4. Manual and partial compaction (COMPACT-10, COMPACT-11)

| Item | Claude Code | sxh |
|---|---|---|
| `/compact [instructions]` | `W6r`/`uba`/`W4o` with `compactionRequestKind: "manual"`; instructions appended as "Additional Instructions:"; PreCompact hooks (trigger `manual`) may add instructions or block | `session.compact` (`instructions`), compaction turn; PreCompact/PostCompact hooks; keeps the last round |
| Summarize up to here | `Fld(direction "up_to")`: summarize `messages[0:i]`, keep `messages[i:]`; the request forks only the summarized part | `up_to_turn_id` (scope `up_to`): same range; fork when the range opens the conversation |
| Summarize from here | `Fld(direction "from")`: summarize `messages[i:]`, keep `messages[0:i]` (`keepsCachedPrefix`); the request forks the **whole** conversation with the "from" prompt (`zEd`: `JV` instead of `QV`, "Additional Instructions:" for the user's note) | `from_turn_id` (scope `from`): forks the whole conversation as Claude Code does |
| Prompt-too-long on the summary | partial: up to `Yne` head truncations (`Gyo`) | the transcript request drops its oldest part (`RenderTranscript`) |
| `DISABLE_COMPACT` | `/compact` refused | sxh: refused |

## 5. Reactive compaction (COMPACT-12, COMPACT-13)

When a main-loop request fails with prompt-too-long (Anthropic
`invalid_request_error` "prompt is too long: N tokens > M maximum",
`request_too_large`), `W6r` runs once for the request
(`hasAttempted`):

1. the gap `N − M` and `N` are read from the error (`UKe`, `mwa`);
2. the rounds' sizes are estimated (`Se`) and scaled to the server's
   count (`mn = (N − systemTokens) / Σ Se`);
3. the summary request must itself fit: it keeps the newest rounds
   whose size covers `gap / mn + promptTokens − lastRound`
   (`aNt`: counted from the newest; when that would keep all but one,
   half the rounds are kept instead);
4. the older rounds are summarized; on prompt-too-long of the summary
   request itself, more rounds move to the kept side (`bGs`, gap-guided
   step), then a last resort drops the oldest messages (`kmo`);
5. the request is sent again with the summary and the kept rounds.

A precomputed summary (section 7) ready at that moment is used instead
of a new request (`statusAtPTL`), the rows after it kept.

sxh before sxh: none (a prompt-too-long ended the turn). sxh
now: `agent.Hooks.OnPromptTooLong`, run by the loop when a provider
call fails with an error `providers.PromptTooLong` recognizes; the
history module compacts as above and the loop sends the request again
(once per model call). The same applies to OpenAI-compatible providers,
whose context-length errors carry the same numbers.

## 6. Tool result clearing and API context management (COMPACT-14, COMPACT-15)

### 6.1 Microcompaction

Every tool-result clearing path of 2.1.337 is behind a flag that is off
by default:

| Path | Function | Gate | What it would do |
|---|---|---|---|
| Context hint (first party, server asks the client to make room) | `Aad`, `ZSa`, `SMn` | `tengu_hazel_osprey` (false), first-party betas only, main thread | Replace the results of the compactable tools (`Aze`: Read, shells, Grep, Glob, WebFetch, WebSearch, Edit, Write) but the last `keepRecent = 5`, when that saves ≥ `M4r = 20000` tokens, with `[Old tool result content cleared]` (or the path of the saved output) |
| Server-side clearing after idle | `i4o`, `wto` | `tengu_jiggly_blossom` mode (`off`; `unknown` without the flag service, which does not start a clearing) and the context-management beta | `clear_tool_uses_20250919` edit after `minIdleSeconds = 3900`, keep 12 tool uses, clear at least 20000 tokens |
| Client-side cut after idle | `BXs`, `tool_results_cut` | same mode `on` | the same cut written into the transcript |

So no tool result is cleared in 2.1.337 by default, on any endpoint.
sxh clears none either (no change).

### 6.2 API context management

| Item | Claude Code | sxh |
|---|---|---|
| Beta `context-management-2025-06-27` | Added when `firstPartyCapabilityBetas` and the model supports it (`t0`: every model but `claude-3-*`); sent through a gateway too (captured) | sxh: on the Anthropic adapter, with thinking on |
| Body `context_management` | `wBo`: `{edits: [{type: "clear_thinking_20251015", keep: "all"}]}` when thinking is on, plus the clearing edit of 6.1 when it runs | sxh: the same edit when thinking is on |
| Refusal | "context_management: Extra inputs are not permitted": the beta is dropped (`sLt`) and the request sent again | sxh: same |
| OpenAI-compatible providers | (none) | nothing to send: the edit keeps thinking blocks, which these providers do not take back; the client-side equivalent of the clearing edits is the summary compaction of sections 2 to 5 |

## 7. Precomputed and idle compaction (COMPACT-16, COMPACT-17)

| Item | Claude Code | sxh |
|---|---|---|
| Setting | `precomputeCompactionEnabled` (default true) | same key |
| Arm point | `nro(eff) = min(eff − round(eff × 0.2), threshold)` (`OKe = 0.2`, `tengu_amber_rokovoko`), main thread also capped by `precomputeArmTokens` (flag settings); not armed when a configured window is below 200000 (`_ro`) | same, including the window rule |
| Not enforced (`auto`) | `_ro` still arms (`e ≥ U`); the summary is taken at the prompt-too-long (`statusAtPTL`) | sxh: the reactive path takes it |
| Idle | `idleCompaction` (default true), 1h cache, ≥ max(100000, `CLAUDE_CODE_IDLE_COMPACT_MIN_TOKENS` or 200000) | same (unchanged) |

## 8. After a compaction (COMPACT-18 to COMPACT-20)

`B2e` builds the attachments that follow the summary:

| Attachment | Claude Code | sxh |
|---|---|---|
| Files read | `Bzs`: the most recently read files (`readFileState` before the compaction), at most `hNt = 5`, each at most `J5 = 5000` tokens, `Azs = 50000` tokens in all; files whose content is in the kept messages, plan and memory files are skipped | sxh: the same, as `<system-reminder>` file attachments (Claude Code's post-compact file reference) |
| Read state | cleared (`clearForCompaction`); restored files count as read again | `ForgetFileReads`; re-records the restored files |
| Invoked skills | `Uzs`/`jzs`: skills loaded before, `KVe = 25000` tokens in all, `Pzs = 5000` each | invoked-skills notice; applies the budgets |
| Plan | `plan_file_reference`, `plan_mode` reminder in plan mode | plan reference notice (unchanged) |
| Background tasks | `task_status` of running agents and shells | unchanged (task notices) |
| Tool, agent, skill listings; environment; model | re-announced | prompt area (`worktree-agent-prompts2`) |
| Hooks | PreCompact (`ICt`, may block or add instructions), PostCompact (`zdo`), SessionStart with source `compact` (`sCe`) | PreCompact/PostCompact (EXT-01); SessionStart `compact` (hooks area) |

## 9. The summary request (COMPACT-21)

| Item | Claude Code | sxh |
|---|---|---|
| Model | the conversation's model (`g.model ?? loopModel`), fallback model on overload (`YVe`) | the session's model |
| Fork | `forkContextMessages`, `skipCacheWrite`, `skipTranscript`, `maxTurns: 1`, tools denied (`_Nt`) | `BuildForkSummaryRequest` (`Cache.SkipWrite`) when the range opens the conversation; else a plain transcript request |
| Max tokens | the model's output limit (32000 in the captures) | `history.summary_max_tokens` |
| No `<summary>` block | asked once more (`tengu_dapper_fountain`, default on) with the `JDa` paragraph, else an error "Failed to generate conversation summary - the model's reply has no <summary> block" | asked once more with the same paragraph; a second reply without a block is kept as the summary (owner decision 2026-12-08, `docs/differences-from-cc.md` §8) |
| Empty answer | error `empty_summary` | `ErrEmptySummary` |

## 10. Failures, breakers and the blocking limit (COMPACT-22, COMPACT-23)

| Item | Claude Code | sxh |
|---|---|---|
| Failure breaker | `G6r = 3` consecutive failed auto-compactions: no more attempts below the blocking limit for the query chain | same, per turn: reset by a successful compaction; a new turn starts afresh |
| Rapid refill breaker | `$io`: 3 consecutive compactions each within `< 3` turns of the previous one trip it | sxh: same |
| Blocking limit | when auto-compact is off or enforced compaction did not happen, a request at or over the blocking level is not sent: "Prompt is too long" (`K6`), "Context limit reached · /compact or /clear to continue" | sxh: the turn fails with "Prompt is too long"; the TUI shows Claude Code's line |
| Fixed prefix over the threshold | `nKs`: logged ("compaction cannot help"), compaction still runs | same: logged, the compaction runs |

## 11. Subagents (COMPACT-24)

The same `jJs`/`G4o` path runs in subagent loops (`querySource`
`agent:*`); the main-thread-only parts are the precompute arming
(`QH`), idle compaction and the post-compact listings. Excluded query
sources (`es`): prompt suggestion, away summary, agent summary, cache
warm, hook prompts, comparison forks, held turns.

sxh: the BeforeModelCall hook runs in every session, child sessions of
the Agent tool included; precompute and idle compaction are for main
sessions (unchanged).

## 12. The status line (COMPACT-05)

When the level is not `ok`:

- auto-compact on, enforced: "N% until auto-compact" (dim), "auto-compact
  next" at 0;
- auto-compact on, not enforced: "N% context used" (of the effective
  window);
- auto-compact off: "Context low (N% remaining) · /compact to free up
  space" (error colour; without the hint under `DISABLE_COMPACT`).

sxh: `session.context` gives `level`, `percent_left`,
`enforced`, `warn_at`, `blocking_limit`; the TUI shows the same line
in the footer.
