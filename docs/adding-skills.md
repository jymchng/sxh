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

The directory goes under a `skills` folder (`.sxh/skills` here; the other
places are listed below), and the filename must be exactly `SKILL.md`. The optional `name` defaults to the directory name; names
cannot contain spaces, `:` or `/`. Write a specific description of both the
task and when to use it: the model sees the name and description before it
loads the instructions. Supporting files can live alongside `SKILL.md`;
refer to them in the instructions, using the skill directory supplied when the
skill is loaded.

Project skills load only in a trusted workspace. Start or attach to a session
in that workspace, then enter `/reload-skills` to rescan. Invoke the example
with `/review-change error handling`; `$ARGUMENTS` becomes `error handling`.
You can also ask the model to review a change and let it choose the skill.
You do not need `/reload-skills` for an added, edited or removed skill or
command in the folders the daemon watches, which are Claude Code's: the
user's `~/.sxh/skills` (and its `synced` folder) and `~/.sxh/commands`, the
workspace's own `.sxh/skills`, `.claude/skills`, `.sxh/commands` and
`.claude/commands` (in a git worktree without its own `.claude/skills`, the
main checkout's `.claude/skills` instead), the user's and the workspace's
`agents` folders, and the `skills` folders of the session's added
directories, two folder levels deep. About a second after a file changes
there, the `/` menu, `/skills` and the `@` agents show the new lists, as
Claude Code does. A folder of this list created later (for example the first
`~/.sxh/commands`) is picked up within a second of having a file in it. The
other folders skills and commands load from (the managed folder, the folders
above the workspace, nested folders, an added directory's commands) are not
watched: a change there shows at the next reload a watched change makes, or
at `/reload-skills`. A `ConfigChange` hook with the matcher `skills` runs
once per batch of changes, and once for a new folder before it is watched,
and can block (exit code 2 or `{"decision": "block"}`): the skills in effect
then stay until a later change it accepts or `/reload-skills`, which never
asks the hook; a new folder it refused is not watched. A skill with `paths:` is listed in neither the `/` menu nor
`/skills`, and `/name` does not run it, until a file matching its patterns
was read or edited in the session (Claude Code's conditional skills).

The daemon asks for this by default (`daemon.workspace.requireTrust` is
`true` unless the settings say `false`): run `sxh` interactively in the
workspace and choose **Yes, I trust this folder**. If the prompt does not
appear and the workspace is not trusted, `~/.sxh/settings.json` has
`"daemon": {"workspace": {"requireTrust": false}}`; remove it, validate
with `sxh doctor`, and run `sxh daemon restart`.
Trusting a directory also covers descendants unless a nearer decision
overrides it; the home folder cannot be trusted permanently. `sxh -p` shows
no prompt and never trusts a folder, so project skills of an untrusted
workspace are not available there. Trust is recorded by the daemon;
programmatic clients can use `workspace.trust.set` with an admin connection.
See [workspace trust](protocol/permissions.md#workspace-trust).

## Choose where to install

| Scope | Location | Availability |
| --- | --- | --- |
| Project | `.sxh/skills/<directory>/SKILL.md`, in the workspace or a folder above it up to the repository root (outside a repository, up to the home folder, which is not included); in a git worktree without its own `.sxh/skills`, also the main checkout's | Trusted workspace |
| Project compatibility | `.claude/skills/<directory>/SKILL.md`, same folders | Trusted workspace |
| Nested | `<subfolder>/.sxh/skills/…` (or `.claude/skills`) | Once a file below that subfolder is read or edited |
| Added directory | `<dir>/.sxh/skills/…` of an `--add-dir` directory | That session |
| User | `~/.sxh/skills/<directory>/SKILL.md` | Sessions on this user configuration |
| Managed | `<managed settings dir>/.claude/skills/<directory>/SKILL.md` | Every session (set by an administrator) |
| Plugin | `<plugin>/skills/<directory>/SKILL.md` by default | When the plugin is enabled |

The user directory is `~/.sxh`, or `$SXH_CONFIG_DIR` when that is set;
`daemon.extensions.userDir` or `SXH_EXTENSIONS_USER_DIR` can override it.
Versions up to 0.1.27 used the XDG configuration directory; sxh does not
read it, so move its skills by hand ([details](cc-parity/claude-storage.md)).
Plugin skills are namespaced, for example `/toolkit:review`. Plugins must be
enabled; a folder plugin whose files change must be enabled again. See
[Extensions](extensions.md) for plugin setup and trust details.

When skills have the same name, the first source wins: the managed folder,
the user directory, then the project's `.sxh` and `.claude` folders. Plugin
skills are namespaced and never collide. Shadowed definitions are reported as
discovery problems.

## Optional controls

Add these keys to the YAML frontmatter as needed:

| Key | Purpose |
| --- | --- |
| `when_to_use` | Adds trigger text to the description. |
| `argument-hint` | Shows an argument hint in the command menu. |
| `disable-model-invocation: true` | Only a user can invoke the skill. |
| `user-invocable: false` | Hides the skill from the slash-command list; the model can still use it. |
| `paths` | Offers the skill after a matching file is read or changed in the session; until then it is not listed and `/name` answers `Unknown command`, as in Claude Code. |
| `context: fork` | Runs the skill in a subagent; `agent` selects its type, defaulting to `general-purpose`. |
| `allowed-tools`, `model`, `effort` | Specify requested tools, model, or reasoning effort for the skill. |
| `arguments` | Names the arguments, used as `$name` in the body. |
| `disallowed-tools` | Tools the model may not use while the skill is in use. |
| `shell`, `hooks`, `background` | The shell of expansions, hooks while the skill is in use, and running a forked skill in the background. |

The body supports `$ARGUMENTS` and positional `$0`, `$1`, … (also written
`$ARGUMENTS[0]`; counted from 0, as in Claude Code); quoted arguments group
words. If there are no placeholders, supplied arguments are
appended to the prompt. Inline shell expansions run under the session's
permission rules plus the skill's `allowed-tools` and never prompt: a
command the rules do not allow fails the skill; see [Extensions: custom commands and skills](extensions.md#custom-commands)
for expansion syntax and the full field reference.

## Check discovery

If the skill does not appear or run, check the exact path and filename, reload
skills, and check workspace trust for project skills. Under `--bare` skills are absent from
the lists but still run as `/name`; `--safe-mode` loads no user or project
skill. Check that `daemon.extensions.disabled` is not set. Check the name for collisions and inspect
discovery problems: clients can call `skills.list` with the session ID to see
skills and problems. A skill with `user-invocable: false` is deliberately
absent from the slash-command list; one with `disable-model-invocation: true`
is not offered to the model. For protocol details, see
[skills.list](protocol/extensions.md#skillslist-session_id).
