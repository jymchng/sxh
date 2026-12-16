#!/usr/bin/env python3
"""runbench: hyperfine-like timing of a command, with CPU time.

Runs a command N times and prints wall-clock and CPU (user+sys) time
min / median / p90, plus the peak RSS, so start-up budgets can be set
and checked on a loaded machine (CPU time is far steadier than wall
time when other processes compete for the cores).

    scripts/perf/runbench.py [-n 20] [-w 2] [--env K=V ...] -- cmd args...

Exit status 1 when any run fails. Used by docs/perf/research/startup.md.
"""
import argparse
import os
import resource
import statistics
import subprocess
import sys
import time


def pct(xs, p):
    xs = sorted(xs)
    if not xs:
        return 0.0
    k = min(len(xs) - 1, max(0, int(round(p / 100.0 * (len(xs) - 1)))))
    return xs[k]


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("-n", type=int, default=20, help="measured runs")
    ap.add_argument("-w", type=int, default=2, help="warm-up runs")
    ap.add_argument("--env", action="append", default=[], help="K=V added to the environment")
    ap.add_argument("--name", default="", help="label for the result line")
    ap.add_argument("cmd", nargs=argparse.REMAINDER)
    a = ap.parse_args()
    cmd = a.cmd[1:] if a.cmd and a.cmd[0] == "--" else a.cmd
    if not cmd:
        ap.error("no command")
    env = dict(os.environ)
    for kv in a.env:
        k, _, v = kv.partition("=")
        env[k] = v
    walls, cpus, rss = [], [], []
    for i in range(a.w + a.n):
        t0 = time.monotonic()
        p = subprocess.Popen(cmd, env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        _, status, ru = os.wait4(p.pid, 0)
        wall = time.monotonic() - t0
        if os.waitstatus_to_exitcode(status) != 0:
            print("run failed: exit %d" % os.waitstatus_to_exitcode(status), file=sys.stderr)
            return 1
        if i < a.w:
            continue
        walls.append(wall * 1000)
        cpus.append((ru.ru_utime + ru.ru_stime) * 1000)
        rss.append(ru.ru_maxrss / 1024.0)
    name = a.name or " ".join(cmd)[:60]
    print("%-40s wall ms min %7.1f med %7.1f p90 %7.1f | cpu ms min %7.1f med %7.1f | rss MiB %5.1f  (n=%d, load %.1f)" % (
        name, min(walls), statistics.median(walls), pct(walls, 90),
        min(cpus), statistics.median(cpus), statistics.median(rss), a.n, os.getloadavg()[0]))
    return 0


if __name__ == "__main__":
    sys.exit(main())
