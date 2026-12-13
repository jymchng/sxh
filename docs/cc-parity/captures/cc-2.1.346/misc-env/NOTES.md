# Environment variables new in 2.1.340 and 2.1.341 (16:108)

- `args-from-env.json`: `claude --args-from-env` with
  `CLAUDE_CODE_ARGS_FROM_ENV='["-p","say hi from env"]'` runs as
  `claude -p "say hi from env"`. Arguments after the flag follow the list
  (`--args-from-env --model claude-zzz` sent model claude-zzz). The flag
  counts only as the first argument: later on the line it is
  `error: unknown option '--args-from-env'`. The variable without the
  flag does nothing. A value that is not a JSON list of strings (or no
  value): standard error "Error: --args-from-env was given, but
  CLAUDE_CODE_ARGS_FROM_ENV does not hold a JSON list of strings. Nothing
  was started. The program that starts Claude Code must set both.", exit
  status 1.
- `zstd-request-bodies.json`: `CLAUDE_CODE_ZSTD_REQUEST_BODIES=1`: the
  request is the same as without it (no `Content-Encoding`, a JSON body).
  `CLAUDE_CODE_OPENING_SYSTEM_TURN_IN_SYSTEM=1` and
  `CLAUDE_CODE_FORK_EACH_MESSAGE=1` also left the request of a `-p` call
  unchanged (same keys, same system blocks, same messages).
- `CLAUDE_CODE_STREAM_SUBAGENT_TOOL_INPUT`,
  `CLAUDE_CODE_ENABLE_BG_SHELL_PRESSURE_REAP` and `SESSION_OWNER`
  (`CLAUDE_CODE_SESSION_OWNER`) are names in the binary only: no text, no
  documentation and no changelog line says what they do.
