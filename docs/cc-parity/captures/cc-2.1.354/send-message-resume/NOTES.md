# SendMessage to a finished subagent (OWN-112)

2026-12-22, Claude Code 2.1.354, offline: `env -i`, a new `HOME` and
`CLAUDE_CONFIG_DIR`, a dummy API key, `ANTHROPIC_BASE_URL` on the parity
stub (`tests/parity/stub`), `HTTPS_PROXY` on a dead port, no login. The
home path is a same-length placeholder. In `requests.txt`, `---` starts a
request (number, HTTP status), `u`/`a`/`s` is the role, `T:` a text, `U:`
a tool call, `R:` a tool result (`R!:` an error).

The model runs a subagent and then sends it a message. `idstub.py` is a
proxy before the stub that puts the agent's id into the scripted call,
`scripts.py` writes the scripts. `requests.txt` has the last request of each
run.

- `sm1` (a named agent), `ism1`, `psm1`: the first run was in the
  foreground (`run_in_background: false`), in stream-json and in plain print
  mode; `ism2`: in the background; `tsm*`: the terminal, where every agent
  runs in the background. In all of them the call answers at once
  (`{"success":true,"message":"Resuming agent <name>",…}`) and the agent
  reports by a notification. An earlier note said that a foreground agent is
  waited for; that run had the variable below set.
- With `CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1` (`dsm*` stream-json, `dt1`
  terminal) the call waits: `{"success":true,"message":"Resumed agent. Its
  final report follows this JSON, framed by the harness."}`, then the notes
  and the framed report, without `agentId` and `<usage>`. An empty report
  (`dsm8`) reads `(no text output)`. Two calls in one response (`dsm6`) each
  get a report.
- The resumed run fails (`dsm5`, HTTP 400): no error result, but
  `{"success":false,"message":"Agent \"<id>\" was resumed but failed while
  running: Agent terminated early due to an API error: …","delivery":
  "unconfirmed"}`.
- Esc while it waits (`dt1`): the call is refused as any running call is, and
  the agent is `stopped`.

Not measured: a resumed run that fails after it wrote something.
