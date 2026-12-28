r() { echo "\$ $N $*"; $P "$@" </dev/null; echo "[exit $?]"; }
f() { echo "--- $1"; cat "$1" 2>&1 ; echo; }
r mcp add noargs -- /bin/true
r mcp get noargs
r mcp add-json envempty '{"command":"/bin/true","env":{}}'
r mcp get envempty
r mcp add-json noargs2 '{"command":"/bin/true","args":[],"env":{"API_KEY":"secretvalue","X":""}}'
r mcp get noargs2
r mcp add -t http hh http://127.0.0.1:9/m -H "Authorization: Bearer abcdefghijklmnop" -H "X-Plain: v" --client-id cid --callback-port 8123
r mcp get hh
r mcp add -t http bad1 notaurl
r mcp add -t http bad2 http://127.0.0.1:9/m -H "nocolon"
r mcp add -t http bad3 http://127.0.0.1:9/m --callback-port 99999
r mcp add st1 --client-id x -- /bin/true
r mcp add -e A=1 st2 /bin/true
r mcp add st3 -e A=1 -- /bin/true a b
r mcp add st4 -e "A=1=2" -e "=x" -- /bin/true
r mcp add st5 -e "A" -- /bin/true
r mcp add a.b /bin/true
r mcp add "" /bin/true
r mcp add ünï /bin/true
r mcp add $(printf 'x%.0s' $(seq 1 70)) /bin/true
r mcp add claude-in-chrome /bin/true
r mcp add ide /bin/true
r mcp add -t sse ss1 http://127.0.0.1:9/s -e A=1
r mcp add -t stdio u1 http://127.0.0.1:9/s
r mcp add-json -s project pj '{"type":"sse","url":"http://127.0.0.1:9/s"}'
r mcp add-json pj2 '{"type":"stdio"}'
r mcp add-json pj3 '{"type":"http"}'
r mcp add-json pj4 '{"type":"http","url":5}'
r mcp add-json pj5 '{"command":"x","args":"notalist"}'
r mcp add-json pj6 '{"command":"x","env":{"A":1}}'
r mcp add-json pj7 '{"command":"x","extra":true}'
r mcp add-json pj8 '"str"'
r mcp add-json "bad name" '{"command":"x"}'
r mcp add-json pj9 '{"type":"ws","url":"ws://127.0.0.1:9/"}'
r mcp add-json pj10 '{"type":"streamable-http","url":"http://127.0.0.1:9/"}'
r mcp add-json pj11 '{"type":"sdk","name":"x"}'
r mcp add-json pj12 '{"command":""}'
r mcp add-json pj13 '{"type":"http","url":"http://127.0.0.1:9/","oauth":{"clientId":"c","callbackPort":1234}}'
r mcp get pj13
r mcp get pj9
r mcp get pj
f .mcp.json
r mcp remove pj
f .mcp.json
r mcp remove noargs -s user
r mcp remove noargs -s project
r mcp remove noargs -s bogus
echo '{"mcpServers": {"p1": {"command": "/bin/true"}, "p2": {"type":"http","url":"http://127.0.0.1:9/${VAR_UNSET}/x"}, "p 3": {"command":"x"}, "p4": {"cmd":"x"}}}' > .mcp.json
r mcp list
r mcp get p1
r mcp get p2
r mcp get p4
r mcp reset-project-choices
echo '{bad json' > .mcp.json
r mcp list
r mcp get p1
r mcp add -s project np /bin/true
f .mcp.json
echo '[]' > .mcp.json
r mcp list
r mcp add -s project np /bin/true
f .mcp.json
