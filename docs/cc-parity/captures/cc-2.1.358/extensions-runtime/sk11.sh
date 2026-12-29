. $T/cases/fix.sh
# Listing budget: 70 project skills with long descriptions, 3 user skills, one with when_to_use.
for i in $(seq -w 1 70); do d=$W/$D/skills/bulk$i; mkdir -p $d; printf -- '---\ndescription: Bulk skill %s %s\n---\nBODY %s\n' "$i" "$(python3 -c "print(('word%s ' % '$i')*60)")" "$i" > $d/SKILL.md; done
mkdir -p $CFG/skills/ushort $CFG/skills/ulong $CFG/skills/uwhen
printf -- '---\ndescription: Short user skill\n---\nB\n' > $CFG/skills/ushort/SKILL.md
printf -- '---\ndescription: %s\n---\nB\n' "$(python3 -c "print('long '*400)")" > $CFG/skills/ulong/SKILL.md
printf -- '---\ndescription: With when\nwhen_to_use: %s\n---\nB\n' "$(python3 -c "print('when '*300)")" > $CFG/skills/uwhen/SKILL.md
tot() { python3 - "$LOG" "$1" <<'PY'
import json,sys,re
best=None
for l in open(sys.argv[1]):
    try: d=json.loads(l)
    except Exception: continue
    b=d.get('body') or d.get('request') or d
    if isinstance(b,str):
        try: b=json.loads(b)
        except Exception: continue
    if not isinstance(b,dict) or 'messages' not in b: continue
    if sys.argv[2] not in json.dumps(b['messages']): continue
    for m in b['messages']:
        c=m.get('content')
        if isinstance(c,str): c=[{'type':'text','text':c}]
        for blk in c or []:
            t=blk.get('text','') if isinstance(blk,dict) else ''
            if 'bulk01' in t and (best is None or len(t)>len(best)): best=t
if best is None: print(sys.argv[2],'no listing'); sys.exit()
lines=best.split('\n')
i=[k for k,l in enumerate(lines) if l.startswith('- bulk01')][0]
a=i
while a>0 and lines[a-1].startswith('- '): a-=1
z=i
while z+1<len(lines) and lines[z+1].startswith('- '): z+=1
sec=lines[a:z+1]
whole=[x for x in sec if re.match(r'- bulk\d+:',x)]
fixed=[x for x in sec if not re.match(r'- (bulk\d+|ulong|ushort|uwhen)',x)]
import re as _r
print(sys.argv[2],'listing',len(best[best.index('The following skills'):].split('</system-reminder>')[0].rstrip().rsplit('\n\n',1)[0]) if 'The following skills' in best else -1, end=' ')
print('total',sum(len(x) for x in sec)+len(sec)-1,'bulk whole',len(whole),'fixed chars',sum(len(x) for x in fixed), 'ulong',[len(x) for x in sec if x.startswith('- ulong')], 'uwhen',[len(x) for x in sec if x.startswith('- uwhen')])
PY
}
q() { env $3 $P -p "hi $1" --output-format text --settings "$2" $4 </dev/null >/dev/null 2>&1; tot "hi $1"; }
q acw-600 '{}' CLAUDE_CODE_AUTO_COMPACT_WINDOW=600000
q acw-200 '{}' CLAUDE_CODE_AUTO_COMPACT_WINDOW=200000
q acw-1m '{}' CLAUDE_CODE_AUTO_COMPACT_WINDOW=1000000
q set-acw-200 '{"autoCompactWindow":200000}' A=1
q no1m '{}' CLAUDE_CODE_DISABLE_1M_CONTEXT=1
q m-fable '{}' A=1 "--model claude-fable-5"
q m-sonnet56 '{}' A=1 "--model claude-sonnet-5-6"
q m-opus55 '{}' A=1 "--model claude-opus-5-5"
q m-opus46 '{}' A=1 "--model claude-opus-4-6"
q m-opus46-1m '{}' A=1 "--model claude-opus-4-6[1m]"
