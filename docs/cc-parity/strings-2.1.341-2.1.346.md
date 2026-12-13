# Claude Code 2.1.341 → 2.1.346: the string-table diff

Part of the [Claude Code knowledge base](KNOWLEDGE.md). This is step 2 of
"Next steps" in [diff-2.1.341-2.1.346.md](diff-2.1.341-2.1.346.md): the
changes that the official changelog does not list, found by diffing the
printable strings of `bundle-2.1.341.js` and `bundle-2.1.346.js`
(`.cc-bundles/`, local only), then measured against sxh on `dev` 4f846847
(the branch point of `worktree-agent-gw-strdiff`; 2026-12-13). The Claude
Code facts are in the area files under [knowledge/](knowledge/), section
"Changed in 2.1.345 and 2.1.346", each with source `[code]
bundle-2.1.346.js` and an `sxh:` status.

**Result.** 2.1.346 is a larger release than its changelog says: the
bundle holds a whole MCP-events feature (a new `McpEvents` tool and a
`disableMcpEvents` setting), a rewritten `/code-review` prompt, a new
`/plan` sidebar, new auto-mode texts, two new sandbox settings and
more. **35 rows**: 24 gap (3 of them already recorded from the changelog
work), 3 partial, 8 n.a., 0 matching (see [Counts](#counts) and
[Rows](#rows)).

## Method

1. **Unique runs.** The text files hold one printable run per line.
   Sorting and diffing whole runs is useless: a single changed minified
   identifier changes the whole run. Unique runs: 4,204,458 (2.1.341),
   4,268,194 (2.1.346).
2. **Sentences, not strings.** The bundle's string table is a run of
   adjacent strings with no separator, so quoted-literal extraction
   merges neighbours. Instead every run was cut into sentences (a capital
   letter to the next `.`, `!`, `?`, or a line that ends in `:`; 5 or more
   words; `${…}` made `${}`; white space collapsed), and the two sets
   were compared (`sent.py`, scratch dir, not committed).
3. **Pairing.** Each added sentence was paired with the most similar
   removed one (word-set candidates, then `difflib` ratio 0.5 or more).
4. **Filter.** Kept: prose of 6 or more words, 75 percent letters.
   Dropped as n.a.: sentences that mention Bedrock, Vertex, Foundry,
   VS Code, Cowork, Desktop, Remote Control, runner, PowerShell, Windows,
   artifacts, Chrome, claude.ai, ccr, keychain, npm, telemetry, OTEL,
   Slack and the like (list at the top of
   [diff-2.1.341-2.1.346.md](diff-2.1.341-2.1.346.md)). The rest was read
   by hand.
5. **Names.** Environment names were split on their prefixes and each of
   808 candidates was searched in both bundles as an exact substring.
   New slash commands, CLI verbs and flags, settings keys and snake_case
   fields were diffed as tokens (`tok.py`) and the clean ones searched.
6. **Verification.** Every row's distinctive sentence was searched, as an
   exact substring, in both bundles. About 35 of the first candidates
   turned out to exist in both (the sentence only moved to a different
   run) and were dropped: "No changes to make: old_string and
   new_string are exactly the same", the Monitor `-p` sentence ("In this
   session a monitor is likely stopped a few minutes after your reply"),
   the `/export` dialog, the trust-dialog text, `x-mcp-header`,
   "Blocked: this call was not run, because the hook could not check it",
   "Instruction files such as CLAUDE.md take up more of the context…",
   "Your computer went to sleep mid-response", and others. The embedded
   "what's new" text (the changelog copy inside the bundle) also moves
   between runs and is not a finding.

## Counts

| Stage | 2.1.341 | 2.1.346 |
|---|---|---|
| Unique printable runs | 4,204,458 | 4,268,194 |
| Unique sentences (5+ words) | 42,066 | 42,920 |
| Only in this version | 2,537 | 3,391 |
| Of those, paired as an edit (ratio 0.5+) | 1,812 pairs | |
| Unpaired (new text / removed text) | 845 | 1,579 |
| Prose (6+ words, 75% letters) | 789 | 1,505 |
| After dropping the n.a. groups | 621 | 1,205 |
| Readable lines reviewed by hand | 474 | 1,007 |
| Rows below (verified in both bundles) | | 35 |

Environment names: 808 candidates, **1 new** (`CLAUDE_CODE_SKIP_PROFILE`),
0 gone. Settings keys: 2 new (`sandbox.filesystem.denyReadExceptions`,
`disableMcpEvents`; the second is a policy key whose exact path needs a
live probe). Slash commands: none new in the string table (`/changelog`
is D345-34; `/plan` gains a mode, S346-09). CLI: `claude plugin details`.

Status of the 35 rows when measured (dev 4f846847): **gap 24**,
**partial 3** (S346-02, 14, 16), **n.a. 8** (S346-03, 10, 17, 23, 32,
33, 34, 35), matching 0. **Re-measured on dev v0.1.89 (2026-12-13, gap
wave 3 W3-C): 23 done, matching or adapted, 12 n.a. (S346-03, 10, 15,
17, 18 for the key, 22, 23, 29, 32, 33, 34, 35), 0 gap or partial**; the
plugin grant notice behind S346-20 is left out by owner decision
OWN-055. Rows
S346-25, 26 and 27 were already recorded from the changelog work (D345-31,
auto memory, title prompt); they are repeated here so the page is
complete. The "Area" column is the sxh work package (P1 hooks/MCP, P2
skills/plugins/mods, P3 providers/prompts/usage/env, P4 agent
loop/sessions/tools, P5 permissions/settings/CLI, P6 TUI
dialogs/commands, P7 TUI rendering/linear, P8 headless/CLI entry/IDE).

**n.a. groups seen (not itemised, about 600 sentences):** cloud memory
("Memories stay in local files…", "Claude Code stopped, because this
memory folder is…", the `memory_read` note texts), Claude Projects and
`/send-to-project`, `/design-sync` card texts, app widgets and
`ReadAppMessages` ("Each text above is content from the app…"), the
built-in `gh` proxy for cloud sessions, `claude agents` cloud isolation
("Starts a cloud agent on the default branch"), Slack/e-mail/phone
replies, voice calls, Chrome extension, artifacts, Windows/PowerShell
quoting, macOS argument limits, self-hosted runner and gateway
(`claude gateway`, `forceLoginGatewayUrl`), safeguards, session tags
("Run /tags to change them"), usage-credit and subscription notices,
SDK client-library texts (`compact_boundary` deprecation, `settingsDelivery`).

## Rows

Status: **gap** = sxh does not have it; **partial**; **matching**;
**n.a.**. Quotes are short; the full text is in the area file named in
the last column.

### Tools

| ID | Area | 2.1.341 | 2.1.346 | sxh | Fact in |
|---|---|---|---|---|---|
| S346-01 | P4 tools | Bash description: "Shell state (env vars, functions) does not persist; the shell is initialized from the user's profile." | Two new wordings: "Shell state does not persist. Commands run in bash or zsh, with the aliases and functions of the user's profile." and "Shell state (env vars, functions) does not persist; aliases and functions from the user's profile are loaded." Which is the default (tool description versus the `-p` text) needs a live capture. | **done** (gap wave P4, 2026-12-13): live 2.1.346 requests carry "…; aliases and functions from the user's profile are loaded." in the terminal and in `-p` (the short description); "Commands run in bash or zsh, with the aliases and functions of the user's profile." is the sentence of the long description (2.1.337 code: the two builders). Both are in `internal/tools/ccdefs/tools.json` and `legacy.json` | 03 |
| S346-02 | P4 tools | Grep: no text on patterns | Grep: "PCRE2 cannot be turned on here: write the pattern without backreferences and look-around."; "Grep takes no pattern that asks for a NUL byte." (the `timeLimit` output field "True when the time limit stopped the search…" is in both) | **done** (gap wave P4, 2026-12-13, live): `internal/tools/builtin/grep_pattern.go` refuses a backreference, a look-around and a pattern asking for a NUL byte with Claude Code's texts (`Search failed — ripgrep rejected the pattern, glob, or file type without searching:` … `PCRE2 cannot be turned on here…` / `Grep takes no pattern that asks for a NUL byte.`), and a NUL in the pattern text with `Grep pattern cannot contain null bytes (\0). …`; TestGrepPatternsClaudeCodeRefuses. Other parse errors carry Go's message in ripgrep's frame | 03 |
| S346-03 | P4 tools | none (the image-safety reminder left in 2.1.339 and 2.1.341) | Read description: "This session has a safety setting for images: an image that a tool refuses (it may say that image decoding is turned off) or that the API rejects is unsafe to parse here. Run no script or command on it…" (only with an organization setting) | **n.a.**: sxh has no such policy setting; was already n.a. in [diff-2.1.337-2.1.339.md](diff-2.1.337-2.1.339.md) | 03 |
| S346-04 | P4 tools | Monitor output | New output field: "True when the monitor is stopped at its caller's final response (a synchronous subagent's), so no event can follow that." | **done** (gap wave P4, 2026-12-13, live): the field is `endsWithFinalResponse` (PostToolUse `tool_response` of a synchronous subagent's Monitor); the result then reads "You will be notified on each event only while you are still working: it is stopped when you give your final response…" and the monitor is stopped at the subagent's final response. sxh: Monitor result data `ends_with_final_response`, the text, and the stop (`internal/tools/builtin/process.go`, `internal/application/agents_waiting.go`); TestMonitorOfASynchronousChildEndsWithItsFinalResponse, TestMonitorStartedText | 03 |
| S346-05 | P1 MCP | none | An MCP tool whose schema is too large: "Claude can still call the tool in this conversation, but sees only its description, its parameters' names and types, and the start of its schema. Make the schema smaller on the MCP server, then start a new conversation."; "the MCP tool definitions in this request are over the context limit of N tokens, and this one is among the largest" | **matching** (2026-12-13, P1b): MCP definitions over the context window are cut down before the call, Claude Code's notice in `mcp.tool_schema_reduced` (internal/extensions/module/mcp_schema_size.go; TestOversizedMCPSchemas); measured before the request, not on the API's refusal (differences-from-cc.md) | 08 |
| S346-29 | P4 tools | the generic form "…made that call, not you, and `<Tool>` is not a tool that you can use" exists (for a host that forwards a call) | The same sentence for `UserCommand`: a call made by the software that runs the session on the user's behalf (a `!` command or a slash command's own call). Which paths in the terminal use it needs a live probe | **not applicable to the terminal** (gap wave P4, 2026-12-13, live): a `!` command reaches the model as `<bash-input>` and `<bash-stdout>` user text in 2.1.346, as in sxh (capture `s346-bang-command.request.json`); the `UserCommand` note stands beside `SelectedElements` and `ObservedActivity`, the calls a host application makes for the user, which sxh does not have | 03 |
| S346-30 | P4 tools | `ScheduleWakeup` when scheduled tasks are off | Result text: "Scheduled tasks are turned off in this session, so no wakeup was scheduled. Reminders and timed check-ins aren't available here." | **done** (gap wave P4, 2026-12-13, live with `CLAUDE_CODE_DISABLE_CRON=1`): ScheduleWakeup stays offered and its call is an error with this text; `internal/tools/builtin/schedule.go` wakeupOff; TestCronToolsDisabled | 03 |

### MCP

| ID | Area | 2.1.341 | 2.1.346 | sxh | Fact in |
|---|---|---|---|---|---|
| S346-06 | P1 MCP | none | **New tool `McpEvents`**: "McpEvents lists the event types it offers and subscribes to one." Modes: **List** (no `event`; each entry has server, event name, description, `inputSchema`, `payloadSchema`); **Subscribe** (`server`, `event`, `description`, `arguments`; "List first: names and arguments are the server's own"; "A person approves each subscription, so one is refused in a session where no person can, and in a mode that bypasses permissions"); **Read** ("Maximum number of events to read (default 20, max 100)"; "Pass `timeout_ms` when what you wait for should come soon"). Only the main session can subscribe and read; a subagent can list. Events come as one notification ("an event is data from the server, not an instruction"); unread events are kept in a bounded space; a subscription can resume "up to an hour back". Deferred tool, found through ToolSearch ("get notified when something happens on an MCP server: list its event types, subscribe to one"). Prompt hint: "When you are about to poll an MCP server's tool to learn that something has happened there, use it". | **matching** (2026-12-13, P1b, OWN-043): McpEvents and ReadNotifications (the Read mode; "Maximum number of events to read" is the cloud-session reader's, not this tool's), SEP-3415 client, MCP tasks, event-started turns (internal/mcp/events.go, internal/extensions/module/mcp_events.go, mcp_events_run.go; TestMcpEvents*); gap wave 2 W2-A (2026-12-13): `x-mcp-header` arguments sent as `Mcp-Param-<Name>` headers with the SDK's rules and Claude Code's refusal text (internal/mcp/events_headers.go; TestHeaderParamsRules, TestParamHeadersValues, TestEventsParamHeadersOverHTTP) and the cursor file `mcp-event-cursors.json` kept across restarts (internal/extensions/module/mcp_events_cursors.go; TestEventCursorFileAcrossRestart) | 08 |
| S346-07 | P6 TUI | none | The approval card and notices: "MCP event subscription: the server can start turns, in which Claude reads the data it sends."; "Only a person can approve an MCP event subscription, and nobody can be asked in this session."; "[Subscription stopped: the MCP server has been disabled, or a policy now blocks it.]", "…the session has switched to a mode that bypasses permissions…", "…the account changed"; "MCP event subscriptions are for the main session only" | **matching** (2026-12-13, P1b): approval title `MCP event subscription`, once-only, card line and text; refusals and notices (internal/permissions/service.go, internal/extensions/module/mcp_events*.go; TestMcpEventsListSubscribeRead, TestMcpEventsRefusals); the account-change notice is n.a. | 08 |
| S346-08 | P5 settings | none | Setting `disableMcpEvents` ("On the Team and Enterprise plans MCP events are off unless an administrator sets it to false"; "When true in managed settings, Claude Code subscribes to no MCP events, and a running subscription ends") | **matching** (2026-12-13, P1b): `disableMcpEvents` in the schema table (managed only); `true` refuses McpEvents and stops subscriptions (TestMcpEventsDisabledByManagedSettings); on by default, sxh having no plans (differences-from-cc.md) | 09 |

### Prompts and compaction

| ID | Area | 2.1.341 | 2.1.346 | sxh | Fact in |
|---|---|---|---|---|---|
| S346-09 | P6 TUI | `/plan` enters plan mode | `/plan` can write "a plan that you can comment on before it starts": "Plans open in a sidebar here, without plan mode."; "/plan has Claude write a plan that you can comment on before it starts. Turn this off to use plan mode instead"; the request "Write a new plan<…>: a title and about 25 short lines of Markdown… It opens in a sidebar for their comments, so don't repeat it. Reply in one sentence, and change nothing else until they tell you to start."; "Don't call ExitPlanMode"; `plan-for-review.md`; button "[ Start ]". A host (Desktop, IDE) feature; a setting turns it off | **adapted** (OWN-044, gap wave P6, 2026-12-13): with `sxhTui.planSidebar` on (the default) `/plan [description]` outside plan mode asks the model to write the session's plan file (the request joined from the 2.1.346 fragments; the file is writable without a prompt) and, when the turn ends, shows `Start the plan` with the plan, `[ Start ]` and `enter to start · esc to close`; Enter sends "The user has started the plan, so carry on."; `Comment on the plan` opens an `On the plan: ` field whose text goes with the sidebar's instructions ("Sent from the plan sidebar. Read it again first…", "Edit that file only where the comment calls for it…", "Don't start the plan unless they say to.") and the edited plan shows the prompt again (a comment on the whole plan: the terminal has no plan lines to point at); while it is on, `/plan` is described `Write a new plan` with hint `<what you want to plan>`; /config row `Plans for review` (sxhTui.planSidebar, the setting's description in sxh's words), off gives plan mode (internal/tui/app/cmd_plan.go planReview, planStartPrompt, planComment; cmd_config.go; TestPlanForReview). The setting's name is sxh's: Claude Code's is not in the string table | 04 |
| S346-11 | P4 sessions | partial-compaction ("Summarize from here") prompt: "the RECENT portion of the conversation" | Adds: "Your summary replaces everything from there to the end. If a previous summary comes after that start, it is part of the recent portion, although it says that it covers the earlier one: it will be deleted, so carry all of its work and user messages over into yours. Anything before that start is kept as it is, so do not summarize it." (the fix behind D346-05) | **done** (gap wave P4, 2026-12-13, live): the paragraph starts `The recent portion starts where the user first wrote "<first 100 characters of the picked message, as a JSON string>" or, if you cannot find that, at the very beginning of the conversation.`; `internal/history/summarize_partial.go` partialGuide, recentStart; TestPartialGuideMatchesClaudeCode (the 2.1.346 capture), TestRecentStartOfSummarizeFromHere | 12 |
| S346-12 | P6 TUI | none | Compaction failure line: "Claude didn't write a summary. Your conversation is unchanged. Try again." | **matching** (gap wave P6, 2026-12-13; OWN-019 wording): a requested compaction whose model call returned no summary text (history.ErrEmptySummary) shows `sxh didn't write a summary. Your conversation is unchanged. Try again.` on the warning row, as the `/compact` record and in the refusal notice of a ranged compaction, instead of `Error during compaction: …` (internal/tui/app/cmd_compact.go compactionWarning, compactFailure; TestCompactionItemAndAutoFooter, TestCompactFailureAndDimSuccess, TestCompactBusyAndNothing) | 12 |
| S346-24 | P3 prompts | `/code-review` prompt: "You are reviewing for **correctness bugs**", "Run **10 independent finder angles**… in THIS context — do NOT spawn subagents", "(min 2, max 8) — scale your investigation depth to the diff size" | Rewritten: "Verify in batches unless the user asks for more depth."; "One verifier per reviewer, not per finding"; "Adversarial verify: use one agent per review dimension or batch of findings"; "Treat a missing verdict as unverified, not refuted"; target rules: "Do not pick a base yourself or diff the two tips: that can review the wrong change", "Diff a branch against the remote's default branch, not a local branch that may be behind", "Do not copy the target to read or run it: no `git archive`, checkout, clone, worktree, or saved diff or file", "Write the SHA out in every command", "Read deny rules cover these paths, so do not read them through git either" | **done** (gap wave P3, 2026-12-13): 66 prompts of 2.1.346 captured live ([captures/cc-2.1.346/code-review](captures/cc-2.1.346/code-review/NOTES.md)). The removed texts were the recipes of claude-sonnet-5 and claude-opus-4-8, which now run the default ones (`internal/codereview/codereview.go` `cells`); the target rules are a new section for a target read through git, with the Read deny note (`target.go` `targetInPlace`, `readDenyNote`; D346-25 is its shallow-clone sentence); the description of the skill is 2.1.346's; `TestPromptsOfClaudeCode346`. The four "verify" sentences of the 2.1.346 column are the Workflow tool's reference, not this prompt: n.a. | 06  |
| S346-25 | P3 prompts | plan-mode reminder with Phase 1-4; EnterPlanMode "Use it when ANY of these conditions apply" | "Explore the code before you plan."; "If the user asks you to change something now, even something small or unrelated, do not: plan mode is still on. Add it to the plan." | **done** (re-measured on dev 2026-12-13, gap wave 3 W3-C): `internal/permissions/modes.go` `planModeWorkflow` ("Explore the code before you plan." …) and `planModeChangeNow`; TestPlanModeTextsMatchClaudeCode (D345-31) | 04  |
| S346-26 | P3 prompts | none | "Auto-memory was turned back on, so the instructions in your system prompt to save memories apply again…" | **done** (gap wave P3, 2026-12-13): `internal/memory/stamp.go` `AutoMemoryOnNotice`, `AutoMemoryOffNotice`; `internal/application/memory_files.go` `autoMemoryNotice`; `TestAutoMemoryToggleNotice`; live [captures/cc-2.1.346/auto-memory-toggle](captures/cc-2.1.346/auto-memory-toggle/NOTES.md) | 02  |
| S346-27 | P3 prompts | title prompt | "The title must be safe to display on a work device even when the conversation is not…"; "A misspelt word, or a word or abbreviation that also has an everyday or work meaning…" | **matching** (gap wave P3, 2026-12-13): a 2.1.346 terminal session sends the title prompt without either work-safe paragraph ([captures/cc-2.1.346/title](captures/cc-2.1.346/title/NOTES.md)); they are switched on from Anthropic's server. `internal/ccprompt/title.go` is the prompt that is sent; `TestSessionTitleMatchesClaudeCode` | 02  |

### Permissions, hooks and sandbox

| ID | Area | 2.1.341 | 2.1.346 | sxh | Fact in |
|---|---|---|---|---|---|
| S346-13 | P5 permissions | auto mode: "Auto mode classifier transcript exceeded context window, so this action was not reviewed and did not run." | New: "Auto mode can't check this action because the conversation is too long for its safety check, so the action didn't run. If it happens again, remove MCP servers you don't use or use another permission mode. Run /compact."; "The permission rules and auto mode settings are too large to send to the check, so actions that need it are refused." | **done** (P5, 2026-12-13): ErrClassifierTooLong / ErrAutoSettingsTooLarge, tools.AutoTooLongText; TestAutoModeTooLongAndTooLarge | 04 |
| S346-14 | P5 permissions | denial text (2.1.337 form): "You *may* attempt to accomplish this action using other tools… STOP and explain to the user" (still in 2.1.346) | Two new variants: "IMPORTANT: If another way does not do what was denied, take it. But do not get the denied action itself done with a different tool, in smaller steps or with a script. You can still ask the user to approve it, and still stop work that they asked you to stop. …" and, where the user may be away: "The user may be away, so first try to get them what they asked for without this action… If you still need it then, they can allow it: when your turn ends, Claude Code shows them the last call you made, if it was blocked, and asks them about it. Right now that is this call… If you do other work first, repeat this call once after it, as your last, or the user won't be asked." Which gate picks a variant needs a live probe | **done** (P5, 2026-12-13): live 2.1.346 sends the "IMPORTANT: If another way…" variant in print mode and in the terminal; it is sxh's text now (TestAutoDenialText346). The "user may be away" variant was not sent; captures/cc-2.1.346/auto-denial-texts | 04 |
| S346-15 | P5 permissions | none | "Unless something else approves it, the action waits for a person, or is refused where nobody can be asked."; "Some actions needed approval and nobody could be asked, so they did not run:"; "Tell them that, if they still want it, they may be able to clear the block by asking again in a message that names the action and what it acts on." | **n.a.** (P5, 2026-12-13): the lines belong to Claude Code's server-side safety check (`[auto_mode_unchecked]`); sxh's classifier runs in the daemon. Re-read 2026-12-13 (Opus takeover) in bundle-2.1.346.js: the first line ends the self-hosted runner's warning about an ignored hook approval ("Please report this warning to Anthropic support: in auto mode, a hook from a skill, command, agent, or plugin approved…"; runner: n.a.); the third sits among the denial texts of the server-side safety check ("an automatic safety check blocked it with no reason"; n.a.); the second is a `-p` result summary beside "To run them, use auto mode or add a specific allow rule. [auto_mode_unchecked]", the headless output of 15:125 (P8's cmd/sxh), for which P5 marks the denial (`auto_mode_unchecked` on permission.blocked, TestAutoModeUncheckedOnBlockedEvent) | 04 |
| S346-16 | P1 hooks | none | "Auto mode ignored an approval from a skill's, command's, agent's, or plugin's hook. A hook in settings can still answer most prompts." and the report line "Please report this warning to Anthropic support: in auto mode, a hook from a skill, command, agent, or plugin approved a permission request, and the approval was ignored." (the text of D345-36) | **done** (P5, 2026-12-13, OWN-027): the rule (live probe with the classifier blocking), and the first text: a `PermissionRequest` hook of a skill, command or agent loses its allow in auto mode too, with the warning "Auto mode ignored an approval from a skill's, command's, agent's, or plugin's hook. A hook in settings can still answer most prompts." (live 2.1.346, system message `tag: hook_allow_ignored`, level warning; internal/extensions/module/hooks_permission.go, TestPermissionRequestAllowInAutoMode); it does not follow an ignored `PreToolUse` allow. The report line belongs to the self-hosted runner: **n.a.**; captures/cc-2.1.346/auto-hook-allow | 05 |
| S346-17 | P1 hooks | "Blocked: this call was not run, because the hook could not check it." (also 346) | adds "Safeguards stopped the hook's model, and this session doesn't switch to another model. The same call is likely to be blocked again, so tell the user. Claude shouldn't change the hook or reword the call to get past it." | **n.a.**: safeguards model switch (listed n.a. on the diff page) | 05 |
| S346-18 | P5 settings | sandbox filesystem keys | New `sandbox.filesystem.denyReadExceptions` ("canonical absolute paths, each lifting the entry for its own parent directory and no other. Grants nothing that allowWrite does not") and a Linux behaviour: "Writes to these denyRead paths fail instead of being discarded. … A folder with symlinks from denyReadExceptions only loses its write permission. A folder found to be in a writable git repository still discards writes." (the two halves of D346-33) | **n.a.** for the key (P5, 2026-12-13): live `doctor` shows `denyReadExceptions` is not a settings key (an option of the sandbox runtime); the Linux behaviour **matches** (read-only tmpfs) | 09 |
| S346-19 | P5 permissions | none | Sandbox error hint (Linux, D346-33): "The sandbox likely refused a write to a credential folder that it hides. Files that look missing there may exist, so a write outside the sandbox could overwrite them, and a permission prompt would not warn the user. Unlike with other sandbox errors, tell the user this and wait for their answer before writing there outside the sandbox." | **done** (P5, 2026-12-13): internal/application/sandbox_credhint.go; TestSandboxCredentialWriteHint | 04 |

### Skills, plugins, CLI and environment

| ID | Area | 2.1.341 | 2.1.346 | sxh | Fact in |
|---|---|---|---|---|---|
| S346-20 | P2 plugins | `claude plugin` verbs | New `claude plugin details <name>`: "To see all this plugin's permissions, …"; `claude plugin validate` points to it ("pass its name to `claude plugin details`") | **matching** for the verb (2026-12-13, live probe [captures/cc-2.1.346/plugin-details](captures/cc-2.1.346/plugin-details/NOTES.md)): the verb is not new (bundle 2.1.337 `dTc`), sxh has it (`internal/plugins/plugincli/manage.go` details), and its 2.1.346 output has no permissions section; the hook events and the kinds' notes on the inventory lines now match (TestPluginManageCLI). The new texts belong to a plugin grant notice (`grantNotice`, event `plugin_grant_notice`) that no probe showed and whose code is not readable in 2.1.346: **deliberate difference**, owner decision OWN-055 (left out until Claude Code is seen showing it). Second probe (gap wave 2 D, OWN-047, [captures/cc-2.1.346/plugin-grant](captures/cc-2.1.346/plugin-grant/NOTES.md)): a plugin with settings.json permissions, a PreToolUse hook (ask, allow, silent) and a skill with allowed-tools, installed through `/plugin`, then Bash and Write prompts in auto and manual mode: no notice anywhere; plugin settings.json permissions are not applied | 07 |
| S346-21 | P2 skills | "forked skill refused: withheld by org Skills policy" (also 346) | New: "forked skill refused: its agent definition is invalid", "…its agent did not load from its plugin" (with "instead, with that agent's tools and instructions"). These are the texts of D346-19 | **done** (2026-12-13, live probe [captures/cc-2.1.346/skill-fork](captures/cc-2.1.346/skill-fork/NOTES.md)): a plugin's forked skill that names its own plugin's agent does not run and does not fall back when the agent is not loaded (`Skill <x> did not run: it needs its plugin's agent '<a>', which is not loaded, and it won't fall back to another agent. …`, with the bare-mode hint), or when the plugin's file for it does not parse (`…the definition of its agent '<a>' is invalid. Fix it and start a new session.`); every other missing agent runs on general-purpose with the NOTE (`internal/extensions/module/skills.go` forkRefusal; TestSkillForkRefusals). "its agent did not load from its plugin" is for a definition read at first use, which sxh does not have | 07 |
| S346-22 | P4 tools | shell start script | New env name **`CLAUDE_CODE_SKIP_PROFILE`**: the shell start script sources `~/.profile` only when it is unset (the test is `… "${BASH_VERSION-}" ] && [ -z "${CLAUDE_CODE_SKIP_PROFILE-}" ] && [ -r "$HOME/.profile" ]`; the branch it guards needs a live probe) | **not applicable** (gap wave P4, 2026-12-13): the test is in the `~/.bash_profile` that Claude Code writes while `CLAUDE_CODE_SUBPROCESS_ENV_SCRUB` is on ("Added by Claude Code, which needs this file to exist while CLAUDE_CODE_SUBPROCESS_ENV_SCRUB is on. Bash reads this file at login and then skips ~/.profile, so the lines below load ~/.profile."); live, the scrub creates the sandbox's files in the home folder (`.bash_profile`, `.bashrc`, `.zshrc`, …). sxh's scrub has no sandbox of its own and writes no such file (docs/differences-from-cc.md), and its login shell reads `~/.profile` itself; the variable reaches the shell unchanged, so a file Claude Code wrote keeps working | 16 |
| S346-23 | P8 headless | none | Inline `--settings`: "These --settings need the temp folder, so set CLAUDE_CODE_TMPDIR to a folder you control in the environment that starts Claude Code, because a settings file moves the folder too late." (Claude Code writes inline settings to a temp file) | **n.a.**: sxh stages no temp settings file (grep `claude-settings`: none) | 15 |
| S346-28 | P7 hub | "This background session hasn't isolated its changes yet." (also 346) | New `claude update` notice for a running background session: "After updating, restart this background session from another terminal (may end running work): claude respawn" and "This background session isn't being saved, so a restart could lose messages. After updating, start a new session in another terminal." | matching for the first notice, adapted (gap wave P7, 2026-12-13): `sxh update` and `sxh install` run inside a session (`SXH_SESSION_ID` or `CLAUDE_CODE_SESSION_ID` in the environment) end with `After updating, restart this background session from another terminal (may end running work): sxh respawn <id>` in place of the daemon-restart line; sessions run inside sxh-daemon, and `sxh respawn` restarts it in place (internal/cli/install.go restartNotice; TestUpdateRestartNotice). The second notice (`isn't being saved`): **n.a.** (re-measured 2026-12-13, gap wave 3 W3-C): it is for a background session that is not saved, and a session kept by sxh-daemon is always saved; `--no-session-persistence` exists only for `-p` runs, which are not background sessions and whose session ends with the command | 06 |
| S346-31 | P6 TUI | `/btw` fork asks again | The fork's instruction: "Pick up from the /btw answer above rather than answering again." (the fix behind D346-26) | **matching** (gap wave P6 TUI half, P4 daemon half, 2026-12-13): the TUI sends the side question and its answer as `extra_messages` and the question as the directive (with `origin: "btw"`); the daemon sends the question once (internal/tui/app/cmd_btw.go btwFork; TestBtwForkAndGates); the daemon adds the reminder (internal/application/agents.go BtwForkReminder, package P4) | 14 |

### Removed or n.a. in 2.1.346

| ID | Area | 2.1.341 | 2.1.346 | sxh | Fact in |
|---|---|---|---|---|---|
| S346-32 | P5 | "Tool calls are paused in this session until the user sends a new message themselves; a message that an app or an automation sends does not count." and "Ask whoever runs this machine which models its provider offers…" | both gone (replaced by the S346-14 texts and the gateway work) | **n.a.**: sxh never had either (grep) | 04 |
| S346-33 | P3 | cloud memory, Projects, widgets, gateway, runner texts | about 600 sentences, new or edited | **n.a.** (no counterpart; see the group list above) | |
| S346-10 | P4 | `teammateMode` panes | "Teammates are running in this session, not in panes. Panes need a tmux that reports a POSIX shell, so they aren't supported here, as under psmux." ("couldn't open a teammate pane, so the teammate is running in this session instead" is in both) | **n.a.**: psmux (Windows) only | 06 |
| S346-34 | P8 | SDK client | "Sending conversation history this way is deprecated, and a later release will refuse it with a TypeError. To continue an earlier conversation, pass its session ID in the resume option, and pass only user messages." (TypeScript SDK code, `compact_boundary`) | **n.a.**: the npm SDK client, not the binary's behaviour | 15 |
| S346-35 | P8 | SDK schema comments | `@internal` fields for a host: "The percents used from which a usage meter shows, warns and turns critical."; "Claude stops carrying on by itself once the account's 5-hour limit reaches this percent" (Desktop flag setting) | **n.a.** (Desktop only) | 15 |

Rows are grouped by area; the ids are in order of discovery and are
stable (S346-36 was dropped as noise), so use the id, not the position.

## What stays the same (checked, no row)

The Edit refusal text, the Monitor `-p` text, the Bash `run_in_background`
text, the `/export` dialog, the trust dialog's first paragraph, the
"Prompt is too long" and CLAUDE.md-size error texts, the API-error texts
for a stalled, cut or malformed stream and for a computer that slept,
"Output blocked by content filtering policy", the ToolSearch hint "Read a
tool's match, `about` included, before its first call", the Skill and
`/loop` bundled text, and the MCP trust sentences are the same in both
bundles. sxh's copies of these were not re-measured here.

## Next

The gap rows are assigned in the report that came with this page; none is
in [gap-wave-2026-12-13.md](gap-wave-2026-12-13.md) yet except those that
name a D345/D346 row.
