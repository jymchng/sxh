# Authorization and x-api-key (Claude Code 2.1.353)

Made 2026-12-21: `claude -p hello` offline (`env -i`, a fresh home and
CLAUDE_CONFIG_DIR, `ANTHROPIC_BASE_URL` on a local stub that records the
request headers), once per row. `<token>`, `<env key>`, `<helper key>`
and `<stored key>` stand for dummy values; the helper is
`"apiKeyHelper": "echo <helper key>"` in the user settings, the stored
key `primaryApiKey` in the config file.

| set | Authorization | x-api-key |
|---|---|---|
| ANTHROPIC_AUTH_TOKEN | Bearer `<token>` | none |
| ANTHROPIC_AUTH_TOKEN, ANTHROPIC_API_KEY | Bearer `<token>` | `<env key>` |
| ANTHROPIC_AUTH_TOKEN, apiKeyHelper | Bearer `<token>` | `<helper key>` |
| ANTHROPIC_AUTH_TOKEN, ANTHROPIC_API_KEY, apiKeyHelper | Bearer `<token>` | `<env key>` |
| ANTHROPIC_AUTH_TOKEN, a stored key | Bearer `<token>` | none (2.1.351: `<stored key>`) |
| ANTHROPIC_AUTH_TOKEN, ANTHROPIC_CUSTOM_HEADERS `x-api-key: custom` | Bearer `<token>` | `custom` |
| apiKeyHelper | Bearer `<helper key>` | `<helper key>` |
| a stored key | none | `<stored key>` |
| ANTHROPIC_API_KEY | none | `<env key>` |

The row that changed in 2.1.353 is the stored key beside the token
("x-api-key with ANTHROPIC_AUTH_TOKEN and a custom ANTHROPIC_BASE_URL:
only ANTHROPIC_API_KEY, apiKeyHelper or a custom header sets it"); the
helper rows are the same in 2.1.351.
