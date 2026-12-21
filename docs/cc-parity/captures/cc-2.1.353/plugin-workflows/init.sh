#!/bin/bash
# usage: init.sh <plugin dir> [home-name]  -> plugin commands/skills of Claude Code's init line
cd /var/tmp/cc353/c2/w/ws
timeout 25 /var/tmp/cc353/c2/cc.sh ${2:-w1} 2.1.353 -p hi --plugin-dir "$1" --output-format stream-json --verbose < /dev/null 2>/dev/null | head -1 | python3 -I -c "
import json,sys
o=json.loads(sys.stdin.readline())
print('slash_commands:',[c for c in o.get('slash_commands',[]) if ':' in c])
print('skills:',[c for c in o.get('skills',[]) if ':' in c])
print('plugin_warnings:',o.get('plugin_warnings'))
"
