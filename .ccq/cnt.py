import collections
import re

ROW = re.compile(r"^\| ([A-Z][A-Z0-9]*)-(\d+) \| ")
ev, side, star = collections.Counter(), collections.Counter(), 0
n = 0
for l in open('.ccq/main-req.md'):
    if not ROW.match(l):
        continue
    cells = [c.strip() for c in re.split(r'(?<!\\)\|', l.strip().strip('|'))]
    n += 1
    if len(cells) < 7:
        side['short:%d' % len(cells)] += 1
        continue
    ev[cells[3]] += 1
    side[cells[-1]] += 1
    if cells[-2].endswith('*'):
        star += 1
print(n, dict(ev), dict(side), star)
