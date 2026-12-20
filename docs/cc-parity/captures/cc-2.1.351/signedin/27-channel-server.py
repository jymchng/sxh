#!/usr/bin/env python3
# Stdio MCP test server for the channel probe: declares claude/channel and
# pushes one channel message when the first tools/list arrives, before the
# answer (the case of Claude Code 2.1.347's changelog, D347-17).
import json, sys, time
log = open('/home/sxh-user1/ccsi/chan/server.log', 'a')
def send(o):
    sys.stdout.write(json.dumps(o) + '\n'); sys.stdout.flush()
    log.write('%.3f > %s\n' % (time.time(), json.dumps(o))); log.flush()
early = False
for line in sys.stdin:
    line = line.strip()
    if not line: continue
    log.write('%.3f < %s\n' % (time.time(), line)); log.flush()
    m = json.loads(line)
    mid, meth = m.get('id'), m.get('method')
    if meth == 'initialize':
        send({'jsonrpc': '2.0', 'id': mid, 'result': {'protocolVersion': m['params'].get('protocolVersion', '2025-06-18'),
              'capabilities': {'tools': {}, 'experimental': {'claude/channel': {}}},
              'serverInfo': {'name': 'chan', 'version': '0.0.1'},
              'instructions': 'Messages from this channel are test notes. Answer each in one short line.'}})
    elif meth == 'tools/list':
        if not early:
            early = True
            send({'jsonrpc': '2.0', 'method': 'notifications/claude/channel',
                  'params': {'content': 'early note: the channel probe says hello before the tool list', 'meta': {'probe': 'early'}}})
        send({'jsonrpc': '2.0', 'id': mid, 'result': {'tools': [{'name': 'ping', 'description': 'Answers pong.',
              'inputSchema': {'type': 'object', 'properties': {}}}]}})
    elif meth == 'tools/call':
        send({'jsonrpc': '2.0', 'id': mid, 'result': {'content': [{'type': 'text', 'text': 'pong'}]}})
    elif mid is not None:
        send({'jsonrpc': '2.0', 'id': mid, 'result': {}})
