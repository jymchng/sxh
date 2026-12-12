import sys, re
F = '/home/sxh-user/.claude/jobs/c144afde/tmp/cc-strings.txt'
pos = int(sys.argv[1]); back = int(sys.argv[2]); pat = sys.argv[3].encode(); n = int(sys.argv[4])
f = open(F, 'rb'); f.seek(pos - back); d = f.read(back + 20000)
for m in re.finditer(re.escape(pat), d):
    print('@@', pos - back + m.start(), d[m.start():m.start() + n].decode('utf8', 'replace'))
    print()
