# Betas, credentials and metadata of a main call (01:9, 16:36, D346-03, OWN-030, OWN-031)

See [../NOTES-p3.md](../NOTES-p3.md) for the method.

- `p-2.1.346.json`, `p-2.1.345.json`: `-p` on the parity home.
  `anthropic-beta`: `claude-code-20250219, interleaved-thinking-2025-05-14,
  context-management-2025-06-27, per-turn-control-2026-07-01,
  mid-conversation-tool-changes-2026-07-01, inline-tools-2026-09-15,
  advisor-tool-2026-03-01, thinking-token-count-2026-05-13,
  advanced-tool-use-2025-11-20, effort-2025-11-24`.
- `p-fresh-home-2.1.346.json`, `p-fresh-home-2.1.340.json`: the same on a
  home without the advisor and inline-tools state: the list without
  `inline-tools` and `advisor-tool`. **per-turn-control comes before
  mid-conversation-tool-changes** in 2.1.340 and later (2.1.339 had it
  after).
- **01:9:** no main call sent `tool-call-token-2026-12-09` or
  `cyber-verification-status-2026-10-26`, the two beta names new in the
  2.1.346 binary.
- **D346-03:** `metadata.user_id` is a JSON string
  `{"device_id","account_uuid":"","session_id","cc_entrypoint"}`.
  `cc_entrypoint` (`sdk-cli` for `-p`, `cli` in a terminal session, see
  `../title/`) is new in 2.1.346: 2.1.340 and 2.1.345 end at `session_id`.
  With `CLAUDE_CODE_ATTRIBUTION_HEADER=0` (`../extra-body/`) the member is
  left out, and so is the `x-anthropic-billing-header` system block.
- `auth-token-and-betas.json`: `ANTHROPIC_AUTH_TOKEN=tok-…` and
  `ANTHROPIC_BETAS="my-beta-2026-01-01, other-beta-1"` beside the API key:
  both `Authorization: Bearer` and `x-api-key` go out (`_auth` holds their
  first characters); the extra betas follow `context-management`.
- `auth-token-only.json`: the token without `ANTHROPIC_API_KEY`: Bearer
  only.
- `key-file-descriptor.json`: no `ANTHROPIC_API_KEY`,
  `CLAUDE_CODE_API_KEY_FILE_DESCRIPTOR=3` with the key on descriptor 3:
  sent as `x-api-key`.
- **OWN-030 (auto mode):** a terminal session in auto mode on the same
  gateway host sends `safeguards` (between `context_management` and
  `output_config`) and `afk-mode-2026-01-31` last in the beta list, after
  `dangerous-tool-use-2026-09-03` and `thinking-display-updates-2026-08-18`:
  see `../auto-memory-toggle/2-after-off.json`, which holds the whole
  `safeguards` value (`[{"type":"dangerous_tool_use","classifier_context":{…}}]`).
