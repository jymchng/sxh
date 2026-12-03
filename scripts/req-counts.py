#!/usr/bin/env python3
"""Recompute the summary counts in docs/tui/research/requirements.md §3.

Each area row of the table gives applicable/adapted/n.a. counts per
priority (P0..P3, a trailing * ignored). STANCE rows count as adapted.
The script rewrites the table rows, the **All** row, and the
"Requirements: N in M areas" line, then prints what changed.

Usage: python3 scripts/req-counts.py [--check]
  --check  exit 1 if the file is not up to date (no write).
"""
import collections
import re
import sys

PATH = "docs/tui/research/requirements.md"
PRIS = ["P0", "P1", "P2", "P3"]
ROW = re.compile(r"^\| ([A-Z][A-Z0-9]*)-(\d+) \| ")


def classify(area, app):
    if area == "STANCE":
        return 1
    if app.startswith("n.a."):
        return 2
    if app.startswith("adapted"):
        return 1
    return 0


def main():
    check = "--check" in sys.argv
    text = open(PATH, encoding="utf-8").read()
    head, sep, rest = text.partition("## 3. Summary counts")
    if not sep:
        sys.exit("no '## 3. Summary counts' section")
    counts = collections.defaultdict(lambda: collections.defaultdict(lambda: [0, 0, 0]))
    order, area_rows, stance = [], 0, 0
    for line in head.splitlines():
        m = ROW.match(line)
        if not m:
            continue
        cols = [c.strip() for c in line.split(" | ")]
        area, app, pri = m.group(1), cols[4], cols[-2].rstrip("*").strip(" |")
        if pri not in PRIS:
            sys.exit(f"{m.group(1)}-{m.group(2)}: bad priority {cols[-2]!r}")
        if area not in order:
            order.append(area)
        counts[area][pri][classify(area, app)] += 1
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

    out, changed = [], []
    for line in rest.splitlines():
        m = re.match(r"^\| ([A-Z][A-Z0-9]*) \|", line)
        if m and m.group(1) in new_rows:
            new = new_rows[m.group(1)]
        elif line.startswith("| **All** |"):
            new = all_row
        elif line.startswith("- Requirements: **"):
            new = req_line
        else:
            new = line
        if new != line:
            changed.append((line, new))
        out.append(new)
    result = head + sep + "\n".join(out) + ("\n" if rest.endswith("\n") else "")
    for old, new in changed:
        print(f"- {old}\n+ {new}")
    if check:
        sys.exit(1 if changed else 0)
    if changed:
        open(PATH, "w", encoding="utf-8").write(result)
    print(f"{total} requirements; {len(changed)} line(s) changed")


if __name__ == "__main__":
    main()
