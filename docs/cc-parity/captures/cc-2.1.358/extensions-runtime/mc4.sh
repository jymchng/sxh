. fix.sh
S=$T/srv/srv.py
export MCP_TOOL_TIMEOUT=1500 MCP_TIMEOUT=3000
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
q 'do T_TYPED'
q 'do T_NOMATCH'
q 'do T_SLOW'
q '/mcp__srv__greet'
q '/mcp__srv__greet Bob'
q '/mcp__srv__two_words'
