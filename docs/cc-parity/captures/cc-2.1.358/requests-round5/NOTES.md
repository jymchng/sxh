# Requests area, round 5 (2026-12-29)

Claude Code 2.1.358, run isolated: its own HOME and CLAUDE_CONFIG_DIR, a
dummy ANTHROPIC_API_KEY, ANTHROPIC_BASE_URL on the parity stub
(tests/parity/stub) with a script of tool calls, the proxies on a dead
local port. `-p "probe go" --output-format stream-json --verbose
--allowedTools Bash mcp__probe__echo --mcp-config <one server "probe">`.
The private directory is written `<t>`.

- `mcp-reconnect.txt`: an MCP server over HTTP on a private local port
  (a small Python server: `server/discover`, `initialize`, `tools/list`,
  one tool `echo`; it logs each request with its time and can answer
  503 to its first N requests, or hold its first `initialize`).
  - A: 503 always; the model searches `probe`, then calls
    `mcp__probe__echo`.
  - B: 503 always; two direct calls at once after the start.
  - E: 503 always; calls and searches with sleeps between them: which
    of them make Claude Code try the server again, the waits it names
    (10 s, 20 s, 40 s) and its words.
  - F, G: 503 for the first four tries (the automatic ones), then the
    server works: the direct call runs in the same step (F), the search
    finds the tool (G).
  - J: `MCP_TIMEOUT=3000`, the first `initialize` held 12 s: the search
    connects again and waits for the connection.
  - K: a server started as a command whose `initialize` takes 8 s with
    `MCP_TIMEOUT=4000`: failed for the session, never tried again.
  - M: an HTTP server nothing listens at beside a command that does not
    exist: the notice with its two headings.
- `managed-rules.txt`: permission rules that cannot be read in a managed
  source. `CLAUDE_CODE_MANAGED_SETTINGS_PATH` on a scratch folder is not
  read by 2.1.358 (a deny rule on Bash there left Bash offered), so the
  managed tier was driven with `--managed-settings <json>`; `/etc` was
  never written. Each run: `-p "probe go" --managed-settings <json>`,
  the stub's script one `Write` of `<t>/ws/w.txt`; "the file was
  written" says whether the managed allow rule was in effect. N2 has no
  Write (an empty script).
- `print-refusals.txt`: taken from the full harness run of this round
  (`scripts/parity`, the scenarios of `tests/parity/scenarios`): the
  refused calls whose result text differed, which the generic known
  entries had covered.
- `auto-gateway.txt`: auto mode with the stub as the base URL. Claude
  Code's safety check runs on the server, the stub does not pass it
  through, so every action that needs it is refused, the Agent call
  included: what a subagent on an older model does in auto mode, and
  the other provider kinds, could not be seen this way.
