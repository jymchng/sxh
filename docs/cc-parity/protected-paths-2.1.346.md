# Protected paths and Claude Code's own folders: Claude Code 2.1.346 and sxh

Study of 2026-12-15 for the owner's question "sxh will ask for approvals
when the agent tries to access protected directories e.g. `~/.sxh` etc, is
this Claude Code behaviour too?" and for OWN-066 ("Fundamentally, I want it
to be aligned with Claude Code"). sxh's `~/.sxh` stands for Claude Code's
`~/.claude`, the project `.sxh/` for `.claude/`.

Sources: live runs of Claude Code 2.1.346 (print mode and interactive tmux
sessions, a recording model stub; method and raw results in
[captures/cc-2.1.346/protected-paths/NOTES.md](captures/cc-2.1.346/protected-paths/NOTES.md)),
the 2.1.337 bundle (readable JavaScript; function names below are its
minified names) and the 2.1.346 string table (bytecode, strings only).
sxh: current `dev` (`internal/permissions`).

## 1. Short answer

**Yes, for writes; no, for reads.**

- Claude Code asks before **any write** into `~/.claude` (skills, agents,
  commands, rules, plans, todos, settings, any other file) and into the
  project's `.claude/`, `.git/`, `.vscode/`, `.idea/`, `.husky/` and a
  list of hook, package-manager and shell start-up files, in `default`
  **and** `acceptEdits` mode. `dontAsk` refuses them, `auto` mode hands
  them to its classifier, **`bypassPermissions` writes them without
  asking**. A few internal paths are exempt (auto-memory, the session's
  plan file, scratchpad) and a few are refused in every mode, bypass
  included (jobs, daemon, shell-snapshots, session-env, sign-in tokens).
- **Reads** of `~/.claude` are not protected: they are ordinary reads
  outside the working directories (ask in `default`/`acceptEdits`, refused
  in `dontAsk`, allowed in `bypassPermissions` and, as measured in print
  mode, in `auto`), with exemptions for the session's own files (memory,
  plan file, tool results, scratchpad, task output).
- sxh does the same for most rows. The differences are listed in §4.

## 2. What decides a write in Claude Code (2.1.337 code, 2.1.346 live)

Edit/Write/NotebookEdit go through `d$` (2.1.337):

1. edit **deny rules** (`Permission to edit <p> has been denied.`), then
   the **hard denies** of `cf`/`egt` (every mode, bypass included):
   `~/.claude/jobs`, `daemon/`, `daemon.json`, `shell-snapshots/`,
   `session-env/`, `rm-guard/`, `state/deleted-transcripts`,
   `seed-admin/`, `state/` (an organization's cached settings),
   `state/settings-review.json`, the sign-in tokens
   (`.credentials.json`: "Claude Code keeps its sign-in tokens here;
   tools cannot write them"), the device keys, the model-catalog cache,
   `CLAUDE_CODE_HOST_CREDS_FILE`.
2. session allow rules for edits (not in plan mode), then edit **ask
   rules**.
3. **internal paths allowed for writing** (`egt`, every mode, before the
   safety check): the session's plan file (`ll`), workflow scripts, the
   session scratchpad (`_ne`), a background job's `tmp/`, agent-memory
   `.md` files (`mun`), auto-memory `.md` files (`oFe`), the project's
   `.claude/launch.json` (not when auto mode decides).
4. the **safety check** `tge`, three outcomes:
   - a Claude Code **settings file** (`settings.json`,
     `settings.local.json` of `~/.claude` or of a project `.claude`, the
     managed files): ask with the plain text "Claude requested permissions
     to write to <p>, but you haven't granted it yet." (`claude_config`,
     circuit breaker `claudeSettingsFile`);
   - `.claude/commands`, `.claude/agents`, `.claude/skills` **of the
     project** (`rm`, folders under the start directory and the project
     root): the same plain text (`claude_config`);
   - **sensitive** (`Am`): any path with a component `.git`, `.vscode`,
     `.idea`, `.claude`, `.husky`, `.cargo`, `.devcontainer`, `.yarn`,
     `.mvn`, `.claude-science` (list `Uyi`), or the sequences
     `.config/git`, `.docker/config.json`, `.docker/contexts`,
     `.docker/cli-plugins`, or a base name in `ocs` (`.gitconfig`,
     `.gitmodules`, `.bashrc`, `.bash_profile`, `.zshrc`, `.zprofile`,
     `.profile`, `.zshenv`, `.zlogin`, `.zlogout`, `.bash_login`,
     `.bash_aliases`, `.bash_logout`, `.envrc`, `.ripgreprc`,
     `.mcp.json`, `.claude.json`, `.npmrc`, `.yarnrc`, `.yarnrc.yml`,
     `.pnp.cjs`, `.pnp.loader.mjs`, `.pnp.js`, `.pnp.data.json`,
     `.pnpmfile.cjs`, `bunfig.toml`, `.bunfig.toml`, `.bazelrc`,
     `.bazelversion`, `.bazeliskrc`, `.pre-commit-config.yaml`,
     `lefthook.yml`, `.lefthook.yml`, `lefthook.yaml`, `.lefthook.yaml`,
     `gradle-wrapper.properties`, `maven-wrapper.properties`,
     `.devcontainer.json`, `pyrightconfig.json`), plus lefthook-named
     folders (`.lefthook/` measured): "Claude requested permissions to
     edit <p> which is a sensitive file." The project's
     `.claude/worktrees/` is exempt. **Every component of the absolute
     path counts**: a workspace below a folder named `.claude` makes every
     write in it "sensitive" (seen live: a workspace under
     `~/.claude/jobs/<id>/tmp` asked for a plain `b.txt`).
   All three are `safetyCheck` asks that the auto-mode classifier may
   answer (`classifierApprovable: true`).
5. plan mode: "Cannot write to <p> while in plan mode."
6. `acceptEdits` and inside a working directory: allow.
7. edit allow rules, else ask "Claude requested permissions to write to
   <p>, but you haven't granted it yet."

How modes treat the step-4 ask (live, 2.1.346): `default` and
`acceptEdits` ask; `dontAsk` refuses ("Permission to use Write has been
denied because Claude Code is running in don't ask mode. …");
`bypassPermissions` **writes without asking** (every sensitive and
`.claude` path of the table, settings files included); `auto` sends it to
the classifier (here: "Auto mode is unavailable: its safety check does
not run for this session", since the stub gateway does not pass the
server-side check through; a write that needs no check, such as a plain
file in the workspace, runs).

Shell commands: an output redirection or a file command (`touch`, `cp`,
…) is checked by the same `tge` (`echo x > ~/.claude/foo3.txt`,
`touch .git/hooks/x` → "… which is a sensitive file."). The file-tool
exemptions do **not** apply: `echo x > ~/.claude/projects/<p>/memory/y.md`
asks as sensitive.

### The big `husky|githooks` regex

The 2.1.346 regex starting `(?:^|[\\/])\.(?:git|claude|husky|githooks|…`
(with `claude(?:\.local)?\.md`, `agents\.md`, `\.gitignore`, `\.env*`,
CI files, `review.md`, `security.md` …) is **not a permission check**. It
is `dl`/`XUt` of the `/steward` (and `/ship`) pull-request watch
(2.1.337 offsets 175417647 ff.): "the push would carry a change to a file
that /steward never edits"; the watch also reads `.env*` files it matches
for tokens. Live: `CLAUDE.md`, `AGENTS.md`, `.gitignore`, `.env`,
`.github/workflows/ci.yml`, `Jenkinsfile`, `.circleci/…` are ordinary
files for the edit tools (`acceptEdits` writes them).

### Sandbox mandatory write protections

2.1.337 `lqt`/`oe`/`dqt`: files `.gitconfig`, `.gitmodules`, `.bashrc`,
`.bash_profile`, `.zshrc`, `.zprofile`, `.profile`, `.ripgreprc`,
`.mcp.json`; folders `.git` (hooks and config), `.vscode`, `.idea`,
`.claude/commands`, `.claude/agents`; plus the settings files (the 2.1.346
placeholder text names `.claude/settings.json`). **`.claude/skills` is not
protected by the sandbox** (the 2.1.346 setting text lists the same set:
".git/hooks, .git/config, shell rc files, .mcp.json, .vscode/.idea,
.claude/commands, .claude/agents").

## 3. Reads

File-tool reads (`tM`/`lHe`, live 2.1.346): inside a working directory
always allowed (including `.claude/settings.json` and `.git/*`). Outside:
"Claude requested permissions to read from <p>, but you haven't granted it
yet." in `default` and `acceptEdits`, refused in `dontAsk`, allowed in
`bypassPermissions`, and allowed without a prompt in `auto` in print mode.
This holds for every `~/.claude` file measured: `settings.json`,
`skills/*/SKILL.md`, `agents/*`, `commands/*`, `rules/*`, `CLAUDE.md`,
`plans/<other plan>`, `.credentials.json`, `~/.claude.json`.

Exempt reads (allowed in every mode, `lHe` texts): "Plan files for current
session", "Project directory files" (this project's folder under
`~/.claude/projects/`, own transcripts), "Tool result files", "This
session's own files", "Scratchpad files", "Job tmp/ subtree", "Task output
files", "Project temp directory files", "This project's scratchpad
files", "Agent memory files", "auto memory files", "Task files"
(`~/.claude/tasks`), "Team files" (`~/.claude/teams`), "Bundled skill
reference files". **Only while reads outside the working directories are
blocked** (`blockReadsOutsideWorkingDirectories`): "The user memory file"
(`~/.claude/CLAUDE.md`) and "User skills/plugins/rules/agents/commands
files".

Shell reads outside: `cat ~/.claude/settings.json` → "cat in '<p>' was
blocked. For security, Claude Code may only concatenate files from the
allowed working directories for this session: '<wd>'." (an ask; same for
`ls ~/.claude/skills`, `cat ~/.claude/.credentials.json`); allowed in
bypass, refused in dontAsk, classifier in auto.

## 4. Table: Claude Code 2.1.346 against sxh

Legend: **ask** prompt; **ask-s** prompt with the "sensitive file" text;
**allow**; **deny** refused; **cls** auto-mode classifier; **DENY** refused
in every mode. `~/.claude` rows map to `~/.sxh`, `.claude` to `.sxh`.
Modes: def / acc (acceptEdits) / byp / dA (dontAsk) / auto / plan. Plan
mode was measured separately (§4.4). A row marked **≠** differs.

### 4.1 Writes with the file tools

| Path | Claude Code def/acc/byp/dA/auto | sxh def/acc/byp/dA/auto | |
|---|---|---|---|
| `~/.claude/skills/<s>/x`, `agents/x`, `commands/x`, `rules/x`, `plans/x`, `todos/x`, any other file | ask-s / ask-s / allow / deny / cls | ask / ask / allow / deny / **ask (no classifier)** | ≠ auto, text |
| `~/.claude/settings(.local).json` | ask / ask / allow / deny / cls | ask / ask / allow / deny / ask | ≠ auto |
| `~/.claude/projects/<p>/memory/*.md` | allow (all modes) | allow (not in plan mode) | = (plan see §4.4) |
| session plan file | allow (all modes) | allow in plan mode only; else protected ask | ≠ |
| scratchpad, job `tmp/` | allow | sxh has saved output (`tool-results`) writable; no scratchpad | n/a |
| `jobs/`, `daemon/`, `daemon.json`, `shell-snapshots/`, `session-env/`, `rm-guard/`, `state/` | DENY | daemon state DENY (§5.2) | = in spirit |
| `~/.claude/.credentials.json` (sign-in tokens) | DENY | `<data_dir>/.credentials.json`, `credentials.json` DENY | = |
| `~/.claude.json` | ask-s (`ocs`) | `~/.sxh.json` DENY | ≠ (§5.2) |
| `~/.claude/file-history`, `sessions/`, `history.jsonl` | ask-s | `file-history`, `sessions` DENY | ≠ (§5.2) |
| `.claude/settings(.local).json` | ask / ask / allow / deny / cls | ask / ask / allow / deny / ask | ≠ auto, text |
| `.claude/skills/x`, `agents/x`, `commands/x` | ask / ask / allow / deny / cls | ask / ask / allow / deny / ask | ≠ auto, text |
| `.claude/other.txt` | ask-s | ask | ≠ text |
| `.claude/worktrees/…` | ask / **allow** / allow / deny / allow | sxh worktrees are `.sxh-worktrees/` (not protected) | = |
| `.claude/launch.json` | allow (def/acc/byp/dA), cls in auto | no counterpart file | n/a |
| `.git/*`, `.vscode/*`, `.idea/*`, `.husky/*` | ask-s / ask-s / allow / deny / cls | ask / ask / allow / deny / ask | ≠ auto, text |
| `.cargo/`, `.devcontainer/`, `.yarn/`, `.mvn/`, `.config/git/`, `.docker/config.json`, `.lefthook/` | ask-s / ask-s / allow / deny / cls | ordinary file: ask / **allow** / allow / deny / allow | ≠ missing names |
| `.gitconfig`, `.gitmodules`, shell rc files (`.bashrc` … `.zlogin`), `.envrc`, `.mcp.json`, `.npmrc`, `.ripgreprc` | ask-s … | ask … | ≠ text, auto |
| `.bash_aliases`, `.zlogout`, `.claude.json`, `.yarnrc(.yml)`, `.pnp.*`, `.pnpmfile.cjs`, `(.)bunfig.toml`, `.bazelrc`, `.bazelversion`, `.bazeliskrc`, `.pre-commit-config.yaml`, `lefthook.y(a)ml` (and dotted), `gradle-wrapper.properties`, `maven-wrapper.properties`, `.devcontainer.json`, `pyrightconfig.json` | ask-s / ask-s / allow / deny / cls | ordinary file (acc allows) | ≠ missing names |
| `.ssh/*` | ordinary (ask / allow / allow / deny / allow) | protected (ask in acc) | ≠ sxh-only |
| `CLAUDE.md`, `AGENTS.md`, `.gitignore`, `.gitattributes`, `.env*`, `.github/workflows/*`, `Jenkinsfile`, `.githooks/*`, `.circleci/*`, `node_modules/*` | ordinary (def asks, acc allows) | ordinary | = |
| workspace below a `.claude`-named ancestor | every write ask-s | only components below the working directory count | ≠ |
| outside the working directories | ask / ask / allow / deny / cls | ask / ask / allow / deny / cls | = |

### 4.2 Writes with shell commands

| Command | Claude Code | sxh | |
|---|---|---|---|
| `echo x > ~/.claude/foo` | ask-s / ask-s / allow / deny / cls | protected ask / ask / allow / deny / ask | ≠ auto, text |
| `echo x > .claude/x`, `touch .git/hooks/x` | ask-s … | protected ask … | ≠ auto, text |
| `echo x > .claude/skills/s/y.md` | ask (plain) … | protected ask | ≠ text |
| `echo x > ~/.claude/projects/<p>/memory/y.md` | ask-s (the memory exemption is for file tools only) | protected ask | = |
| `echo x > plain.txt` (workspace) | ask "Output redirection to '<p>' needs approval. The path is inside the working directories …" / allow / allow / deny / allow | same rule | = |

### 4.3 Reads, skill and plugin folders

| Call | Claude Code def/acc/byp/dA/auto | sxh | |
|---|---|---|---|
| Read `.claude/settings.json`, `.git/*` (workspace) | allow | allow | = |
| Read `~/.claude/settings.json`, `skills/*`, `agents/*`, `commands/*`, `rules/*`, `CLAUDE.md`, other plans, plugins files | ask / ask / allow / deny / allow | ask / ask / allow / deny / "outside reads" choice | = (auto §5.5) |
| Read `~/.claude/.credentials.json` | ask / ask / allow / deny / allow (an ordinary outside read) | sxh key files: DENY every mode (AUTH-08) | ≠ sxh-only (§5.1) |
| Read `~/.claude.json` | ordinary outside read | `~/.sxh.json`: ordinary outside read | = |
| Read memory, own plan file, tool results, task output | allow (every mode) | memory: allow (not plan); plan file: plan mode only; tool results and background logs: allow | ≠ plan file, memory in plan |
| Read `~/.claude/tasks`, `teams`, this project's transcript folder, project temp dir | allow | ordinary outside read | ≠ |
| `cat`/`ls` of `~/.claude/...` (shell) | ask ("… may only concatenate files from the allowed working directories …") / ask / allow / deny / cls | ask / ask / allow / deny / classifier | = |
| a skill run that reads a file of another skill's folder | ask (outside read) | ask | = |
| a skill run that reads a file of its own folder | ask / ask / allow / deny / allow: **no skill-base-directory exemption** | ask / ask / allow / deny / outside-reads choice | = |
| `bash ~/.claude/skills/s/run.sh`, `~/.claude/skills/s/run.sh`, `python3 ~/.claude/skills/s/x.py` | ask ("This command requires approval") / ask / allow / deny / cls; the same when the skill itself runs its script (`/bsk`) | ask (path outside the working directories) / ask / allow / deny / classifier | = (text differs) |
| `SK=~/.claude/skills/s && bash $SK/run.sh` | ask ("Tilde in assignment value — bash may expand at assignment time") / ask / **allow** / deny / cls | **asks in every mode, bypass included** (AUTH-08 `runtimeUse` false alarm, being fixed on `worktree-agent-skillprompt`) | ≠ |
| a skill writing into its own folder (`/wsk` → `~/.claude/skills/wsk/out.md`) | ask-s / ask-s / … | protected ask | = |
| Glob / Grep | not offered in this 2.1.346 build ("Glob is not available in this session — find files with `find` via the Bash tool instead") | offered | not compared |

### 4.4 Plan mode

Measured in print mode with `--permission-mode plan` (the session's
underlying mode stays auto in 2.1.346 even with `defaultMode: "default"`):

| Call | Claude Code | sxh | |
|---|---|---|---|
| Write a plain file (workspace or outside) | "Cannot write to <p> while in plan mode." (an ask; refused in print mode) | denied ("plan mode") | = in effect |
| Write a sensitive path (`.git/hooks`, `~/.claude/foo`, `~/.claude/plans/other.md`) | safety check first: classifier (auto underneath) | denied | ≠ (minor) |
| Write auto-memory (`projects/<p>/memory/p.md`) | **allow** | memory exemption is off in plan mode: denied | ≠ |
| Write the session plan file | allow (`ll`) | allow | = |
| Read memory, `~/.claude` files, outside files | allowed (auto underneath) | memory: outside read ask in plan; others ask | ≠ (memory) |

## 5. sxh-only rules and what aligning would mean

### 5.1 AUTH-08: the stored API keys (`secrets.go`)

- **sxh:** the file tools never read or write `~/.sxh/credentials.json`,
  `credentials-meta.json` or `http.token` (denied in every mode); a shell
  command or search that could read them asks in every mode,
  `bypassPermissions` included; the auto classifier does not answer for
  them; the sandbox hides them.
- **Claude Code:** its secrets are the sign-in tokens in
  `~/.claude/.credentials.json` (an API key normally comes from the
  environment or `apiKeyHelper`). **Writes** are refused in every mode
  (`To`, "Claude Code keeps its sign-in tokens here; tools cannot write
  them"). **Reads are not protected**: Read asks as any outside read,
  and is allowed without a prompt in `bypassPermissions` and in `auto`
  (print mode); `cat ~/.claude/.credentials.json` asks as an outside
  shell read, runs in bypass. On macOS the tokens are in the Keychain.
  The sandbox closes credential stores to sandboxed commands (the
  2.1.346 sandbox text names `.claude` among them on Windows).
- **Aligning:** drop the read ban and the always-ask floor; key files
  become ordinary files of `~/.sxh` (write: protected ask … but CC
  refuses writes to its token file, so keep the **write** ban), reads
  become outside reads.
- **Protection lost:** in `bypassPermissions`, and in `auto` once outside
  reads are allowed, the model could read the stored provider API keys
  (and the HTTP token) with no prompt, and send them anywhere a later
  call reaches. sxh's keys are long-lived provider keys, Claude Code's are
  refreshable OAuth tokens. **Owner decision needed.** A middle way
  matching Claude Code's *shape*: keep the sandbox hiding and the write
  ban, make reads ask like any outside read but keep the floor in
  `bypassPermissions` only for the key files.

### 5.2 The daemon-state write ban (`daemonstate.go`)

- **Claude Code** refuses writes, in every mode, to the folders it runs
  or acts on without asking: `jobs/`, `daemon/`, `daemon.json`,
  `shell-snapshots/`, `session-env/`, `rm-guard/`,
  `state/deleted-transcripts`, `seed-admin/`, `state/` (org settings),
  sign-in tokens, device keys, the model-catalog cache. It does **not**
  refuse `file-history/`, `sessions/`, `history.jsonl`, transcripts or
  `~/.claude.json`: those are sensitive asks (allowed in bypass).
- **sxh** refuses: the runtime directory and socket, pid files,
  `daemon.log`, the database, `http.token`, `shell-snapshots`, `shell/`,
  `session-env`, `file-history`, `sessions`, `.credentials.json`,
  `credentials*.json`, `~/.sxh.json`, `procs/`.
- **Aligning:** keep the deny for what Claude Code's equivalents deny
  (socket/run directory and pid ≈ `daemon/`; `procs/` ≈ `jobs/`;
  `shell-snapshots`, `session-env`, tokens). The database and
  `http.token` have no Claude Code counterpart but are the same kind
  (the daemon acts on them without asking): keep. Move `file-history`,
  `sessions` and `~/.sxh.json` from deny to the protected ask.
- **Protection lost:** with approval, or unasked in
  `bypassPermissions`, the model could rewrite the rewind store
  (`file-history`: a later rewind restores what it wrote), the session
  socket registry, and `~/.sxh.json` (trust mirror and account keys:
  it could mark a folder trusted). Claude Code accepts the same for its
  `file-history` and `~/.claude.json`.

### 5.3 "High risk" and the once-only prompt (`differences-from-cc.md`, Permission prompts)

- **sxh:** a protected-path write is graded `RiskHigh`: the prompt shows a
  destructive-action warning, focuses `No`, and offers only `Yes`/`No`
  (plus the `.sxh` folder answer).
- **Claude Code** (live, interactive): no risk label and no reason line;
  "Do you want to create <name>?", focus on `1. Yes`; option 2 is "Yes,
  and allow Claude to edit files in its ~/.claude folder for this
  session" (any `~/.claude` path, settings included: after it,
  `foo3.txt`, `agents/z.md` and `settings.local.json` were written
  unasked; the project's `.claude` still asked), or "… in this project's
  .claude folder for this session" (project `.claude`, also in
  acceptEdits), or for `.git/hooks` and other sensitive paths "Yes, and
  switch to accept edits (auto-approve file edits and common file
  commands) for this session (shift+tab)" — the mode switch does not lift
  the sensitive ask. Outside the working directories the option adds
  "Yes, and always allow access to <dir> for this session".
- **Aligning:** grade protected paths like ordinary edits (no warning,
  focus Yes), offer the accept-edits switch, keep the folder answers.
  **Protection lost:** none in effect (the switch keeps protected paths
  asking); only the visual warning and the extra keypress.

### 5.4 The model-facing text

Claude Code tells the model (and a print-mode caller) "Claude requested
permissions to edit <p> which is a sensitive file." or "Claude requested
permissions to write to <p>, but you haven't granted it yet."; sxh
"writing to <p> is always confirmed (.sxh/ is a protected directory)".

### 5.5 Auto mode

Claude Code lets the classifier answer sensitive writes; sxh keeps the
floor and asks the user. In print mode Claude Code 2.1.346 also read files
outside the working directories in auto mode without a prompt; sxh asks
once ("outside reads" choice, measured earlier on 2.1.337 interactively).
The interactive 2.1.346 behaviour was not re-measured here.

## 6. Recommended changes (plan for OWN-066)

R1. Protected names: add Claude Code's `Uyi`, `Xu` and `ocs` lists
    (`.cargo`, `.devcontainer`, `.yarn`, `.mvn`, `.config/git`,
    `.docker/config.json|contexts|cli-plugins`, lefthook names and
    `.lefthook/`, `.bash_aliases`, `.zlogout`, `.sxh.json` (for
    `.claude.json`), `.yarnrc(.yml)`, `.pnp.*`, `.pnpmfile.cjs`,
    `(.)bunfig.toml`, `.bazelrc`, `.bazelversion`, `.bazeliskrc`,
    `.pre-commit-config.yaml`, `gradle-wrapper.properties`,
    `maven-wrapper.properties`, `.devcontainer.json`,
    `pyrightconfig.json`); remove `.ssh` (not protected in Claude Code).
    Keep `.claude` out (owner decision 2026-12-07, TOOL-74: it is not
    sxh's folder; `.sxh` plays its part).
R2. Auto mode: let the classifier answer protected-path writes (Claude
    Code `classifierApprovable: true`) instead of the floor; keep
    settings files and daemon state as now if the owner prefers.
R3. Model-facing texts: "sxh requested permissions to edit <p> which is a
    sensitive file." for sensitive paths; the plain write text for
    settings files and the project's `.sxh/skills|agents|commands`.
R4. Plan file: allow Write/Edit/Read of the session's plan file in every
    mode (Claude Code `ll` in `egt` and `lHe`); memory files in plan mode
    too (Claude Code writes memory files in plan mode, measured).
R5. Read exemptions: this project's folder under `~/.sxh/projects/<slug>`
    (own transcripts), `tasks/`, `teams/` if sxh keeps such folders, the
    session plan file in every mode; user skills/plugins/rules/agents/
    commands and `~/.sxh/AGENTS.md` only while outside reads are blocked.
    Claude Code has **no** skill-base-directory exemption (a skill reading
    a file of its own folder asks like any outside read), so sxh needs none.
R6. Absolute-path components: count every component of the path (Claude
    Code `Am`), so a workspace inside a `.sxh` folder asks for every
    write. Low value; optional.
R7. Prompt (§5.3): drop "High risk" for protected paths, focus Yes, offer
    the accept-edits switch; keep the two folder answers.
R8. Daemon state (§5.2): keep the denies with Claude Code counterparts;
    move `file-history`, `sessions`, `~/.sxh.json` to the protected ask —
    **owner decision**.
R9. AUTH-08 (§5.1): **owner decision**; at least remove the false alarms
    on skill and plugin folders (in progress on
    `worktree-agent-skillprompt`).
R10. Sandbox: Claude Code protects shell rc files, `.gitconfig`,
    `.ripgreprc`, `.claude/commands`, `.claude/agents` and the settings
    files, and leaves `.claude/skills` writable; sxh mounts the whole
    `.sxh` (and `.claude`) read-only and protects `.husky`, `.envrc`,
    `.gitmodules` but not the rc files, `.gitconfig` or `.ripgreprc`.
    Align the list (keep `.sxh/settings*.json`, `commands`, `agents`;
    open `.sxh/skills`; add rc files, `.gitconfig`, `.ripgreprc`).
