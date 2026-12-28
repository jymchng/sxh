. fix.sh
S=$T/srv/srv.py
r mcp add srv -e SRV_INSTR=3000 -- python3 $S
r mcp add bad -e SRV_MODE=nostart -- python3 $S
r mcp add nocmd -- /nonexistent/binary-xyz
r mcp add --transport http deadhttp http://127.0.0.1:9/mcp
r mcp add-json "my.srv x" '{"command":"python3","args":["'$S'"],"env":{"SRV_MODE":"toolsonly"}}'
echo '{"mcpServers":{"proj":{"command":"python3","args":["'$S'"],"env":{"SRV_MODE":"noinstr"}}}}' > $W/.mcp.json
r mcp list
r mcp get bad
r mcp get proj
init() { python3 -c "
import json,sys
for line in sys.stdin:
    try: d=json.loads(line)
    except Exception: print(line.rstrip()[:300]); continue
    if d.get('type')=='system' and d.get('subtype')=='init':
        print('mcp_servers', json.dumps(d.get('mcp_servers'), sort_keys=True)); print('tools', ' '.join(t for t in d.get('tools',[]) if 'mcp' in t.lower()))
    elif d.get('type')=='result': print('result', json.dumps(d.get('result'))[:300], d.get('subtype'))
"; }
q() { echo "\$ $N -p '$1' $2"; env $3 $P -p "$1" --allowedTools "mcp__srv,mcp__my_srv_x,mcp__proj,ToolSearch" --output-format stream-json --verbose $2 </dev/null 2>&1 | init; echo "[exit $?]"; }
q 'hi there'
q 'do T_LOADED'
q 'do T_SEARCH'
q 'do T_SLOW' '' MCP_TOOL_TIMEOUT=1500
q 'do T_DOT'
q 'do T_PROJ'
q 'do T_DIRECT' '' ENABLE_TOOL_SEARCH=false
q 'hi strict' "--strict-mcp-config --mcp-config {\"mcpServers\":{\"only\":{\"command\":\"python3\",\"args\":[\"$S\"]}}}"
q 'hi hang' "--strict-mcp-config --mcp-config {\"mcpServers\":{\"hang\":{\"command\":\"python3\",\"args\":[\"$S\"],\"env\":{\"SRV_MODE\":\"hang\"}}}}" MCP_TIMEOUT=2000
