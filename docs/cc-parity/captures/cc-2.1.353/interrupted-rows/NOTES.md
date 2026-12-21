# Rows of calls that did not run (Claude Code 2.1.353)

Made 2026-12-21 by implementer d2, offline: `env -i`, scratch HOME and CLAUDE_CONFIG_DIR, dummy API key,
ANTHROPIC_BASE_URL on tests/parity's stub with `../tool-call-markers/p12.json`,
CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1, dead HTTPS_PROXY, tmux 120x45 on a private socket, user settings
`{"permissions":{"defaultMode":"default","allow":["Bash"]}}`. The folder shows as `~/proj`.

- `no-then-skipped-2.1.353.txt`: one reply with Bash `sleep 8`, Write `three.txt`, Bash `touch two.txt`; `No`
  (option 3) at the Write prompt. Screen: `Ran 1 shell command`; `● Write(three.txt)` / `⎿  Rejected write to
  three.txt` and its content; `Did not run 1 call` / `⎿  $ touch two.txt` / `⎿  Interrupted · What should
  Claude do instead?`. The skipped call's result text (`[Tool call skipped: …`) is not shown.
- Esc while the first call runs: `../tool-call-markers/p1-screen.txt` (`No result recorded for 1 call` for the
  running call, `Rejected write to three.txt`, `Did not run 1 call` for the one that had not started).
