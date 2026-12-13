# Claude Code 2.1.346: `claude --bg` with an option it refuses (OWN-050)

Probe of 2026-12-13 (gap wave 2, package D): Claude Code 2.1.346, a
scratch HOME copied from the start template, the parity stub with a dummy
key. The screens were read in tmux and recorded here as text (no raw
screen files: they held session ids); `<id>` is the 8-character job id.

- `claude --bg --hard-fail hello` prints `Starting background service…`,
  then `backgrounded · <id>` and the four command rows, exit 0. Same with
  `-m x`, `--nested-model-access`, `--nested-model-call-budget 5`
  (intent `hello`).
- `jobs/<id>/state.json`: `state "failed"`, `detail "exit 1 before init —
  error: unknown option '--hard-fail'"`, `tempo "idle"`, template bg,
  `intent "hello"`, no name.
- `claude agents --json` leaves it out; `claude agents --json --all`
  lists `{id, cwd, kind "background", startedAt, sessionId, name "hello",
  state "failed"}`, without `pid` or `status`.
- `claude logs <id>`: `Couldn't read logs for <id> — session not found —
  it may have already ended`, exit 1 (with the service down: `… —
  connect ENOENT …`).
- `claude attach <id>`: `Session <id> can't start — exit 1 before init —
  error: unknown option '--hard-fail'`, exit 1.
- `claude stop <id>`: `stopped <id>`; the state stays failed.
- Agents view: header `1 completed`, group Completed, row
  `∙ hello   exit 1 before init — error: unknown option '--hard-fail'   1s`
  (∙ in colour 211, the detail in 246). Enter relaunches the job and runs
  its prompt `hello`.
- `claude --bg` without a prompt: `backgrounded · <id> (idle — send a
  prompt to start)`.

sxh: cmd/sxh/fleetflags.go (bgStartFailure, backgroundStartFailed),
feature `session_start_error` (docs/protocol/agents.md §3.5).
