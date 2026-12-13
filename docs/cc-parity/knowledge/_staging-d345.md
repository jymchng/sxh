# Staging: knowledge facts from the 2.1.345 re-measure (D345-01..40)

Facts found while confirming the 2.1.345 rows of
[../diff-2.1.341-2.1.346.md](../diff-2.1.341-2.1.346.md) (2026-12-13,
sxh at dev ee53e32e). Each heading names the area file a fact belongs
in; the coordinator moves them there. `bundle:` strings are from
`.cc-bundles/bundle-2.1.346.js`; "new in 346" means absent from
`bundle-2.1.341.js`.

## 06-agents-and-background.md

- 2.1.345: `p` in `/workflows` resumes a failed or stopped (killed) workflow, not only a paused one; agents that finished come from the journal and do not run again. The resume prompt has one variant per state: `Resume the paused workflow by calling: …`, `Resume the stopped workflow by calling: …` and `Resume the failed workflow by calling: …`, the failed one adding `If an error in its script ended it, fix the script file first.`; the stopped one is followed by ` The user asked for this after the stop.` (placement needs a live probe). The `/workflows` hint reads ` to view dynamic workflow runs, or resume one that ended early`, and a resumable row says `some finished work saved`<br>bundle: `Resume the failed workflow by calling: `, `Resume the stopped workflow by calling: `, `If an error in its script ended it, fix the script file first.`, `or resume one that ended early`, `some finished work saved` (all new in 346)<br>source: [changelog 2.1.345](../changelog/2.1.345-2.1.346.md), D345-01<br>sxh: gap (re-measured 2026-12-13: resume only for `paused` runs, internal/tui/dialogs/workflows.go `controls`, internal/application/workflows.go `Resume`/`ResumePrompt`; hint text internal/tui/app/workflows.go:251; would change those files)
- 2.1.345: subagents in a scheduled task no longer get the whole task (anthropics/claude-code#115578)<br>bundle: changelog only<br>source: [changelog 2.1.345](../changelog/2.1.345-2.1.346.md), D345-13<br>sxh: matching (re-measured 2026-12-13: a fired schedule is an input of its own session, internal/scheduler/scheduler.go `deps.Enqueue(ctx, sch.SessionID, …)`; subagents get only the Agent prompt)
- 2.1.345: Bash commands of parallel subagents no longer wait (sometimes minutes) where `git status` is slow<br>bundle: changelog only<br>source: [changelog 2.1.345](../changelog/2.1.345-2.1.346.md), D345-12<br>sxh: matching (re-measured 2026-12-13: Bash never waits on git; the context snapshot runs `git --no-optional-locks status --short` once per session with a 10 s timeout, internal/application/usercontext.go `readGitStatus`)

## 14-tui.md

- 2.1.345: in fullscreen, Shift-click extends a selection without dragging: click the start, Shift-click the end (terminals that pass Shift-clicks)<br>bundle: changelog only<br>source: [changelog 2.1.345](../changelog/2.1.345-2.1.346.md), D345-02<br>sxh: gap (re-measured 2026-12-13: Shift+click is a plain click, internal/tui/app/mouse.go `handleMouseMsg`/`mouseDown`; would change internal/tui/app/mouse.go and the transcript selection API)

## 09-settings-and-configuration.md

- 2.1.345: managed `permissions.webFetchAllowRulesSkipAsk`: WebFetch fetches the domains an allow rule names without asking, even when a rule makes it ask for all others<br>bundle: `webFetchAllowRulesSkipAsk` (identifier, new in 346; no schema description)<br>source: [changelog 2.1.345](../changelog/2.1.345-2.1.346.md), D345-03<br>sxh: gap (re-measured 2026-12-13: no such key; would change internal/settings/schema_table.go, internal/settings/keys.go, internal/settings/status.go, internal/permissions/rules.go `Evaluate`, internal/permissions/managedonly.go)
- 2.1.345 documents managed `sandbox.allowManagedExcludedCommandsOnly` (only excluded commands from managed settings count); the key and its schema text were already in 2.1.341<br>bundle: `allowManagedExcludedCommandsOnly, so only excluded commands from managed settings are honored` (341 and 346)<br>source: [changelog 2.1.345](../changelog/2.1.345-2.1.346.md), D345-04<br>sxh: matching (re-measured 2026-12-13: internal/application/sandbox_scopes.go, refusal in internal/application/sandbox_update.go; internal/config/settingsfile_test.go, internal/server/routes_sandbox_keys_test.go)

## 05-hooks.md

- 2.1.345: tool, permission and Stop hooks receive `model` and `context_window.context_window_size`<br>bundle: changelog only (the hook input builder is not in the string bundle)<br>source: [changelog 2.1.345](../changelog/2.1.345-2.1.346.md), D345-05<br>sxh: gap (re-measured 2026-12-13: `hooks.Payload` has neither field; would change internal/hooks/hooks.go `Payload`, internal/hooks/run.go event set, internal/extensions/module/hooks_runner.go `enrichPayload`; shape and event list need a live probe)
- 2.1.345: a background (`async`) hook that fails is shown; one that exits 2 sends the model `<name> hook ran in the background and exited with code 2, so it didn't block anything. Its stderr: <stderr>`; excess reports collapse into `<N> more background hook reports were…`<br>bundle: ` hook ran in the background and exited with code 2, so it didn't block anything. Its stderr: `, ` more background hook reports were` (new in 346)<br>source: [changelog 2.1.345](../changelog/2.1.345-2.1.346.md), D345-08<br>sxh: gap (re-measured 2026-12-13: internal/extensions/module/hooks_runner.go `asyncHookDone` drops exit 2 and failures of non-rewake async hooks; would change that function and the TUI notice)
- 2.1.345: project hooks get the right `$CLAUDE_PROJECT_DIR` after `/cd`, and a CLAUDE.md that a `SessionStart` hook creates is read<br>bundle: changelog only<br>source: [changelog 2.1.345](../changelog/2.1.345-2.1.346.md), D345-09<br>sxh: matching (re-measured 2026-12-13: internal/application/session_move.go `SessionMove` sets `WorkspacePath`, hooks get it via internal/hooks/exec.go `ProjectDir`; instructions are read for every model call, internal/application/workspace.go `instructionsContext`; no dedicated test)

## 02-system-prompt-and-context.md

- 2.1.345: rules in `~/.claude/rules` are read even when the folder holds a link Claude Code cannot read<br>bundle: changelog only<br>source: [changelog 2.1.345](../changelog/2.1.345-2.1.346.md), D345-10<br>sxh: matching (re-measured 2026-12-13: internal/instructions/instructions.go `rulesUnder` skips entries whose `os.Stat` fails)

## 04-permissions-and-modes.md

- 2.1.345: worktree sessions and subagents no longer refuse ordinary Bash (loops, `source`)<br>bundle: changelog only<br>source: [changelog 2.1.345](../changelog/2.1.345-2.1.346.md), D345-11<br>sxh: matching (re-measured 2026-12-13: no worktree-specific Bash check; internal/application/bg_isolation.go `bgIsolationGuard` covers write-effect path tools only)

## 10-storage.md

- 2.1.345: rewind no longer overwrites your own changes to a file after Claude's edit to it was refused<br>bundle: changelog only<br>source: [changelog 2.1.345](../changelog/2.1.345-2.1.346.md), D345-06<br>sxh: partial (re-measured 2026-12-13: done: no silent overwrite, a changed file is a rewind conflict, internal/history/snapshots.go `restoreOne`; missing: a refused edit still leaves a snapshot row, internal/history/capture.go `beforeTool` runs before the permission check and `afterTool` ignores `res.NotRun`, so the file shows as changed and raises a false conflict; would change internal/history/capture.go, internal/storage/sqlite/snapshots.go)

## 01-architecture-and-wire.md

- When the API refuses a request as unprocessable because of a picture or document, Claude Code removes the offending media block and retries (`retry:media-strip`, `-latest`, `-too-large`, `-over-dimension-limit`; `[media-item-limit]` keeps a lower per-request media count for the conversation once a retry is answered); since 2.1.345 the removal is no longer silent<br>bundle: `retry:media-strip-latest:`, `Removed unprocessable  (API 400 had no usable path); retrying.`, `[media-item-limit] The model refused this request as unprocessable. It held`, `onMediaStripped observer threw` (341 and 346); the 2.1.345 notice text is not identifiable in the strings<br>source: [changelog 2.1.345](../changelog/2.1.345-2.1.346.md), D345-07<br>sxh: gap (re-measured 2026-12-13: no media-strip retry, the refusal ends the turn with internal/providers/apierror.go `TextUnprocessable`; would change internal/runtime/agent/loop.go, internal/runtime/agent/history.go, internal/providers/apierror.go and a TUI notice; notice text needs a live probe)
