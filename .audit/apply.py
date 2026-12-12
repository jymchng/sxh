"""Add entries from .audit/part-*.json files to docs/tui/traceability.json,
only for IDs that have no entry yet. Usage: python3 .audit/apply.py part-A.json [...]"""
import json, sys, os
ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
P = os.path.join(ROOT, 'docs/tui/traceability.json')
d = json.load(open(P, encoding='utf-8'))
added, skipped = [], []
for name in sys.argv[1:]:
    part = json.load(open(os.path.join(ROOT, '.audit', name), encoding='utf-8'))
    for k, v in part.items():
        if k in d:
            skipped.append(k)
            continue
        assert v.get('status') in ('done', 'partial', 'gap'), (k, v)
        d[k] = {f: v.get(f, '') for f in ('status', 'impl', 'tests', 'notes')}
        added.append(k)
with open(P, 'w', encoding='utf-8') as f:
    f.write(json.dumps(d, indent=2, ensure_ascii=False, sort_keys=True) + "\n")
print('added', len(added), ' '.join(added))
print('skipped (already present)', skipped)
