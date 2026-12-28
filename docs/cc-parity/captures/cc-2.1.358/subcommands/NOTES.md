# Subcommands, settings files, environment names and config-folder files (2.1.358)

Made 2026-12-28 for OWN-122 (second round, subcommands). Claude Code
2.1.358 (native build, linux-x64) and sxh of the same day's branch ran
side by side, each in its own new home: `env -i`, `HOME` in a scratch
folder, `CLAUDE_CONFIG_DIR=$HOME/.claude` for Claude Code, a dummy
`ANTHROPIC_API_KEY`, `ANTHROPIC_BASE_URL` and the proxies on a closed
local port (or the recording stand-in `tests/parity/cmd/parity-stub`
where a model had to answer), `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`
and `DISABLE_AUTOUPDATER=1`. Nothing left the machine; nobody was signed
in; no install or update ran to its download.

In every file the home folder is written `<home>`, the scratch folder
`<scratch>`, the encoded project folder `<project-folder>` or
`<project>`; keys and host names are removed.

| File | What it is |
|---|---|
| `probes1.txt` | `accept-program`, `auth`, `auto-mode`: each command line run in both programs without a terminal; exit code, stdout, stderr. The rule dump of `auto-mode defaults` is kept once, the repeats are cut |
| `probes2.txt` | `doctor`, `gateway`, `import`, `install`, `purge` (nothing to purge), `update`, `setup-token`, `ultrareview`: the same, wrong options and extra operands included |
| `probes3.txt` | `purge` in a home with two projects (a transcript each, a task list, an edit history, two prompts in `history.jsonl`, entries in the global file): path, `--dry-run`, `-y`, `-i`, `--all`, answers on stdin |
| `purge-screens.txt` | `claude purge` and `claude purge -i <path>` in tmux: the project list, Esc, and Delete / Skip / Stop on the per-item list |
| `doctor.txt` | `claude doctor` in a new home and with `installMethod`, `autoUpdates` and `autoUpdatesChannel` set; `sxh doctor` after the change |
| `settings-precedence.txt` | one `-p` run per case: which scope's `model` and `env` win, and what a wrong type, an unknown key, a file that is not JSON and a missing `--settings` file do |
| `config-folder-files.txt` | the files of the config folder with their modes and JSON keys: after `-p` in a new home, after an interactive start, after one prompt, after one `/config` change, after `/exit` |
| `env-probe.txt` | each of 183 `CLAUDE_CODE_*` names that no document named, set to `1` for one `-p` run of three scripted calls, compared with two runs without it |

sxh's side of `probes1.txt` to `probes3.txt` is the branch while the work
went on: `sxh doctor` there predates its new lines (`doctor.txt` has
them), and the purge record line came after `probes3.txt`.

## Runs not kept as files

- The purge record. After `purge -i` with Delete, Skip, Stop, the file
  `state/deleted-transcripts/<64 hex>` (0600) held
  `{"projectPaths":["<home>/proj1"],"sessionIds":["11111111-…"],"projectFolders":["<project-folder>"]}`.
  With the project's transcript folder then moved away, `purge
  --dry-run` still listed "file edit history for session 11111111-…" (3
  items); with the record moved away too it listed 2 items (the global
  file's entry and the prompts). With the record back, `purge -y`
  deleted 3 items and the record was gone afterwards.
- `purge -i` with Skip then "Delete this and all remaining": "Purged 4
  of 5 items", status 0, with the "Saved the session ids …" line. With
  Skip five times: "Purged 0 of 5 items", status 0, no record.
- A first interactive start in a new home (no `hasCompletedOnboarding`)
  stopped at "Unable to connect to Anthropic services / Failed to
  connect to api.anthropic.com: ECONNREFUSED", so the first-run steps
  were not seen. The interactive listings start from a global file
  seeded with `hasCompletedOnboarding`, the key approval and the
  folder's trust.
- The three variables that change requests, seen in the stand-in's
  record: `CLAUDE_CODE_ENABLE_CHAPTERS` (a `MarkChapter` tool),
  `CLAUDE_CODE_RETRY_GROUP_HEADER` (`anthropic-retry-group-id`, a new
  UUID on each of the three requests), `CLAUDE_CODE_TETHER_LIVE`
  (`thread: {type: create}`, then `{type: continue,
  previous_message_id}` with only the new messages).

Findings: `docs/cc-parity/knowledge/09-settings-and-configuration.md`
and `16-env-vars.md`, sections "Second round, subcommands (OWN-122)".
