# Ctrl+R on the second row: the name cell becomes the editor, prefilled with the name, caret at the end (inverse cell); footer: enter to save · esc to cancel
```

 ▐▛███▛█   Claude Code v2.1.336
▝▜██████▀  New sessions: gpt-6-luna · high effort · /tmp/hp/sandbox
 ▝▝   ▝▝   2 completed

  Completed
  ∙ abcdefghij-abcdefghij-abcdefghij-abcdef…  tick 300                                                                5m
❯ ∙ renamed-by-ctrl-r                         done-job                                                                1s


















────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
❯ describe a task for a new session
────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
  enter to save · esc to cancel
```

ANSI of the selected row (tmux capture-pane -e, cat -v):
```
^[[38;5;153mM-bM-^]M-/^[[39m ^[[38;5;114mM-bM-^HM-^Y^[[38;5;153m renamed-by-ctrl-r^[[7m ^[[0m                        ^[[38;5;246mdone-job^[[39m                                                                ^[[38;5;246m1s
```
