# Tools, hooks and -p options on unusual input (Claude Code 2.1.358, OWN-122)

Made 2026-12-28 with the parity harness: Claude Code 2.1.358 and sxh
each run the same scripted conversation against the harness's recording
stub (no network, a new home a run). One scripted reply is one tool
call, so each step of a run is one call and its result.

    PARITY_OUT=<scratch> bash scripts/parity/run.sh --run '^odd(read|edit|edit2|bash|search|tools)\.'
    PARITY_OUT=<scratch> bash scripts/parity/run.sh --run '^odd(hooks|cli)/'

Scenarios: `tests/parity/scenarios/odd*.json`, written by
`scripts/parity/gen-odd.py` (tools), `gen-oddhooks.py` (hooks) and
`gen-oddcli.py` (-p options). Run a generator again to change them.

Files here:

- `odd<name>.txt`: for each step of the tool scenarios, the call and the
  result each program gave the model, from the last request of the run
  (`--cc :` Claude Code, `--sxh:` sxh; steps where both gave the same
  text have one line). Made before the fixes of OWN-122, so the sxh
  lines show what was changed.
- `oddcli.txt`: exit code, stderr and stdout of each -p variant where
  the two programs differed, with the variants that were equal listed
  as SAME (program names written alike, ids and times left out).
- `oddhooks.txt`: the same for the hook variants (stream-json lines
  reduced to their type and the fields that differ).

The workspace is written `<ws>`, the run's home `<home>`; the user's
home path and the host name are replaced by placeholders of the same
length. What was learned is in knowledge/03-tools.md, 05-hooks.md and
15-headless-and-sdk.md, sections "Changed in / checked on 2.1.358
(OWN-122)".
