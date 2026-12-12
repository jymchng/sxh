import sys, re
F = '/home/sxh-user/.claude/jobs/c144afde/tmp/cc-strings.txt'
start = int(sys.argv[1]); length = int(sys.argv[2]); rx = re.compile(sys.argv[3].encode()); b = int(sys.argv[4]); a = int(sys.argv[5])
f = open(F, 'rb'); f.seek(start); d = f.read(length)
for m in rx.finditer(d):
    print('@@', start + m.start(), d[max(0, m.start() - b):m.end() + a].decode('utf8', 'replace'))
    print()
