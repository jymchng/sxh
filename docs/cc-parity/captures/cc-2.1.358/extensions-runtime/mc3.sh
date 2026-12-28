. fix.sh
S=$T/srv/srv.py
r mcp add srv -- python3 $S
init() { python3 -c "
import json,sys
for line in sys.stdin:
    try: d=json.loads(line)
    except Exception: print(line.rstrip()[:300]); continue
    if d.get('type')=='system' and d.get('subtype')=='init':
        print('mcp_servers', json.dumps(d.get('mcp_servers'), sort_keys=True)); print('tools', len([t for t in d.get('tools',[]) if 'mcp__' in t]))
    elif d.get('type')=='result': print('result', json.dumps(d.get('result'))[:300], d.get('subtype'), json.dumps(d.get('permission_denials'))[:300])
"; }
q() { echo "\$ $N -p '$1' $2"; env $3 $P -p "$1" --allowedTools "mcp__srv,ToolSearch" --output-format stream-json --verbose $2 </dev/null 2>&1 | init; echo "[exit $?]"; }
q 'do T_ND1'
q 'do T_ND2'
q 'do T_ND3'
q 'do T_ND4'
q 'do T_LATE'
echo "\$ noapp"; $P -p 'do T_NOAPP' --output-format stream-json --verbose </dev/null 2>&1 | init
q 'do T_OFF' '' ENABLE_TOOL_SEARCH=false
q 'do T_SLOW' '' MCP_TOOL_TIMEOUT=1500
q 'hi hang' "--strict-mcp-config --mcp-config {\"mcpServers\":{\"hang\":{\"command\":\"python3\",\"args\":[\"$S\"],\"env\":{\"SRV_MODE\":\"hang\"}}}}" MCP_TIMEOUT=2000
