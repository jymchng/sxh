# Staging: knowledge facts from the 2.1.345 re-measure (D345-01..40)

Facts found while confirming the 2.1.345 rows of
[../diff-2.1.341-2.1.346.md](../diff-2.1.341-2.1.346.md) (2026-12-13,
sxh at dev ee53e32e). Each heading names the area file a fact belongs
in; the coordinator moves them there. `bundle:` strings are from
`.cc-bundles/bundle-2.1.346.js`; "new in 346" means absent from
`bundle-2.1.341.js`.

## 05-hooks.md

- 2.1.345: tool, permission and Stop hooks receive `model` and `context_window.context_window_size`<br>bundle: changelog only (the hook input builder is not in the string bundle)<br>source: [changelog 2.1.345](../changelog/2.1.345-2.1.346.md), D345-05<br>sxh: gap (re-measured 2026-12-13: `hooks.Payload` has neither field; would change internal/hooks/hooks.go `Payload`, internal/hooks/run.go event set, internal/extensions/module/hooks_runner.go `enrichPayload`; shape and event list need a live probe)
- 2.1.345: a background (`async`) hook that fails is shown; one that exits 2 sends the model `<name> hook ran in the background and exited with code 2, so it didn't block anything. Its stderr: <stderr>`; excess reports collapse into `<N> more background hook reports were…`<br>bundle: ` hook ran in the background and exited with code 2, so it didn't block anything. Its stderr: `, ` more background hook reports were` (new in 346)<br>source: [changelog 2.1.345](../changelog/2.1.345-2.1.346.md), D345-08<br>sxh: gap (re-measured 2026-12-13: internal/extensions/module/hooks_runner.go `asyncHookDone` drops exit 2 and failures of non-rewake async hooks; would change that function and the TUI notice)
- 2.1.345: project hooks get the right `$CLAUDE_PROJECT_DIR` after `/cd`, and a CLAUDE.md that a `SessionStart` hook creates is read<br>bundle: changelog only<br>source: [changelog 2.1.345](../changelog/2.1.345-2.1.346.md), D345-09<br>sxh: matching (re-measured 2026-12-13: internal/application/session_move.go `SessionMove` sets `WorkspacePath`, hooks get it via internal/hooks/exec.go `ProjectDir`; instructions are read for every model call, internal/application/workspace.go `instructionsContext`; no dedicated test)
