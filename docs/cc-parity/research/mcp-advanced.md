# Claude Code advanced MCP features: research for sxh parity (EXT-10)

Date: 2026-12-03. Subject: Claude Code **2.1.335**. This note feeds the
requirement row EXT-10 in `docs/tui/research/requirements.md`: MCP
elicitation, deferred tool definitions (tool search), auto-backgrounding of
long MCP calls, and channels. `list_changed` was done earlier (EXT agent).

## Sources

| Tag | Meaning |
|---|---|
| Binary | Text inside the 2.1.335 executable, from the `strings` dump `cc-strings.txt` (95 MB). `@N` is the byte offset of the quoted text in that dump, so a reader can find it with `python3 -c "d=open(F,'rb').read(); print(d[N-200:N+800])"`. Quotes are exact; `${x}` marks an interpolation in the minified code. |
| Inferred | A conclusion drawn from the code around the quoted strings. |

## 1. Elicitation (`elicitation/create`)

**Client capability.** CC declares elicitation in `initialize`
(Binary @27834769):

```
function w(){return{roots:{listChanged:!0},elicitation:{},...}}
... return{...n,elicitation:{form:{},url:{}}}
```

The bare `elicitation: {}` means form mode (the 2025-06-18 revision); some
builds add `{form:{},url:{}}` (URL mode). sxh implements form mode and
declares `elicitation: {}`.

**Request shape** (MCP SDK schema in the binary, @48805483):
`{mode?: "form", message, requestedSchema: {type: "object", properties,
required?}}` or `{mode: "url", message, elicitationId, url}`. Result
(@48805483): `{action: "accept"|"decline"|"cancel", content?: {<field>:
string|number|boolean|string[]}}`. The SDK rejects nested schemas:
"Elicitation requestedSchema only supports flat primitive properties (string,
number, integer, boolean, and string enums)" (@80318625).

**Handler.** `registerElicitationHandler` (@80710667) runs the
`Elicitation` hooks first ("Elicitation resolved by hook"), then opens the
dialog (`requestDialog(W4, {serverName, params})`), then the
`ElicitationResult` hooks. Any handler error answers `{action:"cancel"}`; a
dialog shown while the turn is aborted answers `cancel`. The dialog is placed
"under" the transcript like a permission prompt.

**Dialog wording** (component `JDt`, @61640442, fields `gOt`, @61657294):

- Title: `MCP server “<name>” requests your input` (curly quotes: `xi="MCP
  server “"`, `Ui="” requests your input"`), colour `permission`.
- Subtitle: the server's `message`.
- One row per schema property: `❯` pointer on the focused row, a status mark
  (`*` red for a required unset field, `✔` green once set, `⚠` on a
  validation error), the label (`schema.title || name`), `: `, then the value
  or `not set` (dim italic). The description is shown dim under the row.
  Text fields show an input with placeholder `Type something…`; booleans show
  a checkbox (space toggles); enums expand with → into a radio list
  (multi-select arrays into checkboxes).
- Buttons on one line: ` Accept  ` (success colour) and ` Decline` (error
  colour), the focused one with the `❯` pointer.
- Errors: `This field is required` on a required empty field when Accept is
  pressed; `Select at least N items` / `Select at most N items`.
- Key guide: `Esc` = cancel (`escapeAction`), `↑/↓ navigate`,
  `backspace unset`, `space toggle`, `→ expand`.
- Status line while waiting: `MCP input: <server>` (@60799693, @61907016);
  notification text `An MCP server needs your input` (@13414956); the
  "waiting for" label is `input needed`.

Accept answers `{action:"accept", content}`, Decline `{action:"decline"}`,
Esc `{action:"cancel"}` (Inferred from `z("accept",jt)`, `z("decline")`,
`onCancel:()=>z("cancel")`).

**sxh mapping.** A new interaction kind `elicitation` (persisted, announced
and answered exactly like `question`), raised by the MCP client while one of
the session's tool calls runs on that server. `interaction.answer` with
`{action: "accept", content}` or `{action: "decline"}`; `interaction.cancel`
answers `cancel`; expiry and turn cancellation also answer `cancel`.

## 2. Deferred tool definitions (`ToolSearch`)

**Which tools are deferred.** `L(e,o){if(e.isMcp===!0&&!HM(e))return!0;...
return e.shouldDefer===!0}` (@31983820): every MCP tool is deferred unless it
is marked always-load; some rare built-ins are deferred behind flags.

**Mode setting.** The `ENABLE_TOOL_SEARCH` environment variable
(@13315366, function `kpe`): unset or `true` = always on (`tst`); `false` =
off (`standard`); `auto` or `auto:N` = on only when the deferred tools are
big (`tst-auto`); `auto:0` = on, `auto:100` = off. Invalid values log
`Invalid ENABLE_TOOL_SEARCH value "${e}": expected auto:N where N is a
number.`

**Threshold.** `var SPt=10; function wPt(){... if(e==="auto")return SPt;
...}` and `c3n(e){... r=wPt()/100; return Math.floor(n*r)}` with `n` the
model's context window (@35509892 region, `INt`/`wPt`/`c3n`): the default is
**10% of the context window** in tokens. Without a token count CC falls back
to characters: `Jbs(e){return Math.floor(c3n(e)*Qbs)}` with `Qbs=2.5`
(chars per token), counting `name + description + JSON schema` of each
deferred tool (`nTs`). Debug lines: `Auto tool search enabled: ${n} chars
(threshold: ${F}, ${wPt()}% of context) (char fallback)`.

**Announcement.** The deferred names reach the model in a system reminder
(@39549389): `The following deferred tools are now available via
ToolSearch. Their schemas are NOT loaded — calling them directly will fail
with InputValidationError. Use ToolSearch with query
"select:<name>[,<name>...]" to load tool schemas before calling them:`,
followed by one name per line.

**Tool description** (@31983820): `Fetches full schema definitions for
deferred tools so they can be called.` + `Deferred tools appear by name in a
message from the system.` + ` Until fetched, only the name is known — there
is no parameter schema, so the tool cannot be invoked.` + ` This tool takes a
query, matches it against the deferred tool list, and returns the matched
tools' complete JSONSchema definitions inside a <functions> block. Once a
tool's schema appears in that result, it is callable exactly like any tool
defined at the top of the prompt.` + `Result format: each matched tool
appears as one <function>{"description": "...", "name": "...",
"parameters": {...}}</function> line inside the <functions> block — the same
encoding as the tool list at the top of this prompt.` + the query forms
`"select:Read,Edit,Grep"` (exact names), `"notebook jupyter"` (keyword
search, up to `max_results` best matches), `"+slack send"` (require "slack"
in the name, rank by the remaining terms).

**Loading.** On the Anthropic API CC answers with `tool_reference` blocks and
`defer_loading` tool entries (`tool-search-tool-2025-10-19` beta,
@18176654); the API expands them. Loaded tools are remembered across
compaction (`preCompactDiscoveredTools`, "Dynamic tool loading: found ${n}
discovered tools in message history", @12787864).

**sxh mapping.** sxh talks to OpenAI-compatible and other providers without
`tool_reference`, so it does the expansion itself: deferred tools are left
out of the request's tool list; `ToolSearch` returns the `<functions>` block
and marks the tools loaded; from the next model call the loaded tools are
sent with their full schema. Setting `mcp.tool_search` takes CC's values
(`auto`, `auto:N`, `true`, `false`); sxh's default is `auto` (10%), because
CC itself turns tool search off for custom base URLs and gateways unless
forced (@18177246), and sxh's default providers are such endpoints. The
built-ins whose CC counterparts are `shouldDefer` are deferred too
(`tools.defer_builtins`, default on; TOOL-55..59), and a call to a deferred
tool before loading gets CC's "This tool's schema was not sent to the API …
Load the tool first" hint (`dSo`, appended in CC to the input validation
error).

## 3. Auto-backgrounding long MCP calls

**Delay.** `var ke=120000` and `getMcpAutoBackgroundMs` (@90873846):
`CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS` overrides (0 disables); otherwise
**120 s** (feature flag `tengu_mcp_auto_background`, default on). IDE
transports and SDK servers with `disableAutoBackground` never move.

**Behaviour** (`callMcpToolWithAutoBackground`, @90873846): the call runs on;
after the delay a task record `{type: "mcp_task", status: "running",
serverName, toolName, description: "<server>/<tool>"}` is registered, the
tool returns at once, and the call keeps running. The model reads:

```
MCP tool "${D}" is still running after ${fe}s. It was moved to the background
as task ${d} and keeps running; you'll receive a notification with the
result when it completes. You can keep working in the meantime. To stop it,
use TaskStop with task_id "${d}". Note: it does not survive exiting this
session.
```

On completion or failure the task is updated (`status`, `endTime`) and a
`task-notification` input is queued for the model (`buildMcpTaskNotification`
with `status`, `resultText`; fallback `MCP task ${d} ${r}; the result could
not be rendered.`). The footer counts them: `1 MCP task` / `N MCP tasks`
(@17396747).

**sxh mapping.** The extensions module keeps a per-session registry of MCP
tasks (`mcp.task_started` / `mcp.task_ended` durable events,
`mcp.tasks` and `mcp.task_stop` RPCs, a `mcp_task_stop` tool offered while a
task runs). The finished result reaches the model as a system input through
`Services.EnqueueInput` (the path the process manager uses for exit
notices). Setting `mcp.auto_background` (default 2m, `0` = off); a
backgrounded call runs until `mcp.background_timeout` (default 30m).

## 4. Channels

**Protocol** (@50840113): a server that declares
`capabilities.experimental["claude/channel"]` may send
`notifications/claude/channel` with `{content: string, meta?: {string:
string}}`. CC queues it as a meta prompt with priority `next`:

```
<channel source="${server}" k1="v1" ...>
${content}
</channel>
```

Meta keys must match `^[a-zA-Z_][a-zA-Z0-9_]*$`; others are dropped with a
warning. `notifications/claude/channel/permission` `{request_id, behavior:
allow|deny}` relays permission answers when the server also declares
`claude/channel/permission`.

**Gate** (`PHt`, @50840113): in order, skip when the server did not declare
the capability; when the connection negotiated the modern protocol revision;
`channels are not available on third-party providers` (Anthropic API only);
the feature is off; org policy `channelsEnabled` is not true; the server is
not in the session's `--channels <servers...>` list ("MCP servers whose
channel notifications (inbound push) should register this session",
@11945325); a plugin channel not on the Anthropic-run allowlist
`allowedChannelPlugins` unless `--dangerously-load-development-channels`
(which "Shows a confirmation dialog at startup").

**Fit for sxh.** The mechanism fits: sxh has a durable input queue
(`Services.EnqueueInput`), and a channel message is an automatic input like a
process-exit notice. What does not transfer is the gate: the provider check
and the approved-plugin allowlist are Anthropic account policies with no sxh
counterpart. sxh keeps the explicit opt-in: a server pushes into a session
only when it declares the capability **and** is listed in the daemon setting
`mcp.channels` (the counterpart of `--channels`). The permission relay
(`claude/channel/permission`) is not implemented: sxh's approvals require an
attached client with the approver role, and a server-pushed "allow" would
bypass that rule.
