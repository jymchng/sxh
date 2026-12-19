# Answers to the owner

Every answer given to the project owner in the chat is also recorded here,
newest first (rule in `CLAUDE.md` and `AGENTS.md`, "Answers to the owner").

## 2026-12-19 10:25 CET — Outstanding work for v0.1.108

**Owner:** Is there any outstanding work for v0.1.108? Then: add the
changelog and the OWN row and push (OWN-090).

**Answer:** The release itself was done: `ci` passed on both pushes of
main (f2929f9c1 tagged, 693efe2c3), v0.1.108 is published, OWN-087 and
OWN-088 are done, and the worktree is removed. Two gaps of mine were
open, and both are now fixed:

- CHANGELOG.md had no v0.1.108 entry; it now has one.
- The screenshot instruction had no REQUIREMENTS row; it is now OWN-089,
  open, paused at the owner's "wait".

On the owner's side, the installed sxh and the running daemon are still
0.1.98. The SearXNG preset works there, but the new `http`, `command`
and `mcp` backends and the budget refill need v0.1.108 and
`sxh daemon restart`.

## 2026-12-19 10:25 CET — Was WebSearch tested with a real sxh run and screenshots?

**Owner:** Did you test WebSearch with a real run of sxh and take
screenshots?

**Answer:** Real runs, yes. Screenshots, no. Each check was a
non-interactive `sxh -p --output-format stream-json` run against the live
SearXNG instance, through a real sxh-daemon (a scratch home, and your own
daemon earlier in the day). The tool call and the result the model saw
were read from the JSON events:

- the `searxng` preset with the Bearer token from `env` (your setup);
- a hand-written `http` description with `${SEARX_TOKEN}`, `siteFilter`
  and `allowed_domains: ["docs.python.org"]`, which found
  `https://docs.python.org/3/library/asyncio.html`.

Not done: no interactive TUI session, so no screenshots of the
`Web Search("…")` row, the `Did N searches in Ns` line or the permission
prompt with the new backends. That rendering is unchanged and covered by
the existing TUI tests (TOOL-17), but it was not looked at live. The
`command` and `mcp` backends were tested only in Go tests (the `mcp` one
end to end against a real daemon and a test MCP server), not against a
real engine. Offered: a TUI run in tmux with captured screens of a
search through your SearXNG.

## 2026-12-19 08:20 CET — Any search engine implemented and released (v0.1.108)

**Owner:** Implement the "any search engine" design, then PR -> dev ->
main -> release, and update PROGRESS.md (OWN-087). Note it in the
disparity file as a difference from Claude Code where sxh is more
flexible (OWN-088).

**Answer:** Done in PR #14, merged into dev, released as v0.1.108.
`daemon.web.search.backend` now also takes:

- `http`: any JSON search API described in settings. It has a URL (or
  POST body) template with `{query}`, `{count}`, `{url}`, `{api_key}`,
  and headers whose `${NAME}` values come from the environment or the
  settings `env` block, so no key is written in the file. Dotted paths
  give the hits and each hit's title, URL and snippet. `siteFilter`
  handles `allowed_domains`, and the hits are always filtered by
  domain. `brave`, `tavily` and `searxng` are now presets of it, and an
  `http` block overrides preset fields.
- `command`: a helper program that gets the query as JSON on stdin and
  prints `{"results":[...]}`. It has a timeout and an output cap, and
  only user or managed settings can set it.
- `mcp`: a tool of one of the session's MCP servers runs behind
  WebSearch.

All three are checked when the daemon starts, and their errors say
what failed (for example HTTP status and body, a missing `${NAME}`, or
exit status and stderr). WebSearch keeps Claude Code's name, input,
result text, budget and permission rules. The gaps are fixed too:

- The budget refills about 100 searches an hour in interactive
  sessions, as Claude Code does. `SXH_WEB_SEARCH_REFILLS_PER_HOUR` and
  `web.search.refills_per_hour` override the rate.
- "US-only." is left out for other engines.
- The web-search keys are covered by `SXH_SUBPROCESS_ENV_SCRUB`.

The difference is recorded in `docs/differences-from-cc.md`. Reference:
`docs/daemon-settings.md#web`. A live check through a hand-written
`http` description of your SearXNG (token from `${SEARX_TOKEN}`) found
the asyncio docs page.

Release: the first `ci` run failed on two flaky tests that predate this
work, and both are fixed at their cause:

- When the daemon's job runner stopped, a queued job could start with a
  context that was not cancelled.
- SIGTERM cancelled running turns before the daemon marked itself as
  shutting down, so the agents view did not show them as stopped.

`ci` then passed on its first attempt, and v0.1.108 (tagged on
f2929f9c1) is published with 10 assets.

## 2026-12-19 08:10 CET — SearXNG Bearer token in settings.json

**Owner:** SearXNG now uses Bearer token authentication; adjust the
settings.json (OWN-086).

**Answer:** Done. sxh's `searxng` backend already sends
`Authorization: Bearer` from `SXH_SEARXNG_API_KEY`. `~/.sxh/settings.json`
now has `"env": {"SXH_SEARXNG_API_KEY": "<token>"}`, and
`daemon.web.search.url` is the plain instance URL (the old password is
removed). The file stays `chmod 600`. The two pastes of the token in the
chat were cut short (63 and 61 characters, both 401); the 32+32 split
gave the full 64-character token (200, 20 results). After
`sxh daemon restart` a live search through the instance answered from its
hits. Caution: the token is visible to commands the model runs
(`printenv`), and `SXH_SUBPROCESS_ENV_SCRUB` does not strip it. The fix
is to add the web-search key to the scrub list (not done). A new token
needs no daemon restart; edit the `env` value only.

## 2026-12-19 07:55 CET — Claude Code parity of the search backends; SearXNG password; web search turned on

**Owner:** Are these patterns supported by Claude Code too? I want 100%
Claude Code parity (OWN-084). SearXNG now has a password: how must
settings.json change, and make the change to `~/.sxh/settings.json` to
turn web search on now (OWN-085).

**Answer:** Not supported by Claude Code. None of sxh's search backends
exist there, neither the shipped `provider`/`brave`/`tavily`/`searxng`
nor the proposed `http`/`command`/`mcp`. Claude Code's WebSearch only
runs Anthropic's `web_search_20250305` server tool or a search its host
supplies. A custom engine is an ordinary MCP tool, with `WebSearch`
denied (2.1.353 managed policy can also turn it off:
`disabledBuiltinTools`, `builtinToolPolicy`). Strict parity for SearXNG
means a SearXNG MCP server in `mcpServers` plus
`"permissions": {"deny": ["WebSearch"]}`, and no sxh search backend. The
backends are listed as a deliberate difference. Keeping or removing them
is the owner's call.

Password: the backend has no username/password setting, but credentials
in the URL work (Go sends Basic auth from `user:password@`). Done in
`~/.sxh/settings.json`: `daemon.web.search` = `backend: searxng`,
`url: https://searxng:<password>@8888-agrizbdbepgw6qpjzqphgv4fz4.instabox.tech`.
The file is now `chmod 600`; the backup (no password) is
`~/.sxh/backups/settings.json.before-searxng-20261219`. The daemon was
restarted (its 28 sessions were idle; its environment and sockets were
kept). A live `sxh -p` on `local/gpt-6-luna` searched the instance and
answered from it. Without credentials the instance answers 401.

## 2026-12-19 07:45 CET — SearXNG through settings.json; how Claude Code searches; any search engine

**Owner:** Study how sxh can support the SearXNG instance at
https://8888-agrizbdbepgw6qpjzqphgv4fz4.instabox.tech/ just via its
settings.json, and how Claude Code supports web search (OWN-081). Then:
study AGENTS.md (OWN-082); JSON output is now on in SearXNG; report what
sxh must do to enable any search engine (OWN-083).

**Answer:** sxh already has a SearXNG backend
(`GET <url>/search?q=…&format=json`). At first the instance returned 403
for `format=json`, because SearXNG serves only `html` by default. Once
JSON was turned on, this in `~/.sxh/settings.json`, then
`sxh daemon stop`, is all it takes:

```json
{ "daemon": { "web": { "search": {
  "backend": "searxng",
  "url": "https://8888-agrizbdbepgw6qpjzqphgv4fz4.instabox.tech" } } } }
```

Verified end to end: a `sxh -p` run on the gateway model searched through
the instance and answered from it. The model loaded WebSearch through
ToolSearch and the hits came back in Claude Code's format. Domain
filters work. On an anthropic provider set `backend` explicitly, because
`auto` keeps Anthropic's server search there.

Claude Code 2.1.353 has no setting for a search engine of your own.
WebSearch is a side request with Anthropic's `web_search_20250305` server
tool. It is gated by the `allow_web_search` policy and the provider:
first party on, the Claude apps gateway off, Bedrock and Mantle only with
`CLAUDE_CODE_ENDPOINT_SERVES_WEB_SEARCH`. Its alternatives are host or
cloud services. A custom engine reaches it only as an MCP tool, with
`WebSearch` denied in settings, or behind an `ANTHROPIC_BASE_URL` gateway
that implements the server tool.

To support any search engine, sxh must turn its closed backend list into
settings. An `http` backend (URL/body template with `{query}`, headers
with `${ENV}` keys, dotted paths to results, title, URL and snippet, with
brave, tavily and searxng as presets) covers every JSON API. A `command`
backend (a helper program, JSON in and JSON out, user or managed settings
only) covers everything else. Optionally an `mcp` backend maps WebSearch
onto an MCP server's search tool, which is Claude Code's route. Also:
validation, drop `US-only.` from the description for non-Anthropic
backends, docs and tests.

Gaps found: sxh's search budget does not refill, while Claude Code's
interactive sessions refill 100 calls an hour. The description says
`US-only.` for every backend. Details:
`docs/cc-parity/web-search-searxng.md` (§5 for any engine), facts in
`docs/cc-parity/knowledge/03-tools.md`, branch `study/searxng-web-search`.

## 2026-12-19 07:00 CET — onlybash released the session id headers

**Answer (status, no question):** onlybash v0.8.110 (headers: X-OnlyBash-Session-Id, X-Session-Id, X-Claude-Code-Session-Id not to api.anthropic.com) and v0.8.111 (a hub turn to a subagent or teammate sends the main conversation's id; TestHubTurnToSubagentSendsMainID) are released, 7 assets each; main CI run 50451148635 succeeded (checked from here). The owner approved v0.8.111 in the onlybash session.

## 2026-12-19 06:05 CET — onlybash's session id headers; fix the gap and release

**Owner:** Ask the onlybash session to fix the gap and cut a release.

- onlybash reported PR jymchng/onlybash#112 (into dev, open, mergeable): X-OnlyBash-Session-Id, X-Session-Id and X-Claude-Code-Session-Id (not to api.anthropic.com), the main conversation's id for subagents and teammates, all three adapters. Gap: a teammate messaged directly from the agents hub sends its own id.
- Relayed: fix that path (the main conversation's id, with a test), then merge and release under onlybash's release rules, and reply with the version, release link and run results.

## 2026-12-19 05:50 CET — Asking onlybash to send the session id too

**Owner:** Send a message to the "onlybash Main" session asking it to implement the same for onlybash. (Then gave its socket address.)

- The session was not in the list of reachable sessions; with the address the owner gave, the request was delivered to its inbox. It describes the three headers and their rules, what Claude Code 2.1.353 sends, Command Code's `session_id_required` (from 2026-12-23), and sxh's implementation (internal/providers/sessionid.go) for reference. It asks that session to reply when done.

## 2026-12-19 05:35 CET — What v0.1.107 releases; variable expansion in Claude Code's custom headers

**Owner:** "So can you summarize what are we releasing." / "Does claude code allows for environment variables expansions for custom headers?"

- **Release:** every model request carries the conversation's session id: `X-Claude-Code-Session-Id` (every endpoint except api.anthropic.com), `X-SXH-Session-Id` and `X-Session-Id` (every endpoint); the main conversation's id for subagents and teammates; the same across `--resume`/`--continue`; a custom header of the same name wins. Command Code's `session_id_required` needs no setting. Also three fixes found by ci: a daemon stop could leave a turn RUNNING (resumed as a crash; now interrupted, the hub reads `stopped`), and two test races (TestOverviewIntentAndPrompt, TestContextCachedEqualsFresh).
- **Expansion (live probe, 2.1.353):** no. `ANTHROPIC_CUSTOM_HEADERS` is sent as written (`${FOO}`, `$FOO`, `${NOPE:-dflt}` literal) from the process environment and from settings.json `env`. `customHeadersHelper` runs in a shell, so the shell expands variables, but it gets no `CLAUDE_CODE_SESSION_ID`. Only MCP server configs expand `${VAR}` / `${VAR:-default}`. sxh behaves the same. Recorded in docs/cc-parity/knowledge/16-env-vars.md.
- **Open question:** should `X-Claude-Code-Session-Id` also go to api.anthropic.com (currently not, per the 2026-12-10 decision)?

## 2026-12-19 04:40 CET — Session id headers (v0.1.107)

**Owner:** Implement the code change, following AGENTS.md: send X-Claude-Code-Session-Id and X-SXH-Session-Id; find out what Claude Code sends for the session id. "You implement yourself." "Send X-Session-Id also." "Continue to send x-claude-code-session-id."

- **What Claude Code 2.1.353 sends (live capture):** `X-Claude-Code-Session-Id: <session UUID>` on every request, the `--session-id` value when given; the same on `--resume` and `--continue`; new after `--fork-session` and for a new session; a subagent's requests carry the main conversation's id; the value equals `metadata.user_id`'s `session_id`. Also `x-app: cli`. Notes: docs/cc-parity/captures/cc-2.1.353/session-id/NOTES.md.
- **What sxh sends now:** the conversation's session id (`ses_…`; the main conversation's for subagents and teammates) on every model request, helpers and web search included, as `X-Claude-Code-Session-Id` (every host except api.anthropic.com, owner decision 2026-12-10 kept), `X-SXH-Session-Id` and `X-Session-Id` (every host). A configured header of the same name wins. Command Code then needs no setting.
- **Verified:** unit and wire tests, the parity harness (new class `b-sxh-session-id`), and a live sxh run (main turn, `--continue`, subagent: one id throughout).
- **Open question:** should `X-Claude-Code-Session-Id` also go to api.anthropic.com? It currently does not, under the 2026-12-10 decision.

## 2026-12-19 03:55 CET — Command Code session_id_required and OpenCode's session ID, by configuration only

**Owner:** Study how sxh can support Command Code's `session_id_required` and OpenCode's session ID with configuration only, no code changes. Can it be just a `~/.sxh/settings.json` change?

- **What Command Code wants (enforced from 2026-12-23 00:00 UTC):** a `CommandCode-Session-Id` header with one value per conversation (printable ASCII, up to 256 characters). Fallback headers are accepted, including OpenCode's `x-session-id` and Claude Code's `X-Claude-Code-Session-Id`. The docs say some body fields are read too, but name none.
- **settings.json alone: yes, but only with one fixed value.** Tested on 0.1.106: a provider in `~/.sxh/settings.json` with `"headers": {"CommandCode-Session-Id": "<value>", "X-Session-Id": "<value>"}` sends both headers and avoids the 400. Every conversation then shares that value, so Command Code cannot tell conversations apart. settings.json has no variable expansion, and `customHeadersHelper` runs once per daemon and is cached by its command text, so neither can give a per-conversation value.
- **settings.json + `"promptCacheKey": true`:** sends `prompt_cache_key` = the sxh session ID (`ses_…`), one per conversation and kept on `--continue`. Command Code does not document reading this field (only hinted by its DeepSeek Harness note); untested against the real API.
- **Per conversation, with no code change:** settings.json `"headerEnv": {"CommandCode-Session-Id": "SXH_CONVERSATION_ID", "X-Session-Id": "SXH_CONVERSATION_ID"}`, plus a value for each session through `sxh --settings '{"env":{"SXH_CONVERSATION_ID":"<uuid>"}}'` (a shell wrapper or alias). Tested: each session sends its own value. On 0.1.106 the same `--settings` must be given again on `--resume`/`--continue`; otherwise the header is dropped. On 0.1.27 the stored value was kept. `sxh --resume <uuid>` after `--session-id <uuid>` failed with "session not found".
- **Recommendation:** an exact match (one header per conversation, set automatically) needs a small code change: send the sxh session ID as a header, as Claude Code sends `X-Claude-Code-Session-Id`. Until then, use the settings.json `headers` plus `promptCacheKey` setup above.
## 2026-12-18 — Questions: 2.1.352, signed-in runs

**Owner (asked):** 2.1.352 parity → "After 2.1.351 is closed"; signed-in runs → "Yes, up to 20 more".

**Answer:** Two agents start now to close 2.1.351. (1) close351: narrow the two too-broad comparison categories so hidden differences show and fix them, /design-sync re-copied from 2.1.351, `/mcp` "Clear authentication" revoking the token, and the remaining sxh-bug differences (stream-json message details, /model in the conversation, the help agent's prompt). (2) signedin: at most 20 more runs of your signed-in Claude Code (harmless prompts, empty scratch folder, account details scrubbed before commit) to observe what only shows signed in (the refused-tool marker, auto mode's subagent card, managed-hook wording, the changelog items marked unknown), then match sxh where it applies. The SDK leftovers agent continues. 2.1.352 starts when these land.

## 2026-12-18 — v0.1.106 released: the hub follow-up

**Answer (status, no question):** v0.1.106 is released (ci 50328440349, first attempt; 10 assets). As Claude Code 2.1.351: a turn whose worker or daemon died is respawned after 10 s with Claude Code's resume prompt (row `exit -1; respawning`; at most 20 starts, 3 fast crashes give up); a daemon stop reads `stopped`; every hub dispatch, and the session the hub opens from, is a background session, so the end-of-turn verdict applies to all; Ctrl+X also ends a session's background subagents, shells, monitors and wake-ups; sandbox prompts read `allow network: <host>`. The agent emptied the shared Go build cache during cleanup (slower builds only). Running: the SDK protocol's remaining parts.

## 2026-12-18 — v0.1.105 released: the SDK control protocol for -p

**Answer (status, no question):** v0.1.105 is released (ci 50314809637, first attempt; 10 assets). `sxh -p` with stream-json in and out now answers Claude Code 2.1.351's SDK control requests and sends can_use_tool, hook_callback and mcp_message, as you decided; the init lists the 5 capabilities whose behaviour matches Claude Code's. Not built yet (next round): send-now and requeue on interrupt, idle and wakeup lifecycle events, unanswered questions, SDK MCP list changes, rewind replacing a restart, the merged message after an interrupt. Running: the hub follow-up.

## 2026-12-18 — v0.1.104 released: the agents hub's groups

**Answer (status, no question):** v0.1.104 is released (ci 50308059863, first attempt; 10 assets) with the fix for your hub report. Cause: the hub grouped sessions only by whether a turn ran and ignored the end-of-turn job verdict sxh already computed, and did not refresh when that verdict came in. Now, as Claude Code 2.1.351: a finished turn whose job goes on, busy subagents or teammates, pending wakeups and a finished /loop stay Working; a blocked job, a trailing question or a retryable API error needs input; failures show red; Esc keeps the group, Ctrl+X stops; Claude Code's waiting texts; no stalled group. The verdict request now uses the session's model with 3,072 max tokens, as Claude Code (costs more per finished background turn). The first ci run failed on a test that read the status before it was written; fixed. Running: a hub follow-up (restart a killed turn, every hub dispatch a background session, stop and background agents, the sandbox prompt's text) and the SDK control protocol for -p.

## 2026-12-18 — v0.1.103 released

**Answer (status, no question):** v0.1.103 is released (ci 50294857806, first attempt; 10 assets): attribution texts and screens as Claude Code 2.1.351, per-daemon mods state, a race-detector job for the daemon packages. The first ci run failed: a change from the signed-in probe kept two init fields that Claude Code with an API key leaves out; reverted for API keys (sxh never signs in), and merges now always run the comparison test. In flight: the agents hub's groups (your report). Next: the SDK control protocol for -p.

## 2026-12-18 — The agents hub classifies sessions wrongly

**Owner:** "sxh agents hub do not classify the session as completed, etc. accurately, please investigate."

**Answer:** Investigating. The group comes from the daemon's session overview (internal/agents/overview.go: needs input on a pending approval or question; working while a turn runs or is queued, or a shell job runs; everything else completed) and the hub's groupOf. A likely cause: once a turn ends, a session whose background command, subagent, Monitor or teammate is still running, or that waits on a wakeup or /goal, is put under Completed; that rule was never checked against Claude Code. An agent compares every case with Claude Code 2.1.351's agents view side by side (just finished, background work still running, waiting on a prompt or question, stalled, failed, interrupted, stopped, queued, background start, shell job, and the moves between groups) and fixes each to match, with tests.

## 2026-12-18 — Status for 100% parity

**Owner:** "What is the status for 100% parity?"

**Answer:** Not at 100% yet; what is left is listed and has owners.
- Side-by-side comparison against 2.1.351: sxh-bug differences went 1,139 → 60 on the last full run (5,304 differences, all classified); the screens fixes merged since remove the 41 screen ones, leaving about 19: stream-json message and result details (15), `/model` recorded in the conversation (3), the help agent's prompt (1). To confirm with a full re-run after v0.1.103.
- Hidden by two too-broad "deliberate" categories: older Bash tool text and some prompt sections; to be narrowed so they show.
- Not built: Claude Code's SDK control protocol for `-p` (you chose to build it; starts after the races merge).
- 2.1.347–2.1.351 changelog rows: all but two settled. Open: D347-44 (`/design-sync` skill is still the 2.1.337 copy) and the revocation half of D347-15 (`/mcp` "Clear authentication"). 6 rows cannot be checked offline.
- Deliberate differences you decided (logo, the word "sxh", no identity headers, SubagentHandback on, no prices, AGENTS.md, …) stay and are not counted as gaps.

## 2026-12-18 — Have we cut a release?

**Owner:** "Have we cut a release?"

**Answer:** Not since v0.1.102 (released earlier today, 10 assets). v0.1.103 is not cut yet: the attribution and screens fixes are merged into dev and the screens merge's tests are still running (the machine's load reached 32); then the races branch is merged and tested, and v0.1.103 is released once main's ci passes on the first attempt.

## 2026-12-18 — The SDK control protocol for -p

**Owner (asked):** build Claude Code's SDK control protocol for `-p` → "Build it".

**Answer:** The signed-in probe (2 of the 10 allowed runs) showed the 30 stream-json capabilities are the same signed in or not: each names a behaviour of Claude Code's SDK control protocol, which sxh does not answer yet. An agent will build it for `sxh -p` as Claude Code 2.1.351 does, after the races branch is merged (it touches the same files); the list fills in as each part lands. Also from the probe: with `served_by_anthropic`, sxh now keeps `original_cwd` and `additional_directories`; the plugin list is explained by observation (sxh leaves out telemetry, privacy, feature-flag and chart plugins it does not have).

## 2026-12-18 — Logo and the auto-mode notice's word

**Owner (asked):** welcome logo → "Keep sxh's logo"; auto-mode notice → "Keep \"sxh\"".

**Answer:** Both stay as they are (decision A1; differences-from-cc.md §3), recorded as b-tui-logo and b-tui-product-name. The attribution and screens streams are merged into dev: on their runs, a-attribution 151 → 0 and a-tui 29 → 0. The races stream (with the signed-in probe) is still running; then v0.1.103 and a full comparison re-run.

## 2026-12-18 — Questions: next work, test races, a signed-in probe, the stray file

**Owner (asked):** next work → "Follow what claude code does"; the test-only races → "Follow what claude code does."; a signed-in Claude Code probe → "Yes, a few runs"; 15-12-2026-2319.txt → "Delete it".

**Answer:** Three agents start now. (1) Attribution wording (151 differences) and (2) screens (29), each fixed as Claude Code 2.1.351 does, then v0.1.103 and a comparison re-run. (3) Test races: each daemon gets its own setting instead of a package global (Claude Code runs one process per session, so it has no counterpart; I took the fix that leaves nothing shared), and the packages join CI's race job; the same agent makes at most 10 short `-p` runs of your signed-in Claude Code (harmless prompts, scratch folder, init and result messages only, account details scrubbed before commit) to replace the guessed stream-json init fields. The stray file is deleted.

## 2026-12-18 — v0.1.102 released

**Answer (status, no question):** v0.1.102 is released (ci 50242702343, first attempt; 10 assets). It carries Claude Code's model aliases on Anthropic providers and the side-by-side comparison fixes: sxh-bug differences against 2.1.351 went from 1,139 to 184 of 4,772, all classified. Left in class a: the attribution line's wording (151) and screen differences (29). The first ci run failed on a timing fault in a new test (the race job), fixed. Test-only races where several daemons in one process write package globals are noted in PROGRESS.md; one fixed.

## 2026-12-18 — What's the update?

**Owner:** "What's the update?"

**Answer:** v0.1.101 is released; on dev since then: the side-by-side comparison against 2.1.351 and its fixes (sxh-bug differences 1,139 → 990 on the same runs). Two agents running, both committing as they go: model aliases (aliases resolved on Anthropic providers, plan-mode models for `opusplan`/`haiku`, `[1m]` with the 1M-context beta, `/model` rows, names in messages and the header; 3 commits) and the remaining comparison findings (`stream-json` init lists, `/context` counted with count_tokens as Claude Code, `-p` usage on resume, compaction figures; 4 commits). Next: merge both, release v0.1.102, re-run the comparison. Machine: about 11 GB of memory free, load 3–5.

## 2026-12-18 — Side-by-side comparison against 2.1.351; model aliases; SubagentHandback

**Owner (asked):** (1) add Claude Code's model aliases (`sonnet`, `opus`, `haiku`, `opusplan`, …) to sxh's Anthropic provider; (2) keep SubagentHandback on in interactive sessions (Claude Code without a claude.ai login has it off): **keep it on**.

**Answer:** The comparison re-run against 2.1.351 (75 runs, 0 unclassified) brought sxh bugs (class a) from 1,139 differences to 1,019; on the same 73 runs as before, 990. Fixed on the way: print-mode `modelUsage.maxOutputTokens`, thinking and task fields in stream-json, the `-p` background-command text, the auto-mode classifier's rule list, a third title request after a task notification. Left as class a by owner decision: the identification headers (no Claude Code identity, 2026-12-10) and SubagentHandback (kept on today). Next: an agent adds the model aliases; the remaining class-a groups (tool texts for teams, `/context` token counts, compaction figures, `/model` in the conversation, stream-json init lists) follow.

## 2026-12-17 — v0.1.101 released (Claude Code 2.1.351 parity, rounds 2 and 3)

**Answer (status, no question):** v0.1.101 is released (ci 50174392762 on the fourth run, first attempt; 10 assets). Rounds 2 and 3 probed every open 2.1.347–2.1.351 row against 2.1.351 and sxh and fixed what differed (shell and processes, providers and settings, plugins and MCP including plugin options, sessions and -p including -p /goal, screens). The three failed ci runs before it found one real bug (a data race at daemon shutdown) and test faults (a stale fixture, an old test whose finalizer closed another test's file, two timing assumptions in new tests); all fixed at their cause. Still not observable offline: the "[Tool call refused by user]" marker, the auto-mode subagent card, live sandbox probes (socat missing). Running: the side-by-side comparison against 2.1.351.

## 2026-12-17 — Questions for the owner (rm guard, PDF mentions, plugin options, plugin MCP servers)

**Owner:** "You have any questions to ask me?" Answers: (1) keep the `rm` guard wrapper in `<sxh data folder>/rm-guard/rm`, which also catches `rm` of the home folder, a top-level folder or a drive inside scripts; (2) an @-mentioned short PDF is named, not attached, as 2.1.351 does offline; (3) add plugin option storage (`plugin install --config`, secrets kept as Claude Code keeps them); (4) probe and match plugin.json `mcpServers` read together with `.mcp.json`.

**Answer:** (1) and (2) stay as built. Agent r2-plugopts started for (3) and (4), probing Claude Code 2.1.351 with a plugin bundle that declares options. Round 2 so far: the shell/settings/providers gaps and the plugins/MCP/tools gaps are merged on dev; the unchecked screen rows and the unchecked daemon/-p rows are still running.

## 2026-12-17 — Is everything okay?

**Owner:** "Is everything okay?"

**Answer:** Yes. v0.1.100 is released (ci 50098227236 passed on the first attempt of its third run; release 50100662635, 10 assets). Its first two runs failed on tests, not on sxh: four tests left behind by the 2.1.351 changes in packages nobody had run, then a send-now test racing 2.1.349's "a queued message moves a sleeping command" rule; all fixed. The four round-2 parity agents are running; memory about 11 GB free.

## 2026-12-17 — Start on the next work (in the meantime)

**Owner:** "Can you start on the next work?" … "In the meantime" (while v0.1.100's ci runs).

**Answer:** Started round 2 of the Claude Code 2.1.351 parity work, four agents in parallel, each probing Claude Code 2.1.351 and sxh side by side and fixing what differs: the unchecked interactive rows (prompt, mouse, copy, IDE, undo, screen reader); the unchecked daemon, `-p` and subagent rows; the gaps in shell, processes, permissions, settings, purge and providers (including `pkill -f`/`pgrep -f` on Linux and gateway 400 recovery); the gaps in plugins, MCP, mods and tools (including `.mcpb` bundles and McpTaskCheck). Each agent now runs the whole test package of every package it changes, since v0.1.100's first ci run failed on tests in changed packages nobody ran. v0.1.100 is tagged once its second ci run passes; the side-by-side comparison is re-run after round 2.

## 2026-12-17 — Where are we on 100% parity? Are the performance phases finished?

**Owner:** "where are we in terms of 100% parity with claude code?" and "have we finished the performance improvement phases?"

**Answer (performance):** Yes. All four phases (0–3) are released, as v0.1.96–v0.1.99; v0.1.99 went out today and the overhaul (OWN-070) is closed. Start-up makes 2 requests before the first screen (was about 40); resuming a 5,000-item session takes 0.40 s (was 1.30 s); Enter to request 35–41 ms; the warm prompt is 0.19–0.30 s on a quiet machine (target 0.5 s). Short of target: about 2 s when sxh has to start the daemon (target 1.0 s), partly the syntax highlighter you chose to keep out of the overhaul.

**Answer (parity):** Not 100%. Against Claude Code 2.1.346 it is complete on paper (1,182 of 1,211 requirements done, 29 not applicable). Claude Code 2.1.347–2.1.351 brought 216 changes: 99 done or already matching, 30 not applicable, 12 adapted, 6 off by default in Claude Code; open: 22 gaps, 12 partial, 1 differing, and 37 not yet checked. The side-by-side comparison last showed 17 groups of sxh bugs (1,139 differences), measured before today's behaviour and TUI work. 100% identical is not the goal where you decided otherwise (providers and models, the daemon, no Claude Code identity on the wire, linear screen-reader mode; docs/differences-from-cc.md). Next: release v0.1.100, re-run the comparison, then the 37 unchecked rows and the 34 gaps and partials.

## 2026-12-17 — TUI stream: Ctrl+], stall words, flagged screens

**Owner (asked):** (1) Ctrl+]: match Claude Code — the stream found that 2.1.351 keeps Ctrl+] on "open artifact" and opens a link with it only while the keyboard cursor is shown, so the earlier move to Ctrl+X ] is reverted; (2) a stalled turn is shown by colour only, as Claude Code (an owner exception to A11Y-04); (3) the after-turn permission cards (Ctrl+X O / Ctrl+X Y) and the MCP sign-in prompt, which 2.1.351 would not show offline, are built now from the bundle's strings and code.

**Answer:** The TUI stream already finished the trust dialog (warning and "No, exit" default), the gray and light theme colours, keyboard selection with Ctrl+] links, the spinner row, the rewind backup-failure texts, pasted lines in question answers and the image-chip spacing, checked against 2.1.351 captures on pty and tmux. It now reverts the artifact key, records the A11Y-04 exception, and builds the two flagged screens from the bundle, marked as inferred, with capture steps for a later check with a login.

## 2026-12-17 — Visible TUI changes of Claude Code 2.1.347–2.1.351

**Owner (asked):** (1) Ctrl+] opens the link under the keyboard selection, as Claude Code 2.1.348; sxh's "open the latest artifact" moves to a key Claude Code leaves free (a deviation recorded in docs/differences-from-cc.md); (2) the trust dialog copies both the 2.1.351 warning and "No, exit" as its default choice; (3) start the TUI stream now.

**Answer:** Stream cc351-tui started with these decisions (after-turn permission cards with Ctrl+X O / Ctrl+X Y, MCP sign-in prompt, trust dialog, gray and light theme colours, keyboard selection and links, spinner row, rewind backup-failure texts), each checked against live captures of 2.1.351 on pty and tmux. The 2.1.351 behaviour stream (long sleep, compaction, skills, hooks, /code-review, rewind, plugins, mcp list --json) is merged on dev; its merge needed one fix: `sxh -p`'s own copy of the compaction text still had the resume instruction that 2.1.347 sends only after a mid-turn compaction.

## 2026-12-17 — v0.1.99 released: the performance overhaul is complete

**Answer:** v0.1.99 is released (10 assets), with phase 3, the first Claude Code 2.1.351 parity fixes (wire, permissions), and two ci fixes found on the way (a plugin pane lost at launch by the new one-request start; Monitor hooks shared across daemons in tests). With it the overhaul (OWN-070) is closed: phases 0–3 released as v0.1.96–v0.1.99. Start-up: 2 requests before the first screen, resume of a 5,000-item session 0.40 s, warm prompt 0.19–0.30 s at low load (P3-DMN's measurement; the 0.78 s seen earlier was machine scheduling), autostart about 2 s (chroma left out). Next: the remaining 2.1.351 parity streams (behaviour stream running; the second part of the wire fixes is on dev).

## 2026-12-17 — Three Claude Code 2.1.351 wire decisions

**Owner (asked):** (1) the new `cyber-verification-status-2026-10-26` beta that Claude Code 2.1.351 sends only to api.anthropic.com: **send it**; (2) the session-title request that 2.1.351 sends a second time, byte-identical, after the turn: **copy it**; (3) the auto-mode notice: **use Claude Code's** (its text at the end of the environment message, the system-reminder form for older models) and drop sxh's own AutoModeInstructions section.

**Answer:** Implemented in the next parity stream (cc351-wire), each checked by the side-by-side harness. Note for (1): the other Claude Code-only betas on api.anthropic.com stay off (decision of 2026-12-10); only this one is sent.

## 2026-12-17 — Phase 3 shortfalls, chroma, perf runner, parity checks

**Owner (asked to be asked):** four answers.
1. Start-up targets not met (prompt 782 ms warm against 0.5 s; 2.1 s with autostart against 1.0 s): **follow-up on the daemon's session-creation writes**, keeping every write immediate (O-DMN-1). Phase 3 is released meanwhile.
2. Chroma (98–218 ms at every start): **keep the vendored copy left out** (PERF-BOOT-09 stays n.a.); the autostart target stays out of reach for that part.
3. Perf workflow: **manual only, no nightly schedule** (schedule removed; run from Actions → perf → Run workflow).
4. Parity: **both checks now**: diff Claude Code 2.1.346 → 2.1.351 and record every change; re-run the side-by-side comparison with 2.1.351 and current sxh; then fix what they find.

**Answer:** Done as decided: the perf workflow is manual only; streams started for the session-creation writes (P3-DMN), the 2.1.351 diff and the side-by-side re-run.

## 2026-12-17 — TUI hook-cost budget (v0.1.98 ci)

**Owner:** "Can increase its 50 microseconds budget. I am okay as long as sxh is faster than before."

**Answer:** Understood. The hook-cost guard (TestHookCost, PERF-TUI-15) gets a budget based on the measured values with a margin, and the fix shows that the hook is still faster than before the overhaul (v0.1.96). What made it grow since v0.1.97 is still identified and reported. The other two v0.1.98 failures (the daemon ignoring SIGTERM, SQL write transactions per tool call 11.2 against 10) are fixed at their cause.

## 2026-12-17 — Where are we on Claude Code parity?

**Owner:** "where are we on claude code parity?"

**Answer:** On paper, complete against Claude Code 2.1.346; in practice, two checks are out of date.
- Requirements: 1,211 parity requirements (performance rows excluded), 1,182 done and 29 not applicable, none partial or open.
- Knowledge base (docs/cc-parity/knowledge): 2,220 recorded Claude Code facts: 2,067 matching, 145 adapted (owner-approved deviations, docs/differences-from-cc.md: providers and models, the daemon, names and places, profiles, sxh config…), 7 not applicable, 0 differing (the last one, `sxh -p` waiting 2 s after the answer, was fixed in v0.1.96; its entry was out of date and is now corrected).
- Out of date (1): the study covers Claude Code up to 2.1.346. This machine has 2.1.347, 2.1.348, 2.1.349 and 2.1.351 installed, which have not been diffed.
- Out of date (2): the side-by-side harness (scripts/parity/run.sh: both programs against the same API stub, request by request) last ran on 2026-12-10 against Claude Code 2.1.341 and sxh 0.1.78. It then found 17 groups of sxh bugs; most were fixed since, but it has not been re-run on v0.1.98.
- The trackers are only as good as the tests: the Up-arrow history bug found today (`/effort` stopped history) was marked matching. Real use still finds differences.
Recommended next: diff 2.1.346 → 2.1.351 and re-run the harness against 2.1.351 and v0.1.98.

## 2026-12-17 — Are we ready to start the next phase?

**Owner:** "are we ready to start the next phase?"

**Answer:** Yes. Phase 2 is merged and on main as v0.1.98, waiting for its ci run (49970161322) before the tag; the Up-history fix for recalled slash commands is on dev for v0.1.99; the machine has about 12.7 GB free after the clean-up. Phase 3 ("one-shot start and pushed state") is the last phase of the overhaul. Goal: the prompt in ≤ 0.5 s warm and ≤ 1.0 s with an autostarted daemon (today about 0.5–1.3 s), and ≤ 3 non-delta requests per turn and at start-up (today 28 at start-up). Three streams in parallel: P3-BOOT (one `session.open` request from launch to the first frame; configuration steps attach without a snapshot; settings values only; only what the first frame needs runs before it), P3-WIRE (derived state such as the context figure pushed by the daemon instead of re-asked; spurious change events checked), P3-GUARD (a manual and nightly `perf` workflow tracking the timings). No owner decision is pending for it; the overhaul (OWN-070) closes with the release that completes phase 3. One side item: three test daemons ignored SIGTERM during the memory clean-up (`TestDaemonRestartCarriesKeys`); to be investigated.

## 2026-12-16 21:30 — Phase 1 done (status while the owner sleeps)

**Owner:** "/goal Implement Phase 1 entirely." and "Continue with Phase 2 after you're done with Phase 1. Write summaries saved as markdown so I can review them when I wake up."

**Answer:** Phase 1 is implemented and released as **v0.1.97** (10 assets). Targets met: context figure 2.1 ms of CPU at 2,000 items (≤ 5 ms), Enter → request 35–41 ms (≤ 80 ms), TUI per-event cost flat to 5,000 items, every write still immediate (O-DMN-1). Main's ci failed twice before the release; each failure was a real bug, fixed at its cause (memory hook file checks, a stop during start-up, a plugin status row lost to an overtaken read). Phase 2: the daemon side (no streamed text lost, compact frames, tail snapshot and paging: 5,000-item attach 12 ms in tail mode) and the TUI side (idle redraw ~0.1 µs, streamed lists 10.9 → 0.3–0.5 ms per word, search without a 1.1 s freeze) are merged on dev; the last stream (the TUI loads only the history tail, search worded as Claude Code) is running. Everything is in docs/perf/results/SUMMARY.md.

## 2026-12-16 — The rest of the phases; working while the owner sleeps

Owner: "what are the rest of the phases about?" Phase 2 (streaming and history): no streamed text lost (merged instead of dropped), compact delta frames, resume/attach loads the last ~200 items and pages older ones in (attach at 5,000 items ≤ 50 ms), the TUI redraws only when something changed, long lists and code fences stream line by line, search indexes in the background; target publish→screen ≤ 5 ms p95. Phase 3 (one-shot start and pushed state): one `session.open` request instead of ~30 at start-up (prompt ≤ 0.5 s warm, ≤ 1 s autostart), `context.changed` events and etags instead of polling (≤ 3 non-delta requests per turn), start-up hooks after the first frame, a nightly perf workflow.

Owner: no questions while asleep; follow Claude Code when in doubt, decide performance matters, Claude Code wins conflicts; continue with phase 2 after phase 1; write markdown summaries. Done: the rule is recorded (REQUIREMENTS OWN-073); the running summary is docs/perf/results/SUMMARY.md.

## 2026-12-16 — Phase 1: write timing (O-DMN-1)

Owner's answer to the integration owner's question (batch the daemon's writes at step boundaries and debounce the ~/.sxh mirror, at the cost of losing an unfinished step on a crash?): **keep every write immediate**. Phase 1 therefore drops PERF-DMN-13 (batched writes); the homestore mirror still syncs after every step (PERF-DMN-14 keeps only "hash only appended messages"). Phase 1 started with five streams.

## 2026-12-16 — Overhaul phase 0 released (v0.1.96)

Owner: "Can you please start the overhaul implementations?" Phase 0 is done and released as v0.1.96 (main ci 49782945295 green on attempt 1, release 49784949190 with 10 assets). Measured: echo while streaming 115 → 35 ms typical (829 → 71 ms worst); one streamed word ~1 ms flat to 2,000 items; daemon CPU per tool call −64 %; SQL per tool call ~550 → ~100; Enter to request 0.6–1.1 s → 0.08–0.3 s; a read behind a slow one 1.5 s → < 2 ms; `-p` tail 2 s → 0.1 s; idle daemon 0 queries/s. Two bugs fixed on the way (a closed mod pane reopening; a subagent reported as starting twice); two CI test races fixed (RPC guard depended on the environment; autofix test's fake gh). Not met, for phases 1–3: time to the prompt, sessions of 5,000+ items, the last ~100 statements per tool call. Phase 1 (state model) starts when the owner says.

## 2026-12-16 — When the context figures refresh (PERF-WIRE-06)

Owner's answer to the integration owner's question: the TUI stream had made the status line's context % and the context-low warning refresh only once a turn ends. Owner chose: **refresh after each model call, as Claude Code does**, with bursts merged by a 150 ms debounce.

## 2026-12-16 — Will phase 0 make sxh faster, and how?

Owner: "will phase 0 make sxh faster? if yes, in what ways?"

Yes, in ways you should feel, though not everywhere. Already measured (start-up stream, merged to dev): `sxh -p` ends 0.04–0.11 s after the answer instead of ~2 s; the daemon is listening ~0.3 s sooner after launch; `-p` uses half the CPU. Expected from the three streams still running (docs/perf/overhaul-plan.md): typing while an answer streams back to idle-level echo (~25–35 ms instead of ~100 ms, 170–300 ms worst) in sessions up to ~2,000 items; the gap between tool calls and daemon CPU per call down by 60 % or more (from 200–700 ms); a quick request no longer stuck behind a slow one (up to 1.1–1.6 s today); an idle daemon near zero CPU; fewer streamed words dropped. What phase 0 does not fix: time to the prompt (1–4 s, needs phase 1's two-phase start-up), resuming or searching very long sessions (phases 1–2), and very long sessions (5,000+ items) where costs still grow with length (phase 1). The real numbers go in docs/perf/results/ as each stream reports; I will tell you if any falls short.

## 2026-12-16 — Vendored chroma copy for lazy highlighting (PERF-BOOT-09)

Owner's question/answer (asked by the integration owner): loading syntax highlighting on first use saves ~18 ms of start-up init (32.7 → 14.1 ms) but needs a ~47,000-line copy of chroma's lexers in the repository. Owner chose: **leave it out**. The commit stays on `worktree-agent-p0-boot` (2e69f343); start-up gains come from phase 1's two-phase boot instead.

## 2026-12-16 (performance PRDs and overhaul plan)

**Owner:** study sxh and write PRDs to greatly increase its performance (it feels very laggy); the end goal is a plan for an overhaul or refactor.

- Written in docs/perf/: README (index and headline numbers), six PRDs (TUI rendering, wire, daemon state, start-up, history paging, perf guards in CI) and overhaul-plan.md; the four measured studies are in docs/perf/research/.
- The cause in one line: every layer recomputes from scratch, on every step, things that rarely change, and the work grows with the session.
- Biggest felt lags: typing while streaming into a long session (echo p50 ~100 ms, p95 up to 300 ms; the TUI decodes the whole session per message); 200–700 ms of daemon overhead per tool call (~550 SQL statements and ~400 session-row reads per call); any request stuck behind a slow one for up to 1.6 s; `sxh` taking 1.2–4.5 s to the prompt; `sxh -p` waiting 2 s after every answer (Claude Code exits at once; checked live).
- Plan: phase 0 guards and quick wins (no interface change), phase 1 the state model (in-memory session state, parallel requests, incremental TUI blocks), phase 2 streaming and history paging, phase 3 one-request start-up and pushed state. Each phase is a release measured against the PRD budgets; screens and Claude Code parity stay unchanged.
- Decisions still open: O-DMN-1 (batched writes change when, not what, is written), O-TUI-1 (dirty flag or Bubble Tea change), O-TUI-2 (dev-only profiling switches), linear-mode resume.

## 2026-12-16 (performance: decisions asked)

**Owner** (answers to my questions on the wire and start-up studies):
- Resume of a long session: "Option 1 but also make decoding faster": load the recent part and page older items in on scroll, keeping scrollback, ctrl+o and /export complete; and make the decoding faster (it decodes the result three times today).
- Fast streams: merge pending deltas, never drop them (the stream index may skip; the protocol docs say so).
- One request at a time per connection: answer requests in parallel, ordered per session.
- `sxh -p`'s 2 s wait after the answer: check Claude Code's `claude -p` live first and match it.

Context: the wire study (docs/perf/research/wire.md) and the start-up study (docs/perf/research/startup.md) are merged into dev; the TUI and daemon-runtime studies are still running. These decisions go into the PRDs.

## 2026-12-16 (performance study: the end goal)

**Owner:** Study the sxh repository thoroughly and write PRDs to greatly increase its performance; it feels very laggy. Then: the end goal of these PRDs is to eventually devise a plan for an overhaul or refactor to make sxh run faster.

- Four study agents are measuring sxh: TUI rendering and input latency; the daemon↔TUI wire; the daemon at runtime (SQLite, agent loop, hooks, extensions, watchers); start-up and attach. Findings go to docs/perf/research/.
- The PRDs in docs/perf/ will be written as inputs to an overhaul/refactor plan: each names the architectural cause, not only the quick fix, with budgets and benchmarks to check them. The plan itself (phases, ownership, order, risks to Claude Code parity) follows the PRDs.

## 2026-12-15 (v0.1.95 released)

- v0.1.95 is out: https://github.com/jymchng/sxh/releases/tag/v0.1.95 (10 files). CI passed on its first attempt before tagging.
- OWN-069: `⎿  N skills available` and `⎿  N agent types available` hang directly under the prompt as in Claude Code (no blank row), also late, on wrapped prompts, in ctrl+o and after a resume; linear mode shows the row; the model-fallback line now comes back after a resume.
- OWN-068: a Code Mode subagent's framing adds the end of Claude's message the user was answering (layout inferred).
- Open, recorded in knowledge 14-tui.md: the model-fallback warning row can sort below later items; a skill added mid-turn shows under that turn's prompt. Not yet compared with Claude Code.

## 2026-12-15 (v0.1.94 released: Code Mode)

- v0.1.94 is out with Code Mode (OWN-067): https://github.com/jymchng/sxh/releases/tag/v0.1.94 (10 files). Its first main ci failed on a test race unrelated to Code Mode (TestConfigChangeSkillsSource); the fix passed ci on its first attempt before tagging.
- OWN-068 (subagent block, best guess) is on dev; OWN-069 (blank row above the skills row) is in progress; both go into v0.1.95.

## 2026-12-15 (delete unused or stale worktrees)

**Owner:** delete unused worktree or stale worktree

- **No worktree was stale:** the only ones are `integ` (dev, the integration worktree), `agent-cmanswering` (OWN-068) and `agent-skillrowgap` (OWN-069), both with agents working; `git worktree prune` had nothing to prune.
- **Leftover branches deleted:** 86 local `worktree-agent-*` branches of earlier removed worktrees, each fully contained in origin/dev (their remote branches stay as history). Also a dead stub.pid file.
- **Kept:** 11 local branches whose work is not in origin/dev, all pushed (8 `salvage:` branches of `worktree-agent-a…` ids, plus bg3f-b, ccgaps and partd): CLAUDE.md keeps unmerged work until merged or the owner says otherwise. Also kept: `.claude/worktrees/race.out`, a Dec 5 test log owned by another account.

## 2026-12-15 (blank line above "⎿  1 skill available")

**Owner:** (pasted sxh's `❯ /design-taste-frontend …` prompt, a blank line, then `⎿  1 skill available`) Why is there a blank line? Is this consistent with Claude Code?

- **No, it's an sxh bug.** Claude Code hangs the row directly under the prompt, with no blank line, and puts `⎿  1 agent type available` and `⎿  2 skills available` on consecutive lines (captures cc-2.1.341/slash-a-l/add-dir-skills.txt and skill-invocation/13-queued-done.txt, 2.1.337).
- **Why sxh adds it:** the TUI draws the row as a separate notice (internal/tui/app/cmd_skills.go, `addNotice`), and the transcript puts one blank row before every block except hook rows and an API-error summary (internal/tui/transcript/model.go, `gapBefore`). No test or golden covered this row.
- **Fix:** OWN-069, `worktree-agent-skillrowgap`: no blank row before these `⎿` rows, with a golden from Claude Code's capture; released after v0.1.94.

## 2026-12-15 (Code Mode decisions answered)

**Owner** (answers to my questions): O1 "Any model"; O2/O3 "Drop gates, no restart"; O5/O7 "Accept both" (goja as it is, sxh's own prompt where Claude Code's text is unknown); the subagent "[Code Mode — what they were answering]" block: "Build a best guess".

- Recorded: OWN-067's decisions are now owner-confirmed (REQUIREMENTS.md, docs/differences-from-cc.md). O4 (background lane now) and O6 (desktop/SDK/OTel not applicable) stay as built.
- The subagent block is OWN-068: built as a best guess from the bundle's text, marked as inferred, in a release after v0.1.94.
- v0.1.94's first main ci failed on one test, TestConfigChangeSkillsSource, which wrote a skill before the skill watcher's first look at the folder (a test race from v0.1.92, not Code Mode). The test now writes again until the watcher reports the change; v0.1.94 is tagged once ci passes.

## 2026-12-15 (any questions for me?)

**Owner:** you have any questions for me?

- Yes: the seven Code Mode decisions (OWN-067) that I took as provisional defaults so the work could go on. v0.1.94 is built on them and is in main's ci now; each can still be changed:
  - O1 any model may use Code Mode (Claude Code: Opus/Sonnet/Haiku 5.5 and Fable 5.2 only).
  - O2 no gateway, account or HIPAA refusals; a goja engine self-check instead.
  - O3 no restart after the opt-in; the daemon decides per session.
  - O4 background scripts built now with the waiting lane.
  - O5 goja instead of Bun (a `const` can be declared again, built-in prototypes not frozen, approximate memory limit).
  - O6 Claude Desktop, SDK and OpenTelemetry parts not applicable.
  - O7 Claude Code's exact texts where known; sxh's own model-facing prompt elsewhere.
- One gap: the "[Code Mode — what they were answering]" block in a subagent's framing is not built, because Claude Code's code does not show its layout. Build a best guess, or leave it until it can be captured live?

## 2026-12-15 (Code Mode study done; implementation started)

**Owner:** start a study of Code Mode, then an implementation in sxh (switching it on, the REPL tool, permissions and hooks inside scripts, terminal display).

- **Study merged** (b29729dd): docs/cc-parity/code-mode-2.1.346.md, knowledge area 23, captures in docs/cc-parity/captures/cc-2.1.346/code-mode/. A live script run was not possible: Claude Code refuses Code Mode behind the local stub (gateway reason), so the REPL behaviour comes from the bundle, embedded declarations, docs and changelog.
- **Switching on:** `CLAUDE_CODE_EXPERIMENTAL_CODE_MODE=1` (shell, user settings env, `--settings`; not project settings; `0` wins), a one-time caveats dialog, a start-up line, and about 20 refusal reasons.
- **REPL tool:** the model sees only `REPL`; scripts run in one persistent sealed JS VM per session and call every tool as a global, plus `$`, `edit`, `write`, `file`, `log`; 30 s own-time default, 10 min wait cap; a background lane in auto/bypass.
- **Permissions and hooks:** inner calls are checked and hooked under their own tool names; auto mode reviews a script once; "This code was NOT run…" when a hook changed the call.
- **Terminal:** inner calls show as ordinary rows; the script is a collapsed Code row in ctrl+o only.
- **Decisions O1–O7, provisional defaults (override any):** O1 any model; O2 drop gateway/account/HIPAA gates, keep an engine self-check; O3 no restart, per-session switch; O4 both lanes now; O5 goja; O6 desktop/SDK/OTel parts not applicable; O7 exact wording where known, own text elsewhere.

## 2026-12-15 (does sxh have Claude Code's Code Mode?)

**Owner:** Can you tell me if sxh has Claude Code's "code mode"?

- **No.** sxh has no Code Mode, and it is neither in the knowledge base nor in docs/differences-from-cc.md: it was never studied. The only mentions are in a mods changelog copied from Claude Code.
- **What Claude Code 2.1.346 has** (strings in its bundle, not yet tested live): an experimental "Code Mode (experimental)". The model writes JavaScript scripts that a REPL tool runs, and the scripts call Claude Code's tools ("the calls inside a Code Mode script"). It is opt-in, with a caveats acceptance (`codeModeCaveatsAcceptedV1`), a setup review and the Claude Desktop Code tab's "public opt-in". Auto mode has special rules for it; for example, it does not run code after a hook changed the call. Its engine needs a pinned Bun ("failed Code Mode's engine check").
- **Next step, if wanted:** a study (bundle plus live run) of how it is switched on, the REPL tool's contract, permissions and hooks inside scripts, and how the TUI shows it; then the implementation.

## 2026-12-15 (v0.1.93 released: approvals as Claude Code)

- v0.1.93 aligns approvals and protected paths with Claude Code 2.1.346 (OWN-066). A skill script now gets Claude Code's ordinary Bash prompt.
  - Protected names, prompt texts and options are Claude Code's.
  - Auto mode leaves protected writes to the classifier.
  - The plan file and memory are allowed in every mode.
  - Per your decisions, stored API keys are ordinary outside reads (writes refused), and file-history, sessions and ~/.sxh.json ask instead of being refused.
- Remaining recorded differences (docs/differences-from-cc.md):
  - writes to the daemon's socket, database, logs and runtime files stay refused, because they have no Claude Code equivalent and writing them breaks sxh;
  - the sandbox's empty `.sxh` mount;
  - "High risk" kept for dangerous commands and critical removals.

## 2026-12-15 (v0.1.92 released)

- v0.1.92 is out. sxh now watches exactly the skill, command and agent folders Claude Code 2.1.346 watches, adds Claude Code's git worktree fallback, and walks up to the git root (or home) for project folders. Agents and output styles are held per workspace until a reload, as in Claude Code, and agents follow `--project-config-root` (OWN-064, done).
- The first CI run failed on two test-side issues from the merge (a missing `SXH_` alias, and a test that wrote an agent after the folder was read). Both are fixed; CI then passed on its first attempt before tagging.
- The approval alignment (OWN-066) is still in progress and will be a later release.

## 2026-12-15 (skill script asked as an API-key read; align approvals with Claude Code)

**Owner:** It doesn't make much sense to seek approval for using skills; is this Claude Code behaviour? Fundamentally, I want it aligned with Claude Code. Decisions: stored API keys "Match Claude Code fully"; file-history, sessions and ~/.sxh.json "Match Claude Code".

- **Not Claude Code behaviour.** sxh's API-key guard (AUTH-08) flagged `SK=~/.sxh/skills/x && node $SK/...` because a variable starts with `~/.sxh`. Claude Code has no such guard. A fix is in progress (`worktree-agent-skillprompt`).
- **Study (docs/cc-parity/protected-paths-2.1.346.md):**
  - Writes: Claude Code asks for writes into `~/.claude` and the project's `.claude` in default and acceptEdits mode. dontAsk refuses them, auto leaves them to the classifier, and bypass writes without asking.
  - Reads: reads of `~/.claude`, `.credentials.json` included, are ordinary reads outside the working folders.
  - Skill scripts get the ordinary Bash prompt. A skill reading its own folder asks like any outside read.
- **The 12 differences** become the alignment plan R1–R10:
  - protected names;
  - auto classifier;
  - model texts;
  - plan file and memory exemptions;
  - read exemptions;
  - absolute path components;
  - prompt style (no "High risk", the accept-edits switch);
  - daemon state (now ask);
  - API keys (now ordinary reads);
  - sandbox list.
- **Note on the decisions:** in bypass, and in auto after its first outside-read approval, the model can read the stored API keys with no prompt, as Claude Code can read its sign-in token.

## 2026-12-15 (approvals for protected folders such as ~/.sxh)

**Owner:** sxh asks for approvals when the agent tries to access protected directories, e.g. `~/.sxh`. Is this Claude Code behaviour too?

- **Mostly yes, by design** (preliminary; a study is running, OWN-065). `~/.sxh` is sxh's `~/.claude`. Claude Code also asks before writing into its config folder and other protected paths, even in accept-edits mode. It also asks before reading outside the working directories. Like Claude Code, sxh exempts the session's plan file and its memory folders.
- **sxh's own additions:** it denies writes to the daemon's state (socket, database, shell snapshots) and any access to stored API keys. This is sxh-specific hardening.
- **Possible differences found so far:** Claude Code 2.1.346 has a much longer protected list than sxh (CI folders, `.github`, `CLAUDE.md`, `AGENTS.md`, `.env*`, `.gitignore`, ...), and it may exempt more of its own folders (tool results, scratchpad, skill folders). The study checks every folder, operation and mode, live and in the bundle, and records the results in docs/cc-parity/protected-paths-2.1.346.md.

## 2026-12-15 (does Claude Code really watch all those folders?)

**Owner:** You sure Claude Code does this? (about "it now watches the skill and command folders (user, project, parent, nested, --add-dir and managed), as Claude Code 2.1.346 does")

- **Partly wrong.** Claude Code does watch skill folders and reloads them live (seen live in 2.1.346: a new skill reached the open `/` menu in about 3 s). The folder list I gave was sxh's, not Claude Code's.
- **What Claude Code watches** (2.1.337 `me()`, re-read in the bundle): only folders that already exist. These are the user's `skills` (and its synced subfolder), the user's `commands`, the project's `.claude/skills` (in a worktree without one, the main checkout's), the project's `.claude/commands`, the user's and the project's `agents`, and each `--add-dir` folder's `.claude/skills`.
- **What it does not watch:** the managed folder, parent directories (it loads their skills, but changes there are not seen live) and nested folders.
- **sxh v0.1.91 watches more:** it also watches the managed, parent-directory and nested folders. It doesn't watch `agents` folders, because sxh reads agent files fresh each time. The knowledge base said "matching"; it is corrected.
- **Another gap found while checking:** in a git worktree with no `.claude/skills` of its own, Claude Code watches the main checkout's. sxh's project folder search stops at the worktree root, so it probably never loads the main checkout's skills there. This is unverified for loading; it goes into OWN-064.
- **Open (OWN-064):** narrow sxh to Claude Code's exact list, or keep the wider watch as a recorded difference.

## 2026-12-15 (fix for skills missing from the "/" menu; v0.1.91)

**Owner:** Yes, can you fix this?

- Fixed in v0.1.91 (OWN-063). The daemon now watches skill and command folders and tells clients when they change, and the `/` menu fetches its list again. A skill added, edited or removed while sxh runs, or after `/reload-skills`, `/reload-plugins` or a plugin change, now shows in the menu without a restart, as in Claude Code.
- As in Claude Code, a skill with `paths:` joins the menu only once a matching file is in play. After the Bash sandbox has been on, skills in nested folders wait for a restart.

## 2026-12-15 06:52 CET (local skills; skills missing from the "/" menu)

**Owner:** Does sxh support local skills, e.g. `./.sxh/skills`? A user or project skill can show in `/skills` but be missing from the `/` command menu.

- **Local skills: yes.** `<workspace>/.sxh/skills/<name>/SKILL.md` and `.claude/skills/<name>/SKILL.md` load in a trusted workspace. So do the same folders in parent directories, in nested folders once a file there is in play, in `--add-dir` folders and in the managed folder, plus `~/.sxh/skills` (`internal/extensions/skills.go`). Untrusted workspaces, `--bare` and `extensions: off` load no project skills.
- **Menu bug: confirmed in the code, not fixed yet.** `/skills` asks the daemon again each time it opens. The `/` menu reads `commands.list` only at start-up, after a session swap (`/clear`) and after `/add-dir` (`internal/tui/app/customcmds.go`). It does not read it again on `extensions.reloaded` (`/reload-skills`, `/reload-plugins`, plugin enable or disable) or when a skill file is added or edited. The daemon has no watcher on skill folders: it rescans lazily (3-second cache), and a rescan that finds changed skills only runs ConfigChange hooks, with no event to clients. A failed first fetch is never retried. Claude Code 2.1.346 watches skill and command folders and updates its menu live.
- **Proposed fix:** the TUI reads the menu again on `extensions.reloaded` and after `/skills` loads. The daemon watches skill and command folders (fsnotify, polling fallback, like the FileChanged watcher), rescans, and sends `extensions.reloaded` (reason `files_changed`) when commands or skills changed. A failed first fetch is retried.

## 2026-12-14 (/config fixed; v0.1.90 released)

/config now matches Claude Code 2.1.346, apart from the recorded decisions (OWN-060). Fixed:
- Esc on an empty search line moves to the list; Tab switches tabs only from the tab row.
- Search also matches ids, option values and group names; names starting with the query come first; no match shows `No settings match "q"`.
- The name column sizes to the longest name; the stable-channel confirmation, Language, Output style and Auto-compact window sub-dialogs look like 2.1.346's.
- "Always deliver in this session" sits in the Messaging group and is listed only while "Messages from your other sessions" is at its default (OWN-062).
- The transcript record reads `Set X to **Y**`, model line first, Auto-compact line last.
The comparison is in docs/cc-parity/config-2.1.346.md. Not probed live: how a row locked by managed settings is drawn.

v0.1.90 also carries gap wave 3: changed-files notes (D346-11), thinking replayed after a daemon restart, plugin agents held per session (OWN-059), a held /reload-plugins changes nothing until released (OWN-061), bundled skills as 2.1.346, lenient plugin agent files, the re-measured parity rows. Main's ci passed on its fourth push after three test faults were fixed at their cause.

## 2026-12-14 (sxh's /config deviates from Claude Code: fix it)

Recorded as OWN-060. The last side-by-side check of /config was against Claude Code 2.1.341; for 2.1.346 only the narrow-width layout was captured. An Opus agent (branch `worktree-agent-config346`) is now doing the full job:
- capture 2.1.346's /config live: every row, value, colour, key, sub-dialog, search, Esc, transcript record and target settings file;
- capture sxh's the same way;
- write the row-by-row difference table to docs/cc-parity/config-2.1.346.md;
- fix every difference that is not a recorded owner decision. Those are kept: no account rows, notifications off by default, the five sxhTui rows. Any that no longer holds comes back to you.

It ships in v0.1.90 with gap wave 3.

## 2026-12-13 21:50 (v0.1.89 released; the goal is finished)

v0.1.89 is out: https://github.com/jymchng/sxh/releases/tag/v0.1.89, with 10 assets. It holds gap wave 2: MCP skill versions, MCP event headers and saved cursors, the holdsTools early send, the auto-compact raise in print/SDK sessions, every slash command in linear mode (with the editor), failed `--bg` launches, and the IDE selection context.
- Main ci needed two pushes. The first failed on missing SXH_ aliases for the early-send gate's variables. There were no reruns.
- The work in the previous session's log is finished: gap wave 1 is v0.1.88, and gap wave 2 is v0.1.89.
- What remains for full parity (about 27 open or unknown rows, some stale) is listed in the 20:10 answer. The proposal is a re-measure pass, then a small gap wave 3. That starts on your word.

## 2026-12-13 20:25 (has every new thing the agents found out about Claude Code been recorded?)

Yes for the agents' findings, after one fix on my side. I checked each fact the four gap-wave-2 agents reported against the repository, and each one is in the knowledge base or the capture notes:
- W2-A: the version hash `tWe`, the `Skill changed.` and "Do not try to approve it yourself" texts, `Mcp-Param-` headers, -32020, the cursor file (07, 08).
- W2-B: the gates `tengu_dynamic_flurry`, `tengu_mellow_snowflake`, `oH()`, `tengu_binary_music`, `tengu_nested_kite`, and the raise formula (05, 09, 14).
- W2-C: the screen-reader answers for `/tui`, `/focus` and `/scroll-speed` (14, linear-commands.md).
- W2-D: `exit 1 before init`, the logs and attach refusals, the IDE selection notes and truncation, and the one-time `<system-reminder>` delivery (01, 09, captures/cc-2.1.346/ide-selection). The grant probe's side facts are also recorded: plugin settings.json permissions are not applied, the hook-prompt text, and hook scripts running from the marketplace folder (07, captures/cc-2.1.346/plugin-grant).

What was missing was my own finding: Claude Code reads `~/.agents/skills` only in its Cursor importer. It was in ANSWERS.md only, and is now a fact in knowledge 07.

One caveat: recorded is not the same as current. About a dozen knowledge rows still say "gap" for things the gap wave has since built, for example the 2.1.346 title prompt, sxh's own effort-cap hole and the `/login` advice. The facts are there, but those rows' sxh status needs the re-measure pass recommended in the previous answer.

## 2026-12-13 20:10 (how far are we from complete parity?)

Measured on the integration tree with gap wave 2 merged (not yet released), against Claude Code 2.1.346.

- **Knowledge base:** 2,441 behaviour rows in docs/cc-parity/knowledge.
  - 2,015 matching;
  - 285 deliberate differences, nearly all owner decisions: Anthropic-account features, claude.ai services, telemetry, "sxh" for "Claude";
  - 110 not applicable;
  - 17 gap or partial, plus about 10 marked unknown or with unclassified status.
  - Of the 2,331 rows that apply: about 86% match, 12% differ on purpose, and under 1% are open.
- **Traceability:** 1,162 requirements done, 29 n.a., 2 partial (CMD-44, MOD-16).
- **2.1.341 → 2.1.346 delta (78 rows):** one still unknown: D346-11, which needs a live probe with an `@file#L` mention. The rest are settled.
- **What is really left** (several of the 17 rows are stale, already done by the gap wave but not re-measured):
  1. /code-review of a branch, tag or commit that is not checked out (D345-19 / 07): not built.
  2. Session re-titling when Claude Code renames an existing session (02): needs a probe.
  3. A few environment variables and bounds (16), and part of the auto-memory classifier rule (02).
  4. Mods' toasts covering warnings on short screens (14:D346-32): unknown.
  5. The traceability rows CMD-44 (some bundled skills as commands) and MOD-16 (`sxh plugin test` inline mods): partial.
  6. Unknowns needing live probes: D346-11, and the hook-allow funnel strings (04).
- **What will never close:** the 285 deliberate differences, unless you change those decisions; docs/differences-from-cc.md lists them in 26 sections.
- **Moving target:** parity is measured against 2.1.346; each new Claude Code release adds a delta to diff and close.

**Recommended next step:** one re-measure pass over the 17+10 open and unknown rows to drop the stale ones. Then a small gap wave 3 for what is really left (items 1–6). That is roughly two to four agents for a few hours.

## 2026-12-13 17:40 (v0.1.88 released)

v0.1.88 is out: https://github.com/jymchng/sxh/releases/tag/v0.1.88, with 10 assets. It holds the whole gap wave against Claude Code 2.1.346.
- Main ci needed three pushes. The first failed on eight breakages that came in with the merges. The second failed on one racy watchdog test. The third passed on its first attempt, and there were no reruns.
- Gap wave 2 (OWN-045..048, 050, 051, 01:104, D346-12) is still being built. Its four branches are merged and released as v0.1.89 when they report.

## 2026-12-13 16:10 (does sxh recognize skills stored in ~/.agents/skills?)

No. sxh loads skills from the same folders as Claude Code: `~/.claude/skills` (the user folder, `sxhhome.Dir()`), and for a trusted project `.claude/skills` and `.sxh/skills` from the workspace up to the repository root. It also loads the managed skills folder, plugins, and folders added with `--add-dir`/`/add-dir` (`internal/extensions/skills.go`).

Claude Code 2.1.346 does not load `~/.agents/skills` either. The path appears only in its Cursor importer (`claude import cursor`), which copies `~/.agents/skills` and `.agents/skills` into `~/.claude/skills` and `.claude/skills` once. That importer is Anthropic-only. On third-party providers, Claude Code and sxh both answer `/import` and `sxh import` with "not available".

To use those skills today, copy or symlink them into `~/.claude/skills`. Making sxh read `~/.agents/skills` directly would be an sxh addition; it would need an owner decision.

## 2026-12-13 15:30 (four more decisions: McpEvents gate, --bg errors, compact raise, IDE reinstall)

Asked after the gap-wave reports. The answers:
- McpEvents stays offered with every provider and on by default. Recorded as a difference (OWN-049).
- `sxh --bg` with an option Claude Code refuses will match Claude Code: `backgrounded · <id>`, then a session that failed before start (OWN-050, gap wave 2 W2-D).
- `autoCompactRaisedForLoad` will be honoured from `--settings` and flag settings (OWN-051, W2-B).
- The IDE extension is installed only when missing. Recorded as a difference (OWN-052).

The earlier four (MCP skill versions, holdsTools early send, the plugin grant probe, linear-mode commands) are OWN-045..048, now being built in gap wave 2. The gap wave itself is merged into dev, and v0.1.88 is in main ci; it is tagged once ci passes.

## 2026-12-13 14:00 ("what is the effort of the subagents?")

None of the subagents has an explicit effort level. The Agent tool's effort setting is used only when the owner, CLAUDE.md or a skill asks for a level. So each agent runs at the default effort of its type, general-purpose, which sets none of its own; the exact number is not visible from the integration session.
- Gap-wave implementers P1b, P2, P3, P4, P5, P6, P8: Opus 5.5 (relaunched after the weekly Fable limit), default effort.
- Bundle string diff (research, finished): Sonnet 5.5, default effort.
- The first takeover run of P1–P8 (stopped): Fable 5.2, default effort.

A running agent keeps its effort. Changing it means stopping the agent and relaunching it on its worktree, and a higher effort spends the usage limits faster.

## 2026-12-13 11:55 (gap wave restarted; three new decisions)

**Context:** at 09:30 all eight gap-wave agents stopped at the account's usage limit. They were relaunched on Fable at 10:35 on the same worktrees, with every uncommitted change kept. P1 is merged (61215e36), and so is the 2.1.341→2.1.346 bundle string diff (35 rows: 24 gaps, 3 partial, 8 n.a.). Its rows went to P2–P7.

**Answers:**

| # | Question | Decision | Where |
|---|---|---|---|
| 1 | The channel permission relay has no gate in sxh; Claude Code's `tengu_harbor_permissions` is off by default | Add an off switch, off by default (OWN-042) | worktree-agent-gw-p1b |
| 2 | McpEvents, a new and unannounced 2.1.346 tool (S346-06..08) | Build it now (OWN-043) | worktree-agent-gw-p1b |
| 3 | The `/plan` sidebar without plan mode (S346-09) | Mimic it with a plan file and a Start prompt (OWN-044) | P6 |

## 2026-12-13 (gap wave: the 15 owner decisions)

**Context:** the re-measure against Claude Code 2.1.346 is merged (e6998206).
- Open requirements went from 19 to 6, open knowledge facts from about 296 to 156; 93.3 % of facts are settled.
- Eight package agents (P1–P8, `docs/cc-parity/gap-wave-2026-12-13.md`) are building the rest.
- The owner answered the 15 questions in §3. Each decided item went to the package that owns it.

**Answers:**

| # | Question | Decision | Package |
|---|---|---|---|
| 1 | `metadata.user_id` + `cc_entrypoint` through gateways (D346-03) | Follow Claude Code; the api.anthropic.com rule is unchanged (OWN-031) | P3 |
| 2 | MCP channel permission relay (08:13) | Follow Claude Code (OWN-029) | P1 |
| 3 | Hook "allow" in auto mode (D345-36) | Follow Claude Code (OWN-027) | P5 |
| 4 | Auto-memory go-ahead as classifier authorization (D345-33) | Follow Claude Code (OWN-028) | P5 |
| 5 | `holdsTools` (05:119) | The official security-guidance plugin only (OWN-032) | P2 |
| 6 | Gated-off bundled skills | Port them, off by default (OWN-033) | P2 |
| 7 | Linear mode vs screen-reader mode (D345-29) | Bring it up to Claude Code (OWN-034) | P7 |
| 8 | iTerm2 teammate panes (06:160) | Build them (OWN-035) | P4 |
| 9 | state.json `detail` (06:220) | Follow Claude Code (OWN-036) | P4 |
| 10 | autoInstallIdeExtension (01:103) | Install it (OWN-037) | P8 |
| 11 | `CLAUDE_CODE_PROJECT_DIR_NAME` (02:47) | Read it per session (OWN-039) | P4 |
| 12 | Fleet and runner flags (09:137) | Build them all (OWN-038) | P8 |
| 13 | `processWrapper` (16:21) | Build it (OWN-040) | P4 |
| 14 | `IS_DEMO`, `TERMUX_*` (16:34, 16:38) | Build both (OWN-041) | P3 |
| 15 | afk-mode beta and `safeguards` | Send them, as Claude Code (OWN-030) | P3 |

**Also:**
- Main's ci failed twice on races in tests: the memory guard, the cancel test's gate, and the midturn Esc test on tmux.
- All three are fixed in their tests. The product code was not at fault.
- v0.1.87 is retagged only after a clean first-attempt ci, because the release gate refuses re-runs.

## 2026-12-13 (trade-offs of keeping the bashEditDiff limit)

**Owner:** "For 1, what are the tradeoffs?" (keeping sxh's 300000-tracked-file limit on the Bash file-change view)

**Answer:**

**When it applies:** only when the file-change view is on, and only in a repository with more than 300000 tracked files.
- The view is on by default only in auto and bypass-permissions modes; elsewhere `bashEditDiffEnabled` or `CLAUDE_CODE_BASH_EDIT_DIFF` turns it on.
- Few repositories reach that size: only the largest monorepos and projects of Chromium's size. Typical large projects, such as the Linux kernel, are far below it.

**Keep the limit (chosen):**
- For it: commands stay fast in huge trees. Each diffed command takes two whole-tree git snapshots, likely seconds each at that size, on every shell command.
- For it: one daemon serves all sessions, so several agents in one giant repository multiply the cost.
- For it: 300000 is Claude Code's own threshold for its desktop app.
- Against it: such a repository shows `(file diff unavailable for this command)`.
- Against it: PostToolUse hooks get `unavailable: true` instead of the file list.
- Against it: one more recorded difference from terminal Claude Code.

**Remove it:**
- For it: exact parity; the data is always there.
- Against it: in auto or bypass mode, a giant monorepo makes every shell command noticeably slower without anyone asking for the view, and the only way out is turning the feature off everywhere.

**Middle option:** a setting for the threshold, on by default or off by default (exact parity), at the cost of one more key and a test.

**Recommendation:** keep the limit. If exact parity with an escape hatch is preferred, use the setting with the limit off by default.

## 2026-12-13 (questions for the owner)

**Owner:** "Ask me questions now."

**Asked, with the owner's answers:**
1. Keep sxh's 300000-tracked-file limit on bashEditDiff? **Keep the limit.** Recorded as a deliberate difference (OWN-023).
2. Delete the 13 old unmerged worktrees? **Keep them** (OWN-024).
3. Start the deferred gap-closing wave? **Start now**, after v0.1.87 (OWN-025).
4. Backfill the earlier ANSWERS.md instructions into REQUIREMENTS.md? **Skip** (OWN-026; OWN-002 closed).

## 2026-12-13 (the four port follow-ups)

**Owner:** "Complete the 4 follow ups from the ports."

**Answer:** Started and tracked as OWN-022. Two Fable agents run in parallel, each in its own worktree:
- **worktree-agent-fu-daemon:**
  1. `CLAUDE_CODE_DISABLE_ATTACHMENTS` (and bare mode) skip the same per-turn attachments as Claude Code: plan, todo and task reminders, changed files, nested memory, diagnostics, output style and the rest, keeping only Claude Code's short list.
  4. The daemon sets bashEditDiff `shared` and `skipped` as Claude Code does.
- **worktree-agent-fu-team:**
  3. A teammate that needs lead approval sends a `plan_approval_request` on ExitPlanMode, and the TUI draws `Plan submitted for team lead approval` / `Plan file:` / `Waiting for team lead approval…`.
  2. A tests/tui scenario for the cancel-before-output rewind.

Each will be reviewed, merged into dev, and released once main's ci passes.

## 2026-12-12 (v0.1.86: config management and the salvage ports)

**Owner:** the goal: "continue where you left off at released-0.1.85.txt; study how sxh can make configuration management easier (`sxh config set …`, guides in docs/, `sxh config init` writing a detailed example `~/.sxh/settings.json`)."

**Answer:** Done and released in v0.1.86.

**Configuration:**
- The study is `docs/tui/research/config-management.md`, plan D22 and CFG-18..23.
- `sxh config` is implemented, marked "(sxh only)" as a deviation from Claude Code, which has no config command (`docs/differences-from-cc.md` §4d). Its verbs: `path`, `init`, `get`, `set`, `unset`, `add`, `remove`, `list`, `keys`, `describe`, `edit`, `validate`.
- `sxh config init` writes a working `~/.sxh/settings.json`:
  - the provider found in the environment, named by its key variable and never the key;
  - secret deny rules;
  - empty `permissions`, `env` and `hooks` blocks.
- It also writes `~/.sxh/settings.example.jsonc`, a reference that documents every key.
- Writes are checked as sxh checks the files when it loads them. sxh says when a higher file shadows a write, when a change needs a daemon restart, and when a value looks like a secret; it refuses a secret in project scope.
- Guides: `docs/getting-started.md`, `docs/configuration.md`, `docs/config.md`, `docs/cli.md` and the README.

**Also in this release:**
- The mid-input "/" menu, as Claude Code 2.1.341.
- All salvage ports P1–P10: plan rows say "sxh's plan"; chord timeout of 3 s; tables wrap in the grid; the Bash file-change view; a cancel before any output rewinds the prompt; hook wake-up limits; `ResolveBaseRef` as Claude Code.
- Worktrees are deleted only once their branch is merged into remote dev.

## 2026-12-12 (worktree rule: only merged work)

**Owner:** "Add to the rule that ONLY worktree changes that have been pushed and merged into remote dev branch then the worktree can be deleted."

**Answer:** Done (97bbafb5; OWN-R15 and OWN-021). A worktree may be deleted only when all of these hold:
- it is clean and has no unpushed commit;
- its branch is an ancestor of `origin/dev` (`git merge-base --is-ancestor`). An equivalent change, or a recorded drop, no longer counts;
- its findings are recorded.

Unmerged work keeps its worktree until it is merged or the owner decides otherwise.

Checked against today's removals: 16 meet the rule. Nine did not, although their commits were all safe on remote branches:
- `bg3f-c`: merged properly; its content was already on dev, so the merge changes no file;
- the other eight: their worktrees were recreated from their remote branches. Four have a `-kept` suffix, because their old folders belong to another account and must be removed with `sudo`.

## 2026-12-12 (decisions asked of the owner)

**Questions to the owner and answers:**
1. **Parity target:** Claude Code 2.1.346 is installed and not yet diffed; should the target move? **Owner:** "Move to 2.1.346 now." Done in KNOWLEDGE.md and differences-from-cc.md (OWN-015). The 2.1.341 → 2.1.346 diff and its fixes follow the work in flight.
2. **Re-measure and close the remaining partial and gap items** with a wave of agents? **Owner:** "Not now." Recorded as OWN-017, deferred: the work in flight and the release come first.
3. **LSP** (EXT-23)? **Owner:** "Mark not applicable." EXT-23 is n.a., and differences-from-cc.md has an "LSP code intelligence" entry (OWN-018).
4. **Plan result row wording?** **Owner:** "sxh's plan". This is the wording the port uses (OWN-019).

## 2026-12-12 (how far from complete Claude Code parity?)

**Owner:** "How far are we on complete claude code parity?"

**Answer:** Against the 2.1.341 target, on dev (32b328f6):
- **Requirements:** 1,163 of 1,183 are done or not applicable (98.3 %); 16 partial, 4 gap. Some of the 20 are stale: `/background` (CMD-18) and `/scroll-speed` (CMD-42) exist on dev but are still marked gap. The real figure is somewhat higher.
- **Knowledge-base facts** (2,238 Claude Code behaviours, each with an sxh status): 1,564 match (70 %); 277 differ on purpose, by owner decision or adaptation (12 %); 88 do not apply (4 %); 306 are still open, as 201 partial, 83 gap, 16 unknown and 6 differs (14 %). Counting deliberate differences and n.a. as settled, that is about 86 %. Like the requirements, some open statuses are out of date.
- **Biggest open areas** (facts): TUI 62 partial and 24 gap; skills and plugins 15 partial and 14 gap; hooks 25 partial; environment variables 21 partial and 7 gap; MCP 11 partial and 6 gap; prompt caching 9 gap.
- **Known missing features:** LSP (EXT-23); unsandboxed extension code (EXT-20, deferred by design); parts of `/sandbox`, `/doctor`, `/status` and `/cd`; syntax highlighting done during the render (REND-04).
- **The target has moved:** Claude Code 2.1.346 is installed here (2.1.345 too), and the 2.1.346 bundle is extracted, but no 2.1.341 → 2.1.346 diff exists yet. Parity with the current Claude Code is therefore unmeasured for five releases.
- **In flight:** `sxh config`, the mid-input `/` menu and ten ported items from the old worktrees.

**Proposed next step:** a re-measure wave: refresh every partial, gap and unknown status against today's dev; diff 2.1.341 → 2.1.346 and decide whether to move the target; then close what remains, area by area.

## 2026-12-12 (mid-input "/" menu, recording rules, stale worktrees)

**Owner:** (1) In Claude Code, `/goal … /usage` still opens the picker for `/usage`; sxh does not: verify and align. (2) Add to CLAUDE.md and AGENTS.md: always write down Claude Code findings in the repository. (3) "Have you noted down your research on claude code?" (4) "Are all the dead subagents in the worktrees saved their findings or research on claude code in the repository?" (5) Record every instruction in REQUIREMENTS.md and track it. (6) A standing rule to always clean stale worktrees.

**Answer:**
1. **Verified live** on Claude Code 2.1.341 against sxh v0.1.85 (`docs/cc-parity/captures/cc-2.1.341/midinput-slash/`). Claude Code opens the menu whenever the whole input ends with a `/word` that starts a line or follows a space, also after a leading command. sxh had four differences:
   - no menu when the input starts with `/`;
   - a preselected first row, so Enter completed instead of sending;
   - dim ghost text that Claude Code does not show;
   - a trigger tied to the caret rather than to the end of the input.

   The facts are in `knowledge/14-tui.md`, and COMP-15 is restated. A Fable agent is fixing it on `worktree-agent-midslash`.
2. **Done** (a8bd5013): the "Claude Code findings and research" section in both files.
3. **Not at first; now done** (3678658f): the captures, notes and knowledge facts.
4. **Not all.** 13 worktrees were merged and clean; they are removed. 11 old worktrees (2026-12-03 to 12-09) hold uncommitted work, an untracked transcript and audit data, or commits that never reached dev. A salvage agent (`worktree-agent-salvage`) is preserving them on their branches, classifying each change, and adding the missing Claude Code facts to the knowledge base. Stale tmux test servers left by deleted worktrees were stopped.
5. **Done** (b47fa357): `REQUIREMENTS.md`, plus the "Owner instructions" rule.
6. **Done** (f30d86ea): rule OWN-R15 under "Git and worktrees".

## 2026-12-12 (configuration management: `sxh config`)

**Owner:** "Study also how sxh can make configuration management easier, e.g. with `sxh config set ...`, with good guides in docs/ or `sxh config init` that adds a detailed example of a settings.json at ~/.sxh/settings.json." Then: "Note this down if it is also a marked deviation from claude code since claude code doesn't have claude config."

**Answer:** The study is `docs/tui/research/config-management.md`; the decision is plan.md D22 (requirements CFG-18..23). Today a new user gets no settings file and no example: the installer ships only the binaries, and `examples/settings.json` configures placeholder providers, so a copy of it does not work as it stands. Changing one key means editing strict JSON by hand or using `/config`, which covers only interface keys. The engine already exists (`settings.update`: validated, atomic writes that keep the key order), but there is no command-line front end. The plan is an sxh-only `sxh config` command that works without the daemon:
- `path`, `get`, `list` (`--show-origin` says which file set a value) and `keys`/`describe`;
- `set`, `unset`, `add`, `remove`, `edit` and `validate`;
- `init`, which writes a working `~/.sxh/settings.json` (the provider found in the environment, named by `apiKeyEnv`, permission and env skeletons, no pinned defaults) and the annotated `settings.example.jsonc` from the binary. It never overwrites without `--force`, and keeps a backup when it does;
- guides in configuration.md, cli.md and getting-started.

Yes, it is a marked deviation. Claude Code removed `claude config` and reads the word as a prompt. It will be recorded in `differences-from-cc.md`, `cc-parity/cli-flags.md`, `cc-parity/configuration.md`, cli.md and the parity tests, and marked "(sxh only)" in the help. An implementation agent (Fable) is building it on `worktree-agent-configcli`.

## 2026-12-11 (small terminals: follow Claude Code?)

**Question to the owner:** below 12 rows sxh replaces every screen with "Terminal too small" (TERM-11), while Claude Code still draws the agents view at 8 rows. Should the minimum height change so sxh keeps drawing below 12 rows as Claude Code does?

**Owner:** "Yes, follow claude code."

**Answer:** The a–l agent will study live what Claude Code 2.1.341 draws in the main view and the agents view at small heights and widths, remove sxh's cutoff wherever Claude Code keeps drawing, match it row for row, and update TERM-11.

## 2026-12-11 (are the agents pushing regularly?)

**Owner:** "are they pushing and committing regularly", "have they been pushing for the last 2 hrs?", "i just want to know if they had been pushing 2 hours ago?"

**Answer:**
- From the pushes recorded on the remote branches: around 11:00 the m–z agent pushed regularly (09:58 to 10:49); the a–l agent had been idle since 09:49.
- Gaps of 30–36 minutes happened at task starts and around the session restart. Both agents were reminded of the 15-minute rule and then pushed every few minutes (13:10 to 13:19). Later gaps (15:19 to 15:57 to 16:19) got another reminder.

## 2026-12-11 (/clear: sxh vs Claude Code)

**Owner:** "sxh /clear clears the transcript and makes a new session, whereas Claude Code /clear only clears the conversation, can we align?"

**Answer:**
- Claude Code 2.1.341 also starts a new session underneath. Its own menu text reads "Start a new session with empty context; loops carry over, and the old one stays in /resume".
- So the difference is in how it looks and what carries over, and those parts will be aligned.
- The a–l agent is studying /clear live in both programs, after a short conversation with a tool call. It compares:
  - the screen and banner;
  - the session id and file;
  - title, colour, model, effort, permission and plan mode, goal, todos, background shells, monitors, loops, added dirs and worktree;
  - the agents view (whether the old session shows as a second entry);
  - /resume and --continue;
  - /status, the footer and the window title.
- It aligns every difference, so that sxh looks and behaves as Claude Code does, and records it all.

## 2026-12-11 (owner decisions: MCP quirk, ← key, v0.1.83, by-design differences)

**Owner:** "ask me questions". The answers:
- **MCP `"required": null`:** copy Claude Code, which rejects all of that server's tools and shows "couldn't load tools".
- **The ← key:** match Claude Code. One ← opens the agents view; a second press is asked for only right after attaching.
- **v0.1.83:** release now, once the integration checks pass. The ← key and the MCP quirk follow in v0.1.84.
- **By-design differences:** /release-notes is changed to match Claude Code, using sxh's own changelog and fetching nothing from Anthropic. "Record these differences": the /model provider list, the left-out /status Features row, ctrl+z kept after /background and the other by-design rows stay, each recorded with its reason in docs/differences-from-cc.md and the command audit.

## 2026-12-11 07:40 CET (status; agents must record everything)

**Owner:** "where are we now?", then "Remember to tell the subagents, especially the one handling slash commands to record down its findings, record everything."

**Answer:**
- **Released:** v0.1.82, which contains:
  - /artifacts and /skill-doctor run mid-turn;
  - the tool alignments: unread edits, truncated reads with count_tokens, tool-result order and `<tool_use_error>`, the Shell line;
  - soft line breaks and the "sxh" interrupt wording.
- **On dev for v0.1.83:**
  - API-key management (`sxh auth`, restart passing keys, warnings), after four security reviews;
  - the silence nudge;
  - `-p` with an open stdin.
- **Merged into integration, checks running:** Ctrl+X Ctrl+S with slash commands as Claude Code 2.1.341 (14 live cases), the mid-turn class of every command, and the full "/" menu walk.
- **Running:** each command's own text and dialogs, split into commands a–l and m–z.
- **Done:** all three slash-command agents were told to record every finding in the repository: commands-audit.md rows, the knowledge base, and captures with notes.txt and bundle evidence. That covers what Claude Code does, what sxh did, what changed and the test, even where they already matched. This is now part of every brief.

## 2026-12-11 03:00 CET (/artifacts in Claude Code vs sxh; slash-command discrepancies; send now)

**Owner:** "what is the behaviour of /artifacts in claude code vs in sxh?", then "in sxh it is queued but in claude code it is executed immediately. CAN WE PLEASE … FIX ALL THE DISCREPANCIES BETWEEN CLAUDE CODE AND SXH SLASH COMMANDS?" and "ctrl x ctrl s to send now doesn't work in sxh slashed command".

**Answer:**
- **Claude Code's /artifacts** ("Browse your published and shared artifacts") opens a picker of your published artifacts and those shared with you, with search, open, copy-link and delete. It needs a claude.ai login; with a gateway key it is unavailable. It is `immediate`: typed mid-turn, it runs at once.
- **sxh's /artifacts** lists the pages the Artifact tool published to sxh's own store (the daemon's HTTP server or `artifacts.publishDir`), with `open [n]` and `copy [n]`. There is no "shared with me", since there is one user. It was missing from sxh's mid-turn list, so it queued.
- **Fixed now (dev 71957edc):** /artifacts and /skill-doctor run at once mid-turn. They were the two `immediate` commands sxh has that its list lacked.
- **Started:** three agents compare every slash command with Claude Code 2.1.341, live and in the bundle, and fix every difference:
  - one covers mid-turn behaviour for every command and Ctrl+X Ctrl+S with slash commands;
  - one covers each command's own text, dialogs, arguments and errors for commands a–l;
  - one does the same for m–z.
- Account, login and telemetry commands stay unwired, by owner decision.

## 2026-12-11 02:00 CET (owner decisions: release timing, stored-key floor, wording, restart confirmation)

**Owner:** "do you have any questions for me?" Four questions, each answered with the recommended option:
- **Release:** ship v0.1.82 now with the tool alignments on dev (editing unread files, truncated reads with the token count, tool-result order and `<tool_use_error>`, the Shell line, line breaks, the "sxh" interrupt wording). The API-key work follows in v0.1.83 once its second security review is clean.
- **Stored-key floor:** keep it. Bash commands that read sxh's credentials files, or ask the keychain or secret service for sxh's keys, always ask, even in bypass mode. Only an exact allow rule lifts that. This is documented as an sxh difference from Claude Code.
- **Wording:** keep the documented rule: "sxh" where Claude Code names the product, "the model" where it names the AI.
- **Restart with keys:** no extra confirmation step. The in-session guard, which is accident prevention only, plus the sandbox are enough.

## 2026-12-10 23:45 CET (API keys and the daemon: docs, proposals, decisions; /buddy)

**Owner:** the docs should explain how API secret keys are managed: they don't survive `sxh daemon restart` and must be in the environment when running `sxh daemon start`. "Suggest and propose and ask me questions on how you would improve this UX."

**Answer:** Checked live first:
- A key set when the daemon starts **does** survive `sxh daemon restart`: the new process inherits the old daemon's environment.
- A key given to the restart command, or exported, changed or rotated after the daemon started, does **not** reach the daemon.
- Only `sxh daemon stop`, then `sxh daemon start` from a shell with the key, picks it up.

Documented in docs/configuration.md ("API keys and the daemon"), docs/troubleshooting.md and docs/getting-started.md, which wrongly said a restart was enough (commit f2340d20). The docs compare four ways to set a key: shell profile, `apiKeyHelper` with a secret store, `env` in ~/.sxh/settings.json, and a service manager.

Proposals, and the owner's decisions:
- **Restart carries the provider key variables** from the calling shell: only those named by `apiKeyEnv`, `headerEnv` and `customHeadersEnv`. Decided: yes. The docs will also say where to set these keys and how to check that the variables exist.
- **Key storage:** `sxh auth set|remove|status <provider>`, using the system keychain (macOS Keychain or libsecret) or a private 0600 file. Decided: yes. Keys are read per request, so no restart is needed.
- **Warnings** (all chosen, with docs):
  - `sxh doctor`;
  - the TUI header and `/model` reasons;
  - a TUI offer to update the daemon when this terminal's key differs (hashes compared; values sent only after accepting);
  - `sxh daemon env`, which lists names only.
- Assigned to a new agent (worktree-agent-keys).

**/buddy:** studied on 2.1.341. It is a built-in mod gated by a claude.ai login plus a server flag, and its speech comes from Anthropic's servers. The species art and the logic for choosing a buddy can't be recovered from the binary. Decided: leave it out and document it as a deliberate difference.

## 2026-12-10 23:00 CET (owner decisions: mid-turn commands, hub default, -p --resume, /buddy, MCP stop rule)

**Owner:** "ask me questions". Answers to four questions:
- **Mid-turn slash commands:** keep the behaviour captured live on Claude Code 2.1.341. No transcript rows; the outcome shows as a notice. This is already implemented.
- **Hub default:** new hub sessions default to a git worktree, like Claude Code. The empty screen gets Claude Code's "New ones default to a git worktree" sentence. Assigned to mods area 5.
- **Earlier defaults:** keep the `-p --resume` refusal under a different API key, as in Claude Code. Build `/buddy` like Claude Code 2.1.341, which reverses the earlier "skip". Assigned to a new agent (worktree-agent-buddy).
- **Per-session MCP processes:** keep the current rule. They stop when the last client detaches or its connection drops (2 s grace), and restart on next use.

## 2026-12-10 21:30 CET (slash commands typed mid-turn: findings)

**Owner:** in Claude Code, `/model` and other commands can be run mid-turn, and the command and its transcript move up; sxh does not do this. Study ALL commands.

**Answer:** Studied live on Claude Code 2.1.341 (and 2.1.337), fullscreen and classic renderers, typing every command while a shell tool ran and while the model was waiting. The full per-command table is in docs/cc-parity/knowledge/14-tui.md, "Slash commands typed mid-turn"; the captures are in docs/cc-parity/captures/cc-2.1.341/midturn-commands/.

The setup tested did not reproduce the description. A command typed mid-turn puts no row in the transcript, even after the turn ends, and nothing in the session file. Four groups:
- **Runs at once** (`/model`, `/effort`, `/color`, `/rename`, `/goal`, `/focus`, `/background`, `/exit`…). The outcome shows as a notice of about 8 seconds above the prompt, cut to one line with "…".
- **Opens its dialog over the running turn** (`/model`, `/config`, `/status`, `/help`, `/permissions`, `/hooks`, `/theme`…). Closing it with Esc shows a notice such as "Config dialog dismissed".
- **Queued and run after the turn**, shown as `❯ /name` rows with "Queued · ctrl+x ctrl+s to send now" (`/context`, `/clear`, `/compact`, `/memory`, `/rewind`, `/resume`, `/diff`, `/export`, unknown names…).
- **Queued and sent as a prompt** (`/init`, `/review`, custom commands, skills).

sxh already worked this way. These details now match Claude Code:
- `/diff` and unknown names are queued;
- the dialog-dismissed notices are shown;
- the `/model` and `/effort` notice texts;
- long notices are cut to one line.

The `/btw` side panel is being rewritten as Claude Code's modal pane. If the owner saw rows moving up in some case, a screen or the Claude Code version will let us reproduce that case.

## 2026-12-10 20:30 CET (the "∷ At your next prompt…" retry notice that never disappears; mid-turn slash commands)

**Owner:** the retry notice ("∷ At your next prompt, sxh will be told it may retry … Auto mode checks them again; this adds no rule.") does not disappear, even after `/model`. "Study thoroughly if this is the case in claude code. Recording your findings and align." Later: "where is the fix for notifications not being sent to chat … we need to understand if the behaviour is aligned to claude code". Then: in Claude Code a command such as `/model` can be run mid-turn, and its row and output move up; sxh does not do this. Study ALL commands, not only `/model`.

**Answer (retry notice):** Studied live on Claude Code 2.1.341, with the parity stub sending auto mode's server-side verdicts, so nothing reached Anthropic.
- **It never disappears in Claude Code either.** It is a permanent transcript row (a `permission_retry` system message), not a notice above the prompt. It stays after `/model`, after the turn ends, after the next prompt, and after the grant is delivered. Its words never change, and Esc does not clear it. So "it does not disappear" matches Claude Code.
- **What was different was where it sat.** Claude Code places the row at once where `/permissions` closed, and the running turn's later rows come under it. sxh kept it pinned under the running turn, then moved it after the turn's output.
- **The grant to the model.** Mid-turn, Claude Code sends nothing to the running turn and starts no request when the turn ends, even for `r`. It sends the grant with the next prompt: once, after the turn's answer and before later records such as `/model`. This is why the grant had not reached the model in the owner's example: the next input was `/model`, which is not a prompt.
- **When idle,** Claude Code adds a `❯ /permissions` row after the notice, and the model receives the `/permissions` record before the grant. With `r`, a request starts at once.
- **The Recently blocked tab** shows a dim line such as "esc to approve 2 blocked calls" once a row is marked, and its key hint drops "↑/↓ to navigate".

All of these are aligned on branch worktree-agent-retrynote (ed0df40e), with tests, including e2e TestRetryNoticeMidTurnStays. The findings and captures are in docs/cc-parity/knowledge/04-permissions-and-modes.md and docs/cc-parity/captures/cc-2.1.341/retry-notice/. It ships in v0.1.80.

**Answer (mid-turn slash commands):** An agent is studying every built-in slash command, plus custom commands and skills, typed while a turn runs in Claude Code 2.1.341. For each one it records whether it runs at once (with its row moving above the live turn), is queued, is sent to the model, is refused, or opens its dialog. It then aligns sxh command by command, building on the retry-notice branch's mid-turn row placement.

## 2026-12-10 18:40 CET (opencode "MissingSessionID": adding x-opencode-session)

**Owner:** pasted opencode's error, `Request is missing x-opencode-session and cannot be routed efficiently`, and asked "how do i add this in settings.json?"

**Answer:** Add a `headers` object, which takes literal values, to the provider's block, then restart the daemon (`sxh daemon stop`), since provider settings are read at start:

```json
"providers": { "opencode": { "type": "openai", "baseUrl": "…", "headers": { "x-opencode-session": "sxh" } } }
```

Provider headers can't carry the session id yet, so every session sends the same value. That should satisfy opencode, but it may route less efficiently than a real per-session id. I offered to fill the header from the session id.

**Owner:** "its okay can ignore it". Nothing further.

## 2026-12-10 18:10 CET (session id and version as environment variables; the caret)

**Owner:** "does claude code expose its session id and version at runtime as env vars? if yes, what are the corresponding ones for sxh?"

**Answer**, captured live from Claude Code 2.1.341 (isolated, against the parity stub):
- **Session id:** `CLAUDE_CODE_SESSION_ID` holds the session's UUID in Bash tool commands, command hooks, stdio MCP servers and the statusLine command.
- **Version:** no variable holds it (`CLAUDE_CODE_VERSION` is set nowhere). The version appears only inside `AI_AGENT=claude-code_2-1-341_agent` (`_harness` in hooks, MCP servers and the status line), and as `"version"` in the statusLine's stdin JSON.
- **sxh's counterparts:**
  - `SXH_SESSION_ID`, the alias of `CLAUDE_CODE_SESSION_ID`;
  - `SXHCODE`, for `CLAUDECODE`;
  - `${SXH_SKILL_SESSION_ID}` inside skill text, for `${CLAUDE_SESSION_ID}`.
  
  sxh set them only in hooks, and had no version variable, no `AI_AGENT` and no entrypoint variable.

**Owner decisions** (asked with options):
1. **Set the variables everywhere Claude Code does,** under both names: Bash commands, hooks, MCP servers, the status line. This covers the session id, `CLAUDECODE`, the entrypoint, `AI_AGENT`, and the attended, child-session and pid variables.
2. **One stdio MCP server process per session,** like Claude Code, instead of one shared process per server config.
3. **The version:** `AI_AGENT=sxh_<version>_agent` (`_harness` where Claude Code uses it), plus an explicit `SXH_VERSION`.

An implementation agent is on it (branch `worktree-agent-envvars`).

**Owner decision (caret):** draw the prompt caret like Claude Code, a reverse-video cell with the terminal cursor hidden but parked on it. This replaces plan decision A3. Mods area 5 is implementing it.

## 2026-12-10 17:20 CET (`discoverModels: true` but /model shows no discovered models)

**Owner:** "Look at my /root/.sxh/settings.json, even though I set discoverModels: true, I don't see the models at /model." Then: "maybe it is because i never restart the daemon." Then: "continue with the merges, no need to investigate".

**Answer:** The restart is most likely it. The daemon builds its model catalog once, at start (`internal/usage/module.go`), so a `discoverModels` added to settings.json later takes effect only after `sxh daemon stop` and a new start. I could not read `/root/.sxh/settings.json`, because this session runs as another user.

If the models still don't show after a restart:
- `discoverModels` belongs inside the provider's block under `"providers"`, not at the top level.
- An unknown or misspelled key inside a provider block is refused as an error, not ignored.
- A failed listing shows beside the provider's heading in /model as "model list failed: <reason>".

Not investigated further, at the owner's request.

## 2026-12-10 15:30 CET (two questions from the 2.1.341 study, unanswered: defaults taken)

**Asked:**
1. 2.1.341 refuses `-p --resume` of a session started under a different account. Should sxh refuse a session started with a different API key?
2. Should sxh build the new, gated `/buddy` pet mod?

**No answer within 5 minutes,** so the recommended defaults were taken. Say if either should change:
1. **Refuse, like Claude Code.** sxh records a salted fingerprint of the key, never the key itself, and refuses `-p --resume` under a different key.
2. **Skip `/buddy` for now.** It sits behind a gate and is not in the changelog. It is recorded in the parity docs, to be built once Claude Code turns it on for everyone.

**Where the 2.1.341 move stands:**
- **The study is merged:** docs/cc-parity/diff-2.1.339-2.1.341.md, the knowledge base updated, and captures.
- **No mod API member or event changed.**
- **The changes that matter:**
  - the compaction prompt;
  - the Bash description in `-p`;
  - lower-case key hints;
  - new settings (`customHeadersHelper`, `lockedEffortLevel`, `sandbox.credentials.preset`);
  - the `--allow-account-switch` flag;
  - several small texts.
- **Who is doing it:**
  - a new agent (wave 11) implements the non-mod changes;
  - the mods agents got their own items.

## 2026-12-10 13:40 CET (`/goal @file` shows no list; the newest Claude Code)

**Owner:** "Also, in sxh, after `/goal` mentions don't work e.g. `/goal @file` the overlay doesn't show up, unlike in claude code. Fix it."

**Answer:** Fixed.
- **The cause:** any slash command followed by a space was treated as argument entry, and that check ran before the `@` check. So inside `/goal …` the composer offered the command's own argument list and never opened the mention list.
- **The fix:** an `@` token at the caret now wins, as in Claude Code, and other arguments still complete as before.
- **The test:** `TestMentionInsideSlashArgs` fails without the fix and passes with it. The composer and app packages pass.

**Owner** (asked whether to move the parity target to the newest Claude Code): "Move to newest now".

**Answer:**
- **The download:** 2.1.341 is the newest release (npm's `next` tag). I downloaded its Linux build from the npm registry, checked it against the registry's integrity hash, and confirmed `2.1.341 (Claude Code)` with networking cut off.
- **The study:** a research agent is extracting its text, measuring every change from 2.1.339, and writing `docs/cc-parity/diff-2.1.339-2.1.341.md` with a list of changes per area. That list goes to the agents in flight.

## 2026-12-10 13:00 CET (owner: "do you have anything to ask me?")

**Answer:** Three questions; the owner chose the recommended option on each.
1. **The `claude-api` skill** (3.2 MB reference on the Claude API and SDKs): **keep it**, as Claude Code ships it. This closes the question left open on 2026-12-09.
2. **Claude Code's 10 built-in mods**: Diff, AGENTS.md, Example prompts, Spinner tips, Spinner verbs, Tab title mark, Terminal progress, Extras, Plugin authoring and Privacy. **List and toggle them:** `/plugin` gets Claude Code's Built-in tab, and each entry can be switched off (`enabledPlugins` with `cc-plugin-<x>@builtin` keys). The features stay native Go code, and Privacy (Anthropic-only) is left out. Area 3 does the daemon side and area 5 the tab.
3. **Where mods run**: **in the daemon**, as planned and as Claude Code does, with one engine per mod. A mod stuck in a loop is already unloaded. The host now also unloads a mod whose memory runs away, so one mod cannot crash every session (area 3).

The decisions are recorded in `docs/mods/sxh-plan.md` §6.1.

## 2026-12-10 11:10 CET (`@` mentions: two permission decisions)

**Context:** the `@` mentions agent finished, and its branch is merged into `dev`. It covers:
- the menu above the prompt, with Claude Code's rows, ranking and keys;
- folder completion and quoting;
- the request layout;
- the "Read …" rows in the transcript;
- large files, folders, MCP resources and agents.

Every difference found is fixed, and the e2e tests pin the menu's position on both test backends.

**Owner** (asked through two questions): when an `@`-mentioned file is read, should only deny rules block it, with ask rules and files outside the working folders read without asking, as in Claude Code's code? And should an `@`-mentioned MCP resource need the permission Claude Code appears to require?

**Owner's answers:** "Like Claude Code" to both.

**Answer:** The agent continues on the same branch:
1. It confirms the file-read rule live in Claude Code 2.1.339; it was checked only in the code so far.
2. It confirms what Claude Code requires for an `@` MCP resource, and adds the same check to sxh.
3. It makes a line-range mention such as `@README.md#L2-3` show the file's whole line count, as Claude Code does ("Read README.md (5 lines)").

I merge and release when it reports.

## 2026-12-10 10:40 CET (are the Claude Code studies well documented and recorded?)

**Owner:** "what i care most is if the claude code studies are well documented and recorded"

**Answer:** They are now. I audited `docs/mods/` as a reader would and fixed what was missing.

**What was already sound:**
- Every fact carries its source. The docs study cites 40 documentation URLs with their section anchors. The code study cites type-file lines and 30 bundle offsets. The live study names the screen capture behind each fact (55 screens, each as text and with colours) and the sample mod that produced it (12 mods).
- All internal links resolved.
- The three studies agree on the core facts.

**What was missing, and is now added (commit 32b4de43):**
- **An index, `docs/mods/README.md`.** It covers:
  - what each document is, its source and method, and how it cites facts;
  - the reading order;
  - which source wins for which kind of fact;
  - the facts all three studies agree on;
  - **seven disagreements between the sources, each with its answer (M1–M7)**. Examples: the 40 s hook budget versus the worker watchdog seen live; the skill's own tool-result example, which Claude Code refuses live; 4 built-in mods in `claude plugin list` versus 10 in `/plugin`;
  - **ten open questions (O1–O10)**, each with how to settle it;
  - how to redo each study safely;
  - the privacy note.
- **A knowledge-base entry.** `docs/cc-parity/KNOWLEDGE.md`, the master record of what is known about Claude Code, had nothing on mods. It now has area 22 and the sources. `docs/cc-parity/knowledge/22-mods.md` lists each fact in the same form as the other 21 areas: the fact, its source, sxh's status, and the implementation area that will close it. The `docs/cc-parity/README.md` front page now points to the mods studies.
- **One older open item settled.** Item 40 of the knowledge base ("`--bare` and installed mods: two documentation pages disagree") is settled by the studies: `--bare` and `--safe-mode` load no installed plugin code, and built-in mods still load.
- **Every link and heading anchor in the new pages was checked.**

The mods implementation agent now updates each fact's sxh status in the same commit as the code that implements it, so the record stays current.

## 2026-12-10 10:05 CET (the Mod API studies; the capture branch)

**Owner** (after the three studies were reported): "Yes delete the branch, record your findings"

**Answer:** Done. The research branch `worktree-agent-modlive` is deleted on GitHub and locally.

**The machine's account path:**
- **What leaked:** the live study's captures contained this machine's account home path. No hostname, API key or email appeared, and I checked for each.
- **What I replaced:** before pushing to `dev`, I changed it in the merged files to `/home/sxh-user1`, a placeholder of the same length, so the captured column widths stay exact.
- **What deleting the branch does not undo:**
  - The study's original commits stay reachable from `dev` through the merge commit's second parent, so the path remains in `dev`'s history.
  - Removing it from history would need a force-push, which the project rules forbid.
  - `main` already carried the machine's account names before this. Your own records in ANSWERS.md and PROGRESS.md name them, as does the older capture `docs/cc-parity/captures/side-by-side/11-subagents-sxh.txt` and the two `12-dialogs-sxh` files.
- **From now on:** before merging captures, I scan them for the home path, hostname, keys and email, and replace the path with a placeholder of the same length.

**What the three Mod API studies found** (all merged under `docs/mods/`):
- **Official docs** (`spec-from-docs.md`, `changelog-mods.md`):
  - A mod is a plugin whose `hooks/hooks.json` lists one module exporting `register(on, options)`.
  - Mods run in a worker thread that all mods share, with no Node and no timers. Everything outside the module goes through `$`.
  - Hooks are `($, e, next)` chains: a hook can watch an event, change it, or answer it.
  - Mods first appeared in 2.1.287, and 2.1.333 greatly widened the API.
  - Mods are not sandboxed. The organization's managed settings can restrict them.
- **Code** (`spec-from-code.md`, `api-surface.md`, `event-shapes.md`, `sxh-plan.md`):
  - Each module runs in its own `node:vm` context inside a Bun worker, which is restarted if it dies.
  - `$` has 24 namespaces with 117 members. There are 64 events, and every `$` call can be hooked by name.
  - Mods can draw in 30 places on screen.
  - The code also gave the full static-scan rules and Bun's test-report format.
- **Live tmux** (`live-captures.md`, 55 screens, 12 sample mods):
  - There is no `/mods` command; mods are managed in `/plugin`.
  - Toasts, status rows, the band, panes (docked from 110 columns up), commands and tool-call hooks were captured line by line.
  - A mod's own tools reach the model as `mcp__<mod>__<tool>` and ask for permission.
  - A mod's own file, network and process access never asks.
  - A hook that throws is skipped, with a one-line dim notice. A mod in an endless loop is unloaded after 21–61 seconds.

**The plan:**
- Mods run in the sxh daemon on goja, plus esbuild for TypeScript/TSX. The TUI draws what mods render.
- The open decisions were settled by your "follow Claude Code exactly" rule (`sxh-plan.md` §6.1).
- The work is split into five areas. The core runtime and loader is in progress; the other four start once it publishes its interfaces.

## 2026-12-10 08:55 CET (the dynamic workflow JS engine)

**Owner:** "what is the dynamic workflow js engine?"

**Answer:** It depends on the program.

**In Claude Code:**
- It runs workflow scripts on Bun's engine, JavaScriptCore, inside the native `claude` binary, which is Bun-compiled.
- Each script runs in its own `node:vm` context. In the bundle these appear as `vmScript`, `bindVMInvoke`, `vmConsole`, `vmBudget` and `sealSyncHooksInVM`.
- Before the script runs, a prelude makes `Math.random()` and `Date.now()` (and `new Date()` without arguments) throw. Scripts are therefore deterministic, and a resume can replay finished `agent()` calls from the run's `journal.jsonl`.
- Because of this, workflows refuse to run outside the native binary: "To use workflows, run the native `claude` binary … rather than a JavaScript bundle under another runtime."

**In sxh:**
- The same feature runs on goja (`github.com/dop251/goja`), a JavaScript engine written in pure Go, in `internal/workflow/`.
- `prelude.go` is the counterpart of that prelude, and `runtime.go` carries Claude Code's limits: a 30-second synchronous timeout, 1,000 agents, and the concurrency formula.

**For the mod system:** goja is already a dependency, so it is the natural engine for mods too. I've passed this to the research agent that recommends the engine. Mods add one need that workflows lack: compiling TypeScript and TSX to JavaScript, which esbuild's Go API can do.

## 2026-12-10 08:40 CET (the Mod API)

**Owner:** "Study the new Claude Code Mod API from tmux explorer, official online docs and unbundled codes: implement the same in sxh."

**Answer:** Started, in two phases.

**Study.** Three research agents work in parallel, one per source you named:
- **Code:** the unbundled 2.1.339 code and the shipped `claude-code.d.ts` types, 31,893 lines describing about 25 namespaces, among them `$.ui`, `$.session`, `$.prompt`, `$.tool`, `$.model`, `$.fs`, `$.http`, `$.store` and `$.theme`.
- **Online docs:** the official docs at code.claude.com and the changelog.
- **Live tmux exploration:** Claude Code run cut off from Anthropic's servers. The agent writes sample mods (a band, a pane, a menu, a toast, a status line, a theme, a command, a tool and a tool-call hook) and captures each screen and request exactly.

Each agent writes its findings under `docs/mods/`.

**Implementation.** From the merged findings I write one spec and split the work into at most five parallel areas, such as the runtime and loader, the UI surfaces, and session, tools and hooks. Mods are TypeScript/TSX modules and sxh is Go, so sxh needs an embedded JavaScript engine. The code agent is weighing the options; a pure-Go engine (goja or sobek) with esbuild's Go API for TSX is the likely choice.

This also answers the earlier open question about the `plugin-authoring` skill: it stays, and sxh gets the mod system behind it.

## 2026-12-10 08:10 CET (`@` mentions)

**Owner:** "The behaviour of `@` mentions is different between sxh and claude code."

**Answer:** You didn't say which part differs, so an agent is comparing all of it against Claude Code 2.1.339, running live and cut off from Anthropic's servers, and fixing every difference:
- the `@` menu: what opens it, what it lists and in what order, its layout, its keys, and the text it inserts;
- what a sent mention does: files, line ranges, folders, missing or large files, images, and MCP resources, including what is sent to the model;
- how the transcript shows it;
- deny rules and files outside the workspace.

It works on its own branch. I merge it when it reports, then release.

**Owner** (follow-up): "The overlap was opened at the bottom instead of at the top, for one."

**Answer:** Passed to the agent as its first item. It will capture where Claude Code opens the `@` menu, then match the position, the row count and what the menu replaces, with an end-to-end test that pins the position.

## 2026-12-10 07:55 CET (the recap's indent)

**Owner:** "In `sxh`, recap is indented whereas in claude code it is not. Align it."

**Answer:** Done. I captured Claude Code 2.1.339's away recap live, isolated against the local stub, at 80 columns: "※ recap:" starts at column 0 and wrapped lines continue under column 2. sxh indented it by 2 columns (4 on wrapped lines). It now draws the recap at column 0, like Claude Code; the styling (bold label, italic dim text) and the "(turn off recaps in /config)" ending already matched. A new test, `TestRecapLineAtColumnZero`, pins the captured layout. It ships in the next release.

## 2026-12-10 05:30 CET (why /effort's line is not dismissed)

**Owner** (with a screen from sxh, where "❯ /effort ⎿ Effort is fixed on deepseek/deepseek-v4.1-flash" stayed between the streaming text and the spinner): "Why the /effort doesn't get dismiss? Is this the case for claude code?"

**Answer:** No, this is an sxh bug. I captured Claude Code 2.1.339 live, isolated against the local stub:
- **During a running turn,** `/effort` opens its picker at once. Its result (for example "Cancelled") does not go into the transcript: it appears briefly at the right of the row above the prompt box, where "◐ medium · /effort" sits, and is gone within about 8 seconds.
- **When no turn is running,** the command and its result go into the transcript and stay, as any command does.

sxh writes the result into the transcript even during a turn, so it stays there.

Also:
- **"Effort is fixed".** For a model it does not recognize (`--model deepseek-v4-flash`), Claude Code still opens the effort picker. Its "Effort is fixed on <model>" seems tied to a gateway's model list that marks a model as having no effort settings; to be confirmed.
- **The `▍` caret.** It appears after "The bundled client doesn" in the screen, so that sxh is older than v0.1.73. Since v0.1.73 text streams a whole line at a time, with no caret.

The follow-up agent (branch `worktree-agent-misc9`) makes command results during a turn transient notices as in Claude Code, for every immediate command, and matches when "Effort is fixed" appears.

## 2026-12-10 04:00 CET (align the CLI with Claude Code)

**Owner:** "Can you align `sxh` CLI parameters to that of Claude Code?"

**Answer:** The top level is already nearly aligned. I compared Claude Code 2.1.339's `--help` with sxh's:
- **Missing in sxh:** one option, `--permission-prompt-tool` (the MCP tool that answers permission prompts in `-p`).
- **Identical:** 40 of the 61 shared options.
- **Different text:** the other 21 mostly differ only where sxh says "sxh" for "Claude", or says "Not available in sxh" for cloud, desktop and Chrome features (owner decisions).
- **Only in sxh:** 12 options. They control the daemon (`--socket`, `--no-autostart`, `--daemon-settings`, `--role`, `--workspace`, `--profile`) and the display (`--theme`, `--motion`, `--reduced-motion`, `--linear`), plus `--no-shell-env` and `--include-sxh-events`. Under the owner's rule, shipped, harmless additions stay and are recorded.

An agent (branch `worktree-agent-cli8`) does the full alignment:
- `--permission-prompt-tool`;
- Claude Code's hidden options;
- every subcommand's options and help;
- the parsing (short forms, `=`, lists, optional values, camelCase aliases);
- the error texts and exit codes.

It records every option in docs/cc-parity/cli-flags.md and adds a test that fails when the option sets drift apart.

## 2026-12-10 00:40 CET (two decisions from the parity harness)

**Owner (answering two questions):**
1. What should sxh send to api.anthropic.com, given that Claude Code sends the `claude-code-20250219` beta with its billing block and identity headers? **None of it.**
2. Streaming text: like Claude Code (whole lines, no caret), or keep word by word? **Like Claude Code.**

**Answer:** Both are recorded in docs/differences-from-cc.md.
- **Requests:** sxh keeps v0.1.67's behaviour: no claude-code beta, no billing block, no x-app or x-claude-code headers, no metadata.user_id.
- **Streaming:** it becomes whole lines, as 2.1.339 draws it (REND-05 changes); the TUI agent builds it.
- **What the harness found:** 27 differences that are sxh bugs (docs/cc-parity/harness-report.md). Among them:
  - compaction sends only the first prompt;
  - the default effort is high instead of medium;
  - `-p` exits 10 and prints errors on stderr where Claude Code prints the result and exits 1;
  - a title request is made in every `-p` run;
  - `/model` text is sent to the model;
  - `--permission-mode default` is refused.

  Five agents fix them by area, and the harness's CI test (`TestRequestShapes`) keeps them fixed.
- **Questions the agents raised, settled by the default rule** (follow Claude Code):
  - exit status 1 on a failed turn (D15 was a plan choice, not an owner decision);
  - project agent memory in the project's folder (Q19);
  - no save turn before compaction (Q26 dropped);
  - MEM-17 amended (no revisions or restore);
  - `teammateMode` and `keybindingFlavor` built;
  - agent teams (AGENT-16, MSG-22) built in full;
  - the Agent tool in the background by default, as 2.1.339 does.

## 2026-12-09 23:40 CET (agents push regularly; the `dev` branch)

**Owner:** "Agents must always commit and push regularly to remote on their worktree branches." Then: a `dev` branch before main, with no CI, to keep the commits that must reach the remote while main runs its ci, so changes are not lost if this machine goes down.

**Answer:**
- **Agents:** already a rule (commit every step, push after every commit, at least every ~15 minutes). It is now stated again with the reason in CLAUDE.md and AGENTS.md, and every running agent was reminded.
- **`dev`:** created on origin. ci runs only on pushes to main, so dev has no CI. Every integration commit (merges, fixes, version bumps, ANSWERS.md, PROGRESS.md) goes to `origin/dev` right after it is made. main moves forward to dev (`git push origin dev:main`, always a fast-forward) only when a commit is to be checked and released. While main's ci runs, commits go to dev only. Recorded in CLAUDE.md, AGENTS.md and the memory.
- **Meanwhile:** v0.1.69's main ci failed on the new /plugin end-to-end test under tmux. Two Esc keys sent back to back arrive in one read and decode as one Alt+Esc. The test now waits for the list before the second Esc; it passes locally on both backends. v0.1.69 also takes in the docs refresh and the 404 display-name change. It is tagged only when main's ci passes.
- **`/tmp` was full** (12 GB tmpfs at 97%) from leftover test binaries and Go build folders. 2.1 GB of this user's stale files were deleted (nobody else's), and builds now use a temp folder on the main disk.

## 2026-12-09 23:20 CET (is the whole release process recorded?)

**Owner:** "is the whole new release process recorded?"

**Answer:** Yes. CLAUDE.md and AGENTS.md hold it word for word; the memory files `release-process` and `full-suite-in-ci-only` hold the same rules.
1. **Agent:** runs only the tests of its changes and its new tests, never ci on its branch (Acceptance checks).
2. **Merge:** the integration owner merges, runs gofmt, vet, build and the changed code's tests, bumps VERSION, and pushes main (release steps 1–2).
3. **ci on main:** the full suite, once. A failure is fixed at its cause before anything else; a red main blocks the next merge ("No local re-runs of CI's work").
4. **Tag:** only a commit whose main ci passed. Main is kept quiet until then: ANSWERS.md and PROGRESS.md commits wait locally (step 3).
5. **Release:** the gate (`scripts/release-gate.sh`) checks main's ci for the tagged commit, with no failure behind a re-run, then builds and publishes. No second ci (step 4).
6. **Failed release:** delete the tag and the GitHub release, fix, wait for ci, and retag the same version. A successful release is never touched (step 5).
7. **The standard:** a passing ci means sxh is production ready, and flaky tests are fixed at the cause, never skipped or retried away.

## 2026-12-09 23:15 CET (changelog; v0.1.68 without ci?; recording the rule)

**Owner:** Is this in the changelog? v0.1.68 looks like it was released without passing the ci. Have you recorded this new rule?

**Answer:**
- **Changelog:** yes. CHANGELOG.md opens with the v0.1.69 section for the whole gaps wave.
- **v0.1.68:** main's ci run for its commit (798da6b7) was cancelled two minutes in, because an ANSWERS.md push followed the tag. But under the old process the release ran the full ci on the tagged commit: run 48374979776 shows all 11 ci jobs passing before the build. So the code passed the full suite, inside the release rather than on main. The new gate would have refused it.
- **v0.1.67 is the real breach:** main's ci on its commit failed (the intermittent `TestTranscriptFactRows`) while the release ci passed. The new gate would have refused it, and the test now reports what it saw when it fails.
- **Rule recorded:** keep main quiet between a release commit's push and its tag. Nothing is pushed to main in that window (ANSWERS.md and PROGRESS.md included); such commits are made locally and pushed after the tag. This is in CLAUDE.md, AGENTS.md and the memory.

## 2026-12-09 22:30 CET (how long ci and the release take)

**Owner:** How long does the ci take, and how long does the release take?

**Answer:** A correction first: I said earlier the full ci takes about 40 minutes. That was wrong. The measured times:
- **ci (full suite): about 10–12 minutes.** Its 11 jobs run in parallel, so the slowest sets the time:
  - race detector ~11 min (the slowest);
  - coverage gate ~6.5 min;
  - macOS build and tests ~6 min;
  - the 3 terminal end-to-end jobs 2.5–3 min each;
  - the 4 test shards 1.2–2.7 min each;
  - format, vet, build, docs ~1.4 min.

  The last passing runs on main took 10–11 minutes.
- **Release:** about 12–13 minutes under the old setup (v0.1.64–v0.1.68), of which ~11 minutes were the release running ci again. Under the new setup it is the gate (seconds), the four builds in parallel (~1–2 min) and publishing (seconds): **about 2–3 minutes** after the tag.
- **Merge to published: about 15 minutes.**
- **Cancelled runs:** a newer push to main cancels a running ci, and 3 of the last 8 runs on main were cancelled that way. So small pushes are batched, and main is kept quiet while a release commit is checked, because only a commit with a passing ci can be tagged.

## 2026-12-09 22:15 CET (more agents for complete parity)

**Owner:** "You can spawn more agents on the complete parity with claude code work."

**Answer:** The traceability counts are 896 done, 27 n.a. and 43 open (39 partial, 4 gap). Three more agents started on Opus 5.5 (Fable is rate-limited until Dec 12), each in its own worktree and files, under the new testing rule:
- **6A, agents, sessions, hub:** AGENT-01/07/08/16/17/19, SESS-13/21/23, HUB-17/18, MSG-03/22, and the open knowledge facts of those areas.
- **6B, headless, config, memory, permissions:** HEAD-04/05/07/11, CFG-04/10, MEM-16/17, PERM-14/17, STANCE-03/06/09, ARCH-05/09, CMD-26, COMP-35. Also the 2.1.339 items still "to confirm": settings files in parent folders, and the interjection note.
- **Wave 5, the side-by-side harness:** a recording stand-in for the Anthropic API that runs the same scenarios through Claude Code 2.1.339 and sxh and reports every difference in requests, output and screen (docs/cc-parity/harness-report.md). It also adds a hermetic CI test that checks sxh's requests against the recorded Claude Code ones, so a regression like the `claude-code-20250219` header fails ci.

Still running: 3E (terminal interface), the gaps agent with its two helpers, and docs. That makes seven agents in all.

## 2026-12-09 22:00 CET (agents do not run ci)

**Owner:** "an agent should not run the full ci, it should only run tests of his changes and new tests."

**Answer:** Done. CLAUDE.md, AGENTS.md and the memory are updated, and all running agents were told to stop and cancel any branch ci. The process is now:
1. The agent runs only the tests of the code it changed and its new tests, never ci on its branch, then pushes and reports.
2. I merge, run gofmt, vet, build and the changed code's tests, bump the version and push main.
3. ci on main runs the full suite, the one time it runs. A failure is fixed at its cause before the next merge.
4. I tag only a commit whose main ci passed.
5. The release gate confirms that, then the workflow builds and publishes. If the release fails, I delete the tag and its release, fix the cause, and retag the same version.

A broken merge now shows up as a red main instead of a red branch, and it is fixed before anything else is merged or tagged.

## 2026-12-09 21:45 CET (the release process now)

**Owner:** "explain to me so what is the release process like now"

**Answer:** Merge and push main, then `ci` runs the full suite on main. Only when it passes do I tag that commit. The release's gate checks that ci passed for the commit (with no failure hidden behind a re-run), builds the 4 binaries and publishes. If the release fails, I delete the tag and the release, fix the cause, and tag the same version again. The release no longer runs the test suite. A newer push to main cancels a running ci, and the gate refuses a cancelled run, so I tag the newest commit once its ci passes, or hold small pushes while a release commit is checked.

## 2026-12-09 21:30 CET (release order; does release run ci?)

**Owner:** A ci link (run 48372301463, shard 2/4 failed). Does the release workflow do everything ci does? Tag only when ci passes. If the release fails, remove the tag and try again. Then, confirming the release runs ci: yes, it should skip ci.

**Answer:**
- **Until now:** the release's `verify` job *was* `ci.yml`, called on the tag (all 11 jobs; the v0.1.67 release run shows them under `verify /`).
- **New order, now in CLAUDE.md and AGENTS.md:**
  1. Push main and wait for its ci to pass.
  2. Tag only that commit.
  3. If the release fails, delete the tag and the release (`gh release delete v<x> --cleanup-tag`), fix, wait for ci, and tag the same version again.
- **The release no longer runs ci.** Its `gate` job (`scripts/release-gate.sh`) checks with the GitHub API that every ci run of a push to main at the tagged commit finished and passed. It also refuses a pass reached by re-running a failed or timed-out attempt, and a cancelled attempt that already had a failed job. Checked on real commits: it refuses v0.1.67 (its main ci failed) and v0.1.64 (its main ci was cancelled), and accepts v0.1.66 and v0.1.65.
- **The failing test in that link:** `TestTranscriptFactRows`, from the storage work. The release run of the same commit passed, and 20 local runs (12 of them on one CPU) all passed, so the cause is not found yet. The test now prints what it saw (the second turn's status, the fact tail and the last rows) so the next failure shows the cause.

## 2026-12-09 21:00 CET (README warning, docs, animations, releases)

**Owner:** Put a warning about this bug in README.md. Have an agent update the documentation, make the README look beautiful, and add a complete example settings.json. The terminal-interface agent should study the latest Claude Code screen while commands run, especially the animations. Which release is running and which is next?

**Answer:**
- **README:** it now opens with a warning. Versions v0.1.57–v0.1.66 refuse Anthropic API keys with "credit balance is too low"; upgrade to v0.1.67 or later, then run `sxh daemon stop` and start sxh again.
- **Docs agent:** started. It audits README.md and the user docs against the code and fixes what is stale, then rewrites the README and adds `docs/settings.example.jsonc` with every settings key commented. A test loads the example with sxh's own settings loader, so the example cannot drift from the code.
- **Animations:** handed to the terminal-interface agent (3E). It records frame sequences of the newest Claude Code while tools, subagents, `!` commands and slash commands run, then matches sxh's frames, timings and texts. This includes the working line showing the tool's description.
- **Releases:**
  - v0.1.67, the Anthropic API key fix, is published.
  - v0.1.68 (commands: `/autofix-pr`, `/auto-mode-setup`, the command comparison, the README warning) is running its full ci.
  - Next comes the terminal interface, then the gaps work (best-guess features, the /plugin tab, PR worktree credentials, Claude Code's API error texts), then the docs.

## 2026-12-09 20:30 CET ("credit balance too low", but curl works)

**Owner:** curl with the same key works, so how can the credits be low? A daemon restart did not help. "v0.1.56 works." Then: solve it with Haiku and this key (the key will be revoked later). Also: what does the "doesn't recognize the model" warning look like?

**Answer:**
- **Not the credits; an sxh bug since v0.1.57.** The key works for Haiku 4.5, Sonnet 5.5 and Opus 5.5 by curl. I recorded sxh's request through a local proxy and replayed it to the API, removing one element at a time. The only change that made it pass was removing the `claude-code-20250219` beta header, which v0.1.57 added to copy Claude Code's request exactly. With that header, Anthropic answers this key with "Your credit balance is too low". sxh no longer sends it to api.anthropic.com; gateways at other URLs still get it. Verified live: `sxh -p --model claude-haiku-4-5` answers. Test: `TestClaudeCodeBetaNotSentToAnthropicHost`.
- **Why the restart did not help:** `sxh daemon restart` hands over to a new daemon that keeps the old daemon's environment. To pick up a new key, run `sxh daemon stop` and start sxh again. (In this case the key was never the problem.)
- **The warning** is one stderr line in print mode, and the turn still runs: `sxh doesn't recognize the model "claude-haiku-4-5", so its context window is unknown. /model in an interactive session lists the models.` It was wrong here: with no model listing configured, sxh's list holds only the default model. It is now shown only when the list is complete, and a dated id such as `claude-haiku-4-5-20251001` matches `claude-haiku-4-5`.
- **Spinner text:** Claude Code's working line now shows the running tool's description instead of "Thinking for 15s, running 2 shell commands…". The terminal-interface agent (3E) is studying it and aligning sxh.
- Revoke the key when convenient; it appears in this conversation's commands. Nothing stored it on disk, and the scratch files were removed.

## 2026-12-09 19:30 CET (credit balance error again)

**Owner:** a pasted sxh session: "hi" refused with Anthropic's "Your credit balance is too low to access the Anthropic API…" error, shown as raw JSON.

**Answer:**
- **The account:** the Anthropic account behind the API key has no credits left (console.anthropic.com → Plans & Billing). sxh cannot work around that.
- **The display:** sxh shows the raw JSON, while Claude Code 2.1.339 shows `Credit balance is too low`. Claude Code turns the common API errors into short lines: invalid key, prompt too long, overloaded, rate limit, and so on. The gaps agent now builds that whole mapping for every provider, keeps the full detail in the transcript, and adds a test per case.

## 2026-12-09 18:50 CET (/autofix-pr)

**Owner:** "On claude code there is /autofix-pr but it does not exist in sxh." Then, answering a question: build a local version.

**Answer:** It was missing because the command audit never listed it. In Claude Code 2.1.339, /autofix-pr starts a cloud session on Anthropic's servers that watches a pull request and pushes fixes, with the Claude GitHub app and PR Steward. sxh builds a local version. It keeps the same command, texts and checks (an open PR, not the default branch, no unpushed commits, gh installed). The watcher is a background agent in the user's own sxh daemon, using gh and the user's model, so nothing goes to Anthropic. It never merges. Group 3H builds it. Because this command slipped through, 3H is also diffing every command Claude Code 2.1.339 registers against sxh, and each missing one gets a decision.

## 2026-12-09 18:45 CET (Anthropic errors after a failed turn)

**Owner:** a pasted sxh v0.1.61 session. "hi" was refused with "Your credit balance is too low to access the Anthropic API"; after `/model`, "hi" was refused with "messages.1: role 'system' must precede an 'assistant' message or end the array". "Can you fix this?"

**Answer:**
- **The first error** is the Anthropic account behind the API key: it has no credits left. sxh cannot fix that; add credits, or use another key or provider.
- **The second error is an sxh bug, now fixed.** The failed turn left a prompt with no answer, and `/model` added a system notice. sxh then sent that notice as a mid-conversation `system` message between two prompts, and the API accepts one only right before an assistant message or at the end. Such a notice now goes as a `<system-reminder>` in a user message, as sxh already does for models without mid-conversation system support. Test: `TestPlaceSystemMessages`. It ships in the next release, after the full ci.

## 2026-12-09 18:30 CET (macOS runner)

**Owner (answer to a question):** switch the macOS ci job to Intel macOS.

**Answer:** Done. The job runs on `macos-15-intel`. GitHub's Apple Silicon runners cancelled it three times for v0.1.63, which therefore has no published files. The darwin/arm64 binaries are still built, but they are not tested on Apple Silicon before release. v0.1.64 ships v0.1.63's changes plus wave 3F.

## 2026-12-09 18:00 CET (Ctrl+R screen)

**Owner:** "The key binding Ctrl R screen in claude code looks very different from sxh. is it in the pipeline to align this?"

**Answer:** It was not. sxh's Ctrl+R (COMP-06) was aligned on 2026-12-05 to Claude Code's older inline search (`search prompts: …` in the composer) and marked done. Claude Code 2.1.339 replaced it with a history picker: "Search prompts", "No prompts yet", a scope change, and a picker that scans the history. It is now part of the running TUI group (3E). The agent captures the live 2.1.339 screen at several sizes, matches layout, texts, keys and scopes exactly, and adds an end-to-end test.

## 2026-12-09 17:40 CET (local and CI runs)

**Owner:** "as long as we don't do full suite locally and then do it again on the CI when merging to main, i think its good"

**Answer:** Agreed, and that is how it works now. Locally, only gofmt, vet, build and the tests of the code being changed; the full suite runs only on CI: a branch's ci run before the merge, and the release's ci run on the tag.

## 2026-12-09 17:30 CET (release gate: back to running ci in the release)

**Owner:** "are you sure it is safe to do that?" / "can you look at your logic more carefully?" / "it is okay, just let release run the ci again"

**Answer:** A careful read found that reusing main's ci result was not safe as written. A failure could be hidden: by starting a new run that passed, by re-running failed jobs (the first-attempt filter then made the release run ci again), or by a `timed_out` run or a cancelled run that already held a failed job, both read as "no result". Doing it right means reading every attempt of every run. As the owner decided, the release now runs the whole ci itself again, as for v0.1.61. Only the earlier fix stays: publish downloads only the binary artifacts. The reuse logic is removed. The rule against re-running CI's work locally stays.

## 2026-12-09 17:00 CET (release timing; nothing runs twice)

**Owner:** "how long did the entire v0.1.61 took?"

**Answer:** The run that published it took 12 min 39 s. The full ci took about 10 min, set by the race detector at 10 min 06 s; the 11 jobs run in parallel. Building the 4 binaries took about 1¼ min and publishing 14 s. Before that, about an hour went to two failed attempts: GitHub had no macOS runner free, then the publish bug with ci's test artifacts. Splitting the race detector into shards, as the unit tests are, would bring a release to about 6–7 min.

**Owner:** "locally it takes 20mins?"

**Answer:** Yes, for `go test ./...` on the shared machine at load average 90–140, and that is less work than CI does. Locally there is no race detector, no coverage, no tmux end-to-end and no macOS. CI does more than twice the work in about half the time.

**Owner:** "its true but running locally then running on ci means running twice on the same thing = stupid"

**Answer:** Agreed, and it is now written as a rule in CLAUDE.md and AGENTS.md. Locally, only what writing the code needs (gofmt, vet, build, the tests of the code being changed); verification is CI's. One real double run remained, in CI itself: the push to main ran ci on a commit, and the release ran the whole ci again on the same tagged commit. The release now reuses main's ci result for that commit. It waits if the run is still going, stops if it failed, and runs ci itself only when there is no result.

## 2026-12-09 16:30 CET (open questions from the wave 3 agents)

**Owner:** "the subagent asked questions? u can ask me now"

**Answer:** Four questions were the owner's to decide. The others were decided under the default rule (follow Claude Code) and reported in the chat. The owner's answers:
- **Features that cannot be checked offline:** build them from a best guess. This covers `CLAUDE_CODE_MANAGED_SETTINGS_PATH`, policy helpers, plugin dependencies, `plugin eval`, MCP 2026-07-28 with MCP-served skills, and the unread environment variables. Each guess is marked as one in the docs, so it can be corrected when evidence appears.
- **The richer `/plugin` Installed tab** (MCP servers and skills with token size and usage): build it.
- **MCP call limits:** keep Claude Code's, including the 60 s limit for a remote server to start its response.
- **Pull request worktrees** (`--worktree "#N"`): fetch with the user's git config and credential helper, so private repositories work.

Items 1, 2 and 4 go to one agent once wave 3B is released.

## 2026-12-09 14:30 CET (CI as the production gate)

**Owner:** "how long did the ci took vs local?"

**Answer:** CI took about 2½ minutes to run the tests (v0.1.60: the test step 2 min 20 s, the verify job 3½ min, the whole release about 9 min). Locally the full suite takes about 20 minutes on the shared machine; `internal/server` alone takes 7–8½ minutes, and `internal/agents` and `internal/server` hit the 10-minute limit at load average ~99. But CI ran `go test -short`, which skips the long tests in 18 test files, mostly the terminal end-to-end scenarios. So part of the gap was CI running fewer tests.

**Owner:** "Yes drop -short, run full suite on CI, when CI passes it MUST mean sxh is production ready, note this down"

**Answer:** Done and written into CLAUDE.md and AGENTS.md. `ci` now runs the full suite with no `-short`: unit tests in 4 parallel shards, the race detector, coverage, both end-to-end backends and macOS. The release workflow runs the whole `ci` workflow on the tag and builds nothing unless it passes. Doing this showed that `ci` on main had failed on every push since 2026-12-08. Two end-to-end tests failed every time: `TestWorkflowsDialog` on tmux, and `TestQueuedCommandAndShellRunAfterTurn` in most runs. Releases still went out only because the release check used `-short`. An agent is fixing them at the cause; no skips and no retries.

**Owner:** "can rsap work on 3 or 4 machines?" (read as: can the CI suite run on 3 or 4 machines)

**Answer:** Yes. The unit and integration tests now run on 4 GitHub runners at once, each with a quarter of the packages; the slowest packages are dealt out one per runner. The end-to-end, race, coverage and macOS jobs already run in parallel on their own runners.

**Owner:** "even though they failed on CI but did they pass locally?"

**Answer:** Yes, but locally they were never tested the way CI tests them. `TestWorkflowsDialog` fails only on the tmux backend; a plain local `go test ./...` uses the pty backend, and I had not run `make tui-e2e-tmux`. `TestQueuedCommandAndShellRunAfterTurn` passed in all 9 local full runs and fails on CI's smaller machines: a timing race. The local v0.1.60 run also took the end-to-end result from Go's test cache (`(cached)`), because it ran without `-count=1`.

## 2026-12-09 13:50 CET (release checks)

**Owner:** "Just push and let the CI determine, let's not double do work." / "we don't run full suite here and run it again on CI"

**Answer:** Agreed. From now on, before a release I run the quick local checks: gofmt, vet, build, and the tests of the packages a merge changed. The full suite runs only in the release workflow's verify job. If verify fails, I fix the cause and release again. v0.1.60, the git 2.56 worktree-sweep fix, was pushed this way.

## 2026-12-09 12:40 CET (sandbox credentials and violations, from wave 3A)

**Owner (answers to two questions):**
- Credential masking and `network.tlsTerminate`: keep fail-closed. A `mask` credential stays hidden as with `deny`, and sxh's proxy does not decrypt HTTPS. Recorded as an owner decision in differences-from-cc.md §8.
- Sandbox violations: build both as Claude Code, the monitor of refused file writes and the proxy's prompt for a host off the allow list. They are in wave 3 round 2, group 3F.

## 2026-12-09 11:30 CET (/compact fails with "model: sonnet")

**Owner:** Looks like model aliases cause errors in compaction, align to Claude Code behaviour. (Pasted: "Error during compaction: ... not_found_error ... model: sonnet".)

- Cause: a session whose model is an alias kept the alias as its model (it can come from a main-thread agent's `model: sonnet` or from the settings). Ordinary turns resolved it just before each call, but compaction, `/btw` and summaries build their request directly and sent "sonnet" to the API.
- Claude Code keeps the alias in its settings (so "sonnet" follows the newest Sonnet) and sends the model id on every request. sxh now does the same: the alias is resolved once where every request takes its model. The order is the provider's own alias, else on an anthropic provider `ANTHROPIC_DEFAULT_<ALIAS>_MODEL`, else Claude Code's table (sonnet → claude-sonnet-5-5, opus → claude-opus-5-5, haiku, fable).
- Released in v0.1.57.

## 2026-12-09 09:10 CET (/btw "Side question failed: internal error")

**Owner:** What is this error? (A pasted sxh v0.1.53 screen: during a long Bash call, `/btw where is the page?` answered "Side question failed: internal error".)

- It is sxh's text, not Claude Code's. The daemon's `session.side_query` failed with an error it has no code for (in practice the model provider's error, after retries), so it answered JSON-RPC -32603 with the message "internal error" and the real cause in the error's `data`. The TUI printed only the message and dropped the cause, which is also not logged, so this occurrence cannot be explained after the fact.
- Fixed in v0.1.56: the TUI now shows an internal error's cause ("internal error: <cause>"), for `/btw` and every other request.
- On the pasted Bash call: `gh auth refresh ... 2>&1 | head -12` showed no output, probably because `head` writing to a non-terminal holds its output until it has 12 lines or the command ends, which kept back gh's one-time code and URL. The page is https://github.com/login/device; to see the code, run the command without `| head` (or press Ctrl+B and read the output).

## 2026-12-09 05:20 CET (permissions on the repository; Claude Code bundle extracts)

**Owner:** You have permissions on this directory?

- Yes. This session runs as `ai-slave2`, and the repository and worktrees (owned by root and ai-slave3) are world-writable with ACLs. Commits work in every worktree, and pushes work through the `jymchng` GitHub login.
- Because the owner differs, git reports "dubious ownership"; each git command passes `-c safe.directory=*` instead of changing the global git config.
- The three WIP commits saved after the usage limit went out under the author name "sxh-integration"; they stay as they are (no force-push), and later commits use the normal author.

**Owner:** You can also extract them into the sxh directory so that we don't lose and do duplicated repeated work.

- Done. The text of the Claude Code 2.1.337 and 2.1.339 binaries is in `/root/golang_projects/sxh/.cc-bundles/` (UTF-8 and UTF-16 runs, since Bun stores some modules as UTF-16), with a README. The folder is listed in `.git/info/exclude`, so it is never committed: it is Claude Code's code and about 400 MB.
- Every agent brief now points there, and the four wave 2 agents (hooks, input, usage and sessions, agents and rendering) were relaunched on Fable in their worktrees to finish their groups.

## 2026-12-09 CET (subagents test only what they edit)

**Owner:** Tell the subagents to test only what they edit.

- I relayed the instruction to both running wave-2 implementers (hooks, agents and rendering). They run only the specific tests covering the code they edited (`go test ./<pkg> -run '<Tests>'`), not whole packages, plus `-run` on their own end-to-end scenarios and only the goldens whose screens they changed, and they cancel any broader run.
- CLAUDE.md and AGENTS.md now say this (tightening the 2026-12-07 rule, which allowed whole packages). Every new brief carries it.
- The integration owner still runs the full suite once at each merge.

## 2026-12-09 CET (wave 1 results and owner decisions)

**Wave 1 results** (after merging v0.1.49):
- **Requirements:** 89.1 % done or n.a. (838/940).
- **Knowledge facts:** 68.9 % matching or approved deviation.
- **Claude Code 2.1.339:** every 2.1.337 text sxh copies is unchanged. New in 2.1.339:
  - `/code-review --include-nits/--include-pre-existing` and a second-look pass;
  - a local `/usage` view;
  - possibly, project settings from parent folders count (to confirm).

**Owner decisions:**
- **Default:** match Claude Code on every open question.
- **Plugins:** install and marketplaces as Claude Code.
- **Skills:** `allowed-tools` pre-approval and `!cmd` expansions without a prompt, as Claude Code.
- **http hooks:** Claude Code's trust model.
- **Slash commands:**
  - remove the loops pane;
  - keep `/exit`'s "(still running)" lines (deviation);
  - skill name clashes follow Claude Code;
  - `/sandbox` writes project-local settings.

**Noted to the owner:** these choices mean installed plugins and skills can run commands without asking, as in Claude Code.

**Status:**
- The slash-command branch failed 3 tests in the full suite and went back to its agent.
- Wave 2 (four agents) starts next.

## 2026-12-08 CET (wave 1 started)

**Owner:** Sure, let's do wave 1.

- **Started:** wave 1 ("measure"), an Opus agent in `.claude/worktrees/agent-measure`, on branch `worktree-agent-measure`. It is docs only and does not run test suites. Its three parts:
  - **A:** refresh the status of every requirement and knowledge-base fact against the current code and tests.
  - **B:** diff the Claude Code 2.1.337 and 2.1.339 bundles (prompts, tools, commands, settings, env vars, hooks, gates, TUI strings), written to docs/cc-parity/diff-2.1.337-2.1.339.md.
  - **C:** docs/cc-parity/remaining.md: every remaining item with its source, size and dependencies, the proposed wave 2–4 groups (at most four parallel implementers), the owner questions, and a recomputed parity figure.

## 2026-12-08 CET (plan to reach 100% parity)

**Owner:** Do you have a plan on how to get to 100% parity?

**What 100% means:**
- every requirement is done or not applicable;
- every fact in the knowledge base matches Claude Code or is an owner-approved deviation;
- an automated side-by-side comparison with Claude Code shows no other difference.

**Waves:**

0. **In flight:**
   - the command groups A–F;
   - the parity2 follow-ups;
   - the v0.1.48 release rerun.

1. **Measure** (one agent, docs only):
   - Refresh the status of all 889 requirements and the knowledge-base facts against today's code, with tests as evidence. Some entries predate today's merges.
   - Diff the 2.1.337 and 2.1.339 bundles (prompts, tools, commands, settings, env vars).
   - Output: one exact gap list, grouped by area.

2. **Large gaps** (four agents, separate areas):
   - **A. Hooks:** http, prompt, agent and mcp_tool handlers; async; onFailure; usage fields.
   - **B. Input:**
     - image paste;
     - amending a tool call before approving it;
     - the thinking toggle;
     - prompt suggestions;
     - `@` session handles;
     - several skills in one message.
   - **C. Usage and sessions:**
     - attribution by skill, MCP server and agent;
     - rate-limit headers;
     - the cache indicator;
     - the size notice on resume;
     - the context footer;
     - /metrics series.
   - **D. Agents and rendering:**
     - agent colours;
     - /subtask;
     - the "Loaded <path>" line;
     - the response-width cap;
     - session-less shell jobs;
     - the tmux mode.

3. **The partials** (about 77, grouped from the wave-1 list), three or four agents at a time.

4. **Owner decisions:** plugin install and marketplace (security), the spell check, stale-memory claims.

5. **Verification:**
   - A harness runs the same scripted sessions in Claude Code and in sxh through the capture proxy and tmux. It diffs the requests (system prompt, tools, reminders) and the screens.
   - Anything left is either fixed or recorded as a deviation.
   - The harness becomes a regression gate, so future Claude Code updates show up as diffs.

**How each wave works:**
- every agent compares its area with Claude Code 2.1.339 (the owner's batch-by-batch rule);
- every agent follows the existing rules (push often, test only what changed);
- one release per merged branch.

**Machine load:** the load is 50–90, so at most four implementers run at once.

## 2026-12-08 CET (does Claude Code tell its model to chain bash commands?)

**Owner:** Does Claude Code tell its LLM to chain many bash commands together?

- **No.** In Claude Code 2.1.337 (bundle: the Bash description builder `AHo` and its lean variant `WLi`), the Bash tool's description has no "chain with &&" rule.
- **What the model is told instead:**
  - The system prompt says "Independent tool calls can run in parallel in one response."
  - The Bash description says "Prefer absolute paths — `cd` in a compound command can trigger a permission prompt", "Do not sleep between commands that can run immediately — just run them", and "Do not retry failing commands in a sleep loop". It also tells the model to use Monitor or `run_in_background` instead of polling, and to prefer the dedicated tools to cat, grep and sed.
  - The only "do not chain" line is about sleeps: "Do not chain shorter sleeps to work around the block."
  - The old "If the commands depend on each other … use && to chain them" guidance survives only in the PowerShell tool's description ("chain them in a single PowerShell call … Use `;` only when … DO NOT use newlines to separate commands").
- **sxh** sends the same Bash description, word for word (internal/tools/ccdefs/tools.json, golden-tested). So any chaining a model does is its own habit, not prompted.

## 2026-12-08 CET (how far from 100% Claude Code parity?)

**Owner:** So far are we from 100% Claude Code parity?

- **Estimate: about 87% of the tracked requirements are done.**
  - Of 889 requirements: 772 done, 77 partial, 26 gaps, 4 planned, 10 not applicable.
  - The facts in the knowledge base say the same: about 800 matching, about 100 deliberate deviations (owner decisions), and about 110 gap, partial or differs.
- **Prompts, tool descriptions and schemas:** close to 100% against 2.1.337, checked by golden tests. Not yet compared with 2.1.339.
- **The largest remaining gaps:**
  - hooks of the http, prompt, agent and mcp_tool types;
  - several skills at the start of one message;
  - plugin install and marketplace;
  - image paste;
  - amending input before approving;
  - the thinking toggle keys;
  - prompt suggestions;
  - session-less shell jobs;
  - the `@` session handle;
  - usage attribution, rate-limit headers and the cache indicator;
  - the size notice on resume;
  - the response-width cap;
  - the "Loaded <path>" line;
  - agent colours.
  - The 77 partials are spread across commands (being fixed by the command groups A–F), agents, rendering, sessions and launch.
- **Caveat:** some traceability notes are older than today's merges (for example, worktree isolation for subagents now exists), so the real figure is probably a little higher.
- **Under way:** command groups A–F, parity2's follow-ups, and v0.1.48 (task tools and the review commands) in test.
- **Proposed next wave:**
  - refresh every requirement's status;
  - close the 26 gaps and 77 partials;
  - a 2.1.339 comparison for each area.

## 2026-12-08 CET (hooks, model switch, auto-dream decisions)

**Owner (answers to the parity agent's questions):**
- **A PreModelSwitch hook answering `ask`:** shows Claude Code's confirmation instead of refusing.
- **FileChanged hooks:** use a file watcher as Claude Code does, with polling only as a fallback.
- **Auto-dream:** add Claude Code's permission-rule pre-check and its prompt notes. The organization sign-in check stays out because there is no Anthropic account.
- **Hook matchers:** drop sxh's regex fallback and match exactly as Claude Code.

- **Status:**
  - **Parity fixes** (`worktree-agent-parity2`), all 14 items done:
    - background-only subagents;
    - all 35 hook events;
    - deferred tools in Claude Code's wire shape;
    - Glob and Grep off by default, Monitor deferred;
    - the root bypass refusal;
    - the stream idle timeout;
    - the 2.0 s spinner;
    - the "v to open in <editor>" footer;
    - the hub details;
    - AGENTS.md through the built-in plugin;
    - auto-dream, off by default.
  - **Task tools, memory, ReportFindings, /code-review, /simplify and /security-review** (`worktree-agent-tasktools`): done.
  - **Being tested for v0.1.47:** output limit and recovery, the cloud tools, and Workflow with its controls.

## 2026-12-08 CET (new decisions: tasks, workflows, reviews, Claude Code 2.1.339)

**Owner (answers):**
- **Task tools:**
  - TodoWrite is strict, as Claude Code.
  - `todoFeatureEnabled: false` hides only the panel, as Claude Code.
  - The ◼ keeps sxh's amber (a deviation).
- **/workflows:** build all four of Claude Code's dialog controls (two columns, the `f` filter, pause/resume, restart/skip an agent).
- **Turn input:** turns take several text blocks, as Claude Code; workflow agents get two blocks.
- **/security-review:** added, copied from Claude Code.
- **Claude Code 2.1.339:** the machine's `claude` auto-updated from 2.1.337 to 2.1.339. Retarget sxh to it, but with no separate study now: align batch by batch as the work goes along.

- **Status:**
  - **Workflow tool:** merged into integration; the full suite is running.
  - **Follow-ups under way:**
    - the Workflow agent: the dialog controls, the text blocks, a save test;
    - the task tools agent: merging ReportFindings, /code-review, /simplify and REVIEW.md, fixing the three failing tests, applying the decisions above, adding /security-review.
  - **2.1.339:** each new agent brief will compare against the 2.1.339 bundle for its area.

## 2026-12-08 CET (agent stops while thinking; artifacts decisions)

**Owner:** It looks like the agent suddenly stops because its thinking tokens exceed the limit too. (Pasted: "can you organize the work in waves?" → 30 s of thinking, then nothing.)

- **Confirmed** (owner's database, read only):
  - That turn made one model call, which stopped at exactly 4,096 output tokens, all of it thinking, with no text and no tool call. sxh then ended the turn as "completed" with nothing shown.
  - It is the same 4,096 cap: thinking counts against the output limit.
- **Stopgap:** the Anthropic default limit goes from 4,096 to 32,000 (Claude Code's default), released as soon as the short suite passes.
- **Full fix:** on `worktree-agent-outlimit`:
  - per-model limits;
  - Claude Code's recovery for a cut while still reasoning ("Output token limit hit while you were still reasoning… reason much more briefly and produce your answer");
  - the cut mid-text and mid-tool-call cases;
  - every side call.

**Owner (answers on the cloud tools):**
- **When Artifact is offered:** follow what Claude Code does.
- **Companion skills:** bundle Claude Code's companion skills (/design-sync, artifact-design), adapted to the self-hosted backends.

- **PushNotification, Artifact and DesignSync** (`worktree-agent-cloudtools`) are otherwise done. The agent is applying these two decisions, the ctrl+] key and the "Design: <summary>" title.

## 2026-12-08 CET (what else does the 4,096 cap affect?)

**Owner:** Can you also investigate whether other aspects of sxh might be affected by this?

- **Yes. Every sxh model call was audited** (the owner's database read only):
  - **Main and subagent turns:** 20 of 272 Anthropic model calls (7%), in 6 sessions, stopped at exactly 4,096 tokens. Results: empty subagent reports, Write calls run with empty input, and long answers cut off.
  - **Compaction summaries:** no limit set, so 4,096 on Anthropic. A long conversation's summary would be cut, losing context; the summary-block retry then accepts a truncated summary. No compaction has happened in the current database yet, so this is latent, but serious.
  - **`/btw` side questions and session titles:** no limit set, so 4,096 (harmless for titles, which are short).
  - **Fixed limits** (WebFetch summarizer and brief advisor 4,096, auto-mode critique 4,096, goal check 512, the classifier): to be checked against Claude Code's values.
  - **The auto-mode classifier:** 149 calls, none cut.
  - **OpenAI-compatible providers:** the gateway's default applies to all of the above.
- **Fix:** added to the output-limit agent (`worktree-agent-outlimit`):
  - Claude Code's value for every call site;
  - compaction handling a cut summary as Claude Code does, never accepting it silently;
  - cut text responses kept or continued as Claude Code does;
  - a table of every call site in the knowledge base.

## 2026-12-08 CET (bug: "tool Write failed: path is required")

**Owner:** Why does the sxh foreground agent consistently face "Error: tool Write failed: path is required"? Study the cause, align with Claude Code and fix it.

- **Cause (owner's database, read only):** the same 4,096-token output cap as the empty subagent reports.
  - All 5 failed Write calls (in one session) came from replies cut at exactly 4,096 output tokens while the model was writing a large file.
  - The cut fell inside the tool call's JSON input. sxh turned the partial input into `{}` and still ran the call, which failed with "path is required".
  - The model retried the same large Write and was cut again, in a loop.
- **Claude Code instead:**
  - It uses the model's real output limit, so this rarely happens.
  - When a reply is cut in the middle of a tool call, it never runs the call. It tells the model the output limit was hit and to break the work into smaller pieces, then continues.
  - Its validation errors read "Write failed due to the following issues: The required parameter `file_path` is missing", not sxh's text.
- **Fix:** added to the output-limit agent (`worktree-agent-outlimit`):
  - the output limit on every provider;
  - no execution of cut-off tool calls;
  - Claude Code's recovery texts;
  - Claude Code's validation error texts for every built-in tool;
  - tests.

## 2026-12-08 CET (SXH_ counterpart for CLAUDE_CODE_MAX_OUTPUT_TOKENS)

**Owner:** CLAUDE_CODE_MAX_OUTPUT_TOKENS: also, we agreed there will be a corresponding env var for sxh too.

- **Yes.** The output-limit agent is told to add `SXH_MAX_OUTPUT_TOKENS` next to `CLAUDE_CODE_MAX_OUTPUT_TOKENS`:
  - registered in internal/envx, so the alias test enforces it;
  - the SXH_ name takes precedence;
  - both names are documented and tested.
- The same applies to any other Claude Code variable it adds.

## 2026-12-08 CET (does the max output bug hit OpenAI providers?)

**Owner:** Will OpenAI providers hit the same max output tokens bug? If yes, fix it too.

- **Partly, yes:**
  - The OpenAI adapter sends no `max_tokens`, so the gateway's or server's default applies. Gateways that proxy Claude models (LiteLLM and similar) often default to 4,096, which gives the same cut.
  - The drop is provider-independent: a reply ending on finish_reason "length" is thrown away and the turn ends with an empty result, as on Anthropic.
- **Fix, added to the same agent (`worktree-agent-outlimit`):**
  - Every provider sends an explicit output limit: Claude Code's table for Claude models, otherwise the catalog's limit, and CLAUDE_CODE_MAX_OUTPUT_TOKENS (or its SXH_ alias) overrides it.
  - `max_completion_tokens` is used where OpenAI requires it, with one retry in the other field after a refusal.
  - Claude Code's output-limit recovery applies to every provider.

## 2026-12-08 CET (bug: subagents never finish their task)

**Owner:** It looks like subagents are never able to complete their assigned task. Why is that so? (Pasted: a review agent finishing twice with no report.)

- **Cause, found in the owner's database (read only):**
  - The review agent's last model call produced exactly 4,096 output tokens and was cut off.
  - sxh's Anthropic adapter caps every reply at 4,096 tokens unless the turn sets a limit, and no turn ever sets one. This applies to the main session too.
  - The cut-off reply was dropped, so the turn "completed" with an empty result, and the notification had no `<result>`.
  - Longer tasks such as reviews hit the cap and short ones do not, which is why the review agents failed while the small test agents worked.
- **Claude Code instead:**
  - It uses the model's own output limit (32k or more, overridable with CLAUDE_CODE_MAX_OUTPUT_TOKENS).
  - When a reply is still cut off, it recovers: it keeps the partial reply, sends "Output token limit hit. Resume directly…", retries, and in the end reports an error instead of an empty result.
- **Fix:** an Opus agent in `.claude/worktrees/agent-outlimit`, on branch `worktree-agent-outlimit`, is implementing Claude Code's limit and recovery with tests. It ships as soon as it is ready.
- **Also:** v0.1.44 (Agent model parameter and remote isolation) is released.

## 2026-12-08 CET (slash commands review)

**Owner:** Have a review for all commands in sxh and in Claude Code; their descriptions and every other aspect must align. For example, Claude Code's `/model` description tells the user the current model, and sxh's does not.

- **Under way:** an Opus agent in `.claude/worktrees/agent-commands`, on branch `worktree-agent-commands`. It commits and pushes after every step.
- **What it does:**
  1. Lists every Claude Code 2.1.337 command from the bundle: names, aliases, descriptions (including the dynamic ones such as /model's current model), argument hints, gates, whether the command runs during a turn, outputs and dialogs, effects on the transcript, and how the `/` menu shows it.
  2. Compares each with sxh in docs/cc-parity/commands-audit.md.
  3. Fixes every difference and implements the missing commands. Account, billing and telemetry commands stay hidden, as Claude Code hides them for third-party setups.
  4. Lists the sxh-only commands for the owner to decide on.

## 2026-12-08 CET (remote agents: approvals and small models)

**Owner (answers):**
- **Remote agents' approval prompts:** relay them to the local session, as Claude Code does.
- **CLAUDE_CODE_SUBAGENT_NO_SMALL_MODELS:** implement it anyway, on every provider. This is a deviation from Claude Code, which honours it only for host-managed providers; it is recorded.

- **Status:**
  - The Agent `model` parameter and `isolation: "remote"` (on a remote sxh daemon) are merged into integration; the full suite is running before v0.1.44.
  - The agent is now adding the approval relay and the small-models switch on its branch.

## 2026-12-08 CET (who is fixing the gaps)

**Owner:** Which agents are fixing these gaps? Give their worktree location and branch name, and ask them to commit and push to the remote regularly.

- **Agents:**
  - **The knowledge-base gaps:** the parity agent, in `.claude/worktrees/agent-parity2`, on `worktree-agent-parity2`.
  - **Task tools, user memory and ReportFindings:** in `agent-tasktools`, on `worktree-agent-tasktools`. It runs helper agents of its own.
  - **Workflow:** in `agent-workflow`, on `worktree-agent-workflow`.
  - **The Agent model parameter and remote runs:** in `agent-agentremote`, on `worktree-agent-agentremote`.
  - **Push, artifacts and DesignSync:** in `agent-cloudtools`, on `worktree-agent-cloudtools`.
  - All the worktrees are under /root/golang_projects/sxh/.claude/worktrees/, and all five agents run on Opus 5.5.
- **Push state:**
  - parity2 and workflow had uncommitted changes and no commits yet.
  - tasktools, agentremote and cloudtools had pushed commits; tasktools and agentremote also had uncommitted changes.
- **Done:** all five agents were told to commit their work in progress now and push after every step, at least every ~15 minutes.

## 2026-12-08 CET (decisions on the knowledge-base gaps)

**Owner:** Ask me about the gaps and record my decisions.

**Decisions:**
1. **Bypass under root:** Claude Code's refusal (exit 1), which IS_SANDBOX=1 or CLAUDE_CODE_BUBBLEWRAP lifts. In sxh `daemon.permissions.allowBypass: true` also lifts it, as the explicit opt-in (a deviation, recorded).
2. **Glob and Grep:** off by default on every provider, as Claude Code 2.1.337, with the same opt-in.
3. **Auto-mode classifier without a verdict:** blocks the call (fails closed), as Claude Code.
4. **Auto-dream:** built with Claude Code's behaviour and prompts, off by default, with a setting to turn it on.
5. **Deferred tools on the wire** (`DeferredToolPlaceholder` and `defer_loading`): wherever Claude Code uses them. When a gateway refuses, sxh retries once in the current format and remembers that per provider.
6. **Everything else, as Claude Code:**
   - the 35 hook events;
   - the Stop-hook cap of 8;
   - the stream idle timeout rules;
   - Monitor deferred;
   - the 2.0 s spinner;
   - the "v to open in <editor>" footer and key;
   - the hub wording and glyph;
   - the queue hints removed;
   - AGENTS.md through the built-in plugin;
   - background-only subagents (from the earlier answer).

- **Status:** passed to the parity agent (`worktree-agent-parity2`).

## 2026-12-08 CET (knowledge base done; subagents background-only)

- **The research notes are released in v0.1.43:** docs/cc-parity/KNOWLEDGE.md plus 20 area files, about 2,380 facts, each with its bundle source and sxh's status, plus "How to research Claude Code". AGENTS.md and CLAUDE.md link to it.
- **Checking against the bundle resolved 40 contradictions between earlier notes,** and exposed parity gaps:
  - Glob order;
  - the classifier failing closed;
  - 35 hook events;
  - the deferred-tool wire format;
  - the default tool set;
  - the stream idle timeout;
  - the Stop-hook cap;
  - the root bypass refusal;
  - the spinner cadence;
  - small TUI texts.

**Owner (answer):** subagents run in the background only, as in Claude Code (superseding plan D7).

- **Under way:** an Opus agent (branch `worktree-agent-parity2`) is fixing all of these.

## 2026-12-08 CET (the five tool decisions; research notes)

**Owner (answers):**
- **Tools to build:** ReportFindings and Workflow.
- **Task tools:** Claude Code's TaskCreate, TaskGet, TaskList and TaskUpdate in place of TodoWrite.
- **User memory:** shown to the model, as Claude Code does.
- **Agent tool:** the model choice and remote isolation; remote runs on a remote sxh daemon (the differences between the daemon and SSH runners were explained, and the owner chose the daemon).
- **Cloud tools:** PushNotification, the artifact tools and DesignSync, on self-hosted backends.

**Owner:** Also, remember to note down all that you have learned from your research on claude code.

- **Under way:** five Opus agents in separate worktrees:
  - the Task tools, memory and ReportFindings;
  - Workflow;
  - the Agent model parameter and remote runs;
  - Push, artifacts and DesignSync;
  - the knowledge base, docs/cc-parity/KNOWLEDGE.md: every finding with its bundle source and sxh's status, plus how to research Claude Code.
- **v0.1.42 (compaction strategy) released.**

## 2026-12-08 CET (prompt alignment status)

**Owner:** In terms of system prompts, prompts, tool descriptions are we aligned with claude code?

- **Yes, apart from the deliberate differences listed below.** v0.1.39 and v0.1.40 made the system prompt, user context, notices, tool descriptions and schemas, subagent and built-in agent prompts and side prompts (compaction, titles, plan names, progress summaries, suggestions) Claude Code 2.1.337's word for word.
  - The only substitutions are "Claude Code" → "sxh" and `~/.claude` → `~/.sxh`.
  - About 74 golden tests compare them to captured Claude Code requests (26 captures).
- **Deliberate differences:**
  - The identity line: "You are sxh, a CLI for Claude."
  - No attribution guidance.
  - The statusline-setup agent describes sxh's real status line input.
  - claude-code-guide leaves out the plugin-eval topic.
  - The fast-mode Vertex variant does not apply.
- **Tools still not offered** (the five open decisions):
  - ReportFindings and Workflow;
  - TaskCreate, TaskGet, TaskList and TaskUpdate (TodoWrite is offered);
  - the Agent model and remote isolation;
  - DesignSync, the artifact tools and PushNotification;
  - user memory hidden from the model.
- **Caveat:** the captures were made through the local gateway, so the first-party (api.anthropic.com) variants were checked against the bundle, not captured live.
- **Coming in v0.1.42:** the compaction strategy, which may add notices such as the restored-files notice and the context warnings, also from Claude Code.

## 2026-12-08 CET (compaction decisions)

**Owner (answers):**
- **Summary without a `<summary>` block:** retry once, then accept the reply. This is a deviation from Claude Code, recorded in docs/differences-from-cc.md.
- **Known context windows:** follow Claude Code everywhere; compact when the provider refuses the request.
- **Unknown models:** assume Claude Code's 1M window.
- **API thinking clearing through gateways:** keep it, as Claude Code does.

- **Status:**
  - The compaction agent is applying these and the envx alias fix the full suite found (TestSourceNamesHaveAliases).
  - v0.1.41 (bypass in the Shift+Tab cycle) is published.
  - The compaction work ships as v0.1.42.

## 2026-12-08 CET (bypass permissions)

**Owner:** Can you do a quick release by adding bypass permissions mode? / Yes make bypassPermissions in the Shift+Tab cycle by default. Note this deviation from claude code.

- **Already there:** bypass mode existed, through `--dangerously-skip-permissions`, `--permission-mode bypassPermissions`, `--allow-dangerously-skip-permissions` (Shift+Tab), `permissions.defaultMode` and the hub's `/mode`.
- **v0.1.41:** bypass is now always in the Shift+Tab cycle. The daemon still refuses it without `allowBypass`.
- **Recorded:** the deviation is in docs/differences-from-cc.md §8.

## 2026-12-08 05:00 CET (compaction strategy)

**Owner:** Align sxh compaction strategy with claude code compaction strategy.

- **Started:** an Opus agent on branch `worktree-agent-compaction`.
- **It studies Claude Code 2.1.337's compaction strategy end to end:**
  - the auto-compact threshold formula and its overrides;
  - clearing old tool results (microcompaction);
  - the API context-management edits;
  - precomputed and idle compaction;
  - partial, manual and reactive (prompt-too-long) compaction;
  - subagent compaction;
  - the cut point;
  - what is re-attached afterwards;
  - the summary model and the forked summary with the cached prefix.
- **Deliverables:** the study in docs/cc-parity/compaction-strategy.md, every difference implemented with tests.
- **Overlap:** the compaction prompt wording is already aligned and stays with the prompts agent.

## 2026-12-08 04:45 CET (is the bug fixed?)

**Owner:** Have you fixed the claude code bug?

- **The Anthropic "cache_control.scope global ... not a true prefix" 400:** fixed in v0.1.39 (published, Latest).
- **How it was tested:** with an httptest server returning the exact 400; the turn now succeeds by retrying without the scope.
- **Not verified live:** no agent calls the real Anthropic API.
- **Next for the owner:** install v0.1.39, run `sxh daemon restart`, then retry the session.

## 2026-12-08 04:15 CET (prompt decisions)

**Owner (answers):**
- Identity line: keep "You are sxh, a CLI for Claude."
- Attribution: none.
- Build fast mode, pasted_content and the built-in agents (claude, claude-code-guide, statusline-setup).

- **Recorded.** An Opus agent (branch `worktree-agent-prompts2`) is closing the remaining prompt gaps to match Claude Code 2.1.337:
  - MCP tools always deferred, as Claude Code does;
  - the `mcp__<server>__authenticate` tool;
  - the ListAgents text, session titles and plan file names;
  - agent progress summaries;
  - the order after a compaction and the transcript-path line;
  - the agent message text;
  - untrusted `-p`, and ExitPlanMode in headless mode.
- It is also building the three features and removing the attribution guidance.

## 2026-12-08 04:00 CET (Anthropic 400 on cache_control.scope; prompts aligned)

**Owner:** Can you fix this bug: "Provider anthropic rejected the request: `cache_control.scope: \"global\"` is only valid when every preceding block is also globally scoped ..." (plus a `<total_tokens>15000000 tokens left</total_tokens>` reminder shown in the transcript).

- **Fixed in v0.1.39.**
  - On api.anthropic.com, sxh used to mark the system prompt with the shared ("global") cache scope even when MCP tools were sent inline before it, and the API refuses that.
  - Now, when any MCP tool is inline, sxh uses Claude Code's tool_based layout: plain breakpoints, no global scope.
  - If the API still refuses the scope, sxh retries once without it and keeps it off.
- **The trigger:** your `linkedin` MCP tools. Claude Code always defers MCP tools behind ToolSearch, so they never come before the system prompt; sxh defers them only above 10% of the context.
- **The `<total_tokens>` reminder:** Claude Code sends it only to models whose catalog entry has that capability, and Sonnet 5.5 and Opus 5.5 don't. sxh now does the same, and the TUI hides the reminder as Claude Code does.
- **Open questions:**
  1. Defer MCP tools always, as Claude Code does (this restores the shared cache with MCP servers)?
  2. Add Claude Code's `mcp__<server>__authenticate` tool?

**Owner (goal):** Please study the system prompt, tool descriptions and other prompts of claude code and align sxh to them.

- **Done in v0.1.39.** The prompts and notices are word for word Claude Code 2.1.337's (product name sxh, `~/.sxh`), with golden tests from real captures.
- **12 open questions:**
  1. the identity line;
  2. the features left out (fast mode, pasted_content, built-in agents);
  3. the attribution email and PR URL;
  4. the agent message text;
  5. the ToolSearch default;
  6. untrusted `-p`;
  7. ExitPlanMode in headless mode;
  8. the ListAgents text;
  9. session titles;
  10. plan file names;
  11. agent progress summaries;
  12. the order after a compaction.

## 2026-12-08 CET (update my ~/.sxh/settings.json)

**Owner:** Can you quickly update my config at /root/.sxh/settings.json?

- **Rewritten** in the new layout:
  - the providers now sit directly under `providers` with camelCase keys;
  - the default became `"model": "anthropic/claude-opus-5-5"`;
  - each provider's model is in its `models` list;
  - `gpt-6-luna` is marked `"cacheControl": true`, because the local gateway runs it on a Claude backend;
  - `http`, `permissions.allowBypass`, `workspace.requireTrust` and the MCP timeouts moved under `daemon`.
- **MCP:** the `linkedin` server moved to `mcpServers` in `~/.sxh.json`, the user scope.
- **Backups:** `~/.sxh/settings.json.bak-20261208` and `~/.sxh.json.bak-20261208`.
- **Checked:** v0.1.38's `sxh doctor`, run on a copy of the files, found no problems. `sxh mcp list` shows linkedin with "Needs authentication".
- **Next for the owner:** run `sxh daemon restart` after installing v0.1.38.

## 2026-12-08 01:05 CET (fill the caching gaps)

**Owner:** Yes please fill those 2 gaps thoroughly.

- An Opus agent is working on it on branch `worktree-agent-cachegaps`.
- **Gap 1, cache markers:** a per-provider setting sends `cache_control` markers over OpenAI-compatible gateways.
  - With the default `auto`, the markers go only to Claude ids, and to Gemini ids if the gateways accept them there.
  - The markers sit where the Anthropic path puts them, and the cache writes and reads the gateways report are counted.
- **Gap 2, OpenAI:** `prompt_cache_key` is sent, keyed by the session.
  - With `auto`, it is sent to OpenAI's own URL.
  - If OpenAI's retention options exist, they become settings too.
- Docs, tests and a CHANGELOG entry are included. It will be released after merge.

## 2026-12-08 01:00 CET (prompt caching per provider)

**Owner:** Is there prompt caching done for all providers? e.g. anthropic and others?

- **Anthropic Messages API (any base URL):** yes, the way Claude Code 2.1.337 does it (CACHE-01..12).
  - `cache_control` is placed on the system blocks and on the last two messages; the lifetime is 5m by default and 1h when set.
  - It can be switched off.
  - The first-party-only scope and betas are added only for Anthropic's own URL, or when `SXH_ASSUME_FIRST_PARTY_BASE_URL` is set.
- **OpenAI-compatible providers:** sxh sends no cache markers and relies on the provider's automatic prefix caching, as OpenAI and DeepSeek do.
  - It keeps the prefix stable for that: changing notices go in as new messages, not as edits to the system prompt.
  - It reads the cached-token counts from `prompt_tokens_details.cached_tokens` and DeepSeek's `prompt_cache_hit_tokens`, so `/cost` and the status line show cache hits.
- **Gaps:**
  1. Behind an OpenAI-compatible gateway (LiteLLM, OpenRouter) in front of Claude or Gemini models, nothing caches, because those models need explicit `cache_control`.
  2. sxh does not send OpenAI's `prompt_cache_key`.
  - Both are small optional additions, offered to the owner.

## 2026-12-08 00:20 CET (last subagent, CHANGELOG, tool names)

**Owner:** What is the last subagent waiting for? Also, can you record that in a CHANGELOG.md?

- **The subagents:**
  - The config lead and the config-tui agent had finished their work. Everything is pushed and merged.
  - They showed "waiting" only because of leftover shell loops (`until ! pgrep -f "<pattern>"`). Each pattern also matched the loop's own command line, so the loops could never end.
  - I killed the loops, and both agents then reported finished.
- **CHANGELOG.md:**
  - The config release (v0.1.36) is recorded there, with its behaviour changes.
  - Every older "Unreleased" heading now names the release that shipped it.
  - The agent status is in PROGRESS.md, which is the progress log.

**Owner (earlier, 2026-12-07):** There are git tools e.g. GitCommit in sxh that are NOT in claude code. Align sxh with claude code. / I want the tools to be renamed to claude code names. / I will install myself.

- Done in v0.1.35 (TOOL-88..93):
  - sxh offers Claude Code 2.1.337's tool set, names and definitions; the git tools are gone.
  - Old names map to new ones for stored sessions.
  - Opt-in tools are set with `tools.opt_in`.
- Five decisions are open for you:
  1. Build ReportFindings and Workflow?
  2. TodoWrite, or the TaskCreate/TaskGet/TaskList/TaskUpdate tools?
  3. Keep user memory hidden from the model?
  4. Keep Agent without its model list, and refuse `isolation: "remote"`?
  5. Keep DesignSync, the artifact tools and PushNotification out?
- Installing is yours, as you asked.

## 2026-12-07 20:30 CET (ai-slave3 move, agents, base URLs, this log)

**Owner:** Can you save all my questions and your answers to ANSWERS.md?

- Done: this entry records every question since 16:30 with the answer given in the chat.

**Owner:** What is the behaviour when the base URL is not Anthropic but the API is the Anthropic Messages API?

- Same as Claude Code there: caching stays fully on (breakpoints on the last two messages, 5m by default, 1h with the same settings and the `extended-cache-ttl-2025-04-11` beta, every disable switch). Environment notices go as mid-conversation `role:"system"` messages carrying the last breakpoint; that depends on the model name, not the URL (non-Claude models behind an Anthropic-format gateway get them too, as in Claude Code's captures; Claude models older than opus-4-8 get `<system-reminder>` text).
- Different from direct to Anthropic: the system prompt is two blocks (identity, then the rest with a plain `ephemeral` marker), no global scope, and neither `prompt-caching-scope-2026-01-05` nor `cache-diagnosis-2026-04-07` is sent.
- A proxy that forwards to Anthropic can get the first-party layout with `SXH_ASSUME_FIRST_PARTY_BASE_URL=1` (Claude Code's `_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL`); leave it off for servers that would reject those betas.

**Owner:** Note down the agents' progress, worktree branch, worktree location; commit and push to the remote in PROGRESS.md.

- Done in `PROGRESS.md` ("2026-12-07 17:50 CET: agents in flight", commit `a1c19348`): a table of the seven running agents with branch, worktree, head commit, push state and progress; the background wake-ups agent was told to commit its 29 uncommitted files.

**Owner:** I see we have 7 background agents.

- Yes, all on Opus 5.5 (Fable limit): prompt caching, background wake-ups, the config lead, and the config lead's four sub-agents (CLI, MCP, schema, TUI) that it started itself to work in parallel. Offered to cap the config lead at two sub-agents if the load is too much.

**Owner:** What are the subagents doing now?

- Shell timeout fix (early SIGKILL under the shim, later found to be a test timing bug), prompt caching (global scope and mid-conversation system messages), background wake-ups (its own test run), config lead with CLI, MCP, schema and TUI sub-agents. The CI agent had finished. The TUI sub-agent had 30 files uncommitted for about 20 minutes; the lead was told to enforce the commit-often rule.

**Owner:** Move ai-slave3's sxh files into `/home/ai-slave3/.sxh` and set `cleanupPeriodDays`: "Yes please do that", then "cleanup period 3 months".

- Done: the 0.1.27 daemon was stopped; a full backup is in `/home/ai-slave3/sxh-backup-20261207-163942` (database byte-identical); the commands of `docs/cc-parity/claude-storage.md` §7 ran as ai-slave3 (config, daemon database and artifacts, client state, all 308 history lines converted); project memory moved for `/root/python_projects/agt` and `/root/claude-code-plugins/remote-subagent-plugins`; `~/.sxh/settings.json` holds `{"cleanupPeriodDays": 90}`. The old directories stay until the new version shows the sessions. The installed sxh is still 0.1.27, so a new version must be installed before starting sxh again (open question to the owner).

**Corrections to earlier answers:**

- The 16:30 entry called `timed_out: false` on the agt session's item a second bug. It is not: that command killed its own shell (`… | xargs -r kill`), it was not stopped by sxh's timeout.
- v0.1.29 and v0.1.30 published no binaries: `TestUnixSocketIsPrivate` took the home store's `.scheduled_tasks.json.tmp.*` file for the socket's staging directory and failed the release build. v0.1.31 fixed the test and carries both. v0.1.32 (shell results, background wake-ups, CI) followed; prompt caching is next.

## 2026-12-07 16:30 CET (empty error session, prompt caching, release v0.1.29)

**Owner:** The agt session that has the error (`/status` pasted; a 90 s timeout kill). "Start caching your prompts" (Anthropic console notice). Study how Claude Code does cache control and follow it strictly.

- **The agt session:** confirmed read-only in the daemon database: the stored result of the killed command has exit code 143, empty output, `is_error: true` and `timed_out: false` (second bug: the timeout kill is not recorded as a timeout). The fix (`worktree-agent-emptyerr`) builds the model's text from those fields, so this session works again on its next turn without editing its history.
- **Prompt caching:** confirmed missing: sxh never sent `cache_control`. `worktree-agent-promptcache` copies Claude Code 2.1.337's breakpoints, ttl, headers and switches strictly, with captured request skeletons and a golden test per case.
- **v0.1.29:** `~/.sxh` storage and auto mode released. Before installing: move the old files by hand (§7 of `docs/cc-parity/claude-storage.md`) and set `cleanupPeriodDays` if sessions older than 30 days must stay.

## 2026-12-07 15:00 CET (storage, configuration, empty error result, background wake-ups)

**Owner:** Retention and database-only files: "Follow what Claude Code does." Align CLI args and configuration with Claude Code, except many providers each with many models (from `/models` and/or a whitelist); write user docs on writing configs. We are not at 1.0: enforce the new places, no migration in code, only docs. `⏵⏵ auto on` still shows in 0.1.27. A session broke with `tool_result: content cannot be empty if is_error is true`. Does Claude Code tell the model background tasks will wake it up?

- **Storage:** sessions older than 30 days are removed by default (`cleanupPeriodDays`), and the Claude-Code-shaped files are written too. The automatic move of old directories is removed; a doc lists old path → new path with commands. A test run of the storage branch had moved `~/.config/sxh` and `~/.local/state/sxh` into `~/.sxh` behind links on the owner's machine (cause: a test ran `sxh -h` with the real HOME); data intact; guarded since. An early auto-mode script left 27 lines with `/tmp/pm.*` workspaces in `~/.sxh/history.jsonl`; not edited.
- **Configuration:** `worktree-agent-config` aligns files, precedence, keys, flags and subcommands with Claude Code 2.1.337, adds the multi-provider extension (documented in `docs/differences-from-cc.md`) and a user guide; no `config.json` converter, a key mapping in the docs instead.
- **`auto mode on`:** in `worktree-agent-automode`, finished; ships after the storage branch.
- **Empty error result:** `pkill -f` killed its own shell (exit 143, no output); sxh sent an empty error `tool_result`, which Anthropic rejects on every later request. `worktree-agent-emptyerr` fixes the shell result text and every adapter; stuck sessions recover.
- **Background wake-ups:** confirmed for subagents in the captures ("You will be notified automatically when it completes… continue other work"); `worktree-agent-bgwake` extracts every text and makes sxh's wording and wake-up turns identical.
- **Released:** v0.1.28 (agents hub jobs).

## 2026-12-07 11:00 CET (auto mode, bypass, agent panel, wake-up bug)

**Owner:** What does auto mode do in sxh? Make it behave like bypass (then reverted: continue the auto mode being implemented). Keep bypass permissions only if Claude Code has it. Will sxh's auto mode work identically to Claude Code's? The scheduled wake-up and goal check-in seem buggy.

- **Auto mode (in progress, `worktree-agent-automode`):** interactive sessions start in auto; read-only calls, edits inside the working directories and allow-rule calls run; your own ask rules still prompt; other calls that would ask go to a classifier (`Allowed by auto mode` / `Blocked by auto mode · /permissions to review`); 3 blocks in a row or 20 per session fall back to asking; no verdict means it asks. The auto = bypass decision was reverted at the owner's request.
- **Identical?** Everything around the decision matches Claude Code 2.1.337. The per-call verdict cannot be identical: Claude Code's classifier runs on Anthropic's servers with its own model and prompt; sxh asks the configured model (or `auto_mode.model`) with the request structure observed in Claude Code.
- **Bypass:** kept, because Claude Code 2.1.337 has it (`⏵⏵ bypass permissions on (shift+tab to cycle)`); made to follow its rules (ask rules prompt, deny rules deny, protected paths).
- **Agent panel and pills:** released in v0.1.25.
- **Wake-up / check-in bug:** sxh bug confirmed by the texts; `worktree-agent-wakeint` reproduces it, compares with Claude Code and fixes the root cause.

## 2026-12-07 06:55 CET (footer word for word, worktrees, hub gaps, public repo)

**Owner:** 1. Match Claude Code word for word (bypass label and start mode). 2. Do not remove the remaining worktrees. 3. Fix the hub gaps so it matches Claude Code's UI/UX, studying with tool hooks and tmux on localhost:4000 and gpt-6-luna. Make the GitHub repository public so the release runs can run.

- **1:** `worktree-agent-automode` (Fable) studies Claude Code's `auto` mode with hooks, tmux and the gateway, then adds an `auto` mode, makes it the start mode, labels bypass `⏵⏵ bypass permissions on` and aligns the cycle and every mode text word for word.
- **2:** the 12 remaining worktrees stay.
- **3:** `worktree-agent-hubshell` (Fable): asynchronous `!` shell jobs live under Working with their last output line, no false dispatch failure, `stopped` for a stopped session, and the hub's start state as `claude agents` (same study method).
- **Public repository:** before the change, all git history was scanned for keys and tokens (Anthropic, OpenAI, GitHub, AWS, Slack, private keys); none were found. `jymchng/sxh` is now public, and the release runs for v0.1.19 to v0.1.22 were re-run.

## 2026-12-07 05:30 CET (hub Ctrl+R and cursor, question timeout, trust default, skills, footer)

**Owner:** Verify Ctrl+R renames in Claude Code's agents hub and implement it; replicate the cursor behaviour after archiving; is there a timeout for AskUserQuestion; `require_trust` should default to true; `/my-skill` + Enter must not send the whole SKILL.md; align the hub UI; align the footer (`⏵⏵ auto mode on (shift+tab to cycle) · esc to interrupt`); clean up stale worktrees.

- **Ctrl+R:** yes, Claude Code 2.1.337 renames the selected session in place with Ctrl+R; sxh has done the same since 2026-12-04 (HUB-22), re-verified live.
- **Cursor after removal:** Claude Code keeps the index and clamps it (headers count as rows): the row below, the next group's header, or the row above at the end of the list. sxh now does the same (HUB-23, v0.1.21); the rest of the hub screen was aligned too (HUB-24).
- **AskUserQuestion timeout:** none by default in Claude Code. The `askUserQuestionTimeout` user setting (60s, 5m, 10m) shows `auto-continue in Ns · any key to stay` in the last 20 s and then continues with the answers selected so far, telling the model "No response after Ns — the user may be away from keyboard. ...". sxh does the same (v0.1.20); `permissions.interaction_timeout` stays as the daemon-side deadline.
- **Trust:** `workspace.require_trust` defaults to true (v0.1.20); `sxh -p` skips the question as Claude Code's `-p` does; the home folder's Yes lasts one run.
- **Skills:** `/my-skill` + Enter shows only `/my-skill args`; the SKILL.md body goes to the model as a hidden block, as in Claude Code (v0.1.19). Positional arguments now count from 0.
- **Footer (v0.1.22):** sxh now reads `⏵⏵ auto on (shift+tab to cycle) · esc to interrupt` in a bypass turn and `⏸ manual mode on · ? for shortcuts` idle in default mode, with Claude Code's hint order, draft rule and narrow cuts. Still different by earlier owner decision: bypass is labelled `auto on` (Claude Code: `auto mode on` for its separate auto mode), and sxh starts in default mode where Claude Code starts in auto. Owner to decide whether to change both.
- **Worktrees:** 67 merged, clean worktrees removed; 12 left with unmerged commits, uncommitted edits or notes, pending your decision.
- **Release blocker:** GitHub does not start the release jobs for v0.1.19+ (billing: failed payment or spending limit). Fix billing, then `gh run rerun <id>`.

## 2026-12-06 22:05 CET (what the previous session left undone, and finishing it)

**Owner:** Summarize what was not done in the previous session (and finish it). Isn't the integration owner me (you)?

Yes: in this session I am the integration owner, so I merge, bump the version, tag and release.

The previous session's goal had six Claude Code alignments; it finished ToolSearch names and stopped half-way through the worktree item. All are now done:

1. ToolSearch `select:` with Claude Code's names (TOOL-70; v0.1.17).
2. Worktree base ref and the running-task check in `exit_worktree` (TOOL-72, TOOL-73; v0.1.17).
3. Tab completion in the /add-dir dialog (TOOL-76; v0.1.18).
4. `/add-dir <path>` asks "Yes, for this session / Yes, and remember this directory / No"; remember saves to `.sxh/settings.local.json` (TOOL-75; v0.1.18).
5. `/cd` moves the whole session (`session.move`), asking "Moving to a new directory:" for an untrusted directory (TOOL-77; v0.1.18).
6. `ask_user_question` text and number questions, title and skipping (`tools.ask_user_question.extended`), and HTML previews (`tools.ask_user_question.preview_format: html`) (TOOL-78, TOOL-79; v0.1.18). Both are off by default, as in Claude Code's terminal.

**Checks:** gofmt, vet, build and `go test ./...` green. **Still different:** /cd does not run Claude Code's project MCP approval after a move; directory completion reads the client's file system (the daemon's when both run on one machine).

## 2026-12-06 21:25 CET (daemon environment and the past-session worktree work)

**Owner:** `sxh daemon start` is sensitive to environment variables (`CMD_API_KEY="SECRET" sxh daemon start` works, `CMD_API_KEY="SECRET" sxh` afterwards does not): is this Claude Code behaviour? Remove .claude from the protected directories. Finish the past session's work.

- **Not Claude Code behaviour; it follows from sxh's daemon.** The daemon reads the provider key (`api_key_env`) from its own environment. The client sends a session only an allow-list of toolchain variables (PATH, VIRTUAL_ENV, ...), never credentials. Claude Code is one process and reads its own environment on every run. Stop the daemon (`sxh daemon stop`) and start it with the variable set. Written up in `docs/troubleshooting.md`.
- **`.claude` is no longer protected** (TOOL-74); `.git`, `.sxh` and the rest still are.
- **Past session finished:** `exit_worktree remove` refuses while a task runs in the worktree (TOOL-72); `worktree.base_ref` (`fresh` default, `head`) as Claude Code's `worktree.baseRef` (TOOL-73). Released as v0.1.17.
- **Still open:** subagent isolation starts from HEAD; no check for other live sessions or tmux in `exit_worktree`.

## 2026-12-06 18:25 CET (finished: the remaining tool gaps)

**Owner:** Read 06-12-2026-2313.txt and finish where you left off.

The four gaps left after v0.1.12 are closed and released as v0.1.13 to v0.1.16 (Linux and macOS, amd64 and arm64). The implementers ran on Fable this time.

- **v0.1.13, ToolSearch deferral:** rarely used built-ins (todo, cron, plan mode, monitor, process_stop, notebook_edit, web_fetch, web_search, send_message, worktree tools) are left out of the first request and announced by name; the model loads them with ToolSearch, as in Claude Code. `tools.defer_builtins: false` turns it off.
- **v0.1.14, commands:** `/output-style` with no argument prints Claude Code's list; `/add-dir` with no path opens the "Add directory to workspace" dialog; a clean `/rewind` shows nothing; `/add-dir` and `/cd` use Claude Code's texts.
- **v0.1.15, worktrees:** new `enter_worktree`/`exit_worktree` (EnterWorktree/ExitWorktree) move the session (root, shell cwd, file state) into `.sxh-worktrees/<name>` and back; `exit_worktree remove` refuses with changes unless `discard_changes`. `task` accepts `isolation: "worktree"` (an unchanged worktree is removed) and `name`.
- **v0.1.16, questions and fetch:** `ask_user_question` options take a `preview`, shown side by side in the TUI (stacked when narrow), and the answer carries notes and the chosen preview as annotations. `web_fetch` runs Claude Code's domain safety check first.

**Checks:** gofmt, vet and build clean. `go test ./...` was green for v0.1.13 and v0.1.14. For v0.1.15 and v0.1.16 one timing test failed in each full run under load (`TestEventLanesLag`, `TestParentPollingIsRefusedAndNoticeIsSingle`); both pass alone, the second over 180 runs and 20 race runs. Live on the gateway: the model loaded `web_fetch` with ToolSearch, the domain check passed, and the fetch answered "Example Domain".

**Decision for you:** the domain check is on by default, as in Claude Code, so each new host first calls `api.anthropic.com`; offline it refuses fetches until `web.fetch.skip_preflight` (or `SXH_SKIP_WEBFETCH_PREFLIGHT=1`) is set. Say if you want it off by default.

**Still different** (listed in `docs/cc-parity/`): deferred names go in the system prompt, not a system-reminder; `select:` needs sxh names; no Tab completion in the /add-dir dialog and no "remember" prompt for `/add-dir <path>`; `/cd` moves only the shell; new worktrees start from HEAD (no `worktree.baseRef`), and `exit_worktree` does not check for running background tasks; text/number questions and HTML previews are not ported.

## 2026-12-06 17:15 CET (where the worktrees are)

**Owner:** Tell me where are the worktrees located.

Under `/root/golang_projects/sxh/.claude/worktrees/`, one folder per branch:

| Work | Path | Branch |
|---|---|---|
| Worktree tools, Agent isolation | `.claude/worktrees/agent-worktree` | `worktree-agent-worktree` |
| ToolSearch deferral | `.claude/worktrees/agent-toolsearch` | `worktree-agent-toolsearch` |
| AskUserQuestion previews, web check | `.claude/worktrees/agent-askweb` | `worktree-agent-askweb` |
| /output-style, /add-dir, /rewind | `.claude/worktrees/agent-cmdnoarg` | `worktree-agent-cmdnoarg` |

Every branch is also pushed to `origin`. The same folder holds about 70 older worktrees from earlier work (`git worktree list`). `/tmp/sxh-docs-feature` is listed as prunable: its directory no longer exists.

## 2026-12-06 16:25 CET (rule: commit and push often)

**Owner:** Send a message to all subagents to always commit and push often. Add it to the rules in CLAUDE.md and AGENTS.md.

Sent to the four running implementers (worktree tools, ToolSearch deferral, AskUserQuestion previews and web check, command parity). The rule in `CLAUDE.md` and `AGENTS.md` (Git and worktrees) now reads: every agent and subagent always commits and pushes often: every logical step, work in progress included, pushed right after each commit, at least every ~15 minutes of work (was ~30), and never leaves work uncommitted or unpushed while continuing.

## 2026-12-06 12:52 CET (finished: 100% tool alignment; web and notebook tools; command records)

**Owner:** Align sxh's tools with Claude Code's, 100%. Build Web Fetch, Web Search and NotebookEdit. For the commands that still use temporary notices, follow whatever Claude Code does.

All four branches are merged and released as v0.1.9 to v0.1.12 (Linux and macOS, amd64 and arm64). The implementers stopped once on the usage limit and again because Fable needed usage credits, so they were relaunched on Opus 5.5 in the same worktrees, as the rules say.

- **v0.1.9: `read_file`, `search_files`, `notebook_edit`.**
  - `read_file` works like Claude Code's Read. It numbers lines, uses Read's offset/limit and size limits with Claude Code's texts, and reads images, PDFs (`pages`) and notebooks. Images and PDFs reach the model as image/document blocks on both providers.
  - `search_files` works like Glob: newest first, at most 100 results, Claude Code's texts.
  - New `notebook_edit` works like NotebookEdit: replace, insert or delete a cell, after a prior read.
  - `list_directory` stays (Claude Code has no LS tool; removing it would break older sessions).
- **v0.1.10: `web_fetch` and `web_search`.**
  - These work like WebFetch and WebSearch:
    - same inputs, limits and texts;
    - http upgraded to https, and redirects as Claude Code handles them;
    - a small model answers the prompt about the page;
    - 15-minute cache;
    - permission per host, with documentation hosts preapproved;
    - TUI rows `Fetch(url)` / `Received 46.8KB (200 OK)` and `Web Search("q")` / `Did 1 search in 10s`.
  - Search runs on Anthropic's server-side search when the provider is Anthropic. Otherwise it uses a backend set in settings (`web.search.backend`: `provider`, `brave`, `tavily`, `searxng`). With none, the tool is not offered, as in Claude Code.
  - The local gateway supports search but must be chosen explicitly (`provider`), because an endpoint that ignores the option would answer from memory.
- **v0.1.11: the remaining tools.**
  - `execute_shell` keeps large output in a file with Claude Code's preview block, and its background texts match.
  - `process_stop` works like TaskStop, `monitor` like Monitor, `todo_write` like TodoWrite.
  - `ask_user_question` takes 2-4 options and `multiSelect`.
  - `exit_plan_mode` uses Claude Code's texts, and a new `enter_plan_mode` (EnterPlanMode) always asks you.
  - Claude Code's tool names work as call aliases and in permission rules.
  - Comparison: `docs/cc-parity/tool-audit.md`.
- **v0.1.12: the twenty commands.** Each command keeps its outcome in the conversation where Claude Code does, as a user or a system record:
  - `/theme`, `/model`, `/plugin`, `/mcp`, `/config`, `/resume`, `/branch`, `/add-dir`, `/feedback`, `/output-style`, `/compact`, `/cd`, `/skills` and `/memory` now keep it.
  - `/rewind` and `/btw` keep nothing, as in Claude Code.
  - `/init` and `/statusline` are prompt commands in Claude Code.
  - `/profile` and `/remember` have no Claude Code counterpart and are unchanged.
  - Table: `docs/cc-parity/local-command-records.md`.

**Remaining differences** (each listed in its `docs/cc-parity/` study):
- No Anthropic domain-safety check before a fetch.
- The page model is not always Haiku.
- Glob, Grep and the notebook reader run in Go rather than ripgrep.
- A large WebP can't be scaled.
- PDF pages need poppler-utils.
- Tools not built yet:
  - EnterWorktree/ExitWorktree that move the session;
  - deferring tools behind ToolSearch;
  - AskUserQuestion previews;
  - the Agent `isolation` option;
  - `/output-style` and `/add-dir` without arguments still differ.

**Machine note:** `/tmp` (a 12G tmpfs) is full: about 6G is not visible to this account and 2.8G is old scratch copies from earlier sessions. I deleted nothing. The tests ran with `TMPDIR=/var/tmp/sx`, and two TUI tests were made independent of the temp path's length.

## 2026-12-06 06:45 CET (100% tool alignment; web and notebook tools; commands that use notices)

**Owner:** Align sxh's tools with Claude Code's, 100%. Build Web Fetch, Web Search and NotebookEdit. For the commands that still use temporary notices, follow whatever Claude Code does.

Started four implementers, each on its own branch:
- `worktree-agent-web`: `web_fetch` and `web_search` as Claude Code's WebFetch and WebSearch. That covers the fetch-and-summarise step with a small model, the cache, redirects and per-domain permission. Search uses Anthropic's server tool on Anthropic, and a configurable backend for other providers.
- `worktree-agent-readnb`: `notebook_edit` (NotebookEdit). Also `read_file` as Read: line numbers, images, PDFs, notebooks, its limits and texts. And `search_files` as Glob.
- `worktree-agent-localrec`: the twenty commands. Each one's outcome is checked against Claude Code (bundle and live session files) and recorded in the conversation where Claude Code records it.
- `worktree-agent-toolaudit`: every other tool (shell, process/monitor, todos, agents, questions, plan mode, cron, git/worktrees) compared with Claude Code and aligned. The audit goes in `docs/cc-parity/tool-audit.md`.

## 2026-12-06 06:25 CET (are you continuing the tasks from the 06-12-2026-1240 session?)

**Owner:** Are you continuing the tasks from `06-12-2026-1240.txt`?

Yes. Both agents from that session (edit/write + search, and `/export` records) stopped on the weekly usage limit before finishing. I finished both branches myself:

- **v0.1.7 (`worktree-agent-editgrep`):** `edit_file` and `write_file` refuse an existing file that the session has not read, or that changed since it was read. The refusal comes before any permission prompt and uses Claude Code's texts. A compaction forgets the reads. `search_text` now takes Claude Code Grep's options: `pattern`, `output_mode` (file list by default, content, count), `-A`/`-B`/`-C`, `-n`, `-i`, `-o`, `type`, `multiline`, `head_limit` (250), `offset`. Its output matches Grep's, and it picks files by ripgrep's ignore rules. Old `query` calls still work. Remaining differences are in `docs/cc-parity/edit-grep.md`: Go regex syntax, no curly-quote matching.
- **v0.1.8 (`worktree-agent-localcmd`):** each `/export` result stays in the transcript as `❯ /export <args>` / `⎿  <output>`. It is still there after a resume, and the model sees it as Claude Code sends it. This was the last `/export` difference.
- **Other commands still using temporary notices**, for you to decide on: `/rewind`, `/theme`, `/model`, `/plugin`, `/mcp`, `/config`, `/statusline`, `/resume`, `/profile`, `/branch`, `/add-dir`, `/remember`, `/init`, `/feedback`, `/output-style`, `/compact`, `/cd`, `/btw`, `/skills`, `/memory`. The new `session.record_local_command` can record any of them.

## 2026-12-06 (texts name sxh; are the tools fully aligned?; /export leftovers; edit/write and search)

**Owner:** Yes, the check-in text should say sxh. Are sxh's tools fully aligned with Claude Code's? Align the three remaining `/export` differences. Then: align `edit_file`/`write_file` (read first) and `search_text` (Grep's options) with Claude Code.

- **sxh in model-facing texts (v0.1.6):** the paused check-in now says "sxh won't wake this session…". Two other texts given to the model named Claude Code and now say sxh: the caveat on `!` command output, and the note on escaped characters in saved-output previews.
- **Are the tools fully aligned? No.** v0.1.5 aligned only where the tools can reach. They still differ in behaviour and coverage:
  - sxh has no web fetch/search and no notebook editing;
  - `read_file` returns plain text without line numbers, and reads no images or PDFs;
  - `edit_file`/`write_file` don't require reading the file first;
  - `search_text` lacks Grep's output modes, context lines and multiline matching.
- **`/export` (v0.1.6):**
  - The menu has no numbers and lists descriptions in a column, as Claude Code does.
  - A session holding only `!` commands is named after the first one (`…-bash-inputcd-tmpbash-input.txt`, Claude Code's slug).
  - Keeping every export result in the transcript needs a new kind of conversation record (protocol, daemon, TUI, model context). Claude Code stores slash commands and their output that way. A Fable agent is building it on `worktree-agent-localcmd`. It will also list which other commands show temporary notices where Claude Code keeps a record.
- **edit/write and search:** a Fable agent on `worktree-agent-editgrep` is finding Claude Code's exact rules in its bundle and applying them to sxh. For Edit and Write: a file must be read first, the check for changes since the read, and the error texts. For Grep: output modes, `-A/-B/-C`, `-n`, `-i`, `type`, `multiline`, `head_limit`/`offset`, sorting and output format.

## 2026-12-06 01:35 CET (goal deferral and tool scope: done)

**Owner:** (the two items from the entry below)

Both are done and released.

**`/goal` with background agents (v0.1.4).** sxh now does what Claude Code 2.1.336 does. When a turn ends while background agents, shells or monitors are running, the goal is not evaluated, so nothing stops or wakes the agent. Instead it gets Claude Code's "Goal check-in" reminder: after 30 min, then 60, then every 120 min. It lists what is still running and asks the agent to check on it. After 3 check-ins with no message from you they pause until you write. Once a turn ends with no work left, the goal is evaluated as before. The study is in `docs/cc-parity/goal-deferral.md`.

**Tools outside the workspace (v0.1.5).** Claude Code's tools are not bounded to the workspace, and sxh's now aren't either. Read, write, edit, list and the two search tools accept any path, and both search tools gained a `path` parameter. A path outside the working directories asks for permission instead of failing.
- Bypass mode allows it.
- acceptEdits does not auto-allow edits outside.
- Deny rules and protected paths (`.git`, shell rc files, sxh's own state) still win, also when a symlink leads there.

The side-by-side comparison is in `docs/cc-parity/tool-scope.md`.

**Remaining differences:**
- Goal deferral is forgotten if the daemon restarts.
- A search outside can be approved only once at a time.
- There is no diff preview for an outside edit.
- The paused-check-in message given to the model names "Claude Code", because it copies Claude Code word for word. Tell me if it should say sxh instead.

## 2026-12-06 (goal evaluation with background agents; workspace-bounded tools)

**Owner:** (1) In sxh, when /goal is active and the agent goes idle with background agents still running, the goal evaluator runs, stops it and wakes it up. Claude Code doesn't. Investigate Claude Code's behaviour and align sxh. (2) Many sxh tools are restrictive because they are bounded to the workspace. Are Claude Code's tools the same? If not, align sxh's tools with them.

(1) Confirmed in the Claude Code 2.1.336 bundle, and seen in this very session: when a turn ends while background work is running, Claude Code does not evaluate the goal. It defers the evaluation and later sends a "Goal check-in" reminder.
- "background work still running … deferred for N min", with the list of running items: check on them and keep waiting, or fix or stop them.
- "background work no longer running": continue toward the goal.

sxh evaluates at once instead. A Fable agent on `worktree-agent-goaldefer` finds Claude Code's exact rules (what counts as background work, the check-in timer and its cap, what happens when work reports back) and implements them in sxh.

(2) A second Fable agent, on `worktree-agent-toolscope`, compares every sxh tool's reach with Claude Code's Read, Write, Edit, Glob, Grep and Bash, and writes the comparison to `docs/cc-parity/tool-scope.md`. My understanding, which it checks: Claude Code's tools accept any absolute path. A path outside the working directories goes through permissions instead of being refused. Reading or editing there asks in the default mode and is allowed in bypass mode. Deny rules and protected paths still apply, and a `cd` outside the working directories is reset. The agent then replaces sxh's hard workspace refusals with the same permission gating, keeping symlink checks and protected paths.

Both are checked against Claude Code and live in tmux. I merge each after review, version bump, tag and release.

## 2026-12-05 21:00 CET (finish the stopped tasks; `/export` not in the working directory)

**Owner:** Finish the tasks left off in the 23:49 session. Also, `/export` does not write the file to the working directory: the session was in `~/typescript_projects/larpable`, but the file went to `~/golang_projects/sxh-test`. Before fixing, study Claude Code's `/export` behaviour.

All done and released.

**What Claude Code 2.1.336 does** (from its bundle and a live run in tmux): a relative name is resolved against the current directory, which follows `cd`. A name with no extension gets `.txt`, and missing folders are created. `/export name` refuses an existing file with `the file already exists · run /export to overwrite it`. The menu asks `Overwrite this file?` (No, change the name · Yes, overwrite). The result reads `Conversation exported to <full path>`. The default name is `<YYYY-MM-DD-HHMMSS>-<first prompt>.txt`.

**The bug:** sxh resolved the name against the directory the TUI was started in, not the session's working directory, which is where `!pwd` runs. sxh now follows the session's directory (`/cd` and `!cd` included) and matches the rest of Claude Code's behaviour above. Checked live: after `!cd sub`, `/export notes` writes `sub/notes.txt`. Released in **v0.1.1**.

**The stopped tasks** (both agents hit the usage limit at 15:35; relaunched on Fable in the same worktrees):
- **v0.1.2:** `!` commands. A finished background command reaches the model as Claude Code's `<task-notification>` XML. Messages about a backgrounded command use Claude Code's exact wording, with `TaskStop` and `Read` callable. Older `!` outputs collapse to 3 lines plus `… +N lines`, and ctrl+o expands them.
- **v0.1.3:** dialogs.
  - "Type something." sits at the options' column with Claude Code's drawn caret.
  - The hub's Ctrl+R rename opens empty for a session you never named and prefilled for one you did, with `enter to save · esc to cancel`.
  - The footer reads `⏵⏵ auto on`.

**Releases:**
- v0.1.1 did not publish: the release's test step hit a test bug that has failed CI since this morning. I fixed it in v0.1.2 instead of moving the tag.
- v0.1.2 and v0.1.3 are published for Linux and macOS (amd64 and arm64).

**Still different from Claude Code:**
- sxh uses its own task ids and output paths, and shows the aliases under sxh's tool names.
- There are no "still running" check-ins.
- The `/export` menu shows option descriptions after ` · ` instead of in a column.

## 2026-12-05 16:51 CET (full release instruction)

**Owner:** Show me the entire text.

The following text appears in both guides:

- For every merge into `main`, the integration owner must:
  1. Increment the project version, keeping `VERSION` and the default in
     `internal/version/version.go` in sync. Use the next appropriate semantic
     version and ensure the corresponding `v<version>` tag does not exist.
  2. Run the acceptance checks, commit the version increment on `main`, and
     push `main` to the remote.
  3. Tag the resulting commit as `v<version>` and push that tag to `origin`
     (for example, `git tag v0.1.1` and `git push origin v0.1.1`). Never move
     or force-push an existing tag.
  4. Check that `.github/workflows/release.yml` succeeds and publishes the
     GitHub release; investigate and report any failure. The tag push triggers
     builds for Linux and macOS on amd64 and arm64.

## 2026-12-05 16:41 CET (tag each merge)

**Owner:** Add fuller instructions to both files instructing agents to tag it too.

Updated both guides: after each merge into `main`, the integration owner increments the version, runs the checks, commits and pushes `main`, creates and pushes the matching `v<version>` tag, and checks the release workflow.

## 2026-12-05 16:34 CET (binary release workflow)

**Owner:** Is there a GitHub workflow that releases the binary for different OSes?

Yes. `.github/workflows/release.yml` builds and publishes `sxh` and `sxh-daemon` for Linux and macOS, each on amd64 and arm64. It runs when a `v*` tag is pushed or manually for an existing tag. It verifies the code, packages the binaries with checksums, and creates or updates a GitHub release. Windows is not included. A merge to main alone does not trigger it.

## 2026-12-05 16:33 CET (exact version rule)

**Owner:** Show me the exact text you wrote.

The same line appears in both files:

> Increment the project version every time a merge into `main` is made.

## 2026-12-05 16:33 CET (version on merge)

**Owner:** Add to AGENTS.md and CLAUDE.md that the version must be incremented every time a merge to main is done.

Updated both guides to require a project version increment for every merge into `main`.

## 2026-12-05 15:30 CET (question "Type something.", hub rename, `!` differences, "auto on")

**Owner:** Align with Claude Code: (1) the "Type something." option in agent questions; (2) the agents hub Ctrl+R rename screen; (3) fix the three remaining `!` differences (messages name sxh's tools, background-command completion notice is not Claude Code's XML, saved-output previews are not collapsed); (4) rename 'bypass permissions on' to 'auto on'.

Two Fable agents on separate files:
- `worktree-agent-tuidialogs`: the "Type something." row (placeholder, cursor, typed text, hints, Enter), the hub rename (Claude Code edits the name in the row and shows `enter to save · esc to cancel`; the agent checks the exact rules in the bundle), and the footer label `⏵⏵ auto on`. That last one follows your decision, which overrides the Claude Code text kept earlier; the difference is recorded in docs/cc-parity.
- `worktree-agent-bangparity`: Claude Code's exact wording for backgrounded and saved `!` commands, with the tool names it uses made callable in sxh so the text still works; Claude Code's XML completion notice for background commands; and older saved-output previews collapsed in the transcript as Claude Code does.

Both are checked against the installed Claude Code 2.1.336 and live in tmux. I merge each after review and the full checks.

## 2026-12-05 15:20 CET (mention space, history, footer pill: done)

**Owner:** (the 14:10 report: no space after a directory @-mention, shared input history, missing `N shells` pill, maybe use `⏵⏵ auto on`)

All three are merged and pushed (8ac7841), checked against Claude Code 2.1.336 itself.

1. @-mention: accepting a directory (or file) with Enter or Tab now inserts `@docs/cc-parity/ ` with a space and closes the menu, as Claude Code does. Tab first completes the common prefix, so `@docs/cc` Tab Tab gives `@docs/cc-parity/ `.
2. History: confirmed shared. Up walked every session's prompts in the workspace, newest first. It now follows Claude Code: this session's prompts first, then the project's other sessions, never other projects. Ctrl+R searches everywhere and Ctrl+S cycles session/project/everywhere.
3. Footer: the label was not the cause. The `N shells` pill was the lowest-priority footer segment, so it was the first thing cut when the row got narrow (for example, at 76 columns with a todo list), while the hints stayed. It now sits right after the mode and is never dropped before the hints: `⏵⏵ bypass permissions on · 1 shell · esc to interrupt · ↓ to manage`. I kept `bypass permissions on`. That is exactly what Claude Code shows for this mode (`--dangerously-skip-permissions`). Claude Code has no "auto on" label, and `auto mode on` is a different mode that sxh does not have.

Full checks pass on main. Small leftovers: Claude Code's @ menu starts with no row selected, so Enter sends the prompt, while sxh selects the first row. Narrow footers drop whole hints instead of cutting them with "…". The order of the agents pill differs slightly.

## 2026-12-05 14:45 CET (status: restart work merged)

**Owner:** (continuing "finish where you left off")

Running turns and background shells now survive a daemon restart and a kill -9, and that work is merged into main (7f8250d, ARCH-18/19). After a restart or crash the turn continues. A tool call that was cut off is reported to the model as interrupted and is not re-run (read-only calls excepted). After the third crash during one turn, it is marked interrupted instead of resumed again. Background shells run in a small helper process outside the daemon and are picked up again: output, completion notice and stop all keep working. Live tmux check with the gateway: 49 PASS, 0 FAIL. Full checks pass on main. Still open: a half-streamed model reply is requested again, foreground commands running at the moment of a crash end with the daemon, and monitors are not restarted. The TUI fixes (mention space, history, footer pill) are still in progress.

## 2026-12-05 14:10 CET (mention trailing space, shared history, missing shells pill)

**Owner:** After choosing a directory from the @-mention list with Enter or Tab, Claude Code inserts a space after it and sxh doesn't; align. All sessions seem to share the same input history; verify and align with Claude Code. While a turn runs with background shells, the `N shells` pill is missing from the footer (Down then Enter still opens the overlay); maybe `⏵⏵ bypass permissions on` is too long; if so, use `⏵⏵ auto on` as Claude Code does.

First look at the code: prompt history is one `history.jsonl` file, with each entry tagged with workspace and session. The footer's mode label is `bypass permissions on`, and the shells pill is a separate footer segment with lower priority, which fits the guess that it is dropped when the line is too long. A Fable agent (`worktree-agent-tuialign`) is checking each point against the installed Claude Code first (its bundle and captures), then matching it: the space after an accepted mention, how Up/Down and Ctrl+R history are filtered by project and session, the real cause of the missing pill, and Claude Code's exact label for this permission mode. The agent uses "auto on" only if that is what Claude Code shows for this mode. Tests and a live tmux check at 80 and 100 columns are part of the brief. It works only in TUI files, separate from the restart agent.

## 2026-12-05 14:00 CET (permissions)

**Owner:** I have given you full permissions.

Thanks. Git now works in the main checkout with the session-wide safe.directory override, so checks can run on main itself again. The turns-and-shells agent has its first commit (d0c5cb0, turns survive daemon restarts and crashes, ARCH-18) and is still working. When it reports, I will merge it, run the full checks and push main.

## 2026-12-05 13:55 CET (finish where you left off: one-daemon differences)

**Owner:** Finish where you left off, i.e. remove the remaining one-daemon differences: session sockets, per-project network env, the shared event queue, and running turns and background shells across a restart. Also: "I also merged a PR for docs changes only."

Your docs PR #6 is on main (fast-forward to 00458aa). The main checkout still held older uncommitted drafts of the same files, all already contained in the PR. I backed them up, set them aside, and changed nothing in the PR.

Per-session event lanes are now merged (203898d, ARCH-17). Each session's events are delivered in their own ordered lane, served fairly across sessions. Writes to SQLite also queue in arrival order. While another session floods events, a session's events reach the bus in 0.2-5 ms instead of 0.6-1.25 s. gofmt, vet, build and `go test ./...` pass on the merged tree (one TUI test failed once under load and passed on rerun).

Already merged earlier and reported then: session sockets survive a planned restart (fd handover, ~0.2 s, no refused connection) and a kill -9 (same path and token, TUI resumes) (ARCH-16). SXH_* twins exist for every CLAUDE_CODE_*/CLAUDE_*/ANTHROPIC_* variable, and each project's settings `env` applies to the daemon's own requests (NET-22, NET-23).

Still in progress: running turns that survive a crash or a drain timeout (with a resume limit against crash loops), and background shells that run outside the daemon and are picked up again after a restart. A Fable agent was relaunched on this after the usage limit stopped the first one.

## 2026-12-05 12:07 CET (command and skill file size limit)

**Owner:** Is the change to remove the 256 KiB limit huge?

The code change is small: a shared reader in `internal/extensions/commands.go`
enforces the limit for command files and `SKILL.md`. Removing or increasing it
would also need boundary and end-to-end testing, and large instructions can
still hit model context or transport limits and consume memory. The separate
16 KiB model skill-index budget would remain. No code change was made.

## 2026-12-05 12:06 CET (command picker limits)

**Owner:** Is there a limit to how many commands or skills the command picker can select from?

The picker has no fixed item-count limit in its current implementation. It
displays a terminal-height-limited window with a “more” indicator; arrow keys
scroll through matches and typing filters them. Names can be hidden by
collisions, trust, disabled extensions or `user-invocable: false`. Separately,
the model's automatically offered skill index has a 16 KiB size budget, and
each command or skill file is limited to 256 KiB; neither is a picker count
limit.

## 2026-12-05 11:22 CET (calling a skill)

**Owner:** How does the user call a skill in sxh?

Enter `/skill-name` in the sxh prompt, with optional arguments such as
`/review-change error handling`. The name comes from frontmatter `name`, or
the directory name by default; plugin skills use names such as
`/toolkit:review`. Run `/reload-skills` after adding one. The model can also
choose a matching skill unless `disable-model-invocation: true` is set;
`user-invocable: false` hides it from direct slash invocation.

## 2026-12-05 11:21 CET (user skills directory)

**Owner:** Where is the user extension directory?

With the current root user's default configuration it is `/root/.config/sxh`;
user skills go in `/root/.config/sxh/skills/<name>/SKILL.md`. Create the
directory if needed and run `/reload-skills` in sxh. `extensions.user_dir`,
`SXH_EXTENSIONS_USER_DIR`, and `XDG_CONFIG_HOME` can change the location.

## 2026-12-05 11:21 CET (global workspace trust configuration)

**Owner:** Add `require_trust: true` to the global JSON.

Added `workspace.require_trust: true` to `/root/.config/sxh/config.json` and
validated it with `sxh config validate`. Restart a running daemon to apply it.

## 2026-12-05 11:19 CET (trusting a workspace)

**Owner:** How do I add a directory to trusted workspaces?

Set `workspace.require_trust` to `true` in the daemon config, restart the
daemon, then run `sxh` interactively in the directory and select “Yes, I trust
this folder”. This records a daemon-owned decision; the option defaults to
false, so the prompt otherwise may not appear. Trust applies to descendants
unless overridden. Project extensions can then load; `/reload-skills` reloads
skills. Programmatic clients can use `workspace.trust.set` with an absolute
directory path and an admin connection. See `docs/protocol/permissions.md`.

## 2026-12-05 11:15 CET (handoff and documentation)

**Owner:** Study `05-12-2026-1811.txt` as well.

Reviewed the handoff, including the earlier question about running the TUI
directly from `bin/` with a separate workspace and config. Added that workflow
to Getting Started and a runnable Go SDK health-check example, verified
against an isolated local daemon. The handoff also records restart work that
was still in flight; it is not treated as proof of the current implementation.

## 2026-12-05 11:11 CET (documentation improvements)

**Owner:** Enhance sxh documentation.

Added a troubleshooting guide covering startup, providers, approvals, sessions
and skill discovery, and linked it from the README and getting-started guide.

## 2026-12-05 10:12 CET (Socket illustration)

**Owner:** Draw it out.

Generated and displayed a concept illustration of Socket the fox, with a
curled cable tail and terminal prompt on its chest.

## 2026-12-05 10:12 CET (mascot suggestions)

**Owner:** Suggest some mascots for this repository.

- **Sprocket the axolotl:** a friendly little coding companion with gill
  fronds shaped like terminal prompts; distinctive and easy to animate.
- **Socket the fox:** a clever fox with a curled cable tail and a terminal
  prompt on its chest; reflects the daemon's client connections.
- **Echo the bat:** a small bat navigating by signals; represents events,
  messages and a daemon working in the background.
- **Patch the octopus:** an octopus juggling tools and tasks; represents
  multiple clients and concurrent work.
- **Hex the firefly:** a glowing helper that lights up the terminal; simple
  to draw at small sizes and suited to light and dark themes.

My pick is **Socket the fox**: the name connects naturally to sxh's local
transport, and the silhouette would work well as an icon or animated mascot.

## 2026-12-05 09:35 CET (getting started and installation guides)

**Owner:** Add Getting Started and Installation guides too.

Added `docs/getting-started.md` and `docs/installation.md` and linked both,
along with the skills guide, from the README. No code was changed.

## 2026-12-05 09:35 CET (adding skills documentation)

**Owner:** Write new documentation on how to add skills to `sxh`; do not alter code.

Added `docs/adding-skills.md` with a practical example, installation scopes,
invocation, optional controls and troubleshooting. No code was changed.

## 2026-12-05 16:55 (remove the one-daemon differences; SXH_* twins for Claude variables)

**Owner:** fix the remaining differences: session sockets do not survive a daemon restart; a project's settings `env` does not reach the daemon's own requests; all sessions' events share one queue (0.3-5 s late under a flood). Also every CLAUDE_CODE_*, CLAUDE_*, ANTHROPIC_* variable must have an equivalent SXH_* variable.

Three Fable agents, separate files, branches from main (bb4038c):
- `worktree-agent-evlanes`: per-session event delivery lanes (ordered per session, fair across sessions), measured with the lag benchmark; target: the other session's events in low milliseconds under a flood.
- `worktree-agent-sockrestart`: on a planned restart the listening sockets are handed to the new daemon (fd inheritance), after a crash each open session's socket is re-bound at the same path with the same token, and the TUI reconnects and resumes from its last event; live check with restart and kill -9.
- `worktree-agent-envalias`: one alias table: CLAUDE_CODE_X -> SXH_X, CLAUDE_X -> SXH_X, ANTHROPIC_X -> SXH_ANTHROPIC_X; SXH_ wins when both are set; variables sxh sets for commands and hooks set under both names; a test fails if a Claude-named variable has no twin. Plus per-project network settings: each session's model, MCP and OAuth requests use its project's settings `env` (proxy, CA, headers, retries) without changing the daemon's process env.

## 2026-12-05 16:40 (networking alignment finished and merged)

**Owner:** finish where you left off (networking completely aligned with Claude Code).

Both agents were stopped by the rate limit at 05:15; relaunched on Fable, both finished, both merged into main (0711a03, 4222806) and pushed; gofmt, vet, build and `go test ./...` pass.
- Outbound: every model, MCP HTTP/SSE and OAuth call goes through one transport that reads Claude Code's variables (HTTPS_PROXY/NO_PROXY with its matcher, NODE_EXTRA_CA_CERTS, CLAUDE_CODE_CLIENT_* mTLS, API_TIMEOUT_MS, CLAUDE_CODE_MAX_RETRIES, ANTHROPIC_CUSTOM_HEADERS, ANTHROPIC_BASE_URL/API_KEY) and the `env` of `~/.claude/settings.json`; retry schedule, Retry-After, x-should-retry and request ids as Claude Code. Live: proxied, NO_PROXY direct, proxy auth, settings-file proxy, SOCKS refused, timeout/retries all as expected. Table: `docs/cc-parity/networking.md`.
- Local sockets: each open session gets its own socket beside the control socket, token-checked, with Claude Code's /tmp fallback, sibling names, reaping, registry and key files; removed on close. The other session's event p99 under a flood fell from 5-67 ms to under 0.5 ms (109 to 2.6 ms under heavy load). Live check with `ss -xlp` passed. Table: `docs/cc-parity/session-sockets.md`.
- Different by design: one daemon instead of a process per session (sockets do not survive a daemon restart; project settings `env` reaches shell commands, not the daemon's own requests); no session socket token exported to child commands (it could approve its own permissions); no control.key; MCP calls move to the background after 120 s instead of waiting ~28 h; Telemetry switches accepted but sxh sends none.
- Still open: per-server MCP `timeout`; two Claude Code opt-out variables (proxy scheme repair, mTLS reload) not read; no proxy auth helper; one shared event dispatcher can still delay events 0.3-5 s under a flood.

## 2026-12-05 (networking fully aligned with Claude Code)

**Owner:** make sure sxh is completely aligned with Claude Code in terms of networking.

Split into two agents working on separate files. Each item goes into a table (Claude Code behaviour, evidence, sxh before and after, status). Anything left different must give the reason.
- **Local sockets and IPC** (`worktree-agent-sessionsock`, scope widened):
  - control socket layout, modes and key files;
  - per-session sockets;
  - per-session messaging socket with the `/tmp` fallback, moved-aside names, liveness probe and token key file;
  - a session registry like `~/.claude/sessions/<pid>.json`;
  - Claude Code's error wording for refused directories;
  - Windows named pipes and Termux, where sxh builds.

  Study in `docs/cc-parity/session-sockets.md`.
- **Outbound network** (`worktree-agent-netout`, new):
  - proxies (`HTTPS_PROXY`, `NO_PROXY`);
  - extra CA certificates and mTLS client certificates;
  - API timeouts, retries and custom headers;
  - telemetry and non-essential-traffic switches;
  - web tools, MCP HTTP and OAuth, the sandbox network proxy.

  Claude Code's variable names are also accepted. Audit in `docs/cc-parity/networking.md`, with tests and a live check through a proxy.

## 2026-12-05 (one socket per session)

**Owner:** Claude Code sessions have one `.sock` per session while sxh uses one socket for everything, which can cause severe lag; Claude Code falls back to `/tmp` when it cannot use the user runtime directory. Verify Claude Code and align sxh.

Verified on this machine (Claude Code 2.1.336, binary code and `ss -xlp`):
- Claude Code also has one per-user daemon with a shared `/tmp/cc-daemon-<uid>/<hash>/control.sock`, but each session has its own sockets: `pty/<job>.sock` (its terminal stream), `rv/<job>.sock` (the session process) and the messaging socket `cc-socks/<pid>.sock`, listed in `~/.claude/sessions/<pid>.json` with a `<pid>.<hash>.key` token file. A session's traffic goes through its own socket, not the daemon's.
- Messaging socket path: `$XDG_RUNTIME_DIR/cc-socks/<pid>.sock`. If that is too long (over 103 bytes) or the directory fails its owner and mode checks (here `/run/user/0`, root's, inherited through `su`), it falls back to `/tmp/cc-socks-<uid>/<pid>.sock`. If a live session holds the path, it binds `<pid>-<8hex>.sock` instead.
- sxh already has the same fallback (`/tmp/sxh-1002/<id>` is in use here). The lag is real in principle: the TUI carries the attached session, its subagents and the hub's feed on one connection with one ordered queue, so a session that floods events delays the others.
- Work given to a Fable agent (`worktree-agent-sessionsock`). The daemon socket stays the control socket, and each open session gets its own socket in the runtime directory (removed when the session closes, stale files cleaned up, moved-aside name as Claude Code does). The TUI carries the attached session on that socket and falls back with older daemons. A benchmark measures the lag before and after, plus a study in docs/cc-parity/session-sockets.md and a live check.

## 2026-12-05 (MCP docs)

**Owner:** update the docs on how to add MCP servers to sxh configurations.

- `docs/extensions.md`, MCP servers: new **Adding a server** guide. A table of the four scopes (local `~/.config/sxh/mcp-local.json`, project `.mcp.json`, user `mcp.servers` in the daemon config, plugin) with file, key, approval and when a change is picked up (3 s for the two files; daemon restart, `sxh daemon stop`, for the daemon config). Precedence local > project > user > plugin, an example per scope, the server fields with validation rules, how to check a server (`/mcp`, approval, sign-in, tool names, permission rules), what happens on edits (connection replaced, project server asked again), `/reload-plugins` and `/mcp reconnect|enable|disable`, and the differences from Claude Code (no `claude mcp add`, no `~/.claude.json`, `settings.json` MCP keys not read).
- `docs/configuration.md`: new `mcp` section listing every key with its default, linking to the guide.

## 2026-12-05 (respawned agents done)

All four open items are closed and merged into `main`: cascade delete of a parent's subagent sessions (refused with nothing deleted if a subagent will not stop or is attached); the TestLiveQueuedSubagentNoticeIsHidden flake, a real TUI bug where a late update of an earlier model step wiped the next step's streamed text (200/200 after the fix); Ctrl+B on a running `!` command and the `!` timeout both move it to the background, as Claude Code 2.1.336; long `!` output saved to a file with Claude Code's `<persisted-output>` preview; sxh's own timeout note removed. Remaining small differences: sxh's tool names in report texts, sxh's own completion notice instead of Claude Code's XML, older previews not collapsed. TestMCPTaskStop is flaky under heavy load.

## 2026-12-05 (respawn after the usage limit)

**Owner:** study the two session logs and respawn the agents needed to finish the work.

- The three agents sent the four open items at 01:00 stopped on the usage limit before committing anything. Each item now has a fresh Fable agent in the same worktree and branch, continuing the uncommitted work it left:
  - Cascade delete of a parent's subagent sessions: `worktree-agent-hubparity` (picks up the session_delete.go draft).
  - Flaky TestLiveQueuedSubagentNoticeIsHidden: `worktree-agent-ab58962638a149110` (picks up the streamed-text fix keyed by model-call item id; removes the debug log; 100 runs).
  - `!` with Ctrl+B, long `!` output saved to a file, timeout note: `worktree-agent-midturn` (no earlier changes).
- I merge each branch after the full checks and push `main`.

## 2026-12-05 01:00

**Owner:** close the four open items (cascade delete of a parent's subagent sessions; flaky TestLiveQueuedSubagentNoticeIsHidden; `!` with Ctrl+B; long `!` output saved to a file).

- Cascade delete: back to the agents hub agent (daemon session.delete removes the subagent tree, as Claude Code removes the whole agent; hub drops the child rows; live script check).
- Flaky test: back to the background-tasks agent, which already traced it to TUI streaming (streamed text possibly cleared by a late event); it confirms the cause, fixes the product if it is a real bug, and proves it with 100 runs.
- `!` Ctrl+B and long output: back to the mid-turn agent, matching Claude Code 2.1.336 exactly and reusing the background-tasks machinery; it also closes the timeout-note difference if Claude Code differs.
- Each agent merges main 320d7da first and stays out of the others' files; I merge each branch after the full checks.

## 2026-12-05 00:45 (decisions 3 and 4 done)

Follow-up to the owner's decisions: `!` now follows Claude Code 2.1.336 (after the command the model answers its output; Esc stops a running `!` command and puts it back; the model sees the output as Claude Code shows it), and the sxh-only commands are pinned by a test to run at once mid-turn. Merged into `main`; every agent's work is now merged. Left: Ctrl+B does not move a user `!` command to the background, and long `!` output is not saved to a file as Claude Code does.

## 2026-12-04 23:30 (decisions 1 and 2 done)

Follow-up to the owner's decisions: the agents hub now uses Claude Code's words (`Needs input`, `Working`, `Completed`; failed sessions under `Completed`, as Claude Code places them), and a second Ctrl+X deletes the session permanently. Merged into `main`. One gap: deleting a parent session leaves its subagent sessions, because sxh-daemon does not delete in cascade.

## 2026-12-04 18:30 (decisions)

**Owner decisions:** (1) hub uses Claude Code's wording (Needs input, Working, Completed); (2) hub Ctrl+X deletes the session; (3) commands run at once even during a turn, including `/steer`, `/msg`, `/approvals`; confirmed in a follow-up question: this means sxh-only commands, while Claude Code's own commands keep queueing as in Claude Code; (4) `!` follows Claude Code identically; (5) hide the model name in the footer.

- (5) Done on `main`: the footer no longer shows the model name; its right side shows only `ctx N%` when usage data is known. Plan A2 and CFG-09 updated; 72 goldens changed only by dropping the model name.
- (1) and (2) went back to the agents hub agent (Opus 5.5, `worktree-agent-hubparity`): Claude Code's group, count and title words; the second Ctrl+X hard-deletes.
- (3) and (4) went back to the mid-turn agent (Opus 5.5, `worktree-agent-midturn`). (3) needs no behaviour change: sxh-only commands already run at once mid-turn, so it adds a test that pins this and records the decision. (4): after every `!` command, queued or typed while idle, a model turn follows in which the model replies to the output, as Claude Code does; it also checks every other `!` detail against Claude Code.
- The background-tasks agent keeps working on its items; the three agents stay out of each other's files.

## 2026-12-04 18:10

**Owner:** verify, in both sxh and Claude Code, that `!` input typed during a turn now waits for the turn to end.

- Verified live in tmux (Claude Code 2.1.336 and sxh at main 9a89a43, same 120×40 size). Both queue it: the transcript shows `! echo …` with `⎿  Queued · ctrl+x ctrl+s to send now` and the composer reads `Press up to edit queued messages`. Both run it right after the turn ends (sxh: typed 18:06:52, ran 18:07:15 when its 25 s command finished; Claude Code: typed 18:07:13, ran 18:07:46 when its story finished).
- One difference found: after a `!` command, queued or typed while idle, Claude Code starts a model turn and the model replies to the output; sxh runs the command and stays idle. sxh's COMP-19 requires the follow-up turn, and traceability already lists it as pending (the daemon keeps the output for the next model call; the TUI never starts that call).
- Claude Code also refused `sleep 25` in the foreground (its built-in long-sleep block; no hooks are configured), so its turn was kept busy with a long story instead.

## 2026-12-04 18:30

**Owner:** there was another background-tasks agent; resume it.

- That agent (branch `worktree-agent-ab58962638a149110`, fef37da) had finished and was merged earlier today. Relaunched on Fable in the same worktree to finish what it left open: the flaky `internal/server` TestShellCwdPersistsInsideRootsAndSurvivesRestart (traced to its BG-29 change: an exit notice is taken into the next scripted turn), `sxh daemon stop` not stopping a daemon started with `-socket`/`-config`, a Ctrl+B-moved shell whose result and exit notice can both reach the model, and a check that send-now's interrupted marking from the mid-turn branch is in.
- It investigates first and changes code only after the mid-turn branch is on `main`.
- Its two leftover test daemons (`/tmp/bgl`, `/tmp/bgl2`, running for over 5 hours) are stopped and their folders deleted.
- The agents hub and mid-turn branches are merged into `main` and pushed.

## 2026-12-04 17:50

**Owner:** with /goal set, sxh does not show `◎ /goal active (2m)` while Claude Code does; verify and fix. Then: "you can see on Claude Code where it is located", and "the entire composer looks different, please investigate the parity".

- Verified live (tmux, both programs at 120×40). sxh did show the indicator, but in the footer, and for the first 4 s after `/goal` a `Goal set: …` toast pushed it out of the footer entirely.
- Claude Code 2.1.336 puts it elsewhere: on the row right above the composer's top rule (its notifications row, blank when empty), right-aligned, after any notice: `ctrl+y to paste deleted text · ◎ /goal active (5m)`. Confirmed in the bundle: the goal component sits in that right-aligned notifications row.
- Fixed to match: the goal and all notices (toasts) now show on that row above the composer, not in the footer; `Press Ctrl-C again to exit` replaces the footer, as in Claude Code; `? for shortcuts` no longer shows beside `(shift+tab to cycle)`; `/goal` and `/goal clear` no longer raise a toast (the transcript rows say it).
- Left as is, listed in `docs/cc-parity/composer-parity.md`: the model on the footer's right (plan decision A2; Claude Code shows none), Claude Code's `◐ medium · /effort` notice at start, its `Try "…"` placeholder, and its top-rule label.

## 2026-12-04 23:50

**Owner:** revive the two subagents (stopped by the 5-hour usage limit at 14:04) so they continue their work.

- Both relaunched on Opus 5.5 in their existing worktrees and branches, with briefs that start from where each stopped.
- Mid-turn queue / send-now agent (`worktree-agent-midturn`, pushed at 7e9f0de): study, code, docs and tests were already committed; it now finishes any gaps, runs the full checks and the live script `scripts/e2e-midturn-queue.sh`, and pushes.
- Agents hub agent (`worktree-agent-hubparity`, pushed at ce0d9ce): Ctrl+R rename, Ctrl+T/S/X, the `?` grid and `scripts/e2e-hub-parity.sh` were done; it now commits its pending requirements edits, writes the missing `docs/cc-parity/agents-hub-parity.md`, finishes the animation and live-update comparison, and aligns sxh with tests.
- I merge each branch into `main` after review once it reports.

## 2026-12-04 13:40

**Owner:** in `claude agents`, Ctrl+R renames the session; sxh lacks it. Launch a parity study of `<bin> agents`: functionality, UI/UX, animations.

- sxh's hub already has an in-place rename, but bound to Alt+R, not Ctrl+R.
- Launched a parity agent (Opus 5.5, branch `worktree-agent-hubparity`). It will check `claude agents` 2.1.336 (bundle and live tmux captures) against `sxh agents`: layout and rows, every key and dialog (rename included), animations and timings, and live updates. Study in `docs/cc-parity/agents-hub-parity.md`; it then aligns sxh with tests and a live script.
- It stays out of the files of the mid-turn queue agent, which runs in parallel.

## 2026-12-04 13:10

**Owner:** respawn the background-tasks agent ("a lot of tasks when done don't notify the session"); is "Goal set:" on later queued messages how Claude Code does it, and does Claude Code clear the goal when a turn is cancelled? Align with Claude Code; test /goal parity live; record the e2e script.

- **/goal, checked against Claude Code 2.1.336** (its bundle and a live run side by side in tmux):
  - "Goal set:" is printed once, for the /goal prompt only. sxh printed "Goal set: <message>" for every message queued during the goal's turn, because a message taken mid-turn belongs to the running turn and was drawn with that turn's origin. Fixed: such messages render as your prompt (`❯ use subagents`).
  - Claude Code never clears a goal when a turn is interrupted: after Esc the goal stays `◎ /goal active`, unevaluated, and nothing is sent until your next message. A turn that fails pauses it ("Goal paused · the last turn could not finish · send a message to continue"). sxh cleared it in both cases ("Goal cleared (turn cancelled)"). Fixed to match.
  - Rows now look like Claude Code's: `❯ /goal <condition>` then `⎿  Goal set: <condition>` in full; `❯ /goal clear` then `⎿  Goal cleared: <condition>`. Also fixed: /goal clear after an interrupt with a queued message printed nothing.
  - Live script: `scripts/e2e-goal-parity.sh` (sxh in tmux on the gateway: queued message during a goal turn, Esc, /goal clear; `CC=1` runs Claude Code with the same steps). It passes.
- **Cursor in the footer:** confirmed the difference: in sxh the input-box cursor kept showing after Down moved the focus to `N background tasks` / the agent rows. It is now hidden there and comes back on Up, as in Claude Code (checked live in tmux: cursor shown → hidden → shown).
- **Mid-turn queue parity study launched** (Opus 5.5, branch `worktree-agent-midturn`): queued messages, slash commands typed mid-turn (including /goal), Ctrl+X Ctrl+S and the other chords, Esc with a queue, and notices; study in `docs/cc-parity/midturn-queue.md`, then alignment with tests.
- **Background tasks (BG agent relaunched, merged):** completions are now handed to the running turn at its next tool round, as in Claude Code; several queued at once run as one turn; delivery retries and is held (never dropped) when the session cannot take it, including during shutdown. The "❯ Background command …" queued prompts came from Esc on a notification turn putting the notice text back into the input box; Esc now restores only your own prompt. That also explains the run of "Interrupted" notices: each Esc meant to clear that text interrupted the next notification turn.

## 2026-12-03 20:30

**Follow-up to 18:30** (`✻ Waiting for N background agents to finish` and main going idle): done and on main (bc3223e); sxh-test is rebuilt at `0.1.0-bc3223e`.
- Subagents now run in the background by default, with Claude Code's tool text: "Subagents run in the background by default; you'll be notified when one completes. Pass `run_in_background: false` only when…".
- The main turn ends right after launching them, the main agent goes idle, and the turn line reads `✻ Waiting for N background agents to finish`. When they finish, their results arrive as a notification turn and the line goes away.
- As in Claude Code (`CLAUDE_CODE_DISABLE_BACKGROUND_TASKS`), this can be turned off with `agents.disable_background_tasks` or `SXH_DISABLE_BACKGROUND_TASKS=1`.
- Restart the daemon to pick it up.

## 2026-12-03 18:30

**Asked:** (paste of Claude Code showing `✻ Waiting for 7 background agents to finish` with main idle) "Analyze why the `✻ Waiting for 7 background agents to finish` and the foreground agent goes to IDLE is not implemented in sxh."

**Answer:** The waiting line already exists in sxh (REND-13). It replaces the turn line with `✻ Waiting for N background agents to finish` when the session is idle and background agents run. It never shows because of one default:
- **Claude Code 2.1.335** tells the model "Subagents run in the background by default; you'll be notified when one completes. Pass `run_in_background: false` only when your very next action depends on the result…". The main turn ends right after launching agents, and main goes idle. The turn line, rendered from the turn's `pendingBackgroundAgentCount`, becomes "Waiting for **N** background agents to finish". Results arrive later as notifications that start a new turn.
- **sxh's task tool** defaults `run_in_background` to false, so the parent turn stays running until the children finish and never goes idle.

The fix (background by default, with Claude Code's tool text, and an end-to-end check of idle, the waiting line, notifications and the line reverting) is a priority for the daemon agent (PART-D).

Also reported: PART-C is merged to main (fbe6384). Cross-session messaging is finished (any live session can list and message any other), and its merge is next.

## 2026-12-03 18:05

**Asked:** "CTRL+x CTRL+s doesn't send the queued message immediately. Please achieve parity with claude code."

**Answer:** Claude Code's Ctrl+X Ctrl+S sends at once without cancelling the turn. From the 2.1.335 code (`uGt`, the low-latency `sendQueuedNow`, `moveHolders`):
- It marks the queued prompt for immediate delivery and moves running tool calls (shell commands, subagents) to the background without stopping them.
- The turn reaches its next tool boundary at once, and the model gets the message within the same turn.
- Only if that is impossible does it fall back to interrupting the turn and running the queue next.

sxh's Ctrl+X Ctrl+S waits for the next tool boundary, so it waits behind a long command. The mid-turn delivery agent is implementing Claude Code's version. Its test: send-now delivers within about a second while a long shell command keeps running in the background.

## 2026-12-03 17:35

**Asked:** "Notifications in Agent Hub, e.g. 'cannot archive the session you are attached to', do not disappear. Is claude code the same?"

**Answer:** No. In Claude Code 2.1.335, one notification shows at a time and the rest wait in a queue. Each disappears after its own timeout, 8 s by default (`HRo=8000`), and then the next one shows. Urgent ones replace the current one, notifications with the same key merge, and only pinned ones stay. sxh's hub writes such messages into a hint line that never expires. That is a bug, and the hub-notification agent is fixing it to Claude Code's 8 s queue. It is also checking whether the main view's toasts (currently 3–6 s) should follow the same rules.

## 2026-12-03 17:25

**Asked:** (paste of an agt session that found nobody in `list_agents`) "Has sxh implemented session to session comms?"

**Answer:** Partly, and not the way Claude Code does it.
- **Model, within a tree:** a model can message its parent, children and siblings (`send_message`, `list_agents`).
- **Model, other sessions:** it reaches an unrelated session only if that session is allow-listed in the sender's `message_peers` key. No `/` command sets that yet.
- **User, from the TUI:** you can message any live session with `/msg`, and the hub and `@` completion see all live sessions.

The agt session had no tree and no allow-list, so it saw nobody.

Claude Code's `ListAgents` also lists every other local session, and `SendMessage` delivers to them at their next tool round as `<cross-session-message from="…">`; the receiver replies to that `from`. Claude Code can hold such messages for approval, but sxh won't (owner decision D13: no gating). The messaging agent is changing sxh to match: `list_agents` will show every live session on the daemon, `send_message` will reach them by name or handle, and replies will route back. It will be tested with two unrelated sessions over the real socket.

## 2026-12-03 17:10

**Asked:** "It seems like the notifications of the Agent Hub in sxh do not disappear. Can you fix it if claude code notifications disappear?"

**Answer:** An agent is checking how Claude Code 2.1.335 retires hub and agents-view notifications. That covers toasts, the `← N done` / `N need input` badges, finished-row flashes and "Agent finished" notices: their timeouts, and whether time, a keypress or viewing the session dismisses them. It records the findings in `docs/cc-parity/research/agents-panel-live.md` and fixes sxh to expire them the same way.

Status given with it:
- Merging: PART-D (subagent background/foreground, `/goal paused`, schedule tools, usage stats), `/btw` scrolling, PART-R (rendering, terminal, plugin themes), and a boundary fix (`sxh plugin validate` now runs inside `sxh-daemon`). Next: tool groups ("Ran N shell commands", Claude Code's wording).
- Decisions asked of the owner:
  1. Tool-group exceptions (backgrounded shells, failed MCP calls and calls awaiting approval keep their own rows or stay in the group): OK, or match Claude Code exactly?
  2. `/terminal-setup` explains without writing other programs' config: OK?
  3. REND-20 (side diff panel) and REND-21 (PR badge, which needs a git-hosting lookup): schedule or drop?

## 2026-12-03 15:30

**Asked:** "The /btw answer is not scrollable, what does claude code do in this case?"

**Answer:** From Claude Code 2.1.335's `/btw` panel code:
- **Layout:** the answer sits in a scroll box whose height is capped at the space left above the composer.
- **Footer:** when the answer is taller than the box, the footer reads `↑/↓ to scroll · c to copy · f to fork · Esc to close`.
- **Scrolling:** `↑`/`↓` (Ctrl+P/Ctrl+N) scroll 3 lines; PgUp/PgDn scroll a page; Home/End jump to the top or bottom; the mouse wheel scrolls in fullscreen.
- **Closing:** Esc, Enter, Space, Ctrl+C or Ctrl+D.
- **Earlier questions:** the panel keeps the last 5 `/btw` exchanges, listed dimmed above the current one with `(+N earlier /btw)` when there are more. `⇧←/→` (also `[`/`]`, Tab) browses them and `x` clears them. The footer then adds `⇧←/→ to browse` and `x to clear history`.
- **Status lines:** `Answering…` while waiting (with a retry countdown), `Copied to clipboard` after `c`, and `Forking…` after `f`.

sxh truncated the answer at `… +8 lines`. An agent is recording the study (`docs/cc-parity/research/btw.md`) and implementing the panel this way.

## 2026-12-03 15:20

**Asked:** (status) Is the queued-message fix in sxh-test?

**Answer:** Yes. Main eb410af has the final mid-turn delivery, profiles (CFG-1 phase B: `sxh profile …`, `/profile`, `--profile`, `--settings`, `--setting-sources`) and the rename cleanup. sxh-test is rebuilt as `0.1.0-eb410af`; restart the daemon to use it.

## 2026-12-03 15:05

**Asked:** "Fix the queued messages not delivered to agent at turn boundary … Follow how claude code does it please." / "Can you update the cc parity repo with your new learnings?" / "Have the rename been successful?"

**Answer:**
- **Queued messages:** fixed in the Claude Code way (study in `docs/cc-parity/research/composer-keys.md` §9, read from the 2.1.335 binary).
  - At every tool boundary of a running turn, the daemon takes the typed prompts waiting in the queue. The model receives each one, inside a `<system-reminder>`, as "The user sent a new message while you were working: … Address the message above as you continue this turn." (Claude Code's text with the product name).
  - The `Queued` row disappears and the prompt appears in the transcript where it was taken.
  - Slash commands, `!` commands and daemon notices (monitors, messages, subagent results) still wait for the end of the turn, as in Claude Code. After Esc nothing more is delivered mid-turn; the queued prompts run next.
  - In sxh-test since `0.1.0-preview-46dcc4a` (restart the daemon).
- **Parity repo:** `jymchng/claude-code-parity-research` updated (e1bd15a). It now has mid-turn delivery, tool groups ("Ran N shell commands"), the exact CLAUDE.md order, runtime dirs, and refreshed requirements and traceability, plus a changelog in the README.
- **Rename:** complete. Only `cmd/sxh` and `cmd/sxh-daemon` exist, and the last two user-visible `sxhd` strings (hub archive messages) are fixed. The remaining mentions are rename notes. sxh-test keeps `bin/sxh-tui` and `bin/sxhd` shims.

## 2026-12-03 14:20

**Asked:** (paste) `bin/sxh daemon stop -config config.json` → `pid file: open /root/.local/share/sxh/sxh.pid: no such file or directory`.

**Answer:** There were two bugs:
- `-config` after `stop` was ignored, so stop looked in the default data dir.
- A daemon without a pid file (auto-started by the TUI) could not be stopped at all.

Both are fixed. `sxh daemon stop|status` take `-config`/`-socket` after the subcommand, and stop falls back to asking the daemon on its socket (`runtime.shutdown`), then waits until it stops answering. sxh-test is rebuilt (`0.1.0-preview-69801f8`). The old running daemon may need `kill 1124684` once; after that, `./sxh daemon stop` works. The build also has MEM-01: Claude Code's exact instruction-file order (AGENTS.md after CLAUDE.md, and the walk continues above the git root).

## 2026-12-03 13:55

**Asked:** How do I stop the daemon?

**Answer:** Run `/root/golang_projects/sxh-test/sxh daemon stop`. The running daemon was the old `sxhd` (pid 1124684), probably auto-started by the TUI, so the stop command may report no pid file. In that case run `kill 1124684` or `pkill -f sxh-test/bin/sxhd`. Then run `/root/golang_projects/sxh-test/tui` from the project: it starts the new `sxh-daemon`, and sessions in `state/sxh.db` are kept.

## 2026-12-03 13:50

**Asked:** "The background tasks management is still not completed in sxh."

**Answer:** Right. Of 23 background-task rows, 17 are done, five are partial and one is n.a. These are unfinished:
- BG-06: a foreground subagent can't be sent to the background with Ctrl+B (shell commands can).
- BG-08: no reaping of idle processes.
- BG-15: parts of the Monitor permission prompt.
- BG-19: no WebSocket monitors.
- BG-20: no plugin-declared monitors.
- BG-21: the prompt-submitted hook doesn't fire for monitor events.
- BG-22: no model tools for recurring schedules (CronCreate/Delete/List).
- BG-26: no paused `/goal` state (PART-D has this one).

A dedicated agent (stream BG) now has all of these except BG-26. It also audits the background-tasks dialog and footer against Claude Code and adds rows for anything the table doesn't list.

## 2026-12-03 13:45

**Asked:** Is resumption of agents available in sxh?

**Answer:** Yes, in all the ways Claude Code has it.

- **An agent messages a finished child.** The `send_message` tool resumes a completed, failed or interrupted child with its history and tools. The call shows `⎿ Resumed @<handle>`, and the child's answer arrives as a notification.
- **The user types in a child's view.** The input is user input to the child and resumes it if it had finished. A reply from the hub's peek does the same.
- **After a daemon restart.** A child whose work was cut off shows `interrupted` with a resume action. It is never silently marked done.
- **Whole sessions.** `sxh --resume [id]` (no id opens a picker), `sxh -c`/`--continue` (latest session in the workspace), and `/resume` in the TUI.

Limits:
- A child the user stopped refuses messages from agents until the user sends it something (as in Claude Code).
- `/msg` queues for an idle child without waking it, unless a wake is requested. The agent's `send_message` tool does wake it.

## 2026-12-03 13:40

**Asked:** Does the new build fix the iteration-limit issue?

**Answer:** Yes. The build has no default limit for the tool loop or for `/goal` continuations. Both can be configured (`max_turn_iterations`, `SXH_MAX_TURN_ITERATIONS`, `goals.max_iterations`), and 0 means no limit. The sxh-test config sets neither. The running daemon must be restarted (`/root/golang_projects/sxh-test/sxh daemon stop`) because the old one still has the 25 limit.

## 2026-12-03 13:30

**Asked:** How long until the new fixes are in? Can you compile sxh now, and also compile sxh-test?

**Answer:** Built at once into `/root/golang_projects/sxh-test/bin/` (`sxh`, `sxh-daemon`, version `0.1.0-preview-8c651e0`): main plus the TUI-5 merge (child view without the "esc to return" line, the agent panel, the hub rows, agent handles such as `@inspect-long-file`). Restart with `/root/golang_projects/sxh-test/sxh daemon stop`, then run `/root/golang_projects/sxh-test/tui` from the project. Not in that build yet:
- queued messages at tool boundaries (the QUEUE-MT agent is studying Claude Code and implementing it);
- collapsed tool groups ("Ran 6 shell commands"), which a new agent is researching (`docs/cc-parity/research/tool-groups.md`) and implementing.

All agents that died on API errors were resumed.

## 2026-12-03 13:20

**Asked:** What is "merge the child-view fix and the hub rows" about?

**Answer:** Two finished pieces of work from the hub agent, waiting to be merged into `main`.

- **Child-view fix.** It answers the owner's report that the subagent view's "› Viewing … · esc to return" line is wrong.
  - The line is removed.
  - Opening a subagent shows its transcript, its description on the line above the composer, the placeholder `Message @<type>…`, and the agent list.
  - Esc stops a running subagent and never leaves the view. The way back is ↓, then `◯ main`, then Enter, as in Claude Code.
  - The footer shows `← N agents · ↓ to manage`.
- **Hub rows.** These are partly-done requirements for sxh's agent hub (`sxh agents` / `/hub`). 9 of 13 are now done.
  - The other 4 wait on daemon features: a stall signal, error codes on failed turns, `session.terminate`, and HUB-18.
- **When.** Both are merged after the current full test run; then `main` is pushed and `sxh-test` rebuilt.

## 2026-12-03 12:50

**Decided by the owner:**
1. Memory stays file-based (plan D12).
2. Instruction files load in Claude Code's exact order.
3. `/remember` saves at once and shows similar notes after saving.
4. The `inbound_message` item name stays.

**Answer:**
- **Memory store:** MEM-08..11 become n.a. (owner decision; D12 files kept).
- **MEM-01:** the memory and messaging stream is establishing Claude Code 2.1.335's exact instruction-file order from the binary, documenting it in `claude-code-memory.md` and implementing it with an exact-order test.
- **Decisions 1, 3 and 4** are being recorded in `docs/tui/plan.md` and in traceability.
- **Open items routed to their owners:**
  - MSG-18 (hub peek lines) to the hub stream;
  - MEM-13 (`Recalled N memories`) to the rendering stream;
  - MSG-21 and MEM-17 (the `sxh message`, `sxh peers` and memory CLI) to the commands stream.

## 2026-12-03 12:40

**Asked:** Has agent to agent communication been implemented?

**Answer:** Yes. The core is in `main`, and most of the rest was just finished.

- **In `main`:**
  - The model tools `send_message` and `list_agents` let any session message any other session on the daemon (parent, child, sibling, peer). They need no permission prompt.
  - Messages are stored durably in the recipient's log.
  - Delivery happens at the recipient's next tool-round boundary, in order and exactly once. An idle recipient is woken with a new turn.
  - A finished child sends its parent a `<task_notification>`.
  - A message is never the user's consent. Framing tags are escaped, and size and queue caps apply.
  - The TUI shows `› Message from …` and `⎿ Queued for …` / `⎿ Resumed …` lines.
- **Finished by the memory and messaging stream, merging now:** 12 more MSG rows done.
  - handles and `children`/`@reply` addressing;
  - `in_reply_to`;
  - `notify_when_idle`;
  - burst, duplicate and loop guards;
  - expiry and cancelling a queued message;
  - the refused-messages banner;
  - the waiting-messages list above the composer.
- **Still missing:**
  - MSG-03: a parent blocked on a foreground task reads messages only when the task returns.
  - MSG-13: `@` handle completion in the composer.
  - MSG-18: "queued N · from …" lines in the hub peek.
  - MSG-21: the `sxh message` and `sxh peers` CLI.
  - MSG-22: teams (planned).
  - MSG-23: message hooks (planned).
- **Different from Claude Code by design:** Claude Code links separate processes through per-session sockets. sxh sessions share one daemon, so no sockets are needed. Cross-machine relay and inbound gating are n.a. by owner decision.

## 2026-12-03 12:10

**Asked:**
- a goal indicator;
- fix `agent: iteration limit 25 reached`, then keep the limits configurable (0 = no limit, maximum u64::MAX);
- the subagent view's "esc to return" is wrong;
- a darker user-message band;
- queued messages are never sent at a tool boundary.

**Answer:**
- **Goal indicator.** It comes from the Claude Code 2.1.335 binary.
  - While a goal is active, the footer shows `◎ /goal active (<elapsed>)` in the permission colour, after the permission mode and separated by ` · `. The elapsed time uses its largest unit only (`45s`, `3m`, `1h`).
  - The colour "breathes" toward black: 20 frames over 4 s, at most 18 %. With reduced or no motion it is quieter or static.
  - A paused goal shows `◎ /goal paused`. sxh's daemon has no paused-goal state yet.
  - sxh's version is built and tested and is being merged (BG-26).
- **Iteration limits.** `workers.max_turn_iterations` (`SXH_MAX_TURN_ITERATIONS`) and `goals.max_iterations` are now unsigned 64-bit values.
  - The default is 0, meaning no limit, as in Claude Code's interactive mode.
  - Any value up to 18446744073709551615 sets a cap. The old 100 maximum for goals is gone, and a goal may still set its own cap.
  - Goals set before the change keep their stored cap.
  - Merged into `main`; the full checks are running.
- **Subagent view.** Claude Code has no "› Viewing … · esc to return" line.
  - In an agent view it shows the agent's transcript, the agent's description on the rule above the composer, the placeholder `Message @<type>…`, and the agent panel.
  - Esc stops a running agent; it never returns to main. You return through the panel: ↓, select `◯ main`, Enter.
  - The hub stream is removing the line and the Esc-to-return adaptation.
- **User band.** It is a full-width background. It is now darker: 252 on 235 on dark themes (it was 236; Claude Code uses about 237).
- **Queued messages.** Claude Code delivers queued prompts mid-turn: after each batch of tool results, before the next model call, it attaches them to the request as "The user sent a new message while you were working: …". sxh holds them until the turn ends.
  - The QUEUE-MT stream (Opus) is confirming the exact rules in the binary, updating `composer-keys.md` and the requirement rows, and implementing it in the daemon so every client sees it.
- **Fable is out of quota until Dec 9, 9 pm (Berlin).** Every implementation agent now runs on Opus 5.5:
  - profiles CLI and TUI;
  - commands, composer and keys;
  - extensions;
  - queued delivery;
  - memory and messaging;
  - daemon side;
  - rendering;
  - hub.

## 2026-12-03 10:50

**Asked:** do you support OpenAI Chat Completions?

**Answer:** Yes. The `openai` provider type is a Chat Completions client.
- **Request:** sxh calls `POST {base_url}/chat/completions` with `stream: true` and `stream_options.include_usage`.
- **Tools:** sent as `tools` with `type: function`. Streamed `tool_calls` deltas are reassembled.
- **Reasoning:** `/effort` maps to `reasoning_effort`, adjustable per provider with `effort_map`. Reasoning text streamed as `reasoning_content` or `reasoning` is read.
- **Usage:** read from the final chunk, including cached-token counts (`prompt_tokens_details.cached_tokens` and DeepSeek's `prompt_cache_hit_tokens`).
- **Other options:** `discover_models` lists models from `GET {base_url}/models`. Custom headers work as in the previous answer.
- **Not supported:** OpenAI's newer Responses API (`/responses`) and image inputs.

## 2026-12-03 10:40

**Asked:** add the provider custom-header option; does sxh support OpenAI
Chat Completions; update the sxh-test config and give the command to run
it in `/root/typescript_projects/larpable`; record answers in ANSWERS.md.

**Answer:**
- **Custom headers are in `main`.** Per provider:
  - `headers` holds literal values that aren't secret.
  - `header_env` maps a header name to the environment variable holding its value, so keys stay out of the file.
  - `custom_headers_env` names a variable of `Name: Value` lines, in Claude Code's `ANTHROPIC_CUSTOM_HEADERS` format.
  - `SXH_PROVIDER_CUSTOM_HEADERS` does the same for the default provider.
- **How they apply.**
  - A configured `Authorization` header (for anthropic, also `x-api-key`) replaces the key header and is sent once. `api_key_env` is then optional.
  - The headers are also sent when sxh lists a provider's models.
  - Values never appear in error messages, the log, the database or protocol responses.
  - Details are in `docs/configuration.md`, "Custom request headers".
- **Chat Completions:** yes. The `openai` provider type uses `POST {base_url}/chat/completions` with streaming.
- **sxh-test** is rebuilt. Its `config.json` has a new default provider `commandcode`; `local` (gpt-6-luna) stays available through `/model`:
  ```json
  "commandcode": {"type": "openai", "model": "deepseek/deepseek-v4.1-flash",
    "base_url": "https://api.commandcode.ai/provider/v1",
    "header_env": {"Authorization": "CMD_API_KEY"}, "timeout": "120s"}
  ```
  `CMD_API_KEY` already holds `Bearer …`, so sxh sends it as is.
- **Run on larpable:**
  ```sh
  /root/golang_projects/sxh-test/sxh daemon stop
  cd /root/typescript_projects/larpable
  export CMD_API_KEY="Bearer <your key>"
  /root/golang_projects/sxh-test/bin/sxh --config /root/golang_projects/sxh-test/config.json --workspace "$PWD"
  ```
- **Cautions about larpable.**
  - It has uncommitted changes in `docs/evidence/ports/`; commit first or use a branch.
  - It has a `.env.local` that the model can read.
  - No request was sent to Command Code while testing, because that would have used your key.

## 2026-12-03 09:40

**Asked:** completed tasks kept showing under the spinner; how is configuration management going; how to use an OpenAI-compatible provider (Command Code, DeepSeek) in sxh.

**Answer:**
- **Finished todo lists are cleared,** as in Claude Code, in both the daemon and the TUI (`38580d5`). The transcript's Update Todos block keeps the finished list.
- **Configuration:** 5 of 10 CFG rows are done and 5 partly done.
  - Profiles are on `main` (`5404f63`), with env values redacted below approver.
  - Still to come after the binary rename: the `sxh profile` CLI, the `--profile`, `--settings` and `--setting-sources` flags, `/profile`, and the profile shown in `/status`.
- **Provider setup:** answered above. The custom-header option it needed is now in `main`.
