# `/goal`: the evaluator is told how many turns were worked (D352-33)

Claude Code 2.1.351, 2.1.352 and 2.1.353, offline: `env -i`, a new
`HOME` and `CLAUDE_CONFIG_DIR`, a dummy API key, `ANTHROPIC_BASE_URL` on
the local parity stub (`tests/parity/stub`), no login. Interactive
session in tmux; `/goal <condition>`; the stub answers the main model
with "Working on it." and the evaluator (the small fast model) with
`{"ok": false, "reason": "file not there yet"}`.

`evaluator-requests.txt` holds the last user block of every evaluator
request (the `ARGUMENTS:` JSON is cut: it holds session paths).

What it shows:

- 2.1.352 and 2.1.353 put a line between the question and the
  condition: `Turns worked since the goal was set: N. A limit such as
  "stop after 20 turns" is met only once this number reaches it,
  whatever the assistant says. Judge any other limit from the
  transcript.`
- N is 1 at the first check and one more at each check.
- The line is there also when the condition names no limit.
- 2.1.351 has no such line (its run in `goal3` sent none).
