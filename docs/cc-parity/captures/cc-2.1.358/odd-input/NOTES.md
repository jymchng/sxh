# Tools, hooks and -p options on unusual input (Claude Code 2.1.358, OWN-122)

Made 2026-12-28 with the parity harness: Claude Code 2.1.358 and sxh
each run the same scripted conversation against the harness's recording
stub (no network, a new home a run). One scripted reply is one tool
call, so each step of a run is one call and its result.

    PARITY_OUT=<scratch> bash scripts/parity/run.sh --run '^odd(read|edit|edit2|bash|search|tools)\.'
    PARITY_OUT=<scratch> bash scripts/parity/run.sh --run '^odd(hooks|cli|settings)/'

Scenarios: `tests/parity/scenarios/odd*.json`, written by
`scripts/parity/gen-odd.py` (tools), `gen-oddhooks.py` (hooks),
`gen-oddcli.py` (-p options) and `gen-oddsettings.py` (user settings). Run a generator again to change them.

Files here:

- `odd<name>.txt` (read, edit, edit2, bash, search, tools): for each
  step of a tool scenario, the call and the result each program gave the
  model, from the last request of the run. A step marked SAME has the
  one text both gave; a step marked DIFF has Claude Code's (`--cc :`)
  and sxh's (`--sxh:`). Made after the fixes of OWN-122, so the DIFF
  steps are what is left: the order of files written in the same
  millisecond, the program's name, random file suffixes, and the
  differences recorded as not changed in the knowledge files.
- `oddcli.txt`, `oddhooks.txt`, `oddsettings.txt`: for each variant,
  SAME, or the lines that differ (`-` Claude Code, `+` sxh, `~` fields
  of a JSON line that differ): exit code, stderr, stdout. Program names
  are written alike, ids and times are left out. oddhooks and most of
  oddcli were run before the fixes; the variants named in the knowledge
  files as fixed were run again after them.

The workspace is written `<ws>`, the run's home `<home>`; the user's
home path and the host name are replaced by placeholders of the same
length. What was learned is in knowledge/03-tools.md, 05-hooks.md,
09-settings-and-configuration.md and 15-headless-and-sdk.md, sections "Changed in / checked on 2.1.358
(OWN-122)".
