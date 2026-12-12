"""Check every Test name cited in a part file against .audit/gotest.json
(the full run of internal/tui, cmd, pkg, tests/tui) and the test index.
Usage: python3 .audit/check.py part-C.json"""
import json, re, sys, os
ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
part = json.load(open(os.path.join(ROOT, '.audit', sys.argv[1]), encoding='utf-8'))
names = set()
for v in part.values():
    names |= set(re.findall(r'\b((?:Test|Benchmark)[A-Za-z0-9_]+)', v.get('tests', '')))
res = {}
for line in open(os.path.join(ROOT, '.audit/gotest.json')):
    try:
        e = json.loads(line)
    except Exception:
        continue
    t = e.get('Test')
    if t and '/' not in t and e.get('Action') in ('pass', 'fail', 'skip'):
        res[t] = e['Action']
idx = {}
for line in open(os.path.join(ROOT, '.audit/tests.idx')):
    p = line.split()
    if len(p) != 2:
        continue
    f, n = p
    idx.setdefault(n, []).append(f)
for n in sorted(names):
    r = res.get(n)
    if r == 'pass':
        continue
    print(n, r or 'not in tui run', idx.get(n, 'NOT IN INDEX'))
