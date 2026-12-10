# Claude Code mods: what the official documentation says

Source: Claude Code's public documentation at <https://code.claude.com/docs/>,
fetched 2026-12-10 (the `.md` variants of each page). This file is a
condensed, cited account for implementing mods in sxh. Citations use the
short form `[page#section]`, where `page` is one of:

| Short name | URL |
| :- | :- |
| overview | https://code.claude.com/docs/en/plugins/mods/overview |
| create | https://code.claude.com/docs/en/plugins/mods/create |
| reference | https://code.claude.com/docs/en/plugins/mods/reference |
| interface | https://code.claude.com/docs/en/plugins/mods/interface |
| gallery | https://code.claude.com/docs/en/plugins/mods/gallery |
| events | https://code.claude.com/docs/en/plugins/mods/events |
| api | https://code.claude.com/docs/en/plugins/mods/api |
| test | https://code.claude.com/docs/en/plugins/mods/test |
| troubleshoot | https://code.claude.com/docs/en/plugins/mods/troubleshoot |
| admin | https://code.claude.com/docs/en/plugins/mods/admin |
| changelog | https://code.claude.com/docs/en/changelog |

The docs say the authoritative list of every event, method and prop is the
type declarations file `mods/types/claude-code.d.ts` in
github.com/anthropics/claude-code, and the copy Claude Code writes into a
mod's `.claude-plugin/types/` [reference#look-up]. The prose pages document
the common subset plus behaviour the types cannot express (ordering, limits,
trust, versions). No page labels any part of the API "stable", "preview" or
"experimental"; stability is expressed only as minimum versions ("requires
Claude Code v2.1.N or later"). The only early-access marker is the retired
`CLAUDE_CODE_ENABLE_FUNCTION_HOOKS` variable [overview#turn-mods-on-or-off].

