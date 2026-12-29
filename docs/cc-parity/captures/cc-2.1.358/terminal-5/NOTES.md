# Terminal, fifth round (OWN-122)

Claude Code 2.1.358, 2026-12-29, in tmux (private socket), dark theme,
`--permission-mode default --allowedTools TodoWrite`, an empty home
(its path is written `/HOME/…`), a dummy API key and a local stand-in for
the API (`tests/parity/cmd/parity-stub`) that answers each prompt with
scripted tool calls and texts. Nothing left the machine.

Files are `<screen>-<columns>.txt`, taken at 60x20, 80x24, 120x40 and
200x50 from one scripted session each:

| File | Screen |
|---|---|
| `perm-fetch-*` | the WebFetch permission prompt |
| `perm-edit-60.txt` | the Edit prompt on 20 rows (two empty rows above its rule) |
| `ctrl-o-*` | the detailed view after Bash, Read, Edit, Write, Grep (not offered), a refused fetch and a missing file |
| `ctrl-o-agent-*` | the detailed view after `/clear`, a task list and a background agent |
| `streaming-*` | four seconds into a streamed answer: the spinner row and its tip under the text |
| `stream-100-<n>s.txt` | the same at 100 columns, 1, 3, 16 and 23 seconds after the prompt |
| `queued-*` | two prompts queued behind a turn that waits for its first answer |
| `interrupted-*` | the same after Esc: the prompt stays, `Interrupted`, the queue runs |
| `interrupt-restored-queue-*` | Esc again: both queued prompts back in the composer |
| `ctrl-r-*` | Ctrl+R afterwards: a prompt Esc put back is not listed |
| `sandbox-dependencies.txt` | `/sandbox` without bubblewrap and socat (160x50) |

The request facts (the refusal text after Esc, the interrupted turn's
request) were read from the stand-in's request log, which is not kept.

## Background work (the automation round's list, checked here)

Settings `permissions.allow` for Bash, Agent, Workflow, CronCreate and
CronList, `disableAutoMode`, `--permission-mode acceptEdits`,
`CLAUDE_CODE_DISABLE_SUBAGENT_HANDBACK=1`; 120x40 unless the name says
otherwise. One prompt starts a background agent (answering after 45 or
100 s), a workflow with one agent and a background `sleep 70`.

| File | Screen |
|---|---|
| `workflow-rows.txt` | the turn's rows and the list below the prompt, 8 s in |
| `workflows-running.txt` | `/workflows` while the run runs |
| `workflow-finished.txt` | after the agent and the workflow ended (the shell still runs) |
| `workflow-all-done.txt` | after everything ended and an agent's view was opened and left |
| `tasks-running.txt`, `tasks-agent-row.txt`, `tasks-earlier-row.txt` | `/tasks`: the first row, the agent's row and the `Earlier` row selected |
| `tasks-agent-detail.txt` | Enter on the agent's row |
| `tasks-workflow-panel.txt` | Enter on the workflow's row |
| `tasks-completed.txt` | `/tasks` after everything ended |
| `panel-running.txt`, `panel-workflow-selected.txt`, `panel-workflow-enter.txt` | the list below the prompt: ↓ once, ↓ four times, Enter on the workflow's row |
| `panel-finished.txt`, `panel-finished-selected.txt`, `panel-finished-enter.txt` | the same after the end: the row alone, ↓, Enter |
| `stop-from-detail.txt` | `x` in an agent's detail (one agent, 170 s) |
| `stop-interrupted-prompt.txt` | a prompt cancelled with Esc while an agent of the turn before runs |
| `typed-turn-waits.txt` | a prompt answered while that agent runs, then the agent's end |
| `cron-rows.txt` | CronCreate twice, CronList, and the one-shot job's run |
| `stop-blocked-<columns>.txt` | `/goal` with a check that never passes, after nine checks, at 76 to 120 columns |
| `tasks-scheduled.txt` | `/tasks` right after the two CronCreate calls (a one-shot job and one every five minutes) |
