# Claude Code 2.1.337: Ctrl+C on a typed task: the task is cleared and the footer reads `Press Ctrl-C again to exit · 1 agent will keep running` for 800 ms (one row awaits input)
```

 ▐▛███▛█   Claude Code v2.1.337
▝▜██████▀  New sessions: gpt-6-luna · high effort · /tmp/hp/cc
 ▝▝   ▝▝   1 awaiting input · 20 completed

  Needs input
  ✻ six-step bash loop  approve Bash: for i in 1 2 3 4 5 6; do echo step $i; sleep 3; done                            3h

  Completed
  ∙ read -p 'name?…     end                                                                                          23s
  ∙ seq 1 100;…         ^[[5~                                                                                        41s
  ∙ seq 1 100;…         ^[[5~                                                                                        41s
  ∙ pong response       pong                                                                                         17s
  ∙ sleep 100           stopped                                                                                       4s
❯ ∙ echo quick          quick                                                                                         1s
  ∙ echo bold; sleep…   bold                                                                                          1s
  ∙ echo fresh; sleep…  done2                                                                                         2s
  ∙ for i in…           stopped                                                                                       8s
  ∙ bash sleep command  finished                                                                                     57s
  ∙ pong response       pong                                                                                         10s
  ∙ read x; echo…       end                                                                                          26s
  ∙ ls                  README.md                                                                                     1s
  ∙ read x; echo…       got abc                                                                                      14s
  ∙ sleep 1; kill…      stopped                                                                                       1s
  ∙ kill -TERM $$       SIGTERM (143)                                                                                 1s

────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
❯ describe a task for a new session
────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
  Press Ctrl-C again to exit · 1 agent will keep running
```
