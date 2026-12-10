#!/usr/bin/env python3
"""Check that changed goldens differ from HEAD only by allowed rows.

Usage: python3 scripts/check-golden-rows.py [paths...] (from the repository root).

Allowed: the spinner row (a spinner glyph then a verb ending in "…"),
the tip row under it, a "⎿  Waiting for approval…" row, and blank rows
(the layout shifts by the rows added or removed)."""
import re, subprocess, sys
ANSI = re.compile(r'(\x1b|\\e)\[[0-9;:?]*[A-Za-z]|\x1b\][^\x07]*\x07')
SPIN = re.compile(r'^[·✢✳✶✻✽*✺] \S.*…')
def allowed(l):
    t = l.strip()
    return (t == "" or SPIN.match(t) or t.startswith("⎿  Tip:") or t == "⎿  Waiting for approval…")
def norm(text):
    return [ANSI.sub('', l).rstrip() for l in text.split('\n')]
git = ['git', '-c', 'safe.directory=*']
files = subprocess.run(git + ['diff', '--name-only', 'HEAD', '--'] + sys.argv[1:], capture_output=True, text=True).stdout.split()
bad = 0
for f in files:
    if not f.endswith('.golden'):
        continue
    old = subprocess.run(git + ['show', 'HEAD:' + f], capture_output=True, text=True).stdout
    new = open(f).read()
    o = [l for l in norm(old) if not allowed(l)]
    n = [l for l in norm(new) if not allowed(l)]
    # A row added or removed scrolls the screen: rows leave or enter at
    # the top, nothing else changes.
    def trim(a):
        while a and a[0] == "":
            a = a[1:]
        return a
    o, n = trim(o), trim(n)
    if any(o == n[d:] or n == o[d:] for d in range(0, 4)):
        o = n
    if o != n:
        bad += 1
        print("UNEXPECTED", f)
        import difflib
        for d in list(difflib.unified_diff(o, n, lineterm='', n=0))[:12]:
            print("   ", d)
    else:
        print("ok        ", f)
sys.exit(1 if bad else 0)
