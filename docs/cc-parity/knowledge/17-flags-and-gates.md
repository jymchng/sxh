# Feature flags and gates

Part of the [Claude Code knowledge base](../KNOWLEDGE.md). Facts are about Claude Code 2.1.337 unless a line names another version. Each fact gives the bundle symbol or string (minified names belong to the version they were read from), the study it comes from, and sxh's status. The facts are grouped by the set of studies they were collected from; the same fact can appear under two groups when two studies record it.

## From prompt-caching.md, compaction-strategy.md, networking.md, session-sockets.md, research/effort.md, research/usage.md, differences-from-cc.md and the prompt captures

### feature flags and gates (GrowthBook)

- `tengu_hazel_osprey` false (context-hint clearing). `tengu_jiggly_blossom` off, or `unknown` without the flag service (idle clearing). `tengu_amber_rokovoko` (precompute 0.2). `tengu_dapper_fountain` default on (summary retry). `tengu_peppy_gosling` (remote only). `tengu_beta_400_healed` is an event.<br>source: [compaction-strategy.md#2.1,6.1,7,9](../compaction-strategy.md); [prompt-caching.md](../prompt-caching.md)<br>sxh: ?
- Flag defaults apply when the flag service is unreachable: third-party endpoints, gateways, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`.<br>source: [compaction-strategy.md#Method](../compaction-strategy.md)<br>sxh: not applicable
- Server settings `stream_idle_timeout_ms` (capped at 1800000) and `api_timeout_ms` are read through `sm()`.<br>bundle: `na`, `cgi`, `gu=1800000`<br>source: bundle @6296396<br>sxh: ?

## From the tool studies (tool-audit, tool-scope, edit-grep, read-glob-notebook, web-tools, tool-groups, goal-deferral, skill-invocation, local-command-records, mcp-advanced)

### feature flags and gates

- tengu_saffron_wren (goal check-ins), tengu_goal_checkin_injected (event, idle_cap_reached), tengu_rustling_gizmo (background Bash timeout, off), tengu_mcp_auto_background (default on), tengu_web_fetch_quote_cap (experiment), tengu_loop_ended (event), channelsEnabled (org policy), allowedChannelPlugins, blockReadsOutsideWorkingDirectories (setting, off), skipWebFetchPreflight (setting)<br>source: various<br>sxh: see sections

## From configuration.md, source-notes/configuration-2.1.337.md, claude-storage.md, runtime-dirs.md, claude-code-memory.md and the round-2 source notes

### feature flags and gates (GrowthBook)

- Flag caches live in ~/.claude.json: cachedFeatureFlags and cachedGrowthBookFeatures (68 KB each in a fresh install), cachedStatsigGates, cachedDynamicConfigs, cachedExperimentData/Features, with cachedFeatureFlagsAt, cachedFeatureFlagsWithoutPlanAt, cachedGrowthBookFeaturesAt.<br>source: [source-notes/configuration-2.1.337.md#4.1](../source-notes/configuration-2.1.337.md); [claude-storage.md#1.2](../claude-storage.md)<br>sxh: stored, unwired
- Gate tengu_lapis_anchor_user_turn controls totalTokensReminderAfterUserTurn. Siblings in the bundle: tengu_lapis_anchor, tengu_lapis_anchor_budget (totalTokensReminderBudget, default 15000000), tengu_lapis_anchor_from_client_data.<br>bundle: `dDt="tengu_lapis_anchor",rDt="tengu_lapis_anchor_budget",aDt="tengu_lapis_anchor_user_turn",LBs="tengu_lapis_anchor_from_client_data"`<br>source: [source-notes/configuration-2.1.337.md#5 + bundle 2.1.337, checked 2026-12-08 for this knowledge base](../source-notes/configuration-2.1.337.md)<br>sxh: ?
- Gate tengu_onyx_plover controls auto-dream (memory consolidation). The autoDreamEnabled setting overrides it.<br>bundle: `S("tengu_onyx_plover",null)`<br>source: bundle 2.1.337, checked 2026-12-08 for this knowledge base<br>sxh: ?
- Flag fetch is skipped by CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC, DISABLE_GROWTHBOOK and CLAUDE_CODE_DISABLE_FEATURE_FLAGS. Tuning: CLAUDE_CODE_FLAG_FETCH_WAIT_MS, CLAUDE_CODE_FEATURE_FLAGS_REFRESH_INTERVAL_MS, CLAUDE_CODE_GROWTHBOOK_KICK_FROM_INIT/_ON_WARM_CACHE, CLAUDE_CODE_FEATURE_FLAGS_KICK_*, CLAUDE_CODE_GB_BASE_URL, CLAUDE_CODE_GB_DISK_CACHE_WHEN_TELEMETRY_OFF, CLAUDE_CODE_SYSTEM_PROMPT_GB_FEATURE, CLAUDE_CODE_SYSTEM_PROMPT_FEATURE_FLAG, CLAUDE_CODE_PROJECTS_FEATURE_FLAGS.<br>source: [source-notes/configuration-2.1.337.md#11.1,#11.2](../source-notes/configuration-2.1.337.md); [research/claude-code-memory.md#2](../research/claude-code-memory.md)<br>sxh: ?
- (2.1.333) /status said "Features: some aren't available while CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC is set, such as /advisor, /artifact-diagramming, /design, /design-login, /design-sync, /import, /skill-doctor", plus "Managed settings: not fetched".<br>source: [source-notes/round2-trial-notes-scratch.md T-MISC-01](../source-notes/round2-trial-notes-scratch.md)<br>sxh: ?

## From the TUI studies (footer-parity, composer-parity, composer-keys, ux-research, animation-research, claude-code-tui-features, btw, side-by-side, craft-exchange, hands-on journal, parity matrix, lessons-learned)

### Feature flags and gates

- `tengu_copper_thistle` false (footer alt path); `tengu_jiggly_mochi` false (Enter sends the queue); `tengu_velvet_panda` true (send-now without cancel); `tengu_cuddly_reef` false (abort variant). No runtime GrowthBook values were cached on the research machine.<br>bundle: `as cited`<br>source: [footer-parity.md](../footer-parity.md); [composer-keys.md#2, #9.7](../research/composer-keys.md)<br>sxh: matching via opt-in env

## From docs/tui/plan.md and docs/tui/research/ (requirements, backend audit, TUI design, test plan)

### feature flags and gates

- `tengu_jiggly_mochi` (off): Enter-on-empty sends queue<br>source: [tui/research/requirements.md#COMP-37](../../tui/research/requirements.md)<br>sxh: env opt-in
- `tengu_goal_checkin_injected` (idle_timer/turn_end, idle_cap_reached); `tengu_bg_agent_notification`; `tengu_beta_400_healed`; `tengu_ultrareview_post`<br>source: [tui/research/requirements.md#BG-30, R#CACHE-19](../../tui/research/requirements.md); bundle<br>sxh: ?
- Microcompaction / tool-result clearing flag-gated off<br>source: [tui/research/requirements.md#COMPACT-14](../../tui/research/requirements.md)<br>sxh: matching

## From CHANGELOG.md, PROGRESS.md, ANSWERS.md and the code comments that cite the bundle

### feature flags and gates (GrowthBook values seen)

- tengu_velvet_panda gates send-now; default on<br>source: [internal/application/sendnow.go:L19](../../../internal/application/sendnow.go)<br>sxh: matching
- tengu_dapper_fountain gates the summary-block retry<br>source: [internal/history/summarize.go:L234](../../../internal/history/summarize.go)<br>sxh: matching (plus a deviation on the 2nd failure)
- tengu_tool_search_unsupported_models default = the claude-3 / 3-5 / 3-7 list<br>source: [internal/extensions/module/mcp_toolsearch.go:L176](../../../internal/extensions/module/mcp_toolsearch.go)<br>sxh: matching
- input_low_latency_submit feature<br>bundle: `_Yt`<br>source: [internal/application/sendnow.go:L20](../../../internal/application/sendnow.go)<br>sxh: matching
- Server-side default of the total_tokens_reminder feature is padded-countdown<br>source: [internal/settings/compact.go:L203-205](../../../internal/settings/compact.go)<br>sxh: matching
