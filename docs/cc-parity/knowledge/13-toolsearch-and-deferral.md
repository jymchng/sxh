# ToolSearch and deferral

Part of the [Claude Code knowledge base](../KNOWLEDGE.md). Facts are about Claude Code 2.1.337 unless a line names another version. Each fact gives the bundle symbol or string (minified names belong to the version they were read from), the study it comes from, and sxh's status. The facts are grouped by the set of studies they were collected from; the same fact can appear under two groups when two studies record it.

## From the tool studies (tool-audit, tool-scope, edit-grep, read-glob-notebook, web-tools, tool-groups, goal-deferral, skill-invocation, local-command-records, mcp-advanced)

### ToolSearch and deferral

- Deferral rule: `L(e,o){if(e.isMcp===!0&&!HM(e))return!0;…return e.shouldDefer===!0}`, so every MCP tool is deferred unless always-load (2.1.335)<br>bundle: `L, HM`<br>source: [research/mcp-advanced.md#2](../research/mcp-advanced.md)<br>sxh: matching
- ENABLE_TOOL_SEARCH: unset/true = on (tst); false = off (standard); auto / auto:N = on when deferred tools are big (tst-auto); auto:0 on, auto:100 off; invalid value logs `Invalid ENABLE_TOOL_SEARCH value "…": expected auto:N where N is a number.`<br>bundle: `kpe`<br>source: [research/mcp-advanced.md#2](../research/mcp-advanced.md)<br>sxh: mcp.tool_search, default auto
- Auto threshold is 10 % of the context window (SPt=10); character fallback 2.5 chars/token over name+description+schema; debug `Auto tool search enabled: N chars (threshold: F, 10% of context) (char fallback)`<br>bundle: `SPt, wPt, c3n, Jbs, Qbs, nTs`<br>source: [research/mcp-advanced.md#2](../research/mcp-advanced.md)<br>sxh: matching
- CC turns tool search off for custom base URLs and gateways unless forced<br>source: [research/mcp-advanced.md#2](../research/mcp-advanced.md)<br>sxh: deviation (on by default with auto)
- Host-managed provider: ENABLE_TOOL_SEARCH is read from the host settings env (also matched case-insensitively)<br>bundle: `sgl, hostToolSearchEnv`<br>source: bundle 2.1.337 @1536113<br>sxh: ?
- Deferral announcement (system reminder): `The following deferred tools are now available via ToolSearch. Their schemas are NOT loaded — calling them directly will fail with InputValidationError. Use ToolSearch with query "select:<name>[,<name>...]" to load tool schemas before calling them:` + one name per line<br>source: [research/mcp-advanced.md#2](../research/mcp-advanced.md)<br>sxh: deviation (system-prompt section)
- ToolSearch description quoted in full (Fetches full schema definitions …; `<functions>` block of `<function>{…}</function>` lines; query forms `select:Read,Edit,Grep`, `notebook jupyter`, `+slack send`); schema query, max_results<br>source: [research/mcp-advanced.md#2](../research/mcp-advanced.md)<br>sxh: matching
- On the Anthropic API: `tool_reference` blocks and `defer_loading` tool entries (beta `tool-search-tool-2025-10-19`); discovered tools survive compaction (preCompactDiscoveredTools, `Dynamic tool loading: found N discovered tools in message history`)<br>bundle: `preCompactDiscoveredTools`<br>source: [research/mcp-advanced.md#2](../research/mcp-advanced.md)<br>sxh: expands itself
- Calling a not-loaded deferred tool: CC still runs it if the input validates; otherwise the validation error gets `This tool's schema was not sent to the API … Load the tool first`<br>bundle: `dSo`<br>source: [research/mcp-advanced.md#2](../research/mcp-advanced.md); [tool-audit.md#2.12](../tool-audit.md)<br>sxh: always refuses with hint and schema

## From docs/tui/plan.md and docs/tui/research/ (requirements, backend audit, TUI design, test plan)

### ToolSearch and deferral

- Deferred tools left out and announced with CC's deferred-tools text; ToolSearch offered while anything deferred; `select:a,b` returns `<functions>` block; loaded for rest of session<br>bundle: `shouldDefer`<br>source: [tui/research/requirements.md#TOOL-55, R#TOOL-56](../../tui/research/requirements.md)<br>sxh: req
- Unloaded deferred tool call refused: `This tool's schema was not sent to the API — it was not in the discovered-tool set derived from message history. … call ToolSearch with query "select:<name>", then retry`<br>source: [tui/research/requirements.md#TOOL-57](../../tui/research/requirements.md)<br>sxh: req
- Tool search on by default: ENABLE_TOOL_SEARCH, unsupported models, declared latch<br>bundle: `pge`<br>source: [tui/research/requirements.md#PROMPT-16](../../tui/research/requirements.md)<br>sxh: req

## From CHANGELOG.md, PROGRESS.md, ANSWERS.md and the code comments that cite the bundle

### ToolSearch and deferral

- ENABLE_TOOL_SEARCH: unset, force, 1, true, yes or on mean on (default). 0, false, no or off mean off ("standard"). "auto" means 10%; "auto:N" clamps N to 0..100 (0 = on, 100 = off). CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS turns it off unless "force"<br>bundle: `pge; tst, tst-auto`<br>source: [internal/config/extensions.go:L280-292](../../../internal/config/extensions.go)<br>sxh: matching
- Decision: the model must support tool search, then the latch applies (a conversation that declared ToolSearch keeps it; one that ran without it on api.anthropic.com with the env unset stays without until compacted), then the mode. Auto counts 2.5 characters per token. MCP tools (except alwaysLoad servers) and shouldDefer built-ins are deferred together<br>bundle: `tyc`<br>source: [internal/extensions/module/mcp_toolsearch.go:L38-48,L197-205](../../../internal/extensions/module/mcp_toolsearch.go)<br>sxh: matching (v0.1.40)
- Unsupported models: claude-3-opus, 3-sonnet, 3-haiku, 3-5-sonnet, 3-5-haiku, 3-7-sonnet (no tool_reference blocks)<br>bundle: `tengu_tool_search_unsupported_models`<br>source: [internal/extensions/module/mcp_toolsearch.go:L176-181](../../../internal/extensions/module/mcp_toolsearch.go)<br>sxh: matching
- Deferred header: "The following deferred tools are now available via ToolSearch. Their schemas are NOT loaded — calling them directly will fail with InputValidationError. Use ToolSearch with query \"select:&lt;name&gt;[,&lt;name&gt;...]\"…"<br>source: [internal/extensions/module/mcp_toolsearch.go:L64-68](../../../internal/extensions/module/mcp_toolsearch.go)<br>sxh: matching
