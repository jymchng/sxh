# sxh (branch worktree-agent-hubshell): Stopped jobs that had printed read `stopped` too
```
sxh agents · sxh v0.1.22 · sxh-daemon v0.1.22
new: default model · default effort · /tmp/hp/ws · shared workspace
6 completed · live

  Completed
❯ ∙ ! for i in $(seq 1 600); do echo w1 $i;…  stopped                                                                32s
  ∙ ! echo once; sleep 300                    stopped                                                                25s
  ✻ reply with the single word pong and not…  pong                                                        8.9k tok    2s
  ∙ ! sleep 300                               stopped                                                                 3s
  ∙ ! echo bad; exit 3                        exit 3 — bad                                                            0s
  ∙ ! echo a1                                 a1                                                                      1s

────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
❯ start a task · @ for agent or workspace, ! for a shell job
────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
  enter to open · space to reply · ctrl+x to remove · ? for shortcuts
```
