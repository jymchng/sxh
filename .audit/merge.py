"""Per-key merge of traceability.json: start from main's file, then add
our new entries for IDs main does not have (main wins on overlap)."""
import json, subprocess, os
ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
P = 'docs/tui/traceability.json'
def show(ref):
    return json.loads(subprocess.check_output(['git', '-C', ROOT, 'show', f'{ref}:{P}']))
base = show('dd34700')
ours = show('HEAD')
theirs = show('main')
out = dict(theirs)
mine = [k for k in ours if k not in base]
won, added = [], []
for k in mine:
    if k in theirs:
        won.append(k)
    else:
        out[k] = ours[k]
        added.append(k)
with open(os.path.join(ROOT, P), 'w', encoding='utf-8') as f:
    f.write(json.dumps(out, indent=2, ensure_ascii=False, sort_keys=True) + "\n")
print('ours added', len(added), 'main won', won)
