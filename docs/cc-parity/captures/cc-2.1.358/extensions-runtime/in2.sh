. $T/cases/fix.sh
S=$T/srv/srv.py
J() { echo "{\"command\":\"python3\",\"args\":[\"$S\"],\"env\":{\"SRV_MODE\":\"toolsonly\",\"SRV_INIT_SLEEP\":\"$1\"}}"; }
H="{\"command\":\"python3\",\"args\":[\"$S\"],\"env\":{\"SRV_MODE\":\"hang\"}}"
show() { python3 -c "
import json,sys,time
t0=time.time()
for line in sys.stdin:
    try: d=json.loads(line)
    except Exception: print(line.rstrip()[:200]); continue
    dt=round(time.time()-t0)
    if d.get('type')=='system' and d.get('subtype')=='init': print('init after about %ds'%dt, json.dumps(d.get('mcp_servers')))
    elif d.get('type')=='result': print('result after about %ds'%dt, d.get('subtype'))
"; }
i() { echo "\$ $N -p hi --mcp-config $1"; $P -p 'hi there' --output-format stream-json --verbose --strict-mcp-config --mcp-config "$2" </dev/null 2>&1 | show; }
i 'hang only' "{\"mcpServers\":{\"hang\":$H}}"
i 'init after 3 s' "{\"mcpServers\":{\"s3\":$(J 3)}}"
i 'init after 8 s' "{\"mcpServers\":{\"s8\":$(J 8)}}"
i 'fast and init after 8 s' "{\"mcpServers\":{\"s8\":$(J 8),\"s0\":$(J 0)}}"
export MCP_TIMEOUT=2000
i 'hang only, MCP_TIMEOUT=2000' "{\"mcpServers\":{\"hang\":$H}}"
i 'init after 3 s, MCP_TIMEOUT=2000' "{\"mcpServers\":{\"s3\":$(J 3)}}"
