# Web tools: `web_fetch` and `web_search` against Claude Code's WebFetch and WebSearch

Owner request 2026-12-06: "Align sxh tools with Claude Code tools, 100%
alignment. Build Web Fetch, Web Search …". Reference: Claude Code 2.1.336
(the bundle in `~/.local/share/claude/versions/2.1.336`; texts were read
from the raw bytes, since the extracted strings drop blank lines).
Requirements TOOL-10 … TOOL-17 (docs/tui/research/requirements.md).

Code: `internal/web` (fetch, HTML to Markdown, prompts, search, tools),
`internal/application/web.go` (module: tool offering, small model,
backends, binary files), `internal/providers/{anthropic,openai}/websearch.go`
(provider-side search), `internal/permissions/preapproved.go` and
`rules.go` (preapproved hosts, `WebFetch(domain:…)` grants),
`internal/tui/transcript/tool_web.go` and `internal/tui/linear/tools.go`
(rendering), `internal/config/web.go` (settings,
[configuration.md#web](../configuration.md#web)).

Model-facing texts name sxh's tools (`web_fetch`, `web_search`,
`execute_shell` for Bash) and never Claude Code (owner decision).

## 1. web_fetch (WebFetch)

| Aspect | Claude Code 2.1.336 | sxh |
|---|---|---|
| Input | `url` (uri), `prompt`, `offset` (integer ≥ 0) | same schema, strict (unknown keys refused) |
| Description | the long form (`IMPORTANT: WebFetch WILL FAIL for authenticated or private URLs …`, usage notes, cache note with `j3o()` minutes, GitHub → `gh` via Bash) | same text, byte for byte apart from tool names; the cache minutes follow the configured TTL. Claude Code's lean variant (some models) and the claude.ai artifact lines are not used |
| URL checks | ≤ 2000 characters, parseable, no credentials, a dotted host; `Fails on localhost …; for a local server, use curl via Bash` | same; the dotless refusal ends with `To reach a local server, use execute_shell with curl instead.` |
| Transport | http → https; `Accept: text/markdown, text/html, */*`; 60 s per request, 5 min per fetch (`CLAUDE_CODE_WEBFETCH_DEADLINE_MS`), 10 redirects, 10 MB body (`maxContentLength size of … exceeded`) | same limits and texts; requests go through the session's network (proxy, CA, mTLS, per-session env: `netx.ClientFor`) |
| Redirects | same host (± `www.`) followed; another host, scheme or port returned as `REDIRECT DETECTED: …` with the URL (≤ 1000 characters, credentials removed), status and the call to make next (`offset` kept) | same text and rules |
| HTTP errors | `The server returned HTTP <code> <text>.` (+ `Retry-After`), body not read, advice for authenticated URLs | same |
| HTML | turndown to Markdown | Go port of the turndown rules used (headings `#`, lists, code fences, links, tables as text) |
| Binary bodies | anything but text/*, JSON, XML, JavaScript, form data is saved to `tool-results/webfetch-<ms>-<rand>.<ext>`; the result ends with `[Binary content (<type>, <size>) also saved to <path>]` | same rule and note; the file goes to the session's saved-output folder, which the model may read |
| Secondary model | `queryHaiku`-style side call, no tools, user message `\nWeb page content:\n---\n<page>\n---\n\n<prompt>\n\n<rules>\n`; page cut at 100000 characters with the truncation marker; rules: the 125-character quote rules, or the looser documentation rule on a preapproved host | same message and rules. Model: `web.fetch.provider`/`model`, else the session's provider with `ANTHROPIC_DEFAULT_HAIKU_MODEL` / `ANTHROPIC_SMALL_FAST_MODEL` on anthropic, else the session's model |
| Untrusted-content fence | `<untrusted-content-<12 hex>>` with the "text inside the tag is …" preamble is used only for claude.ai artifact pages authored by others (`untrustedSource`); ordinary pages use the `---` form above | sxh has no artifact pages, so every page uses the `---` form, as Claude Code does for web pages |
| Raw Markdown | a preapproved host's `text/markdown` page under 100000 characters is returned as is | same |
| Long pages | `offset` reads on; the result ends with a note naming the next offset; `Nothing left to read from offset …` past the end | same texts |
| Empty answer | `The small, fast model that reads the content gave no answer. Trying again may work.` | same |
| Cache | 15 minutes (`CLAUDE_CODE_WEBFETCH_CACHE_TTL_MS`), 50 MB LRU, keyed by URL | same TTL and size; keyed by session and URL |
| Disable | `CLAUDE_CODE_DISABLE_WEB_FETCH` | `SXH_DISABLE_WEB_FETCH` (alias read) or `web.fetch.disabled` |
| Permission | per host: preapproved documentation hosts allowed (`Preapproved host`); otherwise ask, with `Yes, and don't ask again for <host>` saving `WebFetch(domain:<host>)`; deny/ask rules first | same list and order; grants stored as `domain:<host>` on `web_fetch`; read-only, so plan mode allows it |
| TUI | `Fetch(<url>)`, `⎿ Received 12.3KB (200 OK)`; ctrl+o shows the answer | same, from the result's `web` summary (feature `web_tools`, docs/protocol/turns.md) |
| Prompt | title `Fetch`, the URL, `Claude wants to fetch content from <host>`, `Do you want to allow Claude to fetch this content?` | same with sxh |

## 2. web_search (WebSearch)

| Aspect | Claude Code 2.1.336 | sxh |
|---|---|---|
| Input | `query` (min 2), `allowed_domains`, `blocked_domains` (not both: `Error: Cannot specify both …`) | same |
| Description | `- Allows Claude to search the web …`, the CRITICAL Sources requirement, `The current month is <Month YYYY>` | same text with "you" for Claude |
| Execution | side request to the Messages API with `web_search_20250305` (max_uses 8, domain filters) forced by `tool_choice`; blocks folded into text and hit sets | on an anthropic provider: the same request. Otherwise a configured backend: the OpenAI-compatible endpoint's `web_search_options` (url_citation annotations, else markdown links, as hits), Brave, Tavily or SearXNG; domain filters applied to the hits with a `N results left out …` note |
| Availability | hidden where the provider cannot search (e.g. third-party gateways, Vertex regions) | not offered when no backend resolves (`web.search.backend` `auto`: anthropic provider, else a search API key/URL in the environment; `off` removes it) |
| Result | `Web search results for query: "<q>"`, `Links: [{"title":…,"url":…}]` per hit set, the side model's text, errors as `Web search error: <code>`, then `REMINDER: You MUST include the sources above …` | same format |
| Budget | 200 searches per session (`CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION`), refusal text naming the limit | same (`SXH_MAX_WEB_SEARCHES_PER_SESSION`, `web.search.max_per_session`), the text names the sxh variable |
| Permission | asks with `Claude wants to search the web for: <q>`, `WebSearch` rules | same with sxh; `WebSearch` rules map to `web_search`; prompt title `Web Search` |
| TUI | `Web Search("<q>")`, `⎿ Did 1 search in 4s` | same |

## 3. Remaining differences

1. **Domain safety preflight.** Aligned (TOOL-63, TOOL-64): before each
   fetch (after the cache), sxh asks
   `api.anthropic.com/api/web/domain_info?domain=<host>` as Claude Code
   does (10 s request, 30 s overall, allowed hosts remembered 5 minutes,
   128 at most). `can_fetch: true` allows; another 200 answer refuses with
   `sxh is unable to fetch from <host>` (Claude Code names itself there);
   no verdict refuses with `Unable to verify if domain <host> is safe to
   fetch. This may be due to network restrictions or enterprise security
   policies blocking claude.ai.`, an HTTP 429 with Claude Code's
   rate-limit text. `web.fetch.skip_preflight` (Claude Code's
   `skipWebFetchPreflight`) or `SXH_SKIP_WEBFETCH_PREFLIGHT` turns it off;
   `web.fetch.preflight_url` names another service. Code:
   `internal/web/preflight.go`.
2. **Quote-cap post-processing** (`tengu_web_fetch_quote_cap`, an
   experiment on Haiku 4.5 first-party: system-prompt variant and
   cutting long copied runs) is not ported; sxh always uses the default
   (`off`) path.
3. **Proxied fetches** (CCR web-fetch proxy, organisation fetch tools)
   and the claude.ai artifact handling do not exist in sxh.
4. **Small model choice.** Claude Code always uses its Haiku model; sxh
   uses the session's provider and, on a non-Anthropic provider, the
   session's model unless `web.fetch.model` names a smaller one.
5. **Search off Anthropic.** Claude Code has no search on other
   providers; sxh adds `web_search_options` and search APIs. Their
   results are one hit set per search; the search count is 1 per call.
6. **HTML conversion** is a Go port, not turndown itself: rare markup
   (nested tables, unusual inline elements) may differ in whitespace.

## 4. Tests

- `internal/web`: TestDomainPreflight, TestDomainCheckCacheBounds (an
  httptest stand-in for the domain service), TestHTMLToMarkdown, TestPreapproved, TestPermittedRedirect,
  TestFetch (http→https, cache, same/cross-host redirect, loop, 429 with
  Retry-After, 10 MB cap, dotless host, credentials), TestFetchTool
  (secondary prompt, 404, long page and offset, past end, validation),
  TestFetchBinary, TestSearchTool, TestAPISearchers, TestCacheBounds, TestMinutes.
- `internal/providers/anthropic`: TestWebSearchServerTool;
  `internal/providers/openai`: TestWebSearchOptions.
- `internal/permissions`: TestWebFetchPermissions (preapproved, deny rule,
  plan mode, domain grant and its labels, titles).
- `internal/application`: TestWebToolsListed.
- `internal/tui/transcript`: TestWebToolRows; `internal/tui/dialogs`: TestPermissionWebPrompts.
- Live, 2026-12-06, sxh TUI in tmux against the gateway
  `http://localhost:4000/v1` (`gpt-6-luna`, `web.search.backend: provider`):
  `● Fetch(https://go.dev/doc/)` / `⎿ Received 46.8KB (200 OK)` (preapproved,
  no prompt), `● Web Search("Go programming language latest release")` /
  `⎿ Did 1 search in 10s`, answer with the page title and a cited source;
  `https://example.com/` asked with `Yes, and don't ask again for
  example.com`, then `Received 577 bytes (200 OK)` and `Example Domain`.
