. $T/cases/fix.sh
mkdir -p $W/$D/commands $CFG/commands; printf -- '---\ndescription: Project command\n---\nPC BODY\n' > $W/$D/commands/pc.md
printf -- '---\ndescription: User command\n---\nUC BODY\n' > $CFG/commands/uc.md
s() { printf '%s\n' "$1" > $W/$D/settings.local.json; sleep 2; }
q() { echo "\$ [$RULE] -p '$1'"; $P -p "$1" --output-format text </dev/null 2>&1 | cut -c1-300; echo "[exit $?]"; }
RULE=none; s '{}'; q '/pc'; q 'do T_DP'
for v in off user-invocable-only name-only; do
RULE="pc $v"; s "{\"skillOverrides\":{\"pc\":\"$v\",\"uc\":\"$v\"}}"; q '/pc'; q '/uc'; q 'do T_DP'
done
