r() { echo "\$ $N $*"; $P "$@" </dev/null; echo "[exit $?]"; }
f() { echo "--- $1"; cat "$1" 2>&1 | sed -e 's/"firstStartTime": "[^"]*"/"firstStartTime": "T"/' ; echo; }
r mcp --help
r mcp list
r mcp add --help
r mcp add s1 -- python3 srv.py --flag
r mcp add s1 -- python3 srv.py
r mcp add -s user s2 -e A=1 -e B=2 -- python3 x.py
r mcp add -s project s3 /bin/echo hi
r mcp add --transport http h1 http://127.0.0.1:9/mcp -H "X-A: b" 
r mcp add --transport sse e1 http://127.0.0.1:9/sse
r mcp add -t ws w1 ws://127.0.0.1:9/x
r mcp add -t bogus b1 x
r mcp add "bad name" x
r mcp add -s bogus b2 x
r mcp add h2 http://127.0.0.1:9/mcp
r mcp add -e BAD s4 -- x
r mcp add
r mcp add onlyname
r mcp get s1
r mcp get s2
r mcp get s3
r mcp get h1
r mcp get e1
r mcp get nope
r mcp get
f .mcp.json
r mcp add-json j1 '{"type":"stdio","command":"python3","args":["a.py"]}'
r mcp add-json j2 '{"type":"http","url":"http://127.0.0.1:9/x","headers":{"A":"b"}}' -s user
r mcp add-json j3 '{bad'
r mcp add-json j4 '{"type":"zzz"}'
r mcp add-json j5 '{"command":"x"}'
r mcp add-json j1 '{"command":"x"}'
r mcp add-json j6 '{"url":"http://127.0.0.1:9/x"}'
r mcp add-json j7 '[]'
r mcp add-json
r mcp list
r mcp remove s1
r mcp remove s1
r mcp remove s3 -s project
r mcp remove s2 -s local
r mcp remove
r mcp add dup -s user -- x
r mcp add dup -s local -- y
r mcp remove dup
r mcp remove dup -s user
r mcp remove dup
r mcp reset-project-choices
r mcp reset-project-choices extra
r mcp bogus
r mcp serve --help
r mcp add-from-claude-desktop --help
r mcp get --help
r mcp remove --help
r mcp add-json --help
r mcp list --help
r mcp reset-project-choices --help
f .mcp.json
f $STATE
