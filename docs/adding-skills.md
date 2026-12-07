# Adding skills to sxh

A skill is a directory containing a `SKILL.md` file with instructions for a
task. The daemon discovers skills for a session; the model can load a skill
when its description matches the task, or you can invoke it by name.

## Create a project skill

From the workspace root, create `.sxh/skills/review-change/SKILL.md` with:

```markdown
---
name: review-change
description: Review a change for bugs and missing tests. Use when asked to review a change.
argument-hint: [focus]
---
Review the current changes. Focus on $ARGUMENTS if provided.
Report findings with file locations and explain their impact.
```

The directory must be directly under `.sxh/skills`, and the filename must be
exactly `SKILL.md`. The optional `name` defaults to the directory name; names
cannot contain spaces, `:` or `/`. Write a specific description of both the
task and when to use it: the model sees the name and description before it
loads the instructions. Supporting files can live alongside `SKILL.md`;
refer to them in the instructions, using the skill directory supplied when the
skill is loaded.

Project skills load only in a trusted workspace. Start or attach to a session
in that workspace, then enter `/reload-skills` to rescan. Invoke the example
with `/review-change error handling`; `$ARGUMENTS` becomes `error handling`.
You can also ask the model to review a change and let it choose the skill.
The daemon also rescans for changes within a few seconds.

The daemon asks for this by default (`workspace.require_trust` is `true`
unless its configuration says `false`): run `sxh` interactively in the
workspace and choose **Yes, I trust this folder**. If the prompt does not
appear and the workspace is not trusted, the configuration has
`"workspace": {"require_trust": false}`; remove that line, validate with
`sxh config validate`, and restart the daemon with `sxh daemon stop`.
Trusting a directory also covers descendants unless a nearer decision
overrides it; the home folder cannot be trusted permanently. `sxh -p` shows
no prompt and never trusts a folder, so project skills of an untrusted
workspace are not available there. Trust is recorded by the daemon;
programmatic clients can use `workspace.trust.set` with an admin connection.
See [workspace trust](protocol/permissions.md#workspace-trust).

## Choose where to install

| Scope | Location | Availability |
| --- | --- | --- |
| Project | `.sxh/skills/<directory>/SKILL.md` | Trusted workspace |
| Project compatibility | `.claude/skills/<directory>/SKILL.md` | Trusted workspace |
| User | `~/.sxh/skills/<directory>/SKILL.md` | Sessions on this user configuration |
| Plugin | `<plugin>/skills/<directory>/SKILL.md` by default | When the plugin is enabled |

The user directory is `~/.sxh`, or `$SXH_CONFIG_DIR` when that is set;
`extensions.user_dir` or `SXH_EXTENSIONS_USER_DIR` can override it. Older
versions used the XDG configuration directory; its content is moved into
`~/.sxh` automatically ([details](cc-parity/claude-storage.md)).
Plugin skills are namespaced, for example `/toolkit:review`. Plugins must be
enabled, and changes to their files require enabling them again. See
[Extensions](extensions.md) for plugin setup and trust details.

When skills have the same name, the first source wins: project `.sxh`, project
`.claude`, user directory, then plugins. Shadowed definitions are reported as
discovery problems.

## Optional controls

Add these keys to the YAML frontmatter as needed:

| Key | Purpose |
| --- | --- |
| `when_to_use` | Adds trigger text to the description. |
| `argument-hint` | Shows an argument hint in the command menu. |
| `disable-model-invocation: true` | Only a user can invoke the skill. |
| `user-invocable: false` | Hides the skill from the slash-command list; the model can still use it. |
| `paths` | Offers the skill to the model after a matching file is read or changed; direct invocation still works. |
| `context: fork` | Runs the skill in a subagent; `agent` selects its type, defaulting to `general-purpose`. |
| `allowed-tools`, `model`, `effort` | Specify requested tools, model, or reasoning effort for the skill. |

The body supports `$ARGUMENTS` and positional `$0`, `$1`, … (also written
`$ARGUMENTS[0]`; counted from 0, as in Claude Code); quoted arguments group
words. If there are no placeholders, supplied arguments are
appended to the prompt. Inline shell expansions are subject to session
permission rules; see [Extensions: custom commands and skills](extensions.md#custom-commands)
for expansion syntax and the full field reference.

## Check discovery

If the skill does not appear or run, check the exact path and filename, reload
skills, and check workspace trust for project skills. Check that the session
was not started with `--bare` or `extensions: off`, and that daemon
`extensions.disabled` is not set. Check the name for collisions and inspect
discovery problems: clients can call `skills.list` with the session ID to see
skills and problems. A skill with `user-invocable: false` is deliberately
absent from the slash-command list; one with `disable-model-invocation: true`
is not offered to the model. For protocol details, see
[skills.list](protocol/extensions.md#skillslist-session_id).
