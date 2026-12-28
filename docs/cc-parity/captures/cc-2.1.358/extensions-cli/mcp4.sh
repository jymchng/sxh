. fix.sh
r mcp add-json a1 '{"type":"sse-ide"}'
r mcp add-json a2 '{"type":"ws-ide","url":"ws://x/"}'
r mcp add-json a3 '{"type":"claudeai-proxy"}'
r mcp add-json a4 '{"type":"claudeai-proxy","url":"http://x/"}'
r mcp add-json a5 '{"type":"sdk","name":5}'
r mcp add-json computer-use '{"type":"zzz"}'
r mcp add-json computer-use '{bad'
r mcp add "claude in chrome" /bin/true
for n in claude-code chrome computer_use Computer-Use claude-in-chrome-dev claudeai claude-ai anthropic mcp plugin dynamic claude-vscode claude-preview; do r mcp add $n /bin/true; done 2>&1 | grep -B1 -A1 'reserved'
r mcp add -t http u2 "ftp://x/"
r mcp add -t http u3 "http://"
r mcp add -t sse u4 "notaurl"
r mcp list
