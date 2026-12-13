# The built-in guard `cc-plugin-sec-default@builtin` (Claude Code 2.1.346)

Probed 2026-12-13 for knowledge 22:90 and 07:73. Claude Code 2.1.346 ran
with a copy of an onboarded home (`CLAUDE_CONFIG_DIR`), a dummy API key
and a local recording stub as the API. The probe plugin `gp` was loaded
with `--plugin-dir`; it hooks `session.start`, `prompt.section`,
`classic.Stop` and `turn.complete`. The scratch folder's path is replaced
by `/tmp/xxxxxxxxxx` (same length).

No managed settings file was written under `/etc/claude-code`: that would
change this machine for every user. Managed settings came from
`--managed-settings '<json>'`.

| File | What it shows |
| --- | --- |
| `debug-no-managed.txt` | `-p --debug-file`, no managed settings: `cc-plugin-sec-default@builtin not seated: no managed settings and not a Team or Enterprise organization (none)`. All four hooks of `gp` ran. |
| `debug-inline-without-switch.txt` | `--managed-settings` with only `env`, and with `allowManagedModsOnly: false`: still not seated. Inline managed settings alone do not seat the guard. |
| `debug-managed-only.txt` | `--managed-settings '{"pluginConfigs":{"cc-plugin-sec-default@builtin":{"options":{"allowManagedModsOnly":true}}}}'`: `seated outermost: this machine has managed settings`; the guard loads natively at tier prepend with its hooked events; `gp` is refused: `[cc-plugin-sec-default] $.ui.log (to debug): mods are limited to your organization's by policy (allowManagedModsOnly); gp was not loaded` and `plugin.register: gp (user, gp@inline), judged by cc-plugin-sec-default: hooks module left out by cc-plugin-sec-default`. Nothing on stderr in `-p`. |
| `builtin-tab.txt` | Interactive, 120x40, same switch: `/plugin` Built-in tab. Group `Security` holds `✔ Security default   Guards your organization's policy  🔒 required by your organization`. On that row the hint has no "space to toggle" and Space does nothing. The transcript shows `∷ gp: hooks module left out by cc-plugin-sec-default`. |
| `guard-details.txt` | Enter on that row: status, ID, marketplace, scope, the long description, and the actions `Add to favorites` and `Back to plugin list`. |
| `errors-tab.txt` | Errors tab: `⚠ gp @ inline` / `Its hooks module is not running: hooks module left out by cc-plugin-sec-default`. |
| `installed-tab.txt` | Installed tab: `⚠ gp  Plugin  mod off · inline`. |

## From the 2.1.346 bundle (strings, not run)

- Seat reasons: `seated by managed prependPlugins at position <n>`,
  `not seated: managed prependPlugins does not list it`,
  `seated outermost: it was seated earlier in this session, and a seat holds until the session ends`,
  `seated outermost but for the HIPAA mod: that mod is on here`,
  `seated outermost: this machine has managed settings`,
  `seated outermost: this machine has a managed MCP server file`,
  `seated outermost: the organization is <type>`.
- `<events> do not run here: where an organization manages Claude Code,
  these events pass over the plugins you install`.
- `(allowModsToOverrideDenyRules)` beside "a plugin of yours or your
  organization's can decide or change tool calls, and its "allow" stands
  over these limits".

## Not probed

The default guard (seated by a real managed settings file, both options
off) was not run live: the events it passes over and the deny-rule
override come from `docs/mods/spec-from-docs.md` §9.2 and the strings
above. Whether the position in `seated by managed prependPlugins at
position <n>` counts from 0 or 1 is unknown.
