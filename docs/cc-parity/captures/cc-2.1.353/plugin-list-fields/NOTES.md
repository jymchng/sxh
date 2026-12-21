# plugin list --json: projectEnabled and folderVersion (Claude Code 2.1.353)

How made (r3p, 2026-12-21): Claude Code 2.1.353 offline, never signed in
(`env -i`, fresh HOME and CLAUDE_CONFIG_DIR under the scratch folder
/var/tmp/cc353/r3p, dummy key, stub base URL, HTTPS_PROXY on a closed
port). A folder marketplace `lfsmk` lists lp and lq (git `url` sources)
and pr (`./pr`, read in place); all three installed at user scope.

output.txt: `projectEnabled` is true only when the project's shared
`.claude/settings.json` sets `enabledPlugins[id]` to true (false there,
or the same value in `settings.local.json`, gives false); it is on every
installed row, not on built-in rows. `folderVersion` comes with
`readFromFolder` and is the version the folder's plugin.json gives now
(1.2.0), while `version` stays the installed 1.0.0.

sxh: internal/plugins/plugincli/manage.go (`folderVersion`),
internal/plugins/market/store.go (`ProjectEnabled`); test
TestPluginListProjectEnabledAndFolderVersion.
