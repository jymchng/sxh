# `claude plugin details <name>` (2.1.346)

Probe 2026-12-13, Claude Code 2.1.346, throw-away config folder, dummy
key. A plugin with skills (two with `allowed-tools`), a command, agents,
two hooks and one MCP server was installed from a local folder
marketplace (`claude plugin marketplace add <dir>`, `claude plugin
install kit@local-mkt`).

- `details.txt`: the output of `claude plugin details kit`. It is the
  2.1.337 output (bundle 2.1.337 `dTc`): name and version, description,
  source, "Component inventory", "Projected token cost" and the
  per-component table. It has no section on permissions.
- `claude plugin details --help`: `Usage: claude plugin details [options]
  <name>`, "Show a plugin's component inventory and projected token
  cost", only `-h, --help`. `--json` and `--plugin-dir` are refused
  (`error: unknown option`).
- `claude plugin details nope`: `Plugin "nope" not found. Run `claude
  plugin list` to see installed plugins, or pass --plugin-dir <path> to
  load one from disk.`, exit 1.
- The texts new in 2.1.346 ("To see all this plugin's permissions, ",
  "pass its name to `claude plugin details`", "To turn this plugin off,
  ", " (it comes with ", "Couldn't check this plugin's permissions. If
  you don't trust it, ", log "plugin grant notice failed: ") belong to a
  plugin grant notice (`grantNotice`, event `plugin_grant_notice`). It
  did not show in any of: `plugin install`, `plugin details`, `plugin
  validate`, or the permission prompt of a plugin skill with
  `allowed-tools` in manual mode (plugin installed, and loaded with
  `--plugin-dir`). The 2.1.346 bundle holds its strings only, so what
  shows it is not known.

sxh: `sxh plugin details <name>` is in
`internal/plugins/plugincli/manage.go` (details); test `TestPluginManageCLI`
row "details". The grant notice is not in sxh.
