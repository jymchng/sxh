. $T/cases/fix.sh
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
q '/has_upper'
q '/psk'
q '/hel'
q '/modle'
q '/zz'
q '/aab'
python3 - "$LOG" <<'PY2'
import json,sys,re
for l in open(sys.argv[1]):
    try: d=json.loads(l)
    except Exception: continue
    b=d.get('body') or d.get('request') or d
    if isinstance(b,str):
        try: b=json.loads(b)
        except Exception: continue
    if not isinstance(b,dict) or 'messages' not in b or not b.get('tools'): continue
    for m in b['messages']:
        c=m.get('content')
        if isinstance(c,str): c=[{'type':'text','text':c}]
        for blk in c or []:
            t=blk.get('text','') if isinstance(blk,dict) else ''
            k=t.find("The user's message starts with the slash command")
            if k>=0: print(t[k:k+1500].replace('sxh','claude')); print()
PY2
