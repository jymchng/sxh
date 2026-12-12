import sys
F = '/home/sxh-user/.claude/jobs/c144afde/tmp/cc-strings.txt'
f = open(F, 'rb'); f.seek(int(sys.argv[1])); print(f.read(int(sys.argv[2])).decode('utf8', 'replace'))
