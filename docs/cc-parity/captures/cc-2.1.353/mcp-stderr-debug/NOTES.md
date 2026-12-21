# A local MCP server's stderr in the debug log (changelog 2.1.353)

"Fixed the debug log missing stderr from connected local (stdio) MCP
servers". /debug's prompt now says: `For what a local MCP server printed,
grep for "Server stderr:" and read those lines.`

## How it was made

Offline, parity runner (`tests/parity`), `scenario.json`: `-p
--output-format stream-json --debug`, a project `.mcp.json` server
`errsrv` = `python3 -I stdio-server.py` (the path in the scenario is the
scratch copy's). The server prints one stderr line when it starts, two at
`initialize`, and at the tool call one whole line and `probe-stderr:
partial` with no line end. The model calls `mcp__errsrv__hello`.
`debug-log-errsrv-<version>.txt`: the lines of `~/.claude/debug/<session
id>.txt` that name the server (cut to 400 characters). `mcp-log-353.jsonl`:
the server's own log under `~/.cache/claude-cli-nodejs/<folder>/mcp-logs-errsrv/`.

## What they show

- Before the connection is up (both versions): one line at the connection,
  level ERROR, a JSON string holding everything printed so far:
  `<time> [ERROR] "MCP server \"errsrv\" Server stderr: probe-stderr: starting up\nprobe-stderr: initialize seen\nprobe-stderr: second line  with  spaces"`.
  The server's own log has it as `{"error":"Server stderr: …\n","event":"server_stderr","outputOffset":15,…}`.
- Once connected, 2.1.352 writes nothing more. 2.1.353 writes one debug
  line per stderr line: `<time> [DEBUG] MCP server "errsrv" Server stderr: probe-stderr: tool called`
  (no colon after the name, unlike the other `MCP server "errsrv": …`
  lines), and the unfinished last line when the server is stopped:
  `… Server stderr: probe-stderr: partial`. These lines are not in the
  server's own log.
