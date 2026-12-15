#!/usr/bin/env python3
"""Minimal Anthropic Messages stub for permission probes.

The first user message holds a line `PROBE <json>` with {"name":..., "input":...};
the stub answers it with that tool_use, then answers any tool_result with text.
Every tool_result is appended to LOG (one JSON line).
"""
import json, sys, http.server, threading

PORT = int(sys.argv[1])
LOG = sys.argv[2]
lock = threading.Lock()
COUNTER = 0


def text_of(content):
    if isinstance(content, str):
        return content
    out = []
    for b in content or []:
        if isinstance(b, dict) and b.get('type') == 'text':
            out.append(b.get('text', ''))
    return '\n'.join(out)


def find_probe(msgs):
    for m in reversed(msgs):
        if m.get('role') != 'user':
            continue
        t = text_of(m.get('content'))
        for line in reversed(t.splitlines()):
            if line.startswith('PROBE '):
                return json.loads(line[6:])
    return None


class H(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def do_GET(self):
        self.send_response(200)
        self.send_header('content-type', 'application/json')
        self.end_headers()
        self.wfile.write(b'{}')

    def do_HEAD(self):
        self.do_GET()

    def do_POST(self):
        n = int(self.headers.get('content-length', '0'))
        body = json.loads(self.rfile.read(n) or b'{}')
        if 'count_tokens' in self.path:
            return self.send_json({'input_tokens': 10})
        msgs = body.get('messages', [])
        with lock, open(LOG + '.req', 'a') as f:
            f.write(json.dumps([[m.get('role'), [ (b.get('type'), (b.get('text') or '')[:60]) for b in (m.get('content') if isinstance(m.get('content'), list) else [{'type':'str','text':m.get('content')}]) if isinstance(b, dict)]] for m in msgs[-3:]]) + '\n')
        last = msgs[-1] if msgs else {}
        results = []
        if isinstance(last.get('content'), list):
            results = [b for b in last['content'] if isinstance(b, dict) and b.get('type') == 'tool_result']
        probe = find_probe(msgs)
        nprobe = sum(1 for m in msgs if m.get('role') == 'user' for l in text_of(m.get('content')).splitlines() if l.startswith('PROBE '))
        nuse = sum(1 for m in msgs if m.get('role') == 'assistant' and isinstance(m.get('content'), list) for b in m['content'] if isinstance(b, dict) and b.get('type') == 'tool_use')
        fresh = nprobe > nuse
        if results and not fresh:
            with lock, open(LOG, 'a') as f:
                for r in results:
                    f.write(json.dumps({'probe': probe, 'result': r}) + '\n')
            blocks = [{'type': 'text', 'text': 'done'}]
            stop = 'end_turn'
        elif probe is not None and body.get('tools'):
            global COUNTER
            COUNTER += 1
            blocks = [{'type': 'tool_use', 'id': 'toolu_probe%02d' % COUNTER, 'name': probe['name'], 'input': probe['input']}]
            stop = 'tool_use'
        else:
            blocks = [{'type': 'text', 'text': 'ok'}]
            stop = 'end_turn'
        if body.get('stream'):
            self.send_stream(body, blocks, stop)
        else:
            self.send_json({'id': 'msg_stub', 'type': 'message', 'role': 'assistant', 'model': body.get('model', 'm'),
                            'content': blocks, 'stop_reason': stop, 'stop_sequence': None,
                            'usage': {'input_tokens': 10, 'output_tokens': 5}})

    def send_json(self, obj):
        data = json.dumps(obj).encode()
        self.send_response(200)
        self.send_header('content-type', 'application/json')
        self.send_header('content-length', str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def send_stream(self, body, blocks, stop):
        self.send_response(200)
        self.send_header('content-type', 'text/event-stream')
        self.end_headers()

        def ev(name, obj):
            self.wfile.write(f'event: {name}\ndata: {json.dumps(obj)}\n\n'.encode())
        ev('message_start', {'type': 'message_start', 'message': {'id': 'msg_stub', 'type': 'message', 'role': 'assistant',
             'model': body.get('model', 'm'), 'content': [], 'stop_reason': None, 'stop_sequence': None,
             'usage': {'input_tokens': 10, 'output_tokens': 1}}})
        for i, b in enumerate(blocks):
            if b['type'] == 'text':
                ev('content_block_start', {'type': 'content_block_start', 'index': i, 'content_block': {'type': 'text', 'text': ''}})
                ev('content_block_delta', {'type': 'content_block_delta', 'index': i, 'delta': {'type': 'text_delta', 'text': b['text']}})
            else:
                ev('content_block_start', {'type': 'content_block_start', 'index': i,
                   'content_block': {'type': 'tool_use', 'id': b['id'], 'name': b['name'], 'input': {}}})
                ev('content_block_delta', {'type': 'content_block_delta', 'index': i,
                   'delta': {'type': 'input_json_delta', 'partial_json': json.dumps(b['input'])}})
            ev('content_block_stop', {'type': 'content_block_stop', 'index': i})
        ev('message_delta', {'type': 'message_delta', 'delta': {'stop_reason': stop, 'stop_sequence': None}, 'usage': {'output_tokens': 5}})
        ev('message_stop', {'type': 'message_stop'})


http.server.ThreadingHTTPServer(('127.0.0.1', PORT), H).serve_forever()
