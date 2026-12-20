# follow351 captures (Claude Code 2.1.351, 2026-12-20)

Offline probes: scratch `HOME` and `CLAUDE_CONFIG_DIR`, a dummy
`ANTHROPIC_API_KEY`, the parity stub (`tests/parity/cmd/parity-stub`) as
`ANTHROPIC_BASE_URL`, `HTTPS_PROXY` on a dead local port, tmux on a
private socket (`tmux -S`). Scratch paths are replaced by `/scratch/…`
of the same meaning; nothing else was changed.

## 3: the instructions block (D347-18)

- `3-cc-attribution-off-first-request.txt`: Claude Code 2.1.351, `-p`
  with `{"includeCoAuthoredBy": false}` in the user settings and a
  project `CLAUDE.md`. First request as the stub logged it. The
  instructions block is then the last block of the user context and ends
  `</system-reminder>\n`: the block that closes the user context keeps
  its newline. (With the attribution text after it, the instructions
  block ends `</system-reminder>` and the newline follows the last
  block; `resume-instructions/NOTES.md`.)
- `3-sx-after-resume-requests.txt`: sxh after the change, the same flow
  as `resume-instructions` (`-p "first prompt"`, edit `CLAUDE.md`,
  `--continue -p "second prompt"`, `--continue` again without an edit,
  remove the file, `--continue`). The first block stays as first sent;
  the edit arrives once, as `Instruction files were re-read when this
  session started; these differ from their earlier copies — …` in the
  user message of the first new prompt; an unchanged resume adds nothing;
  a removed file arrives as `Instructions no longer present: <path>`.

## 4: the /resume picker

Both programs, the same steps in a scratch folder `w` outside git: an
interactive session with the prompt `hello one` (left with `/exit`);
`--bg "background prompt one"`, then `stop <id>`; `-p "print prompt"`;
an interactive session left with `/exit` and no prompt; then a new
interactive session and `/resume`. 120x24 unless named.

- `4-cc-picker-120.ansi`: two rows only, the background session
  (`ok.`, the name Claude Code generated from the stub's answer) with
  `14 seconds ago · bg · HEAD · 173.2KB`, and the interactive session
  titled by its first prompt (`hello one`, `25 seconds ago · HEAD ·
  155.4KB`). The print run's session and the session without a prompt
  are not listed. A blank row separates two sessions. The hint is the
  whole hint, wrapped: `… · ctrl+r to` / `rename · esc to close`.
- `4-cc-picker-120-all.ansi`: after ctrl+a. No heading row (the folder
  name `w` is gone), every row ends ` · <cwd>`, the hint says
  `ctrl+a to only show current repo` and wraps `… · ctrl+r` /
  `to rename · esc to close` (so the wrap width is the width less four
  or five columns: 118 columns of text did not fit on the first row).
- `4-cc-picker-80.ansi`: 80x24. The same whole hint on two rows
  (`… · ctrl+b to` / `only show current branch · ctrl+r to rename · esc
  to close`): 76 columns fit, so the wrap width is the width less four.
- `4-cc-after-resume-bg.ansi`: Enter on the background session. It
  comes back in auto mode (`⏵⏵ auto mode on (shift+tab to cycle)`), its
  prompt as a usual `❯` row, its name in the composer rule.
- `4-sx-picker-120-before.ansi`: sxh before the change: four rows (the
  print run and the empty session listed, titles `w-1220-2011`), no
  `bg`, no size, no blank row between sessions.
- `4-sx-picker-120.ansi`, `4-sx-picker-120-all.ansi`,
  `4-sx-picker-80.ansi`, `4-sx-after-resume-bg.ansi`: sxh after the
  change. Left different: `ctrl+e to archive` in the hint (sxh's
  archive), the name of the background session (sxh names it by its
  task, Claude Code by a generated title), and the
  `Resumed … · the previous session stays in sxh-daemon` notice.
  Not measured: whether Claude Code shortens a folder under the home
  directory in the all-projects row (the scratch folder was outside it);
  sxh shows `~/…`.

## Item 6: what acceptEdits accepts, and auto mode runs by the mode

- `6-cc-accept-edits-and-auto-table.txt`: Claude Code 2.1.351 only,
  offline (scratch HOME and CLAUDE_CONFIG_DIR, dummy key, the parity
  stub as ANTHROPIC_BASE_URL, HTTPS_PROXY on a dead port). One print run
  per command and mode; the stub's rule answers the prompt with one Bash
  call. No sandbox was needed: auto mode's fast path is what acceptEdits
  accepts, and the stub saw no classifier request for those commands.
  sxh before: acceptEdits asked for, and auto mode sent to its
  classifier ("Auto mode could not evaluate this action…" offline), every
  output redirection and every `sed -i`; touch, mkdir, cp, rm and rmdir
  were already accepted.
- Left as it was: in acceptEdits mode Claude Code's
  `permission_decision.reason_type` of such a command is
  `subcommandResults`; sxh writes `mode` (stream-json meta is close351's
  area; reported).

## Added items: read-only Bash calls side by side; a Read a rule names

- `7-read-rule-and-two-bash.txt`: both programs on the same stub script,
  the rows as printed by a small filter over the stream (id, decision,
  result start).
