. $T/cases/fix.sh
S=$T/srv/srv.py
r mcp add srv -- python3 $S
r mcp add bad -e SRV_MODE=nostart -- python3 $S
r mcp add --transport http deadhttp http://127.0.0.1:9/mcp
r mcp add hang -e SRV_MODE=hang -- python3 $S
init() { python3 -c "
import json,sys
for line in sys.stdin:
    try: d=json.loads(line)
    except Exception: print(line.rstrip()[:300]); continue
    if d.get('type')=='system' and d.get('subtype')=='init':
        print('mcp_servers', json.dumps(d.get('mcp_servers'), sort_keys=True)); print('tools', len([t for t in d.get('tools',[]) if 'mcp__' in t]))
    elif d.get('type')=='result': print('result', json.dumps(d.get('result'))[:300], d.get('subtype'))
"; }
q() { echo "\$ $N -p '$1' $2"; $P -p "$1" --allowedTools "mcp__srv,ToolSearch" --output-format stream-json --verbose $2 </dev/null 2>&1 | init; echo "[exit $?]"; }
cnt() { python3 -c "
import json,sys
n=None
for line in open(sys.argv[1]):
    try: d=json.loads(line)
    except Exception: continue
    b=d.get('body') or d.get('request') or d
    if isinstance(b,str):
        try: b=json.loads(b)
        except Exception: continue
    if isinstance(b,dict) and b.get('tools'): n=len([t for t in b['tools'] if str(t.get('name','')).startswith('mcp__')])
print('mcp tools sent in the last request:', n)
" $LOG; }
q 'hi first'; cnt
export MCP_TOOL_TIMEOUT=1500 MCP_TIMEOUT=3000
q 'do T_SLOW'
q 'do T_NOMATCH'
export ENABLE_TOOL_SEARCH=false
q 'hi second'; cnt
unset ENABLE_TOOL_SEARCH MCP_TOOL_TIMEOUT MCP_TIMEOUT
q 'hi third'; cnt
