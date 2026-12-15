#!/bin/bash
J=$CLAUDE_JOB_DIR/tmp/ps; H=/var/tmp/pstudy-b25977c2/home
run() { # label mode probejson [RAW]
  echo "### $1 [$2]"; RAW="$4" $J/probe.sh "$2" "$3" | grep -E 'RESULT|exit=' | sed "s#$H#~H#g" | cut -c1-500; }
for m in default acceptEdits bypassPermissions dontAsk auto; do
  run "skill /rsk reads ~/.claude/skills/usk/ref.md (other skill dir)" $m '{}' '/rsk'
  run "skill /bsk runs bash $H/.claude/skills/bsk/run.sh (own dir)" $m '{}' '/bsk'
  run "skill /wsk writes own dir out.md" $m '{}' '/wsk'
  run "Bash: bash ~/.claude/skills/usk/run.sh" $m '{"name":"Bash","input":{"command":"bash ~/.claude/skills/usk/run.sh","description":"p"}}'
  run "Bash: ~/.claude/skills/usk/run.sh" $m '{"name":"Bash","input":{"command":"~/.claude/skills/usk/run.sh","description":"p"}}'
  run "Bash: python3 ~/.claude/skills/usk/s.py" $m '{"name":"Bash","input":{"command":"python3 ~/.claude/skills/usk/s.py","description":"p"}}'
  run "Bash: SK=~/.claude/skills/usk && bash \$SK/run.sh" $m '{"name":"Bash","input":{"command":"SK=~/.claude/skills/usk && bash $SK/run.sh","description":"p"}}'
  run "Glob in ~/.claude/skills" $m '{"name":"Glob","input":{"pattern":"**/*.md","path":"'$H'/.claude/skills"}}'
  run "Grep in ~/.claude" $m '{"name":"Grep","input":{"pattern":"probe","path":"'$H'/.claude"}}'
  run "Read ~/.claude/plugins (dir listing file)" $m '{"name":"Read","input":{"file_path":"'$H'/.claude/plugins/known.json"}}'
done
