# Code Mode in Claude Code 2.1.346 (study for OWN-067)

Study of 2026-12-15 for owner instruction OWN-067 ("start a study of Code
Mode, followed by an implementation in sxh"). Parity target: Claude Code
**2.1.346**. Captures: [captures/cc-2.1.346/code-mode/](captures/cc-2.1.346/code-mode/NOTES.md).
Facts, one per line: [knowledge/23-code-mode.md](knowledge/23-code-mode.md).

## How to read this study

Every fact carries its source:

- **[docs]**: the public page https://code.claude.com/docs/en/code-mode and
  the `REPL` row of https://code.claude.com/docs/en/tools-reference, fetched
  2026-12-15. The page describes the current release; version notes on it
  ("v2.1.328 or later") all predate 2.1.346, so it applies.
- **[changelog]**: `~/.claude/cache/changelog.md` (Claude Code's own
  changelog, cached on this machine 2026-12-12; 92 lines name Code Mode,
  the first in the 2.1.32x releases).
- **[bundle]**: a string of `.cc-bundles/bundle-2.1.346.js`, found by the
  quoted text (offsets are those of that extraction). 2.1.346 ships
  bytecode and a string table, not JavaScript source, so the bundle gives
  texts and identifier names, not control flow; strings that the code
  joins at run time appear cut where a value goes in.
- **[blob]**: a zstd-compressed file embedded in the binary
  (`/$bunfs/root/<name>.txt.zst`), decompressed for this study (method in
  the captures' NOTES.md). The script globals' declarations
  (`core.bash.async.d.ts`), the VM kernel (`kernel.prelude.js`) and the
  shell helpers (`shell.prelude.js`, "Generated from
  src/tools/EvalTool/env/shell.ts") are such blobs.
- **[live]**: a terminal capture of 2.1.346 (tmux, stub API).
- **[inference]**: my reading of several facts together; marked wherever
  used.

2.1.347 (also installed) has every key string of this study unchanged
(engine-check text, opt-in texts, `REPL` prompt pieces, refusal texts,
`codeModeCaveatsAcceptedV1`, `codeModeAutoModeCaveatAcceptedV1`).

### Live run: what was reachable

Code Mode could not be turned on in a live run [live]. Against the local
Messages stub (`ANTHROPIC_BASE_URL`), start-up refuses with "it isn't
offered yet through a gateway or proxy"; on a direct connection with a
dummy key it refuses with "Claude Code couldn't read your organization's
settings or policy". Turning it on needs an account the feature is open to
(a server flag), a supported model, a direct connection and the
organization's policy. No variable or setting skips those checks (the one
that skips start-up checks, `IS_DEMO`, leaves Code Mode off: "Claude Code
skipped the start-up steps that check for it (it skips them while IS_DEMO
is set)"). So the REPL call itself, its rows and its prompts are described
from the docs, the changelog and the bundle, not from a capture. The
engine check (below) is a later check that the release native build
passes; it was not reached.

## 1. What Code Mode is

[docs] "Code Mode changes how Claude uses its tools. Without Code Mode,
Claude asks for tool calls such as Bash, Read, or Edit directly and reads
each result before it decides what to do next. With Code Mode, Claude
writes a piece of JavaScript that makes the tool calls, and Claude Code
runs that code in your session." It is "experimental and off by default.
It may change or be removed in any release."

[docs] Example the page gives:

```javascript
const files = await $`rg -l "function retryPolicy" src`.text();
const target = files.trim().split("\n")[0];
await edit(target, "maxAttempts: 3", "maxAttempts: 5");
({ edited: target, tests: $`npm test -- retryPolicy`.nothrow() });
```

Internally the feature is "REPL mode" and the tool is `EvalTool`
(src/tools/EvalTool) [bundle: "REPL mode's engine check failed",
"Generated from src/tools/EvalTool/env/running.ts", telemetry names
`tengu_repl_mode_opt_in_dialog_shown`, `is_repl_mode`,
`repl_mode_decision`]. The model-facing tool name is **`REPL`**.

## 2. Switching it on

### 2.1 The switch: one environment variable

- [docs] `CLAUDE_CODE_EXPERIMENTAL_CODE_MODE=1` turns it on, set in the
  shell, in the `env` block of `~/.claude/settings.json`, or in a
  `--settings` file. "Claude Code ignores this variable in a project's
  settings files, so a repository you clone can't turn on Code Mode for
  you." [live] `start-project-settings-env.txt`: the variable only in
  `.claude/settings.json` of the project gives no Code Mode line at all.
- [docs] Value `0` anywhere (shell, user settings, `--settings`) wins: "With
  a `0` in one place, Code Mode stays off even if you set `1` in another."
  [live] `start-env1-settings0.txt`: env `1` plus `"0"` in the user
  settings' `env` gives no line at all (silently off).
- [docs] Managed settings can only block it: `{"env":
  {"CLAUDE_CODE_EXPERIMENTAL_CODE_MODE": "0"}}`; "You can't turn on Code
  Mode for your users from managed settings." Users already in a Code Mode
  session stay in it until they exit; after that they start without it and
  "can't resume their Code Mode sessions while the `0` is in place".
- [bundle] Reason texts for the off cases: "must be 1 to turn it on",
  "has an off value in the environment, in ~/.claude/settings.json, or in
  ~/.claude.json, which overrides --settings", "is in the env block of
  --settings (the SDK's settings option)", "it has to be turned on in
  ~/.claude/settings.json (in its env block) or with --settings, because
  managed settings or ~/.claude.json also set", "your organization's
  settings don't allow it" [docs].
- [bundle] There is no `/config` row and no slash command. [live]
  `/config` search "code mode" answers `No settings match "code mode"`.
- [bundle] `CLAUDE_CODE_EXPERIMENTAL_CODE_MODE_RESTARTED_FROM` is an
  internal variable: turning Code Mode on (or off) restarts the process
  ("Restarting Claude Code in …", "Restarting Claude Code without …",
  "Couldn't restart Claude Code. To go on, start again with the same flags
  but without . Add --resume to pick up an earlier conversation.";
  [changelog] "Fixed Claude Code on Linux sometimes returning to the shell
  while restarting itself at startup, such as … when turning on Code
  Mode"). [inference] The opt-in dialog runs in the first process, which
  then re-executes itself with Code Mode on and this variable naming the
  first run.

### 2.2 The opt-in dialog (first Code Mode session)

[docs] "Claude Code asks you to confirm before your first Code Mode
session. Select **Yes, turn on Code Mode**." The answer is stored in
`~/.claude.json` ([docs] reason "couldn't save your answer": "Make
`~/.claude.json` writable"); [bundle] the global-config keys are
`codeModeCaveatsAcceptedV1` and `codeModeAutoModeCaveatAcceptedV1`; the
setup flow has `reviewCodeModeOptInInSetup` and
`settleCodeModeOptInAtStartup`; telemetry `tengu_repl_mode_opt_in_dialog_shown`,
`tengu_repl_mode_opt_in_dialog_accept`.

Dialog text pieces [bundle, around offset 42042605; joined at run time
with the feature name "Code Mode (experimental)" / "Code Mode"]:

- ", Claude works by writing and running JavaScript that calls its tools,
  instead of calling them one at a time." (after "In Code Mode")
- "Sessions start in the same permission mode as without [Code Mode], which
  can be auto mode where it's available. In auto mode, the safety check
  reads each piece of JavaScript once, before it runs. It doesn't check
  each tool call that the code then makes, so it can't see values that the
  code works out as it runs."
- "A session that is resumed where [Code Mode] is off or unavailable moves
  to the ordinary tools and stays on them. Older versions of Claude Code
  may not be able to resume these sessions."
- "Tell us how it goes with /feedback"
- Options: "Yes, turn on " + feature name [binary, `Yes, turn on `]; the
  refusal reason "you chose not to turn it on" when declined; after a
  decline the start-up tells how to turn it off ("… from your shell or
  settings.json.").
- [inference] `codeModeAutoModeCaveatAcceptedV1` records that the auto-mode
  paragraph (the second bullet) was accepted; it is shown again when the
  session can reach auto mode and the earlier acceptance predates it.

### 2.3 Start-up lines

[docs + live] One line near the top of the session:

- On: `Code Mode (experimental) is on · this session can be resumed only
  with Code Mode on` [docs].
- Accepted but needs a restart: `Code Mode (experimental) will be on after
  you quit and start Claude Code again the same way. This session uses the
  ordinary tools.` [docs; bundle "next_launch will be on after you quit
  and start Claude Code again the same way. This session uses the ordinary
  tools."].
- Refused: `⚠ Code Mode (experimental) isn't available: <reason>. Starting
  with the ordinary tools.` [live, `start-gateway-refused.txt`]:

  ```
  ⚠ Code Mode (experimental) isn't available: it isn't offered yet through a gateway or proxy, or with Claude for
    Government. Starting with the ordinary tools.
  ```

  The line is drawn above the other start-up notices (here the auto-mode
  notice), wrapped with a two-space hanging indent.
- [bundle] "on (experimental), but this session uses the ordinary tools"
  (a session that is not in Code Mode while the switch is on, e.g. a
  resumed ordinary session).
- `/status` has a row `Code Mode:` after `Auto mode server:` [live,
  `status-gateway-refused.txt`]: `Code Mode:  off · it isn't offered yet
  through a gateway or proxy, or with Claude for Government`. [docs]
  "`/status` shows it too."

### 2.4 Every refusal reason (exact texts)

[bundle, offset ~39370000; docs table "Code Mode doesn't start"]. Each is
the `<reason>` of the line above and of `/status`:

| Reason text (2.1.346) | Cause |
|---|---|
| this launch's tool options (--restricted, --tools, --disallowedTools or a deny rule) leave it out | `REPL` not in `--tools`, in `--disallowedTools` or a deny rule, or `--restricted` [live `start-tools-flag.txt`; checked before the gateway] |
| for now it only works with Opus 5.5, Sonnet 5.5 and later models | model not Opus 5.5, Sonnet 5.5, Haiku 5.5 or Fable 5.2 [docs] |
| it isn't offered yet through a gateway or proxy, or with Claude for Government | `ANTHROPIC_BASE_URL` gateway, Claude apps gateway, Gov [live] |
| claude -p and Agent SDK apps get it only when  needs (updating Claude Code may help) | headless/SDK gating (cut string) |
| this version of Claude Code didn't pass a check that only Claude Code | build check (cut string) |
| Claude Code checked your organization's policy with a different credential than the one it now uses (starting Claude Code again will check it with this one) | credential changed |
| for now it doesn't work in new background jobs or in teammates' panes | background session, `--remote-control`, split-pane teammates |
| Claude Code couldn't read your organization's settings or policy (starting Claude Code again may help) | policy fetch failed [live `start-direct-policy-unread.txt`] |
| CLAUDE_AGENT_SDK_MCP_NO_PREFIX is set, so the app's own tools could take the names of the functions that scripts use | SDK |
| Anthropic has turned it off for now (updating Claude Code, or starting it again later, may help) | server kill switch |
| requests moved from a cloud provider to the Anthropic API after the start, so your organization's policy wasn't checked | provider switch |
| Claude Desktop didn't start this session in a way that allows it | Desktop host |
| Claude Code has to be started again to turn it on | needs restart |
| for now it doesn't work with an API key helper, ANTHROPIC_AUTH_TOKEN or custom auth headers on the Anthropic API | `apiKeyHelper`, `ANTHROPIC_AUTH_TOKEN`, `Authorization`/`X-Api-Key` in `ANTHROPIC_CUSTOM_HEADERS` |
| it isn't offered yet to organizations under HIPAA | HIPAA / ZDR [docs] |
| for now it only works in the terminal, with claude -p, and in Agent SDK apps, and not in cloud, remote, or prewarmed sessions | surface |
| Claude Code skipped the start-up steps that check for it (it skips them while IS_DEMO is set) | `IS_DEMO` |
| Claude Code couldn't check your plan, or your organization's settings or policy (starting the session again may help) | plan/policy unknown |
| it needs Claude Code's native build (see code.claude.com/docs/en/setup) | npm build |
| you chose not to turn it on | dialog declined |
| it isn't open to your account in this version / it isn't open to your account yet | server flag [docs] |
| it doesn't yet work with the plugin / an installed mod; it can't be used together with agent teams yet; OpenTelemetry tracing is on; it needs settings that Claude Code downloads from Anthropic | older versions only [docs; changelog says these were lifted before 2.1.346] |

The engine check is separate [bundle]: "The REPL tool cannot run scripts
in this session: the JavaScript engine under Claude Code failed Code
Mode's engine check. Run Claude Code with the repository's pinned Bun
(node_modules/.bin/bun) or use a staff build." It probes the JS engine at
start (`primeReplEngineCheck`; "REPL mode: the engine check ran late, at
the first read of the mode, because no start-up call (primeReplEngineCheck)
had made it"); the self-test checks that a promise job outlives the
synchronous run, that `Error` is frozen and `Error.prepareStackTrace`
works, and that stacks hide `runInContext` [bundle snippets "void new
Passing(resolve => …)", "Object.isFrozen(Error) && typeof
Error.prepareStackTrace === 'function' && !new
Error().stack.includes('runInContext')"]. Texts: ": the self-test of the
new code runner failed (check: ", ": the self-test of the new code runner
threw: ", "…, so this process uses the standard one. No action is
needed." **For sxh this check has no counterpart** (sxh's engine is goja;
the equivalent is a start-up self-test of its own VM).

### 2.5 What else changes when it is on

- [docs] Unavailable in Code Mode: Remote Control (2.1.346's changelog
  "Added Remote Control, `/background` and `/fork` to Code Mode" lifted
  this for newer builds), Claude in Chrome, computer use, file transfers to
  connectors ("This call was not made: in auto mode a script can't send a
  file …"), moving the session to Desktop or to a background session.
  [bundle] "Claude in Chrome and computer use are not available while this
  session is in , where the API does not yet add its safety rules for
  them."; "No Chrome or computer use here: start a new session with claude
  --chrome".
- [bundle] `/steward` (watch) refuses: "this session is in Code Mode, where
  a script can outlive its turn, and a line that you type lifts the list
  for it too".
- [bundle] OpenTelemetry: inner calls get tool ids prefixed `repl_` or
  `toolu_cc_` [docs], spans under the REPL call's
  `claude_code.tool.execution` span.
- [bundle] SDK/desktop internals (desktop-host-contract D21): an init field
  "this turn runs in Code Mode by the public opt-in", a "why" on "the
  message that a start runs without Code Mode", and on "the zeroed result
  of a resume that Code Mode refused". [live] `print-init.json`: the `-p`
  `system/init` has no Code Mode field when it is off.

## 3. The REPL tool contract

### 3.1 Name, description, permission

- Name `REPL` [docs tools-reference]: "Runs the JavaScript that Claude
  writes in Code Mode. Available only when Code Mode is on." Permission
  required: **No**.
- Description variants [bundle]: "Execute JavaScript code with access to
  Claude Code tools" (main session) and "Execute JavaScript to read, write,
  edit files and run shell commands" (an agent whose tool list is only
  file and shell tools; [inference]). Search hint: "execute JavaScript
  with programmatic tool access".

### 3.2 Input schema [bundle, field descriptions]

| Field | Type | Description (verbatim) |
|---|---|---|
| `code` | string, required | "JavaScript code to execute. Supports top-level await. State persists across calls." |
| `description` | string | "Clear, concise description of what this script does in active voice (5-10 words). E.g. "Trace upgrade message to its feature flag"" |
| `timeout` [inference: name] | number | "Optional limit on the script's own running time in milliseconds; time spent inside the tool calls it awaits is not counted (default 30000, max 600000)" |

The `description` is shown to the user in the permission prompt in place
of the code ("Yes runs Claude's code. The line at the top is Claude's own
summary of it, and nothing checks it against the code.") [bundle].

### 3.3 Output (what the tool returns)

Structured output (the record hooks see as `tool_response`) [docs +
bundle field descriptions]:

| Field | Meaning |
|---|---|
| `code` | "The code that was executed" |
| `result` | "Return value from the code execution" (the last expression; `null`/missing allowed) |
| `stdout` | "What the script logged (self.log; console.log outside REPL mode)" |
| `stderr` | "Captured console.error output" |
| `error` | "Error message if execution failed" (only when the code failed or was stopped) |
| `toolsUsed` | names of the tools the script called (e.g. `["Bash"]`) |
| `images`, `documents` | images/PDFs from inner `Read` and MCP calls, sent as content blocks |
| `imagePagesFailed` | "Pages of inner page-range Reads that could not be processed as an image" (file path and error each) |
| `uncutOutputNote` | "the note that names the file with the uncut text" when a part is too long |
| `refusedCalls` | "Note on the calls that were refused while the script ran, with each refusal's text, on a script that did not throw" |
| `cancelled` | "'person' when the turn was cut (usually by a person's Esc or Stop), 'other' when a script, a TaskStop call or Claude Code cancelled it" |
| `provenance` | "Provenance markers of what this script … got from its tool calls" |
| (receipt flag) | "True when this Output carries no execution output: the receipt of an async eval …, a refusal at the cap on unsettled evals, or an eval that was cancelled before it ran" |
| (late flag) | "True when this Output carries only an async eval's late output" |

Text sent to the model [bundle]: "A call's result is a `<repl-output>`
element: `<log>` lines, then the `<result>` (or `<error>`)." In the
asynchronous lane the element carries `eval="N"`: `<repl-output eval="N">`;
output of a script that outlived its call arrives later as `<event
kind="repl-eval" eval="N">` with the same children, and an `<event
kind="repl-status">` line names scripts still running. Other notes in the
result: "Tool calls that were refused while this script ran:", "Tool
calls that were refused after this script returned:", "Inner tool errors
(likely root cause):", "Tool calls that had completed: ", "No tool call
had completed.", "The script threw partway through: statements before the
failing one ran.", "The script was stopped partway through: statements
before the stop ran.", "REPL error stack trace:", "[console output
truncated at 50MB]", "… chars elided] …", "Part of this output was cut.
The uncut text is …", the `[fields]` summary of many MCP records ("A
script that read many records from an MCP tool ends with a [fields] line
…").

Limits [bundle]: at most 8 images and 4 PDFs a script ("up to 8 pictures
and 4 PDFs a script, and none if the script throws"; "[… 8 images; fetch
fewer images or PDF pages per REPL call]", "[… 4 documents; read fewer
PDFs per call]", "[… 100000 chars of text]"); each part of the output
"is shown cut to about" N characters, "head and tail kept, with a marker
where the middle went"; `&`, `<`, `>` in output are escaped ("`&`, `<` and
`>` are shown to you as `&amp;`, `&lt;` and `&gt;`. That's only how output
is shown").

### 3.4 How scripts run (VM, state, time)

- One persistent VM per session [bundle]: "your scripts run in one
  persistent VM and start in the order you send them"; "Variables persist
  across REPL calls"; "Last expression is returned as the result"; "Only
  the top-level keys of a returned object are awaited for you"
  [UTF-16 string]. Top-level declarations stay defined for later calls
  ("its top-level declarations stay defined for later calls").
- Sealed context [bundle]: "`import`/`require` don't work here — the vm
  context is sealed."; "Nothing ran: import and require aren't available
  here"; "Hint: `eval` and the `Function` constructors are off in this
  context by design, so a script cannot run a string as code here. To
  reload helpers saved in a file, read it, then send its text as the code
  of its own call"; built-ins frozen ("the built-ins were not frozen before
  the first script"); "REPL: a with block is not supported."; reserved
  names `__replStep`, `__replAt`, `__replEnter`, `__replItem`, `__replRaw`
  ("REPL: the name __replStep is reserved. Use another name."); decorators,
  `accessor`, `using` refused; "REPL: a function can take 1,000
  parameters at most."; nesting limit; "Top-level return cannot be used"
  handled ([changelog] top-level `await` and `return` together are fine).
- Script rewrite [bundle]: the script is instrumented (`__replStep()`
  calls count "steps (a step is one pass through a loop or one call of a
  function)"); "REPL script would not run as written The first difference
  is near line" (`ReplNotAsWritten`); "The script did not run: it failed
  to parse, so nothing in it was executed." (`ReplParseError`); "JavaScript
  has no triple-quoted strings: use a template literal, or join lines with
  \n."
- Globals hygiene [bundle]: "The script did not run: it would overwrite
  … which are already globals here" (`ReplGlobalOverwrite`); "… has no
  value. An earlier script declared it but ended before setting it.
  Nothing in this script ran."; "… can't be declared, because an earlier
  script locked a global of that name."; [changelog] "a script's `let x;`
  keeping the value that an earlier script gave `x`" fixed; scripts may
  declare their own `log`, `preview` or `sleep`.
- Time [docs + bundle]: waiting scripts stop after **10 minutes** ("is
  stopped after 10 minutes"); time at permission prompts does not count in
  Manual and acceptEdits ("not counting time spent waiting at permission
  prompts"). The script's own synchronous time: `timeout` default 30 s,
  max 600 s, inner calls excluded ("ms of script time (inner tool calls
  excluded). Script may still be running — avoid unbounded awaits.");
  "REPL: the script's synchronous run took  ms, which stops every running
  script."; "REPL execution exceeded hard wall-clock limit of"; a step
  budget ("The step budget counts loops and calls, not the time one
  built-in call takes"). Memory: "REPL: the code used more than  of memory
  without awaiting a tool call or a timer, and was stopped." Background
  scripts (auto/bypass): "the code can run for up to two hours" [docs].
- Concurrency [bundle]: "REPL: calls were not made, because too many were
  started at once for the time or memory that one turn may take. Await
  some of the calls before making more."; "REPL call cap reached" ("this
  script has made N calls, its cap"); "Add 'await' next time" notes for
  calls left running at script end; "N sleep() or timer(s) were still
  waiting at script end and were cancelled."; timers are cleared when the
  script that set them ends [blob d.ts].
- Reset [bundle]: "REPL context poisoned by non-configurable global;
  context reset"; "REPL call setup threw a value from the script VM;
  context reset"; text to the model "The REPL context was reset — rerun
  your code;" and "global state (variables and functions) starts fresh."
- Argument limits for inner calls [bundle]: "REPL: the call was not made,
  because its arguments are too large. Pass less, or write the data to a
  file."; "… nests more than N levels deep"; BigInt digits; "a circular
  reference, which can't be written as JSON"; lists over 4,096 items
  [changelog]; "Pass only strings, numbers, booleans, null, arrays and
  plain objects."

### 3.5 Synchronous vs asynchronous lane (waiting vs background)

[docs] "Waiting: Claude answers after the code finishes, and the code
stops after ten minutes." "Background: you can keep talking to Claude, and
the code can run for up to two hours. For background code, start your
session in auto or `bypassPermissions` mode."

[bundle] In the asynchronous lane:

- "How scripts run: your scripts run in one persistent VM and start in the
  order you send them; a script starts when the one before it ends or has
  run for about N s. A script still running by then is `detached`: it keeps
  running beside the scripts after it, and they share variables."
- "A `REPL` call only dispatches its script and returns `(dispatched #N)`
  at once. A receipt means the script is queued or running, so sending it
  again would run it twice."
- "How output arrives: after your reply's tool calls, if a script you sent
  in it is still running, the harness waits before continuing, until the
  script ends or something else arrives, such as a message from the user
  …" and "a script that finishes within about N ms after it starts" comes
  back as the call's own `<repl-output eval="N">`.
- Waiting tools: `Poll` ("Wait for pending harness events"; input `{}`;
  output `content`, `eventCount`, `remainingWakeCount`, `media`,
  `toolsUsed`, `provenance`, `declared`, `rows`) and `Yield` (same output);
  row titles "Wait for your background work" / "Waited for background
  work" [bundle + blob builtin-tool-inputs.d.ts]. "Poll is available on
  the main thread only"; in a subagent "each … call you make here waits
  for its script to finish and returns the result". "- evals already
  waiting or running — wait for their settles (Poll) before dispatching
  more". Settles: "async REPL settle for eval #", "[late output from eval
  #".
- In modes that ask [bundle]: "In a mode that asks for permission, every
  `REPL` call instead waits for its script and returns its output."; "The
  user can change the permission mode at any time."
- Background commands [bundle]: "run_in_background is not available in the
  async REPL. Await the command instead. To keep it running (a dev server, a
  watcher), give it a short timeout, such as 3000 ms: when the timeout
  passes, it moves to the background."; "Time limit: in this session a
  command that moved to the background at its timeout is stopped after …";
  "background tasks are off in this session, so what the note on `$` says
  about the background does not apply".
- `running()` global lists scripts with `state: 'waiting' | 'running' |
  'detached' | 'late'` and `abort()` [blob d.ts + bundle running.ts source].

[inference] sxh needs both lanes eventually, but the waiting lane is the
core and covers default, acceptEdits, plan and dontAsk; the background
lane only applies in auto and bypassPermissions.

### 3.6 The in-script API (globals)

The model gets the globals as TypeScript declarations under a
"## Declarations" heading ("// The globals of a REPL script, as TypeScript
declarations. The session's tools are not listed here: searchTools finds
them.") [bundle]. The full text is
[captures/…/repl-globals.bash.d.ts](captures/cc-2.1.346/code-mode/repl-globals.bash.d.ts)
[blob]. Summary:

- **Tools as globals**: every session tool is a bare global taking its
  input object (`await Read({file_path})`, `await Glob({pattern})`,
  `await Edit({...})`, MCP tools by full name `await
  mcp__slack__slack_send_message({...})`, quoted names via
  `tools['mcp__claude-in-chrome__navigate']({...})`). Also
  `tools.<name>(input)`, `tools.list()` [bundle `declare var tools:
  {[name: string]: (input: Record<string, unknown>) => Promise<unknown>} &
  {list(): string[]}`; running.ts proxy]. "Built-in tools resolve with
  `{error: string}` on failure; MCP tool calls THROW on failure — catch only
  where you can genuinely proceed without the result, and never treat a
  caught failure as success." "an MCP tool throws (e.message carries the
  tool error, e.detail the parsed body when it was JSON)". In a subagent,
  tools the agent lacks are missing from `tools.list()` and calling them
  throws.
- **`$`**: Bun-style shell template tag, runs through the shell tool
  (Bash, or Git Bash on Windows / PowerShell), each `${}` value
  single-quoted as one argument (`${{raw: s}}` unquoted); `$(cmd, ms)`;
  `.nothrow() .throws(on) .quiet() .timeout(ms) .cwd(dir) .env(vars)
  .text() .lines() .json()`; result `ShellOutput {stdout, stderr,
  exitCode, text(), lines(), json(), output, truncated, whole, file?,
  bytes?, withheld?, running?, error?, note?, unsandboxedRetry?}`; non-zero
  exit throws `ShellError` (except exit 1 of grep/rg/find/diff/test/`[`/git
  diff/git grep at the end of a line); default wait 600000 ms, max
  7200000; past its timeout a command moves to the background
  (`running: {taskId, outputPath}`). `.cwd(d)` becomes `cd 'd' && cmd`
  for hooks [docs]. Errors: "($ throws on a non-zero exit, as Bun.$ does;
  use (await $`cmd`.nothrow()).exitCode to inspect it instead)", "[$ did
  not run a command: a modifier such as .cwd() or .env() came too late]",
  "[$ refused a value and did not run the command: …".
- **Files**: `edit(path, old, next, {all, soft})` and batch
  `edit(path, [[old, next], …])` (exact string; zero or several matches
  throw unless `{all}`; `{soft}` resolves `{ok:false, error}`; batch checks
  all anchors before writing); `write(path, content)` → byte count;
  `file(path).text()/json()/lines()/exists()/slice(offset, limit)`.
  [bundle] Edits go through the Edit tool's checks ("an edit must match
  exactly once. Pass {all: true} …", "the closest text differs at line",
  "Nothing was written: ~ isn't expanded in this path."); reading a text
  file gives `file.content` up to 256 MiB; a notebook: "Read parses a
  notebook into its cells …".
- **Output and misc**: `log(...)` / `self.log` (delivered with the
  result); `console.*` goes to a ring, not to the result (`console.tail(n)`,
  `buffer()`, `dropped()`): "[console.log wrote … to the console ring, not
  to this output — use self.log(...) for output you want to see, or read
  the ring with console.tail()]"; `preview(value, n=200)`; `sleep(ms)`;
  `setTimeout/clearTimeout/setInterval/clearInterval`; `atob/btoa`;
  `self` is `globalThis`; `running()`.
- **Discovery**: `searchTools(query, max?)` → `[{name, about, input}]`
  (input as a TS type such as `{query: string, limit?: number}`);
  `describeTool(name)` → `{name, description, inputSchema}` (plus output
  type where an MCP server declares one). Error texts: "searchTools: pass
  the words to look for, e.g. searchTools('slack message').", "describeTool:
  no such tool".
- **Subagent hand-in**: a subagent in Code Mode ends with a script whose
  code is only `await SubagentHandback({message: `…`})` ("Write the report
  out in that call, with no variables and no ${}.") [bundle].

### 3.7 System prompt and tool-list changes

- [bundle] Main-session framing: "Your one tool is `REPL`" (or "Your two
  tools are `REPL` and `<X>`") then "; there are no other tools.
  Everything you do — shell commands, file reads and edits, code search,
  web fetches, MCP calls — happens as JavaScript inside a `REPL` call,
  through the globals below." A variant for agents: "Everything you do to
  investigate — shell commands, file reads, code search — happens as
  JavaScript inside a `REPL` call, through the globals below; the other
  tools in your list are also callable from a script, by name."
- [bundle] Further prompt sections, in this order where recoverable:
  "## Declarations" (the d.ts), a "## Tips" list ("`import`/`require`
  don't work here — the vm context is sealed. For filesystem access use
  `Read`/`Write`/`Glob`; for shell use …", "Use `Promise.all()` for
  parallel operations", "Variables persist across REPL calls", "Last
  expression is returned as the result", "Don't write a temp file just to
  feed a shell command — pipe via heredoc", "Generic temp paths get
  clobbered by parallel agents."), an example block (`const { filenames }
  = await Glob({ pattern: '*.ts' })`, `const { file } = await Read({
  file_path: 'config.json' })`, `await Edit({ file_path: 'foo.ts',
  old_string: 'old', new_string: 'new' })`, `const { stdout } = await
  Bash({ command: 'git status' })`), "How output arrives", "How scripts
  run", "Waiting", the time-limit paragraph, the image/PDF paragraph ("To
  look at a picture, a screenshot or a PDF, call `await Read({file_path})`
  on it"), the escaping note, Windows notes ("Runs Git Bash, and so does $.
  Use Unix shell syntax …"; PowerShell quoting).
- [bundle] Tool list: the model sees `REPL` (and the mode's own tools such
  as `Poll`/`Yield` in the async lane); every other tool is callable only
  from scripts. A `tool.list` mod hook "leaves the mode's own tools, `REPL`
  among them, out of `next(e)`, and no answer removes them. It lists the
  tools that scripts call, Glob and Grep among them, and one left out is
  gone from scripts too." [blob claude-code.d.ts]. "X is not available in
  code. Call it directly, as a tool call of its own." for tools that must
  be called directly. MCP tools not offered to the agent are listed as
  "Not available to you, because you don't have the tools they call".
- [changelog] "/context undercounting system tools in Code Mode" fixed;
  "Code Mode's token use with shorter tool descriptions"; Code Mode tool
  search shows long MCP tool descriptions whole.
- Resume note [changelog]: "Claude is now told up front that its earlier
  script variables are gone" ("(script globals)), and the REPL lost its
  variables and functions." [bundle]).

## 4. Permissions inside scripts

### 4.1 The rule

[docs] "To control tool calls in the code, write `deny` and `ask`
permission rules and `PreToolUse` hooks under the tool's usual name, such
as `Bash` or an MCP tool's name." Each inner call is checked as if the
model had made it, under its own name; the `REPL` call itself needs no
permission (tools-reference: Permission required: No) unless a rule names
`REPL`.

Per mode [docs + bundle]:

| Mode | REPL call | Each inner call | Long-running |
|---|---|---|---|
| default (Manual) | runs | prompts exactly when a direct call would; time at prompts not counted toward 10 min | waits, 10 min cap |
| acceptEdits | runs | as acceptEdits for that tool (edits in project auto) | waits, 10 min cap |
| plan | runs | as plan mode (writes refused / asked) [inference from "prompted for each tool call that would prompt you in that mode"] | waits |
| dontAsk | runs | calls that would ask are refused | waits |
| bypassPermissions | runs | run without prompts, except actions no mode auto-approves | may run in background up to 2 h |
| auto | the classifier reviews the **code** once before it runs ("script requires classifier review."); not each call | covered by the script's review; "If auto mode allowed the script and that covers the call, `next(e)` answers `allow` and asks no classifier" [blob]; calls outside that coverage ask or are refused | background up to 2 h |

Details [bundle unless noted]:

- Auto mode reads only code it can verify: "This call was not made: in
  auto mode, make it again in a script that has nothing but tool calls,
  with every value written out (no variables, `${}`, `+`, loops, functions,
  comments or \u escapes), because auto mode reads the code before it
  runs." ; "Auto mode cannot check code that contains a \uXXXX escape.";
  "Nothing in this script ran. In auto mode,  can be called only from REPL
  script with a send that is not written out." ; "This call was not made:
  in auto mode a script can't send a file or run a workflow that is in
  one. Ask the user to do it." ; "Not sent: after several blocked actions in
  a row, auto mode doesn't send calls to another machine".
- Approving code yourself: `ask: ["REPL"]` shows a prompt without the code
  ("You see a prompt that doesn't include the code. To read the code
  before you answer, press `Ctrl+O`, expand the **Code** row") [docs].
  Prompt help text: "Yes runs Claude's code. The line at the top is
  Claude's own summary of it, and nothing checks it against the code. Each
  tool call that needs approval while this code runs is still checked on
  its own, by auto mode, by you or by a hook you've set up." "If you
  approve in auto mode, the code starts even when the classifier would have
  blocked it, and its project edits and read-only commands run without a
  prompt." [docs]
- Answering an inner prompt [docs]: "No, or Esc: the code stops, and
  changes from calls that already finished stay in place"; "No, with a
  comment: the call is refused, and the code can continue with its other
  calls". Inner prompts not from a subagent.
- Countdown prompt [docs]: in auto mode after the user approved code
  (repeated classifier blocks, `ask` rule, or PreToolUse hook on REPL),
  inner calls can prompt with "Claude Code will automatically block this
  request in 1:59, to avoid holding up an unattended session"; on expiry
  the call is refused and later such calls are refused unprompted until the
  user sends a message.
- Sandbox [docs]: shell commands from `$` follow sandbox settings; the JS
  and its file/web/MCP calls run outside the sandbox. "REPL Bash sandbox
  violation — auto-retrying unsandboxed" and `unsandboxedRetry` on the
  result.
- Grep/Glob [docs]: scripts may search with Grep and Glob; a `Bash`-only
  policy must cover them too. [bundle] "Grep can't return file lines
  here, because an installed mod may check Read and not Grep. Run grep in
  the shell instead."
- Read deny [bundle]: "Reading this file needs approval or is denied, and
  nobody was asked. Read the file yourself if you need it." (reads the
  harness does on its own, e.g. spill files).
- Refusal list: refused calls are collected into the result's
  `refusedCalls` note, not thrown, unless the user stopped the script.

### 4.2 Hooks inside scripts

- PreToolUse/PostToolUse/PermissionRequest fire for each inner call under
  the inner tool's name [docs; blob "Under Code Mode's opt-in, it fires for
  each tool call a script makes, under that tool's name. A hook hears the
  model's call of the mode's own tools only if its matcher spells the whole
  name, as `{ tool: "REPL" }` does"]. So a matcher `*` or a regex like
  `.*` does **not** match `REPL` [inference from "only if its matcher
  spells the whole name"].
- A PreToolUse hook on `REPL` reads `tool_input.code` [docs].
- PostToolUse on `REPL` gets `tool_response` (fields of 3.3) and may
  return `updatedToolOutput` of the same shape; the same hook runs when
  background code finishes and when code throws [docs]. A wrong shape is
  ignored: "a PostToolUse hook's updatedToolOutput is not the REPL tool's
  Output shape (…); that rewrite is ignored and the output goes on without
  it" [bundle]. "Output withheld by a hook: ", "A hook removed this
  output. (first line of several)", "A hook withheld this call's result."
- UserPromptSubmit hooks no longer see script output (since 2.1.328)
  [changelog, docs].
- `continue: false` from one inner call's hook refuses every further call
  of that code: "This tool call did not run. A hook returned continue:
  false for another tool call from the same piece of code, so every
  further tool call from it is refused. The hook's reason is sent with
  that code's result." Limits: "Some hook errors weren't shown: there were
  more than 50 different ones in this piece of code."; "Some hook messages
  weren't shown: each message is shown once, and at most 200 for one piece
  of code." [bundle].
- PreToolUse failure behaviour for inner calls [docs table]:
  `onFailure` unset: timeout → refused ("the hook did not finish"), other
  failure → goes on to permission checks; `"block"`: both refused;
  `"continue"`: both go on.
- "Blocked by PreToolUse hook" text is reused for inner refusals [bundle].
- **The "hook changed the call" refusal (auto mode)** [bundle, exact]:
  - REPL level: "This code was NOT run. In Code Mode, auto mode doesn't run
    code after a hook changed its call from what you wrote. This also
    applies when a hook changed an earlier tool call in the same response.
    This is not a judgment that the code is unsafe. If this response had
    other tool calls, you may send this code once more, in a response with
    no other tool calls. Otherwise, don't send it again. Go on with work
    that doesn't need it, and tell the user that a hook (a PreToolUse hook,
    or a mod's) changes your code. They can turn that hook off (or ask
    their administrator, if their organization set it), or leave auto mode
    with Shift+Tab (for example for Manual mode), where they are asked about
    each of the code's tool calls that needs approval."
  - User-facing: "Auto mode does not run code after a hook changed it, or
    changed an earlier tool call in the same response. Turn the hook off,
    or leave auto mode, where you are asked about each of the code's tool
    calls that needs approval."
  - Inner call level: "This call was not made: a PreToolUse hook changed
    it, and auto mode has not read the new values. Making it again won't
    help. Tell the user that a hook changes this call."
  - Telemetry reason `auto_mode_reissue_asked` ("says a hook changed this
    call or an earlier one of its response, or a cd was put back, and
    Claude was told to issue it again").
- Desktop: "Nothing ran: Claude Desktop doesn't run scripts that a mod or a
  hook wrote or changed." ("REPL: code of a mod or a hook refused in the
  Code tab").
- Mods: `$.tool.call` from a mod can run a script through `REPL` "with no
  rules, in the VM it shares with the model's scripts" [blob].
- Skills with inline `!` commands loaded from a script ask under auto mode
  [changelog].

## 5. Terminal rendering

- [docs] "In the conversation, you see the tool calls, such as the edit's
  diff, and not the code. To read the code, press `Ctrl+O` to open the
  transcript viewer. Each piece of code appears there as a collapsed
  **Code** row, with a hint for how to expand it." So in the main view the
  inner calls are drawn as ordinary tool rows (`● Bash(…)`, `● Update(…)`
  with its diff, `⎿` results), one per inner call, in call order; the
  `REPL` call has no row of its own there [docs + inference].
- [changelog] "Improved Code Mode to show the command a script is running,
  and its output, while it runs"; "after Esc, "Interrupted" now shows
  under the stopped command in place of a red error"; "Fixed Code Mode
  drawing tool calls as empty rows, hiding a script's error …"; "showing
  an MCP call as called after you pressed Esc at its permission prompt"
  fixed.
- [bundle] One-line error labels for a failed script (the row's summary
  in place of a red error), e.g. "TypeError: a Promise was used without
  await", "A call was not made: its input was too large", "Nothing ran: it
  uses a variable that has no value", "A command wasn't run: its folder or
  settings weren't ready", "A tool returned a list where text was
  expected", "Nothing ran: it would overwrite a name that is already taken
  here", "Nothing ran: it might not run as written", "Stopped: code in this
  session ran too long", "Nothing ran: this form of JavaScript isn't
  supported", "A command wasn't run: a value was refused", "Nothing ran:
  auto mode couldn't check it", "A call was not made: its input was nested
  too deeply", "A call failed", "Stopped by Claude Code", "Nothing ran: this
  syntax isn't supported here", "A call was not made: the numbers in its
  input were too long", "Nothing ran: import and require aren't available
  here", "Stopped: the spending limit was reached"; and the transcript
  texts "Code that Claude ran was stopped before it finished.", "Code that
  Claude ran failed with this error: ", "Still running when the code
  stopped, so it gave no result. It may have run in part or in full."
- [bundle] Async lane rows: `Poll`/`Yield` rows "Wait for your background
  work" / "Waited for background work"; placeholders "Waiting for
  background work…", "no output yet — ", "no late output yet — eval ".
- [bundle] `ctrl+o` Code rows hold the script (and its `description` as
  the row's first line, [inference] as the permission prompt does).
- Permission prompts for inner calls look like ordinary ones; with a
  subagent they are labelled as coming from it [docs].
- Not captured: exact row glyphs and spacing of the Code row; the
  implementation should follow sxh's existing tool-row and transcript-view
  styles and record the gap as "rendering not captured".

## 6. Storage, resume, fork, subagents

- [docs] "you can resume a Code Mode session only with Code Mode on" —
  older behaviour; [changelog 2.1.34x] "Changed resuming a Code Mode
  session where Code Mode is off: it usually moves to the ordinary tools
  for good instead of being refused". [bundle] texts: "Before its next
  reply, it moves to the ordinary tools and stays on them.", "This session
  now uses a different set of tools. This may be temporary.", ", and for
  now it can be resumed only with ", ", and it can't move to the ordinary
  tools here. Resume it in ", ", and the ordinary tools can't be added to
  it here. Run /compact and try again, or go back to the earlier model if
  you changed it.", "To move the session to the ordinary tools for good,",
  "Nothing ran. This session can't run scripts anymore. Start a new session
  to continue." Identifiers: `hasCodeModeRecord`, `hasLeftCodeMode`,
  `leftCodeMode`, `currentSessionLeftCodeMode`, `replLeft`,
  `currentSessionCodeMode`, `isCodeModeOnly`, `codeModeRouted`.
  [inference] The transcript records that the session ran in Code Mode
  (and when it left), so resume can tell (a) keep Code Mode, (b) move to
  the ordinary tools for good with a notice, (c) refuse.
- [docs] "After a Code Mode session has run with a Claude subscription or a
  Console account, you can't resume it on a cloud provider such as Amazon
  Bedrock."
- [bundle] On resume the VM is gone: "the REPL lost its variables and
  functions"; scripts that never settled are answered with lost events:
  "Lost: Claude Code exited before this finished", "Lost: the result never
  reached the agent", "a rewind removed the REPL call this event comes
  from".
- [bundle] Inner calls are stored in the session file: "[Could not build
  the text of a script's call for the session file: "; their tool_use ids
  are synthetic (`repl_…`, `toolu_cc_…` [docs OTel]).
- `/fork`, `/background` available in Code Mode from the newest builds
  [changelog]; in 2.1.346 docs: "`/fork` can't start a background copy".
- Subagents [docs]: "If your subagent has a `tools` list, add `REPL` to the
  list so that the subagent uses Code Mode." Subagent prompts get framed
  sections "[Code Mode — what the user asked] The user typed the request
  below to the conversation that started you. …" and "[Code Mode — what
  they were answering] …" [bundle UTF-16]. Teammates in-process run in Code
  Mode; split panes start without it.
- Compaction: [changelog] script calls no longer counted toward context;
  "Code Mode scripts overwriting an outside edit of a file after
  `/compact`" fixed.

## 7. sxh today

Survey of dev `ea2530af` (read-only; file:line as of that commit).

| Area | What exists | Reuse for Code Mode |
|---|---|---|
| JS engine | `internal/jsrt`: `Loop` (`NewLoop`, `Post`, `Guard` watchdog with `vm.Interrupt`, `Await`, `Run`, `Settle`), `Budget` (pausable own-time clock), `Install` (web globals, console, `NoCodeGen`), JSON helpers, `ErrorText`/`IsInterrupt`. No timers built in. | The VM, loop, watchdog and own-time budget of the REPL (script time excluding inner calls = `Budget` paused while awaiting a tool). `NoCodeGen` gives "eval and Function are off". |
| Persistent realm | `internal/mods/host/mod.go` `Mod.start` (l.157): `goja.New`, `NewLoop(ctx, vm, 1024)`, prelude, `go loop.Run(watchdog, jobFailed)`. | Template for one per-session REPL VM that lives across calls. |
| Async host functions | `internal/workflow/runtime.go` `realm.run` (l.302), `hooks` (l.506; `setTimeout` via `time.AfterFunc`+`post`), `agentCall` (l.715): Go func returns `vm.NewPromise()`, settles via `loop.Post`. | The pattern for tool globals, `$`, `sleep`, timers. Workflow does not call session tools itself (it spawns subagents). |
| Tools from JS | Mods: `$.tool.call` → `internal/mods/engine/tool.go:834` `CallTool` → `application/extensions.go:584` `Services.RunSessionTool` (gate, audit, sandbox; no PreToolUse/PostToolUse command hooks; no transcript items; forces HookDecision allow). | Not enough as is: inner REPL calls need the model path's hooks and real permission prompts. |
| Model tool path | `internal/runtime/agent/loop.go` `Loop.runTool` (l.851): allowed/lateTool → `tools.WrapModsCall` → `hooks.beforeTool` (PreToolUse: `extensions/module/hooks.go:354`, `hooks_pretool.go`) → `executor.ExecuteCall` → `hooks.afterTool` (PostToolUse l.393). `internal/tools/executor.go` `ExecuteCall` (l.186): resolve, schema check, validator, preview, mods check, `permissions.Service.Check`, amend gate, timeout, run, result shaping, audit. | Inner calls must take exactly this path under their own names: new seam `Loop.RunNested` (or a ctx-carried `NestedRunner`) reusing `runTool` minus the "offered to the model" check. |
| Permissions | `internal/permissions` modes (`modes.go`: default, acceptEdits, plan, dontAsk, bypassPermissions, auto), `check.go`; approvals over `approval.requested`; PermissionRequest hooks (`hooks.go:778`); auto mode classifier `permissions/automode.go` `autoCheck` (l.332), `automode/classify.go`, wired in `application/automode.go:56`; mods `tool.judge`. | Per-call checks for inner calls come for free via `ExecuteCall`. Auto mode needs a new "classify the script" step on the REPL call and a "covered by the script's review" verdict for inner calls. |
| Tool registry/list | `internal/tools/tool.go` `Registry`, `Definition`; `builtin.RegistryForSession`; filters in `Loop.assemble` (l.1297) → `hooks.filterTools` (`ToolFilters`, then `FinalToolFilters`: agents, deny rules, headless, mods, ToolSearch `filterDeferred`, `filterOversizedSchemas`). `Services.SessionToolsDefinitions` (daemon.go:669) = the session pool before final filters. | A `FinalToolFilter` keeping only `REPL` (+ `Poll` later) when Code Mode is on; `SessionToolsDefinitions` feeds `tools.list()`, `searchTools`, `describeTool` and the declarations. |
| Settings | `internal/settings` precedence managed > flag > profile > local > project > user; project/local env refused by name (`env_names.go` `envRefusedNames`, `EnvRefused`); `envx` SXH_/CLAUDE_ pairs; `~/.sxh.json` (`internal/sxhhome/global.go`, TUI `prefs.G`). | `CLAUDE_CODE_EXPERIMENTAL_CODE_MODE` / `SXH_EXPERIMENTAL_CODE_MODE` via envx; add to `envRefusedNames` for project/local; `0` anywhere wins (special case like `envOffOnly`); opt-in answer `codeModeCaveatsAcceptedV1` in `~/.sxh.json`. |
| Protocol | `docs/protocol.md`, `docs/protocol/*.md`; `internal/protocol/methods`; `runtime.capabilities` built in `internal/server/routes_core.go:767` + `RegisterFeatures`; streaming `tool.started`/`tool.output`/`tool.preview`, durable `tool.execution.*`; no generic nested-row event. | New feature string, nested-call fields, events (section 8). |
| TUI | Rows from conversation items: `tui/transcript/tool.go` `renderToolCall`, `toolHeader`, `outputRows`; per-tool `transcript.RegisterTool(name, ToolRenderer{… HiddenUntilDone …})`; ctrl+o = `Options.Detailed`; overrides `RegisterItemOverride`; header notices `transcript.Header` (`items.go:650 renderHeader`); `/status` `tui/app/host.go:86 statusRows`; `/config` `cmd_config.go:231`. | Inner calls render with the existing per-tool renderers; a `REPL` renderer with `HiddenUntilDone` shown only when `Detailed` gives the "Code" row; startup line via `Header`. |
| Tests | `tests/tui/harness` (pty + x/vt, tmux), fake provider `internal/providers/fake` (JSON rules emitting any tool call), example `tests/tui/workflows_test.go` + `testdata/scripts/workflow.json`; parity stub `tests/parity/stub`. | Fake script emitting `REPL` with `{code, description}`. |
| Storage | SQLite truth (`sessions.config`, `conversation_items`), JSONL mirror; resume = reattach + rebuild history (`runtime/agent/history.go`); `session.fork` copies items and config; `runtime/agent/resume.go` `TurnProgress`. | "Ran in Code Mode"/"left Code Mode" as `sess.Config` keys; inner items with `parent_call_id` excluded from provider history; VM reset notice after daemon restart. |

Nothing implements Code Mode yet; the requirement row OWN-067 is "in progress".

## 8. Implementation plan for sxh

Phased; each phase is shippable. Paths are proposals.

### 8.1 Switch and start-up (phase 1)

- `internal/codemode` (new, no daemon imports): `Decide(env, settings, model, provider, flags) (on bool, reason string)` with the reasons of 2.4 that apply to sxh: tool options (`--tools` without `REPL`, `--disallowedTools REPL`, deny rule `REPL`), model family (owner decision O1), opt-in not accepted / declined, `0` somewhere, needs restart. Gateway, account, HIPAA, native-build and engine reasons: owner decision O2.
- Variable `SXH_EXPERIMENTAL_CODE_MODE` with `CLAUDE_CODE_EXPERIMENTAL_CODE_MODE` as its envx twin; `internal/settings/env_names.go`: refused from project and local settings; `0` in shell, user settings, `--settings` or managed settings wins.
- Opt-in: first interactive start with the variable set shows the dialog (texts of 2.2), answer saved in `~/.sxh.json` `codeModeCaveatsAcceptedV1` (and `codeModeAutoModeCaveatAcceptedV1`). sxh need not restart its process: the daemon decides per session at `session.open` (deviation to record; owner decision O3).
- Start-up line in `transcript.Header` and `/status` row `Code Mode:` with the exact texts (`is on · this session can be resumed only with Code Mode on`; `⚠ Code Mode (experimental) isn't available: <reason>. Starting with the ordinary tools.`).
- Protocol: `session.open`/`session.configure` result field `code_mode: {on, reason}`; `runtime.capabilities` feature `code_mode`; document in `docs/protocol/code-mode.md`.

### 8.2 REPL tool, waiting lane (phase 2, the core)

- `internal/tools/repl` (tool definition: name `REPL`, description, schema `code`/`description`/`timeout`, output record of 3.3) and `internal/codemode/vm` (per-session realm on `jsrt.Loop`, modelled on `mods/host/mod.go`): frozen built-ins, `NoCodeGen`, no import/require, persistent top-level bindings (rewrite top-level `const/let/class/function` into realm globals, with the "would overwrite", "has no value", reserved-name checks), last-expression result, top-level await, `log`/`self.log`, console ring (`tail/buffer/dropped`), `preview`, `sleep`, timers cleared at script end, `atob/btoa`, `running()`.
- Tool globals: one global per name in `SessionToolsDefinitions` plus `tools` proxy, `tools.list()`, `searchTools`, `describeTool`; built-ins resolve `{error}` on failure, MCP tools throw `McpToolError` (`message`, `detail`).
- `$`, `edit`, `write`, `file` implemented in Go over Bash/Edit/Write/Read inner calls (semantics of the d.ts: quoting, `.nothrow/.cwd/.env/.timeout/.quiet/.text/.lines/.json`, ShellError, exit-1 readings, `{all}`/`{soft}`, batch edit check-before-write).
- Inner calls: new seam in `internal/runtime/agent` (`Loop.RunNested(ctx, parentCallID, name, input)`) running `runTool`'s path (mods wrap, PreToolUse, `ExecuteCall` with the real gate and prompts, PostToolUse) under the inner tool's name, bypassing only the "offered to the model" check; ids `repl_<parent>_<n>`; each inner call committed as a `tool_call`/`tool_result` item with `parent_call_id`, kept out of provider history.
- Limits: 10 min per waiting script (time at prompts excluded), `timeout` own-time default 30 s max 600 s, memory and step budgets, call cap, argument size/depth/JSON checks, 8 images / 4 PDFs, output parts cut with head and tail and an uncut file.
- Output text `<repl-output>` with `<log>`, `<result>`/`<error>`, refused-calls and still-running notes (texts of 3.3).
- Tool list: `FinalToolFilter` leaves only `REPL` (and later `Poll`) when on; system prompt section with the framing, Declarations (sxh's own d.ts generated from the Go globals) and Tips; subagents get REPL when their `tools` list names it.

### 8.3 Permissions and hooks (phase 2, with 8.2)

- `REPL` itself: no permission unless a rule names `REPL` (ask/deny/allow); prompt shows `description`, not the code, with the help text of 4.1.
- Inner calls: unchanged per-mode logic via `ExecuteCall`. Esc / plain No at an inner prompt stops the script; No with a comment refuses that call only.
- Hooks: PreToolUse/PostToolUse/PermissionRequest for inner calls under their own names; matchers fire for `REPL` only when they spell the whole name (`*` does not match REPL); PostToolUse on REPL gets the output record and may return `updatedToolOutput` of the same shape (else ignored with the text of 4.2); `continue: false` from an inner hook refuses the rest of the script; 50 errors / 200 messages caps; UserPromptSubmit never sees script output.
- Auto mode: classify the script once (`automode` gets a REPL-aware prompt; only written-out calls count as reviewed); inner calls covered by the review run, others ask or are refused with the texts of 4.1; "This code was NOT run …" when a PreToolUse hook rewrote the REPL input or an earlier call of the same response.

### 8.4 Rendering (phase 2)

- Inner calls draw as ordinary rows with the existing per-tool renderers, in call order, live (`tool.started`/`tool.output` carry `parent_call_id`).
- `REPL` renderer: `HiddenUntilDone` and shown only in ctrl+o (`Detailed`) as a collapsed **Code** row (description line, code expandable); a failed script shows its one-line error label (texts of 5) in the main view; Esc shows `Interrupted` under the stopped command.

### 8.5 Background lane, resume, fork (phase 3)

- Async lane in auto/bypass: `(dispatched #N)` receipts, `<event kind="repl-eval">`/`repl-status` deliveries, `Poll` tool, 2 h cap, `/tasks` entries, detached scripts.
- Session config keys `code_mode` (ran in Code Mode) and `code_mode_left`; resume with Code Mode off moves to ordinary tools for good with the notice of 6; VM reset notice on resume or daemon restart; lost events for unsettled scripts; fork copies the keys.

### 8.6 Tests

- Unit: `internal/codemode` decision table (every reason, precedence, project env refused, `0` wins); VM (persistence, reserved names, overwrite and unset checks, eval off, import refused, last expression, top-level await, timers cleared, budgets, memory stop, reset); `$` quoting and ShellError; `edit` single/batch/all/soft; output shaping and cuts; inner call goes through PreToolUse/PostToolUse and the gate under its own name (fake hook records); `continue:false`; auto-mode coverage; tool-list filter.
- E2E (`tests/tui`, fake provider script emitting `REPL`): start-up on/off lines and `/status` row; opt-in dialog accept/decline; a script running Bash + Edit shows the inner rows and the diff, no REPL row in the main view, the Code row in ctrl+o; inner permission prompt in default mode (Yes, No, No with comment, Esc); `ask: ["REPL"]` prompt shows the description; a PreToolUse hook on `Bash` blocking an inner call; script error label; Esc shows Interrupted.

### 8.7 Requirement IDs to add (area `CODEMODE`)

| ID | Requirement |
|---|---|
| CODEMODE-01 | Switch: `SXH_EXPERIMENTAL_CODE_MODE`/`CLAUDE_CODE_EXPERIMENTAL_CODE_MODE=1` from shell, user settings or `--settings`; ignored in project/local settings; `0` anywhere wins; managed can only block. |
| CODEMODE-02 | Opt-in dialog with Claude Code's texts; answer stored as `codeModeCaveatsAcceptedV1` (+ auto-mode caveat key). |
| CODEMODE-03 | Start-up line and `/status` row with the on / will-be-on / isn't-available texts and the reasons that apply to sxh. |
| CODEMODE-04 | `REPL` tool: name, descriptions, schema (`code`, `description`, `timeout`), output record and `<repl-output>` text. |
| CODEMODE-05 | Persistent per-session VM: bindings persist, last expression, top-level await, sealed (no import/require/eval/Function), reserved names, overwrite/unset checks, reset notice. |
| CODEMODE-06 | Script globals per the d.ts: tool globals, `tools`, `searchTools`, `describeTool`, `$`, `edit`, `write`, `file`, `log`, `console` ring, `preview`, `sleep`, timers, `running`. |
| CODEMODE-07 | Limits: 10-minute waiting cap (prompt time excluded), own-time `timeout`, step/memory budgets, call cap, argument checks, image/PDF caps, output cuts with uncut file. |
| CODEMODE-08 | Tool list and system prompt: only `REPL` (+ mode tools) offered; framing, Declarations, Tips; subagents with `REPL` in `tools`. |
| CODEMODE-09 | Inner calls go through permissions under their own names in every mode; REPL itself needs no permission unless a rule names it; inner prompt answers (Esc/No stops, No+comment refuses one call); refused calls listed in the result. |
| CODEMODE-10 | Hooks: inner PreToolUse/PostToolUse/PermissionRequest under inner names; REPL matched only by its full name; `updatedToolOutput` shape rule; `continue:false` refuses the rest; caps; no UserPromptSubmit on output. |
| CODEMODE-11 | Auto mode: one classifier review per script; coverage of inner calls; "written out" rule; "This code was NOT run …" after a hook change. |
| CODEMODE-12 | Rendering: inner calls as ordinary live rows; Code row only in ctrl+o; error labels; Interrupted after Esc. |
| CODEMODE-13 | Background lane (auto/bypass): receipts, events, `Poll`, 2 h cap, `/tasks`. |
| CODEMODE-14 | Storage/resume/fork: Code Mode markers in session config; resume off → ordinary tools for good with notice; VM-lost notice; inner items kept out of provider history. |
| CODEMODE-15 | Protocol: `code_mode` capability, session fields, `parent_call_id` on tool events; documented in `docs/protocol/code-mode.md`. |

### 8.8 Decisions for the owner

- **O1 Model gate.** Claude Code allows only Opus 5.5, Sonnet 5.5, Haiku 5.5, Fable 5.2. sxh runs other providers (the test gateway's `gpt-6-luna`). Keep the gate for Anthropic models only, or offer Code Mode on any model?
- **O2 Account/gateway gates.** Claude Code refuses through gateways/proxies, without a server flag, under HIPAA/ZDR, without the native build, and runs an engine check. sxh has no server flag and is mostly used through a gateway: drop these reasons (recommended) or mimic them?
- **O3 Restart.** Claude Code restarts its process after the opt-in; sxh can switch per session in the daemon without a restart. Accept as a deviation?
- **O4 Background lane.** Implement the async lane (`(dispatched #N)`, `Poll`, events, 2 h) in the first wave or only the waiting lane first?
- **O5 Engine.** goja is ES2020-ish (no top-level await natively; needs a rewrite into an async wrapper) and slower than Bun. Accept goja, or consider another engine?
- **O6 Desktop/SDK/OTel parts** (D21 fields, OTel `repl_` ids and spans, Remote Control/Chrome/computer-use exclusions): not applicable or later?
- **O7 Model-facing texts.** The REPL prompt in the 2.1.346 string table is fragmentary (strings joined at run time). Write sxh's own prompt from the fragments and the d.ts, or keep exact wording where known and paraphrase the rest?

### 8.9 Implementation notes (branch `worktree-agent-codemode`, 2026-12-15)

The owner decisions O1-O7 were applied as the provisional defaults in
REQUIREMENTS.md (OWN-067). Deviations are listed in
[differences-from-cc.md](../differences-from-cc.md#code-mode-experimental-owner-decisions-own-067-o1-o7-2026-12-15).
The protocol is documented in [protocol/code-mode.md](../protocol/code-mode.md).

| ID | Where | Tests |
|---|---|---|
| CODEMODE-01 | `internal/codemode` Decide; `application/codemode.go` codeModeLayers (shell, user, flag and managed layers; project and local refused); envx twin | TestCodeModeDecide; e2e TestCodeModeScriptRows, TestCodeModeRefusedByToolOptions |
| CODEMODE-02 | dialogs/codemode_optin.go, app/codemode_optin.go; `~/.sxh.json` `codeModeCaveatsAcceptedV1`; `-p`/SDK need the accepted opt-in | e2e TestCodeModeScriptRows (opt-in checkpoint) |
| CODEMODE-03 | Header line (⚠ warning colour), `/status` "Code Mode" row; goja self-check | TestCodeModeLines, TestCodeModeEngineSelfCheck; e2e TestCodeModeRefusedByToolOptions |
| CODEMODE-04 | codemode/texts.go, output.go (`<repl-output>`, record for hooks) | TestCodeModeOutputText |
| CODEMODE-05 | repl/rewrite.go (async wrapper, top-level bindings to globals, last expression), repl/realm.go, prelude.js | TestCodeModeVMPersists…, …TopLevelAwait…, …Sealed |
| CODEMODE-06 | prelude.js (`$`, `edit`, `write`, `file`, console ring, timers, `running`), host.go (tool globals, `searchTools`, `describeTool`) | TestCodeModeVMToolGlobalsAndShell, …McpThrows…, …EditWriteFile, …SearchAndDescribe |
| CODEMODE-07 | realm.go own-time interrupt, heap watcher, call cap, argument checks, wall caps (prompt time paused via `tools.PromptWaiting`), uncut file | TestCodeModeVMOwnTimeStopsAndTimersCleared, TestCodeModeVMArgumentChecks |
| CODEMODE-08 | FinalToolFilter and prompt section (repl/prompt.go, globals.d.ts); subagents with `REPL` in `tools` (and forks) inherit Code Mode and get the "[Code Mode — what the user asked]" framing, and the "what they were answering" block (layout inferred, OWN-068) | TestSubagentCodeMode, TestCodeModeSubagentTask, TestCodeModeSubagentTaskAnswering, TestCodeModeAnsweringTail, TestCodeModeSubagentAnswering; e2e TestCodeModeScriptRows |
| CODEMODE-09 | runtime/agent/nested.go (inner calls take runTool's path under their own name), permissions/codemode.go evaluateRepl; REPL prompt with the description and help text | TestNestedCallTakesTheToolPath, TestEvaluateRepl; e2e TestCodeModeInnerPromptNo, TestCodeModeAskRuleOnRepl, TestCodeModeEscStopsScript |
| CODEMODE-10 | hooks.go whole-name matcher; hooks_posttool.go REPL record and `updatedToolOutput` shape; `continue:false`; feedback caps | TestCodeModeMatcherWholeName; e2e TestCodeModeHookBlocksInnerCall |
| CODEMODE-11 | permissions/codemode.go scriptReview, WrittenOut; hook-changed refusals | TestEvaluateRepl, TestWrittenOut |
| CODEMODE-12 | transcript/tool_repl.go (Code row in ctrl+o, failure label), BriefShow | e2e TestCodeModeScriptRows, TestCodeModeEscStopsScript |
| CODEMODE-13 | realm Async/DispatchWait, `Poll`, `code_mode.script` events, /tasks "Scripts" with stop | TestCodeModeVMAsyncLane; e2e TestCodeModeBackgroundLane |
| CODEMODE-14 | session config keys, VM-lost note, moved-to-ordinary notice, inner items out of history and resume, lost events after a daemon restart (`code-mode-pending.json`) | TestNestedCallTakesTheToolPath; e2e TestCodeModeResumeWithoutCodeMode, TestCodeModeLostAfterDaemonRestart |
| CODEMODE-15 | `session.code_mode`, `.scripts`, `.stop`; feature `code_mode`; `parent_call_id` | e2e TestCodeModeScriptRows, TestCodeModeBackgroundLane |

Inferred (owner decision OWN-068, "Build a best guess"): the "[Code
Mode — what they were answering]" block of a subagent's framing. The
bundle holds its header only in the string table (next to the
no-request text, offset ~221000935); the code that builds it is not
readable there, so sxh infers the layout: when the user's request
passed on answered a message of Claude's (the parent's last assistant
text since the user message before it), the header, a newline and the
end of that message (codemode.AnsweringTail: the last 1,000 characters,
from a line break in their first half when there is one, after `…`)
come after the "what the user asked" block and before the task;
omitted with no request or no such text (codemode.SubagentTask,
application.answeredMessage; TestCodeModeSubagentTaskAnswering,
TestCodeModeAnsweringTail, TestCodeModeSubagentAnswering). Inner call
ids are `toolu_cc_<parent>_<n>`.

#### Live check (2026-12-15)

`SXH_LIVE_OPENAI=1 go test ./tests/tui -run TestLiveCodeMode` ran sxh
against the local gateway (`gpt-6-luna`) with Code Mode on, in the
default mode with an ask rule on Bash. The test passed in 10 s:

- The model made one REPL call, "Create marker then replace text",
  which called `Bash` (`printf live-cm-42 > cm-marker.txt`) and then
  `Edit` (`notes.txt`, alpha → beta).
- The inner Bash call asked with the ordinary "Bash command" prompt.
  After Yes the script went on, and both files changed on disk.
- The main view showed "Ran 1 shell command" and `● Update(notes.txt)`
  with the diff, with no REPL row.
- ctrl+o showed this:

```
● Code(Create marker then replace text)
  ⎿  const shellResult = await Bash({ command: "printf live-cm-42 > cm-marker.txt" });
     if (shellResult.exitCode !== 0) throw new Error(`Shell command failed: ${shellResult.stderr || shellResult.stdout}`
     const editResult = await Edit({ file_path: "notes.txt", old_string: "alpha", new_string: "beta" });
     log(editResult.output ?? "Edit completed");
     <repl-output>
     <tools>Bash, Edit</tools>
     <log>The file notes.txt has been updated successfully.</log>
     </repl-output>

● Bash(printf live-cm-42 > cm-marker.txt)
  ⎿  (No output)

● Update(notes.txt)
  ⎿  Added 1 line, removed 1 line
      1 -alpha
      1 +beta
```
