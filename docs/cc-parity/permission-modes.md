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

Requirement rows: PERM-23 to PERM-28 (`docs/tui/research/requirements.md`).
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
4. **A read outside the working directories** prompts with its own dialog
   (`probe-read-outside-prompt`).
5. **Everything else goes to the classifier.** Its answer allows the call
   or denies it; no prompt.

`autoMode.classifyAllShell` sends every shell command that is not
read-only to the classifier, whatever the allow rules say; any scope that
sets it turns it on (B).

### 2.2 The classifier (L: `classifier-stage1-block.json`, `classifier-stage2-block.json`)

A side request to the session's model (a dedicated model first, where the
provider has one: `classifier-stage1-dedicated-model.json`), with:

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
count.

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

### 2.5 Settings (B, C)

| Key | Meaning |
|---|---|
| `permissions.defaultMode` | accepts `auto` |
| `permissions.disableAutoMode: "disable"` | removes the mode: not a start mode, not in the cycle, `--permission-mode auto` ignored |
| `autoMode.allow`, `.soft_deny`, `.hard_deny`, `.environment` | rule lists; `"$defaults"` keeps the built-in ones |
| `autoMode.classifyAllShell` | no allow-rule fast path for shell commands |
| `useAutoModeDuringPlan` | §2.4 |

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
reason is cut to 200 characters. There is no `●` header for the call. A
notification shows for a few seconds on the row above the composer:
`bash blocked by auto mode` (211) ` · /permissions · Auto mode: …` (246),
cut at the width.

### 3.3 `/permissions` (L: `permissions-auto-1..6`)

Tabs: `Recently blocked   Allow   Ask   Deny   Auto mode   Workspace`.

- **Recently blocked**: "Commands auto mode recently blocked. Approving
  adds no rule." Each entry: `✘ <description>  Auto mode: <reason>`, the
  command below; `r` retries, Enter approves.
- **Allow**: "Claude Code won't ask for these. Rules off in auto mode
  aren't listed."
- **Auto mode**: "Extra rules for auto mode. Rules are plain sentences;
  new rules are saved to your user settings." Rows `Soft allow`,
  `Soft deny`, `Hard deny` (`✔ Built-in rules · 72 · on`) and
  `Environment` (the document's first lines, `… +16 lines`).

## 4. sxh now

### 4.1 Modes, start mode, cycle

- **`auto` is a permission mode** of sxh-daemon (`internal/permissions`,
  `ModeAuto`), advertised by the feature `auto_mode`.
- **Start mode**: a session created by an interactive client
  (`session.create {interactive: true}`, which the TUI sends when it has a
  terminal) starts in `auto`, unless `permissions.default_mode` is set in
  the daemon configuration, `permissions.defaultMode` in a settings file,
  auto mode is disabled, or the session is a subagent's. API and headless
  (`-p`) sessions keep `default`, as Claude Code's `-p`.
- **Cycle** (`internal/tui/app/modes.go`, `nextMode`): Claude Code's
  (§1.3). Bypass is in the cycle after `--dangerously-skip-permissions`,
  `--allow-dangerously-skip-permissions` or
  `--permission-mode bypassPermissions`; the daemon still refuses it
  without `permissions.allow_bypass`. Auto is in the cycle when the daemon
  has the feature; a daemon that refuses it (disabled) is skipped without
  a message and left out of the next rounds.
- **Labels** (`internal/tui/statusline/segments.go`): §1.1, word for word,
  with the cycle-hint rules of `footer-parity.md`. Linear mode announces
  `[auto mode on]`, `[bypass permissions on]`, `[don't ask on]`.
- **Disabling**: `permissions.disable_auto_mode` in the daemon
  configuration, or `permissions.disableAutoMode: "disable"` in a settings
  file. A session left in `auto` then behaves as `default`, and
  `session.configure {permission_mode: "auto"}` is refused (-32004).

### 4.2 What decides a call

`permissions.Evaluate` follows §2.1:

| Call | Verdict in auto mode |
|---|---|
| matches a deny rule, a protected path or a managed floor | as in every mode |
| matches an ask rule | prompt; the reason reads "Rule `<rule>` from `<scope>` settings overrides auto mode." / "/permissions to let auto mode decide" |
| read-only tool, read-only shell command inside the working directories | allow, no classifier |
| file edit inside the working directories | allow, no classifier |
| matches an allow rule | allow, no classifier; except, for a shell call, a tool-wide rule and a wildcard rule on an interpreter or runner prefix (`BypassesClassifier`), which are ignored in auto mode |
| read outside the working directories | prompt |
| anything else that would prompt in the default mode | the classifier |

`auto_mode.classify_all_shell` (or `autoMode.classifyAllShell` in any
settings scope) removes the allow-rule fast path for shell commands. The
sandbox's own allowances (a sandboxed command that needs no approval)
stand as in the other modes.

### 4.3 The classifier (`internal/permissions/automode`)

- **Model**: the session's provider and model; `auto_mode.provider` and
  `auto_mode.model` name another one. `auto_mode.timeout` bounds one
  decision (default 60 s).
- **Prompt**: Claude Code's structure with sxh's own text: the security
  monitor's instructions (context, threat model, default rule, scope, user
  intent, evaluation rules), `<permissions>` with Environment, HARD BLOCK,
  SOFT BLOCK, ALLOW and the user's deny rules, the classification process,
  the output format, the session context. sxh's default rules are a
  condensed set written for it (1 hard deny, 21 soft deny, 9 allow, 7
  environment lines; the rule names are Claude Code's where the rule is
  the same, so a reason reads `[Git Destructive] …`).
- **Transcript**: `<transcript>` JSON lines `</transcript>`: the user's
  messages, messages from a delegating agent (marked as such), the tool
  calls so far, and the call under review. No assistant text, no tool
  results. At most 200 entries of 8 KB.
- **Two stages**, with Claude Code's limits (2112 and 10240 tokens) and
  closing instructions; a stage-1 `no` allows, anything else goes to stage
  2. Answer format `<block>yes|no</block><category>…</category><reason>…</reason>`.
  One retry per stage.
- **Rules**: `auto_mode.allow`, `.soft_deny`, `.hard_deny`, `.environment`
  in the daemon configuration; `autoMode.*` in user and managed settings
  replace a list (project and local settings are ignored for these keys,
  as in Claude Code). `"$defaults"` keeps the built-in list.
- **Denial**: the model gets "Permission for this action was denied by the
  auto mode classifier. Reason: …" with the same guidance as Claude
  Code's, the call is recorded (`permission.blocked`, source
  `classifier`), and the tool result carries
  `auto_mode: {decision: "blocked", reason}`.
- **Denial limits**: 3 consecutive, 20 in the session; the next blocked
  call becomes a prompt with Claude Code's text (§2.3). An allowed call,
  or the user's approval of that prompt, resets the consecutive count.
- **Plan mode**: §2.4, for interactive sessions whose default mode is
  auto or plan (`auto_mode.use_during_plan`, `useAutoModeDuringPlan`). A
  plan may be approved into auto mode: the plan interaction's payload
  says `auto_mode: true`, the pane offers `Yes, and use auto mode`, the
  answer is `next_mode: "auto"`.
- **Subagents** inherit the mode; the classifier sees the delegating
  agent's instructions as such, not as the user's.

### 4.4 Transcript, dialogs

- `  ⎿  Allowed by auto mode` after the result of a call the classifier
  allowed, in the dim colour; not on a fast path, not for a rule's allow,
  not under the subagent tool (`internal/tui/transcript/tool.go`).
- A blocked call renders as §3.2, with the reason cut to 200 characters,
  and raises the notification `bash blocked by auto mode · /permissions ·
  Auto mode: …`.
- The approval dialog keeps the lines of an auto-mode reason; the
  denial-limit notice stands behind the dim bar in the error colour.
- `/permissions` has the tab `Auto mode` (before `Workspace`) when the
  daemon has the feature: the counts of the rule lists and the first
  environment lines. `Recently blocked` lists classifier blocks as
  `<call> · Auto mode: <reason>`.

## 5. Differences left

Deliberate:

- **Classifier unavailable**: sxh asks the user ("Auto mode could not
  check this action (…), so it asks you instead."); Claude Code denies and
  shows `Not run · auto mode's check had no usable answer`. Asking is the
  safe fallback chosen for sxh: nothing runs without a decision.
- **Rules and prompt text**: sxh's own, far shorter than Claude Code's.
  Claude Code's texts are not redistributed.
- **No dedicated classifier model and no provider-side safeguard**: sxh
  asks the session's model (or the configured one). Claude Code tries a
  dedicated model first and tells its API it runs in auto mode.
- **"Allowed by auto mode" is durable** in sxh: the decision is part of
  the tool result, so the row is still there after a redraw, a resume or
  on another client. Claude Code's row is gone once the transcript is
  redrawn (§3.1).
- **Bypass confirmation**: Claude Code shows a dialog the first time
  bypass is used; sxh relies on `permissions.allow_bypass` in the daemon
  configuration, as before.
- **`/permissions`**: the Auto mode tab is read-only in sxh (rules are
  edited in the settings file or the daemon configuration); Claude Code's
  has an editor. Recently blocked keeps sxh's intro line because it also
  lists what deny rules, plan mode and dontAsk blocked; `r` to retry is
  not there.
- **Severity format**: the `<severity>N</severity>` variant of the
  classifier's answer is not used.
- **Plan pane labels**: sxh's other labels (`Yes, and auto-accept edits`,
  `Tell sxh what to change`) are older than this study and not changed
  here.
- **Classifier usage** is not added to the session's token counts.
- **Linear mode** prints no "Allowed by auto mode" line and offers the
  plan options without auto mode.

## 6. Protocol and configuration

`docs/protocol/permissions.md` (Auto mode), `docs/config.md`
(`auto_mode`, `permissions.disable_auto_mode`),
`docs/protocol/settings.md` (the `autoMode` keys).

## 7. Tests

- Classifier (`internal/permissions/automode`): prompt structure, rule
  resolution with `$defaults`, the transcript, the two stages, parsing,
  retries, `ErrUnavailable`.
- Policy (`internal/permissions`): `TestEvaluateAutoMode`,
  `TestBypassesClassifier`, `TestCheckAutoModeClassifier`,
  `TestCheckAutoModeFallsBackToAsking`, `TestCheckAutoModeDenialLimit`,
  `TestAutoModeDisabled`; against a daemon with the fake provider:
  `TestL3AutoModeClassifierDecides`, `TestL3AutoModeAsksWhenClassifierFails`,
  `TestL3AutoModeStartMode`; `TestL3PlanApprovalIntoAutoMode`
  (`internal/interactions`).
- TUI: `TestNextModeAsClaudeCode`, `TestModeCycleAuto`,
  `TestModeCycleWaitsForDaemon`, `TestModeCycleBypassAndRefusal`,
  `TestLiveModesTodosQuestion`, the footer tests and goldens of
  `footer-parity.md` (`footer-auto-turn*`, `footer-bypass-turn`),
  `TestAutoModeAllowedRow`, `TestAutoModeBlockedRows`,
  `TestAutoModeBlockedToast`, `TestPermissionAutoModeReasonLines`,
  `TestPermissionsDialogAutoMode`, `TestPlanPaneOffersAutoMode`,
  `TestModeAnnouncementAsFooter`.
- Live: `scripts/e2e-permission-modes.sh` (tmux, the gateway,
  `gpt-6-luna`): start mode, cycle, a read-only command, a classifier
  allow with its row, a classifier block with its rows, `/permissions`,
  the stored events, `--permission-mode`, auto mode disabled, bypass, an
  unreachable classifier. Screens in `captures/permission-modes/sxh/`.
