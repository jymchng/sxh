. $T/cases/fix.sh
# Listing budget: 70 project skills with long descriptions, 3 user skills, one with when_to_use.
for i in $(seq -w 1 70); do d=$W/$D/skills/bulk$i; mkdir -p $d; printf -- '---\ndescription: Bulk skill %s %s\n---\nBODY %s\n' "$i" "$(python3 -c "print(('word%s ' % '$i')*60)")" "$i" > $d/SKILL.md; done
mkdir -p $CFG/skills/ushort $CFG/skills/ulong $CFG/skills/uwhen
printf -- '---\ndescription: Short user skill\n---\nB\n' > $CFG/skills/ushort/SKILL.md
printf -- '---\ndescription: %s\n---\nB\n' "$(python3 -c "print('long '*400)")" > $CFG/skills/ulong/SKILL.md
printf -- '---\ndescription: With when\nwhen_to_use: %s\n---\nB\n' "$(python3 -c "print('when '*300)")" > $CFG/skills/uwhen/SKILL.md
echo "\$ $N -p hi"; $P -p 'hi there' --output-format text </dev/null; echo "[exit $?]"
python3 - "$LOG" <<'PY'
import json,sys
best=None
for l in open(sys.argv[1]):
    try: d=json.loads(l)
    except Exception: continue
    b=d.get('body') or d.get('request') or d
    if isinstance(b,str):
        try: b=json.loads(b)
        except Exception: continue
    if not isinstance(b,dict) or 'messages' not in b: continue
    for m in b['messages']:
        c=m.get('content')
        if isinstance(c,str): c=[{'type':'text','text':c}]
        for blk in c or []:
            t=blk.get('text','') if isinstance(blk,dict) else ''
            if 'bulk01' in t and (best is None or len(t)>len(best)): best=t
if best is None: print('no listing found'); sys.exit()
lines=best.split('\n')
print('listing: %d chars, %d lines'%(len(best),len(lines)))
for l in lines:
    if l.startswith('- '):
        name=l[2:].split(':')[0]
        if name.startswith('bulk'):
            import builtins; builtins.__dict__.setdefault('_b',[]).append((name.strip(),len(l))); 
            if name not in ('bulk01','bulk02','bulk35','bulk70'): continue
        print(len(l), l[:150].replace('sxh','claude'))
    else: print('|', l[:200].replace('sxh','claude'))
import builtins
b=getattr(builtins,'_b',[])
print('bulk rows:',len(b),'whole:',len([x for x in b if x[1]>100]),'name only:',len([x for x in b if x[1]<=12]),'first name-only:',next((x[0] for x in b if x[1]<=12),None))
PY
