# sxh (branch worktree-agent-hubjobs): After Ctrl+Z the job is selected and bold; a reply to a finished job is refused: the text stays, `That session isn't running — restart it first`
```
sxh agents · sxh v0.1.23 · sxh-daemon v0.1.23
new: default model · default effort · /tmp/hp/ws · shared workspace
3 completed · live

  Completed
❯ ∙ echo v1; echo…  v2                                                                                                0s
  ∙ read x; echo…   stopped                                                                                           5s
  ∙ for i in…       tick 8                                                                                           16s

╭──────────────────────────────────────────────────────────────────────────────────────────────────────────────────────╮
│ v2                                                                                                                   │
│                                                                                                                      │
│ ❯ what did this print                                                                                                │
│ That session isn't running — restart it first                                                                        │
╰──────────────────────────────────────────────────────────────────────────────────────────────────────────────────────╯
  enter to send · esc to close · ctrl+x to remove
```
