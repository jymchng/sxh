# Claude Code 2.1.341 → 2.1.346: what changed, triaged for sxh

The parity target moved to 2.1.346 on 2026-12-12 (owner decision,
REQUIREMENTS.md OWN-015). This page triages every item of the official
changelog between the two versions
([changelog/2.1.345-2.1.346.md](changelog/2.1.345-2.1.346.md), verbatim;
2.1.342 to 2.1.344 were not released). It follows the method in
[KNOWLEDGE.md](KNOWLEDGE.md#start-with-the-official-changelog-owner-2026-12-12):
the changelog first, then the bundle (`.cc-bundles/bundle-2.1.346.js`),
then live checks.

**Status of this page (2026-12-12):** triage from the changelog only. No
item has been confirmed in the bundle or live yet, and sxh's state has
not been checked. Every "applies" row is **to check**. The bundle string
diff (for what the changelog leaves out) is still to be done.

**Not applicable as a group** (sxh has no counterpart):
- VS Code (`[VSCode]`), Claude Code on the web, Remote Control, Claude
  Tag, Claude Desktop and the self-hosted runner;
- Bedrock, Vertex, Foundry and GovCloud, Workforce Identity and Entra
  sign-in;
- the Windows and PowerShell items;
- the macOS keychain;
- npm installs;
- OpenTelemetry export (sxh only strips `OTEL_*` from hook
  environments);
- subscriber fast-mode credits;
- the safeguards model switch for flagged messages (Fable/Opus
  server-side policy);
- startup speed.

These rows are left out below.

Columns: ID, the item (shortened), the sxh area (requirement prefix),
and the triage: **applies**, **part** (applies in part), or **n.a.**
with the reason.

## 2.1.345

| ID | Item | Area | Triage | Claude Code evidence | sxh (dev ee53e32e) |
|---|---|---|---|---|---|
| D345-01 | `/workflows`: `p` resumes a failed or stopped workflow; agents that finished do not run again | WF | applies | New in 346: `Resume the failed workflow by calling:`, `Resume the stopped workflow by calling:`, `If an error in its script ended it, fix the script file first.`, `/workflows` hint ` to view dynamic workflow runs, or resume one that ended early`, `some finished work saved` (341 had only `Resume the paused workflow by calling:`) | missing: `p resume` is offered only for a paused run (internal/tui/dialogs/workflows.go `controls`: `resume = Status == "paused"`), the daemon refuses others (internal/application/workflows.go `Resume`: "is %s, not paused"), `ResumePrompt` has only the paused text, and the hint lacks ", or resume one that ended early" (internal/tui/app/workflows.go:251). Build: resume `failed` and `killed` runs that have a script path and run id, with the failed/stopped prompt texts and the "some finished work saved" row note |
| D345-02 | Shift-click selects text in fullscreen (click start, Shift-click end) | TERM | applies | changelog only (no Shift-click string outside the changelog text) | missing: a Shift+left click is a plain click (internal/tui/app/mouse.go `handleMouseMsg` checks only `ModCtrl`; `mouseDown` clears the selection). Build: Shift+click in transcript rows extends the selection from the last click or the current selection's anchor to the clicked cell |
| D345-03 | Managed `permissions.webFetchAllowRulesSkipAsk` | CONF, PERM | applies (settings key and its effect) | `webFetchAllowRulesSkipAsk` (new identifier in 346, absent in 341; no schema description in the strings) | missing: no such key (grep finds nothing). Build: managed-only `permissions.webFetchAllowRulesSkipAsk`; when true, a `WebFetch(domain:…)` allow rule wins over an ask rule (e.g. `ask: ["WebFetch"]`) for that domain; files internal/settings/schema_table.go, internal/settings/keys.go, internal/settings/status.go, internal/permissions/rules.go `Evaluate`, internal/permissions/managedonly.go |
| D345-04 | Managed `sandbox.allowManagedExcludedCommandsOnly` | CONF, sandbox | applies | `sandbox.allowManagedExcludedCommandsOnly`, "…allowManagedExcludedCommandsOnly, so only excluded commands from managed settings are honored" (present in 341 already; first documented in 2.1.345) | done: internal/application/sandbox_scopes.go (`managedTrue("sandbox.allowManagedExcludedCommandsOnly")`, excluded commands from the managed scope only), internal/application/sandbox_update.go (refusal `Can't exclude "…". Your admin manages this list. Ask them to add it.`); tests internal/config/settingsfile_test.go, internal/server/routes_sandbox_keys_test.go |
| D345-05 | Tool, permission and Stop hooks receive `model` and `context_window.context_window_size` | EXT (hooks) | applies | changelog only (the hook input builder is not in the string bundle; `context_window_size` exists only in the status-line input) | missing: `hooks.Payload` has no `model` and no `context_window` (internal/hooks/hooks.go). Build: add `model` and `context_window: {context_window_size}` to the tool, permission and Stop events (the `effortEvents` set, internal/hooks/run.go), filled in internal/extensions/module/hooks_runner.go `enrichPayload`; docs/protocol hooks page. Exact shape (string id or object) and event list need a live probe |
| D345-06 | Rewind no longer overwrites your own changes to a file after Claude's edit to it was refused | SESS (rewind) | applies | changelog only | partial: rewind never overwrites silently (internal/history/snapshots.go `restoreOne`: a file changed since the agent's last edit is a conflict; TUI asks "Overwrite my changes and rewind", internal/tui/app/cmd_rewind.go). But a refused edit still leaves a snapshot row (internal/history/capture.go `beforeTool` runs before the permission check in the executor; `afterTool` ignores `res.NotRun`), so the file is listed as changed and raises a false conflict. Build: drop the call's pending snapshot rows in `afterTool` when the result is `NotRun` (internal/history/capture.go, a delete in internal/storage/sqlite/snapshots.go) |
| D345-07 | Pictures and documents are no longer dropped silently when the API refuses one | SESS | applies | media-strip retry already in 341 (`retry:media-strip:`, `Removed unprocessable  (API 400 had no usable path); retrying.`, `onMediaStripped observer threw`, `[media-item-limit] …`); the new notice text is not identifiable in the strings | missing (larger gap): sxh has no media-strip retry at all: an API refusal of an image or PDF ends the turn with the API error (internal/providers/apierror.go `TextUnprocessable`), the block stays in the history. Build: on a 400 naming a media block, remove that block (or the newest/over-size ones), tell the user with a visible notice, retry; files internal/runtime/agent/loop.go (retry), internal/providers/apierror.go (classify), internal/runtime/agent/history.go (strip), a TUI notice row. Notice text needs a live probe |
| D345-08 | Background hooks that fail are shown; Claude gets the message of an `async` hook that exits 2 | EXT (hooks) | applies | New in 346: ` hook ran in the background and exited with code 2, so it didn't block anything. Its stderr: ` and ` more background hook reports were…` | missing: for an `async` hook without `asyncRewake`, internal/extensions/module/hooks_runner.go `asyncHookDone` keeps only systemMessage, JSON additionalContext and exit-0 stdout: exit 2 and other failures are recorded (`m.record`) but neither shown nor sent to the model. Build: exit 2 → the model gets "<name> hook ran in the background and exited with code 2, so it didn't block anything. Its stderr: …"; a failure → a visible notice; cap with "N more background hook reports were…" (suffix needs a live probe) |
| D345-09 | `$CLAUDE_PROJECT_DIR` of project hooks is right after `/cd`; a CLAUDE.md that a `SessionStart` hook creates is read | EXT, MEM | applies | changelog only | done: after `/cd` (session.move) the session's `WorkspacePath` is the new folder (internal/application/session_move.go `SessionMove`) and hooks get it as `CLAUDE_PROJECT_DIR` (internal/hooks/exec.go `ProjectDir: dir`, dir = `call.WorkspacePath`/`t.WorkspacePath` in internal/extensions/module/hooks.go); SessionStart hooks run before the first model call and instruction files are read from disk for every model call (internal/application/workspace.go `instructionsContext`), so a CLAUDE.md the hook writes is read. No dedicated test |
| D345-10 | Rules in `~/.claude/rules` are read when the folder has an unreadable link | MEM | applies (`~/.sxh/rules`) | changelog only | done: internal/instructions/instructions.go `rulesUnder` skips an entry whose `os.Stat` fails and a folder whose `EvalSymlinks`/`Open` fails, and goes on with the others (used for `~/.sxh/rules`, `~/.claude/rules` and project rules). No dedicated test for an unreadable link |
| D345-11 | Worktree sessions and subagents no longer refuse ordinary Bash (loops, `source`) | PERM, AGENT | applies | changelog only | done (the defect does not exist in sxh): sxh has no worktree-specific Bash check; Bash (`EffectShell`, internal/tools/builtin/shell.go) is not touched by the background-isolation guard (internal/application/bg_isolation.go `bgIsolationGuard`, write-effect path tools only) and goes through the same shell rules in worktree sessions and subagents |
| D345-12 | Bash of parallel subagents no longer waits on a slow `git status` | AGENT | applies | changelog only | done (the defect does not exist in sxh): Bash never waits on git; the only per-session `git status` is the context snapshot, read once per session with `--no-optional-locks` and a 10 s timeout (internal/application/usercontext.go `readGitStatus`, cached in `gitStatusCache`) |
| D345-13 | Subagents of a scheduled task no longer get the whole task | BG, AGENT | applies | changelog only (anthropics/claude-code#115578) | done (the defect does not exist in sxh): a fired schedule is enqueued as an input of the schedule's own session (internal/scheduler/scheduler.go `deps.Enqueue(ctx, sch.SessionID, …)`); subagents are separate sessions that get only the Agent tool's prompt |
| D345-14 | Subagents' worktrees: not left locked after their background work ends, not deleted when a message arrives as they finish | AGENT | applies | changelog only (`git worktree unlock` count unchanged 341→346) | done (adapted): sxh never locks agent worktrees (no `git worktree lock` in internal/); an unchanged worktree is removed at run end (internal/application/agents_isolation.go `settleIsolation`) and made again at the next turn start (`restoreIsolation`, internal/application/agents.go, TOOL-53), so a message arriving as the agent finishes gets it back. No test for the race |
| D345-15 | No waiting for finished background agents after rewind, retry or edit | AGENT, SESS | applies | changelog only | done (the defect does not exist in sxh): running background work is read from the agent run store (internal/application/goals.go `backgroundWork`: `RunsByParentTx`, `RunRunning`), not from the transcript; rewind, retry and edit do not change it |
| D345-16 | Stop and Esc end a command that "Send now" moved to the background | COMP-41 | applies | changelog only (SDK `send_now` interrupt docs unchanged 341→346) | missing: turn.cancel does not end a process Send now moved to the background: internal/application/actors.go `cancelTurn` cancels only the worker; processes moved with `procs.ViaSendNow` (internal/application/sendnow.go `moveHolderVia`) keep running. Build: record the moved process ids per turn and stop them on cancel (sendnow.go, actors.go, internal/procs/foreground.go) |
| D345-17 | `/stop` in `claude agents` says to open the session and run `/stop` there, instead of starting a session | HUB | applies | no new string; the generic ` isn't available in agent view. Open a session and run it there` (`unavailable_in_agent_view`) is in 341 and 346; exact /stop wording needs a live probe | missing: `/stop` in the agents view dispatch input starts a new session with "/stop" (not in internal/tui/app/hub_menu.go `hubListedCommands`, so internal/tui/hub/slashmenu.go `slashEnter` lets it through and internal/tui/hub/hub.go dispatches it). Build: route `/stop` to internal/tui/hub/notify.go `unavailableCommand`. The peek reply's `/stop` already interrupts the peeked session |
| D345-18 | Long background sessions no longer stall on the first turn after a restart | BG | applies | changelog only (cause not visible in the strings) | done as far as checkable: queued turns restart after a daemon restart (internal/application/turns.go `drainAllQueues`; restart tests in internal/history/l3_test.go, internal/interactions/l3_test.go); no sxh stall known |
| D345-19 | `/code-review` no longer asks at every read when the branch or commit is not checked out | CMD | applies | new in 346: "If that target is a branch, tag, commit or range that is not checked out here, read it in place through git, from this directory, and leave this checkout as it is:", "Write the SHA out in every command" (fetch + `git rev-parse FETCH_HEAD`, diff `<remote>/HEAD...<sha>`, `git fetch --unshallow`, `git show <sha>:<path>`, `git grep -n <pattern> <sha> -- <path>`, no copy of the target, rules passed word for word to subagents) | missing: internal/codereview/target.go builds only pull/merge request targets (`targetOf`, `prTarget.section`); branch, tag, commit and range targets get no read-in-place section. Build: that section (internal/codereview/target.go, internal/codereview/codereview.go) |
| D345-20 | No "Unknown skill" for a skill just saved with Write or Edit in an existing skills folder | EXT (skills) | applies | changelog only (`Unknown skill: `, `skill_invoke_not_found` unchanged) | partial: a miss re-reads the session view (internal/extensions/module/skills.go `skillLoader.Load` → internal/extensions/module/hooks.go `sessionView`), but through the 3 s snapshot cache (internal/extensions/module/module.go `snapshotTTL`), so a SKILL.md written in the last 3 s can still give `unknown skill`. Build: force a reload on a miss |
| D345-21 | Auto mode no longer blocks ordinary work as a way around tools Claude Code turned off | PERM (auto) | applies | changelog only (classifier's Auto-Mode Bypass text unchanged 341→346) | done (the defect does not exist in sxh): sxh's classifier is told only the user's deny rules (internal/permissions/automode/prompt.go `DenyRules`); tools sxh turned off are never listed to it |
| D345-22 | Turning auto-memory off stops saving in an open conversation | MEM | applies | changelog only (`autoMemoryEnabled` unchanged) | done: the memory section is rebuilt every turn (internal/application/memory.go `memorySection`, an `agent.DynamicSection`), the memory folders' auto-allow re-reads `autoMemoryEnabled` on every call (`memoryDirs`), the MEMORY.md index is gated (internal/application/workspace.go `instructionsContext`). No test of the toggle mid-session |
| D345-23 | `claude purge` with a symlinked projects folder: exit 1 and list what to delete | CMD (purge) | applies | new in 346: ", so this project's transcripts there stay, with their sessions' edit history, task lists and debug logs. Delete them by hand, and leave the rest of that folder, which other projects may use.", "this system can't delete it without following links", "transcripts that may belong to this project or to another one", "…or delete those paths by hand so that the next purge can find them." | missing: internal/cli/purge.go `fileItem` runs `os.RemoveAll`: on a symlinked project folder it removes only the link and reports success; `--all` skips linked entries of projects/ silently. Build: Lstat the projects root and each project folder; for a link delete nothing behind it, list it with these texts, exit 1 (output layout needs a live probe) |
| D345-24 | Small or narrow windows: the selected option of questions and `/model`, "don't ask again" for MCP tools, and long `/config` names stay visible | TERM-11 | applies (check against v0.1.85's small-terminal work) | changelog only | partial: done: `/model` scrolls to the highlighted row (internal/tui/dialogs/modelpick/modelpick.go `View`); permission prompts on short screens (incl. MCP "don't ask again") shrink options with ↑/↓ (TERM-11, `TestPermissionShortScreen` in internal/tui/dialogs/small_test.go). Missing: the question dialog does not scroll its options (internal/tui/dialogs/question.go `View`); `/config` long names at narrow widths unchecked (internal/tui/dialogs/config/config.go) |
| D345-25 | Copied text no longer repeated or out of order when scrolling while selecting in fullscreen | TERM | applies | changelog only | done (by construction): the selection is held in transcript coordinates (internal/tui/app/mouse.go `mouseDown`/`mouseDrag` → `tr.SetSelection`), and the copy comes from `tr.SelectedText`, not the screen. No test for wheel-scroll while selecting |
| D345-26 | `CLAUDE_CODE_SUBPROCESS_ENV_SCRUB` on Linux no longer stops Bash loading `~/.profile` | ENV | applies | changelog only | done (by construction): the scrub removes only credential variables (internal/envx/scrub_names.go); the snapshot shell runs as a login shell (`-l -c`/`-i -l -c`) and reads ~/.profile (internal/shellenv/snapshot.go `runShell`) |
| D345-27 | `/voice on` accepted | CMD | n.a. if sxh has no voice (to check) | changelog only (voice texts such as "Voice mode needs a Claude.ai account. Run /login to sign in." exist in 346; `Unknown mode: ` unchanged) | n.a.: COMP-26 is n.a. (claude.ai account feature, docs/tui/research/requirements.md); sxh answers `/voice` with the service-command message (internal/tui/app/cmd_unknown.go `ccServiceCommands`) |
| D345-28 | An `opusplan` row from `modelPicker` shows in `/model` | CMD-06 | part (sxh's own model catalogue, owner decision) | to do | to do |
| D345-29 | Screen reader: MCP questions, forms, tabs and `/diff` say what is selected; Ctrl+C clears a prompt's text field; Up and Down move through `/` and `@` suggestions; Enter runs a command only if you arrowed to it or typed its full name | A11Y, COMP-15 | applies | to do | to do |
| D345-30 | Automatic session titles name the goal of the work | PROMPT | applies (title prompt text) | to do | to do |
| D345-31 | Plan mode: Claude decides whether to use Explore and Plan agents, and suggests plan mode only when the approach is unclear | PROMPT, PLAN | applies (prompt and tool text) | to do | to do |
| D345-32 | After Claude asks a question, other actions planned in the same reply do not run; Claude decides again with the answer | TOOL (AskUserQuestion) | applies | to do | to do |
| D345-33 | Auto memory: Claude can again act on a go-ahead you asked it to remember | MEM | applies (prompt text) | to do | to do |
| D345-34 | `/release-notes` is now `/changelog` (what's new since your last update, searchable); the old name still works | CMD | applies (sxh has `/release-notes`) | to do | to do |
| D345-35 | `claude login` and `claude logout` point to `claude auth login`/`logout` instead of starting a session | CLI | applies (sxh prints this only when the output is not a terminal) | to do | to do |
| D345-36 | Auto mode ignores approvals from hooks of skills, commands and agents | PERM (auto), EXT | applies | to do | to do |
| D345-37 | Auto mode checks sandboxed Bash like any other: `sandbox.autoAllowBashIfSandboxed` no longer approves; an ask rule on all of `Bash` asks | PERM, sandbox | applies | to do | to do |
| D345-38 | Managed `sandbox` settings with an invalid value are no longer ignored: they can restrict commands or stop startup; `claude doctor` lists them | CONF, sandbox | applies | to do | to do |
| D345-39 | macOS managed profiles: `cleanupPeriodDays` under `Settings` ignored again | CONF | n.a. (macOS profiles) | to do | to do |
| D345-40 | The sandbox looks for `@anthropic-ai/sandbox-runtime` on PATH | sandbox | part (sxh's own sandbox) | to do | to do |

## 2.1.346

| ID | Item | Area | Triage |
|---|---|---|---|
| D346-01 | `sandbox.allowNewRepositories` (macOS): sandboxed commands may clone or create git repositories in the project | sandbox, CONF | part (settings key; macOS sandbox) |
| D346-02 | `claude plugin uninstall` and `/plugin` warn when saved options or secrets may remain | EXT (plugins) | applies |
| D346-03 | `cc_entrypoint` in `metadata.user_id` through an LLM gateway; `CLAUDE_CODE_ATTRIBUTION_HEADER=0` leaves it out | wire, PROMPT | to check (what sxh sends in `metadata`) |
| D346-04 | After Esc on `/compact`, a `!` command, or `/rewind` to a command, the next message is no longer ignored | COMPACT, COMP | applies |
| D346-05 | "Summarize from here" in `/rewind` keeps the conversation when the message is before an earlier summary | SESS (rewind) | applies |
| D346-06 | No "Prompt is too long" after a large CLAUDE.md changes; summaries not cut at the output limit | COMPACT | applies |
| D346-07 | Deleting a background session in `claude agents` no longer deletes a worktree another session uses | HUB | applies |
| D346-08 | Stop ends a `/loop` that sets its own pace; Stop does not rerun an old message (cloud) | BG | part (the `/loop` half) |
| D346-09 | Subagents no longer end early, without a result, after starting a Monitor, nor lose their task when resumed | AGENT | applies |
| D346-10 | Commands with a `timeout` over 10 minutes are no longer stopped early in `-p` and the SDK | TOOL (Bash), HEAD | applies |
| D346-11 | Claude no longer undoes your edits to a file it wrote after you mention only some lines | TOOL (Edit) | applies |
| D346-12 | An edit waiting for approval is no longer rejected when another agent finishes | PERM | applies (the terminal half) |
| D346-13 | The `@` list attaches the right file for names with non-English letters, symbols or spaces | COMP (mentions) | applies |
| D346-14 | Grep finds matches at the end of a line in CRLF files | TOOL (Grep) | applies |
| D346-15 | Part of a Jupyter notebook too large to read whole can be read | TOOL (Read) | applies |
| D346-16 | Picking a built-in command in the `/` menu no longer runs a skill of the same name | CMD, EXT | applies |
| D346-17 | Built-ins such as `/plan` and `/goal` no longer run twice when a new message interrupts a `UserPromptSubmit` hook | CMD, EXT | applies |
| D346-18 | A folder's `AGENTS.md` is loaded after `/cd` into it; `InstructionsLoaded` fires for a subfolder's `AGENTS.md` | MEM, EXT | applies |
| D346-19 | Skills with `context: fork` report hitting `maxTurns`, or that `general-purpose` ran because their agent was not loaded | EXT (skills) | applies |
| D346-20 | No `/login` advice when the API refuses a request for another reason (blocked IP) | HEAD, errors | applies (sxh's error text) |
| D346-21 | Resuming behind a gateway with its own model names keeps earlier thinking and the prompt cache | CACHE, SESS | applies |
| D346-22 | Changes to an MCP server's tools are seen without reconnecting when it does not declare `tools.listChanged` | MCP (EXT) | applies |
| D346-23 | An organisation's effort cap of `low`/`medium` applies when `CLAUDE_CODE_EFFORT_LEVEL` is `auto`, `unset` or a number | CFG-10 | applies |
| D346-24 | Turning Ultracode off holds after compaction | WF | applies |
| D346-25 | `/code-review` of a branch in a shallow clone reports only the branch's changes | CMD | applies |
| D346-26 | Forking a `/btw` side question with `f` no longer asks it twice | CMD (`/btw`) | applies |
| D346-27 | `cp` and `sed` that only read skill, agent, command and `--plugin-dir` folders no longer ask for permission | PERM | applies |
| D346-28 | `claude agents` shows a resumed background session once; the error for an outdated session names `claude respawn` | HUB | applies |
| D346-29 | `claude purge` that cannot read a transcript folder lists it and exits 1 | CMD (purge) | applies |
| D346-30 | Copied text no longer misses or repeats lines when selecting past the edge, scrolling or shrinking in fullscreen | TERM | applies |
| D346-31 | The cursor no longer jumps out of the prompt while an MCP server's form waits | COMP, MCP | applies |
| D346-32 | Mods' floating boxes no longer cover warnings and queued messages | MOD | applies (the VS Code click half is n.a.) |
| D346-33 | Git over SSH in the sandbox with symlinked `~/.ssh` or `allowRead` listing `~`; Linux sandbox writes to hidden `~/.ssh`, `~/.aws`, `~/.okta` now fail with an error | sandbox | part (sxh's sandbox) |
| D346-34 | Auto mode checks Claude's edits to scripts that `PreToolUse` and `PermissionRequest` hooks run | PERM (auto), EXT | applies |
| D346-35 | `claude -p` text or JSON output exits 1 when a skill or custom command cannot build its prompt | HEAD | applies |
| D346-36 | `claude mcp get` hides secret header and environment values (`[REDACTED]`) | CLI (mcp) | applies |
| D346-37 | Results of background MCP tools over 50,000 characters go to a file; `anthropic/maxResultSizeChars` raises it | MCP, OUT | applies |
| D346-38 | The sandbox keeps Claude Code's own program read-only | sandbox | part (keep sxh's binaries read-only) |
| D346-39 | `claude plugin validate`: files in a plugin's `bin/` are a note, not a warning (`--strict` passes) | EXT (plugins) | applies |
| D346-40 | Linux (breaking): the sandbox starts the system's `bwrap` and `socat` whatever `PATH` says; managed `sandbox.bwrapPath` and `sandbox.socatPath` choose others | sandbox, CONF | applies |

## Next steps

1. Confirm the "applies" and "part" rows in `bundle-2.1.346.js`
   (strings, settings schema, hook input fields, command list), and
   record each confirmed fact in its area file under `knowledge/`.
2. Diff the 2.1.341 and 2.1.346 bundle string tables for changes the
   changelog does not list (prompt text, tool descriptions, wording).
3. Check sxh's state for each row, then implement the gaps area by area.
   The owner deferred the gap-closing wave on 2026-12-12 (OWN-017): ask
   before starting it.
