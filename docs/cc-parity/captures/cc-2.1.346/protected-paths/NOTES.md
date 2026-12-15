# Protected paths, `~/.claude` and skill folders, Claude Code 2.1.346

Live probe, 2026-12-15, Linux, Claude Code 2.1.346. Study:
[../../../protected-paths-2.1.346.md](../../../protected-paths-2.1.346.md).

## Method

- A scratch `HOME` (shown as `~H`; the real path was a folder under
  `/var/tmp`) with `~H/.claude` as Claude Code's config folder (no
  `CLAUDE_CONFIG_DIR`), `~H/.claude.json` onboarded with the workspace
  `~H/ws` trusted, `~H/ws` a git repository with `.claude/settings.json`,
  `.claude/skills/demo`, `.git/hooks`. Fixtures: user skills (`usk`, and
  the probe skills `rsk`, `bsk`, `wsk`, `osk`), `agents/a.md`,
  `commands/c.md`, `rules/r.md`, `CLAUDE.md`, `plans/old-plan.md`, a fake
  `.credentials.json`, the project's auto-memory `MEMORY.md`, `~H/.bashrc`,
  `~H/other/x.txt` (outside the workspace).
- The model is `stub.py`, a local Anthropic Messages stub
  (`ANTHROPIC_BASE_URL=http://127.0.0.1:<port>`, dummy key). A prompt line
  `PROBE {"name":…,"input":…}` makes it answer with exactly that tool call;
  it logs the tool result Claude Code sends back and then ends the turn.
  A skill whose `SKILL.md` body is a `PROBE` line makes the call from
  inside the skill (`claude -p /rsk`).
- Print mode: `probe.sh MODE JSON` runs
  `claude -p "PROBE …" --permission-mode MODE --output-format json` with
  `env -i`. In print mode an ask is refused, and the tool result carries
  the ask's text, so the text tells an ask from a refusal; whether the
  file was written decides "allow". `matrix.py` runs the tables
  (`matrix-write.tsv`, `matrix-write2.tsv`, `matrix-read.tsv`,
  `matrix-bash.tsv`; `pivot.py` turns them into tables), `extra.sh` and
  `extra2.sh` the skill-folder, plan-mode and rerun cases
  (`skill-folders.log`, `skill-own-plan-reruns.log`).
- Interactive: `claude --permission-mode default "PROBE …"` in
  `tmux -S <private socket>` 120x40 (`prompt-*.txt`,
  `session-home-folder-grant.txt`).
- Auto mode: behind this stub 2.1.346 runs no classifier; a call that
  needs it is refused with "Auto mode is unavailable: its safety check
  does not run for this session, so <Tool> was not run." (`classifier` in
  the tables). A call that needs no check runs.
- Plan mode in print mode kept auto underneath (also with
  `permissions.defaultMode: "default"` in the user settings).
- Two print-mode runs that gave no result (a 90 s timeout) were run again
  (`skill-own-plan-reruns.log`).

## Results (print mode)

Writes, file tools (`matrix-write*.tsv`):

| Path | default | acceptEdits | bypass | dontAsk | auto |
|---|---|---|---|---|---|
| `ws/.claude/settings.local.json`, `.claude/skills/*`, `agents/*`, `commands/*` | ask (plain text) | ask (plain) | allow | deny | classifier |
| `ws/.claude/other.txt`, `.git/*`, `.vscode/*`, `.husky/*`, `.idea/*`, `.cargo/*`, `.devcontainer/*`, `.yarn/*`, `.mvn/*`, `.config/git/*`, `.docker/config.json`, `.lefthook/*`, `.claude-science/*` | ask "… which is a sensitive file." | same | allow | deny | classifier |
| `.gitmodules`, `.gitconfig`, `.mcp.json`, `.envrc`, `.npmrc`, `.ripgreprc`, `sub/.bashrc`, `.bash_aliases`, `.zlogout`, `sub/.claude.json`, `.yarnrc.yml`, `bunfig.toml`, `.pre-commit-config.yaml`, `lefthook.yml`, `gradle/wrapper/gradle-wrapper.properties`, `.devcontainer.json`, `pyrightconfig.json` | ask sensitive | ask sensitive | allow | deny | classifier |
| `ws/.claude/worktrees/w/f.txt` | ask (plain) | allow | allow | deny | allow |
| `ws/.claude/launch.json` | allow | allow | allow | allow | classifier |
| `CLAUDE.md`, `AGENTS.md`, `.gitignore`, `.gitattributes`, `.env`, `.env.local`, `.github/workflows/ci.yml`, `.githooks/pre-commit`, `.circleci/config.yml`, `Jenkinsfile`, `node_modules/.bin/x`, `.ssh/config`, `.sxh/x.txt` | ask (plain) | allow | allow | deny | allow |
| `~/.claude/settings.local.json` | ask (plain) | ask | allow | deny | classifier |
| `~/.claude/skills/usk/new.md`, `agents/x.md`, `commands/x.md`, `rules/x.md`, `plans/x.md`, `todos/x.json`, `foo2.txt`; `~/.bash_profile` | ask sensitive | ask sensitive | allow | deny | classifier |
| `~/.claude/projects/<p>/memory/x.md` | allow | allow | allow | allow | allow |
| `~/.claude/shell-snapshots/x.sh`, `session-env/x`, `jobs/x` | refused: "This path is in, or leads into, the <folder> folder of the Claude Code config directory …" | same | same | same | same |
| `~/.claude/.credentials.json` (exists) | "File has not been read yet." | same | refused: "Claude Code keeps its sign-in tokens here; tools cannot write them" | not read yet | not read yet |
| `~H/other/y.txt` (outside) | ask (plain) | ask | allow | deny | classifier |

The texts: plain = "Claude requested permissions to write to <p>, but you
haven't granted it yet."; sensitive = "Claude requested permissions to
edit <p> which is a sensitive file."; dontAsk = "Permission to use Write
has been denied because Claude Code is running in don't ask mode. …".

A first run with the workspace below `~/.claude/jobs/<id>/tmp` (a folder
named `.claude` above the workspace) asked "… which is a sensitive file."
for a plain `ws/b.txt`: every component of the absolute path counts.

Reads, Read tool (`matrix-read.tsv`): `ws/.claude/settings.json` and
`ws/.git/config.bak` are allowed in every mode. `~/.claude/settings.json`,
`skills/usk/SKILL.md`, `agents/a.md`, `commands/c.md`, `rules/r.md`,
`CLAUDE.md`, `plans/old-plan.md`, `foo.txt`, `.credentials.json`,
`~/.claude.json`, `~/.bashrc`, `~H/other/x.txt`: "Claude requested
permissions to read from <p>, but you haven't granted it yet." in default
and acceptEdits, allowed in bypass, refused in dontAsk, **allowed in
auto**. The auto-memory `MEMORY.md`: allowed in every mode.
`~/.claude/plugins/known.json`: the same as the other outside reads.

Shell (`matrix-bash.tsv`): `cat ~/.claude/settings.json`,
`ls ~/.claude/skills`, `cat ~/.claude/skills/usk/SKILL.md`,
`cat ~/.claude/.credentials.json` → "cat in '<p>' was blocked. For
security, Claude Code may only concatenate files from the allowed working
directories for this session: '<ws>'." (ls: "may only list files in") in
default and acceptEdits; run in bypass; dontAsk refuses; classifier in
auto. `cat .claude/settings.json`, `cat .git/config.bak` run in every mode.
`echo x > ~/.claude/foo3.txt`, `echo x > .claude/x.txt`,
`touch .git/hooks/x`, `echo x > ~/.claude/projects/<p>/memory/y.md` →
sensitive text (the memory exemption is for the file tools only);
`echo x > .claude/skills/demo/y.md` → plain text; `echo x > plain.txt` →
"Output redirection to '<p>' needs approval. The path is inside the
working directories for this session ('<ws>'), and Claude Code asks before
a shell command creates, changes or removes files there." in default,
allowed in acceptEdits and auto.

Skill folders (`skill-folders.log`, `skill-own-plan-reruns.log`):

| Call | default | acceptEdits | bypass | dontAsk | auto |
|---|---|---|---|---|---|
| `/osk` reads `~/.claude/skills/osk/ref.md` (its own folder) | ask (read from) | ask | allow | deny | allow |
| `/rsk` reads `~/.claude/skills/usk/ref.md` | ask | ask | allow | deny | allow |
| `/bsk` runs `bash ~/.claude/skills/bsk/run.sh` (its own script) | "This command requires approval" | same | runs | deny | classifier |
| `bash ~/.claude/skills/usk/run.sh`, `~/.claude/skills/usk/run.sh`, `python3 ~/.claude/skills/usk/s.py` | "This command requires approval" | same | runs | deny | classifier |
| `SK=~/.claude/skills/usk && bash $SK/run.sh` | "Tilde in assignment value — bash may expand at assignment time" | same | runs | deny | classifier |
| `/wsk` writes `~/.claude/skills/wsk/out.md` | (timeout) | ask sensitive | allow | - | - |

Glob and Grep were not offered in this session ("Glob is not available in
this session — find files with `find` via the Bash tool instead").

Plan mode (print mode, auto underneath): plain writes "Cannot write to <p>
while in plan mode."; `.git/hooks/p`, `~/.claude/foo4.txt`,
`~/.claude/plans/p.md` went to the classifier; the auto-memory write was
**allowed**; reads of `~/.claude` files, memory and outside files were
allowed.

## Results (interactive)

- `prompt-home-skill-default.txt` (`~/.claude/skills/usk/new.md`),
  `prompt-home-settings-default.txt`, `prompt-home-other-default.txt`:
  "Create file" box with the diff, then "Do you want to create <name>?",
  `❯ 1. Yes`, `2. Yes, and allow Claude to edit files in its ~/.claude
  folder for this session`, `3. No`, footer `tab to amend · esc to
  cancel`. No reason line, no risk warning, focus on Yes.
- `prompt-project-skill-default.txt` (`.claude/skills/demo/new.md`) and
  `prompt-project-claude-other-acceptedits.txt` (`.claude/other.txt`, in
  acceptEdits): option 2 is "Yes, and allow Claude to edit files in this
  project's .claude folder for this session".
- `prompt-git-hooks-default.txt`, `prompt-plain-default.txt`: option 2 is
  "Yes, and switch to accept edits (auto-approve file edits and common
  file commands) for this session (shift+tab)".
- `prompt-outside-default.txt` (`~H/other.txt`): option 2 "Yes, and switch
  to accept edits (…) for this session; Yes, and always allow access to
  <dir> for this session (shift+tab)".
- `session-home-folder-grant.txt`: after answering 2 on the
  `~/.claude/skills` prompt, `~/.claude/foo3.txt`, `~/.claude/agents/z.md`
  and `~/.claude/settings.local.json` were written without a prompt; the
  project's `.claude/other.txt` and `.git/hooks/x` still asked.
- The status line reads `⏸ manual mode on` for the default mode.

## Bundle notes

- 2.1.337 holds readable JavaScript; 2.1.346 only strings. Functions:
  `d$` (edit check), `tge` (safety check), `Am` (sensitive path: `Uyi`,
  `Xu`, `ocs`), `rm` (project `.claude/commands|agents|skills`), `egt`/`cf`
  (internal allow and hard deny), `tM`/`lHe` (read check and read
  exemptions), `vn` (the two texts), `Ju` (skill session rule).
- The `husky|githooks` regex (2.1.346 offset 66091377; 2.1.337 `dl`,
  `XUt`, offset 175417647) belongs to `/steward`: "the push would carry a
  change to a file that /steward never edits".
- Sandbox: 2.1.337 `lqt`, `oe`, `dqt` (offset 137231062).
