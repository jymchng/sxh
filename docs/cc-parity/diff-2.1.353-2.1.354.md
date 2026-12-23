# Claude Code 2.1.353 → 2.1.354: what changed, measured against sxh

Study for OWN-104 (2026-12-22). Nothing is implemented yet. sxh was
measured on `dev` 12e6de66d (v0.1.112).

**Inputs.** The official changelog ([changelog/2.1.354.md](changelog/2.1.354.md),
160 items; D354-NN is item NN); the string tables of both bundles
(`scripts/parity/sentences.py`); every `--help` page of the 2.1.353
option list (58 pages, identical); offline requests of both versions
([captures/cc-2.1.354/](captures/cc-2.1.354/NOTES.md)); the side-by-side
harness against both versions.

**Result.** 82 rows below: gap 0, partial 0, matching 25, to probe 0, n.a. 6, done 51. Of the done
items, five shipped in v0.1.113 (OWN-105), the 5.6 models, skills, MCP sign-ins and print mode in v0.1.114 (OWN-106); ten rows about conversations and MCP sign-in errors are OWN-112. The other 78 items do not apply: Bedrock,
Vertex, Foundry, the Claude apps gateway, claude.ai accounts, cloud,
Remote Control, Claude Desktop, VS Code, Windows, connectors, the
self-hosted runner, OpenTelemetry, the npm updater, Claude in Chrome,
Code Review (the service).

**Harness.** Against 2.1.353 (130 runs) no difference is unexplained:
the full run listed 20 unclassified findings; reruns outside
`~/.claude/` and with `socat` on `PARITY_EXTRA_PATH` cleared the ones
the set-up caused, one is a long path that wraps, and two are the
attribution reminder (owner decision) in `sdk353/failed.sdk`, which
known.json does not match yet. Against 2.1.354 there are 49 unclassified
findings, most of them the new default models.
**Do not put the harness's output folder under `~/.claude/`:** Claude
Code treats that as a sensitive path and its answers change.

## What the model sees

With the model held at Opus 5.5, one line of the prompt changed (the
list of current models), and one tool: the `gh pr checks` example in
Monitor's description. Fable 5, Fable 5.1, Haiku 5.5, Opus 5 and
Sonnet 4.6 change in nothing but that line.

- **Opus 5.6, Sonnet 5.6** against their 5.5 models: knowledge cutoff
  October 2026; the harness section starts at "Sending content to an
  external service publishes it" (the "For actions that are hard to
  reverse …" sentence is gone); a new paragraph "The training of
  <model> included measures to limit advances …". Opus 5.6 has no
  paragraph on recreating games. Sonnet 5.6 has two new ones, on
  copying games and characters and on declining legitimate work. Effort
  `medium`, max_tokens 128000, the same betas.
- **Fable 5.2, Mythos 5.2**: "Claude should have less confidence in its
  preconceptions and should probably look up" is now "Claude should
  probably look up"; Fable 5.2: "is available without the dual-use
  safety measures to only approved organizations".
- **The `/goal` evaluator** ([capture](captures/cc-2.1.354/goal-evaluator/system-and-schema.txt)):
  the answer is now `parts` (each with `part`, `evidence`, `met`),
  `failing` (tests and builds that failed last), `ok`, `reason`,
  `impossible`, and `unfinished` when only the condition's own limit
  ended the goal; new rules on fallbacks in a condition and on evidence
  that is gone. sxh has its own evaluator prompt and `met`/`blocked`
  answer (internal/goals/goals.go).
- **The goal tool that pauses**: "Waiting on something that will finish
  by itself is not being blocked." is now "Waiting for CI, someone
  else's review or anything else that a command can check is not being
  blocked:"; "… slow or uncertain, or to ask about a choice that is easy
  to change later:" (bundle only).
- **Skills**: of 15 bodies compared, `claude-api` changed in substance
  and `update-config` in its settings schema (`yesCovers` in the network
  rules, enforceAvailableModels, network.ask). `/keybindings-help` swaps
  the order of two keys.

## Changelog items

Evidence: *probed* (the programs were run), *read code* (sxh's code
only), *changelog only*. Sizes: S, M, L.

| ID | Item | sxh | Evidence | Size | What sxh does, and Claude Code's text |
|---|---|---|---|---|---|
| D354-01 | Added Claude Opus 5.6 (`claude-opus-5-6`), now the default Opus model on most plans and providers — 1M context, $4/$20 per Mtok | **done** | probed | S | aliases, default, step down (5-6, 5-5, 5), windows, effort, output limit, prompt sections, auto mode paragraph (internal/claudemodel, internal/ccprompt/model_sections_354.go, internal/usage/fallback_chain.go). No price shown (owner decision) |
| D354-02 | Added Claude Sonnet 5.6 (`claude-sonnet-5-6`), now the default Sonnet model on most plans and providers — 1M context, $2/$10 per Mtok | **done** | probed | S | as D354-01 for `sonnet`, with the two sections of its own (TestModelSections354) |
| D354-04 | Changed effort to start at medium on Opus 5.6 and Sonnet 5.6: a level or auto-compact window you saved for Opus 5.5 or Sonnet 5.5 doesn't carry … | **done** | probed | S | default `medium`; `modelSettings` of 5.5 do not apply to 5.6, and the user settings' `effortLevel` is left out for the models that start at medium (captures `saved-effort`) |
| D354-08 | Changed new sessions with fast mode on, in the terminal and VS Code, to stay on Opus 5.5 where Opus 5.6 can't run fast; pick Opus 5.6 in the model … | **done** | read code | S | a fast session starts on claude-opus-5-5, 5.6 runs at standard speed, `/fast` switches to 5.5; notices, `/model` and picker texts (captures `fast-mode`) |
| D354-18 | Added Shift+Up/Down (Apple Terminal: Ctrl+X then = or -) to set effort (on clouds, newest models only); not on Claude apps gateway or Claude API … | matching | probed | - | shift+up / shift+down and the ctrl+x chords exist (internal/tui/app/effort.go) |
| D354-19 | Added `sandbox.filesystem.ask`: paths that sandboxed commands can't open until you allow them on a prompt | **done** | probed | L | the paths are closed to every sandboxed command, by any link or `..`, until a yes under the failed call or the rule `SandboxNetworkAccess(file:<path>)` of the user settings opens them; sessions that cannot ask keep them closed; a deny wins, a project's files open nothing. New: event `sandbox.path_blocked`, method `sandbox.path.allow` ([capture](captures/cc-2.1.354/sandbox-ask/NOTES.md)) |
| D354-20 | Added a notice when you resume a conversation in a terminal while it's still open in the desktop app or another terminal, because the two can't … | n.a. | read code | - | sxh terminals share one daemon and session |
| D354-21 | Added a start-up warning and a `/status` line when auto memory's `MEMORY.md` is over its 200-line or 25KB load limit | done | live | S | OWN-112: warning row and /status, "ask sxh"; internal/tui/app/memory_over.go; captures memory-over-limit; TestMemoryIndexOverItsLimit |
| D354-22 | Added horizontal scrolling with the mouse for wide tables and code blocks in fullscreen, except on third-party providers; set … | done | changelog only | M | OWN-112: never seen running in 2.1.354; built from the changelog, on api.anthropic.com only; internal/tui/transcript/wide.go; captures horizontal-scroll; TestSidewaysScrolling |
| D354-23 | Added image thumbnails to the fullscreen transcript in iTerm2 3.7.9 and later, except in tmux and on third-party providers | done | live (kitty form) | M | OWN-112: never seen running in iTerm2 in 2.1.354; sizes and layout from its kitty form, sequence from 2.1.337; no WebP; captures image-thumbnails; TestImageThumbnails |
| D354-24 | Fixed `claude -p --json-schema` and workflow agents with a schema reporting success when the content filter stopped the reply (regression in 2.1.353) | done | probed | M | a refused reply is asked once more, then the turn ends as in CC: API error text, exit 1, is_error, no structured_output; also in subagents, workflow agents and the terminal (internal/providers/refusal.go, loop.go; captures `print/refusal-*`) |
| D354-26 | Fixed `/code-review --base <branch>` often reviewing that branch instead of your own changes (regression in 2.1.349) | matching | probed | - | `--base` is no flag in 2.1.354 either (read as part of the target); the prompts agree. The fix itself was not seen |
| D354-27 | Fixed subagents limited to Read, Grep and Glob receiving your recent messages in auto mode (regression in 2.1.347) | matching | read code | - | recent user messages go to the classifier only (internal/application/automode.go) |
| D354-28 | Fixed deleting a background session removing its worktree along with the uncommitted changes of another stopped session that was started inside it | matching | read code | - | `sxh rm` keeps a worktree another session uses or that holds work (internal/cli/bg.go) |
| D354-29 | Fixed a background subagent with its own worktree editing your main checkout if it had changed nothing yet and was resumed after a usage limit or … | matching | read code | - | a removed worktree is made again at the same path; never the main checkout (agents_isolation.go) |
| D354-30 | Fixed worktrees and branches of finished agents sometimes being left behind when several agents end at the same time | matching | probed | - | six worktree agents ending together, three runs: nothing left behind |
| D354-31 | Fixed saves over sshfs emptying or corrupting a file when the server could not store the new content; the save now fails and the old file is kept | matching | read code | - | temporary file, errors returned before the rename (internal/workspace/workspace.go) |
| D354-32 | Fixed the late or missing warning in the terminal when a broken link or a file in `~/.claude/projects` stops a conversation from being saved: it … | **done** | probed | M | `session.transcript_health`, a warning above the mode line and on `-p`'s stderr (internal/homestore/health.go; TestTranscriptHealthEvent) ([capture](captures/cc-2.1.354/transcript-unsaved/NOTES.md)) |
| D354-33 | Fixed pressing Up after you queued a slash command such as `/clear` and then a message: it joined the two, so the message was never sent | **done** | probed | S | Up takes the message and leaves the command (internal/tui/app/queue.go takeable; TestTakeable) ([capture](captures/cc-2.1.354/queue-take-back/NOTES.md)) |
| D354-34 | Fixed `claude -p` sometimes exiting before a background subagent reported back, when its Monitor or background command ended or it got a message … | matching | probed | - | `-p` waits for a subagent's background command and report (Monitor variant not probed) |
| D354-35 | Fixed `claude -p` stopping background subagents and workflows after 10 minutes while a scheduled wakeup still kept the run open | done | probed | S | the ceiling waits while a wakeup is pending (cmd/sxh/headless.go bgWait.over) |
| D354-36 | Fixed `claude -p` sometimes staying open after background work had finished, and then ending on a second answer, because of a fallback timer that … | done | probed | S | the 2.1.354 texts for loops and other prompts, stop texts, whole-minute times (internal/tools/builtin/schedule.go; captures `print/wakeup-texts.txt`) |
| D354-37 | Fixed `claude -p` sometimes printing no reply when it was stopped by SIGTERM or Ctrl+C while waiting for background work | matching | probed | - | SIGTERM and SIGINT during the background wait print the reply |
| D354-39 | Fixed `claude -p --json-schema` returning no structured output when `--agent` names an agent with a `tools` list | done | probed | S | StructuredOutput stays with an agent's `tools` list (internal/application/agents.go filterTools) |
| D354-40 | Fixed prompt cache misses after a restart in `claude -p` and Agent SDK sessions, caused by a hint about charts in the system prompt that came and … | n.a. | read code | - | sxh has no chart hint |
| D354-43 | Fixed Claude stopping partway to ask what to do when you request more subagents than can run at once: it now starts the rest as others finish | **done** | probed | S | the 2.1.354 text (ConcurrentLimitText, internal/application/agents_usagelimit.go; captures `subagent-results/limit.txt`) |
| D354-44 | Fixed Claude sometimes launching the next batch of subagents right after you stop all agents with Ctrl+X Ctrl+K | **done** | probed | M | one notification per stopped agent in one turn, with the note on "continue"; Ctrl+C holds them for the next prompt with its own note; rows as in CC (internal/application/agents_stopall.go; captures `stop-all-agents`) |
| D354-46 | Fixed `claude stop`, `attach`, `logs`, `respawn` and `rm` not accepting the full session ID that `/status` shows | matching | read code | - | full session ids are accepted (internal/cli/bg.go MatchSession) |
| D354-47 | Fixed the reply box in `claude agents` closing when the list re-sorted, which sent the rest of the reply to a new or different session | **done** | probed | S | the box closes when its row leaves; the reply goes nowhere else and is back with the row (internal/tui/hub/hub.go syncSel; TestHubReplyWhenItsRowLeaves) ([capture](captures/cc-2.1.354/agents-reply-row-gone/NOTES.md)) |
| D354-48 | Fixed reminders and `/loop` running twice when a session is open in two windows: they now run once, in the window you last wrote in | matching | read code | - | schedules belong to the daemon and fire once |
| D354-49 | Fixed Claude sometimes starting again by itself while a `/goal` is active: within a minute after you press Esc, or at a check-in after a usage … | **done** | probed | S | Esc in a running turn drops the pending re-prompt and check-in; a usage limit pauses the goal. Esc on an idle session keeps both, as measured in 2.1.354 (internal/goals/interruption.go; captures `goal`) |
| D354-53 | Fixed skills and commands with `model: opus` or `sonnet` using the session's model when `availableModels` or your organization allows only an … | done | probed | M | the newest allowed model of the family that keeps the context window, else the session's (captures `model-allowlist/`) |
| D354-55 | Fixed `/model` replacing a saved alias such as `sonnet` or `opus[1m]` with a fixed model ID when you pressed Enter on its row with a third-party … | done | read code | S | OWN-112: the saved alias stays; internal/tui/dialogs/modelpick; TestEnterOnTheCurrentRowKeepsTheSavedAlias |
| D354-59 | Fixed a session staying on a skill's or command's `model`, meant for one turn, after you move it to the background or use `--continue` or `--resume` | matching | read code | - | a skill's model ends with its turn |
| D354-60 | Fixed fast mode staying on for the rest of the turn and in subagents after it was switched off | matching | read code | - | speed is resolved at each request |
| D354-63 | Fixed every message and `/compact` failing with "does not support image input" after an image reached a model that takes none; it now answers … | **done** | probed | M | images are left out, one notice, the turn and /compact go on (internal/providers/imagesout.go, internal/history/summarize.go; TestL3ModelWithoutImageInput) ([capture](captures/cc-2.1.354/image-refusing-model/NOTES.md)) |
| D354-64 | Fixed an API error when a damaged PNG was read or pasted, and good images being dropped from the conversation when the Claude API refused a … | **done** | probed | M | a damaged image gives Read's error text, and in a prompt `[Image could not be processed: …]`; good ones beside it are sent (internal/tools/builtin/read_image.go, internal/server/input_images.go; TestDamagedImages, TestTurnDamagedImage) ([capture](captures/cc-2.1.354/damaged-images/NOTES.md)) |
| D354-65 | Fixed every later message failing behind some gateways after a command printed NUL bytes, as `find -print0` does | **done** | probed | S | NUL bytes reach the model as spaces (tools.SpaceNULs; TestShellNULBytesAreSpaces) ([capture](captures/cc-2.1.354/nul-output/NOTES.md)) |
| D354-66 | Fixed sign-in failing for some MCP servers that use Microsoft Entra ID, because Claude Code added a slash to the server's address | matching | read code | - | the OAuth resource is used as given |
| D354-67 | Fixed `claude mcp login` signing you out of the MCP server when run without a terminal, such as in CI or over `ssh` without `-t` | **done** | probed | S | the terminal is checked before the stored grant is forgotten (internal/mcp/mcpcli/auth.go; TestLoginLogout) ([capture](captures/cc-2.1.354/mcp-sign-in/NOTES.md)) |
| D354-68 | Fixed `/mcp` and `claude mcp list`, `get` and `login` showing raw HTML when an MCP server answers client registration with an error page; they now … | **done** | probed | S | Claude Code's texts for a web page, for the token endpoint too (internal/mcp/oauth.go; TestSignInWebPage) ([capture](captures/cc-2.1.354/mcp-sign-in/NOTES.md)) |
| D354-69 | Fixed `mcp_tool` hooks sometimes being skipped just after their MCP server's session expired, mainly in `claude -p` and the SDK, and staying off … | done | probed | S | a hook connects its server again at once and repeats a call lost with its session (captures `mcp-hook-reconnect/`) |
| D354-70 | Fixed SessionStart, Setup, CwdChanged and FileChanged hooks being skipped when the config folder is read-only | matching | probed | - | SessionStart hooks run with a read-only config folder |
| D354-71 | Fixed prompt hooks giving no verdict behind a gateway that doesn't serve the default model yet: they now also try the older model that the … | **done** | probed | M | hook model, session model, its older models or `--fallback-model`; the session's model by default behind a gateway (internal/application/hook_eval.go; captures `prompt-hook-models`) |
| D354-73 | Fixed a missing warning for MCP deny and ask rules with a `C:/` path and no parameter name, and Claude not being told when a rule it saves, such … | done | live | M | OWN-112: internal/permissions/rulenotes.go; captures rule-notes; TestRuleNote, TestRuleNotesOfAChange, TestPrefixRuleWithStar |
| D354-74 | Fixed auto mode blocking safe actions behind gateways that send the stop reason `END_TURN` in capitals | matching | probed | - | `END_TURN` works in the main loop and the classifier; other capitals (`MAX_TOKENS`, `REFUSAL`) are not mapped (anthropic.go stopReason) |
| D354-75 | Fixed auto mode asking for permission when `cp`, or `sed -n` with `$` or a pattern, only reads a file through a symlink that leads out of the … | matching | probed | - | reads through a link run without a question |
| D354-77 | Fixed memory growing with every tool call in auto mode in repositories with many tracked branches | n.a. | read code | - | no branch list in auto mode |
| D354-78 | Fixed needless Bash permission prompts on Bedrock, Vertex, Foundry and gateways: for a `cd` and then only allowed reads when a `Read` deny rule is … | done | live | S | OWN-112: internal/permissions/readonly.go; captures quoted-dollar; TestQuotedDollar |
| D354-79 | Fixed `/permissions` sometimes showing none of a project's saved rules in an open session | matching | read code | - | /permissions asks the daemon each time |
| D354-80 | Fixed Claude asking you to approve entering a worktree, then failing with "Cannot enter an existing worktree", in sessions that started outside a … | done | live | S | OWN-112: internal/permissions/worktree.go, internal/application/worktree_session.go; captures enter-worktree; TestEnterWorktreeAsks |
| D354-81 | Fixed some healthy worktrees being refused, with advice to remove their `.git` entry, when `git` was briefly slow to answer, as on a busy Windows … | matching | read code | - | 30 s limit, git's own error, no advice to delete `.git` |
| D354-82 | Fixed `grep` in the Bash tool hiding lines or keeping blank ones with filters such as `grep -vE '(^#\|^\s*$)'` | matching | probed | - | same output; sxh does not replace grep |
| D354-83 | Fixed `module`, `ml` and `spack` not being found in Bash commands on accounts that have no `~/.bashrc` or `~/.zshrc` | done | live | S | OWN-112: login shell for every account; internal/shellenv/snapshot.go; captures desktop-and-shell; TestSnapshotLoginShellForEveryAccount |
| D354-85 | Fixed Claude not being told that a command's long output was cut when it couldn't be saved, or that Grep and Glob results are partial when a … | **done** | probed | S | Grep and Glob say that a message or the time limit stopped them, with what they had (internal/tools/builtin/searchstop.go; TestSearchCutShort, TestMessageStopKeepsThePartialResult); an output that could not be saved was already told ([capture](captures/cc-2.1.354/search-cut-short/NOTES.md)) |
| D354-86 | Fixed sandboxed commands sometimes failing to start on Linux when several sessions run at once, and continuing to run on macOS after Claude Code … | done | sxh tested on Linux; macOS half read and unit-tested only | - | OWN-112: found and fixed in sxh: a command bound the mount point another one had made for a missing protected path and did not start when that one ended first (internal/application/sandbox.go `adoptGuards`; TestSharedGuards, TestSandboxManySessionsAtOnce). macOS: the command ends with the daemon (internal/sandbox/watch.go; TestEndWith runs the wrapper on Linux, never run on a Mac) |
| D354-90 | Fixed `/usage` Stats showing token totals two to three times too high: each response now counts once, so your totals drop; saved ones are … | matching | read code | - | one usage record per response |
| D354-91 | Fixed `/usage` Stats leaving out Workflow agents and the start of sessions whose transcript is over 100 MB | matching | read code | - | child sessions count; no transcript is read |
| D354-93 | Fixed Macs failing to connect with `NODE_OPTIONS=--use-system-ca`: on every OS it now keeps the built-in certificates, unless … | n.a. | read code | - | Go binary: system store plus extra CAs |
| D354-95 | Fixed a queued message taking the lines you had selected in your IDE for your next message | **done** | read code | S | a prompt in the client's own queue keeps the selection it was typed with (internal/tui/app/ide_selection.go; TestIDESelectionOfLocalQueue) |
| D354-96 | Fixed CLAUDE.md imports that go through a link to a file outside the project being left out without asking (anthropics/claude-code#113267) | done | live | M | OWN-112: the question at start and in /config, `workspace.imports.get`/`.set`; captures external-imports; TestExternalImports, TestExternalImportsQuestion |
| D354-97 | Fixed background command and monitor output staying in the temp folder after a normal exit with `--no-session-persistence` or … | done | probed | S | the session's logs go with it; CLAUDE_CODE_SKIP_PROMPT_HISTORY is read in every mode (session.create no_persistence) |
| D354-98 | Fixed the end of a long prompt being cut off below the task list in fullscreen mode | matching | probed | - | the end of a long draft stays visible below the task list |
| D354-102 | Linux: Fixed some copied text, such as certificates and Perl code, not pasting in other apps on Wayland when `wl-copy` is installed | done | live | S | OWN-112: `--type text/plain`, primary selection too; internal/tui/term/integration.go; captures desktop-and-shell; TestClipboardChain |
| D354-112 | Reverted letting `SubagentStop` hooks block structured output or read it in `last_assistant_message` (added in 2.1.353); use a `PreToolUse` hook … | matching | read code | - | sxh built only the part 2.1.354 keeps: no revert needed |
| D354-113 | Improved `/goal`: it takes up to 8,000 characters, up from 4,000, Claude stops sooner once the goal is met, and it says when only a limit such as … | **done** | probed | M | 8,000 characters, the evaluator's request and answer keys, "Goal ended by its own stop rule", the hook-output reminder, the PauseGoal text (internal/goals; captures `goal`) |
| D354-114 | Improved subagents after you decline one of their tool calls: they're less likely to look for another way to do it | **done** | probed | S | "… The user declined it." The bundle's sentence after it did not show in eight probes and is not sent (internal/permissions/service.go; captures `subagent-results/declined.txt`) |
| D354-115 | Improved subagents resumed after your plan's usage limit: they're now told that files may have changed, so they're less likely to overwrite edits … | **done** | probed | S | the limit's notice with the reset time, and "You were paused, …" in the resumed run's first request (internal/application/agents_usagelimit.go; captures `subagent-results/usage-limit.txt`) |
| D354-116 | Improved sandbox permission prompts in fullscreen mode: you can now click a choice to answer, as well as press its keys | **done** | probed | M | a click on a choice of the sandbox's question, about a site or a path, answers as its key ([capture](captures/cc-2.1.354/sandbox-ask/NOTES.md)) |
| D354-117 | Improved `/doctor prompt-audit` to check saved memories and find writing-style rules, such as "sacrifice grammar", that make Claude's writing worse | **done** | probed | S | prompt-audit-scope.md is 2.1.354's |
| D354-118 | Updated the `/claude-api` skill for Opus 5.6 and Sonnet 5.6, with migration and prompting guidance, and to offer a one-line install of the `ant` … | **done** | probed | M | the skill's prompt and 132 files are 2.1.354's, with sxh's one adapted line |
| D354-121 | Changed `enforceAvailableModels` to keep the previous default model when the list allows it but not the new one, instead of taking the first entry | done | probed | M | default, else the model it replaced, else the first usable entry (captures `model-allowlist/`) |
| D354-126 | Changed (breaking) `sonnet`: Sonnet 5.6 gives an error if `CLAUDE_CODE_EXTRA_BODY` sets thinking to `disabled` or `between_tools`; drop that … | n.a. | read code | - | the API refuses the setting; no client change seen. Applies through D354-02 (`sonnet` becomes 5.6) |
| D354-127 | Changed MCP sign-ins that Claude starts to finish from your browser again, without the second question in Claude Code that 2.1.353 added | **done** | probed | M | 2.1.353's question, its answers kept for the session, the notice rows, the "Return to" page and the capability `mcp_sign_in_confirm` are gone; the browser step finishes the sign-in in every permission mode, dontAsk too. Found with it and done: a redirect URL Claude submits to `complete_authentication` is approved by a person, No selected, and refused in sessions that cannot ask ([capture](captures/cc-2.1.354/mcp-signin/NOTES.md)) |
| D354-128 | Changed `mcp_tool` hooks to retry, so they may run twice, instead of blocking when their server restarts or its connection keeps dropping; set … | done | probed | S | a hook connects its server again at once and repeats a call lost with its session (captures `mcp-hook-reconnect/`) |
| D354-129 | Changed managed `PostToolUse` hooks: a failed tool call now stays an error when they rewrite its output, so they can't turn it into a success | matching | read code | - | a failed call never runs PostToolUse, so it stays an error |
| D354-131 | Changed plugins installed from npm to need npm 7 or later; a wrapper around `npm` has to pass on `NODE_OPTIONS` and stay in the same folder | n.a. | read code | - | sxh installs with `npm install`, not a `npm pack` wrapper |
| D354-133 | Changed `/rewind` to keep the current permission mode when you pick a prompt from before a resume or `/branch`; a plan mode prompt still turns … | done | live | M | OWN-112: mode per prompt, `(current)` row; internal/tui/app/cmd_rewind.go, internal/tui/dialogs/rewind; captures rewind-mode; TestRewindPermissionMode |
| D354-134 | Changed @-mentions to leave out some symlinks that lead outside the project; to attach one, add a `Read` allow rule for the file that it leads to | done | probed | M | left out with Claude Code's note (captures `paths/`) |
| D354-135 | Changed status summaries and `--bg` names to send an `inference_geo` set in `CLAUDE_CODE_EXTRA_BODY`, using the session's model if the small model … | done | live | S | OWN-112: job label request, models, inference_geo; internal/application/agents_namer.go, agents_jobstate.go; captures job-names; TestJobHelperModel, TestBackgroundSessionIsNamedByTheModel |
| D354-137 | Changed most animations to hold still on Linux when GNOME is set to reduce motion. To bring them back, turn off "Reduce motion" in `/config` | done | live | S | OWN-112: gsettings; internal/tui/prefs/motion.go; captures desktop-and-shell; TestSystemReducedMotion |
| D354-140 | Removed the "Sandbox blocked" line above the input: blocked sites show under the command that was blocked, and the notice that a background … | **done** | probed | S | the line is gone (it was a notice above the input); the ended notice gives the number of sites, in the terminal, to the model and in stream-json; `process.exited` has `sandbox_blocked_sites` ([capture](captures/cc-2.1.354/sandbox-ask/NOTES.md)) |

## Found on the way, older than 2.1.354

- **`sxh -p` does not wait for a running dynamic workflow** (probed):
  cmd/sxh/headless.go bgWork ignores workflows. Claude Code waits and
  prints the follow-up answer. **Done** (OWN-106): waits, in every format.
- `--json-schema`: Claude Code ends the turn after a successful
  StructuredOutput call; sxh makes one more request. When the tool is
  never called Claude Code reminds once ("[structured-output-enforce] You
  MUST call the StructuredOutput tool …") and ends with success; sxh
  reminds five times and reports an error, with exit 0. **Done**
  (OWN-106): Claude Code's flow.
- `--agent` with `tools: Read, Grep` offers only Read; Claude Code Read,
  Grep and DeferredToolPlaceholder. **Done** (OWN-106).
- No `gitStatus` block in a repository without commits; Claude Code
  sends one with an empty "Recent commits:". **Done** (OWN-112).
- sxh asks before `echo` and `ls` with quoted special characters
  (`echo 'a (b)'`).
- A prompt hook that answers `ok: false` to UserPromptSubmit in `-p`:
  Claude Code ends with success and "Operation stopped by hook: …"; sxh
  with error_during_execution. **Done** (OWN-106).
- After an image is removed sxh loses the "[Image removed: …]" note.
  **Done** (OWN-112).
- S353-11, the slow-command reminder, is live
  ([capture](captures/cc-2.1.354/slow-command-reminder/reminder.txt)).
  **Done** (OWN-112): 15 seconds of wall time, measured.
- About 50 facts in knowledge/ marked `gap` for 2.1.347 to 2.1.353 are
  built already. **Done** (OWN-112): the labels name the tests.

Left open by the link and deny rule work (measured, smaller): a bare
`Edit` allow rule also allows Write in sxh; an Edit rule on a path lets
`echo x > file` run in Claude Code and asks in sxh; an additional
directory that is itself a link; Write/Edit on an unread file outside the
project; `echo '{a,b}'` asks; some `-p` refusal texts. A prompt hook
without a `model` uses the session's model behind a custom base URL in
Claude Code, haiku in sxh.

## What the models are told (OWN-112, 2026-12-23)

Every text of about 400 runs of 2.1.354 was compared whole with sxh's,
under `-p` and in the terminal, for main agents, subagents, forks and
workflow agents, on Opus 5.6, Sonnet 5.6, Haiku 5.5, Fable 5.2 and the
older models ([captures](captures/cc-2.1.354/told/NOTES.md)). What
differed and was built is in knowledge/ 02 to 07 and 15, in the sections
marked OWN-112. The field-by-field harness had hidden these behind broad
entries of known.json; `TestTold` compares the texts block by block and
has no such list.

Not built, as 2.1.354 sent them in no run: the diff of a changed
instruction file (S347), "# Working as a subagent", "so it can hide a
failed test", the note on PDF text, "the turn was ended to deliver the
message".

## Order proposed

1. Done in v0.1.113: D354-53, 69, 121, 128, 134, writes through links
   and `Read` deny rules for shell commands (both older than 2.1.354).
2. The 5.6 models (D354-01, 02, 04, 118) and the two reworded prompts.
3. Print mode: the workflow wait, D354-24, 35, 39.
4. Reverts: D354-127, 140.
5. `/goal` (D354-113, 49), then images (63, 64), MCP sign-in (67, 68)
   and the small texts (36, 43, 44, 114, 115).
6. The larger additions: D354-19, 22, 23, 96.
