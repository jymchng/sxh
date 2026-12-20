# Claude Code 2.1.351: the first tools/list of an MCP server (D347-16), 2026-12-20

Offline probes (scratch HOME and config folder, dummy key, a local
Messages stub `apistub.py`, proxy to a dead port). The MCP test server
is `mcpsrv.py` (streamable HTTP; its modes are in its docstring). All
runs: print mode, `--mcp-config <file> --strict-mcp-config`,
`ENABLE_TOOL_SEARCH=false`. `probe-notes.txt` has the exact commands.
Files are `<program>-mcp-<mode>-<file>`: the server's log of what it
received (`mcp-server.jsonl`) and the client's debug log. Home path
scrubbed to `/home/sxh-user1`.

The first list answers `alpha`; later lists `alpha`, `beta`.

| Mode | The server | Claude Code 2.1.351 | sxh before |
|---|---|---|---|
| a1 | `list_changed` in the SSE answer of the first `tools/list`, before the result | 2 lists; the first request has alpha, beta | 1 list; alpha only |
| a2 | `list_changed` on the GET stream while the first list is held 800 ms | 2 lists; alpha, beta | 1 list; alpha |
| a0 | `list_changed` on the GET stream as it opens | 2 lists; alpha, beta | 1 list; alpha |
| a3 | `list_changed` in the SSE answer of `initialize`, before its result | 1 list; alpha | 1 list; alpha |
| b1 | first list: JSON body with the full Content-Length, half sent, socket closed | asks again on the same session after 250 ms; alpha, server connected | server failed; reconnect 1.1 s later, too late for the request |
| b2 | first list: SSE, half a `data:` line, socket closed | asks again once, about 1.0 s after the cut; alpha | waits out the 30 s start-up timeout |
| b3 | first list: SSE headers, then closed with no event | as b2 | as b2 |

Claude Code's log lines:

- a0-a2: `Refreshing tools for a tools/list_changed notification
  received before this handler was registered`; the second list follows
  the first answer at once (no fixed wait).
- b1: `tools/list failed (ECONNRESET…); retrying in 250ms`. With every
  list cut (b1x): 3 attempts (250 ms, 500 ms), `Closing transport (max
  consecutive terminal errors)`, `Failed to fetch tools: Connection
  closed`, then a reconnect (`reconnecting (attempt 1/5)`).
- b2, b3: `tools/list was cut off; asking again`; after the second
  answer `notifications/cancelled {requestId: 1, reason: "AbortError:
  The operation was aborted."}`. A second cut (b2x) is not retried:
  `Failed to fetch tools: Request timed out` 30 s after the first list;
  the server stays connected with no tools. The string is new in the
  2.1.347 bundle.
- Also: `server/discover` (id `server-discover-probe-1`, header
  `MCP-Protocol-Version: 2026-07-28`) before `initialize`; on -32601 it
  goes on with `initialize` 2025-11-25 (`protocolEra: legacy`), then
  opens the GET stream. No DELETE at exit in `-p`. `HTTP transport
  options` shows `timeoutMs: 60000`; `Starting connection with timeout
  of 30000ms`.

sxh now (internal/mcp/pool.go, client.go, http.go; test
internal/mcp/first_list_test.go TestPoolFirstToolsListAsClaudeCode): a
list_changed that comes while the first lists load makes that kind be
listed once more before the server counts as connected; a first list
that fails in transport is asked again after 250 ms and 500 ms; one
whose event stream ends without the answer is asked again once after
1 s and the first request cancelled with Claude Code's reason.

Not settled: why `sxh -p` printed `sxh: submit: sxh-daemon connection
lost` in the old b2 run while the daemon was alive (`sxh-mcp-b2-stderr.txt`).
