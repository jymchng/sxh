# Claude Code 2.1.351 probes: daemon, `-p` and subagent rows (2026-12-17)

Probes of the "unknown" rows of `docs/cc-parity/diff-2.1.346-2.1.351.md`
owned by r2-probe-dmn. Each probe ran Claude Code 2.1.351 offline and
then sxh the same way.

The setup for every run:

- a scratch `HOME` and `CLAUDE_CONFIG_DIR`, and a dummy
  `ANTHROPIC_API_KEY`;
- the parity stub (`tests/parity/cmd/parity-stub`) as
  `ANTHROPIC_BASE_URL`, answering from JSON rules;
- `HTTPS_PROXY` set to a dead local port, and
  `NO_PROXY=127.0.0.1,localhost`;
- for interactive runs, tmux on a private socket (`tmux -S`), with the
  screens taken by `capture-pane -e`.

Paths are scrubbed:

- `/home/user` is the scratch home;
- `/work/project` is the workspace;
- `-work-project` is the project key.

| File | Row | What it shows |
|---|---|---|
| `plan-p-cc.txt` | D347-36 | `claude -p --permission-mode plan`. The request carries no `ExitPlanMode` and no `AskUserQuestion`. The plan reminder ends with `### End Your Turn` ("…give it in your reply. Only the user can end plan mode…"), and its NOTE line is "Ask the user with AskUserQuestion rather than assume what they want." |
| `plan-interactive-cc.txt` | D347-36 | The interactive reminder, with the same NOTE line and the ExitPlanMode footer. |
| `plan-p-sxh-before.txt`, `plan-p-sxh-after.txt` | D347-36 | sxh before the fix told the model to call ExitPlanMode. After the fix it gives the `### End Your Turn` text and offers no prompt tools. |
| `fork-long-message.txt` | D349-12 | `claude -p -r <id> --fork-session` after a 1 MiB prompt. All 6 messages are kept and the session gets a new id. sxh before the fix: the daemon dropped a message over 1 MiB ("connection lost"), `-p` ignored `--fork-session`, and the fork was refused ("unauthorized"). |
| `inotify-watches.txt` | D349-38 | Claude Code holds 3 inotify watches per process; sxh-daemon held 24 in this repository. |
| `plugin-test-long-report.txt` | D349-28 | The plugin test report for 100 tests with long names and 10 failures, piped. Claude Code and sxh print the same report once timings are normalised. |
| `memory-writes.txt` | D347-20 | Write and Edit of auto-memory files, Claude Code then sxh (before and after the fix). |
| `branch-message-agent.txt` | D348-32 | A SendMessage to an earlier agent, after `/branch` and after `-p --fork-session`. |
| `webfetch-agent.txt` | D347-13 | The web-fetch agent's WebFetch under allow and ask rules, the `-p` denial wording, and the `permission_denials` of a subagent's call. |

## What Claude Code does

### D347-20: memory files

- **Write to an unread memory file.** Write to an existing auto-memory
  file the session never read is refused: `<tool_use_error>File has not
  been read yet. Read it first before writing to it.</tool_use_error>`.
  - A Write to an ordinary file the session never read goes through.
  - A Write that creates a new memory file goes through. Its result has
    no "file state is current" note, because the stamp rewrote the file.
  - An Edit of an unread memory file goes through.
- **The loaded `MEMORY.md`.** The index loaded into the context counts as
  seen.
  - A Write of it goes through while it is unchanged.
  - Once another writer has added lines to it (a Bash append), the Write
    is refused, without the `<tool_use_error>` tags: "File content has
    changed since it was last read. This commonly happens when a linter or
    formatter run via Bash rewrites the file. Call Read on this file to
    refresh, then retry the edit."
  - An Edit of it after such a change goes through, without the note.
- **Ordinary files and `CLAUDE.md`.** These keep the usual rules.
  - A file read with Read and then changed by Bash is refused: "File has
    been modified since read, either by the user or by a linter. Read it
    again before attempting to write it."
  - `CLAUDE.md`, loaded but not read, takes a Write after a change.

### D348-32: messaging an earlier agent after a branch

- **`/branch`.** It copies the session's subagent transcripts
  (`<branch id>/subagents/agent-<id>.jsonl`).
  - A SendMessage from the branch to an earlier agent's id resumes the
    branch's copy (the screen shows "Resuming agent a4751b5").
  - The answer comes back to the branch.
  - The original transcript is left unchanged (15 lines; the branch copy
    has 20).
- **`-p -r <id> --fork-session`.** It copies no transcripts. The same
  SendMessage still fails there: `{"success":false,"message":"Agent
  \"…\" could not be resumed: No transcript found for agent ID: …"}`.

### D347-13: WebFetch through the web-fetch agent

- **The subagent's WebFetch follows the WebFetch rules.**
  - `WebFetch(domain:example.com)` lets the web-fetch agent's fetch of
    example.com run (offline, it then fails the domain safety check).
  - A fetch of another host is refused in `-p`: "Claude requested
    permissions to use WebFetch, but you haven't granted it yet."
- **The `-p` stream reports the subagent's refusal.** It writes a
  `permission_denied` line with the subagent's `agent_id`, and the
  result's `permission_denials` lists the call.
- **An ask rule on `Agent`** still refuses the Agent call itself in `-p`.
- **The wording of a refused call in `-p`.** An ask rule's call (`Agent`,
  `Bash(echo:*)`; in the user or the project settings; in the default or
  acceptEdits mode) gets the generic sentence, never the rule's "Rule …
  says to ask." line.
- **Trust.** Project allow rules are ignored until the workspace is
  trusted (debug: "Ignoring 2 permissions.allow entries from
  .claude/settings.json: this workspace has not been trusted"). Ask rules
  still apply.

## Not observable offline

- **D347-17.** Claude Code's channels need a claude.ai or Console
  sign-in and Bun (knowledge 08-mcp). sxh was fixed from the changelog
  and from its code: a channel message pushed before `tools/list` was
  answered was dropped "from a server without the claude/channel
  capability".
- **D349-30.** Claude Code's sandbox is disabled on this machine
  ("⚠ Sandbox disabled: … socat not installed").
- **D349-40.** Auto mode needs the Anthropic API itself, and its
  after-turn card is not shown offline (see `../tui/NOTES.md`).
- **D349-41.** The two-hour cap cannot be lowered below 2 hours. The
  text comes from the bundle: the note is new in 2.1.349.
