# Prompt caching: Claude Code 2.1.337 and sxh

Owner request (2026-12-07): study how Claude Code does cache control and
follow it strictly. This page records what Claude Code sends, from captured
requests and from its bundle, next to what sxh sends now. A golden test
proves the sxh side of each case.

## Evidence

- **Captures.** Claude Code 2.1.337 ran against a recording proxy that
  forwarded to the local gateway (`ANTHROPIC_BASE_URL=http://127.0.0.1:<proxy>`,
  dummy key, `--model gpt-6-luna`, isolated `CLAUDE_CONFIG_DIR`). Redacted
  skeletons of every `POST /v1/messages` are in
  [captures/prompt-caching/](captures/prompt-caching/). Texts are cut to 48
  characters; metadata, keys and billing values are dropped.

  | File | Run |
  |---|---|
  | `main-turn.txt` (c1) | `claude -p "Say hi in three words."` |
  | `tool-loop.txt` (c2) | `-p`, two shell commands one after the other |
  | `turn-n-plus-1.txt` (c3) | `--continue` on c2's session |
  | `one-hour.txt` (c4) | `ENABLE_PROMPT_CACHING_1H=1` |
  | `disabled.txt` (c5) | `DISABLE_PROMPT_CACHING=1` |
  | `subagent.txt` (c6) | Agent tool, a subagent running a command |
  | `first-party.txt` (c7) | `_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL=1` (api.anthropic.com behaviour) |
  | `interactive.txt` (c8) | tmux session: title, two turns, `/btw`, `/compact`, a turn after it, prompt suggestion |
  | `no-experimental-betas.txt` (c9) | `ENABLE_PROMPT_CACHING_1H=1 CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS=1` |

  The auto mode classifier was captured earlier:
  [captures/permission-modes/claude-code/classifier-stage1-block.json](captures/permission-modes/claude-code/classifier-stage1-block.json).
- **Bundle.** The 2.1.337 bundle's functions (minified names) show the
  rules the captures cannot exercise:
  - `tUo` places the message breakpoints.
  - `Q$o` / `xqt` decide which messages can take a breakpoint.
  - `_6n` / `mWe` choose the lifetime; `BEt` lists the main-thread sources.
  - `qye` handles `CLAUDE_CODE_MESSAGES_PROMPT_CACHE_TTL`.
  - `Dme` holds the disable switches.
  - `Que` is the first-party test.
  - `k4` / `VUi` / `eft` are the one-prompt helpers, which default to
    `enablePromptCaching: false`.
  - The cost table prices `promptCacheWriteTokens` at 1.25, `promptCacheWrite1hTokens`
    at 2 and `promptCacheReadTokens` at 0.1 times the input price.

## The rules

| Aspect | Claude Code 2.1.337 | sxh |
|---|---|---|
| Field order | `model, messages, system, tools, metadata, max_tokens, thinking, context_management, output_config, stream` | `model, messages, system, tools, …, stream`: the same order for the fields sxh sends (`internal/providers/anthropic/anthropic.go`) |
| System | Always an array of blocks: the billing header (no breakpoint), the identity line (breakpoint), then `"\n"` + the rest of the prompt (breakpoint). On a first-party base URL: the identity line (none), `"\n"` + the static part (`{"type":"ephemeral","scope":"global"}`), the dynamic part (breakpoint) | The same two layouts. The prompt opens with `You are sxh, …` (`agent.Hooks.Identity`; an output style replaces the line), then the static part, then the session's part (`providers.ConversationBlocks`). sxh has no billing header. |
| Static / dynamic split (`wY`, `tUs`, `__SYSTEM_PROMPT_DYNAMIC_BOUNDARY__`) | Sections the same for everyone (intro, system, doing tasks, actions, tools, tone) before the boundary; the session's sections (memory, environment, language, output style, …) after it | Static: `agent.StaticGuidance` and `Hooks.Static` paragraphs (the agent-message paragraph): the same bytes in every session and project. Dynamic: the user's or agent's prompt, `Available tools:` (MCP tools vary), then every context section (instructions, memory, output style, plan and auto mode, mentions). Nothing session-specific (workspace path, platform, model, date, skills, deferred tools) is in the prompt any more. |
| First party (`Que` = `lb() && Zi()`) | `lb`: not `CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS`; `Zi`: `ANTHROPIC_BASE_URL` unset or `api.anthropic.com`, or `_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL`. Betas `prompt-caching-scope-2026-01-05` and `cache-diagnosis-2026-04-07` on every request | Same test on the effective base URL of the request (`anthropic.globalScope`, session environment first); same betas, added to a configured `anthropic-beta` header without duplicates. With MCP tools inline, no global scope (see "First party with MCP tools inline") |
| Tools | No breakpoint (the first system breakpoint covers them: tools come first in the cache prefix) | No breakpoint |
| Message breakpoints | On the last block of the last message that can take one. Up to 2.1.337 also on the message before it that can take one; since 2.1.339 only with the server flag `tengu_basalt_spur` (sxh: `SXH_CACHE_PIN_PREVIOUS=1`, both adapters). Every user message can. An assistant message can when its last block is not `thinking`/`redacted_thinking` and not empty or blank text. | Same (`cacheMarkers`, `stampable`) |
| Forks (`/btw`, `/compact`, prompt suggestion: `skipCacheWrite`) | One breakpoint, on the message before the last | Same (`PromptCache.SkipWrite`): `/btw` and compaction |
| Breakpoint | `{"type":"ephemeral"}`; one hour adds `"ttl":"1h"` and the beta `extended-cache-ttl-2025-04-11` | Same |
| `CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS` | ttl 1h still written; no beta header; one message breakpoint (c9) | Same (`PromptCache.NoBetas`) |
| Caching off | No `cache_control` anywhere; system still an array (c5) | Same |
| One-prompt helpers | No breakpoint (title namer: c8/req-004; bundle default `enablePromptCaching:false`) | Session titles, the agent namer, the goal evaluator, web page reading and every other helper send `Request.Cache` zero: no breakpoint |
| Auto mode classifier | System: the classifier prompt (breakpoint) and `"\n\n## Session Context…"` (none). User message: `<transcript>\n`, one block per transcript entry, `</transcript>\n`, the instructions. Breakpoints on the last user entry and on the action. | Same on an anthropic provider (`automode.CacheBlocks`). Other providers get one block, as their adapters join text blocks with newlines. |
| Mid-conversation `system` messages (`oxe`, `tUo`) | The environment, the model, the deferred tools, the agent list, the skills and the date are attachments folded into one `role:"system"` message after the user message (or tool results) they follow; later ones are appended to a trailing system message. Content is a string; a trailing one takes the last breakpoint in place of the user message (`canMarkApiSystem`), except under `CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS` (c9). Unmarked prompts are strings too. | Same: `agent.Hooks.Notices` (environment, model, deferred tools, skills, date) are stored as `api_system` items and sent as one system message after the message they follow (`HistoryToMessagesWith` folds consecutive items, joined by a blank line). The anthropic adapter writes it and every unmarked one-text user message as a string; `cacheMarkers` places the last breakpoint on a trailing one. |
| Models without mid-conversation system (`X_`, `Rv`) | Claude models before `claude-opus-4-8` and `claude-3-*` get the attachments as `<system-reminder>` user content: each its own block before the prompt (the prompt keeps the breakpoint), joined to the last tool result's text after tool results; `CLAUDE_CODE_FORCE_MID_CONVERSATION_SYSTEM` forces system messages. These models also get the older system prompt and tool texts (parity harness model/id, 2.1.339) | Same (`providers.AcceptsMidConversationSystem`, `providers.LegacyReminders` on the Anthropic adapter, `providers.LegacyClaude` for the older prompt (`ccprompt` legacy_text.go) and tool texts (`builtin.LegacyDefinition`); `SXH_FORCE_MID_CONVERSATION_SYSTEM`) |
| OpenAI-compatible providers | No such path in Claude Code (it speaks only the Messages API) | Always the reminder form: a `<system-reminder>` appended to the user message before (see below) |

### Lifetime (`_6n`)

First match wins:

1. `FORCE_PROMPT_CACHING_5M`: five minutes.
2. `CLAUDE_CODE_PROMPT_CACHE_TTL` for the main conversation, or
   `CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL` for a subagent. The value is
   `5m` or `1h`; any other value is ignored.
3. The `promptCacheTtl` setting for the main conversation, or
   `subagentPromptCacheTtl` for a subagent.
4. The agent definition's `experimental.cacheTtl`.
5. `ENABLE_PROMPT_CACHING_1H`: one hour.
6. Otherwise five minutes. That is Claude Code's default on an API key;
   a claude.ai subscriber gets one hour, and sxh has no subscription.

`CLAUDE_CODE_MESSAGES_PROMPT_CACHE_TTL=5m` keeps the message breakpoints
at five minutes under a one-hour lifetime.

The main conversation's requests count with it: compaction, `/btw` and the
auto mode classifier. In Claude Code these are the sources `repl_main_thread*`,
`sdk` and `auto_mode`.

sxh implements this in `providers.CacheEnv.Resolve`. It reads the
session's environment: the process environment overlaid with the settings
files' `env`, with `SXH_` aliases resolved. It also reads the session's
settings snapshot (`application.promptCacheFor`).

### Disable switches (`Dme`)

- `DISABLE_PROMPT_CACHING`: off for every model.
- `DISABLE_PROMPT_CACHING_HAIKU`, `_SONNET`, `_OPUS` and `_FABLE` apply when
  the request's model is the family model, dates aside. The family model is
  `ANTHROPIC_DEFAULT_<FAMILY>_MODEL`, or Claude Code's default:
  `claude-haiku-4-5`, `claude-sonnet-4-6`, `claude-opus-5-5`,
  `claude-fable-5-2`.
- `_FABLE` also applies to any `claude-fable-` model.
- `_MYTHOS` applies to any `claude-mythos-` model.
- `_HAIKU` also applies to `ANTHROPIC_SMALL_FAST_MODEL` when that is not
  the main model.
- Booleans are parsed as Claude Code parses them: `0`, `false`, `no` and
  `off` mean unset.

Every Claude Code name has an `SXH_` alias: `SXH_PROMPT_CACHE_TTL`,
`SXH_SUBAGENT_PROMPT_CACHE_TTL`, `SXH_MESSAGES_PROMPT_CACHE_TTL`,
`SXH_DISABLE_EXPERIMENTAL_BETAS` and `SXH_ANTHROPIC_DEFAULT_*_MODEL`. See
[configuration.md](../configuration.md). The `DISABLE_PROMPT_CACHING*`,
`ENABLE_PROMPT_CACHING_1H` and `FORCE_PROMPT_CACHING_5M` names have no
`CLAUDE_` prefix and are read as they are.

### Usage and cost

- Anthropic: `cache_read_input_tokens` becomes the cache read count.
  `cache_creation_input_tokens` becomes the cache write count, and its
  `cache_creation.ephemeral_1h_input_tokens` part becomes
  `cache_write_1h_tokens` (in `usage.recorded`).
- OpenAI-compatible providers: `prompt_tokens_details.cached_tokens` (and
  DeepSeek's `prompt_cache_hit_tokens`) become cache reads, and
  `prompt_tokens_details.cache_write_tokens` (OpenAI, OpenRouter, LiteLLM)
  becomes cache writes; both are taken out of the input count. The
  gateway fields are listed under [Beyond Claude Code](#beyond-claude-code).
- Price on an anthropic provider, unless the model's `pricing` says
  otherwise:

  | Tokens | Factor of the input price |
  |---|---|
  | Cache read | 0.1 |
  | Five-minute cache write | 1.25 |
  | One-hour cache write | 2 |

  Other providers charge unset cache prices at the input price, except a
  Claude model that an openai provider sends breakpoints for (a gateway
  in front of Anthropic, Bedrock or Vertex), which gets the factors above.
- `/usage` and `/cost` show input, output, cache read and cache write per
  model, as Claude Code's `/cost` does.

## Cases: Claude Code next to sxh

Notation: `E` = `{"type":"ephemeral"}`, `E1h` = with `"ttl":"1h"`, `-` = no
`cache_control`. Claude Code's billing-header block is left out of its
column (it never has a breakpoint, and sxh does not send one). The golden
tests are in `internal/providers/anthropic/cache_test.go`
(`TestPromptCacheGoldens/<case>`).

### Main turn (c1/req-002; golden `main turn`)

| Claude Code | sxh |
|---|---|
| system identity `E`; rest `E`; tools `-` | system identity `E`; rest `E`; tools `-` |
| user [reminder `-`, prompt `-`]; system "# Environment" `E` | user prompt (string); system "# Environment" `E` |

### First party (c7/req-002, req-003; goldens `first party`, `first party tool loop`)

| Claude Code | sxh |
|---|---|
| betas `prompt-caching-scope-2026-01-05`, `cache-diagnosis-2026-04-07` | same |
| system identity `-`; `"\n"` + static `E scope global`; dynamic `E` | same |
| user prompt `-`; system "# Environment" `E` | same |
| next iteration: system message a string, tool_use `E`, tool_result `E` | same |

Caching off keeps the blocks and betas without breakpoints (golden `first
party caching disabled`); `CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS` falls
back to the two-block layout without betas (golden `first party
experimental betas disabled`).

### First party with MCP tools inline (CACHE-18..21)

The API refuses a `scope: "global"` block placed after content with a
narrower scope, and MCP tool definitions (rendered before `system`) are
such content. The owner hit it on v0.1.38 with an HTTP MCP server whose
few tools sxh sent inline:

```
`cache_control.scope: "global"` is only valid when every preceding block is
also globally scoped. ... Note that tool definitions render before `system`
blocks, so `scope: "global"` on `system[0]` is not a true prefix when tools
are present.
```

| Claude Code 2.1.337 | sxh |
|---|---|
| `Hu = Que() && tools.some(t => t.isMcp && !deferred(t))` (`skipGlobalCacheForSystemPrompt`). The `prompt-caching-scope` beta is still sent. | `providers.InlineMCPTools`: any `mcp__` tool sent inline. While tools are deferred the Anthropic adapter sends Claude Code's shape (`DeferredToolPlaceholder` with `defer_loading` before the last tool, `ToolSearch` results as `tool_reference` blocks, each referenced tool with `defer_loading`, beta `advanced-tool-use-2025-11-20`; `internal/providers/anthropic/defer.go`), so a loaded deferred MCP tool does not count and the global scope stays, as in Claude Code. A gateway that refuses that shape gets one retry with the loaded tools inline, kept per provider; those inline MCP tools then count. Same betas. |
| `BRa` with the skip and no boundary marker: the "tool_based" layout: billing header (none), identity `"org"`, rest `"org"`. `wwe` writes `scope` only for `"global"`, so these are plain breakpoints. | `providers.LayoutPlain`: identity `E`, rest `E` (golden `mcp tools inline`). With only built-in tools (MCP tools deferred) the global layout stays (golden `mcp tools deferred`). |
| `KUi(..., {scopeRefused: Ma(state, prompt-caching-scope)})`: once the beta is marked rejected, the blocks keep their layout and lose the scope. The beta is marked rejected when a 400 names it (`Sar`, `dLt`, `tengu_beta_400_healed`); the request is rebuilt (`Zh = Jh()`) and retried. | `Adapter.refuseScope`: an HTTP 400 naming `cache_control.scope` (on a request with a global block) or the `prompt-caching-scope-2026-01-05` beta sets a sticky per-provider state, logs a warning, and retries the request once with `providers.LayoutUnscoped` (identity `-`, static `E`, dynamic `E`); a rejected beta is no longer sent. A second refusal is the turn's error. Beyond Claude Code: Claude Code only heals the beta-named 400; sxh also heals the scope-named one, so a turn never fails on it. |

Every request goes through the adapter, so subagents, compaction, the
classifier, `/btw` and helpers each get the layout their own tools call
for. The OpenAI-compatible path always uses `LayoutPlain` and never sends
a scope. Tests: `internal/providers/anthropic/scope_test.go`.

Note: in Claude Code the MCP tools are deferred by default
(`ENABLE_TOOL_SEARCH` unset = `tst`, always on), so a first-party session
with MCP servers keeps the global scope. sxh's `mcp.tool_search` default is
`auto` (defer when the MCP definitions take 10% of the context window), so
a server with a few tools is sent inline and gets the tool_based layout.

### After a compaction (c8/req-010; golden `notice after compaction`)

| Claude Code | sxh |
|---|---|
| user summary (string); assistant `E`; user prompt `-`; system "The following deferred tools…" `E` | same |

The compacted view no longer holds the earlier announcements, so every
notice is announced again after the next prompt.

### Tool loop (c2/req-003, req-004; golden `tool loop`)

| Claude Code | sxh |
|---|---|
| user prompt; system "# Environment" (string); assistant tool_use `E`; user tool_result `E` | same (c8/req-006) |
| next iteration: earlier pair `-`, new pair `E`, `E` | same |

### Turn N+1 (c3/req-002, c8/req-007; golden `turn N+1`)

| Claude Code | sxh |
|---|---|
| … assistant "done" `E`; user "Now say bye." `E` | … assistant "done" `E`; user "Now say bye…" `E` |

The prefix is byte-stable: `TestL3PromptCacheConversation`
(`internal/history`) checks that turn 2 has the same system prompt and
tools as turn 1 and opens with turn 1's messages.

### Subagent (c6/req-004..006; goldens `subagent`, `assistant with thinking`)

Claude Code:
- System: identity `You are a Claude agent, built on Anthropic's Claude
  Agent SDK.` `E`, then the agent prompt `E`.
- Messages follow the same rules. An assistant message whose last block is
  text after thinking takes the breakpoint on that text.

sxh:
- System: identity `E`, then the rest with the agent prompt `E`.
- Messages follow the same rules.
- Lifetime: `subagentPromptCacheTtl`, `CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL`,
  the definition's `experimental.cacheTtl`
  (`internal/agents: TestSubagentPromptCache`).

### Compaction (c8/req-009; golden `compaction`)

| Claude Code | sxh |
|---|---|
| same system and tools as the conversation; messages …, assistant "bye" `E`, user "CRITICAL: Respond with TEXT ONLY…" `-` | same system, tools and messages as the conversation; assistant `E`; user `history.ForkSummaryMarker` prompt `-` |

sxh forks the conversation when the range opens it (the usual `/compact`
and auto compaction), so the call reads the conversation's cache.

A partial compaction ("summarize from here") covers a range that does not
open the conversation. It keeps the transcript summary request with no
breakpoint. This case could not be captured: Claude Code's partial compact
goes through its summary helper, whose bundle default is
`enablePromptCaching: false`.

After compaction (c8/req-010), the normal rules apply again.

### Side question `/btw` (c8/req-008; golden `side question`)

| Claude Code | sxh |
|---|---|
| same system and tools; …, assistant "bye" `E`; user [system-reminder `-`, question `-`] | same; user [`<system-reminder>…</system-reminder>` `-`, question `-`] |

### Session title (c8/req-004; golden `title helper`)

| Claude Code | sxh |
|---|---|
| system blocks `-`, no tools, user `-` | system block `-`, user `-` |

### Auto mode classifier (permission-modes capture; golden `auto mode classifier`)

Not in this capture set (the gateway model is not a Claude model, so the
captured classifier request from the permission-modes study is used).

| Claude Code | sxh (anthropic) |
|---|---|
| system: prompt `E`, "## Session Context" `-` | same |
| user: `<transcript>` `-`, entries `-` …, last user entry `E`, action `E`, `</transcript>` `-`, instructions `-` | same (`internal/permissions/automode: TestCacheBlocks`) |

### One hour (c4; golden `one hour`)

Every breakpoint is `E1h`, and `anthropic-beta` carries
`extended-cache-ttl-2025-04-11`. sxh does the same, adding the value to any
configured `anthropic-beta` header.

### Experimental betas disabled (c9; golden `experimental betas disabled`)

| Claude Code | sxh |
|---|---|
| system `E1h` ×2, no extended-cache-ttl beta; one message breakpoint (tool_result `E1h`, tool_use `-`) | same |

### Caching disabled (c5; golden `caching disabled`)

No `cache_control` anywhere, in either.

### Messages at five minutes (bundle `qye`; golden `messages five minutes`)

Not captured. The bundle writes the system breakpoints with `"ttl":"1h"`
and the message breakpoints without it. sxh does the same.

## Not observable live

- **Per-model disable switches.** The gateway model is not a Claude model,
  so `_HAIKU`, `_SONNET`, `_OPUS`, `_FABLE` and `_MYTHOS` were read from
  `Dme`. They are tested in `internal/providers: TestCacheEnvResolve`.
- **Subscriber one-hour default.** sxh has no claude.ai login, so the
  API-key default (five minutes) applies.
- **Partial compaction.** See above.

## Mid-conversation notices in sxh

- Kinds, in Claude Code's order: `environment` (`# Environment` /
  `# Environment update`, the working directories, git, platform, shell,
  OS version), `model` (`You are powered by the model X.`),
  `deferred_tools` (the names that became deferred, and under `The
  following tools are no longer available. Do not call them:` those that
  went), `skills` (the skill list), `date` (`Today's date is …`, then
  Claude Code's date-change text).
- Before every model call the loop asks each notice what changed since
  the last `api_system` item of its kind in the history view; the new
  texts are stored (one item each) and sent together. The item is model
  context only: the TUI, the linear view and the exports do not show it.
- The system prompt therefore stays byte-identical across turns, sessions
  and projects up to the session's part, and the static part is the same
  for every user of a build.

### OpenAI-compatible providers

Claude Code has no OpenAI path. Its own fallback for a model that does not
take mid-conversation system messages is the `<system-reminder>` form, and
sxh uses it for every OpenAI-compatible request: many chat templates
(vLLM, llama.cpp, Qwen, Mistral) reject or misplace a `system` message
after the first, and the reminder keeps the request prefix stable, so a
server-side prefix cache (OpenAI `cached_tokens`) still hits. The system
prompt stays the only `system` message.

### Classifier and compaction

- The auto mode classifier builds its own transcript from user messages
  and tool calls: `api_system` items are not in it, so the environment and
  the date never reach it as if typed by the user.
- Compaction summarizes the messages as the model saw them, the system
  message included (c8/req-009 sends it too); after a compaction the
  notices are announced again (c8/req-010). `/btw` and the compaction
  fork take their one breakpoint on the message before the last, never on
  a system message.

## Beyond Claude Code

Claude Code talks only to the Anthropic API. sxh also reaches models through
OpenAI-compatible endpoints, where caching works differently. Owner request
(2026-12-08): carry Claude Code's caching over to them.

- Claude models behind a gateway (LiteLLM, OpenRouter) cache only what
  `cache_control` marks.
- OpenAI routes a conversation to its prompt cache by `prompt_cache_key`.

### Sources

All read on 2026-12-08. LiteLLM is cited from BerriAI/litellm `main` at
commit e4cc6ce8 (2026-12-07); paths are relative to the repository.

| Source | What it says |
|---|---|
| LiteLLM `litellm/litellm_core_utils/prompt_templates/factory.py`: `anthropic_messages_pt`, `add_cache_control_to_content`, `convert_to_anthropic_tool_result`, `convert_to_anthropic_tool_invoke` | `cache_control` on a content part (text, `image_url`, `file`) of a user, assistant or tool message is copied to the Anthropic block. `tool_calls[i].cache_control` goes to the `tool_use` block. A message-level `cache_control` also works, but OpenRouter's schema has none, so sxh does not use it. |
| LiteLLM `litellm/llms/anthropic/chat/transformation.py`: `translate_system_message`, `_map_tool_helper`, `calculate_usage` | A system message given as parts keeps the marks of its parts. Tools take `tools[i].cache_control`. `prompt_tokens` includes cache reads and writes. The usage carries `cache_read_input_tokens`, `cache_creation_input_tokens`, and `prompt_tokens_details.{cached_tokens, cache_write_tokens, cache_creation_tokens, cache_creation_token_details.{ephemeral_5m_input_tokens, ephemeral_1h_input_tokens}}`, streaming included. |
| LiteLLM `litellm/types/llms/openai.py` (`ChatCompletionCachedContent`), `get_cache_control_headers`, `litellm/anthropic_beta_headers_config.json` | `ttl` `"5m"`/`"1h"` is forwarded. LiteLLM never adds a beta header itself; it forwards `extended-cache-ttl-2025-04-11` when the client sends it (anthropic, azure_ai, vertex_ai as a header). Bedrock turns marks into `cachePoint`. No flag is needed for marks the client sends. |
| LiteLLM `litellm/llms/openai/chat/gpt_transformation.py` (`remove_cache_control_flag_from_messages_and_tools`) | For api.openai.com, `cache_control` is stripped. `prompt_cache_key` and `prompt_cache_retention` are forwarded to OpenAI. For an Anthropic model, LiteLLM refuses them with `UnsupportedParamsError` unless `drop_params` is set; the local gateway answered exactly that. |
| LiteLLM `litellm/llms/vertex_ai/context_caching/transformation.py` (`separate_cached_messages`), docs.litellm.ai/docs/completion/prompt_caching | On Gemini, a mark turns on explicit context caching, billed for storage, and caches only the prefix up to the first contiguous run of marked messages. It also turns off Gemini 2.5's implicit caching. |
| openrouter.ai/docs/guides/best-practices/prompt-caching.md, openrouter.ai/docs/api/api-reference/chat/create-a-chat-completion.md, openrouter.ai/docs/cookbook/administration/usage-accounting.md | For Anthropic models: `cache_control` `{"type":"ephemeral"[,"ttl":"1h"]}` on content parts, at most four breakpoints. For Gemini, only the last breakpoint is used. Tools take `tools[i].cache_control`. Usage: `prompt_tokens_details.cached_tokens` and `cache_write_tokens`. `prompt_cache_key` is accepted and serves as the sticky-routing key. |
| developers.openai.com/api/docs/guides/prompt-caching.md, the chat completions reference, `openai-python` `completion_create_params.py` | `prompt_cache_key` (string, no documented length limit) improves routing on models before GPT-5.6. The guidance is about 15 requests per minute per prefix and key. On GPT-5.6 and later, routing is automatic and the key separates cache accounting. `prompt_cache_retention`: `"in_memory"` or `"24h"`, on Chat Completions and Responses; it is now marked deprecated in favour of `prompt_cache_options.ttl`. Usage: `prompt_tokens_details.{cached_tokens, cache_write_tokens}`, both counted in `prompt_tokens`. |
| learn.microsoft.com Azure OpenAI prompt caching; docs.grok.com; platform.moonshot.ai; docs.fireworks.ai | Azure OpenAI, xAI, Moonshot and Fireworks take `prompt_cache_key`. DeepSeek and vLLM chat do not document it. |
| docs.claude.com/en/api/openai-sdk | Anthropic's own OpenAI-compatible endpoint does not support prompt caching and silently ignores unknown fields. |

### Breakpoints over OpenAI-compatible gateways (CACHE-13)

`providers.<name>.cacheControl` selects the models that get breakpoints;
a model's own `cacheControl` in `models` overrides it. It takes three
values:

- `"auto"` (the default) selects ids that contain `claude`, under any
  gateway prefix: `anthropic/claude-…`, `bedrock/…anthropic.claude…`,
  `vertex_ai/claude…`, `openrouter/anthropic/…`.
- `true` selects every model.
- `false` selects none.

`"auto"` leaves Gemini out. Gemini caches implicitly; LiteLLM would turn
the marks into storage-billed context caching of the system prompt only,
and OpenRouter keeps only the last mark. Plain OpenAI and every other id
get the plain request, byte for byte. Unknown fields would be refused
there: LiteLLM strips `cache_control` for api.openai.com for that reason.

The placement is the Anthropic adapter's: the same code
(`providers.SystemBreakpoints`, `providers.RequestBreakpoints`), the same
positions, the same count (at most four), the same switches
(`DISABLE_PROMPT_CACHING` and the per-model variants, the lifetime
settings, `CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS`, `SkipWrite` forks,
caller-placed breakpoints). On the wire:

| Anthropic adapter | OpenAI chat request (`internal/providers/openai/cache.go`) |
|---|---|
| `system` blocks, the marked ones with `cache_control` | The system message's `content` is an array of text parts, the marked ones with `cache_control`. The global scope is first-party only and is never sent. |
| Last block of a user message | Its last text part. A one-text message becomes `[{"type":"text","text":…,"cache_control":…}]`. A message of several text blocks is always sent as one part per block, so its bytes do not change when the mark moves on. |
| Last block of a `tool_result` turn | The last `tool` message's content as one text part with the mark. When the results had images, the mark goes on the last part of the user message that carries them. |
| Assistant message ending with `tool_use` | `tool_calls[last].cache_control` (LiteLLM copies it to the `tool_use` block) |
| Assistant message ending with text | Its content as one text part with the mark |
| Tools | No mark: the first system breakpoint covers them, as on the Anthropic API |
| `{"type":"ephemeral"}`, `"ttl":"1h"`, beta `extended-cache-ttl-2025-04-11` | Same, the beta header sent to the gateway (LiteLLM forwards it to Anthropic and Vertex) |

Requests without caching send the plain request, strings only. These are
the one-prompt helpers (titles, summaries, web page reading, web search),
whose `Request.Cache` is zero, and every request under
`DISABLE_PROMPT_CACHING`. The auto mode classifier caches with its own
breakpoints, as Claude Code's does.

Mid-conversation system messages still go as `<system-reminder>` text in
the user message (see above). A trailing system message therefore never
takes the last breakpoint on this path.

**The local gateway.** `http://localhost:4000/v1` is a LiteLLM proxy;
its `gpt-6-luna` routes to an Anthropic backend. It accepted
`cache_control` parts, `ttl: "1h"` and the beta header. Its usage
carried every LiteLLM field (`cache_creation_input_tokens`,
`cache_read_input_tokens`, `prompt_tokens_details.{cached_tokens,
cache_write_tokens, cache_creation_tokens}`), all zero: that backend does
not cache. It refused `prompt_cache_key` and `prompt_cache_retention`
(`UnsupportedParamsError`). The id `gpt-6-luna` does not say Claude, so
`"auto"` sends it no marks. A model like it needs `"cacheControl": true`
in its `models` entry.

### `prompt_cache_key` (CACHE-14)

Each request of a conversation that caches carries its key,
`Request.Cache.Key`:

- **Value.** The id of the session's main conversation (`ses_` and 24
  random hex characters). It is never user data.
- **Subagents** and the conversation's forks (compaction, `/btw`, the
  classifier) share the main conversation's key. OpenAI routes on the
  request prefix together with the key, so the main conversation and a
  subagent, whose prefixes differ, do not compete for one cache entry.
  Sibling subagents of one definition share their long prefix, and with
  one key they land on the same cache.
- **When it is sent.** `providers.<name>.promptCacheKey` decides:
  - `"auto"` (the default) sends it on the endpoints documented to take
    it: api.openai.com, Azure OpenAI (`*.openai.azure.com`,
    `*.cognitiveservices.azure.com`), openrouter.ai (sticky routing),
    api.x.ai, api.moonshot.ai/.cn and api.fireworks.ai. It leaves LiteLLM
    out: LiteLLM refuses the field for the models that do not take it;
  - `true` sends it everywhere;
  - `false` sends it nowhere.
- **Retention.** `promptCacheRetention` (`"in_memory"` or `"24h"`) is
  sent with the key as `prompt_cache_retention`. OpenAI now lists it as
  deprecated in favour of `prompt_cache_options.ttl`.
- **No key** is sent without caching: by the one-prompt helpers, under
  `DISABLE_PROMPT_CACHING`, or for a session-less request.

sxh has no Responses API path: every OpenAI-compatible request is a chat
completion, the web search included. The web search is a one-prompt
request and sends no key.

### Usage over gateways (CACHE-15, CACHE-17)

Every one of these endpoints counts cached tokens in `prompt_tokens`.
sxh reads the figures in this order and takes both counts out of the
input count:

- **Reads:** `prompt_tokens_details.cached_tokens`, then
  `cache_read_input_tokens`, then `prompt_cache_hit_tokens`.
- **Writes:** `prompt_tokens_details.cache_write_tokens`, then
  `prompt_tokens_details.cache_creation_tokens`, then
  `cache_creation_input_tokens`.
- **One-hour writes:**
  `prompt_tokens_details.cache_creation_token_details.ephemeral_1h_input_tokens`,
  or `cache_creation.ephemeral_1h_input_tokens`.

`/cost`, the status line and `usage.recorded` therefore show gateway cache
reads and writes. A Claude model that gets breakpoints has unset cache
prices at the Anthropic factors (read 0.1, write 1.25, one-hour write 2).

The tests are in `internal/providers/openai/cache_test.go`,
`internal/providers/cachemarks_test.go`,
`internal/config/autobool_test.go`,
`internal/usage/cachepricing_test.go` and
`internal/history/gatewaycache_l3_test.go`.
