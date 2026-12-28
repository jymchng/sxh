# mkscript.py <out.json> TOKEN=Tool:{json input} ...  : first user message containing TOKEN -> one tool call, then text.
import sys, json
rules = []
for a in sys.argv[2:]:
    tok, rest = a.split('=', 1)
    calls = []
    for part in rest.split(' ;; '):
        tool, inp = part.split(':', 1)
        calls.append((tool, json.loads(inp)))
    for i, (tool, inp) in enumerate(calls):
        rules.append({"name": "%s-%d" % (tok, i), "match": {"prompt": tok, "step": i, "tools": True},
                      "reply": {"content": [{"type": "tool_use", "name": tool, "input": inp}]}})
    rules.append({"name": tok + "-end", "match": {"prompt": tok, "tools": True}, "reply": {"content": [{"type": "text", "text": "finished " + tok}]}})
rules.append({"name": "any", "match": {}, "reply": {"content": [{"type": "text", "text": "ok"}]}})
json.dump({"rules": rules}, open(sys.argv[1], 'w'), indent=1)
