# sxh (branch worktree-agent-hubalign): Peek of a session that waits for an approval (sxh: richer content, HUB-07)
```
sxh agents · sxh v0.1.18 · sxh-daemon v0.1.18
new: default model · default effort · /tmp/hp/ws · shared workspace
2 awaiting input · 7 completed · live

  Needs input
❯ ✻ run the shell command "sleep 100" once,…  waiting for approval: execute_shell    approval ×1  shared  8.9k tok   16s
  ✻ run the shell command "sleep 101" once,…  waiting for approval: execute_shell    approval ×1  shared  4.3k tok   14s

  Completed
  ∙ ! for i in $(seq 1 600); do echo w2 $i;…  idle                                                                    2m
  ∙ ! for i in $(seq 1 600); do echo w1 $i;…  idle                                                                    2m
  ∙ ! echo d4                                 idle                                                                    0s
  ∙ ! for i in $(seq 1 600); do echo w1 $i;…  idle                                                                    0s
  ∙ ! echo d1                                 idle                                                                    8s
  ∙ ! echo d2                                 idle                                                                    6s
  ∙ ws-1207-0426                              idle                                                                    0s

╭──────────────────────────────────────────────────────────────────────────────────────────────────────────────────────╮
│ run the shell command "sleep 100" once,… · waiting for approval: execute_shell                                       │
│ Bash command                                                                                                         │
│   sleep 100                                                                                                          │
│ risk: medium · matched config rule "execute_shell"                                                                   │
│ effects: shell                                                                                                       │
│ waiting 14s · expires in 4m 45s                                                                                      │
│ a approve · s Yes, and don't ask again this session for: sleep 100 * · 3 Yes, and don't ask again in this workspace  │
│ for: sleep 100 * · r reject · c comment                                                                              │
│                                                                                                                      │
│ ❯ reply                                                                                                              │
╰──────────────────────────────────────────────────────────────────────────────────────────────────────────────────────╯
  a to approve · r to reject · c to comment · → to attach · space to close
```
