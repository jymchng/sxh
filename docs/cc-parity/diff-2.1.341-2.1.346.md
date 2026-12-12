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

| ID | Item | Area | Triage |
|---|---|---|---|
| D346-01 | `sandbox.allowNewRepositories` (macOS): sandboxed commands may clone or create git repositories in the project | sandbox, CONF | part (settings key; macOS sandbox) |
| D346-02 | `claude plugin uninstall` and `/plugin` warn when saved options or secrets may remain | EXT (plugins) | applies |
| D346-03 | `cc_entrypoint` in `metadata.user_id` through an LLM gateway; `CLAUDE_CODE_ATTRIBUTION_HEADER=0` leaves it out | wire, PROMPT | to check (what sxh sends in `metadata`) |
| D346-04 | After Esc on `/compact`, a `!` command, or `/rewind` to a command, the next message is no longer ignored | COMPACT, COMP | applies |
| D346-05 | "Summarize from here" in `/rewind` keeps the conversation when the message is before an earlier summary | SESS (rewind) | applies |
| D346-06 | No "Prompt is too long" after a large CLAUDE.md changes; summaries not cut at the output limit | COMPACT | applies |
| D346-07 | Deleting a background session in `claude agents` no longer deletes a worktree another session uses | HUB | applies |
| D346-08 | Stop ends a `/loop` that sets its own pace; Stop does not rerun an old message (cloud) | BG | part (the `/loop` half) |
| D346-09 | Subagents no longer end early, without a result, after starting a Monitor, nor lose their task when resumed | AGENT | applies |
| D346-10 | Commands with a `timeout` over 10 minutes are no longer stopped early in `-p` and the SDK | TOOL (Bash), HEAD | applies |
| D346-11 | Claude no longer undoes your edits to a file it wrote after you mention only some lines | TOOL (Edit) | applies |
| D346-12 | An edit waiting for approval is no longer rejected when another agent finishes | PERM | applies (the terminal half) |
| D346-13 | The `@` list attaches the right file for names with non-English letters, symbols or spaces | COMP (mentions) | applies |
| D346-14 | Grep finds matches at the end of a line in CRLF files | TOOL (Grep) | applies |
| D346-15 | Part of a Jupyter notebook too large to read whole can be read | TOOL (Read) | applies |
| D346-16 | Picking a built-in command in the `/` menu no longer runs a skill of the same name | CMD, EXT | applies |
| D346-17 | Built-ins such as `/plan` and `/goal` no longer run twice when a new message interrupts a `UserPromptSubmit` hook | CMD, EXT | applies |
| D346-18 | A folder's `AGENTS.md` is loaded after `/cd` into it; `InstructionsLoaded` fires for a subfolder's `AGENTS.md` | MEM, EXT | applies |
| D346-19 | Skills with `context: fork` report hitting `maxTurns`, or that `general-purpose` ran because their agent was not loaded | EXT (skills) | applies |
| D346-20 | No `/login` advice when the API refuses a request for another reason (blocked IP) | HEAD, errors | applies (sxh's error text) |
| D346-21 | Resuming behind a gateway with its own model names keeps earlier thinking and the prompt cache | CACHE, SESS | applies |
| D346-22 | Changes to an MCP server's tools are seen without reconnecting when it does not declare `tools.listChanged` | MCP (EXT) | applies |
| D346-23 | An organisation's effort cap of `low`/`medium` applies when `CLAUDE_CODE_EFFORT_LEVEL` is `auto`, `unset` or a number | CFG-10 | applies |
| D346-24 | Turning Ultracode off holds after compaction | WF | applies |
| D346-25 | `/code-review` of a branch in a shallow clone reports only the branch's changes | CMD | applies |
| D346-26 | Forking a `/btw` side question with `f` no longer asks it twice | CMD (`/btw`) | applies |
| D346-27 | `cp` and `sed` that only read skill, agent, command and `--plugin-dir` folders no longer ask for permission | PERM | applies |
| D346-28 | `claude agents` shows a resumed background session once; the error for an outdated session names `claude respawn` | HUB | applies |
| D346-29 | `claude purge` that cannot read a transcript folder lists it and exits 1 | CMD (purge) | applies |
| D346-30 | Copied text no longer misses or repeats lines when selecting past the edge, scrolling or shrinking in fullscreen | TERM | applies |
| D346-31 | The cursor no longer jumps out of the prompt while an MCP server's form waits | COMP, MCP | applies |
| D346-32 | Mods' floating boxes no longer cover warnings and queued messages | MOD | applies (the VS Code click half is n.a.) |
| D346-33 | Git over SSH in the sandbox with symlinked `~/.ssh` or `allowRead` listing `~`; Linux sandbox writes to hidden `~/.ssh`, `~/.aws`, `~/.okta` now fail with an error | sandbox | part (sxh's sandbox) |
| D346-34 | Auto mode checks Claude's edits to scripts that `PreToolUse` and `PermissionRequest` hooks run | PERM (auto), EXT | applies |
| D346-35 | `claude -p` text or JSON output exits 1 when a skill or custom command cannot build its prompt | HEAD | applies |
| D346-36 | `claude mcp get` hides secret header and environment values (`[REDACTED]`) | CLI (mcp) | applies |
| D346-37 | Results of background MCP tools over 50,000 characters go to a file; `anthropic/maxResultSizeChars` raises it | MCP, OUT | applies |
| D346-38 | The sandbox keeps Claude Code's own program read-only | sandbox | part (keep sxh's binaries read-only) |
| D346-39 | `claude plugin validate`: files in a plugin's `bin/` are a note, not a warning (`--strict` passes) | EXT (plugins) | applies |
| D346-40 | Linux (breaking): the sandbox starts the system's `bwrap` and `socat` whatever `PATH` says; managed `sandbox.bwrapPath` and `sandbox.socatPath` choose others | sandbox, CONF | applies |

## Next steps

1. Confirm the "applies" and "part" rows in `bundle-2.1.346.js`
   (strings, settings schema, hook input fields, command list), and
   record each confirmed fact in its area file under `knowledge/`.
2. Diff the 2.1.341 and 2.1.346 bundle string tables for changes the
   changelog does not list (prompt text, tool descriptions, wording).
3. Check sxh's state for each row, then implement the gaps area by area.
   The owner deferred the gap-closing wave on 2026-12-12 (OWN-017): ask
   before starting it.
