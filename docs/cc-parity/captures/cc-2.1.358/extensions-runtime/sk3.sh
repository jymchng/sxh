. fix.sh
sk() { mkdir -p "$1"; printf -- "$2" > "$1/SKILL.md"; }
cmd() { mkdir -p "$(dirname "$1")"; printf -- "$2" > "$1"; }
n=0
for nm in 'Has_Upper' 'x/y' 'a.b' '-lead' 'ünï' 'tab	name' 'with space' ' padded ' 'UPPER' 'a:b:c' '123' 'dup' 'dup' 'same' 'quoted"q' 'very-long-name-very-long-name-very-long-name-very-long-name-very-long-name-very-long-name-x' 'pc' 'init' 'uskill'; do
  n=$((n+1)); d=$W/$D/skills/d$(printf %02d $n); mkdir -p $d; printf -- '---\nname: %s\ndescription: Display %s\n---\nBODY %s\n' "$nm" "$n" "$n" > $d/SKILL.md
done
sk $W/$D/skills/same '---\nname: same\ndescription: Same as folder\n---\nSAME\n'
sk $CFG/skills/uskill '---\ndescription: User skill\n---\nUSER\n'
sk "$W/$D/skills/With Space" '---\ndescription: Folder with a space\n---\nSPACE BODY\n'
cmd $W/$D/commands/zzz.md '---\ndescription: Project command zzz\n---\nZZZ $ARGUMENTS\n'
cmd $W/$D/commands/pc.md '---\ndescription: Project command\n---\nPC $ARGUMENTS\n'
cmd $CFG/commands/aaa.md '---\ndescription: User command aaa\n---\nAAA\n'
cmd $CFG/commands/mmm.md '---\ndescription: User command mmm\n---\nMMM\n'
cmd $W/$D/commands/onebad.md '---\ndescription: [unclosed\n---\nONEBAD\n'
cmd $W/$D/commands/colonval.md '---\ndescription: has: colon inside\nargument-hint: [x] {y}\n---\nCOLONVAL\n'
q() { echo "\$ $N -p '$1' $2"; $P -p "$1" --output-format text --allowedTools "Skill,Read" $2 </dev/null; echo "[exit $?]"; }
echo "\$ $N -p hi stream-json"; $P -p 'hi there' --output-format stream-json --verbose </dev/null | head -1 | python3 -c "
import json,sys
d=json.loads(sys.stdin.readline())
for k in ('slash_commands','skills'): print(k, json.dumps(d.get(k), ensure_ascii=False))"
q '/dup'
q '/Has_Upper'
q '/has_upper'
q '/a.b'
q '/123'
q '/a:b:c'
q '/pc one'
q '/init'
q '/uskill'
q '/d17'
q 'do T_SPACE'
q 'do T_REINV'
