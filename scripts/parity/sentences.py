#!/usr/bin/env python3
"""String-table diff of two Claude Code bundle extracts (.cc-bundles/).

Method of docs/cc-parity/strings-2.1.341-2.1.346.md: unique runs,
sentences not strings, pairing, filter, names. Built for a machine short
of memory: `extract` streams one bundle line by line and keeps only the
sentence and name sets, so two bundles are never in memory at once.

  python3 -I scripts/parity/sentences.py extract BUNDLE OUTPREFIX
      writes OUTPREFIX.sent (unique sentences), OUTPREFIX.tok (names,
      "<kind>\t<token>") and OUTPREFIX.count (unique runs, sentences)
  python3 -I scripts/parity/sentences.py diff OLDPREFIX NEWPREFIX OUTDIR [MIDPREFIX...]
      writes OUTDIR/added.txt, removed.txt, pairs.txt (edits, ratio 0.5+),
      prose-added.txt, prose-removed.txt (filtered, n.a. groups dropped)
      and names.txt; each new line is tagged with the first MIDPREFIX
      (intermediate version) whose set holds it
"""
import difflib
import os
import re
import sys
from collections import defaultdict

TPL = re.compile(r'\$\{[^{}]*\}')
ESC = re.compile(r'\\[ntr]')
WS = re.compile(r'\s+')
# a capital letter after a non-word char, no '.', '!', '?', '"', ';', '{',
# '}', '=' inside, ended by . ! ? or : before a space, quote, backslash or end
SENT = re.compile(r'(?<![A-Za-z0-9_$])[A-Z][^.!?";{}=\n]{8,600}?[.!?:](?=[\s"\'`\\)]|$)')

TOKENS = {
    'env': re.compile(r'\b[A-Z][A-Z0-9]*_[A-Z0-9_]*[A-Z0-9]\b'),
    'slash': re.compile(r'(?<![\w/.\-])/[a-z][a-z0-9\-]{1,30}(?![\w/.])'),
    'flag': re.compile(r'(?<![\w\-])--[a-z][a-z0-9\-]{2,40}\b'),
    'camel': re.compile(r'\b[a-z]{2,}(?:[A-Z][a-z0-9]+){1,6}\b'),
    'snake': re.compile(r'\b[a-z][a-z0-9]*(?:_[a-z0-9]+){1,6}\b'),
    'pascal': re.compile(r'\b[A-Z][a-z]+(?:[A-Z][a-z]+){1,5}\b'),
    'action': re.compile(r'\b[a-z][a-zA-Z]{1,20}:[a-z][a-zA-Z]{2,40}\b'),
}


def extract(bundle, prefix):
    sents = set()
    toks = set()
    runs = set()
    with open(bundle, encoding='utf-8', errors='replace') as f:
        for line in f:
            runs.add(hash(line))
            s = TPL.sub('${}', line)
            s = ESC.sub(' ', s)
            for m in SENT.finditer(s):
                t = WS.sub(' ', m.group()).strip()
                if len(t.split(' ')) >= 5:
                    sents.add(t)
            for kind, rx in TOKENS.items():
                for m in rx.finditer(line):
                    toks.add(kind + '\t' + m.group())
    with open(prefix + '.sent', 'w', encoding='utf-8', errors='surrogatepass') as o:
        o.write('\n'.join(sorted(sents)) + '\n')
    with open(prefix + '.tok', 'w', encoding='utf-8', errors='surrogatepass') as o:
        o.write('\n'.join(sorted(toks)) + '\n')
    with open(prefix + '.count', 'w') as o:
        o.write(f'runs {len(runs)}\nsentences {len(sents)}\ntokens {len(toks)}\n')


def load(path):
    with open(path, encoding='utf-8', errors='surrogatepass') as f:
        return set(l.rstrip('\n') for l in f if l.strip())


NA = re.compile(r'Bedrock|Vertex|Foundry|VS ?Code|Cowork|Desktop|Remote Control|runner|'
                r'PowerShell|Windows|artifact|Chrome|claude\.ai|\bccr\b|keychain|\bnpm\b|'
                r'telemetry|OTEL|OpenTelemetry|Slack|JetBrains|psmux|credits?\b|safeguard|'
                r'subscription plan|Max plan|Pro plan|cloud session|gateway', re.I)


def prose(s):
    words = s.split(' ')
    letters = sum(c.isalpha() or c == ' ' for c in s)
    return len(words) >= 6 and letters >= 0.75 * len(s)


def words(s):
    return set(w.lower() for w in re.findall(r'[A-Za-z]{3,}', s))


def diff(old, new, out, mids):
    a, b = load(old + '.sent'), load(new + '.sent')
    midsets = [(os.path.basename(m), load(m + '.sent')) for m in mids]
    added, removed = sorted(b - a), sorted(a - b)

    def tag(s):
        for name, st in midsets:
            if s in st:
                return name
        return os.path.basename(new)

    idx = defaultdict(set)
    rw = {}
    for i, s in enumerate(removed):
        rw[i] = words(s)
        for w in rw[i]:
            idx[w].add(i)
    pairs, used_new, used_old = [], set(), set()
    for s in added:
        ws = words(s)
        score = defaultdict(int)
        for w in ws:
            if len(idx[w]) < 200:
                for i in idx[w]:
                    score[i] += 1
        best, br = None, 0.5
        for i, _ in sorted(score.items(), key=lambda x: -x[1])[:20]:
            r = difflib.SequenceMatcher(None, removed[i], s).ratio()
            if r >= br:
                best, br = i, r
        if best is not None:
            pairs.append((br, removed[best], s))
            used_new.add(s)
            used_old.add(removed[best])
    os.makedirs(out, exist_ok=True)

    def w(name, lines):
        with open(os.path.join(out, name), 'w', encoding='utf-8', errors='surrogatepass') as f:
            f.write('\n'.join(lines) + '\n')
        return len(lines)

    w('added.txt', [tag(s) + '\t' + s for s in added])
    w('removed.txt', removed)
    w('pairs.txt', [f'{r:.2f}\t{tag(n)}\n  - {o}\n  + {n}' for r, o, n in sorted(pairs, key=lambda x: x[0])])
    un_new = [s for s in added if s not in used_new]
    un_old = [s for s in removed if s not in used_old]
    pn, po = [s for s in un_new if prose(s)], [s for s in un_old if prose(s)]
    fn, fo = [s for s in pn if not NA.search(s)], [s for s in po if not NA.search(s)]
    w('prose-added.txt', [tag(s) + '\t' + s for s in fn])
    w('prose-removed.txt', fo)
    ta, tb = load(old + '.tok'), load(new + '.tok')
    w('names.txt', ['+\t' + tag_tok(t, mids) + '\t' + t for t in sorted(tb - ta)] +
      ['-\t' + t for t in sorted(ta - tb)])
    counts = [
        f'unique sentences\t{len(a)}\t{len(b)}',
        f'only in this version\t{len(removed)}\t{len(added)}',
        f'paired as an edit\t{len(pairs)}',
        f'unpaired\t{len(un_old)}\t{len(un_new)}',
        f'prose\t{len(po)}\t{len(pn)}',
        f'after n.a. groups\t{len(fo)}\t{len(fn)}',
        f'names\t{len(ta - tb)}\t{len(tb - ta)}',
    ]
    w('counts.txt', counts)
    print('\n'.join(counts))


_tokcache = {}


def tag_tok(t, mids):
    for m in mids:
        if m not in _tokcache:
            _tokcache[m] = load(m + '.tok')
        if t in _tokcache[m]:
            return os.path.basename(m)
    return 'new'


if __name__ == '__main__':
    if sys.argv[1] == 'extract':
        extract(sys.argv[2], sys.argv[3])
    elif sys.argv[1] == 'diff':
        diff(sys.argv[2], sys.argv[3], sys.argv[4], sys.argv[5:])
    else:
        sys.exit(__doc__)
