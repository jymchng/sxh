# Permission prompts of Claude Code 2.1.339

What the permission prompts of Claude Code 2.1.339 show and what their
answers do, measured on the live binary (an isolated `CLAUDE_CONFIG_DIR`,
a local gateway, tmux captures, the session's JSONL, and the
`permission_suggestions` a `PermissionRequest` hook receives), and where
sxh implements each point. sxh writes "sxh" where Claude Code writes
"Claude", and `.sxh/settings.local.json` where it writes
`.claude/settings.local.json`.

## Answers

The daemon builds the answers (`internal/permissions/grantoptions.go`) and
sends them in `grant_options`, in the order shown; the TUI draws them as
they come (`internal/tui/dialogs/permission.go`).

| Request | Answers after `1. Yes` | What the answer does |
|---|---|---|
| Shell command (`make zz`) | `2. Yes, and don’t ask again for: make zz *` | writes `Bash(make zz *)` to `permissions.allow` of the local settings file (JSONL: `source: "user_permanent"`) |
| Compound shell command | `2. Yes, and don't ask again for <A> and <B> commands in <cwd>` | one rule per part |
| Shell command with a variable, a shell or a wrapper (`bash`, `sudo`, `env`, `xargs` …) | no rule for a variable; the whole command for a wrapper | — |
| Shell command reading outside the working directories | `Yes, allow reading from <dir> from this project` | a `Read` rule on the directory for the session |
| Shell command writing outside | `Yes, and always allow access to <dir> from this project` | adds the directory to the working directories |
| Shell command, auto mode available | `Yes, and switch to auto mode` (second line `auto mode handles these prompts for you`) | switches the mode |
| File edit (`Do you want to make this edit to a.txt?`) | `2. Yes, and switch to accept edits (auto-approve file edits and common file commands) for this session (shift+tab)` | switches to accept edits; outside the working directories the same answer also adds the directory |
| Read outside | `Yes, allow reading from <dir> during this session` | a session rule |
| `WebFetch` | `2. Yes, and don't ask again for <host>` | writes `WebFetch(domain:<host>)` to the local settings file |
| `WebSearch`, `Agent`, an MCP tool, any other tool | `2. Yes, and don't ask again for <name> commands in <cwd>` | writes the tool's name to the local settings file |

The last answer is `No`; for `WebFetch` it is `No, and tell Claude what to
do differently`. A request on a protected path and a high-risk command
offer `Yes` and `No` only (sxh's floor). An edit in the project's
`.claude` folder or in `~/.claude` offers `Yes, and allow Claude to edit
files in this project's .claude folder for this session` (`… in its
~/.claude folder …`; a session rule `Edit(/.claude/**)`, bundle value
`yes-claude-folder`); sxh offers it for `.sxh` and `~/.sxh`. The local answer is not offered
in an untrusted workspace or with the local settings turned off.

## Layouts

- Shell: the title `Bash command`, the command between dashed rules, the
  description, `Do you want to proceed?`. No reason line for the default
  question.
- `WebFetch`: title `Fetch`, `Claude wants to fetch content from <host>`,
  `url:` and `prompt:` between dashed rules, the question `Do you want to
  allow Claude to fetch this content?`.
- `WebSearch`: title `Tool use`, a bar and `Claude wants to search the
  web for: <query>`, then `Web Search("<query>")`.
- `Agent`: title `Tool use`, a bar and `Launch a new agent`, then
  `Agent(<description>)`.
- MCP tool: title `Tool use`, bold `<server> — <title>:` with a grey
  ` (MCP)`, the arguments (`text: "hi3"`), then the About block: italic
  `About the`, the bold name, italic `Tool:`, and the tool's description
  in grey italics behind a dim bar. The daemon sends the name and the
  description as `about` (`internal/tools/about.go`,
  `internal/extensions/module/mcp_about.go`).

## Keys and the amend field

- Key row: `Tab to amend · Esc to cancel`; `Enter to confirm · Esc to
  cancel` where no answer takes a note (`WebFetch`, the empty plan).
- Tab on `Yes` turns it into `Yes, and tell Claude what to do next`, on
  `No` into `No, and tell Claude what to do differently`, with the text
  field on the option; the key row is then `Esc to cancel`. Moving to
  another answer with the arrows drops the field. Esc cancels the prompt.
- With background agents running the key row names the keys that stop
  them (`<keys> twice to stop background agents`).

## Plan mode

- `ExitPlanMode` without a plan: bold `Exit plan mode?`, `Claude wants to
  exit plan mode`, `1. Yes, and switch to default (ask each time) for
  this session`, `2. No`, `Enter to confirm · Esc to cancel`; accepting
  shows `Exited plan mode` and the mode is manual
  (`internal/tui/dialogs/plan.go`).
- The long mode names (`default (ask each time)`) appear only in such
  consent rows.
- In a session started with bypass permissions, plan mode shows `Session
  was started with bypass permissions, so plan mode won't ask before most
  edits or commands. Start a new session without bypass permissions for
  prompts in plan mode.` and does not ask. sxh offers bypass in every
  session's mode cycle (owner decision 2026-12-08), so "started with"
  is: the session started in or entered bypass
  (`permission_bypass_started`); plan mode still denies writes there.

## Transcript rows

A `tool_result` row carries `permissionDecision`:
`{decision: "accept", source: "config"}` (with `reasonType: "mode"` or
`"rule"` and `ruleSource`) for a call the policy allowed,
`{decision: "accept", source: "user_temporary", grantScope: "once" |
"session", reasonCode: "unknown"}` for `Yes`,
`{decision: "accept", source: "user_permanent", reasonCode:
"bashMiss:no-rule-match"}` for the answer written to the settings file.
A refused call has `toolUseResult: "User rejected tool use"`,
`toolDenialKind: "user-rejected"`, `toolDenialBeforeRun: true`, followed
by a user row `[Request interrupted by user for tool use]` with
`rowSource: "harness"` (`internal/homestore/transcript.go`).

## Auto mode classifier

- The session's model: stage 1 with `max_tokens` 2112, stage 2 with
  10240. A dedicated classifier model: stage 1 with `max_tokens` 64 and
  `thinking: {type: "disabled"}` (`internal/application/automode.go`).
- A call blocked because the classifier gave no verdict counts once per
  assistant message towards the run of blocks, and the count is taken
  back when the same call (tool and input) later gets a verdict or is
  allowed (the bundle's `lastRewriteMessageId`, `lastRewriteFingerprint`,
  `rewriteDenials`; limits 3 in a row, 20 in total):
  `internal/permissions/automode.go`.

## The unknown-model warning

`Model "<id>" isn't recognized · context assumed to be <n> tokens ·
update Claude Code, or see the docs` (`internal/tui/app/cmd_model.go`;
the daemon sends the assumed window as `assumed_context_window`).
