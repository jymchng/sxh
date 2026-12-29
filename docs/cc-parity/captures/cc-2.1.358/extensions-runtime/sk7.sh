. $T/cases/fix.sh
sk() { mkdir -p "$1"; printf -- "$2" > "$1/SKILL.md"; }
sk $W/$D/skills/dp '---\nname: deploy-prod\ndescription: Deploys\n---\nDP-BODY\n'
sk $W/$D/skills/tl '---\nname: tooled\ndescription: Has tools\nallowed-tools: Bash(echo:*)\n---\nTL-BODY\n'
sk $W/$D/skills/a '---\nname: b\ndescription: Folder a named b\nallowed-tools: Bash(echo:*)\n---\nA-BODY\n'
sk $W/$D/skills/b '---\ndescription: Folder b\nallowed-tools: Bash(echo:*)\n---\nB-BODY\n'
sk $W/$D/skills/uo '---\nname: user-only\ndescription: User only\ndisable-model-invocation: true\n---\nUO-BODY\n'
s() { printf '%s\n' "$1" > $W/$D/settings.local.json; sleep 2; }
q() { echo "\$ [$RULE] -p '$1'"; $P -p "$1" --output-format text </dev/null 2>&1 | cut -c1-300; echo "[exit $?]"; }
rule() { RULE="$1 $2"; s "{\"permissions\":{\"$1\":[\"$2\"]}}"; }
for k in deploy-prod dp; do
  RULE="override $k off"; s "{\"skillOverrides\":{\"$k\":\"off\"}}"; q 'do T_DP'; q 'do T_DEPLOY'; q '/dp'; q '/deploy-prod'
  RULE="override $k user-invocable-only"; s "{\"skillOverrides\":{\"$k\":\"user-invocable-only\"}}"; q 'do T_DP'; q 'do T_DEPLOY'; q '/dp'
done
