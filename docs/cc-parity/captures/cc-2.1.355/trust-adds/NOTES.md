# Folder trust dialog of a folder that brings skills, agents, plugins, MCP servers and hooks (OWN-120)

Made 2026-12-25 with Claude Code 2.1.355 (linux-x64), offline and never
signed in: `env -i`, a new HOME and CLAUDE_CONFIG_DIR under
`/var/tmp/o120t` (`.claude.json` with `hasCompletedOnboarding: true`), a
dummy API key, `ANTHROPIC_BASE_URL` and `HTTPS_PROXY` on a dead local
port, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, `DISABLE_AUTOUPDATER=1`;
tmux on a private socket (`tmux -S`), 120x45, `capture-pane -e -p`.

The folder `/var/tmp/o120t/proj` (not a git repository, not in
`projects`) holds `.claude/skills/demo/SKILL.md`, an empty
`.claude/agents`, and `.claude/settings.json` with `enabledPlugins`,
`enableAllProjectMcpServers: true`, a `Stop` hook and an allow rule:
every condition of 2.1.351's line `⚠ This folder adds skills or plugins,
adds agents, configures plugins, pre-approves MCP servers, …`
([cc-2.1.351/screens](../../cc-2.1.351/screens/NOTES.md) `trust-adds-*`)
but the memory folder, with those of the hooks and rules warnings.

`trust-adds-2.1.355-120.ansi`: the dialog is the plain one, `Trust this
folder?`, the path, `Files here can run code without asking. Learn more:
…`, the two answers and the key line. No `⚠` line is drawn. The same
holds for 2.1.353 with hooks and allow rules
([cc-2.1.353/trust](../../cc-2.1.353/trust/NOTES.md) `trust-hooks`,
`trust-githooks`).

The 2.1.355 bundle still holds the phrases (`adds skills or plugins`,
`adds agents`, `configures plugins`, `pre-approves MCP servers`,
`changes where memory is saved`) and, beside the remote control texts,
`This folder adds … to the workspace in`, `This folder pre-approves`,
`This folder configures hooks that run commands, declared in`: where it
shows them is in compiled code and was not found; it is not the dialog
at launch.
