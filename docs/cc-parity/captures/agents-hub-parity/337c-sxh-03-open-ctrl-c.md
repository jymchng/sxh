# sxh (branch worktree-agent-hubjobs): Ctrl+C in the output view interrupts the job: back in the list, the job reads `stopped`, the footer row `That session was stopped`
```
sxh agents · sxh v0.1.23 · sxh-daemon v0.1.23
new: default model · default effort · /tmp/hp/ws · shared workspace
2 completed · live

  Completed
❯ ∙ read x; echo…  stopped                                                                                            5s
  ∙ for i in…      tick 8                                                                                            16s

────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
❯ start a task · @ for agent or workspace, ! for a shell job
────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
  That session was stopped
```
