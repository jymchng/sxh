#!/usr/bin/env python3
"""Merge multi-binary Go coverage profiles (union by max count) and report
the total statement coverage.

Usage:
  scripts/merge-coverage.py <raw-profile> <merged-profile>
"""
import sys


def merge(raw_path, merged_path):
    best = {}
    with open(raw_path) as f:
        for line in f:
            if line.startswith("mode:"):
                continue
            parts = line.strip().rsplit(" ", 2)
            if len(parts) != 3:
                continue
            loc, stmts, count = parts[0], int(parts[1]), int(parts[2])
            key = (loc, stmts)
            if key not in best or count > best[key][1]:
                best[key] = (stmts, count)
    with open(merged_path, "w") as f:
        f.write("mode: set\n")
        for (loc, stmts), (s, c) in sorted(best.items()):
            f.write(f"{loc} {s} {c}\n")
    return len(best)


def total(merged_path):
    hit = miss = 0
    with open(merged_path) as f:
        for line in f:
            if line.startswith("mode:"):
                continue
            parts = line.strip().rsplit(" ", 2)
            if len(parts) != 3:
                continue
            stmts, count = int(parts[1]), int(parts[2])
            if count > 0:
                hit += stmts
            else:
                miss += stmts
    return hit, miss


if __name__ == "__main__":
    raw, merged = sys.argv[1], sys.argv[2]
    blocks = merge(raw, merged)
    hit, miss = total(merged)
    pct = hit * 100.0 / (hit + miss) if hit + miss else 0.0
    print(f"blocks={blocks} covered={hit} missed={miss} total={pct:.1f}%")
