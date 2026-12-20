# Claude Code 2.1.351: SessionStart hooks after /clear, mcp_tool hooks, plugin InstructionsLoaded (D347-29), 2026-12-20

Offline probes of Claude Code 2.1.351 and sxh 0.1.108 against the parity
stub (scratch HOME, dummy key). `probe-notes.txt` has the commands;
`hooks/` and `plugin/` are the hook scripts, the MCP test server and
the test plugin. Home path and host name scrubbed
(`/home/sxh-user1`, `hostname00`): the scripts no longer run as they are.
Files: `1a-*` SessionStart, `1b-*` mcp_tool, `1c-*` plugin
InstructionsLoaded; `cc` Claude Code, `sx` sxh before the change.

## 1a. SessionStart

- Claude Code runs the hooks when the session opens and at once on
  `/clear`, before any prompt (`1a-cc-hook-stdin.log`).
- After `/clear` (`1a-cc-03-after-clear.ansi`): the banner, then
  `  ⎿  SessionStart:clear says: <systemMessage>` (the row in 248), an
  empty row, then `❯ /clear`. At start the row is under the banner.
- A hook's plain stdout is not on the screen; the model reads it at the
  head of the system-role message: `SessionStart:clear hook success:
  <stdout>`.
- The hook input on clear: session_id (the new one), transcript_path,
  cwd, hook_event_name, `source: "clear"`, no `model`. At a TUI start it
  has `model`; under `-p` it has none.
- sxh before: the hooks ran with the next prompt; the row came under
  `❯ /clear`. Now: `hooks.session_start`, called by the TUI at its start
  and after `/clear` and `/new` (internal/extensions/module/setup_hooks.go
  RunSessionStart, internal/tui/app/session_start_hooks.go; test
  TestSessionStartHooksRunWhenAsked).

## 1b. mcp_tool hook on UserPromptSubmit

- Plain text from the tool reaches the model as `UserPromptSubmit hook
  success: <text>` in the system-role message after the prompt; a JSON
  answer with additionalContext as `UserPromptSubmit hook additional
  context: <text>`. sxh matched (`1b-sx-tui.ansi`).
- Claude Code waits for a server that is still connecting: `-p` with an
  initialize that takes 4 s calls the tool; in the TUI (20 s, prompt
  after 9 s) the spinner reads `(running UserPromptSubmit hook · 5s)`
  until the call.
- sxh before: under `-p` the hook failed at once with `MCP server 'sgn'
  not connected` (`1b-sx-p-stream-json.jsonl`). Now it waits
  (hooks_runner.go hookMCPTool; test TestMCPToolHookWaitsForItsServer).

## 1c. Plugin InstructionsLoaded hooks under -p

Both ran the plugin's hook for the user CLAUDE.md, the project CLAUDE.md
and `.claude/rules/r.md` with file_path, memory_type and `load_reason:
"session_start"`. sxh's input also has turn_id and prompt_id. Matching.

## Seen on the way

- Interactive `sxh --mcp-config <file>` ended with `sxh: --mcp-config:
  denied` in the probe's scratch setup while `-p` worked; not followed up.
