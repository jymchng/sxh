# Delisted plugins and forceRemoveDeletedPlugins (D353-12, Claude Code 2.1.353)

How made (r3p, 2026-12-21): Claude Code 2.1.353 offline, never signed in
(`env -i`, fresh HOME and CLAUDE_CONFIG_DIR under /var/tmp/cc353/r3p,
dummy key, stub base URL, HTTPS_PROXY on a closed port). A folder
marketplace `delmk` lists da and db (`./da`, `./db`); both installed at
user scope; then db is taken out of marketplace.json and
`claude plugin marketplace update delmk` run.

1. With `"forceRemoveDeletedPlugins": true` in marketplace.json:
   `claude plugin list` right after the update still shows
   `❯ db@delmk … Status: ✘ failed to load / Error: Plugin db not found in
   marketplace delmk`; after one session start (`claude -p hi
   --output-format stream-json`), db is gone from `plugin list`, from
   installed_plugins.json and from the user's enabledPlugins
   (`{'da@delmk': True}` left).
2. Without the field: after the same session start db stays installed,
   `✘ failed to load`, `Plugin db not found in marketplace delmk`.

Bundle strings (2.1.353, string table only): `forceRemoveDeletedPlugins`,
`Failed to check for delisted plugins in `, `Failed to auto-uninstall
delisted plugin `, `" installed though its marketplace no longer lists
it, because managed pluginRedirects has an entry for it`, `" installed
though its marketplace no longer lists it, because the marketplace's
renames don't say whether it was renamed or removed`,
`tengu_plugin_delisted_enforcement`. The managed-redirect case was not
run live (managed settings need a system path); sxh follows the string:
an id with a managed pluginRedirects entry is kept, and the redirects
pass runs first.

sxh: internal/plugins/market/delisted.go (`RemoveDelisted`),
internal/extensions/module/plugin_redirects.go (after `ApplyRedirects`,
at a workspace's first session and every full plugin load); tests
TestRemoveDelistedPlugins, TestDelistedPluginRemovedAtReload.
