# Claude Code 2.1.341 → 2.1.346: what changed, triaged for sxh

The parity target moved to 2.1.346 on 2026-12-12 (owner decision,
REQUIREMENTS.md OWN-015). This page triages every item of the official
changelog between the two versions
([changelog/2.1.345-2.1.346.md](changelog/2.1.345-2.1.346.md), verbatim;
2.1.342 to 2.1.344 were not released). It follows the method in
[KNOWLEDGE.md](KNOWLEDGE.md#start-with-the-official-changelog-owner-2026-12-12):
the changelog first, then the bundle (`.cc-bundles/bundle-2.1.346.js`),
then live checks.

**Status of this page (2026-12-12):** triage from the changelog only. No
item has been confirmed in the bundle or live yet, and sxh's state has
not been checked. Every "applies" row is **to check**. The bundle string
diff (for what the changelog leaves out) is still to be done.

**Not applicable as a group** (sxh has no counterpart):
- VS Code (`[VSCode]`), Claude Code on the web, Remote Control, Claude
  Tag, Claude Desktop and the self-hosted runner;
- Bedrock, Vertex, Foundry and GovCloud, Workforce Identity and Entra
  sign-in;
- the Windows and PowerShell items;
- the macOS keychain;
- npm installs;
- OpenTelemetry export (sxh only strips `OTEL_*` from hook
  environments);
- subscriber fast-mode credits;
- the safeguards model switch for flagged messages (Fable/Opus
  server-side policy);
- startup speed.

These rows are left out below.

Columns: ID, the item (shortened), the sxh area (requirement prefix),
and the triage: **applies**, **part** (applies in part), or **n.a.**
with the reason.

## 2.1.345

| ID | Item | Area | Triage |
|---|---|---|---|
| D345-01 | `/workflows`: `p` resumes a failed or stopped workflow; agents that finished do not run again | WF | applies |
| D345-02 | Shift-click selects text in fullscreen (click start, Shift-click end) | TERM | applies |
| D345-03 | Managed `permissions.webFetchAllowRulesSkipAsk` | CONF, PERM | applies (settings key and its effect) |
| D345-04 | Managed `sandbox.allowManagedExcludedCommandsOnly` | CONF, sandbox | applies |
| D345-05 | Tool, permission and Stop hooks receive `model` and `context_window.context_window_size` | EXT (hooks) | applies |
| D345-06 | Rewind no longer overwrites your own changes to a file after Claude's edit to it was refused | SESS (rewind) | applies |
| D345-07 | Pictures and documents are no longer dropped silently when the API refuses one | SESS | applies |
| D345-08 | Background hooks that fail are shown; Claude gets the message of an `async` hook that exits 2 | EXT (hooks) | applies |
| D345-09 | `$CLAUDE_PROJECT_DIR` of project hooks is right after `/cd`; a CLAUDE.md that a `SessionStart` hook creates is read | EXT, MEM | applies |
| D345-10 | Rules in `~/.claude/rules` are read when the folder has an unreadable link | MEM | applies (`~/.sxh/rules`) |
| D345-11 | Worktree sessions and subagents no longer refuse ordinary Bash (loops, `source`) | PERM, AGENT | applies |
| D345-12 | Bash of parallel subagents no longer waits on a slow `git status` | AGENT | applies |
| D345-13 | Subagents of a scheduled task no longer get the whole task | BG, AGENT | applies |
| D345-14 | Subagents' worktrees: not left locked after their background work ends, not deleted when a message arrives as they finish | AGENT | applies |
| D345-15 | No waiting for finished background agents after rewind, retry or edit | AGENT, SESS | applies |
| D345-16 | Stop and Esc end a command that "Send now" moved to the background | COMP-41 | applies |
| D345-17 | `/stop` in `claude agents` says to open the session and run `/stop` there, instead of starting a session | HUB | applies |
| D345-18 | Long background sessions no longer stall on the first turn after a restart | BG | applies |
| D345-19 | `/code-review` no longer asks at every read when the branch or commit is not checked out | CMD | applies |
| D345-20 | No "Unknown skill" for a skill just saved with Write or Edit in an existing skills folder | EXT (skills) | applies |
| D345-21 | Auto mode no longer blocks ordinary work as a way around tools Claude Code turned off | PERM (auto) | applies |
| D345-22 | Turning auto-memory off stops saving in an open conversation | MEM | applies |
| D345-23 | `claude purge` with a symlinked projects folder: exit 1 and list what to delete | CMD (purge) | applies |
| D345-24 | Small or narrow windows: the selected option of questions and `/model`, "don't ask again" for MCP tools, and long `/config` names stay visible | TERM-11 | applies (check against v0.1.85's small-terminal work) |
| D345-25 | Copied text no longer repeated or out of order when scrolling while selecting in fullscreen | TERM | applies |
| D345-26 | `CLAUDE_CODE_SUBPROCESS_ENV_SCRUB` on Linux no longer stops Bash loading `~/.profile` | ENV | applies |
| D345-27 | `/voice on` accepted | CMD | n.a. if sxh has no voice (to check) |
| D345-28 | An `opusplan` row from `modelPicker` shows in `/model` | CMD-06 | part (sxh's own model catalogue, owner decision) |
| D345-29 | Screen reader: MCP questions, forms, tabs and `/diff` say what is selected; Ctrl+C clears a prompt's text field; Up and Down move through `/` and `@` suggestions; Enter runs a command only if you arrowed to it or typed its full name | A11Y, COMP-15 | applies |
| D345-30 | Automatic session titles name the goal of the work | PROMPT | applies (title prompt text) |
| D345-31 | Plan mode: Claude decides whether to use Explore and Plan agents, and suggests plan mode only when the approach is unclear | PROMPT, PLAN | applies (prompt and tool text) |
| D345-32 | After Claude asks a question, other actions planned in the same reply do not run; Claude decides again with the answer | TOOL (AskUserQuestion) | applies |
| D345-33 | Auto memory: Claude can again act on a go-ahead you asked it to remember | MEM | applies (prompt text) |
| D345-34 | `/release-notes` is now `/changelog` (what's new since your last update, searchable); the old name still works | CMD | applies (sxh has `/release-notes`) |
| D345-35 | `claude login` and `claude logout` point to `claude auth login`/`logout` instead of starting a session | CLI | applies (sxh prints this only when the output is not a terminal) |
| D345-36 | Auto mode ignores approvals from hooks of skills, commands and agents | PERM (auto), EXT | applies |
| D345-37 | Auto mode checks sandboxed Bash like any other: `sandbox.autoAllowBashIfSandboxed` no longer approves; an ask rule on all of `Bash` asks | PERM, sandbox | applies |
| D345-38 | Managed `sandbox` settings with an invalid value are no longer ignored: they can restrict commands or stop startup; `claude doctor` lists them | CONF, sandbox | applies |
| D345-39 | macOS managed profiles: `cleanupPeriodDays` under `Settings` ignored again | CONF | n.a. (macOS profiles) |
| D345-40 | The sandbox looks for `@anthropic-ai/sandbox-runtime` on PATH | sandbox | part (sxh's own sandbox) |

## 2.1.346

Re-measured 2026-12-13 (D346 sub-agent): every row checked in `bundle-2.1.346.js` against `bundle-2.1.341.js` ("341=0": the string is new), with live probes of the 2.1.346/2.1.345/2.1.340 binaries where the bundle could not settle it, and against sxh on `dev` ee53e32e (v0.1.87). The sxh column says **done**, **part**, **missing**, **differs**, **deviation**, **n.a.** or **unknown** (not settled; what would settle it is named). The Claude Code facts, with their sxh status, are staged for the knowledge base in [knowledge/_staging-d346.md](knowledge/_staging-d346.md).

| ID | Item | Area | Triage | Claude Code evidence | sxh (dev ee53e32e) |
|---|---|---|---|---|---|
| D346-01 | `sandbox.allowNewRepositories` (macOS): sandboxed commands may clone or create git repositories in the project | sandbox, CONF | part (settings key; macOS sandbox) | `allowNewRepositories` in the sandbox setting names (341=0) | **missing**: a settings file with `sandbox.allowNewRepositories` is refused (unknown key: internal/config/rekey.go decodeInto via config/sandboxsettings.go applySandboxSettings); not in internal/settings/schema_table.go. New repositories can already be made (only an existing root `.git/hooks`/`.git/config` is protected: internal/application/sandbox.go protectedInRoot), so accepting the key as stored is enough |
| D346-02 | `claude plugin uninstall` and `/plugin` warn when saved options or secrets may remain | EXT (plugins) | applies | `Its saved options and secrets may not have been deleted.`, `Its data folder could not be deleted (` (already in 341) | **n.a.** for options and secrets (sxh saves no plugin userConfig: internal/plugins/plugincli/manage.go configure, install `--config` refused); **missing** for the data folder: internal/plugins/market/ops.go Uninstall ignores the os.RemoveAll error |
| D346-03 | `cc_entrypoint` in `metadata.user_id` through an LLM gateway; `CLAUDE_CODE_ATTRIBUTION_HEADER=0` leaves it out | wire, PROMPT | to check (what sxh sends in `metadata`) | `cc_entrypoint` (also 341); changelog | **deviation** to api.anthropic.com (owner decision 2026-12-10, differences-from-cc.md "no Claude Code identity": no `metadata.user_id`); through a gateway sxh sends no `metadata` of its own either (internal/providers/anthropic/betas.go; providers/extrabody.go WithExtraMetadata: only `CLAUDE_CODE_EXTRA_METADATA`): the gateway case needs an owner decision |
| D346-04 | After Esc on `/compact`, a `!` command, or `/rewind` to a command, the next message is no longer ignored | COMPACT, COMP | applies | changelog only | **unknown**: no test; needs a tests/tui scenario (Esc during /compact, during a `!` command, after /rewind to a command, then a prompt that must be answered) |
| D346-05 | "Summarize from here" in `/rewind` keeps the conversation when the message is before an earlier summary | SESS (rewind) | applies | `Summarize from here` (also 341); changelog | **unknown**: internal/history/compact.go compactionRange takes the anchor's first seq (storage/sqlite/history.go TurnBoundsTx also counts items an earlier compaction hides) over Range(View(visible)); needs a test in internal/history with an anchor before an earlier compaction |
| D346-06 | No "Prompt is too long" after a large CLAUDE.md changes; summaries not cut at the output limit | COMPACT | applies | `Prompt is too long · compacted, but ` (341=0); `Output token limit hit again, so this summary is too long to finish` (also 341) | **part**: done: summary cut recovery (internal/history/summarize.go completeSummary, SummaryRestate); missing: the still-too-long-after-compaction path and its `· compacted, but …` error (internal/history/strategy.go blockedIf); text needs a live probe |
| D346-07 | Deleting a background session in `claude agents` no longer deletes a worktree another session uses | HUB | applies | changelog only | **missing**: hub delete (internal/tui/app/hub_worktree.go sessionWorktrees/removeWorktrees, cmd_hub.go) and `sxh rm` (internal/cli/bg.go rmCmd/removeWorktree) never check whether another session uses the worktree; discard runs `git worktree remove --force` |
| D346-08 | Stop ends a `/loop` that sets its own pace; Stop does not rerun an old message (cloud) | BG | part (the `/loop` half) | changelog only | **done** (the `/loop` half): internal/application/scheduler.go TurnInterrupt cancels the dynamic wake-ups (CancelWakeups) for an interrupt from any client; cloud half n.a. |
| D346-09 | Subagents no longer end early, without a result, after starting a Monitor, nor lose their task when resumed | AGENT | applies | changelog only | **unknown**: no test; needs an end-to-end scenario (subagent starts a Monitor then ends its turn; subagent resumed with SendMessage); internal/application/agents.go, internal/runtime/agent/loop.go |
| D346-10 | Commands with a `timeout` over 10 minutes are no longer stopped early in `-p` and the SDK | TOOL (Bash), HEAD | applies | changelog only | **unknown**: background limits honour the call's timeout (internal/application/procs.go backgroundLimits); candidate cause: cmd/sxh/headless.go bgWait.over ends the -p wait after bgWaitCeiling (10 min idle) whatever a running command's timeout; needs a targeted run |
| D346-11 | Claude no longer undoes your edits to a file it wrote after you mention only some lines | TOOL (Edit) | applies | changelog only | **unknown**: CC-internal cause (partial-line mention vs. file state); sxh's read state is internal/tools/builtin/filestate.go; needs a live probe of the 2.1.346 behaviour with an `@file#L` mention |
| D346-12 | An edit waiting for approval is no longer rejected when another agent finishes | PERM | applies (the terminal half) | changelog only | **unknown** (likely unaffected): pending approvals end only with their own turn (internal/permissions/service.go CancelPendingForTurn, no caller for another session's end); no test |
| D346-13 | The `@` list attaches the right file for names with non-English letters, symbols or spaces | COMP (mentions) | applies | changelog only | **missing**: internal/application/mentions.go mentionPlainRE `(?:^\|\s)@([^\s]+)\b` uses Go's ASCII `\b`: `@café` → `caf`, `@日本語` → nothing, `@notes(1)` → `notes(1` (checked with go run) |
| D346-14 | Grep finds matches at the end of a line in CRLF files | TOOL (Grep) | applies | changelog only (rg `--crlf` in both string tables) | **missing**: internal/tools/builtin/grep.go searchFile matches each line with its trailing `\r` and Go's `(?m)$` matches only before `\n`, so `foo$` misses CRLF lines |
| D346-15 | Part of a Jupyter notebook too large to read whole can be read | TOOL (Read) | applies | changelog only | **missing**: internal/tools/builtin/read_notebook.go notebook() ignores offset/limit although its token refusal tells the model to use them; 2.1.346's partial form needs a live probe |
| D346-16 | Picking a built-in command in the `/` menu no longer runs a skill of the same name | CMD, EXT | applies | changelog only | **unknown**: internal/tui/composer/menu.go MenuItems drops the built-in when a skill has its name (2.1.337 rule), so the bug cannot happen; whether 2.1.346 lists both rows needs a live probe |
| D346-17 | Built-ins such as `/plan` and `/goal` no longer run twice when a new message interrupts a `UserPromptSubmit` hook | CMD, EXT | applies | changelog only | **unknown**: sxh fires UserPromptSubmit for command turns (TestCommandTurnPromptHook); whether /plan and /goal pass through it and can run twice was not traced; needs an end-to-end check |
| D346-18 | A folder's `AGENTS.md` is loaded after `/cd` into it; `InstructionsLoaded` fires for a subfolder's `AGENTS.md` | MEM, EXT | applies | changelog only | **part**: InstructionsLoaded for a nested AGENTS.md: done (application/workspace.go path trigger → extensions/module/hooks.go nested_traversal; instructions/agentsmd.go nestedAgents); `/cd` half missing: application/shell.go SessionSetCwd only stores the directory and discovery starts from the workspace root (application/workspace.go instructionOptions) |
| D346-19 | Skills with `context: fork` report hitting `maxTurns`, or that `general-purpose` ran because their agent was not loaded | EXT (skills) | applies | changelog only | **missing**: a maxTurns stop ends the turn as completed with the last text (internal/runtime/agent/loop.go, only an ephemeral `max_turns` progress), so forked skills (extensions/module/skills.go) and Task results report success; an unloaded agent type is an error ("Agent type '%s' not found", application/agents.go), not a general-purpose run; wording needs a live probe |
| D346-20 | No `/login` advice when the API refuses a request for another reason (blocked IP) | HEAD, errors | applies (sxh's error text) | changelog only | **missing** (analogue): internal/providers/apierror.go words every non-edge 401/403 as `Fix external API key · API Error: …`, a blocked-IP 403 included |
| D346-21 | Resuming behind a gateway with its own model names keeps earlier thinking and the prompt cache | CACHE, SESS | applies | changelog only; capture prompts/112 shows CC replaying thinking blocks | **differs**: in adaptive mode sxh never replays thinking blocks (internal/providers/anthropic/anthropic.go applyEffort; only budget mode replays them), so earlier thinking is never sent, resumed or not; cache half: done by construction. Not an owner decision: candidate |
| D346-22 | Changes to an MCP server's tools are seen without reconnecting when it does not declare `tools.listChanged` | MCP (EXT) | applies | changelog only | **missing**: internal/mcp/pool.go refreshes the tool list only on `notifications/tools/list_changed` or a reconnect; when 2.1.346 lists again needs a live probe |
| D346-23 | An organisation's effort cap of `low`/`medium` applies when `CLAUDE_CODE_EFFORT_LEVEL` is `auto`, `unset` or a number | CFG-10 | applies | changelog only | **n.a.** for the organisation cap (Anthropic policy); **missing** for sxh's own `maxEffortLevel`: with `CLAUDE_CODE_EFFORT_LEVEL=auto/unset` internal/usage/module.go selection sends no effort, so a model default above the cap runs uncapped |
| D346-24 | Turning Ultracode off holds after compaction | WF | applies | changelog only | **unknown**: internal/application/workflows.go onTurnStart sends UltracodeOff once, from an in-memory map, and nothing after a compaction; needs an end-to-end check (on → off → /compact → no workflow) |
| D346-25 | `/code-review` of a branch in a shallow clone reports only the branch's changes | CMD | applies | changelog only (`Your clone is shallow and doesn't contain the point where your branch forked from` also in 341) | **unknown**: sxh's /code-review is a prompt (internal/codereview/codereview.go, target.go); needs a capture of 2.1.346's branch-review prompt in a shallow clone to compare |
| D346-26 | Forking a `/btw` side question with `f` no longer asks it twice | CMD (`/btw`) | applies | changelog only | **missing**: internal/tui/app/cmd_btw.go btwFork sends the question in extra_messages and as the directive; internal/application/agents.go ForkDirective gives the child both (the 2.1.337 shape); new directive needs a live probe |
| D346-27 | `cp` and `sed` that only read skill, agent, command and `--plugin-dir` folders no longer ask for permission | PERM | applies | changelog only | **part**: read-only sed goes through readOnlySegment; cp missing: internal/permissions/shell.go WorkspaceFileCommand checks cp's source against ProtectedPath too, so `cp .claude/skills/x/f ./f` is not auto-approved |
| D346-28 | `claude agents` shows a resumed background session once; the error for an outdated session names `claude respawn` | HUB | applies | `` This is a background session. Detach, then run `claude respawn <id>` to restart it on the latest build (the id is in the agents view) `` | **n.a.**: sessions run inside sxh-daemon, the hub lists them by session id (one row each), and the client restarts an older daemon (cmd/sxh/tui.go EnsureDaemon; internal/cli/bg.go respawnRun) |
| D346-29 | `claude purge` that cannot read a transcript folder lists it and exits 1 | CMD (purge) | applies | live 2.1.346: `Couldn't delete 1 item:` … `Couldn't read the transcripts in <dir>: permission denied, or another program has the file open (EACCES). They stay, …`, exit 1 | **missing**: internal/cli/purge.go purge ignores the os.ReadDir errors of the projects folder and of each project folder |
| D346-30 | Copied text no longer misses or repeats lines when selecting past the edge, scrolling or shrinking in fullscreen | TERM | applies | changelog only | **unknown**: needs a tmux/vt end-to-end scenario (drag past the edge while scrolling, shrink the window) against sxh's fullscreen selection |
| D346-31 | The cursor no longer jumps out of the prompt while an MCP server's form waits | COMP, MCP | applies | changelog only | **unknown**: needs an end-to-end scenario (type while an elicitation is pending; internal/tui/dialogs/elicitation.go) |
| D346-32 | Mods' floating boxes no longer cover warnings and queued messages | MOD | applies (the VS Code click half is n.a.) | changelog only | **unknown**: internal/tui/app/mods_view.go modsOverlay draws the toast over the top rows of transcript + live rows, which can cover queued messages on a short screen; 2.1.346 placement needs a live probe |
| D346-33 | Git over SSH in the sandbox with symlinked `~/.ssh` or `allowRead` listing `~`; Linux sandbox writes to hidden `~/.ssh`, `~/.aws`, `~/.okta` now fail with an error | sandbox | part (sxh's sandbox) | changelog only | **part**: done: denied dirs (credential stores included) are a tmpfs remounted read-only, writes fail with EROFS (internal/sandbox/linux.go wrap); depth-sorted mounts keep `~/.ssh` hidden under `allowRead: ["~"]`; missing: an allowRead key that is a symlink inside `~/.ssh` is resolved and only its target bound (application/sandbox.go sandboxPaths → realPath), so the link vanishes |
| D346-34 | Auto mode checks Claude's edits to scripts that `PreToolUse` and `PermissionRequest` hooks run | PERM (auto), EXT | applies | changelog only | **missing**: internal/permissions/rules.go (ModeAcceptEdits, ModeAuto) allows edits inside the working directories without the classifier, hook scripts included |
| D346-35 | `claude -p` text or JSON output exits 1 when a skill or custom command cannot build its prompt | HEAD | applies | changelog only | **unknown**: custom commands in -p become turns (cmd/sxh/printcmds.go customCommand); a failed expansion is extensions.ShellFailure (extensions/module/skills.go); the -p exit status was not traced; needs a targeted run |
| D346-36 | `claude mcp get` hides secret header and environment values (`[REDACTED]`) | CLI (mcp) | applies | live 2.1.346 `mcp get`: `Authorization: [REDACTED]`, `API_TOKEN=[REDACTED]`; 2.1.345 shows values; rule = 2.1.337 `fkr` key-name test (staging file) | **missing**: internal/mcp/mcpcli/show.go cmdGet prints header/env values in clear; also `mcp add`'s `Headers:` output (mcpcli/add.go), redacted in CC since before 2.1.340 |
| D346-37 | Results of background MCP tools over 50,000 characters go to a file; `anthropic/maxResultSizeChars` raises it | MCP, OUT | applies | changelog only (`anthropic/maxResultSizeChars` also 341) | **missing**: internal/extensions/module/mcp_calls.go cuts a background task's result at 16 KiB (`[result truncated: …]`), no file, no maxResultSizeChars (foreground only: mcp_output.go) |
| D346-38 | The sandbox keeps Claude Code's own program read-only | sandbox | part (keep sxh's binaries read-only) | `a feature-flag change to the write block on Claude Code's own program` (341=0) | **missing**: the sandbox spec (internal/application/sandbox.go) never adds the sxh/sxh-daemon executables to spec.ReadOnly |
| D346-39 | `claude plugin validate`: files in a plugin's `bin/` are a note, not a warning (`--strict` passes) | EXT (plugins) | applies | live 2.1.346 note `Claude Code loads plugins with files in bin/, but claude.ai refuses them. …`; 2.1.345 warning text gone (341=1, 346=0) | **missing**: internal/plugins/validate.go has no bin/ check at all (neither the old warning nor the note) |
| D346-40 | Linux (breaking): the sandbox starts the system's `bwrap` and `socat` whatever `PATH` says; managed `sandbox.bwrapPath` and `sandbox.socatPath` choose others | sandbox, CONF | applies | `sandbox.bwrapPath is set to`, `set sandbox.bwrapPath in managed settings`, `/usr/bin/bwrap` (also 341) | **missing**: internal/sandbox/linux.go lookup takes the first `bwrap` on PATH; `sandbox.bwrapPath` is read daemon-wide from the daemon's settings, not managed-only (application/sandbox.go backendFor); socatPath n.a. (sxh does not use socat) |

## Next steps

1. Confirm the "applies" and "part" rows in `bundle-2.1.346.js`
   (strings, settings schema, hook input fields, command list), and
   record each confirmed fact in its area file under `knowledge/`.
2. Diff the 2.1.341 and 2.1.346 bundle string tables for changes the
   changelog does not list (prompt text, tool descriptions, wording).
3. Check sxh's state for each row, then implement the gaps area by area.
   The owner deferred the gap-closing wave on 2026-12-12 (OWN-017): ask
   before starting it.
