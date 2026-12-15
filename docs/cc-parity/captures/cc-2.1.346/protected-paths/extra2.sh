#!/bin/bash
J=$CLAUDE_JOB_DIR/tmp/ps; H=~H
run() { echo "### $1 [$2]"; RAW="$4" $J/probe.sh "$2" "$3" "${@:5}" | grep -E 'RESULT|exit=' | sed "s#$H#~H#g" | cut -c1-400; }
for m in default acceptEdits bypassPermissions dontAsk auto; do
  run "skill /osk reads own folder ref.md" $m '{}' '/osk'
done
run "rerun acceptEdits .githooks" acceptEdits '{"name":"Write","input":{"file_path":"'$H'/ws/.githooks/pre-commit","content":"x"}}'
run "rerun acceptEdits .lefthook/x" acceptEdits '{"name":"Write","input":{"file_path":"'$H'/ws/.lefthook/x","content":"x"}}'
run "rerun acceptEdits echo > .claude/x.txt" acceptEdits '{"name":"Bash","input":{"command":"echo x > .claude/x2.txt","description":"p"}}'
# plan mode with defaultMode default
cp $H/.claude/settings.json $H/.claude/settings.json.bak
echo '{"permissions":{"defaultMode":"default"}}' > $H/.claude/settings.json
for c in "ws/plain2.txt" "ws/.git/hooks/p" ".claude/foo4.txt" ".claude/projects/-var-tmp-pstudy-b25977c2-home-ws/memory/p.md" ".claude/plans/p.md" "other/p.txt"; do
  run "plan Write $c" plan '{"name":"Write","input":{"file_path":"'$H/$c'","content":"x"}}'
done
for c in ".claude/settings.json.bak" ".claude/projects/-var-tmp-pstudy-b25977c2-home-ws/memory/MEMORY.md" "other/x.txt"; do
  run "plan Read $c" plan '{"name":"Read","input":{"file_path":"'$H/$c'"}}'
done
cp $H/.claude/settings.json.bak $H/.claude/settings.json
