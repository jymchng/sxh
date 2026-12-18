# Claude Code 2.1.351 signed in: the stream-json init (2026-12-18)

Owner-approved (2026-12-18): at most 10 short runs of the owner's
signed-in Claude Code 2.1.351 with the real HOME (its login), in a new
empty scratch folder outside every repository, default tools, no
settings changed. **2 runs used**, each:

    claude -p "say ok" --output-format stream-json --verbose

with a clean environment (`env -i` HOME, USER, PATH, LANG, TERM, SHELL).
Only the `system/init` and `result` lines are kept
(`signed-in-init-1.jsonl`, `signed-in-init-2.jsonl`). Scrubbed: session
ids and uuids are zeros, the home folder is `/home/sxh-user1` (same
length), the user and host names are replaced, the owner's personal
claude.ai connector is renamed `Connector` (same length), the messaging
socket's uid and pid are placeholders.

## What the signed-in init shows

- **capabilities**: the same 30 entries as the offline probes with a
  dummy key and the parity stub (r3-dmn/goal-p-cc-goal-stream.jsonl):
  they do not depend on the sign-in. Each names a behaviour of Claude
  Code's SDK control protocol (bundle: "Protocol capabilities this CLI
  supports, so SDK consumers can feature-detect", e.g.
  `interrupt_receipt_v1` = the interrupt control_response carries
  `still_queued`). sxh answers no control_request, so its list stays
  empty.
- **plugins**: `cc-plugin-agents-md`, `cc-plugin-telemetry`,
  `cc-plugin-privacy`, `cc-plugin-plugin-authoring`,
  `cc-plugin-flag-gate`, `cc-plugin-flag`, `cc-plugin-verbs`, and
  `cc-plugin-easel` in run 1 only (its chart tool registers late). The
  offline probes list neither telemetry, verbs nor easel. sxh lists
  agents-md, plugin-authoring and verbs in this order.
- **served_by_anthropic** is true, and `original_cwd` and
  `additional_directories` are written signed in. With an API key
  against api.anthropic.com, 2.1.351 leaves them out (parity golden
  plain/api.stream-json, as 2.1.339): sxh, which never signs in, leaves
  them out there.
- **analytics_disabled** and **product_feedback_disabled** are false
  (Claude Code sends analytics when signed in); sxh sends none and keeps
  true.
- **apiKeySource** is `none` (OAuth sign-in), and the result has
  `credential_expires_at` (the OAuth token's expiry): sxh uses API keys,
  not applicable.
- **mcp_servers**, MCP tools, `ListMcpResourcesTool`,
  `ReadMcpResourceTool`, `ReadMcpResourceDirTool`, `McpTaskCheck`,
  `PushNotification`, `RemoteTrigger`, the `anthropic-skills:*` skills
  and the `web-fetch` agent come from the account's claude.ai connectors
  and organization; `WebFetch` is absent (the account's policy). None of
  this applies to sxh.
