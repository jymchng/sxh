# sxh (branch worktree-agent-hubjobs): A reply to a running job is written to its terminal: the row and the peek show the next output line
```
sxh agents · sxh v0.1.23 · sxh-daemon v0.1.23
new: default model · default effort · /tmp/hp/ws · shared workspace
1 working · 3 completed · live

  Working
❯ ✽ read y; echo…   twice abc abc                                                                                     5s

  Completed
  ∙ echo v1; echo…  v2                                                                                                0s
  ∙ read x; echo…   stopped                                                                                           5s
  ∙ for i in…       tick 8                                                                                           16s

╭──────────────────────────────────────────────────────────────────────────────────────────────────────────────────────╮
│ twice abc abc                                                                                                        │
│                                                                                                                      │
│ ❯ reply                                                                                                              │
╰──────────────────────────────────────────────────────────────────────────────────────────────────────────────────────╯
  enter to open · space to close · ctrl+x to remove
```
