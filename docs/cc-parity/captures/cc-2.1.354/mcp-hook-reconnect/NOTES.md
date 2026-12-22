# mcp_tool hooks and MCP calls when the server is lost (OWN-105, 2026-12-22)

Made offline: `env -i`, a new `HOME` and `CLAUDE_CONFIG_DIR`, a dummy API
key, `ANTHROPIC_BASE_URL` on the local parity stub (`tests/parity/stub`),
`HTTPS_PROXY` on a dead port, no login, `ENABLE_TOOL_SEARCH=false`.
Command: `claude -p "say hi" --model claude-opus-5-5 --settings … --mcp-config …
--output-format stream-json --verbose --debug-file …`. The stub makes the
model call Bash (`echo ranN`) or the MCP tool four times, one call per
request. `server.py` is the MCP server: `http PORT LOG MODE` or
`stdio LOG MODE`; its first lines list the modes. The hook is
`{"type":"mcp_tool","server":"hk","tool":"check"}` on PreToolUse `Bash`,
its tool answers "deny".

- `results.txt`: every case, 2.1.354 (some 2.1.353), sxh v0.1.112
  ("before") and the fixed sxh ("after"). Names are
  transport-mode-onFailure-caller. Several values: the runs differed.
- `debug-expire.txt`, `debug-drop.txt`: the hook and server lines of
  2.1.354's debug log for a forgotten session and for a server that cuts
  every call.

Read from them:

- Forgotten session (`expire`, `badreq` with status 400, `gexpire` with a
  GET stream, `always404`): reconnect at once, one more call.
  `par404`: two hooks at once, one refused with 404 while the server runs
  the other: both are called again.
- Cut call (`drop`, `droponce`, `restart` = cut and session forgotten),
  refused connection (`down` for good, `downN` for N seconds), stdio exit
  during the call (`exit`, `exitonce`): one call per hook. After the
  third failure in a row Claude Code closes the connection and connects
  again.
- stdio exit after the answer (`after`): started again for the next call.
- `ssecut`, `ssecutonce`, `sserestart` (an event stream that ends without
  the answer): the hook waits; the run was stopped after 75 s.
- Model's calls to `expire`: the refused call is repeated. In some runs
  the repeated call was closed under by the refusal of the tools/list
  sent at the same time, and then read "connection closed before the tool
  call was answered"; that is this server's doing (it forgets the session
  after every answer).

Not reached: the reason `its connection dropped` for a second call (in
the string table beside `its session expired`), and a remote HTTPS
server that refuses connections (changelog of 2.1.354).
