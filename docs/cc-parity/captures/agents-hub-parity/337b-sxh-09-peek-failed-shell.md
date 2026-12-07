# sxh (branch worktree-agent-hubshell): Space on a failed job: its line and the reply field
```
sxh agents · sxh v0.1.22 · sxh-daemon v0.1.22
new: default model · default effort · /tmp/hp/ws · shared workspace
13 completed · live

  Completed
  ∙ ! nosuchcommand_zz                        exit 127 — /bin/bash: line 13: nosuchcommand_zz: command not found      0s
  ∙ ! echo out; echo err >&2                  err                                                                     0s
  ∙ ! printf "\033[31mred\033[0m\ttab\n"      red tab                                                                 0s
  ∙ ! echo this is a very long line of outp…  this is a very long line of output that goes on and on and on and o…    0s
  ∙ ! true                                    (no output)                                                             0s
  ∙ ! kill -9 $$                              SIGKILL (137)                                                           0s
  ∙ ! printf "l1\nl2\n\n\n"                   l2                                                                      0s
  ∙ ! echo oops >&2; exit 1                   exit 1 — oops                                                           0s
  ∙ ! exit 2                                  exit 2                                                                  0s
  ∙ ! sleep 300                               stopped                                                                33s
  ∙ ! for i in $(seq 1 40); do echo w1 $i; …  w1 40                                                                  42s
❯ ∙ ! echo bad; exit 3                        exit 3 — bad                                                            0s
  ∙ ! echo a1                                 a1                                                                      0s

╭──────────────────────────────────────────────────────────────────────────────────────────────────────────────────────╮
│ ! echo bad; exit 3 · exit 3 — bad                                                                                    │
│                                                                                                                      │
│ ❯ reply                                                                                                              │
╰──────────────────────────────────────────────────────────────────────────────────────────────────────────────────────╯
  enter to open · space to close · ctrl+x to remove
```
