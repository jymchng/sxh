. $T/cases/fix.sh
sk() { mkdir -p "$1"; printf -- "$2" > "$1/SKILL.md"; }
sk $W/$D/skills/one '---\ndescription: One\n---\nONE\n'
sk $W/$D/skills/alpha-beta '---\ndescription: AB\n---\nAB\n'
sk $W/$D/skills/hidden '---\ndescription: Hidden\ndisable-model-invocation: true\n---\nH\n'
sk $CFG/skills/utwo '---\ndescription: U two\n---\nUTWO\n'
sk $W/$D/skills/cat '---\ndescription: Cat\n---\nC\n'
sk $W/$D/skills/car '---\ndescription: Car\n---\nC\n'
mkdir -p $W/$D/commands; printf -- '---\ndescription: Late\n---\nLATE\n' > $W/$D/commands/latecmd.md
for n in latec simpli simpl security-revi security-rev o caz ca cart utwoxx Latecmd keybindings-hel keybindings-h; do
  echo "$n => $($P -p "call S_$n." --output-format text </dev/null 2>&1 | head -3)"
done
python3 $T/tr.py $LOG 200 | sed 's/sxh/claude/g'
