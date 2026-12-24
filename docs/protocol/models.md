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
| `model_fallback` | `fallback_model` configuration, the `fallbackModel` setting (and `--fallback-model`) and the `model.fallback` event with `notice` and `fallback_reason` |
| `model_default_effort` | `model.list` `models[].default_effort`: the level a call reasons at when no effort is chosen |
| `effort_source` | `model.list {session_id}` `session.effort_level` and `session.effort_source` |
| `api_key_fingerprint` | `model.list {session_id}` `session.key_fingerprint` and `session.key_fingerprint_at_start`; `session.configure {config: {api_key_fp: ""}}` clears the record |
| `per_turn_effort` | `model.list {session_id}` `session.per_turn_effort`: the session's model calls state their effort per turn (an anthropic provider, a model that takes a mid-conversation system message, `CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS` unset; Claude Code's per-turn-control). `sxh -p` writes it as system/init `per_turn_effort_active` |
| `model_picker` | `model.list` with `session_id` applies the session's `availableModels`, `deniedModels` and `modelPicker` settings and returns `picker` |
| `provider_base_url` | `model.list` `providers[].base_url` |
| `usage_stats` | `runtime.usage {stats: true, timezone?}` returns the Stats tab aggregate |
| `model_refresh` | `model.list {refresh, provider}` fetches the endpoint listings again; `providers[].discovery`, `allowed_models`, `auth` |
| `model_ref` | `session.configure {model}` takes `provider/model`, `provider/`, and an id or alias of any provider |
| `fast_mode` | `session.fast_mode`, the `fast_mode` session key and Request speed per provider (below, "Fast mode") |
| `cost_basis` | `by_model[].cost_basis` / `multiplier` in `session.usage` and `runtime.usage`; `pricing.multiplier` in `model.list` |
| `prompt_cache_state` | `prompt_cache` in `usage.recorded` and `session.usage`: the conversation's prompt-cache state (below, "Prompt cache state") |
| `rate_limits` | `rate_limits` in `usage.recorded`, `session.usage` and `runtime.usage`: the windows the providers report in their rate-limit headers |
| `usage_default_max_tokens` | `by_model[].default_max_tokens` in `session.usage`: the model's default output limit |
| `usage_until_turn` | `until_turn` of `session.usage`: the report as of the end of one of the session's turns |
| `model_aliases` | Claude Code's model aliases (`sonnet`, `opus`, `haiku`, `fable`, `best`, `sonnet[1m]`, `opus[1m]`, `fable[1m]`, `haiku[1m]`, `opusplan`, `opusplan[1m]`, `default`) resolve on an anthropic provider as Claude Code 2.1.351 resolves them; `model.list` lists the family rows (`source: "alias"`, `resolved`) and reports `session.configured` for any chosen model (below, "Claude Code's model aliases") |
| `usage_attribution` | `runtime.usage {attribution: true, session_id?}` returns `attribution`: what contributed to the usage, by behaviour, skill, agent type, plugin, MCP server and schedule |
| `usage_web_search` | `web_search_requests` in `UsageTotals` and in `usage.recorded` |
| `usage_safety_stops` | `safety_stops` in `UsageTotals`: the responses the model's safeguards stopped |
| `prompt_cache` | `cache_write_1h_tokens` in `usage.recorded`, priced by `pricing.cache_write_1h_per_mtok` |
| `session_fast_mode_state` | `model.list {session_id}` `session.fast_mode_state` and `fast_mode_disabled_reason` (below, "Fast mode") |
| `fast_mode_price` | `model.list {session_id}` `session.fast_price`: the words for the price of fast output (below, "Fast mode") |

The area also registers `model_notice` ([settings](settings.md)) and
`api_system_items` ([protocol](../protocol.md)).

`usage_events` (core) only says that `usage.recorded` is emitted.

## Methods

| Method | Params | Result | Role |
|---|---|---|---|
| `model.list` | `{session_id?, refresh?, provider?}` | `ModelList` | observer |
| `session.usage` | `{session_id, include_children?, until_turn?}` | `SessionUsage` | observer |
| `runtime.usage` | `{since?, stats?, timezone?, attribution?, session_id?}` | `RuntimeUsage` | observer |
| `session.fast_mode` | `{session_id, mode}` | below, "Fast mode" | controller |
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
     "effort_levels": ["low", "medium", "high", "xhigh", "max"], "default_effort": "medium",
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
- `assumed_context_window` (session model only): the window the daemon
  works with when the model's is not known (the configured default);
  clients name it in their unknown-model warning.
- Unknown figures (`display`, `context_window`, `max_output`) are
  omitted. Discovery fills them for configured entries that leave them
  unset.
- `default: true` marks each provider's default model.
- `pricing.cache_write_1h_per_mtok`: the price of cache writes with the
  one-hour lifetime; omitted when it is the five-minute price.
- `rejects_disabled_thinking` (feature `thinking_toggle`): the model
  cannot turn thinking off; omitted when false.
- `effort_cost_index`: the relative cost of each effort level, when the
  model's configuration gives it (`effortCostIndex`); `max_effort`
  (with `session_id` only): the ceiling the session's `maxEffortLevel`
  setting puts on the model.
- `providers[].base_url`: the endpoint the adapter calls: the configured
  `base_url`, else the adapter default (`https://api.openai.com/v1`,
  `https://api.anthropic.com`), with user info, query and fragment
  removed so no credential reaches a client; omitted for `fake`.
- `providers[].authoritative`: the provider's list is complete
  (configured entries, a successful discovery or an allow list). Only then does
  `session.configure` reject model names that are not listed. A
  provider with just its single default model accepts any name.
- `refresh: true` (feature `model_refresh`) fetches the listing of every
  provider that discovers its models again before answering, whatever
  the age of the listing in memory; `provider` limits the fetch to one
  provider (unknown name: -32602). The call waits up to 15 s for the
  fetches. A fetch that fails keeps the previous listing; the failure
  is in `providers[].discovery.error`. Without `refresh` a listing is
  served from memory (and from `<dataDir>/cache/models/<provider>.json`
  after a daemon restart) and fetched again in the background once it
  is older than the provider's `discoveryTtl`.
- `providers[].discovery` (only for a provider with `discoverModels`):
  `state` is `ok` (a listing younger than its time to live), `stale`
  (an older one, being refreshed), `failed` (none; `error` says why)
  or `pending` (not fetched yet); `fetched_at` is the RFC 3339 time of
  the listing in use; `error` is the last fetch error, also beside a
  listing that is still served.
- `providers[].allowed_models`: the provider's allow list (ids and `*`
  `?` patterns) when it has one. Models outside it are neither listed
  nor accepted, and the list is then authoritative.
- `providers[].auth`: where the provider's credentials come from:
  `env` (`apiKeyEnv`), `helper` (`apiKeyHelper`), `headers` (an
  authorization header), `stored` (a key stored with `sxh auth set`, no
  other source) or absent. Never the credentials.
- `providers[].key_problem` and `key_hint` (feature `restart_env`):
  `missing` when the provider has no key anywhere (none in the
  daemon's environment or the asking session's settings `env`, no
  helper, none stored, no authorization header), `rejected` when its
  last model listing was answered 401 or 403; `key_hint` is the line
  `/model` shows, with the fix (`sxh auth set <provider>`, or export the
  variable and `sxh daemon restart`). Absent otherwise.
  `providers[].auth_env` names the variable of an `env` provider
  (`ANTHROPIC_API_KEY` by default); `sxh -p` reports it as Claude
  Code's `apiKeySource`.
- `providers[].default_model` of a provider that names no model is the
  first model it lists (empty until its first listing arrives).
- `session` is present when `session_id` was given (not found:
  -32001). It is what the session's next model call uses (the session's
  own configuration, else the `model` of its settings files, else the
  daemon's default): `model` is
  the canonical id (aliases resolved; `configured` is the raw setting
  when it was an alias or, feature `model_aliases`, whenever the model
  was chosen rather than the provider's default), `effort` the configured session effort, and
  `effort_applies: false` means the model takes no effort (it is then
  not sent). It does not include a pending per-turn override.
  `effort_level` (feature `effort_source`) is the level the session's
  calls use after every source and the `maxEffortLevel` cap (absent: the
  model's default) and `effort_source` where it comes from: `env`
  (`CLAUDE_CODE_EFFORT_LEVEL`), `session` (`/effort`, `--effort`),
  `model_setting` (`modelSettings.<model>.effortLevel`), `setting`
  (`effortLevel`), `cap` (clamped by `maxEffortLevel`) or `locked`
  (`lockedEffortLevel` of the managed settings, which wins over every
  other source).
  `effort_env` is the value of `CLAUDE_CODE_EFFORT_LEVEL` in the
  session's environment when it sets the effort (a level, `auto` or
  `unset`; any other value is ignored and absent), over `effort`, and
  `effort_env_level` the level it means (`auto` for the model's
  default).
  `key_fingerprint` and `key_fingerprint_at_start` (feature
  `api_key_fingerprint`) are short salted hashes (12 hex digits, never
  the key) of the API key the session's provider sends now and of the
  one its first turn used; either is absent when the key does not come
  from an environment variable. Print mode refuses to resume a session
  whose two fingerprints differ unless `--allow-account-switch` is
  given; it then clears the record (`session.configure` with
  `config.api_key_fp: ""`, the only value a client may set) so the next
  turn records the current key.

#### `picker` and the model settings

- `default_effort` (feature `model_default_effort`) is the level a call
  to the model reasons at when neither the session, the turn nor the
  settings choose one: `high` for Anthropic models with adaptive
  thinking (the API's default), `medium` for OpenAI-compatible reasoning
  models (`reasoning_effort`); absent when the provider's default is not
  known. Clients mark it "(default)" in their effort control, as Claude
  Code's `/model` does.

With `session_id`, `model.list` follows the session's settings as Claude
Code's `/model` picker does (feature `model_picker`): models that
`availableModels` / `deniedModels` do not allow are left out (the default
model stays unless `enforceAvailableModels`; `default` is the
default model those settings give), and the `modelPicker`
setting (honoured from the managed, flag and user settings; the highest
source that sets it wins whole) adds its rows:

```json
"picker": {
  "replace_built_in": false,
  "options": [
    {"model": "fast", "provider": "work", "resolved": "gpt-6-luna",
     "label": "Fast", "description": "Everyday work", "behaves_as": "sonnet"}
  ]
}
```

- `options` are the rows in order: `model` as written in the setting,
  `provider` and `resolved` the model it names (aliases and
  `provider/model` resolved), `label`, `description` and `behaves_as` as
  given. Rows whose model the settings do not allow are left out.
- `models` already reflects the rows: each is listed after the provider
  models (a provider model a row names is listed once, as the row) with
  `display` set to the label, `description`, `behaves_as` and
  `source: "picker"`. With `replace_built_in: true`
  (`replaceBuiltInOptions`) only the default model and the rows are
  listed.
- `picker` is absent when the setting is not set.

#### Claude Code's model aliases

Feature `model_aliases`. On a provider of type `anthropic`, every
place that names a model
(`session.configure {model}`, `--model`, the `model` setting,
`ANTHROPIC_MODEL`, `fallbackModel`, an agent's `model`) takes Claude
Code 2.1.354's aliases, and the request names the model id:

| Alias | Model |
|---|---|
| `opus`, `sonnet`, `haiku`, `fable` | `ANTHROPIC_DEFAULT_<FAMILY>_MODEL`, else `claude-opus-5-6`, `claude-sonnet-5-6`, `claude-haiku-5-5`, `claude-fable-5-2` |
| `best` | `opus` |
| `<family>[1m]` | the family's model with the 1M window (below) |
| `default` | the provider's default model; for the provider sxh sets up from the environment, Claude Code's `opus[1m]` |
| `opusplan` | `opus[1m]` in plan mode, `sonnet` otherwise |
| `opusplan[1m]` | `opus[1m]` in plan mode, `sonnet[1m]` otherwise |
| `haiku` in plan mode | `sonnet` (`haiku[1m]` stays) |

Names are matched without regard to case. A model id with the `[1m]`
tag (`claude-opus-4-6[1m]`, `x-opus[1m]`) is sent without it and with
the `context-1m-2025-08-07` beta, unless the model's window is 1M
already (the 5.5 and 5.6 models: `sonnet[1m]` sends `claude-sonnet-5-6` alone).
A family alias a provider's models declare (`models[].aliases`:
`opus`, `sonnet`, `haiku`, `fable`) is that model, on any provider: its
`opus` and `sonnet` serve `best`, `opusplan` and the `[1m]` forms (the
id as declared, no tag). On an `anthropic` provider a family it does
not declare is Claude Code's. Other provider types keep their own model
names.

`model.list` gives an `anthropic` provider whose models declare none
of the family aliases Claude Code's /model rows first, in
its order (Opus, Fable, Sonnet, Haiku), and leaves out the row of the
default model they stand for:

```json
{"provider": "anthropic", "model": "sonnet", "resolved": "claude-sonnet-5-6",
 "source": "alias", "display": "Sonnet",
 "description": "Sonnet 5.6 · Most efficient for simpler tasks", "aliases": ["sonnet"], ...}
```

`model` is the alias (what a client sends to choose the row), `resolved`
the id it stands for now, `display` and `description` the row's text:
a model pinned by `ANTHROPIC_DEFAULT_<FAMILY>_MODEL` is named by its
Claude name and "Custom Sonnet model (claude-sonnet-4-6)", or by its id
and "Custom Opus model"; `ANTHROPIC_DEFAULT_<FAMILY>_MODEL_NAME` and
`_DESCRIPTION` replace them. The capabilities are the resolved model's.
`session.configured` is the raw model setting whenever the session's
model was chosen (by the session, `ANTHROPIC_MODEL` or the settings),
an alias or an id, and absent when the session runs the provider's
default.

### `session.configure` keys

| Key | Values | Validation (all -32602) |
|---|---|---|
| `provider` | a configured provider name, `""` = daemon default | must exist. If the call does not also set `model` and the session has a model configured, that model must exist on the new provider (set both, or clear `model`). |
| `model` | a model reference (below), `""` = the provider's default | the model must be listed for its provider when that provider's list is authoritative; at most 256 bytes, no control characters |
| `effort` | `low`, `medium`, `high`, `xhigh`, `max`, `""` = provider default | must be a registered level (areas can add levels) |

Changes apply from the session's next model call, including the next
call of a turn that is already running. They emit the core
`session.config_changed` event. Effort is accepted for every model;
for a model with `supports_effort: false` it is not sent.

A model reference (feature `model_ref`) is one of:

| Form | Selects |
|---|---|
| `provider/model` | that provider and model (id or alias). The part before the first `/` must be a configured provider name; otherwise the whole string is a model id (gateway ids such as `openai/gpt-4o` contain slashes) |
| `provider/` | that provider with its default model |
| an id or alias | the session's current provider when it lists the name; else the default provider, then the other providers in the order of the settings file (detected ones after them, by name), the first that lists it; when none lists it, the current provider (whose list then decides whether the name is accepted) |

A call that sets `model` without `provider` is completed by the daemon:
the reference is resolved, and when it names another provider than the
session's, `provider` is set in the same change
(`session.config_changed` then lists both keys). A call that sets
`provider` itself is taken as it is. The `model` key of a settings file
takes the same forms and selects the provider of a session that
configured none.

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
| `web_search_requests` | web searches the providers ran for those calls (the WebSearch side requests; Anthropic `usage.server_tool_use.web_search_requests`, at least one per search); omitted when 0; feature `usage_web_search` |
| `safety_stops` | the calls whose response the model's safeguards stopped (stop reason `refusal`); omitted when 0; feature `usage_safety_stops` |

Each `by_model[]` row also carries its **cost basis** (SESS-27):
`cost_basis` is `configured` (every request priced from the config price
table), `partial` (some requests were recorded while the model had no
price) or `unpriced` (none: `cost_micro_usd` is omitted, never 0), and
`multiplier` is the model's configured price multiplier when one applies
(omitted when 1). The same rows appear in `runtime.usage`.

In `session.usage` each `by_model[]` row also has `default_max_tokens`
(feature `usage_default_max_tokens`): the model's default output limit,
the `max_tokens` its calls send when `CLAUDE_CODE_MAX_OUTPUT_TOKENS` is
unset (Claude Code's table for Claude models, cut to the limit the
provider states; 32000 for a model nothing describes). It is what
Claude Code 2.1.351 reports as `modelUsage[m].maxOutputTokens` in print
mode, whatever the variable says.

`until_turn` (feature `usage_until_turn`) names one of the session's
turns: `totals`, `by_model` and `by_turn` then leave out the model calls
of the session's own other turns made after that turn's last call (the
child sessions' calls stay). A turn without model calls, or an unknown
id, cuts nothing. `sxh -p` asks this way for a turn's result, so a turn
the daemon started meanwhile (a background agent's notification turn)
is not counted in the earlier turn's `modelUsage`, as in Claude Code
2.1.351, whose first result of such a run counts three calls and the
second one the fourth (parity harness agent.stream-json).

- `wall_ms` is the sum of the session's own turn wall times (start to
  completion; a running turn counts up to now).
- `by_turn` holds the latest 500 turns, oldest first.
- `lines_added` / `lines_removed` are present only when at least one
  file edit with a derivable delta was recorded: `Edit` without
  `replace_all` (the delta between `old_string` and `new_string`).
  `lines_partial: true` means other successful writes happened whose
  counts are unknown (`Write`, `Edit` with `replace_all`).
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

### Prompt cache state

Feature `prompt_cache_state` (SESS-20). The daemon follows the cache
tokens each response reports and keeps, per session, the state Claude
Code 2.1.337 keeps for its `/usage` line and its status line
`prompt_cache` object. `usage.recorded` and `session.usage` carry it as
`prompt_cache` (times in Unix epoch seconds):

```json
"prompt_cache": {"warm": true, "caching_observed": true, "ttl": "5m",
  "expires_at": 1796810700, "requests": 12, "hits": 10, "misses": 1,
  "expected_rebuilds": 0, "cold_starts": 1, "hit_ratio": 0.83,
  "cache_write_tokens": 21000, "miss_recache_tokens": 4200,
  "last_miss_at": 1796810100,
  "last_miss_cause": {"causes": ["tools_changed"], "tools_added": 2, "tools_removed": 0},
  "miss_causes": {"tools_changed": 1},
  "recache_tokens_if_cold": 6200, "last_activity_at": 1796810400}
```

- `warm`: the cached prefix is inside its lifetime (`ttl`, `5m` or `1h`)
  now; `expires_at` is when it goes cold (null when the last response
  reported no cache tokens). `caching_observed` is false while no
  response has reported cache tokens.
- A miss is a request whose cached prefix shrank materially without a
  compaction explaining it; `expected_rebuilds` counts those a
  compaction announced, `cold_starts` the first cached requests.
  `last_miss_cause.causes` come from Claude Code's set:
  `system_prompt_changed`, `tools_changed`, `model_changed`,
  `fast_mode_changed`, `cache_scope_or_ttl_changed`, `betas_changed`,
  `auto_mode_changed`, `effort_changed`, `thinking_mode_changed`,
  `thinking_display_changed`, `extra_body_changed`,
  `defer_loading_changed`, `messages_rewritten`, `ttl_expired_5m`,
  `ttl_expired_1h`, `likely_server_side`, `unknown`. With
  `tools_changed` it has `tools_added` and `tools_removed`, with
  `system_prompt_changed` `system_char_delta` (the change of the system
  prompt's length in characters).
- `hit_ratio` is cache reads over all input tokens (null before any
  input); `recache_tokens_if_cold` is what the next request re-caches if
  the cache is cold by then (null right after a compaction).

The state lives in the daemon's memory: it starts again when the daemon
restarts. The TUI shows it as Claude Code's `Prompt cache (main):` line
of `/usage` and passes it to the status line command as `prompt_cache`.

### Rate limits

Feature `rate_limits` (SESS-26). The adapters read the rate-limit
headers of each response: Anthropic's `anthropic-ratelimit-unified-*`
windows (`five_hour`, `seven_day`, `seven_day_overage_included`,
`overage`) and the per-key `anthropic-ratelimit-*` and
`x-ratelimit-*` limits (`requests`, `tokens`, `input_tokens`,
`output_tokens`). `usage.recorded` and `session.usage` carry the windows
of the session's provider, `runtime.usage` those of every provider:

```json
"rate_limits": [{"provider": "openai", "name": "tokens", "label": "Tokens",
  "used_percentage": 81.5, "resets_at": 1796810700, "limit": 200000,
  "remaining": 37000, "warning": true, "observed_at": 1796810400}]
```

`warning` is true from 75% used (or when the provider says so).
Nothing is asked of the provider for this: the windows are what its
responses said last, kept in memory.

### Usage attribution

Feature `usage_attribution` (SESS-25). `runtime.usage {attribution:
true, session_id?}` adds `attribution`: what contributed to the usage of
the sessions on this daemon over the last 24 hours (`day`) and 7 days
(`week`), as Claude Code's "What's contributing to your usage?". Each
recorded call is tagged with the skill, MCP server, plugin, agent type
and schedule at work when it ran; shares are of a weighted usage (cache
reads, 10 × uncached input, 12.5 × cache writes, 50 × output, times a
model tier), are approximate and overlap.

```json
"attribution": {
  "day": {"total_weight": 1.2e7, "requests": 40, "sessions": 3, "peak_parallel": 2,
          "behaviors": [{"key": "subagent_heavy", "pct": 41, "count": 12, "weight": 4.9e6}],
          "agents": [{"name": "Explore", "pct": 30}], "skills": [{"name": "review", "pct": 12}],
          "plugins": [], "mcp_servers": [{"name": "github", "pct": 8}],
          "loops": [{"prompt": "check the deploy", "cron": "*/5 * * * *", "runs": 12, "tokens": 90000}],
          "recommendations": [{…}]},
  "week": {…},
  "text": "What's contributing to your usage?\nApproximate · sessions on this machine only · shares overlap\n…"}
```

`behaviors[].key` is one of `cache_miss`, `long_context`,
`subagent_heavy`, `high_parallel`, `cron`, `max_effort`, `workflow`,
`always_on_context`, `large_tool_results`. A `loops[]` row has `cron`
or `interval_s` (a schedule that repeats by interval), `dynamic: true`
for a wake-up the model sets each time, and `last_run_at` (Unix
seconds). `text` is the breakdown as
plain text in Claude Code's wording (its text `/usage`): the `Last 24h`
and `Last 7d · N requests · M sessions` blocks, each with its
recommendations and its `Top skills`, `Top subagents`, `Top plugins` and
`Top MCP servers` lists; it is omitted when there is nothing to show.
The figures come from this daemon's own records: nothing is fetched.

## Events

| Type | Kind | Payload |
|---|---|---|
| `usage.recorded` | durable | core fields `{turn_id, item_id, iteration, provider, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cache_write_1h_tokens?, duration_ms, stop_reason}` (`cache_write_1h_tokens`: the part of `cache_write_tokens` written with the one-hour lifetime, Anthropic `cache_creation.ephemeral_1h_input_tokens`; feature `prompt_cache`), `web_search_requests?` (the web searches the provider ran for the request, on the `purpose: "web_search"` record of a WebSearch side request; feature `usage_web_search`) plus `priced`, `cost_micro_usd` (priced calls only), `session_totals` (`UsageTotals` of the session including this call; children excluded), `prompt_cache` (feature `prompt_cache_state`) and `rate_limits` (feature `rate_limits`) |
| `model.fallback` | durable | `{turn_id, iteration, from: {provider, model}, to: {provider, model}, reason, error_kind, fallback_reason, notice, notice_named}` |

- `usage.recorded` is emitted once per model call that reported usage.
  The usage row is written in the same transaction as the event, so
  `session.usage` and `session_totals` always agree with the event log.
  `provider` and `model` name the model that actually answered (the
  fallback model after a switch) and `model` is the canonical id.
- `model.fallback` is emitted at each switch of a turn to the next model
  of its fallback chain: the `fallbackModel` setting (the flag scope,
  `--fallback-model`, ahead of every file; entries are `provider/model`,
  aliases, ids or `"default"`; models outside `availableModels` or in
  `deniedModels`, duplicates and the current model are skipped), else the
  provider's `fallback_model`. A model switches when it answers
  overloaded or with a server error (HTTP 503/529, other 5xx) on two
  consecutive attempts of a call, or at once when it is not available
  (an HTTP 404 naming the model, or an error naming the model as unknown
  or not allowed). A
  call that fails before streaming anything continues on the fallback in
  the same attempt. The rest of the turn uses the fallback; the next turn
  tries the primary again. `error_kind` is the provider error kind,
  `fallback_reason` Claude Code's (`overloaded`, `server_error`,
  `model_not_found`, `permission_denied`, `last_resort`) and `notice`
  Claude Code's text for clients to show: `Switched to <to> due to high
  demand for <from>`, `Switched to <to> because <from> is not available`,
  or, for `last_resort`, `Switched to <to> because <from> returned an
  error that could not be retried (<status> <message>)`. `notice` names
  the models by id; `notice_named` is the same text with their names
  ("Switched to Opus 5.5 because Opus 5.6 is not available"), which
  `sxh -p --output-format stream-json` writes as `system/model_fallback`.
- `last_resort` (Claude Code 2.1.352): an HTTP 400 the adapter does not
  recognize, once its own repairs of the request are used up (four
  requests), also moves the turn to a configured fallback model. An
  HTTP 403 does so only for a step down (below).
- The step down of a family alias (Claude Code 2.1.352): a session whose
  model is a family alias (the default model, `opus`, `best`,
  `opus[1m]`, `sonnet`, `opusplan`, `fable`; the same for an agent
  definition's `model:` and a subagent's `model` argument, recorded in
  the child's `model_alias` setting) and that has no fallback chain
  steps down to the family's previous model when the provider refuses
  the newest, and once more when it refuses that one too (Claude Code
  2.1.354): `claude-opus-5-6`, `claude-opus-5-5`, `claude-opus-5`;
  `claude-sonnet-5-6`, `claude-sonnet-5-5`, `claude-sonnet-5`;
  `claude-fable-5-2`, `claude-fable-5-1` (`haiku` has none). Each step
  is a `model.fallback` event. A session fast mode started on
  `claude-opus-5-5` goes on from there. It applies on HTTP 404
  (`model_not_found`), on any HTTP 403 and on an unrecognized HTTP 400
  after the repairs (both `last_resort`); not on 401, 413, 5xx, a credit
  balance or a too-long prompt. A model named by its id, or a family
  pinned with `ANTHROPIC_DEFAULT_<FAMILY>_MODEL`, does not step down, and
  a refusal of the last model fails the turn. A fallback chain
  replaces the step down.
  A `last_resort` step down needs a model that has not answered in the
  session yet: once it answered (the newest or one stepped down to), its
  403 or unrecognized 400 is the turn's error. And it is remembered while the daemon runs: the
  session's later turns go to the previous model without asking the
  newest, each with its own `model.fallback` event (the same notice).
  One model is remembered, the one the latest `last_resort` step left:
  after two refusals the newest is asked again every turn and the second
  one is passed over; a `model_not_found` step forgets it. A
  404 steps down in every turn, and each turn asks the newest first.
  The event is durable and stays in the session's log: a client that
  attaches later (a resume, a reconnect) reads the notices back with
  `events.replay {session_id, types: ["model.fallback"]}` and shows them
  at their place in the conversation, as Claude Code keeps the warning
  in its transcript.
- A 404 counts as `model_not_found` only when its body names the model
  (Anthropic's `model: <id>`). A bare 404 ("Not Found") is sent again
  once without streaming; when that is refused with a 404 too, the
  failure is a `last_resort` (`… returned an error that could not be
  retried (404 Not Found)`). A 404 naming the model is also sent again
  without streaming when no fallback takes over (a model id, the
  previous model of a step down, a pinned family) before it fails the
  turn (Claude Code 2.1.353).

### Non-streaming fallback (Anthropic Messages API)

Claude Code 2.1.353 sends a model call again without streaming when its
response stream fails after the request was accepted, and the daemon
does the same for Anthropic providers:

- An error event in the stream, or a stream cut off: the same request
  goes again at once with `"stream": false` and `max_tokens` at most
  64000, with no `provider.retrying` event; its JSON answer is the
  call's answer (the same `message.started`, deltas and
  `usage.recorded` as a streamed one).
- An `overloaded_error` in the stream is retried as a stream first
  (`provider.retrying`, `kind: overloaded`); the third overloaded stream
  in a row goes without streaming instead, whatever the model (no
  "Repeated 529" failure, no `model.fallback` without a fallback chain).
- An HTTP 404 to the stream that no fallback takes over at once is sent
  again without streaming (above).
- The request without streaming is retried once when its failure may
  pass (`provider.retrying` with `attempt: 2, max_attempts: 2`; `sxh -p`
  writes `api_retry` with `attempt: 1, max_retries: 1`); an HTTP 400 the
  adapter does not recognize is sent once more as it is. Its next failure
  is the turn's (`API Error: 400 …`), with no step down.
- The environment variable `CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK`
  turns it off: a failed stream is retried as a stream.
- A call moved to another model (fallback, step down) whose `max_tokens`
  was the first model's default output limit is sent with the second
  model's default (`claude-opus-5-5`'s 128000 becomes `claude-opus-5`'s
  64000). A step down the session remembers does the same in its later
  turns.
- With a fallback model (`--fallback-model`, `model_fallback`): the
  third overloaded stream switches to it, and an HTTP 500 (of a stream
  or of the request without streaming) switches at once, with no
  retry. The fallback model's request streams, with its own default
  `max_tokens`; `sxh -p` writes `system/model_fallback` with `trigger`
  `overloaded` or `server_error`. A step down never switches for an
  overload or a server error.
- Two user messages in a row (the prompt of a turn that failed before
  any answer, then the next prompt) go as one, the earlier text ending
  in a newline unless a `<system-reminder>` block follows.

## Configuration

Providers and their models are configured under `providers` in the
daemon's settings: [daemon-settings.md, providers](../daemon-settings.md#providers)
(keys, defaults) and [configuration.md, Providers](../configuration.md#providers)
(worked examples).

```json
{"model": "openai/gpt-6-luna",
 "providers": {
  "openai": {
    "type": "openai",
    "baseUrl": "http://localhost:4000/v1", "apiKeyEnv": "OPENAI_API_KEY",
    "discoverModels": true, "discoveryTimeout": "3s", "discoveryTtl": "10m",
    "allowedModels": ["gpt-6-*"],
    "fallbackModel": "gpt-6-mini",
    "effortMap": {"max": "xhigh"},
    "models": [
      {"id": "gpt-6-luna", "display": "GPT-6 Luna", "aliases": ["luna"],
       "contextWindow": 400000, "maxOutput": 128000,
       "supportsEffort": true, "supportsThinking": true,
       "pricing": {"inputPerMtok": 1.25, "outputPerMtok": 10,
                   "cacheReadPerMtok": 0.125}}
    ]
  }
}}
```

| Key (`providers.<name>.`) | Meaning |
|---|---|
| `models[]` | a model id, or `{id, display?, contextWindow?, maxOutput?, supportsEffort?, supportsThinking?, thinkingMode?, pricing?, aliases?}`. Ids and aliases are unique per provider. |
| `models[].supportsEffort`, `supportsThinking` | unset: derived from the id (Claude 3.7+ and OpenAI o-series/gpt-5+ take effort) |
| `models[].thinkingMode` | Anthropic only: `adaptive` (`thinking:{type:"adaptive"}` plus `output_config.effort`; current models) or `budget` (`thinking:{type:"enabled", budget_tokens}`; Claude 3.7 to the 4.5 generation). Unset: derived from the id. |
| `models[].pricing` | `{inputPerMtok, outputPerMtok, cacheReadPerMtok?, cacheWritePerMtok?, cacheWrite1hPerMtok?, multiplier?}` in USD per million tokens. On an `anthropic` provider unset cache prices are the Anthropic API's factors of the input price, as Claude Code prices them: a cache read 0.1, a five-minute cache write 1.25, a one-hour cache write 2 times the input price. So are those of a Claude model that an `openai` provider sends `cache_control` breakpoints for (`cacheControl`, a gateway in front of Anthropic). On other providers unset cache prices are charged at the input price (a one-hour write at the five-minute write price). `multiplier` (positive, default 1) scales every rate, for contracted or discounted prices; `model.list` reports it in `pricing.multiplier` and usage rows in `by_model[].multiplier`. Without `pricing` the model is unpriced. |
| `fallbackModel` | a model id or alias of this provider, or `"<provider>/<model>"`; must differ from the default model |
| `discoverModels` | list further models from `GET <baseUrl>/models` (openai) or `GET <baseUrl>/v1/models` (anthropic); served from memory for `discoveryTtl` (default 10 minutes) and kept in `<dataDir>/cache/models/<provider>.json`, a failed fetch is retried after a minute, each fetch bounded by `discoveryTimeout` (default 3s). `max_input_tokens`/`context_length` and `max_output_tokens`/`max_tokens` fill `context_window` and `max_output`. |
| `allowedModels` | ids and patterns (`*`, `?`) of the models the provider may use; configured and discovered models outside it are dropped |
| `apiKeyHelper`, `apiKeyHelperTtl` | a command that prints the API key; run when the key is first needed, after the time to live (default 5m) and after a 401 |
| `effortMap` | rewrites levels before they reach the adapter, e.g. `{"xhigh": "high"}` for an endpoint that rejects `xhigh`; a level mapped to `""` sends no effort |

### Effort on the wire

| Adapter | Mapping |
|---|---|
| OpenAI-compatible | `reasoning_effort`: `low`, `medium`, `high`, `xhigh` pass through; `max` becomes `xhigh` |
| Anthropic, adaptive models | `thinking: {type: "adaptive", display: "summarized"}`, `output_config: {effort: <level>}`; `temperature` is dropped |
| Anthropic, budget models | `thinking: {type: "enabled", budget_tokens}` with budgets low 2048, medium 8192, high 16384, xhigh 32768, max 60000; `max_tokens` is raised above the budget; signed thinking blocks are replayed with tool results (kept in memory: after a daemon restart a continued tool loop runs that one call without thinking rather than failing) |

Reasoning text streams as the core ephemeral `agent.thinking` event
(OpenAI-compatible `reasoning_content`/`reasoning`, Anthropic
`thinking_delta`).

## Fast mode

Claude Code 2.1.337's `/fast` (PROMPT-27; bundle `uzo`, `czo`, `A6s`, `d8`,
`Jrt`): faster output on the session's model when its provider gives it,
otherwise a switch to a model that does. The system prompt's `# Environment`
carries Claude Code's bullet ("Fast mode for sxh gives faster output on this
session's model if it supports fast mode, and otherwise switches the session to
Claude Opus. It can be toggled with /fast.").

### `session.fast_mode` (controller)

Params `{session_id, mode}`: `mode` is `"on"`, `"off"` or `""` (toggle).
Result `{enabled, changed, provider?, model?, model_switched?, text}`; `text` is
Claude Code's message:

- `↯ Fast mode ON · <price>` or, after a switch,
  `↯ Fast mode ON · model set to <display> · <price>`;
- `Fast mode OFF`;
- refusals (`changed: false`): `Fast mode is not available`
  (`CLAUDE_CODE_DISABLE_FAST_MODE`), `Unknown argument "x". Use: /fast [on|off]`,
  `Fast mode unavailable: <reason>`. In a `sxh -p` session that did not opt
  in (below) the reason is `Fast mode is not available in the Agent SDK`.

`model.list` with a session has `session.fast_mode_state` (`on` when its
calls ask for fast output, else `off`) and `fast_mode_disabled_reason`
(`disabled_by_env`, or `sdk_opt_in_required` in a `sxh -p` session; absent
when fast mode is available, also on a model without it): feature
`session_fast_mode_state`, Claude Code's fields of the same names. Its
`session.fast_price` (feature `fast_mode_price`) is what fast output
costs, in words: `$8/$40 per Mtok` with an `anthropic` provider (Claude
Code's price per model), `priority service tier` with an `openai` one,
else `faster output`.

The client adds ` (this session only)` when it does not save the choice. In the
TUI, `/fast` is described as Claude Code's "Toggle fast mode (<model>)", the model
from `model.list` `session.fast_model` (the session's, or the one /fast switches
to; `fast_preview` adds "(research preview)" to the panel title for Opus 4.8 and
Opus 5, as Claude Code), and alone opens Claude Code's panel (`↯ Fast mode`, "High-speed mode
for <model>. Billed at a higher rate. Separate rate limits apply.", the ON/OFF
row; Up, Down, Tab, Shift+Tab or Space turn it over, Enter applies it, Esc answers `Kept Fast mode
ON|OFF`). The TUI saves it as the user setting `fastMode` unless `fastModePerSessionOptIn` is
true; `sxh -p "/fast on"` runs it as a local command (no turn) for the session
only, as Claude Code's print mode does.

### Session key and settings

`session.configure {fast_mode: "true" | "false" | ""}`; `""` follows the
settings' `fastMode`, ignored under `fastModePerSessionOptIn`.
`CLAUDE_CODE_DISABLE_FAST_MODE` (`SXH_DISABLE_FAST_MODE`) turns it off and
refuses `"true"`. A `sxh -p` session takes `fastMode` from `--settings` and
the managed settings only.

`fast_mode_model` is written by `session.fast_mode`: the model fast mode was
turned on for. Fable 5.2 and Mythos 5.2 are fast only while it names them; a
switch to another model ends that.

### The model of a fast session (Claude Code 2.1.354)

Opus 5.6 has no fast output. A session in fast mode on an `anthropic`
provider therefore starts on `claude-opus-5-5` when nothing names a model, or
the user settings say `"model": "opus"` or `"opus[1m]"`. A model named in any
other way (`--model`, `/model`, `ANTHROPIC_MODEL`, `best`, an id, project,
local or `--settings` settings), an Opus pinned with
`ANTHROPIC_DEFAULT_OPUS_MODEL`, and an `availableModels` list without Opus 5.5
keep it: `claude-opus-5-6` then runs at standard speed. `/fast` on a model
without fast output switches to `claude-opus-5-5`; `/fast off` keeps the
model.

The TUI says so: about ten seconds after the start `Staying on Opus 5.5 for
fast mode · /model to try Opus 5.6` or `Opus 5.6 runs at standard speed ·
/fast switches to Opus 5.5`; after `/model` ` · Standard speed on this model
(fast mode setting is on)`, ` · Fast mode ON`, ` · Fast mode OFF` or
` · Fast mode OFF (/fast turns it on)`; and a line under the picker's effort
row while the session's model has the setting on.

### Mapping per provider type

| Provider type | Fast output | Without it | Price text |
|---|---|---|---|
| `anthropic` | `"speed": "fast"` after `output_config`, beta `fast-mode-2026-02-01`, on Opus 4.8, Opus 5, Opus 5.5, Fable 5.2 and Mythos 5.2 (Claude Code's list; not Opus 5.6) | turning fast mode on switches the session to `claude-opus-5-5`, same provider | `2x <display> standard price` |
| `openai` (OpenAI-compatible) | `"service_tier": "priority"` on the same model | — | `priority service tier` |
| `fake` and others | the same model; `Request.Speed` is `"fast"` | — | `faster output` |

## Setting `doneMeansMerged`

When the merged settings set `doneMeansMerged` (Claude Code's @internal
key) to `true`, every model call of the session gets a "Done means merged"
system-prompt section: keep working until the PR is ready for the user to
merge, a cron/Monitor is armed to resume later, or the user has a
self-contained next step. Claude Code 2.1.337 holds no prompt text for the
key (it reports the value to its host app, which steers the model); the
section states the key's own description.
