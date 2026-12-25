#!/usr/bin/env python3
"""hubtime: time a terminal program from exec to its first frame, to a marker
text on screen (the session list) and to the echo of a typed key
(docs/perf/results/hub-open.md; used for `sxh agents` and `claude agents`).

    hubtime.py [-n 10] [--marker REGEX] [--env K=V ...] [--cwd DIR] [--dump FILE]
               [--step 'KEYS=>REGEX' ...] -- cmd args...

Each --step sends KEYS (\r, \x1b[D … escapes) once the screen before it was
quiet for --settle seconds, and reports the time from the keys to the first
output and to REGEX in the output that follows (step1, step1_first, …).

The program runs in a pty of its own (120x40) with a scrubbed environment
(only --env). Terminal queries (DA1, cursor position, colours, kitty keyboard,
DECRQM, XTVERSION) are answered at once, as a terminal would. Times are wall
ms since fork; cpu is the client's user+sys. With --pidfile the daemon's CPU
ticks are read around each run. The run ends with Ctrl+C twice, then SIGKILL
of the child only."""
import argparse, os, pty, re, select, signal, statistics, sys, time, fcntl, termios, struct

ESC = re.compile(rb"\x1b\[[0-9;?<>=$ ]*[A-Za-z~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[()][0-9A-B]|\x1b[=>78MDEHc]|\x1bP[^\x1b]*\x1b\\")
QUERIES = [
    (re.compile(rb"\x1b\[0?c"), b"\x1b[?62;22c"),
    (re.compile(rb"\x1b\[>0?c"), b"\x1b[>0;10;1c"),
    (re.compile(rb"\x1b\[6n"), b"\x1b[1;1R"),
    (re.compile(rb"\x1b\[\?u"), b"\x1b[?0u"),
    (re.compile(rb"\x1b\[>0?q"), b"\x1bP>|hubtime 1\x1b\\"),
    (re.compile(rb"\x1b\]10;\?(?:\x07|\x1b\\)"), b"\x1b]10;rgb:ffff/ffff/ffff\x1b\\"),
    (re.compile(rb"\x1b\]11;\?(?:\x07|\x1b\\)"), b"\x1b]11;rgb:0000/0000/0000\x1b\\"),
    (re.compile(rb"\x1b\[\?(\d+)\$p"), None),
]

def cpu_ticks(pid):
    try:
        f = open("/proc/%d/stat" % pid).read().rsplit(")", 1)[1].split()
        return int(f[11]) + int(f[12])
    except Exception:
        return 0

def one(a, cmd, env, dump=None):
    t0 = time.monotonic(); wall0 = time.time_ns(); chunks = []
    pid, fd = pty.fork()
    if pid == 0:
        if a.cwd: os.chdir(a.cwd)
        os.execvpe(cmd[0], cmd, env)
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", 40, 120, 0, 0))
    os.kill(pid, signal.SIGWINCH)
    raw = b""; scanned = 0
    res = {"first": None, "list": None, "key": None}
    key_sent = None; key_at = 0; alt = -1; marker_pos = 0
    marker = re.compile(a.marker.encode()) if a.marker else None
    steps = []
    for st in a.step:
        k, _, rx = st.partition("=>")
        steps.append((k.encode().decode("unicode_escape").encode("latin-1"), re.compile(rx.encode())))
    si = -1; step_t = 0; step_at = 0; last_out = t0
    deadline = t0 + a.timeout
    done_at = None
    while True:
        now = time.monotonic()
        if now > deadline or (done_at and now > done_at): break
        r, _, _ = select.select([fd], [], [], 0.05)
        if r:
            try: b = os.read(fd, 65536)
            except OSError: break
            if not b: break
            now = time.monotonic(); raw += b; last_out = now
            if a.chunks: chunks.append("%8.1f out %6d %s" % ((now - t0) * 1000, len(b), ESC.sub(b" ", b)[-60:].decode("utf8", "replace").replace("\n", " ")))
            tail = raw[max(0, scanned - 32):]
            for q, ans in QUERIES:
                for m in q.finditer(tail):
                    if m.end() + max(0, scanned - 32) <= scanned: continue
                    os.write(fd, ans if ans else b"\x1b[?" + m.group(1) + b";0$y")
            scanned = len(raw)
            if alt < 0:
                alt = raw.find(b"\x1b[?1049h")
                if alt < 0 and a.main_screen: alt = 0
            if alt >= 0:
                text = ESC.sub(b"", raw[alt:])
                if res["first"] is None and re.search(rb"[A-Za-z]{3}", text): res["first"] = (now - t0) * 1000
                if res["list"] is None and marker and marker.search(text):
                    res["list"] = (now - t0) * 1000; marker_pos = len(raw)
                if key_sent is not None and res["key"] is None and "\u00a7".encode() in raw[key_at:]:
                    res["key"] = (now - t0) * 1000; res["key_lat"] = (now - key_sent) * 1000
                if 0 <= si < len(steps) and res.get("step%d" % (si + 1)) is None:
                    if len(raw) > step_at and res.get("step%d_first" % (si + 1)) is None:
                        res["step%d_first" % (si + 1)] = (now - step_t) * 1000
                    if steps[si][1].search(ESC.sub(b"", raw[step_at:])):
                        res["step%d" % (si + 1)] = (now - step_t) * 1000
        if res["first"] is not None and key_sent is None and not steps:
            key_sent = time.monotonic(); key_at = len(raw); os.write(fd, "\u00a7".encode())
            if a.chunks: chunks.append("%8.1f KEY" % ((key_sent - t0) * 1000))
        ready = res["first"] is not None and (not marker or res["list"] is not None)
        prev_done = si < 0 or res.get("step%d" % (si + 1)) is not None
        if steps and ready and prev_done and si + 1 < len(steps) and time.monotonic() - last_out > a.settle:
            si += 1; step_t = time.monotonic(); step_at = len(raw)
            os.write(fd, steps[si][0])
        ok = ready and (steps or res["key"] is not None) and (not steps or (si == len(steps) - 1 and res.get("step%d" % len(steps)) is not None))
        if ok and not done_at: done_at = time.monotonic() + a.linger
    if dump: open(dump, "wb").write(raw)
    # leave: delete the typed char, Ctrl+C twice, then kill the child
    try:
        if a.exit_keys:
            os.write(fd, a.exit_keys.encode().decode("unicode_escape").encode("latin-1"))
        else:
            if not steps:
                os.write(fd, b"\x7f"); time.sleep(0.15)
            os.write(fd, b"\x03"); time.sleep(0.15); os.write(fd, b"\x03")
    except OSError: pass
    end = time.monotonic() + 4
    ru = None
    while time.monotonic() < end:
        try:
            r, _, _ = select.select([fd], [], [], 0.05)
            if r: os.read(fd, 65536)
        except OSError: pass
        p, st, u = os.wait4(pid, os.WNOHANG)
        if p: ru = u; break
    if ru is None:
        os.kill(pid, signal.SIGKILL); _, _, ru = os.wait4(pid, 0); res["killed"] = True
    os.close(fd)
    res["cpu"] = (ru.ru_utime + ru.ru_stime) * 1000
    res["wall0"] = wall0
    if a.chunks: open(a.chunks, "w").write("\n".join(chunks) + "\n")
    return res

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("-n", type=int, default=10); ap.add_argument("--marker", default=""); ap.add_argument("--env", action="append", default=[])
    ap.add_argument("--cwd", default=""); ap.add_argument("--dump", default=""); ap.add_argument("--timeout", type=float, default=30)
    ap.add_argument("--linger", type=float, default=0.3); ap.add_argument("--name", default=""); ap.add_argument("--pidfile", default="")
    ap.add_argument("--step", action="append", default=[], help="KEYS=>REGEX, in order"); ap.add_argument("--settle", type=float, default=1.0)
    ap.add_argument("--main-screen", action="store_true", help="the program draws on the main screen (no alternate screen): time from its first text"); ap.add_argument("--chunks", default="", help="write each output chunk's time and tail to FILE"); ap.add_argument("--abs", action="store_true", help="print each run's start (unix ns)"); ap.add_argument("--exit-keys", default=""); ap.add_argument("--pre", default="", help="shell command run before each run")
    ap.add_argument("cmd", nargs=argparse.REMAINDER)
    a = ap.parse_args()
    cmd = a.cmd[1:] if a.cmd and a.cmd[0] == "--" else a.cmd
    env = {}
    for kv in a.env:
        k, _, v = kv.partition("="); env[k] = v
    rows = []
    for i in range(a.n):
        if a.pre: os.system(a.pre)
        dp = 0
        if a.pidfile:
            try: dp = int(open(a.pidfile).read())
            except Exception: dp = 0
        c0 = cpu_ticks(dp) if dp else 0
        r = one(a, cmd, env, a.dump if i == 0 else None)
        if dp: r["dcpu"] = (cpu_ticks(dp) - c0) * 1000.0 / os.sysconf("SC_CLK_TCK")
        r["load"] = os.getloadavg()[0]
        rows.append(r)
    def col(k):
        xs = [r[k] for r in rows if r.get(k) is not None]
        if not xs: return "%-12s -" % k
        return "%-12s min %7.1f med %7.1f max %7.1f (n=%d)" % (k, min(xs), statistics.median(xs), max(xs), len(xs))
    print("## %s  load %.1f killed %d" % (a.name or " ".join(cmd), statistics.median([r["load"] for r in rows]), sum(1 for r in rows if r.get("killed"))))
    keys = ["first", "list", "key", "key_lat"]
    for i in range(len(a.step)):
        keys += ["step%d_first" % (i + 1), "step%d" % (i + 1)]
    for k in keys + ["cpu", "dcpu"]:
        if any(r.get(k) is not None for r in rows): print("   " + col(k))
    if any(r.get("first") is not None and r.get("list") is not None for r in rows):
        if a.abs:
            for r in rows: print("   abs fork_ns %d first_ms %.1f list_ms %s" % (r["wall0"], r["first"], r.get("list")))
        xs = [r["list"] - r["first"] for r in rows if r.get("first") is not None and r.get("list") is not None]
        print("   list-first min %7.1f med %7.1f max %7.1f" % (min(xs), statistics.median(xs), max(xs)))

if __name__ == "__main__":
    main()
