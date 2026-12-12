import json, sys, os
ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
want = set(sys.argv[1:])
res = {}
for line in open(os.path.join(ROOT, '.audit/gotest.json')):
    try:
        e = json.loads(line)
    except Exception:
        continue
    t = e.get('Test')
    if e.get('Action') in ('pass', 'fail', 'skip') and t and (not want or t.split('/')[0] in want) and '/' not in t:
        res[t] = (e['Action'], e.get('Package'))
for t in sorted(want):
    print(t, res.get(t, 'NOT FOUND in run'))
