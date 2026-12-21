# CLAUDE_CODE_EXTRA_BODY and thinking (Claude Code 2.1.353, row D352-26)

Made 2026-12-21: `claude -p hello` offline against a local stub that
records each request body.

- `CLAUDE_CODE_EXTRA_BODY={"thinking":{"type":"disabled"}}`: 2.1.353's
  main request has `"thinking":{"type":"disabled"}` and no
  `context_management`; `output_config.effort` and the betas are as
  without the variable (context-management-2025-06-27 stays in
  anthropic-beta). 2.1.351 sent
  `"context_management":{"edits":[{"type":"clear_thinking_20251015","keep":"all"}]}`
  with it.
- `CLAUDE_CODE_EXTRA_BODY={"thinking":{"type":"enabled","budget_tokens":2000},"zeta":1}`
  with a `prompt` hook on UserPromptSubmit: the hook's request (no
  `thinking` of its own, `output_config.format` json_schema, `tools: []`)
  has `zeta` and no `thinking`; the main request has the extra body's
  `thinking`, `zeta`, and keeps `context_management`.
- The hook's request went to the main model (claude-opus-5-5, effort
  medium, with `metadata`), not to a small model.
