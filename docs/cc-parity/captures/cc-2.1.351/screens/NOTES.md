# Claude Code 2.1.351: the folder trust dialog's "adds" warning (2026-12-18)

Probed offline on 2026-12-18 for the a-tui finding: Claude Code 2.1.351
(`~/.local/share/claude/versions/2.1.351`) with a scratch HOME and
`CLAUDE_CONFIG_DIR`, a dummy `ANTHROPIC_API_KEY`, the parity stub
(tests/parity/cmd/parity-stub) as `ANTHROPIC_BASE_URL`, `HTTPS_PROXY` on a
dead local port and `NO_PROXY=127.0.0.1,localhost`. tmux 120x40 on a
private socket (`tmux -S`), screens taken with `capture-pane -e` once the
trust dialog was up. Workspaces are under `/var/tmp/scp/<case>`; nothing
private in the captures.

## Cases (`trust-adds-<case>.ansi`)

| case | workspace setup | warning line |
|---|---|---|
| w0 | empty folder | none |
| w1 | `.claude/skills/s1/SKILL.md` | adds skills or plugins |
| e1 | empty `.claude/skills/` | adds skills or plugins |
| w3 | `.claude/commands/c.md` | adds skills or plugins |
| w2 | `.claude/agents/ag.md` | adds agents |
| e3 | empty `.claude/agents/` | adds agents |
| w6 | skills and agents | adds skills or plugins and adds agents |
| a4 | workspace `a4/w4`, skills in `a4/.claude` (no git) | adds skills or plugins |
| a5 | workspace `a5/w`, agents in `a5/.claude` (no git) | adds agents |
| g1 | workspace `g1/r/sub` (git root `g1/r`), skills only in `g1/.claude` above the git root | none |
| g2 | g1 plus `g1/r/.claude/skills` (at the git root) | adds skills or plugins |
| t1 | the home folder's own `.claude/skills`, workspace `~/proj` | none |
| w5 | `enabledPlugins: {"foo@bar": true}` | configures plugins |
| x2 | `enabledPlugins` in `settings.local.json` | configures plugins |
| x3 | `extraKnownMarketplaces` | configures plugins |
| x4 | `enabledPlugins: {"a@b": false}` (non-empty) | configures plugins |
| y1 | `enabledPlugins: {}` | none |
| w8 | `enableAllProjectMcpServers: true` | pre-approves MCP servers |
| x1 | `enabledMcpjsonServers: ["m"]` | pre-approves MCP servers |
| y2 | `enabledMcpjsonServers: []` | none |
| w7 | `.mcp.json` only | none (the MCP dialog comes later) |
| w9 | `autoMemoryDirectory` set | changes where memory is saved |
| y3 | `enableAllProjectMcpServers: false`, `autoMemoryDirectory: ""` | changes where memory is saved |
| w10 | `.claude/output-styles/o.md` | none |
| w11 | `.claude/plugins/p/plugin.json` | none |
| w12 | `.claude/rules/r.md` | none |
| wa | skills, agents, plugins, MCP and memory | `adds skills or plugins, adds agents, configures plugins, pre-approves MCP servers, and changes where memory is saved` (wrapped at the margin) |
| wb | skills, an allow rule and a Stop hook | the allow-rule and hook lines first, the adds line after them |

## sxh

internal/trust/disclosures.go (`Disclosures.Adds`, sent as
`workspace.trust.get` `disclosures.adds`, feature `trust_adds`) and
internal/tui/dialogs/trust.go draw the same line; `.sxh/` folders count as
`.claude/` does. Tests: TestDiscloseAddsAsClaudeCode,
TestTrustDialogAddsAsClaudeCode.

## Connector rows and the agents view (`tasklist-*.ansi`, `agents-view-*.ansi`)

Same setup. `tasklist-running.ansi`, `tasklist-running-hint.ansi`: with
`--model claude-sonnet-4-6` (the task tools are on), the stub has the
model create two tasks, start the first and run `sleep 12`: the task list
under the spinner is `  ⎿ ` and a no-break space before `◼ Write alpha
file`, while the running call's hint keeps plain spaces (`  ⎿  $ sleep
12`). `tasklist-hidden-next.ansi`: after Ctrl+T the row is `  ⎿ ` and a
no-break space before `Next: Write beta file`. `agents-view-input.ansi`
and `agents-view-typed.ansi` (`claude agents`): the input row is `❯ ` with
a plain space (`❯ describe a task for a new session`, `❯ hi`), unlike the
main prompt's `❯` and a no-break space.
