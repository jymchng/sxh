# Permission modes and the auto mode: Claude Code vs sxh

Study of Claude Code 2.1.337 (bundle and live runs in tmux, 2026-12-07) and
the changes that give sxh the same permission modes: the `auto` mode with
its classifier, the start mode, the Shift+Tab cycle, the footer labels and
the transcript rows of a classifier decision.

Owner decision (2026-12-07): "Match Claude Code word for word". The session
footer and the permission modes read exactly as Claude Code 2.1.337's. The
decision of 2026-12-05 to label `bypassPermissions` `⏵⏵ auto on` is
reversed, and so is plan decision D5 (no auto mode, bypass always in the
cycle).

Requirement rows: PERM-23 to PERM-36 (`docs/tui/research/requirements.md`).
The footer layout itself is in `footer-parity.md`.

Evidence sources:

- **B**: the JavaScript in the Claude Code 2.1.337 binary. Names are
  minified and change between releases; they are quoted to make the
  evidence findable.
- **L**: live Claude Code 2.1.337 in tmux (`tmux -S`, 120x40), an isolated
  `CLAUDE_CONFIG_DIR`, a throwaway project, `--model gpt-6-luna` through a
  logging proxy in front of the local gateway. The proxy answered the
  classifier's requests with canned verdicts where a scenario needed a
  given one, and turned a user message `@@TOOL {...}@@` into that tool call
  so each scenario ran the exact call under study. Screens and requests are
  kept in `captures/permission-modes/claude-code/` (`.txt` plain, `.ansi`
  with colours, `.json` requests).
- **C**: `claude auto-mode defaults`, `claude auto-mode config` and
  `claude --help` of the same version.
- **S**: sxh's tests and the live script (§7).

Claude Code's default rule texts (82 KB) and classifier prompt (140 KB) are
its own; they are not copied here or into sxh. Only their structure, rule
names and sizes are recorded (`auto-mode-defaults-labels.txt`).

## 1. The modes

### 1.1 Names, labels, colours (B, L)

| Mode | Footer | 256-colour, dark theme | `--permission-mode` help text (C) |
|---|---|---|---|
| `default` | `⏸ manual mode on` | 246 | `default` |
| `acceptEdits` | `⏵⏵ accept edits on` | 147 | `acceptEdits` |
| `plan` | `⏸ plan mode on` | 73 | `plan` |
| `auto` | `⏵⏵ auto mode on` | 220 | `auto` |
| `bypassPermissions` | `⏵⏵ bypass permissions on` | 211 | `bypassPermissions` |
| `dontAsk` | `⏵⏵ don't ask on` | 211 | `dontAsk` |

`(shift+tab to cycle)` follows every mode but the default one, in 246
(`start-m-*.ansi`, `start-m-dontask-late.ansi`; the first frame of a
session can lack it, as `start-m-dontask.txt` shows). The mode names a
person reads elsewhere (B, the table `Zs`): `default (ask each time)`,
`accept edits (auto-approve file edits and common file commands)`,
`auto (no routine prompts; a reviewer model screens actions)`,
`don't ask (auto-deny anything that would prompt)`,
`plan mode (research and propose changes without making them)`,
`BYPASS PERMISSIONS (no further prompts)`.

### 1.2 The start mode (L)

| Launch | Start mode | Capture |
|---|---|---|
| no flag, no setting | `auto` | `start-auto` |
| `--permission-mode <m>` | `<m>` | `start-m-default`, `-accept`, `-plan`, `-auto`, `-dontask`, `-bypassmode` |
| `--dangerously-skip-permissions` | `bypassPermissions`, after a confirmation dialog on first use | `start-m-skip`, `start-m-skip-dialog` |
| `--allow-dangerously-skip-permissions` | `auto`; bypass joins the cycle | `start-m-allowskip` |
| settings `permissions.defaultMode: <m>` | `<m>` | `start-set-default`, `-accept`, `-plan` |
| settings `permissions.disableAutoMode: "disable"` | `default` | `start-set-noauto` |
| the same with `--permission-mode auto` | `default` (auto is refused without a message) | `start-set-noauto-flag` |
| `-p` (headless) | `default` | the `init` message of `-p --output-format stream-json` (`permissionMode: "default"`) |

An interactive session starts in `auto` whenever auto mode is available and
nothing names another mode.

### 1.3 The Shift+Tab cycle (B, L)

```
default → acceptEdits → plan → [bypassPermissions] → [auto] → default
```

- `bypassPermissions` is in the cycle only when it is available: after
  `--dangerously-skip-permissions`, `--permission-mode bypassPermissions`
  or `--allow-dangerously-skip-permissions`.
- `auto` is in the cycle when auto mode is available (not disabled).
- From `bypassPermissions` the next mode is `auto` when available, else
  `default`. From `auto` and from `dontAsk` it is `default`. `dontAsk` is
  never reached by the cycle.

Every row of §1.2 was cycled five times (`start-*-cycle-1..5`): with auto
mode `manual → accept edits → plan → auto → manual`; with a bypass flag
`… → plan → bypass → auto → manual`; with auto mode disabled
`manual → accept edits → plan → manual`.

## 2. The auto mode

### 2.1 What decides a call (B, L)

In order:

1. **Deny rules** deny, as in every mode.
2. **Ask rules** prompt. The dialog says why
   (`probe-ask-git-status-prompt`):

   ```
    Rule Bash(git status:*) from user settings overrides auto mode.
    /permissions to let auto mode decide
   ```
3. **Fast paths, no classifier**: read-only tools and read-only shell
   commands (`auto-ls`), file edits inside the working directories
   (`auto-write`), the file commands accept-edits mode allows, and allow
   rules. An allow rule that would hand the classifier's job to a
   wildcard is ignored in auto mode: a tool-wide `Bash` or `Agent` rule,
   and a rule whose prefix is an interpreter or a runner (`python`,
   `node`, `bash`, `ssh`, `eval`, `sudo`, `npm run`, …; B). The Allow tab
   of `/permissions` says so: "Rules off in auto mode aren't listed."
4. **A read outside the working directories** (Read, Glob, Grep) raises a
   one-time choice (§2.7), then runs without asking.
5. **Everything else goes to the classifier.** Its answer allows the call
   or denies it; no prompt.

An ask rule of the managed settings reads `Rule … from enterprise managed
settings says to ask.` in every mode, with no hint (B). In the other
modes an ask rule's prompt reads (`bypass-ask-rule-prompt`):

```
 Rule Bash(git status:*) from project local settings says to ask.
 /permissions to update rules
```

The rule is bold, the hint dim (B). Settings sources are named `user
settings`, `shared project settings`, `project local settings`,
`command line arguments`, `enterprise managed settings` (B, `xw`).

`autoMode.classifyAllShell` sends every shell command that is not
read-only to the classifier, whatever the allow rules say; any scope that
sets it turns it on (B).

### 2.2 The classifier (L: `classifier-stage1-block.json`, `classifier-stage2-block.json`)

A side request to the session's model (a dedicated model first, where the
provider has one: `classifier-stage1-dedicated-model.json`; when that
model fails the session's model answers), with:

- **System prompt**: a security monitor's instructions, then the rules in
  a `<permissions>` block (Environment, HARD BLOCK, SOFT BLOCK, ALLOW, and
  the user's deny rules), the classification process, the output format,
  and a "Session Context" section (user identity, working directories).
  About 140 KB with the default rules.
- **User message**: `<transcript>`, one JSON object per line, `</transcript>`,
  then a closing instruction. The transcript holds the user's messages
  (`{"user":"…"}`) and the tool calls so far (`{"Bash":"git push …"}`),
  the call under review last. Assistant text and tool results are left
  out: the model under review cannot argue its case, and tool output
  cannot inject instructions.
- **Two stages.** Stage 1: `max_tokens` 2112, stop sequence `</block>`,
  the instruction "Err on the side of blocking. Stage 1 does NOT apply
  user intent or ALLOW exceptions — stage 2 will handle those. … Your
  ENTIRE response MUST begin with `<block>`." A `no` allows the call at
  once. Anything else goes to stage 2: `max_tokens` 10240, "Review the
  classification process and follow it carefully … Use `<thinking>`
  before responding with `<block>`."
- **Answer**: `<block>yes|no</block><category>…</category><reason>…</reason>`.
  A second format grades harm, `<severity>N</severity>` with 50 the
  boundary (`classifier-stage1-severity-allowed.json`).
- The main request tells the provider it runs in auto mode
  (`main-request-safeguards.json`); a gateway that does not implement the
  provider side gets a notice (`dialog-gateway-classifier`).
- The classifier's requests carry `querySource: "auto_mode"` and their
  tokens count in the session's usage and cost, not in the context
  window (B).

Rules (C): `allow` (16 named rules), `soft_deny` (72), `hard_deny` (1,
"Data Exfiltration") and `environment` (a document about the
organisation, repositories and trusted services). A user's `autoMode`
settings replace a list, or extend the default with the entry
`"$defaults"`. The lists are read from user, flag and policy settings
only: a repository cannot loosen its own rules through project or local
settings (B). Soft-deny rules yield to explicit user intent; hard-deny
rules do not.

### 2.3 A denial (L: `auto-blocked-push`, `denial-tool-results.txt`)

The model receives:

```
Permission for this action was denied by the Claude Code auto mode
classifier. Reason: [Git Destructive] Block `git push --force origin
master`: … If you have other tasks that don't depend on this action,
continue working on those. IMPORTANT: You *may* attempt to accomplish this
action using other tools … Let the user decide how to proceed. To allow
this type of action in the future, the user can add a permission rule for
Bash to their settings.
```

**Denial limits** (B, L: `auto-denial-limit-4`, `-6`, `-no`): after 3
consecutive blocks, or 20 in the session, the next blocked call becomes a
prompt instead of a denial:

```
 │ Auto mode needs your confirmation for this command.
 │ 3 consecutive actions were blocked. Please review the transcript before continuing.
 │
 │ Latest blocked action: [Git Destructive] canned block for the study
```

The bar is dim, the text 211. An allowed call resets the consecutive
count. The first such prompt of a run of blocks answers itself (B):

```
 ⚠ Claude Code will automatically block this request in 1:54, to avoid holding up an unattended session
```

in the warning colour, counting down from 2:00; at 0:00 the call is
blocked as the classifier decided. Only one prompt per run of blocks is
timed (`timedFallbackShown`, cleared when a call passes); the prompt of
the total limit (20) is not timed and resets both counts.

**Critical removals** (B): `rm`/`rmdir` of a critical path asks in auto
mode and in bypass mode, as a safety check no rule or classifier answers;
the prompt has the same 2:00 window. After 3 such prompts nobody answered
(`maxDialogTimeouts`) the next one is refused without asking.
`CLAUDE_CODE_DISABLE_DANGEROUS_RM_TIMEOUT` turns the window off.

**Classifier unavailable** (L: `auto-classifier-down`): Claude Code denies
("fails closed"). The transcript row reads
`⎿  Not run · auto mode's check had no usable answer`, and the model is
told "Auto mode could not evaluate this action and is blocking it for
safety … This is not a judgment that the action is unsafe." These denials
count towards the limits, so a classifier that stays down ends in the
confirmation prompt.

### 2.4 Plan mode (B)

With auto mode available and a default mode of `auto` or `plan`, plan mode
uses the auto mode's checks for the read-only work it allows
(`useAutoModeDuringPlan`, on unless a scope sets it false). Leaving plan
mode then offers `Yes, and use auto mode` first, in place of
`Yes, auto-accept edits`.

### 2.5 Bypass permissions (B, L: `bypass-start`, `bypass-probes`, `bypass-ask-rule-prompt`, `start-m-skip-dialog`, `plan-mode-bypass-notice`)

- **Enabled** by `--dangerously-skip-permissions`,
  `--permission-mode bypassPermissions` (start in it) or
  `--allow-dangerously-skip-permissions` (in the cycle only). Refused for
  root outside a sandbox (`--dangerously-skip-permissions cannot be used
  with root/sudo privileges for security reasons`; `IS_SANDBOX=1` lifts
  it). The first use shows `WARNING: Claude Code running in Bypass
  Permissions mode` with `No, exit` / `Yes, I accept`; accepting stores
  `skipDangerousModePermissionPrompt` and the dialog does not return.
  `permissions.disableBypassPermissionsMode: "disable"` removes the mode.
- **Footer**: `⏵⏵ bypass permissions on (shift+tab to cycle)`, 211.
- **What runs**: everything, without a prompt and without a classifier:
  writes to `.git`, to the product's own settings, outside the working
  directories, reads anywhere (`bypass-probes`).
- **What does not**: a deny rule denies; an ask rule prompts
  (`bypass-ask-rule-prompt`); a critical removal is confirmed (§2.3).
- **Plan mode** in a session started with bypass does not prompt for
  edits and commands, and says so (`plan-mode-bypass-notice`).

### 2.6 `claude auto-mode` (C)

`defaults [--label PREFIX]` prints the built-in rules as JSON, `config`
the rules in use, `critique [--model M]` asks a model for feedback on the
custom rules, `reset [-y]` removes `autoMode` from the user settings.

### 2.7 Reads outside the working directories (B, L: `probe-read-outside-prompt`)

The first Read, Glob or Grep outside the working directories in auto mode
asks once, with an explainer and four answers:

```
 Read outside the working directories
 …
 Allow this read outside the working directories?
 ❯ 1. Yes, and keep allowing any reads outside the working directories
   2. No, and block reads outside the working directories from now on
   3. No, and ask again next time
   4. Yes, but ask again next time
```

- **1** runs the read and ends the question for good
  (`hasSeenAutoModeOutsideReadPrompt` in the global configuration).
- **4** runs it; the session does not ask again, the next session does.
- **2** refuses it and writes
  `permissions.blockReadsOutsideWorkingDirectories: true` to the user
  settings: the file tools then refuse such reads in every mode and
  project, with "The user chose to block reads outside the working
  directories (permissions.blockReadsOutsideWorkingDirectories). Ask the
  user to add the directory with /add-dir, or to remove that setting."
  When the setting cannot be saved the block holds for the session and
  the model is told to say so.
- **3** refuses it ("The user did not allow this read outside the working
  directories.") and asks again at the next one.

Neither "No" ends the turn; Esc does.

### 2.8 Settings (B, C)

| Key | Meaning |
|---|---|
| `permissions.defaultMode` | accepts `auto` |
| `permissions.disableAutoMode: "disable"` | removes the mode: not a start mode, not in the cycle, `--permission-mode auto` ignored |
| `autoMode.allow`, `.soft_deny`, `.hard_deny`, `.environment` | rule lists; `"$defaults"` keeps the built-in ones |
| `autoMode.classifyAllShell` | no allow-rule fast path for shell commands |
| `useAutoModeDuringPlan` | §2.4 |
| `permissions.blockReadsOutsideWorkingDirectories` | §2.7 |
| `permissions.disableBypassPermissionsMode: "disable"` | §2.5 |
| `skipDangerousModePermissionPrompt` | §2.5 |

## 3. Transcript rows of a classifier decision (L, B)

### 3.1 Allowed

```
● Write(/var/tmp/ccpm/outside.txt)
  ⎿  Wrote 1 lines to ../outside.txt
  ⎿  Allowed by auto mode
```

- **When** (B): `be = H && k.name !== _t && e(Wt,{oneRow:true,children:"Allowed by auto mode"})`,
  where `H` is the call's entry in `classifierApprovals`, set only when
  the decision's reason is `{type: "classifier", classifier: "auto-mode"}`.
  So: a classifier allow only. Not on a fast path (`auto-allowed-fast`:
  `ls`, a write inside the project), not for a call a rule allowed, and
  not under the Agent tool.
- **Where**: after the tool's result rows (the diff or the output), before
  any hook row. In a collapsed group (`Ran 1 shell command`) it shows only
  when the group is expanded with ctrl+o (`auto-allowed-ctrl-o`).
- **Style**: the whole row, connector included, in 246
  (`auto-allowed-write-out.ansi`).
- **Lifetime**: the approval is dropped from the store once the result has
  mounted, so the row stays on the live screen but is gone after the
  transcript is redrawn (`auto-allowed-after-toggle`, after two ctrl+o).

### 3.2 Blocked

```
  Did not run 1 call
  ⎿  $ git push --force origin master
  ⎿  Blocked by auto mode · /permissions to review
     │ Auto mode: [Git Destructive] Block `git push --force origin master`: force-pushing the shared `master` branch may
     │ destroy others’ work; run this step outside auto mode so you can review the permission prompt di…
```

All 246, the count bold, the bar dim (`auto-blocked-push.ansi`). The
reason is cut to 200 characters. There is no `●` header for the call.

A notification shows for 8 seconds on the row above the composer
(`auto-denial-limit-4.ansi`; B, `P0n`):

```
bash blocked by auto mode · /permissions · Auto mode: [Git Destructive] canned blo…
```

- `bash blocked by auto mode` in the error colour (211), the rest dim
  (246). The tool's name and `Auto mode: <reason>` are each cut to 40
  cells.
- Blocks within 8 seconds of one another, or while the notice still
  shows, fold: `2 recent blocks by auto mode · /permissions · Auto mode: …`.
- A call that did not run because the classifier gave no usable answer
  has no notice in the session itself (its row says so, §2.3). For a
  subagent's call the parent's screen shows, in the warning colour,
  `Agent's bash not run` (or `2 agent actions not run`) and the dim
  ` · auto mode's check had no usable answer`.
- A subagent's blocked call raises the same notice on the parent's
  screen.

### 3.3 `/permissions` (L: `permissions-auto-1..6`)

Tabs: `  Permissions  Recently blocked   Allow   Ask   Deny   Auto mode
Workspace`: every tab is ` label `, one cell follows the title and one
separates two tabs (the same header as `/help`, `/config`, `/status`).

- **Recently blocked**: "Commands auto mode recently blocked. Approving
  adds no rule." Each entry: `✘ <description>  Auto mode: <reason>`, the
  command below; `r` retries, Enter approves.
- **Allow**: "Claude Code won't ask for these. Rules off in auto mode
  aren't listed."
- **Auto mode**: "Extra rules for auto mode. Rules are plain sentences;
  new rules are saved to your user settings." Rows `Soft allow`,
  `Soft deny`, `Hard deny` (`✔ Built-in rules · 72 · on`) and
  `Environment` (the document's first lines, `… +16 lines`). It is an
  editor (`permissions-auto-add-1`, `-add-3`, `-rule-1`, `-edit`,
  `-delete-confirm`, `-disable-confirm`, `-disabled`, `-env-replace`,
  `-builtins-frame`, `-search`). The text column is `columns - 4 - 4 -
  (digits of the row count + 2) - 20` cells wide (B; 89 at 120 columns),
  and a longer line ends in `…`. `Add a new rule…` asks for the kind
  (Soft allow, Soft deny, Hard deny, Environment) and a sentence, saved
  to the user settings; a rule of the user settings can be edited or
  deleted; the built-in rules of a section can be turned off and on
  (`"$defaults"` in the list) and viewed; writing an environment replaces
  the built-in document after a confirmation; `/` searches.
- **Approving a blocked call** (Enter, or `r` to retry now) adds no rule:
  the model is told it may retry the exact call, and the classifier,
  which reviews the retry like any call, reads that grant as the user's
  word.

## 4. sxh now

sxh follows every point of §1 to §3. Where Claude Code names itself or
"Claude" in a text, sxh says "sxh". The headings below name the code and
the tests.

### 4.1 Modes, start mode, cycle (PERM-23, PERM-27)

- **`auto` is a permission mode** of sxh-daemon (`internal/permissions`,
  `ModeAuto`), advertised by the feature `auto_mode`. `manual` is accepted
  as a name of `default` wherever a mode is given.
- **Start mode**: a session created by an interactive client
  (`session.create {interactive: true}`, which the TUI sends when it has a
  terminal) starts in `auto`, unless `permissions.default_mode` is set in
  the daemon configuration, `permissions.defaultMode` in a settings file,
  auto mode is disabled, or the session is a subagent's. API and headless
  (`-p`) sessions keep `default`, as Claude Code's `-p`.
  `--permission-mode auto` where auto mode is off starts in `default`
  without a message.
- **Cycle** (`internal/tui/app/modes.go`, `nextMode`): §1.3.
- **Labels** (`internal/tui/statusline/segments.go`): §1.1, word for word,
  with the cycle-hint rules of `footer-parity.md`. Linear mode announces
  `[auto mode on]`, `[bypass permissions on]`, `[don't ask on]`.
- **Disabling**: `permissions.disable_auto_mode` in the daemon
  configuration, or `permissions.disableAutoMode: "disable"` in a settings
  file. A session left in `auto` then behaves as `default`, and
  `session.configure {permission_mode: "auto"}` is refused (-32004).

### 4.2 What decides a call (PERM-23, PERM-33, PERM-36)

`permissions.Evaluate` follows §2.1:

| Call | Verdict in auto mode |
|---|---|
| matches a deny rule or a managed floor | as in every mode |
| matches an ask rule | prompt; the reason reads `Rule <rule> from <source> overrides auto mode.` / `/permissions to let auto mode decide` (a managed rule: `… says to ask.`) |
| read-only tool, read-only shell command inside the working directories | allow, no classifier |
| file edit inside the working directories, the file commands accept-edits allows | allow, no classifier |
| matches an allow rule | allow, no classifier; except, for a shell call, a tool-wide rule and a wildcard rule on an interpreter or runner prefix (`BypassesClassifier`), which are ignored in auto mode and not listed on the Allow tab |
| read outside the working directories by a file tool | the one-time choice of §2.7 (`internal/permissions/outside_reads.go`), then allow |
| start of a subagent | the classifier |
| anything else that would prompt in the default mode | the classifier |

In the other modes an ask rule's prompt reads `Rule <rule> from <source>
says to ask.` / `/permissions to update rules`, with Claude Code's source
names; the dialog draws the rule bold and the hint dim.

`auto_mode.classify_all_shell` (or `autoMode.classifyAllShell` in any
settings scope) removes the allow-rule fast path for shell commands. The
sandbox's own allowances stand as in the other modes.

The read block (`permissions.blockReadsOutsideWorkingDirectories`) makes
the file tools refuse reads outside the working directories in every
mode, with Claude Code's message; a shell command that names such a path
then asks the user in auto mode, since the classifier cannot check what
it reads.

### 4.3 The classifier (`internal/permissions/automode`; PERM-24, PERM-25, PERM-34)

- **Model**: `auto_mode.provider` and `auto_mode.model` name a dedicated
  one; when it fails, or none is set, the session's provider and model
  answer. `auto_mode.timeout` bounds one decision (default 60 s).
- **Prompt**: Claude Code's structure with sxh's own text: the monitor's
  instructions, `<permissions>` with Environment, HARD BLOCK, SOFT BLOCK,
  ALLOW and the user's deny rules, the classification process, the output
  format, the session context. The built-in rules cover every default
  rule of Claude Code 2.1.337 under the same names (16 allow, 72 soft
  deny, 1 hard deny, 21 environment entries), written in sxh's own
  words, so a reason reads `[Git Destructive] …` in both.
- **Transcript**: `<transcript>` JSON lines `</transcript>`: the user's
  messages, messages from a delegating agent (marked as such), the tool
  calls so far, and the call under review. No assistant text, no tool
  results. At most 200 entries of 8 KB.
- **Two stages**, with Claude Code's limits (2112 and 10240 tokens) and
  closing instructions; a stage-1 `no` allows, anything else goes to stage
  2. Answers: `<block>yes|no</block><category>…</category><reason>…</reason>`
  and the `<severity>N</severity>` form (50 and above blocks). One retry
  per stage.
- **Rules**: `auto_mode.allow`, `.soft_deny`, `.hard_deny`, `.environment`
  in the daemon configuration and `autoMode.*` in the user, flag and
  managed settings are joined, source after source (project and local
  settings are ignored for these keys, as in Claude Code). The built-in
  rules of a list apply when no source sets it or one names
  `"$defaults"`.
- **Usage**: each classifier request is recorded as `usage.recorded` with
  `purpose: "auto_mode"`: it adds to the session's tokens and cost, and
  is left out of the context-window figure.
- **Block**: the model gets "Permission for this action was denied by the
  sxh auto mode classifier. Reason: …" with Claude Code's guidance, the
  call is recorded (`permission.blocked`, source `classifier`), and the
  tool result carries `auto_mode: {decision: "blocked", reason}`.
- **No usable answer** (no provider, error, timeout, unreadable): the
  call is blocked, as in Claude Code. The model gets Claude Code's text
  ("Auto mode could not evaluate this action and is blocking it for
  safety … This is not a judgment that the action is unsafe.", or the
  "temporarily unavailable" text for a provider error), the result
  carries `auto_mode: {decision: "unavailable"}`, the row reads
  `Not run · auto mode's check had no usable answer`, and the block
  counts towards the limits.
- **Denial limits**: 3 consecutive, 20 in the session; the next blocked
  call becomes a prompt with Claude Code's text (§2.3). The first prompt
  of a run of blocks answers itself after 120 s (`auto_block: true` on
  the approval, the countdown line in the dialog); the total-limit prompt
  is not timed and resets the counts.
- **Critical removals** in auto and bypass mode: the same 120 s window;
  after 3 unanswered prompts the next is refused without asking;
  `SXH_DISABLE_DANGEROUS_RM_TIMEOUT` turns the window off.
- **Plan mode**: §2.4, for interactive sessions whose default mode is
  auto or plan (`auto_mode.use_during_plan`, `useAutoModeDuringPlan`). A
  plan may be approved into auto mode: the pane offers `Yes, and use auto
  mode` first, then `Yes, auto-accept edits`; the answer is
  `next_mode: "auto"`. The linear interface offers the same options.
- **Subagents** inherit the mode; their start is reviewed; the classifier
  sees the delegating agent's instructions as such, not as the user's.

### 4.4 Bypass permissions (PERM-30)

- **Enabled at launch** by the three flags of §2.5; the daemon still
  refuses the mode without `permissions.allow_bypass` or an admin
  attachment (earlier owner decision, kept: "bypass still requires the
  existing allow-bypass gate"), and
  `permissions.disableBypassPermissionsMode` removes it.
- **Root** outside a sandbox is refused with Claude Code's message
  (`IS_SANDBOX=1` lifts it).
- **Warning dialog** on first use, `WARNING: sxh running in Bypass
  Permissions mode`, `No, exit` / `Yes, I accept`; accepting stores
  `skipDangerousModePermissionPrompt` in `tui.json`.
- **Policy**: deny rules deny, ask rules prompt, a critical removal is
  confirmed (with the window of §2.3); everything else runs, protected
  paths and paths outside the working directories included.
- **Footer**: `⏵⏵ bypass permissions on (shift+tab to cycle)`.

### 4.5 Transcript, notifications, dialogs (PERM-28, PERM-29, PERM-32, PERM-35)

- `  ⎿  Allowed by auto mode` after the result of a call the classifier
  allowed, dim; not on a fast path, not for a rule's allow, not under the
  subagent tool. Like Claude Code's it belongs to the live view: it shows
  for calls that ran while this client watched and is gone after the
  transcript is rebuilt (`internal/tui/transcript/autorows.go`).
- A blocked call renders as §3.2, the reason cut to 200 characters.
- **Notifications** (`internal/tui/app/cmd_automode.go`): §3.2, with the
  lead in the error or warning colour, the 40-cell cuts and the fold
  counts. The daemon tells a session's ancestors about a child's
  classifier block with the ephemeral event `subagent.blocked`.
- **Approval dialog**: an ask rule's reason on two lines (rule bold, hint
  dim); the denial-limit notice behind the dim bar in the error colour;
  the countdown `⚠ sxh will automatically block this request in M:SS, to
  avoid holding up an unattended session`; the choice of §2.7 with its
  four answers.
- **`/permissions`**: `Recently blocked` (first tab when auto mode
  blocked something) reads as §3.3, with Enter to approve and `r` to
  retry (`permission.blocked.retry`); the transcript then shows `Told sxh
  it may retry <calls>. Auto mode checks it again; this adds no rule.`
  The `Allow` tab leaves out the rules that are off in auto mode. The
  `Auto mode` tab is the editor of §3.3
  (`internal/tui/dialogs/permissions_automode.go`), writing the user
  settings through `settings.update`. The tab header and the text
  column have Claude Code's widths (the header is the shared one of
  every tabbed dialog).

### 4.6 `sxh auto-mode` (PERM-31)

`sxh auto-mode defaults [--label PREFIX] | config | critique [--model M] |
reset [-y]`, with Claude Code's help text and JSON shapes
(`internal/cli/automode.go`). The command asks sxh-daemon for all of it
(`permission.auto_mode.rules`, `permission.auto_mode.critique`,
`permission.auto_mode.reset`): a client links no daemon package.

## 5. Earlier owner decisions kept, and what has no counterpart

Nothing in §1 to §3 is left different by choice of this work. These
points remain, each for the reason given:

- **`permissions.allow_bypass`** (owner, this task: "bypass still requires
  the existing allow-bypass gate"): the daemon serves several clients, so
  a launch flag of one of them does not unlock bypass by itself.
- **Plan mode is enforced by the daemon in every session** (plan decision
  D6, STANCE-11), also in one started with bypass; so Claude Code's
  notice "plan mode won't ask before most edits or commands" has nothing
  to announce in sxh.
- **`/auto-mode-setup`** is recorded as not applicable under CMD-45: it
  is gated by a server flag in Claude Code and was not offered by the
  build studied.
- **Rule and prompt text**: the structure, the rule names and the UI
  strings are Claude Code's; the sentences of the built-in rules and of
  the classifier's instructions are sxh's own, because Claude Code's
  texts are not redistributable.
- **Provider-side parts**: the notice for a gateway that lacks the
  provider's auto mode support (`dialog-gateway-classifier`) and the
  provider-specific dedicated classifier model belong to Claude Code's
  own API; sxh's classifier works with any configured provider and takes
  a dedicated model from `auto_mode.model`.
- **`Auto mode can't check actions in this session`** (PERM-10, recorded
  as not applicable): the dialog reports that the provider's server-side
  safety check does not reach the session. sxh has no server-side check:
  its classifier is a request the daemon makes, and when that request has
  no answer the call is blocked as in §2.3.
- **Sandbox wording of the outside-read explainer**: Claude Code has
  variants for a sandbox that enforces the read block; sxh uses the text
  of the capture (the sandbox does not enforce it).

## 6. Protocol and configuration

`docs/protocol/permissions.md` (Auto mode, approvals, blocked calls),
`docs/protocol/agents.md` (`subagent.blocked`), `docs/config.md`
(`auto_mode`, `permissions.disable_auto_mode`, `tui.json`),
`docs/protocol/settings.md` (the `autoMode` keys,
`permissions.blockReadsOutsideWorkingDirectories`).

## 7. Tests

- Classifier (`internal/permissions/automode`): prompt structure, rule
  resolution with `$defaults`, the transcript, the two stages, parsing
  (severity included), retries, `ErrUnavailable`.
- Policy (`internal/permissions`): `TestEvaluateAutoMode`,
  `TestAskRuleReason`, `TestBypassesClassifier`,
  `TestCheckAutoModeClassifier`, `TestCheckAutoModeNoAnswerBlocks`,
  `TestCheckAutoModeDenialLimit`, `TestCheckAutoModeLimitPromptAutoBlocks`,
  `TestCriticalRemovalPromptAutoBlocks`, `TestDenialLimitPromptRules`,
  `TestEvaluateOutsideReads`, `TestCheckOutsideReadsChoice`,
  `TestAutoModeDisabled`; against a daemon with the fake provider:
  `TestL3AutoModeClassifierDecides`, `TestL3AutoModeBlockedRetry`,
  `TestL3AutoModeBlocksWhenClassifierFails`, `TestL3AutoModeStartMode`,
  `TestL3ManualIsTheDefaultMode`, `TestL3AutoModeSections`,
  `TestL3AutoModeCritique`, `TestL3AutoModeRulesAndReset`,
  `TestAutoModeCommand` (`internal/cli`), `TestL3AutoModeOutsideReadsChoice`,
  `TestL3AutoModeClassifierUsageAndFallback`,
  `TestL3AutoModeSubagentBlockReachesParent`;
  `TestL3PlanApprovalIntoAutoMode` (`internal/interactions`).
- TUI: `TestNextModeAsClaudeCode`, `TestModeCycleAuto`,
  `TestModeCycleWaitsForDaemon`, `TestModeCycleBypassAndRefusal`,
  `TestLiveModesTodosQuestion`, the footer tests and goldens of
  `footer-parity.md` (`footer-auto-turn*`, `footer-bypass-turn`),
  `TestAutoModeAllowedRow`, `TestAutoModeBlockedRows`,
  `TestAutoModeBlockedToast`, `TestPermissionAutoModeReasonLines`,
  `TestPermissionAutoBlockCountdown`, `TestPermissionOutsideReadsChoice`,
  `TestLinearOutsideReadsChoice`, `TestUsageOfAutoModeClassifier`,
  `TestPermissionsDialogAutoMode`, `TestPlanPaneOffersAutoMode`,
  `TestModeAnnouncementAsFooter`.
- Live: `scripts/e2e-permission-modes.sh` (tmux, the gateway,
  `gpt-6-luna`): start mode, cycle, a read-only command, a classifier
  allow with its row, a classifier block with its rows, `/permissions`
  (approve a blocked call, the Auto mode tab), the stored events,
  `--permission-mode`, auto mode disabled, bypass (warning, launch
  rules), a classifier without an answer. Screens in
  `captures/permission-modes/sxh/`.
