# MCP rules on one parameter, Claude Code 2.1.352 (D352-02)

Made 2026-12-20, offline: linux-x64 2.1.351 and 2.1.352, `env -i`, fresh
HOME and CLAUDE_CONFIG_DIR, dummy `ANTHROPIC_API_KEY`, `ANTHROPIC_BASE_URL`
on tests/parity's recording stub (scripted `tool_use` of `mcp__gh__create`
per prompt marker), `ENABLE_TOOL_SEARCH=false`,
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, dead `HTTPS_PROXY` with
`NO_PROXY=127.0.0.1,localhost`. A stdio MCP server `gh` (a 20-line Python
script) offers one tool `create` (`repo` string, `n` number, `flag`
boolean, `obj` object, `tags` array) that answers `RAN <arguments>`.
Run: `claude -p "case cNN go" --mcp-config mcp.json --settings settings.json
--dangerously-skip-permissions --output-format stream-json --verbose`.

## Validation (`claude doctor`, project `.claude/settings.json`)

2.1.351 skips every MCP rule with parentheses:
`Invalid permission rule "mcp__gh__create(repo:acme*)" was skipped: MCP rules do not support patterns in parentheses. Use "mcp__gh__create" without parentheses. For all tools of a server, use "mcp__gh__*" for the server "gh", or "mcp__gh__create__*" for a server named "gh__create"`.

2.1.352 accepts, in `permissions.deny` and `permissions.ask` only,
`mcp__gh__create_pull_request(repo:acme*)`, `mcp__gh__y(repo:)`,
`mcp__gh__z(a:b:c)`. It skips, with the new reason
`Parentheses in an MCP rule work only in deny and ask rules on one tool, as in mcp__server__tool(param:value).`
followed by the same two "Use ..." sentences as 2.1.351:
- the same rule in `permissions.allow`;
- `mcp__gh__x(acme*)` (no `param:`);
- `mcp__gh(repo:a)` (a whole server; tail `Use "mcp__gh" without parentheses, or use "mcp__gh__*" for all tools`);
- `mcp__gh__*(repo:x)` (a wildcard tool; same tail with `mcp__gh__*`).

## Matching (2.1.352; 2.1.351 runs every call)

| Rule (deny) | Call input | Result |
|---|---|---|
| `(repo:acme*)` | `{"repo":"acme-x"}` | denied: `Permission to use mcp__gh__create with repo:acme* has been denied.` |
| `(repo:acme*)` | `{"repo":"acme"}` | denied |
| `(repo:acme*)` | `{"repo":"ACME-x"}` | denied (letter case ignored) |
| `(repo:acme*)` | `{"repo":"xacme-y"}`, `{"repo":"other"}`, `{"repo":""}` | runs (the pattern covers the whole value) |
| `(n:5)` | `{"n":5}`, `{"n":5.0}` | denied; `{"n":1}`, `{"n":50}` run |
| `(n:null)` | `{"n":null}` | runs |
| `(flag:true)` | `{"flag":true}`, `{"flag":"TRUE"}` | denied |
| `(repo:a b)` | `{"repo":"a b"}` | denied |
| `(repo:pad)` | `{"repo":"  pad  "}` | denied (the value is trimmed) |
| `(repo:*acme)` | `{"repo":"line1\nacme"}` | denied (`*` crosses line breaks) |
| `(repo:q?z)` | `{"repo":"qaz"}` | runs (`?` is no wildcard) |
| `(repo:lit\*x)` | `{"repo":"lit*x"}`, `{"repo":"litZZx"}` | runs (a backslash does not make `*` literal) |
| `(repo:*)` | `{"repo":"x"}`, `{"repo":""}` | denied |
| `(missing:*)` | `{"repo":"x"}` | not matched (the parameter is absent) |
| `(tags:t1)` | `{"tags":["t1","t2"]}` | denied (a list matches when one item does) |
| `(tags:zzz)` | `{"tags":["t1","t2"]}` | runs |
| `(obj:deep)`, `(obj:*deep*)` | `{"obj":{"a":"deep"}}` | denied |
| `(obj:deep)` | `{"obj":{"a":["zz"]}}` | denied (an object value matches any pattern: it cannot be compared) |

Ask rule `mcp__gh__create(repo:ask*)` with `{"repo":"ask-me"}` under
`--dangerously-skip-permissions` in `-p`: the call is not run
(`Claude requested permissions to use mcp__gh__create, but you haven't granted it yet.`),
so the ask rule holds in bypass mode as other ask rules do. Each refused
call is listed in the result's `permission_denials`.
