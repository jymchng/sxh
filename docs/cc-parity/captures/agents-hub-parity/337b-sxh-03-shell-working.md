# sxh (branch worktree-agent-hubshell): Shell jobs: a loop that prints (spinner, last line), a job just started, a done and a failed job
```
sxh agents · sxh v0.1.22 · sxh-daemon v0.1.22
new: default model · default effort · /tmp/hp/ws · shared workspace
2 working · 2 completed · live

  Working
  ✶ ! for i in $(seq 1 40); do echo w1 $i; …  w1 13                                                                  14s
❯ ✶ ! sleep 300                               starting…                                                               0s

  Completed
  ∙ ! echo bad; exit 3                        exit 3 — bad                                                            0s
  ∙ ! echo a1                                 a1                                                                      0s

────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
❯ start a task · @ for agent or workspace, ! for a shell job
────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
  enter to open · space to reply · ? for shortcuts
```
