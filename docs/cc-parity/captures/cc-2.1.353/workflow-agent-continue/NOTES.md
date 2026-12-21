# A resumed workflow continues the agent that was cut off (D352-15)

Changelog 2.1.352: "workflow agents continue where they stopped after a
usage limit reset or a resumed workflow" (before, they started over).

## How it was made

Offline, parity runner (`tests/parity`), `scenario.json` (`-p
--output-format stream-json`, `enableWorkflows`), Claude Code 2.1.351,
2.1.352 and 2.1.353:

1. The model calls `Workflow` with a script of two agents: `one`
   (`WFAGENT …`, started first and not awaited yet) and `two`
   (`WFOTHER …`). `one` runs `echo AGENT-STEP-ONE`, then `sleep 200`.
   `two` sleeps 8 seconds and answers `FAIL`, at which the script throws:
   the run fails while `one` is inside its second tool call. The journal
   has `one` as `started` only.
2. The model waits (`sleep 20`), then calls `Workflow` again with the
   script without the throw and `resumeFromRunId`.

The run id is not known when the scenario is written, and the tool checks
the id before any hook runs. So `hook.py` (a PostToolUse hook; paths are
the scratch folder's) copies the failed run's folder
(`…/<session>/subagents/workflows/<run id>/`: `journal.jsonl`,
`agent-<id>.jsonl`, `agent-<id>.meta.json`) to `wf_00000000-000` beside
it, and the scenario resumes that id. A link in place of the copy is
refused: `Could not read the journal for workflow run wf_00000000-000:
the run folder <path> is a link to somewhere else, so its journal was not
used. Remove the link and start the run again.` A run id with no folder:
`The journal for workflow run wf_00000000-000 is not on disk, and this
session cannot fetch a remote copy, so there is nothing to resume.
Fallback: Read the agent-<id>.jsonl files in <dir> …`.

`resumed-agent-<version>.txt`: the messages of agent `one`'s first
request on the resumed run (long texts cut; the session id and the
attribution address replaced), then the resumed folder's `journal.jsonl`.

## What they show

- 2.1.351: the resumed run starts `one` again: a new agent id in the
  journal's second `started`, and a request of 2 messages (the task).
- 2.1.352 and 2.1.353: the same agent goes on. The journal's second
  `started` has the same `agentId`. Its request carries the conversation
  so far, then
  - the result of the call that was running (`is_error`): `[Tool call
    interrupted: the session ended before this call's result was
    recorded, so its outcome is unknown. Check whether it took effect
    before relying on it or running it again.]`,
  - and a last message, role `system`: `You were paused, maybe for
    hours, and can go on now. Files and anything else you looked at
    before the pause may have changed since. Tool calls that failed at a
    usage limit can be made again.` (the string is new in 2.1.352).
- `two`, which had finished, comes from the journal in all three.
- 2.1.353's journal starts with `{"type":"launched","inputSha256":"…"}`
  (2.1.351 and 2.1.352: `{"type":"launched"}`).
- TaskStop with an unknown id while a workflow runs (2.1.352): `No task
  found with ID: <id>. Workflow agents running: <agent id> (one)`.

Not captured: the wait for a usage limit to reset (it needs a signed-in
account).
