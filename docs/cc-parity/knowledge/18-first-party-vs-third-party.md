# First-party vs third-party

Part of the [Claude Code knowledge base](../KNOWLEDGE.md). Facts are about Claude Code 2.1.337 unless a line names another version. Each fact gives the bundle symbol or string (minified names belong to the version they were read from), the study it comes from, and sxh's status. The facts are grouped by the set of studies they were collected from; the same fact can appear under two groups when two studies record it.

## From prompt-caching.md, compaction-strategy.md, networking.md, session-sockets.md, research/effort.md, research/usage.md, differences-from-cc.md and the prompt captures

### first-party vs third-party differences

- Only first party gets the scope and diagnosis betas, the `diagnostics` field, the global-scope static block and `thinking-binding-controls-2026-08-01`.<br>bundle: `Que`<br>source: [captures/prompt-caching/first-party.txt](../captures/prompt-caching/first-party.txt)<br>sxh: partly matching
- Context-hint microcompaction is first-party betas only. `firstPartyCapabilityBetas` gates the context-management beta, though a gateway still received it in the captures.<br>source: [compaction-strategy.md#6](../compaction-strategy.md)<br>sxh: ?
- `/usage` content depends on billing: API key, cloud or custom base URL shows the Session block only; a Claude apps gateway adds Spend limit; a subscription shows plan bars, credits and attribution, with the session block last (first for `/cost`).<br>bundle: `cs`, `openedForCost`<br>source: [research/usage.md#2.1](../research/usage.md)<br>sxh: not applicable for plan parts
- Welcome billing label: `API Usage Billing`, `Claude Pro/Max/Team/Enterprise`, or the cloud provider name.<br>source: [research/usage.md#2.4](../research/usage.md)<br>sxh: adapted
- `max` effort cannot be set on a remote session.<br>source: [research/effort.md#1](../research/effort.md)<br>sxh: not applicable

## From the tool studies (tool-audit, tool-scope, edit-grep, read-glob-notebook, web-tools, tool-groups, goal-deferral, skill-invocation, local-command-records, mcp-advanced)

### first-party vs third-party differences

- WebSearch is hidden on third-party gateways; channels are blocked on third-party providers; tool search is off for custom base URLs unless forced; the quote-cap experiment is first-party Haiku 4.5 only<br>source: [web-tools.md#2](../web-tools.md); [research/mcp-advanced.md#2,#4](../research/mcp-advanced.md)<br>sxh: deviations noted
- An unrecognised model name (gpt-6-luna via gateway) shows `⚠ Model "gpt-6-luna" isn't recognized · context assumed to be 1m tokens · update Claude Code, or see the docs`<br>source: [captures/skill-invocation/02-menu-tab.txt](../captures/skill-invocation/02-menu-tab.txt)<br>sxh: ?

## From the subagent, background, wake-up, mid-turn queue, agent panel, agents hub and messaging studies

### first-party vs third-party differences

- Through a gateway: auto mode cannot run (no classifier), `/compact` fails, text arrives in blocks, Remote Control is unavailable with a custom ANTHROPIC_BASE_URL<br>source: [agent-hub-research.md#11.2,#4](../agent-hub-research.md)<br>sxh: -

## From docs/tui/plan.md and docs/tui/research/ (requirements, backend audit, TUI design, test plan)

### first-party vs third-party differences

- Global cache scope and betas only on first-party base URL<br>bundle: `Que`<br>source: [tui/research/requirements.md#CACHE-11, R#CACHE-21](../../tui/research/requirements.md)<br>sxh: req
- Auto mode depends on a server-side check that degrades on gateways<br>source: [tui/research/requirements.md#PERM-10, R#STANCE-12](../../tui/research/requirements.md)<br>sxh: n.a.
- WebSearch needs the Anthropic server tool; WebFetch preflight hits Anthropic domain_info<br>source: [tui/research/requirements.md#TOOL-16, R#TOOL-63](../../tui/research/requirements.md)<br>sxh: adapted
- Plan-limit bars (5-hour, weekly, Sonnet-only), `/usage-credits`, rate-limit warnings `You've used N% of your 5-hour limit` are subscription features<br>source: [tui/research/requirements.md#SESS-14, R#SESS-15](../../tui/research/requirements.md)<br>sxh: n.a.
- `exceeds_200k_tokens` status line field is an Anthropic pricing threshold<br>source: [tui/research/requirements.md#CFG-08](../../tui/research/requirements.md)<br>sxh: n.a.

## From CHANGELOG.md, PROGRESS.md, ANSWERS.md and the code comments that cite the bundle

### first-party vs third-party differences

- Global cache scope, the scope and diagnosis betas, and the identity / static / session split apply only on first-party URLs. Third-party URLs keep breakpoints, TTL and switches. Mid-conversation system messages depend on the model name, not the URL<br>source: [ANSWERS.md#2026-12-07 20:30](../../../ANSWERS.md)<br>sxh: matching
- Fast mode: on Anthropic, `"speed": "fast"` with beta fast-mode-2026-02-01 for Opus 4.8, the Opus 5 family, Fable 5.2 and Mythos 5.2. Other models switch to "opus". Icon ↯. "(this session only)" under fastModePerSessionOptIn<br>bundle: `d8, Jrt; uzo, czo, A6s, pvt; t2e`<br>source: [internal/providers/fastmode.go:L5-15](../../../internal/providers/fastmode.go); [internal/usage/fastmode.go:L16-23](../../../internal/usage/fastmode.go); [internal/tui/app/cmd_fast.go:L17-22](../../../internal/tui/app/cmd_fast.go)<br>sxh: matching; extension: OpenAI-compatible uses the priority service_tier
- The classifier verdict cannot be identical: CC's model is Anthropic's<br>source: [ANSWERS.md#2026-12-07 11:00](../../../ANSWERS.md)<br>sxh: differs (uses the configured model)

## From the documentation digests in handoff/ (Claude Code docs, 2.1.333)

### first-party vs third-party

- [docs] Needs a claude.ai subscription or login (not API key, Bedrock, Vertex/Agent Platform, Foundry or a custom BASE_URL): Remote Control, voice, claude.ai connectors (not with `CLAUDE_CODE_OAUTH_TOKEN` either), synced skills and plugins, the Artifact tool, `--desktop`, `/usage-credits`, setup-token<br>source: [handoff/digest-platform-partial.md#Remote](../handoff/digest-platform-partial.md); [handoff/digest-platform-partial.md#Voice](../handoff/digest-platform-partial.md); [handoff/digest-extensions-partial.md#5](../handoff/digest-extensions-partial.md)<br>sxh: ?
- [docs] Not available on third-party providers: `claude import`, `/install-github-app` (hidden), picker price labels, and fast mode except Agent Platform Fable 5.2. Dynamic workflows work on third-party providers<br>source: [handoff/digest-platform-partial.md#CLI](../handoff/digest-platform-partial.md); [handoff/digest-platform-partial.md#Model](../handoff/digest-platform-partial.md); [handoff/digest-platform-partial.md#Env](../handoff/digest-platform-partial.md)<br>sxh: ?
- [docs] For gateways: `CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY=1` (uses `/v1/models`), `CLAUDE_CODE_MAX_CONTEXT_TOKENS`, `modelOverrides`, and the `ANTHROPIC_DEFAULT_*_MODEL` env vars with their `_NAME`, `_DESCRIPTION` and `_SUPPORTED_CAPABILITIES` companions<br>source: [handoff/digest-platform-partial.md#Model](../handoff/digest-platform-partial.md)<br>sxh: ?
- [docs] `ANTHROPIC_DEFAULT_HAIKU_MODEL` is also used for background work, including the goal evaluator. `ANTHROPIC_SMALL_FAST_MODEL` is deprecated<br>source: [handoff/digest-platform-partial.md#Env](../handoff/digest-platform-partial.md)<br>sxh: ?
