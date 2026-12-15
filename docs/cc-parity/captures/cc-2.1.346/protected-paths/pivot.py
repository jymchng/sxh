import sys, collections
rows = [l.rstrip('\n').split('\t') for l in open(sys.argv[1])]
modes = []
tab = collections.OrderedDict()
def short(v, r):
    if v in ('WRITTEN','READ','RAN'): return 'allow'
    if 'sensitive file' in r: return 'ask:sensitive'
    if "haven't granted" in r: return 'ask:plain'
    if "don't ask mode" in r: return 'deny:dontAsk'
    if 'Auto mode is unavailable' in r: return 'classifier'
    if 'has not been read yet' in r: return 'err:not-read'
    if 'plan mode' in r: return 'plan'
    if 'This path is in, or leads into, the' in r: return 'DENY:' + r.split('leads into, the ')[1].split(' ')[0]
    return 'other:' + r[25:90]
for m, label, v, r in rows:
    if m not in modes: modes.append(m)
    tab.setdefault(label, {})[m] = short(v, r)
print('| path | ' + ' | '.join(modes) + ' |')
print('|---' * (len(modes)+1) + '|')
for label, d in tab.items():
    print('| `' + label + '` | ' + ' | '.join(d.get(m, '') for m in modes) + ' |')
