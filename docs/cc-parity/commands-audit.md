# Slash commands: Claude Code 2.1.337 vs sxh

Audit of every slash command (owner request, 2026-12-08: "their
description and all aspects of it must align"). Work in progress: the
per-command tables are filled as the research groups report.

Sources: the 2.1.337 bundle (command table `nfd()`, command objects,
typeahead `JG`/`RRe`, matcher `e1r`/`K`/`D`, list `Qkt`/`Fe`), and a live
capture of Claude Code 2.1.337 in tmux (isolated `CLAUDE_CONFIG_DIR`,
gateway model `gpt-6-luna`, third-party shape, fullscreen renderer, 120×50).

## 1. The "/" menu (fullscreen renderer)

| Aspect | Claude Code 2.1.337 | sxh before | Fix |
|---|---|---|---|
| Placement | overlay right above the composer (`position:absolute, bottom:100%`), `paddingTop:1`, `paddingX:2`; footer stays | below the footer, replacing it | overlay above the composer (`composer/slashview.go`, `app/view.go`) |
| Rows | at most 5 (`Xt=5`), no `↓ N more` | half the height, `↓ N more` | 5 rows, window keeps up to 2 rows above the selection |
| Name column | longest visible command name + 6 (`Eo`), over all commands, capped at 40% of the width (+2) | 30% of the width, 18..35 | same as Claude Code |
| Descriptions | every row may wrap once at a word; second line under the description column, cut with `…` | only the selected row wraps | same as Claude Code |
| Colours | selected row colour `suggestion`, others dim; query letters bold (fuzzy in the name, contiguous in the description) | selected suggestion, others plain | same as Claude Code |
| Order, nothing typed | local commands by name, then user, project, managed prompt commands, then other prompt commands (bundled skills, `/init`, `/statusline`, plugin, MCP), each by name | all by name | `composer/cmdmatch.go` `unfilteredOrder` |
| Order, query | bitap index (threshold 0.3; name ×3, display name ×2, name parts ×2, aliases ×2), description words; rank exact name, exact alias, shortest name the query starts, shortest alias, score bucket, description hits; ties in the command table order | prefix, substring, subsequence, each alphabetical | ported (`rankSlash`, `bitap`), table order `commands/order.go` |
| Alias match | row `/exit (quit)`, completes `/quit ` | `/exit`, completes `/exit ` | same as Claude Code |
| Selection | none selected when the query does not start the top row's name, an alias or a tail of its parts | first row always selected | same as Claude Code |
| Disabled commands | not listed | listed dimmed with the reason | not listed (still explained when typed) |
| No match | `No commands match "/x"` | same text, below the footer | in the overlay |
