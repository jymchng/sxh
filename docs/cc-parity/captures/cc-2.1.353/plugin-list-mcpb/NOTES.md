# claude plugin list --json and an .mcpb server (D352-59)

How made: Claude Code 2.1.351 and 2.1.353, offline and never signed in (as
in ../plugin-validate/NOTES.md), each with its own config folder. A
marketplace in a folder lists plugin `mp` (plugin.json here), whose
`mcpServers` is `["./bun.mcpb", {"plain": …}]`; bun.mcpb is a zip of
mcpb-manifest.json and a one-line srv.js. Installed with
`claude plugin install mp@mbmk --config token=tok123 --config bun.greeting=hi --config bun.secret=s3`
(dummy values). Date: 2026-12-21.

list-2.1.351.json: the .mcpb server's args and env hold the saved values
(`hi`, and the sensitive `s3`). list-2.1.353.json (2.1.352 changed it):
they hold `${user_config.greeting}` and `${user_config.secret}`, as the
plain server always did; `${__dirname}` is the unpack folder in both.
