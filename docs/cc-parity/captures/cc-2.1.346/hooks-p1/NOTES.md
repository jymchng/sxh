# Hooks probes for gap-wave package P1 (Claude Code 2.1.346)

Live probes of the binary `2.1.346`, 2026-12-13, with a throw-away `HOME`
(a copy of the onboarded template), `CLAUDE_CONFIG_DIR` inside it, projects
under `/tmp/p1hk/`, and a local recording stub (`stub.py`: it plays tool
calls written in the prompt as `[[tool Name {json}]]` and records each
request). Headless runs use `-p --output-format stream-json --verbose`;
interactive runs use a private `tmux -S` socket, 120x40. Model
`claude-opus-5-5` (the binary's default with an API key).

Scrubbed: every UUID is `00000000-0000-0000-0000-000000000000`, agent ids
are `a0000000000000000`, long runs of `x` are written `x{N}`. `/tmp/p1hk/...`
is the scratch directory.

## Files

- `payloads-*.jsonl`: hook stdin payloads, one per line (every event had a
  dump hook). `h*` are headless, `i*` interactive.
- `async-model-*.jsonl`: per API request, the messages after the first two;
  `role: system` entries are given whole (this is where background hook
  reports arrive).
- `async-transcript-*.jsonl`: the `async_hook_response` attachment rows of
  the session transcripts.
- `prompt-block-*.stream.jsonl` / `.transcript.jsonl`: stream-json output
  and transcript rows of a blocked prompt. `ups.sh` is the hook.
- `tui-*.txt` / `.ansi`: screens.
- `pe.stream.jsonl`: the hook_started/hook_response lines of run `pe`.

## 1. `model` and `context_window` (D345-05)

`model` is a string id; `context_window` is `{"context_window_size": N}`
and nothing else:

    "effort":{"level":"high"},"model":"claude-opus-5-5","context_window":{"context_window_size":1000000}

Both come right after `effort` (after `agent_type` and before
`hook_event_name`). Events that carry both: PreToolUse, PostToolUse,
PostToolUseFailure, PermissionRequest, PermissionDenied, Stop,
SubagentStop. These are exactly the events that carry `effort`.

Events without them: UserPromptSubmit, SubagentStart, Notification,
PreCompact, PostCompact, SessionEnd, SessionStart.

SessionStart has its own older `model` (string) and no `context_window`:
seen with source `startup` in an interactive session and with source
`compact`; not seen with `startup` under `-p`, nor with `resume`, `fork`,
`clear`.

Key lists (in order; `session_title` left out, see section 4):

| Event | Keys |
|---|---|
| PreToolUse | `session_id,transcript_path,cwd,prompt_id,permission_mode,effort,model,context_window,hook_event_name,tool_name,tool_input,tool_use_id` |
| PostToolUse | `session_id,transcript_path,cwd,prompt_id,permission_mode,effort,model,context_window,hook_event_name,tool_name,tool_input,tool_response,tool_use_id,duration_ms` |
| PostToolUseFailure | `session_id,transcript_path,cwd,prompt_id,permission_mode,effort,model,context_window,hook_event_name,tool_name,tool_input,tool_use_id,error,is_interrupt,duration_ms` |
| PermissionRequest | `session_id,transcript_path,cwd,prompt_id,permission_mode,effort,model,context_window,hook_event_name,tool_name,tool_input[,permission_suggestions]` (no `tool_use_id`; AskUserQuestion had no `permission_suggestions`) |
| PermissionDenied | `session_id,transcript_path,cwd,prompt_id,permission_mode,effort,model,context_window,hook_event_name,tool_name,tool_input,tool_use_id,reason` |
| Stop | `session_id,transcript_path,cwd,prompt_id,permission_mode,effort,model,context_window,hook_event_name,stop_hook_active,last_assistant_message,background_tasks,session_crons` |
| SubagentStop | `session_id,transcript_path,cwd,prompt_id,permission_mode,agent_id,agent_type,effort,model,context_window,hook_event_name,stop_hook_active,agent_transcript_path,last_assistant_message,background_tasks,session_crons` |
| SubagentStart | `session_id,transcript_path,cwd,prompt_id,agent_id,agent_type,hook_event_name` |
| UserPromptSubmit | `session_id,transcript_path,cwd,prompt_id,permission_mode,hook_event_name,prompt` |
| Notification | `session_id,transcript_path,cwd,prompt_id,hook_event_name,message,notification_type` |
| PreCompact | `session_id,transcript_path,cwd,prompt_id,hook_event_name,trigger,custom_instructions` |
| PostCompact | `session_id,transcript_path,cwd,prompt_id,hook_event_name,trigger,compact_summary` |
| SessionEnd | `session_id,transcript_path,cwd,prompt_id,hook_event_name,reason` |

`/compact` also fired two SubagentStop payloads with `agent_type: ""`.

## 2. Background (`async: true`) hooks (D345-08)

**Exit 2.** The model gets, at the next API request after the hook ends:

    <Event>:<matcher value> hook ran in the background and exited with code 2, so it didn't block anything. Its stderr: <stderr, trimmed>

for example `PostToolUse:Bash hook ran in the background and exited with
code 2, so it didn't block anything. Its stderr: ASYNC2-STDERR-TEXT`.

- Transcript row: attachment `{"type":"async_hook_response","processId":"async_hook_<pid>","hookName":"PostToolUse:Bash","hookEvent":"PostToolUse","toolName":"Bash","response":{"systemMessage":"<the text>"},"stdout":"…","stderr":"…\n","exitCode":2}`,
  rendered `<system-reminder>\n<the text>\n</system-reminder>`,
  `renderedRole: "system"`. On the wire with this model it was a
  `{"role":"system","content":[{"type":"text","text":"<the text>"}]}`
  message placed after the latest tool_result (no system-reminder tags).
- Several reports collected for one request are one message, joined with
  a blank line (`\n\n`), in the order the hooks ended. 130 short reports
  went out whole (`async-model-pb130.jsonl`).
- A report that ends after the turn's last request is delivered with the
  next turn (interactive run: the second tool's report came with the next
  prompt). Under `-p` it is lost when the run ends.
- Seen for PreToolUse, PostToolUse and PostToolUseFailure. For
  SessionStart and UserPromptSubmit the attachment row is written with
  `response: {}` and nothing goes to the model (`async-transcript-pe-*`).
  An async Stop hook left no row under `-p` (not determined for an
  interactive session).
- Long stderr: over 10,000 characters it keeps the first 5,000 and the
  last 5,000 around `\n\n... [N characters truncated] ...\n\n`
  (`async-model-pbone.jsonl`: 40,010 characters gave
  `[30010 characters truncated]`).
- Collapse: reports are added while their total stays within a budget;
  the rest of that round is dropped and the last report shown gets one
  more line, `\n<N> more background hook reports were left out.`
  Measured: 40 reports of 1,119 characters gave 26 shown and
  `14 more background hook reports were left out.`; 18 reports of 6,119
  gave 4 shown and 14 left out. So the budget is between 29,094 and
  30,213 characters of report text (30,000 fits both; the exact figure
  and whether separators count were not determined). It is a size
  budget, not a count. The left-out reports are stored with
  `response: {}` and are not sent later.

**Other failures (exit 1, exit 127).** Nothing goes to the model
(`response: {}`, not rendered). Exit 0 stdout does not go to the model
either. The user sees a notice in the transcript
(`tui-async-notices.txt`):

    ∷ PostToolUse:Bash hook failed
      FAIL1-STDERR

and for exit 2:

    ∷ PostToolUse:Bash hook reported a problem
      ASYNC2-STDERR

The title is italic in colour 211, the stderr line in colour 246
(`tui-async-notices.ansi`). Two Bash calls in the turn each ran the
failing hook, and the screen showed one `hook failed` notice; whether a
repeat is merged or arrived late was not determined.

## 3. UserPromptSubmit block (05:95)

The blocked prompt never reaches the model (no API request) and no user
row is written. The transcript gets one row `type: system, subtype:
informational, level: warning, preventContinuation: true,
promptSubmitEnding: {ending: {kind: "blocked_by_hook", reason: …},
promptKept: false}`. Its `content` is also the `result` of `-p` (with
`subtype: success`, `is_error: false`, `num_turns: 0`):

| Hook answer | Text |
|---|---|
| exit 2, stderr `EXIT2-STDERR-REASON\n` | `UserPromptSubmit operation blocked by hook:\n[/tmp/p1hk/scripts/ups.sh]: EXIT2-STDERR-REASON\n\n\nOriginal prompt: hello BLOCK-EXIT2 world` (stderr keeps its newline, so three `\n`) |
| `{"decision":"block","reason":"JSON-BLOCK-REASON"}` | `UserPromptSubmit operation blocked by hook:\nJSON-BLOCK-REASON\n\nOriginal prompt: hello BLOCK-JSON world` |
| the same plus `hookSpecificOutput: {hookEventName: "UserPromptSubmit", suppressOriginalPrompt: true}` | `UserPromptSubmit operation blocked by hook:\nJSON-BLOCK-REASON` |
| the same with a top-level `suppressOriginalPrompt: true` | not honoured: the `Original prompt:` part stays |
| `{"decision":"block"}` | `UserPromptSubmit operation blocked by hook:\nBlocked by hook\n\nOriginal prompt: …` |
| `{"continue":false,"stopReason":"STOP-REASON-TEXT"}` | `Operation stopped by hook: STOP-REASON-TEXT`; here the prompt is kept (`promptKept: true`, a user row is written, plus a meta row with the same text and `hookText: true`), still no API request |

stream-json also has `prompt_submit_outcome: {kind, prompt_kept, reason}`
on the system line.

TUI (`tui-block-*.txt`): the same text as a `∷` notice, the reason and
`Original prompt:` lines indented two columns; and the blocked prompt is
put back into the composer, in all three block cases (with
`suppressOriginalPrompt` too).

2.1.337 code: the `Original prompt:` part is also left out when the
submitted text differs from what was typed (`o!==e`) and in two internal
cases, besides `suppressOriginalPrompt === true`.

## 4. SessionStart sources and `session_title` (05:107, 09:149)

| Case | Payload after `session_id, transcript_path, cwd` |
|---|---|
| startup, `-p` | `hook_event_name, source: "startup"` |
| startup, interactive | `… source: "startup", model: "claude-opus-5-5"` |
| `-p --resume <id>`, `--continue`, interactive `--resume` | `… source: "resume", seconds_since_last_response, context_tokens, prompt_cache_likely_expired, estimated_cache_write_usd` |
| `--resume <id> --fork-session` | the same with `source: "fork"` |
| `/clear` | `… source: "clear"` only |
| `/compact` | `prompt_id, hook_event_name, source: "compact", model` (fired between PreCompact and PostCompact) |

`session_title` is present only when the session has a title, placed
right after `source` (after `model` for compact): seen after
`/rename Probe Title` for compact, resume, fork (the fork has the same
title) and clear, and for startup with `--name 'Named Start'`.

`/clear` in a session with turns fired SessionEnd `reason: "clear"` and
then SessionStart `clear`; right after an interactive resume with no new
turn only SessionStart `clear` was seen.

Not probed: SessionStart after an automatic compaction.

## 5. Other

**D346-17.** With a UserPromptSubmit hook that sleeps 10 s, `/goal reach
the moon` followed by a second message while the hook ran: the message
is queued (`Queued · ctrl+x ctrl+s to send now`), `Goal set:` is printed
once, and the queued message runs as its own turn afterwards
(UserPromptSubmit, Stop, UserPromptSubmit, Stop). With ctrl+x ctrl+s
(send now) during the hook: `Goal set: reach mars` once, UserPromptSubmit
fired for `/goal reach mars` and for the message, one Stop, and one API
request holding the `/goal` rows once followed by the message.

**05:27.** Esc on the AskUserQuestion dialog: hooks fired were
PreToolUse, PermissionRequest, Notification (`permission_prompt`) and
nothing else: no PostToolUse, no PostToolUseFailure, no Stop
(`payloads-i1.askesc.jsonl`). The screen shows `● Declined to answer
Claude's questions:` / `⎿  · Which color? (Red / Blue)`. The model gets,
with the next prompt, a tool_result with `is_error: true` and `The user
doesn't want to proceed with this tool use. The tool use was rejected
(eg. if it was a file edit, the new_string was NOT written to the file).
STOP what you are doing and wait for the user to tell you how to
proceed.`, then the text `[Request interrupted by user for tool use]`.
