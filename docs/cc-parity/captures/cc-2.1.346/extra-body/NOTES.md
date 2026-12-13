# CLAUDE_CODE_EXTRA_BODY and CLAUDE_CODE_EXTRA_METADATA (01:8, 09:93, D346-03)

`extra-body-and-metadata.json`: `-p` with
`CLAUDE_CODE_EXTRA_BODY='{"zeta":1,"temperature":1}'`,
`CLAUDE_CODE_EXTRA_METADATA='{"team":"x","n":2}'` and
`CLAUDE_CODE_ATTRIBUTION_HEADER=0`.

- Body key order: Claude Code's own keys keep their places and the extra
  keys go in before `output_config`:
  `model, messages, system, tools, metadata, max_tokens, thinking,
  context_management, zeta, temperature, output_config, stream`.
- `metadata.user_id`: the extra members come first, then `device_id`,
  `account_uuid`, `session_id`; no `cc_entrypoint` (attribution header 0).
- No `x-anthropic-billing-header` system block (attribution header 0).
