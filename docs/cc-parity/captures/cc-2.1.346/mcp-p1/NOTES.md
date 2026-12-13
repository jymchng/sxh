# MCP probes for gap-wave package P1 (Claude Code 2.1.346)

Taken 2026-12-13 with the binary 2.1.346 (and 2.1.341 for comparison), a
throw-away config directory copied from the onboarded template, a recording
Anthropic Messages stub that scripts the tool calls, and a small stdio MCP
test server (newline JSON-RPC, protocol 2025-11-25 after `server/discover`
is refused). Print-mode runs used
`-p --output-format stream-json --verbose --mcp-config <file> --strict-mcp-config --dangerously-skip-permissions`;
interactive runs used tmux with `--allowedTools mcp__probe WaitForMcpServers`.

Scrubbing: session ids are `00000000-0000-0000-0000-000000000000`, the run
directory is `/tmp/probe/runs/<run>`, long tool outputs are cut and marked
`[... N characters left out of this capture ...]` (the lengths in the
headers are the real ones). No home path, host name, key or e-mail is in
the files.

The server's text is lines of 54 characters, about 4 characters per token.
The stub's `count_tokens` answers characters / 4.

## Files

| File | What it shows |
|---|---|
| `waitformcpservers-tool.json` | The `WaitForMcpServers` definition as sent in `tools` (print mode, tool search off, server pending). |
| `waitformcpservers-interactive.txt` | Interactive TUI with a server still connecting: the tool is not in `tools`, with tool search off or on; the two error texts when the model calls it anyway. |
| `print-wait.txt` | `-p` start-up: when the first request goes out relative to the server's connection, for several delays and `MCP_TIMEOUT` values. |
| `foreground-results.txt` | `tool_result` content for outputs of 45,000 to 500,001 characters, with and without `_meta["anthropic/maxResultSizeChars"]`. |
| `background-results.txt` | The task notification of an MCP call that moved to the background, for outputs of 900 to 520,000 characters; two 2.1.341 runs for comparison. |
| `large-response-warning.txt` | The TUI's "Large MCP response" line (transcript view). |
| `relist.txt` | Every request the server received and the MCP tools of every model request, for servers with and without `tools.listChanged`, on 2.1.346 and 2.1.341. |

## Findings

### WaitForMcpServers (08:48)

- Print mode, tool search off (`ENABLE_TOOL_SEARCH=false`), server still
  pending when the request is built: `WaitForMcpServers` is in `tools`
  (run `d_slow20_to5`, one observation: the state is a race in print mode,
  see below). Its description and schema are in
  `waitformcpservers-tool.json`.
- Tool search on (the default, also with this non-Anthropic base URL): the
  tool is never in `tools`. A call gets
  `<tool_use_error>Error: No such tool available: WaitForMcpServers. WaitForMcpServers is disabled for this session, in subagents as well as here.</tool_use_error>`.
- Interactive TUI, tool search off, server pending for 45 s, two turns: the
  tool is **not** in `tools` either. A call gets
  `<tool_use_error>Error: No such tool available: WaitForMcpServers. WaitForMcpServers is not among the tools available here. Continue with the tools you have.</tool_use_error>`.
  The different wording says the tool is enabled but not in this tool pool.
  Why the interactive pool leaves it out was not determined.
- Once no server is pending (connected or failed) the tool is not in
  `tools` in print mode (runs `d_slow45`, `pw_*`: same "disabled for this
  session" error).
- 2.1.337 code (same strings in 2.1.346): `isEnabled` is false when tool
  search is on for the model; otherwise true while a server is pending or
  once the tool was declared in a main-thread request. The pool adds it
  only when it holds no ToolSearch tool. The call waits at most 5,000 ms,
  polling every 50 ms; `maxResultSizeChars` 10,000.

### Print-mode wait for pending servers (09:208)

- `-p` holds the first turn until every `--mcp-config` server has
  connected or failed: 8 s server, first request after the connection;
  45 s server with the default `MCP_TIMEOUT`, first request after
  `Connection failed ... (CONNECT_TIMEOUT)` at 30 s, no MCP tools, status
  `failed`; 45 s server with `MCP_TIMEOUT=60000`, first request after the
  connection at 46 s, tools present.
- With `MCP_TIMEOUT=5000` and a 20 s server the turn starts about when the
  5 s connection timeout fires. In one run of eight the request was built
  just before the failure (status `pending`, `WaitForMcpServers` offered);
  in the others just after (status `failed`). So the wait and the
  connection timeout are the same length (`MCP_TIMEOUT`).
- `MCP_CONNECTION_NONBLOCKING=true` and a per-server `"timeout"` key did
  not change this.

### Output size (08:54, D346-37)

Foreground call (`foreground-results.txt`):

| Output | No `_meta` | `anthropic/maxResultSizeChars` = M |
|---|---|---|
| up to 50,000 characters | whole | whole |
| 50,001 characters and more, up to the token cap | `<persisted-output>` with `Preview (first 2KB):`, file `<project>/<session>/tool-results/<tool_use_id>.txt` | whole up to min(M, 500,000) characters, the 25,000-token cap not applied |
| over `MAX_MCP_OUTPUT_TOKENS` (25,000 tokens; 120,000 characters here) | `Error: result (120,000 characters across 2,143 lines) exceeds maximum allowed tokens. Output has been saved to <project>/<session>/tool-results/mcp-<server>-<tool>-<ms>-<6 chars>.txt.` and the reading instructions | n/a |
| over min(M, 500,000) | n/a | `<persisted-output>` as above (250,000 with M=200,000; 500,001 with M=900,000; 500,000 passes whole) |

Background call (`background-results.txt`; a call still running after
`CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS`, here with
`CLAUDE_AUTO_BACKGROUND_TASKS=1` because print mode does not move calls
otherwise). The result arrives in the `<task-notification>` under
`<result>`:

- up to the limit L (50,000 characters, or min(M, 500,000) with `_meta`):
  whole, when it is at most 100,000 characters;
- over L: the first 1,987 characters, then `… [truncated]` (2,000
  characters with the mark), a blank line, and
  `[The complete <N>-character output was saved to <project>/<session>/tool-results/mcp-task-result-<ms>-<6 chars>.txt; read or search it for the portion truncated above.]`;
- within L but over 100,000 characters (only possible with `_meta`): the
  `<result>` body is exactly 100,000 characters: the head, `… [truncated]`
  and the same note;
- without `_meta` and over the token cap (120,000 characters): the same
  `Error: result (...) exceeds maximum allowed tokens. Output has been saved to ...mcp-<server>-<tool>-<ms>-<6 chars>.txt.` text as in the foreground;
- 2.1.341 for comparison: 60,000 characters arrive whole; the 100,000 cut
  exists already, with the note ending `; use Read to retrieve the portion truncated above.]`.

The 10,000-token warning is a TUI line only, not sent to the model
(`large-response-warning.txt`): in the transcript view the result shows
`⎿  ⚠ Large MCP response (~11.3k tokens) · can fill context quickly` in
the warning colour above the output. 45,000 characters give 11.3k (length
/ 4); 30,000 characters give no line. 2.1.337 code: shown when the
estimate is over 10,000; an image counts 1,600 tokens. In the collapsed
view the calls read `Called probe 2 times` and the line is not shown.

16 MiB (bundle only, 2.1.337 code, strings present in 2.1.346): the cap is
16,777,216 bytes.

- stdio: more than that on stdout without a newline closes the connection
  with `wrote >16MB to stdout without a JSON-RPC message boundary. The server is likely writing logs or other non-protocol data to stdout instead of stderr. Disconnecting to prevent unbounded memory growth.`
  (`StdoutOverflowError`).
- HTTP and the claude.ai proxy: `sent a response larger than 16MB (counted after decompression), so Claude Code stopped reading it.`
  or `sent more than 16MB in one event of an event stream (no blank line ended it), so Claude Code stopped reading it.`
  (`HttpBodyOverflowError`); the request fails and the connection stays open.
- Not tested live.

### Re-listing tools (D346-22)

- 2.1.346 never polls `tools/list`: one call after `initialize`, none
  between turns, none after tool calls, for servers with
  `capabilities.tools` `{}`, `{listChanged:false}` or `{listChanged:true}`.
- The change: when a server that did **not** declare `tools.listChanged`
  (`{}` or `false`) sends `notifications/tools/list_changed`, 2.1.346 calls
  `tools/list` again and the next model request has the new tools
  (`Received tools/list_changed notification, refreshing tools` in the
  debug log). 2.1.341 ignores that notification: no `tools/list`, tools
  unchanged.
- With `listChanged:true` both versions re-list on the notification.

### MCP_SDK_GENERATION and the issuer check (08:50), bundle only

- `MCP_SDK_GENERATION` takes `v1` or `v2`; the default is `v2`. Another
  value logs `MCP_SDK_GENERATION=<value> is invalid; expected 'v1' or 'v2' — ignoring`.
  The debug log has `mcp runtime arm: v2 (source: default)` (seen live).
- `v1` logs `The v1 MCP client was selected, but this build has only the v2 client. It uses the older handshake and relaxed sign-in checks.`
  The v2 client still runs. With v1: the task extension is not declared,
  an `iss` mismatch in the authorization response is tolerated, and a
  token endpoint that is not https is allowed.
- Issuer check in v2: the `iss` parameter of the authorization response
  must equal the issuer of the authorization server's metadata; otherwise
  sign-in fails. With v1 it logs
  `Issuer mismatch in authorization response (expected <a>, received <b>). Sign-in continues: the selection of the v1 MCP client turns this check off.`
- The issuer in the discovered metadata is compared with the address it
  was fetched from, but only reported (telemetry
  `tengu_mcp_oauth_issuer_echo_mismatch`) unless the flag
  `tengu_mcp_issuer_strict_echo` is on (default off); then a cross-origin
  difference fails with
  `Issuer echo cross-origin mismatch (RFC 8414 §3.3): expected <a>, received <b>`.
- The exact text of the error for an `iss` mismatch in v2 was not read.
