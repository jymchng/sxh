import json, sys, importlib.util, os
ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
spec = importlib.util.spec_from_file_location("g", os.path.join(ROOT, "scripts/gen-traceability.py"))
g = importlib.util.module_from_spec(spec); spec.loader.exec_module(g)
reqs = g.load_reqs()
d = json.load(open(os.path.join(ROOT, 'docs/tui/traceability.json')))
for r in reqs:
    if r['id'] in d or r['app'].startswith('n.a.'):
        continue
    print(f"## {r['id']} {r['pri']} {r['side']} [{r['area']}]\n{r['text']}\n")
