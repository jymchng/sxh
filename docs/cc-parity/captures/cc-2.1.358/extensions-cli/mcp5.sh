. fix.sh
r mcp add -t http t1 http://127.0.0.1:9/
r mcp add -t http t2 http://127.0.0.1:9/a/
r mcp add -t sse t3 http://127.0.0.1:9/a//
r mcp add -t http t4 "http://127.0.0.1:9/?q=1"
r mcp get t1
r mcp add /bin/true
r mcp add -- n1 /bin/true -x
r mcp add n2 /bin/true -- -x
r mcp add n3 --scope user -- /bin/true
r mcp add -s user n3 /bin/false
r mcp remove n3
r mcp get n3
r mcp list --json
r mcp get n1 --json
