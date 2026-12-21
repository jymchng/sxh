#!/usr/bin/env python3
# Plays the browser: waits for the authorize URL in the stub's recorded requests, then opens it (following redirects).
import sys, time, re, glob, urllib.request, json
pat, out, wait_after = sys.argv[1], sys.argv[2], float(sys.argv[3]) if len(sys.argv) > 3 else 1.0
deadline = time.time() + 150; seen = set()
n = int(sys.argv[4]) if len(sys.argv) > 4 else 1
while time.time() < deadline and len(seen) < n:
    for p in glob.glob(pat):
        try: s = open(p, errors="replace").read()
        except OSError: continue
        s = s.replace("\\u0026", "&")
        for m in re.finditer(r'http://127\.0\.0\.1:\d+/authorize\?[^\s"\\<]+', s):
            url = m.group(0)
            if url in seen: continue
            seen.add(url); time.sleep(wait_after)
            try:
                r = urllib.request.urlopen(url, timeout=400)
                body = r.read().decode(errors="replace")
                open(out, "a").write("URL %s\nFINAL %s %s\n%s\n=====\n" % (url, r.status, r.geturl(), body))
            except Exception as e:
                open(out, "a").write("URL %s\nERROR %r %s\n=====\n" % (url, e, getattr(e, 'read', lambda: b'')()[:3000]))
    time.sleep(0.5)
