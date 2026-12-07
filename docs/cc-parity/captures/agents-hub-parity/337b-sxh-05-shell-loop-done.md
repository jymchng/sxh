# sxh (branch worktree-agent-hubshell): The loop ended: its last line, the age frozen at its run time
```
sxh agents · sxh v0.1.22 · sxh-daemon v0.1.22
new: default model · default effort · /tmp/hp/ws · shared workspace
1 working · 3 completed · live

  Working
❯ ✻ ! sleep 300                                                                                                      32s

  Completed
  ∙ ! for i in $(seq 1 40); do echo w1 $i; …  w1 40                                                                  42s
  ∙ ! echo bad; exit 3                        exit 3 — bad                                                            0s
  ∙ ! echo a1                                 a1                                                                      0s

────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
❯ start a task · @ for agent or workspace, ! for a shell job
────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
  enter to open · space to reply · ctrl+x to remove · ? for shortcuts
```
