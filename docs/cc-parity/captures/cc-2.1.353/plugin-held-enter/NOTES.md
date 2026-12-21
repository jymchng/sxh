# Holding Enter after /plugin (D353-48, Claude Code 2.1.353)

How made (r3p, 2026-12-21): Claude Code 2.1.353 offline, never signed in
(`env -i`, fresh HOME and CLAUDE_CONFIG_DIR under /var/tmp/cc353/r3p,
dummy key, stub base URL, HTTPS_PROXY on a closed port), in
`tmux -S <socket> new-session -x 120 -y 40`. A folder marketplace lists
one plugin not installed (`pr`), so Discover opens with `❯ [ ] pr` and
an Enter would open its view, a second one install it. Keys sent with
`tmux send-keys` and `sleep` between them; the screen read 2 s later.
The bundle is a string table around the plugin panes: no symbol found
(`isRepeat` only elsewhere). tmux cannot send a key-repeat flag, so this
is a time rule as measured, not a repeat-event test.

| keys after typing `/plugin` | screen 2 s later |
|---|---|
| Enter, then 20 Enter 30 ms apart | Discover list (nothing opened) |
| Enter, then 1 Enter after 0.2, 0.4, 0.6, 0.62, 0.66 s | Discover list |
| Enter, then 1 Enter after 0.7, 0.74, 0.8, 1, 1.5, 2.5 s | pr's view (Install for you (user scope) …) |
| Enter, then Enter every 0.3 s ×8 / every 0.5 s ×5 / every 0.05 s ×40 | Discover list |
| Enter, 4 Enter 0.3 s apart, then 1 Enter after 0.6 or 0.66 s | Discover list |
| Enter, 10 Enter 50 ms apart, pause 1.2 s, Enter | pr's view |
| Enter, Down after 0.2 s, Enter after 0.2 s | pr's view |
| Enter, Enter after 1.2 s (view opens), Enter after 0.2 s | pr's view (no install) |
| Enter, Enter after 1.5 s (view), Enter 0.3 s, Enter 1.2 s | `✓ Installed pr. Plugin is now active.` |

Rule: in /plugin an Enter less than about 0.7 s (between 0.66 and 0.70)
after the Enter before it is ignored; the first counted Enter is the
one that ran `/plugin`; an ignored Enter restarts the wait; another key
ends it. sxh: internal/tui/dialogs/plugins/plugins.go (`heldEnter`,
680 ms), internal/tui/app/cmd_plugin.go (`OpenedBy`); test
TestHeldEnterAfterPluginDoesNothing.
