# sxh (branch worktree-agent-hubshell): A silent job (`sleep 300`) holds a steady `✻` with no text; the loop's line moves on
```
sxh agents · sxh v0.1.22 · sxh-daemon v0.1.22
new: default model · default effort · /tmp/hp/ws · shared workspace
2 working · 2 completed · live

  Working
  ✽ ! for i in $(seq 1 40); do echo w1 $i; …  w1 22                                                                  24s
❯ ✻ ! sleep 300                                                                                                      10s

  Completed
  ∙ ! echo bad; exit 3                        exit 3 — bad                                                            0s
  ∙ ! echo a1                                 a1                                                                      0s

────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
❯ start a task · @ for agent or workspace, ! for a shell job
────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
  enter to open · space to reply · ctrl+x to remove · ? for shortcuts
```
