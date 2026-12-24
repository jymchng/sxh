# Protocol: permissions, modes, grants and workspace trust

This page documents the permission surface of the daemon: permission modes,
the approval prompt context, grants and rules, protected paths, and workspace
trust. Questions and plan approval are in [interactions.md](interactions.md).

The daemon is authoritative. A client never decides whether a tool may run; it
shows what the daemon asks, and sends the decision of an authorised human.

## Capability strings

`runtime.capabilities.features` contains:

| String | Meaning |
|---|---|
| `permission_modes` | `permission_mode` is enforced for every tool call; `runtime.capabilities.permission_modes` lists the accepted modes. |
| `permission_grants` | `permission.approve` accepts `scope`, `rule` and `then_mode`; approvals carry `title`, `risk`, `reason`, `effects`, `grant_options`, `then_modes` and `applied`. |
| `permission_local_grants` | Claude Code 2.1.339's answers: `grant_options` entries carry `settings_rules`, `add_dir`, `then_mode` and `hint`; the scope `local` writes the rule to the project's `.sxh/settings.local.json`; `then_mode` accepts `auto`; approvals carry `about`; the session config key `permission_bypass_started`. |
| `permission_amend` | the input of `permission.approve {updated_input}` is evaluated again before the call runs: the tool's schema, its resource, path and effects, then the policy (deny rules, protected paths, the working-directory blocks, the daemon's own state). A deny refuses the call (an error result for the model, a `permission.blocked` entry) although the approval was given; allow and ask pass, since the approver answered for this input. A client offers editing a command before approving only with this feature. |
| `approval_updated_input` | `permission.approve` accepts `updated_input` (a JSON object): the approved call runs with that input instead of the model's (Claude Code's `updatedInput`), in the spelling of the tool the model called; the tool's own validation runs on it again. `applied.updated_input` records it. Any other value is -32602. |
| `skill_prompts` | a `Skill` call on a skill with allowed-tools, disallowed-tools or hooks asks, as Claude Code 2.1.354 does (a skill of text alone does not): approvals carry `about.skill` (its name) and `about.description`, and offer the scope `local`, which writes `Skill(<name>)` to `.sxh/settings.local.json`. |
| `mcp_skill_versions` | approvals of a `Skill` call on a skill an MCP server serves carry `about.mcp_skill` (name, server, version, files, changed) and offer the grant scope `user`, which writes `Skill(<name>@<version>)` to the user settings file ([extensions.md, MCP skill versions](extensions.md#mcp-skill-versions)). |
| `permission_rules` | `permission.rules.list`, `permission.rules.add` and `permission.rules.remove` exist. |
| `permission_blocked` | Policy denials are recorded (`permission.blocked`) and listed by `permission.blocked.list`. |
| `auto_mode` | The `auto` permission mode exists ([Auto mode](#auto-mode)): `session.create` takes `interactive`, `permission.rules.list` returns `auto_mode`, tool results carry `auto_mode`, `permission.blocked` has the source `classifier`, and a plan may be approved with `next_mode: "auto"`. |
| `auto_default_nudge` | An interactive session whose permission mode comes from the user's settings (`permissions.defaultMode` `default`, `acceptEdits` or `plan`, or a top-level `"defaultMode": "default"`) while auto mode is available carries `metadata.auto_default_nudge` (that mode). A client asks once, as Claude Code 2.1.341, "Make auto mode your default permission mode?": Yes writes `permissions.defaultMode: "auto"` to the user settings (`settings.update`) and switches the session to `auto`; the client records `hasSeenAutoDefaultNudge` in `~/.sxh.json` either way. A project's default mode does not ask. |
| `auto_mode_unchecked` | `permission.blocked` carries `auto_mode_unchecked` for a call auto mode refused without a safety check, so it was not judged unsafe (Claude Code's `permission_denials[].auto_mode_unchecked`): `"no_check_in_session"` when the check does not run for the session (no classifier, or deny rules and `autoMode` lists too large to send), `"no_verdict"` when it gave no verdict on this call, as in an outage. A call refused because the conversation is too long for the check has no such field. |
| `permission_blocked_card` | `permission.blocked` and `subagent.blocked` carry `after_turn_card`, and `permission.blocked.retry` takes `scope` and `child_session_id`: the answers of the after-turn card about a call auto mode blocked ([The after-turn card](#the-after-turn-card-scope)). |
| `permission_blocked_retry` | `permission.blocked.retry` exists: the user approves calls the auto mode classifier blocked, for a retry, without adding a rule ([`permission.blocked.retry`](#permissionblockedretry)). |
| `auto_mode_rules` | `permission.rules.list` returns `auto_mode.sections` (the classifier's rule lists with their sources), rules carry `auto_off`, and `permission.auto_mode.critique`, `permission.auto_mode.rules` and `permission.auto_mode.reset` exist. |
| `auto_mode_setup` | `permission.auto_mode.setup.status`, `.propose`, `.cancel` and `.write` exist ([Auto mode setup](#auto-mode-setup-permissionauto_modesetup)). |
| `permission_outside_reads_choice` | Auto mode's one-time choice about reads outside the working directories: approvals carry `deny_options`, `permission.approve` takes `scope: "outside_reads"`, `permission.deny` takes `block_outside_reads`; approvals the daemon answers by itself carry `auto_block` ([Prompts that answer themselves](#prompts-that-answer-themselves)). |
| `tool_paths_outside` | The file tools accept any path, relative to the workspace root or absolute. A path outside the working directories is decided by the policy (verdict source `working_dirs`, see [Paths outside the working directories](#paths-outside-the-working-directories)) instead of refused by the tool. |
| `tool_read_before_write` | `Edit` and `Write` refuse an existing file the session has not read with `Read`, or that changed on disk since, before any permission prompt, with Claude Code's texts ([edit-grep](../cc-parity/edit-grep.md)). |
| `tool_grep` | `Grep` takes Claude Code Grep's input (`pattern`, `output_mode`, `-A`/`-B`/`-C`, `-n`, `-i`, `-o`, `type`, `multiline`, `head_limit`, `offset`) and gives its output; `query`, `regex` and `max_hits` still work. |
| `tool_read` | `Read` is Claude Code's Read: `cat -n` numbered lines (`N\t<line>`), `offset`/`limit`, 256 KiB and 25000-token limits with its texts, `allow_large`, empty-file and offset-past-end reminders, images (as image blocks), PDFs (`pages`), notebooks (cells with outputs) ([read-glob-notebook](../cc-parity/read-glob-notebook.md)). |
| `tool_glob` | `Glob` is Claude Code's Glob: matches sorted by modification time, at most 100 with its truncation note, `No files found`, an absolute pattern searches below its folder. |
| `tool_notebook_edit` | `NotebookEdit` (Claude Code's NotebookEdit: `replace`, `insert`, `delete` one cell) exists; like `Edit` it needs a prior `Read` of the notebook, unchanged since. `Edit` refuses a `.ipynb` file. |
| `permission_settings_policy` | The daemon applies `permissions.blockWritesOutsideWorkingDirectories`, `permissions.denyInsteadOfPrompting` and `allowManagedPermissionRulesOnly` ([Settings that tighten the policy](#settings-that-tighten-the-policy)): `permission.rules.list` rules carry `not_in_effect`, and `permission.blocked` carries `deny_instead_of_prompting`. |
| `workspace_trust` | `workspace.trust.get` and `workspace.trust.set` exist; `session.create` may fail with `-32006`. |
| `trust_disclosures` | `workspace.trust.get` reports `repo_root` and `disclosures` (the directory trust prompt of `/cd` and `/add-dir`). |
| `repository_trust` | Trust is recorded per git repository as well as per folder (Claude Code 2.1.341). `workspace.trust.get` reports `repo_root` as the repository (its main worktree's folder, or a bare repository's folder), `repo_trusted`, `repo_holds_home` and `repo_higher_up`; `workspace.trust.set` on a repository's root covers its folders and its linked worktrees, and is accepted for a repository that holds the home folder. EnterWorktree asks with the `WorktreeTrust` approval before it uses a worktree of an untrusted repository nested in the launch directory. |
| `trust_adds` | `workspace.trust.get` `disclosures.adds` lists what else the folder brings once trusted (Claude Code 2.1.351's "⚠ This folder adds skills or plugins, …" line). |
| `inherited_trust_rules` | A folder trusted only through the decision of a folder above it (`workspace.trust.get` `inherited: true`) loads its project and local settings without `permissions.allow` and `permissions.additionalDirectories` until the folder itself is trusted (`workspace.trust.set` on it), as in Claude Code 2.1.341; each ignored list is a settings diagnostic. Clients ask about those rules when `disclosures` lists any (at start: "No, continue without these permissions"; after `/cd`: "Now in a new directory:"). |
| `external_imports` | `workspace.imports.get` and `workspace.imports.set` exist: whether the instruction files of a project may import files outside it ([workspace.md](workspace.md)). |
| `session_create_untrusted` | `session.create` and `session.create_worktree` take `untrusted: "allow"` from a client that cannot ask its user; `workspace.trust.get` reports `home`, and the home folder cannot be trusted permanently. |

## Configuration

```json
{
  "permissions": {
    "default_effect": "allow",
    "default_mode": "default",
    "allow_bypass": false,
    "interaction_timeout": "0s",
    "rules": [
      {"tools": ["Bash"], "effect": "ask"},
      {"effects": ["write"], "effect": "ask"},
      {"tools": ["Bash"], "resources": ["git status *", "ls *"], "effect": "allow"}
    ]
  },
  "workspace": {"require_trust": true}
}
```

| Key | Default | Meaning |
|---|---|---|
| `permissions.default_mode` | `default` | Mode of a session whose `permission_mode` is not set. `bypassPermissions` is only accepted here together with `allow_bypass: true`. When the key is not set at all, a session created with `interactive: true` starts in `auto` ([Auto mode](#auto-mode)). |
| `permissions.disable_auto_mode` | `false` | Removes the `auto` mode: no session starts in it, `session.configure` refuses it, and a session left in it is treated as `default`. Not valid together with `default_mode: "auto"`. |
| `auto_mode` | built-in rules | The auto mode classifier: its rule lists, model and options. See [Auto mode](#auto-mode). |
| `permissions.allow_bypass` | `false` | Lets a controller select `bypassPermissions`. Without it only a client attached as **admin** may. |
| `permissions.interaction_timeout` | `0s` (none) | The daemon's deadline for a question, plan approval or elicitation nobody answers in any client: it then expires unanswered. Separate from the terminal's idle timeout of a question (`askUserQuestionTimeout`), see [interactions.md](interactions.md#idle-timeout-of-a-question). |
| `permissions.rules[].tools` | none | Tool-name globs. |
| `permissions.rules[].effects` | none | Tool effect classes (`read`, `write`, `shell`, `network`, `agent`). A rule with effects matches only tools declaring one of them. A rule needs `tools`, `effects` or both. |
| `permissions.rules[].resources` | none | Optional resource patterns. A rule with resources matches only calls whose resource matches one of them. |
| `workspace.require_trust` | `true` | `session.create` on an untrusted workspace fails with `-32006`, so the client asks its trust question first (as Claude Code always does). `false` creates sessions anywhere; project configuration still loads only in a trusted workspace. Env `SXH_REQUIRE_TRUST`. See [Enforcement](#enforcement). |

**Shipped default rules.** `default_effect` is `allow`, and two rules ask:
`Bash` (every shell command) and every tool declaring the `write`
effect (`Write`, `Edit`, `NotebookEdit`, and area tools that write). In
`default` mode a file edit
therefore shows an "Edit file" / "Create file" prompt; `acceptEdits` allows
file edits without asking. Reads (`Read`, and `Glob`/`Grep` when they are
opted in) are allowed. Read, Write and Edit of the session's plan file (in
plan mode) and below its memory directories are allowed without a rule, as
Claude Code allows them. A configuration that sets
`permissions.rules` replaces the shipped rules.

## Permission modes

The mode is session configuration (`Session.config.permission_mode`), set with
`session.configure {session_id, permission_mode}` (role: controller) and
reported by the durable event `session.config_changed {session_id, changed:
{permission_mode}, by}`. An empty value clears it back to
`permissions.default_mode`. The mode is read for every tool call, so a change
applies to the next tool call of a running turn.

| Mode | Behaviour |
|---|---|
| `default` | Rules decide. This is the manual mode; `manual` is accepted as its name in `session.configure`, `permissions.default_mode` and `permissions.defaultMode`, and stored as `default`. |
| `acceptEdits` | File edit tools (`Write`, `Edit`) on paths inside the working directories and common file commands inside the workspace (`mkdir`, `touch`, `mv`, `cp`, `rm`, `rmdir` with every path inside the workspace) are allowed without asking. Everything else follows the rules. |
| `plan` | Tools that write or execute are **denied**; the denial names `ExitPlanMode`. A [read-only shell command](#read-only-shell-commands) is allowed. Read, network and agent tools follow the rules. |
| `dontAsk` | Whatever would ask is denied. Nothing prompts. |
| `bypassPermissions` | As Claude Code 2.1.337's: everything is allowed without a prompt and without a classifier, protected paths and paths outside the working directories included. A deny rule still denies, an ask rule of the settings files still asks, and `rm`/`rmdir` of a critical path is still confirmed. Needs an admin attachment or `permissions.allow_bypass`. |
| `auto` | Nothing routine prompts: read-only calls, edits inside the working directories and calls an allow rule covers run; every other call that would ask is decided by a classifier (a side request to a model), which allows or denies it. See [Auto mode](#auto-mode). |

With the command sandbox on (`sandbox.enabled`, [sandbox](sandbox.md)),
`sandbox.auto_allow` turns the *ask* of a shell command that runs sandboxed
into *allow* (verdict source `sandbox`), and `dangerously_disable_sandbox`
makes a shell call ask in every mode. Deny rules, plan mode and `dontAsk`
are never relaxed.

Errors of `session.configure` for this key: `-32602` for an unknown mode,
and `-32004` (`message: "denied"`) when `bypassPermissions` is requested by
a client whose attachment on the session is not **admin** and
`permissions.allow_bypass` is off, or when `auto` is requested where auto
mode is turned off (`data.message`: `auto mode is disabled by <source>`).
Nothing in the call is applied then.

A session whose parent session (subagent lineage) is in plan mode is treated as
being in plan mode, whatever its own setting. A teammate of an agent team is
the exception: it has its own mode, and its subagents follow the teammate
(agents.md §7, "Teammate plan approval").

While a session is in plan mode the daemon appends a plan-mode section to the
system prompt of every model call. It tells the model to explore, to write
nothing, and to present its plan with `ExitPlanMode`.

### Read-only shell commands

As in Claude Code 2.1.339, a shell command that only reads runs without
asking in `default`, `acceptEdits`, `plan` and `auto` mode (verdict source
`mode`, reason `read-only command`; `auto` keeps its own reason), and plan
mode never denies it. Each simple command (split on `;`, `&&`, `||`, `|`
and newlines; `timeout`, `nohup`, `time`, `nice` and `xargs` wrappers
stripped; a here-document body is data, not commands) must be one of
Claude Code's read-only commands (`xargs` with a wildcard as its program
is not read-only: "xargs could run a different program"):

- with any arguments (none containing `<>()$`|{}&;`): `cal uptime cat head
  tail wc stat strings hexdump od nl id uname free df du locale groups nproc
  basename dirname realpath cut paste tr column tac rev fold expand unexpand
  fmt comm cmp numfmt readlink diff true false sleep type expr seq tsort pr
  echo ls cd`;
- alone: `pwd whoami alias`; exactly: `sxh -h`, `sxh --help`, `node -v`,
  `node --version`, `python --version`, `python3 --version`, `ip addr`;
- with only the safe flags of Claude Code's allow-list: `grep egrep fgrep
  rg sort uniq sha*sum base64 jq file tree which date hostname sed`
  (printing scripts only) `find` (no `-exec`, `-delete`, `-fprint…`)
  `printf test fd fdfind man help ps netstat ss lsof pgrep tput arch
  history ifconfig`;
- `git` with `status log diff show shortlog blame describe rev-parse
  rev-list ls-files ls-tree ls-remote cat-file merge-base grep whatchanged
  name-rev cherry count-objects show-ref for-each-ref diff-tree diff-files
  diff-index check-ignore version help`, the listing forms of `branch`,
  `remote`, `tag`, `stash list|show`, `config --get*|--list`, `reflog` and
  `worktree list` (never `-c`, `--output`, `--exec`, `--ext-diff`,
  `--textconv`);
- `gh pr view|list|diff|checks|status`, `gh issue view|list|status`, `gh
  run|workflow|release view|list`, `gh repo view`, `gh auth status`, `gh
  api` with GET only (no `--web`);
- `docker ps|images|logs|inspect`.

It is not read-only with a redirection, a variable or command
substitution, a subshell, a here-document, a background job, an
environment assignment or an unbalanced quote, with more than one `cd`, or
with `cd` and `git` together ("Compound commands with cd and git require
approval to prevent bare repository attacks"); `git` also asks in a
directory with bare-repo indicators (`HEAD`, `objects` and `refs` outside a
`.git` folder). `git status`, `diff` and `log` ask (outside `auto`) when
the repository's top folder is neither trusted nor inside a working
directory, as when only a folder inside the repository is trusted (Claude
Code 2.1.349). A read-only command that names a path outside the working
directories, a matching ask rule, a deny rule, `dontAsk`'s refusal of
what would ask and a `permissions.default_effect` of `deny` keep their effect;
an allow rule that also matches gives the verdict its own source. The
managed `allowManagedPermissionRulesOnly` setting does not turn this off
(Claude Code's classifier is not a rule).

This is text matching, not a sandbox.

## Evaluation order

For every tool call the daemon evaluates, in this order:

1. **Explicit deny.** A deny rule from any source (session grant, workspace
   grant, settings file, configuration) denies. Nothing overrides it.
2. **Plan mode** denies writers.
3. **Settings `ask` rules** (`permissions.ask` of the
   [settings files](../config.md)) ask, in every mode; no grant or allow
   rule silences them.
4. **The other modes.** `bypassPermissions` allows; `acceptEdits` allows
   file edits inside the working directories and workspace file commands.
5. **Session grants.**
6. **Workspace grants.**
7. **Settings `allow` rules** (`permissions.allow`).
8. **Configuration rules** (the daemon configuration file).
9. **`permissions.default_effect`.**

Within a grant layer or the configuration rules the most specific matching
rule wins: an exact tool name beats a glob, more literal characters beat
fewer, then the more specific resource pattern; ties go to the most
restrictive effect (deny, ask, allow). Rule order in the configuration file
does not matter. Settings rules have no specificity: deny beats ask beats
allow, as in Claude Code. Their syntax (`Tool(specifier)`, Claude Code tool
names as aliases, gitignore-style file rules, `domain:` rules) is described
in [../config.md](../config.md#permission-rules).

Three adjustments apply to the result:

- **Paths outside the working directories** (below) ask unless an allow
  rule that names the path, or a settings or configuration rule on the
  tool, allowed the call (steps 5 to 9).
- **Protected and critical paths** (below) are never allowed without asking
  (outside `bypassPermissions`, which writes protected paths), unless an
  allow rule names exactly that resource; no rule lifts a critical path.
- In `dontAsk`, a remaining "ask" becomes a denial.
- In `auto`, a remaining "ask" goes to the classifier, with the exceptions
  listed under [Auto mode](#auto-mode).

`AskUserQuestion` and `ExitPlanMode` never need an approval of their own
(only an explicit deny rule blocks them).

### Rule patterns

A rule is `{tool_pattern, resource_pattern?, effect}`.

- `tool_pattern` is a glob over the tool name (`*`, `?`, `[...]`).
- `resource_pattern` is matched against the call's resource: the path of a
  file tool, the command of `Bash`. `*` matches any run of characters
  (including `/`), `?` one character, `\` escapes the next character. Empty
  matches everything.
- Paths are also matched cleaned and relative to the workspace root, so
  `src/*` matches `/work/proj/src/a.go` in workspace `/work/proj`.
- Shell commands are matched per simple command, wrappers stripped. An
  **allow** rule covers a compound command only when every part matches it and
  nothing in the command is unreadable or redirected to a file. An allow
  rule does not see through `xargs` (Claude Code 2.1.347): `Bash(rm *)`
  does not cover `find . | xargs rm`, which asks; when nobody is asked
  (`dontAsk`, `-p`) the refusal reads `Permission rules already allow rm,
  but not through xargs. Run rm itself instead, with each file's path
  written out (no wildcards, braces or $(...)).` (2.1.348). The body of a
  here-document is not matched by any rule (2.1.349). An **ask** or
  **deny** rule applies when the whole command or any part matches. A pattern
  ending in ` *` also matches the bare command (`npm test *` matches `npm
  test`). A pattern without wildcards matches only that exact command.
- An allow grant must name a tool with at least one literal character.
- A rule on a command (`Bash(touch:*)`) does not cover a wildcard in what
  touch, mkdir, rm, rmdir, mv, cp, `sed -i` or tee write: such a call asks.
  A rule on the whole tool (`Bash`) covers it.
- **File edit tools** (settings rules, Claude Code 2.1.354): an allow rule
  `Edit`, `Write` or `NotebookEdit` allows that tool alone; `Edit(path)`
  allows every tool that writes the file, and a read-only command whose
  output is redirected to it; `Write(path)`, `NotebookEdit(path)` and
  `MultiEdit` allow nothing. In deny and ask rules `Edit` and `NotebookEdit`
  cover every file edit tool and `Write(path)` covers `Write`.
- **MCP parameter rules** (Claude Code 2.1.352): a deny or ask rule
  `mcp__<server>__<tool>(<param>:<pattern>)` in the settings names one
  parameter of one MCP tool's input. The text in parentheses is split at
  its first `:` (`a:b:c` is the parameter `a` with the pattern `b:c`).
  The rule matches a call whose parameter is present and not null and:
  a string that, trimmed, equals the pattern with letter case ignored
  (`*` is any run of characters, line breaks included; no other
  character is special); a number or boolean by its JSON text (`5` and
  `5.0` are `5`); a list with an item that matches; an object always.
  Parentheses in an allow rule on an MCP tool, or on a whole server
  (`mcp__gh(…)`, `mcp__gh__*(…)`), make the rule unusable, and the
  settings diagnostics say `Parentheses in an MCP rule work only in deny
  and ask rules on one tool, as in mcp__server__tool(param:value). Use
  "mcp__gh__create" without parentheses. For all tools of a server, use
  "mcp__gh__*" for the server "gh", or "mcp__gh__create__*" for a server
  named "gh__create"` (for a whole server: `… Use "mcp__gh" without
  parentheses, or use "mcp__gh__*" for all tools`).

### Cd rules

Capability string: `cd_rules`. `Cd` is not a tool of the model: its rules
say where `session.move` (the `/cd` command) may move a session, as in
Claude Code 2.1.337.

- A deny rule `Cd` turns `/cd` off. A deny rule `Cd(pattern)` excludes
  the directories the pattern matches; it is tried against the path as
  given and against the resolved one.
- When any allow rule `Cd(pattern)` exists, `/cd` is limited to the
  directories that match one of them (the resolved path only). An allow
  rule `Cd` allows every directory. A deny rule wins over an allow rule.
- Ask rules do not apply, and neither do rules that are not in effect
  (`allowManagedPermissionRulesOnly`).

A pattern is rooted like a file rule's: `//abs` at the filesystem root,
`~/x` at the daemon user's home, `/x` at the root of the rule's source
(the project root for a project or local settings rule, the folder of the
settings file for a user, managed or flag settings rule, the session's
primary root for any other rule), and anything else at the session's
working directory. Below its root, `*` is
one path segment, a leading `**/` any number of folders, a trailing `/**`
the folder and everything below it, and `**` anything; letter case is
ignored. Examples: `Cd(~/code/*)` (the folders directly in `~/code`),
`Cd(~/code/**)` (`~/code` and everything below).

### Settings that tighten the policy

Three keys of the [settings files](../config.md) tighten the evaluation
above as in Claude Code 2.1.337.

**`permissions.blockWritesOutsideWorkingDirectories`** (any settings
file; `true` in any of them wins). The file tools that write (`Write`,
`Edit` and `NotebookEdit`) refuse, in every mode and whatever the allow rules and
grants, right after the deny rules (verdict source `settings`):

- a write outside the working directories, or through a link that leads
  outside them: `<path> is outside <working directories>; the
  permissions.blockWritesOutsideWorkingDirectories setting blocks writes
  outside the working directories. Ask the user to add the directory with
  /add-dir, or to remove that setting.` (`<path> resolves through a
  symlink to <target>, which is outside …` for a link). The files sxh
  keeps for the session are not refused: its plan file
  (`~/.sxh/plans/<slug>.md`), its background job folder
  (`~/.sxh/jobs/<short id>`) and the project's auto-memory folder
  (`~/.sxh/projects/<project>/memory`); a write there is decided as
  without the setting. sxh has no scratchpad folder;
- a write to a settings file, inside the working directories too, since
  a settings file can lift the block: `.sxh/settings.json`,
  `.sxh/settings.local.json`, `.claude/settings.json` and
  `.claude/settings.local.json` in any folder, the user and managed files
  of sxh and Claude Code, any `.json` file of a managed
  `managed-settings.d` folder (every `.json` file while that folder
  cannot be resolved), and those folders themselves: `<path>: Writes to
  Claude Code settings files are blocked while
  permissions.blockWritesOutsideWorkingDirectories is on, because a
  settings file can lift that block. While a managed settings folder
  cannot be resolved, any .json file counts as one.`

Shell commands, MCP tools and hooks are not limited.
`EnterWorktree` and `ExitWorktree` are not offered to the model. Once a
session saw the setting on, the block stays on for it and its subagents
until the daemon stops: removing the setting during the session does not
lift it.

**`permissions.webFetchAllowRulesSkipAsk`** (managed settings only;
Claude Code 2.1.345). The settings rules are read in the order deny,
ask, allow, so an ask rule on `WebFetch` asks for every site. With this
key `true`, a `WebFetch(domain:…)` allow rule that covers the call's
host answers before the ask rules: the allowed sites are fetched without
a prompt, the others still ask. Deny rules come first as always, and an
allow rule on the whole tool names no site and lifts nothing.

**`permissions.denyInsteadOfPrompting`** (user settings, `--settings`
and managed settings; project and local settings are ignored; `true` in
any of them wins). Nobody is waited for. Deny and allow rules, grants,
the permission mode and the auto mode classifier decide first; a call
that would then prompt goes to the `PermissionRequest` hooks, which may
still allow or deny it; otherwise it is denied at once, no approval is
created, a `permission.blocked` event with `deny_instead_of_prompting:
true` records it, and the model is told, the turn carrying on:
`Permission for this tool use was denied. It requires approval, and this
session has no approval surface — nobody can answer a permission prompt
here — so it was denied automatically. The action was NOT performed; do
not claim it succeeded, and do not retry it: this action, and anything
else that requires approval, will be denied the same way for the rest of
this session. Tell the user what was blocked and why you needed it, then
continue with the parts of the task that do not require approval. What
required approval: <the prompt's reason>`. After 20 such refusals in a
row in a session (no call went through in between) the turn is
cancelled. `AskUserQuestion`, `EnterPlanMode` and `ExitPlanMode`
are not offered to the model, and an MCP server's request for input
(elicitation) is cancelled. Subagents inherit the setting.

**`allowManagedPermissionRulesOnly`** (managed settings only). Only the
managed settings add allow rules. The rules of every other settings file
(user, project, local, a profile, the session's and the daemon's
`--settings`) are ignored, deny and ask rules included. The command
line's rules (`sxh --allowedTools` and `--disallowedTools`: the session
config key `cli_permission_rules`, scope `cli`,
[launch-flags.md](launch-flags.md)) keep their deny rules, as Claude Code
keeps `--disallowedTools`; their allow rules are ignored. Session and workspace grants
and the daemon configuration's rules keep their deny and ask rules; their
allow rules are ignored, as Claude Code ignores every permission update
whose destination is not the managed settings. Prompts offer only `once`
in `grant_options` and no `then_modes`. Ignored rules stay in
`permission.rules.list` with `not_in_effect: true`. The `allowed-tools`
of a command or skill (`turn.submit` `command.allowed_tools`, a skill's
frontmatter while its turn runs, a command's own shell commands) allow a
call only where the daemon itself recorded the rule as trusted: the
command or skill comes from the managed folder, from sxh (bundled or
built-in), or from a plugin of an official marketplace or one that the
managed `enabledPlugins` enables. `Turn.metadata.command_trusted_tools`
lists those rules; clients cannot set it. The others are not in effect,
in the turn's subagents too; deny rules (a skill's `disallowed-tools`)
stay. These per-turn rules are not in `permission.rules.list`;
`commands.render` reports the ones it ignored as `allowed_tools_ignored
{tools, from, reason: "managed_rules_only"}` (feature
`allowed_tools_ignored`).

### Paths outside the working directories

The working directories of a session are its workspace root and its
additional roots (`session.add_dir`, `sxh --add-dir`, `/add-dir`,
`permissions.additionalDirectories` of the settings files). As in Claude
Code, the file tools (`Read`, `Write`, `Edit`, `NotebookEdit`, and
`Glob`/`Grep` through their `path`
parameter) accept any path: relative to the workspace root, absolute, or
`~/…`. The tool does not refuse a path outside the working directories; the
policy decides it. A path is outside when, as written or with its symbolic
links resolved (the longest existing prefix), it is not below a working
directory: a link inside the workspace that leads out is outside.

| Mode | Read outside | Write outside |
|---|---|---|
| `default` | asks | asks |
| `acceptEdits` | asks | asks (only edits inside are auto-allowed) |
| `plan` | asks | denied (plan mode) |
| `dontAsk` | denied | denied |
| `bypassPermissions` | allowed | allowed |
| `auto` | asks | the classifier decides |

Unchanged for such a call: deny rules (matched on the path as written and on
where its links land; `Read(//etc/**)` also covers a search below `/etc`),
settings ask rules, protected and critical paths (a write to `~/.bashrc` or
to a `.git` directory asks outside `bypassPermissions`), and the daemon's own state
(denied). In the other modes the call asks unless an allow rule lifts it:

- a grant or rule whose resource pattern covers the path (an allow rule
  must cover where its links land too), such as the grant the prompt offers
  for the file's directory, or a settings rule `Read(//srv/data/**)`;
- a settings or configuration rule on the tool (`Read`, `Edit`).

`permissions.default_effect` and a tool-wide grant (`Yes, allow all
Edit calls during this session`, given for a call inside) do not lift
it.

The verdict of such an ask has `source: "working_dirs"` and the reason

```
sxh requested permissions to read from /etc/hosts, but you haven't granted it yet.
```

(`write to` for a write; also for a link that leads outside: Claude Code
2.1.351 adds no second sentence). The prompt
title is the tool's (`Read file`, `Edit file`, …); a write has `risk:
"medium"` and no `then_modes`. `grant_options` offers,
besides `once`, a `session` and a `workspace` grant for the directory
(`{tool_pattern: "Read", resource_pattern: "/srv/data/*"}`), labelled as
Claude Code labels them: `Yes, allow reading from /srv/data during this
session` / `Yes, and always allow reading from /srv/data in this workspace`,
and for a write `Yes, and always allow access to /srv/data for this session`
/ `… in this workspace`. A search outside, or a path whose links lead elsewhere, is
approved once only. A preview (`tool.preview`, edit hunks) is not computed for
a file outside before the decision.

A file the daemon keeps for the calling session (a background command's log,
a saved command output) is not outside: `Read` reads it without asking.

**Shell commands** may touch any path, as in Claude Code; only the working
directory is kept inside (a `cd` that leaves the working directories is reset,
see [shell.md](shell.md)). An allow rule or grant (`cat *`) does not cover a
command that names an absolute or `~` path outside the working directories as
an argument of a path command (`cat`, `ls`, `cp`, `rm`, `grep`, `find`, …) or
as an output redirection: the command asks, with the reason

```
cat in '/etc/passwd' needs approval. The path is outside the working directories for this session (/work/proj). Allowing runs the command as written.
```

and `acceptEdits` does not auto-allow it. A rule on the whole tool
(`Bash` or `Bash` without a specifier, like Claude Code's bare
`Bash` allow rule), `bypassPermissions` and the sandbox (`sandbox.auto_allow`)
apply as usual. Relative paths (`../x`) are not checked: the gate does not
know the shell's working directory at run time.

A tool called without the permission gate (a direct call in tests) keeps to
the workspace and reports `path … escapes workspace root …`.

### Protected and critical paths

As Claude Code 2.1.346's safety check (OWN-066,
[study](../cc-parity/protected-paths-2.1.346.md)), a write to a protected
path asks in `default`, `acceptEdits` and `plan` (in `plan` before the
plan-mode refusal); `auto`, and `plan` running auto underneath, hand it
to the classifier; `dontAsk` refuses it; `bypassPermissions` writes it
without asking. A path is protected when, compared without case:

- one of the components of its absolute path (working directory or not)
  is `.git`, `.sxh`, `.vscode`, `.idea`, `.husky`, `.cargo`,
  `.devcontainer`, `.yarn`, `.mvn` or `.lefthook` (`.sxh` plays the role
  of Claude Code's `.claude`; `.claude` itself is an ordinary folder for
  sxh, TOOL-74);
- two components in a row are `.config/git`, `.docker/config.json`,
  `.docker/contexts` or `.docker/cli-plugins`;
- its base name is one of `.gitconfig`, `.gitmodules`, `.bashrc`,
  `.bash_profile`, `.bash_login`, `.bash_logout`, `.bash_aliases`, `.zshrc`,
  `.zprofile`, `.zshenv`, `.zlogin`, `.zlogout`, `.profile`, `.envrc`,
  `.mcp.json`, `.sxh.json`, `.npmrc`, `.yarnrc`, `.yarnrc.yml`,
  `bunfig.toml`, `.bunfig.toml`, `.pnpmfile.cjs`, `.pnp.cjs`, `.pnp.js`,
  `.pre-commit-config.yaml`, `lefthook.yml`, `lefthook.yaml`,
  `.lefthook.yml`, `.lefthook.yaml`, `gradle-wrapper.properties`,
  `maven-wrapper.properties`, `.devcontainer.json`, `pyrightconfig.json`,
  `.bazelrc`, `.bazelversion`, `.bazeliskrc` or `.ripgreprc`.

A file tool's path is checked as written and where its links land. For
`Bash` the check covers output redirections and the arguments of file
commands (`cp`, `mv`, `rm`, `tee`, `sed -i`, `ln`, `chmod`, …), resolved to
absolute paths.

Not protected, as in Claude Code: the session's plan file and its memory
files (read and written without asking in every mode), `.ssh`,
`.github`, `.githooks`, `.env`, `CLAUDE.md`, `AGENTS.md`.

The `reason` is Claude Code's text with sxh's name:
`sxh requested permissions to write to <path>, but you haven't granted it
yet.` for the settings files (`settings.json`, `settings.local.json` of the
project's or the home's `.sxh`) and the project's `.sxh/skills`,
`.sxh/agents` and `.sxh/commands`; `sxh requested permissions to edit
<path> which is a sensitive file.` for the others. A client shows no
reason line for these texts, as Claude Code's prompt does not.

The prompt is an ordinary one: `risk` is the call's own (an edit is
`low`, so the prompt focuses `Yes`). A file edit offers Claude Code's
answers: in a `.sxh` folder the folder answer below; elsewhere in
`default` the switch to `acceptEdits` (which keeps asking for the
protected path); outside the working directories the directory answers.
A shell command writing a protected path is approved `once`.

`rm` and `rmdir` on a critical path always ask, in every mode, and no
allow rule lifts them ("cannot be auto-allowed by permission rules").
The approval's `reason` is the prompt's warning line, as Claude Code
2.1.352 words it: `Dangerous rm operation on critical path: <path>`
(`rmdir` for rmdir) or `Dangerous rm operation on working directory or
its ancestor: <path>`, where the path is the argument made absolute
(`~` and `$HOME` are the home folder, a relative path starts at the
shell's directory, a trailing `/` or `/*` stays). The home folder is a
critical path even when the project is below it. When the user answers
No on Opus 5.5 and later or on Fable, the refusal the model reads ends
with `Note: The permission prompt had this warning, which the user may
refer to:`, the warning line and `Whatever they asked for earlier, they
may not want this action in any form now, and a changed version could
run without asking them. So run one only if they now explicitly ask for
the suggestion, a safer version or the action itself. If they just tell
you to go on, in whatever words, they may mean without this step, so ask
first.` Where nobody is asked (a block, `dontAsk`), the reason is
Claude Code's text for the kind of path:

- the shell's working directory, the workspace root (the directory sxh
  was started in) or a parent of either, or a bare wildcard over one of
  them (Claude Code 2.1.348): `This command could remove the working
  directory, the directory sxh was started in, or one of their parent
  directories. This requires explicit approval and cannot be auto-allowed
  by permission rules.` + blank line + `If you meant to remove only a
  link, run rm on the link with no trailing slash.` (a trailing slash
  follows a link to its folder);
- the filesystem root or a top-level folder: `This command would remove a
  mounted drive, the folder that holds mounted drives, or a file or folder
  at the top level of a drive. …` + `If you meant something deeper inside,
  name it by its full path.`;
- the home directory when it holds neither: `This command could delete a
  whole drive, your home folder, or a top-level folder. This requires
  explicit approval and cannot be auto-allowed by permission rules.`

Such a request has `risk: "high"`, can only be approved once, and
the classifier does not answer it.

**The rm guard** (Claude Code 2.1.347): every shell command the daemon
runs (Bash, `!` commands, monitors, `process.start`) has
`<data_dir>/rm-guard` first on `PATH`. Its `rm` refuses, with `This
command could delete a whole drive, your home folder, or a top-level
folder.` on stderr and exit status 1, to remove the home folder, a folder
that holds it, the filesystem root, a mounted drive or a top-level folder,
also from a script or `bash -c`; anything else runs the real `rm`. It is
not installed when the data directory lies in the temporary directory
(Claude Code: not with a temporary config folder). Tools never write into
that folder. In `auto` and `bypassPermissions` that
prompt answers itself ([Prompts that answer
themselves](#prompts-that-answer-themselves)).

`permission.rules.list` returns the protected names in `protected`.

One exception, as in Claude Code: a file edit in the project's `.sxh` folder
or in `~/.sxh` also offers a `session` answer (`Yes, and allow sxh to edit
files in this project's .sxh folder for this session`, or `… in its ~/.sxh
folder …`) with the rule `{tool_pattern: "Edit", resource_pattern:
"<folder>/*"}`. The grant it leaves allows every file edit tool in that
folder for the session, in every mode except `plan` (where the edit asks,
as in Claude Code 2.1.346); a settings ask rule still asks.

## Approvals

`permission.requested` (durable) and the approval objects returned by
`permission.list {session_id?, state?}`, `permission.get {approval_id}`,
`permission.approve` and `permission.deny` carry, besides the Phase 0 fields (`id`/`approval_id`,
`session_id`, `turn_id`, `tool`, `operation`, `resource`, `state`, `call_id`,
`input`, `summary`, `requested_by`, `expires_at`, …):

| Field | Type | Meaning |
|---|---|---|
| `title` | string | `Bash command`, `Edit file`, `Create file`, `Overwrite file`, `Read file`, `Fetch` or `Tool use`. |
| `risk` | `low`\|`medium`\|`high` | High risk: removal of a critical path, `sudo`, `rm -r/-f`, `git push --force`, `git reset --hard`, `git clean`, `chmod -R`, a download piped into a shell. A high-risk prompt should focus `No`. |
| `reason` | string | Why the request asks (the rule, the default policy, or the protected path's text: `sxh requested permissions to …`, which a client does not show). |
| `effects` | string[] | The tool's declared effects (`read`, `write`, `shell`, `network`, `agent`). |
| `grant_options` | object[] | The answers the daemon offers, in the order to show them, with Claude Code 2.1.339's texts ([permission-prompts](../cc-parity/permission-prompts.md)): `{scope, rule?: {tool_pattern, resource_pattern?}, label, settings_rules?, add_dir?, then_mode?, hint?}`. Always contains `once`. `scope` is `once`, `session` (a grant kept for the session) or `local` (the rules of `settings_rules`, as written in a settings file, are added to `permissions.allow` of the project's `.sxh/settings.local.json`: Claude Code's "Yes, and don't ask again for: …"). `add_dir` is a directory the answer adds to the session's working directories; `then_mode` the mode it switches to (`acceptEdits`, `auto`); `hint` a second line for the option. A client sends back `scope` and `then_mode` only; it does not invent patterns. `local` is not offered in an untrusted workspace or when the local settings are turned off. `user` (feature `mcp_skill_versions`) writes the rules of `settings_rules` to the user settings file: an MCP skill's "Allow this version of <name> (saved in your user settings)". |
| `about` | object | `{name, description}` of the tool when its prompt explains it: an MCP tool's `<server> — <title>` and its description (Claude Code's "About the … Tool:" block). With `default_no: true` a client offers `No`, selected, then `Yes`, and shows `reason` under the description: a redirect URL Claude submits to `mcp__<server>__complete_authentication` (Claude Code 2.1.354). Such a request asks in every permission mode, whatever rule allows the tool, and offers `once` only. |
| `then_modes` | string[] | The "approve and switch" option to show: `["acceptEdits"]` for a low-risk file edit in `default` (a protected path included, as in Claude Code 2.1.346; not in a `.sxh` folder, which offers the folder answer, nor outside the working directories), else empty. |
| `applied` | object | After a decision: `{scope, grant_id?, rule?, then_mode?}`. `{}` before. |
| `escalated` | bool | On `permission.requested` only, present when the ask is more than the default question: an ask rule the user wrote, a protected path, a path outside the working directories, a sandbox escape (Claude Code's matched ask rule or decision reason). A daemon following this session as a remote agent does not relay such a prompt ([agents.md §2.5](agents.md#25-remote-agents-isolation-remote)). |
| `requested_by` | string | `remote_agent` for a remote agent's prompt relayed here: offers `once` only, and no PermissionRequest hook answers it. |
| `deny_options` | object[] | Present when a refusal has variants: `{id, label}`. Today only the choice about reads outside the working directories has them ([Reads outside the working directories](#reads-outside-the-working-directories)). |
| `auto_block` | bool | True while a pending approval is one the daemon will block by itself at `expires_at` ([Prompts that answer themselves](#prompts-that-answer-themselves)). |

The `reason` of a prompt raised by an ask rule of a settings file reads as
Claude Code's, on two lines: `Rule <rule as written> from <source> says to
ask.` and `/permissions to update rules`; in auto mode `Rule <rule> from
<source> overrides auto mode.` and `/permissions to let auto mode decide`.
`<source>` is `user settings`, `shared project settings`, `project local
settings`, `command line arguments` (the flag scope), `enterprise managed
settings` or `<scope> settings`. A rule of the managed settings always
"says to ask" and has no second line.

### `permission.approve`

Role: **approver** on the approval's session.

Params:

| Field | Type | Meaning |
|---|---|---|
| `approval_id` | string | Required. |
| `note` | string | Optional comment passed to the model. |
| `scope` | `once`\|`session`\|`local`\|`user`\|`workspace`\|`outside_reads` | Default `once`. `session` and `workspace` also create a grant; `local` writes the offered `settings_rules` to `.sxh/settings.local.json` and `user` to the user settings file (each refused when the request does not offer it). `outside_reads` only where the request offers it. `workspace` is no longer offered in `grant_options`; it stays for clients that send it. |
| `rule` | `{tool_pattern, resource_pattern?}` | The grant's rule (`session` and `workspace` only). Omitted: the rule the daemon offered for that scope in `grant_options`. A given rule must match the approved call. |
| `updated_input` | object | Optional (feature `approval_updated_input`): the call runs with this input instead of the model's; it is checked again first (feature `permission_amend`). Any other JSON value is `-32602`. |
| `then_mode` | `acceptEdits`\|`default`\|`auto` | Approve and switch the session's permission mode (`auto` only where auto mode is available and the request offers it). Any other value (including `bypassPermissions`) is `-32602`. |

The decision, the grant (with `permission.grant_added`) and the mode change
(with `session.config_changed {changed: {permission_mode}, by}`) are committed
in one transaction, serialized with the session's other updates. Result: the
approval with `applied`. A `session` grant's rule lasts as long as the
session (`session.delete` removes it); a `workspace` grant applies to every
session with the same workspace path and survives restarts and the deletion
of the session it was created through. A shell write to a protected path,
the removal of a critical path, or a high-risk command offers `once` only.

Errors: `-32602` invalid `scope`, `rule` or `then_mode`, or a scope the request
does not offer (a high-risk request is `once` only); `-32002` the approval is
already resolved (the first decision wins); `-32001` unknown approval;
`-32000`/`-32004` not attached or not an approver.

### `permission.deny`

Role: approver. Params `{approval_id, note?, block_outside_reads?}`. The
tool call fails with the note as the reason the model sees.
`block_outside_reads: true` is accepted only for the choice about reads
outside the working directories (`-32602` elsewhere).

### Prompts that answer themselves

As in Claude Code 2.1.337, two kinds of prompt do not hold up an
unattended session. Their approval has `auto_block: true` and an
`expires_at` 120 seconds ahead; when nobody answers, the approval expires
(`permission.expired`) and the call is blocked:

- the prompt after a run of classifier blocks
  ([denial limits](#the-classifier)): the first one of a run only. At
  expiry the call is blocked as the classifier decided (its denial text,
  `permission.blocked` with `source: "classifier"`). A later prompt of
  the same run waits as any approval does, and so does the prompt of the
  session's total limit, which resets both counts. A call that passes
  ends the run.
- the confirmation of `rm`/`rmdir` on a critical path in `auto` and
  `bypassPermissions`. After 3 such prompts of a session expired, the
  next one is refused without asking, and the model is told how many
  went unanswered. `SXH_DISABLE_DANGEROUS_RM_TIMEOUT=1` in the daemon's
  environment turns this off: the confirmation waits.

Clients show the time left: `⚠ sxh will automatically block this request
in M:SS, to avoid holding up an unattended session`.

### Approval events

| Event | Durable | Payload additions |
|---|---|---|
| `permission.requested` | yes | all fields above |
| `permission.approved` | yes | `resolved_by`, `note`, `applied` |
| `permission.denied` | yes | `resolved_by`, `note` |
| `permission.expired` | yes | the approval timed out; expiry never approves |
| `permission.cancelled` | yes | `reason`: `requesting execution cancelled` (the turn was cancelled), `daemon restart`, or `permission mode changed` (the session's permission mode changed while the prompt was open and the new mode answers the call; Claude Code 2.1.353, D353-33) |
| `permission.grant_added` | yes | `{grant_id, scope, session_id, workspace_path, tool_pattern, resource_pattern, effect, created_by, source_approval_id, created_at}` |
| `permission.grant_removed` | yes | the same plus `removed_by` |
| `permission.blocked` | yes | a call denied without asking (deny rule, `plan`, `dontAsk`, the auto mode classifier): `{session_id, turn_id, call_id, tool, resource, summary, title, reason, source, rule_id, mode, risk, effects}`. A classifier block has `source: "classifier"`, the classifier's reason in `reason`, and `classifier: {category, stage, model}`; a call blocked because the classifier gave no usable answer has `classifier: {unavailable: true, …}`. A block the after-turn card asks about has `after_turn_card` (`"always"`, `"session"`, `"review"`; feature `permission_blocked_card`). A call refused without a safety check also has `auto_mode_unchecked`: `"no_check_in_session"` or `"no_verdict"` (feature `auto_mode_unchecked`). |
| `permission.blocked.approved` | yes | `{session_id, sequences, calls, retry}`: blocked calls the user approved for a retry (`permission.blocked.retry`); they leave `permission.blocked.list`. |
| `subagent.blocked` | no | on every ancestor of a subagent session: the child's `permission.blocked` payload of a classifier block plus `child_session_id`, `sequence` (the block in the child's log) and, for a shell command, `after_turn_card` ([agents.md](agents.md)). |

While an approval waits, the owning turn is `WAITING_FOR_APPROVAL`
(`turn.status_changed {reason: "approval"}`), and an ephemeral
`agent.progress {phase: "awaiting_approval", approval_id, tool, call_id,
summary, title, risk}` is published.

## Rules

### `permission.rules.list`

Role: read (no attachment). Params `{session_id}`. Result:

```json
{
  "session_id": "ses_…",
  "mode": "default",
  "mode_source": "session",
  "modes": ["default", "acceptEdits", "plan", "dontAsk", "bypassPermissions", "auto"],
  "bypass_allowed": true,
  "default_effect": "allow",
  "rules": [
    {"id": "grt_…", "source": "session", "tool_pattern": "Bash",
     "resource_pattern": "npm test *", "effect": "allow", "removable": true,
     "created_by": "cli-1", "source_approval_id": "apr_…", "created_at": "…"},
    {"id": "grt_…", "source": "workspace", "tool_pattern": "Edit",
     "resource_pattern": "src/*", "effect": "allow", "removable": true,
     "workspace_path": "/work/proj"},
    {"id": "config:0", "source": "config", "tool_pattern": "Bash",
     "effect": "ask", "removable": false}
  ],
  "protected": {"dirs": [".git", "…"], "files": [".bashrc", "…"]}
}
```

`mode_source` is `session`, `parent` (plan mode inherited from the parent
session), `settings` (`permissions.defaultMode` of a settings file, or
`bypassPermissions` forced back to `default` by
`permissions.disableBypassPermissionsMode`) or `default`. Rules of the
settings files are listed with `source: "settings"` and the extra fields
`rule` (as written), `scope`, `file` and `match`
([settings.md](settings.md#effect-on-other-methods)); they are changed
with `settings.update`. `bypass_allowed` says whether the calling client (by its
attachment on the session) may select `bypassPermissions`. Rules are listed in
evaluation order. Configuration rules have ids `config:<n>`, are not removable,
and carry `tool_effects` when they select tools by effect (the shipped write
rule is `{"tool_pattern": "*", "tool_effects": ["write"], "effect": "ask"}`).
With the feature `auto_mode` the result also has `auto_mode`
([Auto mode](#auto-mode)). With `auto_mode_rules` a rule has
`auto_off: true` while the session is in auto mode and the rule is one
auto mode ignores (an allow rule that would let arbitrary code past the
classifier); clients leave such rules out of their allow list.
With `permission_settings_policy` a rule has `not_in_effect: true` when
managed settings set `allowManagedPermissionRulesOnly` and the rule is one
it ignores ([Settings that tighten the policy](#settings-that-tighten-the-policy)).
Errors: `-32602` without `session_id`; `-32001` unknown session.

### `permission.rules.add`

Role: **approver**. Params `{session_id, scope: session|workspace,
tool_pattern, resource_pattern?, effect: allow|ask|deny}`. Result `{rule}`
and the durable event `permission.grant_added` on the session.
Adding a rule identical to an existing one returns the existing rule. A
workspace rule applies to every session with the same workspace path and
survives restarts; a session rule lasts as long as the session.

Errors: `-32602` invalid scope, pattern or effect, or an allow rule whose
tool pattern has no literal character (use `bypassPermissions` instead).

### `permission.blocked.list`

Role: read. Params `{session_id, limit?}` (default 50, at most 200). Result
`{blocked: [...]}`, newest first: each entry is a `permission.blocked`
payload plus `sequence` and `occurred_at` (Unix nanoseconds). A client uses it
for a "Recently blocked" view and offers a rule (`permission.rules.add`) or a
retry. Calls approved with `permission.blocked.retry` are not listed.

### `permission.blocked.retry`

Feature `permission_blocked_retry`. Role: **approver**. Params
`{session_id, sequences: [int], retry?: bool, idempotency_key?}`:
`sequences` are entries of `permission.blocked.list` that the auto mode
classifier blocked (`source: "classifier"`).

As in Claude Code's `/permissions` ("Approving adds no rule"), the
approval becomes part of the conversation and nothing else: the model is
told `Permission granted for this exact command only, as one whole string:
"<command>". … You may now retry this exact command if you would like.`
(`call` for a tool other than the shell; plural for several). No grant is
created, and the classifier reviews the retried call like any other,
reading the user's grant in the transcript.

The items, as Claude Code 2.1.341 (PERM-40; all `local_command` items of
command `permissions` with a `retry` object `{calls, text?,
at_next_prompt?, record?, hidden?}`):

- The notice (`display: "displayOnly"`, `retry` without `text`): the
  row `∷ Told sxh it may retry <calls>. …` (`At your next prompt, sxh will
  be told …` with `at_next_prompt: true`). It is appended at once, while a
  turn runs too, and the model never reads it. `item_id` names it.
- On an idle session, then the `/permissions` record (`retry.record:
  true`, empty stdout): drawn `❯ /permissions`; the model reads the
  record (caveat, command, `(no content)`) and, for an approval, the
  grant (`retry.text`) after it. `retry: true` then starts a turn at once
  (source `system`, trigger `permission_retry`) with the grant as its
  input; its user item's `retry.drawn: true` says it draws no row.
- While a turn runs (`at_next_prompt: true`), the grant alone waits in a
  hidden record (`retry.hidden: true`, no row) appended when the turn
  ends: the model reads it with the next prompt; no turn starts, for a
  retry either.

Result `{calls: [string], at_next_prompt: bool, turn_id?, item_id?}`, and
the durable event `permission.blocked.approved`. Errors: `-32602` without
`sequences`, or for a call that was not blocked by auto mode; `-32001`
unknown session or sequence; `-32002` a closed session.

#### The after-turn card (`scope`)

Feature `permission_blocked_card` (Claude Code 2.1.351, captured signed
in: docs/cc-parity/captures/cc-2.1.351/signedin). When a turn of a main
session ends on a call auto mode blocked, a terminal client shows a card
above the prompt. The daemon decides at the block whether the card asks:

- `permission.blocked` carries `after_turn_card`: `"always"` for a
  single shell command (the card offers a rule for the exact command),
  `"session"` for a compound one (a pipe, `&&`, `;`, or a construct no
  rule is offered for), `"review"` for a call that is not a shell command
  (one row naming `/permissions`, no answer). It is absent for a call
  that starts a subagent, a subagent's own call, a session nobody can be
  asked in (`-p`, `dontAsk`), and a command already answered on a card in
  the session. The model's denial then is the card's text (it is told to
  end its turn on that call, and not to ask the user itself); without the
  field it is the usual denial.
- `subagent.blocked` (on the ancestors of a subagent) carries `sequence`
  (the block in the subagent's log) and, for a shell command,
  `after_turn_card` (`"always"` or `"session"`): the ancestor's card asks
  when one of its turns ends after the subagent has finished.
- The client shows the card for the turn's last call only.

The answer is `permission.blocked.retry` with `scope` and exactly one
sequence: `{session_id, sequences: [int], scope: "once" | "session" |
"always", child_session_id?, idempotency_key?}`. `child_session_id` names
the subagent whose log holds the sequence (it must be a descendant of
`session_id`). The daemon:

- appends the notice row (a `local_command` item of command
  `permissions`, `display: "displayOnly"`, `retry: {calls, scope,
  notice?}`): `∷ Told sxh it may retry <command>. Auto mode checks it
  again; this adds no rule.` for `once`; `retry.notice` `Allowed for this
  session.` for `session` and `Saved a rule for this project.` for
  `always` (the client saves `Bash(<command>)` with `settings.update`
  before it answers `always`);
- starts a turn (source `system`, trigger `permission_retry`) whose input
  is the grant: the `/permissions` grant followed by ` This covers one
  run.` (`once`) or ` It covers the rest of this session, in this folder
  ("<cwd>"), but never another person's pull request or code from one.`
  (`session`, `always`), and for a subagent's command ` A subagent made
  this call. Run it yourself, not through a subagent.`; while a turn
  runs the grant waits for the next prompt (`at_next_prompt`);
- takes the block off `permission.blocked.list`
  (`permission.blocked.approved`), and gives a later block of the same
  command in the session no card.

The answer is for the folder of the block (`permission.blocked` carries
`cwd`, the folder the session's shell was in). When the answering
session's shell is elsewhere (a subagent's folder), `once` moves the
shell back and the grant adds ` The shell is back where the call was
blocked.`; `session` and `always` leave the shell and the grant reads `…
in this folder ("<folder>", where it was blocked. The shell is now in
"<shell folder>"), but never …`. When that folder is gone or outside the
session's roots, or the shell cannot go back, nothing is recorded and
the result is `{calls, not_run}` with Claude Code's sentence (`The call
that auto mode blocked was not run: …`), which the client shows. These
folder cases follow Claude Code 2.1.351's texts; their joining is
inferred (no capture reached them).

No `/permissions` record is written. The classifier reviews the retry
like any call (the user's grant is in the transcript; a saved rule lets
the exact command through). Errors: `-32602` for another `scope`, more
than one sequence, a call that is not a shell command auto mode blocked,
or a `child_session_id` that is not a subagent of the session.

### `permission.rules.remove`

Role: **approver**. Params `{session_id, rule_id}`. Only a session grant of
that session or a workspace grant of its workspace can be removed. Result
`{removed: true, rule}`. Errors: `-32001` unknown rule (including a
configuration rule or a rule of another session).

## Auto mode

Feature `auto_mode`. The mode follows Claude Code 2.1.337's auto mode
([study](../cc-parity/permission-modes.md)): routine calls run without a
prompt, and a classifier (a side request to a model) decides the calls
that would otherwise ask.

### Where it applies

- **Start mode.** `session.create {…, interactive: true}` marks a session
  created by a person's terminal. Such a session starts with
  `permission_mode: "auto"` unless `permissions.default_mode` is set in
  the daemon configuration, a settings file sets
  `permissions.defaultMode`, auto mode is turned off, the session has a
  parent, or the call names a mode. Without `interactive` a session
  starts as before (`permissions.default_mode`, else `default`).
- **Turning it off.** `permissions.disable_auto_mode: true` (daemon
  configuration) or `permissions.disableAutoMode: "disable"` (any settings
  file). `session.configure {permission_mode: "auto"}` then fails with
  `-32004`, and a session whose stored mode is `auto` is evaluated as
  `default` (`mode_source: "settings"`).
- **Subagents** inherit the mode of their parent session.

### What decides a call

| Call | Verdict |
|---|---|
| Matches a deny rule; removal of a critical path; a floor of the managed settings | as in every mode |
| Write to a protected path | the classifier decides (Claude Code 2.1.346: its safety check is `classifierApprovable`) |
| Matches an ask rule somebody wrote for it: a settings `ask` rule, an ask grant, or a configuration ask rule that names resources | asks. For a settings rule the `reason` is `Rule <rule> from <scope> settings overrides auto mode.` and, on a second line, `/permissions to let auto mode decide`. The broad configuration rules (the shipped "shell and writes ask") are what the classifier replaces |
| Read-only tool; shell command on the [read-only command](#read-only-shell-commands) that names no path outside the working directories | allowed, no classifier |
| File edit inside the working directories, and the file commands `acceptEdits` allows | allowed, no classifier. Not an edit of a script that a `PreToolUse` or `PermissionRequest` command hook of the settings runs (or of a folder that holds one): that goes to the classifier (Claude Code 2.1.346) |
| A `PreToolUse` hook answered `allow` | a hook of the settings or of a plugin approves the call, no classifier; the allow of a hook that a skill, a command or an agent declares in its frontmatter is ignored and the classifier decides (Claude Code 2.1.345). Deny rules, ask rules somebody wrote and the floors above still hold |
| A `PermissionRequest` hook answered `allow` (a prompt was raised) | the allow of a hook of the settings or of a plugin approves; the allow of a hook that a skill, a command or an agent declares is ignored (also in plan mode that uses the classifier), and the session's conversation gets a system item `{subtype: "hook_allow_ignored", level: "warning", text: "Auto mode ignored an approval from a skill's, command's, agent's, or plugin's hook. A hook in settings can still answer most prompts."}` (Claude Code 2.1.346) |
| Matches an allow rule or grant | allowed, no classifier. Ignored for a shell call in auto mode: an allow rule on the whole tool or on any command, and a wildcard rule whose prefix is an interpreter or a command runner (`python`, `python3`, `node`, `deno`, `tsx`, `ruby`, `perl`, `php`, `lua`, `npx`, `bunx`, `npm run`, `yarn run`, `pnpm run`, `bun run`, `npm exec`, `pnpm dlx`, `bash`, `sh`, `zsh`, `fish`, `ssh`, `eval`, `exec`, `env`, `xargs`, `sudo`; also `npm *` and `pyth*`). A rule that names one exact command is kept |
| Read outside the working directories by a file tool (`Read`, `Glob`, `Grep`) | the one-time choice ([Reads outside the working directories](#reads-outside-the-working-directories)), then allowed |
| Start of a subagent | the classifier |
| Anything else that would ask | the classifier |

`auto_mode.classify_all_shell` (or `autoMode.classifyAllShell: true` in any
settings file) sends every shell command that is not read-only to the
classifier, whatever the allow rules say. The [sandbox](sandbox.md) wraps
commands as in the other modes, but `sandbox.autoAllowBashIfSandboxed`
approves nothing in auto mode (nor in plan mode that uses the
classifier): a sandboxed command is checked like any other, and a
settings ask rule on all of `Bash` asks (Claude Code 2.1.345).

### The classifier

For each such call the daemon sends up to two requests to the classifier's
model: `auto_mode.provider` and `auto_mode.model` when set, and the
session's provider and model when they are not set or that model fails.
No tools are offered. Each request is recorded as `usage.recorded` with
`purpose: "auto_mode"` ([turns.md](turns.md)): its tokens and cost count
for the session, not for the context window.

- **System prompt**: the monitor's instructions, the rules inside
  `<permissions>` (Environment, HARD BLOCK, SOFT BLOCK, ALLOW, the user's
  deny rules), the classification process, the output format and the
  session context (working directories).
- **User message**: the user's instructions when there are any (the
  CLAUDE.md files and the auto-memory index as the session's last model
  call read them, inside `<user_claude_md>`, after Claude Code's
  sentence that an entry which explicitly authorizes the specific action
  under review may count as the user's intent, while general
  encouragement does not: a go-ahead the user asked the agent to
  remember can so clear a soft block); a
  `<tools-used-before-summary>` block (the tools of the part a
  compaction summarised, `unreadable-tools-used-before-summary` when
  there is no record); then `<transcript>`, one JSON object per line,
  `</transcript>`, then the stage's instruction. Before a shell command
  that publishes to a repository (`git push`, `gh pr create`, …) a
  `{"meta":{"repoVisibility":{"remote":"owner/name","branch":"…","visibility":"public"|"private"|"internal"|"unknown"}}}`
  line stands just before the call (github.com is asked without
  credentials, 3 s, answers kept for a minute; `{"remote":"","visibility":"unknown"}`
  for a target that cannot be resolved). The transcript has the
  user's messages (`{"user": "…"}`), the messages of a delegating agent in
  a subagent session (`{"delegating_agent": "…"}`), the session's earlier
  tool calls (`{"<tool>": <input>}`; a shell call as its command text) and
  the call under review, last. Assistant text and tool results are not
  sent. At most 200 entries, each cut at 8 KiB.
- **Stage 1** (`max_tokens` 2112) screens without the allow rules and
  without user intent; `<block>no</block>` allows the call. Otherwise
  **stage 2** (`max_tokens` 10240) decides with the full process.
- **Answer**: `<block>yes|no</block>`, and for a block
  `<category>…</category><reason>…</reason>`. `<severity>N</severity>`
  (0 to 100) is read too: 50 and above blocks.
- A request that fails or cannot be read is retried once. `auto_mode.timeout`
  (default `60s`) bounds the whole decision.

Outcomes:

| Outcome | Effect |
|---|---|
| allow | The call runs. Its `tool_result` item has `auto_mode: {"decision": "allowed"}`. |
| block | The call does not run. The model gets `Permission for this action was denied by the auto mode classifier. Reason: <reason>` and guidance on going on without it; the `tool_result` item (`is_error: true`) has `auto_mode: {"decision": "blocked", "reason": "<reason>"}`; `permission.blocked` is recorded with `source: "classifier"`. |
| block, over the limit | After 3 consecutive blocks or 20 in the session (`max_consecutive_denials`, `max_total_denials`) the blocked call asks instead. `reason`: `Auto mode needs your confirmation for this command.` (`tool` for another tool), `<N> consecutive actions were blocked. Please review the transcript before continuing.`, an empty line, `Latest blocked action: <reason>`. An allowed call or an approval of this prompt resets the consecutive count. The first such prompt of a run [answers itself](#prompts-that-answer-themselves). |
| no answer (no provider, error, timeout, unreadable) | The call is **blocked**, as in Claude Code ("fails closed"). The model gets `Auto mode could not evaluate this action and is blocking it for safety — see the sxh-daemon log for details. This is not a judgment that the action is unsafe. …`, or for a provider error `<model> is temporarily unavailable (server error), so auto mode cannot determine the safety of <tool> right now. …`. The `tool_result` item has `auto_mode: {"decision": "unavailable"}`; `permission.blocked` is recorded with `source: "classifier"` and `classifier.unavailable: true`. These blocks count towards the limits. |
| the request is too long for the classifier's model | Where a person can be asked, the call is put to them with the reason `The conversation is too long for auto mode's check, so this needs your approval. Run /compact to shorten the conversation.` Elsewhere (print mode, `denyInsteadOfPrompting`, a background call) it is blocked: `Auto mode can't check this action because the conversation is too long for its safety check, so the action didn't run. …` (`classifier.error: "classifier_transcript_too_long"`). |
| the deny rules and `autoMode` lists exceed 1 MB | The call is blocked: `The permission rules and auto mode settings are too large to send to the check, so actions that need it are refused.` (`classifier.error: "settings_too_large"`). |

A classifier decision has verdict source `classifier`. Clients render
`auto_mode.decision`: `Allowed by auto mode` under the call's result, for
a block `Blocked by auto mode · /permissions to review` with the reason,
and for `unavailable` `Not run · auto mode's check had no usable answer`.

### Reads outside the working directories

Feature `permission_outside_reads_choice`. The first read of a file tool
outside the working directories in auto mode asks once, as Claude Code
2.1.337 does. The approval has the title `Read outside the working
directories`, Claude Code's explainer as its `reason`, and:

| Answer | Call | Effect |
|---|---|---|
| `Yes, and keep allowing any reads outside the working directories` | `permission.approve {scope: "outside_reads"}` | The read runs. The choice is remembered for this daemon's user: auto mode never asks again. No grant is created. |
| `Yes, but ask again next time` | `permission.approve {scope: "once"}` | The read runs. The session does not ask again; another session does. |
| `No, and block reads outside the working directories from now on` | `permission.deny {block_outside_reads: true}` | The read is refused, and `permissions.blockReadsOutsideWorkingDirectories: true` is written to the user settings. When that fails the block holds for the session and the model is told to tell the user. |
| `No, and ask again next time` | `permission.deny {}` | The read is refused; the next one asks again. |

`grant_options` holds the two approvals, `deny_options` the two refusals
(`{id: "block_outside_reads", label}` and `{id: "", label}`). Neither
refusal ends the turn.

With `permissions.blockReadsOutsideWorkingDirectories` set, the file
tools refuse a read outside the working directories in every mode
(verdict source `settings`), unless an allow rule names the path: `The
user chose to block reads outside the working directories
(permissions.blockReadsOutsideWorkingDirectories). Ask the user to add
the directory with /add-dir, or to remove that setting.` Shell commands
are not refused by the setting: in auto mode (and plan mode with the
classifier) the classifier decides them, one that names a path outside
included (Claude Code 2.1.349).

While a session is in auto mode the daemon appends a short section to the
system prompt of every model call: start working without waiting for
approvals, destructive or hard-to-undo actions still need the user's
explicit request, send nothing to places the user did not name, and do not
work around a block.

### Plan mode

A session that was started with `bypassPermissions`, or that entered it,
keeps the session config key `permission_bypass_started: "true"`
(`session.config_changed` announces it). In plan mode such a session is
not asked about the calls plan mode does not deny: they run, as Claude
Code's plan mode does in a session started with bypass permissions, and
clients show its notice ("Session was started with bypass permissions,
so plan mode won't ask before most edits or commands. …"). Plan mode
still denies writes.

With auto mode available, plan mode uses the same checks for the calls it
does not deny, for an interactive session whose default mode is `auto` or
`plan`, or that has no configured default (`auto_mode.use_during_plan`,
default true; `useAutoModeDuringPlan: false` in any settings file turns it
off). The payload of a plan interaction then has `auto_mode: true`, and
its answer may carry `next_mode: "auto"`
([interactions.md](interactions.md)); where auto mode is off that value is
`-32602`.

### Configuration

```json
{
  "auto_mode": {
    "allow": ["$defaults", "Running the project's own deploy script against staging is allowed."],
    "soft_deny": ["$defaults"],
    "hard_deny": ["$defaults"],
    "environment": ["$defaults", "Trusted internal hosts: *.corp.example"],
    "classify_all_shell": false,
    "use_during_plan": true,
    "provider": "",
    "model": "",
    "timeout": "60s"
  }
}
```

A rule is a plain sentence. The lists of the daemon configuration and of
the settings keys `autoMode.allow`, `autoMode.soft_deny`,
`autoMode.hard_deny` and `autoMode.environment` are joined, the
configuration first, as Claude Code joins its sources. The built-in rules
of a list apply when no source sets the list, or one of them has the
entry `"$defaults"`, which stands for the built-in rules at that place.
The settings keys are read from the user, flag, profile and managed
scopes, never from a project's or a local settings file (a repository
cannot loosen the rules that review it).

### `permission.rules.list` → `auto_mode`

```json
{
  "available": true,
  "disabled_by": "",
  "classify_all_shell": false,
  "plan_uses_auto": true,
  "custom": false,
  "provider": "local",
  "model": "gpt-6-luna",
  "max_consecutive_denials": 3,
  "max_total_denials": 20,
  "rules": {"allow": ["…"], "soft_deny": ["…"], "hard_deny": ["…"], "environment": ["…"]}
}
```

`rules` are the resolved lists for the session; `custom` says whether any
of them is configured; `disabled_by` names, in words, what turned the mode
off (`the daemon configuration (permissions.disable_auto_mode)`,
`the user settings (permissions.disableAutoMode)`).

With the feature `auto_mode_rules` the object also has `sections`, the
lists as configured, for a client that shows and edits them (Claude
Code's `/permissions` Auto mode tab):

```json
"sections": {
  "soft_deny": {
    "builtin": 72, "builtin_on": true, "control": "user", "source": "",
    "entries": [{"text": "Never touch the billing database.", "source": "user"}],
    "user": ["$defaults", "Never touch the billing database."], "user_set": true,
    "defaults": ["…"]
  },
  "allow": {…}, "hard_deny": {…}, "environment": {…}
}
```

`builtin` counts the built-in entries and `builtin_on` says whether they
apply. `control` says who decides that: `empty` (no source sets the
list), `user` (the user settings: a client switches it with
`settings.update` on `autoMode.<list>`, adding or removing
`"$defaults"`) or `other` (`source`: `config` or a settings scope).
`entries` are the configured entries other than `"$defaults"` with their
source; only `user` entries can be edited. `user` is the list as the user
settings set it, `defaults` the built-in entries.

### `permission.auto_mode.critique`

Feature `auto_mode_rules`. Role: read. Params `{model?}`. Asks a model
(the named one, else `auto_mode.model`, else the default model) to review
the custom rules of the user and managed settings and the daemon
configuration, as `claude auto-mode critique` does. Result `{custom:
bool, text, model}`; `custom: false` (and no request) when no rule is
configured.

### `permission.auto_mode.rules`

Feature `auto_mode_rules`. Role: read. Params `{}`. Result:

```json
{
  "defaults": {"allow": ["…"], "soft_deny": ["…"], "hard_deny": ["…"], "environment": ["…"]},
  "config":   {"allow": ["…"], "soft_deny": ["…"], "hard_deny": ["…"], "environment": ["…"]},
  "custom": false
}
```

`defaults` are the built-in rules; `config` the rules in use outside a
session (the daemon configuration and the user, flag and managed
settings, `"$defaults"` resolved); `custom` says whether any list is
configured. `sxh auto-mode defaults` and `config` print them.

### `permission.auto_mode.reset`

Feature `auto_mode_rules`. Transport: **admin** (the local socket).
Params `{apply?: bool}`. Result `{file, present, members: [{name,
entries}], removed}`: `file` is the user settings file, `present` whether
it has an `autoMode` section, `members` that section in the file's order
(`entries`: the length of a list, `-1` for another value). With `apply:
true` the section is removed, every other member of the file kept, and
the rules in use follow at once. `sxh auto-mode reset` shows the members,
asks, and applies.

### Auto mode setup: `permission.auto_mode.setup.*`

Feature `auto_mode_setup`. `/auto-mode-setup` ("Teach auto mode about
your environment", Claude Code 2.1.339): the daemon scans the project,
the recorded sessions and, when the user opts in, the shell history and
the other git repositories under the home directory, keeping names only
(command words, hosts, bucket and secret names; never raw command lines
or values). It sends that recon to the session's own model with Claude
Code's prompt and a JSON schema, checks the answer, and writes an
accepted proposal to `autoMode` of the user settings
(`~/.sxh/settings.json`). Nothing goes to Anthropic.

`permission.auto_mode.setup.status` — role: read. Params `{session_id}`.
Result `{available, has_existing, running, has_environment}`:
`available` is false where auto mode is turned off for the session;
`has_existing` says the user settings' `autoMode` has a non-empty
`environment`, `allow`, `soft_deny` or `hard_deny` (the dialog then asks
"add to them, or start fresh"); `running` that a scan of the session is in
progress; `has_environment` that some settings scope auto mode reads sets
`autoMode.environment` (the offer after repeated blocks is then not made).

`permission.auto_mode.setup.propose` — role: approver. Params
`{session_id, posture, depth, scope?, env?}`: `posture` is `enterprise`,
`open-source`, `personal` or `mixed` ("How you use sxh here": Work, Open
source, Hobby, Mixed); `depth` is `here`, `shell` (also the shell
history), `repos` (also the other repositories) or `both`; `scope`
defaults to `project`; `env` `{histfile, xdg_data_home, appdata}` names
the client's shell history locations. The call answers when the
proposal is ready (up to 15 minutes): `{ok: true, proposal:
{environment, allow, soft_deny, hard_deny, remove_from_permissions_allow,
notes, mode}}`, or `{ok: false, code, reason}` with Claude Code's codes
(`recon_failed`, `aborted`, `no_model`, `truncated`, `refused`,
`unexpected_stop`, `api_failed`, `parse_failed`, `invalid_proposal`,
`unknown_removal`) and texts, for instance `autoMode.environment must not
contain "$defaults". …`. A second scan of the same session is refused
while one runs. The model's usage is recorded with purpose
`auto_mode_setup`.

`permission.auto_mode.setup.cancel` — role: approver. Params
`{session_id}`. Result `{cancelled}`. Stops the session's scan; its
`propose` call answers `{ok: false, code: "aborted"}`. Cancelling the
`propose` request itself has the same effect.

`permission.auto_mode.setup.write` — role: approver. Params `{session_id,
mode?, autoMode?, removeFromPermissionsAllow?}`. `autoMode` `{environment,
allow?, soft_deny?, hard_deny?}` is written with `mode` `append` (the
existing environment entries are kept first; the default) or `replace`;
`removeFromPermissionsAllow` takes the listed rules out of
`permissions.allow` of the same file. Every other member of the file is
kept. Result `{ok: true, result: {filePath, autoModeKeysWritten,
environmentEntriesPreserved, permissionsAllowRemoved,
permissionsAllowNotFound, permissionsAllowSkipped, warnings},
config_command: "sxh auto-mode config"}` or `{ok: false, code, reason}`
(`no_user_settings_path`, `settings_file_invalid`, `write_failed`, and
the checks of the proposal). The rules in use follow at once.

## Workspace trust

A trust decision is a durable, daemon-owned record per directory, shared by
every client. The nearest decision among a path and its ancestors applies:
trusting a directory covers its subdirectories, and an explicit decision on a
subdirectory overrides it. Paths are canonical (absolute, symbolic links
resolved).

The daemon also reads Claude Code's record in the global file
(`~/.sxh.json`, `projects.<path>.hasTrustDialogAccepted`), with Claude
Code's precedence: at each directory from the path up, a daemon record
wins, then a `true` in the file (`decided_by: "global-file"`). Only `true`
counts; an entry for the home folder or a folder containing it is ignored;
and the file is ignored for a path that contains the file itself, so a
project can never trust itself by shipping one.

### `workspace.trust.get`

Role: read. Params `{path}` (absolute). Result:

```json
{
  "path": "/work/proj",
  "trusted": false,
  "decided": false,
  "inherited": false,
  "required": true,
  "loads": [
    {"kind": "instructions", "path": "/work/proj/AGENTS.md"},
    {"kind": "hooks", "path": "/work/proj/.sxh/hooks.json", "detail": "2 hook events"},
    {"kind": "mcp", "path": "/work/proj/.mcp.json", "detail": "1 server"},
    {"kind": "permissions", "path": "/work/proj/.sxh/permissions.json", "detail": "3 rules"}
  ]
}
```

`decided_path`, `decided_by` and `decided_at` are present when a decision
covers the path. `required` mirrors `workspace.require_trust`. `home: true`
is present when the path is the home folder of the daemon's user or contains
it (see [The home folder](#the-home-folder)).

`repo_root` (feature `trust_disclosures`) is the git repository that
contains the path, when it is not the path itself: trusting the path trusts
that repository. With feature `repository_trust` it is the repository's main
worktree folder (a linked worktree names the repository it belongs to; a
bare repository's worktree names the bare repository's folder), and three
fields follow:

- `repo_trusted`: a decision trusts the repository's root (or the path, when
  it is that root). A trusted repository covers its folders and its linked
  worktrees elsewhere, but not another repository inside it.
- `repo_holds_home`: the repository holds the home folder. Its root can be
  trusted with `workspace.trust.set` (the plain home folder cannot), and the
  record covers that repository's own folders.
- `repo_higher_up`: the folders above the path, up to the repository's top,
  with `.sxh/` or `.claude/` `skills` or `commands`. While the repository is
  not trusted, a session in a trusted folder below them loads those skills
  and commands without `allowed-tools` or hooks, and each shell expansion is
  replaced by "[shell command not run: this file is in <folder>, a folder this
  session does not trust. ...]".

A client asks as Claude Code 2.1.341 does: an untrusted path whose
repository is not trusted gets the repository's paragraph and "Yes, I trust
this folder and its repository", which sets the repository's root; a trusted
path whose repository is not trusted, with `repo_higher_up`, is asked again
with "No, continue without trusting the repository", which records nothing.
The repository's decision also appears under `projects[<root>]` of
`~/.sxh.json`.

### WorktreeTrust approvals

EnterWorktree, entering with `path` a worktree of a repository nested in the
launch directory that is not trusted, first raises an approval with `tool`
`WorktreeTrust`, `operation` `trust`, `resource` the repository and input
`{"path", "repository"}`. Every mode asks (a PreToolUse hook's allow and
allow rules do not answer it); `dontAsk` refuses; only "Yes" (once) is
offered. An approval records the repository as trusted (`decided_by`
`EnterWorktree`) and the tool goes on; a denial refuses the call, and a
client stops the turn as for any refusal. `disclosures` is what the project settings pre-approve, as
Claude Code's directory trust prompt lists it: `{allow_rules: {count, items,
sources}, additional_directories: {count, items, sources}, hook_sources,
command_helper_sources, env_sources, settings_files, unreadable?, adds}`. `allow_rules` are the
`permissions.allow` entries of `.sxh/` and `.claude/` `settings.json` and
`settings.local.json` plus the allow rules of `permissions.json`;
`additional_directories` the `permissions.additionalDirectories` entries;
`hook_sources` the files that configure hooks; `command_helper_sources` the
settings files that set `apiKeyHelper`, `awsAuthRefresh`,
`awsCredentialExport`, `gcpAuthRefresh` or `otelHeadersHelper`;
`env_sources` the settings files that set environment variables (`env`);
`settings_files` the settings files present. `hook_sources` also counts a
settings file with a `statusLine` command, and the home folder lists no
settings of its own (both as Claude Code 2.1.341's trust prompt). `count` counts before
duplicates are removed; sources are relative to the path. `unreadable: true`
says a settings file exists but cannot be read. `adds` (feature `trust_adds`) lists, in this order,
`skills` (a `skills` or `commands` folder of `.sxh/` or `.claude/`, even
empty, in the path or a folder above it up to its git root, the home
folder's own excluded), `agents` (an `agents` folder there), `plugins`
(project settings with a non-empty `enabledPlugins` or
`extraKnownMarketplaces`), `mcp_servers` (`enableAllProjectMcpServers`
true or a non-empty `enabledMcpjsonServers`) and `memory`
(`autoMemoryDirectory` set), as Claude Code 2.1.351's trust prompt
("⚠ This folder adds skills or plugins, adds agents, configures plugins,
pre-approves MCP servers, and changes where memory is saved").

`inherited: true` says the decision covering the path was made for a folder
above it. With feature `inherited_trust_rules` the path's own
`permissions.allow` and `permissions.additionalDirectories` (project and
local settings) are then ignored until the path itself is trusted; the rest
of its settings applies.

`loads` is a read-only listing of what trusting would load. Files are
detected, never executed. Kinds: `instructions` (`AGENTS.md`, `CLAUDE.md`,
`CLAUDE.local.md`, `.sxh/AGENTS.md`, from the workspace up to its git root),
`permissions` (`.sxh/permissions.json`, a `permissions` block in a settings
file), `hooks` (`hooks.json`, files under `hooks/`, a `hooks` block in a
settings file), `mcp` (`.mcp.json`, `mcp.json`), `commands` (`commands/**/*.md`),
`skills` (`skills/**/SKILL.md`), `settings` (`settings.json`,
`settings.local.json`). Configuration directories are `.sxh` and `.claude`.

### `workspace.trust.set`

Transport role: **admin** (the connection's role: local connections without
`auth.tokens` are admin; with tokens, `runtime.auth` with an admin token).
Params `{path, trusted}`; the path must be an existing directory. Result: the
same object as `get`. Errors: `-32602` relative path, not a directory, or
`trusted: true` for the home folder (or a folder containing it); `-32000` not
an admin connection.

### Enforcement

With `workspace.require_trust` (the default), `session.create` and
`session.create_worktree` on a workspace that no trusting decision covers
fail with error code **`-32006`**, message `untrusted_workspace` and
`data: {"path": "<canonical path>"}`. The client shows its trust dialog (with
the `loads` listing), calls `workspace.trust.set`, and retries. A workspace
explicitly set to `trusted: false` is refused the same way.

- A session in a new git worktree is decided by the folder the worktree
  stands for (the `workspace_path` of the request), not by the worktree's own
  path, and the check runs before git creates the worktree.
- A fork (`session.fork`) or a subagent of a session that exists is not asked
  again.
- `workspace.require_trust: false` switches the refusal off. Trust still
  decides whether project configuration is loaded.

**A client that cannot ask.** `session.create` and `session.create_worktree`
accept `untrusted: "allow"` (feature `session_create_untrusted`): a workspace
nobody has decided about is accepted, **and stays untrusted**: nothing is
recorded (a `-p` session still loads the project configuration, see below). A workspace somebody set to `trusted: false` is still refused. The
parameter counts only on an **admin** connection, the role that may call
`workspace.trust.set`; on any other connection it is ignored and the call
fails with `-32006` as without it. Any other value is `-32602`.

`sxh -p`, and `sxh` with its output piped or redirected, use it: they show no
trust dialog, as Claude Code ("The workspace trust dialog is skipped when
Claude is run in non-interactive mode (via -p, or when stdout is not a TTY)").
As Claude Code 2.1.337's print mode (which reads the folder of a
non-interactive run as trusted, bundle `Sg`), a `-p` session (session config
`mcp_non_interactive`, inherited by its subagents) loads the folder's project
hooks, commands, skills, plugins, agent definitions and `.mcp.json` servers
(pending ones used without asking) without a recorded decision; nothing is
recorded, and the next interactive `sxh` still asks (PROMPT-24). With
`--ignore-persisted-trust` (`ignore_persisted_trust`) a `-p` session reads the
folder as untrusted whatever was recorded, and pending `.mcp.json` servers
stay pending (bundle `uve`, `J_`). Project settings files load without their
`permissions.allow` entries until the folder is trusted. `sxh` with its output
piped or redirected (not `-p`) works with user-scope configuration only until
somebody trusts the folder in an interactive `sxh`. The linear interface on a terminal (`--linear`, a screen
reader) is not a non-interactive run and has no dialogs: it prints the
dialog's rows as Claude Code 2.1.353's screen reader mode does (`Permission
Required: Trust this folder?`, `> <path>`, the warning, the link, `y. Yes, I
trust this folder`, `n. No, exit`) and asks on a line, `Enter y/n:`; only `y`
or `yes` trusts. When nobody can answer (standard
input is not a terminal) it stops with
`sxh: <path> is not trusted yet; run sxh there once to review and trust it`.

`sxh` asks at every interactive launch in a workspace that needs the
decision, also when it continues a session there (`-c`, the `-r` picker,
`sxh agents`), as Claude Code does; `-r <id>` does not ask, because that
session may live in another folder. "No, exit" and Esc record nothing and
exit with status 0. The dialog is Claude Code's (2.1.337): `No, exit` first
and focused, then `Yes, I trust this folder`, no numbers, `Enter to confirm ·
Esc to cancel`, with "sxh" in place of "Claude Code".

#### The home folder

Trusting a folder covers everything below it, so a recorded Yes for the home
folder would trust every project of the user. As in Claude Code (whose dialog
there says "This is your home folder, so Yes lasts for this session only." and
saves nothing), the daemon refuses `workspace.trust.set` with `trusted: true`
for the home folder of its user and for any folder containing it (`-32602`),
and `workspace.trust.get` marks such a path with `home: true`. The sxh dialog
shows the same sentence there; Yes records nothing, and the sessions that run
of `sxh` creates in the home folder use `untrusted: "allow"`. The next `sxh`
in the home folder asks again. Unlike Claude Code, the home folder stays
untrusted during that run: project-scope files directly in it are not loaded
(user-scope configuration is). `trusted: false` can be recorded for the home
folder. A Yes recorded there by a daemon before this rule keeps applying
until it is replaced.

Other daemon modules (hooks, MCP, project commands) ask the `trust` application
module whether a workspace is trusted before loading project configuration:

```go
t, ok := app.Module("trust").(interface {
    Trusted(ctx context.Context, path string) (bool, error)
})
```

## Authorization summary

| Method | Transport | Attachment on the session |
|---|---|---|
| `permission.list`, `permission.get`, `permission.rules.list`, `permission.blocked.list`, `permission.auto_mode.critique`, `permission.auto_mode.rules`, `permission.auto_mode.setup.status`, `workspace.trust.get`, `workspace.imports.get` | — | — (reads) |
| `permission.approve`, `permission.deny` | — | approver (session of `approval_id`) |
| `permission.rules.add`, `permission.rules.remove`, `permission.blocked.retry`, `permission.auto_mode.setup.propose`, `permission.auto_mode.setup.cancel`, `permission.auto_mode.setup.write` | — | approver (`session_id`) |
| `permission.auto_mode.reset` | admin | — |
| `session.configure {permission_mode: bypassPermissions}` | — | controller, and admin unless `permissions.allow_bypass` |
| `workspace.trust.set`, `workspace.imports.set` | admin | — |

## Not implemented

Editing a request before approving it (PERM-05) is
`permission.approve {updated_input}` (features `approval_updated_input`
and `permission_amend`, above). OS-level sandboxing of shell commands
(PERM-17) is the command sandbox ([sandbox.md](sandbox.md)); shell rules
match text and are not a security boundary.

- Project permission files (`.sxh/permissions.json`) are listed by
  `workspace.trust.get` but not loaded. Project rules live in
  `.sxh/settings.json` (`permissions.allow/ask/deny`,
  [../config.md](../config.md)) and load for trusted workspaces.
