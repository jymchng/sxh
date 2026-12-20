# Claude Code 2.1.351: /resume and a stopped background session; CLAUDE.md after a resume (D347-18), 2026-12-20

Offline probes of Claude Code 2.1.351 and sxh 0.1.108 against the parity
stub. `probe-notes.txt` has the commands (parts 2a, 2b). Home path and
host name scrubbed. `cc` Claude Code, `sx` sxh.

## 2a. A stopped background conversation in /resume

- Claude Code, after `claude --bg "…"` and `claude stop <id>`: `/resume`
  lists it once (`❯ ok.` / `31 seconds ago · bg · HEAD · 174.2KB`), and
  once after it was resumed in the foreground and left. sxh lists it
  once too. Matching on the row's subject.
- Differences of the picker seen in the same screens (not this row's
  subject; open, see the knowledge file):
  - Claude Code's row has a `bg` tag and the size; sxh's has neither.
  - sxh lists sessions that never had a prompt, and `-p` sessions;
    Claude Code lists neither.
  - At 120 columns Claude Code wraps the whole hint over two rows
    (`space to preview · enter to resume · ctrl+a to show all projects ·
    ctrl+b to only show current branch · ctrl+r to` / `rename · esc to
    close`); sxh shows its short hint.
  - All projects (ctrl+a): Claude Code says `ctrl+a to only show current
    repo` and adds ` · <cwd>` to the row; sxh shows a heading `All
    workspaces` and no folder.
  - `agents --json --all` after the stop: Claude Code drops `pid` and
    `status`; sxh keeps `pid` and `status: "idle"`.
  - Resumed: sxh shows a `› from sxh/parity@<host>/<pid>` row over the
    prompt and comes back in manual mode; Claude Code shows no such row
    and comes back in auto mode.
  - Claude Code names the session with a haiku request and runs its
    state classifier on haiku; sxh makes no naming request and runs the
    classifier on the main model (`2a-bg-requests-summary.txt`).
- The `--bg` supervisor (`claude daemon run --origin transient`) leaves
  by itself 5 s after its last session stops. A stopped job's
  `state.json`: `state: "stopped"`, `template: "bg"`, `resumeSessionId`
  (`2a-cc-job-state.json`).

## 2b. CLAUDE.md after a resume

Claude Code, the same for `--continue`, `--resume <id>` and `/resume`
(`2b-cc-p-requests.json`, `2b-cc-tui-requests.json`,
`2b-cc-transcript-instructions-attachments.txt`):

- `messages[0]` keeps the instructions block as first sent, for good.
- When a file differs at the resume, a block goes before the first new
  prompt, in the same user message: a system-reminder with `Instruction
  files were re-read when this session started; these differ from their
  earlier copies — each replaces its earlier copy, and the instructions
  preamble above still applies:`, an empty line, `Contents of <path>
  (project instructions, checked into the codebase):`, an empty line and
  the file.
- Each later resume with another change adds such a block; earlier ones
  stay. An unchanged file adds nothing.
- A removed file: a system-reminder with `Instruction files were re-read
  when this session started.`, an empty line, `Instructions no longer
  present: <path>`.
- Transcript rows: attachment `{type: "instructions", files: [{path,
  type: "Project", content}], changed: true, reason: "session_start"}`;
  a removal `{files: [], removed: [<path>], changed: true, reason:
  "session_start"}`; the first one has neither `changed` nor `reason`.
- The strings are in the bundles 2.1.347 to 2.1.351, not in 2.1.346.
- Claude Code's instructions block ends with the closing tag and no new
  line; sxh's has a new line after it.

sxh (`2b-sx-p-requests.json`): the model gets the new file (the bug the
changelog names is absent), but sxh builds `messages[0]` from the disk
for every request, so the block changes in place (and is gone when the
file is removed); there is no re-read block. Open: recorded in
`knowledge/02-system-prompt-and-context.md` and the diff document.

Not observed: the faults before the fix; whether Claude Code re-reads a
CLAUDE.md changed in the middle of a session.
