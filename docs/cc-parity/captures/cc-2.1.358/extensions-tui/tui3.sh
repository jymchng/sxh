. $T/cases/fix.sh
# Terminal screens: /mcp, /plugin, /skills. COLS and ROWS come from the caller through the file $T/tui.size.
read COLS ROWS ONLYSTART < $T/tui.size
S=$T/srv/srv.py
sk() { mkdir -p "$1"; printf -- "$2" > "$1/SKILL.md"; }
sk $CFG/skills/uskill '---\ndescription: User skill\n---\nUser skill body.\n'
sk $W/$D/skills/pskill '---\ndescription: Project skill with args\nargument-hint: [a] [b]\n---\nProject skill\n'
sk $W/$D/skills/named '---\nname: other-name\ndescription: Folder named, name says other\n---\nNAMED BODY\n'
mkdir -p $W/$D/commands; printf -- '---\ndescription: Project command\n---\nPC\n' > $W/$D/commands/pc.md
mkfix >/dev/null 2>&1
$P plugin marketplace add $W/mk >/dev/null 2>&1
$P plugin install alpha@localmk >/dev/null 2>&1
$P mcp add srv -- python3 $S >/dev/null 2>&1
$P mcp add bad -e SRV_MODE=nostart -- python3 $S >/dev/null 2>&1
$P mcp add -s user usrv -e SRV_MODE=toolsonly -- python3 $S >/dev/null 2>&1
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
cap() { sleep ${2:-4}; tm capture-pane -p -t main > $O/$PROG.$COLS.$ROWS.t3-$1.txt 2>&1; }
key() { tm send-keys -t main "$@"; }
tm new-session -d -s main -x $COLS -y $ROWS "$P $EXTRA; echo EXIT=\$?; sleep 60"
sleep 8
[ $PROG = sxh ] && { key Down; sleep 1; key Enter; }
sleep 8
key '/plugin'; sleep 1; key Enter; sleep 5
key Right; cap inst-0 3
for i in 1 2 3 4 5 6 7 8 9 10; do key Down; cap inst-$i 1.2; done
key Right; cap built-0 3
for i in 1 2 3 4 5 6 7 8 9 10 11 12; do key Down; cap built-$i 1.2; done
key Right; cap mk-0 3
key Down; cap mk-1 1.5
key Down; cap mk-2 1.5
key Escape; sleep 1; key Escape; sleep 1
key '/mcp'; sleep 1; key Enter; cap mcp 5
key Escape; sleep 1
key '/skills'; sleep 1; key Enter; cap skills 5
tm kill-server 2>/dev/null
echo done $PROG $COLS
