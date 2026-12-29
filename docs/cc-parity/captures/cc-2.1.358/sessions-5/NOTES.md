# Sessions, fifth round (OWN-122)

Claude Code 2.1.358, 2026-12-28, in tmux on a private socket, offline: an
isolated home and `CLAUDE_CONFIG_DIR`, a dummy API key,
`ANTHROPIC_BASE_URL` on the parity stub (`tests/parity/cmd/parity-stub`)
and `HTTPS_PROXY` on a closed port. Screens are `tmux capture-pane -p`,
trailing spaces removed, empty rows squeezed, the scratch path replaced by
a placeholder of the same length. sxh ran beside it with the same keys;
the facts are in `docs/cc-parity/knowledge/06-agents-and-background.md`,
"Fifth round, sessions (OWN-122)".

The stub answers at once with `OK.`, except requests that carry tools and
whose last message has `zwait` (70 s), `zlong` (10 min) or `ztool` (a
`Read` call after 25 s, the answer 40 s later).

| File | What |
|---|---|
| `view-after-visit-80.txt` | A session started with `--permission-mode default`, one prompt, ← (the agents view); `claude --bg "hello five"` from a shell; Enter on its row (auto mode), ←; then `hello seven` typed in the view. 80×34. |
| `view-after-visit-60.txt` | The same view at 60 columns. |
| `job-states.txt` | Fields of the three jobs' `~/.claude/jobs/<short>/state.json` then: the session moved with ← (`template: bg`, the flags of its start), the `--bg` job (no flags) and the task typed in the view (`template: claude`, `--agent claude --permission-mode default`). |

Not kept as files (read from the screen during the runs, quoted in the
knowledge file): the order under Working after a turn's end and after a
tool call, the spinner over 5 minutes, the ages sampled each second, the
bypass and don't-ask views (run with `IS_SANDBOX=1`, as Claude Code
refuses bypass mode for root otherwise), Ctrl+X twice on the `Needs
input` header.
