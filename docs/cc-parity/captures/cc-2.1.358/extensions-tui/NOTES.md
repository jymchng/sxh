# /mcp, /plugin and /skills of Claude Code 2.1.358 in a terminal

Made on 2026-12-28 and 2026-12-29 with the cases `tui1.sh` and `tui2.sh`
(run by the harness described in `../extensions-runtime/NOTES.md`: a
fresh home, a local stub as the API, no network). Each case starts
`claude` in tmux (`tmux -S <socket> new-session -x <cols> -y <rows>`),
types the command and saves `tmux capture-pane -p`. The home path is
replaced by `/home/user/tmp/ext2`; trailing spaces are cut.

Fixtures: a user skill `uskill`, the project skills `pskill` and `named`
(frontmatter name `other-name`), a project command `pc`, the plugin
`alpha` from a local marketplace `localmk` (with a server `asrv` whose
script is missing), the local servers `srv` (17 tools) and `bad` (ends
at once), the user server `usrv`. `tui2.sh` adds a local server
`averyveryverylongfailed` that ends at once and uses `/uskill` once
before the screens.

| File | Screen |
|---|---|
| `cc.<cols>.mcp.txt` | `/mcp` |
| `cc.<cols>.mcp-server.txt` | `/mcp`, enter on `bad` |
| `cc.<cols>.plugin.txt` | `/plugin`, Discover |
| `cc.<cols>.plugin-tab2.txt` … `-tab4.txt` | Installed, Built-in, Marketplaces |
| `cc.<cols>.skills.txt` | `/skills` |
| `cc.120.t2-mcp.txt` | `/mcp` with the long failed name |
| `cc.120.t2-skills.txt`, `-skills-t.txt`, `-skills-space.txt` | `/skills` after one use of `/uskill`; `t`; down and space |
| `cc.120.t2-market-down.txt`, `-market-enter.txt` | Marketplaces, down; enter on Anthropic Directory |
| `cc.120.t2-installed-enter.txt` | Installed, enter on `srv` |

`<cols>` is 80 (80x24) or 120 (120x40). The Anthropic Directory lines
come from the missing network: with one they differ.

## Fourth round (2026-12-29): scrolling, footers, live reload

Cases `tui3.sh` and `tui4.sh`, made the same way; the home path is
replaced by `/home/user/tmp/ext2-round`. The size comes from the file
`tui.size` (`<cols> <rows>`).

| file | screen |
|---|---|
| `cc.<cols>.<rows>.t3-inst-<n>.txt` | `/plugin`, Installed, after `n` presses of Down (80x24 and 120x40) |
| `cc.<cols>.<rows>.t3-built-<n>.txt` | the Built-in tab, after `n` presses of Down |
| `cc.<cols>.<rows>.t3-mk-<n>.txt` | Marketplaces, after `n` presses of Down |
| `cc.<cols>.<rows>.t3-skills.txt`, `-mcp.txt` | `/skills` and `/mcp` at that size |
| `cc.100.34.t4-inst-0.txt`, `-inst-end.txt` | Installed with a skill of a long name, at its first and its last row |
| `cc.100.34.t4-inst-all-enter.txt`, `-all-esc.txt` | Enter on `All 12 built-in plugins →`, then Esc |
| `cc.120.lr-*.txt` | the session of `../extensions-runtime/sk12.sh` and `sk14.sh`: after a description changed, after `when_to_use` changed, the slash menu, `/skills` before and after a skill was removed |

