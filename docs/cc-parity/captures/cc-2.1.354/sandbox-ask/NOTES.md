# `sandbox.filesystem.ask`, blocked sites and clicks (Claude Code 2.1.354)

OWN-106, 2026-12-22: D354-19, D354-116, D354-140. Linux, bubblewrap.

Made offline: `env -i`, a new `HOME`, a dummy API key, `ANTHROPIC_BASE_URL`
on a local stub that answers a prompt `tN.` with a scripted `Bash` call, no
login. The terminal runs were in tmux at 120 columns, the others with `-p`
or as an SDK (`stream-json`) client. The probes' folder is written
`/home/sxh-user1/probe/<run>` here (shorter than the real path, so rows of
the screens would wrap elsewhere); names are placeholders.

`<run>.txt`: the settings, then each command (`$ …`) with the result the
model got and the notices. A run that saved a rule shows the settings after
it.

| File | What |
|---|---|
| `p1`, `p2`, `p3`, `p5` | `-p`: which commands get the note; globs, files, missing paths, links; allowRead, denyRead, Edit and Read rules; what a rule opens |
| `p6`, `p7`, `a1` | `.git` moved (a permission check refuses that first); the workspace inside an asked path |
| `p8`, `pwa`, `pwb`, `pwc` | object entries: `access`, `reason`, two entries for one path, entries that cannot be read |
| `q1`, `q9`, `prompt.ansi`, `float-answer.ansi` | terminal: the question, always / this session / deny, paths and sites in one command, parallel calls, a message in between |
| `q6`, `project-entry-prompt.ansi` | terminal: a project's entry |
| `q7`, `s2` | bypassPermissions: in the terminal and with `-p` |
| `q8`, `s1` | denyInsteadOfPrompting; `-p` |
| `q10` | `yesLasts`, `reason`, `access` in the terminal |
| `q4denied`, `q4dontask`, `q4strict`, `b1`, `background-site-prompt.ansi` | the notice that a background command ended: refused sites counted, asked ones not; the note of a closed path |

## Facts

- The path is closed for reading (empty) and writing. The note goes below
  the output: after a blank row when the command failed, on the next row
  when it did not, above `<sandbox_violations>`.
- With somebody to ask: `The sandbox keeps <path> closed until it's allowed.
  The user is asked once your turn ends, and you're told if they allow it.
  …`; with nobody (`-p`, SDK also with a permission prompt tool, dontAsk,
  denyInsteadOfPrompting): `…, and no one allowed it. Tell the user, and
  don't look for another way`. bypassPermissions asks in the terminal.
- The note comes when an error in the output names the path (the first
  one), or else when the command's words do, also at exit 0: `ls`, a
  redirection, `cat … || true`, `X=~/priv; cat $X/f`, `cd ~/priv && cat f`,
  relative paths. Not for an argument of `echo`, a parent folder, a longer
  name (`~/privacy`), another link to it, or `/proc/self/root/…`; the path
  is closed all the same.
- The question: `╭ Allow <path> in the sandbox? Sandboxed commands could then
  read it and change it`, wrapped under `│`, then the keys. No `Blocked` row.
  A path comes before the sites of the same command, the newest call first.
- `✔ Always allowed in all projects`: the rule
  `SandboxNetworkAccess(file:<path>)` in the *user* settings. A project's
  entry has no "always" choice, and outside the workspace the question says
  `could then read it` only.
- Deny and a message close the question; the model is not told, and a rerun
  asks again. After a yes: `The sandbox no longer keeps "<path>" closed. You
  may retry what it blocked. Part of a command may have run already.`
- An entry that cannot be read keeps its path closed with no question; `-p`
  says so on stderr: `<file> (sandbox.filesystem.ask): An entry here can't be
  read, so its path stays closed with no prompt. If the entry names no path,
  this file's allow, allowRead and allowWrite lists open nothing.`
- denyRead at or above the path wins, with no note. The user's allowRead at
  or in the path opens it for reading; a project's does not. allowWrite and
  Edit or Read allow rules do not open it.
- A folder above a closed path cannot be renamed (`Device or resource
  busy`).
- `; the sandbox blocked N site(s)` ends the `<summary>` of a background
  command's notice (completed and failed), for the model, on the screen and
  in `stream-json`. Sites refused for good count, each once; sites the user
  is asked about do not. No "Sandbox blocked" line appeared above the input
  in any run.
- Fullscreen (`"tui": "fullscreen"`): a click on any cell of `ctrl+x y
  always`, `ctrl+x o this session` or `ctrl+x d deny` answers as the key.
  The separators, the frame and the link do nothing; nothing changes under
  the pointer.

Not measured: auto mode (needs a login), Monitor commands, "always" for a
managed or `--settings` entry, what an entry that names no path does beyond
the words above, a link replaced by a command.
