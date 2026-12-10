# Claude Code 2.1.339 → 2.1.341: what changed

Part of the [Claude Code knowledge base](KNOWLEDGE.md). Made on 2026-12-10,
when the owner moved sxh's parity target from 2.1.339 to **2.1.341**, the
newest release. It follows the method of
[diff-2.1.337-2.1.339.md](diff-2.1.337-2.1.339.md), and adds live captures
of both versions side by side. Nothing reached Anthropic's network: both
binaries ran isolated (`env -i`, fresh `HOME` and `CLAUDE_CONFIG_DIR`, a dummy
key, the parity stub as `ANTHROPIC_BASE_URL`, `HTTPS_PROXY` pointing to a
closed port, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`). Never logged in.

**Summary.** 2.1.340 and 2.1.341 are mostly Anthropic-service, Desktop,
VS Code, cloud and self-hosted-runner changes. What touches sxh is small but
real:

- **Compaction prompt (wire).** The `<analysis>` draft is gone: the
  compaction request asks for "a `<summary>` block" only, and a new closing
  sentence asks the summary to record each check that was run (rows W1-W2).
- **Auto mode's system-prompt section (wire)** gains "Stop only the programs
  that you started, …" (W3).
- **Bash `run_in_background` description in `-p` (wire)** gains three
  sentences about the timeout (W4).
- **Key hints in dialogs are lower case**: `enter to save · esc to cancel`
  (T1).
- **Mods API:** no new `$` member, engine event or op event. A few doc
  comments and tool-input fields changed; `attribution.text` no longer raises
  `exemption` and `remedy` (M1-M6).
- New settings `customHeadersHelper`, `lockedEffortLevel`,
  `sandbox.credentials.preset`; a new public flag `--allow-account-switch`;
  some changed descriptions; a handful of new texts in tools sxh copies.

Everything else that sxh copies is unchanged, word for word: the main
system prompt (interactive and `-p`), the subagent and agent-memory prompts,
every tool description and schema except Bash's `run_in_background` in
`-p`, the slash-command list, the hook events, the stream-json message
shapes, and 57 of 58 help pages.

## How the comparison was made

1. **Text extraction.** `.cc-bundles/bundle-2.1.341.js` (219,426,937 bytes,
   5,641,316 newlines) was extracted from
   `~/.local/share/claude-versions/2.1.341` of the agent account with the method of
   [.cc-bundles/README.md](../../.cc-bundles/README.md), which now records
   the exact regular expressions. The extractor was validated first on
   2.1.339: its output is **byte-identical** to the existing
   `bundle-2.1.339.js` (214,260,252 bytes; 4,612,787 UTF-8 runs and 34,806
   UTF-16LE runs; known strings such as "Output token limit hit. Resume
   directly" found at the same place). The rules that matter: UTF-8 runs
   are byte runs of `[\t\n\r\x20-\x7e\x80-\xff]{12,}` decoded with U+FFFD for
   bad sequences; UTF-16LE runs are 12+ code units in U+0009/000A/000D,
   U+0020-007E, U+0080-04FF with a low byte of 0x80 or more, or
   U+2000-2FFF, at any byte alignment.
2. **What sxh copies.** 55,693 text segments embedded in sxh (Go string
   literals of 20+ bytes split on newlines and format verbs, JSON string
   values in `ccdefs`, `bundledskills` and `testdata`, and lines of the
   `.txt`, `.md`, `.ts`, `.js`, `.py` and `.yaml` data files under
   `internal/`) were searched in both texts: 10,253 are 2.1.339 text, and
   31 of them are absent from 2.1.341. Each was checked by hand (rows
   below); the rest are unchanged.
3. **New and removed text.** Every 20-byte window of the 2.1.341 text (lines
   with no U+FFFD and at least 85% ASCII, 16.8 MB) was looked up in the
   2.1.339 text, and the other way round. Uncovered stretches of 8+ bytes:
   8,048 fragments (421 KB) added, 3,380 (208 KB) removed. Nearly all are
   bundled libraries, identifier soup and Anthropic-only features; the
   prose was read by topic (settings, tools, permissions, mods, TUI).
4. **Live captures, both versions, same scenario** (sanitized diffs in
   [captures/cc-2.1.341/](captures/cc-2.1.341/)):
   - `claude -p "hello there"` then `claude -p --continue "/compact"`: the
     main, compaction and retry requests, normalized and diffed
     ([p-main-request.diff](captures/cc-2.1.341/p-main-request.diff),
     [p-compact-request.diff](captures/cc-2.1.341/p-compact-request.diff));
   - an interactive session in tmux (120x40), one prompt: the two requests
     ([interactive-main-request.diff](captures/cc-2.1.341/interactive-main-request.diff));
   - `-p --agent scribe` with `memory: project`: the agent-memory system
     prompt (identical);
   - `-p --output-format stream-json --verbose`: the `system/init` message
     (identical apart from ids, paths and version) and the message shapes
     (identical);
   - the dialogs `/model`, `/config` and its search
     ([key-hints-120x40.txt](captures/cc-2.1.341/key-hints-120x40.txt));
   - a sample mod (`docs/mods/samples/hello` with a manifest) loaded with
     `--plugin-dir` in an interactive session, which makes Claude Code write
     its type declarations beside the mod; the 2.1.339 and 2.1.341
     declarations were diffed
     ([dts-claude-code.diff](captures/cc-2.1.341/dts-claude-code.diff),
     [dts-claude-code-tools.diff](captures/cc-2.1.341/dts-claude-code-tools.diff));
     `claude-code-mcp` is identical;
   - `--help` of the root command and of all 57 subcommands, recursively
     ([help.diff](captures/cc-2.1.341/help.diff)), and every root option of
     2.1.339 plus the new candidates probed with `--<name> --zzbogus`.
5. **The changelog** at code.claude.com/docs/en/changelog, entries 2.1.340
   (2026-12-08) and 2.1.341 (2026-12-09), read in full with plain GETs. The
   2.1.341 binary embeds the 2.1.340 notes (`## 2.1.340`), as 2.1.339
   embedded 2.1.337's.

Limits:

- Numbers and feature-gate defaults live in bytecode, not in the string
  table: they are compared only where a capture shows them.
- Strings that Claude Code now assembles from pieces (a template with a
  variable in the middle) show as "removed" in a string diff though the
  sentence a user or the model sees may be the same. Each such case below
  was checked with a capture, or is marked "check live".
- Glued strings (the string table has no separators) make name lists
  approximate: the environment-variable and `tengu_*` counts are after
  splitting on known prefixes, and a few may still be fragments.
- Scripts and intermediate files (scratch, not kept):
  `/tmp/claude-1001/s/064434021880/scratchpad/` (`tools/u8b.py`,
  `tools/u16.py`, `kg/` k-gram finder, `segs/` segment extractor).

## Wire changes (tests/parity)

These change what reaches the model. `tests/parity` compares sxh's requests
with Claude Code's ([../../tests/parity/known.json](../../tests/parity/known.json));
retargeting the harness to 2.1.341 will show each as a new difference until
sxh follows.

| # | Where | 2.1.339 | 2.1.341 | Evidence | KB | sxh |
|---|---|---|---|---|---|---|
| W1 | Compaction request (`/compact`, auto-compact; also the partial "RECENT portion" variant) | Preamble "Your entire response must be plain text: an `<analysis>` block followed by a `<summary>` block."; the paragraph "Before providing your final summary, wrap your analysis in `<analysis>` tags … In your analysis process:" with its two numbered steps and nine bullets; the example opens with `<analysis>[Your thought process, …]</analysis>`; closing "REMINDER: … Respond with plain text only — an `<analysis>` block followed by a `<summary>` block." | Preamble "…plain text: a `<summary>` block."; the analysis paragraph is gone and its bullet "Note any security-relevant instructions … continue to apply after compaction." stands alone as a paragraph before "Your summary should include the following sections:"; the example has no `<analysis>`; the reminder says "— a `<summary>` block." Sections 1-9 are unchanged in the full prompt. | capture `p-compact-request.diff` (requests 2 and 3); bundle; changelog 2.1.341 "Improved compaction speed: `/compact`, auto-compact and `/rewind` now write the summary directly, without a draft first" | [12](knowledge/12-compaction.md) | **Must change.** `internal/history/summarize.go` (`summaryPrompt`, `summaryReminder`), `internal/history/summarize_partial.go`, `internal/history/testdata/compact-prompt.txt` and their goldens. `FormatSummary` (`internal/history/view.go`) already drops an `<analysis>` block when present and must keep accepting a reply without one. S. |
| W2 | Compaction request, end of the instructions | (absent) | New paragraph after the custom-instructions examples, before the reminder: "The next context cannot see what happened here, so record in the summary each check that was run and what it showed, pass or fail, and anything you changed that you did not create." | capture; bundle (3 occurrences: full, partial, and one more variant) | [12](knowledge/12-compaction.md) | **Must change**, same files as W1. |
| W2b | Partial compaction ("RECENT portion") sections | Sections 1-6 as in the full prompt | Their own wording: "1. Primary Request and Intent: Capture the user's explicit requests and intents from the recent messages", "2. … discussed recently.", "6. All user messages: List ALL user messages from the recent portion that are not tool results. …" | bundle (string region of the partial prompt); not captured | [12](knowledge/12-compaction.md) | **Check live, then change** `internal/history/summarize_partial.go`. A partial compaction capture (`/rewind` "summarize from here") is needed to confirm the order. |
| W3 | Main system prompt, section "While auto mode is active:" | Starts with "You can do much of your work through the Bash tool…" | Adds first: "Stop only the programs that you started, by their task or process id, unless the user asks you to stop another." | capture `interactive-main-request.diff`; changelog 2.1.341 "Changed auto mode to tell Claude to stop only the programs it started, unless you ask it to stop another" | [04](knowledge/04-permissions-and-modes.md), [02](knowledge/02-system-prompt-and-context.md) | sxh sends no auto-mode section (no match for "While auto mode is active" in `internal/`). No change unless sxh gains auto mode; record it for that day. |
| W4 | Bash tool, `run_in_background` description, in `-p` (`cc_entrypoint=sdk-cli`) | "Set to true to run this command in the background. With it, `timeout` limits how long the command may run in the background before it is stopped (default 600000 ms, max 7200000 ms)." | Adds: "A longer `timeout` is cut to the max. If a command needs longer, say so before starting it, or run it as steps that each fit. The user can raise the longest `timeout` allowed with BASH_MAX_TIMEOUT_MS in Claude Code's environment or settings; exporting it in a shell command has no effect." The interactive request keeps the 2.1.339 text. | capture `p-main-request.diff` (and its absence in `interactive-main-request.diff`) | [03](knowledge/03-tools.md) | **Must change** for headless: `internal/tools/ccdefs/tools.json` (or the headless variant of the Bash definition) and the parity goldens. The tool result also gains `backgroundTimeoutCutToMs` when the time limit was cut (M5). S. |
| W5 | `x-anthropic-billing-header` | `cc_version=2.1.339.<3 hex>` | `cc_version=2.1.341.<3 hex>` | captures | [01](knowledge/01-architecture-and-wire.md) | Follows the version sxh reports as Claude Code's; normalized by `tests/parity/normalize.go`. Retarget the strings that name 2.1.339 (`tests/parity/findings.go`, `tests/parity/run.go` `lastOnboardingVersion`). |

Unchanged on the wire (captures): header set and `anthropic-beta` list,
body field order, `max_tokens`, `thinking`, `context_management`,
`output_config`, metadata shape, the main system prompt in `-p` and
interactive (apart from W3), the tool definitions (12 in `-p`, 13 interactive; apart from W4),
the agent-memory prompt, the title request, the stream-json `system/init`
fields.

## Changes that touch sxh (not on the wire)

| # | Area | 2.1.339 | 2.1.341 | Evidence | KB | sxh |
|---|---|---|---|---|---|---|
| T1 | Key hints in dialogs | `Enter to save · Esc to cancel`, `Esc to go back`, `Esc to clear`, `↑/↓ to select · Enter to view · Esc to close` | `enter to save · esc to cancel`, `esc to go back`, `esc to clear`, `enter to view`, `esc to close`. Arrows and letters were already lower case. Prose such as "Edit and press Enter to retry" is not a hint. | live `/model`, `/config` ([key-hints-120x40.txt](captures/cc-2.1.341/key-hints-120x40.txt)); bundle (`Enter to view · Esc to close` gone, `enter to view`, `esc to close`, `esc to go back` new); changelog 2.1.341 "Changed key hints in dialogs to lower case, such as `enter to confirm`" | [14](knowledge/14-tui.md) | **Must change.** Every `<Key> to <action>` hint in `internal/tui` (about 300 `Enter to`/`Esc to` sites, plus `Space to`, `Tab to`) and `internal/mcp/mcpcli/picker.go`; goldens and e2e expectations. Mechanical, M by volume. |
| T2 | Settings descriptions sxh copies | `blockedMarketplaces`: "Entries match exactly, except that a github entry may use the owner-wildcard form…"; `dialogExpiry`: "Defaults to 5m to match the long-standing remote-dialog deadline; …" | `blockedMarketplaces`: "Entries match exactly, with these exceptions. A file or directory entry with a full or ~/ path also matches the same path written with ~/, a trailing slash, dot segments or another letter case, and it ignores trailing dots and spaces in a folder name, some invisible characters and a few other spellings. …"; `dialogExpiry`: "Most dialogs default to 5m; "never" disables the deadline. … The CLAUDE_CODE_USER_DIALOG_TIMEOUT_MS env var, when set, overrides this." | bundle | [09](knowledge/09-settings-and-configuration.md) | **Must change** the copies: `internal/settings/schema_table.go`, `internal/bundledskills/skills/update-config/files/schema/blockedMarketplaces.json`, `…/dialogExpiry.json`. For `blockedMarketplaces`, the path-spelling matching is also behaviour (internal/plugins marketplace policy): M. |
| T3 | New settings | — | `customHeadersHelper` ("Command that outputs a JSON object of HTTP headers to add to model requests. Set in MDM or the managed settings file, it also adds them to sign-in, token refresh and settings requests to a Claude apps gateway. Requests that carry them follow no redirect. It runs again in the background after 5 minutes (or CLAUDE_CODE_CUSTOM_HEADERS_HELPER_TTL_MS)…"; it can't set Authorization, Host, x-api-key, If-* or anthropic-* headers); `lockedEffortLevel` (managed only: locks the effort level; the effort picker offers no other); `sandbox.credentials.preset` (`"standard"` by default: sandboxed commands can't read the known credential stores; `"none"` turns it off; `sandbox.credentials.allowPlaintextInject`) | bundle; changelog 2.1.340-2.1.341 | [09](knowledge/09-settings-and-configuration.md), [16](knowledge/16-env-vars.md) | `customHeadersHelper`: **yes**, it changes the headers sxh sends to a gateway, `internal/providers` + `internal/settings` (M). `lockedEffortLevel`: yes, `internal/settings` + effort picker (S). `sandbox.credentials.preset`: yes when the sandbox is revisited, `internal/sandbox` (M); the default now hides `~/.ssh`, `~/.aws` and similar from sandboxed commands. |
| T4 | Read/Edit/Write encodings | "has NUL bytes in its first 8 KB: binary data, UTF-16/UTF-32 without a byte-order mark, or text with embedded NULs" | "is UTF-32 little-endian (it starts FF FE 00 00), which these tools cannot write" (new); "has NUL bytes in its first 8 KB: binary data, UTF-32, UTF-16 without a byte-order mark, or text with embedded NULs" | bundle | [03](knowledge/03-tools.md) | **Must change** `internal/tools/builtin/read.go` (text and the UTF-32 LE check before the UTF-16 one). S. |
| T5 | TaskCreate with a blank subject | "The subject is blank. Call TaskCreate again with a short title in `subject`." | Text removed (`description_left_out` gone too); what 2.1.341 does with a blank subject cannot be read from strings | bundle | [03](knowledge/03-tools.md) | Check live; `internal/tools/builtin/tasklist.go:179` keeps the old text meanwhile. |
| T6 | Trust dialog | "This folder configures hooks that can run commands without asking, declared in …" | " configures hooks that can run commands without asking, declared in" (the subject is now variable: the folder or the repository); new rows "No, continue without trusting the repository", "Yes lasts for this session only, and some plugins from that folder, with their hooks, might not load.", "Skills and commands higher up in this reposito[ry]…" | bundle; changelog 2.1.341 "Changed Claude to ask before it uses a worktree of another repository, such as a submodule, that you haven't trusted" and "Changed demo mode (`IS_DEMO`) and background sessions to ask for folder trust" | [04](knowledge/04-permissions-and-modes.md), [14](knowledge/14-tui.md) | **Check live, then change** `internal/tui/dialogs/trust.go` and `internal/trust` (a worktree of another repository asks for its own trust). M. |
| T7 | /code-review with a REVIEW.md | One REVIEW.md on the default branch, read with commands "each run alone and exactly as written"; "If you start subagents, give each one the commands and the paragraph for everyone, word for word: they see none of this." | Reworked: a root REVIEW.md and folder REVIEW.md files ("the root REVIEW.md's checks on the whole change, and a folder's only …"), `@` lines with a size limit ("These "@" files passed the size limit, so they only add checks…"), "Not all of REVIEW.md was read", "Blocked by a Read deny rule:", fetches into `refs/code-review/origin-head`, "review without REVIEW.md." The sentences are assembled from pieces. | bundle; changelog 2.1.341 "Fixed `/code-review` not following a repository's REVIEW.md in cloud sessions" | [07](knowledge/07-skills-and-plugins.md) | **Re-capture and change** `internal/codereview/reviewmd.go` and `testdata/reviewmd_golden.json`: capture `/code-review` on 2.1.341 with a root and a folder REVIEW.md as the 2.1.339 study did (`internal/codereview/testdata/captures-2.1.339.json`). M. |
| T8 | /insights | Chunk summarizer prompt "Summarize this portion of a Claude Code session transcript. Focus on: 1. What the user asked for … Keep it concise - 3-5 sentences. … TRANSCRIPT CHUNK:" | Removed; the facet and report prompts remain | bundle | [15](knowledge/15-headless-and-sdk.md) | **Check, then change** `internal/insights/prompts_gen.go`: long sessions are no longer summarized chunk by chunk (or the prompt moved behind a template). S. |
| T9 | Workflow authoring skill | "- log(message: string): void — emit a progress message to the user (shown as a narrator line above the progress tree)"; "- No silent caps: … `log()` what was dropped" | The `log()` line and its mention are now variables. Default text unchanged; a new variant says `log()` "does nothing in this session. Return what the user should know" | bundle | [06](knowledge/06-agents-and-background.md) | No change for the default text (`internal/workflow/authoring.md`). If sxh runs workflows where progress is not shown (headless), use the variant. S. |
| T10 | `--allow-account-switch` | — | New root option: "When resuming, let your claude.ai account continue a session that was started with another account or an API key (only works with --print)"; `claude -p` stops before continuing another account's or key's session (rolling out); `CLAUDE_CODE_DISABLE_ACCOUNT_DIALOG=1` also lets it continue | `--help`; changelog 2.1.341 | [17](knowledge/17-flags-and-gates.md), [15](knowledge/15-headless-and-sdk.md) | **Yes, small:** accept the flag and show it in `--help` (`cmd/sxh`, `internal/cli`, help testdata). The account check itself: sxh has no claude.ai accounts; whether a session started with another API key must stop is an owner question (Q2). Options list: [cc-2.1.341-options.txt](cc-2.1.341-options.txt). |
| T11 | `--teleport` help | "Resume a teleport session, optionally specify session ID" | "… session ID or link" | `--help` | [17](knowledge/17-flags-and-gates.md) | Help text only (sxh copies help pages, CONF-41). S. |
| T12 | Accept-edits mode and `mv` (2.1.340) | `mv` allowed in accept edits | Accept edits asks before every `mv`; headless, background and scheduled runs need an allow rule such as `Bash(mv *)` | changelog 2.1.340 (embedded in the 2.1.341 binary) | [04](knowledge/04-permissions-and-modes.md) | **Must change** `internal/permissions` (acceptEdits Bash allow-list). S. |
| T13 | Frontmatter limit (2.1.340) | — | Skills, commands and agents from a project or plugin don't load if their frontmatter is over 64 KB or has too many YAML aliases; `/status` names the file ("its frontmatter is over 64 KB or has too many YAML aliases", "the frontmatter is over the size or alias limit") | bundle; changelog 2.1.340 | [07](knowledge/07-skills-and-plugins.md) | **Yes:** `internal/frontyaml` and the skill/agent/command loaders. S. |
| T14 | Plan approval typing (2.1.341) | — | Typing while "Yes" is selected sends the words to Claude as feedback | changelog | [14](knowledge/14-tui.md) | **Yes:** the plan-approval dialog in `internal/tui`. S. |
| T15 | `defaultMode` at top level (2.1.341 fix) | A top-level `"defaultMode": "default"` in managed or user settings started sessions in auto mode | They start in manual mode | changelog | [09](knowledge/09-settings-and-configuration.md) | Check `internal/settings`: sxh reads `permissions.defaultMode`; decide whether a top-level `defaultMode` is honoured. S. |
| T16 | MCP OAuth callback port (2.1.341) | — | MCP sign-in picks its local port differently; a provider that accepts one port needs `--callback-port` | changelog | [08](knowledge/08-mcp.md) | Check `internal/mcp` OAuth: keep `--callback-port`, match the new port choice. S. |
| T17 | `claude -p` with a failing built-in command (2.1.341 fix) | Printed a blank line | Prints the error | changelog | [15](knowledge/15-headless-and-sdk.md) | Check sxh `-p "/compact"` failure output. S. |
| T18 | Agents view (2.1.341) | Finished agents stay ready one hour while the view is open | Up to 4 hours | changelog (number in bytecode) | [06](knowledge/06-agents-and-background.md) | Check sxh's hub retention constant (`internal/agents` / hub). S. |

## Not applicable to sxh (recorded)

- Desktop, VS Code, Claude Code on the web, Remote Control, Claude Tag, the
  gateway, Vertex/Bedrock sign-in, the self-hosted runner and its flags and
  variables (`--health-host`, `/readyz`, `--session-args-file`, `--sdk-url`,
  `SELF_HOSTED_RUNNER_*`, `--checkout-stand-in`,
  `--stand-in-rules-from-checkout`, `--host-keeps-route`,
  `--self-hosted-runner-wizard`, `--args-from-env` with
  `CLAUDE_CODE_ARGS_FROM_ENV`), Windows-only Bash changes, `claude.ai`
  connectors, the "You should know" plugin, Claude in Chrome, computer use.
- The Python hook gate (`def _claude_gate()`) changed its import checks
  (`from importlib.machinery import PathFinder` gone). sxh has none.
- A new built-in mod, **buddy**: "A pet beside the prompt, and /buddy to
  hatch and pick one", with `/buddy play`, seasonal sprites, "enter to
  hatch", "Buddies need fullscreen. Run /tui fullscreen.", "Buddies are off
  here." It is not in the changelog and did not appear in an isolated
  session (`/buddy` is not in the `-p` command list): it is gated. Owner
  question Q3.
- `/insights` HTML report and Anthropic-plan texts other than T8.

## Area by area

### System prompt and reminders

- Main prompt, `-p` and interactive: unchanged apart from W3 (captures).
- Agent-memory prompt (`memory: project`): unchanged (capture).
- The main auto-memory "Step 1 — write the memory to its own file … using
  this frontmatter format:" sentence is now assembled from pieces; the
  sxh copy in `internal/ccprompt/agentmemory.go` is the subagent variant,
  which the capture shows unchanged. The main-session auto-memory section
  was not captured (Q4).
- The compaction retry texts are present in both versions: "[earlier
  conversation truncated for compaction retry. …]" and "Output token limit
  hit again, so this summary is too long to finish. … leave out the
  `<analysis>` block. …" (the second still names the `<analysis>` block;
  its surroundings moved in the string table, so check its exact wording
  in a capture before relying on it).

### Tools

- Names and schemas of the default set (Agent, AskUserQuestion, Bash, Edit,
  ListAgents, Read, ReportFindings, ScheduleWakeup, Skill, ToolSearch,
  Workflow, Write, the deferred placeholder) are unchanged (captures).
- Bash `run_in_background` in `-p`: W4. Read encodings: T4. TaskCreate:
  T5. The mods tool-input types (M5) show new result fields:
  `backgroundTimeoutCutToMs` (Bash), `dates_notice` and `updated_at`
  (memory/notes results), `hidden_parts` (`comments`, `tracked_changes`,
  `hidden_sheets`, `hidden_slides` of an office document read), and a PDF
  read too long to read whole now holds "at most the image of page 1".
- The AskUserQuestion-like button rule for Claude's quick replies: "It must
  make sense without the question, so name what it acts on ("Deploy
  preview", not "Yes, deploy"). A no can stay short ("Not now")." (tool
  input doc in `claude-code-tools`; an Anthropic UI tool).

### Slash commands

- The `-p` command list (`system/init.slash_commands`) is identical.
  `/buddy` is new and gated (see above).

### Settings and environment variables

- Settings: T2, T3, T15. `parentSettingsBehavior: "merge"` is named by the
  Desktop admin notes (existed in 2.1.339).
- New variables (absent from every 2.1.339 text): `CLAUDE_CODE_CUSTOM_HEADERS_HELPER_TTL_MS`,
  `CLAUDE_CODE_GOOGLE_CREDENTIAL_HOSTS` (Vertex), `CLAUDE_CODE_ARGS_FROM_ENV`,
  `CLAUDE_CODE_FORK_EACH_MESSAGE`, `CLAUDE_CODE_HOST_KEEPS_PROJECT_CONFIG`,
  `CLAUDE_CODE_NEW_PAINTER`, `CLAUDE_CODE_NEW_VIRTUAL_LIST`,
  `CLAUDE_CODE_OPENING_SYSTEM_TURN_IN_SYSTEM`,
  `CLAUDE_CODE_SDK_HAS_QUIET_SESSIONS_ASK`,
  `CLAUDE_CODE_STREAM_SUBAGENT_TOOL_INPUT`, `CLAUDE_CODE_ZSTD_REQUEST_BODIES`,
  `CLAUDE_CODE_ENABLE_BG_SHELL_PRESSURE_REAP`, `CLAUDE_CHECKOUT_DIR`,
  `SESSION_OWNER`, and several `SELF_HOSTED_RUNNER_*`. Removed:
  `CLAUDE_CODE_FORCE_EVALUATE_MEMORY`. None is read by sxh. Worth a look
  when the areas come up: `CLAUDE_CODE_ZSTD_REQUEST_BODIES` (request
  compression; the mods `$.http` doc now says the engine "compresses"
  rather than "gzips") and `CLAUDE_CODE_OPENING_SYSTEM_TURN_IN_SYSTEM`
  (where the opening system turn goes; default off, wire-relevant if on).

### Hook events

- No event added or removed (the 33 event names sxh knows were checked in both texts); `PostModelSwitch` existed.

### Permissions and modes

- W3 (auto mode), T6 (trust), T12 (accept edits and `mv`), T15. Changelog
  2.1.341 also: Windows `.lnk` and system files ask; claude.ai connectors
  limited by an organization ask before every use (n.a.); managed
  "auto mode off" applies to running sessions.

### TUI

- T1 key hints, T14 plan approval. The welcome logo and header are
  unchanged. Changelog fixes in fullscreen copy, long lists, tables inside
  lists and Indic text at the right edge: check sxh's renderer when those
  areas are touched.

### Mods (API surface)

Compared with [../mods/api-surface.md](../mods/api-surface.md) using the
declarations each version writes beside a loaded mod
([dts diffs](captures/cc-2.1.341/)): 25,845 → 25,853 lines for
`claude-code`, 6,044 → 6,073 for `claude-code-tools`, `claude-code-mcp`
identical.

| # | Change | sxh mods area |
|---|---|---|
| M1 | No new or removed `$` member, engine event, op event, `classic.*` event, render site or element. | — |
| M2 | `attribution.text`: the kinds `exemption` and `remedy` are no longer raised; only `commit` and `pr`. Its doc: "Composed for the Bash description, the commit skills and a PR's body" (the pre-ship mandate and commit gate are gone). | session, turn, model and agents |
| M3 | Settings read with several managed tiers: the `policy` read also holds `managedTiers` (highest first, `{ source, settings, personWritable? }`) and `administratorPolicy`; a hook that rewrites the answer covers these keys. | tools, commands and services (`$.settings`) |
| M4 | Layout: a fill element "takes the rows the rest leaves, so set no height on it", and "Each Box around it ignores `height`, `minHeight`, `position`, `flexWrap` and its other children's percentage heights." | TUI |
| M5 | Tool inputs/results (`claude-code-tools`): `pinned?: true` on several artifact inputs, `assets_undeclared?: true`, `backgroundTimeoutCutToMs` on Bash, `dates_notice`/`updated_at`, `hidden_parts`, quick-reply button rule; one `@internal` doc shortened. ToolSearch ordering doc drops "A Batch tool follows the tool it batches". | tools, commands and services |
| M6 | Model frame: effort "absent when it takes the session's, or its effort is fixed" (`lockedEffortLevel`); `$.http`: "the engine compresses it" (was "gzips"). | session, turn, model and agents; core runtime (`$.http`) |
| M7 | The type file's first line names the version: `// Written by Claude Code 2.1.341.` | core runtime (the copy sxh ships in `internal/bundledskills/skills/plugin-authoring/files/types/claude-code.d.ts`, which also carries the `claude-code-tools` declarations appended) |
| M8 | New built-in mod `buddy` (gated, see above). | TUI / owner question Q3 |

Hook budget, worker, scan grammar and CLI (`claude plugin validate`)
output: unchanged (validate output identical on the sample mod).

## Retarget list

Grouped for the people who act on it. **(wire)** marks what changes a
request that `tests/parity` compares.

### Mods area 1: core runtime

- Ship the 2.1.341 type declarations: regenerate
  `internal/bundledskills/skills/plugin-authoring/files/types/claude-code.d.ts`
  from a mod loaded by 2.1.341 (header `Written by Claude Code 2.1.341.`;
  M2-M7 doc changes; `claude-code-tools` additions). Goldens that pin the
  file follow.
- `$.http`: "compresses" (M6): only the doc unless sxh compresses bodies.

### Mods area 2: tools, commands and services

- `$.settings` policy read: `managedTiers`, `administratorPolicy` (M3).
- Tool-input/result fields of M5 where sxh's tools produce them
  (`backgroundTimeoutCutToMs` with W4).

### Mods area 3: session, turn, model and agents

- `attribution.text`: raise only `commit` and `pr` (M2).
- Effort on the model frame absent when locked (M6, with T3
  `lockedEffortLevel`).

### Mods area 4: protocol and daemon UI

- No protocol method or event change follows from 2.1.341. If T1-T6 add
  daemon-drawn dialogs (trust for another repository's worktree), document
  them in `docs/protocol/` and advertise them as usual.

### Mods area 5: TUI

- Fill/Box layout rule (M4).
- `buddy` built-in: only after the owner's answer (Q3).

### Non-mod parity work

- **(wire)** Compaction prompt W1, W2, W2b: `internal/history`
  (`summarize.go`, `summarize_partial.go`, `testdata/compact-prompt.txt`).
- **(wire)** Bash `run_in_background` description in `-p` (W4):
  `internal/tools/ccdefs/tools.json`; tool result `backgroundTimeoutCutToMs`.
- **(wire)** Auto-mode section sentence (W3): only if sxh gains auto mode.
- Parity harness: default `CLAUDE_BIN` and `-cc` to the 2.1.341 binary
  (`scripts/parity/run.sh`, `tests/parity/cmd/parity-run/main.go`,
  `tests/parity/intro.go`), `lastOnboardingVersion` in `tests/parity/run.go`,
  `findings.go` text; re-run it and refresh `known.json`. The binary is at
  `~/.local/share/claude-versions/2.1.341` of the agent account (install it beside
  the others in `/root/.local/share/claude/versions/` if the harness should
  find it there).
- Options and help: switch the tests that read
  `docs/cc-parity/cc-2.1.339-options.txt` (`cmd/sxh/ccoptions_test.go`,
  `internal/cli/automode_cc_test.go`, `internal/mcp/mcpcli/cc_options_test.go`,
  `internal/plugins/plugincli/cc_options_test.go`) to
  [cc-2.1.341-options.txt](cc-2.1.341-options.txt); add
  `--allow-account-switch` and the `--teleport` wording to sxh's help (T10,
  T11).
- TUI key hints lower case (T1), plan approval feedback (T14), trust dialog
  (T6).
- Tools: Read UTF-32 LE (T4); TaskCreate blank subject (T5, check live).
- Settings: `blockedMarketplaces` and `dialogExpiry` texts and matching (T2);
  `customHeadersHelper`, `lockedEffortLevel`, `sandbox.credentials.preset`
  (T3); top-level `defaultMode` (T15).
- Permissions: accept edits asks for `mv` (T12).
- Skills, commands, agents: 64 KB frontmatter limit (T13).
- `/code-review` with REVIEW.md: re-capture and update (T7).
- `/insights` chunk summarizer (T8).
- MCP OAuth callback port (T16); `-p` built-in command error output (T17);
  agents view retention (T18).

#### Status after wave 11 (branch `worktree-agent-w11`)

- **T6 done, as captured live** ([captures/cc-2.1.341/trust](captures/cc-2.1.341/trust/)).
  2.1.341 records trust for a repository (`projects[<repository root>]`,
  the main worktree's folder; for a bare repository the `*.git` folder). In
  a subfolder the dialog adds "This folder is part of the repository at:" /
  the root / "Saying yes trusts that whole repository, …" and the Yes label
  becomes "Yes, I trust this folder and its repository". The record covers
  the repository's linked worktrees elsewhere. A repository that holds the
  home folder says "This repository holds your home folder. …" and its Yes
  is kept. A folder trusted on its own, in an untrusted repository with
  skills or commands higher up, is asked again: "review what's in this
  repository first", the higher-up sentence, "No, continue without trusting
  the repository" (records nothing; asked at each start). Without
  higher-up skills or commands there is no dialog. Those skills load, but
  each shell expansion becomes "[shell command not run: this file is in
  <folder>, a folder this session does not trust. …]" (a text already in
  2.1.339). EnterWorktree with `path` to a worktree of an untrusted nested
  repository asks "Claude Code wants to use a worktree of: …" / "No, don't
  use it" / "Yes, trust this repository"; No interrupts the turn. sxh
  follows all of it (LAUNCH-24..26, feature `repository_trust`, the
  `WorktreeTrust` approval), with its own name in the texts. sxh keeps
  the record in its database and mirrors it into `~/.sxh.json`
  `projects[<root>]`.
- **T6 rows not seen live, so not followed yet:** the 2.1.341 bundle
  holds more trust-dialog pieces than the captures showed: "Yes lasts
  for this session only, and some plugins from that folder, with their
  hooks, might not load." (home folder with plugins), "An earlier Yes
  doesn't cover this folder, so Claude Code is asking again.", "No,
  continue without these permissions", and "Allow rules and added
  directories in .claude/settings.json won't apply in this session, …".
  Their conditions need a live capture each.
- **T15 follow-up done:** "Make auto mode your default permission mode?"
  before a user-settings default of manual, accept edits or plan mode
  (CONF-186, feature `auto_default_nudge`). A project's default does not
  ask; `bypassPermissions` has its own warning.
- **Kept as they are (owner decision, 2026-12-10):** the locked-effort
  text, which is sxh's own because the bundle has none for that case (T3
  `lockedEffortLevel`); and the MCP OAuth callback port range, which is
  inferred, not captured (T16).

## Open questions

| # | Question | How to settle |
|---|---|---|
| Q1 | The exact partial-compaction ("RECENT portion") prompt of 2.1.341 (W2b). | Capture a `/rewind` "summarize from here" on 2.1.341. |
| Q2 | Should sxh stop `-p --resume` of a session started with another API key, as 2.1.341 does for accounts (T10)? | Owner decision. |
| Q3 | The gated `buddy` built-in mod: follow it or record it as a deliberate difference? | Owner decision 2026-12-10: left out, a deliberate difference (docs/differences-from-cc.md; CMD-81). |
| Q4 | The main-session auto-memory section: its "Step 1 … frontmatter format" sentence is now assembled from pieces; is the text the same? | Capture an interactive session with auto memory on. |
| Q5 | What 2.1.341 does with a blank TaskCreate subject (T5), and the new trust-dialog rows (T6). | Settled live in wave 11 (see the status above). |
| Q6 | `--dangerously-skip-sandbox` is named for `claude remote-control --only-plugins` (n.a.); no root option. Nothing for sxh unless Remote Control is ever in scope. | — |
