# Hook approvals in auto mode (D345-36, OWN-027)

Claude Code 2.1.346, Linux, measured 2026-12-13. A copy of the onboarded
template home, `CLAUDE_CONFIG_DIR=<copy>/.claude`, the model answered by a
local stub (`ANTHROPIC_BASE_URL=http://127.0.0.1:<port>`, dummy key).

## Method

The stub answers the prompt `hookprobe: write the marker` with one Bash
call, `python3 -c "open('hookprobe-marker.txt','w').write('x')"`, then
with a closing sentence. Each case runs
`claude -p <prompt> --permission-mode auto` and adds one PreToolUse hook
(matcher `Bash`) whose command prints

    {"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","permissionDecisionReason":"probe hook allows"}}

Behind a gateway that does not pass the server-side safety check through,
2.1.346 cannot classify: every call that needs the classifier is refused
("Auto mode could not check some actions Claude tried, so they did not
run: Bash. … [auto_mode_unchecked]", exit 1). So the marker file exists
only when the hook's allow approved the call without the classifier.

## Results

| Case | Where the hook is declared | Marker written | Exit |
| --- | --- | --- | --- |
| no hook | - | no | 1 |
| settings | `hooks` of the user `settings.json` | **yes** | 0 |
| plugin | `hooks/hooks.json` of a `--plugin-dir` plugin | **yes** | 0 |
| command | frontmatter `hooks:` of `~/.claude/commands/hookcmd.md`, run as `/hookcmd` | no | 1 |
| skill | frontmatter `hooks:` of `~/.claude/skills/hookskill/SKILL.md`, run as `/hookskill` | no | 1 |
| agent | frontmatter `hooks:` of `~/.claude/agents/hookagent.md`, run with `--agent hookagent` | no | 1 |

Controls: the command, skill and agent cases repeated with
`--permission-mode default` write the marker (exit 0), so those hooks
ran and their allow is honoured outside auto mode.

The stub saw two requests in every case (the two model calls): no
classifier request reaches a gateway in 2.1.346.

## Reading

- 2.1.337 sent every hook's allow to the classifier in auto mode (bundle:
  `Hook approved tool use for ${o.name}, but auto mode requires classifier
  adjudication`, `hookAllowVouched:!0`, event
  `tengu_auto_mode_hook_allow_funneled` with `hookSource`).
- 2.1.345 changelog: "Changed auto mode to ignore approvals from hooks of
  skills, commands and agents; hooks in your settings and plugins can
  still approve". The table confirms it on 2.1.346.
- 2.1.346 also holds the strings ": a plugin can only tighten this call,
  so its allow is ignored" and "but a hook's allow does not settle this
  call; the normal permission check decides" (other call kinds, not
  measured here).

sxh: `internal/permissions/hookdecision.go` (`applyHookDecision`),
`tools.HookDecision.Frontmatter`, test `TestHookAllowInAutoMode`.

## PermissionRequest hooks of a command in auto mode (S346-16, OWN-027)

Measured 2026-12-13 (Opus takeover), same setup, own stub on a free
port. `~/.claude/commands/hookcmd.md` declares in its frontmatter a
`PermissionRequest` hook (matcher `Bash`) that logs its run and prints
`{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"allow"}}}`;
the user settings hold `{"permissions":{"ask":["Bash"]}}`; the prompt is
`/hookcmd`.

| Mode | Hook ran | Marker written | Result |
| --- | --- | --- | --- |
| `default` | yes | **yes** | exit 0 |
| `auto` | yes | no | `permission_denials` has the call; the model reads "Claude requested permissions to use Bash, but you haven't granted it yet." |

In auto mode the stream (`--output-format stream-json --verbose`)
carries, before the denial, a system message
(`permission-request-frontmatter-auto.jsonl`, ids replaced):

    {"type":"system","subtype":"informational","content":"Auto mode ignored an approval from a skill's, command's, agent's, or plugin's hook. A hook in settings can still answer most prompts.","level":"warning","tag":"hook_allow_ignored",…}

The same run with a frontmatter `PreToolUse` hook (`/hookpre`) gives no
such message: the classifier decides and blocks
(`decision_reason_type: classifier`). So the warning goes with an
ignored `PermissionRequest` allow. Whether it repeats for each ignored
allow of a session was not measured. The runner's line "Please report
this warning to Anthropic support: in auto mode, a hook from a skill,
command, agent, or plugin approved a permission request…" belongs to
the self-hosted runner (n.a.).

sxh: `internal/extensions/module/hooks_permission.go`
(`permissionAnswerOf`, `HookAllowIgnoredText`), `hooks.go`
(`permissionHooks`, `autoDecides`: auto mode, or plan mode that uses
the classifier); the warning is a system row (`level: "warning"`,
`subtype: "hook_allow_ignored"`) drawn as a `⚠` line; test
`TestPermissionRequestAllowInAutoMode`.
