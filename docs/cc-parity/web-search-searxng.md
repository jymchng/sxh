# Web search through a SearXNG instance, and how Claude Code searches

Owner request 2026-12-19 (OWN-081): "Study how sxh can support SearXNG
website deployed at: https://8888-agrizbdbepgw6qpjzqphgv4fz4.instabox.tech/,
just via its settings.json, study how claude code supports web search."
Owner note the same day: a coding TUI talks to SearXNG over its HTTP API,
`GET /search?q=…&format=json`, answer `{"query":…,"results":[{"title",
"url","content","engine"}]}`.

**Outcome (2026-12-19 07:30 CET): supported by settings.json alone.**
The instance's operator turned on `json` in SearXNG's `search.formats`
(owner report: `GET http://127.0.0.1:8888/search?q=python&format=json` →
200 `application/json`, keys `query`, `results`, `answers`,
`corrections`, `infoboxes`, `suggestions`, `unresponsive_engines`, 20
results). From this machine the public URL then answered the same
(§1a) and an end-to-end `sxh -p` run searched through it (§2a). Study
only: no product code changed. Facts are also in
[knowledge/03-tools.md](knowledge/03-tools.md#websearch); the earlier
WebSearch comparison is [web-tools.md §2](web-tools.md#2-web_search-websearch).

## 1. The instance (probed 2026-12-19 from this machine)

How: `curl` from this host, no cookies, default user agent.

| Request | Answer |
|---|---|
| `GET /` | 200 HTML, `<meta name="generator" content="searxng/2026.12.18+d370bd309">` |
| `GET /healthz` | 200 `OK` |
| `GET /config` | 200 JSON: 258 engines, 77 enabled; `limiter.enabled: false` (no bot detection), `public_instance: false`, `safe_search: 0`, `autocomplete: duckduckgo` |
| `GET /search?q=…&format=json` (also POST) | **403 Forbidden** (HTML Flask page) |
| `format=csv`, `format=rss` (GET and POST) | **403 Forbidden** |
| `GET /search?q=…` (`format=html`, GET or POST) | 200 HTML, 20 `<article class="result …">` per page |
| `http://127.0.0.1:8888` | refused: the instance does not run on this machine; only its public URL is reachable from here |

A 403 for one format is what SearXNG returns for any output format not
listed under `search.formats` in its `settings.yml`. The default there is
`[html]`, so this deployment has not turned JSON on. The JSON request in
the owner's note is the right API, and it works on an instance whose
`settings.yml` has:

```yaml
search:
  formats:
    - html
    - json
```

### 1a. After JSON was turned on (07:25 CET)

`GET <public URL>/search?q=python+asyncio&format=json` → 200
`application/json`, top-level keys `answers, corrections, infoboxes,
query, results, suggestions, unresponsive_engines`, 20 results, the
first `asyncio — Asynchronous I/O — Python 3.15.3 documentation`,
`https://docs.python.org/3/library/asyncio.html`.

### 1b. The HTML page (before JSON was on)

The HTML page is regular: each hit is
`<article class="result …">` holding `<h3><a href="URL">TITLE</a></h3>` and
`<p class="content">SNIPPET</p>` (title and snippet carry
`<span class="highlight">` marks and HTML entities). A 30-line regexp
parse of a `golang generics` page returned 20 of 20 hits with title, URL
and snippet.

## 2. What sxh does today

sxh already has a SearXNG backend (`internal/web/search.go`,
`APISearcher.searxng`): `GET <url>/search?q=<q>&format=json`,
`Accept: application/json`, optional `Authorization: Bearer
$SXH_SEARXNG_API_KEY`, reads `results[].title` and `results[].url`, keeps
the first 10, applies `allowed_domains`/`blocked_domains` to the hits and
returns Claude Code's result format (`Web search results for query: …`,
`Links: […]`, the REMINDER). It is chosen by settings alone:

`~/.sxh/settings.json` (or the daemon's settings file; read at daemon
start, so run `sxh daemon stop` after a change):

```json
{
  "daemon": {
    "web": {
      "search": {
        "backend": "searxng",
        "url": "https://8888-agrizbdbepgw6qpjzqphgv4fz4.instabox.tech"
      }
    }
  }
}
```

or, keeping `backend` at `auto`, through the settings `env` block
(read again by each new session):

```json
{ "env": { "SXH_SEARXNG_URL": "https://8888-agrizbdbepgw6qpjzqphgv4fz4.instabox.tech" } }
```

`auto` picks SearXNG only when the session's provider is not
`anthropic` (an anthropic provider keeps the server-side search, as
Claude Code) and neither `BRAVE_API_KEY` nor `TAVILY_API_KEY` is set
(they come first). `sxh config validate` accepts both files.

### 2a. After JSON was turned on: it works

- Backend alone (throwaway test, removed): `APISearcher{Backend:"searxng",
  URL:"<instance>/"}` with `allowed_domains: ["go.dev"]` for `golang
  generics` returned `Web search results for query: "golang generics"`,
  three go.dev links, `7 results left out by allowed_domains or
  blocked_domains.` and the REMINDER line (a trailing `/` in the URL is
  fine).
- End to end: a scratch `HOME` whose `~/.sxh/settings.json` held only an
  openai-type provider for the local gateway (`gpt-6-luna`), `"model"`,
  `"permissions": {"allow": ["WebSearch"]}` and the `daemon.web.search`
  block above. `sxh -p --output-format stream-json --verbose "Use the
  web_search tool once to find the official Python asyncio documentation
  page, then reply with just its URL."` started the daemon; the model
  loaded `WebSearch` through `ToolSearch` (`select:WebSearch`, it is
  deferred as in Claude Code), called it with `official Python asyncio
  documentation site:docs.python.org asyncio` (SearXNG honours `site:`),
  got `Links: [{"title":"asyncio — Asynchronous I/O — Python 3.15.3
  documentation","url":"https://docs.python.org/3/library/asyncio.html"},
  …]`, and answered that URL; result `success`. The daemon was stopped
  afterwards.
- `model_usage.webSearchRequests` stays 0: it counts searches a model
  request ran (Anthropic's server tool), not search API calls.
- The tool description sxh sends (`internal/tools/ccdefs/tools.json`,
  `WebSearch`) says `US-only.`, Anthropic's server-search limit; with a
  SearXNG backend it is untrue. A wording fix to consider: drop it
  when the backend is not `anthropic`.

### 2c. With HTTP Basic auth (07:30 CET; superseded by 2d)

The operator then put the instance behind HTTP Basic auth (user
`searxng`, password given to the owner; not recorded here). Without
credentials `/search?format=json` answers 401 `Authentication required`;
`curl -u user:password` answers 200 with 20 results.

sxh's backend has no username/password setting: it sends only
`Authorization: Bearer $SXH_SEARXNG_API_KEY`, the wrong scheme. It works
anyway with the credentials in the URL, because Go's `net/http` sends
Basic auth for a request URL with userinfo when no `Authorization`
header is set, and the backend keeps the userinfo
(`url + "/search?…"` is parsed by `http.NewRequestWithContext`). Measured
through the real code path: without them `searxng search API returned
HTTP 401: Authentication required`, with them 10 hits.

```json
{ "daemon": { "web": { "search": {
  "backend": "searxng",
  "url": "https://searxng:<password>@8888-agrizbdbepgw6qpjzqphgv4fz4.instabox.tech" } } } }
```

The password then sits in the settings file in plain text, as with the
settings `env` block: keep the file `chmod 600`. A password with `@`,
`:`, `/` or `%` must be percent-encoded in the URL. Applied to the owner's
`~/.sxh/settings.json` on 2026-12-19 (OWN-085). After `sxh daemon
restart`, a `sxh -p` run on `local/gpt-6-luna` searched through it with
`allowed_domains: ["docs.python.org"]` and answered from the hits. A
cleaner form (a `usernameEnv`/`passwordEnv` pair, or reading the
password from the environment, so no secret is written in the file) is a
small backend change, not done.

### 2d. With a Bearer token (07:40 CET; replaces 2c)

The operator replaced Basic auth with a Bearer token (64 hex characters;
not recorded here). No credentials, the old Basic auth and a wrong token
each answer 401 with `WWW-Authenticate: Bearer realm="SearXNG"`; the
right token answers 200 with 20 results. (Two pastes of the token were
cut short in the chat, 63 and 61 characters, and got 401; splitting it
into two halves of 32 got it through.)

sxh supports this as it stands. The `searxng` backend sends
`Authorization: Bearer <value>` of the variable named by
`web.search.apiKeyEnv`, `SXH_SEARXNG_API_KEY` by default, read from the
session's environment. The owner's `~/.sxh/settings.json` (OWN-086):

```json
{
  "env": { "SXH_SEARXNG_API_KEY": "<token>" },
  "daemon": { "web": { "search": {
    "backend": "searxng",
    "url": "https://8888-agrizbdbepgw6qpjzqphgv4fz4.instabox.tech" } } }
}
```

The `env` block is re-read by each new session, so a new token needs no
daemon restart. The `url` sits in the `daemon` block, read at daemon
start. Verified: a scratch daemon against a local fake SearXNG got
`Authorization: Bearer <token>` from the settings `env` block. After
`sxh daemon restart`, the owner's daemon searched the real instance in a
`sxh -p --allowedTools WebSearch` run and answered from the hits.
Without the allow rule, `-p` cannot ask and the model reported that
permission was not granted; the interactive TUI asks as usual.

**The token is visible to the model's shell commands.** The settings
`env` block is also the environment of the session's commands, so a
`printenv SXH_SEARXNG_API_KEY` run by the Bash tool printed it (measured
in a scratch home). A token set in the daemon's own environment instead
reaches Bash too (measured). `SXH_SUBPROCESS_ENV_SCRUB` (Claude Code's
`CLAUDE_CODE_SUBPROCESS_ENV_SCRUB`) would not help, because it strips
only the providers' key variables (`envx.AddScrubbed(pc.APIKeyEnv)` in
`internal/application/daemon.go` `buildProviders`), not the web-search
key. Fix to consider: scrub the web-search key variable as well (it is
already a `KeyRoleWebSearch` name in `internal/config/keyenv.go`), or
keep it out of the session `env` layer for commands. The Basic-auth URL
of §2c did not have this problem, since `daemon.web.search.url` is not
passed to commands.

### 2b. Before JSON was turned on

**Against the instance as first deployed it failed.** Run through the real code path
(`APISearcher{Backend:"searxng", URL:<instance>}.Search`, 2026-12-19) the
call returns `searxng search API returned HTTP 403: <!doctype html> …
Forbidden …`, which the model gets as the tool error. The tool is still
offered, so the model sees a search tool that fails every time.

So: **with the instance as first deployed, settings.json alone was not enough.**
Two ways to make it work, either is sufficient:

| Option | Change | Who | Effect |
|---|---|---|---|
| A (recommended, no sxh change; **done by the operator 2026-12-19**) | add `json` to `search.formats` in the instance's `settings.yml`, restart SearXNG | the instance's operator | the settings.json above works as it stands; the owner's JSON example applies |
| B (sxh change) | the `searxng` backend falls back to the HTML results page when `format=json` is refused with 403 (or a `web.search.format: "html"` setting), parsing `article.result` → `h3 a[href]`, title, `p.content` | sxh | any SearXNG instance works with settings.json alone, JSON on or off |

Option B is small (one parser in `internal/web/search.go`, one test with
a saved results page) but scrapes a page layout SearXNG may change, so
JSON stays first and HTML is only the fallback. Not implemented: it
waits for an owner decision.

Other findings that apply whichever option is taken:

- The backend sends no `language`, `safesearch`, `pageno` or `categories`;
  the instance's defaults apply (`general` category, all languages).
- Only `title` and `url` are used: SearXNG's `content` snippet is dropped,
  as Claude Code's Links line carries title and URL only. The side
  model's summary text that Anthropic's search adds has no counterpart.
- `allowed_domains`/`blocked_domains` are applied after the fetch (SearXNG
  has `site:` syntax but sxh does not use it), so a filtered search can
  return fewer than 10 hits.
- The request goes through the session's network settings
  (`netx.ClientFor`: proxy, CA, mTLS).

### What does not work through settings.json alone

- **WebFetch on the results page.** `web_fetch` of
  `<instance>/search?q=…` returns the HTML results (the instance serves
  HTML to anyone), but the model is never told to do this, each call asks
  for permission unless a `WebFetch(domain:<host>)` allow rule is set, and
  the domain preflight sends the host to `api.anthropic.com` unless
  `daemon.web.fetch.skipPreflight` is set. A workaround, not support.
- **An MCP server.** `daemon.mcp.servers` in settings.json can add a
  SearXNG MCP server (the Claude Code route, §3), but the common ones call
  `format=json` too, so they get the same 403; one that scrapes HTML is a
  program to install, not a setting.

## 3. How Claude Code 2.1.353 supports web search

How: the WebSearch tool's source in the 2.1.337 bundle
(`.cc-bundles/bundle-2.1.337.js`, around offset 94,108,768: `isEnabled`,
`call`), string checks in the 2.1.353 binary
(`~/.local/share/claude/versions/2.1.353`: the same strings, offset
~104,653,000), and the official changelog (`~/.claude/cache/changelog.md`).

**There is no setting that points Claude Code's WebSearch at a search
engine of your own.** WebSearch is a side request to the model API with
Anthropic's server tool:

- Request: a user message `Perform a web search for the query: <q>`, no
  thinking, `tools: []`, `extraToolSchemas: [{type:"web_search_20250305",
  name:"web_search", allowed_domains, blocked_domains, max_uses: 8,
  search_profile?}]`, `toolChoice: {type:"tool", name:"web_search"}`,
  `querySource: "web_search_tool"`. Model: the loop model, Haiku when the
  `tengu_plum_vx3` flag is on, `CLAUDE_CODE_WEB_SEARCH_MODEL` when set
  (2.1.349). The API runs the search; the answer's `server_tool_use` and
  `web_search_tool_result` blocks become the tool result.
- `isEnabled()`: false unless the organisation policy `allow_web_search`
  allows it; then by provider (`Ee()`): `firstParty` (which includes a
  custom `ANTHROPIC_BASE_URL`) and the Anthropic AWS / Google Cloud
  platforms → on; the Claude apps gateway (`CLAUDE_CODE_USE_GATEWAY`) →
  off; Vertex → on for models that support it; Foundry → on (the call
  throws `Web search is not available on this Foundry deployment.` for a
  model without it); Bedrock, Mantle → on only with
  `CLAUDE_CODE_ENDPOINT_SERVES_WEB_SEARCH` set. With that variable a 403
  on a `web_search_tool` request is not retried.
- `call()` tries, in order: the session budget; a search the host
  supplies (SDK/desktop host `search` callback, progress id
  `search-elsewhere-1`; no results → `The search was cut off before any
  results arrived. Try again.`); an internal search service
  (`searchViaSearchService`, id `search-service-1`, with the `N results
  left out by allowed_domains or blocked_domains.` note); the cloud-session
  proxy (`ccr-proxy-search-1`, `CLAUDE_CODE_WEBSEARCH_USE_CCR_PROXY`);
  then the server tool. A hermetic comparison fork refuses with `Web search
  is not available here.` None of these is a user-configurable endpoint.
- Budget: 200 calls per session (`CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION`);
  since the changelog entry "Changed the interactive session's WebSearch
  budget to refill over time (100 calls/hour;
  `CLAUDE_CODE_WEB_SEARCH_REFILLS_PER_HOUR` sets the rate, 0 turns it
  off)", the refusal text names the refill rate in interactive sessions
  (`the budget refills at about N calls per hour …`) and keeps `it does not
  refill` otherwise.

So in Claude Code a SearXNG instance is reachable only:

1. **as an MCP tool**: a SearXNG MCP server in `.mcp.json` or
   `~/.claude.json` (Claude Code's `settings.json` holds no server
   definitions, only `enabledMcpjsonServers` and the like), with
   `"permissions": {"deny": ["WebSearch"]}` in settings.json so the model
   uses the MCP tool. The changelog records this as supported: "Fixed
   Claude not using an MCP web search or fetch tool in auto mode when
   settings deny the built-in `WebSearch` or `WebFetch`";
2. **behind a gateway**: an `ANTHROPIC_BASE_URL` proxy that itself
   answers the `web_search_20250305` server tool by querying SearXNG
   (on Bedrock/Mantle also `CLAUDE_CODE_ENDPOINT_SERVES_WEB_SEARCH=1`).
   Such results carry no Anthropic `encrypted_content`; the changelog notes
   a 400 when "history holds web search results the API cannot decrypt
   (for example, from a turn answered through a third-party gateway)".

sxh's built-in `searxng` backend (§2) is therefore a deliberate extension
(docs/differences-from-cc.md, web backends), and it is the simpler route:
one settings key and no extra program.

## 4. Recommendation

1. Done: `json` is on in the instance's `search.formats` (option A). Put
   the `daemon.web.search` block of §2 in `~/.sxh/settings.json` and run
   `sxh daemon stop` (the next `sxh` starts the daemon with it). On an anthropic provider set `"backend": "searxng"`
   explicitly (`auto` keeps Anthropic's server search there).
2. Optional hardening, for instances that keep JSON off: option B (HTML fallback in
   the `searxng` backend); it is about one parser and its test.
3. Separately, sxh's budget does not refill (Claude Code's interactive
   sessions now refill 100 calls/hour, `CLAUDE_CODE_WEB_SEARCH_REFILLS_PER_HOUR`):
   a parity gap recorded in knowledge/03-tools.md, to be scheduled.
4. Optional: drop `US-only.` from the WebSearch description when the
   backend is not Anthropic's server search (§2a).

## 5. What sxh must do to support any search engine

Owner question 2026-12-19 (OWN-083): "what must sxh do to enable any
arbitrary search engine". **Implemented 2026-12-19 (OWN-087), all of
5.1 to 5.3 and the gaps** (refill budget, `US-only.`, key scrub); the
owner decided the backends are a deliberate difference from Claude Code
(OWN-088). Reference: [daemon-settings.md#web](../daemon-settings.md#web);
requirements TOOL-123 to TOOL-127. Where the build differs from the
design below: `command` is a shell string (as `apiKeyHelper`), not an
argument list; the Links line stays title and URL, snippets go to the
result data; `${NAME}` works in the URL and body too, not only headers.

**Today** the backends are a closed list. `web.search.backend` must be
`auto`, `provider`, `brave`, `tavily`, `searxng` or `off`
(`internal/config/web.go` `validateWeb`). Each API backend is a
hard-coded function in `internal/web/search.go` (`APISearcher.brave`,
`.tavily`, `.searxng`) with its own URL, auth header and response
shape. An engine outside the list needs a code change and a release.
Everything around the backend is already engine-neutral: the `Searcher`
interface (`Name`, `Search(ctx, SearchRequest) (SearchOutcome, error)`),
the result text in Claude Code's format, the domain filter applied to the
hits, the session budget, the `WebSearch` permission rules, the TUI row
and the session's network client (`netx.ClientFor`).

So the work is to make the backend a setting, not code. Three backends
together cover every engine:

### 5.1 `backend: "http"`: any JSON search API, described in settings

```json
{
  "daemon": { "web": { "search": {
    "backend": "http",
    "http": {
      "method": "GET",
      "url": "https://search.example/api?q={query}&n={count}",
      "headers": { "Authorization": "Bearer ${EXAMPLE_SEARCH_KEY}" },
      "body": "",
      "results": "data.items",
      "title": "name",
      "url": "link",
      "snippet": "summary",
      "siteFilter": "site:{domain}"
    }
  } } }
}
```

- `url` and `body` are templates: `{query}` (URL-encoded in `url`,
  JSON-escaped in `body`) and `{count}`. `method` is `GET` or `POST`.
- `headers` values may name variables as `${NAME}`. They are expanded
  from the session's environment, the same lookup as today's
  `apiKeyEnv`, so no key is ever written into a settings file (the
  existing rule for providers). An unset variable is an error that names
  it.
- `results` is a dotted path to the array of hits (`results`,
  `web.results`, `data.items`, with `[n]` for an index). `title`, `url`
  and `snippet` are paths inside each hit. A small dotted-path reader,
  since Go has no JSONPath in its standard library.
- `siteFilter` (optional) pushes `allowed_domains` into the query (joined
  with ` OR `) for engines that support it. The current post-filter
  stays in every case, so a filter is never trusted to the engine alone.
- `brave`, `tavily` and `searxng` become **presets** of this backend:
  built-in defaults for the same fields. Existing settings keep working,
  and a preset field can be overridden (for example `searxng` with
  `results: "results"`, `snippet: "content"`).

This covers SearXNG, Brave, Tavily, Kagi, Exa, Serper, SerpAPI, Bing or
Google CSE style APIs, YaCy, Marginalia and a company's own search
service: anything that answers HTTP with JSON.

### 5.2 `backend: "command"`: anything else, through a helper program

```json
{ "daemon": { "web": { "search": {
  "backend": "command",
  "command": ["/usr/local/bin/my-search", "--json"],
  "timeout": "30s"
} } } }
```

sxh runs the program with `{"query", "allowed_domains",
"blocked_domains", "count"}` on stdin and reads
`{"results":[{"title","url","snippet"}]}` (or `{"error":"…"}`) from
stdout. This follows the pattern sxh already uses for `apiKeyHelper` and
the status line. It covers engines that need HTML scraping (a SearXNG
with JSON off, §2b option B), sign-in flows, SDKs, local indexes and
chained engines, with no sxh change per engine. It needs a timeout, an
output cap (the 8 MiB cap of `APISearcher.do`), stderr in the error, and
the daemon's environment. Like `apiKeyHelper`, it may be set only in the
user or managed settings, never by a project's `.sxh/settings.json`:
otherwise a checked-in file could run a program.

### 5.3 `backend: "mcp"`: an MCP server's search tool behind WebSearch

```json
{ "daemon": { "web": { "search": {
  "backend": "mcp", "mcp": { "server": "searxng", "tool": "search",
                              "arguments": { "query": "{query}" } }
} } } }
```

This is Claude Code's own route for a custom engine (an MCP tool, with
`WebSearch` denied). In sxh it would keep the `WebSearch` name, prompt,
budget, permission rules and result format, and call
`mcp.Pool.CallTool(workspace, server, tool, args)` (exists,
`internal/mcp/pool.go`). The tool's text or `structuredContent` would
be read with the same `results`/`title`/`url` paths as 5.1, or, when
those are unset, by picking up the links in its text. It reuses the
whole MCP ecosystem of search servers.

### 5.4 Changes common to all three

1. `internal/config/web.go`: the new backend names, the `http`,
   `command`, `mcp` blocks and `timeout`. Validation should say what is
   missing, for example "web.search.http.url is required" or "results
   path required".
2. `internal/web/search.go`: an `HTTPSearcher` (the template, header
   expansion, path reader), a `CommandSearcher`, and the presets. `Hit`
   gains `Snippet` (`internal/web/prompts.go`). The Links line stays
   title + URL as in Claude Code. Snippets are kept for the TUI and a
   possible "snippets in result" option.
3. `internal/application/web.go` `searcher()`: build the new backends.
   `auto` stays as it is (anthropic first, then an environment key/URL).
   A configured `http`, `command` or `mcp` backend is used only when set
   explicitly.
4. Tool description: drop `US-only.` (and any Anthropic-only wording)
   when the backend is not Anthropic's server search (§2a).
5. Errors: a non-2xx answer, a missing path or an empty array each give
   a clear tool error naming the backend (`… returned HTTP 403: …`,
   `results path "data.items" not found`). An empty result stays a
   valid "no results", not an error.
6. Optional health check: `sxh doctor` runs one test search on the
   configured backend and prints the hit count or the error.
7. Docs: `docs/daemon-settings.md#web` (keys, presets, examples for a few
   engines), `docs/configuration.md`, `docs/differences-from-cc.md`
   (the WebSearch backends bullet). `runtime.capabilities` names the active
   backend kind if the protocol reports it. `docs/tui/traceability.*` get
   the requirement IDs.
8. Tests: `httptest` servers for the http backend (GET and POST
   templates, header expansion, nested paths, missing path, non-2xx,
   oversize body); a script for the command backend (results, error
   JSON, timeout, bad JSON); a fake MCP server for the mcp backend;
   preset equivalence (the old brave/tavily/searxng tests run unchanged
   through the presets); config validation; one end-to-end `-p` scenario
   with a local fake engine, like the run in §2a.

The minimum that serves "any engine" is 5.1 plus 5.2: settings-described
JSON APIs, and a helper program for everything else. 5.3 is the
Claude Code-compatible extra.

## 6. Parity: does Claude Code support these patterns? (OWN-084)

No. None of sxh's search backends exist in Claude Code 2.1.353: not the
ones shipped (`provider`, `brave`, `tavily`, `searxng`), and not the
proposed `http`, `command` and `mcp` (§5). Claude Code's `WebSearch` only
runs Anthropic's server tool or a search supplied by its host (§3). For
an engine of your own it offers no setting. The engine becomes an
ordinary MCP tool (`mcp__<server>__<tool>`, with its own name, prompt
and output, outside WebSearch's budget and format), usually with
`permissions.deny: ["WebSearch"]`. The 2.1.353 bundle also names
`disabledBuiltinTools` and `builtinToolPolicy` ("To turn web search off
entirely, or to require approval for each search, list the bare
`WebSearch` name in `disabledBuiltinTools` or `builtinToolPolicy`; it
takes no per-host scope."). These are keys of the Claude Desktop
configuration (`workspace.disabledBuiltinTools`,
`workspace.builtinToolPolicy`), not settings of Claude Code: the Desktop
host turns them into the managed `permissions.deny` and
`permissions.ask` rules of the Claude Code it starts (checked
2026-12-25, OWN-120; knowledge/03-tools.md). In sxh the same result is
a managed `permissions.deny: ["WebSearch"]` or
`permissions.ask: ["WebSearch"]`.

What 100% parity would mean for a SearXNG instance in sxh, with no
sxh-only setting:

- an MCP server for SearXNG in `mcpServers` (`~/.sxh.json`, `.mcp.json`,
  or `managedMcpServers` in managed settings; sxh already matches
  Claude Code's MCP scopes, knowledge/08-mcp.md) that supports Basic
  auth, and `"permissions": {"deny": ["WebSearch"]}`;
- on a non-Anthropic provider, Claude Code's `WebSearch` would be
  offered on a custom `ANTHROPIC_BASE_URL` (first party) and fail unless
  the endpoint implements `web_search_20250305`. sxh instead hides it
  unless a backend resolves, which is already a deviation;
- the 2.1.353 fix "Claude not using an MCP web search or fetch tool in
  auto mode when settings deny the built-in `WebSearch`" (D353-32): sxh
  matches (checked 2026-12-21, OWN-098): the auto-mode classifier is not
  given a deny rule on the whole of `WebSearch` or `WebFetch`, so it does
  not block an MCP search or fetch tool for it
  (internal/application/automode.go `classifierDenyRule`;
  TestClassifierDenyRulesLeaveOutWebTools; knowledge/04-permissions-and-modes.md).

So the backends are a deliberate difference, listed in
`docs/differences-from-cc.md`. Owner decision, 2026-12-21: keep them as
a deliberate difference (not removed for strict parity).
