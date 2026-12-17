#!/usr/bin/env python3
"""Extract the printable text of a Claude Code binary into .cc-bundles/.

Usage: python3 -I scripts/parity/extract-bundle.py BINARY OUT

The exact method of .cc-bundles/README.md (reproduces bundle-2.1.339.js
byte for byte): every printable run of 12+ bytes, UTF-8 then UTF-16LE,
one run per line. Needs about 2 GB of memory and a few minutes.
"""
import re
import sys

BINARY, OUT = sys.argv[1], sys.argv[2]
data = open(BINARY, 'rb').read()
runs = []
for m in re.finditer(rb'[\t\n\r\x20-\x7e\x80-\xff]{12,}', data):
    runs.append(m.group().decode('utf-8', 'replace'))
pat = re.compile(rb'(?:[\t\n\r\x20-\x7e]\x00|[\x80-\xff][\x00-\x04]|[\x00-\xff][\x20-\x2f]){12,}')
for m in pat.finditer(data):
    runs.append(m.group().decode('utf-16-le', 'surrogatepass'))
open(OUT, 'w', encoding='utf-8', errors='surrogatepass').write('\n'.join(runs))
