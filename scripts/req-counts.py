#!/usr/bin/env python3
"""Recompute the summary counts in docs/tui/research/requirements.md §3.

Each area row of the table gives applicable/adapted/n.a. counts per
priority (P0..P3, a trailing * ignored). STANCE rows count as adapted.
The script rewrites the table rows, the **All** row, the
"Requirements: N in M areas" line, the starred-priority count, and the
"Evidence class" and "Side" lines, then prints what changed. Columns are
read from the right (Class, Applicability, Pri, Side), so both the area
tables and the STANCE table work; a | inside a code span or escaped
(\\|) is not a cell border. An area that the table does not have yet
gets its row before the **All** row, and the "n.a. rows" and "P0 rows"
lists are rewritten.

The Class, Applicability and Side cells of the later areas were written
more freely than the legend of §1 allows. They are counted under the
legend's value, by the tables CLASSES and SIDES and by classify() below;
any other value stops the run and names its rows, so a new spelling is
either corrected in the row or added here on purpose.

Usage: python3 scripts/req-counts.py [--check]
  --check  exit 1 if the file is not up to date (no write).
"""
import collections
import re
import sys

PATH = "docs/tui/research/requirements.md"
PRIS = ["P0", "P1", "P2", "P3"]
# An ID is AREA-N; the performance areas have two parts (PERF-TUI-03).
ROW = re.compile(r"^\| ((?:[A-Z][A-Z0-9]*-)*[A-Z][A-Z0-9]*)-(\d+) \| ")
KNOWN = ["observed", "documented", "inferred", "unverified-claim", "sxh-design", "binary"]
# Class cells that are not the legend's word, and the class they count as.
CLASSES = {
    "binary + observed": "observed",  # quoted from the executable and seen live: the stronger one
    "cc-parity": "binary",            # AUTH-11..14: bundle symbols
    "decided": "sxh-design",
    "owner": "sxh-design",
    "owner decision": "sxh-design",
    "sxh": "sxh-design",
    "—": "sxh-design",                # TOOL-89: an owner decision
}
# Side cells, lower-cased, and the legend's side (TUI, daemon, both, CLI, —).
SIDES = {
    "tui": "TUI", "client": "TUI", "daemon": "daemon", "both": "both", "cli": "CLI", "—": "—",
    "client+daemon": "both", "daemon, tui": "both", "tui, daemon": "both",
    "cli, daemon": "both", "daemon, tui, cli": "both",
    "ci": "CI",  # PERF-GUARD-11, the perf workflow
}


def split_row(line):
    """The cells of a table row; a | in a code span or after a backslash stays in its cell."""
    parts, buf, tick, prev = [], "", False, ""
    for ch in line.strip().strip("|"):
        if ch == "`":
            tick = not tick
        if ch == "|" and not tick and prev != "\\":
            parts.append(buf.strip())
            buf = ""
        else:
            buf += ch
        prev = ch
    parts.append(buf.strip())
    return parts


def classify(area, app):
    if area == "STANCE":
        return 1
    if app.startswith("n.a."):
        return 2
    # "none" (no difference left) and "matching" are the later areas'
    # words for applicable; any other text there names what differs.
    if app.startswith(("applicable", "none", "matching")):
        return 0
    return 1


def main():
    check = "--check" in sys.argv
    text = open(PATH, encoding="utf-8").read()
    head, sep, rest = text.partition("## 3. Summary counts")
    if not sep:
        sys.exit("no '## 3. Summary counts' section")
    counts = collections.defaultdict(lambda: collections.defaultdict(lambda: [0, 0, 0]))
    order, area_rows, stance = [], 0, 0
    classes, sides, starred = collections.Counter(), collections.Counter(), 0
    bad_class, bad_side = collections.defaultdict(list), collections.defaultdict(list)
    na_rows, p0_rows = [], []
    for line in head.splitlines():
        m = ROW.match(line)
        if not m:
            continue
        rid = f"{m.group(1)}-{m.group(2)}"
        cols = split_row(line)
        # A | in the requirement text outside a code span (CONF-163)
        # gives one cell more; the columns are read from the right.
        if len(cols) < (8 if m.group(1) == "STANCE" else 7):
            sys.exit(f"{rid}: {len(cols)} cells")
        cls = cols[-4].split(" (")[0]  # "observed (owner decision …)"
        cls = CLASSES.get(cls, cls)
        if cls not in KNOWN:
            bad_class[cols[-4]].append(rid)
        classes[cls] += 1
        side = SIDES.get(cols[-1].lower())
        if side is None:
            bad_side[cols[-1]].append(rid)
        sides[side] += 1
        starred += cols[-2].endswith("*")
        area, app, pri = m.group(1), cols[-3], cols[-2].rstrip("*").strip()
        if pri not in PRIS:
            sys.exit(f"{m.group(1)}-{m.group(2)}: bad priority {cols[-2]!r}")
        if area not in order:
            order.append(area)
        kind = classify(area, app)
        counts[area][pri][kind] += 1
        if kind == 2:
            na_rows.append(rid)
        if pri == "P0":
            p0_rows.append(rid)
        if area == "STANCE":
            stance += 1
        else:
            area_rows += 1

    def cell(c):
        return "—" if sum(c) == 0 else f"{c[0]}/{c[1]}/{c[2]}"

    new_rows, tot = {}, collections.defaultdict(lambda: [0, 0, 0])
    for area in order:
        a = [0, 0, 0]
        for p in PRIS:
            for i in range(3):
                a[i] += counts[area][p][i]
                tot[p][i] += counts[area][p][i]
        cells = " | ".join(cell(counts[area][p]) for p in PRIS)
        new_rows[area] = f"| {area} | {cells} | {a[0]}/{a[1]}/{a[2]} | {sum(a)} |"
    all_cells = " | ".join(f"**{tot[p][0]}/{tot[p][1]}/{tot[p][2]}** ({sum(tot[p])})" for p in PRIS)
    g = [sum(tot[p][i] for p in PRIS) for i in range(3)]
    total = sum(g)
    all_row = f"| **All** | {all_cells} | **{g[0]}/{g[1]}/{g[2]}** | **{total}** |"
    req_line = (f"- Requirements: **{total}** in {len(order)} areas "
                f"({area_rows} area rows + {stance} stance rows).")

    if bad_class:
        sys.exit("unknown evidence class(es): " + "; ".join(f"{k!r} in {', '.join(v)}" for k, v in sorted(bad_class.items())))
    if bad_side:
        sys.exit("unknown side(s): " + "; ".join(f"{k!r} in {', '.join(v)}" for k, v in sorted(bad_side.items())))
    class_line = "- Evidence class: " + ", ".join(f"{k} {classes[k]}" for k in KNOWN) + "."
    side_line = (f"- Side: TUI {sides['TUI']}, daemon {sides['daemon']}, both {sides['both']}, "
                 f"CLI {sides['CLI']}, " + (f"CI {sides['CI']}, " if sides["CI"] else "") +
                 f"— {sides['—']} (`—` = n.a.).")
    na_line = f"- n.a. rows ({len(na_rows)}): {', '.join(na_rows)}."
    p0_line = f"- P0 rows ({len(p0_rows)}): {', '.join(p0_rows)}."

    out, changed, seen = [], [], set()
    for line in rest.splitlines():
        m = re.match(r"^\| ([A-Z][A-Z0-9-]*) \|", line)
        if m and m.group(1) in new_rows:
            new = new_rows[m.group(1)]
            seen.add(m.group(1))
        elif line.startswith("| **All** |"):
            # The areas the table does not have yet, in the file's order.
            for area in order:
                if area not in seen:
                    changed.append(("", new_rows[area]))
                    out.append(new_rows[area])
            new = all_row
        elif line.startswith("- n.a. rows ("):
            new = na_line
        elif line.startswith("- P0 rows ("):
            new = p0_line
        elif line.startswith("- Requirements: **"):
            new = req_line
        elif line.startswith("- Evidence class: "):
            new = class_line
        elif line.startswith("- Side: "):
            new = side_line
        elif "rows carry a starred" in line:
            new = re.sub(r"\d+ rows carry a starred", f"{starred} rows carry a starred", line)
        else:
            new = line
        if new != line:
            changed.append((line, new))
        out.append(new)
    result = head + sep + "\n".join(out) + ("\n" if rest.endswith("\n") else "")
    for old, new in changed:
        print((f"- {old}\n" if old else "") + f"+ {new}")
    if check:
        sys.exit(1 if changed else 0)
    if changed:
        open(PATH, "w", encoding="utf-8").write(result)
    print(f"{total} requirements; {len(changed)} line(s) changed")


if __name__ == "__main__":
    main()
