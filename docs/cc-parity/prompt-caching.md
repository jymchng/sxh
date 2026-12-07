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
| First party (`Que` = `lb() && Zi()`) | `lb`: not `CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS`; `Zi`: `ANTHROPIC_BASE_URL` unset or `api.anthropic.com`, or `_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL`. Betas `prompt-caching-scope-2026-01-05` and `cache-diagnosis-2026-04-07` on every request | Same test on the effective base URL of the request (`anthropic.globalScope`, session environment first); same betas, added to a configured `anthropic-beta` header without duplicates |
| Tools | No breakpoint (the first system breakpoint covers them: tools come first in the cache prefix) | No breakpoint |
| Message breakpoints | On the last block of the last message that can take one, and of the message before it that can take one. Every user message can. An assistant message can when its last block is not `thinking`/`redacted_thinking` and not empty or blank text. | Same (`cacheMarkers`, `stampable`) |
| Forks (`/btw`, `/compact`, prompt suggestion: `skipCacheWrite`) | One breakpoint, on the message before the last | Same (`PromptCache.SkipWrite`): `/btw` and compaction |
| Breakpoint | `{"type":"ephemeral"}`; one hour adds `"ttl":"1h"` and the beta `extended-cache-ttl-2025-04-11` | Same |
| `CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS` | ttl 1h still written; no beta header; one message breakpoint (c9) | Same (`PromptCache.NoBetas`) |
| Caching off | No `cache_control` anywhere; system still an array (c5) | Same |
| One-prompt helpers | No breakpoint (title namer: c8/req-004; bundle default `enablePromptCaching:false`) | Session titles, the agent namer, the goal evaluator, web page reading and every other helper send `Request.Cache` zero: no breakpoint |
| Auto mode classifier | System: the classifier prompt (breakpoint) and `"\n\n## Session Context…"` (none). User message: `<transcript>\n`, one block per transcript entry, `</transcript>\n`, the instructions. Breakpoints on the last user entry and on the action. | Same on an anthropic provider (`automode.CacheBlocks`). Other providers get one block, as their adapters join text blocks with newlines. |
| Mid-conversation `system` messages (`oxe`, `tUo`) | The environment, the model, the deferred tools, the agent list, the skills and the date are attachments folded into one `role:"system"` message after the user message (or tool results) they follow; later ones are appended to a trailing system message. Content is a string; a trailing one takes the last breakpoint in place of the user message (`canMarkApiSystem`), except under `CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS` (c9). Unmarked prompts are strings too. | Same: `agent.Hooks.Notices` (environment, model, deferred tools, skills, date) are stored as `api_system` items and sent as one system message after the message they follow (`HistoryToMessagesWith` folds consecutive items, joined by a blank line). The anthropic adapter writes it and every unmarked one-text user message as a string; `cacheMarkers` places the last breakpoint on a trailing one. |
| Models without mid-conversation system (`X_`, `Rv`) | Claude models before `claude-opus-4-8` and `claude-3-*` get the attachments as `<system-reminder>` user content; `CLAUDE_CODE_FORCE_MID_CONVERSATION_SYSTEM` forces system messages | Same (`providers.AcceptsMidConversationSystem`, `providers.SystemAsReminders`; `SXH_FORCE_MID_CONVERSATION_SYSTEM`) |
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
  DeepSeek's `prompt_cache_hit_tokens`) become cache reads and are taken
  out of the input count.
- Price on an anthropic provider, unless the model's `pricing` says
  otherwise:

  | Tokens | Factor of the input price |
  |---|---|
  | Cache read | 0.1 |
  | Five-minute cache write | 1.25 |
  | One-hour cache write | 2 |

  Other providers charge unset cache prices at the input price.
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
