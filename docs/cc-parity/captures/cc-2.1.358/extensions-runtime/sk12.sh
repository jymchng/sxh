. $T/cases/fix.sh
# Terminal screens: /mcp, /plugin, /skills. COLS and ROWS come from the caller through the file $T/tui.size.
read COLS ROWS ONLYSTART < $T/tui.size
S=$T/srv/srv.py
sk() { mkdir -p "$1"; printf -- "$2" > "$1/SKILL.md"; }
sk $W/$D/skills/one '---\ndescription: First description of one\n---\nONE BODY v1\n'
if [ $PROG = cc ]; then
python3 - "$STATE" "$W" <<'PY'
import json,sys
p,w=sys.argv[1],sys.argv[2]
d=json.load(open(p)); d.setdefault('projects',{}).setdefault(w,{}).update({'hasTrustDialogAccepted':True,'hasCompletedProjectOnboarding':True,'projectOnboardingSeenCount':5})
json.dump(d,open(p,'w'))
PY
EXTRA=""
else
EXTRA="--trust-workspace"
fi
SOCK=$T/tm.sock; O=$T/out/tui; rm -f $SOCK
tm() { tmux -S $SOCK "$@"; }
cap() { sleep ${2:-4}; tm capture-pane -p -t main > $O/$PROG.$COLS.lr-$1.txt 2>&1; }
key() { tm send-keys -t main "$@"; }
say() { key "$1"; sleep 1; key Enter; sleep ${2:-7}; }
tm new-session -d -s main -x $COLS -y $ROWS "$P $EXTRA; echo EXIT=\$?; sleep 60"
sleep 8
[ $PROG = sxh ] && { key Down; sleep 1; key Enter; }
sleep 8
say 'first T_A'
sk $W/$D/skills/two '---\ndescription: Second skill made later\n---\nTWO BODY\n'
sk $CFG/skills/utwo '---\ndescription: User skill made later\n---\nUTWO BODY\n'
sk $W/$D/skills/one '---\ndescription: Changed description of one\n---\nONE BODY v2\n'
mkdir -p $W/$D/commands; printf -- '---\ndescription: Command made later\n---\nLATE CMD\n' > $W/$D/commands/latecmd.md
sleep 4
say 'second T_B'
say 'do T_TWO' 9
say 'do T_ONE' 9
say 'do T_LATE' 9
key '/'; sleep 1; key 't'; sleep 1; key 'w'; cap menu-tw 2
key Escape; sleep 1; key C-u; sleep 1
key '/skills'; sleep 1; key Enter; cap skills 4
key Escape; sleep 1
rm -rf $W/$D/skills/two
sleep 4
say 'third T_C'
say 'do T_TWO' 9
key '/skills'; sleep 1; key Enter; cap skills-after 4
key Escape; sleep 1
tm kill-server 2>/dev/null
python3 - "$LOG" <<'PY2'
import json,sys,re
seen=set()
for l in open(sys.argv[1]):
    try: d=json.loads(l)
    except Exception: continue
    b=d.get('body') or d.get('request') or d
    if isinstance(b,str):
        try: b=json.loads(b)
        except Exception: continue
    if not isinstance(b,dict) or 'messages' not in b or not b.get('tools'): continue
    msgs=b['messages']
    last=''
    for m in msgs:
        c=m.get('content')
        if isinstance(c,str): c=[{'type':'text','text':c}]
        for blk in c or []:
            if isinstance(blk,dict) and blk.get('type')=='text' and m['role']=='user' and re.search(r'T_[A-Z]+',blk['text']) and not blk['text'].startswith('<'):
                last=blk['text'][:40]
    key=(last,len(msgs))
    if key in seen: continue
    seen.add(key)
    print('== request after %r, %d messages'%(last,len(msgs)))
    for mi,m in enumerate(msgs):
        c=m.get('content')
        if isinstance(c,str): c=[{'type':'text','text':c}]
        for blk in c or []:
            if not isinstance(blk,dict): continue
            t=blk.get('text') if blk.get('type')=='text' else None
            if blk.get('type')=='tool_result':
                cc=blk.get('content'); t2=cc if isinstance(cc,str) else json.dumps(cc)
                print('  [%d %s tool_result] %s'%(mi,m['role'],t2[:160].replace('sxh','claude')))
            if t is None: continue
            if re.search(r'(^|\n)- (one|two|utwo|latecmd)\b',t) or 'BODY' in t or 'LATE CMD' in t or 'skills' in t[:200].lower():
                lines=[x for x in t.split('\n') if re.match(r'- (one|two|utwo|latecmd)\b',x) or 'BODY' in x or 'following skills' in x or 'no longer' in x.lower() or 'removed' in x.lower() or 'LATE' in x]
                print('  [%d %s text %d chars] %s'%(mi,m['role'],len(t),' | '.join(x[:90] for x in lines).replace('sxh','claude')))
PY2
