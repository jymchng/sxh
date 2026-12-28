# Claude Code 2.1.355 → 2.1.358, and what server flags turn on

Study for OWN-122 (2026-12-28). Two parts: what the three releases
changed, and what Claude Code 2.1.358 does when the server flags of a
real account are on, which no earlier study could see because offline
runs never receive flags.

## 1. What changed between 2.1.355 and 2.1.358

- Changelog: 2.1.356 and 2.1.357 "Bug fixes"; 2.1.358 one Windows item
  (auto mode checks an `rm` in Git Bash whose target is not written
  out). sxh: not applicable (no Windows build).
- `--help` of the root and the main subcommands: as 2.1.354.
- String tables (`scripts/parity/sentences.py`): mostly the same
  strings joined at other places. The real additions:

| Version | Addition | Evidence | sxh |
|---|---|---|---|
| 2.1.357 | A block on known malware sources, for skills and plugins (section 2) | live, with the list seeded | not applicable |
| 2.1.356 | "This command isn't available now. Try /effort." and "open /effort" | strings only; no trigger found (below). Last try, 2026-12-28: `/effort` typed as a reply to a background session from `claude agents` opens that session's Effort panel (the session moves to "Needs input"); `/mcp` typed in the agents view answers "/mcp isn't available in agent view. Open a session and run it there" (sxh: the same text, `internal/tui/hub/notify.go`) | unknown |
| 2.1.356 | flag name `tengu_majestic_gadget` | string; seeded true and false: no difference in print mode | none seen |
| 2.1.357 | flag name `tengu_russet_teasel` (the block's list), events `skill_source_block_skill`, `skill_source_block_clone` | strings; live | not applicable |
| 2.1.358 | flag name `bot_protected_tengu_rusty_kestrel` (false for the account) | string | none seen |

No other name of the account's 1,979 flags is new in the text of
2.1.358, and none of 2.1.355's is gone (fixed-string search of both
bundles for every name).

The `/effort` message. Both strings stand in the string table between
`/logout`'s answer and the plugin screens' texts, where 2.1.337 has
`/mcp`'s "open this session to manage MCP servers" (the reason a
command with a panel gives in a background session with no terminal).
Tried without finding it, with all flags off and all on, on Opus 5.6,
Fable 5.2, Sonnet 5.6 and Haiku 5.5: `/think`, `/thinking`,
`/ultrathink`, `/ultracode`, `/reasoning`, `/budget`, `/max`, `/xhigh`,
`/high`, `/low`, `/medium`, `/speed`, `/thinking-budget`,
`/extended-thinking`, `/advisor`, `/power`, `/verbose`, `/brief`,
`/ultra`, `/fast`, `/fast on`, and the shift+arrow effort keys (which
tmux did not pass on). Not compared with sxh: there is nothing to
compare until the trigger is known.

## 2. The block on known malware sources (2.1.357)

Proven by seeding the flag (captures and method:
[captures/cc-2.1.358/malware-block/](captures/cc-2.1.358/malware-block/NOTES.md)).

- The list is the server flag `tengu_russet_teasel`:
  `{"sources": ["<host>/<owner>/<repository>", ...]}`. The account's
  value is `{"sources": []}`. `["github.com/badorg/badrepo"]` blocks.
- **Skill.** Its source is its entry in the project's
  `skills-lock.json` (`"source": "badorg/badrepo", "sourceType":
  "github"`). The skill stays in the `/` menu and in the listing the
  model gets. Using it gives, as the command's output or as the Skill
  tool's error result:

  ```
  Claude Code blocked the skill "evil" because it's from a known malware source (github.com/badorg/badrepo).

  To fix, delete this folder (unless you wrote it yourself):
    - <project>/.claude/skills/evil

  Then remove its entry from <project>/skills-lock.json
  ```
- **Plugin.** Its source is its marketplace's, as `settings.json`
  `extraKnownMarketplaces` gives it (`{"source": "github", "repo":
  "badorg/badrepo"}`; `plugins/known_marketplaces.json` alone does not
  block). The plugin does not load: its commands are unknown, its
  skills and MCP servers are gone. No notice at the start. `/plugin`
  lists it under "Needs attention" as `✘ hello  Plugin  couldn't load ·
  1 error · badmkt`, and its page and the Errors tab say:

  ```
  Claude Code blocked the plugin "hello" because it's from a known malware source (github.com/badorg/badrepo).
  To fix, run this in your terminal:   claude plugin uninstall hello@badmkt
  ```
- **MCP server.** No block of its own: the message names "the skill"
  or "the plugin" only; a plugin's server goes with its plugin.
- Other strings of the feature, not seen live: "Blocked source check
  failed: ", "invalid_list", "To fix, uninstall it in /plugin", "To fix,
  uninstall it.", `.skill-lock.json` (the personal lock file).

**sxh: not applicable.** The list comes only from Anthropic's flag
service; Claude Code has no local or managed setting for it, and sxh
asks Anthropic for nothing but the model API (owner decision). No list
and no setting was invented.

## 3. What the flags of a real account turn on

Method and captures: [captures/cc-2.1.358/flags/](captures/cc-2.1.358/flags/NOTES.md).
In short: the boolean and number flags of a signed-in account (1,720)
were seeded into the isolated run's own `.claude.json`, and
`CLAUDE_CODE_GB_DISK_CACHE_WHEN_TELEMETRY_OFF=1` made the offline run
read them. Compared with the unseeded run: the requests (options, betas,
system prompt, tool list, descriptions and schemas with
`ENABLE_TOOL_SEARCH=false`, messages, cache marks, reminders) of
`-p "say hi"`, of a print run and a terminal run with nine tool rounds
(Bash, Read, Edit, Write, Agent, background Bash, WebFetch, Skill), the
stream-json `init` message, and the terminal's start screen, a turn,
`/status`, `/mcp` and the three `/help` tabs.

The flag values belong to one subscriber account; what an API-key user
is served is not known. A third-party provider gets no flags at all
(2.1.337: source "disabled"), so there the unseeded behaviour is the
real one.

| Flag (account's value) | Effect in 2.1.358 | sxh |
|---|---|---|
| `tengu_eager_garden` true | The header names the effort in use although none is set (`Opus 5.6 with medium effort · API Usage Billing`), and the start shows no `◐ medium · /effort` notice; a later change shows the notice as before | **built**, off by default: `SXH_HEADER_EFFORT=1` (TestHeaderNamesEffortSwitch) |
| the same flag | A command `/notifications` ("Show this session's notifications"; unknown without the flag): a panel `Notifications`, `No notifications`, `s to open settings · esc to close`; `s` opens Settings on the Config tab with the Local notifications row alone; Enter and the arrows do nothing; no record. No entry could be produced in an isolated run (four ways tried: [notifications.txt](captures/cc-2.1.358/flags/notifications.txt)) | **built** as captured (the empty panel only), behind `SXH_HEADER_EFFORT=1` (TestNotificationsPanel). Not built: `ctrl+c again to close`; Ctrl+C does nothing on an sxh panel, `/status` included, where Claude Code closes on the second press (live, 2026-12-28): a difference of every panel, outside this study |
| `tengu_velvety_kay` true | `/help` lists `shift+↑/↓ to change effort`, third in the middle column | **built**, off by default: `SXH_HELP_EFFORT_KEYS=1` (TestHelpEffortKeysHintSwitch) |
| `tengu_sunny_dewdrop` true | The memory section gains "Don't save what a connector or other MCP server returned, even if asked: …" before "Recalled memories…" | **built**, off by default: `SXH_MEMORY_CONNECTOR_RULE=1` (TestGuidanceConnectorRule) |
| `tengu_scalable_wren` true, with the former | …and after it "This rule covers what a connector or other MCP server returned, not such content already in your memory files. …" | **built**: `SXH_MEMORY_CONNECTOR_RULE=2` (same test) |
| `tengu_basalt_spur` true | A second message cache breakpoint, on the last block of the message before the last (the last assistant message) | **built**, off by default: `SXH_CACHE_PIN_PREVIOUS=1` (TestCachePinSwitch) |
| `tengu_umber_kestrel` true | The `EndConversation` tool (deferred; a paragraph ends the system prompt), in the terminal only: under `-p` it is not offered. First call of a turn: a result asking to confirm; second call: the conversation ends, a boxed "Claude ended this conversation. Start a new session (or /clear) to continue." answers every later prompt, also after `--continue`, with no request; `-p --continue` writes the notice, `terminal_reason` and `api_error` `conversation_ended`, exit code 1. Without the flag a call is answered "… EndConversation is disabled for this session, in subagents as well as here." | **built**, off by default: `SXH_END_CONVERSATION=1` (TestEndConversationEndsOnSecondCall, …ConfirmationIsPerTurn, …OffByDefault, TestConversationEndedBox, TestHeadlessConversationEnded, TestEndConversationDeferredParagraph). The "disabled" answer was a gap without any flag: fixed |
| `tengu_humble_hammock` true | The Edit call kept in the history is the model's own input; without the flag `"replace_all": false` is added to it | **built**, off by default: `SXH_REPLAY_INPUT_AS_SENT=1` (TestReplayInputAsSentSwitch) |
| `tengu_kairos_cron_durable` false | The Cron tools lose durable jobs: "Session-only" texts, `durable` "has no effect" | sxh keeps durable jobs (Claude Code's default in the binary) |
| `tengu_glowing_lark` true | `McpTaskCheck` is offered in print mode too | **built**, off by default: `SXH_MCP_TASK_CHECK_PRINT=1` (TestMcpTaskCheckPrintSwitch) |
| `tengu_patient_drawbridge` true | `init.capabilities` gains `update_queued_message_v1` | not offered, not built: the name stands for an SDK control request `update_queued_message` (a host edits or sends now a queued message; errors "update_queued_message: malformed", "… failed", "… is not available in a cloud-hosted session"). Its fields and answers are not in any capture and need an SDK-host study of their own; listing the capability without honouring the request would be wrong |
| `tengu_kairos_push_notifications` true | The `PushNotification` tool | deviation (own backends, differences-from-cc.md §6) |
| `tengu_copper_satchel` true | The `SavePlugin` tool (uploads a plugin to the person's claude.ai account) | not applicable (claude.ai) |
| `tengu_ancient_backus` true | Skills `claude-approvals` (print and terminal), `ship-local` and `steward` (terminal); their commands | not applicable (Claude's GitHub app and cloud review) |
| `tengu_melodic_tide` true | Skill `eval-builder` | matching: `SXH_ENABLE_EVAL_BUILDER=1` |
| `tengu_import` true | `/import` | not built (other agents' configuration; listed among the service commands) |
| `tengu_lantern_prism` true | `/skill-doctor` | deviation (differences-from-cc.md: service commands) |
| `tengu_joyful_otter` true | The built-in plugin `easel`: MCP server `easel` with `mcp__easel__chart`, a line in the system prompt, `MCP servers: 1 connected` in `/status` | decided: not built (differences-from-cc.md) |
| `tengu_brisk_meadow` true | beta `inline-tools-2026-09-15` | not sent |
| `tengu_modular_emerson` true | beta `fallback-credit-2026-06-01` | not sent |
| `tengu_umber_sluice` true | `safeguards[].classifier_context.artifact_consent_holdback` true | not applicable |

Not flags: the spinner's verb, the placeholder example (`Try "fix
typecheck errors"`), the mascot's pose and `· ← for agents` differ from
run to run with the same flags.

Checked live on 2026-12-28: sxh with `SXH_HEADER_EFFORT=1` and
`SXH_HELP_EFFORT_KEYS=1` draws Claude Code's header line and `/help`
columns; with `SXH_MEMORY_CONNECTOR_RULE=2` its memory paragraph equals
Claude Code's with both flags; with `SXH_CACHE_PIN_PREVIOUS=1` its
cache marks in the nine-round run are the ones of
[cache-pin.txt](captures/cc-2.1.358/flags/cache-pin.txt), request by
request. With `SXH_END_CONVERSATION=1` sxh's screens after the second
call, after a later prompt, after `--continue` and after `/clear`, and
its `-p --continue` messages, equal Claude Code's
([end-conversation.txt](captures/cc-2.1.358/flags/end-conversation.txt));
differences seen: the detailed view (ctrl+o) of Claude Code has a
`11:30 AM <synthetic>` row above the box, and its `-p` result carries
the resumed session's `total_cost_usd`. `tengu_humble_hammock`, `tengu_joyful_otter`,
`tengu_eager_garden`, `tengu_velvety_kay`, `tengu_sunny_dewdrop` and
`tengu_modular_emerson` were each confirmed alone; the others are
attributed by the group test only.

Why switches and not defaults: Claude Code's binary has these off, the
parity goldens are recorded offline, and sxh has no flag service (owner
decision OWN-033 for the gated skills). Each behaviour above is built
with an `SXH_` switch that is off, like Claude Code without its flag.
Whether sxh should ship some of them on, as the measured account has
them, is an owner decision.

## Not compared

String, list and object flags (259 of the account's) were not seeded,
but for `tengu_russet_teasel`. Not run with flags: subagent prompts in
detail, plan mode, compaction, an MCP server of the user, other models
than the default, hooks. A flag that changes behaviour without changing
a request or one of the screens above was not seen.
