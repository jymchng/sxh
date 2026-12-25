# Outbound networking: Claude Code parity

Scope: every connection sxh opens to the network (model providers, model
discovery, remote MCP servers and their OAuth endpoints, the sandbox
proxy's upstream) and the environment its shell commands get, compared
with Claude Code. sxh's own listeners (HTTP transport, MCP OAuth
callback, sandbox proxy) are recorded at the end. Local sockets and IPC
are out of scope (another document).

Code: `internal/netx` (the one outbound transport), `internal/providers`
(`retry.go`, `send.go`), `internal/config/network.go`,
`internal/mcp` (`http.go`, `sse.go`, `oauth.go`, `pool.go`),
`internal/sandbox` (`proxy.go`, `socks.go`, `bridge.go`),
`cmd/sxh-daemon/main.go` (settings env at start), `internal/netx/sessionenv.go`
and `internal/application/netenv.go` (per-session env), `internal/envx`
(SXH_ names). User-facing settings:
[configuration.md, network](../configuration.md#network).

Evidence keys:

- **strings**: the Claude Code 2.1.336 binary
  (`~/.local/share/claude/versions/2.1.336`, `strings -n 6`), quoting the
  minified function or message;
- **docs**: Claude Code's documentation, *Enterprise network
  configuration* (`code.claude.com/docs/en/network-config`) and *Settings*
  (environment variables);
- **live**: the live run of 2026-12-05 recorded below;
- **test**: the sxh test that pins the behaviour (requirement IDs NET-01 to NET-23
  in `docs/tui/research/requirements.md` §1.20 and
  `docs/tui/traceability.json`).

"sxh before" is the state before branch `worktree-agent-netout`
(commit `e99f51d`).

## Parity table

### Proxy

| # | Claude Code behaviour | Evidence | sxh before | sxh after | Status |
|---|---|---|---|---|---|
| P1 | One proxy for API traffic: first non-empty of `https_proxy`, `HTTPS_PROXY`, `http_proxy`, `HTTP_PROXY` | strings: `lhn=["https_proxy","HTTPS_PROXY","http_proxy","HTTP_PROXY"]`, `o7d`; docs | Go default per scheme (`HTTPS_PROXY` for https only, `HTTP_PROXY` for http only), and only where the default transport was used | same order, one proxy for every scheme; `network.proxy` is the fallback when no variable is set | aligned (test NET-01; live A, C) |
| P2 | `NO_PROXY` and `no_proxy` both read, joined when they differ; `*` in either bypasses everything | strings: `Cnl`, `r7d` | Go `httpproxy` (one variable, no join) | same; `network.no_proxy` fallback | aligned (NET-01; live B, E) |
| P3 | `NO_PROXY` entries: comma or white space separated; exact host, `.domain`/`*.domain` (domain and subdomains), `host:port` (default port 443 for https/wss, 80 otherwise), IP and CIDR | strings: `s7d` (`split(/[,\s]+/)`, `startsWith(".")`, port default) | Go `httpproxy` (similar, not identical: no white-space separator) | same matcher as `s7d` | aligned (NET-03) |
| P4 | Loopback destinations go through the proxy unless `NO_PROXY` names them | strings: `s7d` has no loopback exemption for the model client | Go skipped the proxy for `localhost`/`127.0.0.1` | proxied unless in `NO_PROXY` | aligned (live A: `http://localhost:4000` went through the proxy) |
| P5 | WebSocket connections never go to loopback through the proxy | strings: `dhn` (loopback check on ws paths) | n/a | same | aligned (TestWebSocketLoopbackNeverProxied) |
| P6 | Value without a scheme (`proxy:8080`) is repaired to `http://proxy:8080` (opt-out `CLAUDE_CODE_DISABLE_PROXY_SCHEME_REPAIR`) | strings: `CLAUDE_CODE_DISABLE_PROXY_SCHEME_REPAIR`, `includes("://")?n:\`${protocol}//${n}\`` | Go rejected it | repaired, with a warning in the log | aligned (the opt-out variable is not read: sxh always repairs and warns) |
| P7 | SOCKS proxies are not supported for API traffic; the user is told | docs ("does not support SOCKS proxies"); strings: "The proxy setting (HTTPS_PROXY or ALL_PROXY) is not an http or https URL, so this request was not sent." | Go accepted `socks5://` silently | refused at start-up with the variable's name | aligned (NET-04; live F). sxh refuses at start instead of per request: the daemon has no other way to tell the user |
| P8 | Basic proxy authentication from `http://user:pass@proxy:port` | docs | Go default (worked for http targets only through the default transport) | `Proxy-Authorization` on forwarded requests and on CONNECT; password redacted in logs | aligned (NET-02; live C: `proxyauth=true`, log shows `u:xxxxx@`) |
| P9 | `https://` proxies (TLS to the proxy) | docs | Go default | supported, same CA/mTLS settings | aligned (TestDialVia) |
| P10 | HTTPS origins tunnelled with CONNECT | docs | Go default | same | aligned (NET-02) |
| P11 | `ALL_PROXY` is not used for API traffic (only for git operations of remote sessions and the self-hosted agent-proxy runner) | strings: `lhn` lacks it; `Ft()` uses `ALL_PROXY` for git `http.proxy` only | not read | not read | aligned |
| P12 | NTLM/Kerberos proxy auth not supported natively (use a local auth proxy); `CLAUDE_CODE_ENABLE_PROXY_AUTH_HELPER` exists in recent builds | docs; strings | not supported | not supported | by design: sxh has no proxy-auth helper; use a local forwarding proxy (cntlm, px) as Claude Code's docs advise |

### TLS

| # | Claude Code behaviour | Evidence | sxh before | sxh after | Status |
|---|---|---|---|---|---|
| T1 | Extra trusted CAs from `NODE_EXTRA_CA_CERTS` (PEM file), added to the defaults | docs; strings | system store only | system store + `NODE_EXTRA_CA_CERTS` (or `SXH_EXTRA_CA_CERTS`, `network.extra_ca_certs`); an unreadable file is a warning | aligned (NET-05) |
| T2 | `CLAUDE_CODE_CERT_STORE` = `bundled`, `system` or both | strings | n/a | accepted and validated; both mean the system store | by design: a Go binary has no Mozilla bundle of its own; the system store is the trust source (`SSL_CERT_FILE`, `SSL_CERT_DIR` honoured by Go) |
| T3 | mTLS client certificate: `CLAUDE_CODE_CLIENT_CERT`, `CLAUDE_CODE_CLIENT_KEY`, `CLAUDE_CODE_CLIENT_KEY_PASSPHRASE` (encrypted keys) | docs; strings | not supported | same variables (and `SXH_CLIENT_*`, `network.client_cert/client_key/client_key_passphrase_env`); PKCS#1/PKCS#8/EC, encrypted PKCS#8 and legacy PEM encryption | aligned (NET-06) |
| T4 | Client certificate re-read when the files change (`CLAUDE_CODE_DISABLE_MTLS_RELOAD_ON_STALE_CONNECTION` opts out) | strings | n/a | re-read on change, used from the next connection; with `CLAUDE_CODE_DISABLE_MTLS_RELOAD_ON_STALE_CONNECTION` (or `SXH_…`) the pair read first is kept | aligned since 2026-12-25 (OWN-120). Claude Code 2.1.337 `YWo` (near byte 146972104): `if(!CLAUDE_CODE_CLIENT_CERT \|\| CLAUDE_CODE_DISABLE_MTLS_RELOAD_ON_STALE_CONNECTION) return {attempted:false}`; else it reads the files again (`C_e`), rebuilds the client when they changed (`Stale connection — reloaded rotated mTLS client material`) and the request is sent once more; called on a stale connection and on a server's 400 page for a missing or refused client certificate (error kind `client_certificate`). sxh re-reads when a file's time changed, at each new connection, so it needs no stale-connection trigger; the variable freezes the pair (internal/netx/tls.go clientCerts.noReload, settings.go EnvDisableMTLSReload; TestMutualTLS) |
| T5 | `NODE_TLS_REJECT_UNAUTHORIZED=0` turns verification off | Node runtime; strings | not supported | same (and `SXH_TLS_REJECT_UNAUTHORIZED=0`), logged as a warning | aligned |
| T6 | Certificate errors are not retried | strings: "(SSL error)" path skips retry | retried like other connection errors | not retried | aligned (NET-09) |

### Model API requests

| # | Claude Code behaviour | Evidence | sxh before | sxh after | Status |
|---|---|---|---|---|---|
| A1 | `API_TIMEOUT_MS` (default 600000 = 10 min) bounds the wait for a response | strings: "the limit in force (600000 by default)", "set API_TIMEOUT_MS above" | provider `timeout` bounded the whole stream, no default | header timeout from `API_TIMEOUT_MS` (or `SXH_API_TIMEOUT`, provider `timeout`, `network.api_timeout`), default 10 min, `0` = none; the error tells the user to raise `API_TIMEOUT_MS` | aligned (NET-11; live G) |
| A2 | Stream idle watchdog: `CLAUDE_STREAM_IDLE_TIMEOUT_MS` (raised to at least 5 min, no upper cap in 2.1.337), `API_FORCE_IDLE_TIMEOUT=0` removes it | 2.1.337: the value is floored at 300000 ms and never capped; "API_FORCE_IDLE_TIMEOUT=0 removes this limit" | none | same, default 5 min, `network.stream_idle_timeout` | aligned (NET-12, TestResolveTimeouts): floored at 5 min, not capped (2026-12-08) |
| A3 | Retries: `CLAUDE_CODE_MAX_RETRIES` (default 10, clamped to 15), backoff 500 ms × 2ⁿ up to 32 s plus up to 25% jitter | strings: `pFi=10`, `U2r=15`, "CLAUDE_CODE_MAX_RETRIES= … clamped to" | 2 retries, fixed 300 ms backoff | same schedule (`network.max_retries`, `SXH_MAX_RETRIES`) | aligned (NET-07, NET-08, NET-10; live G: 2 attempts with `CLAUDE_CODE_MAX_RETRIES=1`) |
| A4 | `Retry-After` / `retry-after-ms` honoured; a wait over 60 s fails the request | strings: `retry-after-ms`, `R$o=60000` | `Retry-After` seconds only | both headers, 60 s limit | aligned (TestParseRetryAfter, NET-07) |
| A5 | `x-should-retry: true/false` decides; 408, 409, 429, 5xx and connection errors retryable | strings: `x-should-retry` | 429/5xx only | same classification | aligned (NET-09) |
| A6 | Overloaded (529) backoff: `CLAUDE_CODE_OVERLOADED_RETRY_BASE_DELAY_MS`, `_MAX_DELAY_MS` | strings | n/a | read | aligned (NET-08) |
| A7 | Every request carries a client request id (`x-client-request-id`), shown in API errors ("API error x-client-request-id=… (give this to the API team …)") | strings | none | `X-Client-Request-Id` (UUIDv4) on every model request; included in provider errors | aligned (TestClassifyResponseTable, TestSendHeaderTimeout; live: `reqid=` in proxy log) |
| A8 | `ANTHROPIC_CUSTOM_HEADERS`: `Name: Value` lines added to API requests | docs; strings | per-provider `custom_headers_env` only | also applied automatically to `anthropic` providers that set no `custom_headers_env` | aligned (NET-13) |
| A9 | `ANTHROPIC_BASE_URL`, `ANTHROPIC_API_KEY` | docs | not read | fill unset `base_url` / `api_key_env` of `anthropic` providers (the key is referenced by name, never copied into the configuration) | aligned (NET-13) |
| A10 | `CLAUDE_CODE_DISABLE_RESPONSE_COMPRESSION` | strings | n/a | read (`SXH_DISABLE_RESPONSE_COMPRESSION` too) | aligned (TestDisableResponseCompression) |
| A11 | User-Agent `claude-cli/<version> (external, cli)` | strings: `claude-cli/`, ` (external, ` | Go default | `sxh/<version> (external, daemon)` | by design: sxh does not impersonate Claude Code; the shape matches so gateways that log it see the same structure (live: `ua="sxh/0.1.0 (external, daemon)"`) |
| A12 | `ANTHROPIC_AUTH_TOKEN` (Bearer), Bedrock/Vertex/Foundry variables | docs | not read | not read | out of scope here (authentication and providers, not network transport): use `header_env: {"Authorization": …}` |

### Settings and switches

| # | Claude Code behaviour | Evidence | sxh before | sxh after | Status |
|---|---|---|---|---|---|
| S1 | `env` in settings files is applied to Claude Code's own process at start-up (user < project < local < command line < managed, every file over the launch environment), so proxy/CA/timeout/key variables there govern its API traffic; a project's `.claude/settings.json` applies to that project (subject to trust and to organization rules that can drop provider/proxy/certificate variables from repository files) | docs (settings precedence, settings `env`); strings: env allow-lists of network keys (`ALt`, `G` sets), "Ignoring … from .claude/settings.json: your organization's settings apply to this session …" | settings `env` reached shell commands only | network variables (`netx.SettingsEnvKeys`) of the user and managed files (Claude Code's and sxh's) are set in the daemon's environment at start (NET-14). Project files apply per session (NET-23): each session's requests (model calls, discovery, MCP HTTP/SSE and OAuth) use the daemon's environment overlaid by claude-user < user < claude-project < project < claude-local < local < profile/flag < claude-managed < managed (`settings.Snapshot.EnvLayers`; Claude Code's files give network variables only, sxh's files their whole `env`), carried in the request context; networks are cached by settings fingerprint and rebuilt when the files change; the process environment is never changed | aligned (NET-14, NET-23; live D, E, H). sxh does not implement Claude Code's organization/host rules that ignore repository-set provider or proxy variables |
| S2 | `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`, `DISABLE_TELEMETRY`, `DO_NOT_TRACK`, `DISABLE_ERROR_REPORTING`, `DISABLE_AUTOUPDATER`, `DISABLE_BUG_COMMAND` turn off telemetry, error reporting, update checks, feedback, publishing | docs; strings | variables ignored | accepted (also from settings `env`); there is nothing for them to turn off | aligned by construction: sxh sends no telemetry, error reports, update checks or feedback. Its only outbound traffic is the model API, model discovery (opt-in per provider, `discover_models`), MCP servers the user configured, and sandboxed commands' allowed hosts |
| S3 | OpenTelemetry export (`CLAUDE_CODE_ENABLE_TELEMETRY`, `OTEL_*`) | docs | none | none; the daemon serves Prometheus `/metrics` on its own HTTP transport instead | by design |

### Other outbound callers

| # | Claude Code behaviour | Evidence | sxh before | sxh after | Status |
|---|---|---|---|---|---|
| O1 | One HTTP stack for everything (API, MCP, OAuth, WebFetch) honouring the settings above | docs | providers used their own `http.Client`s; MCP used Go defaults | model providers, model discovery, MCP HTTP and SSE, MCP OAuth (discovery, registration, token) all use `netx` | aligned |
| O2 | `MCP_TIMEOUT` (server start-up, ms; default 30 s), `MCP_TOOL_TIMEOUT` (one call, ms, at least 1 s) | strings: `da(e)` = per-server `timeout` ?? `MCP_TOOL_TIMEOUT` ?? default, clamped ≥ 1000 | 15 s start-up, not read | read (and `SXH_MCP_STARTUP_TIMEOUT`, `SXH_MCP_CALL_TIMEOUT`); start-up default 30 s | aligned (NET-16) |
| O3 | Default MCP tool-call timeout ≈ 27.8 h (`1e8` ms); per-server `timeout` field | strings | 120 s | 120 s, then the call moves to the background (`mcp.auto_background`, `mcp.background_timeout` 30 min) | differs by design: sxh backgrounds long MCP calls instead of blocking the turn. The per-server `timeout` field is not supported yet (open item) |
| O4 | `MCP_OAUTH_CALLBACK_PORT` fixes the OAuth redirect port | strings | random port (fixed only through the Go API) | read (and `SXH_MCP_OAUTH_CALLBACK_PORT`); listener on `127.0.0.1` | aligned (NET-15) |
| O5 | OAuth credentials never sent to a non-https token endpoint (loopback excepted) | strings: "Refusing to send credential over non-https token endpoint" | no check | same rule | aligned (NET-15) |
| O6 | WebFetch / WebSearch tools use the same proxy settings | docs | no such tools | no such tools | n/a: sxh has no web tools; shell commands reach the web with the derived proxy environment (O7) |
| O7 | Shell commands inherit the proxy and get derived variables for other tools (Yarn, npm, global-agent, Electron, Docker, gcloud, fsspec, JVM), `CLAUDE_CODE_HTTP(S)_PROXY` as last resort | strings: `RAi(e)` (`YARN_HTTP_PROXY`, `npm_config_proxy`, `GLOBAL_AGENT_*`, …) | inherited only | same derived set; variables the command already has are kept | aligned (NET-17) |
| O8 | Sandboxed commands: proxy env (`HTTP(S)_PROXY`, `ALL_PROXY`, `GRPC_PROXY`, SOCKS for FTP/rsync, Docker, gcloud, `NO_PROXY` for loopback and private ranges, `GIT_SSH_COMMAND` through CONNECT); the sandbox proxy chains through the corporate proxy | strings (sandbox runtime) | HTTP proxy only, direct upstream | same environment; HTTP, CONNECT and SOCKS5 on one listener; allowed connections go through `HTTPS_PROXY` unless `NO_PROXY` matches | aligned (NET-18 to NET-21) |

### SXH_ names of Claude Code's variables

Every Claude Code variable sxh reads or sets has an `SXH_` equivalent
(`CLAUDE_CODE_X` and `CLAUDE_X` → `SXH_X`, `ANTHROPIC_X` →
`SXH_ANTHROPIC_X`), resolved in one place (`internal/envx`); the `SXH_`
name wins when both are set, a project layer that sets either name
overrides a lower layer's, and variables set for child processes carry
both names (NET-22). Networking pairs:

| SXH name | Claude Code name |
|---|---|
| `SXH_ANTHROPIC_API_KEY` | `ANTHROPIC_API_KEY` |
| `SXH_ANTHROPIC_BASE_URL` | `ANTHROPIC_BASE_URL` |
| `SXH_ANTHROPIC_CUSTOM_HEADERS` | `ANTHROPIC_CUSTOM_HEADERS` |
| `SXH_MAX_RETRIES` | `CLAUDE_CODE_MAX_RETRIES` |
| `SXH_OVERLOADED_RETRY_BASE_DELAY_MS` | `CLAUDE_CODE_OVERLOADED_RETRY_BASE_DELAY_MS` |
| `SXH_OVERLOADED_RETRY_MAX_DELAY_MS` | `CLAUDE_CODE_OVERLOADED_RETRY_MAX_DELAY_MS` |
| `SXH_STREAM_IDLE_TIMEOUT_MS` | `CLAUDE_STREAM_IDLE_TIMEOUT_MS` |
| `SXH_DISABLE_RESPONSE_COMPRESSION` | `CLAUDE_CODE_DISABLE_RESPONSE_COMPRESSION` |
| `SXH_DISABLE_NONESSENTIAL_TRAFFIC` | `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC` |
| `SXH_HTTPS_PROXY` | `CLAUDE_CODE_HTTPS_PROXY` |
| `SXH_HTTP_PROXY` | `CLAUDE_CODE_HTTP_PROXY` |
| `SXH_CERT_STORE` | `CLAUDE_CODE_CERT_STORE` |
| `SXH_CLIENT_CERT` | `CLAUDE_CODE_CLIENT_CERT` |
| `SXH_CLIENT_KEY` | `CLAUDE_CODE_CLIENT_KEY` |
| `SXH_CLIENT_KEY_PASSPHRASE` | `CLAUDE_CODE_CLIENT_KEY_PASSPHRASE` |
| `SXH_CONFIG_DIR` | `CLAUDE_CONFIG_DIR` |

The full table (agents, hooks, variables set for children) is in
[configuration.md](../configuration.md#environment-variables-shared-with-claude-code).

## sxh's own listeners

| Listener | Bind | Authentication | Claude Code counterpart |
|---|---|---|---|
| HTTP + WebSocket transport (`http.enabled`) | off by default; `127.0.0.1:7600` | bearer token (generated `<data_dir>/http.token`, mode 0600, or `auth.tokens`); Host and Origin checks; a non-loopback `listen` requires `auth.tokens`, `insecure_no_auth` is refused there | none (Claude Code has no inbound API); by design |
| MCP OAuth callback | `127.0.0.1`, port from `MCP_OAUTH_CALLBACK_PORT` or random, only while an authorization runs | `state` parameter checked | same (`localhost` redirect) |
| Sandbox proxy | Unix socket bridged to `127.0.0.1:<random>` inside the sandbox | reachable only by sandboxed commands; allow/deny lists | same design (sandbox runtime proxy) |

The `pkg/client` SDK talks to sxh's own daemon. It uses Go's default
transport, which never proxies loopback addresses, so a corporate proxy
does not capture daemon traffic.

## Live check (2026-12-05)

Setup: `sxh-daemon` built from this branch, provider `openai` at
`http://localhost:4000/v1`, model `gpt-6-luna`, dummy key; a logging
forward/CONNECT proxy on `127.0.0.1:18080`; one turn ("Reply with exactly
the word PONG.") per case, fresh `HOME` per case. Script:
`/tmp/netlive/run.sh` and `cases.sh` (not committed).

| Case | Environment | Proxy saw | Turn |
|---|---|---|---|
| A | `HTTP_PROXY=http://127.0.0.1:18080` | `POST http://localhost:4000/v1/chat/completions`, `ua="sxh/0.1.0 (external, daemon)"`, `reqid=94d88059-…` | completed, 6 output tokens |
| B | A + `NO_PROXY=localhost` | nothing (direct) | completed |
| C | `https_proxy=http://u:secret@127.0.0.1:18080`, `HTTPS_PROXY=http://127.0.0.1:1` | the request, `proxyauth=true` (lower case wins; log shows `http://u:xxxxx@127.0.0.1:18080`, `proxy_source=https_proxy`) | completed |
| D | no variables; `~/.claude/settings.json` `{"env":{"HTTP_PROXY":"http://127.0.0.1:18080"}}` | the request; daemon log `network variable from settings env name=HTTP_PROXY source=claude-user` | completed |
| E | D + `"NO_PROXY":"*"` in the same file | nothing | completed |
| F | `HTTP_PROXY=socks5://127.0.0.1:1080` | — | daemon refuses to start: `HTTP_PROXY: socks5 proxies are not supported (Claude Code does not support SOCKS proxies either); use an http:// or https:// proxy` |
| G | A + `API_TIMEOUT_MS=1`, `CLAUDE_CODE_MAX_RETRIES=1` | one request (the first attempt timed out before connecting) | failed after 2 attempts: `timeout: no response headers within 1ms (raise API_TIMEOUT_MS or the provider's timeout)` |
| H | none for the daemon; three workspaces in one daemon: `wsA/.sxh/settings.json` `{"env":{"HTTP_PROXY":"http://127.0.0.1:18081","GW_KEY":"…"}}`, `wsB/.claude/settings.json` `{"env":{"http_proxy":"http://127.0.0.1:18082","SXH_MAX_RETRIES":"0"}}`, `wsC` without settings (branch `worktree-agent-envalias`, 2026-12-05; script `/tmp/envlive/run.sh`, not committed) | proxy 18081: wsA's `POST http://localhost:4000/v1/chat/completions` only; proxy 18082: wsB's only; wsC direct (neither proxy saw it) | all three completed (`PONG`) |

## Still different

- O3: default MCP tool-call timeout (120 s + background vs ≈ 27.8 h) and
  the per-server MCP `timeout` field.
- T2: `CLAUDE_CODE_CERT_STORE=bundled` uses the system store.
- A11: User-Agent names sxh.
- P12: no proxy-auth helper (`CLAUDE_CODE_ENABLE_PROXY_AUTH_HELPER`).
- S1: Claude Code's organization and host rules that ignore provider,
  proxy and certificate variables set by a repository's settings are not
  implemented: a trusted project's files always apply.
