# Print mode of Claude Code 2.1.354 (OWN-106, 2026-12-22)

Made offline as the other captures of 2.1.354: `env -i`, a new `HOME` and
`CLAUDE_CONFIG_DIR`, a dummy key, `ANTHROPIC_BASE_URL` on the local parity
stub (`tests/parity/stub`) with a script per case, `HTTPS_PROXY` on a dead
port. `claude -p "say hi" --model claude-opus-5-5 --permission-mode
bypassPermissions` unless the case says otherwise. Home path and host name
are same-length placeholders; ids, times, usage and cost are left out.

Each case has standard output, standard error and, per request to the
stub, the model, the tools and the messages not seen before (the first
notices are left out).

- `refusal-texts.txt`: the refusal text per model and category.
- `refusal-stream.txt`, `refusal-subagent.txt`, `refusal-tui.txt`: the
  `refusal` stop reason in the main conversation, in subagents and
  workflow agents, and in a terminal session.
- `structured-output.txt`, `structured-exhausted.txt`: `--json-schema`.
- `workflow-wait.txt`, `workflow-progress.txt`,
  `workflow-agent-schema.txt`, `workflow-agent-stop-hook.txt`: a dynamic
  workflow started by the reply; its progress lines; agents with a
  schema; a SubagentStop hook that blocks the agent once.
- `agent-tools.txt`: the tools of an `--agent` whose definition has
  `tools:` 1 `Read, Grep`; 2 `Read, Glob, Bash`; 3 `Bash`; 4 `Read`;
  5 `Grep, Glob`; 6 `WebFetch, Read`; 7 `Read, Agent`; and those of Explore
  and Plan in the foreground and background (the reply was a refusal).
- `skill-fork-tools.txt`: the tools of a forked skill and of the
  `/code-review` fork, both called with the Skill tool.
- `wakeup-texts.txt`: wkA `/loop check x` in 70 s, stop, stop;
  wkB `<<autonomous-loop-dynamic>>`, stop; wkC stop, "tick" in 70 s,
  "tock" in 80 s, stop; wkD "check x" in 5 s, stop; wkL and wkM the same
  from a typed `/loop`.
- `prompt-hook.txt`: UserPromptSubmit hooks: 1 a prompt hook answered
  `ok: false`; 2 `{"continue":false,"stopReason":"cmd stop"}`;
  3 `{"decision":"block","reason":"cmd block"}`; 4 exit 2 with "no way";
  5 `{"continue":false}`; 6 case 2 as a SessionStart hook (no effect).
  `prompt-hook-tui.txt`: cases 2 (hks) and 3 (hkb) in a terminal.
- `subagent-stream.txt`, `subagent-errors.txt`: the stream-json lines of
  foreground and background subagents.
- `unavailable-tools.txt`: calls of tools that are not offered.
- `api-errors.txt`: HTTP errors in stream-json, no retries.
- `fast-mode.txt`: `fastMode` and `/fast` in print mode.
- `unsaved-session-tui.txt`: `CLAUDE_CODE_SKIP_PROMPT_HISTORY=1` in a
  terminal, and Up after a prompt (nothing is recalled).
