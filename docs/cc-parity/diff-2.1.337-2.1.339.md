# Claude Code 2.1.337 → 2.1.339: what changed

Part of the [Claude Code knowledge base](KNOWLEDGE.md). Made on 2026-12-08
(wave 1, "measure") from the two installed executables,
`/root/.local/share/claude/versions/2.1.337` and `.../2.1.339`. No API was
called and Claude Code was not run.

**Summary.** The text of 2.1.339 is almost the same as 2.1.337's. Every
2.1.337 sentence that sxh copies (system prompts, reminders, tool
descriptions and schemas, compaction prompts, notices, /code-review
templates) is still present, word for word, in 2.1.339. The changes found
are a handful of new texts, mostly in Anthropic-only features. Three of
them touch sxh: the /code-review description, the interjection note, and a
settings-discovery sentence (see "Changes that touch sxh").

## How the comparison was made

The 2.1.339 executable is packaged differently from 2.1.337, and the
extraction in [KNOWLEDGE.md](KNOWLEDGE.md#extracting-the-bundle) does not
work on it:

- 2.1.337 (428 MB) holds the JavaScript source twice as plain text
  (`// @bun @bytecode`, `// Version: 2.1.337`).
- 2.1.339 (295 MB) holds **no JavaScript source**: only bytecode and a
  deduplicated string table at file offsets 98.4 MB to 112.7 MB. Strings
  are stored back to back with no separator, Latin-1 when they fit and
  UTF-16LE otherwise (any string with `—`, `·`, `→` or `⏺` is UTF-16).
  Function bodies, numbers and the order of object keys are gone.

So the comparison is a comparison of **strings**, as the knowledge base
recommends ("anchor on strings, never on names"):

1. The 2.1.339 region was decoded twice, as Latin-1 and as UTF-16LE (both
   byte alignments), into one searchable text (53 MB).
2. Every string literal of the 2.1.337 bundle (45,276 literals) was
   searched in it: 32,193 are present. Of the 13,083 absent, almost all are
   artefacts of the literal scanner (code swallowed by a regular
   expression or a template); after removing those and re-checking
   sentence by sentence, about 160 user-visible texts remain absent; they
   are listed under "Removed".
3. **What sxh copies.** 13,900 text segments embedded in sxh (every Go
   string of 24+ characters, `internal/tools/ccdefs/*.json`,
   `internal/ccprompt/testdata/*.txt`, shipped skill and agent markdown)
   were searched in both versions: 1,868 segments are 2.1.337 text and all
   of them are in 2.1.339 except one (`Proxy-Authorization: Basic`, a header
   name 2.1.339 builds differently). The same check on the 1,631 lines of
   the 2.1.337 captures in [captures/prompts/](captures/prompts/) (main,
   subagent, skill, plan-mode, ToolSearch, compaction requests) found no
   2.1.337 line missing from 2.1.339.
4. **New in 2.1.339.** Every 12-byte window of the 2.1.339 text was looked
   up in all the 2.1.337 executable's text (bundle, every UTF-8 and UTF-16
   run of the binary, decoded literals, identifiers). What no window covers
   is new: 35,683 fragments (630 KB) in the Latin-1 view, 576 (42 KB) in
   the UTF-16 view, nearly all identifier soup, regular expressions, bundled
   library code and bundled skill files. The few hundred prose fragments
   were read one by one, and each finding below was checked again by
   searching the whole sentence in both versions.

Limits, stated plainly:

- **Numbers are not compared.** Compaction thresholds, output limits,
  timeouts and other numeric constants live in bytecode, not in the string
  table. Their user-visible texts (`Auto will now compact near {size}
  tokens instead of 1M`, the output-limit recovery texts, `CLAUDE_CODE_MAX_RETRIES`)
  are unchanged; whether the numbers behind them changed cannot be told
  from strings. A capture (or a 2.1.339 build with source) is needed.
- **Feature-gate defaults are not compared** for the same reason; only the
  gate names are (`tengu_*`, below).
- **Small rewordings** that reuse long phrases of 2.1.337 can hide under
  the 12-byte windows. The check in step 3 covers this for every text sxh
  copies, which is what matters for parity.
- The 2.1.339 string table embeds the 2.1.337 release notes (`## 2.1.337`,
  "Added `/plugin install <git address>`…"), not notes for 2.1.338 or
  2.1.339.

Scripts and intermediate files (scratch, not kept):
`/tmp/claude-0/s/246201887044/scratchpad/bundle339/` and `.../tools/`
(`lits.py` literal scanner, `gofind` substring finder, `gokg` k-gram
residue).

## Changes that touch sxh

| # | Area | 2.1.337 | 2.1.339 | sxh | Change needed |
|---|---|---|---|---|---|
| 1 | /code-review description (bundled skill listing) | "…cleanups where the model's recipe covers them; see /simplify) at the effort level given first…" | "…see /simplify; **On Opus 5.5 and Fable, at every level but max, nits and bugs that predate the change are left out unless you pass --include-nits or --include-pre-existing.**) at the effort level given first, before any target ( … (requires claude.ai account access); ultra: deep multi-agent review in the cloud" | `internal/codereview/codereview.go` `Description` (2.1.337 text, golden in `internal/extensions/module/bundled_e2e_test.go`, `internal/tui/app/codereview_test.go`) | Yes: add the `--include-nits` / `--include-pre-existing` flags and their filtering (by model), update the description and goldens. S–M. |
| 2 | /code-review recipe: second look | (absent) | "Start with the files and hunks that no finding touches… At each hunk, answer these questions before you go on…: Who calls this, or reads what it writes…? What is left behind when a step here fails or stops half way? What does it do with an odd value: empty, missing, zero, repeated, very long, or in another format? Which other place had to change in the same way, and did it? If it leans on a tool, a library or a file format, what does that really do with this input? An answer that you cannot back with code you have opened is a reason to open more, not to move on. A new finding needs a concrete failure scenario and a `severity`…" | `internal/codereview/templates.go` (2.1.337 recipe) | Yes: add the second-look pass to the templates (copy the text). S. |
| 3 | Message typed while the model works, answered by the app | (absent) | "The user sent a message while you were working. It comes with this note, and the app already answered it in your voice. Treat the reply as said, so do not repeat it. Act on the message if it asks for something, and answer anything that the reply did not cover. Come back to the reply only to correct it or to add what it could not know." | No counterpart (sxh queues mid-turn messages, [midturn-queue.md](midturn-queue.md); no app-side reply) | Probably none: it goes with an app-side quick reply (desktop/IDE). Verify with a capture before deciding. |
| 4 | Settings discovery (from the `attributionProject` description) | "…for runs in a folder nobody has trusted, such as CI, use CLAUDE_CODE_ATTRIBUTION_PROJECT. Behind a Claude apps gateway…" | adds "**In a git repository, files in folders above the starting folder, up to the root, can count too, nearest first, unless Claude Code can't confirm that they are safe to read.**" | sxh reads `<cwd>/.claude/settings*.json` only (internal/settings; [knowledge/09](knowledge/09-settings-and-configuration.md)) | Needs a live check: if 2.1.339 merges `.claude/settings.json` from ancestor folders inside a repository, sxh must do the same (M). Only this one sentence says so. |
| 5 | /usage for API-key or third-party sessions | (absent) | "Approximate · sessions on this machine only · shares overlap" above the "Last 7d" / "Top MCP servers" / "Top plugins" / "Top subagents" / "Top skills" rows (those rows existed in 2.1.337 for the server-side report) | sxh /usage: SESS-* rows, wave 2 "usage and sessions" | Yes, for the wave-2 usage agent: a local approximate breakdown by MCP server, plugin, subagent and skill over the last 7 days, labelled as approximate. M. |
| 6 | Hook commands written in Python | (absent) | `CLAUDE_HOOK_GATE_SCRIPT`, `CLAUDE_HOOK_GATE_IMPORTS`, `CLAUDE_HOOK_GATE_BEFORE` and a `def _claude_gate():` sitecustomize shim that drops the script's own folder from `sys.path` and checks imports | Hooks run commands directly (internal/hooks) | No for parity of behaviour visible to users (it is import hardening for hook scripts); note for the hooks agent. |
| 7 | Package-manager redirects in the sandbox | (absent) | `CLAUDE_PACKAGE_INDEX_URL`, `CLAUDE_CONDA_CHANNEL_ALIAS`, `ENABLE_USER_SITE`, `ENABLE_NETWORK`, `CLAUDE_RUNNER_DENY_READ_FILE`, `..._IN_SANDBOX`, `..._REAL_FILE` | sxh sandbox ([../protocol/sandbox.md](../protocol/sandbox.md)) has none | Not now: cloud/runner environment variables. Record in [knowledge/16-env-vars.md](knowledge/16-env-vars.md) when the sandbox is revisited. |
| 8 | Model picker legacy rows | "Opus 4.7", "Opus 4.8" rows | "Opus 4.7 · Legacy", "Opus 4.8 · Legacy" | sxh model list comes from providers (owner decision §1 of [differences-from-cc.md](../differences-from-cc.md)) | No. |

Rows 1 and 2, checked live on 2026-12-09 (`claude` 2.1.339 against a
local stand-in for the Messages API, isolated configuration,
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`): with no answer from
Anthropic's server the description and the argument hint are the 2.1.337
ones, the review prompts are the 2.1.337 prompts byte for byte (40
captures, `internal/codereview/testdata/captures-2.1.339.json`), a forked
review makes one request and its result keeps `nit` and `pre_existing`
findings. Both rows are server-switched and off by default. Only the
parsing shows: `--include-nits` and `--include-pre-existing` are taken
out of the review target, which sxh now does too.

Everything else sxh copies is unchanged: the main system prompt
(`internal/ccprompt/testdata/main-interactive.txt`), the subagent prompts,
the title/name prompts, the compaction and partial-compaction prompts
(`internal/history/summarize*.go`), the output-limit recovery texts, the
background-task notification wrapper, the worktree and stash notices,
every tool description and parameter description in
`internal/tools/ccdefs/tools.json` and `cloudtools.json`
(Monitor, ScheduleWakeup, ToolSearch, WebFetch, WebSearch, AskUserQuestion
preview text, Read's `[Truncated: PARTIAL view —` marker…), the agent
memory prompt and the memory index texts, the Workflow meta and size
texts, the messaging frame, and the settings descriptions sxh shows.

## Area by area

### System prompt pieces and reminders

- No sentence of the 2.1.337 main, subagent, plan-mode, skill, ToolSearch
  or compaction requests is missing from 2.1.339 (step 3 above).
- New: the interjection note (#3 above).
- Removed (Anthropic features): the "Claude Tag connector writes" section
  ("This is a Claude Tag session: its users work with it from Slack…"), the
  image-safety reminder ("This session has a safety setting for images…",
  "Image decoding is turned off in this session for safety…"). sxh has none of
  them.

### Tools (descriptions and schemas)

- Every description and schema description in `internal/tools/ccdefs/`
  is present verbatim in 2.1.339. No tool name of the 2.1.337 default set
  (Agent, AskUserQuestion, Bash, Edit, ListAgents, Read, ReportFindings,
  ScheduleWakeup, Skill, ToolSearch, Workflow, Write; the deferred and
  opt-in tools) is missing.
- New tool texts are for Anthropic-only tools: computer use gains
  per-application actions ("app_key presses keys such as return, escape,
  tab and the arrow keys in one window of a granted application",
  "app_scroll scrolls up and down in one window…", "app_drag presses at one
  point and releases at another…"). Not applicable to sxh.
- Removed: the two Claude Design tool descriptions ("Work with Claude Design
  (claude.ai/design) — a collaborative canvas…", "Work with standalone
  Claude Design projects (claude.ai/design/p/<id>)…") and "The user sees
  each file as a card, so say what it is in your reply. Set `display` only
  for a BMP, TIFF, HEIC, HEIF or AVIF picture…". sxh offers none of them
  (checked: no match in `internal/`).

### Slash commands

- All 100 command names of 2.1.337 with a literal `{type, name,
  description}` entry are present in 2.1.339, with the same descriptions,
  except: `/remote-control` (`rc`) and `/daemon` lose "Manage background
  services and routines"; 2.1.339 has "Manage the background service".
  sxh: `/remote-control` is not applicable (owner decision, §6 of
  [differences-from-cc.md](../differences-from-cc.md)); sxh-daemon has no
  `/daemon` command. No change.
- `/code-review`: see #1 and #2.
- `/voice` gains calls: "off, call, hangup, mute, or unmute", "Run /voice
  call to retry.", "Already on a call. Run /voice hangup…", "Call ended.".
  sxh: voice is not applicable (COMP-26 n.a.).
- `claude approvals eval` (the claude-approvals skill's classifier eval:
  "eval find <name> --resolve <PR number, commit or FIRST..LAST>", "init
  <classifier>", "show <classifier> [names...]", "[Apply and rerun] [Change
  it] [Not now]"). Anthropic GitHub-app feature; not applicable.

### Settings keys and schema text

- All 164 settings keys with a `.describe()` text in 2.1.337 are present in
  2.1.339. Two descriptions changed:
  - `attributionProject`: adds the ancestor-folder sentence (#4).
  - `sshHostCommands`: "On Windows, the program must be a full path…"
    becomes "On Windows, **a program that is not a name on PATH** must be a
    full path…". Claude Desktop only; sxh: not applicable.

### Environment variables

- New in 2.1.339 (absent from every text of the 2.1.337 executable):
  `CLAUDE_HOOK_GATE_SCRIPT`, `CLAUDE_HOOK_GATE_IMPORTS`,
  `CLAUDE_HOOK_GATE_BEFORE` (#6), `CLAUDE_PACKAGE_INDEX_URL`,
  `CLAUDE_CONDA_CHANNEL_ALIAS`, `ENABLE_USER_SITE`, `ENABLE_NETWORK`,
  `CLAUDE_RUNNER_DENY_READ_FILE`, `CLAUDE_RUNNER_DENY_READ_IN_SANDBOX`,
  `CLAUDE_RUNNER_DENY_READ_REAL_FILE` (#7).
- No longer present: `CLAUDE_CODE_AUTO_MODE_CLASSIFY_ASK_USER_QUESTION`
  (2.1.337 read it in the auto-mode check of AskUserQuestion; the
  `classifyAskUserQuestion` key is gone too),
  `CLAUDE_CODE_I_ACCEPT_CROSS_ORG_DATA_RISK`, `CLAUDE_CODE_ARTIFACT_FD`,
  `CLAUDE_RUNNER_NO_UPDATE`, `ENABLE_STUB_TOOLS`, the `CLAUDE_AI_*_SCOPE`
  constants and the `CLAUDE_IN_CHROME_*` constants. None is read by sxh
  (`git grep` on `internal/`: no match).
- Unchanged: every variable listed in [knowledge/16-env-vars.md](knowledge/16-env-vars.md)
  that 2.1.337 had (`CLAUDE_CODE_MAX_RETRIES`, `API_TIMEOUT_MS`,
  `CLAUDE_CODE_STOP_HOOK_BLOCK_CAP`, `CLAUDE_CODE_AUTO_COMPACT_WINDOW`, the
  proxy variables, …) is still present by name.

### Hook events

- The 35 event names of 2.1.337 and their `summary`/`description` texts
  (`Before a skill's inline shell command runs`, `While assistant message
  text is displayed`, …) are all present in 2.1.339. No new event name was
  found.
- New hook-related texts: "UserPromptSubmit hooks cancelled (interrupted
  while a hook ran)" existed already; new are the Python hook gate (#6) and
  several SDK-host texts about `permissionDecision 'ask'` worded by the host
  (`host_worded_asks`, "Beside permissionDecision 'ask' it words that ask;
  send it so only when the initialize response carried host_worded_asks").
  SDK-host only; sxh: none needed.

### Permission and mode texts

- The six mode labels, the auto-mode texts ("Auto mode is now Claude Code's
  default permission mode.", "auto mode handles these prompts for you", the
  classifier failure texts) are unchanged.
- Removed: the `ANTHROPIC_PROFILE` sign-in notices ("ANTHROPIC_PROFILE is
  set, so Claude Code won't use a Claude account sign-in…"). Not applicable
  to sxh.
- Removed: the `classifyAskUserQuestion` setting path and the
  `CLAUDE_CODE_AUTO_MODE_CLASSIFY_ASK_USER_QUESTION` variable (2.1.337:
  AskUserQuestion went through the auto-mode classifier unless one of them
  turned it off). What 2.1.339 does with AskUserQuestion in auto mode
  cannot be read from strings; check live. sxh: see
  [knowledge/04](knowledge/04-permissions-and-modes.md).
- New SDK field text: "@internal True when current_permission_mode is auto
  because no settings source configured a mode and the gated auto default
  applied. IDE hosts only; drives the one-time "auto mode is now the
  default" disclosure." IDE-host only.

### Compaction and output limits

- Texts unchanged: the summary prompts, the partial-compaction prompts,
  "Output token limit hit. Resume directly — no apology, no recap of what
  you were doing.", the autocompact offer ("Auto will now compact near
  {size} tokens instead of 1M…", "Autocompact now defaults to {size}
  tokens").
- Numbers: not comparable (see Limits).

### Feature gates

- `tengu_*` names: about 130 names of 2.1.337 are not found in 2.1.339 and
  about 140 are new (counts after removing names glued to the next string;
  a few may still be fragments). Their defaults are in bytecode and cannot
  be read. sxh does not read Claude Code's gates (it has its own settings),
  so no change follows; the list is in the scratch file `sets.json`.

### TUI strings

- New keybinding action descriptions for Anthropic UI features: plugin
  panels ("show next plugin panel", "widen / heighten plugin panel",
  "close plugin panel", "focus plugin buttons, inputs and selects") and
  voice calls ("send voice call", "mute/unmute voice call"), plus "next
  option", "next field", "previous field", "page up", "page down" for mod
  forms. sxh: plugin UI mods are EXT-20 (gap, owner decision pending);
  voice is n.a.
- Model picker: "· Legacy" rows (#8).
- Removed (Anthropic plans): the lower-priority mode texts ("Continue now
  at lower priority", "Working at lower priority · waiting for capacity",
  "You've used this week's lower-priority allowance"), Remote Control
  restart texts ("To use Remote Control, quit Claude Code and start it
  again with "). New: "@internal Never true: a default no longer turns
  Remote Control on", "Manage the background service". Not applicable.

## What to do

- Wave 2/3: items #1, #2 (code review, one small agent or the agent that
  owns `internal/codereview`), #5 (usage agent), and a live check of #4
  (settings in ancestor folders) by the agent that owns `internal/settings`.
  They are listed in [remaining.md](remaining.md#claude-code-2139-changes).
- When a 2.1.339 capture is possible, capture one interactive session as in
  [KNOWLEDGE.md](KNOWLEDGE.md#capturing-what-claude-code-sends) and diff it
  with `captures/prompts/`: this is the only way to compare numbers, gate
  defaults and the order of reminders.
