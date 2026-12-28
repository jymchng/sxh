. fix.sh
r mcp add-json "" '{"command":"x"}'
r mcp add-json claude-in-chrome '{"command":"x"}'
r mcp add computer-use /bin/true
r mcp add sdk /bin/true
r mcp add Claude-In-Chrome /bin/true
r mcp add claude_in_chrome /bin/true
r mcp add -s user claude-in-chrome /bin/true
r mcp add -t http claude-in-chrome http://127.0.0.1:9/
r mcp add-json sd '{"type":"sdk"}'
r mcp add-json sd2 '{"type":"claudeai-proxy","url":"http://127.0.0.1:9/","id":"x"}'
r mcp add-json sd3 '{"type":"sse-ide","url":"http://127.0.0.1:9/","ideName":"x"}'
r mcp add-json sd4 '{"type":"ws-ide","url":"ws://127.0.0.1:9/","ideName":"x"}'
r mcp add-json b1 '{"type":"http","url":"notaurl"}'
r mcp get b1
for doc in '"x"' '5' 'null' '{"mcpServers":[]}' '{"mcpServers":"x"}' '{}' '{"servers":{}}' '' '{"mcpServers":{"a":5}}' '{"mcpServers":{"a":{}}}' '{"mcpServers":{"a":{"command":5}}}' '{"mcpServers":{"a":{"type":"http"}}}' '{"mcpServers":{"a":{"type":"zzz","command":"x"}}}' '{"mcpServers":{"a":{"command":"x","args":"s"}}}' '{"mcpServers":{"a":{"command":"x","env":{"K":5}}}}' '{"mcpServers":{"a":{"type":"http","url":"http://x/","headers":{"h":1}}}}'; do
 printf '%s' "$doc" > .mcp.json; echo "=== $doc"
 $P mcp list 2>&1 | sed -n '/diagnostics/,$p'
done
