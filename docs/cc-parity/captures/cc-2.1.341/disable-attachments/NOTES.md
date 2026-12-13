# CLAUDE_CODE_DISABLE_ATTACHMENTS and simple mode: Claude Code 2.1.341 (OWN-022)

## How the captures were made

2026-12-13, Claude Code 2.1.341 (the linux-x64 binary), `claude -p "say hi"`
run with `env -i` (PATH, TERM, a fresh HOME and CLAUDE_CONFIG_DIR under
`/tmp/probe/<case>/home`, the working directory a fresh git repository
`/tmp/probe/<case>/ws`), `ANTHROPIC_BASE_URL` pointing at a local stub of
the Messages API that records each request and answers `ok`, a dummy key,
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, never logged in. Each file is
a summary of the one request of the run: the tool names, the system blocks
(the long default prompt cut to its first characters and its length) and
every message's text blocks. The device id and the session id are left out.
The code read beside the captures is the 2.1.337 bundle (`oVi`, `f3r`,
`qFn`, `tUs`; 2.1.341 ships bytecode).

## Files and what they show

- `base.json`: no variable. System prompt: billing header, the SDK identity
  line, the default prompt (7042 characters). The first user message holds
  the git status and the attribution reminder before the prompt. The system
  message after it: `# Environment`, the model line, the deferred tools,
  the agent types (with the concurrency note), the skill listing, the
  date. 12 tools.
- `noatt.json`: `CLAUDE_CODE_DISABLE_ATTACHMENTS=1`. The same system prompt
  and first user message. The system message is the short list in the
  order the code builds it: the agent types (with the concurrency note),
  `# Environment`, the model line, then the date (which another builder
  makes). No deferred tools, no skill listing. The same 12 tools.
- `bare.json` (`--bare`) and `simple.json` (`CLAUDE_CODE_SIMPLE=1`): the
  system prompt is the billing header, the identity line and
  `CWD: <dir>\nDate: 2026-12-13`, nothing else. The only user message is
  the prompt: no git status, no attribution reminder. The system message
  is empty: no environment, model, agent types, skills or date. 3 tools
  (Bash, Edit, Read).
- `simple0.json`: `CLAUDE_CODE_SIMPLE=0` is not simple mode: the request is
  `base.json`'s.

## From the 2.1.337 code

- `qFn() = Boolean(CLAUDE_CODE_DISABLE_ATTACHMENTS || CLAUDE_CODE_SIMPLE)`;
  `f3r(e) = qFn() || e.options.bareFork`.
- `oVi` under `f3r`: `$me` (the queued and wake messages); with
  `CLAUDE_CODE_SIMPLE` nothing more; else, in this order, `GYt` when `WYt`
  (connector download notes, a critical_system_reminder), `qXo` (connector
  data isolation), `zXo` (connector files held), `Xei`
  (agent_listing_delta), `Blo` (sandbox_instructions), `qei` (`m9o`
  environment, `g9o` model, `h9o` output_style_instructions and language,
  `Vei` auto_mode_rules, `Kpt` proactivity, first_week), `AMa` (the
  spawned-loop memory withdrawal). The first three, proactivity and
  first_week are left out for a bare fork.
- Skipped with the rest of `oVi`: at_mentioned_files, mcp_resources,
  agent_mentions, skill_mentions, deferred_tools_delta,
  mcp_instructions_delta, mcp_dropped_tools_delta, changed_files,
  nested_memory, dynamic_skill, skill_listing, plugin_rules, plan_mode,
  plan_mode_exit, auto_mode, todo_reminders, teammate_mailbox,
  total_tokens_reminder, ide_selection, output_style, diagnostics,
  unified_tasks, async_hook_responses, memory_update, token_usage.
- After a compaction (2.1.337 @85932903) the re-announcement is not
  behind `f3r`, except the skill listing (`f3r(o)?[]:await H5o(o,s)`),
  the plugin rules and the agent ask notice: the deferred tools, the agent
  types, the MCP instructions and dropped tools, the sandbox instructions,
  the environment and the model are announced again.
- The bare prompt: `tUs` with `decisions.kind === "bare"` returns one
  section, `` `CWD: ${cwd}\nDate: ${date}` ``, or none with
  `excludeDynamicSections`.

sxh: `internal/application/attachments_gate.go` (the notice gate),
`internal/runtime/agent` (`Hooks.NoticeGates`, `ModelSettings.Bare`);
tests TestAttachmentsGate (internal/server), TestGateNotice,
TestNoticeGates, TestBareSystemPrompt.
