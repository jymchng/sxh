# Staging: Claude Code 2.1.346 facts from the D346 re-measure (2026-12-13)

Ready-to-paste fact lines for the knowledge area files, grouped by target
file. They come from the 2.1.346 table of
[../diff-2.1.341-2.1.346.md](../diff-2.1.341-2.1.346.md) (rows D346-01..40).
The coordinator moves each line into the file named by its heading and
then deletes this file. Bundle strings are from
`.cc-bundles/bundle-2.1.346.js` (string table) unless a line says 2.1.337
(code); "341=0" means the string is absent from `bundle-2.1.341.js`. Live
probes ran the 2.1.346, 2.1.345 and 2.1.340 binaries with a throw-away
`HOME` (no account).

## 05-hooks.md

- `InstructionsLoaded` fires for a subfolder's `AGENTS.md` when Claude reads a file there (2.1.346 fix)<br>bundle: changelog only<br>source: [changelog/2.1.345-2.1.346.md](../changelog/2.1.345-2.1.346.md)<br>sxh: matching (re-measured 2026-12-13: a file activated by a touched path emits instructions.loaded trigger "path" (internal/application/workspace.go nested notice) and hooks.go onInstructionsLoaded fires with reason nested_traversal; nested AGENTS.md files come from internal/instructions/agentsmd.go nestedAgents; no test names the AGENTS.md case)

## 08-mcp.md

- `claude mcp get` hides secret header and environment values (2.1.346). Live: `Headers:` / `    Authorization: [REDACTED]`, `    X-Api-Key: [REDACTED]`, `    X-Plain: hello`; `Environment:` / `    API_TOKEN=[REDACTED]`, `MY_SECRET`, `PASSWORD`, `SESSION_ID`, `CREDENTIALS`, `PASSWD`, `APIKEY` redacted, `KEY`, `AUTH`, `PRIVATE`, `DB_URL` shown. 2.1.345 and 2.1.340 show every value. The rule is the key-name test of 2.1.337 `fkr` (`E.sensitiveKeyWord`), case-insensitive: `api[_-]?key|secret|token|password|passwd|credential|bearer|authorization|auth[_-]?header|memory[_-]?request[_-]?mac|cookie|session[_-]?(?:id|key)|connection[_-]?string|(?:private|ssh|encryption|signing|access|deploy|master|license)[_-]?key|client[_-]?secret`<br>bundle: 2.1.337 `function fkr(e){…E.sensitiveKeyWord.for(n).test(n)?"[REDACTED]":s…}`, `` var Q=String.raw`api[_-]?key|secret|…` ``<br>source: live probe 2026-12-13 (2.1.346, 2.1.345, 2.1.340)<br>sxh: gap (re-measured 2026-12-13: internal/mcp/mcpcli/show.go cmdGet prints header and env values as configured (shownEntry → mcp.MaskString only folds `${VAR:-default}`); would change show.go cmdGet plus a shared key-name test in internal/mcp)
- `claude mcp add` already printed `Headers: {…}` with secret headers as `[REDACTED]` before 2.1.346 (live 2.1.340/2.1.345/2.1.346: `Authorization`, `Cookie`, `Proxy-Authorization`, `X-Credential`, `Private-Token`, `X-Api-Key` redacted; `X-Auth`, `X-Session`, `X-Pass`, `User-Agent` shown)<br>bundle: 2.1.337 `` process.stdout.write(`Headers: ${_(fkr(P),null,2)}`) ``<br>source: live probe 2026-12-13<br>sxh: gap (re-measured 2026-12-13: internal/mcp/mcpcli/add.go prints `Headers: %s` with indentJSON(headers), values in clear; would change add.go)
- Results of background MCP tools over 50,000 characters are saved to a file (2.1.346); a tool raises the limit with `_meta["anthropic/maxResultSizeChars"]`<br>bundle: changelog only (`anthropic/maxResultSizeChars` also in 2.1.341; no 50,000 string)<br>source: [changelog/2.1.345-2.1.346.md](../changelog/2.1.345-2.1.346.md)<br>sxh: gap (re-measured 2026-12-13: a background MCP task's result reaches the model in internal/extensions/module/mcp_calls.go cut at maxNoticeResult (16 KiB) with `[result truncated: N of M bytes shown]`; no file and no maxResultSizeChars there (that is applied to foreground calls only, mcp_output.go); would change mcp_calls.go to reuse mcp_output.go's file saving with a 50,000-character limit)
- Claude sees changes to an MCP server's tools without reconnecting when the server does not declare `tools.listChanged` (2.1.346 fix); when 2.1.346 lists again needs a live probe<br>bundle: changelog only<br>source: [changelog/2.1.345-2.1.346.md](../changelog/2.1.345-2.1.346.md)<br>sxh: gap (re-measured 2026-12-13: internal/mcp/pool.go refreshes the cached tool list only on notifications/tools/list_changed (onNotification) or a reconnect; would change pool.go)
