# sxh (branch worktree-agent-hubshell): Ctrl+X on a running job: `stopped · ctrl+x again to remove` in place for 2 s, footer `ctrl+x to confirm`
```
sxh agents · sxh v0.1.22 · sxh-daemon v0.1.22
new: default model · default effort · /tmp/hp/ws · shared workspace
4 completed · live

  Working
❯ ∙ ! sleep 300                               stopped · ctrl+x again to remove                                       33s

  Completed
  ∙ ! for i in $(seq 1 40); do echo w1 $i; …  w1 40                                                                  42s
  ∙ ! echo bad; exit 3                        exit 3 — bad                                                            0s
  ∙ ! echo a1                                 a1                                                                      0s

────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
❯ start a task · @ for agent or workspace, ! for a shell job
────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
  ctrl+x to confirm
```
