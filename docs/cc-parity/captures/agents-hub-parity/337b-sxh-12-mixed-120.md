# sxh (branch worktree-agent-hubshell): 120 columns: running jobs, a finished model session, a stopped, a failed and a done job
```
sxh agents · sxh v0.1.22 · sxh-daemon v0.1.22
new: default model · default effort · /tmp/hp/ws · shared workspace
2 working · 4 completed · live

  Working
  ✽ ! for i in $(seq 1 600); do echo w1 $i;…  w1 17                                                                  19s
❯ ✻ ! echo once; sleep 300                    once                                                                   16s

  Completed
  ✻ reply with the single word pong and not…  pong                                                        8.9k tok    2s
  ∙ ! sleep 300                               stopped                                                                 3s
  ∙ ! echo bad; exit 3                        exit 3 — bad                                                            0s
  ∙ ! echo a1                                 a1                                                                      1s

────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
❯ start a task · @ for agent or workspace, ! for a shell job
────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
  enter to open · space to reply · ctrl+x to remove · ? for shortcuts
```
