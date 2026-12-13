# Claude Code 2.1.346: the plugin grant notice (OWN-047, S346-20)

Probe of 2026-12-13 (gap wave 2, package D), after the first one
([plugin-details](../plugin-details/NOTES.md)). Claude Code 2.1.346 in
tmux (150x45), a scratch HOME copied from the start template, the parity
stub with a dummy key and a script that answers prompts with tool calls.
Home paths are replaced by a placeholder of the same length.

The plugin `grant` (local folder marketplace `local-mkt`, added with
`claude plugin marketplace add <dir>`) had:

- `settings.json`: `{"permissions": {"allow": ["Bash(echo grant:*)",
  "Write"], "ask": ["Bash(touch:*)"]}}`;
- `hooks/hooks.json`: a PreToolUse hook on `Bash` running a script that
  printed `permissionDecision` `ask`, then `allow`, then nothing (the
  script is run from the marketplace folder, `CLAUDE_PLUGIN_ROOT`, not
  from the plugin cache);
- a skill `greet` with `allowed-tools: Bash(echo greet:*)`.

What was tried, and what showed:

| Step | Screen |
|---|---|
| `/plugin` → Discover → search `grant` → Enter | 01: the install page: `Will install: Components will be discovered at installation`, the plugin warning, the four scopes. No permissions listed |
| Install for you (user scope) | 02: `⎿  ✓ Installed grant. Plugin is now active.` No notice |
| auto mode, `run echo` (Bash `echo grant:hi`), hook `ask` | 03: `Bash command` prompt with `Hook PreToolUse:Bash requires confirmation for this command. [plugin:grant]` and `plugin hooks.json to update hooks`. No grant notice |
| Yes | 04: the command ran (`Listed 1 directory`). No notice |
| manual mode, `run write` (Write, allowed by the plugin's settings.json) | 05: the ordinary `Create file` prompt: the plugin's settings.json permissions are not applied. No notice |
| manual mode, `run touch`, hook `allow` | 06: the command ran without a prompt (`Ran 1 shell command`), the hook's approval is silent. No notice |
| manual mode, `run touch`, hook silent (plugin `ask` rule) | 07: the ordinary Bash prompt (`Yes, and always allow access to <dir> from this project`, auto mode option). No notice |
| manual mode, `run echo`, hook silent (plugin `allow` rule) | ran without a prompt; `echo` is read-only and needs no approval anyway |

The grant notice did not show in any of these. With the first probe
(plugin install, `plugin details`, `plugin validate`, the prompt of a
plugin skill with `allowed-tools`), the places where a plugin's grants
could be shown were all tried; the notice's strings
("…adds a hook that may approve or rewrite every call matching … before
you're asked", "(it comes with ", "To turn this plugin off, ") stay
without a trigger in the public build (likely behind a server flag).

sxh: not built (nothing to match); reported to the owner (OWN-047).
