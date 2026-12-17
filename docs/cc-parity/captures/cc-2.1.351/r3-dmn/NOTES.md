# r3-dmn probes (2026-12-17)

Claude Code 2.1.351 run offline (scratch HOME and CLAUDE_CONFIG_DIR, dummy
key, `tests/parity/cmd/parity-stub` as ANTHROPIC_BASE_URL, proxies to a dead
port); sxh built from `worktree-agent-r3-dmn` against the same stub. Paths
are scrubbed to `/home/user/probe`.

## `-p "/goal <condition>"` (found apart from D349-24)

Stub: the first evaluation answers not met ("done.txt does not exist yet"),
the second met; the model answers "Goal acknowledged; starting." and, after
the feedback, "Now done.txt exists.".

- `goal-p-cc-goal-text.txt` / `goal-p-sx-goal-text.txt`: text output is the
  final answer only (sxh's file also holds the stderr line "Starting
  sxh-daemon…").
- `goal-p-cc-goal-json.txt` / `goal-p-sx-goal-json.txt`: one result,
  `num_turns` 2 (the continuation counts), `result` the last answer.
- `goal-p-cc-goal-stream.jsonl` / `goal-p-sx-goal-stream.jsonl`: init, a
  synthetic assistant `Goal set: <condition>` with
  `local_command_run {command:"goal", args}` and
  `<local-command-stdout>` source, the model's answer, a synthetic user
  `Stop hook feedback:\n[<condition>]: <reason>` (`isSynthetic: true`), the
  next answer, one result.
- Local answers (both, success, `num_turns` 0): `/goal` alone "No goal set.
  Usage: `/goal <condition>`"; `/goal clear` "No goal set" or "Goal cleared:
  <condition>"; 4001 characters "Goal condition is limited to 4000
  characters (got 4001)"; with a goal "Goal active: <condition> (2
  turns)\nLast check: <reason>".
- `--max-turns 2` with the goal: the continuations count; CC ends
  `error_max_turns` with `num_turns` 3, exit 1; text mode prints "Error:
  Reached max turns (2)" on stdout without a newline, json/stream-json print
  nothing on stderr. sxh now does the same (also for tool-call turns and
  the budget limit, which sxh wrote to stderr before).
- Remaining: the model-visible text of the goal turn. CC sends the command
  tags, `Goal set: …` and "A session-scoped Stop hook is now active with
  condition: …"; the sxh daemon starts the goal with "Work toward this goal
  and stop when it is met: …" (TUI code parses that prefix). After a resume
  CC shows "(not yet evaluated)" (in-memory counters), sxh the durable count.

## `sxh plugin test` (found apart from D349-28)

`plugin-test/p1`: a plugin counting calls in a module variable and in
`$.state`; the test file has a top-level counter. CC: the file's top level
runs once and is shared by its tests; each test gets a freshly loaded
plugin, fresh `$.state` and none of the earlier tests' stubs; an event no
stub answers rejects with `HooksError: no implementation for tool.call …`
and no "the engine reported" row. `p2`: unanswered event texts. `p3`:
promise matcher texts ("Received promise rejected with TypeError: bad
thing", "… rejected with 42", "Received promise resolved with 7",
`expect(received).resolves.not.toBe()`). `cc-pN.txt` and `sx-pN.txt` are
identical once timings are removed.

Speed, 3000 such tests in one file (each calls a hook once): CC 109.8 s,
sxh 19.9 s (before: every test evaluated the whole file in a fresh host,
200–900 ms per test).

## D349-30 Monitor and the sandbox

Not observable in CC here: its sandbox is disabled (`socat` not installed).
Followed the changelog ("Fixed sandboxed Monitor tool commands always asking
for permission when `sandbox.autoAllowBashIfSandboxed` is on. They now follow
Bash's permission rules, and can still ask in a few cases") and the bundle
(the field "True when the command ran in the sandbox only because its
permission check relied on the sandbox"; `RunMonitorCommand: refused by the
sandbox policy`, "the sandbox that the check counted on is gone"): Claude
Code runs the model's Monitor command in the sandbox as Bash. Plugin
monitors stay unsandboxed ("Background watch scripts the host arms as
persistent Monitor tasks (unsandboxed, same trust tier as hooks)").
