# Workflow journal: what `inputSha256` hashes (OWN-098)

2.1.353's journal.jsonl starts `{"type":"launched","inputSha256":"<hex>"}`
(2.1.351, 2.1.352: `{"type":"launched"}`). The bundle has the field name
only (in an identifier table beside `hiddenScriptSha256`): the Workflow
code is compiled, so its source cannot be read. The preimage was found by
a live probe.

How made (2026-12-21): the parity runner (`tests/parity`, scripted Messages
API stand-in, fresh home, offline, no log-in), Claude Code 2.1.353,
`scenario.json` (`-p --output-format stream-json
--dangerously-skip-permissions`, `enableWorkflows`), scratch folder
/var/tmp/cc353left. The model calls Workflow six times (no agents), then
lists the first line of each run's journal:

| run | script | args | inputSha256 |
|---|---|---|---|
| wf_7aba0e07-7b9 | S1 (`…return 1`) | none | 7180…08b3 |
| wf_f06b698b-3bb | S1 | `"x"` | f41f…9b0d |
| wf_357a9789-037 | S2 (`…return 2`) | none | 52da…2b60 |
| wf_3a5bb074-365 | S1 | `{"a":1}` | f2c9…c0b9 |
| wf_719ba101-4a4 | S1 | `null` | 7180…08b3 (as none) |
| wf_59512417-133 | S1 | `[1,2]` | 5d42…213a |

`journals.txt`: the six lines in full. `brute.py`: the 416 candidate
preimages tried (script forms × args forms × separators, object and array
encodings); only `sha256(JSON.stringify([script, args]))` (args undefined
→ `null`, compact JSON, UTF-8) matches all of them. It also gives the value
of the TaskStop probe's run (60e7…a5ac, captures task-stop-unknown) and of
the run in workflow-agent-continue (df73…5e47). A resumed run appends no
new `launched` line (workflow-agent-continue/resumed-agent-353.txt keeps the
first run's).

sxh: internal/workflow/journal.go `InputSha256` (JSON.stringify in goja),
written by internal/application/workflows.go. Tests: internal/workflow
TestInputSha256MatchesClaudeCode353 (these values),
TestWorkflowRunsAgentsAndNotifies (the journal's first line).
