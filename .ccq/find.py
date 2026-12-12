import sys, re

F = '/home/sxh-user/.claude/jobs/c144afde/tmp/cc-strings.txt'
data = open(F, 'rb').read()
pat = sys.argv[1].encode()
before = int(sys.argv[2]) if len(sys.argv) > 2 else 300
after = int(sys.argv[3]) if len(sys.argv) > 3 else 500
maxn = int(sys.argv[4]) if len(sys.argv) > 4 else 10
skip = int(sys.argv[5]) if len(sys.argv) > 5 else 0
rx = re.compile(pat) if (len(sys.argv) > 6 and sys.argv[6] == 're') else re.compile(re.escape(pat))
n = 0
for m in rx.finditer(data):
    n += 1
    if n <= skip:
        continue
    s = max(0, m.start() - before)
    e = min(len(data), m.end() + after)
    print('@@', m.start(), data[s:e].decode('utf8', 'replace').replace('\n', '⏎'))
    print()
    if n - skip >= maxn:
        break
print('matches seen', n)
