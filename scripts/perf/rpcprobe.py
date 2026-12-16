#!/usr/bin/env python3
"""rpcprobe: time the RPCs a client makes when it opens a session.

Talks JSON-RPC (one JSON object per line) to a running sxh-daemon's
Unix socket and prints, for each method of the attach path, the round
trip of N calls and the size of the answer. Used by
docs/perf/research/startup.md to set budgets (session.context,
settings.get payload, snapshot size of a long session).

    scripts/perf/rpcprobe.py --socket /path/s.sock --workspace /some/dir
    scripts/perf/rpcprobe.py --socket /path/s.sock --session ses_... -n 5
    scripts/perf/rpcprobe.py --socket /path/s.sock --session ses_... --only session.context -n 60

Without --session a new session is created in --workspace. Only read
methods are called (plus session.create and session.attach).
"""
import argparse
import json
import socket
import statistics
import sys
import time

ATTACH_PATH = [
    "runtime.capabilities",
    "settings.get",
    "session.attach",
    "events.latest",
    "session.get",
    "conversation.history",
    "turn.list",
    "permission.list",
    "session.context",
    "commands.list",
    "agent.definitions.list",
    "tools.list",
    "mcp.list",
    "model.list",
    "runtime.keys",
    "schedule.list",
    "session.tree",
    "session.overview",
]


class Conn:
    def __init__(self, path):
        self.s = socket.socket(socket.AF_UNIX)
        self.s.connect(path)
        self.f = self.s.makefile("rwb")
        self.n = 0

    def call(self, method, params):
        self.n += 1
        i = self.n
        t = time.monotonic()
        self.f.write((json.dumps({"jsonrpc": "2.0", "id": i, "method": method, "params": params}) + "\n").encode())
        self.f.flush()
        while True:
            line = self.f.readline()
            if not line:
                raise SystemExit("connection closed")
            d = json.loads(line)
            if d.get("id") == i:
                return (time.monotonic() - t) * 1000, len(line), d.get("result"), d.get("error")


def params_for(method, sid, ws):
    if method == "runtime.capabilities" or method == "session.overview":
        return {}
    if method == "settings.get":
        return {"session_id": sid}
    if method == "session.attach":
        return {"session_id": sid, "client_id": "rpcprobe", "role": "controller"}
    return {"session_id": sid}


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--socket", required=True)
    ap.add_argument("--session", default="")
    ap.add_argument("--workspace", default="")
    ap.add_argument("--only", action="append", default=[])
    ap.add_argument("-n", type=int, default=3)
    a = ap.parse_args()
    c = Conn(a.socket)
    sid = a.session
    if not sid:
        if not a.workspace:
            ap.error("--workspace is needed without --session")
        ms, _, res, err = c.call("session.create", {"name": "rpcprobe", "workspace_path": a.workspace})
        if err:
            raise SystemExit("session.create: %s" % err)
        sid = res["id"]
        print("%-24s %8.1f ms (new session %s)" % ("session.create", ms, sid))
    c.call("session.attach", {"session_id": sid, "client_id": "rpcprobe", "role": "controller"})
    for m in a.only or ATTACH_PATH:
        times, size, err = [], 0, None
        for _ in range(a.n):
            ms, size, _, err = c.call(m, params_for(m, sid, a.workspace))
            times.append(ms)
        print("%-24s min %7.1f med %7.1f max %7.1f ms  %9d B%s" % (
            m, min(times), statistics.median(times), max(times), size,
            ("  error " + json.dumps(err)[:80]) if err else ""))
    return 0


if __name__ == "__main__":
    sys.exit(main())
