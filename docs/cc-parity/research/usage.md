# Claude Code `/usage` and related usage surfaces: parity research

- Date: 2026-12-03. Target: Claude Code (CC) 2.1.335 (the installed binary) against the Go sxh repository
  (`main` at `06c4d90`, plus TUI-4's unmerged branch `origin/worktree-agent-a7f64b7d0ae6dec58`).
- Scope: `/usage` (aliases `/cost`, `/stats`), `/context`, the usage parts of `/status`, and every other
  place CC shows tokens, cost, context or limits: the spinner token count, the turn summary line, the
  context-pressure notice, the status line JSON (`cost.*`, `context_window.*`, `rate_limits.*`,
  `prompt_cache.*`), plan and rate-limit displays, the prompt-cache line, headless/SDK fields and hooks.
- This file refines, and does not repeat, `research/claude-code-tui-features.md` §2.13 and §2.17,
  `ux-research.md` §8.3 and §12, and journal rows T-MISC-01, T-MEM-01, T-STATUS-01, T-HEAD-01.
- Output for the integration owner: §3 gap table, §4 proposed requirement rows in the
  `docs/tui/research/requirements.md` format, §5 suggested traceability status. No other file was edited.

## Evidence tags

| Tag | Meaning |
|---|---|
| **Observed** | A hands-on trial or capture in this repository (journal row `T-…`, `captures/…`) |
| **Documented** | An official page under `https://code.claude.com/docs/en/` (named after the tag; fetched 2026-12-03) |
| **Binary** | A string in the 2.1.335 binary. `B:<line>` is the line number in the extracted strings file (`cc-strings.txt`, one string per line, 811,319 lines); long lines are minified JS chunks, quoted in part |
| **Inferred** | Derived by this study; the basis is stated |

Docs pages used: `costs`, `statusline`, `commands`, `interactive-mode`, `context-window`, `sessions`,
`env-vars`, `settings-reference`, `monitoring-usage`, `agent-sdk/cost-tracking`.

The test endpoint of the earlier trials was an OpenAI-compatible gateway with an auth token (API billing,
no claude.ai account). Everything that needs a subscription (plan bars, attribution, rate-limit warnings,
usage-limit wait) is therefore Documented or Binary only, never Observed.

---

## 1. The command family at a glance

| Command | What it opens | Immediate while a turn runs | Evidence |
|---|---|---|---|
| `/usage` | Settings dialog on the **Usage** tab | yes | Binary B:756836 `{type:"local-jsx",name:"usage",aliases:["cost","stats"],description:"Show session cost, plan usage, and activity stats",thinClientDispatch:"control-request",immediate:!0,requires:{ink:!0}}`; Documented (commands: "Claude Code runs some commands immediately without interrupting the response, such as `/status`, `/tasks`, and `/usage`") |
| `/cost` | Same dialog, Usage tab, with the session-cost block moved to the top for subscribers | yes (alias) | Binary B:782902 `defaultTab:o,openedForCost:a==="cost"`; Documented (commands: "`/cost` Alias for `/usage`") |
| `/stats` | Same dialog on the **Stats** tab | yes (alias) | Binary B:782902 `let o=a==="stats"?"Stats":"Usage"`; Documented (commands: "`/stats` Alias for `/usage`. Opens on the Stats tab") |
| `/status` | Same dialog on the **Status** tab | yes | Binary B:756459 `name:"status",description:"Show version, account, model, MCP servers, and setup warnings",immediate:!0`; Documented (commands: "Works while Claude is responding") |
| `/config` (`/settings`) | Same dialog on the **Config** tab | queued like other dialogs (immediate only in fullscreen) | Documented (commands) |
| `/context [all]` | A transcript block (not a dialog) | **no**: no `immediate` flag, so it waits for the turn | Binary B:756288 `eLt={name:"context",description:"Show what fills the context",argumentHint:"[all]",isEnabled:()=>!ge()&&!Hfo(),type:"local-jsx",thinClientDispatch:"control-request"}` (no `immediate`) ; Inferred from the missing flag (`/usage`, `/status`, `/autocompact` carry `immediate:!0`) |
| `/autocompact [auto\|<tokens>]` | Dialog showing the current window, or sets it | yes | Binary B:756288 `name:"autocompact",description:"Set how full the context gets before auto-summarizing",immediate:!0`; Documented (commands) |
| `/usage-credits` (was `/extra-usage`) | Opens claude.ai billing, or asks an admin | — | Documented (commands, costs). Account-only |
| `/rate-limit-options` | Menu: wait and continue, add credits, upgrade | — | Documented (commands, interactive-mode). Account-only |
| `/insights` | Writes an HTML report on usage patterns (`~/.claude/usage-data/report.html`) | — | Documented (costs, commands) |

Non-interactive variants exist for `-p`: a separate `usage` command (`supportsNonInteractive:!0`,
`description:"Show session cost, plan usage, and what's contributing to your limits"`, enabled only
when non-interactive) and a separate `context` command (`"Show current context usage"`) that prints a
Markdown report (Binary B:756836, B:756288, B:760638).

**Aliases in the menu.** `/cost` and `/stats` do not appear as rows in the `/` menu: the trial listed
58 built-in commands and recorded both as absent (Observed T-CMD-01). They work when typed (Documented).

**Dialog layout.** The Settings dialog has four tabs, `Status · Config · Usage · Stats`, switched with
←/→, closed with Esc (Observed cap tui/25: `Settings  Status   Config   Usage   Stats` and
`←/→ to switch · Esc to close`). Its height is `rows+1` in fullscreen, else `max(15, min(floor(rows×0.8), 30))`
(Binary B:782897 `Q=q?U+1:Math.max(15,Math.min(Math.floor(U*0.8),30))`).

---

## 2. Findings per command and surface

### 2.1 `/usage`: the Usage tab

The tab is assembled from blocks whose order depends on billing (Binary B:782892, function `cs`):

| Billing case | Blocks, top to bottom |
|---|---|
| API key, cloud provider, or a custom base URL (sxh's case) | **Session** block only |
| Behind a "Claude apps gateway" | Session block, then **Spend limit** (`Spend limit · Shown once your gateway reports one` until the gateway reports it) |
| claude.ai subscription (Pro/Max/Ultra/Team/Enterprise) | Plan-limit bars → credit rows → usage-credits row → attribution ("What's contributing to your usage?") → errors / `Refreshing usage…` → **Session** block last |
| Subscription, opened as `/cost` | Session block first, then the rest |

(Binary B:782892 `F=W&&A&&ve()!=="gateway"&&!OU()&&!f` with `f=openedForCost`; children order
`[he,Ge,mt,gt,Ct,wt,to,Ao,so,f]`, B:782894.) Documented (costs): "The Session block in `/usage` shows API
token usage and is intended for API users… Subscribers see plan usage bars, activity stats, and a usage
breakdown on the same screen."

#### 2.1.1 Session block

Title `Session` (or `Session (remote)` when attached to a remote session, whose text comes from a
`get_session_cost` control request; `Loading remote cost…`, `Remote cost unavailable`) (Binary B:782892).

Exact layout (Documented costs; Binary B:755530–755534; Observed T-MISC-01 for the observed parts):

```text
Estimated cost:        $0.55
Total duration (API):  6m 20s
Total duration (wall): 6h 33m 10s
Total code changes:    0 lines added, 0 lines removed
Usage by model:
   claude-sonnet-4-6:  1.2k input, 5.3k output, 940.0k cache read, 50.0k cache write ($0.55)
Prompt cache (main):   14 requests · 91% of input tokens from cache · 2 misses (last 6m 10s ago, 310.2k tokens re-cached) · 1 expected rebuild (compaction or tool-result clearing) · warm (1h TTL, last activity 40s ago)
```

| Line | Meaning and source | Evidence |
|---|---|---|
| `Estimated cost:` | Session total, computed client-side from token counts at list price, or at a managed `modelPricing` table. Formatting: `$` + 2 decimals when above $0.50, else 4 decimals. Notes in brackets: `(costs may be inaccurate due to usage of unknown models)`; `(at your organization's configured rates)`; both joined with `; ` | Binary B:749013 `function acs(t,e=4){return`$${t>0.5?S(t,100).toFixed(2):t.toFixed(e)}`}`, `xqa="costs may be inaccurate due to usage of unknown models"`, `Pqa="at your organization's configured rates"`; B:755527 `n=acs(AE())+(e.length>0?` (${e.join("; ")})`:"")`; Documented (costs) |
| `Mods' model calls:     $X of the total` | Only when plugin mods made model calls | Binary B:755530 |
| `Total duration (API):` | Sum of time waiting for API responses | Binary B:755530 `On(J9())`; Documented (statusline `cost.total_api_duration_ms`) |
| `Total duration (wall):` | Wall time the session has been running; accumulates across resumes, excludes time not running | Binary B:755531 `On(ent())`; Documented (statusline `cost.total_duration_ms`) |
| `Total code changes:` | `N line(s) added, N line(s) removed`, singular/plural | Binary B:755532 |
| `Usage by model:` | One row per canonical model: name right-aligned to 21 columns, then `N input, N output, N cache read, N cache write` (`, N web search` when >0), then `($cost)`. Input excludes cache reads and writes. With no usage at all the block shows `Usage:                 0 input, 0 output, 0 cache read, 0 cache write` | Binary B:755527 `` `${g}:`.padStart(21)+`  ${Oqa(h)} (${acs(h.costUSD)})` ``; B:749013 `Oqa`; B:755527 `"Usage:                 0 input, 0 output, 0 cache read, 0 cache write"` |
| `Prompt cache (main):` | Main conversation only (not subagents); appears after the first API response; see 2.1.2 | Documented (costs); Binary B:755534 |

Rendering: the lines are split at the label and shown as two aligned columns; if any value would not
fit (`value width + 39 > columns`) the whole block falls back to dim plain text (Binary B:782892 `Sl=39`,
function `en`).

Scope and reset: the totals cover the whole session, subagent requests included (Documented
agent-sdk/cost-tracking: `total_cost_usd` and `modelUsage` "Included. Counts subagent requests"), reset when
`/clear` starts a new session (Documented costs: "These totals reset when `/clear` starts a new session…
Before v2.1.211, they kept accumulating"), and are restored when a session is resumed (Documented
agent-sdk/cost-tracking: totals saved to the transcript at exit and restored on resume). Responses billed
at the 1.1× data-residency rate are multiplied in the cost (Documented costs).

Live behaviour: the block's text is computed once when the tab mounts and does not tick while the
dialog stays open (Binary B:782892: `if(f[0]===R)h=lr(dit())`, a memo slot filled once; Inferred from
the memo pattern). Because `/usage` is immediate, opening it mid-turn shows totals as of that moment.

#### 2.1.2 Prompt cache line

Grammar (Binary B:755534 `Rps`, B:751963 `z7l`; Documented costs, statusline):

- `N request(s)`;
- `X% of input tokens from cache` (hit ratio = cache reads ÷ (uncached input + cache reads + cache writes)), omitted when undefined;
- `no misses`, or `N miss(es) (last <dur> ago[ — likely cause: <cause>], <tokens> tokens re-cached)`.
  A miss is a request that re-processed more than 5% and at least 2,000 tokens of what it could have read
  from cache, with no compaction or tool-result clearing to explain it. Causes: `system prompt changed`
  (`(+N chars)`), `tool definitions changed` (`(+a/-r)`), `model changed`, `fast mode toggled`,
  `cache scope or TTL changed`, `beta headers changed`, `effort changed`, `thinking toggled`,
  `thinking display changed`, `auto mode toggled`, `usage-limit state changed`,
  `extra request fields changed`, `deferred tool loading changed`, `earlier messages changed`, …;
- `N expected rebuild(s) (compaction or tool-result clearing)`, only when >0;
- last part: `warm (<5m|1h> TTL, last activity <dur> ago)`, or
  `cold — idle <dur>, next turn re-caches ~N tokens` (`…re-caches the compacted prompt` right after a
  compaction), or `no prompt caching reported by the API` when no response reported cache tokens.

Source: the cache token fields of each API response, so "the line works on every provider and gateway"
(Documented costs). Observed on the gateway: `Prompt cache (main): 18 requests · 93% of input tokens from
cache · warm (5m TTL, last activity …)` (T-MISC-01).

#### 2.1.3 Plan-limit bars (subscription only)

Not observable here. Binary B:782894, B:751963, B:768670; Documented costs:

- Bars: `Current session` (5-hour window), `Current week (all models)`, `Current week (Sonnet only)`
  (Max/Team, or unknown plan), then any other per-model limits the server returns; then credit rows
  (`Claude Code and Cowork credit`, promotional credits, a labelled credit with
  `You have $X USD of <model> usage for each of two periods…`).
- Each bar: bold title, a 50-cell bar (`rate_limit_fill`/`rate_limit_empty` colours), `N% used`
  (one decimal when a precise value is available behind a flag), and a dim `Resets <time>` line; at
  widths under 62 columns a compact form. An optional pace mark shows elapsed window time
  (`2h of 5h`, `day 3 of 7`) behind a flag.
- Usage-credits row: `Usage credits` with `Unlimited`, `$X spent`, a bar against the monthly limit, or
  `Usage credits are off · /usage-credits to turn them on`, `You're out of usage credits · /usage-credits to buy more`,
  `You've hit your monthly spend limit · /usage-credits to raise it`.
- States: `Loading usage data…`; `Refreshing usage…`; on failure `Couldn't load usage data` or
  `Showing last-known usage as of <time> (couldn't refresh)` (bars cached up to 60 min), with `r` to retry;
  `rate limited until 3:14am` means the usage endpoint, not the user, is limited;
  `No usage limits to show for this sign-in.` / `To see your usage, open <origin>/settings/usage`.

#### 2.1.4 Attribution and recommendations (subscription only)

Binary B:782892 (`What's contributing to your usage?`, subtitle `Approximate · sessions on this computer only`,
column `% of usage`, sections `Skills`, `Subagents`, `Plugins`, `MCP servers`, loops; footer
`Last 24h · shares overlap` / `Last 7d · shares overlap`; empty `Nothing over N%`), B:763068 (threshold
`F0t=10`, at most `C=5` rows), B:763069 (titles); Documented costs:

- Shares of recent usage by skill, subagent, plugin, MCP server (only requests that consumed one of its
  tool results) and heavy `/loop` tasks; computed from local session history on this machine only.
- Recommendations, one per row, each with a share ≥10% (shares overlap): `Save max effort for hard tasks`
  / `Switch from max to <level> effort · /effort <level>`, `Turn off ultracode`, `Save workflows for big tasks`,
  `Compact before you step away · run /compact` (cache misses), `Start fresh when you switch tasks · run /clear`
  (long context), `Check which models your subagents use`, `Run fewer sessions at once`
  (`up to N at once`), `Review sessions active over many hours`, `Turn off skills you don't use`,
  `Trim <file> · 49k tokens per request`.
- Keys (Settings context): `d` last 24 h, `w` last 7 days, `f` "fix" (runs `/effort` rows itself, sends one
  prompt for the rest; hint `f to fix 2 of 3`), `r` retry (Binary B:745689
  `r:"settings:retry",d:"settings:periodDay",w:"settings:periodWeek",f:"settings:fixUsage",t:"settings:sortByTokens"`).
- A related block, `Plugin skill-listing footprint`, lists what each plugin's skill descriptions add to
  the system prompt (`~N tok/turn`, capped note) (Binary B:782892).

#### 2.1.5 Gateway spend limit

Behind a Claude apps gateway: `Spend limit` bar with `<used> / <limit> spent <period>` or
`Spend (UTC)`; `Spend limit · Shown once your gateway reports one` (Binary B:782892; Documented statusline
"Spend limit fields"). The gateway reports `used_percentage`/`resets_at` with every response and dollar
amounts about every five minutes.

### 2.2 `/stats`: the Stats tab

Binary B:782890–782900 (settings chunk); Documented commands only says it opens on the Stats tab.

- Data: local transcripts aggregated into `~/.claude/stats-cache.json` (`Stats cache …` log lines);
  states `Loading your Claude Code stats…`, `No stats yet` + `Stats appear after your first conversation`,
  `Couldn't load stats`.
- Sub-tabs `Overview` and `Models`; date range `All time` / `Last 7 days` / `Last 30 days`, cycled with `r`
  (`cycle dates`); `ctrl+s` copies a screenshot of the view (`Screenshot copied to clipboard`); ↑ focuses
  the tab header; Esc closes with `Stats dialog dismissed`.
- Overview: an activity heatmap (quartile shading), then label/value pairs `Favorite model`,
  `Total tokens`, `Sessions`, `Longest session`, `Current streak`, `Longest streak`, `Active days`
  (`N/M`), `Most active day`, `Peak hour` (`14:00-15:00`), a token total line
  `Input N · Output N · Cache read N · Cache write N`, a fun comparison (`Your input and output are ~Nx the
  tokens in <book>`, `Your longest session is ~Nx longer than <event>`), and `Stats from the last N days`.
- Models: `Tokens per day` line chart with legend, then per model `<name> (<share>)`, `In: N · Out: N`,
  `Cache: N read · N write`; `No model usage in this period`.

### 2.3 `/context [all]`

Observed (cap tui/28, cap tui/memory/12; T-MEM-01): headline, 20×10 glyph grid, category list, auto-compact
line, then per-source sections. Binary B:783472–783478 (renderer), B:756001 (categories), B:755998:

- Header `Context usage`; right of the grid: model name (with a dim alias line when the model id
  differs), `<used>/<window> tokens (<pct>)`, blank, `Estimated tokens by category`, one row per category
  `⛁ <name>: <tokens> (<pct>)`, then `⛶ Free space: …` and dim `⛝ Autocompact buffer: …`.
- Grid glyphs: `⛁` a cell ≥70% full, `⛀` partly full, `⛶` free (dim), `⛝` buffer (Binary B:783476).
- Categories, in order, each only when >0: `System prompt`, `System tools`, `MCP tools`,
  `MCP server instructions`, `MCP tools (deferred)`, `System tools (deferred)`, `Custom agents`,
  `Memory files`, `Skills`, `Messages`, then `Free space`, then `Autocompact buffer` (or `Compact buffer`
  when auto-compaction is not configured). Deferred categories do not count toward the used total
  (Binary B:756001).
- `Auto-compact window:  <N> tokens` appears only when the window is not the automatic default:
  `auto (N tokens)` (server-tuned), `N tokens (default for an unrecognized model)`, or
  `raised from N to M tokens in this conversation, to fit what loads with every request`
  (Binary B:783476). Observed `Auto-compact window:  1m tokens` on the gateway.
- Detail sections: `MCP tools · /mcp` (with `(loaded on-demand)`, `Loaded`, `Available`),
  `Custom agents · .claude/agents/` (grouped `Project`, `User`, `Plugin`, `Built-in`, `Managed`),
  `Memory files · /memory` (`<path>: N tokens`), `Skills · /skills` (grouped by source, `~N tokens`)
  (Observed cap tui/memory/12).
- `Suggestions`: `Context is N% full`; `<Tool> results using N tokens (x%)` with advice (Read, Grep,
  Bash, WebFetch, file reads); `Memory files using N tokens (x%)` + `Largest: … Use /memory to review and
  prune stale entries.`; `Auto-compact is off. Run /compact to free space, or turn it on in /config.`;
  `Auto-compact will soon summarize older messages. Run /compact now to choose what's kept.`;
  `Without auto-compact, the session stops at the context limit…` (Binary B:783476).
- Over the limit: an error line naming how far over and which command frees space (Documented commands;
  Binary `jMr`).
- `all`: in fullscreen rendering the detail sections collapse to a count line
  (`N MCP tools · N agents · N memory files · N skills`) plus `/context all to expand`; `all` expands
  them. Outside fullscreen they are always shown (Binary B:783476 `s=o.presentation==="fullscreen"&&l.trim().toLowerCase()!=="all"`;
  Documented commands).
- The output is a display-only transcript entry; a Markdown report (`## Context Usage`, `**Tokens:** N / M (p%)`,
  `### Estimated usage by category` table, MCP tool table…) is attached as a meta message (Binary
  B:783476 `display:"displayOnly",metaMessages:[WMr(…)]`, B:760638). Whether the model sees that meta
  message is not verified (Inferred: meta messages are hidden transcript entries).
- Values: token counts for tools and skills come from a token-count call when available, else a local
  estimate (`analyzeContext: count unavailable, estimating locally`); messages from the last API usage
  (Binary B:756001).

### 2.4 `/status`: usage-related parts

The Status tab rows are version, session name/id/kind, cwd, auth token or login method, base URL, model,
setting sources, managed settings, features (Observed cap tui/25). No usage numbers are on this tab; its
usage relevance is that the same dialog holds the Usage and Stats tabs (←/→) and that it identifies the
billing account (Login method / Organization rows for subscribers; `Auth token: ANTHROPIC_AUTH_TOKEN`,
`Anthropic base URL:` on the gateway). The welcome header carries the billing label: `API Usage Billing`
for API keys, `Claude Pro/Max/Team/Enterprise` for subscriptions, the provider name for cloud providers
(Observed cap tui/03; Binary B:766087, B:749252).

### 2.5 Spinner token count

Observed (cap tui/60, many captures): `✽ Unfurling… (20s · ↓ 1.8k tokens · thinking with xhigh effort)`.
Documented (costs, "Read the token count beside the spinner"):

- A live, approximate count of the **output** the current turn has produced: streamed text, tool calls,
  thinking, and output of foreground subagents. Prompt and history do not move it.
- Resets at each turn start and on compaction; hidden until output starts arriving, when the row is too
  narrow, and in screen-reader mode.
- It does not match `/usage` output totals (whole session) nor the verbose footer count (context size).

Binary B:766065: the count is `Math.round(responseLength/4)`, i.e. streamed characters ÷ 4, animated
toward the target in steps (3 tokens per 50 ms below 70 behind, up to 50 per step), formatted `↓ <n> tokens`.
It is an estimate, not provider usage. The rest of the parentheses: elapsed time, then `thinking` /
`still thinking` / `thinking more` / `thinking some more` / `deep in thought` (10/20/30/45 s),
`thought for Ns`, `running tool for <dur>`, `ran tool for <dur>`, and retry text
(`· next try in N · attempt a/b`).

### 2.6 Turn summary line

Observed: `✻ Worked for 10s · done 12:58 PM`, `· 1 shell still running` (UX §8.1; many captures).
Binary B:773980, B:765514, B:599174–599180:

- `<glyph> <Verb> for <duration>[ · done <time>]`, verbs `Baked Brewed Churned Cogitated Cooked Crunched
  Sautéed Worked` (one picked per turn).
- Appended: a token-budget part when the turn ran under a token budget (`N / M (x%)` or `N used (M min ✓)`,
  `· K nudge(s)`), `· N messages hidden (/focus to show)`, `· N <background kind> still running`.
- With background agents or workflows pending the verb part is replaced by
  `Waiting for N background agent(s) [and N dynamic workflow(s)] to finish`.
- **No token count and no cost** appear on this line. Setting `showTurnDuration: false` hides the
  duration ("Hide the "Cooked for" duration after each response", Documented settings-reference; Binary
  `cd("showTurnDuration",!0)`, default on).

### 2.7 Context-pressure notice (footer / notification row)

Binary B:774933 (component `VZ`); Documented (statusline: "Transient notifications such as the
context-low warning also cycle through this area"; costs: "A context or auto-compact warning: not a usage
limit"):

- Hidden while pressure is `ok`. With auto-compaction on: dim `N% context used`, or
  `N% until auto-compact`, or `auto-compact next`, optionally `· <hint>`.
- With auto-compaction off: error colour `Context low (N% remaining) · /compact to free up space`
  (without the `/compact` hint when `DISABLE_COMPACT` is set).
- Separately, verbose mode adds a token counter in the same area showing the context size from the last
  API response (Documented statusline, "Notifications share the status line row").

### 2.8 Status line JSON: `cost.*`, `context_window.*`, `rate_limits.*`, `prompt_cache.*`

Observed field set (T-STATUS-01; FI §2.17); semantics Documented (statusline) and Binary B:755339:

| Field | Meaning |
|---|---|
| `cost.total_cost_usd` | Session estimate at list price or `modelPricing`; resets to $0 on `/clear` |
| `cost.total_duration_ms` | Wall time the session has run; accumulates across resumes |
| `cost.total_api_duration_ms` | Time waiting for API responses |
| `cost.total_lines_added`, `cost.total_lines_removed` | Lines changed |
| `context_window.total_input_tokens` | **Last response**, not cumulative: `input + cache_creation + cache_read`; 0 before the first response |
| `context_window.total_output_tokens` | Output tokens of the last response |
| `context_window.context_window_size` | Window of the current model (as corrected by `CLAUDE_CODE_MAX_CONTEXT_TOKENS` etc.) |
| `context_window.used_percentage` / `remaining_percentage` | `round(input-only total ÷ window × 100)`, clamped 0–100; `null` before the first response (Observed `ctx None%` → `ctx 2%`) |
| `context_window.current_usage` | `{input_tokens, output_tokens, cache_creation_input_tokens, cache_read_input_tokens}` of the last call; `null` before it and `null`/zeros right after `/compact` |
| `exceeds_200k_tokens` | Last response's input+cache+output > 200k, fixed threshold |
| `rate_limits.five_hour` / `.seven_day` `{used_percentage, resets_at}` | Subscribers only, after the first response; each window dropped once `resets_at` passes |
| `rate_limits.spend_limit {used_percentage, resets_at, used_usd?, limit_usd?, period?}` | Behind a gateway with spend limits |
| `prompt_cache {warm, caching_observed, ttl, expires_at, requests, misses, expected_rebuilds, hit_ratio, cache_write_tokens, miss_recache_tokens, last_miss_at, last_miss_cause, miss_causes, recache_tokens_if_cold}` | Main conversation; after the first response; Binary B:755339 `nns()` |

Update triggers: session start/resume, each new assistant message, `/compact` done, permission-mode change,
vim toggle, a `command` change (no debounce), `refreshInterval` (≥1 s), a rate-limit window reaching
`resets_at`, a warm cache reaching `expires_at`; 300 ms debounce; an in-flight script is cancelled by a
newer update; hidden during help and permission prompts (Documented statusline; Binary B:755339
`Qts=["tokenUsage","permissionMode","vimMode","mainLoopModel","fastMode","effortValue",…]`,
`Zts` next-expiry timer). With a custom status line, `? for shortcuts` and similar footer hints are dropped
(Documented statusline).

### 2.9 Rate-limit, usage-limit and billing messages (subscription only)

Binary B:751963; Documented costs, interactive-mode:

- Warning notice: `You've used N% of your <5-hour limit|weekly limit|Opus limit|Sonnet limit|Fable limit|usage credit limit> · resets <time>`
  or `Over N% of your … used` or `Approaching <limit>`, plus an action hint (`/upgrade to keep using Claude Code`,
  `/usage-credits to keep using Claude Code`, `Run /usage-credits to ask your admin for more`).
- At 95% of the 5-hour window (99%/99.75% on Max tiers): notice
  `Approaching your 5-hour usage limit — Claude will wrap up the current step.` and a bracketed checkpoint
  instruction is injected into the model's context (`[Usage limit approaching. Checkpoint now: …]`).
- Limit hit: `You've hit your session limit` / `weekly limit` / `Opus limit` / `monthly spend limit …`
  with the reset time.
- Usage-limit wait (default on, `autoContinueAtUsageLimit`): bottom lines
  `Usage limit reached · limit resets 3:45pm` / `Continuing automatically at 3:45pm · Esc to cancel`, then
  `Usage limit reset · Continuing automatically`; at most three automatic continuations
  (`Automatic continue stopped after repeated usage-limit hits`); cancel prints
  `Automatic continue cancelled…`; never offered for API keys, cloud providers or usage-based billing
  ("usage there is metered per request, so there is no reset to wait for") (Documented interactive-mode).
- `Resume this conversation?` dialog: estimates the share of the 5-hour limit the saved conversation
  alone would use, Pro/Max/Ultra only; options `Resume` / `Start a new conversation` (Documented sessions).
- Spinner retry text for limits: `usage limit` mode and `(<reset time>)` (Binary B:766065).

### 2.10 Other usage figures in the UI

| Surface | Content | Evidence |
|---|---|---|
| Agent panel row | `◯ <type> <activity> … <elapsed> · ↓ <tokens> tokens` per subagent | Observed (cap tui/messaging/02, /09, /17) |
| Subagent result envelope (model-visible) | `<usage><subagent_tokens>…</subagent_tokens><tool_uses>…</tool_uses><duration_ms>…</duration_ms></usage>` | Observed (cap tui/messaging/21) |
| Goal panel | `1m · 1 turn · 1k tokens` | Observed (cap cc/23) |
| `/skills`, `/plugin` | `~N tokens` per skill, `t` sorts by tokens | Observed (T-MEM-01, T-PLUG-06) |
| `/model` picker | Per-model prices; mid-conversation switch warns about cache cost | Observed (T-MISC-01); CMD-06 |
| Hook payloads | `SessionStart` on relaunch adds `context_tokens`, `estimated_cache_write_usd`, `prompt_cache_likely_expired`, `seconds_since_last_response` | Observed (T-BG-01, T-FS-01) |

### 2.11 Headless, SDK and telemetry fields

- `claude -p --output-format json`: one object with `result`, `session_id`, `duration_ms`,
  `duration_api_ms`, `num_turns`, `is_error`, `total_cost_usd`, `usage`, `modelUsage`, `permission_denials`,
  `fast_mode_state` (Observed T-HEAD-01 for `result`, `duration_ms`, `duration_api_ms`, `is_error`,
  `modelUsage`, `fast_mode_state`; Binary B:528540–528783 for the rest; Documented sessions "result,
  session ID, usage, and cost").
- `modelUsage[<model>]`: `inputTokens`, `outputTokens`, `cacheReadInputTokens`,
  `cacheCreationInputTokens`, `webSearchRequests`, `costUSD`, `contextWindow`, `maxOutputTokens`,
  `costBasis` (`list` / `managed` / `unknown`) (Documented agent-sdk/cost-tracking; Binary B:755527).
  `usage` excludes subagents; `total_cost_usd` and `modelUsage` include them. Per-step assistant
  `output_tokens` is a placeholder; the result carries the real output count. Costs are "client-side
  estimates, not authoritative billing data".
- `--max-budget-usd <amount>` stops the run (`error_max_budget_usd`) (Help; Documented).
- Stream/SDK messages: `rate_limit_event` "emitted when rate limit info changes" with `rateLimitType`,
  `utilization`, `resetsAt`, status and overage fields; control requests `get_context_usage` and
  `get_session_cost` (Binary B:598913, B:485367–485369, B:774857, B:782892).
- OpenTelemetry: counters `claude_code.cost.usage` (USD) and `claude_code.token.usage` (`type` =
  `input|output|cacheRead|cacheCreation`, `model`, `query_source`, `effort`, agent/skill/plugin/MCP
  attributes); event `claude_code.api_request` with `cost_usd`, `cost_usd_micros`, `duration_ms`, token
  fields (Documented monitoring-usage). Off unless `CLAUDE_CODE_ENABLE_TELEMETRY=1`.

### 2.12 Settings and environment variables

| Name | Effect on these surfaces | Evidence |
|---|---|---|
| `modelPricing` (managed only) | `{multiplier, overrides{<model>:{input,output,cacheRead,cacheWrite}}}` USD per Mtok; applies to `/usage`, status line, SDK `total_cost_usd`, `--max-budget-usd`, OTel; adds `at your organization's configured rates` | Documented settings-reference, costs |
| `showTurnDuration` | Hides the turn summary duration (default on) | Documented settings-reference; Binary B:773980 |
| `autoCompactWindow`, `autoCompactEnabled`, `/autocompact`, `--autocompact`, `CLAUDE_CODE_AUTO_COMPACT_WINDOW`, `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE`, `DISABLE_AUTO_COMPACT`, `DISABLE_COMPACT` | Buffer size and the `Auto-compact window` row in `/context`; context-pressure wording; `used_percentage` | Documented env-vars, commands, settings-reference; Help |
| `CLAUDE_CODE_MAX_CONTEXT_TOKENS`, `CLAUDE_CODE_DISABLE_1M_CONTEXT`, `CLAUDE_CODE_DISABLE_UNKNOWN_MODEL_WINDOW_ENFORCEMENT` | The window used for percentages and `(default for an unrecognized model)` | Documented env-vars |
| `promptCacheTtl`, `subagentPromptCacheTtl`, `CLAUDE_CODE_PROMPT_CACHE_TTL`, `CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL`, `ENABLE_PROMPT_CACHING_1H`, `FORCE_PROMPT_CACHING_5M`, `DISABLE_PROMPT_CACHING[_<FAMILY>]` | TTL shown in the cache line and `prompt_cache.ttl` | Documented env-vars, settings-reference |
| `statusLine {type, command, padding, refreshInterval}` | Status line | Documented statusline |
| `verbose` | Adds the context-size counter in the notification row | Documented statusline |
| `autoContinueAtUsageLimit` | Usage-limit wait (subscription) | Documented interactive-mode; Binary B:769182 |
| `DISABLE_COST_WARNINGS` | "disable cost warning messages" (content of the warning not found) | Documented env-vars |
| `DISABLE_EXTRA_USAGE_COMMAND` | Hides `/usage-credits` | Documented env-vars |
| `CLAUDE_CODE_RESUME_TOKEN_THRESHOLD`, `CLAUDE_CODE_RESUME_THRESHOLD_MINUTES` | Thresholds of the resume dialog | Binary B:745713 (names only) |
| `CLAUDE_CODE_ENABLE_TELEMETRY`, `OTEL_*` | OTel cost and token metrics | Documented monitoring-usage |
| `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC` | Gateway dollar figures were absent before 2.1.295; marks account features unavailable in `/status` | Documented statusline; Observed T-MISC-01 |

### 2.13 Subscription versus API-key billing, summarised

| Surface | API key / cloud / custom base URL | claude.ai subscription |
|---|---|---|
| `/usage` Session block | Shown first and alone; the main content | Shown last (first with `/cost`); "not relevant for billing purposes" |
| Plan bars, credits, attribution, recommendations, `d/w/f/r` keys | Absent | Shown |
| Stats tab | Shown (local data) | Shown |
| Status line `rate_limits` | Absent (Observed T-STATUS-01) | Present after the first response |
| Rate-limit warnings, usage-limit wait, `/rate-limit-options`, `/usage-credits`, resume-cost dialog | Absent | Present |
| Prompt cache TTL default | 5 min (1 h with `ENABLE_PROMPT_CACHING_1H`) | 1 h within included usage, 5 min on credits |
| Welcome billing label | `API Usage Billing` | `Claude Max`, … |

---

## 3. Gap table

Columns: the CC behaviour; the sxh requirement that covers it (or none); whether that row's current text
already states the behaviour (yes / partly / no). "sxh today" is checked in §5.

| # | CC behaviour (section) | sxh row | Row text says it? |
|---|---|---|---|
| G1 | `/usage`, `/status`, `/autocompact` run immediately during a turn; `/context` does not (§1) | CMD-51 | partly: lists `/usage` and `/status`; does not say `/context` waits; `/autocompact` not listed |
| G2 | `/cost` opens Usage with the session block first; `/stats` opens the Stats tab; aliases hidden from the menu (§1) | CMD-14 | partly: "hidden aliases `/cost`, `/stats`" only |
| G3 | Settings dialog `Status · Config · Usage · Stats`, ←/→, Esc (§1) | CMD-05 | yes (tab names); the Stats tab itself has no row |
| G4 | Session block exact lines, label alignment, cost formatting, unknown-model note, zero-usage line (§2.1.1) | SESS-13 | partly: content listed, no layout or wording |
| G5 | Session block is a snapshot at open; resets on `/clear`; includes subagents; restored on resume (§2.1.1) | SESS-13 | partly: child roll-up implied by "attribution by child agent"; snapshot, reset and resume not stated |
| G6 | Prompt-cache line grammar: misses with likely cause, expected rebuilds, warm/cold, "no prompt caching reported" (§2.1.2) | SESS-13, SESS-20 | partly: only `N requests · X% … · warm (TTL, last activity)` |
| G7 | Plan-limit bars, credits, usage-credits row, retry states (§2.1.3) | SESS-14 | yes (as n.a.) |
| G8 | Attribution "What's contributing to your usage?" with recommendations, `d`/`w`/`f` (§2.1.4) | SESS-13 | partly: "attribution breakdown by child agent, skill and MCP server"; no time window, recommendations or keys |
| G9 | Gateway spend-limit row and `rate_limits.spend_limit` (§2.1.5, §2.8) | none | no |
| G10 | Stats tab: heatmap, totals, streaks, models chart, date ranges, `r`, `ctrl+s` (§2.2) | none (CMD-14 maps `/stats` to SESS-13) | no |
| G11 | `/context` category names, deferred categories, buffer vs compact buffer, window-source line, suggestions, fullscreen collapse and `all` (§2.3) | SESS-12, CMD-13 | partly: categories and suggestions named generically; collapse rule and window-source line absent |
| G12 | Context-pressure notice wording (`N% until auto-compact`, `Context low (N% remaining) · /compact…`) (§2.7) | CFG-09, REND-17 | no (CFG-09 lists footer items; REND-17 covers context-limit *errors*) |
| G13 | Verbose context-size counter (§2.7) | none | no |
| G14 | Spinner `↓ N tokens` = approximate output of the current turn from streamed characters ÷ 4; resets per turn and on compaction; hidden in screen-reader mode (§2.5) | REND-14, D19 | partly: requires daemon-reported live usage, which CC itself does not have |
| G15 | Turn summary carries no tokens or cost; `showTurnDuration`; token-budget suffix; `N messages hidden`; `Waiting for N background agents to finish` (§2.6) | REND-13 | partly: adds tokens/cost as an sxh choice; no off switch; waiting form covered in AGENT rows |
| G16 | Status line `context_window.*` is last-response, input-only %, `null` before first response, `current_usage`, `exceeds_200k_tokens` (§2.8) | CFG-08 | partly: field names only, semantics absent |
| G17 | Status line `prompt_cache` object and refresh on cache expiry / rate-limit reset (§2.8) | CFG-07, CFG-08 | no |
| G18 | Status line `rate_limits.*` (§2.8) | CFG-08 | yes (as "no `rate_limits`") |
| G19 | Price table (`modelPricing`: multiplier and per-model overrides), cost basis per model (§2.12, §2.11) | ARCH-04, SESS-13, CMD-06 | partly: "unpriced" labelling only; where prices come from is not a requirement |
| G20 | Rate-limit warnings, usage-limit wait, `/rate-limit-options`, `/usage-credits` (§2.9) | SESS-14, SESS-15, CMD-45 | yes (n.a.) |
| G21 | Provider-reported rate-limit state (429 retry text; gateways' headers) (§2.9, §2.5) | REND-17 | partly: retries shown, remaining quota not |
| G22 | Resume dialog estimates share of the 5-hour limit (§2.9) | SESS-17 | partly: adapted to size and cost; fine |
| G23 | `-p` JSON: `total_cost_usd`, `usage`, `modelUsage{…, costBasis}`, `num_turns`, `duration_api_ms` (§2.11) | HEAD-01 | partly: "usage and cost when reported" |
| G24 | `--max-budget-usd` (§2.11) | HEAD-03 | yes |
| G25 | `rate_limit_event`, `get_context_usage`, `get_session_cost` for SDK hosts (§2.11) | HEAD-04 | no (sxh has protocol methods instead) |
| G26 | OTel cost/token counters and `api_request` events (§2.11) | HEAD-19 | no (HEAD-19 is telemetry opt-out only) |
| G27 | Hook payload `context_tokens`, `estimated_cache_write_usd`, `prompt_cache_likely_expired` (§2.10) | EXT-01 | no |
| G28 | Agent panel tokens, subagent `<usage>` envelope, goal panel tokens (§2.10) | AGENT-06, AGENT rows, BG-25 | yes |
| G29 | Welcome header billing label (§2.4) | LAUNCH-17 | yes (adapted: provider instead of billing) |
| G30 | Session block "Session (remote)" via a control request (§2.1.1) | SESS-02 (multi-client) | yes in substance: every sxh client reads the same daemon totals |
| G31 | `/insights` HTML report (§1) | CMD-44 | yes (listed among bundled skills) |
| G32 | Per-plugin skill-listing footprint in the Usage tab (§2.1.4) | none | no |
| G33 | `DISABLE_COST_WARNINGS` cost warnings (§2.12) | none | no (warning content unknown) |

Not proposed as rows: G25 (CC's `rate_limit_event`, `get_context_usage`, `get_session_cost` are
SDK-host plumbing; sxh's protocol methods `session.usage`, `session.context` and the `usage.recorded`
event already serve every client), G30 (covered by the multi-client design), G31 (`/insights` is in
CMD-44), G33 (the content of CC's cost warning was not found, so there is nothing to specify).

---

## 4. Proposed requirement rows

Format as in `docs/tui/research/requirements.md`. Suggested new evidence abbreviation for the legend:
`USG §n` = `research/usage.md`, section n (Claude Code 2.1.335 usage study). Class `binary` is the class
added with the effort study. Refined rows keep their ID and give the full new text; new IDs continue
after the highest in use on `main` at `06c4d90` (CMD-56, REND-23, SESS-22, CFG-10, HEAD-21, EXT-23).

### 4.1 Refined rows

| ID | Requirement | Evidence | Class | Applicability | Pri | Side |
|---|---|---|---|---|---|---|
| CMD-14 | `/usage` opens the settings dialog (CMD-05) on its `Usage` tab (SESS-13). Hidden aliases, not listed in the `/` menu but run when typed in full: `/cost` opens the same tab with the session block first; `/stats` opens the `Stats` tab (SESS-24). All three open while a turn runs (CMD-51). | PM2.3/14; T-CMD-01; T-MISC-01; cap tui/25; USG §1 | observed | applicable | P1 | both |
| CMD-51 | `/status`, `/tasks`, `/usage` (with `/cost` and `/stats`), `/model`, `/effort` and `/autocompact` open while a turn runs, without waiting for it. Other commands wait for the turn end (COMP-31); in CC this includes `/context`. | PM2.3/51; FI §2.3 (immediate commands); MSG D44; USG §1 | documented | adapted: `/context` may also open at once in sxh, since it only reads daemon state | P1 | TUI |
| SESS-12 | `/context [all]` prints a transcript block (not a dialog): header `Context usage`; a 20×10 glyph grid (`⛁` cell ≥70% full, `⛀` part full, `⛶` free, `⛝` buffer) beside the model name, the headline `<used>/<window> tokens (<pct>%)` (CC: `22.2k/1m tokens (2%)`) and `Estimated tokens by category`: one row per non-empty category `<name>: <tokens> (<pct>%)` in the order system prompt, system tools, MCP tools, MCP server instructions, deferred MCP tools, deferred system tools, custom agents, instructions (per file), memory, skills, messages, then `Free space` and a dim `Autocompact buffer` (`Compact buffer` when auto-compaction is off). Deferred categories do not count toward the used total. `Auto-compact window:  <N> tokens` is shown when the window is not the default, with its source (configured, default for an unknown model, raised to fit what loads every request). Detail sections follow: MCP tools by server (`/mcp`, loaded vs available), custom agents grouped by source, instruction and memory files with tokens (`/memory`), skills grouped by source with `~N tokens` (`/skills`). `Suggestions` follow: context N% full, large tool results by tool, memory files using N tokens (largest named), auto-compaction off or about to run, and an over-limit line naming how far over and which command frees space. In fullscreen the detail sections collapse to a count line (`N MCP tools · N agents · N memory files · N skills`) and `/context all to expand`; `all` expands them. Values come from daemon per-category accounting, labelled as estimates; the used total and percentage use the last model call's reported input tokens when available. | PM2.7/12, PM2.3/13; UX §12.2; T-MEM-01; MEM §4.11; cap tui/28, tui/memory/12; USG §2.3 | observed | adapted: instruction and memory categories added; sxh category names | P1 | both |
| SESS-13 | `/usage`, `Usage` tab, session block titled `Session`: two aligned columns, falling back to dim plain lines when narrow. `Estimated cost:` (`$` with 2 decimals above $0.50, else 4; `(unpriced: <models>)` when some model has no price, and `(configured rates)` when a price override applies; the line is `unpriced` when no model is priced, never `$0`); `Total duration (API):` and `Total duration (wall):`; `Total code changes:` `N lines added, N lines removed` (marked partial when some writes are uncounted, omitted when unknown); `Usage by model:` one row per model `<model>: N input, N output, N cache read, N cache write ($x)` with input excluding cache reads and writes; the prompt-cache line (SESS-20); then a child-session breakdown (an sxh addition). With no usage yet the block says so instead of showing zeros. Totals cover the session and its child sessions, start at zero for a new session (`/clear`), and survive resume, reattach and other clients because the daemon stores them. The block refreshes from `usage.recorded` while open (CC shows a snapshot taken when the tab opens). Only daemon-reported values are shown (ARCH-04). Plan bars are SESS-14, provider limits SESS-26, attribution SESS-25, prices SESS-27. | PM2.7/13, PM2.3/14; T-MISC-01; FI §2.13; SUB A39; USG §2.1.1 | observed | adapted: plan-limit, credit and attribution blocks moved to SESS-14/25/26; unpriced instead of list-price estimates | P1 | both |
| SESS-14 | Plan-limit display: bars `Current session` (5-hour window), `Current week (all models)`, `Current week (Sonnet only)` and other per-model limits with `N% used` and `Resets <time>`; credit rows; the usage-credits row (`Unlimited`, `$X spent`, `/usage-credits to …`); last-known bars on fetch failure with `r` to retry; rate-limit warnings (`You've used N% of your 5-hour limit · resets <time>`, `Approaching your 5-hour usage limit — … wrap up the current step.`). | PM2.7/14; FI §2.13; USG §2.1.3, §2.9 | binary | n.a.: Anthropic subscription feature (no Anthropic account in sxh); sxh shows provider-reported limits only (SESS-26) and cost from its own price table (SESS-27); provider rate-limit retries are REND-17 | P3 | — |
| SESS-20 | Prompt-cache line in the `/usage` session block, main conversation only: `Prompt cache (main):   N requests · X% of input tokens from cache · <misses> · <rebuilds> · <state>`. Misses: `no misses` or `N misses (last <dur> ago — likely cause: <cause>, <N> tokens re-cached)`, where a miss is a request that re-processed more than 5% and at least 2,000 tokens it could have read from cache, not explained by compaction; causes the daemon can detect (system prompt changed `(+N chars)`, tool definitions changed `(+a/-r)`, model changed, effort changed, earlier messages changed, TTL expired). `N expected rebuilds (compaction or tool-result clearing)` only when >0. State: `warm (<ttl> TTL, last activity <dur> ago)`, `cold — idle <dur>, next turn re-caches ~N tokens`, or `no prompt caching reported by the provider`; warm/cold only when the cache TTL is known (provider default or configured), otherwise the state part is omitted. Computed by the daemon from provider cache-token fields. The same data is the status line `prompt_cache` object (CFG-08) and may feed a footer segment. | PM2.7/21; T-MISC-01; USG §2.1.2, §2.8 | observed | adapted: warm/cold only with a known TTL (OpenAI-compatible providers report cached tokens but no TTL) | P3 | both |
| REND-13 | Turn summary: a dim line after each turn with a literal verb, the duration and the wall-clock completion time (CC: `✻ Worked for 10s · done 12:58 PM`). It adds `· N shell(s) still running` / `· N monitor still running` while background work is alive, and is replaced by `Waiting for N background agent(s) to finish` while children the turn started are still running. Tokens and cost of the turn are appended when the daemon reports them (an sxh addition: CC's line carries neither). A config key hides the line (CC `showTurnDuration`). | PM2.5/11; UX §8.1; T-BG-01; T-MON-01; USG §2.6 | observed | adapted: own verb and glyph; tokens/cost added only when reported (ARCH-04) | P1 | both |
| REND-14 | Activity line above the composer while a turn runs: a spinner, a literal label (`waiting for model`, `responding`, `reasoning`, `running <tool>`, `recovering runtime`, `reconnecting`) and `(<elapsed> · ↓ N tokens)`. `↓ N tokens` is the approximate output of the current turn so far (text, tool-call input, reasoning, and foreground child sessions), reset at each turn start and after compaction, hidden until output arrives, when the row is too narrow, and in screen-reader mode. CC derives it on the client from streamed characters ÷ 4; in sxh the figure comes from the daemon (live usage, or a daemon-side estimate from streamed deltas marked approximate) so every client agrees, and is omitted when the daemon provides neither (D19). Running hooks show `(<hook status>… n/m)`. Nothing spins while the session waits on a person. | UX §8.3; AN#1–#7, §8.4–8.5, §8.9; FI §2.16 (hook status); USG §2.5 | observed | adapted: literal labels instead of random gerunds and tips (UX §15.1); token figure from the daemon | P0* | both |
| CFG-07 | Custom status line: config `statusLine {type: command, command, padding, refreshInterval}`. The command receives session JSON on stdin; its stdout (sanitised; ANSI colours and OSC 8 links allowed) takes one row between the composer and the built-in footer, which stays (the `? for shortcuts` hint is dropped). It runs at session start and attach, and again on each assistant message, compaction end, permission-mode change, vim-mode change, a `refreshInterval` tick (≥1 s), a rate-limit window reaching `resets_at` and a warm prompt cache reaching `expires_at`; updates are debounced 300 ms (a changed command runs at once), a newer update cancels a running script, and each run has a timeout. It is hidden during help and permission prompts, and project-scope commands run only after trust. Errors appear in the status log. | PM2.9/12, PM2.3/33; T-STATUS-01; UX §12.3; cap tui/50; USG §2.8 | observed | applicable | P2 | TUI |
| CFG-08 | Status line JSON carries real values only: `session_id`, `cwd`, `model {id, display_name}`, `effort.level`, `workspace {current_dir, project_dir, added_dirs}`, `version`, `output_style.name`, `cost {total_cost_usd, total_duration_ms, total_api_duration_ms, total_lines_added, total_lines_removed}` (session totals; `total_cost_usd` omitted while unpriced), `context_window {total_input_tokens, total_output_tokens, context_window_size, current_usage {input_tokens, output_tokens, cache_creation_input_tokens, cache_read_input_tokens}, used_percentage, remaining_percentage}` from the **last** model call (input includes cache reads and writes; the percentage is input-only ÷ window, rounded and clamped; the percentages and `current_usage` are absent before the first call and after compaction until the next call), `prompt_cache {…}` when SESS-20 data exists, `rate_limits` only when the provider reports limits (SESS-26), and vim mode; plus sxh fields (session state, permission mode, pending approvals, daemon connection). Absent data is omitted. | PM2.9/23; T-STATUS-01; FI §2.17; USG §2.8 | observed | adapted: sxh fields added; `rate_limits` only provider-reported; no `exceeds_200k_tokens` (an Anthropic pricing threshold) | P2 | TUI |
| HEAD-01 | `-p "<prompt>"` (or the prompt on stdin) runs non-interactively through the daemon and exits. Output formats: `text` (the answer only); `json` (one result object with Claude Code's key names: `type`, `subtype`, `is_error`, `duration_ms`, `duration_api_ms`, `num_turns`, `result`, `stop_reason`, `session_id`, `total_cost_usd` (omitted when unpriced), `usage` (main-loop `input_tokens`, `output_tokens`, `cache_read_input_tokens`, `cache_creation_input_tokens`), `modelUsage` per model in camelCase (`inputTokens`, `outputTokens`, `cacheReadInputTokens`, `cacheCreationInputTokens`, `webSearchRequests`, `costUSD`, `contextWindow`, `maxOutputTokens`) and `permission_denials` (`tool_name`, `tool_use_id`, `tool_input`); child sessions count in `total_cost_usd` and `modelUsage`); `stream-json` (NDJSON events, the same result object last). There is no trust dialog (LAUNCH-07). | PM2.10/01; T-HEAD-01; FI §2.19; USG §2.11 | observed | adapted: Claude Code's key names (`modelUsage`, camelCase); cost omitted when unpriced (ARCH-04); sxh adds `costBasis` in `modelUsage` entries and the subtypes `error_interrupted` and `error_approval_needed` | P0 | CLI |

### 4.2 New rows

| ID | Requirement | Evidence | Class | Applicability | Pri | Side |
|---|---|---|---|---|---|---|
| SESS-23 | Context-pressure notice in the footer's notification area, shown only when context use is above the warning level of the session's auto-compact window: while auto-compaction is on, dim `N% until auto-compact` (`N% context used` when the window is not enforced; `auto-compact next` at zero); while it is off, error-coloured `Context low (N% remaining) · /compact to free up space` (without the hint when compaction is disabled). It clears after compaction or `/clear`. Values come from the last model call's reported input tokens and the session window (`usage.recorded`, `session.context`). A verbose option adds the context size of the last call to the same area. | USG §2.7; Documented (statusline: context-low warning; costs) | binary | applicable | P1 | both |
| SESS-24 | Stats tab (`/stats`, or ←/→ in the settings dialog): activity across all sessions the principal can see on this daemon. `Overview`: a day heatmap, `Favorite model`, `Total tokens`, `Sessions`, `Longest session`, `Current streak`, `Longest streak`, `Active days N/M`, `Most active day`, `Peak hour`, an `Input · Output · Cache read · Cache write` total line and `Stats from the last N days`. `Models`: tokens per day per model (a small chart with legend) and per model `In · Out` and `Cache read · write` with its share. Ranges `All time`, `Last 7 days`, `Last 30 days` cycle with `r`; `ctrl+s` copies the view as text; Esc closes. Empty state `No stats yet` / `Stats appear after your first conversation`. Data comes from a daemon aggregate, never from reading transcripts (ARCH-01). | USG §2.2; Documented (commands: `/stats` opens the Stats tab) | binary | adapted: daemon-wide instead of this machine's transcripts; copy as text instead of a screenshot; CC's book and film comparisons omitted | P2 | both |
| SESS-25 | Usage attribution in the `Usage` tab: `What's contributing to your usage?` with the subtitle that figures are approximate and shares overlap, listing shares (`% of usage`) of recent usage by child-agent type, skill, extension or plugin, MCP server (only requests that consumed its results) and recurring schedule (`/loop`), for the last 24 h (`d`) or 7 days (`w`). Below it at most five recommendations for behaviours behind ≥10% of recent usage, each with its share and the command that applies it: lower effort (`/effort <level>`), compact before stepping away (cache misses), `/clear` when switching tasks (long context), check child-agent models, run fewer sessions at once (`up to N at once`), trim a large instruction file (`<file> · N tokens per request`), turn off unused skills. An optional `f` applies only the rows that are plain setting commands, after confirmation. A per-extension context footprint (`~N tok/turn`) is listed. Computed by the daemon from its usage records over the principal's sessions. Replaces the attribution sentence formerly in SESS-13. | USG §2.1.4; Documented (costs: plan usage breakdown, fix shortcut) | documented | adapted: available on every provider (CC: subscription plans only), from daemon records instead of local transcripts | P2 | both |
| SESS-26 | Provider-reported limits: when a provider or gateway reports rate-limit or spend-limit state (for example `x-ratelimit-remaining-*` / `x-ratelimit-reset-*` response headers, or a gateway spend endpoint), the daemon keeps the latest value per provider and limit, and clients show it: a `Limits` block in the `Usage` tab (`<limit>: N% used · resets <time>`), a warning notice above a threshold (`You've used N% of <limit> · resets <time>`), and status line `rate_limits.<limit> {used_percentage, resets_at}`, dropped once the reset passes. Nothing is shown when the provider reports nothing. 429 retries stay REND-17. | USG §2.1.5, §2.8, §2.9 | inferred | adapted: replaces CC's subscription bars (SESS-14) and gateway spend limit with provider-reported data | P3 | both |
| SESS-27 | Price table: cost is computed by the daemon from per-model rates `input`, `output`, `cache_read`, `cache_write` (USD per million tokens) in config, with an optional `multiplier` for contracted rates. Each per-model usage row carries its cost basis (`configured` or `unpriced`); an unpriced model's cost is omitted and labelled (ARCH-04), and `/usage` notes when some models are unpriced or when a multiplier applies. The same rates feed `/model` prices (CMD-06), the status line, `-p` JSON and any budget cap (HEAD-03). | USG §2.1.1, §2.11, §2.12; Documented (settings-reference `modelPricing`; costs) | documented | adapted: sxh ships no list prices; CC's list-price default becomes "unpriced until configured" | P2 | daemon |
| HEAD-22 | Usage metrics: the daemon exposes per-request token counts by type (input, output, cache read, cache write) and cost, labelled by model, provider and session kind (main or child), on its metrics endpoint, for scraping into the user's own monitoring. Nothing is pushed anywhere by default (HEAD-19). | USG §2.11; Documented (monitoring-usage: `claude_code.cost.usage`, `claude_code.token.usage`) | documented | adapted: pull metrics on the daemon's own endpoint instead of OTLP export | P3 | daemon |
| EXT-24 | Hook inputs carry usage context: `SessionStart` on resume or attach gives the context size (`context_tokens`), seconds since the last response and whether the prompt cache has likely expired; `Stop` gives the turn's usage when reported. | USG §2.10; T-BG-01; T-FS-01 | observed | adapted: only fields the daemon reports; no USD estimate unless priced (SESS-27) | P3 | daemon |

---

## 5. sxh today and suggested traceability

Checked on `main` at `06c4d90` and on TUI-4's unmerged branch `origin/worktree-agent-a7f64b7d0ae6dec58`.

**Daemon, on `main`** (`docs/protocol/models.md`, `docs/protocol/history.md`):

- `session.usage {session_id, include_children?}` returns several kinds of figures:
  - token counts: `totals`, `by_model[]` and `by_turn[]` (the latest 500), each with disjoint `input`, `output`, `cache_read` and `cache_write` counts;
  - cost: `cost_micro_usd`, `priced` and `unpriced_requests`;
  - time: `api_ms` and `requests`, plus `wall_ms` (the sum of the session's turn wall times);
  - code changes: `lines_added` and `lines_removed`, with `lines_partial`;
  - child sessions, rolled in when `include_children` is set.
- `runtime.usage {since?}` returns daemon-wide totals by model, with a `24h`/`7d` window and a session count.
- `usage.recorded` arrives once per completed model call and carries `session_totals`. It is not live while a call streams.
- Prices are set per model through `models[].pricing` (USD per million tokens), with no multiplier. An unpriced model is labelled unpriced.
- `session.context` returns:
  - estimated categories `system`, `instructions`, `memory`, `tools`, `messages` and `compaction_summary`;
  - the real `last_input_tokens` (input plus cache read plus cache write of the last call);
  - `context_window` with its source;
  - `threshold`, `auto_compact` and `auto_compact_ratio`.
  It does not separate MCP tools, deferred tools, skills or agents.
- Nothing reports cache TTL, warm/cold state, misses or the last activity time.
- Nothing reports provider rate-limit headers.
- `/metrics` exists (`internal/server/http.go`) but carries no token or cost series.

**TUI**:

- `main` has none of the usage surfaces. TUI-4's branch has them, as follows.
- `/usage` with aliases `/cost` and `/stats`. Both aliases open the same `Session` / `All sessions` pane. `/stats` does not open a Stats tab, and `/cost` does not reorder anything.
- The rows are `Total cost`, `Total duration (API)`, `Total duration (wall)`, `Total code changes`, `Requests` and per-model rows.
- The settings dialog has `Status · Config · Usage` and no `Stats` tab.
- `/context [all]` shows a grid and categories for system prompt, tools, instruction files, memory files, compaction summary and messages, with instruction and memory file lists.
- The footer shows `<model> · ctx N%`, computed from `last_input_tokens`. There is no `until auto-compact` notice.
- The status line command and JSON work (CFG-07 and CFG-08 are marked done on the branch).
- The turn summary uses `Working`/`Worked` and shows no tokens.
- **Headless:** `sxh-tui -p` prints text only. `--output-format json` and `stream-json` are refused (`cmd/sxh-tui/headless.go:37`, D15).

| ID | Suggested status | One-line note |
|---|---|---|
| CMD-14 | partial | TUI-4: aliases work, but `/stats` opens the Usage pane, not a Stats tab, and `/cost` does not reorder (no plan section exists to reorder) |
| CMD-51 | partial | `/usage` and `/status` immediacy is per TUI-4's queue; add `/autocompact`; decide whether `/context` stays immediate |
| SESS-12 | partial | TUI-4 grid and categories done; daemon lacks MCP/skill/agent/deferred split, window-source line wording, suggestions and the fullscreen collapse |
| SESS-13 | partial | Daemon figures done; TUI-4 layout close (`Total cost` vs `Estimated cost:`, extra `Requests`); live refresh and the empty-state line to check |
| SESS-14 | n.a. | Anthropic plan bars; replaced by SESS-26 and SESS-27 |
| SESS-20 | gap | Daemon reports cache read/write tokens but no TTL, warmth, misses or causes |
| REND-13 | partial | TUI-4 turn summary exists with `Worked for`; no hide setting; tokens/cost suffix not shown |
| REND-14 | partial | Labels and elapsed time exist; no live output figure (D19: per-call usage only) |
| CFG-07 | partial | TUI-4 done for debounce, sanitising and hiding; check the extra triggers (compaction end, mode change, cache expiry) and cancelling an in-flight script |
| CFG-08 | partial | TUI-4 fields done; `context_window` last-call semantics, `current_usage` and `prompt_cache` to verify or add |
| HEAD-01 | gap | `-p` is text only; JSON output with usage and cost is D15 |
| SESS-23 | gap | Data exists (`session.context` threshold, `last_input_tokens`); footer shows only `ctx N%` |
| SESS-24 | planned | `runtime.usage` gives totals by model; needs per-day buckets, streaks, peak hour; TUI tab absent |
| SESS-25 | gap | No attribution by skill, MCP server or agent type in usage records |
| SESS-26 | gap | Adapters ignore rate-limit headers |
| SESS-27 | partial | Per-model prices and the unpriced label done; no multiplier and no per-row cost basis in `/usage` |
| HEAD-22 | gap | `/metrics` exists without token or cost series |
| EXT-24 | gap | SessionStart and Stop hook inputs carry no usage fields |

---

## 6. Not verified

- **Not observed live**, because no claude.ai account was available:
  - plan bars, attribution, recommendations and the `f` fix;
  - rate-limit warnings, the usage-limit wait and the resume-cost dialog.
  These come from the binary and the docs only.
- **Stats tab:** not observed live. Its layout comes from the binary strings, so the order of the heatmap and the labels may differ on screen.
- **Spinner counter:** that the `↓ N tokens` figure is characters ÷ 4 is read from minified code (B:766065). The docs say only "approximate".
- **Turn summary budget part:** what triggers it (`N / M (x%)`) is unknown. A token-budget feature is gated, and its user-facing switch was not found.
- **`/context` meta message:** whether the Markdown report reaches the model.
- **Cost warning:** the text behind `DISABLE_COST_WARNINGS` was not found.
- **Verbose footer counter:** its exact rendering was not captured.
- **Session block snapshot:** that the block does not refresh while open is inferred from a memo slot (B:782892), not observed.
