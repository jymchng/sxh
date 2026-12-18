# Claude Code 2.1.351 probes of the classa round (2026-12-18)

Offline probes: scratch HOME and CLAUDE_CONFIG_DIR, a dummy API key, the
parity stub (tests/parity/stub) as ANTHROPIC_BASE_URL, HTTPS_PROXY on a
dead port. Home paths are replaced by `/home/sxh-user1` (same length).

- `held-result.jsonl`: `claude -p "parity agent: delegate the look-around"
  --output-format stream-json --verbose` with the parity `agent` script and
  the subagent's reply held 2.5 s (`delay_ms: 2500`). The main turn's text
  comes first, then the subagent's text, task_updated,
  task_notification, background_tasks_changed, the notification turn's
  init and text, and only then both results: a turn that ends while a
  background agent runs has its result held until the next result (or the
  end of the run). sxh: cmd/sxh/headless.go `holdResult`; harness entry
  `c-agent-race`. With the subagent faster than the main turn (the
  harness runs) the first result comes right after the main text.
- `context-count-requests.jsonl`: the 25 `/v1/messages/count_tokens`
  requests of `/context` in `-p` (harness run slash/context-json; content
  cut to 80 characters): a baseline `foo`, each system prompt piece, the
  loaded tools together (11), the Skill tool alone, the conversation
  (`foo` while empty) in one concurrent batch, then each of the 11
  deferred tools alone. Betas claude-code, interleaved-thinking,
  context-management, token-counting; query `beta=true`. The figures:
  System prompt = the pieces' counts summed; System tools = the loaded
  tools' count less Skills; System tools (deferred) = each deferred tool's
  count less 500; Skills = each listing line (with its continuation
  lines) at 3 UTF-16 units a token; Messages = the conversation's count.
  sxh: internal/history/context_count.go (session.context count: true).
- `remote-workflow-print.txt`, `workflow-launch-exec-print.txt`: the two
  hidden commands of the 2.1.351 init's slash_commands, run with `-p`
  outside a remote session (exit 0). sxh prints the first
  (cmd/sxh/printcmds.go printRemoteWorkflow).

Measured in the harness runs, not stored here: the compact/plain run's
modelUsage covers the session after `-c` (Claude Code restores its
cost-state records), model_usage_since_last_result the process only; the
continuation message after /compact has no trailing newline;
postTokens estimates the summary, caveat, command and stdout records and
the attachments announced again, not the system prompt and tools.
