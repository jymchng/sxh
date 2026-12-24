# Claude Code 2.1.337: hooks and lifecycle study

Recorded 2026-12-07 on `/root/.local/bin/claude` 2.1.337 with throwaway projects,
an isolated `CLAUDE_CONFIG_DIR`, a logging proxy in front of the gateway (so the
exact `/v1/messages` bodies were captured), hook scripts logging every event, and
the TUI driven in tmux (120x30). Model `gpt-6-luna` through the local gateway.
Nothing in `~/.claude` was touched. Facts marked "(bundle)" come from reading the
JavaScript embedded in the binary, not from a run.

Environment quirks seen while recording (not parity targets):

- On this build the default permission mode in an interactive session is **auto**
  (`permission_mode: "auto"` in hook payloads); `-p` reports `"default"`.
- The very first Enter after starting the TUI sometimes only types into the
  composer (paste detection); send Enter again.
- Hook events listed in the bundle: SessionStart, Setup, UserPromptSubmit,
  UserPromptExpansion, PreToolUse, PostToolUse, PostToolUseFailure,
  PermissionRequest, PermissionDenied, Notification, Stop, StopFailure,
  SubagentStart, SubagentStop, PreCompact, PostCompact, SessionEnd,
  InstructionsLoaded, CwdChanged, FileChanged, ConfigChange, TaskCreated,
  TaskCompleted, TeammateIdle, WorktreeCreate, WorktreeRemove, Elicitation,
  ElicitationResult. **UserPromptExpansion** is new relative to the older study.
  The full 2.1.337 list has 35 events (bundle, 2026-12-08): the above plus
  PostToolBatch, StopFailure, Interrupt, PreSkillShellCommand,
  PreModelSwitch, PostModelSwitch, DirectoryAdded and MessageDisplay. See
  section 4 for each one and sxh's status.
- User-level hooks fire before project-level hooks for the same event
  (`stop_hook_summary` lists them in that order).

Common fields of every hook payload (stdin JSON): `session_id`, `transcript_path`
(`<CLAUDE_CONFIG_DIR>/projects/<cwd with / and . replaced by ->/<session_id>.jsonl`),
`cwd`, `hook_event_name`. Most turn-scoped events add `prompt_id`, `permission_mode`;
tool and Stop events add `effort: {"level": "high"}`.

---

## 1. Skills and custom commands

Setup: `.claude/skills/my-skill/SKILL.md` (frontmatter `name`, `description`; body
uses `$ARGUMENTS`), `.claude/commands/x.md` (frontmatter `description`; body uses
`$ARGUMENTS`). Extra skills: `plain-skill` (no placeholder), `hint-skill`
(`argument-hint: "[file] [mode]"`, body uses `$0`, `$1`, `$ARGUMENTS`).

### 1.1 The slash menu

Typing `/my-sk` shows one row above the composer, no box:

```
  ❯ /my-skill                   Test skill that echoes its arguments (project)
────────────────────────────────────────────────────────────────────────────────
❯ /my-sk
```

Typing `/x` lists `/x  Test custom command x (project)` first, then `/exit`,
`/export`, `/context`, `/sandbox`. Row format: `/name`, padded description,
source in parentheses (`(project)`).

- **Enter on a partially typed name runs the selected entry immediately.** Typed
  `/my-sk` + Enter: the transcript shows `❯ /my-skill` and the turn starts. The
  same happens with `/hint-sk` + Enter for a skill that has `argument-hint`
  (so the hint does not make Enter "complete only"; the entry ran with empty args).
- **Tab completes only**: `/plain-sk` + Tab leaves `/plain-skill` in the
  composer (cursor after it), nothing runs.
- Typing the full line with args (`/my-skill some args` + Enter) runs with those
  args; the menu does not interfere.
- A skill file created mid-session is announced to the model only after it shows
  up in the menu (`⎿  2 skills available` appears in the transcript, and a
  `skill_listing` attachment is stored); asking the model for an unannounced skill
  made it answer "isn't in the available skills list".

### 1.2 What the screen shows

Slash invocation, normal view:

```
❯ /my-skill
● DONE
✻ Sautéed for 8s · done 3:13 AM

❯ /my-skill some args
● some args
  DONE
✻ Worked for 2s · done 3:14 AM
```

The user line is the raw typed text (`/my-skill some args`). The skill body, the
"Base directory" line and the command tags are never displayed. In Ctrl+O
transcript mode the same lines appear, plus a right-aligned
`03:13 AM gpt-6-luna` row under each user line and the footer
`Showing detailed transcript · ctrl+o to toggle · ↑/↓ to scroll · v to open in vi · ? for shortcuts   verbose`.
The hidden meta message is not shown there either.

Skill tool call by the model:

```
❯ Use the Skill tool to invoke the skill my-skill with args zzz yyy. Then follow it.
● Skill(my-skill)
  ⎿  Loaded skill
● zzz yyy
  DONE
```

The `args` are not displayed on the tool row.

### 1.3 Hook payloads (slash invocation)

`/my-skill some args` Enter produces, in order, `UserPromptSubmit` then
`UserPromptExpansion` (about 90 ms later, before any model request):

```json
{"hook_event_name":"UserPromptSubmit","prompt_id":"c4ccf067-...","permission_mode":"auto",
 "prompt":"/my-skill some args"}
{"hook_event_name":"UserPromptExpansion","prompt_id":"c4ccf067-...","permission_mode":"auto",
 "expansion_type":"slash_command","command_name":"my-skill","command_args":"some args",
 "command_source":"projectSettings","prompt":"/my-skill some args"}
```

- `prompt` is the raw typed line, unexpanded, leading `/` included.
- No-arg run: `"command_args":""`, `"prompt":"/my-skill"`.
- Custom command `/x hello there`: same shape, `command_name:"x"`,
  `command_args:"hello there"`, `command_source:"projectSettings"`.
- Then `Stop` as usual: `{"prompt_id","permission_mode","effort":{"level":"high"},
  "stop_hook_active":false,"last_assistant_message":"DONE","background_tasks":[],"session_crons":[]}`.
- No PreToolUse/PostToolUse for a slash-invoked skill (no tool is involved).

Model-invoked skill (`Skill` tool), auto mode, **no PermissionRequest event** (the
JSONL records `permissionDecision: {"decision":"accept","source":"config"}`):

```json
{"hook_event_name":"PreToolUse","tool_name":"Skill",
 "tool_input":{"skill":"my-skill","args":"zzz yyy"},"tool_use_id":"call_99bf...",
 "prompt_id":"...","permission_mode":"auto","effort":{"level":"high"}}
{"hook_event_name":"PostToolUse","tool_name":"Skill",
 "tool_input":{"skill":"my-skill","args":"zzz yyy"},
 "tool_response":{"success":true,"commandName":"my-skill"},
 "tool_use_id":"call_99bf...","duration_ms":193, ...}
```

`Skill` tool schema: `{skill: string (required), args: string}`; description says
`skill` is "exact name from the listing, no leading slash".

### 1.4 What the model receives

Slash `/my-skill` with no args. The wire request, one `user` message with three
text blocks (first request of the session; the attribution reminder block is only
on the first user message), then a `role:"system"` message:

```
user[0]  <system-reminder>\nAttribution for git commits ... </system-reminder>\n
user[1]  <command-message>my-skill</command-message>\n<command-name>/my-skill</command-name>\n
user[2]  Base directory for this skill: /var/tmp/ccr/s1/proj/.claude/skills/my-skill\n\n# My Skill Body\nLine one of the skill body.\nArguments were: \nLine three. Just reply with the word DONE after repeating the arguments.\n
system   # Environment\nYou have been invoked in the following environment: ... (cached block)
```

With args (`/my-skill some args`) the command block gains a third tag:

```
<command-message>my-skill</command-message>
<command-name>/my-skill</command-name>
<command-args>some args</command-args>
```

and the body has `$ARGUMENTS` replaced: `Arguments were: some args`.
`<command-args>` is omitted when there are no args.

Argument substitution rules observed (skill body):

| Case | Result |
|---|---|
| `$ARGUMENTS` present, no args | replaced by the empty string (`Arguments were: `) |
| `$ARGUMENTS` present, args `some args` | `Arguments were: some args` |
| `$0`, `$1` (0-based positional) with args `a.txt fast` | `First arg: a.txt ; second: fast ; all: a.txt fast` |
| `$0`, `$1` with **no** args | left **literal**: `First arg: $0 ; second: $1 ; all: ` |
| no placeholder in body, args `foo bar` | body unchanged, then `\n\nARGUMENTS: foo bar` appended (body ended in `\n`, so the text is `...PLAINDONE.\n\n\nARGUMENTS: foo bar`) |
| no placeholder, no args | body unchanged, nothing appended |

The body text is the SKILL.md content after the frontmatter, trailing newline kept
(file content in the block ends with `\n`); the skill message is prefixed by
`Base directory for this skill: <abs dir of the skill>` + blank line.

**Custom command** (`.claude/commands/x.md`, `/x hello there`): two blocks only,
**no "Base directory" line**:

```
user[a]  <command-message>x</command-message>\n<command-name>/x</command-name>\n<command-args>hello there</command-args>\n
user[b]  Custom command body line 1.\nArgs: hello there\nReply with the word XDONE.\n
```

Mid-session skill-list updates arrive as a `role:"system"` message in the
messages array: `The following skills are available for use with the Skill
tool:\n\n- hint-skill: Skill with arg hint\n- plain-skill: ...`. The first
request carries the full listing inside the first system-role block
(`- fresh-skill: Fresh skill for first invoke`, `- my-skill: ...`, `- x: Test
custom command x` (commands are listed with skills), then bundled skills).

Model-invoked `Skill` tool, wire messages:

```
assistant tool_use {"id":"call_99bf...","name":"Skill","input":{"skill":"my-skill","args":"zzz yyy"}}
user      tool_result {"tool_use_id":"call_99bf...","content":"Launching skill: my-skill"}
          + text block "(Re-invocation of /my-skill — the skill instructions were previously loaded; the arguments or dynamic output below are new.)"   (only when the skill was already loaded in this session)
          + text block "Base directory for this skill: <dir>\n\n<body with $ARGUMENTS replaced>\n"
```

First-time model invocation (fresh skill) has the same tool_result
`Launching skill: fresh-skill` and the Base-directory text block **without** the
re-invocation line. The extra blocks live in the same user message as the
tool_result.

A session title request is made on the first prompt, in parallel: a no-tools
`/v1/messages` call whose user text is `<session>\n/my-skill\nTest skill that
echoes its arguments\n</session>\n\nWrite the t...` (for a slash prompt the title
input is the command name plus the skill description, not the expanded body).

### 1.5 Session JSONL (`isMeta` etc.)

Slash skill, in order (noise fields omitted):

```json
{"type":"user","parentUuid":null,"promptId":"399b4e2b-...",
 "message":{"role":"user","content":"<command-message>my-skill</command-message>\n<command-name>/my-skill</command-name>"},
 "origin":{"kind":"human"},"turnOrigin":"human","turnPromptId":"399b4e2b-...",
 "turnPosition":{"promptIndex":1,"turnIndex":1}}
{"type":"user","parentUuid":"<previous uuid>","promptId":"399b4e2b-...",
 "message":{"role":"user","content":[{"type":"text","text":"Base directory for this skill: .../my-skill\n\n# My Skill Body\n...\n"}]},
 "isMeta":true,"turnCompanion":true,"rowSource":"local"}
```

- The visible row has `content` as a **string** holding only the tags (with
  `<command-args>` when present, no trailing `\n`; the wire adds `\n`).
- The hidden row has `isMeta:true`, `turnCompanion:true`, `rowSource:"local"`,
  content as an array of one text block; custom command: same row without the
  "Base directory" line.
- Typed prompts carry `"permissionMode":"auto"`, `"promptSource":"typed"`; the slash
  row does not carry `promptSource`.
- After them: `attachment` rows (`environment`, `model`, `deferred_tools_delta`,
  `agent_listing_delta`, `skill_listing` with `{content, skillCount, isInitial,
  names, digests}`, `command_permissions`, `date`, ...), `api-request-*` rows, then
  the assistant row, which carries `"attributionSkill":"my-skill"`.
- `ai-title` row (`"My-skill argument echo"`) appears after the first turn.
- Model-invoked skill: assistant tool_use row; user tool_result row with
  `toolUseResult:{"success":true,"commandName":"my-skill"}` and
  `permissionDecision:{"decision":"accept","source":"config"}`; then two
  `isMeta:true, turnCompanion:true` user rows with `sourceToolUseID` set: the
  re-invocation line as a plain **string** content row (only on re-invocation),
  and the Base-directory row as a text block array.
- `system` rows: `stop_hook_summary` (`hookCount`, `hookInfos[{command,durationMs}]`,
  ...) and `turn_duration` (`durationMs`, `messageCount`).

### 1.6 Parity notes

- Enter on the highlighted menu row runs it; Tab completes.
- Hook payload `prompt` is the raw `/name args` line; add `UserPromptExpansion`
  if hooks are ever mirrored.
- Wire/JSONL shape: visible tags row + hidden meta body row; "Base directory"
  line for skills only; `<command-args>` only when args exist; `$ARGUMENTS`
  replaced by empty string; positional `$0..` stay literal with no args; missing
  placeholder appends `\n\nARGUMENTS: <args>`.

---

## 2. AskUserQuestion

### 2.1 Tool definition sent to the model

Name `AskUserQuestion`; full JSON in the proxy capture. Description (verbatim
start): `Use this tool only when you are blocked on a decision that is genuinely
the user's to make: one you cannot resolve from the request, the code, or sensible
defaults.` followed by usage notes (Other is always available, `multiSelect`,
"(Recommended)" first option, plan-mode note, "Reserve this for decisions where the
user's answer changes what you do next", "The user may see only the question
dialog...", and the Preview feature paragraph: previews are markdown in a monospace
box, side-by-side layout when any option has one, single-select only).

Input schema: `questions` (1-4 items): `question`, `header` (max 12 chars), `options`
(2-4 of `{label, description, preview?}`), `multiSelect` (all required except
preview); plus host-filled `answers` (string map), `annotations`
(`{preview?, notes?}` per question), `metadata.source`. No `title`, `kind`, `skip`
fields in this build's interactive tool (extended text/number questions exist in the
bundle behind a launch option `extendedQuestionsEnabled`, SDK only).

### 2.2 Screens

Single question (`header: Color`, 2 options with descriptions):

```
────────────────────────────────────────────────────────────────────────────────
 ☐ Color
Which color do you prefer?
❯ 1. Red
     warm
  2. Blue
     cool
  3. Type something.
────────────────────────────────────────────────────────────────────────────────
  4. Chat about this
Enter to select · ↑/↓ to navigate · Esc to cancel
```

(Footer gains `· ctrl+g to edit in Vim` once a key was pressed.) Choosing row 3
turns it into an input line: `❯ 3. purple please`.

Two questions (single + multiSelect) show a tab bar and a different footer:

```
←  ☐ Color  ☐ Fruits  ✔ Submit  →
Which color do you prefer?
❯ 1. Red ...
Enter to select · Tab/Arrow keys to navigate · Esc to cancel
```

Multi-select rows are `1. [ ] Apple` / `[✔]`, row `4. [ ] Type something`, then an
unnumbered `Submit` row, then below the rule `5. Chat about this`. After answering
every question the tab bar shows `☒`; the Submit tab:

```
←  ☒ Color  ☒ Fruits  ✔ Submit  →
Review your answers
 ● Which color do you prefer?
   → Red
 ● Which fruits do you like?
   → Apple, Pear
❯ 1. Submit answers
  2. Cancel
```

With unanswered questions the review adds `⚠ Some questions are unanswered`
(still lists only the answered ones, and Submit is allowed).

Transcript after the dialog:

```
● Answered Claude's questions:
  ⎿  · Which color do you prefer? → Red
     · Which fruits do you like? → Apple, Pear
```

Esc or `Chat about this`:

```
● Declined to answer Claude's questions:
  ⎿  · Which color do you prefer? (Red / Blue)
```

AFK timeout:

```
● Claude asked:
  ⎿  · Which color do you prefer? (Red / Blue)
     ● No response after 15s · continued without an answer
```

With partial answers the last line is `● No response after 15s · continued with the
answers selected so far` and the answered question shows `· Which color do you
prefer? → Red`. With the 60 s setting the label reads `No response after 1m`
while the model text says `60s`.

### 2.3 Hook sequence and payloads

Order when the dialog opens: `PreToolUse`, `PermissionRequest`, `Notification`
(about 10 ms after PermissionRequest); after submit: `PostToolUse`. (Auto mode did
not auto-approve AskUserQuestion: the tool always asks.)

```json
{"hook_event_name":"PreToolUse","tool_name":"AskUserQuestion","tool_use_id":"call_0203...",
 "tool_input":{"questions":[{"question":"Which color do you prefer?","header":"Color",
   "options":[{"label":"Red","description":"warm"},{"label":"Blue","description":"cool"}],
   "multiSelect":false}]},"permission_mode":"auto","effort":{"level":"high"},"prompt_id":"..."}
{"hook_event_name":"PermissionRequest","tool_name":"AskUserQuestion","tool_input":{...same...},
 "permission_mode":"auto","effort":{"level":"high"},"prompt_id":"..."}
{"hook_event_name":"Notification","message":"Claude needs your permission",
 "notification_type":"permission_prompt","prompt_id":"..."}
{"hook_event_name":"PostToolUse","tool_name":"AskUserQuestion","tool_use_id":"call_0203...",
 "tool_input":{"questions":[...],"answers":{"Which color do you prefer?":"Red"},"annotations":{}},
 "tool_response":{"questions":[...],"answers":{"Which color do you prefer?":"Red"},"annotations":{}},
 "duration_ms":4}
```

- `PreToolUse`/`PermissionRequest` `tool_input` has only `questions`; `PostToolUse`
  `tool_input` and `tool_response` both carry `questions`, `answers`,
  `annotations` (`{}` unless notes/preview).
- `answers` maps question text to the label; multiSelect is a comma+space joined
  string (`"Apple, Pear"`); free text is the typed text; unanswered questions are
  **absent** (`answers: {}` when nothing was answered). `duration_ms` excludes the
  wait (4 ms), it is not the dialog time.
- AFK: `tool_input` and `tool_response` additionally contain `"afkTimeoutMs":15000`
  with `answers` (possibly partial).
- **Esc / Chat about this: no PostToolUse and no PostToolUseFailure**; the turn
  ends (Esc: no further model request, no `Stop` event, JSONL gets
  `[Request interrupted by user for tool use]`). `Chat about this`: the model is
  called again and replies (`Stop` fires then).

### 2.4 tool_result text the model receives (exact)

| Outcome | `tool_result.content` |
|---|---|
| answered, every answer is a listed label | `Your questions have been answered: "Which color do you prefer?"="Red". You can now continue with these answers in mind.` Several: `"Q1"="Red", "Q2"="Apple, Pear"` joined by `, `. |
| any answer is free text (Type something), or has notes | `The user answered: "Which color do you prefer?"="purple please". Read the answers carefully — they may request clarification, changes, or that you not proceed — and follow what they actually say.` (em dash U+2014) |
| submit with nothing answered | `The user did not answer the questions.` |
| some answered | only the answered ones appear (`Your questions have been answered: "Which color do you prefer?"="Red". You can now...`); unanswered are silently dropped |
| Esc (cancel) | `is_error:true`: `The user doesn't want to proceed with this tool use. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file). STOP what you are doing and wait for the user to tell you how to proceed.` and the next user message starts with the text block `[Request interrupted by user for tool use]` (merged into the same user message as the next prompt) |
| Chat about this | `is_error:true`: `The user doesn't want to proceed with this tool use. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file). To tell you how to proceed, the user said:\nThe user wants to clarify these questions.\n    This means they may have additional information, context or questions for you.\n    Take their response into account and then reformulate the questions if appropriate.\n    Start by asking them what they would like to clarify.\n\n    Questions asked:\n- "Which color do you prefer?"\n  (No answer provided)` (bundle, not run: with a typed answer the line is `  Answer: <text>`) |
| AFK, no answers | `No response after 15s — the user may be away from keyboard. Proceed using your best judgment based on the context so far; you can re-ask this question later if it's still relevant.` |
| AFK, partial | same sentence + `\n\nBefore going idle the user had selected: "Which color do you prefer?"="Red".` |

Skipped questions (bundle; the interactive TUI of this build has no skip control,
it is for hosts that answer with `[No preference]` / `annotations[q].unanswered ==
"skipped"`): the pair is rendered as `"Q"=(no option selected)`, and the text
`The user skipped question 2; a skip is not a yes.` is appended (after the
`The user answered: ... follow what they actually say.` text; skip forces the
"answered" variant, never "Your questions have been answered"). The label
`[No preference]` is reserved: an option with it fails validation with
`InputValidationError: The label "[No preference]" is reserved for a skipped
question. Reword that option and ask again.` Answer values starting with
`[No preference]`, `[User dismissed`, `[User did not answer this question`,
`The user did not answer this question.` are not counted as answers. Other
bundle strings: `The user responded: <response>` (free-form response),
`The user asked for more questions before you proceed. So far they answered: ...
Call AskUserQuestion again with follow-up questions that build on these answers
(do not repeat these); do not start the task yet.` (follow-up round request).
Notes variant: `"Q"="A" notes: <text>`, preview: `selected preview:\n<text>`.
`(notes only)` is the placeholder answer when only notes were given.

JSONL for the answered case: user row with `toolUseResult` =
`{questions, answers, annotations}` (+ `afkTimeoutMs` for AFK),
`permissionDecision:{"decision":"accept","source":"user_temporary","grantScope":"once","reasonCode":"unknown"}`.
Rejection row: `toolUseResult:"User rejected tool use"`, `toolDenialKind:"user-rejected"`,
`toolDenialBeforeRun:true`, followed by a `rowSource:"harness"` user row with text
`[Request interrupted by user for tool use]`.

### 2.5 AFK / auto-continue timeout

Config surface:

- User setting `askUserQuestionTimeout`: `"60s" | "5m" | "10m" | "never"`. Also in
  `/config` as "Question auto-continue timeout" (values never, 60s, 5m, 10m;
  shown only when not set by another source). Description: "Idle time before
  Claude's questions in the terminal auto-continue with any answers selected so
  far. When unset, the terminal does not auto-continue. ... This setting is ignored
  in a project's settings files." Verified: put in `<project>/.claude/settings.json`
  the dialog stayed open past 90 s; in the user `settings.json` it timed out.
- Env `CLAUDE_AFK_TIMEOUT_MS` overrides the setting and enables the feature by
  itself; `CLAUDE_AFK_COUNTDOWN_MS` (default 20000) sets how long before the
  deadline the countdown is shown (capped at the timeout). (bundle)
- **No setting, no env: no timeout.** The question dialog was open 4+ minutes
  (03:36:55 to 03:41:04) without any countdown or auto-advance.

Countdown line, a right-aligned dim one-line row **below the options** (above the
bottom rule), shown only in the last `CLAUDE_AFK_COUNTDOWN_MS` before the deadline:

```
                                                                                  auto-continue in 14s · any key to stay
```

Text is exactly `auto-continue in {N}s · any key to stay` (middle dot U+00B7).
With `CLAUDE_AFK_TIMEOUT_MS=15000` the countdown covers the whole wait: first seen
as 15s/14s, then 13, 12, 10, 9, 8, 6 ... then the dialog closes. With setting
`"60s"` it first appeared when about 20 s were left (`17s`, `12s`, `7s`, `1s` at
5 s samples) and the dialog resolved at 60 s.

Reset: any key (a Down arrow was enough) resets the timer to the full timeout:
sampled `... 8s, 6s` then after the keypress `15s, 14s, 12s, 10s, ...`. The logic
(bundle): every second `elapsed = now - max(lastInteractionTime, mountTime)`; the
remaining value is `ceil((timeout - elapsed)/1000)` once `elapsed >= timeout -
countdown`, else the full timeout; terminal focus also resets it; at
`elapsed >= timeout` the dialog resolves with `afkTimeoutMs` set.
The countdown is enabled by a bundle predicate that also excludes some other
modes (an external racer and a flag whose meaning was not traced); partial
answers are kept (`hadPartialAnswers`).

Result: tool_result as in 2.4 (the model text uses `Math.round(ms/1000)` seconds),
`PostToolUse` carries `afkTimeoutMs`, no `PostToolUseFailure`, no `Stop` until the
turn ends normally.

### 2.6 Parity notes

- Dialog rows: options, `Type something.`, rule, `Chat about this`; footer text as
  above; tab bar with `☐/☒/✔ Submit` and a review tab.
- Result sentence differs for clean label answers versus free text.
- Esc rejects the tool (is_error, turn aborted); Chat about this is a rejection
  with the clarify text.
- No timeout without the user-level setting or env; countdown only in the last 20 s.

---

## 3. Workspace trust

### 3.1 Dialog (fresh untrusted dir containing `.claude/settings.json` with hooks)

First launch with an isolated config also shows onboarding (theme picker `Let's
get started. Choose the text style that looks best with your terminal`, then
`Detected a custom API key in your environment ... Do you want to use this API
key?`, then the Security notes screen, `Press Enter to continue`). Then:

```
────────────────────────────────────────────────────────────────────────────────
 Accessing workspace:

 /var/tmp/ccr/s1/proj

 Quick safety check: Is this a project you created or one you trust? (Like your own code, a well-known open source
 project, or work from your team). If not, take a moment to review what's in this folder first.

 Claude Code'll be able to read, edit, and execute files here.

 ⚠ This folder configures hooks that can run commands without asking, declared in .claude/settings.json

 Trusting this folder loads .claude/settings.json (runs commands).
 Security guide

 ❯ No, exit
   Yes, I trust this folder

 Enter to confirm · Esc to cancel
```

- Default selection is `No, exit`. Without project hooks the two warning lines
  (`⚠ This folder configures hooks ...` and `Trusting this folder loads ...`)
  are absent; the rest is identical.
- The warning line names the source file (`declared in .claude/settings.json`).
- **Hooks before/after:** nothing fires before the decision: no SessionStart from
  project or user settings, no UserPromptSubmit. After `Yes` both the user-level
  and project-level `SessionStart` fire immediately (`source:"startup"`), then the
  normal session UI appears (with the auto-mode banner on this build).
- **Decline** (`No, exit`, or Esc): the process exits immediately with no hook at
  all (not even SessionEnd) and nothing is written to `.claude.json` for the
  project.
- Accept persists in the isolated `.claude.json`:
  `"projects":{"/var/tmp/ccr/s1/proj":{"hasTrustDialogAccepted":true,
  "allowedTools":[],"mcpContextUris":[],"mcpServers":{},"enabledMcpjsonServers":[],
  "disabledMcpjsonServers":[],"hasClaudeMdExternalIncludesApproved":false,
  "hasClaudeMdExternalIncludesWarningShown":false,"lastGracefulShutdown":false,
  "lastVersionBase":"2.1.337"}}`.
- A subdirectory of an already trusted directory (`proj/sub`) starts with no
  dialog (trust is inherited from the parent).

### 3.2 `-p` and home

- **`claude -p` skips the dialog**: in an untrusted dir with project hooks the
  project hooks ran (SessionStart `source:"startup"`, UserPromptSubmit with
  `permission_mode:"default"`, Stop, SessionEnd `reason:"other"`), and nothing
  was recorded in `.claude.json` (no `projects` entry).
- **The home directory does not skip it.** With `HOME` set to the cwd the dialog
  appears with one extra sentence:
  `Claude Code'll be able to read, edit, and execute files here. This is your home folder, so Yes lasts for this session only.`
  Accepting stores `hasTrustDialogAccepted:false` and the next launch asks again.
- `SessionEnd` for `/exit` has `reason:"prompt_input_exit"`.

---

## 4. The 35 hook events (bundle, 2026-12-08) and sxh

Read from the 2.1.337 bundle (event list, `Ccn` matcher subjects, `g1n`
matcher rules, each event's dispatch site). sxh status as of branch
worktree-agent-parity2 (docs/protocol/extensions.md has sxh's table).
The sxh column was written on 2026-12-08; rows corrected later carry
their date, and the current status of every hook fact is in
[knowledge/05-hooks.md](knowledge/05-hooks.md).

**Matchers** (`g1n`): `""` or `*` match all; a matcher of `[A-Za-z0-9_|]`
(for some events also `,`, space and `-`) is a list of exact names;
anything else is an unanchored regular expression. Subjects (`Ccn`): tool
events → `tool_name`; UserPromptExpansion → `command_name`; SessionStart,
Interrupt → `source`; Setup, PreCompact, PostCompact → `trigger`;
Pre/PostModelSwitch → `to_model` (`[1m]`/`[2m]` stripped from the
matcher); Notification → `notification_type`; SessionEnd → `reason`;
StopFailure → `error`; SubagentStart/Stop → `agent_type`;
Elicitation/ElicitationResult → `mcp_server_name`; ConfigChange,
DirectoryAdded → `source`; InstructionsLoaded → `load_reason`;
FileChanged → base name of `file_path`. No subject (every hook runs):
PostToolBatch, TeammateIdle, TaskCreated, TaskCompleted, WorktreeCreate,
WorktreeRemove, CwdChanged, MessageDisplay. sxh: same.

**Timeouts**: a command hook without `timeout` gets 600 s (`ng`);
Interrupt and PreModelSwitch hooks 30 s. sxh: same.

**CLAUDE_ENV_FILE**: SessionStart, Setup, CwdChanged, FileChanged only.
**Plain stdout to the model**: SessionStart, UserPromptSubmit,
UserPromptExpansion (sxh also for PostModelSwitch, whose stdout joins the
next request as in the bundle).

| Event | When, payload | Answer | sxh |
|---|---|---|---|
| PostToolUseFailure | a call threw or was aborted; `error`, `is_interrupt`, `duration_ms` | exit 2: "PostToolUseFailure:<Tool> hook blocking error from command: …" to the model; additionalContext | same |
| PostToolBatch | once per model response, after all its calls; `tool_calls[]` | additionalContext once; exit 2 / block / continue:false stop the loop ("Execution stopped by PostToolBatch hook") | same |
| UserPromptExpansion | a typed slash command expands; `expansion_type`, `command_name`, `command_args`, `command_source`, `prompt` | exit 2: "UserPromptExpansion operation blocked by hook:\n<err>\n\nOriginal prompt: /cmd args"; continue:false "Operation stopped by hook: <stopReason>" | same |
| StopFailure | instead of Stop on an API error; `error`, `error_details`, `last_assistant_message` | ignored | same |
| Interrupt | the user stopped the turn; `source`, `reason`, `via` | ignored | same (`via` left out: sxh's clients are not told apart) |
| PreModelSwitch | before /model; `from_model`, `to_model`, `requested_model`, `source`, `context_tokens`, … | deny/exit 2: "Model switch to <m> was blocked by a PreModelSwitch hook: <reason>"; ask: confirmation | same; `ask`: the picker's "Switch model?" confirmation (2026-12-08) |
| PostModelSwitch | after any model change | stdout and additionalContext with the next request | same |
| PermissionDenied | auto-mode classifier denial; `reason` | `retry: true` → "The PermissionDenied hook indicated you may retry this tool call." | same |
| Elicitation / ElicitationResult | MCP elicitation before / after | action+content answer; exit 2 declines | same |
| WorktreeCreate / WorktreeRemove | replace git worktree add / remove | path = last stdout line; Claude Code's errors | same |
| CwdChanged | `old_cwd`, `new_cwd` | watchPaths; systemMessage to the user | same |
| FileChanged | watcher (chokidar) on matcher names and watchPaths; `file_path`, `event` | systemMessage to the user | same (fsnotify with chokidar's ignoreInitial and awaitWriteFinish 500/200 ms; polling only when notifications fail) |
| DirectoryAdded | /add-dir; `directory`, `source` | systemMessage → "DirectoryAdded hook: <msg>" to the model | same |
| MessageDisplay | assistant text (headless: once per message); `message_id`, `index`, `final`, `delta` | displayContent replaces the text on screen only | once per message (`hook.message_display`) |
| PreSkillShellCommand | before each `` !`cmd` ``; `tool_input.command`, `command_name`, `invoked_by` | exit 2/deny/ask/updatedInput: "[not run: blocked by hook: <reason>]" | same |
| TaskCreated / TaskCompleted | TaskCreate / TaskUpdate→completed | exit 2: "TaskCreated hook feedback:\n<stderr>" | same (TaskCreate, TaskUpdate; TOOL-98) |
| TeammateIdle | agent teams: a teammate's turn ends; `teammate_name`, `team_name` | exit 2 keeps the teammate working with the hook's message; continue:false ends it ("TeammateIdle hook prevented continuation") | same since v0.1.72, when agent teams were built (corrected 2026-12-24; before, this row said "accepted, never runs (no teams)"): internal/extensions/module/stophook.go teammateIdle, docs/protocol/agents.md §7; the run has no Go test yet (knowledge/06, "Agent teams") |

## Appendix: other captured facts

- `SessionStart`: `{"session_id","transcript_path","cwd","hook_event_name":"SessionStart","source":"startup"}`.
- `Stop` payload: `prompt_id`, `permission_mode`, `effort`, `stop_hook_active`,
  `last_assistant_message`, `background_tasks`, `session_crons`.
- Model request extras seen on every main call: `thinking:{type:"adaptive",
  display:"updates"}`, `output_config:{effort:"high"}`, `context_management`
  (clear_thinking), `metadata.user_id` as a JSON string with `device_id`,
  `account_uuid`, `session_id`, and a `safeguards` entry carrying permission-mode
  classifier context. Tools in the default tool list: Agent, AskUserQuestion, Bash,
  Edit, ListAgents, Read, ReportFindings, ScheduleWakeup, Skill, ToolSearch,
  Workflow, DeferredToolPlaceholder, Write (others deferred via ToolSearch).
- Mid-conversation system content is sent as `role:"system"` messages inside the
  `messages` array (environment, skill list updates), not only in `system`.
