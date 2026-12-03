# Models, effort and usage

The models/usage area (`internal/usage`, provider adapters in
`internal/providers`) answers which models exist, lets a session switch
provider, model and reasoning effort, falls back to a second model when
a provider stays overloaded, and records the token usage and cost of
every model call. SDK helpers live in `pkg/client/models.go`.

Nothing here is estimated. Token figures come from the provider's usage
report. A cost exists only for models with a configured price list
(`priced: true`); a model without one is reported as unpriced, never as
free. Line counts exist only for edits whose delta is derivable.

## Capability strings

`runtime.capabilities.features` advertises:

| Feature | Meaning |
|---|---|
| `model_list` | `model.list` exists |
| `model_switch` | `session.configure {provider, model}` validates against the model list |
| `effort` | `session.configure {effort}` and `turn.submit {effort}` |
| `usage` | `session.usage`, `runtime.usage`, `usage.recorded.session_totals` |
| `cost` | prices from configuration; `cost_micro_usd` / `priced` fields |
| `model_fallback` | `fallback_model` configuration and the `model.fallback` event |
| `provider_base_url` | `model.list` `providers[].base_url` |
| `usage_stats` | `runtime.usage {stats: true, timezone?}` returns the Stats tab aggregate |
| `cost_basis` | `by_model[].cost_basis` / `multiplier` in `session.usage` and `runtime.usage`; `pricing.multiplier` in `model.list` |

`usage_events` (core) only says that `usage.recorded` is emitted.

## Methods

| Method | Params | Result | Role |
|---|---|---|---|
| `model.list` | `{session_id?}` | `ModelList` | observer |
| `session.usage` | `{session_id, include_children?}` | `SessionUsage` | observer |
| `runtime.usage` | `{since?}` | `RuntimeUsage` | observer |
| `session.configure` | `{session_id, provider?, model?, effort?, …}` | `Session` | controller (core method; this area validates the keys) |
| `turn.submit` | `{…, effort?}` | `Turn` | controller (core method; `effort` added here) |

### `model.list`

```json
{
  "default": {"provider": "openai", "model": "gpt-6-luna"},
  "effort_levels": ["low", "medium", "high", "xhigh", "max"],
  "providers": [
    {"name": "openai", "type": "openai", "default_model": "gpt-6-luna",
     "authoritative": true, "base_url": "https://api.openai.com/v1",
     "fallback_model": {"provider": "openai", "model": "gpt-6-mini"}}
  ],
  "models": [
    {"provider": "openai", "model": "gpt-6-luna", "display": "GPT-6 Luna",
     "context_window": 400000, "max_output": 128000,
     "supports_effort": true, "supports_thinking": true,
     "effort_levels": ["low", "medium", "high", "xhigh", "max"],
     "aliases": ["luna"], "priced": true,
     "pricing": {"input_per_mtok": 1.25, "output_per_mtok": 10,
                 "cache_read_per_mtok": 0.125, "cache_write_per_mtok": 1.25},
     "source": "config", "default": true}
  ],
  "session": {"provider": "openai", "model": "gpt-6-luna", "configured": "luna",
              "effort": "high", "effort_applies": true,
              "context_window": 400000, "max_output": 128000, "priced": true}
}
```

- `models` is ordered by provider name, then configured entries (in
  configuration order), then discovered ones (by id), then the
  provider's default model when nothing else names it.
- `source`: `config` (a `models[]` entry), `discovery` (listed by the
  endpoint only) or `default` (the provider's single `model`).
- Unknown figures (`display`, `context_window`, `max_output`) are
  omitted. Discovery fills them for configured entries that leave them
  unset.
- `default: true` marks each provider's default model.
- `providers[].base_url`: the endpoint the adapter calls: the configured
  `base_url`, else the adapter default (`https://api.openai.com/v1`,
  `https://api.anthropic.com`), with user info, query and fragment
  removed so no credential reaches a client; omitted for `fake`.
- `providers[].authoritative`: the provider's list is complete
  (configured entries or a successful discovery). Only then does
  `session.configure` reject model names that are not listed. A
  provider with just its single default model accepts any name.
- `session` is present when `session_id` was given (not found:
  -32001). It is what the session's next model call uses: `model` is
  the canonical id (aliases resolved; `configured` is the raw setting
  when it was an alias), `effort` the effective effort (CFG-10, below)
  with `effort_source` (`env`, `session`, `model_settings`,
  `settings` or `default`), `effort_cap` the applicable
  `maxEffortLevel` and `effort_capped: true` when the level was
  lowered to it; `effort_applies: false` means the model takes no
  effort (it is then not sent). It does not include a pending per-turn
  override.

### Effort precedence and caps (CFG-10)

The daemon resolves the effort of every model call, highest first:

1. a per-turn override (`turn.submit {effort}`, the `ultrathink` keyword);
2. `SXH_EFFORT_LEVEL` in the daemon's environment (Claude Code:
   `CLAUDE_CODE_EFFORT_LEVEL`);
3. the session pick (`session.configure {effort}`: `/effort`, `--effort`);
4. the saved per-model default `modelSettings.<model>.effortLevel`
   (the model's configured name or canonical id; highest scope first);
5. the saved global default `effortLevel`;
6. the model's default (nothing sent).

The cap clamps every level above it: `maxEffortLevel`, or within one
settings file `modelSettings.<model>.maxEffortLevel` in its place
(`max` exempts the model in that file); across files the lowest cap
wins. A managed file is the organization cap. The model's own default
level is not known to the daemon, so a cap does not change a call that
sends no effort.

### `session.configure` keys

| Key | Values | Validation (all -32602) |
|---|---|---|
| `provider` | a configured provider name, `""` = daemon default | must exist. If the call does not also set `model` and the session has a model configured, that model must exist on the new provider (set both, or clear `model`). |
| `model` | a model id or alias, `""` = the provider's default | must be listed for the effective provider when its list is authoritative; at most 256 bytes, no control characters |
| `effort` | `low`, `medium`, `high`, `xhigh`, `max`, `""` = provider default | must be a registered level (areas can add levels) |

Changes apply from the session's next model call, including the next
call of a turn that is already running. They emit the core
`session.config_changed` event. Effort is accepted for every model;
for a model with `supports_effort: false` it is not sent.

`model` takes a bare id or alias; the provider is a separate key. A
client that accepts `provider/model` input (the TUI's `/model`) splits
it at the first `/` only when the prefix is a provider name listed in
`model.list.providers`, and otherwise sends the whole string as `model`
(gateway ids such as `openai/gpt-4o` contain slashes).

### No provider configured

A daemon started without any model provider (no provider in its
configuration and neither `ANTHROPIC_API_KEY` nor `OPENAI_API_KEY`, see
docs/configuration.md) reports a single placeholder provider:

```json
{"default": {"provider": "unconfigured", "model": "unconfigured"},
 "providers": [{"name": "unconfigured", "type": "unconfigured",
                "default_model": "unconfigured", "authoritative": false}]}
```

Clients detect the state from `providers[].type == "unconfigured"` on
the default provider and tell the user how to configure one. In this
state `turn.submit` (and every other entry that would start a model
call) fails with `-32002 conflict` and a message that names the two
variables and the configuration file; no turn is created. Everything
else (sessions, history, events) works. No capability string or extra
method is involved.


### `turn.submit {effort}`

`effort` overrides the session effort for this turn only. It is stored
as turn metadata `effort` (visible in `Turn.metadata`) and applies to
every model call of the turn. An unknown level fails with -32602. The
TUI maps the `ultrathink` keyword to `effort: "xhigh"` (as Claude Code
does), unless the session is already at `xhigh` or `max` or the model
does not list `xhigh`.

### `session.usage`

```json
{
  "session_id": "ses_…",
  "totals": {"input": 1200, "output": 340, "cache_read": 5000, "cache_write": 0,
             "cost_micro_usd": 9150, "priced": true, "api_ms": 4210, "requests": 3},
  "by_model": [{"provider": "openai", "model": "gpt-6-luna", "input": 1200, …}],
  "by_turn": [{"turn_id": "turn_…", "session_id": "ses_…", "at": "2026-12-02T10:00:00Z", "input": 400, …}],
  "wall_ms": 9800,
  "api_ms": 4210,
  "lines_added": 12, "lines_removed": 3, "lines_partial": true,
  "include_children": false
}
```

`UsageTotals` (in `totals`, `by_model[]`, `by_turn[]`, and the
`session_totals` of `usage.recorded`):

| Field | Meaning |
|---|---|
| `input`, `output`, `cache_read`, `cache_write` | tokens; the four are disjoint, so the prompt size of a call is `input + cache_read + cache_write` |
| `cost_micro_usd` | cost of the priced requests in micro-USD (1e-6 USD); omitted when no request was priced |
| `priced` | every request was priced (the cost is complete) |
| `unpriced_requests` | requests without a price list (omitted when 0) |
| `api_ms` | time spent in model calls (request to end of stream, successful attempt) |
| `requests` | completed model calls that reported usage |

Each `by_model[]` row also carries its **cost basis** (SESS-27):
`cost_basis` is `configured` (every request priced from the config price
table), `partial` (some requests were recorded while the model had no
price) or `unpriced` (none: `cost_micro_usd` is omitted, never 0), and
`multiplier` is the model's configured price multiplier when one applies
(omitted when 1). The same rows appear in `runtime.usage`.

- `wall_ms` is the sum of the session's own turn wall times (start to
  completion; a running turn counts up to now).
- `by_turn` holds the latest 500 turns, oldest first.
- `lines_added` / `lines_removed` are present only when at least one
  file edit with a derivable delta was recorded: `edit_file` without
  `replace_all` (the delta between `old_string` and `new_string`).
  `lines_partial: true` means other successful writes happened whose
  counts are unknown (`write_file`, `edit_file` with `replace_all`).
  Writes by shell commands are not counted.
- `include_children: true` rolls the usage of the sessions spawned by
  this one (subagents, transitively through `parent_session_id`; forks
  are independent conversations and excluded) into
  every figure except `wall_ms` (children run inside the parent's
  turns). `children` lists those session ids.
- Not found: -32001.

### `runtime.usage`

`{since?}`: an RFC 3339 timestamp or a positive duration back from now
(`"24h"`, `"7d"`); omitted = all history. Invalid: -32602.

```json
{"since": "2026-12-01T10:00:00Z", "totals": {…UsageTotals}, "by_model": […], "sessions": 4}
```

`sessions` counts the sessions with at least one recorded call.

**Stats** (feature `usage_stats`, SESS-24). `{since?, stats: true,
timezone?}` adds `stats`, the activity aggregate of the Stats tab.
`timezone` is an IANA name (default `UTC`; unknown: -32602) that sets
the calendar days and hours. Tokens count input, output, cache reads and
cache writes. Usage records are folded from 15-minute slots, so zones
with a 30 or 45 minute offset land on the right day. The figures cover
every session on the daemon (the Unix socket is per user, so these are
the principal's sessions).

```json
"stats": {
  "timezone": "Europe/Paris",
  "days": [{"date": "2026-12-01", "input": 1200, "output": 300, "cache_read": 9000,
            "cache_write": 0, "tokens": 10500, "requests": 4, "sessions": 2,
            "by_model": [{"provider": "openai", "model": "gpt-6-luna", "tokens": 10500}]}],
  "hours": [0, 0, …, 4, …],          // 24 request counts, hour of day
  "total_tokens": 10500, "sessions": 2,
  "active_days": 1, "range_days": 7,
  "current_streak": 1, "longest_streak": 1,
  "favorite_model": {"provider": "openai", "model": "gpt-6-luna", "tokens": 10500},
  "most_active_day": {"date": "2026-12-01", "tokens": 10500},
  "peak_hour": 14,
  "longest_session": {"session_id": "ses_…", "duration_ms": 5400000}
}
```

- `days` lists active days only, oldest first; `by_model` is sorted by
  tokens, largest first.
- `range_days` counts the days of the range, today included: from
  `since`, else from the first active day (`Active days N/M` is
  `active_days`/`range_days`).
- `current_streak` counts consecutive active days ending today, or
  ending yesterday while today has no activity yet; `longest_streak` is
  the longest run in the range.
- `favorite_model`, `most_active_day`, `peak_hour` and `longest_session`
  are omitted when nothing was recorded. `longest_session` is the span
  between a session's first and last model call in the range.
Usage rows belong to their session: `session.delete` removes them, so
runtime totals cover the sessions that still exist (archived ones
included).

## Events

| Type | Kind | Payload |
|---|---|---|
| `usage.recorded` | durable | core fields `{turn_id, item_id, iteration, provider, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, duration_ms, stop_reason}` plus `priced`, `cost_micro_usd` (priced calls only) and `session_totals` (`UsageTotals` of the session including this call; children excluded) |
| `model.fallback` | durable | `{turn_id, iteration, from: {provider, model}, to: {provider, model}, reason, error_kind}` |

- `usage.recorded` is emitted once per model call that reported usage.
  The usage row is written in the same transaction as the event, so
  `session.usage` and `session_totals` always agree with the event log.
  `provider` and `model` name the model that actually answered (the
  fallback model after a switch) and `model` is the canonical id.
- `model.fallback` is emitted once per turn, when the primary model has
  answered overloaded or unavailable (HTTP 503/529, Anthropic
  `overloaded_error`) on two consecutive attempts of a call. The rest of
  the turn uses the fallback; the next turn tries the primary again.
  `error_kind` is the provider error kind (`overloaded`).

## Configuration

```json
{"providers": {"default": "openai", "registry": {
  "openai": {
    "type": "openai", "model": "gpt-6-luna",
    "base_url": "http://localhost:4000/v1", "api_key_env": "OPENAI_API_KEY",
    "discover_models": true, "discovery_timeout": "3s",
    "fallback_model": "gpt-6-mini",
    "effort_map": {"max": "xhigh"},
    "models": [
      {"id": "gpt-6-luna", "display": "GPT-6 Luna", "aliases": ["luna"],
       "context_window": 400000, "max_output": 128000,
       "supports_effort": true, "supports_thinking": true,
       "pricing": {"input_per_mtok": 1.25, "output_per_mtok": 10,
                   "cache_read_per_mtok": 0.125}}
    ]
  }
}}}
```

| Key (`providers.registry.<name>.`) | Meaning |
|---|---|
| `models[]` | `{id, display?, context_window?, max_output?, supports_effort?, supports_thinking?, thinking_mode?, pricing?, aliases?}`. Ids and aliases are unique per provider. |
| `models[].supports_effort`, `supports_thinking` | unset: derived from the id (Claude 3.7+ and OpenAI o-series/gpt-5+ take effort) |
| `models[].thinking_mode` | Anthropic only: `adaptive` (`thinking:{type:"adaptive"}` plus `output_config.effort`; current models) or `budget` (`thinking:{type:"enabled", budget_tokens}`; Claude 3.7 to the 4.5 generation). Unset: derived from the id. |
| `models[].pricing` | `{input_per_mtok, output_per_mtok, cache_read_per_mtok?, cache_write_per_mtok?, multiplier?}` in USD per million tokens. Unset cache prices are charged at the input price. `multiplier` (positive, default 1) scales every rate, for contracted or discounted prices; `model.list` reports it in `pricing.multiplier` and usage rows in `by_model[].multiplier`. Without `pricing` the model is unpriced. |
| `fallback_model` | a model id or alias of this provider, or `"<provider>/<model>"`; must differ from the default model |
| `discover_models` | list further models from `GET <base_url>/models` (openai) or `GET <base_url>/v1/models` (anthropic); cached for 10 minutes, a failed fetch is retried after a minute, each fetch bounded by `discovery_timeout` (default 3s). `max_input_tokens`/`context_length` and `max_output_tokens`/`max_tokens` fill `context_window` and `max_output`. |
| `effort_map` | rewrites levels before they reach the adapter, e.g. `{"xhigh": "high"}` for an endpoint that rejects `xhigh`; a level mapped to `""` sends no effort |

### Effort on the wire

| Adapter | Mapping |
|---|---|
| OpenAI-compatible | `reasoning_effort`: `low`, `medium`, `high`, `xhigh` pass through; `max` becomes `xhigh` |
| Anthropic, adaptive models | `thinking: {type: "adaptive", display: "summarized"}`, `output_config: {effort: <level>}`; `temperature` is dropped |
| Anthropic, budget models | `thinking: {type: "enabled", budget_tokens}` with budgets low 2048, medium 8192, high 16384, xhigh 32768, max 60000; `max_tokens` is raised above the budget; signed thinking blocks are replayed with tool results (kept in memory: after a daemon restart a continued tool loop runs that one call without thinking rather than failing) |

Reasoning text streams as the core ephemeral `agent.thinking` event
(OpenAI-compatible `reasoning_content`/`reasoning`, Anthropic
`thinking_delta`).
