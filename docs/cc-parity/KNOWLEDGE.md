# Claude Code knowledge base

Everything learned about **Claude Code** while building sxh, in one
place, so that no future change has to rediscover it. The facts were
gathered on 2.1.337 and 2.1.339; the parity target is **2.1.346** since
2026-12-12 (owner decision; it was 2.1.341 from 2026-12-10). The facts whose text changed in 2.1.340
or 2.1.341 say so. What changed from 2.1.341 to 2.1.346 is triaged from the official changelog in [diff-2.1.341-2.1.346.md](diff-2.1.341-2.1.346.md) (77 items apply wholly or in part and 1 is to check). On 2026-12-13 every row was confirmed in the 2.1.346 bundle and measured against sxh, and the facts are in each area file's section "Changed in 2.1.345 and 2.1.346". The open facts and requirements were re-measured against dev ee53e32e too; the figures, the 8 work packages of the gap wave and the open owner questions are in [gap-wave-2026-12-13.md](gap-wave-2026-12-13.md). Facts outside those sections still describe 2.1.341 unless they name 2.1.346. This page
is the entry point: it says where each area's facts are, summarises the
facts that matter most, settles the places where the studies disagree,
and explains how to research Claude Code again.

- **Area files** ([knowledge/](knowledge/)) hold the facts, one per
  line: the fact, the bundle symbol or string it was read from, the
  study in this repository that records it (linked), and sxh's status.
  They were consolidated on 2026-12-08 from every study listed in
  [Sources](#sources).
- **Contradictions** between studies are resolved in
  [Contradictions found and resolved](#contradictions-found-and-resolved);
  the raw list is [knowledge/contradictions.md](knowledge/contradictions.md).
- **Method**: [How to research Claude Code](#how-to-research-claude-code);
  each study group's own notes are in
  [knowledge/research-notes.md](knowledge/research-notes.md).
- **Salvaged worktrees** (2026-12-12): what the stopped agents' worktrees
  held, how it was preserved, what of it is on `dev`, and the Claude Code
  facts recovered from them: [knowledge/salvaged-worktrees.md](knowledge/salvaged-worktrees.md).
- **Deliberate differences** of sxh are decided by the owner and listed in
  [../differences-from-cc.md](../differences-from-cc.md); anything else
  that differs is a defect.
- **String-table diff 2.1.341 to 2.1.346** (2026-12-13):
  [strings-2.1.341-2.1.346.md](strings-2.1.341-2.1.346.md) lists what the
  bundles changed that the official changelog does not mention (a new
  `McpEvents` tool, a rewritten `/code-review` prompt, new auto-mode and
  sandbox texts), with sxh's status per row; the facts are in each area
  file's section "Changed in 2.1.345 and 2.1.346".
- **2.1.346 to 2.1.351** (2026-12-17): every changelog item of 2.1.347,
  2.1.348 and 2.1.349 triaged (189 rows), the string-table diff, live
  request captures and the option lists, measured against sxh dev
  1eadb1b8, with a prioritised gap list:
  [diff-2.1.346-2.1.351.md](diff-2.1.346-2.1.351.md),
  [strings-2.1.346-2.1.351.md](strings-2.1.346-2.1.351.md); the facts
  are in each area file's section "Changed in 2.1.347 to 2.1.351".
- **2.1.351 to 2.1.353** (OWN-094, 2026-12-21): every changelog item of
  2.1.352 and 2.1.353 triaged (153 rows), the string-table diff, live
  captures under [captures/cc-2.1.353/](captures/cc-2.1.353/), and the
  state of sxh after the implementation:
  [diff-2.1.351-2.1.353.md](diff-2.1.351-2.1.353.md),
  [strings-2.1.351-2.1.353.md](strings-2.1.351-2.1.353.md); the facts are
  in each area file's section "Changed in 2.1.352 and 2.1.353".
- **2.1.353 to 2.1.354** (OWN-104, 2026-12-22): 160 changelog items
  triaged, string tables and requests compared, nothing implemented yet:
  [diff-2.1.353-2.1.354.md](diff-2.1.353-2.1.354.md), captures under
  [captures/cc-2.1.354/](captures/cc-2.1.354/); the facts are in the area
  files' sections "Changed in 2.1.354".
- **2.1.354 to 2.1.355** (OWN-109, 2026-12-22): no change found for sxh:
  [diff-2.1.354-2.1.355.md](diff-2.1.354-2.1.355.md).
- **2.1.355 to 2.1.358, and server flags** (OWN-122, 2026-12-28): the
  three releases add a block on known malware sources (a server list:
  not applicable to sxh) and little else. New: what 2.1.358 does when a
  real account's server flags are on, measured by seeding them into an
  isolated run (about twenty flags with an effect; eight behaviours built in sxh
  behind `SXH_` switches, among them `EndConversation` and the
  `/notifications` panel; no notification entry could be captured):
  [diff-2.1.355-2.1.358.md](diff-2.1.355-2.1.358.md), captures under
  [captures/cc-2.1.358/flags/](captures/cc-2.1.358/flags/NOTES.md) and
  [captures/cc-2.1.358/malware-block/](captures/cc-2.1.358/malware-block/NOTES.md);
  the facts are in the area files' sections "Changed in / checked on
  2.1.358 (OWN-122)" (17, 07, 08, 04).
- **Gap wave 2026-12-13**: [gap-wave-2026-12-13.md](gap-wave-2026-12-13.md)
  has the current figures (re-measured on dev ee53e32e), the work packages
  and the owner questions; it supersedes remaining.md's figures.
- **What remains**: [remaining.md](remaining.md) is a superseded snapshot (the gaps, partials, owner questions and
  waves as of 2026-12-08, main cf0bba63); most of it is built since. The current state (noted 2026-12-24) is in
  [gap-wave-2026-12-13.md](gap-wave-2026-12-13.md), the later `diff-*.md` studies, each fact's `sxh:` status in the
  area files, and [../tui/traceability.md](../tui/traceability.md) for the requirements.
- **Claude Code 2.1.341 (the parity target until 2026-12-12; now 2.1.346)**:
  [diff-2.1.339-2.1.341.md](diff-2.1.339-2.1.341.md) lists what changed
  since 2.1.339, with live captures of both versions side by side and a
  retarget list per area. On the wire: the compaction prompt lost its
  `<analysis>` draft, auto mode's section gained a sentence, and Bash's
  `run_in_background` description in `-p` grew; dialog key hints are lower
  case.
- **Claude Code 2.1.339**: [diff-2.1.337-2.1.339.md](diff-2.1.337-2.1.339.md)
  lists what changed since 2.1.337 and how it was measured (2.1.339 ships
  no JavaScript source, only bytecode and a string table).

## How to read the facts

- **Version.** A fact is about 2.1.337 unless it names another version.
  Every fact was checked against 2.1.341 by string (all text sxh copies)
  on 2026-12-10; the ones that changed name 2.1.341.
  Studies from 2026-12-01 to 2026-12-05 used 2.1.333 to 2.1.336; their
  facts were not all re-checked on 2.1.337. When a 2.1.337 capture or
  the 2.1.337 bundle says otherwise, the newer source wins.
- **Bundle symbols.** Minified names (`Que`, `xKe`, `R5n`, ...) belong
  to the build they were read from and change in every release. Use them
  only to find the code again in that build; to find it in another
  build, search for a string next to it (a user-visible text, a settings
  key, an environment variable, a `tengu_*` name).
- **Evidence.** The studies label facts **[bundle]** (read in the
  JavaScript of the executable), **[captured]**/**[live]** (a request on
  the wire or a terminal capture), **[observed]** (seen in a run) and
  **[docs]** (code.claude.com documentation, fetched 2026-12-01 for
  2.1.333). Prefer bundle and captures over docs.
- **sxh status** (refreshed for every fact on 2026-12-08 against main
  cf0bba63; `unknown` marks the few that could not be decided).
  `matching` (sxh does the same), `deviation` (an owner
  decision, dated), `not applicable` (needs an Anthropic service or has
  no sxh counterpart), `gap`/`differs` (not done yet, or done
  differently without a decision: a defect to fix), `req` (listed as a
  requirement in [docs/tui/research/requirements.md](../tui/research/requirements.md),
  status not recorded), `?` (the study did not say). The status is the
  one recorded by the study; the code may have moved on since.
- Through the gateway used for the studies, Claude Code runs in its
  **third-party** shape (see [First-party vs third-party](#18-first-party-vs-third-party)):
  some features were seen only in the bundle, never live.


## Areas

Each area gives the file with all its facts, the studies to read first,
and the facts most often needed. Statuses are those recorded by the
studies.

### 1. Architecture and wire

All facts: [knowledge/01-architecture-and-wire.md](knowledge/01-architecture-and-wire.md).
Studies: [prompt-caching.md](prompt-caching.md), [networking.md](networking.md),
[session-sockets.md](session-sockets.md), [research/runtime-dirs.md](research/runtime-dirs.md),
captures in [captures/prompts/](captures/prompts/) and [captures/prompt-caching/](captures/prompt-caching/).

- The main call is `POST /v1/messages?beta=true`; body fields in order
  `model, messages, system, tools, metadata, max_tokens, thinking,
  context_management, output_config, stream` (first party adds
  `diagnostics`; some interactive calls add `safeguards`). Main calls
  carry `max_tokens` 32000, `output_config.effort` and adaptive thinking.
  The `anthropic-beta` list varies by run and by request.
  sxh: matching for the fields it sends.
- `system[0]` is a billing header text block
  (`x-anthropic-billing-header: cc_version=2.1.337.<3 hex>; cc_entrypoint=cli|sdk-cli;`,
  `cc_is_subagent=true;` in subagents); `system[1]` is the identity:
  `You are Claude Code, Anthropic's official CLI for Claude.` interactively,
  `You are a Claude agent, built on Anthropic's Claude Agent SDK.` under
  `-p` and in every subagent. sxh: deviation (no billing header, its own identity).
- User-Agent `claude-cli/<version> (external, cli)`; `x-client-request-id`
  on every request. sxh: own User-Agent (deviation).
- Retries (2.1.336): `CLAUDE_CODE_MAX_RETRIES` default 10, clamp 15;
  500 ms × 2ⁿ up to 32 s plus up to 25 % jitter; `Retry-After` honoured
  but a wait over 60 s fails; `x-should-retry` decides when present.
  `API_TIMEOUT_MS` 600000. sxh: matching.
- Proxy: first non-empty of `https_proxy, HTTPS_PROXY, http_proxy,
  HTTP_PROXY`; `ALL_PROXY` not used for API traffic; `NO_PROXY` forms
  host, `.domain`, `*.domain`, `host:port`, IP, CIDR, `*`; SOCKS refused.
  sxh: matching (since 2026-12-13 a SOCKS proxy fails each request with Claude Code's text, not the daemon's start: internal/netx/proxy.go).
- Local IPC (2.1.336): a daemon per config home at
  `/tmp/cc-daemon-<uid>/<8 hex>/control.sock` with per-session `pty/`
  and `rv/` sockets; a messaging socket per process at
  `$XDG_RUNTIME_DIR/cc-socks/<pid>.sock` (fallback `/tmp/cc-socks-<uid>/`
  when the path exceeds 103 bytes); registry `~/.claude/sessions/<pid>.json`.
  sxh: different by design (sessions live in sxh-daemon and messaging goes through it); each open session also has its own socket, `<runtime dir>/s/<short>.sock` (internal/runtimedir/session.go, [session-sockets.md](session-sockets.md); corrected 2026-12-24).

### 2. System prompt and context assembly

All facts: [knowledge/02-system-prompt-and-context.md](knowledge/02-system-prompt-and-context.md).
Studies: [prompt-caching.md](prompt-caching.md), [captures/prompts/](captures/prompts/),
[research/claude-code-memory.md](research/claude-code-memory.md), [configuration.md](configuration.md).

- The main prompt after the identity begins "You are an agent working
  with the user toward their goals, using your own judgment along the
  way." It splits into a static part and a dynamic part at the marker
  `__SYSTEM_PROMPT_DYNAMIC_BOUNDARY__`; only first party caches the
  static part with global scope.
- The first user message of a turn is `<system-reminder>` blocks
  (CLAUDE.md "Codebase and user instructions are shown below...",
  gitStatus context, attribution) followed by the prompt.
- Environment, model, deferred tools, agent list, skills and date are
  attachments folded into one `role:"system"` message after the user
  message or tool results they follow; Claude models before
  `claude-opus-4-8` and `claude-3-*` get them as `<system-reminder>` user
  content instead (`CLAUDE_CODE_FORCE_MID_CONVERSATION_SYSTEM` forces
  system messages). After a compaction every notice is announced again.
  sxh: matching (OpenAI-compatible providers always get the reminder form).
- Built-in subagent prompts: Explore "You are a file search specialist
  for Claude Code...", Plan "You are a software architect and planning
  specialist...", general-purpose "You are an agent for Claude Code...".
- Instruction memory: managed → user → project → local CLAUDE.md,
  concatenated; the walk goes from just below `/` down to the working
  directory (root never read, no stop at the repository root); `@imports`
  nest at most 4 levels. AGENTS.md is handled by the built-in plugin
  `cc-plugin-agents-md` (2.1.337). Auto memory is model-written files
  under `projects/<slug>/memory/` with a `MEMORY.md` index.

### 3. Tools

All facts: [knowledge/03-tools.md](knowledge/03-tools.md).
Studies: [tool-audit.md](tool-audit.md), [tool-scope.md](tool-scope.md),
[edit-grep.md](edit-grep.md), [read-glob-notebook.md](read-glob-notebook.md),
[web-tools.md](web-tools.md), [research/tool-groups.md](research/tool-groups.md),
[goal-deferral.md](goal-deferral.md).

- Default interactive tool set (2.1.337, captured): loaded `Agent,
  AskUserQuestion, Bash, Edit, ListAgents, Read, ReportFindings,
  ScheduleWakeup, Skill, ToolSearch, Workflow, Write`; deferred behind
  ToolSearch `CronCreate/Delete/List, EnterPlanMode, ExitPlanMode,
  EnterWorktree, ExitWorktree, Monitor, NotebookEdit, SendMessage,
  TaskStop, WebFetch, WebSearch`; opt-in only (named by `--tools` or
  `--allowedTools`) `Glob, Grep, TodoWrite`. sxh: matching (corrected 2026-12-24:
  ReportFindings and Workflow are offered too; TestAlwaysLoadedToolSet pins the loaded set).
- `Task` is still accepted as the Agent tool's old name.
  TaskOutput/BashOutput/KillShell were removed (2.1.336): background
  output is read with Read.
- Tool definitions are embedded in sxh from a live capture
  (`internal/tools/ccdefs/tools.json`); a new capture forces a review of
  every text edit made on top of it.
- Glob orders by modification time, oldest first (`rg --sort=modified`).
  ScheduleWakeup clamps its delay to [60, 3600] s. The area file has one
  section per tool (Bash, Read/Glob/Grep, Edit/Write/NotebookEdit,
  WebFetch, WebSearch, TaskStop/Monitor/TodoWrite/AskUserQuestion, plan
  mode, Agent/SendMessage/ListAgents/cron, ScheduleWakeup, worktrees).

### 4. Permissions and modes (auto mode and its classifier)

All facts: [knowledge/04-permissions-and-modes.md](knowledge/04-permissions-and-modes.md).
Studies: [permission-modes.md](permission-modes.md), [../permissions.md](../permissions.md),
[captures/permission-modes/](captures/permission-modes/).

- Six modes: `default, acceptEdits, plan, auto, bypassPermissions,
  dontAsk`. Footer labels: `⏸ manual mode on`, `⏵⏵ accept edits on`,
  `⏸ plan mode on`, `⏵⏵ auto mode on`, `⏵⏵ bypass permissions on`,
  `⏵⏵ don't ask on` (256-colour 246, 147, 73, 220, 211, 211). sxh:
  matching (owner, 2026-12-07: "word for word").
- Auto mode is the default permission mode in 2.1.337 (banner "Auto mode
  is now Claude Code's default permission mode.").
- Shift+Tab includes bypass only when the session was started with
  `--dangerously-skip-permissions`, `--allow-dangerously-skip-permissions`
  or `--permission-mode bypassPermissions`. sxh: **deviation** (owner,
  2026-12-08: bypass always offered; the daemon still refuses it unless
  allowed), [differences-from-cc.md §8](../differences-from-cc.md).
- The auto-mode classifier is built **in the client** (stages
  `xml_2stage`/`xml_fast`/`xml_thinking`); only the model call goes to
  Anthropic. Order in auto mode: deny rules, ask rules, fast paths
  without the classifier (read-only tools and commands, edits inside the
  working directories, allow rules), then the classifier. When the
  classifier has no usable answer the call is **blocked** (fail closed:
  "Not run · auto mode's check had no usable answer"). sxh: matching.
- Read and Edit permission checks run in a fixed order (deny rules,
  never-read files, outside-directory rules, protected paths `.git`,
  `.claude`, `.vscode`, `.idea`, `.husky`, shell rc files ask even in
  bypass). Rule forms `Read(//abs/**)`, `Edit(~/x/**)`.
- Running as root: `--dangerously-skip-permissions` is refused (exit 1)
  unless `IS_SANDBOX=1` or `CLAUDE_CODE_BUBBLEWRAP` is set.

### 5. Hooks

All facts: [knowledge/05-hooks.md](knowledge/05-hooks.md).
Study: [hooks-lifecycle-study.md](hooks-lifecycle-study.md).

- 2.1.337 knows 35 hook events (bundle array): the 28 of the study plus
  `PostToolBatch, Interrupt, PreModelSwitch, PostModelSwitch,
  DirectoryAdded, MessageDisplay, PreSkillShellCommand`.
- Common payload: `session_id, transcript_path, cwd, hook_event_name`;
  turn events add `prompt_id, permission_mode`; tool events add `effort`.
  `UserPromptSubmit.prompt` is the raw line (a leading `/` included);
  `UserPromptExpansion` follows about 90 ms later for slash commands.
  `PermissionRequest` has no `tool_use_id`.
- User-level hooks run before project-level hooks for the same event.
- The Stop hook block cap is 8 (`CLAUDE_CODE_STOP_HOOK_BLOCK_CAP`); the
  override fires on the 9th block.

### 6. Subagents, agents, background tasks and notifications

All facts: [knowledge/06-agents-and-background.md](knowledge/06-agents-and-background.md).
Studies: [background-wakeup.md](background-wakeup.md), [midturn-queue.md](midturn-queue.md),
[agent-panel.md](agent-panel.md), [agents-hub-parity.md](agents-hub-parity.md),
[agent-hub-research.md](agent-hub-research.md),
[research/claude-code-subagents.md](research/claude-code-subagents.md),
[research/claude-code-messaging.md](research/claude-code-messaging.md),
[goal-deferral.md](goal-deferral.md).

- A background shell's start result tells the model it "will be notified
  when it completes — do not poll that file or sleep while waiting";
  completion arrives as a `<task-notification>` that starts a turn.
  Headless sessions get a different text. sxh: matching.
- The Agent tool in an interactive 2.1.337 session is background only;
  `-p` keeps `run_in_background`. sxh: matching (corrected 2026-12-24: D7, foreground by
  default, was superseded on 2026-12-08: [../tui/plan.md](../tui/plan.md) D7; TestTaskRunsInTheBackgroundByDefault).
- Subagents never count as hub rows; the agent panel and the
  `← N agents · M background tasks` footer show them.
- ScheduleWakeup delay is clamped to [60, 3600] s; a user interrupt
  cancels pending dynamic `/loop` wakeups (not cron tasks); no scheduled
  task fires while a turn runs.
- `/goal` check-ins: every 30 min (`CLAUDE_CODE_GOAL_CHECKIN_MINUTES`),
  backing off ×2 up to 120 min, paused after 3 idle check-ins until the
  user writes.
- Messages typed mid-turn queue (`⎿  Queued · ctrl+x ctrl+s to send now`;
  Up takes them back) and, like task notifications, are taken at the
  next tool result as a `queued_command` attachment in the same request;
  they never interrupt the turn.
- `claude agents` (the hub) groups sessions Needs input / Working /
  Completed; Ctrl+X twice removes (`ctrl+x again to remove`, "archive"
  only for cloud sessions).

### 7. Skills and plugins

All facts: [knowledge/07-skills-and-plugins.md](knowledge/07-skills-and-plugins.md).
Studies: [skill-invocation.md](skill-invocation.md),
[local-command-records.md](local-command-records.md),
[handoff/digest-extensions-partial.md](handoff/digest-extensions-partial.md).

- A slash-invoked skill sends one user message with
  `<command-message>`, `<command-name>`, `<command-args>` and the prompt
  "Base directory for this skill: ..." as a meta companion; no
  Pre/PostToolUse fire. The transcript draws only `❯ /my-skill args`.
- `$ARGUMENTS` is the raw text; `$ARGUMENTS[N]` and `$N` are 0-based;
  with no placeholder, `\n\nARGUMENTS: <args>` is appended.
- `context: fork` runs the skill as a background subagent named after it.
- Plugins, marketplaces and their files are described from the docs
  (2.1.333) in the area file.

### 8. MCP

All facts: [knowledge/08-mcp.md](knowledge/08-mcp.md).
Studies: [research/mcp-advanced.md](research/mcp-advanced.md),
[networking.md](networking.md), [handoff/digest-extensions-partial.md](handoff/digest-extensions-partial.md).

- MCP tools are deferred behind ToolSearch by default.
- `MCP_TIMEOUT` start-up 30 s; `MCP_TOOL_TIMEOUT` default `1e8` ms, a
  per-server `timeout` wins; calls past 2 min go to the background
  (`tengu_mcp_auto_background`, default on). sxh: matching (corrected 2026-12-24: call default 1e8 ms, a per-server
  `timeout` from 1000 ms, background after 2 min: internal/mcp/pool.go DefaultCallTimeout, internal/extensions/module/mcp_calls.go autoBackgroundDelay).
- Elicitation (form and url modes), channels
  (`notifications/claude/channel`, blocked on third-party providers) and
  OAuth (`MCP_OAUTH_CALLBACK_PORT`, no credentials over non-https token
  endpoints except loopback) are described in the area file.

### 9. Settings, CLI flags and configuration precedence

All facts: [knowledge/09-settings-and-configuration.md](knowledge/09-settings-and-configuration.md).
Studies: [configuration.md](configuration.md),
[source-notes/configuration-2.1.337.md](source-notes/configuration-2.1.337.md) (the full key,
flag and variable inventory), [../differences-from-cc.md](../differences-from-cc.md).

- Precedence: `userSettings < projectSettings < localSettings <
  flagSettings < policySettings`. `--setting-sources` limits the first
  three; flag and policy are always added. A settings `env` block is
  applied in the same order.
- `-p` silently ignores a broken settings file and a broken `--settings`
  file, but broken inline `--settings` JSON is fatal.
- Effort: `effortLevel`, per-model `modelSettings.<model>.effortLevel`,
  `maxEffortLevel` caps; `CLAUDE_CODE_EFFORT_LEVEL` overrides.
- sxh deviations: many providers with many models, the daemon section,
  profiles, `~/.sxh` names, no migration before 1.0
  ([differences-from-cc.md](../differences-from-cc.md)).

### 10. Storage layout (`~/.claude`)

All facts: [knowledge/10-storage.md](knowledge/10-storage.md).
Study: [claude-storage.md](claude-storage.md).

- Three places: `~/.claude/` (or `$CLAUDE_CONFIG_DIR`), `~/.claude.json`
  (inside the directory when `CLAUDE_CONFIG_DIR` is set) and
  `<project>/.claude/`.
- Transcripts `projects/<slug>/<session>.jsonl`, slug = working directory
  with every non-alphanumeric character replaced by `-`; subagents under
  `<session>/subagents/agent-<id>.jsonl` plus `.meta.json`; long tool
  output under `<session>/tool-results/`.
- Also `history.jsonl`, `paste-cache/`, `file-history/` (pre-edit copies
  for /rewind), `plans/`, `todos/`, `tasks/`, `shell-snapshots/`,
  `session-env/`, `sessions/<pid>.json`, `jobs/<id8>/state.json`,
  `daemon/`, `backups/.claude.json.backup.<ms>` (five newest).
  `cleanupPeriodDays` (30) removes old sessions.
- sxh: deviation, the same layout under `~/.sxh` and `~/.sxh.json`
  (owner, 2026-12-07).

### 11. Prompt caching, cost and usage

All facts: [knowledge/11-prompt-caching.md](knowledge/11-prompt-caching.md).
Studies: [prompt-caching.md](prompt-caching.md), [research/usage.md](research/usage.md),
[captures/prompt-caching/](captures/prompt-caching/).

- Tools never take a breakpoint. Off first party the system is billing
  header (none), identity (breakpoint), rest (breakpoint); messages get
  breakpoints on the last cacheable block of the last message and the
  one before. Forks (`/btw`, `/compact`, suggestions) set
  `skipCacheWrite`: one breakpoint only.
- First party (`Que = lb() && Zi()`: experimental betas allowed and the
  base URL is Anthropic's) adds `scope:"global"` on the static system part,
  skipped when any MCP tool is not deferred.
- Lifetime, first match wins: `FORCE_PROMPT_CACHING_5M`,
  `CLAUDE_CODE_PROMPT_CACHE_TTL` / `_SUBAGENT_`, settings
  `promptCacheTtl`, agent `experimental.cacheTtl`,
  `ENABLE_PROMPT_CACHING_1H`, then 5 min (API key) or 1 h (subscriber).
- Cost factors of the input price: write 1.25, one-hour write 2, read 0.1.
  sxh: matching for all of the above.

### 12. Compaction

All facts: [knowledge/12-compaction.md](knowledge/12-compaction.md).
Study: [compaction-strategy.md](compaction-strategy.md).

- Threshold = `window − min(maxOutput, 20000) − 13000` (167000 for a
  200k window); `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE` lowers it; warning at
  threshold − 20000. Threshold compaction runs only when the window is
  configured; otherwise Claude Code waits for the API's "prompt is too
  long" and compacts reactively.
- An unrecognised model gets an assumed 1M window.
- The summary request forks the conversation with "CRITICAL: Respond
  with TEXT ONLY...", keeps the last round verbatim, and re-attaches up
  to 5 recent files (5000 tokens each, 50000 total) and invoked skills.
- Without a `<summary>` block the model is asked once more; Claude Code
  then fails. sxh: deviation (keeps the second reply, owner 2026-12-08).
- Three failed auto-compactions in a row stop further attempts.

### 13. ToolSearch and deferral

All facts: [knowledge/13-toolsearch-and-deferral.md](knowledge/13-toolsearch-and-deferral.md).
Studies: [tool-audit.md](tool-audit.md), [goal-deferral.md](goal-deferral.md), [prompt-caching.md](prompt-caching.md).

- `ENABLE_TOOL_SEARCH`: unset/true = on; false = off; `auto` = on when
  deferred tools exceed 10 % of the window; `auto:N`. Off for models
  without `tool_reference` support (claude-3 family).
- On the wire the deferred set is a `DeferredToolPlaceholder` tool with
  `defer_loading:true`; loaded tools then join the list. Under
  `CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS` deferral is off and every
  tool is sent inline.
- The model is told "The following deferred tools are now available via
  ToolSearch. Their schemas are NOT loaded...". Calling one not loaded
  still runs it when the input validates.

### 14. TUI behaviours (footer, keys, spinners, dialogs)

All facts: [knowledge/14-tui.md](knowledge/14-tui.md).
Studies: [footer-parity.md](footer-parity.md), [composer-parity.md](composer-parity.md),
[research/composer-keys.md](research/composer-keys.md), [ux-research.md](ux-research.md),
[animation-research.md](animation-research.md),
[research/claude-code-tui-features.md](research/claude-code-tui-features.md),
[research/btw.md](research/btw.md), [../tui/research/requirements.md](../tui/research/requirements.md).

- Footer left side: the mode indicator (with `(shift+tab to cycle)`),
  then fixed pills, then hints joined by a dim ` · `; `? for shortcuts`
  shows in default mode with an empty composer.
- Spinner: one shared clock, zero paints when idle; the glyph loop
  measured 2.0 s on 2.1.333; `↓ N tokens` is streamed characters ÷ 4.
  Thinking labels change at 10/20/30/45 s. The turn summary reads
  `<Verb> for <dur>` with no tokens or cost.
- Effort keys (2.1.335): Shift+Up or Ctrl+X = raises, Shift+Down or
  Ctrl+X - lowers.
- Paste collapses to `[Pasted text #N +M lines]`.
- `/usage` (aliases `/cost`, `/stats`) opens the Settings dialog with
  Status · Config · Usage · Stats tabs.

### 15. Headless `-p` and SDK

All facts: [knowledge/15-headless-and-sdk.md](knowledge/15-headless-and-sdk.md).
Studies: [research/usage.md](research/usage.md), [local-command-records.md](local-command-records.md),
[handoff/digest-platform-partial.md](handoff/digest-platform-partial.md).

- `-p --output-format json` returns `result, session_id, duration_ms,
  duration_api_ms, num_turns, is_error, total_cost_usd, usage,
  modelUsage, permission_denials, fast_mode_state`.
- `-p` uses `cc_entrypoint=sdk-cli` and the Agent SDK identity line;
  hook payloads report `permission_mode` "default" there.
- Exit code 0 on success, non-zero on failure; SIGTERM exits 143 and runs
  only SessionEnd hooks. sxh: matching (corrected 2026-12-24: D15's distinct exit codes were superseded on 2026-12-10 by Claude Code 2.1.339's; 11 is kept: [../tui/plan.md](../tui/plan.md) D15).
- `--bare` (`CLAUDE_CODE_SIMPLE=1`) skips hooks, skills, plugins, MCP,
  memory and CLAUDE.md discovery.

### 16. Environment variables

All facts: [knowledge/16-env-vars.md](knowledge/16-env-vars.md) (with the
complete list of 1256 names from
[source-notes/configuration-2.1.337.md](source-notes/configuration-2.1.337.md)).

- sxh reads Claude Code's names where it has the function, also under
  `SXH_` (`CLAUDE_CODE_X` / `CLAUDE_X` → `SXH_X`; the `SXH_` name wins);
  the prompt caching switches are read unprefixed.
- `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`, `DISABLE_TELEMETRY`,
  `DO_NOT_TRACK` and similar are accepted by sxh and do nothing.

### 17. Feature flags and gates (GrowthBook)

All facts: [knowledge/17-flags-and-gates.md](knowledge/17-flags-and-gates.md).

- No runtime GrowthBook values were observed: every study ran with
  `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC` or through a gateway, so
  flags took their built-in defaults. The defaults read from the bundle
  include `tengu_copper_thistle` false (alternate footer),
  `tengu_jiggly_mochi` false (Enter sends the queue),
  `tengu_velvet_panda` true (send now), `tengu_dapper_fountain` on
  (summary retry), `tengu_hazel_osprey` false and `tengu_jiggly_blossom`
  off (tool-result clearing), `tengu_mcp_auto_background` on,
  `tengu_onyx_plover` (auto-dream), `tengu_saffron_wren` (goal check-ins).
- Flag caches live in `~/.claude.json` (`cachedGrowthBookFeatures`, ...).

### 18. First-party vs third-party

All facts: [knowledge/18-first-party-vs-third-party.md](knowledge/18-first-party-vs-third-party.md).

- First party only: global cache scope, the scope and diagnosis betas,
  the `diagnostics` field, fast mode, subscription surfaces (plan bars,
  usage limits, one-hour default TTL).
- Through a gateway: WebSearch is hidden, channels are blocked, tool
  search is off for custom base URLs unless forced, an unknown model
  gets a 1M window and a warning, and auto mode cannot run.

### 19. Known quirks

All facts: [knowledge/19-known-quirks.md](knowledge/19-known-quirks.md).

- `ultrathink` runs a turn at xhigh and does nothing at xhigh or max
  (sxh: matching, corrected 2026-12-24: xhigh for the turn, nothing at xhigh or max; TestUltrathinkMapsToXHighEffort).
- `enabledPlugins: false` in user settings is overridden by a project's
  `true`; only `settings.local.json` turns it off.
- `--setting-sources ""` drops all hooks and the project model.
- The hub row lags 5-20 s behind a permission prompt.

### 20. sxh owner decisions measured against Claude Code

All facts: [knowledge/20-owner-decisions.md](knowledge/20-owner-decisions.md)
(decisions D1-D21 and A1-A5 of [../tui/plan.md](../tui/plan.md)) and
[../differences-from-cc.md](../differences-from-cc.md), which is the
authoritative list. Some plan decisions are superseded; see the
contradictions below.


### 23. Code Mode (2.1.346)

All facts: [knowledge/23-code-mode.md](knowledge/23-code-mode.md). Study:
[code-mode-2.1.346.md](code-mode-2.1.346.md).

- Experimental opt-in (`CLAUDE_CODE_EXPERIMENTAL_CODE_MODE=1`, confirmed
  once) in which the model's only tool is `REPL`: JavaScript in one
  persistent VM that calls the session's tools as globals.
- Inner calls keep their own permission checks and hooks; auto mode
  reviews each script once.
- The terminal shows the inner calls; the code is in ctrl+o as a Code row.

## Contradictions found and resolved

Where studies disagree, this table gives the answer and the evidence.
"Bundle" means the 2.1.337 bundle, searched on 2026-12-08 (offsets are
those of that extraction). Rows marked **open** could not be settled.


### 21. Output limits and output-limit recovery

All facts: [knowledge/21-output-limits.md](knowledge/21-output-limits.md).

- Every call sends the model's default output limit (per-model table,
  `CLAUDE_CODE_MAX_OUTPUT_TOKENS` capped at the model maximum).
- A response cut at the limit is continued up to 3 times with a nudge
  chosen by context (UYt, iEs/sIi for subagents, $Ao for compaction),
  then ends with "API Error: Claude's response exceeded …".

### 22. Mods (2.1.339)

All facts: [knowledge/22-mods.md](knowledge/22-mods.md). Studies, with their
reading order, settled disagreements (M1–M7) and open questions (O1–O10):
[../mods/README.md](../mods/README.md).

- A mod is a plugin whose `hooks/hooks.json` lists one JS or TS module
  exporting `register(on, options)`. Hooks are `($, e, next)` middleware
  chains in five tiers. Mods are on by default from 2.1.287.
- Mods run in one Bun worker, each module in its own `node:vm` context,
  with no sandbox. `$` has 24 namespaces with 117 members; there are 64
  engine events, and every `$` call can be hooked by name.
- In 2.1.339 a hook gets 40 s of its own time. A loop that never yields
  crashes the worker, and the mod is unloaded.
- A mod's own tools reach the model as `mcp__<mod>__<tool>` and ask for
  permission. A mod's file, network and process access never asks.
- 2.1.341 keeps the same surface (no `$` member or event added or
  removed); `attribution.text` no longer raises `exemption` or `remedy`,
  and a few doc comments and tool-input fields changed
  ([diff-2.1.339-2.1.341.md](diff-2.1.339-2.1.341.md#mods-api-surface)).

### Settled by the bundle

| # | Topic | Sources that disagree | Answer |
|---|---|---|---|
| 1 | Stream idle timeout cap | [networking.md](networking.md) A2 says "floored at 5 min, capped at 30 min" but cites `iM=F.int({min:300000,max:3600000})` (2.1.336) | `CLAUDE_STREAM_IDLE_TIMEOUT_MS` is floored at 5 min (`Math.max(e??0,300000)`) and **not** capped; the 30 min cap (`gu=1800000`) applies only to the server-provided `stream_idle_timeout_ms`. The cited 3600000 is out of date. |
| 2 | Glob order | [ANSWERS.md](../../ANSWERS.md) 2026-12-06 12:52 "newest first" vs `internal/tools/builtin/glob.go` "oldest first" | Oldest first: the bundle runs `rg` with `--sort=modified`, which is ascending. |
| 3 | Where the auto-mode classifier runs | ANSWERS.md 2026-12-07 11:00 ("on Anthropic's servers") vs `internal/permissions/automode/doc.go` (client side) | Client side: the bundle builds the prompt and picks the stages (`xml_2stage`/`xml_fast`/`xml_thinking`); only the model call goes to Anthropic. |
| 4 | Hook event count | [hooks-lifecycle-study.md](hooks-lifecycle-study.md) lists 28 | 35 in the bundle's event array: add `PostToolBatch, Interrupt, PreModelSwitch, PostModelSwitch, DirectoryAdded, MessageDisplay, PreSkillShellCommand` (some may be internal or gated; not checked). |
| 5 | Plan-mode exit options | [permission-modes.md](permission-modes.md) §2.4 ("Yes, and use auto mode" first), its captures (only "switch to default"), [../tui/research/requirements.md](../tui/research/requirements.md) PLAN-04 and [../tui/research/tui-design.md](../tui/research/tui-design.md) 2.4.2 ("auto-accept edits") | All are conditional. The bundle builder (`cKt`, 2.1.337) offers, in order: with a clear-context option, `Yes, clear context (N% used) and bypass permissions` / `... and use auto mode` / `... and auto-accept edits` (first that applies); then keep-context `bypass` / `Yes, and use auto mode` (auto available) / `Yes, auto-accept edits`; then `Yes, manually approve edits`; `No, refine with Ultraplan in a cloud session` when offered; `No, keep planning` (text input, "shift+tab to approve with this feedback"). |
| 6 | Root and `--dangerously-skip-permissions` | requirements.md PERM-30 names only `IS_SANDBOX=1` | Refused when `getuid()===0` unless `IS_SANDBOX=1` **or** `CLAUDE_CODE_BUBBLEWRAP` is set; the process exits 1. |
| 7 | Detailed-transcript footer | tui-design.md 1.4.4 and requirements.md TERM-08: `v to open in vi` (2.1.333) | 2.1.337 builds `v to open in <editor>` (or `open in editor`). Both right for their version. |
| 8 | Auto-dream | [research/claude-code-memory.md](research/claude-code-memory.md) D31: no such feature (docs, 2.1.334) | It exists: setting `autoDreamEnabled`, gated by GrowthBook `tengu_onyx_plover`. |
| 9 | AGENTS.md | memory study D8 (docs: read as a fallback) vs §7.1 (2.1.335 binary: not read) | 2.1.337 reads it through the built-in plugin `cc-plugin-agents-md` (modes `claude-md`, `claude-md-or-agents-md`, `claude-md-and-agents-md`, managed-only). Both were right at their layer. |
| 10 | `autoMemoryDirectory` in a project's settings | memory study D17 (honoured under workspace trust) vs [source-notes/configuration-2.1.337.md](source-notes/configuration-2.1.337.md) §5 (schema: "Ignored if set in projectSettings") | The code (`lA`) reads policy, flag, then local and project **only under a condition** (`Sg()&&!J_()`, not identified), then user; the trust dialog warns "This folder changes where automatic memory is written (autoMemoryDirectory)". So the schema text is not the whole story; D17 is closer. |
| 11 | Stop-hook block cap | docs digest (8) vs survey row 93 (override seen after the 9th block) | Both: `CLAUDE_CODE_STOP_HOOK_BLOCK_CAP ?? 8` allows 8 and overrides on the 9th. |
| 12 | Hub Ctrl+X wording | [research/agents-panel-live.md](research/agents-panel-live.md) "archive" (2.1.335) vs [agents-hub-parity.md](agents-hub-parity.md) "remove" | `ctrl+x again to ${word(backend)}`: local jobs read "remove", cloud sessions "archive". |
| 13 | Hub glyph `✢` | [agent-hub-research.md](agent-hub-research.md) ("starting…") vs agents-hub-parity.md (a scheduled `/loop` session) | The bundle gives `✢` to loop sessions; a starting row spins. The parity doc is right. |
| 14 | Queue selection-flow hints | [research/composer-keys.md](research/composer-keys.md) §4 (2.1.335, behind `CLAUDE_CODE_KB_COHESION_FIXES`) | The 2.1.337 placeholder function has only `Press up to edit queued messages[, Enter to send them now]`, `Taking your message back…` and `Message @<name>…`: the selection-flow hints are gone. |
| 15 | Paste placeholder | plan D4 and requirements COMP-09 cite the docs threshold (>800 characters or >3 lines) | The token builder is confirmed (`[Pasted text #N]` with no newline, else `[Pasted text #N +M lines]`); **the threshold is still open** (the constant was not found). |

### Settled by captures, later sources or a second reading

| # | Topic | Sources | Answer |
|---|---|---|---|
| 16 | Glob and Grep in the default tool set | `internal/config/shell.go` (opt-in) vs the embedded capture `internal/tools/ccdefs/tools.json` (contains them) | Opt-in: [tool-audit.md](tool-audit.md) (update 2026-12-07) records that the Glob/Grep definitions came from a session that opted into them. The bundle also has `EMBEDDED_SEARCH_TOOLS`. |
| 17 | Monitor and TodoWrite deferral | tool-audit.md §1 (2.1.336: Monitor not deferred, TodoWrite deferred) vs its 2.1.337 table | 2.1.337 capture wins: Monitor deferred, TodoWrite opt-in. |
| 18 | Identity line | [prompt-caching.md](prompt-caching.md) gives the Agent SDK line for subagents only | Captures: interactive main uses "You are Claude Code, Anthropic's official CLI for Claude."; `-p` main and all subagents use "You are a Claude agent, built on Anthropic's Claude Agent SDK." |
| 19 | Beta header list | two 2.1.337 interactive capture sets differ (`inline-tools-2026-09-15`, `advisor-tool-2026-03-01`) | Both real: the list is dynamic per run and per request. Never hard-code it from one capture. |
| 20 | Deferred tools on the wire | prompt-caching.md says sxh never sends `defer_loading` | Claude Code sends a `DeferredToolPlaceholder` tool with `defer_loading:true`, and under `CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS` sends every tool inline (23 instead of 12). An sxh difference the study did not list. |
| 21 | Classifier with no verdict | the header comment of `internal/permissions/automode.go` (asks the user) vs permission-modes.md §2.3/§4.3 and its captures | Fail closed (blocked, reason "Classifier unavailable"); sxh matches; the header comment is stale. |
| 22 | Bypass label and Shift+Tab | ANSWERS.md 2026-12-05 (`⏵⏵ auto on`, owner), [composer-parity.md](composer-parity.md), plan D5 (bypass always, no auto) vs requirements.md PERM-08/27/30 (2026-12-07) vs [../differences-from-cc.md](../differences-from-cc.md) §8 (2026-12-08) | Current: label `⏵⏵ bypass permissions on` (Claude Code's, owner 2026-12-07); Claude Code offers bypass in the cycle only after a launch flag; sxh **always** offers it (owner, 2026-12-08: default → accept edits → plan → bypass → auto), and a refused bypass is skipped (CHANGELOG v0.1.41), not "moves on to default" (PROGRESS 2026-12-03). |
| 23 | Subagents foreground or background | plan D7 (sxh: foreground) vs requirements AGENT-02/TOOL-90 | Claude Code 2.1.337 interactive: always background; `-p` keeps `run_in_background`. D7 was an sxh deviation until it was superseded on 2026-12-08 (plan.md D7: sxh does as Claude Code), so TOOL-90's "as Claude Code" wording no longer conflicts (noted 2026-12-24). |
| 24 | Spinner loop period | [lessons-learned.md](lessons-learned.md) "about 1.4 s" vs [animation-research.md](animation-research.md) §4.1 measured 2.0 s (n=66) | 2.0 s (measured, 2.1.333). Not found in the bundle. |
| 25 | Monitor deadline | docs (default 5 min, max 30) vs requirements TOOL-33 (`timeout_ms` 1000-3600000, capped at 1800000) | Consistent: 60 min is accepted, then capped to 30 (10 under `-p`). |
| 26 | ScheduleWakeup in sxh | [goal-deferral.md](goal-deferral.md) (no clamp, no stop/noop) | Stale: sxh clamps to [60, 3600] s and takes stop/noop (tool-audit.md, 2026-12-07). |
| 27 | Timeout exit code | CHANGELOG v0.1.30 (137) vs v0.1.32 (143) | 143 (SIGTERM). |
| 28 | Effort indicator placement | [ux-research.md](ux-research.md) (2.1.333: header and row below the footer) vs composer-parity captures (2.1.337: notifications row) | Version change; 2.1.337 is the notifications row, and the header omits effort. |
| 29 | Toast placement | tui-design.md 2.1 (right of the footer) vs requirements COMP-35/BG-26 (notifications row, 2.1.336 live) | Notifications row (observed, newer). |
| 30 | Auto-compact threshold | survey row 44 and the docs (~967K for a native 1M window) | The formula of [compaction-strategy.md](compaction-strategy.md) (bundle): `window − min(maxOutput, 20000) − 13000`. |
| 31 | `/agents` | [research/claude-code-subagents.md](research/claude-code-subagents.md) A12 (prints a reminder, 2.1.333) vs [midturn-queue.md](midturn-queue.md) (hidden removed stub, 2.1.336) | Version change; neither is a manager. |
| 32 | `← N agents` counting subagents | agents-hub-parity.md §5 (sxh row) vs [agent-panel.md](agent-panel.md) §2 | Claude Code never counts subagents; the parity row is outdated. |
| 33 | "Claude Code always defers MCP tools" | ANSWERS.md 2026-12-08 04:00 vs `internal/tools/mcp_toolsearch.go` | A simplification: models without tool search and the api.anthropic.com latch (a conversation that ran without ToolSearch stays without it until compacted) are exceptions. |
| 34 | `/loop` and cron expiry | survey rows (3 or 7 days) vs docs (30 days) | The bundle has `recurringMaxAgeMs` 30 days and a per-task default `maxAgeMs` of 7 days, and takes the minimum; so a task created without `maxAgeMs` may still end at 7 days (**open**, not run). |
| 40 | `--bare` and installed mods | two documentation pages disagreed | Settled on 2026-12-10 by the mods studies ([../mods/README.md](../mods/README.md)): `--bare` and `--safe-mode` load no installed plugin code, and built-in mods still load. The docs (create, overview) and the 2.1.339 bundle agree. |

### Still open

| # | Topic | Sources |
|---|---|---|
| 35 | Subscriber cache lifetime: 1 h always ([prompt-caching.md](prompt-caching.md)) or 1 h within included usage and 5 min on credits ([research/usage.md](research/usage.md)) | not checked in the bundle; no subscription was available |
| 36 | `(ctrl+o to expand)` on groups: hidden only in the transcript screen ([research/tool-groups.md](research/tool-groups.md), 2.1.335 code) or hidden by the whole fullscreen renderer (goal-deferral.md, 2.1.337 live) | probably a version change |
| 37 | Auto-memory directory keyed by working directory (schema text "`<sanitized-cwd>`") or by git repository (memory study D16/O20) | the observation was at the repository root and cannot tell them apart |
| 38 | Custom subagents and the parent's auto memory: docs say not loaded (memory study D24), an observation saw it loaded (O18) | unresolved |
| 39 | Preview of a subagent message (`› Message from @general-purpose` with or without the first line) | messaging study O8 vs D29/O24; may differ by message kind |

Disagreements inside sxh's own documents (config location, Ctrl+Q, `--`
handling, a command palette, `-p` trust rows) are listed in
[knowledge/contradictions.md](knowledge/contradictions.md); they are
about sxh, not Claude Code.


## How to research Claude Code

Everything in this file came from four kinds of evidence: the JavaScript
bundle inside the Claude Code executable, requests captured on the wire,
the terminal captured in tmux, and Claude Code's public documentation.
Studies label them **[bundle]**, **[captured]**/**[live]**,
**[observed]** and **[docs]**; when they disagree, the bundle wins for
what the code does and a capture wins for what is actually sent.

### Start with the official changelog (owner, 2026-12-12)

The fastest way to see what changed between two Claude Code versions is
its official changelog. Claude Code keeps a copy at
`~/.claude/cache/changelog.md` (for the account that runs it: one
`## <version>` section per release, newest first). The same text is at
https://code.claude.com/docs/en/changelog and behind `/changelog`
(formerly `/release-notes`). Use it in this order:

1. Read the sections between the two versions. Keep a verbatim excerpt
   in [changelog/](changelog/) and triage every item for sxh in
   `diff-<old>-<new>.md`: applies, applies in part, or not applicable
   (with the reason), with the sxh area and requirement it touches.
2. Confirm each item that applies in the bundle (strings and code) and,
   for interface changes, live in tmux. The changelog says what changed;
   it rarely gives the exact text or the edge cases.
3. Diff the bundles' string tables for what the changelog leaves out
   (wording, prompts, defaults). Changelogs often skip these.

### The binary

- Installed versions live in `/root/.local/share/claude/versions/`
  (`2.1.333`, `2.1.334`, `2.1.336`, `2.1.337`, about 410-430 MB each;
  `2.1.339`, 295 MB).
  The reference is **`/root/.local/share/claude/versions/2.1.337`**.
  Earlier studies used 2.1.334-2.1.336; their minified names differ.
- It is a Bun single-file executable: the JavaScript sits in the file as
  plain text, starting with `// @bun @bytecode` and
  `// Version: 2.1.337`.
- **2.1.341** (300 MB, the parity target) is at
  `~/.local/share/claude-versions/2.1.341` of the agent account (from npm
  `@anthropic-ai/claude-code-linux-x64@2.1.341`, integrity checked), packaged
  like 2.1.339. Its text is in `.cc-bundles/bundle-2.1.341.js`; the
  extractor's exact rules (which reproduce `bundle-2.1.339.js` byte for
  byte) are in `.cc-bundles/README.md` and
  [diff-2.1.339-2.1.341.md](diff-2.1.339-2.1.341.md#how-the-comparison-was-made).
- **2.1.339 (295 MB) is packaged differently:** it holds no JavaScript
  source, only bytecode and a deduplicated string table (file offsets
  98.4-112.7 MB; strings back to back, Latin-1 or UTF-16LE). The
  extraction below does not work on it; compare strings instead, as in
  [diff-2.1.337-2.1.339.md](diff-2.1.337-2.1.339.md#how-the-comparison-was-made).

### Extracting the bundle

The copy used for the 2.1.337 studies is
`/tmp/claude-0/s/246201887044/scratchpad/bundle/bundle.js` (76 MB). It is
**scratch**: a reboot or cleanup removes it. It was made on 2026-12-07 by
locating a known prompt string and cutting the text region around it at
the surrounding runs of NUL bytes:

```sh
mkdir -p "$S/bundle" && cd "$S/bundle"     # S = a scratch directory
python3 -I - <<'EOF'
data = open('/root/.local/share/claude/versions/2.1.337', 'rb').read()
import re
hits = [m.start() for m in re.finditer(rb'You are an agent working with the user toward', data)]
print(hits)                                  # two copies: [176342048, 362518979]
for c in hits:                               # text region = between runs of 4 NULs
    s = data.rfind(b'\x00\x00\x00\x00', 0, c); e = data.find(b'\x00\x00\x00\x00', c)
    print(c, s, e, e - s)
# 2.1.337: the big region (76 MB) is the full bundle, the small one (2.5 MB) a second module
open('bundle.js', 'wb').write(data[347330072:423599881])
open('small.js', 'wb').write(data[175812705:178295221])
EOF
head -c 200 bundle.js        # must start with "// @bun @bytecode" and name the version
```

The offsets are those of 2.1.337; for another version re-run the search
and take the region the script prints (skip the 4 NUL bytes). Any string
known to be in a prompt works as the anchor.

Older studies used `strings -n 6` (or `-n 8`) of the executable, which
splits the bundle on every non-printable byte; that is enough to quote
strings but loses the code around them. The same session also wrote
`all8.txt` (every UTF-8 run of 20+ characters, each prefixed with
`@<offset>`) and `all16.txt` (UTF-16LE runs), which catch strings
stored outside the main bundle.

### Searching the minified bundle

- The bundle has almost no newlines, so `grep -o` with a wide context,
  or `grep -C`, scans the whole 76 MB line repeatedly and **hangs**. Use
  Python slicing instead, always with `python3 -I`:

  ```sh
  python3 -I - <<'EOF'
  s = open('/path/to/bundle.js', encoding='utf-8', errors='replace').read()
  pat = 'skipGlobalCacheForSystemPrompt'
  i = 0
  for _ in range(5):
      j = s.find(pat, i)
      if j < 0: break
      print('=== @', j); print(s[max(0, j-300):j+300]); i = j + 1
  EOF
  ```

  The session kept this as a helper, `find.py <literal> <context> <max>`.
- Anchor on **strings**, never on names: user-visible texts, prompt
  sentences, settings keys, event names, `tengu_*` telemetry names and
  environment variable names survive minification; function and variable
  names (`yj`, `nFi`, `TVn`, ...) change in every release. Quote a
  minified name only together with the version it came from.
- To read one function, find its definition (`function TVn(`) and cut to
  the next module marker (`// @bun` or the matching brace); write the
  slice to a file and format it (`deno fmt` was used) before reading.
- Template literals refer to other constants (`${ny}`); resolve them by
  finding the nearest `,ny=` / `;ny=` definition to the use site (the
  same short name is reused in different modules, so pick the nearest).
- Record offsets only as a convenience: they change with every version.

### Capturing what Claude Code sends

`scripts/cc-capture-proxy.py` is a recording proxy: it forwards to the
gateway at `http://127.0.0.1:4000` and writes every `/messages` request
(path, headers without `authorization`/`x-api-key`, body) as
`NNN.json` under the output directory, in the subdirectory named by the
file `<outdir>/current` (write a new name there to start a new capture
set). The captures in `docs/cc-parity/captures/prompts/` were made with
it.

```sh
python3 -I scripts/cc-capture-proxy.py 4777 "$S/cap" &      # background
echo c1 > "$S/cap/current"
CONF=$(mktemp -d)                                            # isolated config
cd "$S/proj"                                                 # throwaway git project
CLAUDE_CONFIG_DIR=$CONF \
ANTHROPIC_BASE_URL=http://127.0.0.1:4777 ANTHROPIC_API_KEY=sk-dummy \
CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 \
  timeout 300 /root/.local/share/claude/versions/2.1.337 \
  -p "Say hi in three words." --model gpt-6-luna
```

For the interactive interface run the same command without `-p` inside
tmux, on a private socket: `tmux -S "$S/t.sock" new-session -d -x 120 -y 40 ...`,
then `send-keys` and `capture-pane -p` (add `-e` for colours). `tmux -L`
fails on this machine; always `-S <short path>` (socket paths have a
length limit). Unknown model ids such as `gpt-6-luna` make Claude Code
print that it assumes a 1M-token context window; that is expected.

Variables that keep a study clean:

| Variable | Why |
|---|---|
| `CLAUDE_CONFIG_DIR=<empty dir>` | settings, `.claude.json`, projects, sessions all go there instead of `~/.claude` |
| `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` | no telemetry, update checks or GrowthBook fetches (gates then take their built-in defaults; note this when a gate matters) |
| `ANTHROPIC_BASE_URL`, `ANTHROPIC_API_KEY=sk-dummy` (or `ANTHROPIC_AUTH_TOKEN=unused`) | route to the proxy/gateway |
| `ANTHROPIC_SMALL_FAST_MODEL=gpt-6-luna` | the small model (titles, summaries) also goes to the gateway |
| `CLAUDE_CODE_TMPDIR=<dir>` | messaging sockets need a writable directory when `/tmp` belongs to someone else |

The 2026-12-02 isolated hub (lessons-learned §4.2) also set
`CLAUDE_CODE_AUTO_COMPACT_WINDOW=1050000`,
`CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK=1` and
`CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=1`.

### Rules and pitfalls

- **Never touch the owner's `~/.claude`, `~/.claude.json` or live
  sessions.** Every run uses an isolated `CLAUDE_CONFIG_DIR`. Do not open,
  attach to or send keys to the owner's hub or sessions: a "navigation
  keys only" viewer once stopped ten background agents
  ([lessons-learned §4.1](lessons-learned.md)). Studies that must be near
  the owner's settings record `sha256sum ~/.claude/settings.json` before
  and after.
- **Tests must not run with the real HOME.** A test of the storage
  branch ran `sxh -h` with the real HOME and moved `~/.config/sxh` and
  `~/.local/state/sxh` into `~/.sxh` on the owner's machine
  ([ANSWERS.md, 2026-12-07 15:00](../../ANSWERS.md)). Set `HOME`,
  `SXH_CONFIG_DIR` and `CLAUDE_CONFIG_DIR` to temporary directories in
  every test and script that starts a binary.
- **`pgrep -f` / `pkill -f` match their own shell.** A wait loop
  `until ! pgrep -f "<pattern>"; do ...` sees its own command line, which
  contains the pattern, and never ends (PROGRESS.md 2026-12-07; agents
  sat "waiting" for hours). Likewise `pkill -f <pattern>` run through a
  shell kills that shell (exit 143, no output), which once produced an
  empty error `tool_result` that the Anthropic API rejects. Match on a
  PID file, use `pgrep -x`, or build the pattern so it cannot match
  itself (`[s]xh-daemon`).
- The auto-mode classifier of the agent doing the research may refuse to
  launch Claude Code with another configuration directory or to send some
  keys ("Undermining Oversight"); stop and report rather than work around
  it (lessons-learned §4.3).
- Sessions dispatched from the hub start in auto mode, which fails
  through a non-Anthropic gateway; switch with Shift+Tab inside the
  session (lessons-learned §4.2).
- Through a gateway, Claude Code is in its **third-party** shape: some
  first-party features (claude.ai login, remote sessions, GrowthBook
  values fetched from Anthropic) are absent or at their defaults. Say so
  in a study when a finding may depend on it.
- Put captures in the repository only after scrubbing: no keys, no
  session ids that identify the owner, no paths under the owner's home.

## Sources

The studies consolidated here, newest first within each group. Versions
are those the study was made on.

**Salvaged worktrees (2026-12-12)**

- [knowledge/salvaged-worktrees.md](knowledge/salvaged-worktrees.md): the commits, uncommitted work, scratch scripts, audits and the session transcript of thirteen stopped agents' worktrees (work of 2026-12-03 to 2026-12-09), classified against `dev`, with the facts they held.

**Mods, 2.1.339 (2026-12-10)**

- [../mods/README.md](../mods/README.md): the index of the three mods studies (official docs, code, live tmux), which source wins, settled disagreements and open questions.
- [../mods/spec-from-docs.md](../mods/spec-from-docs.md), [../mods/changelog-mods.md](../mods/changelog-mods.md), [../mods/spec-from-code.md](../mods/spec-from-code.md), [../mods/api-surface.md](../mods/api-surface.md), [../mods/event-shapes.md](../mods/event-shapes.md), [../mods/live-captures.md](../mods/live-captures.md) with [captures/](../mods/captures/) and [samples/](../mods/samples/), and the sxh design [../mods/sxh-plan.md](../mods/sxh-plan.md).

**2.1.341, the parity target (2026-12-10)**

- [diff-2.1.339-2.1.341.md](diff-2.1.339-2.1.341.md): string comparison of 2.1.339 and 2.1.341 plus side-by-side live captures ([captures/cc-2.1.341/](captures/cc-2.1.341/)), with the retarget list per area; [cc-2.1.341-options.txt](cc-2.1.341-options.txt): the options list.

**2.1.339 and the parity measure (2026-12-08)**

- [diff-2.1.337-2.1.339.md](diff-2.1.337-2.1.339.md): string-table comparison of 2.1.337 and 2.1.339.
- [remaining.md](remaining.md): wave-1 measure, the remaining work, owner questions and waves.

**2.1.337 studies (2026-12-06 to 2026-12-08)**

- [prompt-caching.md](prompt-caching.md): request layout, breakpoints, lifetimes, first-party test, captures in [captures/prompt-caching/](captures/prompt-caching/).
- [compaction-strategy.md](compaction-strategy.md): thresholds, reactive and partial compaction, summary prompt, breakers.
- [settings-reload.md](settings-reload.md): what Claude Code and sxh do when settings files or API keys change while running, what a user must do, and ways to make it easier (OWN-099).
- [configuration.md](configuration.md) and [source-notes/configuration-2.1.337.md](source-notes/configuration-2.1.337.md): settings files and precedence, every key, flag, subcommand and environment variable.
- [claude-storage.md](claude-storage.md): `~/.claude`, `~/.claude.json`, `<project>/.claude`, and the sxh mapping.
- [background-wakeup.md](background-wakeup.md): background texts given to the model, notifications, wake-ups, interrupts.
- [permission-modes.md](permission-modes.md): modes, cycle, auto mode and the classifier, dialogs, rules.
- [hooks-lifecycle-study.md](hooks-lifecycle-study.md): events, payloads, order.
- [footer-parity.md](footer-parity.md), [agent-panel.md](agent-panel.md), [agents-hub-parity.md](agents-hub-parity.md): footer, agent panel, `claude agents`.
- [goal-deferral.md](goal-deferral.md) (2.1.336 bundle, 2.1.337 live), [skill-invocation.md](skill-invocation.md), [tool-audit.md](tool-audit.md) (2.1.336, with a 2.1.337 update of 2026-12-07).
- [captures/prompts/](captures/prompts/): 26 full requests of one interactive session (title, main, subagents, skills, plan mode, ToolSearch, compaction).

**2.1.334 to 2.1.336 studies (2026-12-03 to 2026-12-06)**

- [networking.md](networking.md), [session-sockets.md](session-sockets.md) (2.1.336): network, retries, proxies, TLS, local IPC.
- [midturn-queue.md](midturn-queue.md), [composer-parity.md](composer-parity.md), [tool-scope.md](tool-scope.md), [local-command-records.md](local-command-records.md), [edit-grep.md](edit-grep.md), [read-glob-notebook.md](read-glob-notebook.md), [web-tools.md](web-tools.md) (2.1.336), [web-search-searxng.md](web-search-searxng.md) (2.1.353: how WebSearch is gated and run, a SearXNG backend through settings.json).
- [research/composer-keys.md](research/composer-keys.md), [research/btw.md](research/btw.md), [research/effort.md](research/effort.md), [research/usage.md](research/usage.md), [research/tool-groups.md](research/tool-groups.md), [research/runtime-dirs.md](research/runtime-dirs.md), [research/mcp-advanced.md](research/mcp-advanced.md), [research/agents-panel-live.md](research/agents-panel-live.md), [research/side-by-side-2026-12-03.md](research/side-by-side-2026-12-03.md), [research/craft-exchange.md](research/craft-exchange.md) (2.1.335).
- [research/claude-code-messaging.md](research/claude-code-messaging.md), [research/claude-code-memory.md](research/claude-code-memory.md) (2.1.334, memory §7 on 2.1.335).

**2.1.333 studies (2026-12-01 to 2026-12-02, copied from the Rust-era project; their "sxh today" columns describe that project)**

- [claude-code-parity.md](claude-code-parity.md) (the matrix), [claude-code-hands-on-journal.md](claude-code-hands-on-journal.md), [ux-research.md](ux-research.md), [animation-research.md](animation-research.md), [agent-hub-research.md](agent-hub-research.md), [research/claude-code-tui-features.md](research/claude-code-tui-features.md), [research/claude-code-subagents.md](research/claude-code-subagents.md), [lessons-learned.md](lessons-learned.md), [07-tui-implementation.md](07-tui-implementation.md).
- [handoff/](handoff/): [survey-sources.md](handoff/survey-sources.md) (110 public sources), [digest-platform-partial.md](handoff/digest-platform-partial.md) and [digest-extensions-partial.md](handoff/digest-extensions-partial.md) (code.claude.com docs digests), [agent-hub-handoff.md](handoff/agent-hub-handoff.md).
- [source-notes/](source-notes/): round-2 trial notes, configuration state, the tmux harness scripts; [craft-status-facts.md](source-notes/craft-status-facts.md) describes the old Rust sxh only.

**sxh's own records**

- [../tui/plan.md](../tui/plan.md) (decisions), [../tui/research/](../tui/research/) (requirements with Claude Code facts per ID, backend audit, TUI design, test plan).
- [../differences-from-cc.md](../differences-from-cc.md): the deliberate differences.
- [CHANGELOG.md](../../CHANGELOG.md), [PROGRESS.md](../../PROGRESS.md), [ANSWERS.md](../../ANSWERS.md): what landed, owner decisions, incidents.
- Code comments citing the bundle: `grep -rn "bundle\|2\.1\.33[0-9]" internal --include=*.go`.

## Keeping this up to date

- A new study goes in `docs/cc-parity/`; add its facts to the matching
  area file in [knowledge/](knowledge/) in the same form (fact, bundle
  symbol or string, linked source, sxh status) and add it to
  [Sources](#sources).
- When Claude Code moves to a new version, re-extract the bundle (below),
  re-check the facts an area depends on by searching their strings, and
  note the version on any fact that changed.
- When an owner decision changes sxh's status, update
  [../differences-from-cc.md](../differences-from-cc.md) first; the
  status columns here are a record, not the authority.
