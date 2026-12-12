import json, subprocess, os, collections, importlib.util
ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
P = 'docs/tui/traceability.json'
base = json.loads(subprocess.check_output(['git', '-C', ROOT, 'show', f'dd34700:{P}']))
main = json.loads(subprocess.check_output(['git', '-C', ROOT, 'show', f'main:{P}']))
cur = json.load(open(os.path.join(ROOT, P)))
mine = [k for k in cur if k not in base and k not in main]
print('mine', len(mine), collections.Counter(cur[k]['status'] for k in mine))
spec = importlib.util.spec_from_file_location("g", os.path.join(ROOT, "scripts/gen-traceability.py"))
g = importlib.util.module_from_spec(spec); spec.loader.exec_module(g)
for r in g.load_reqs():
    if r['pri'] == 'P0':
        s = cur.get(r['id'], {}).get('status') or 'planned'
        if s in ('planned', 'gap'):
            print(r['id'], s, cur.get(r['id'], {}).get('notes', '')[:200])
