# Demo mode, IS_DEMO (16:34, OWN-041)

Terminal sessions with `IS_DEMO=1`.

- A folder that is not trusted yet: the trust dialog is shown, as without
  the variable ("Accessing workspace: … ❯ No, exit / Yes, I trust this
  folder"), and Yes is saved (`projects[<path>].hasTrustDialogAccepted:
  true` in `.claude.json`). 2.1.341 changed this ("Changed demo mode
  (`IS_DEMO`) and background sessions to ask for folder trust"); 2.1.337
  stopped or skipped instead.
- A trusted folder holding a `.mcp.json` with a new server, started with
  `--dangerously-skip-permissions`:
  - with `IS_DEMO=1` the session opens at once in "bypass permissions
    on": neither the "New MCP server found in this project" dialog nor
    the "WARNING: Claude Code running in Bypass Permissions mode" dialog
    is shown;
  - without it both dialogs are shown, in that order.
- 2.1.337 code: `if(xe(!1)||r.IS_DEMO) return …` before the start-up
  screens; the account rows of /status (organization, e-mail) are hidden
  under IS_DEMO, which sxh does not have.
