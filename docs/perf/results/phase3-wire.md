# Phase 3, stream P3-WIRE: results

Requirements PERF-WIRE-15 and PERF-WIRE-17 ([PRD-02](../prd-02-wire.md));
study: [research/wire.md](../research/wire.md); earlier phases:
[phase1-wire.md](phase1-wire.md), [phase2-wire.md](phase2-wire.md).
Measured on 2026-12-17 on the shared study machine (8 vCPUs, load
average 1.4 to 22 during the runs). "Before" is dev 94fe0319 (v0.1.98
plus the phase-3 plan) run with the same commands. Counts and bytes are
the primary evidence; every guard below counts, none times.

## Results per requirement

| Requirement | Metric | Before | After | Budget |
|---|---|---|---|---|
| PERF-WIRE-15 | non-delta RPCs the TUI makes for one turn (`TestTUIRPCCountGuard`, deterministic) | 4: `model.list`, `session.context`, `session.presence`, `turn.submit` | **2**: `session.presence` (the keypress report), `turn.submit`; budget lowered to 2 | ≤ 3 |
| PERF-WIRE-15 | `session.context` reads per model call (TUI) | 1 (debounced 150 ms, PERF-WIRE-06) | **0**: the daemon pushes `context.changed` 150 ms after the call | pushed |
| PERF-WIRE-15 | bytes for the context level after a model call (test session, no MCP) | one request and a 1,468 B answer (the whole report: breakdown, skills, agents, MCP tools; grows with them) | no request; a 308 B event payload (the level fields only) | — |
| PERF-WIRE-15 | pushed value vs `session.context` (`TestContextChangedPushEqualsSessionContext`) | n/a | every pushed member equals `session.context`'s member of the same name | equal |
| PERF-WIRE-15 | daemon work for clients that do not ask (headless `sxh -p`, SDK users, old TUIs) | n/a | none: the level is worked out only while a subscription accepted `context.changed`, and sent only to those | none |
| PERF-WIRE-17 | change events of one turn (daemon test and TUI guard) | `settings.changed` 0, `extensions.reloaded` 0, `session.updated` 3 (ACTIVE, plan slug, IDLE: each a real change) | same; guarded per type (`turnEventBudget`) | only real changes |
| PERF-WIRE-17 | spurious refetch per turn caused by a change event | `turn.started` (a session change) made /fast's hook fetch `model.list` again, though provider and model had not changed since the attach read it | **none**: the hook remembers the provider/model of every `model.list` request | none |
| — | start-up RPCs (`TestTUIRPCCountGuard`) | 28 | 28 (P3-BOOT's `session.open`) | ≤ 3 (P3-BOOT) |

Screens: no golden or capture changes (the pushed level is the value
the read answered, applied by the same code path).

## What changed

- **Optional events** (`internal/events/subscription/accept.go`): a
  subscription can accept optional event names
  (`Subscription.Accept`); `Bus.Wants(session, name)` tells whether a
  live subscription of the session wants one, and
  `Bus.PublishAccepted` delivers only to those (never to subscriptions
  that did not ask, nor to the cross-session taps).
  `events.subscribe {accept: ["context.changed"]}` sets it
  (`internal/server/subscribe.go`, `derived.go`); feature
  `context_changed_event` in `runtime.capabilities`.
- **The push** (`internal/history/context_push.go`): a listener of
  `usage.recorded` and `session.compacted` arms, while a subscription
  wants it, one push per session 150 ms later (`ContextPushDebounce`,
  the TUI's own debounce of the read it replaces: marks within the
  window make one push); the push computes `session.context` through
  the same cached path (`Module.Context`, PERF-DMN-10) and publishes
  `context.changed` with `LevelOf(report)`: `session_id, provider,
  model, context_window, effective_window, threshold, auto_compact,
  enforced, compact_disabled?, level, percent_left, warn_at,
  blocking_limit, context_tokens, last_input_tokens?`. Ephemeral (never
  stored, no sequence); `internal/domain/event/context.go`;
  `EventService.Wants` / `Optional` in `internal/application/derived.go`.
- **SDK** (`pkg/client`): `Options.ContextEvents` adds
  `"context.changed"` to `events.subscribe`'s `accept`;
  `FeatureContextChangedEvent`, `EventContextChanged`, `ContextLevel`.
- **TUI**: the link dials with `ContextEvents: true`
  (`internal/tui/daemonlink/client.go`, three dial sites). With the
  feature, a model call's usage no longer arms the debounced read
  (`cmd_contextwarn.go`); an event hook applies `context.changed` as a
  read's answer (`applyContextPressure`: the footer's level and the
  resume size check). The attach still reads `session.context` once.
  Stale answers: a read issued before the latest push is dropped when
  it answers (the push is newer), as `freshAsync` drops an answer an
  event overtook. Old daemons (no feature): the debounced read, as
  before.
- **PERF-WIRE-17**: a turn's change events were counted (daemon:
  every event a subscription gets; TUI: every event batch the link
  delivers). A turn emits no `settings.changed` and no
  `extensions.reloaded` (both are already fingerprint-checked:
  `settings` reports a change only when a file changed,
  `checkSkillSession` only when the skill or command list changed), and
  each `session.updated` carries a real change. The one spurious effect
  was client-side: `/fast`'s change hook took the first session change
  after the attach (the turn's `turn.started`) for a model change and
  fetched `model.list` again. `loadModels` now records the provider and
  model it asks for (`cmd_model.go`), so the hook fetches only when
  they change.

## Decisions taken (owner away)

- **Opt-in per subscription, not pushed to every client.** The level
  costs a `session.context` computation (one of the daemon's slowest
  reads, W1/W2); pushing it to subscriptions that do not use it
  (`sxh -p`, SDK users) would add that work to every model call. Old
  clients never see the event.
- **Ephemeral, not durable.** O-DMN-1 keeps durable writes immediate;
  a derived figure is not history. A client that reconnects reads
  `session.context` at attach, as before.
- **Same triggers and debounce as the read it replaces** (usage,
  compaction; 150 ms, owner decision: Claude Code refreshes its figures
  after each model call): the footer and the warning change at the same
  moments as before.
- **`session.presence` stays.** It is the terminal's keypress and focus
  report (Claude Code's presence check for PushNotification), not
  derived state; folding it into `turn.submit` would delay the first
  keypress report of a prompt and could change when a push
  notification is sent. 2 RPCs per turn meet the ≤ 3 budget.

## Found (not in the PRD)

- The PRD's `settings.get {keys}` and `etag` / `if_none_match` parts of
  PERF-WIRE-15 (bytes of start-up reads) were not needed for the turn
  budget: no settings, commands, models or capabilities read happens
  per turn any more. They concern start-up reads (P3-BOOT's
  `session.open`).
- Turn counts (fake provider, one model call): `message.created` 7
  (user prompt, 5 `api_system` items, answer), `checkpoint.taken` 2,
  `skills.listed` 1 (first turn only), `session.updated` 3.

- `TestContextCachedEqualsFresh` (internal/history) fails about half
  the time on this loaded machine at its last step ("in a fork": a
  skill's `source` is `project` in the cached report and missing in the
  fresh one): 2 of 4 runs fail on dev 94fe0319 without this stream's
  change too (1 of 4 and 2 of 3 with it). Not caused here; it belongs to the
  owner of the extension view's skill sources (P1-STATE / PERF-DMN-10).

## How each was measured

```sh
go test ./internal/tui/app -run 'TestTUIRPCCountGuard|TestContextChangedPushReplacesRead|TestContextRefreshDebouncedPerModelCall' -v
go test ./internal/server -run TestContextChangedPushEqualsSessionContext -v
go test ./internal/events/subscription -run TestOptionalEventReachesOnlyAcceptingSubscriptions
```
