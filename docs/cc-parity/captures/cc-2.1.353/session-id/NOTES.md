# Claude Code 2.1.353: the session id it sends (2026-12-19, OWN-078)

How it was made: the installed `claude` 2.1.353 (linux-x64), with
`CLAUDE_CONFIG_DIR` on a fresh scratch folder, `ANTHROPIC_BASE_URL` on
the local recording stub of the Messages API in this folder (`stub.py`,
run as `python3 -I stub.py 18532 req.log`), a dummy `ANTHROPIC_API_KEY`,
`DISABLE_TELEMETRY=1`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`,
`DISABLE_AUTOUPDATER=1`. Never logged in. The stub logs the headers whose
names start with `x-claude`, `x-app`, `anthropic-beta`, `x-session` or
`session`, and `metadata.user_id`. It answers `ok`; a prompt with
`SPAWN` gets an Agent tool call (`general-purpose`, "reply ok") so a
subagent runs.

Runs, one after the other, in one working folder (`-p` each):

| Run | X-Claude-Code-Session-Id | metadata.user_id session_id |
|---|---|---|
| `--session-id aaaaaaaa-1111-4222-8333-444444444444 "say ok"` | `aaaaaaaa-1111-4222-8333-444444444444` | same |
| `--resume aaaaaaaa-… "again"` | `aaaaaaaa-1111-4222-8333-444444444444` | same |
| `--continue "third"` | `aaaaaaaa-1111-4222-8333-444444444444` | same |
| `--resume aaaaaaaa-… --fork-session "fork"` | a new UUID (`f877a757-…`) | same new UUID |
| `"fresh"` (no flag) | a new UUID (`ee1421c3-…`) | same new UUID |
| `--session-id bbbbbbbb-… --permission-mode bypassPermissions "SPAWN a subagent"` | `bbbbbbbb-1111-4222-8333-444444444444` on all four requests, the subagent's (8 tools) included | same |

Facts:
- The header is spelled `X-Claude-Code-Session-Id`; its value is the
  session's UUID, the `--session-id` value when one is given.
- It stays the same across `--resume` and `--continue`; `--fork-session`
  and a new session get a new UUID.
- A subagent's requests carry the main conversation's id. 2.1.353 sent no
  `x-claude-code-agent-id` to this base URL (not api.anthropic.com).
- Every request also had `x-app: cli`.
- Its value equals `session_id` in `metadata.user_id`
  (`{"device_id":…,"account_uuid":"","session_id":…,"cc_entrypoint":"sdk-cli"}`).

sxh before: no session id header (owner decision 2026-12-10: no Claude
Code identity to api.anthropic.com; it was applied to every host).
sxh now (OWN-078): `X-Claude-Code-Session-Id` with the conversation's sxh
session id (`ses_…`, not a UUID: sxh's ids, as in `metadata.user_id`) on
every model request except to api.anthropic.com, and `X-SXH-Session-Id`
and `X-Session-Id` on every model request. Tests:
`TestSessionIDHeaders`, `TestOpenAISessionIDHeaders`,
`TestSessionIDHeadersByHost`.
