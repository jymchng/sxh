# Calls placed after a wait, Claude Code 2.1.352 and 2.1.353 (D353-30)

Made 2026-12-21, offline, `claude -p --permission-mode bypassPermissions
--mcp-config <file> --output-format stream-json --verbose -- probe`
against tests/parity's stub.

- `slow.py`: a stdio MCP server that answers calls in threads and logs
  when each starts; tools `stamp` (returns at once), `wait` and
  `browser_wait_for` (sleep `s` seconds), all with `readOnlyHint`, and
  `act` (no hint).
- `pm.json`: one reply with `mcp__slow__stamp`, `mcp__slow__browser_wait_for {s: 3}`,
  `mcp__slow__stamp`. Start times (seconds): 2.1.353 `stamp` 0.000,
  `browser_wait_for` 0.000, second `stamp` 3.09; 2.1.352 all three within
  3 ms. With `wait` in place of `browser_wait_for`: all three within 4 ms
  in both versions. So the name decides, the wait starts beside the call
  before it, and only the calls after it are held.
- `ps.json`, `bash-sleep-353.txt` (2.1.353; results in the order they
  came, each `date +%s.%N`): step 1, a slow read-only pipeline, `sleep 1
  && date`, `date`: the last `date` printed 1.08 s before the one after
  the sleep, so `sleep 1 && date` holds nothing. Step 2, the slow
  pipeline, `sleep 1`, `date`, `date | cat; sleep 2`, `date`: the
  `sleep 1` answered first (before the slow call placed before it), the
  three calls after it ran only then, and the last `date` did not wait
  for `date | cat; sleep 2`. An earlier run: `date; sleep 1` followed by
  `date` ran both at once.
